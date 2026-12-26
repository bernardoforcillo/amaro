package site

import (
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"strings"
	"testing"

	"github.com/bernardoforcillo/amaro"
)

func mwManifest() *Manifest {
	m := valid()
	m.AliasHosts = []string{"www.example.com"}
	m.Routes = append(m.Routes, Route{Path: "/b", File: "b.html", Kind: "static", Index: true})
	m.Redirects = []Redirect{{From: "/a", To: "/b"}, {From: "/old/:slug", To: "/b/:slug"}}
	return m
}

// serve runs one request through the middleware and reports the response and
// whether the next handler was reached.
func serve(t *testing.T, m *Manifest, opts Options, method, target string, hdr map[string]string) (*httptest.ResponseRecorder, bool) {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	reached := false
	next := func(c *amaro.Context) error {
		reached = true
		return c.String(200, "next")
	}
	h := Middleware(m, opts)(next)
	if err := h(amaro.NewContext(rec, req)); err != nil {
		t.Fatal(err)
	}
	return rec, reached
}

func TestMiddlewareOrderSingleHop(t *testing.T) {
	rec, reached := serve(t, mwManifest(), Options{ForceHTTPS: true}, "GET",
		"http://www.example.com/a/?q=1", map[string]string{"X-Forwarded-Proto": "http"})
	if reached || rec.Code != 301 {
		t.Fatalf("code = %d reached = %v, want a single 301", rec.Code, reached)
	}
	if got := rec.Header().Get("Location"); got != "https://example.com/b?q=1" {
		t.Errorf("Location = %q", got)
	}
}

func TestMiddlewareRedirects(t *testing.T) {
	tests := []struct {
		name, target, loc string
		code              int
		hdr               map[string]string
		opts              Options
	}{
		{"trailing slash relative", "http://example.com/about/", "/about", 301, nil, Options{}},
		{"double slash and query", "http://example.com//about?x=1&y=%20", "/about?x=1&y=%20", 301, nil, Options{}},
		{"alias host absolute", "http://www.example.com/about", "https://example.com/about", 301, nil, Options{}},
		{"alias host with port and case", "http://WWW.Example.com:8080/about", "https://example.com/about", 301, nil, Options{}},
		{"redirect relative", "http://example.com/a?utm=x", "/b?utm=x", 301, nil, Options{}},
		{"redirect param", "http://example.com/old/s1", "/b/s1", 301, nil, Options{}},
		{"force https", "http://example.com/about", "https://example.com/about", 301, map[string]string{"X-Forwarded-Proto": "http"}, Options{ForceHTTPS: true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec, reached := serve(t, mwManifest(), tc.opts, "GET", tc.target, tc.hdr)
			if reached || rec.Code != tc.code || rec.Header().Get("Location") != tc.loc {
				t.Errorf("code=%d loc=%q reached=%v; want %d %q", rec.Code, rec.Header().Get("Location"), reached, tc.code, tc.loc)
			}
		})
	}
	t.Run("pass through", func(t *testing.T) {
		rec, reached := serve(t, mwManifest(), Options{ForceHTTPS: true}, "GET", "https://example.com/about?x=1", map[string]string{"X-Forwarded-Proto": "https"})
		if !reached || rec.Code != 200 {
			t.Errorf("code=%d reached=%v", rec.Code, reached)
		}
	})
	t.Run("redirect status 308 and absolute to", func(t *testing.T) {
		m := mwManifest()
		m.Redirects = []Redirect{{From: "/a", To: "https://other.example/x", Status: 308}}
		rec, _ := serve(t, m, Options{}, "GET", "http://example.com/a?k=v", nil)
		if rec.Code != 308 || rec.Header().Get("Location") != "https://other.example/x?k=v" {
			t.Errorf("code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
		}
	})
	t.Run("never a fragment", func(t *testing.T) {
		rec, _ := serve(t, mwManifest(), Options{}, "GET", "http://example.com/about/?q=1#frag", nil)
		if strings.Contains(rec.Header().Get("Location"), "#") {
			t.Errorf("Location = %q", rec.Header().Get("Location"))
		}
	})
}

func TestRedirectNeverLeavesOrigin(t *testing.T) {
	inputs := []string{
		"//evil.example/",
		"/\\evil.example",
		"/%2F%2Fevil.example",
		"/a/..//evil.example",
		"/%5Cevil.example",
		"/%2f%5cevil.example",
		"///evil.example//x",
		"/old/%2F%2Fevil.example",
		"/old/%5Cevil.example",
		"/old/..%2F..%2F%2Fevil.example",
	}
	// A catch-all redirect echoes the request path into the target.
	echo := mwManifest()
	echo.Redirects = []Redirect{{From: "/*rest", To: "/*rest"}}
	for _, m := range []*Manifest{mwManifest(), echo} {
		for _, hostCase := range []string{"example.com", "www.example.com"} {
			for _, in := range inputs {
				req := httptest.NewRequest("GET", "/", nil)
				req.URL.Path = in
				if dec, err := neturl.PathUnescape(in); err == nil {
					req.URL.Path = dec
				}
				req.URL.RawPath = ""
				req.Host = hostCase
				rec := httptest.NewRecorder()
				h := Middleware(m, Options{})(func(c *amaro.Context) error { return c.String(200, "ok") })
				if err := h(amaro.NewContext(rec, req)); err != nil {
					t.Fatal(err)
				}
				loc := rec.Header().Get("Location")
				if loc == "" {
					continue
				}
				if strings.HasPrefix(loc, "//") || strings.HasPrefix(loc, "/\\") || strings.Contains(loc, "\\") {
					t.Errorf("%q host %q: unsafe relative Location %q", in, hostCase, loc)
					continue
				}
				u, err := req.URL.Parse(loc)
				if err != nil {
					t.Errorf("%q: unparsable Location %q", in, loc)
					continue
				}
				if u.Host != "" && u.Host != "example.com" {
					t.Errorf("%q host %q: Location %q leaves the origin", in, hostCase, loc)
				}
				if u.Host == "" && !strings.HasPrefix(loc, "/") {
					t.Errorf("%q: Location %q is neither absolute nor rooted", in, loc)
				}
			}
		}
	}
}

func TestHealthBypassesEverything(t *testing.T) {
	rec, reached := serve(t, mwManifest(), Options{HealthPath: "/healthz", ForceHTTPS: true, HSTS: "max-age=1"}, "POST",
		"http://www.example.com/healthz", map[string]string{"X-Forwarded-Proto": "http"})
	if reached || rec.Code != 200 || rec.Body.String() != "ok" {
		t.Fatalf("code=%d body=%q reached=%v", rec.Code, rec.Body.String(), reached)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	rec, reached = serve(t, mwManifest(), Options{}, "GET", "http://example.com/healthz", nil)
	if !reached {
		t.Error("health must be off when HealthPath is empty")
	}
}

func TestMethodNotAllowed(t *testing.T) {
	for _, method := range []string{"POST", "PUT", "DELETE", "PATCH", "OPTIONS"} {
		rec, reached := serve(t, mwManifest(), Options{}, method, "http://example.com/about", nil)
		if reached || rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: code=%d allow=%q reached=%v", method, rec.Code, rec.Header().Get("Allow"), reached)
		}
	}
	rec, reached := serve(t, mwManifest(), Options{}, "HEAD", "http://example.com/about", nil)
	if !reached || rec.Code != 200 {
		t.Errorf("HEAD: code=%d reached=%v", rec.Code, reached)
	}
}

func TestHSTSHeader(t *testing.T) {
	rec, _ := serve(t, mwManifest(), Options{HSTS: "max-age=31536000"}, "GET", "https://example.com/about", nil)
	if got := rec.Header().Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Errorf("HSTS = %q", got)
	}
	rec, _ = serve(t, mwManifest(), Options{}, "GET", "https://example.com/about", nil)
	if _, ok := rec.Header()["Strict-Transport-Security"]; ok {
		t.Error("HSTS must be absent when not configured")
	}
}

func TestForceHTTPSCacheHeaders(t *testing.T) {
	on := Options{ForceHTTPS: true}
	tests := []struct {
		name  string
		opts  Options
		proto []string
		code  int
		vary  string
		cache string
	}{
		{"pass through", on, []string{"https"}, 200, "X-Forwarded-Proto", ""},
		{"no header", on, nil, 200, "X-Forwarded-Proto", ""},
		{"redirect", on, []string{"http"}, 301, "X-Forwarded-Proto", "no-store"},
		{"rightmost https", on, []string{"http, https"}, 200, "X-Forwarded-Proto", ""},
		{"rightmost http", on, []string{"https, http"}, 301, "X-Forwarded-Proto", "no-store"},
		{"last header line https", on, []string{"http", "https"}, 200, "X-Forwarded-Proto", ""},
		{"last header line http", on, []string{"https", "http"}, 301, "X-Forwarded-Proto", "no-store"},
		{"off", Options{}, []string{"http"}, 200, "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "http://example.com/about", nil)
			for _, v := range tc.proto {
				req.Header.Add("X-Forwarded-Proto", v)
			}
			rec := httptest.NewRecorder()
			h := Middleware(mwManifest(), tc.opts)(func(c *amaro.Context) error { return c.String(200, "next") })
			if err := h(amaro.NewContext(rec, req)); err != nil {
				t.Fatal(err)
			}
			if rec.Code != tc.code || rec.Header().Get("Vary") != tc.vary || rec.Header().Get("Cache-Control") != tc.cache {
				t.Errorf("code=%d Vary=%q Cache-Control=%q; want %d %q %q",
					rec.Code, rec.Header().Get("Vary"), rec.Header().Get("Cache-Control"), tc.code, tc.vary, tc.cache)
			}
		})
	}
}

func TestMiddlewarePanicsOnInvalidOrigin(t *testing.T) {
	for _, origin := range []string{"", "example.com", "https://", "http://[::1"} {
		t.Run(origin, func(t *testing.T) {
			defer func() {
				msg, _ := recover().(string)
				if !strings.Contains(msg, "site: invalid manifest origin") || !strings.Contains(msg, "call Validate") {
					t.Errorf("panic = %q", msg)
				}
			}()
			m := mwManifest()
			m.Origin = origin
			Middleware(m, Options{})
		})
	}
}

func TestIgnoreRedirectsEitherSlash(t *testing.T) {
	m := mwManifest()
	m.TrailingSlash = TrailingSlashIgnore
	m.Redirects = []Redirect{
		{From: "/old", To: "/new"},
		{From: "/slashed/", To: "/new"},
		{From: "/blog/:slug/", To: "/b/:slug"},
		{From: "/add", To: "/add/"},
		{From: "/drop/", To: "/drop"},
		{From: "/p/:id", To: "/p/:id/"},
		{From: "/own", To: "https://example.com/own/"},
	}
	for target, want := range map[string]string{
		"/old": "/new", "/old/": "/new", "/slashed": "/new", "/slashed/": "/new",
		"/blog/x": "/b/x", "/add": "/add/", "/drop/": "/drop", "/p/1": "/p/1/",
		"/own": "https://example.com/own/",
		// The target of a redirect that only changes the slash is served.
		"/add/": "", "/drop": "", "/p/1/": "", "/own/": "",
	} {
		rec, reached := serve(t, m, Options{}, "GET", target, nil)
		if want == "" {
			if !reached {
				t.Errorf("%s: %d %q, want it served", target, rec.Code, rec.Header().Get("Location"))
			}
			continue
		}
		if rec.Code != 301 || rec.Header().Get("Location") != want {
			t.Errorf("%s = %d %q, want 301 %q", target, rec.Code, rec.Header().Get("Location"), want)
		}
	}
}

func TestMiddlewarePanicsOnOriginWithoutHostname(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("no panic")
		}
	}()
	m := mwManifest()
	m.Origin = "https://:443"
	Middleware(m, Options{})
}
