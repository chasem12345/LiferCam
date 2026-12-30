package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPickIgnoresUnknownFields(t *testing.T) {
	cfg := `{"cameras":[{"name":"feeder","url":"rtsp://u:pw@h/x","fps":5},{"name":"yard","url":"rtsp://h/y"}],"other":{"a":1}}`
	url, err := pick([]byte(cfg), "feeder")
	if err != nil || url != "rtsp://u:pw@h/x" {
		t.Fatalf("got %q, %v", url, err)
	}
	_, err = pick([]byte(cfg), "nope")
	if err == nil || !strings.Contains(err.Error(), "feeder, yard") {
		t.Fatalf("want an error listing the cameras, got %v", err)
	}
	if strings.Contains(err.Error(), "pw") {
		t.Fatal("password in error")
	}
	if _, err := pick([]byte("{"), "x"); err == nil {
		t.Fatal("bad JSON accepted")
	}
}

func TestExpand(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home folder")
	}
	if got, want := expand("~/a/b"), filepath.Join(home, "a", "b"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := expand("/x/~/y"); got != "/x/~/y" {
		t.Fatalf("got %q", got)
	}
}
