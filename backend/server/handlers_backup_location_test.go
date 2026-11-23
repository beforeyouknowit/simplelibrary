// Tests for the tus upload endpoint's Location-header rewrite — internal to
// the server package so it can reach the unexported handler.
package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// TestTusCreateLocationIsRelative pins the dev-proxy fix: the create
// response's Location must be a path the browser resolves against its own
// origin. An absolute URL built from the Host the server receives would
// point at the server's internal address behind any proxy that forwards a
// different Host (the Vite dev proxy), and the browser would block the
// cross-origin transfer.
func TestTusCreateLocationIsRelative(t *testing.T) {
	uploadDir, err := os.MkdirTemp("", "tus-location-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(uploadDir)

	handler, err := newTusUploadHandler(uploadDir)
	if err != nil {
		t.Fatalf("newTusUploadHandler: %v", err)
	}
	mux := http.NewServeMux()
	mux.Handle(backupUploadBase+"/", http.StripPrefix(backupUploadBase+"/", handler))
	mux.Handle(backupUploadBase, http.StripPrefix(backupUploadBase, handler))
	ts := httptest.NewServer(mux)
	defer ts.Close()

	doCreate := func(host string) string {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, ts.URL+backupUploadBase+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		req.Header.Set("Tus-Resumable", "1.0.0")
		req.Header.Set("Upload-Length", "5")
		req.Header.Set("Upload-Metadata", "filename "+"ZmFrZQ==")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("create status = %d, want 201", res.StatusCode)
		}
		return res.Header.Get("Location")
	}

	// Same Host as the request → rewritten to a path.
	if loc := doCreate(ts.URL[len("http://"):]); !strings.HasPrefix(loc, "/") {
		t.Errorf("same-host Location = %q, want a path (relative)", loc)
	}
	if loc := doCreate(ts.URL[len("http://"):]); !strings.Contains(loc, backupUploadBase+"/") {
		t.Errorf("relative Location = %q, want it to keep the %s base path", loc, backupUploadBase)
	}
}

// TestRelativeLocationHandlerCoversFlushPaths exercises both flush routes of
// the rewriting writer (explicit WriteHeader, and the implicit flush on the
// first Write) with a synthetic inner handler.
func TestRelativeLocationHandlerCoversFlushPaths(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://example.com/base/abc")
		if r.URL.Query().Get("body") == "1" {
			w.Write([]byte("x")) // implicit flush on Write
		} else {
			w.WriteHeader(201) // explicit flush
		}
	})

	for _, body := range []string{"0", "1"} {
		req := httptest.NewRequest(http.MethodPost, "http://example.com/base?body="+body, nil)
		res := httptest.NewRecorder()
		relativeLocationHandler(inner).ServeHTTP(res, req)
		if loc := res.Header().Get("Location"); loc != "/base/abc" {
			t.Errorf("body=%s: Location = %q, want /base/abc", body, loc)
		}
	}

	// A Location for a different public host is left untouched.
	different := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "https://public.example.com/base/abc")
		w.WriteHeader(201)
	})
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:1234/base", nil)
	res := httptest.NewRecorder()
	relativeLocationHandler(different).ServeHTTP(res, req)
	if loc := res.Header().Get("Location"); loc != "https://public.example.com/base/abc" {
		t.Errorf("different-host Location = %q, want the original absolute URL", loc)
	}
}
