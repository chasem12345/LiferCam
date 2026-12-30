package main

import (
	"log/slog"
	"path/filepath"

	"lifercam/internal/box"
	"lifercam/internal/live"
	"lifercam/internal/setup"
)

// newLive is the live view of a running box: the cameras as the settings list
// them now, how the box says each is doing, and its newest pictures.
func newLive(data string, sup *setup.Setup, bx *box.Box, log *slog.Logger) *live.Hub {
	return live.New(live.Options{
		Dir:     filepath.Join(data, "live"),
		Cameras: sup.Cameras,
		State: func(camera string) string {
			for _, h := range bx.Health() {
				if h.Name == camera {
					return h.State
				}
			}
			return ""
		},
		Picture: bx.Still,
		Log:     log,
	})
}
