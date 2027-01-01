// Package notices holds what LiferCam is made with: every part that is not its
// own, the licence of each, its credit and the texts the licences ask to be
// carried. It is the one copy of them: the Open-source notices page shows it,
// the Docker image copies the texts, and THIRD-PARTY-NOTICES.md is written
// from it. Where each licence was read is in docs/licences.md.
//
// A new part gets a line here. A new Go module gets one by running
// `go run ./tools/gonotices`; after any change, write the list again with
// `go test ./internal/notices -update`.
package notices

import (
	"embed"
	"fmt"
	"strings"
)

//go:embed texts
var texts embed.FS

// LiferCam's own licence, its text under texts/ (a copy of LICENSE at the top
// of the repository, which a test compares), and where its source is. Section
// 13 of the AGPL asks a program that people use over a network to offer them
// its source, so the notices page links to it.
const (
	OwnLicence = "AGPL-3.0-only"
	OwnText    = "agpl-3.0.txt"
	SourceURL  = "https://github.com/chasem12345/LiferCam"
)

// GoModule is one module built into the programs (gomodules.go, generated).
type GoModule struct {
	Path, Version, Licence string
	Text                   string // under texts/
}

// Part is one thing that is not LiferCam's own.
type Part struct {
	Name    string
	Version string
	Use     string
	Licence string // SPDX id, or words where there is none
	Credit  string // who to name, and what was changed
	Source  string // where it comes from
	Texts   []string
}

// Group is the parts that reach a person the same way.
type Group struct {
	Title, About string
	Parts        []Part
}

// Text is one notice or licence file, "" when there is none of that name.
func Text(name string) string {
	b, err := texts.ReadFile("texts/" + name)
	if err != nil {
		return ""
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// about says what a Go module is for. One not named here is still listed.
var about = map[string]string{
	"Go":                               "The language's runtime and standard library",
	"golang.org/x/image":               "Resizing pictures",
	"golang.org/x/sys":                 "System calls, for the database",
	"modernc.org/sqlite":               "The database: SQLite, translated to Go",
	"modernc.org/libc":                 "The C library the database is translated against",
	"modernc.org/mathutil":             "Used by the database",
	"modernc.org/memory":               "Used by the database",
	"github.com/dustin/go-humanize":    "Used by the database",
	"github.com/google/uuid":           "Used by the database",
	"github.com/remyoudompheng/bigfft": "Used by the database",
}

// goParts is Go and its modules as parts.
func goParts() []Part {
	var out []Part
	for _, m := range GoModules {
		use := about[m.Path]
		if use == "" {
			use = "Go module"
		}
		source := "https://pkg.go.dev/" + m.Path + "@" + m.Version
		if m.Path == "Go" {
			source = "https://go.dev/LICENSE"
		}
		out = append(out, Part{Name: m.Path, Version: m.Version, Use: use, Licence: m.Licence,
			Credit: "The copyright lines are in the licence text.", Source: source, Texts: []string{m.Text}})
	}
	return out
}

// ORTVersion, DebianRelease and FFmpegVersion are what the Dockerfile takes.
const (
	ORTVersion    = "1.30.0"
	DebianRelease = "trixie"
	FFmpegVersion = "7.1.6"
)

const apache = "apache-2.0.txt"

// Groups is every part, grouped by how it reaches a person.
func Groups() []Group {
	program := append(goParts(),
		Part{Name: "SQLite", Version: "3.54.1", Use: "The database itself, inside modernc.org/sqlite",
			Licence: "Public domain", Credit: "No credit is required. Its statement is with modernc.org/sqlite above.",
			Source: "https://sqlite.org/copyright.html"},
		Part{Name: "musl libc, go-netdb and nixpkgs material", Use: "Code carried inside modernc.org/libc", Licence: "MIT",
			Credit: "Rich Felker and others (musl), and the authors named in the text with modernc.org/libc above.",
			Source: "https://musl.libc.org/"},
		Part{Name: "AVONET", Version: "v7", Use: "Diet, habitat and migration on a bird's page", Licence: "CC-BY-4.0",
			Credit: "Tobias et al. (2022). Modified: three columns, as letters.",
			Source: "https://doi.org/10.6084/m9.figshare.16586228.v7", Texts: []string{"avonet-NOTICE.txt"}},
		Part{Name: "Natural Earth", Version: "5.1.2", Use: "The middle of each country and state, for sunrise and sunset", Licence: "Public domain",
			Credit: "No credit is required. Modified: one point for each area.",
			Source: "https://www.naturalearthdata.com/about/terms-of-use/", Texts: []string{"natural-earth-NOTICE.txt"}},
		Part{Name: "NOAA Solar Calculator equations", Use: "Sunrise and sunset", Licence: "Public domain (United States government)",
			Credit: "NOAA Global Monitoring Laboratory. NOAA does not endorse LiferCam.",
			Source: "https://gml.noaa.gov/grad/solcalc/calcdetails.html"},
	)
	return []Group{
		{Title: "In the program", About: "Built into LiferCam itself.", Parts: program},
		{Title: "In the models folder", About: "Model and data files that LiferCam reads. They are not inside the program.", Parts: []Part{
			{Name: "YOLOX-S", Version: "0.1.1rc0", Use: "Finds birds in the picture", Licence: "Apache-2.0",
				Credit: "Megvii, Base Detection. Not modified. Trained on COCO.",
				Source: "https://github.com/Megvii-BaseDetection/YOLOX", Texts: []string{"yolox-NOTICE.txt", apache}},
			{Name: "BioCLIP 2", Version: "2957b322", Use: "Names a bird from its picture", Licence: "MIT",
				Credit: "Imageomics Institute and others. Modified: converted to ONNX and to 8 bits.",
				Source: "https://huggingface.co/imageomics/bioclip-2", Texts: []string{"bioclip2-NOTICE.txt", "bioclip2-LICENSE.txt"}},
			{Name: "Perch 2.0", Version: "perch_v2_cpu 1", Use: "Names a bird from its sound (optional)", Licence: "Apache-2.0",
				Credit: "Copyright 2025 Google, LLC. Modified: converted to ONNX, split and pruned.",
				Source: "https://www.kaggle.com/models/google/bird-vocalization-classifier", Texts: []string{"perch-NOTICE.txt", apache}},
			{Name: "AviList", Version: "v2026", Use: "Bird names and species ids", Licence: "CC-BY-4.0",
				Credit: "AviList Core Team (2026). Modified: a few columns, in another format.",
				Source: "https://doi.org/10.2173/avilist.v2026", Texts: []string{"avilist-NOTICE.txt"}},
			{Name: "eBird Observation Dataset, through GBIF", Version: "accessed 2026-11-27", Use: "Which birds are likely in your state this month", Licence: "CC-BY-4.0",
				Credit: "Cornell Lab of Ornithology and the authors named in the notice. Modified: species counts only.",
				Source: "https://doi.org/10.15468/aomfnb", Texts: []string{"place-lists-NOTICE.txt"}},
		}},
		{Title: "In the Docker image", About: "Added when LiferCam is run as a container.", Parts: []Part{
			{Name: "ONNX Runtime", Version: ORTVersion, Use: "Runs the models", Licence: "MIT",
				Credit: "Copyright (c) Microsoft Corporation. Not modified. Its own third-party notices are included.",
				Source: "https://github.com/microsoft/onnxruntime",
				Texts:  []string{"onnxruntime-NOTICE.txt", "onnxruntime-LICENSE.txt", "onnxruntime-ThirdPartyNotices.txt"}},
			{Name: "FFmpeg", Version: FFmpegVersion, Use: "Reads the cameras and makes clips, as a separate program", Licence: "LGPL-2.1-or-later",
				Credit: "The FFmpeg developers. Not modified. Based in part on the work of the Independent JPEG Group.",
				Source: "https://ffmpeg.org/releases/ffmpeg-" + FFmpegVersion + ".tar.xz", Texts: []string{"ffmpeg-NOTICE.txt", "ffmpeg-LGPL-2.1.txt"}},
			{Name: "ALSA library (alsa-lib)", Use: "Lets FFmpeg record from a USB microphone", Licence: "LGPL-2.1-or-later",
				Credit: "Jaroslav Kysela, Abramo Bagnara and the ALSA developers. Not modified; Debian's package.",
				Source: "https://sources.debian.org/src/alsa-lib/", Texts: []string{"ffmpeg-LGPL-2.1.txt"}},
			{Name: "Debian", Version: DebianRelease, Use: "The system under the container", Licence: "Each package's own",
				Credit: "The Debian project and the authors of each package.", Source: "https://www.debian.org/", Texts: []string{"debian-NOTICE.txt"}},
		}},
		{Title: "Fetched while it runs", About: "Not shipped. A box fetches these from the sites when a bird's page is opened, unless that is turned off.", Parts: []Part{
			{Name: "Wikipedia text", Use: "A short text about a bird", Licence: "CC-BY-SA-4.0",
				Credit: "Wikipedia's contributors, linked under each text.", Source: "https://www.wikipedia.org/", Texts: []string{"species-info-NOTICE.txt"}},
			{Name: "iNaturalist photos", Use: "Reference photos of a bird", Licence: "CC0-1.0, CC-BY-4.0 or CC-BY-SA-4.0",
				Credit: "Each photographer, credited under the photo.", Source: "https://www.inaturalist.org/", Texts: []string{"species-info-NOTICE.txt"}},
		}},
		{Title: "Used to test LiferCam", About: "Not part of LiferCam and not shipped with it.", Parts: []Part{
			{Name: "MediaMTX", Use: "A test camera stream", Licence: "MIT", Source: "https://github.com/bluenviron/mediamtx"},
			{Name: "Eclipse Mosquitto", Use: "A test MQTT broker", Licence: "EPL-2.0 OR BSD-3-Clause", Source: "https://github.com/eclipse-mosquitto/mosquitto"},
			{Name: "Home Assistant", Use: "Tests of the Home Assistant link", Licence: "Apache-2.0", Source: "https://github.com/home-assistant/core"},
		}},
	}
}

// Parts is every part, in the order of Groups.
func Parts() []Part {
	var out []Part
	for _, g := range Groups() {
		out = append(out, g.Parts...)
	}
	return out
}

// Markdown is THIRD-PARTY-NOTICES.md.
func Markdown() string {
	var b strings.Builder
	b.WriteString("# Third-party notices\n\n" +
		"What LiferCam is made with that is not its own. The licence and notice texts are\n" +
		"in `texts/` beside this file (in the Docker image, in `/usr/share/doc/lifercam/`)\n" +
		"and on the program's own **Open-source notices** page (`/notices`).\n\n" +
		"Written by `go test ./internal/notices -update`. Do not edit by hand.\n")
	for _, g := range Groups() {
		fmt.Fprintf(&b, "\n## %s\n\n%s\n\n| Part | Version | Used for | Licence | Credit | Texts |\n|---|---|---|---|---|---|\n", g.Title, g.About)
		for _, p := range g.Parts {
			var files []string
			for _, t := range p.Texts {
				files = append(files, "`"+t+"`")
			}
			fmt.Fprintf(&b, "| [%s](%s) | %s | %s | %s | %s | %s |\n", p.Name, p.Source, p.Version, p.Use, p.Licence, p.Credit, strings.Join(files, ", "))
		}
	}
	return b.String()
}
