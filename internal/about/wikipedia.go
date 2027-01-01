package about

// The opening of a species' article, from Wikipedia's page summary endpoint:
// https://en.wikipedia.org/api/rest_v1/page/summary/{title}

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

const (
	wikipediaLicense = "CC BY-SA 4.0"
	maxSummary       = 256 << 10
	maxText          = 4000 // characters of text kept

	noArticle = "Wikipedia has no article that is clearly about this species"
)

var (
	dropped = regexp.MustCompile(`(?is)<(script|style)\b.*?(</(script|style)\s*>|$)`)
	tags    = regexp.MustCompile(`(?s)<[^>]*(>|$)`)
)

// plainText takes any markup out of text from outside. What is left is shown
// escaped, so this is for reading well, not for safety alone.
func plainText(s string) string {
	s = dropped.ReplaceAllString(s, " ")
	s = tags.ReplaceAllString(s, " ")
	return oneLine(html.UnescapeString(s))
}

// oneLine makes text one line, without what cannot be read.
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

type summary struct {
	Type        string `json:"type"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Extract     string `json:"extract"`
	Revision    string `json:"revision"`
	Timestamp   string `json:"timestamp"`
	URLs        struct {
		Desktop struct {
			Page string `json:"page"`
		} `json:"desktop"`
	} `json:"content_urls"`
}

// article asks for the species by its scientific name, which Wikipedia leads to
// the article under its common name, and by the common name when that gives
// nothing. An answer is taken only when its text names this species: a
// scientific name can lead to the page of a whole genus.
func (f *fetcher) article(ctx context.Context, sci, common string, held Article) (Article, error) {
	for _, title := range []string{sci, common} {
		if strings.TrimSpace(title) == "" {
			continue
		}
		address := "https://" + wikipediaHost + "/api/rest_v1/page/summary/" +
			url.PathEscape(strings.ReplaceAll(title, " ", "_"))
		header := map[string]string{"Accept": "application/json"}
		if held.ETag != "" && held.Text != "" {
			header["If-None-Match"] = held.ETag
		}
		a, err := f.get(ctx, address, maxSummary, header)
		if err != nil {
			return Article{}, err
		}
		switch a.status {
		case http.StatusNotModified:
			held.Source = Source{} // unchanged: what is held still stands
			return held, nil
		case http.StatusNotFound:
			continue
		}
		var s summary
		if json.Unmarshal(a.body, &s) != nil {
			return Article{}, errors.New("Wikipedia's answer could not be read")
		}
		if got, ok := usable(s, sci, common); ok {
			got.ETag = a.header.Get("ETag")
			return got, nil
		}
	}
	return Article{Source: Source{Problem: noArticle}}, nil
}

func usable(s summary, sci, common string) (Article, bool) {
	text := plainText(s.Extract)
	if s.Type != "standard" || text == "" || !httpsAt(s.URLs.Desktop.Page, wikipediaHost) {
		return Article{}, false
	}
	all := strings.ToLower(text + " " + plainText(s.Title))
	if !strings.Contains(all, strings.ToLower(sci)) && (common == "" || !strings.Contains(all, strings.ToLower(common))) {
		return Article{}, false
	}
	a := Article{Title: plainText(s.Title), URL: s.URLs.Desktop.Page, Text: text,
		Revision: plainText(s.Revision), Changed: plainText(s.Timestamp), License: wikipediaLicense}
	if r := []rune(text); len(r) > maxText {
		cut := string(r[:maxText])
		if i := strings.LastIndexByte(cut, ' '); i > 0 {
			cut = cut[:i]
		}
		a.Text, a.Shortened = cut+" ...", true
	}
	return a, true
}
