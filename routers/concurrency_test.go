package routers_test

import (
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/routers"
)

func TestRouterConcurrency(t *testing.T) {
	router := routers.NewTrieRouter()

	// Pre-populate some routes
	router.Add(http.MethodGet, "/", func(c *amaro.Context) error { return nil })

	var wg sync.WaitGroup
	start := make(chan struct{})

	// Writers: Add routes concurrently
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			path := fmt.Sprintf("/route-%d", i)
			router.Add(http.MethodGet, path, func(c *amaro.Context) error { return nil })
		}(i)
	}

	// Readers: Find routes concurrently
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			// Randomly check root or non-existent
			_, _ = router.Find(http.MethodGet, "/", nil)
			_, _ = router.Find(http.MethodGet, "/non-existent", nil)
		}()
	}

	close(start)
	wg.Wait()

	// Verify routes were added
	routes := router.Routes()
	if len(routes) != 11 { // 1 initial + 10 added
		t.Errorf("Expected 11 routes, got %d", len(routes))
	}
}

func TestRouterMiddlewareConcurrency(t *testing.T) {
	router := routers.NewTrieRouter()

	var wg sync.WaitGroup

	// Add middleware concurrently while adding routes
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			router.Use(func(next amaro.Handler) amaro.Handler { return next })
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			path := fmt.Sprintf("/dynamic-%d", i)
			router.Add(http.MethodGet, path, func(c *amaro.Context) error { return nil })
		}
	}()

	wg.Wait()
}

// A failed Add must not leave a half-built route visible to Find.
func TestRouterFailedAddIsAtomic(t *testing.T) {
	router := routers.NewTrieRouter()
	h := func(c *amaro.Context) error { return nil }
	if err := router.Add(http.MethodGet, "/users/:id", h); err != nil {
		t.Fatal(err)
	}
	if err := router.Add(http.MethodGet, "/users/:name/posts", h); err == nil {
		t.Fatal("expected param name conflict")
	}
	if got := len(router.Routes()); got != 1 {
		t.Fatalf("expected 1 route after failed Add, got %d", got)
	}
	ctx := amaro.NewContext(nil, nil)
	if _, err := router.Find(http.MethodGet, "/users/42", ctx); err != nil {
		t.Fatalf("existing route broken by failed Add: %v", err)
	}
	if ctx.PathParam("id") != "42" {
		t.Fatalf("expected id=42, got %q", ctx.PathParam("id"))
	}
}
