package routers

import (
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bernardoforcillo/amaro"
)

// named returns a handler that reports its own name, to tell routes apart.
func named(name string) amaro.Handler {
	return func(c *amaro.Context) error { return &namedErr{name} }
}

type namedErr struct{ name string }

func (e *namedErr) Error() string { return e.name }

func routeName(t *testing.T, route *amaro.Route, ctx *amaro.Context) string {
	t.Helper()
	return route.Handler(ctx).Error()
}

func TestTrieRouter_Backtracking(t *testing.T) {
	r := NewTrieRouter()
	r.GET("/users/new", named("new"))
	r.GET("/users/:id/edit", named("edit"))
	r.GET("/users/:id", named("show"))
	r.GET("/a/:id", named("a-param"))
	r.GET("/a/*rest", named("a-wild"))
	r.GET("/b/x/y", named("b-static"))
	r.GET("/b/:p/z", named("b-param"))
	r.GET("/b/*rest", named("b-wild"))

	cases := []struct {
		path   string
		want   string
		params map[string]string
	}{
		{"/users/new", "new", nil},
		{"/users/new/edit", "edit", map[string]string{"id": "new"}},
		{"/users/42/edit", "edit", map[string]string{"id": "42"}},
		{"/users/42", "show", map[string]string{"id": "42"}},
		{"/a/1", "a-param", map[string]string{"id": "1"}},
		{"/a/1/2", "a-wild", map[string]string{"rest": "1/2"}},
		{"/b/x/y", "b-static", nil},
		{"/b/x/z", "b-param", map[string]string{"p": "x"}},
		{"/b/x/q", "b-wild", map[string]string{"rest": "x/q"}},
		{"/b/x/y/extra", "b-wild", map[string]string{"rest": "x/y/extra"}},
	}
	for _, tc := range cases {
		ctx := amaro.NewContext(nil, nil)
		route, err := r.Find(http.MethodGet, tc.path, ctx)
		if err != nil {
			t.Errorf("%s: %v", tc.path, err)
			continue
		}
		if got := routeName(t, route, ctx); got != tc.want {
			t.Errorf("%s: matched %q, want %q", tc.path, got, tc.want)
		}
		if len(ctx.Params) != len(tc.params) {
			t.Errorf("%s: params %v, want %v", tc.path, ctx.Params, tc.params)
			continue
		}
		for k, v := range tc.params {
			if got := ctx.PathParam(k); got != v {
				t.Errorf("%s: param %s = %q, want %q", tc.path, k, got, v)
			}
		}
	}
}

// A failed Find leaves ctx.Params as it found them.
func TestTrieRouter_FailedFindRollsBackParams(t *testing.T) {
	r := NewTrieRouter()
	r.GET("/users/:id/posts/:post", named("post"))
	ctx := amaro.NewContext(nil, nil)
	ctx.AddParam("keep", "me")
	if _, err := r.Find(http.MethodGet, "/users/1/posts", ctx); err != amaro.ErrNotFound {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if _, err := r.Find(http.MethodGet, "/users/1/comments/2", ctx); err != amaro.ErrNotFound {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if len(ctx.Params) != 1 || ctx.Params[0].Key != "keep" {
		t.Fatalf("params after failed Find = %v, want only the original one", ctx.Params)
	}
}

func TestTrieRouter_BacktrackingDoesNotAllocate(t *testing.T) {
	r := NewTrieRouter()
	r.GET("/users/new", named("new"))
	r.GET("/users/:id/edit", named("edit"))
	r.GET("/a/:id", named("a-param"))
	r.GET("/a/*rest", named("a-wild"))
	ctx := amaro.NewContext(nil, nil)
	allocs := testing.AllocsPerRun(200, func() {
		ctx.Reset(nil, nil)
		_, _ = r.Find(http.MethodGet, "/users/new/edit", ctx)
		ctx.Reset(nil, nil)
		_, _ = r.Find(http.MethodGet, "/a/1/2/3", ctx)
		ctx.Reset(nil, nil)
		_, _ = r.Find(http.MethodGet, "/missing/path", ctx)
	})
	if allocs != 0 {
		t.Fatalf("%.1f allocs per run, want 0", allocs)
	}
}

// StaticFS cannot report errors, so a conflicting registration panics.
func TestTrieRouter_StaticFSPanicsOnAddError(t *testing.T) {
	r := NewTrieRouter()
	r.GET("/files/*path", named("files"))
	defer func() {
		rec := recover()
		if rec == nil {
			t.Fatal("StaticFS with a conflicting wildcard did not panic")
		}
		if msg, _ := rec.(string); !strings.Contains(msg, "StaticFS") {
			t.Fatalf("panic = %v, want a message naming StaticFS", rec)
		}
	}()
	r.StaticFS("/files", fstest.MapFS{})
}
