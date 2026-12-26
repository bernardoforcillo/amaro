package check_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bernardoforcillo/amaro/addons/site/check"
)

const baselineOrigin = "https://example.com"

// serve answers each path with its body, and 404 for any other.
func serve(t *testing.T, bodies map[string]string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := bodies[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(s.Close)
	return s
}

func urlset(locs ...string) string {
	s := `<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`
	for _, l := range locs {
		s += "<url><loc>\n  " + l + "\n</loc></url>"
	}
	return s + "</urlset>"
}

func sitemapIndex(locs ...string) string {
	s := `<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`
	for _, l := range locs {
		s += "<sitemap><loc>" + l + "</loc></sitemap>"
	}
	return s + "</sitemapindex>"
}

const previousManifest = `{"version":2,"origin":"https://example.com","routes":[
	{"path":"/b","file":"b.html","kind":"static","index":true},
	{"path":"/","file":"index.html","kind":"static","index":true},
	{"path":"/u/:id","file":"u.html","kind":"dynamic","index":false}]}`

func load(t *testing.T, client *http.Client, refs ...string) (*check.Baseline, []check.Finding) {
	t.Helper()
	return check.LoadBaseline(context.Background(), refs, baselineOrigin, []string{"www.example.com"}, client)
}

func loaded(t *testing.T, ref, source string, want ...string) {
	t.Helper()
	b, findings := load(t, nil, ref)
	if b == nil || len(findings) != 0 {
		t.Fatalf("%s: baseline %v, findings %+v", ref, b, findings)
	}
	if b.Source != source || !slices.Equal(b.Paths, want) {
		t.Errorf("got %q %q, want %q %q", b.Source, b.Paths, source, want)
	}
}

func TestBaselineFromManifest(t *testing.T) {
	s := serve(t, map[string]string{"/site-manifest.json": previousManifest})
	ref := s.URL + "/site-manifest.json"
	loaded(t, ref, ref, "/", "/b")

	file := filepath.Join(t.TempDir(), "site-manifest.json")
	if err := os.WriteFile(file, []byte(previousManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded(t, file, file, "/", "/b")
}

func TestBaselineFromSitemap(t *testing.T) {
	s := serve(t, map[string]string{"/sitemap.xml": urlset(
		"https://example.com/z",
		"http://EXAMPLE.com:80/a%20b?x=1#top",
		"https://example.com:443/z/",
		"/rel#frag",
		"https://other.example.org/no",
		"https://example.com:8443/no",
		"mailto:someone@example.com",
		"https://example.com",
	)})
	ref := s.URL + "/sitemap.xml"
	loaded(t, ref, ref, "/", "/a b", "/rel", "/z")
}

func TestBaselineFromSitemapIndex(t *testing.T) {
	bodies := map[string]string{
		"/one.xml": urlset("https://example.com/one"),
		"/two.xml": urlset("https://example.com/two", "https://example.com/one"),
	}
	s := serve(t, bodies)
	bodies["/index.xml"] = sitemapIndex(s.URL+"/one.xml", "/two.xml", "https://other.example.org/x.xml")
	ref := s.URL + "/index.xml"
	loaded(t, ref, ref, "/one", "/two")

	// A local index names files of the same directory.
	dir := t.TempDir()
	for name, body := range map[string]string{
		"sitemap.xml": sitemapIndex("https://www.example.com/sub/one.xml"),
		"sub/one.xml": urlset("https://example.com/one"),
	} {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "sitemap.xml")
	loaded(t, file, file, "/one")

	// A child that fails, or that is itself an index, fails the whole ref.
	bodies["/broken.xml"] = sitemapIndex("/one.xml", "/missing.xml")
	bodies["/nested.xml"] = sitemapIndex("/index.xml")
	for _, name := range []string{"/broken.xml", "/nested.xml"} {
		if b, findings := load(t, nil, s.URL+name); b != nil || len(findings) != 1 {
			t.Errorf("%s: baseline %v, findings %+v", name, b, findings)
		}
	}
}

func TestBaselineFirstRefWins(t *testing.T) {
	s := serve(t, map[string]string{
		"/sitemap.xml": urlset("https://example.com/a"),
		"/other.xml":   urlset("https://example.com/other"),
	})
	second := s.URL + "/sitemap.xml"
	b, findings := load(t, nil, s.URL+"/site-manifest.json", second, s.URL+"/other.xml")
	if b == nil || len(findings) != 0 {
		t.Fatalf("baseline %v, findings %+v", b, findings)
	}
	if b.Source != second || !slices.Equal(b.Paths, []string{"/a"}) {
		t.Errorf("got %+v", b)
	}
}

func TestBaselineAliasHostNormalized(t *testing.T) {
	s := serve(t, map[string]string{"/sitemap.xml": urlset("https://www.example.com/a/")})
	ref := s.URL + "/sitemap.xml"
	loaded(t, ref, ref, "/a")
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBaselineTimeoutPerRef(t *testing.T) {
	var deadlines []time.Duration
	client := &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		d, ok := r.Context().Deadline()
		if !ok {
			return nil, errors.New("no deadline")
		}
		deadlines = append(deadlines, time.Until(d))
		return nil, errors.New("down")
	})}
	load(t, client, "https://example.com/1", "https://example.com/2")
	if len(deadlines) != 2 {
		t.Fatalf("requests = %d", len(deadlines))
	}
	for _, d := range deadlines {
		if d <= 9*time.Second || d > 10*time.Second {
			t.Errorf("deadline in %v, want 10s", d)
		}
	}
}

func TestBaselineUnavailableIsWarning(t *testing.T) {
	release := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow":
			select {
			case <-release:
			case <-r.Context().Done():
			}
		case "/500":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, urlset("https://example.com/a"))
		case "/html":
			_, _ = io.WriteString(w, "<!DOCTYPE html><html><body>error page</body></html>")
		case "/json":
			_, _ = io.WriteString(w, `{"error":"not found"}`)
		case "/old-version":
			_, _ = io.WriteString(w, `{"version":1}`)
		case "/truncated":
			_, _ = io.WriteString(w, "<urlset><url><loc>https://example.com/a</loc>")
		case "/huge":
			_, _ = io.WriteString(w, urlset("https://example.com/a"))
			_, _ = io.WriteString(w, strings.Repeat(" ", 50<<20))
		}
	}))
	defer s.Close()
	defer close(release)

	var refs []string
	for _, p := range []string{"/slow", "/500", "/html", "/json", "/old-version", "/truncated", "/huge", "/empty"} {
		refs = append(refs, s.URL+p)
	}
	refs = append(refs, filepath.Join(t.TempDir(), "missing.json"))

	b, findings := load(t, &http.Client{Timeout: time.Second}, refs...)
	if b != nil {
		t.Fatalf("baseline = %+v, want nil", b)
	}
	if len(findings) != 1 {
		t.Fatalf("findings = %+v, want one", findings)
	}
	f := findings[0]
	if f.Rule != "baseline-unavailable" || f.Level != check.LevelWarn || f.Source == "" {
		t.Errorf("finding = %+v", f)
	}
	for _, ref := range refs {
		if !strings.Contains(f.Message, ref) {
			t.Errorf("message does not name %s: %s", ref, f.Message)
		}
	}
	if n := (check.Report{Findings: findings}).Errors(); n != 0 {
		t.Errorf("Errors() = %d", n)
	}
}

func TestBaselineNoRefs(t *testing.T) {
	if b, findings := load(t, nil); b != nil || findings != nil {
		t.Errorf("got %v %+v, want nothing", b, findings)
	}
}

func TestBaselineError(t *testing.T) {
	cause := errors.New("boom")
	err := &check.BaselineError{Source: "prev.json", Err: cause}
	if err.Error() != "prev.json: boom" || !errors.Is(err, cause) {
		t.Errorf("got %q", err)
	}
}

func TestBaselineForeignHostsOnlyFails(t *testing.T) {
	s := serve(t, map[string]string{
		"/foreign.xml":       urlset("https://cdn.example.net/a", "https://cdn.example.net/b"),
		"/foreign-index.xml": sitemapIndex("https://cdn.example.net/one.xml"),
		"/foreign-child.xml": sitemapIndex("/foreign.xml"),
		"/empty.xml":         urlset(),
		"/empty-index.xml":   sitemapIndex(),
		"/empty.json":        `{"version":2,"origin":"https://example.com","routes":[]}`,
		"/good.xml":          urlset("https://example.com/a"),
	})
	for _, p := range []string{"/foreign.xml", "/foreign-index.xml", "/foreign-child.xml"} {
		b, findings := load(t, nil, s.URL+p)
		if b != nil || len(findings) != 1 {
			t.Errorf("%s: baseline %+v, findings %+v", p, b, findings)
			continue
		}
		for _, want := range []string{"no URLs on origin example.com", "cdn.example.net"} {
			if !strings.Contains(findings[0].Message, want) {
				t.Errorf("%s: message %q lacks %q", p, findings[0].Message, want)
			}
		}
	}

	good := s.URL + "/good.xml"
	if b, findings := load(t, nil, s.URL+"/foreign.xml", good); b == nil || b.Source != good || len(findings) != 0 {
		t.Errorf("next ref: baseline %+v, findings %+v", b, findings)
	}

	for _, p := range []string{"/empty.xml", "/empty-index.xml", "/empty.json"} {
		if b, findings := load(t, nil, s.URL+p, good); b == nil || b.Source != s.URL+p || len(b.Paths) != 0 || len(findings) != 0 {
			t.Errorf("%s: baseline %+v, findings %+v", p, b, findings)
		}
	}
}

func TestBaselineHidesCredentials(t *testing.T) {
	bodies := map[string]string{"/sitemap.xml": urlset("https://example.com/a")}
	s := serve(t, bodies)
	signed := func(p string) string {
		return strings.Replace(s.URL, "://", "://user:secret@", 1) + p + "?token=abc#frag"
	}
	bodies["/index.xml"] = sitemapIndex(signed("/missing.xml"))
	bodies["/bad-index.xml"] = sitemapIndex("https://user:secret@example.com:abc/x?token=abc")

	clean := func(where, text string) {
		t.Helper()
		for _, secret := range []string{"user", "secret", "abc", "frag"} {
			if strings.Contains(text, secret) {
				t.Errorf("%s shows %q: %s", where, secret, text)
			}
		}
	}

	ok := signed("/sitemap.xml")
	b, _ := load(t, nil, ok)
	if b == nil || b.Source != s.URL+"/sitemap.xml?…" {
		t.Fatalf("baseline = %+v", b)
	}

	// The default client, a redirect to a signed URL, a bad redirect, a
	// transport failure and an unparseable ref.
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		to := signed("/gone.xml")
		if r.URL.Path == "/bad" {
			to = "https://user:secret@example.com:abc/x?token=abc"
		}
		w.Header().Set("Location", to)
		w.WriteHeader(http.StatusFound)
	}))
	defer redirect.Close()
	down := httptest.NewServer(nil)
	down.Close()

	for _, ref := range []string{
		signed("/nope.xml"),
		signed("/index.xml"),
		signed("/bad-index.xml"),
		redirect.URL + "/to",
		redirect.URL + "/bad",
		strings.Replace(down.URL, "://", "://user:secret@", 1) + "/sitemap.xml?token=abc",
		"https://user:secret@host:abc/sitemap.xml?token=abc",
	} {
		b, findings := load(t, nil, ref)
		if b != nil || len(findings) != 1 {
			t.Errorf("baseline %+v, findings %+v", b, findings)
			continue
		}
		clean("finding", findings[0].Message)
	}

	err := &check.BaselineError{Source: ok, Err: errors.New("boom")}
	clean("BaselineError", err.Error())

	local := filepath.Join(t.TempDir(), "a?b#c.json")
	_, findings := load(t, nil, local)
	if len(findings) != 1 || !strings.Contains(findings[0].Message, local) {
		t.Errorf("local path changed: %+v", findings)
	}
}

func TestBaselineRedactionFailsClosed(t *testing.T) {
	bodies := map[string]string{"/sitemap.xml": urlset("https://example.com/a")}
	s := serve(t, bodies)
	withUser := strings.Replace(s.URL, "://", "://user:secret@", 1)

	// Surrounding space does not turn a URL into a local path.
	b, findings := load(t, nil, "  \t"+withUser+"/sitemap.xml?token=abc\n")
	if b == nil || b.Source != s.URL+"/sitemap.xml?…" || len(findings) != 0 {
		t.Fatalf("baseline %+v, findings %+v", b, findings)
	}

	tests := []struct{ ref, shown string }{
		{"  " + withUser + "/nope.xml?token=abc", s.URL + "/nope.xml?…: "},
		{"ftp://user:secret@127.0.0.1/x?token=abc#frag", "ftp://127.0.0.1/x?…: unsupported URL scheme"},
		{"://user:secret@host/x?token=abc", "<redacted url>: "},
		{"ht tp://user:secret@host/x?token=abc", "<redacted url>: "},
		{"https://user:secret@host/%zz?token=abc", "<redacted url>: "},
		{"https://user:12/secret@host/x?token=abc", "<redacted url>: "},
		{"https://user:12#secret@host/x?token=abc", "<redacted url>: "},
		{"file:user:secret://x?token=abc", "<redacted url>: "},
	}
	for _, tc := range tests {
		b, findings := load(t, nil, tc.ref)
		if b != nil || len(findings) != 1 {
			t.Errorf("baseline %+v, findings %+v", b, findings)
			continue
		}
		message := findings[0].Message
		if !strings.Contains(message, tc.shown) {
			t.Errorf("message %q lacks %q", message, tc.shown)
		}
		err := (&check.BaselineError{Source: tc.ref, Err: errors.New("boom")}).Error()
		for _, secret := range []string{"user", "secret", "abc", "frag", "%E2"} {
			if strings.Contains(message, secret) || strings.Contains(err, secret) {
				t.Errorf("%q shown: %s / %s", secret, message, err)
			}
		}
	}
}

func TestBaselineRedactsEveryURLShape(t *testing.T) {
	bodies := map[string]string{}
	s := serve(t, bodies)
	// No name is resolved: only the local server answers.
	offline := &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.Hostname() != "127.0.0.1" {
			return nil, errors.New("lookup " + r.URL.Hostname() + ": no such host")
		}
		return http.DefaultTransport.RoundTrip(r)
	})}
	secrets := []string{"user", "secret", "p@ss", "word", "tok", "abc"}
	clean := func(name, ref string) string {
		t.Helper()
		b, findings := load(t, offline, ref)
		if b != nil || len(findings) != 1 {
			t.Errorf("%s: baseline %+v, findings %+v", name, b, findings)
			return ""
		}
		message := findings[0].Message
		shown := message + (&check.BaselineError{Source: ref, Err: errors.New("boom")}).Error()
		shown = strings.ReplaceAll(shown, "site-manifest", "")
		for _, secret := range secrets {
			if strings.Contains(shown, secret) {
				t.Errorf("%s: %q shown: %s", name, secret, shown)
			}
		}
		return message
	}

	for _, ref := range []string{
		"https://user:p@ss/word@host/x",
		"https://tok/en@host/x",
		"https:/user:secret@host/x?token=abc",
		"https:user:secret@host/x",
		"user:secret@host/x?token=abc",
		"//user:secret@host/%zz?token=abc",
	} {
		clean(ref, ref)
	}

	for i, loc := range []string{
		"/s%zz.xml?token=abc",
		"//user:secret@host/%zz?token=abc",
		"https:/user:secret@host/x?token=abc",
		"/user:secret@host/x.xml?token=abc",
	} {
		p := "/index" + string(rune('0'+i)) + ".xml"
		bodies[p] = sitemapIndex(loc)
		clean("remote child "+loc, s.URL+p)
		file := filepath.Join(t.TempDir(), "sitemap.xml")
		if err := os.WriteFile(file, []byte(sitemapIndex(loc)), 0o600); err != nil {
			t.Fatal(err)
		}
		// The temporary directory is named after the test, not a secret.
		b, findings := load(t, offline, file)
		if b != nil || len(findings) != 1 {
			t.Errorf("local child %s: baseline %+v, findings %+v", loc, b, findings)
			continue
		}
		rest := strings.ReplaceAll(findings[0].Message, filepath.Dir(file), "")
		for _, secret := range secrets {
			if strings.Contains(rest, secret) {
				t.Errorf("local child %s: %q shown: %s", loc, secret, rest)
			}
		}
	}

	const windows = `C:\dist\site-manifest.json`
	if _, findings := load(t, offline, windows); len(findings) != 1 || !strings.Contains(findings[0].Message, windows+": open "+windows) {
		t.Errorf("windows path: %+v", findings)
	}
}

// A newer producer, or a stricter Validate, must not disable url-lost.
func TestBaselineManifestReadLeniently(t *testing.T) {
	s := serve(t, map[string]string{
		"/future.json": `{"version":2,"origin":"https://:443","futureField":true,"aliasHosts":["https://x"],
			"routes":[{"path":"/a","kind":"static","canonical":"nope","extra":{"x":1}},
				{"path":"/u/*","kind":"dynamic"}]}`,
		"/v3.json": `{"version":3,"routes":[{"path":"/a","kind":"static"}]}`,
	})
	loaded(t, s.URL+"/future.json", s.URL+"/future.json", "/a")

	b, findings := load(t, nil, s.URL+"/v3.json")
	if b != nil || len(findings) != 1 || !strings.Contains(findings[0].Message, "version") {
		t.Errorf("v3: baseline %+v, findings %+v", b, findings)
	}
}
