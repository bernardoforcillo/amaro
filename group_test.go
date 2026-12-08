package amaro_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/routers"
)

// tag appends name to the X-Chain response header, recording middleware order.
func tag(name string) amaro.Middleware {
	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			c.Writer.Header().Add("X-Chain", name)
			return next(c)
		}
	}
}

func denyAll(next amaro.Handler) amaro.Handler {
	return func(c *amaro.Context) error { return amaro.NewHTTPError(http.StatusUnauthorized) }
}

// Middleware added with Group.Use must guard the group's routes.
func TestGroupUseIsApplied(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	admin := app.Group("/admin")
	admin.Use(denyAll)
	admin.GET("/secrets", func(c *amaro.Context) error { return c.String(200, "top secret") })
	admin.Mount("/debug", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("debug data"))
	}))

	for _, path := range []string{"/admin/secrets", "/admin/debug", "/admin/debug/vars"} {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: got %d %q, want 401 from the group middleware", path, w.Code, w.Body.String())
		}
	}
}

// Nested groups inherit their parent's middleware, outermost first, and
// route middleware runs innermost.
func TestNestedGroupMiddlewareOrder(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	api := app.Group("/api")
	api.Use(tag("api"))
	v1 := api.Group("/v1")
	v1.Use(tag("v1"))
	v1.GET("/users", func(c *amaro.Context) error { return c.String(200, "ok") }, tag("route"))

	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/users", nil))
	if got := strings.Join(w.Header().Values("X-Chain"), ","); got != "api,v1,route" {
		t.Fatalf("middleware order = %q, want api,v1,route", got)
	}

	// A parent's later Use does not leak into a child created earlier, and a
	// child's Use never affects its parent.
	w = httptest.NewRecorder()
	api.GET("/health", func(c *amaro.Context) error { return c.String(200, "ok") })
	app.ServeHTTP(w, httptest.NewRequest("GET", "/api/health", nil))
	if got := strings.Join(w.Header().Values("X-Chain"), ","); got != "api" {
		t.Fatalf("parent route chain = %q, want api", got)
	}
}
