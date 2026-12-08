package main

import (
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	if _, err := fs.Stat(dist, "frontend/dist/index.html"); err != nil {
		t.Skip("frontend not built: run `npm ci && npm run build` in frontend/")
	}
	app, err := newApp("")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app)
	t.Cleanup(srv.Close)
	return srv
}

func fetch(t *testing.T, req *http.Request) (*http.Response, string) {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func TestFrontendAndAPI(t *testing.T) {
	srv := newServer(t)

	// The app shell, with a strict CSP, on "/" and on client-side routes.
	var script string
	for _, path := range []string{"/", "/about"} {
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.Header.Set("Accept", "text/html") // a browser page load
		resp, body := fetch(t, req)
		if resp.StatusCode != 200 || !strings.Contains(body, `<div id="root">`) {
			t.Fatalf("%s: got %d %q", path, resp.StatusCode, body)
		}
		if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") {
			t.Errorf("%s: CSP = %q", path, csp)
		}
		m := regexp.MustCompile(`src="(/assets/[^"]+\.js)"`).FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("%s: no script tag in %q", path, body)
		}
		script = m[1]
	}

	// Hashed assets are cached for good.
	req, _ := http.NewRequest("GET", srv.URL+script, nil)
	resp, _ := fetch(t, req)
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		!strings.Contains(resp.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("%s: got %d cache=%q type=%q", script, resp.StatusCode,
			resp.Header.Get("Cache-Control"), resp.Header.Get("Content-Type"))
	}

	// The Connect API, called the way the frontend calls it.
	req, _ = http.NewRequest("POST", srv.URL+greetProcedure, strings.NewReader(`"amaro"`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, body := fetch(t, req)
	if resp.StatusCode != 200 || body != `"Hello, amaro!"` {
		t.Fatalf("greet: got %d %q", resp.StatusCode, body)
	}

	// Another site cannot call it from a browser.
	req.Body = io.NopCloser(strings.NewReader(`"amaro"`))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://evil.example")
	if resp, _ := fetch(t, req); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site greet: got %d, want 403", resp.StatusCode)
	}
}
