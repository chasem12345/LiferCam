package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What is committed in internal/notices is what the tool makes now: a module
// added or moved to another version, or another Go, fails here until
// `go run ./tools/gonotices` is run again.
func TestTheCommittedGoNoticesAreUpToDate(t *testing.T) {
	mods, err := modules("../..")
	if err != nil {
		t.Fatal(err)
	}
	files, err := generate(mods)
	if err != nil {
		t.Fatal(err)
	}
	const out = "../../internal/notices"
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(name)))
		if err != nil {
			t.Errorf("%v: run go run ./tools/gonotices", err)
			continue
		}
		if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
			t.Errorf("%s is out of date: run go run ./tools/gonotices", name)
		}
	}
	kept, err := os.ReadDir(filepath.Join(out, "texts", "go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range kept {
		if _, ok := files["texts/go/"+e.Name()]; !ok {
			t.Errorf("texts/go/%s belongs to no module: run go run ./tools/gonotices", e.Name())
		}
	}
}

func TestEveryLicenceFileIsCarriedAndTheLicenceNamed(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := licenceOf(dir); err == nil {
		t.Error("a module with no licence file passed")
	}
	write("LICENSE", "Permission is hereby granted, free of\r\ncharge, to any person")
	write("LICENSE-3RD-PARTY.md", "musl")
	write("PATENTS", "a grant")
	write("LICENSE-LOGO", "a picture")
	write("README.md", "words")
	text, spdx, err := licenceOf(dir)
	if err != nil || spdx != "MIT" {
		t.Fatalf("%q, %v", spdx, err)
	}
	for _, want := range []string{"===== LICENSE =====", "musl", "a grant"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("no %q in %s", want, text)
		}
	}
	if s := string(text); strings.Contains(s, "a picture") || strings.Contains(s, "words") || strings.Contains(s, "\r") {
		t.Errorf("too much in %q", s)
	}
	write("LICENSE", "GNU General Public License version 3")
	if _, _, err := licenceOf(dir); err == nil {
		t.Error("an unknown licence passed")
	}
}

func TestClassify(t *testing.T) {
	const bsd = "Redistribution and use in source and binary forms, with or without modification, are permitted."
	for text, want := range map[string]string{
		bsd: "BSD-2-Clause",
		bsd + " Neither the name may be used to endorse or promote\nproducts": "BSD-3-Clause",
		bsd + " All advertising materials must say so.":                       "",
		"Apache License\n  Version 2.0, January 2004":                         "Apache-2.0",
		"Creative Commons NonCommercial":                                      "",
		"":                                                                    "",
	} {
		if got := classify(text); got != want {
			t.Errorf("classify(%q) = %q, want %q", text, got, want)
		}
	}
}
