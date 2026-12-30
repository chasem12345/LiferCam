package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTheHealthCheckAsksThisMachineWhateverThePageListensOn(t *testing.T) {
	for in, want := range map[string]string{
		"":               "127.0.0.1:8090",
		"0.0.0.0:8090":   "127.0.0.1:8090",
		":9000":          "127.0.0.1:9000",
		"[::]:8090":      "127.0.0.1:8090",
		"127.0.0.1:8091": "127.0.0.1:8091",
		"10.0.0.5:8090":  "10.0.0.5:8090",
	} {
		if got := healthAddress(in); got != want {
			t.Errorf("%q: asks %q, want %q", in, got, want)
		}
	}
}

func TestTheHealthCheckPassesOnlyWhenThePageAnswers(t *testing.T) {
	code := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/status.json" {
			t.Errorf("asked for %s", r.URL.Path)
		}
		w.WriteHeader(code)
	}))
	address := strings.TrimPrefix(srv.URL, "http://")
	if err := health(context.Background(), address); err != nil {
		t.Errorf("a page that answers: %v", err)
	}
	code = http.StatusInternalServerError
	if err := health(context.Background(), address); err == nil {
		t.Error("a page that answers 500 passed")
	}
	srv.Close()
	if err := health(context.Background(), address); err == nil {
		t.Error("no page at all passed")
	}
}
