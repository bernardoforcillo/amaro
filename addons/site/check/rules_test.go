package check_test

import (
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/bernardoforcillo/amaro/addons/site"
	"github.com/bernardoforcillo/amaro/addons/site/check"
)

var buildDate = time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

func page(path string) site.Route {
	file := strings.Trim(path, "/")
	if file == "" {
		file = "index"
	}
	return site.Route{Path: path, File: file + ".html", Kind: site.KindStatic, Index: true}
}

func hidden(path string) site.Route {
	r := page(path)
	r.Index = false
	return r
}

func manifest(routes []site.Route, redirects ...site.Redirect) *site.Manifest {
	return &site.Manifest{
		Version: 2, Origin: "https://example.com", AliasHosts: []string{"www.example.com"},
		GeneratedAt: buildDate, Routes: routes, Redirects: redirects,
	}
}

func redirect(from, to string) site.Redirect { return site.Redirect{From: from, To: to} }

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// dist builds a build directory from "file in build" -> "file in testdata".
func dist(t *testing.T, files map[string]string) fstest.MapFS {
	t.Helper()
	fsys := fstest.MapFS{}
	for name, src := range files {
		fsys[name] = &fstest.MapFile{Data: fixture(t, src)}
	}
	return fsys
}

// only runs the default rules and keeps the findings of one of them.
func only(in check.Input, id string) []check.Finding {
	var out []check.Finding
	for _, f := range check.Run(in, check.DefaultRules()).Findings {
		if f.Rule == id {
			out = append(out, f)
		}
	}
	return out
}

func paths(fs []check.Finding) []string {
	out := []string{}
	for _, f := range fs {
		out = append(out, f.Path)
	}
	return out
}

func TestRules(t *testing.T) {
	two := []site.Route{page("/"), page("/about")}
	html := func(src string) fstest.MapFS { return dist(t, map[string]string{"index.html": "html/" + src}) }
	sitemap := func(src string) fstest.MapFS { return dist(t, map[string]string{"sitemap.xml": "sitemap/" + src}) }
	dated := func(dates ...string) *site.Manifest {
		var rs []site.Route
		for i, d := range dates {
			r := page("/p" + string(rune('a'+i)))
			r.Lastmod = d
			rs = append(rs, r)
		}
		return manifest(rs)
	}
	canonical := func(to string, extra ...site.Redirect) *site.Manifest {
		a := page("/a")
		a.Canonical = to
		return manifest([]site.Route{a, page("/b"), hidden("/private")}, extra...)
	}
	private := []site.Route{page("/"), page("/about"), hidden("/private"),
		{Path: "/u/:id", File: "u.html", Kind: site.KindDynamic}}
	heavy := func(n int) fstest.MapFS { return fstest.MapFS{"index.html": {Data: make([]byte, n)}} }
	root := manifest([]site.Route{page("/")})

	tests := []struct {
		name string
		rule string
		in   check.Input
		want []string // finding paths
	}{
		{"url lost", "url-lost", check.Input{Manifest: manifest(two), Baseline: &check.Baseline{Paths: []string{"/gone", "/about"}}}, []string{"/gone"}},
		{"url lost reported once", "url-lost", check.Input{Manifest: manifest(two), Baseline: &check.Baseline{Paths: []string{"/gone", "/gone/"}}}, []string{"/gone"}},
		{"url kept by redirect", "url-lost", check.Input{Manifest: manifest(two, redirect("/gone", "/about")), Baseline: &check.Baseline{Paths: []string{"/gone"}}}, nil},
		{"url lost without baseline", "url-lost", check.Input{Manifest: manifest(two)}, nil},

		{"chain", "redirect-chain", check.Input{Manifest: manifest(two, redirect("/a", "/b"), redirect("/b", "/about"))}, []string{"/a"}},
		{"chain through own origin URL", "redirect-chain", check.Input{Manifest: manifest(two, redirect("/a", "https://www.example.com/b"), redirect("/b", "/about"))}, []string{"/a"}},
		{"chain from pattern with literal target", "redirect-chain", check.Input{Manifest: manifest(two, redirect("/x/:id", "/b"), redirect("/b", "/about"))}, []string{"/x/:id"}},
		{"chain clean", "redirect-chain", check.Input{Manifest: manifest(two, redirect("/a", "/about"), redirect("/b", "/about"))}, nil},
		{"chain ends at external URL", "redirect-chain", check.Input{Manifest: manifest(two, redirect("/a", "https://other.example.org/b"), redirect("/b", "/about"))}, nil},
		{"chain ignores parameter targets", "redirect-chain", check.Input{Manifest: manifest(two, redirect("/x/:id", "/y/:id"), redirect("/y/:id", "/about"))}, nil},

		{"loop", "redirect-loop", check.Input{Manifest: manifest(two, redirect("/a", "/b"), redirect("/b", "/a"))}, []string{"/a"}},
		{"loop is not also a chain", "redirect-chain", check.Input{Manifest: manifest(two, redirect("/a", "/b"), redirect("/b", "/a"))}, nil},
		{"loop through pattern", "redirect-loop", check.Input{Manifest: manifest(two, redirect("/x/*r", "/x/home"))}, []string{"/x/*r"}},
		{"loop that never ends", "redirect-loop", check.Input{Manifest: manifest(two, redirect("/old", "/x/a"), redirect("/x/*r", "/x/y/*r"))}, []string{"/old"}},
		{"loop clean", "redirect-loop", check.Input{Manifest: manifest(two, redirect("/a", "/b"), redirect("/b", "/about"))}, nil},

		{"shadow static", "redirect-shadow", check.Input{Manifest: manifest(two, redirect("/about", "/"))}, []string{"/about"}},
		{"shadow by pattern", "redirect-shadow", check.Input{Manifest: manifest([]site.Route{page("/"), page("/blog/post")}, redirect("/blog/:slug", "/"))}, []string{"/blog/post"}},
		{"shadow dynamic", "redirect-shadow", check.Input{Manifest: manifest(private, redirect("/u/:id", "/"))}, []string{"/u/:id"}},
		{"shadow clean", "redirect-shadow", check.Input{Manifest: manifest(private, redirect("/u/old", "/"))}, nil},

		{"canonical missing", "canonical-target", check.Input{Manifest: canonical("/nope")}, []string{"/a"}},
		{"canonical noindex", "canonical-target", check.Input{Manifest: canonical("/private")}, []string{"/a"}},
		{"canonical redirect", "canonical-target", check.Input{Manifest: canonical("/old", redirect("/old", "/b"))}, []string{"/a"}},
		{"canonical not normalized", "canonical-target", check.Input{Manifest: canonical("/b/")}, []string{"/a"}},
		{"canonical absolute URL", "canonical-target", check.Input{Manifest: canonical("https://example.com/b")}, []string{"/a"}},
		{"canonical clean", "canonical-target", check.Input{Manifest: canonical("/b")}, nil},

		{"sitemap fragment", "sitemap-fragment", check.Input{Manifest: manifest(two), Dist: sitemap("fragment.xml")}, []string{"/about"}},
		{"sitemap fragment clean", "sitemap-fragment", check.Input{Manifest: manifest(two), Dist: sitemap("clean.xml")}, nil},
		{"sitemap missing", "sitemap-fragment", check.Input{Manifest: manifest(two), Dist: fstest.MapFS{}}, nil},
		{"sitemap unreadable", "sitemap-fragment", check.Input{Manifest: manifest(two), Dist: fstest.MapFS{"sitemap.xml": {Data: []byte("<urlset><url>")}}}, []string{"/sitemap.xml"}},
		{"sitemap index", "sitemap-fragment", check.Input{Manifest: manifest(two), Dist: dist(t, map[string]string{"sitemap.xml": "sitemap/index.xml", "sitemap-pages.xml": "sitemap/fragment.xml"})}, []string{"/about"}},
		{"sitemap noindex", "sitemap-noindex", check.Input{Manifest: manifest(private), Dist: sitemap("noindex.xml")}, []string{"/private", "/u/42"}},
		{"sitemap noindex clean", "sitemap-noindex", check.Input{Manifest: manifest(private), Dist: sitemap("clean.xml")}, nil},

		{"lastmod uniform", "lastmod-uniform", check.Input{Manifest: dated("2026-01-02", "2026-01-02T08:00:00Z")}, []string{""}},
		{"lastmod varied", "lastmod-uniform", check.Input{Manifest: dated("2026-01-02", "2026-03-04")}, nil},
		{"lastmod single", "lastmod-uniform", check.Input{Manifest: dated("2026-01-02", "")}, nil},
		{"lastmod build date", "lastmod-build-date", check.Input{Manifest: dated("2026-12-25", "2026-12-25T01:00:00Z", "2026-01-02"), BuildDate: buildDate}, []string{""}},
		{"lastmod half build date", "lastmod-build-date", check.Input{Manifest: dated("2026-12-25", "2026-01-02"), BuildDate: buildDate}, nil},
		{"lastmod no build date", "lastmod-build-date", check.Input{Manifest: dated("2026-12-25")}, nil},

		{"title missing", "title-missing", check.Input{Manifest: root, Dist: html("no-title.html")}, []string{"/"}},
		{"title present", "title-missing", check.Input{Manifest: root, Dist: html("ok.html")}, nil},
		{"title decoys", "title-missing", check.Input{Manifest: root, Dist: html("decoys.html")}, []string{"/"}},
		{"title unusual markup", "title-missing", check.Input{Manifest: root, Dist: html("unusual.html")}, nil},
		{"title file missing", "title-missing", check.Input{Manifest: root, Dist: fstest.MapFS{}}, []string{"/"}},
		{"title noindex", "title-missing", check.Input{Manifest: manifest([]site.Route{hidden("/")}), Dist: html("no-title.html")}, nil},
		{"description missing", "description-missing", check.Input{Manifest: root, Dist: html("no-description.html")}, []string{"/"}},
		{"description present", "description-missing", check.Input{Manifest: root, Dist: html("ok.html")}, nil},
		{"description decoys", "description-missing", check.Input{Manifest: root, Dist: html("decoys.html")}, []string{"/"}},
		{"description unusual markup", "description-missing", check.Input{Manifest: root, Dist: html("unusual.html")}, nil},

		{"weight default", "html-weight", check.Input{Manifest: root, Dist: heavy(300*1024 + 1)}, []string{"/"}},
		{"weight at limit", "html-weight", check.Input{Manifest: root, Dist: heavy(300 * 1024)}, nil},
		{"weight custom", "html-weight", check.Input{Manifest: root, Dist: heavy(11), HTMLWeightLimit: 10}, []string{"/"}},

		{"schema invalid", "manifest-schema", check.Input{Manifest: &site.Manifest{Version: 1, Origin: "https://example.com"}}, []string{""}},
		{"schema missing manifest", "manifest-schema", check.Input{}, []string{""}},
		{"schema clean", "manifest-schema", check.Input{Manifest: manifest(two)}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := only(tc.in, tc.rule)
			if want := append([]string{}, tc.want...); !slices.Equal(paths(got), want) {
				t.Errorf("%s paths = %q, want %q (%+v)", tc.rule, paths(got), want, got)
			}
		})
	}
}

func TestDefaultRulesTable(t *testing.T) {
	const g = "https://developers.google.com/search/docs/"
	want := []struct {
		id     string
		level  check.Level
		source string
	}{
		{"url-lost", "error", g + "crawling-indexing/site-move-with-url-changes"},
		{"redirect-chain", "error", g + "crawling-indexing/301-redirects"},
		{"redirect-loop", "error", g + "crawling-indexing/301-redirects"},
		{"redirect-shadow", "error", g + "crawling-indexing/301-redirects"},
		{"canonical-target", "error", g + "crawling-indexing/consolidate-duplicate-urls"},
		{"sitemap-fragment", "error", g + "crawling-indexing/sitemaps/build-sitemap"},
		{"sitemap-noindex", "error", g + "crawling-indexing/sitemaps/build-sitemap"},
		{"lastmod-uniform", "warn", g + "crawling-indexing/sitemaps/build-sitemap"},
		{"lastmod-build-date", "warn", g + "crawling-indexing/sitemaps/build-sitemap"},
		{"title-missing", "error", g + "appearance/title-link"},
		{"description-missing", "error", g + "appearance/snippet"},
		{"html-weight", "warn", g + "crawling-indexing/googlebot"},
		{"manifest-schema", "error", "https://raw.githubusercontent.com/bernardoforcillo/amaro/main/addons/site/schema/site-manifest.v2.schema.json"},
	}
	rules := check.DefaultRules()
	if len(rules) != len(want) {
		t.Fatalf("got %d rules, want %d", len(rules), len(want))
	}
	for i, w := range want {
		r := rules[i]
		if r.ID != w.id || r.Level != w.level || r.Source != w.source || r.Check == nil {
			t.Errorf("rule %d = %s %s %s, want %v", i, r.ID, r.Level, r.Source, w)
		}
	}
}

func TestUrlLostHonoursRedirectPatterns(t *testing.T) {
	m := manifest([]site.Route{page("/")}, redirect("/blog/:slug", "/"), redirect("/docs/*rest", "/"))
	in := check.Input{Manifest: m, Baseline: &check.Baseline{Paths: []string{
		"/blog/hello", "/docs/a/b", "/blog/a/b",
	}}}
	if got := paths(only(in, "url-lost")); !slices.Equal(got, []string{"/blog/a/b"}) {
		t.Errorf("lost = %q, want only /blog/a/b", got)
	}
}

// The inputs are the table of site.TestNormalizePathTable: whatever the server
// would normalize a request to, url-lost looks up too.
func TestNormalizationSharedWithServer(t *testing.T) {
	tests := []struct{ in, policy string }{
		{"/a/", "never"}, {"/a//b/", "never"}, {"/a", "always"}, {"/", "never"}, {"/", "always"},
		{"/a/../b", "never"}, {"/a.md", "always"}, {"/a//b", "always"}, {"", "never"},
		{"/a/", "ignore"}, {"/a", "ignore"}, {"/a/", ""}, {"/../..", "never"},
	}
	for _, tc := range tests {
		route := page(site.NormalizePath(tc.in, tc.policy))
		m := manifest([]site.Route{route})
		m.TrailingSlash = tc.policy
		in := check.Input{Manifest: m, Baseline: &check.Baseline{Paths: []string{tc.in}}}
		if got := only(in, "url-lost"); len(got) != 0 {
			t.Errorf("%q (%q): lost with route %q: %+v", tc.in, tc.policy, route.Path, got)
		}
	}

	in := check.Input{
		Manifest: manifest([]site.Route{page("/a")}),
		Baseline: &check.Baseline{Paths: []string{"/a/"}},
	}
	if got := only(in, "url-lost"); len(got) != 0 {
		t.Errorf("baseline /a/ with route /a: %+v", got)
	}

	// "ignore" serves a route with and without its trailing slash.
	m := manifest([]site.Route{page("/a")})
	m.TrailingSlash = "ignore"
	in = check.Input{Manifest: m, Baseline: &check.Baseline{Paths: []string{"/a/"}}}
	if got := only(in, "url-lost"); len(got) != 0 {
		t.Errorf("ignore: baseline /a/ with route /a: %+v", got)
	}
}

func TestUrlLostKeptPaths(t *testing.T) {
	about := page("/about")
	about.Alternates = []site.Alternate{{Path: "/about.md", Type: "text/markdown"}}
	routes := []site.Route{page("/"), about, {Path: "/u/:id", File: "u.html", Kind: site.KindDynamic}}
	build := fstest.MapFS{}
	for _, name := range []string{"index.html", "about.html", "about.html.br", "about.md", "u.html",
		"files/cv.pdf", "files/cv.pdf.gz", "site-manifest.json"} {
		build[name] = &fstest.MapFile{Data: []byte("x")}
	}

	tests := []struct {
		name      string
		old       string
		redirects []site.Redirect
		lost      bool
	}{
		{name: "a static route", old: "/about/"},
		{name: "b alternate", old: "/about.md"},
		{name: "c dynamic pattern", old: "/u/42", lost: true},
		{name: "c too many segments", old: "/u/42/x", lost: true},
		{name: "d build file", old: "/files/cv.pdf"},
		{name: "d directory", old: "/files", lost: true},
		{name: "d dot segments stay inside the build", old: "/../../files/cv.pdf"},
		{name: "d missing file", old: "/files/gone.pdf", lost: true},
		{name: "d route file behind a clean URL", old: "/about.html", lost: true},
		{name: "d dynamic shell", old: "/u.html", lost: true},
		{name: "d brotli sidecar", old: "/about.html.br", lost: true},
		{name: "d gzip sidecar", old: "/files/cv.pdf.gz", lost: true},
		{name: "d manifest is served", old: "/site-manifest.json"},
		{name: "e to route file", old: "/old", redirects: []site.Redirect{redirect("/old", "https://example.com/about.html")}, lost: true},
		{name: "e to static", old: "/old", redirects: []site.Redirect{redirect("/old", "/about")}},
		{name: "e to alternate", old: "/old", redirects: []site.Redirect{redirect("/old", "/about.md")}},
		{name: "e to dynamic", old: "/old/7", redirects: []site.Redirect{redirect("/old/:id", "/u/:id")}, lost: true},
		{name: "e to file", old: "/cv", redirects: []site.Redirect{redirect("/cv", "/files/cv.pdf")}},
		{name: "e chain", old: "/old", redirects: []site.Redirect{redirect("/old", "/older"), redirect("/older", "/about")}},
		{name: "e other host", old: "/old", redirects: []site.Redirect{redirect("/old", "https://other.example.org/x")}},
		{name: "redirect to missing", old: "/old", redirects: []site.Redirect{redirect("/old", "/nope")}, lost: true},
		{name: "redirect by pattern to missing", old: "/old/7", redirects: []site.Redirect{redirect("/old/:id", "/new/:id")}, lost: true},
		{name: "redirect chain to missing", old: "/old", redirects: []site.Redirect{redirect("/old", "/older"), redirect("/older", "/nope")}, lost: true},
		{name: "redirect loop", old: "/old", redirects: []site.Redirect{redirect("/old", "/older"), redirect("/older", "/old")}, lost: true},
		{name: "redirect never ends", old: "/old/x", redirects: []site.Redirect{redirect("/old/*r", "/old/y/*r")}, lost: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := check.Input{
				Manifest: manifest(routes, tc.redirects...),
				Dist:     build,
				Baseline: &check.Baseline{Paths: []string{tc.old}},
			}
			if got := only(in, "url-lost"); (len(got) != 0) != tc.lost {
				t.Errorf("%s: findings %+v, want lost = %v", tc.old, got, tc.lost)
			}
		})
	}
}

func TestUrlLostDynamicOnly(t *testing.T) {
	m := manifest([]site.Route{page("/"), {Path: "/*path", File: "app.html", Kind: site.KindDynamic}},
		redirect("/moved", "/nowhere"), redirect("/kept", "/"))
	in := check.Input{Manifest: m, Baseline: &check.Baseline{Source: "prev", Paths: []string{"/about", "/moved", "/kept", "/"}}}
	got := only(in, "url-lost")
	if !slices.Equal(paths(got), []string{"/about", "/moved"}) {
		t.Fatalf("lost = %+v, want /about and /moved", got)
	}
	for _, f := range got {
		for _, want := range []string{`dynamic route "/*path"`, "noindex"} {
			if !strings.Contains(f.Message, want) {
				t.Errorf("%s: message %q lacks %q", f.Path, f.Message, want)
			}
		}
	}
}

func TestIgnoreRedirectsEitherSlash(t *testing.T) {
	ignore := func(routes []site.Route, rs ...site.Redirect) *site.Manifest {
		m := manifest(routes, rs...)
		m.TrailingSlash = "ignore"
		return m
	}
	two := []site.Route{page("/"), page("/new")}
	for _, from := range []string{"/old", "/old/"} {
		for _, old := range []string{"/old", "/old/"} {
			in := check.Input{Manifest: ignore(two, redirect(from, "/new")), Baseline: &check.Baseline{Paths: []string{old}}}
			if got := only(in, "url-lost"); len(got) != 0 {
				t.Errorf("from %s, baseline %s: %+v", from, old, got)
			}
		}
	}

	loop := check.Input{Manifest: ignore(two, redirect("/a", "/b/"), redirect("/b", "/a/"))}
	if got := only(loop, "redirect-loop"); len(got) != 1 {
		t.Errorf("loop = %+v, want one", got)
	}
	if got := only(loop, "redirect-chain"); len(got) != 0 {
		t.Errorf("a loop is not a chain: %+v", got)
	}

	// Adding the slash is one hop, not a loop.
	slash := check.Input{Manifest: ignore([]site.Route{page("/a/")}, redirect("/a", "/a/"))}
	for _, rule := range []string{"redirect-loop", "redirect-chain", "redirect-shadow"} {
		if got := only(slash, rule); len(got) != 0 {
			t.Errorf("%s = %+v", rule, got)
		}
	}
}

func TestSitemapNoindexAlternate(t *testing.T) {
	private := hidden("/private")
	private.Alternates = []site.Alternate{{Path: "/private.md", Type: "text/markdown"}}
	in := check.Input{Manifest: manifest([]site.Route{private}), Dist: fstest.MapFS{
		"sitemap.xml": {Data: []byte("<urlset><url><loc>https://example.com/private.md</loc></url></urlset>")},
	}}
	if got := paths(only(in, "sitemap-noindex")); !slices.Equal(got, []string{"/private.md"}) {
		t.Errorf("paths = %q", got)
	}
}

func TestShadowDynamicAcrossSlash(t *testing.T) {
	m := manifest([]site.Route{{Path: "/u/*rest/", File: "u.html", Kind: site.KindDynamic}}, redirect("/u/*rest", "/"))
	m.TrailingSlash = "always"
	if got := only(check.Input{Manifest: m}, "redirect-shadow"); len(got) != 1 {
		t.Errorf("findings = %+v, want one", got)
	}
}
