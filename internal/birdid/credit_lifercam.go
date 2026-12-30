package birdid

import "strings"

// The credit for the lists is LiferList's wording. Its long citation must stay
// word for word, but a few bits are about LiferList itself and would be wrong
// on LiferCam's page. They are put right here, and only here: this wording is a
// draft for the owner to read.
const (
	creditFirstSentence = "In the United States, Canada, Mexico and the United Kingdom, names lean toward the birds recorded most often in your state or province at this time of year."
	creditNotAffiliated = "LiferCam isn't affiliated with eBird, the Cornell Lab of Ornithology or AviList."
)

// CreditForLiferCam is c with LiferList's own words about itself replaced by
// LiferCam's. The citation, the list paragraph and the licence are untouched.
func CreditForLiferCam(c PlaceCredit) PlaceCredit {
	if _, rest, ok := strings.Cut(c.Counts, ". "); ok {
		c.Counts = creditFirstSentence + " " + rest
	} else {
		c.Counts = creditFirstSentence
	}
	c.Counts = strings.ReplaceAll(c.Counts, "We hold", "LiferCam holds")
	c.Counts = strings.ReplaceAll(c.Counts, "your photos", "your pictures")
	c.NotAffiliated = creditNotAffiliated
	return c
}
