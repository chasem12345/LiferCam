package main

import (
	"lifercam/internal/homeassistant"
	"lifercam/internal/sound"
	"lifercam/internal/store"
)

// hassHeard tells Home Assistant of each run of sound of a live run, once save
// has kept it. Telling never waits, so listening is not held up.
func hassHeard(hass *homeassistant.Bridge, run string, save func(string, []sound.Run) error) func(string, []sound.Run) error {
	return func(camera string, runs []sound.Run) error {
		if err := save(camera, runs); err != nil {
			return err
		}
		for _, r := range runs {
			// As saveHeard: without a time it was not kept. A held run is not
			// told of; when it is released it comes here again without the mark.
			if !r.Start.IsZero() && !r.Held {
				hass.Heard(run, store.Heard{Camera: camera, Species: r.ID, Start: r.Start, End: r.End, P: r.P})
			}
		}
		return nil
	}
}
