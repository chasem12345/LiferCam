package web

import (
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"lifercam/internal/notices"
	"lifercam/internal/store"
)

func TestTheNoticesPageNamesEveryPartAndCarriesTheTexts(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	srv := httptest.NewServer((&Server{Store: db, Names: names}).Handler())
	t.Cleanup(srv.Close)

	code, body := get(t, srv, "/notices")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if strings.Contains(body, "the page could not be finished") || !strings.HasSuffix(strings.TrimSpace(body), "</html>") {
		t.Fatal("the page was cut short")
	}
	for _, p := range notices.Parts() {
		if !strings.Contains(body, "<b>"+html.EscapeString(p.Name)+"</b>") {
			t.Errorf("%s is not on the page", p.Name)
		}
	}
	for _, m := range notices.GoModules {
		if !strings.Contains(body, "<b>"+m.Path+"</b>") {
			t.Errorf("module %s is not on the page", m.Path)
		}
	}
	// Words from the texts themselves, packed into the program.
	for _, want := range []string{"TERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION",
		"Copyright (c) Microsoft Corporation", "Copyright (c) 2023-2026 Imageomics Institute",
		"Redistributions in binary form must reproduce", "Imani J, Audette C",
		"GNU AFFERO GENERAL PUBLIC LICENSE", `href="` + notices.SourceURL + `"`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q on the page", want)
		}
	}
}

func TestSettingsLinksToTheNotices(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	srv := httptest.NewServer((&Server{Store: db, Setup: emptySetup{}}).Handler())
	t.Cleanup(srv.Close)
	_, body := get(t, srv, "/settings")
	want(t, "settings", body, `href="/notices">Open-source notices</a>`)
}
