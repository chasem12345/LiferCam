package homeassistant

// What the alert blueprint (docs/blueprints/lifercam_alert.yaml) needs from the
// box: the "earlier" list on each event.

import (
	"encoding/json"
	"time"
)

// An automation made from the blueprint keeps a quiet time for each species.
// Home Assistant gives an automation nowhere to remember that without helpers
// made by hand, so each event says what was sent of its species before it, and
// the blueprint works out from that which of those it would have alerted on.
//
// The list starts again at midnight, so that where it starts does not move
// while birds are about, and it is kept in memory only: after LiferCam starts
// again the next alert may come early.

// earlierMax keeps an event's attributes well under the 16 kB Home Assistant
// records.
const earlierMax = 250

type past struct {
	at           time.Time
	kind, camera string
}

// sinceMidnight drops what was sent before the day of now.
func sinceMidnight(list []past, now time.Time, loc *time.Location) []past {
	y, m, d := now.In(loc).Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, loc)
	for len(list) > 0 && list[0].at.Before(midnight) {
		list = list[1:]
	}
	return list
}

// earlier is the species' events of today, oldest first, each as
// [seconds ago, event type, camera]. Only the sending goroutine calls it.
func (b *Bridge) earlier(species string, now time.Time) [][]any {
	b.sent[species] = sinceMidnight(b.sent[species], now, b.o.Loc)
	out := [][]any{}
	for _, p := range b.sent[species] {
		out = append(out, []any{max(0, int(now.Sub(p.at)/time.Second)), p.kind, p.camera})
	}
	return out
}

// remember notes an event that was sent. Only the sending goroutine calls it.
func (b *Bridge) remember(species string, p past) {
	list := append(sinceMidnight(b.sent[species], p.at, b.o.Loc), p)
	if len(list) > earlierMax {
		list = list[len(list)-earlierMax:]
	}
	b.sent[species] = list
}

// fields is a JSON object this package wrote, as a map to add to.
func fields(raw []byte) map[string]any {
	m := map[string]any{}
	json.Unmarshal(raw, &m) //nolint:errcheck // it is what marshal just wrote
	return m
}
