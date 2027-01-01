package about

import (
	"slices"
	"strings"
	"testing"
	"time"
)

const article = `The northern cardinal is a bird. Lead text.


== Taxonomy ==
Named long ago.

== Description ==
The cardinal (C. cardinalis) is 21 cm (8.3 in) long.[1] Males are red, e.g. on the back. Two is here. Three () is here. Five is left out. Six too.

=== Plumage ===
Not taken, as the section has text of its own.

== Behavior ==

=== Territoriality ===
It guards its ground.

=== Songs ===
It sings <b>loudly</b>, in less than < 2 seconds.

== Diet ==
Seeds.

== Ecology ==
Not a wanted one.

== Migration ==

== References ==
`

func TestTheWantedSectionsAreCutToTheirFirstSentences(t *testing.T) {
	got := sections(article)
	want := []Section{
		{"Description", "The cardinal (C. cardinalis) is 21 cm (8.3 in) long. Males are red, e.g. on the back. Two is here. Three is here."},
		{"Songs", "It sings loudly , in less than < 2 seconds."},
		{"Diet", "Seeds."},
		{"Behavior", "It guards its ground."},
	}
	if !slices.Equal(got, want) {
		t.Errorf("%#v", got)
	}
	long := firstSentences(strings.Repeat("word ", 500))
	if !strings.HasSuffix(long, " ...") || len(long) > sectionText+4 {
		t.Errorf("a long sentence: %d %q", len(long), long)
	}
}

func (r *rig) sectionRequests() int { return len(r.asked("/w/api.php")) }

func TestSectionsAreFetchedOnceAlsoForWhatWasKeptBefore(t *testing.T) {
	r := newRig(t)
	// As kept before sections were taken: the site has none to give yet.
	r.sites.extracts = map[string]string{"Northern_cardinal": article}
	e := r.fetch()
	if len(e.Sections.List) != 4 || e.Sections.Article != e.Wikipedia.URL || r.sectionRequests() != 1 {
		t.Fatalf("%+v, %d requests", e.Sections, r.sectionRequests())
	}
	root, err := r.lib.folder(bird)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	e.Sections = Sections{}
	if err := save(root, e); err != nil {
		t.Fatal(err)
	}
	all := r.count()
	r.clock.add(time.Hour)
	if e = r.fetch(); len(e.Sections.List) != 4 || r.sectionRequests() != 2 || r.count() != all+1 {
		t.Fatalf("upgrade: %+v, %d requests in all after %d", e.Sections, r.count(), all)
	}
	if r.lib.Want(bird, sci, com) {
		t.Error("asked again")
	}
}

func TestAnArticleWithNoWantedSectionIsNotAskedAboutAgain(t *testing.T) {
	r := newRig(t)
	e := r.fetch()
	if len(e.Sections.List) != 0 || e.Sections.Checked.IsZero() || r.sectionRequests() != 1 {
		t.Fatalf("%+v", e.Sections)
	}
	if r.lib.Want(bird, sci, com) {
		t.Error("asked again")
	}
}

func TestSectionsThatCannotBeAskedAreTriedTheNextDay(t *testing.T) {
	r := newRig(t)
	r.sites.fails = "/w/api.php"
	e := r.fetch()
	if e.Wikipedia.Text == "" || e.Sections.Failed.IsZero() || len(e.INat.Photos) != 1 {
		t.Fatalf("%+v", e)
	}
	if r.lib.Want(bird, sci, com) {
		t.Error("asked again at once")
	}
	r.sites.fails, r.sites.extracts = "", map[string]string{"Northern_cardinal": article}
	r.clock.add(25 * time.Hour)
	if e = r.fetch(); len(e.Sections.List) != 4 {
		t.Fatalf("%+v", e.Sections)
	}
}
