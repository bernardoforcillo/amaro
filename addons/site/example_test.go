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
