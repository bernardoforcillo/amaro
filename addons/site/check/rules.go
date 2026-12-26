package check

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/bernardoforcillo/amaro/addons/site"
)

const (
	searchDocs  = "https://developers.google.com/search/docs/"
	sourceMoves = searchDocs + "crawling-indexing/site-move-with-url-changes"
	source301   = searchDocs + "crawling-indexing/301-redirects"
	sourceDupes = searchDocs + "crawling-indexing/consolidate-duplicate-urls"
	sourceMap   = searchDocs + "crawling-indexing/sitemaps/build-sitemap"
	sourceTitle = searchDocs + "appearance/title-link"
	sourceDesc  = searchDocs + "appearance/snippet"
	sourceBot   = searchDocs + "crawling-indexing/googlebot"
	sourceShape = "https://raw.githubusercontent.com/bernardoforcillo/amaro/main/addons/site/schema/site-manifest.v2.schema.json"

	defaultHTMLWeightLimit = 300 * 1024
	sitemapFile            = "sitemap.xml"
)

// DefaultRules returns the built-in rules. The slice is new on every call, so
// the caller may change levels or drop rules.
func DefaultRules() []Rule {
	rule := func(id string, level Level, source string, check func(Input) []Finding) Rule {
		return Rule{ID: id, Level: level, Source: source, Check: func(in Input) []Finding {
			// Only manifest-schema has something to say about no manifest.
			if in.Manifest == nil && id != "manifest-schema" {
				return nil
			}
			return check(in)
		}}
	}
	return []Rule{
		rule("url-lost", LevelError, sourceMoves, urlLost),
		rule("redirect-chain", LevelError, source301, redirectChain),
		rule("redirect-loop", LevelError, source301, redirectLoop),
		rule("redirect-shadow", LevelError, source301, redirectShadow),
		rule("canonical-target", LevelError, sourceDupes, canonicalTarget),
		rule("sitemap-fragment", LevelError, sourceMap, sitemapFragment),
		rule("sitemap-noindex", LevelError, sourceMap, sitemapNoindex),
		rule("lastmod-uniform", LevelWarn, sourceMap, lastmodUniform),
		rule("lastmod-build-date", LevelWarn, sourceMap, lastmodBuildDate),
		rule("title-missing", LevelError, sourceTitle, titleMissing),
		rule("description-missing", LevelError, sourceDesc, descriptionMissing),
		rule("html-weight", LevelWarn, sourceBot, htmlWeight),
		rule("manifest-schema", LevelError, sourceShape, manifestSchema),
	}
}

func finding(p, format string, args ...any) Finding {
	return Finding{Path: p, Message: fmt.Sprintf(format, args...)}
}

// routeTable maps the normalized path of each route of one of the kinds.
func routeTable(m *site.Manifest, kinds ...string) map[string]site.Route {
	t := map[string]site.Route{}
	for _, r := range m.Routes {
		if slices.Contains(kinds, r.Kind) {
			t[site.NormalizePath(r.Path, m.TrailingSlash)] = r
		}
	}
	return t
}

// lookupPath finds a normalized path the way the server does: under "ignore"
// a URL answers with and without its trailing slash.
func lookupPath[V any](m *site.Manifest, t map[string]V, p string) (V, bool) {
	r, ok := t[p]
	if !ok && m.TrailingSlash == site.TrailingSlashIgnore && p != "/" {
		if trimmed, had := strings.CutSuffix(p, "/"); had {
			r, ok = t[trimmed]
		} else {
			r, ok = t[p+"/"]
		}
	}
	return r, ok
}

func urlLost(in Input) []Finding {
	if in.Baseline == nil {
		return nil
	}
	m := in.Manifest
	served := servedPaths(in)
	seen := map[string]bool{}
	var out []Finding
	for _, old := range in.Baseline.Paths {
		p := site.NormalizePath(old, m.TrailingSlash)
		if seen[p] {
			continue
		}
		seen[p] = true
		if served(p) {
			continue
		}
		end, redirected, kept := redirectKeeps(m, p, served)
		if kept {
			continue
		}
		message := fmt.Sprintf("published before (%s) but is now neither served nor redirected to a page that is", in.Baseline.Source)
		if r, ok := matchDynamic(m, end); ok && end != "" {
			now := "now served only"
			if redirected {
				now = fmt.Sprintf("now redirected to %q, served only", end)
			}
			message = fmt.Sprintf("published before (%s) but is %s by dynamic route %q, which is noindex", in.Baseline.Source, now, r.Path)
		}
		out = append(out, Finding{Path: p, Message: message})
	}
	return out
}

// servedPaths returns whether this build answers a normalized path with a page
// that can be indexed: a static route, an alternate or a file. A dynamic route
// does not count, since it is always served with noindex.
func servedPaths(in Input) func(p string) bool {
	m := in.Manifest
	routes := routeTable(m, site.KindStatic)
	for _, r := range m.Routes {
		for _, a := range r.Alternates {
			routes[site.NormalizePath(a.Path, m.TrailingSlash)] = r
		}
	}
	files := publicFiles(in)
	return func(p string) bool {
		if _, ok := lookupPath(m, routes, p); ok {
			return true
		}
		_, ok := lookupPath(m, files, p)
		return ok
	}
}

// redirectKeeps follows the redirects from p. kept reports whether they end on
// a served path or leave the site; a loop or an endless chain keeps nothing.
// end is the last path reached, and redirected whether it is not p.
func redirectKeeps(m *site.Manifest, p string, served func(string) bool) (end string, redirected, kept bool) {
	cur := p
	// Parameters can produce a new path on every hop, so bound the walk: a
	// loop runs out of hops too.
	for hops := 0; hops <= len(m.Redirects); hops++ {
		next, _, ok := m.ResolveRedirect(cur)
		if !ok {
			return cur, hops > 0, hops > 0 && served(cur)
		}
		local, ok := localPath(m, next, true)
		if !ok {
			return cur, true, true // moved to another host
		}
		cur = local
	}
	return "", true, false
}

// trimSlash drops a trailing slash, "/" aside.
func trimSlash(p string) string {
	if p == "/" {
		return p
	}
	return strings.TrimSuffix(p, "/")
}

// matchDynamic returns the first dynamic route whose pattern matches p. Like
// the server, it ignores a trailing slash on both.
func matchDynamic(m *site.Manifest, p string) (site.Route, bool) {
	for _, r := range m.Routes {
		if r.Kind == site.KindDynamic {
			if _, ok := site.MatchPattern(trimSlash(r.Path), trimSlash(p)); ok {
				return r, true
			}
		}
	}
	return site.Route{}, false
}

// publicFiles is the server's own list of the files it serves by name. A build
// that cannot be walked has none, so url-lost fails rather than passes.
func publicFiles(in Input) map[string]string {
	if in.Dist == nil {
		return nil
	}
	var names []string
	err := fs.WalkDir(in.Dist, ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			names = append(names, name)
		}
		return err
	})
	if err != nil {
		return nil
	}
	return in.Manifest.PublicFiles(names)
}

// isPattern reports whether a path has ":name" or "*name" segments.
func isPattern(p string) bool {
	for _, s := range strings.Split(p, "/") {
		if len(s) > 1 && (s[0] == ':' || s[0] == '*') {
			return true
		}
	}
	return false
}

// ownHost reports whether host is the origin's or one of its aliases.
func ownHost(m *site.Manifest, host string) bool {
	name := func(h string) string {
		u := url.URL{Host: h}
		return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	}
	if o, err := url.Parse(m.Origin); err == nil && name(o.Host) == name(host) {
		return true
	}
	return slices.ContainsFunc(m.AliasHosts, func(a string) bool { return name(a) == name(host) })
}

// localPath returns the decoded, normalized path a redirect target leads to on
// this site, and false for a URL on another host. escaped says whether a
// rooted target is percent-encoded, as ResolveRedirect returns it, or is the
// decoded text of the manifest.
func localPath(m *site.Manifest, to string, escaped bool) (string, bool) {
	var p string
	if strings.HasPrefix(to, "/") {
		p = to
		if i := strings.IndexAny(p, "?#"); i >= 0 {
			p = p[:i]
		}
		if escaped {
			if d, err := url.PathUnescape(p); err == nil {
				p = d
			}
		}
	} else {
		u, err := url.Parse(to)
		if err != nil || !ownHost(m, u.Host) {
			return "", false
		}
		p = u.Path
	}
	return site.NormalizePath(p, m.TrailingSlash), true
}

// walkRedirects follows every redirect with a literal target.
func walkRedirects(m *site.Manifest) (chains, loops []Finding) {
	reported := map[string]bool{}
	for _, r := range m.Redirects {
		cur, ok := localPath(m, r.To, false)
		if !ok || isPattern(cur) {
			continue
		}
		var visited []string
		if !isPattern(r.From) {
			visited = []string{r.From}
		}
		hops, endless, cycle := 0, false, []string(nil)
		for {
			if i := slices.Index(visited, cur); i >= 0 {
				cycle = visited[i:]
				break
			}
			next, _, ok := m.ResolveRedirect(cur)
			if !ok {
				break
			}
			// Parameters can produce a new path on every hop, so bound the walk.
			if hops++; hops > len(m.Redirects) {
				endless = true
				break
			}
			visited = append(visited, cur)
			if cur, ok = localPath(m, next, true); !ok {
				break
			}
		}
		inCycle := slices.ContainsFunc(cycle, func(p string) bool {
			_, match := site.MatchPattern(r.From, p)
			if !match && m.TrailingSlash == site.TrailingSlashIgnore {
				_, match = site.MatchPattern(trimSlash(r.From), trimSlash(p))
			}
			return match
		})
		switch {
		case inCycle:
			members := slices.Clone(cycle)
			slices.Sort(members)
			if key := strings.Join(members, "\n"); !reported[key] {
				reported[key] = true
				loops = append(loops, finding(r.From, "redirect loop: %s", strings.Join(append(slices.Clone(cycle), cycle[0]), " -> ")))
			}
		case endless:
			loops = append(loops, finding(r.From, "redirect to %q never reaches a page", r.To))
		case hops > 0:
			chains = append(chains, finding(r.From, "redirects to %q, which is redirected again; point it at the final URL", r.To))
		}
	}
	return chains, loops
}

func redirectChain(in Input) []Finding {
	chains, _ := walkRedirects(in.Manifest)
	return chains
}

func redirectLoop(in Input) []Finding {
	_, loops := walkRedirects(in.Manifest)
	return loops
}

// redirectShadow reports routes that the server can never show, because a
// redirect answers first.
func redirectShadow(in Input) []Finding {
	m := in.Manifest
	var out []Finding
	for _, r := range m.Routes {
		if r.Kind == site.KindStatic {
			if to, _, ok := m.ResolveRedirect(site.NormalizePath(r.Path, m.TrailingSlash)); ok {
				out = append(out, finding(r.Path, "static route is never served: it is redirected to %q", to))
			}
			continue
		}
		for _, d := range m.Redirects {
			if trimSlash(d.From) == trimSlash(r.Path) {
				out = append(out, finding(r.Path, "dynamic route is never served: it is redirected to %q", d.To))
			}
		}
	}
	return out
}

func canonicalTarget(in Input) []Finding {
	m := in.Manifest
	static := routeTable(m, site.KindStatic)
	var out []Finding
	for _, r := range m.Routes {
		c := r.Canonical
		if r.Kind != site.KindStatic || c == "" {
			continue
		}
		bad := func(why string) {
			out = append(out, finding(r.Path, "canonical %q %s", c, why))
		}
		if !strings.HasPrefix(c, "/") || strings.HasPrefix(c, "//") {
			bad("must be a route path: the server puts the origin in front of it")
			continue
		}
		p := site.NormalizePath(c, m.TrailingSlash)
		if _, _, ok := m.ResolveRedirect(p); ok || p != c {
			bad("points to a redirect")
			continue
		}
		switch target, ok := lookupPath(m, static, p); {
		case !ok:
			bad("points to a missing route")
		case !target.Index:
			bad("points to a route with index:false")
		}
	}
	return out
}

// sitemapURLs returns the URLs of the build's sitemap. A build without one has
// none; a sitemap that cannot be read is an error.
func sitemapURLs(in Input) ([]string, error) {
	if in.Dist == nil {
		return nil, nil
	}
	type entry struct {
		Loc string `xml:"loc"`
	}
	type document struct {
		URLs     []entry `xml:"url"`
		Sitemaps []entry `xml:"sitemap"`
	}
	read := func(name string) (document, error) {
		var d document
		data, err := fs.ReadFile(in.Dist, name)
		if err != nil {
			return d, err
		}
		if err := xml.Unmarshal(data, &d); err != nil {
			return d, fmt.Errorf("%s: %w", name, err)
		}
		return d, nil
	}

	root, err := read(sitemapFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	docs := []document{root}
	for _, s := range root.Sitemaps {
		u, err := url.Parse(strings.TrimSpace(s.Loc))
		if err != nil || !ownHost(in.Manifest, u.Host) {
			continue
		}
		child, err := read(strings.TrimPrefix(path.Clean("/"+u.Path), "/"))
		if errors.Is(err, fs.ErrNotExist) {
			continue // served by something other than this build
		}
		if err != nil {
			return nil, err
		}
		docs = append(docs, child)
	}

	var out []string
	for _, d := range docs {
		for _, e := range d.URLs {
			out = append(out, strings.TrimSpace(e.Loc))
		}
	}
	return out, nil
}

func sitemapFragment(in Input) []Finding {
	locs, err := sitemapURLs(in)
	if err != nil {
		return []Finding{finding("/"+sitemapFile, "cannot read the sitemap: %v", err)}
	}
	var out []Finding
	for _, loc := range locs {
		if !strings.Contains(loc, "#") {
			continue
		}
		p := loc
		if u, err := url.Parse(loc); err == nil {
			p = u.Path
		}
		out = append(out, finding(p, "sitemap URL %q has a fragment", loc))
	}
	return out
}

func sitemapNoindex(in Input) []Finding {
	// An unreadable sitemap is reported by sitemap-fragment.
	locs, err := sitemapURLs(in)
	if err != nil {
		return nil
	}
	m := in.Manifest
	routes := routeTable(m, site.KindStatic, site.KindDynamic)
	// An alternate is served with its route's noindex.
	for _, r := range m.Routes {
		for _, alt := range r.Alternates {
			routes[site.NormalizePath(alt.Path, m.TrailingSlash)] = r
		}
	}
	files := publicFiles(in)
	var out []Finding
	for _, loc := range locs {
		u, err := url.Parse(loc)
		if err != nil || (u.Host != "" && !ownHost(m, u.Host)) {
			continue
		}
		p := site.NormalizePath(u.Path, m.TrailingSlash)
		if r, ok := lookupPath(m, routes, p); ok {
			if !r.Index {
				out = append(out, finding(p, "sitemap lists %q, served with noindex by a route with index:false", loc))
			}
			continue
		}
		// A file of the build wins over a dynamic route.
		if _, ok := lookupPath(m, files, p); ok {
			continue
		}
		if r, ok := matchDynamic(m, p); ok {
			out = append(out, finding(p, "sitemap lists %q, served by dynamic route %q with noindex", loc, r.Path))
		}
	}
	return out
}

// lastmodDates returns the calendar date of every route that has a lastmod.
func lastmodDates(m *site.Manifest) []string {
	var out []string
	for _, r := range m.Routes {
		if len(r.Lastmod) >= len("2006-01-02") {
			out = append(out, r.Lastmod[:len("2006-01-02")])
		}
	}
	return out
}

func lastmodUniform(in Input) []Finding {
	dates := lastmodDates(in.Manifest)
	if len(dates) < 2 || slices.ContainsFunc(dates, func(d string) bool { return d != dates[0] }) {
		return nil
	}
	return []Finding{finding("", "all %d lastmod values are %s; they should say when each page changed", len(dates), dates[0])}
}

func lastmodBuildDate(in Input) []Finding {
	if in.BuildDate.IsZero() {
		return nil
	}
	build := in.BuildDate.Format("2006-01-02")
	dates := lastmodDates(in.Manifest)
	n := 0
	for _, d := range dates {
		if d == build {
			n++
		}
	}
	if 2*n <= len(dates) {
		return nil
	}
	return []Finding{finding("", "%d of %d lastmod values are the build date %s; use the date the content changed", n, len(dates), build)}
}

// htmlFile returns the name inside the build of a route's file, if it is HTML.
func htmlFile(r site.Route) (string, bool) {
	name := strings.TrimPrefix(path.Clean("/"+r.File), "/")
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm":
		return name, true
	}
	return "", false
}

// indexablePages calls f for every indexable static HTML route. Dynamic routes
// are served with noindex.
func indexablePages(in Input, f func(r site.Route, data []byte, err error)) {
	if in.Dist == nil {
		return
	}
	for _, r := range in.Manifest.Routes {
		if name, ok := htmlFile(r); ok && r.Index && r.Kind == site.KindStatic {
			data, err := fs.ReadFile(in.Dist, name)
			f(r, data, err)
		}
	}
}

func titleMissing(in Input) []Finding {
	var out []Finding
	indexablePages(in, func(r site.Route, data []byte, err error) {
		switch {
		case err != nil:
			out = append(out, finding(r.Path, "cannot read the page: %v", err))
		case !scanHead(data).title:
			out = append(out, finding(r.Path, "%q has no <title>", r.File))
		}
	})
	return out
}

func descriptionMissing(in Input) []Finding {
	var out []Finding
	indexablePages(in, func(r site.Route, data []byte, err error) {
		// A page that cannot be read is reported by title-missing.
		if err == nil && !scanHead(data).description {
			out = append(out, finding(r.Path, "%q has no meta description", r.File))
		}
	})
	return out
}

func htmlWeight(in Input) []Finding {
	if in.Dist == nil {
		return nil
	}
	limit := in.HTMLWeightLimit
	if limit <= 0 {
		limit = defaultHTMLWeightLimit
	}
	var out []Finding
	for _, r := range in.Manifest.Routes {
		name, ok := htmlFile(r)
		if !ok {
			continue
		}
		if info, err := fs.Stat(in.Dist, name); err == nil && info.Size() > int64(limit) {
			out = append(out, finding(r.Path, "%q is %d bytes, over the limit of %d", r.File, info.Size(), limit))
		}
	}
	return out
}

func manifestSchema(in Input) []Finding {
	if in.Manifest == nil {
		return []Finding{finding("", "there is no manifest to check")}
	}
	err := in.Manifest.Validate()
	if err == nil {
		return nil
	}
	var invalid *site.ValidationError
	if !errors.As(err, &invalid) {
		return []Finding{finding("", "%v", err)}
	}
	var out []Finding
	for _, p := range invalid.Problems {
		out = append(out, finding("", "%s: %s", p.Field, p.Message))
	}
	return out
}
