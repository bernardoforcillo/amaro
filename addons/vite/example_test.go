package vite_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing/fstest"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/vite"
	"github.com/bernardoforcillo/amaro/routers"
)

// ExampleRegister serves a Vite build next to an API. In a real app Dist is
// the embedded `vite build` output (see the package documentation); an
// in-memory file system stands in for it here.
func ExampleRegister() {
	build := fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><div id=root></div>")},
		"assets/index-B1x2.js": {Data: []byte("console.log('app')")},
	}

	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/api/hello", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "hello from the API")
	})
	if err := vite.Register(app, vite.Config{Dist: build}); err != nil {
		fmt.Println(err)
		return
	}

	for _, path := range []string{
		"/api/hello",            // an API route wins over the frontend
		"/",                     // the app shell
		"/users/42",             // a client-side route: also the app shell
		"/assets/index-B1x2.js", // a hashed asset, cached for a year
		"/assets/missing.js",    // a missing file: a real 404
	} {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		fmt.Printf("%-22s %d %q\n", path, w.Code, w.Header().Get("Cache-Control"))
	}
	// Output:
	// /api/hello             200 ""
	// /                      200 "no-cache"
	// /users/42              200 "no-cache"
	// /assets/index-B1x2.js  200 "public, max-age=31536000, immutable"
	// /assets/missing.js     404 ""
}
