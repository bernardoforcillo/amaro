package site_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing/fstest"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/site"
	"github.com/bernardoforcillo/amaro/routers"
)

// ExampleLoad reads site-manifest.json from a build. An in-memory file
// system stands in for the embedded build output.
func ExampleLoad() {
	build := fstest.MapFS{
		site.ManifestFile: {Data: []byte(`{
			"version": 2,
			"origin": "https://example.com",
			"generatedAt": "2026-12-25T10:00:00Z",
			"routes": [{"path": "/", "file": "index.html", "kind": "static", "index": true}]
		}`)},
	}
	m, err := site.Load(build)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(m.Origin, len(m.Routes))
	// Output: https://example.com 1
}

func ExampleNormalizePath() {
	fmt.Println(site.NormalizePath("/a//b/", "never"))
	fmt.Println(site.NormalizePath("/a", "always"))
	// Output:
	// /a/b
	// /a/
}

// Example serves a build next to an API. In a real app the build is usually an
// embed.FS narrowed with fs.Sub; an in-memory file system stands in here.
func Example() {
	build := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><head></head><h1>Home</h1>")},
		"site-manifest.json": {Data: []byte(`{
			"version": 2,
			"origin": "https://example.com",
			"generatedAt": "2026-12-25T10:00:00Z",
			"routes": [{"path": "/", "file": "index.html", "kind": "static", "index": true}]
		}`)},
	}

	m, err := site.Load(build) // reads and validates site-manifest.json
	if err != nil {
		fmt.Println(err)
		return
	}
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	if err := site.Register(app, m, build, site.Options{HSTS: "max-age=31536000"}); err != nil {
		fmt.Println(err)
		return
	}

	for _, path := range []string{"/", "/index/", "/missing"} {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		fmt.Printf("%-8s %d %q\n", path, w.Code, w.Header().Get("Location"))
	}
	// Output:
	// /        200 ""
	// /index/  301 "/index"
	// /missing 404 ""
}

// ExampleRegister turns on the health check, HSTS and the https redirect. The
// manifest's redirects apply, and only GET and HEAD are served.
func ExampleRegister() {
	build := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><head></head><h1>Home</h1>")},
		"site-manifest.json": {Data: []byte(`{
			"version": 2,
			"origin": "https://example.com",
			"generatedAt": "2026-12-25T10:00:00Z",
			"routes": [{"path": "/", "file": "index.html", "kind": "static", "index": true}],
			"redirects": [{"from": "/home", "to": "/"}]
		}`)},
	}

	m, err := site.Load(build)
	if err != nil {
		fmt.Println(err)
		return
	}
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	err = site.Register(app, m, build, site.Options{
		HSTS:       "max-age=31536000",
		HealthPath: "/healthz",
		ForceHTTPS: true, // behind a proxy that sets X-Forwarded-Proto
	})
	if err != nil {
		fmt.Println(err)
		return
	}

	for _, r := range []struct{ method, path, proto string }{
		{http.MethodGet, "/healthz", ""},
		{http.MethodGet, "/home?utm=x", "https"},
		{http.MethodGet, "/", "http"},
		{http.MethodPost, "/", "https"},
	} {
		req := httptest.NewRequest(r.method, r.path, nil)
		if r.proto != "" {
			req.Header.Set("X-Forwarded-Proto", r.proto)
		}
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		fmt.Printf("%-4s %-11s %d %q\n", r.method, r.path, w.Code, w.Header().Get("Location"))
	}
	// Output:
	// GET  /healthz    200 ""
	// GET  /home?utm=x 301 "/?utm=x"
	// GET  /           301 "https://example.com/"
	// POST /           405 ""
}
