package cache_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/cache"
	"github.com/bernardoforcillo/amaro/routers"
)

// ExampleCachePage caches a GET route for a minute: the second request is
// answered from the cache without running the handler.
func ExampleCachePage() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	store := cache.NewMemoryCache()

	calls := 0
	app.GET("/report", func(c *amaro.Context) error {
		calls++
		return c.String(http.StatusOK, fmt.Sprintf("report #%d", calls))
	}, cache.CachePage(store, time.Minute))

	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/report", nil))
		fmt.Printf("%s (X-Cache=%q)\n", w.Body.String(), w.Header().Get("X-Cache"))
	}
	fmt.Println("handler calls:", calls)
	// Output:
	// report #1 (X-Cache="")
	// report #1 (X-Cache="HIT")
	// handler calls: 1
}

// ExampleMemoryCache shows the [cache.Cache] operations on the in-memory
// store.
func ExampleMemoryCache() {
	c := cache.NewMemoryCache()

	c.Set("greeting", "hello", 0) // no expiry
	if v, ok := c.Get("greeting"); ok {
		fmt.Println(v)
	}

	c.Delete("greeting")
	_, ok := c.Get("greeting")
	fmt.Println("found after delete:", ok)
	// Output:
	// hello
	// found after delete: false
}
