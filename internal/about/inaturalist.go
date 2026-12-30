package about

// Reference photos, from iNaturalist: https://api.inaturalist.org/v1/docs/
// The species is found by its scientific name (GET /taxa), and its photos read
// from the taxon itself (GET /taxa/{id}). When those give too few, the rest
// come from observations of the species (GET /observations). Every photo has
// its own licence.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // to check what was downloaded
	_ "image/png"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
)

const (
	maxPhotos = 3
	// maxTries is the most files asked for, so that a species whose files are
	// broken does not have every one of them fetched.
	maxTries  = 5
	maxSearch = 1 << 20
	maxTaxon  = 4 << 20
	// An observation comes with all its comments and identifications: 30 of a
	// common bird were 2.5 MB.
	maxObservations = 8 << 20
	perObservations = 20
	maxPhoto        = 2 << 20
	maxSide         = 2048
	maxAttribution  = 500

	noTaxon  = "iNaturalist has no species of exactly this scientific name"
	noPhotos = "iNaturalist has no photo of this species under a licence LiferCam may use"
)

// LicenceInfo is a licence as the page names it.
type LicenceInfo struct{ Name, URL string }

// The only licences a photo may have. LiferCam may be sold and pictures may be
// resized, so nothing "non-commercial" or "no derivatives" is taken. The
// versions are the ones iNaturalist means by its codes
// (app/models/shared/license_module.rb in its source).
var licences = map[string]LicenceInfo{
	"cc0":      {"CC0 1.0", "https://creativecommons.org/publicdomain/zero/1.0/"},
	"cc-by":    {"CC BY 4.0", "https://creativecommons.org/licenses/by/4.0/"},
	"cc-by-sa": {"CC BY-SA 4.0", "https://creativecommons.org/licenses/by-sa/4.0/"},
}

// Licence is the licence of iNaturalist's code, false when a photo under it
// may not be used.
func Licence(code string) (LicenceInfo, bool) {
	l, ok := licences[code]
	return l, ok
}

type inatPhoto struct {
	ID          int64             `json:"id"`
	License     *string           `json:"license_code"`
	Attribution string            `json:"attribution"`
	Medium      string            `json:"medium_url"` // in a taxon's photos
	URL         string            `json:"url"`        // in an observation's: the square size
	Flags       []json.RawMessage `json:"flags"`
	Hidden      bool              `json:"hidden"` // by a moderator
}

func (p inatPhoto) license() string {
	if p.License == nil {
		return ""
	}
	return *p.License
}

type observation struct {
	QualityGrade string            `json:"quality_grade"`
	Captive      bool              `json:"captive"`
	Spam         bool              `json:"spam"`
	Flags        []json.RawMessage `json:"flags"`
	User         struct {
		ID int64 `json:"id"`
	} `json:"user"`
	Taxon struct {
		ID        int64   `json:"id"`
		Ancestors []int64 `json:"ancestor_ids"`
	} `json:"taxon"`
	Photos      []inatPhoto `json:"photos"`
	Annotations []struct {
		Attribute int `json:"controlled_attribute_id"`
		Value     int `json:"controlled_value_id"`
		Score     int `json:"vote_score"` // below zero: others disagree
	} `json:"annotations"`
}

// iNaturalist's controlled terms (GET /controlled_terms).
const (
	termAliveOrDead, valueDead  = 17, 19
	termEvidence, valueOrganism = 22, 24
)

// ofABird says nothing marks the observation as being of a dead bird, or of
// something a bird left, such as a nest or a feather. Most observations have no
// such mark at all.
func (o observation) ofABird() bool {
	for _, a := range o.Annotations {
		if a.Score >= 0 && (a.Attribute == termAliveOrDead && a.Value == valueDead || a.Attribute == termEvidence && a.Value != valueOrganism) {
			return false
		}
	}
	return true
}

type taxon struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Rank     string `json:"rank"`
	Iconic   string `json:"iconic_taxon_name"`
	IsActive bool   `json:"is_active"`
	Photos   []struct {
		Photo inatPhoto `json:"photo"`
	} `json:"taxon_photos"`
}

// results asks iNaturalist's API for one list.
func results[T any](ctx context.Context, f *fetcher, address string, limit int64) ([]T, error) {
	a, err := f.get(ctx, address, limit, map[string]string{"Accept": "application/json"})
	if err != nil {
		return nil, err
	}
	if a.status != http.StatusOK {
		return nil, fmt.Errorf("iNaturalist answered %d", a.status)
	}
	var doc struct {
		Results []T `json:"results"`
	}
	if json.Unmarshal(a.body, &doc) != nil {
		return nil, errors.New("iNaturalist's answer could not be read")
	}
	return doc.Results, nil
}

// exact is the one bird species of exactly this scientific name. A near name, a
// subspecies or a plant of the same name is not it.
func exact(found []taxon, sci string) (taxon, bool) {
	for _, t := range found {
		if strings.EqualFold(t.Name, sci) && t.Rank == "species" && t.Iconic == "Aves" && t.IsActive && t.ID > 0 {
			return t, true
		}
	}
	return taxon{}, false
}

// gathering is the photos of one species as they are taken.
type gathering struct {
	f       *fetcher
	root    *os.Root
	out     Photos
	tries   int
	lastErr error
}

func (g *gathering) full() bool { return len(g.out.Photos) >= maxPhotos || g.tries >= maxTries }

// take saves one photo of an allowed licence, from its medium-sized address, or
// notes why not. The error says the fetch has to stop without keeping anything.
func (g *gathering) take(ctx context.Context, p inatPhoto, medium string) (bool, error) {
	switch {
	case p.ID <= 0 || p.Attribution == "" || len(p.Attribution) > maxAttribution:
		g.out.Refused["no usable credit"]++
		return false, nil
	case len(p.Flags) > 0 || p.Hidden:
		g.out.Refused["flagged"]++
		return false, nil
	case !httpsAt(medium, inatOpenHost) && !httpsAt(medium, inatStaticHost):
		g.out.Refused["file kept elsewhere"]++
		return false, nil
	}
	g.tries++
	file, err := g.f.photo(ctx, medium, p.ID, g.root)
	if skipped(err) {
		return false, err
	}
	if err != nil {
		g.lastErr = err
		g.out.Refused["file could not be used"]++
		return false, nil
	}
	g.out.Photos = append(g.out.Photos, Photo{ID: p.ID, File: file, License: p.license(), Attribution: p.Attribution,
		PageURL: "https://" + inatPageHost + "/photos/" + strconv.FormatInt(p.ID, 10), FileURL: medium})
	return true, nil
}

// mediumOf is the medium-sized address of an observation's photo, which comes
// as the square one. The API's description says the size in the address may be
// swapped for another. "" when the address is not of that form.
func mediumOf(square string) string {
	u, err := url.Parse(square)
	if err != nil {
		return ""
	}
	dir, name := path.Split(u.Path)
	ext, found := strings.CutPrefix(name, "square.")
	if !found {
		return ""
	}
	u.Path, u.RawPath = dir+"medium."+ext, ""
	return u.String()
}

// creditName is who a credit names: "(c) Jo, some rights reserved (CC BY)" is
// by "(c) Jo". "" when it names nobody, as CC0's "no rights reserved" does.
func creditName(attribution string) string {
	name, _, found := strings.Cut(attribution, ", some rights reserved")
	if !found || !strings.HasPrefix(name, "(c) ") {
		return ""
	}
	return name
}

// fill takes photos from observations of the species, the most voted for first:
// research grade, not captive, not marked dead or a nest or other sign, at most
// one from an observation and from an observer. The licence that counts is the photo's own; the observation's is a
// different thing. Photos under other licences are not counted in Refused.
func (g *gathering) fill(ctx context.Context, taxonID int64) error {
	q := url.Values{
		"taxon_id": {strconv.FormatInt(taxonID, 10)}, "photo_license": {"cc0,cc-by,cc-by-sa"},
		"quality_grade": {"research"}, "captive": {"false"}, "photos": {"true"},
		"order_by": {"votes"}, "order": {"desc"}, "per_page": {strconv.Itoa(perObservations)},
	}
	found, err := results[observation](ctx, g.f, "https://"+inatAPIHost+"/v1/observations?"+q.Encode(), maxObservations)
	if err != nil {
		return err
	}
	held, named := map[int64]bool{}, map[string]bool{}
	for _, p := range g.out.Photos {
		held[p.ID] = true
		named[creditName(p.Attribution)] = true
	}
	delete(named, "")
	// Those in the open-data store go first; the order is otherwise kept.
	open := func(o observation) int {
		for _, p := range o.Photos {
			if _, may := Licence(p.license()); may && httpsAt(p.URL, inatOpenHost) {
				return 0
			}
		}
		return 1
	}
	slices.SortStableFunc(found, func(a, b observation) int { return open(a) - open(b) })
	observers := map[int64]bool{}
	for _, o := range found {
		if g.full() {
			break
		}
		if o.QualityGrade != "research" || o.Captive || !o.ofABird() || (o.Taxon.ID != taxonID && !slices.Contains(o.Taxon.Ancestors, taxonID)) {
			continue
		}
		if o.Spam || len(o.Flags) > 0 {
			g.out.Refused["flagged"]++
			continue
		}
		// One of the species' own photos may be from this observation.
		if observers[o.User.ID] || slices.ContainsFunc(o.Photos, func(p inatPhoto) bool { return held[p.ID] }) {
			continue
		}
		for _, p := range o.Photos {
			if _, may := Licence(p.license()); !may {
				continue
			}
			name := creditName(p.Attribution)
			if named[name] {
				continue
			}
			took, err := g.take(ctx, p, mediumOf(p.URL))
			if err != nil {
				return err
			}
			if took {
				observers[o.User.ID], named[name] = o.User.ID > 0, name != ""
			}
			if took || g.full() {
				break
			}
		}
	}
	return nil
}

// photos finds the species and saves up to three photos of it into root. When
// the observations cannot be asked, what the species itself gave comes back
// with the error.
func (f *fetcher) photos(ctx context.Context, sci string, root *os.Root) (Photos, error) {
	q := url.Values{"q": {sci}, "rank": {"species"}, "is_active": {"true"}, "per_page": {"30"}}
	found, err := results[taxon](ctx, f, "https://"+inatAPIHost+"/v1/taxa?"+q.Encode(), maxSearch)
	if err != nil {
		return Photos{}, err
	}
	t, ok := exact(found, sci)
	if !ok {
		return Photos{Source: Source{Problem: noTaxon}}, nil
	}
	full, err := results[taxon](ctx, f, "https://"+inatAPIHost+"/v1/taxa/"+strconv.FormatInt(t.ID, 10), maxTaxon)
	if err != nil {
		return Photos{}, err
	}
	if t, ok = exact(full, sci); !ok {
		return Photos{Source: Source{Problem: noTaxon}}, nil
	}
	g := &gathering{f: f, root: root, out: Photos{TaxonID: t.ID, TaxonURL: "https://" + inatPageHost + "/taxa/" + strconv.FormatInt(t.ID, 10), Refused: map[string]int{}}}
	for _, tp := range t.Photos {
		p := tp.Photo
		code := p.license()
		if _, open := Licence(code); !open {
			if code == "" {
				code = "all rights reserved"
			}
			g.out.Refused[plainText(code)]++
			continue
		}
		if g.full() {
			continue // counted for its licence only
		}
		if _, err := g.take(ctx, p, p.Medium); err != nil {
			return Photos{}, err
		}
	}
	if !g.full() {
		if err := g.fill(ctx, t.ID); err != nil {
			if skipped(err) {
				return Photos{}, err
			}
			return g.out, err
		}
	}
	if len(g.out.Photos) == 0 {
		if g.lastErr != nil {
			return Photos{}, g.lastErr // the files failed, not the licences: ask again tomorrow
		}
		g.out.Problem = noPhotos
	}
	return g.out, nil
}

// photo downloads one medium-sized file (500 pixels on the long side), checks
// that it is a picture of a sensible size and saves it.
func (f *fetcher) photo(ctx context.Context, address string, id int64, root *os.Root) (string, error) {
	a, err := f.get(ctx, address, maxPhoto, nil)
	if err != nil {
		return "", err
	}
	if a.status != http.StatusOK {
		return "", fmt.Errorf("a photo answered %d", a.status)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(a.body))
	if err != nil || (format != "jpeg" && format != "png") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > maxSide || cfg.Height > maxSide {
		return "", errors.New("a photo was not a picture LiferCam can use")
	}
	ext := ".jpg"
	if format == "png" {
		ext = ".png"
	}
	name := "photo-" + strconv.FormatInt(id, 10) + ext
	return name, writeFile(root, name, a.body)
}
