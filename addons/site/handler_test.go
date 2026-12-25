package site

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/routers"
)

const shellHTML = "<!doctype html><head><title>Shell</title></head><body></body>"

func siteFS() fstest.MapFS {
	f := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	return fstest.MapFS{
		"index.html":       f("home"),
		"p/index.html":     f("page p"),
		"p/index.html.br":  f("br-bytes"),
		"p/index.html.gz":  f("gz-bytes"),
		"p.md":             f("# page p in markdown"),
		"hidden.html":      f("hidden"),
		"notes/index.html": f(shellHTML),
		"404.html":         f("custom not found"),
		ManifestFile:       f("{}"),
	}
}

func siteManifest() *Manifest {
	return &Manifest{
		Version:  2,
		Origin:   "https://example.com",
		NotFound: "404.html",
		Routes: []Route{
			{Path: "/", File: "index.html", Kind: KindStatic, Index: true},
			{Path: "/p", File: "p/index.html", Kind: KindStatic, Index: true,
				Headers:    map[string]string{"x-custom": "1"},
				Alternates: []Alternate{{Path: "/p.md", Type: "text/markdown"}}},
			{Path: "/hidden", File: "hidden.html", Kind: KindStatic, Index: false,
				Headers: map[string]string{"X-Robots-Tag": "nofollow"}},
			{Path: "/notes/:slug", File: "notes/index.html", Kind: KindDynamic, Index: true,
				Head: &Head{Meta: []map[string]string{{"title": "A note"}}}},
		},
	}
}

func get(t *testing.T, m *Manifest, fsys fstest.MapFS, method, target string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	h, err := Handler(m, fsys)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, target, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	if err := h(amaro.NewContext(rec, req)); err != nil {
		t.Fatal(err)
	}
	return rec
}

func wantHeader(t *testing.T, rec *httptest.ResponseRecorder, key, want string) {
	t.Helper()
	if got := rec.Header().Get(key); got != want {
		t.Errorf("%s = %q, want %q", key, got, want)
	}
}

func TestServesStaticRoute(t *testing.T) {
	rec := get(t, siteManifest(), siteFS(), "GET", "/p", nil)
	if rec.Code != 200 || rec.Body.String() != "page p" {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
	if rec.Header().Get("ETag") == "" {
		t.Error("no ETag")
	}
	wantHeader(t, rec, "Cache-Control", "no-cache")
	wantHeader(t, rec, "Content-Type", "text/html; charset=utf-8")
	wantHeader(t, rec, "Content-Length", "6")
	wantHeader(t, rec, "X-Custom", "1")
	wantHeader(t, rec, "X-Robots-Tag", "")
	wantHeader(t, rec, "X-Content-Type-Options", "nosniff")
	wantHeader(t, rec, "Referrer-Policy", "strict-origin-when-cross-origin")
	wantHeader(t, rec, "X-Frame-Options", "DENY")

	if rec := get(t, siteManifest(), siteFS(), "HEAD", "/p", nil); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD = %d, %d body bytes", rec.Code, rec.Body.Len())
	}
	if rec := get(t, siteManifest(), siteFS(), "GET", "/"+ManifestFile, nil); rec.Code != 200 {
		t.Errorf("manifest = %d", rec.Code)
	}
}

func TestIgnoreTrailingSlashServesBoth(t *testing.T) {
	m := siteManifest()
	m.TrailingSlash = TrailingSlashIgnore
	for _, p := range []string{"/p", "/p/", "/notes/x", "/notes/x/"} {
		if rec := get(t, m, siteFS(), "GET", p, nil); rec.Code != 200 {
			t.Errorf("%s = %d", p, rec.Code)
		}
	}
}

func TestEncodingNegotiation(t *testing.T) {
	for _, tc := range []struct{ accept, coding, body string }{
		{"br, gzip", "br", "br-bytes"},
		{"gzip", "gzip", "gz-bytes"},
		{"br;q=0, gzip", "gzip", "gz-bytes"},
		{"*", "br", "br-bytes"},
		{"gzip;q=0.0", "", "page p"},
		{"", "", "page p"},
	} {
		rec := get(t, siteManifest(), siteFS(), "GET", "/p", map[string]string{"Accept-Encoding": tc.accept})
		if rec.Code != 200 || rec.Body.String() != tc.body || rec.Header().Get("Content-Encoding") != tc.coding {
			t.Errorf("%q: %d %q coding %q", tc.accept, rec.Code, rec.Body, rec.Header().Get("Content-Encoding"))
		}
		wantHeader(t, rec, "Vary", "Accept-Encoding")
		wantHeader(t, rec, "Content-Length", strconv.Itoa(len(tc.body)))
	}
	br := get(t, siteManifest(), siteFS(), "GET", "/p", map[string]string{"Accept-Encoding": "br"}).Header().Get("ETag")
	id := get(t, siteManifest(), siteFS(), "GET", "/p", nil).Header().Get("ETag")
	if br == id {
		t.Errorf("variants share ETag %s", br)
	}
	// A range of an encoded variant is ignored: the whole variant is sent.
	rec := get(t, siteManifest(), siteFS(), "GET", "/p", map[string]string{"Accept-Encoding": "br", "Range": "bytes=0-1,3-4"})
	if rec.Code != 200 || rec.Body.String() != "br-bytes" {
		t.Errorf("encoded range: %d %q", rec.Code, rec.Body)
	}
}

func TestSEOHeadersOnConditionalAndRange(t *testing.T) {
	m, fsys := siteManifest(), siteFS()
	const link = `<https://example.com/p>; rel="canonical"`
	etag := get(t, m, fsys, "GET", "/p.md", nil).Header().Get("ETag")

	rec := get(t, m, fsys, "GET", "/p.md", map[string]string{"If-None-Match": etag})
	if rec.Code != 304 || rec.Body.Len() != 0 {
		t.Fatalf("conditional = %d", rec.Code)
	}
	wantHeader(t, rec, "Link", link)
	wantHeader(t, rec, "Vary", "Accept-Encoding")

	rec = get(t, m, fsys, "GET", "/p.md", map[string]string{"Range": "bytes=0-9"})
	if rec.Code != 206 || rec.Body.String() != "# page p i" {
		t.Fatalf("range = %d %q", rec.Code, rec.Body)
	}
	wantHeader(t, rec, "Link", link)

	etag = get(t, m, fsys, "GET", "/hidden", nil).Header().Get("ETag")
	rec = get(t, m, fsys, "GET", "/hidden", map[string]string{"If-None-Match": etag})
	if rec.Code != 304 {
		t.Fatalf("noindex conditional = %d", rec.Code)
	}
	if got := rec.Header().Values("X-Robots-Tag"); !slices.Equal(got, []string{"nofollow", "noindex"}) {
		t.Errorf("X-Robots-Tag = %q", got)
	}
}

func TestDynamicRouteInjectsHeadAndNoindex(t *testing.T) {
	m, fsys := siteManifest(), siteFS()
	// The literal pattern is a match of itself, never the raw shell.
	for _, p := range []string{"/notes/xyz", "/notes/:slug"} {
		rec := get(t, m, fsys, "GET", p, nil)
		if rec.Code != 200 {
			t.Fatalf("%s = %d", p, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "<title>A note</title>") || strings.Contains(body, "Shell") {
			t.Errorf("%s body = %q", p, body)
		}
		wantHeader(t, rec, "X-Robots-Tag", "noindex")
		etag := rec.Header().Get("ETag")
		cond := get(t, m, fsys, "GET", p, map[string]string{"If-None-Match": etag})
		if cond.Code != 304 {
			t.Errorf("conditional = %d", cond.Code)
		}
		wantHeader(t, cond, "X-Robots-Tag", "noindex")
	}
}

func TestDynamicShellIsCompressedAfterInjection(t *testing.T) {
	fsys := siteFS()
	fsys["notes/index.html"] = &fstest.MapFile{Data: []byte(
		"<head><title>Shell</title></head>" + strings.Repeat("<p>x</p>", 400))}
	fsys["notes/index.html.br"] = &fstest.MapFile{Data: []byte("stale")}
	rec := get(t, siteManifest(), fsys, "GET", "/notes/a", map[string]string{"Accept-Encoding": "br, gzip"})
	wantHeader(t, rec, "Content-Encoding", "gzip")
	zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(zr)
	if err != nil || !strings.Contains(string(body), "<title>A note</title>") {
		t.Errorf("body %q err %v", body, err)
	}
}

func TestDynamicPatternWithAlwaysSlash(t *testing.T) {
	m := siteManifest()
	m.TrailingSlash = TrailingSlashAlways
	m.Routes = []Route{{Path: "/notes/:slug/", File: "notes/index.html", Kind: KindDynamic}}
	if rec := get(t, m, siteFS(), "GET", "/notes/a/", nil); rec.Code != 200 {
		t.Errorf("= %d", rec.Code)
	}
}

func TestNotFound(t *testing.T) {
	m := siteManifest()
	rec := get(t, m, siteFS(), "GET", "/nope", nil)
	if rec.Code != http.StatusNotFound || rec.Body.String() != "custom not found" {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
	wantHeader(t, rec, "Content-Type", "text/html; charset=utf-8")
	wantHeader(t, rec, "Vary", "Accept-Encoding")
	wantHeader(t, rec, "X-Frame-Options", "DENY")
	wantHeader(t, rec, "ETag", "")
	if rec := get(t, m, siteFS(), "HEAD", "/nope", nil); rec.Code != 404 || rec.Body.Len() != 0 {
		t.Errorf("HEAD = %d, %d body bytes", rec.Code, rec.Body.Len())
	}

	m.NotFound = ""
	rec = get(t, m, siteFS(), "GET", "/nope", nil)
	if rec.Code != 404 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") || rec.Body.Len() == 0 {
		t.Errorf("textual: %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	if rec := get(t, m, siteFS(), "HEAD", "/nope", nil); rec.Code != 404 || rec.Body.Len() != 0 {
		t.Errorf("textual HEAD = %d, %d body bytes", rec.Code, rec.Body.Len())
	}
}

func TestHandlerErrors(t *testing.T) {
	missing := siteManifest()
	missing.NotFound = "gone.html"
	if _, err := Handler(missing, siteFS()); err == nil || !strings.Contains(err.Error(), "gone.html") {
		t.Errorf("missing notFound: err = %v", err)
	}
	noHead := siteFS()
	noHead["notes/index.html"] = &fstest.MapFile{Data: []byte("<div></div>")}
	if _, err := Handler(siteManifest(), noHead); err == nil || !strings.Contains(err.Error(), "</head>") {
		t.Errorf("shell without head: err = %v", err)
	}
}

type countingRouter struct{ calls int }

func (r *countingRouter) GET(string, amaro.Handler, ...amaro.Middleware) error {
	r.calls++
	return nil
}

func (r *countingRouter) HEAD(string, amaro.Handler, ...amaro.Middleware) error {
	r.calls++
	return nil
}

func TestRegisterRejectsInvalidManifest(t *testing.T) {
	m := siteManifest()
	m.Origin = "not a url"
	r := &countingRouter{}
	var verr *ValidationError
	err := Register(r, m, siteFS(), Options{})
	if !errors.As(err, &verr) || r.calls != 0 {
		t.Errorf("err = %v, calls = %d", err, r.calls)
	}
}

func TestRegisterServesThroughMiddleware(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	var order []string
	mw := func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			order = append(order, "user")
			return next(c)
		}
	}
	if err := Register(app, siteManifest(), siteFS(), Options{ForceHTTPS: true}, mw); err != nil {
		t.Fatal(err)
	}
	do := func(method, target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
		return rec
	}

	for _, p := range []string{"/", "/p"} {
		for _, method := range []string{"GET", "HEAD"} {
			rec := do(method, p)
			if rec.Code != 200 {
				t.Errorf("%s %s = %d", method, p, rec.Code)
			}
			if got := rec.Header().Values("Vary"); !slices.Equal(got, []string{"X-Forwarded-Proto", "Accept-Encoding"}) {
				t.Errorf("Vary = %q", got)
			}
		}
	}
	if len(order) != 4 {
		t.Errorf("user middleware ran %d times", len(order))
	}

	order = nil
	rec := do("GET", "/p/")
	if rec.Code != 301 || rec.Header().Get("Location") != "/p" || len(order) != 0 {
		t.Errorf("redirect = %d %q, user middleware %d", rec.Code, rec.Header().Get("Location"), len(order))
	}
	wantHeader(t, rec, "X-Content-Type-Options", "nosniff")
}

func TestRegisterAnswersOtherMethodsWith405(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	if err := Register(app, siteManifest(), siteFS(), Options{HSTS: "max-age=1"}); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		for _, p := range []string{"/", "/p", "/nope"} {
			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, httptest.NewRequest(method, p, nil))
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s = %d", method, p, rec.Code)
			}
			wantHeader(t, rec, "Allow", "GET, HEAD")
			wantHeader(t, rec, "Strict-Transport-Security", "max-age=1")
			wantHeader(t, rec, "X-Content-Type-Options", "nosniff")
			wantHeader(t, rec, "Referrer-Policy", "strict-origin-when-cross-origin")
			wantHeader(t, rec, "X-Frame-Options", "DENY")
		}
	}
}

func TestRegisterWithGetHeadOnlyRouter(t *testing.T) {
	r := &countingRouter{}
	if err := Register(r, siteManifest(), siteFS(), Options{}); err != nil || r.calls != 4 {
		t.Errorf("err = %v, calls = %d, want 4", err, r.calls)
	}
}

func TestAcceptsEncodingUnparsableQuality(t *testing.T) {
	for header, want := range map[string]bool{
		"br;q=abc": false, "br;q=": false, "*;q=x": false, "br": true, "br;q=0.5": true,
	} {
		if got := acceptsEncoding(header, "br"); got != want {
			t.Errorf("%q = %v, want %v", header, got, want)
		}
	}
}
