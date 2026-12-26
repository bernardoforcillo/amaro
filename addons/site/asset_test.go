package site

import (
	"strings"
	"testing"
	"testing/fstest"
)

func testManifest(routes ...Route) *Manifest {
	return &Manifest{Version: 2, Origin: "https://example.com", Routes: routes}
}

func TestIndexUsesPrecompressedSidecars(t *testing.T) {
	fsys := fstest.MapFS{
		"a.html":    {Data: []byte("<p>plain</p>")},
		"a.html.br": {Data: []byte("BR-BYTES")},
		"a.html.gz": {Data: []byte("GZ-BYTES")},
	}
	idx, err := buildIndex(fsys, testManifest(Route{Path: "/a", File: "a.html", Kind: KindStatic, Index: true}))
	if err != nil {
		t.Fatal(err)
	}
	a := idx["/a"]
	if a == nil {
		t.Fatalf("route /a missing, keys: %v", keys(idx))
	}
	if string(a.br) != "BR-BYTES" || string(a.gzip) != "GZ-BYTES" || string(a.body) != "<p>plain</p>" {
		t.Fatalf("unexpected bodies: %q %q %q", a.body, a.br, a.gzip)
	}
	for _, k := range []string{"/a.html.br", "/a.html.gz"} {
		if _, ok := idx[k]; ok {
			t.Errorf("%s must not be served as a resource", k)
		}
	}
	if !strings.HasPrefix(a.etag, `"`) || strings.Contains(a.etag, "-br") {
		t.Errorf("etag = %s", a.etag)
	}
	if a.etagFor("br") != strings.TrimSuffix(a.etag, `"`)+`-br"` {
		t.Errorf("br etag = %s", a.etagFor("br"))
	}
	if a.etagFor("gzip") != strings.TrimSuffix(a.etag, `"`)+`-gz"` {
		t.Errorf("gz etag = %s", a.etagFor("gzip"))
	}
}

func TestIndexGzipsAtStartup(t *testing.T) {
	fsys := fstest.MapFS{
		"b.css":   {Data: []byte(strings.Repeat("body{color:red}", 140))},
		"s.css":   {Data: []byte(strings.Repeat("a", 500))},
		"img.png": {Data: []byte(strings.Repeat("x", 4096))},
	}
	idx, err := buildIndex(fsys, testManifest())
	if err != nil {
		t.Fatal(err)
	}
	if idx["/b.css"].gzip == nil {
		t.Error("2 KiB css should be gzipped")
	}
	if idx["/s.css"].gzip != nil {
		t.Error("500 B css should not be gzipped")
	}
	if idx["/img.png"].gzip != nil {
		t.Error("png should not be gzipped")
	}
}

func TestCacheControlByPath(t *testing.T) {
	fsys := fstest.MapFS{
		"assets/x-abc.js": {Data: []byte("1")},
		"index.html":      {Data: []byte("<p>")},
		"robots.txt":      {Data: []byte("User-agent: *")},
	}
	idx, err := buildIndex(fsys, testManifest(Route{Path: "/", File: "index.html", Kind: KindStatic, Index: true}))
	if err != nil {
		t.Fatal(err)
	}
	if got := idx["/assets/x-abc.js"].cacheControl; got != "public, max-age=31536000, immutable" {
		t.Errorf("asset cache = %q", got)
	}
	if got := idx["/"].cacheControl; got != "no-cache" {
		t.Errorf("index cache = %q", got)
	}
	if got := idx["/robots.txt"].cacheControl; got != "no-cache" {
		t.Errorf("robots cache = %q", got)
	}
}

func TestAlternateLinkAndNoindex(t *testing.T) {
	fsys := fstest.MapFS{
		"p.html": {Data: []byte("<p>")},
		"p.md":   {Data: []byte("# p")},
		"q.html": {Data: []byte("<q>")},
		"d.html": {Data: []byte("<d>")},
		"c.html": {Data: []byte("<c>")},
		"c.md":   {Data: []byte("# c")},
	}
	m := testManifest(
		Route{Path: "/p", File: "p.html", Kind: KindStatic, Index: true, Alternates: []Alternate{{Path: "/p.md", Type: "text/markdown"}}},
		Route{Path: "/q", File: "q.html", Kind: KindStatic, Index: false},
		Route{Path: "/d", File: "d.html", Kind: KindDynamic, Index: true, Headers: map[string]string{"X-A": "b"}},
		Route{Path: "/c", File: "c.html", Kind: KindStatic, Index: true, Canonical: "/canon", Alternates: []Alternate{{Path: "/c.md", Type: "text/markdown"}}},
	)
	idx, err := buildIndex(fsys, m)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := idx["/p.md"].link, `<https://example.com/p>; rel="canonical"`; got != want {
		t.Errorf("link = %q, want %q", got, want)
	}
	if got, want := idx["/c.md"].link, `<https://example.com/canon>; rel="canonical"`; got != want {
		t.Errorf("link = %q, want %q", got, want)
	}
	if idx["/p"].link != "" || idx["/p"].noindex {
		t.Error("indexed route must have no link and no noindex")
	}
	if !idx["/q"].noindex {
		t.Error("index:false route must be noindex")
	}
	if !idx["/d"].noindex {
		t.Error("dynamic route must be noindex")
	}
	if idx["/d"].headers["X-A"] != "b" {
		t.Errorf("route headers lost: %v", idx["/d"].headers)
	}
	if _, ok := idx["/p.html"]; ok {
		t.Error("route file must be keyed by route path only")
	}
}

func keys(m map[string]*asset) []string {
	var k []string
	for key := range m {
		k = append(k, key)
	}
	return k
}

func TestIndexMissingRouteFileIsError(t *testing.T) {
	_, err := buildIndex(fstest.MapFS{}, testManifest(Route{Path: "/a", File: "a.html", Kind: KindStatic, Index: true}))
	if err == nil || !strings.Contains(err.Error(), `"/a"`) || !strings.Contains(err.Error(), `"a.html"`) {
		t.Fatalf("err = %v", err)
	}
}

func TestIndexMissingAlternateFileIsError(t *testing.T) {
	fsys := fstest.MapFS{"a.html": {Data: []byte("<p>")}}
	_, err := buildIndex(fsys, testManifest(Route{Path: "/a", File: "a.html", Kind: KindStatic, Index: true,
		Alternates: []Alternate{{Path: "/a.md", Type: "text/markdown"}}}))
	if err == nil || !strings.Contains(err.Error(), "a.md") {
		t.Fatalf("err = %v", err)
	}
}

func TestIndexCleansRouteFile(t *testing.T) {
	fsys := fstest.MapFS{"a.html": {Data: []byte("<p>")}, "b.html": {Data: []byte("<b>")}}
	idx, err := buildIndex(fsys, testManifest(
		Route{Path: "/a", File: "./a.html", Kind: KindStatic, Index: true},
		Route{Path: "/b", File: "/b.html", Kind: KindStatic, Index: true}))
	if err != nil {
		t.Fatal(err)
	}
	if idx["/a"] == nil || idx["/b"] == nil {
		t.Fatalf("keys: %v", keys(idx))
	}
	if _, ok := idx["/a.html"]; ok {
		t.Error("route file must not also be keyed by name")
	}
}

func TestAlternateOfNoindexRouteIsNoindex(t *testing.T) {
	m := siteManifest()
	m.Routes[1].Index = false
	fsys := siteFS()
	etag := get(t, m, fsys, "GET", "/p.md", nil).Header().Get("ETag")
	for _, c := range []struct {
		method string
		hdr    map[string]string
		code   int
	}{
		{"GET", nil, 200},
		{"HEAD", nil, 200},
		{"GET", map[string]string{"If-None-Match": etag}, 304},
		{"GET", map[string]string{"Range": "bytes=0-3"}, 206},
	} {
		rec := get(t, m, fsys, c.method, "/p.md", c.hdr)
		if rec.Code != c.code {
			t.Errorf("%s %v = %d, want %d", c.method, c.hdr, rec.Code, c.code)
		}
		wantHeader(t, rec, "X-Robots-Tag", "noindex")
		wantHeader(t, rec, "Link", `<https://example.com/p>; rel="canonical"`)
	}
}

func TestLoneCompressedFilesAreServed(t *testing.T) {
	m, fsys := siteManifest(), siteFS()
	fsys["dl/archive.tar.gz"] = &fstest.MapFile{Data: []byte("tar-gz")}
	fsys["sitemap.xml.gz"] = &fstest.MapFile{Data: []byte("xml-gz")}
	fsys["lone.br"] = &fstest.MapFile{Data: []byte("br")}
	for path, want := range map[string][2]string{
		"/dl/archive.tar.gz": {"application/gzip", "tar-gz"},
		"/sitemap.xml.gz":    {"application/gzip", "xml-gz"},
		"/lone.br":           {"application/octet-stream", "br"},
	} {
		rec := get(t, m, fsys, "GET", path, map[string]string{"Accept-Encoding": "br, gzip"})
		if rec.Code != 200 || rec.Body.String() != want[1] {
			t.Errorf("%s = %d %q", path, rec.Code, rec.Body)
			continue
		}
		wantHeader(t, rec, "Content-Type", want[0])
		if got := rec.Header().Get("Content-Encoding"); got != "" {
			t.Errorf("%s: Content-Encoding = %q", path, got)
		}
	}
}

func TestLinkHeaderIsPercentEncoded(t *testing.T) {
	for canonical, want := range map[string]string{
		"/caf\u00e9":      "/caf%C3%A9",
		"/a b>c":          "/a%20b%3Ec",
		"/kept%20;a=1,b@": "/kept%20;a=1,b@",
		"/100%":           "/100%25",
		"/q?x#y":          "/q%3Fx%23y",
	} {
		m, fsys := siteManifest(), siteFS()
		m.Routes[1].Canonical = canonical
		rec := get(t, m, fsys, "GET", "/p.md", nil)
		wantHeader(t, rec, "Link", "<https://example.com"+want+`>; rel="canonical"`)
	}
}
