package site

import (
	"reflect"
	"sync"
	"testing"
)

func TestRedirectTable(t *testing.T) {
	tb := newRedirectTable([]Redirect{
		{From: "/old/exact", To: "/exact-target", Status: 308},
		{From: "/old/:slug", To: "/new/:slug"},
		{From: "/docs/*rest", To: "/guide/*rest"},
		{From: "/a/:x/b", To: "https://other.example/:x/b?k=v", Status: 308},
		{From: "/:top/late", To: "/never/:top"},
	})
	tests := []struct {
		name   string
		path   string
		to     string
		status int
		ok     bool
	}{
		{"exact", "/old/exact", "/exact-target", 308, true},
		{"exact beats pattern", "/old/exact", "/exact-target", 308, true},
		{"param", "/old/hello", "/new/hello", 301, true},
		{"param escaped", "/old/a b", "/new/a%20b", 301, true},
		{"splat", "/docs/a/b/c", "/guide/a/b/c", 301, true},
		{"first pattern wins", "/old/late", "/new/late", 301, true},
		{"absolute target", "/a/zz/b", "https://other.example/zz/b?k=v", 308, true},
		{"param is one segment", "/old/a/b", "", 0, false},
		{"splat needs a rest", "/docs", "", 0, false},
		{"no match", "/nothing", "", 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			to, status, ok := tb.lookup(tc.path)
			if to != tc.to || status != tc.status || ok != tc.ok {
				t.Errorf("lookup(%q) = %q, %d, %v; want %q, %d, %v", tc.path, to, status, ok, tc.to, tc.status, tc.ok)
			}
		})
	}
}

func TestResolveRedirect(t *testing.T) {
	m := valid()
	m.TrailingSlash = TrailingSlashAlways
	m.Routes = []Route{{Path: "/", File: "i.html", Kind: "static"}, {Path: "/new/", File: "n.html", Kind: "static"}}
	m.Redirects = []Redirect{{From: "/old/:slug/", To: "/new/:slug/"}, {From: "/gone/", To: "/new/"}}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	to, status, ok := m.ResolveRedirect("/old/x/")
	if to != "/new/x/" || status != 301 || !ok {
		t.Errorf("got %q %d %v", to, status, ok)
	}
	if _, _, ok := m.ResolveRedirect("/nope/"); ok {
		t.Error("unexpected match")
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); m.ResolveRedirect("/gone/") }()
	}
	wg.Wait()
}

func TestMatchPattern(t *testing.T) {
	tests := []struct {
		pattern, path string
		params        map[string]string
		ok            bool
	}{
		{"/a/b", "/a/b", map[string]string{}, true},
		{"/a/b", "/a/c", nil, false},
		{"/n/:slug", "/n/x", map[string]string{"slug": "x"}, true},
		{"/n/:slug", "/n/", nil, false},
		{"/n/:slug", "/n/x/y", nil, false},
		{"/n/:a/:b", "/n/1/2", map[string]string{"a": "1", "b": "2"}, true},
		{"/f/*rest", "/f/a/b.md", map[string]string{"rest": "a/b.md"}, true},
		{"/f/*rest", "/f", nil, false},
		{"/", "/", map[string]string{}, true},
		{"/x/*", "/x/a", nil, false},
	}
	for _, tc := range tests {
		got, ok := MatchPattern(tc.pattern, tc.path)
		if ok != tc.ok || (ok && !reflect.DeepEqual(got, tc.params)) {
			t.Errorf("MatchPattern(%q, %q) = %v, %v; want %v, %v", tc.pattern, tc.path, got, ok, tc.params, tc.ok)
		}
	}
}

func TestResolveRedirectTargetEncoding(t *testing.T) {
	m := valid()
	m.TrailingSlash = TrailingSlashAlways
	m.Redirects = []Redirect{
		{From: "/q/:a/", To: "/new/:a?x=1#top"},
		{From: "/lit/", To: "/caf\u00e9 bar/"},
		{From: "/mix/:a/", To: "/a b/:a/"},
	}
	tests := []struct{ path, want string }{
		{"/q/v/", "/new/v/?x=1#top"},
		{"/q/a?b#c/", "/new/a%3Fb%23c/?x=1#top"},
		{"/lit/", "/caf%C3%A9%20bar/"},
		{"/mix/c d/", "/a%20b/c%20d/"},
	}
	for _, tc := range tests {
		if got, _, _ := m.ResolveRedirect(tc.path); got != tc.want {
			t.Errorf("ResolveRedirect(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestMiddlewareQueryBeforeFragment(t *testing.T) {
	m := mwManifest()
	m.Redirects = []Redirect{{From: "/a", To: "https://other.example/x?k=1#top"}}
	rec, _ := serve(t, m, Options{}, "GET", "http://example.com/a?q=2", nil)
	if got := rec.Header().Get("Location"); got != "https://other.example/x?k=1&q=2#top" {
		t.Errorf("Location = %q", got)
	}
}
