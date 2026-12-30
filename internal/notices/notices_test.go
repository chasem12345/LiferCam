package notices

import (
	"flag"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"lifercam/internal/birdid"
)

var update = flag.Bool("update", false, "write THIRD-PARTY-NOTICES.md again")

// Every module the shipped programs are built from has an entry at the version
// in use: adding or moving one without running tools/gonotices fails here.
func TestEveryModuleInTheProgramsHasANotice(t *testing.T) {
	cmd := exec.Command("go", "list", "-deps", "-f",
		"{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{end}}{{end}}", "../../cmd/lifercam", "../../cmd/lcplaces")
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, m := range GoModules {
		listed[m.Path+" "+m.Version] = true
	}
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		n++
		if !listed[line] {
			t.Errorf("no notice for %s: run go run ./tools/gonotices", line)
		}
	}
	if n == 0 {
		t.Fatal("go list named no module")
	}
}

// The licence the program shows for itself is the repository's LICENSE.
func TestTheOwnLicenceIsTheRepositorys(t *testing.T) {
	b, err := os.ReadFile("../../LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	if got := Text(OwnText); got != strings.ReplaceAll(string(b), "\r\n", "\n") {
		t.Errorf("texts/%s differs from LICENSE: copy LICENSE over it", OwnText)
	}
	if !strings.Contains(Text(OwnText), "GNU AFFERO GENERAL PUBLIC LICENSE") {
		t.Error("the own licence is not the AGPL")
	}
}

func TestEveryPartHasItsTexts(t *testing.T) {
	used := map[string]bool{OwnText: true}
	seen := map[string]bool{}
	for _, p := range Parts() {
		if p.Name == "" || p.Use == "" || p.Licence == "" || !strings.HasPrefix(p.Source, "https://") {
			t.Errorf("an incomplete part: %+v", p)
		}
		if seen[p.Name] {
			t.Errorf("%s is listed twice", p.Name)
		}
		seen[p.Name] = true
		for _, name := range p.Texts {
			used[name] = true
			if len(Text(name)) < 100 {
				t.Errorf("%s: no text %s", p.Name, name)
			}
		}
	}
	err := fs.WalkDir(texts, "texts", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !used[strings.TrimPrefix(path, "texts/")] {
			t.Errorf("%s belongs to no part", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestTheVersionsAreTheDockerfiles(t *testing.T) {
	b, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	for what, want := range map[string]string{
		`ARG ORT_VERSION=(\S+)`:    ORTVersion,
		`ARG GO_VERSION=(\S+)`:     GoModules[0].Version,
		`ARG FFMPEG_VERSION=(\S+)`: FFmpegVersion,
		`FROM debian:(\w+)-`:       DebianRelease,
	} {
		m := regexp.MustCompile(what).FindSubmatch(b)
		if m == nil || string(m[1]) != want {
			t.Errorf("%s: the Dockerfile has %q, the notices %q", what, m, want)
		}
	}
}

// The notice of the place lists carries the citation the packer falls back to,
// word for word.
func TestTheCitationIsThePlaceCredits(t *testing.T) {
	_, rest, ok := strings.Cut(birdid.PlaceDataCredit.Counts, "Those counts come from one dataset: ")
	cite, _, ok2 := strings.Cut(rest, " We hold only")
	if !ok || !ok2 {
		t.Fatal("the credit's words have changed")
	}
	if !strings.Contains(Text("place-lists-NOTICE.txt"), cite) {
		t.Error("place-lists-NOTICE.txt does not carry the citation")
	}
}

func TestTheListIsUpToDate(t *testing.T) {
	const file = "THIRD-PARTY-NOTICES.md"
	if *update {
		if err := os.WriteFile(file, []byte(Markdown()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(got), "\r\n", "\n") != Markdown() {
		t.Errorf("%s is out of date: run go test ./internal/notices -update", file)
	}
}
