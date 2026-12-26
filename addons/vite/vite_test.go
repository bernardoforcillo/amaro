package vite_test

import (
	"bufio"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/site"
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

// browserAccept is the Accept header browsers send on page loads.
const browserAccept = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"

// get requests path as a browser navigation would.
func get(app *amaro.App, path string) *httptest.ResponseRecorder {
	return getAccept(app, path, browserAccept)
}

func getAccept(app *amaro.App, path, accept string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", path, nil)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	app.ServeHTTP(w, req)
	return w
}

// Unknown paths get the app only on page loads. API clients and fetch get a
// 404, even though, with backtracking, the router hands an unmatched
// /api/... path to the frontend's catch-all.
func TestFallbackOnlyForPageLoads(t *testing.T) {
	app := newApp(t, vite.Config{Dist: dist})
	cases := []struct {
		path, accept string
		want         int
	}{
		{"/about", browserAccept, 200},
		{"/about", "text/html", 200},
		{"/about", "", 404},
		{"/about", "*/*", 404},
		{"/about", "text/html;q=0, */*", 404},
		{"/api/typo", "*/*", 404},
		{"/api/typo", "application/json", 404},
		{"/api/hello", "*/*", 200},         // real API routes are unaffected
		{"/", "*/*", 200},                  // the root always serves the app
		{"/assets/index-B1x2.js", "", 200}, // so do real files
	}
	for _, tc := range cases {
		w := getAccept(app, tc.path, tc.accept)
		if w.Code != tc.want {
			t.Errorf("%s (Accept %q): got %d, want %d", tc.path, tc.accept, w.Code, tc.want)
		}
		if tc.want == 404 && strings.Contains(w.Body.String(), "<!doctype") {
			t.Errorf("%s (Accept %q): 404 carried the app's HTML", tc.path, tc.accept)
		}
	}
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
	for _, p := range []string{"/assets/missing.js", "/robots.txt"} {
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

// siteBuild is a build that carries a site manifest.
var siteBuild = fstest.MapFS{
	"index.html": {Data: []byte("<!doctype html><p>home</p>")},
	"new.html":   {Data: []byte("<!doctype html><p>new</p>")},
	"site-manifest.json": {Data: []byte(`{
		"version": 2,
		"origin": "https://example.com",
		"generatedAt": "2026-01-02T03:04:05Z",
		"routes": [
			{"path": "/", "file": "index.html", "kind": "static", "index": true},
			{"path": "/new", "file": "new.html", "kind": "static", "index": true}
		],
		"redirects": [{"from": "/old", "to": "/new"}]
	}`)},
}

func loadManifest(t *testing.T, dist fs.FS) *site.Manifest {
	t.Helper()
	m, err := vite.LoadManifest(dist)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestViteDelegatesToSiteWithManifest(t *testing.T) {
	m := loadManifest(t, siteBuild)
	if m == nil {
		t.Fatal("LoadManifest returned no manifest")
	}
	app := newApp(t, vite.Config{Dist: siteBuild, Manifest: m, Site: site.Options{HealthPath: "/healthz"}})

	if w := get(app, "/old?utm=x"); w.Code != 301 || w.Header().Get("Location") != "/new?utm=x" {
		t.Errorf("/old: got %d Location=%q, want the manifest redirect", w.Code, w.Header().Get("Location"))
	}
	if w := get(app, "/new"); w.Code != 200 || !strings.Contains(w.Body.String(), "<p>new</p>") {
		t.Errorf("/new: got %d %q", w.Code, w.Body.String())
	}
	// No SPA fallback: an unknown page load is a real 404.
	if w := get(app, "/about"); w.Code != 404 || strings.Contains(w.Body.String(), "<p>home</p>") {
		t.Errorf("/about: got %d %q, want a 404 without the app", w.Code, w.Body.String())
	}
	if w := get(app, "/healthz"); w.Code != 200 || w.Body.String() != "ok" {
		t.Errorf("/healthz: got %d %q, want Config.Site to apply", w.Code, w.Body.String())
	}
	if w := get(app, "/api/hello"); w.Body.String() != "api" {
		t.Errorf("/api/hello: got %q", w.Body.String())
	}
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("POST", "/new", nil))
	if w.Code != 405 {
		t.Errorf("POST /new: got %d, want 405", w.Code)
	}
}

func TestRegisterMiddlewaresWithManifest(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	mw := func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			c.SetHeader("X-Mw", "1")
			return next(c)
		}
	}
	if err := vite.Register(app, vite.Config{Dist: siteBuild, Manifest: loadManifest(t, siteBuild)}, mw); err != nil {
		t.Fatal(err)
	}
	if w := get(app, "/new"); w.Header().Get("X-Mw") != "1" {
		t.Error("middleware not applied")
	}
}

func TestHandlerWithManifest(t *testing.T) {
	h, err := vite.Handler(vite.Config{Dist: siteBuild, Manifest: loadManifest(t, siteBuild)})
	if err != nil {
		t.Fatal(err)
	}
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/*path", h)
	if w := get(app, "/about"); w.Code != 404 {
		t.Errorf("/about: got %d, want 404", w.Code)
	}

	cfg := vite.Config{Manifest: loadManifest(t, siteBuild)}
	if _, err := vite.Handler(cfg); err == nil {
		t.Error("Handler: expected an error for a manifest without Dist")
	}
	if err := vite.Register(app, cfg); err == nil {
		t.Error("Register: expected an error for a manifest without Dist")
	}
}

func TestViteWithoutManifestUnchanged(t *testing.T) {
	m := loadManifest(t, dist)
	if m != nil {
		t.Fatalf("LoadManifest without a manifest: got %+v, want nil", m)
	}
	app := newApp(t, vite.Config{Dist: dist, Manifest: m})
	if w := get(app, "/about"); w.Code != 200 || !strings.HasPrefix(w.Body.String(), "<!doctype html>") {
		t.Errorf("/about: got %d %q, want the SPA fallback", w.Code, w.Body.String())
	}
}

func TestLoadManifestCorrupt(t *testing.T) {
	for name, data := range map[string]string{
		"not JSON": "{",
		"invalid":  `{"version": 1}`,
	} {
		m, err := vite.LoadManifest(fstest.MapFS{"site-manifest.json": {Data: []byte(data)}})
		if err == nil || m != nil || !strings.Contains(err.Error(), "site-manifest.json") {
			t.Errorf("%s: got %v, %v; want an error naming the file", name, m, err)
		}
	}
}

func TestLoadManifestNil(t *testing.T) {
	m, err := vite.LoadManifest(nil)
	if err == nil || m != nil {
		t.Errorf("got %v, %v; want an error", m, err)
	}
}

func TestDevServerIgnoresManifest(t *testing.T) {
	devServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "vite dev: "+r.URL.Path)
	}))
	defer devServer.Close()

	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	cfg := vite.Config{DevServer: devServer.URL, Dist: siteBuild, Manifest: loadManifest(t, siteBuild)}
	if err := vite.Register(app, cfg); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app)
	defer srv.Close()
	for _, p := range []string{"/old", "/about"} {
		resp, err := http.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) != "vite dev: "+p {
			t.Errorf("%s: got %d %q, want the dev server's answer", p, resp.StatusCode, body)
		}
	}
}
