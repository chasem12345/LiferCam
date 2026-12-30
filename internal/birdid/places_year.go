package birdid

// The twelve month tables of one area, for the species page's chart of when a
// bird is around.

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// Year gives the month tables of an area, January first: the state's, or with
// state "" the country's own. A month the pack has no table for is nil. The
// file is read once, not once a month.
func (p *Places) Year(country, state string) ([12]*CountsTable, error) {
	var out [12]*CountsTable
	slot := 0 // the state's table of the month
	if state == "" {
		slot = 1 // the country's
	}
	want := map[int][]int{} // table number -> the months that take it
	found := false
	for month := 1; month <= 12; month++ {
		ref, ok := p.refs[placeKey{country, state, month}]
		if !ok {
			continue
		}
		found = true
		if n := ref.tables[slot]; n >= 0 {
			want[n] = append(want[n], month)
		}
	}
	if !found {
		return out, fmt.Errorf("birdid: %s is %w", shortText(firstNonEmpty(state, country)), ErrNotInPack)
	}
	if len(want) == 0 {
		return out, nil
	}
	r, err := openPackLines(p.path)
	if err != nil {
		return out, err
	}
	defer r.close()
	for {
		line, ok := r.next()
		if !ok {
			return out, r.damaged()
		}
		if bytes.HasPrefix(line, []byte("ids ")) {
			break
		}
	}
	ids := make([]string, p.species)
	for i := range ids {
		line, ok := r.next()
		if !ok {
			return out, r.damaged()
		}
		ids[i] = string(line)
	}
	for len(want) > 0 {
		head, ok := r.next()
		if !ok {
			return out, r.damaged()
		}
		f := strings.Fields(string(head))
		data, ok := r.next()
		if !ok {
			return out, r.damaged() // including "end" before everything was found
		}
		if len(f) != 6 || f[0] != "T" {
			continue
		}
		num, err := strconv.Atoi(f[1])
		if err != nil {
			return out, r.damagedHere()
		}
		months, wanted := want[num]
		if !wanted {
			continue
		}
		t, err := decodeTable(f, data, ids)
		if err != nil {
			return out, r.damagedHere()
		}
		for _, m := range months {
			out[m-1] = t
		}
		delete(want, num)
	}
	return out, nil
}
