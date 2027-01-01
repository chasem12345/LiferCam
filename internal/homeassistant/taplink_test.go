package homeassistant

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	blueprint = "../../lifercam_proxy/lifercam_alert.yaml"
	fillLine  = `default: "" # LiferCam Proxy fills this line in`
)

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n") // a checkout may have turned the line endings
}

func TestTheBlueprintOpensAPageOnATap(t *testing.T) {
	text := readText(t, blueprint)
	for _, want := range []string{"    tap_opens:\n      name: Tap opens\n", "tap_opens: !input tap_opens",
		"clickAction=tap, url=tap", "attributes.path", "attributes.visit_url"} {
		if !strings.Contains(text, want) {
			t.Errorf("the blueprint has no %q", want)
		}
	}
	if n := strings.Count(text, fillLine); n != 1 {
		t.Errorf("%d lines for the app to fill in", n)
	}
}

// The fill step of the app's run.sh, run with a stand-in for the Supervisor.
func TestTheProxyAppFillsInItsOwnPage(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("no jq")
	}
	fill := regexp.MustCompile(`(?ms)^fill_blueprint\(\) \{$.*?^\}$`).FindString(readText(t, "../../lifercam_proxy/run.sh"))
	if fill == "" {
		t.Fatal("run.sh has no fill_blueprint")
	}
	src := readText(t, blueprint)
	for name, c := range map[string]struct{ answer, slug string }{
		"the slug":        {`echo '{"result":"ok","data":{"slug":"a49d7e44_lifercam_proxy"}}'`, "a49d7e44_lifercam_proxy"},
		"no answer":       {`exit 22`, ""},
		"no slug":         {`echo '{"result":"ok","data":{}}'`, ""},
		"not JSON":        {`echo nonsense`, ""},
		"YAML in it":      {`echo '{"data":{"slug":"a\" #"}}'`, ""},
		"two lines of it": {`echo '{"data":{"slug":"a\nb"}}'`, ""},
		"a sed mark":      {`echo '{"data":{"slug":"a|b"}}'`, ""},
	} {
		dir := t.TempDir()
		in, out, asked := filepath.Join(dir, "in.yaml"), filepath.Join(dir, "out.yaml"), filepath.Join(dir, "asked")
		// The stand-in keeps what it was given: the token is not to be in it.
		curl := "#!/bin/sh\necho \"$*\" > '" + asked + "'\ncat >> '" + asked + "'\n" + c.answer + "\n"
		for file, text := range map[string]string{in: src, filepath.Join(dir, "curl"): curl} {
			if err := os.WriteFile(file, []byte(text), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command(sh, "-c", "set -u\n"+fill+"\nfill_blueprint \"$1\" \"$2\"", "sh", in, out)
		cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"), "SUPERVISOR_TOKEN=s3cret")
		said, err := cmd.CombinedOutput()
		if (err == nil) != (c.slug != "") {
			t.Errorf("%s: %v %s", name, err, said)
			continue
		}
		args, rest, _ := strings.Cut(readText(t, asked), "\n")
		if strings.Contains(args, "s3cret") || !strings.Contains(args, "http://supervisor/addons/self/info") || rest != "Authorization: Bearer s3cret\n" {
			t.Errorf("%s: asked with %q and %q", name, args, rest)
		}
		if c.slug != "" {
			want := strings.Replace(src, fillLine, `default: "/app/`+c.slug+`"`, 1)
			if got := readText(t, out); got != want {
				t.Errorf("%s: the copy differs by more, or less, than the filled line", name)
			}
		}
	}
}
