package web

import "time"

// Build says which state of the code a copy of the program was built from.
type Build struct {
	// Commit is the start of the commit's id, "" when the build does not know.
	Commit string `json:"commit"`
	// Committed is when that commit was made; zero when not known.
	Committed time.Time `json:"committed,omitzero"`
	// Changed says the code had changes that were in no commit.
	Changed bool `json:"changed,omitempty"`
}

// aboutLine is the line at the foot of Settings: the version, and the build
// when it is known. A person reads it out when something goes wrong, so it
// has to tell two builds of one version apart.
func aboutLine(version string, b Build) string {
	if version == "" {
		return ""
	}
	line := "LiferCam " + version
	if b.Commit == "" {
		return line
	}
	line += ", build " + b.Commit
	if !b.Committed.IsZero() {
		line += " of " + b.Committed.Local().Format("2 Jan 2006")
	}
	if b.Changed {
		line += ", with changes made after it"
	}
	return line
}
