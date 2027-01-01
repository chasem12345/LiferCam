package about

// The article's own sections about the bird, from the MediaWiki Action API with
// the TextExtracts extension, which gives a whole article as plain text with
// its headings marked "== Like this ==":
//
//	https://en.wikipedia.org/w/api.php?action=query&format=json&formatversion=2
//	    &prop=extracts&explaintext=1&exsectionformat=wiki&redirects=1&titles={title}
//
// The parameters:
//	https://www.mediawiki.org/wiki/Extension:TextExtracts
//	https://en.wikipedia.org/w/api.php?action=help&modules=query%2Bextracts
//	https://www.mediawiki.org/wiki/API:Query (titles, redirects)
//	https://www.mediawiki.org/wiki/API:JSON_version_2 (formatversion=2)
// Manners (a User-Agent that says who asks, one request at a time, gzip,
// obeying "too many requests"):
//	https://www.mediawiki.org/wiki/API:Etiquette
//	https://www.mediawiki.org/wiki/Wikimedia_APIs/Rate_limits
// The text is CC BY-SA: a link to the article and to the licence, and a word
// that it was changed (here: cut short).
//	https://en.wikipedia.org/wiki/Wikipedia:Reusing_Wikipedia_content

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	maxSections = 1 << 20

	sectionSentences = 4
	sectionText      = 700 // characters of one section kept
)

// Section is one section of the article, cut to its first sentences.
type Section struct {
	Heading string `json:"heading"` // the article's own
	Text    string `json:"text"`
}

// Sections is what was taken from an article's sections.
type Sections struct {
	Source
	// Article is the address of the article they were asked of: another one
	// means asking again.
	Article string    `json:"article,omitempty"`
	List    []Section `json:"list,omitempty"`
}

// due says whether the sections of an article should be asked for now. An
// entry kept before sections were taken has none checked, so it is due once.
func (s Sections) due(a Article, now time.Time) bool {
	if a.Text == "" || a.URL == "" {
		return false
	}
	return s.Article != a.URL || s.Source.Due(now)
}

// sectionKinds are the sections shown, in the order shown, each with the
// headings articles give it (in lower case).
var sectionKinds = [][]string{
	{"description"},
	{"voice", "vocalizations", "vocalisations", "vocalization", "vocalisation", "voice and calls", "songs", "song", "songs and calls", "calls and song"},
	{"distribution and habitat", "habitat and distribution", "range and habitat", "distribution", "habitat"},
	{"diet", "feeding", "diet and feeding", "food and feeding", "feeding and diet"},
	{"behaviour", "behavior", "behaviour and ecology", "behavior and ecology", "ecology and behaviour", "ecology and behavior"},
	{"breeding", "reproduction", "nesting"},
	{"migration"},
}

func kindOf(heading string) int {
	h := strings.ToLower(heading)
	for i, names := range sectionKinds {
		for _, n := range names {
			if h == n {
				return i
			}
		}
	}
	return -1
}

var (
	headingLine = regexp.MustCompile(`^\s*(={2,6})\s*(.*?)\s*={2,6}\s*$`)
	// realTags is only what looks like markup: in plain text a "<" is often
	// "less than".
	realTags    = regexp.MustCompile(`</?[a-zA-Z][^<>]*>`)
	footnotes   = regexp.MustCompile(`\[(\d+|citation needed|note \d+)\]`)
	emptyParens = regexp.MustCompile(`\s*\(\s*[;,]?\s*\)`)
)

type block struct {
	level   int
	heading string
	text    []string
}

// sections picks the wanted ones out of a whole article's plain text.
func sections(extract string) []Section {
	var blocks []block
	for _, line := range strings.Split(extract, "\n") {
		if m := headingLine.FindStringSubmatch(line); m != nil {
			blocks = append(blocks, block{level: len(m[1]), heading: tidy(m[2])})
		} else if len(blocks) > 0 && strings.TrimSpace(line) != "" {
			blocks[len(blocks)-1].text = append(blocks[len(blocks)-1].text, line)
		}
	}
	found := make([]Section, len(sectionKinds))
	for i, b := range blocks {
		k := kindOf(b.heading)
		if k < 0 || found[k].Text != "" {
			continue
		}
		text := b.text
		// A section that is only a list of subsections takes the first of
		// their text, leaving out those shown under a name of their own.
		if len(text) == 0 {
			own := 0 // the level of a subsection being left out
			for _, sub := range blocks[i+1:] {
				if sub.level <= b.level {
					break
				}
				if own > 0 && sub.level > own {
					continue
				}
				own = 0
				if kindOf(sub.heading) >= 0 {
					own = sub.level
					continue
				}
				text = append(text, sub.text...)
			}
		}
		if t := firstSentences(tidy(strings.Join(text, " "))); t != "" {
			found[k] = Section{Heading: b.heading, Text: t}
		}
	}
	var out []Section
	for _, s := range found {
		if s.Text != "" {
			out = append(out, s)
		}
	}
	return out
}

// tidy takes markup and what stripping leaves behind out of a piece of text.
func tidy(s string) string {
	s = dropped.ReplaceAllString(s, " ")
	s = realTags.ReplaceAllString(s, " ")
	s = footnotes.ReplaceAllString(s, "")
	s = emptyParens.ReplaceAllString(s, "")
	return oneLine(s)
}

// shortForms end with a full stop that ends no sentence.
var shortForms = map[string]bool{"e.g.": true, "i.e.": true, "ca.": true, "c.": true, "cf.": true, "approx.": true, "vs.": true,
	"st.": true, "mt.": true, "dr.": true, "mr.": true, "mrs.": true, "u.s.": true, "sp.": true, "spp.": true, "subsp.": true, "var.": true, "no.": true, "fig.": true}

// endsSentence says whether word, with next after it, is a sentence's last.
func endsSentence(word, next string) bool {
	w := strings.TrimRight(word, `)]"'`+"\u201d\u2019")
	if w == "" || !strings.ContainsRune(".!?", rune(w[len(w)-1])) {
		return false
	}
	bare := strings.TrimLeft(w, `(["'`+"\u201c\u2018")
	// A single letter: a genus cut short, as in "C. cardinalis", or an initial.
	if r := []rune(bare); len(r) == 2 && unicode.IsUpper(r[0]) && r[1] == '.' {
		return false
	}
	if shortForms[strings.ToLower(bare)] {
		return false
	}
	r := []rune(next)
	return len(r) == 0 || !unicode.IsLower(r[0])
}

// firstSentences is the start of a text: a few sentences, and no more than fits.
func firstSentences(text string) string {
	words := strings.Fields(text)
	n := 0
	for i, w := range words {
		next := ""
		if i+1 < len(words) {
			next = words[i+1]
		}
		if endsSentence(w, next) {
			if n++; n == sectionSentences {
				words = words[:i+1]
				break
			}
		}
	}
	out := strings.Join(words, " ")
	if r := []rune(out); len(r) > sectionText {
		out = string(r[:sectionText])
		if i := strings.LastIndexByte(out, ' '); i > 0 {
			out = out[:i]
		}
		out += " ..."
	}
	return out
}

// articleSections asks for the whole article that was taken and keeps the
// start of the wanted sections. An article without any of them is an answer.
func (f *fetcher) articleSections(ctx context.Context, a Article) ([]Section, error) {
	u, err := url.Parse(a.URL)
	if err != nil {
		return nil, errors.New("the article's address is not valid")
	}
	title, ok := strings.CutPrefix(u.Path, "/wiki/")
	if !ok || title == "" || strings.Contains(title, "|") {
		return nil, nil
	}
	address := "https://" + wikipediaHost + "/w/api.php?" + url.Values{
		"action": {"query"}, "format": {"json"}, "formatversion": {"2"},
		"prop": {"extracts"}, "explaintext": {"1"}, "exsectionformat": {"wiki"},
		"redirects": {"1"}, "titles": {title},
	}.Encode()
	got, err := f.get(ctx, address, maxSections, map[string]string{"Accept": "application/json"})
	if err != nil {
		return nil, err
	}
	if got.status != http.StatusOK {
		return nil, nil
	}
	var answer struct {
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
		Query struct {
			Pages []struct {
				Extract string `json:"extract"`
			} `json:"pages"`
		} `json:"query"`
	}
	if json.Unmarshal(got.body, &answer) != nil || answer.Error != nil {
		return nil, errors.New("Wikipedia's answer could not be read")
	}
	if len(answer.Query.Pages) == 0 {
		return nil, nil
	}
	return sections(answer.Query.Pages[0].Extract), nil
}
