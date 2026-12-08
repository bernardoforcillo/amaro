package vite_test

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/vite"
	"github.com/bernardoforcillo/amaro/middlewares"
	"github.com/bernardoforcillo/amaro/routers"
)

var dist = fstest.MapFS{
	"index.html":            {Data: []byte("<!doctype html><div id=root></div>")},
	"favicon.svg":           {Data: []byte("<svg/>")},
	"assets/index-B1x2.js":  {Data: []byte("console.log('app')")},
	"assets/index-C3d4.css": {Data: []byte("body{}")},
}

func newApp(t *testing.T, cfg vite.Config) *amaro.App {
	t.Helper()
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/api/hello", func(c *amaro.Context) error { return c.String(200, "api") })
	if err := vite.Register(app, cfg); err != nil {
		t.Fatal(err)
	}
	return app
}

func get(app *amaro.App, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func TestServesBuild(t *testing.T) {
	app := newApp(t, vite.Config{Dist: dist})
	cases := []struct {
		path, body, cache, ctype string
		code                     int
	}{
		{"/", "<!doctype html>", "no-cache", "text/html", 200},
		{"/assets/index-B1x2.js", "console.log", "public, max-age=31536000, immutable", "javascript", 200},
		{"/assets/index-C3d4.css", "body{}", "public, max-age=31536000, immutable", "text/css", 200},
		{"/favicon.svg", "<svg/>", "no-cache", "image/svg+xml", 200},
		// Client-side routes get the app.
		{"/about", "<!doctype html>", "no-cache", "text/html", 200},
		{"/users/42/settings", "<!doctype html>", "no-cache", "text/html", 200},
		// API routes keep working.
		{"/api/hello", "api", "", "", 200},
	}
	for _, tc := range cases {
		w := get(app, tc.path)
		if w.Code != tc.code || !strings.HasPrefix(w.Body.String(), tc.body) ||
			w.Header().Get("Cache-Control") != tc.cache || !strings.Contains(w.Header().Get("Content-Type"), tc.ctype) {
			t.Errorf("%s: got %d %q cache=%q type=%q", tc.path, w.Code, w.Body.String(),
				w.Header().Get("Cache-Control"), w.Header().Get("Content-Type"))
		}
	}
}

func TestMissingFilesAre404(t *testing.T) {
	app := newApp(t, vite.Config{Dist: dist})
	for _, p := range []string{"/assets/missing.js", "/robots.txt", "/api/typo"} {
		if w := get(app, p); w.Code != 404 || strings.Contains(w.Body.String(), "<!doctype") {
			t.Errorf("%s: got %d %q, want a plain 404", p, w.Code, w.Body.String())
		}
	}
}

func TestNoPathTraversalOrListing(t *testing.T) {
	app := newApp(t, vite.Config{Dist: dist})
	for _, p := range []string{"/../go.mod", "/assets/../../secret", "/%2e%2e/go.mod"} {
		w := get(app, p)
		if w.Code == 200 && !strings.HasPrefix(w.Body.String(), "<!doctype") {
			t.Errorf("%s: served %q", p, w.Body.String())
		}
	}
	// A directory path serves the app, never a listing.
	if w := get(app, "/assets"); strings.Contains(w.Body.String(), "index-B1x2.js") {
		t.Errorf("/assets listed the directory: %q", w.Body.String())
	}
}

func TestConfigErrors(t *testing.T) {
	if _, err := vite.Handler(vite.Config{}); err == nil {
		t.Error("expected an error without Dist or DevServer")
	}
	if _, err := vite.Handler(vite.Config{Dist: fstest.MapFS{}}); err == nil {
		t.Error("expected an error for a build without index.html")
	}
	if _, err := vite.Handler(vite.Config{DevServer: "localhost:5173"}); err == nil {
		t.Error("expected an error for a DevServer URL without scheme")
	}
}

// The proxy must keep the browser's Host header: Vite rejects unknown hosts
// to defend the dev server against DNS rebinding, and rewriting Host to
// the dev server's own address would bypass that check.
func TestDevServerProxyKeepsHost(t *testing.T) {
	seen := make(chan string, 1)
	devServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Host
	}))
	defer devServer.Close()

	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	if err := vite.Register(app, vite.Config{DevServer: devServer.URL}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/src/main.tsx", nil)
	req.Host = "attacker.example:8080"
	app.ServeHTTP(httptest.NewRecorder(), req)
	if got := <-seen; got != "attacker.example:8080" {
		t.Fatalf("dev server saw Host %q, want the browser's original Host", got)
	}
}

// In development, requests (hot-reload websocket included) reach Vite,
// through the same middleware a production app uses.
func TestDevServerProxy(t *testing.T) {
	devServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "websocket" {
			conn, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\nhmr-ready")
			rw.Flush()
			return
		}
		io.WriteString(w, "vite dev: "+r.URL.Path)
	}))
	defer devServer.Close()

	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.Use(middlewares.Logger())
	app.Use(middlewares.Compress())
	app.Use(middlewares.Secure())
	app.GET("/api/hello", func(c *amaro.Context) error { return c.String(200, "api") })
	if err := vite.Register(app, vite.Config{DevServer: devServer.URL}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app)
	defer srv.Close()

	for path, want := range map[string]string{
		"/src/main.tsx": "vite dev: /src/main.tsx",
		"/about":        "vite dev: /about",
		"/api/hello":    "api",
	} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) != want {
			t.Errorf("%s: got %q, want %q", path, body, want)
		}
	}

	conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "GET / HTTP/1.1\r\nHost: localhost\r\nAccept-Encoding: gzip\r\n"+
		"Connection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("websocket upgrade through amaro: got %d, want 101", resp.StatusCode)
	}
	// After a 101 the connection carries the upgraded protocol, not a body.
	if got, _ := io.ReadAll(io.LimitReader(br, 9)); string(got) != "hmr-ready" {
		t.Fatalf("upgraded stream: got %q", got)
	}
}
