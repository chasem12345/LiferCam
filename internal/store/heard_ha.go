package store

// What Home Assistant is told of birds heard (internal/homeassistant). All of
// it is about live runs, and each question is bounded or served by an index, as
// it is asked again every minute. Runs the owner marked "Not this bird" and
// held runs are left out, as on the pages.

import (
	"database/sql"
	"errors"
	"time"
)

// HeardBefore is when the species' newest run that started before t started;
// ok is false when it had never been heard by then.
func (s *Store) HeardBefore(species string, t time.Time) (start time.Time, ok bool, err error) {
	var n int64
	err = s.db.QueryRow(`SELECT start_ms FROM heard WHERE species=? AND start_ms<? AND not_bird_ms=0 AND held=0 AND run IN `+liveRuns+
		` ORDER BY start_ms DESC LIMIT 1`, species, ms(t)).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return fromMS(n), true, nil
}

// HeardUntil is when the species was last heard: the end of its newest run.
func (s *Store) HeardUntil(species string) (end time.Time, ok bool, err error) {
	var n int64
	err = s.db.QueryRow(`SELECT end_ms FROM heard WHERE species=? AND not_bird_ms=0 AND held=0 AND run IN `+liveRuns+
		` ORDER BY start_ms DESC LIMIT 1`, species).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return fromMS(n), true, nil
}

// NewestHeard lists the newest n runs of sound, newest first.
func (s *Store) NewestHeard(n int) ([]Heard, error) {
	rows, err := s.db.Query(`SELECT camera, species, start_ms, end_ms, p, windows FROM heard WHERE not_bird_ms=0 AND held=0 AND run IN `+liveRuns+
		` ORDER BY start_ms DESC, p DESC LIMIT ?`, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Heard
	for rows.Next() {
		var h Heard
		var start, end int64
		if err := rows.Scan(&h.Camera, &h.Species, &start, &end, &h.P, &h.Windows); err != nil {
			return nil, err
		}
		h.Start, h.End = fromMS(start), fromMS(end)
		out = append(out, h)
	}
	return out, rows.Err()
}
