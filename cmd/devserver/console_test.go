package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestConsoleServesTheShellWithAndWithoutTheSlash(t *testing.T) {
	ui := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("console")) })
	r := chi.NewRouter()
	mountConsole(r, ui)
	for _, path := range []string{"/dashboard", "/dashboard/", "/dashboard/assets/index.js"} {
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
		if rr.Code != http.StatusOK || rr.Body.String() != "console" {
			t.Errorf("GET %s = %d %q, want the console", path, rr.Code, rr.Body.String())
		}
	}
}
