package main

import (
	"runtime/debug"
	"time"

	"lifercam/internal/web"
)

// version is the program's number: the same for every build of this line of
// the code. It is also what the program calls itself to the two sites that
// species pages are fetched from; the build below is never sent anywhere.
const version = "0.1"

// commit and committed say which state of the code this build was made from:
// the commit's id and its time (RFC 3339). The Dockerfile sets them with
// -ldflags -X. A plain `go build` inside the repo leaves them empty, and Go's
// own stamp is read in their place.
var commit, committed string

// build is what this copy was built from. All of it may be empty: a build made
// outside git knows no more than the version.
func build() web.Build {
	b := web.Build{Commit: commit}
	when := committed
	if b.Commit == "" {
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, s := range info.Settings {
				switch s.Key {
				case "vcs.revision":
					b.Commit = s.Value
				case "vcs.time":
					when = s.Value
				case "vcs.modified":
					b.Changed = s.Value == "true"
				}
			}
		}
	}
	if len(b.Commit) > 12 {
		b.Commit = b.Commit[:12]
	}
	if t, err := time.Parse(time.RFC3339, when); err == nil {
		b.Committed = t
	}
	return b
}
