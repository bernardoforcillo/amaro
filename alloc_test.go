package amaro_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/routers"
)

// discardWriter is a reusable http.ResponseWriter that keeps its header map,
// so measurements show the framework's allocations, not the recorder's.
type discardWriter struct {
	h    http.Header
	code int
}

func (w *discardWriter) Header() http.Header         { return w.h }
func (w *discardWriter) Write(b []byte) (int, error) { return len(b), nil }
func (w *discardWriter) WriteString(s string) (int, error) {
	return len(s), nil
}
func (w *discardWriter) WriteHeader(code int) { w.code = code }

type payload struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

var hotPaths = []struct {
	name    string
	route   string
	target  string
	handler amaro.Handler
}{
	{"Static", "/x", "/x", func(c *amaro.Context) error { return nil }},
	{"Param", "/users/:id", "/users/42", func(c *amaro.Context) error { _ = c.PathParam("id"); return nil }},
	{"NotFound", "/x", "/missing", func(c *amaro.Context) error { return nil }},
	{"MethodNotFound", "/x", "/x", nil}, // registered as POST, requested as GET
	{"String", "/x", "/x", func(c *amaro.Context) error { return c.String(200, "hello world") }},
	{"HTML", "/x", "/x", func(c *amaro.Context) error { return c.HTML(200, "<p>hi</p>") }},
	{"JSON", "/x", "/x", func(c *amaro.Context) error { return c.JSON(200, payload{ID: 1, Name: "amaro"}) }},
	{"QueryParam", "/x", "/x?a=1&b=two", func(c *amaro.Context) error {
		_ = c.QueryParam("a")
		_ = c.QueryParam("b")
		_ = c.QueryParam("missing")
		return nil
	}},
	{"SetGet", "/x", "/x", func(c *amaro.Context) error {
		c.Set("user", 7)
		_, _ = c.Get("user")
		return nil
	}},
}

func newHotPathApp(route string, h amaro.Handler) *amaro.App {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	if h == nil {
		app.POST(route, func(c *amaro.Context) error { return nil })
	} else {
		app.GET(route, h)
	}
	return app
}

func BenchmarkHotPaths(b *testing.B) {
	for _, tc := range hotPaths {
		b.Run(tc.name, func(b *testing.B) {
			app := newHotPathApp(tc.route, tc.handler)
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			w := &discardWriter{h: http.Header{}}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				clear(w.h)
				app.ServeHTTP(w, req)
			}
		})
	}
}

// TestHotPathsDoNotAllocate keeps the request hot paths allocation-free.
// JSON is held to its encoder's own cost for a small struct.
func TestHotPathsDoNotAllocate(t *testing.T) {
	if raceEnabled {
		t.Skip("allocation counts are meaningless under -race: sync.Pool drops items at random")
	}
	budget := map[string]float64{"JSON": 1}
	for _, tc := range hotPaths {
		t.Run(tc.name, func(t *testing.T) {
			app := newHotPathApp(tc.route, tc.handler)
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			w := &discardWriter{h: http.Header{}}
			allocs := testing.AllocsPerRun(200, func() {
				clear(w.h)
				app.ServeHTTP(w, req)
			})
			if allocs > budget[tc.name] {
				t.Errorf("%s: %.1f allocs per request, budget %.0f", tc.name, allocs, budget[tc.name])
			}
		})
	}
}
