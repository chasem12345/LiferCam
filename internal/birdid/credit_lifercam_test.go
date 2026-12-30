package birdid

import (
	"strings"
	"testing"
)

// citation is the part of the credit that must stay word for word.
func citation(t *testing.T, s string) string {
	t.Helper()
	i := strings.Index(s, "Those counts come from one dataset:")
	j := strings.Index(s, "(CC BY 4.0).")
	if i < 0 || j < i {
		t.Fatalf("no citation in %q", s)
	}
	return s[i : j+len("(CC BY 4.0).")]
}

func TestTheCreditIsLiferCamsWithTheCitationKept(t *testing.T) {
	in := PlaceDataCredit
	out := CreditForLiferCam(in)
	if citation(t, out.Counts) != citation(t, in.Counts) {
		t.Errorf("the citation changed:\n%s", out.Counts)
	}
	if out.List != in.List || out.LicenseURL != in.LicenseURL {
		t.Error("the list paragraph or the licence changed")
	}
	want := "In the United States, Canada, Mexico and the United Kingdom, names lean toward the birds recorded most often in your state or province at this time of year. Those counts"
	if !strings.HasPrefix(out.Counts, want) {
		t.Errorf("first sentence: %s", out.Counts)
	}
	for _, w := range []string{"LiferCam holds only", "about your pictures is sent"} {
		if !strings.Contains(out.Counts, w) {
			t.Errorf("lacks %q", w)
		}
	}
	all := out.Text()
	for _, bad := range []string{"paid plan", "LiferList", "We hold", "your photos"} {
		if strings.Contains(all, bad) {
			t.Errorf("still says %q", bad)
		}
	}
	if out.NotAffiliated != "LiferCam isn't affiliated with eBird, the Cornell Lab of Ornithology or AviList." {
		t.Error(out.NotAffiliated)
	}
	if PlaceDataCredit != in {
		t.Error("the original was changed")
	}
}
