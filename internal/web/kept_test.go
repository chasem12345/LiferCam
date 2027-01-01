package web

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lifercam/internal/store"
)

func TestTheKeptPageWithNothingSaysSo(t *testing.T) {
	f := newFixture(t)
	code, body := get(t, f.srv, "/kept")
	if code != 200 {
		t.Fatal(code)
	}
	want(t, "empty", body, "<h1>Kept</h1>", "No species has counted yet.", "Nothing yet. Use Keep for good on a visit's page.")
}

func TestTheKeptPageShowsTheShelfAndTheKeptVisits(t *testing.T) {
	f := newFixture(t)
	// Two cardinals and one Blue Jay.
	for _, m := range [][3]string{{f.r1, "v1", "card"}, {f.r2, "v1", "card"}, {f.r2, "v2", "jay"}} {
		if err := f.st.SetMark(m[0], m[1], store.VerdictRenamed, m[2]); err != nil {
			t.Fatal(err)
		}
	}
	src := filepath.Join(t.TempDir(), "c.mp4")
	if err := os.WriteFile(src, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	rel, err := f.st.SaveClip(f.r1, "v1", src)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"v1", "v2"} {
		if err := f.st.SetKept(f.r1, id, true); err != nil {
			t.Fatal(err)
		}
	}
	_, body := get(t, f.srv, "/kept")
	shelf, kept, ok := strings.Cut(body, "<h2>Kept for good</h2>")
	if !ok {
		t.Fatal(body)
	}
	page := visitLink(store.VisitRef{Run: f.r1, ID: "v1"})
	want(t, "shelf", shelf, "Northern Cardinal</a></h3>", "First visit</b>", "Newest visit</b>", "Wed 23 Dec 2026, 10:00 am",
		"Wed 23 Dec 2026, 2:00 pm", "First and newest visit</b>", `data-clip="/media/`+rel+`"`, strings.ReplaceAll(page, "&", "&amp;"))
	if n := strings.Count(shelf, `class="btn play"`); n != 1 {
		t.Errorf("%d play buttons on the shelf", n)
	}
	want(t, "kept", kept, "Northern Cardinal</a></h3>", "<h3>Unknown bird</h3>", "10:01 am")
	if strings.Index(kept, "Northern Cardinal</a>") > strings.Index(kept, "<h3>Unknown bird") {
		t.Error("the birds with no name do not come last")
	}

	_, body = get(t, f.srv, "/visit?"+url.Values{"run": {f.r1}, "id": {"v1"}}.Encode())
	want(t, "kept visit", body, `Kept. <a href="/kept">See all kept visits</a>`)
	_, body = get(t, f.srv, "/visit?"+url.Values{"run": {f.r2}, "id": {"v1"}}.Encode())
	if strings.Contains(body, "See all kept visits") {
		t.Error("a visit that is not kept says it is")
	}
	_, body = get(t, f.srv, "/list")
	want(t, "feeder list", body, `href="/kept"`)
}
