package cache_test

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/cache"
	"github.com/bernardoforcillo/amaro/routers"
)

// serve runs req through app and returns the recorder.
func serve(app *amaro.App, req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	return w
}

func TestCachePageNeverCachesSetCookie(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	calls := 0
	app.GET("/login", func(c *amaro.Context) error {
		calls++
		c.SetCookie(&http.Cookie{Name: "sid", Value: fmt.Sprintf("secret-%d", calls)})
		return c.String(http.StatusOK, "hi")
	}, cache.CachePage(cache.NewMemoryCache(), time.Minute))

	serve(app, httptest.NewRequest(http.MethodGet, "/login", nil))
	w := serve(app, httptest.NewRequest(http.MethodGet, "/login", nil))
	if w.Header().Get("X-Cache") == "HIT" {
		t.Fatal("a response with Set-Cookie was cached")
	}
	if got := w.Header().Get("Set-Cookie"); got != "sid=secret-2" {
		t.Fatalf("second client got Set-Cookie %q, want its own cookie sid=secret-2", got)
	}
	if calls != 2 {
		t.Fatalf("handler calls = %d, want 2", calls)
	}
}

func TestCachePageNeverReplaysStoredSetCookie(t *testing.T) {
	// An entry written by an older version (or by hand) that contains
	// Set-Cookie must not hand the cookie to other clients.
	store := cache.NewMemoryCache()
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/page", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "fresh")
	}, cache.CachePage(store, time.Minute))

	serve(app, httptest.NewRequest(http.MethodGet, "/page", nil)) // fills the entry
	req := httptest.NewRequest(http.MethodGet, "/page", nil)
	key := cache.DefaultKeyGenerator(amaro.NewContext(nil, req))
	if _, ok := store.Get(key); !ok {
		t.Fatalf("no entry under %q", key)
	}
	poisoned := encodeForTest(t, cache.CachedResponse{
		StatusCode: http.StatusOK,
		Headers:    http.Header{"Set-Cookie": {"sid=victim"}, "Content-Type": {"text/plain"}},
		Body:       []byte("cached"),
	})
	store.Set(key, poisoned, time.Minute)

	w := serve(app, req)
	if w.Body.String() != "cached" {
		t.Fatalf("body = %q, want the cached one", w.Body.String())
	}
	if got := w.Header().Get("Set-Cookie"); got != "" {
		t.Fatalf("replayed Set-Cookie %q", got)
	}
}

func encodeForTest(t *testing.T, r cache.CachedResponse) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(r); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCachePageSkipsPrivateAndNoStore(t *testing.T) {
	for _, cc := range []string{"private", "no-store", "max-age=60, Private", "No-Store"} {
		app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
		calls := 0
		app.GET("/p", func(c *amaro.Context) error {
			calls++
			c.SetHeader("Cache-Control", cc)
			return c.String(http.StatusOK, "x")
		}, cache.CachePage(cache.NewMemoryCache(), time.Minute))
		serve(app, httptest.NewRequest(http.MethodGet, "/p", nil))
		serve(app, httptest.NewRequest(http.MethodGet, "/p", nil))
		if calls != 2 {
			t.Errorf("Cache-Control %q: handler calls = %d, want 2 (not cached)", cc, calls)
		}
	}
}

func TestCachePageBypassesCredentialedRequests(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/me", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "user="+c.GetHeader("Authorization")+c.GetHeader("Cookie"))
	}, cache.CachePage(cache.NewMemoryCache(), time.Minute))

	for _, h := range []string{"Authorization", "Cookie"} {
		alice := httptest.NewRequest(http.MethodGet, "/me", nil)
		alice.Header.Set(h, "alice")
		serve(app, alice)

		bob := httptest.NewRequest(http.MethodGet, "/me", nil)
		bob.Header.Set(h, "bob")
		w := serve(app, bob)
		if w.Body.String() != "user=bob" {
			t.Fatalf("%s: bob got %q", h, w.Body.String())
		}

		anon := serve(app, httptest.NewRequest(http.MethodGet, "/me", nil))
		if strings.Contains(anon.Body.String(), "alice") || strings.Contains(anon.Body.String(), "bob") {
			t.Fatalf("%s: anonymous client got a credentialed response %q", h, anon.Body.String())
		}
	}
}

func TestCachePageCustomKeyGeneratorOptsIn(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	calls := 0
	public := func(c *amaro.Context) string { return "public:" + c.Request.URL.Path }
	app.GET("/news", func(c *amaro.Context) error {
		calls++
		return c.String(http.StatusOK, "news")
	}, cache.CachePage(cache.NewMemoryCache(), time.Minute, public))

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/news", nil)
		req.Header.Set("Cookie", "theme=dark")
		serve(app, req)
	}
	if calls != 1 {
		t.Fatalf("handler calls = %d, want 1 with an explicit KeyGenerator", calls)
	}
}

func TestDefaultKeyGeneratorIncludesMethod(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/items?page=2", nil)
	got := cache.DefaultKeyGenerator(amaro.NewContext(nil, req))
	if got != "route_cache:GET /items?page=2" {
		t.Fatalf("key = %q", got)
	}
}

func TestCachePageDoesNotCacheFlushedResponses(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	calls := 0
	app.GET("/stream", func(c *amaro.Context) error {
		calls++
		f, ok := c.Writer.(http.Flusher)
		if !ok {
			return fmt.Errorf("writer is not a Flusher")
		}
		c.Writer.Write([]byte("chunk"))
		f.Flush()
		return nil
	}, cache.CachePage(cache.NewMemoryCache(), time.Minute))

	w := serve(app, httptest.NewRequest(http.MethodGet, "/stream", nil))
	if w.Code != http.StatusOK || !w.Flushed {
		t.Fatalf("code=%d flushed=%v body=%q", w.Code, w.Flushed, w.Body.String())
	}
	serve(app, httptest.NewRequest(http.MethodGet, "/stream", nil))
	if calls != 2 {
		t.Fatalf("handler calls = %d, want 2 (streamed responses are not cached)", calls)
	}
}

func TestMemoryCacheFlushConcurrent(t *testing.T) {
	c := cache.NewMemoryCache()
	defer c.Close()
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				key := fmt.Sprint(g, i)
				c.Set(key, i, 0)
				c.Get(key)
				c.Delete(key)
			}
		}(g)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			c.Flush()
		}
	}()
	wg.Wait()

	c.Set("a", 1, 0)
	c.Flush()
	if _, ok := c.Get("a"); ok {
		t.Fatal("entry survived Flush")
	}
}

func TestMemoryCacheCloseIdempotent(t *testing.T) {
	c := cache.NewMemoryCache()
	c.Close()
	c.Close() // must not panic
	c.Set("k", "v", 0)
	if v, ok := c.Get("k"); !ok || v != "v" {
		t.Fatal("cache unusable after Close")
	}
	var zero cache.MemoryCache
	zero.Close() // zero value has no goroutine; Close is a no-op
}
