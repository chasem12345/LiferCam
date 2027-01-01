package stats

// TypicalMin is how many visits there must be before hours are called typical.
const TypicalMin = 10

// Typical is the run of hours a bird is typically seen in: the busiest hour and
// the hours next to it that each have at least half as many visits. The run is
// from the start of hour from to the start of hour to (to is 24 at midnight).
// ok is false with fewer than TypicalMin visits.
func Typical(hours [24]int) (from, to int, ok bool) {
	total, peak := 0, 0
	for h, n := range hours {
		total += n
		if n > hours[peak] {
			peak = h
		}
	}
	if total < TypicalMin {
		return 0, 0, false
	}
	busy := func(h int) bool { return 2*hours[h] >= hours[peak] }
	from, to = peak, peak+1
	for from > 0 && busy(from-1) {
		from--
	}
	for to < len(hours) && busy(to) {
		to++
	}
	return from, to, true
}
