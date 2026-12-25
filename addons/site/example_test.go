package site_test

import (
	"fmt"
	"testing/fstest"

	"github.com/bernardoforcillo/amaro/addons/site"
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
