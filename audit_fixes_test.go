package amaro_test

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/routers"
)

// Group middlewares, such as authentication, must guard the group's static
// files too.
func TestGroupStaticFSRunsGroupMiddlewares(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	private := app.Group("/private")
	private.Use(denyAll)
	private.StaticFS("/files", fstest.MapFS{
		"secret.txt": {Data: []byte("top secret")},
		"index.html": {Data: []byte("<h1>private</h1>")},
	})

	for _, target := range []string{"/private/files/secret.txt", "/private/files", "/private/files/"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			w := app.Test(httptest.NewRequest(method, target, nil))
			if w.Code != http.StatusUnauthorized {
				t.Errorf("%s %s: got %d %q, want 401", method, target, w.Code, w.Body.String())
			}
		}
	}

	// Without the guard the same group serves the files.
	open := app.Group("/open")
	open.Use(tag("open"))
	open.StaticFS("/files", fstest.MapFS{"a.txt": {Data: []byte("A")}})
	w := app.Test(httptest.NewRequest(http.MethodGet, "/open/files/a.txt", nil))
	if w.Code != http.StatusOK || w.Body.String() != "A" {
		t.Fatalf("got %d %q, want 200 \"A\"", w.Code, w.Body.String())
	}
	if got := w.Header().Get("X-Chain"); got != "open" {
		t.Fatalf("X-Chain = %q, want the group middleware to run", got)
	}
}

// A body whose declared size exceeds the limit is refused with 413, and the
// refusal goes through the App middlewares (CORS, logging...).
func TestOversizedBodyRunsAppMiddlewares(t *testing.T) {
	app := amaro.New(
		amaro.WithRouter(routers.NewTrieRouter()),
		amaro.WithMaxBodyBytes(16),
	)
	var sawErr error
	app.Use(func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			c.Writer.Header().Set("Access-Control-Allow-Origin", "*")
			err := next(c)
			sawErr = err
			return err
		}
	})
	called := false
	app.POST("/upload", func(c *amaro.Context) error {
		called = true
		return c.String(http.StatusOK, "ok")
	})

	req := httptest.NewRequest(http.MethodPost, "/upload", strings.NewReader(strings.Repeat("x", 64)))
	w := app.Test(req)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("got %d, want 413", w.Code)
	}
	if called {
		t.Fatal("handler ran for an oversized body")
	}
	if sawErr != amaro.ErrRequestTooLarge {
		t.Fatalf("middleware saw error %v, want ErrRequestTooLarge", sawErr)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("Access-Control-Allow-Origin = %q, want the middleware's header on the 413", got)
	}
	if got := w.Header().Get("Connection"); got != "close" {
		t.Fatalf("Connection = %q, want close", got)
	}

	// The ErrorHandler is told 413 for it.
	var gotCode int
	app2 := amaro.New(
		amaro.WithRouter(routers.NewTrieRouter()),
		amaro.WithMaxBodyBytes(16),
		amaro.WithErrorHandler(func(c *amaro.Context, err error, code int) {
			gotCode = code
			c.Writer.WriteHeader(code)
		}),
	)
	app2.POST("/upload", func(c *amaro.Context) error { return nil })
	app2.Test(httptest.NewRequest(http.MethodPost, "/upload", strings.NewReader(strings.Repeat("x", 64))))
	if gotCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("ErrorHandler code = %d, want 413", gotCode)
	}
}

// StaticFS serves the directory's index.html at the prefix itself, with or
// without a trailing slash.
func TestStaticFSServesRootIndex(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>home</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "index.html"), []byte("<h1>sub</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	filesystems := map[string]any{
		"MapFS": fstest.MapFS{
			"index.html":     {Data: []byte("<h1>home</h1>")},
			"sub/index.html": {Data: []byte("<h1>sub</h1>")},
		},
		"DirFS": os.DirFS(dir),
	}
	for name, fsys := range filesystems {
		t.Run(name, func(t *testing.T) {
			app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
			switch f := fsys.(type) {
			case fstest.MapFS:
				app.StaticFS("/assets", f)
			default:
				app.Static("/assets", dir)
			}
			cases := map[string]string{
				"/assets":      "<h1>home</h1>",
				"/assets/":     "<h1>home</h1>",
				"/assets/sub":  "<h1>sub</h1>",
				"/assets/sub/": "<h1>sub</h1>",
			}
			for target, want := range cases {
				w := app.Test(httptest.NewRequest(http.MethodGet, target, nil))
				if w.Code != http.StatusOK || w.Body.String() != want {
					t.Errorf("GET %s: got %d %q, want 200 %q", target, w.Code, w.Body.String(), want)
				}
			}
		})
	}
}

// A directory without an index is 404 unless Browse is set, and then 403
// (listings are not implemented).
func TestStaticHandlerRootWithoutIndex(t *testing.T) {
	fsys := fstest.MapFS{"a.txt": {Data: []byte("A")}}
	for _, tc := range []struct {
		browse bool
		want   int
	}{{false, http.StatusNotFound}, {true, http.StatusForbidden}} {
		app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
		h := amaro.StaticHandler(amaro.StaticConfig{Root: fsys, Prefix: "/s", Browse: tc.browse})
		app.GET("/s", h)
		app.GET("/s/*filepath", h)
		for _, target := range []string{"/s", "/s/"} {
			w := app.Test(httptest.NewRequest(http.MethodGet, target, nil))
			if w.Code != tc.want {
				t.Errorf("Browse=%v GET %s: got %d, want %d", tc.browse, target, w.Code, tc.want)
			}
		}
	}
}

// Use after the App started serving cannot take effect, so it panics
// instead of being silently ignored.
func TestUseAfterServingPanics(t *testing.T) {
	t.Run("after a request", func(t *testing.T) {
		app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
		app.Test(httptest.NewRequest(http.MethodGet, "/", nil))
		assertUsePanics(t, app)
	})
	t.Run("after Server", func(t *testing.T) {
		app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
		_ = app.Server(":0")
		assertUsePanics(t, app)
	})
	t.Run("before serving is fine", func(t *testing.T) {
		app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
		app.Use(tag("a"))
		app.GET("/", func(c *amaro.Context) error { return nil })
		w := app.Test(httptest.NewRequest(http.MethodGet, "/", nil))
		if w.Header().Get("X-Chain") != "a" {
			t.Fatal("middleware added before serving did not run")
		}
	})
}

func assertUsePanics(t *testing.T, app *amaro.App) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("Use after serving did not panic")
		}
		msg, _ := r.(string)
		if !strings.Contains(msg, "Use called after the app started serving") {
			t.Fatalf("panic message = %v", r)
		}
	}()
	app.Use(tag("late"))
}

// Recovery logs through the log package, with the full stack.
func TestRecoveryLogsFullStack(t *testing.T) {
	var buf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	defer func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	}()

	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/deep", func(c *amaro.Context) error {
		deepPanic(200)
		return nil
	})
	w := app.Test(httptest.NewRequest(http.MethodGet, "/deep", nil))
	if w.Code != http.StatusInternalServerError || w.Body.String() != "Internal Server Error" {
		t.Fatalf("got %d %q, want the generic 500", w.Code, w.Body.String())
	}
	out := buf.String()
	if !strings.Contains(out, "deep trouble") {
		t.Fatalf("log does not contain the panic value: %q", out)
	}
	if !strings.Contains(out, "deepPanic") {
		t.Fatalf("log does not contain the stack: %q", out)
	}
	if len(out) <= 4096 {
		t.Fatalf("logged %d bytes; the stack looks truncated", len(out))
	}
	// The outermost frames (the test's own) are present only in a full stack.
	if !strings.Contains(out, "TestRecoveryLogsFullStack") {
		t.Fatal("stack is truncated: the test's own frame is missing")
	}
}

//go:noinline
func deepPanic(n int) {
	if n == 0 {
		panic("deep trouble")
	}
	deepPanic(n - 1)
}
