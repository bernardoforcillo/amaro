package site

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"strings"
	"time"
)

// ManifestFile is the name of the manifest at the root of a build.
const ManifestFile = "site-manifest.json"

// Manifest is the parsed site-manifest.json (version 2). It must not be copied
// after first use, and Redirects must not change after first use: the redirect
// table is built once.
type Manifest struct {
	Schema        string     `json:"$schema,omitempty"`
	Version       int        `json:"version"`
	Origin        string     `json:"origin"`
	TrailingSlash string     `json:"trailingSlash,omitempty"`
	AliasHosts    []string   `json:"aliasHosts,omitempty"`
	GeneratedAt   time.Time  `json:"generatedAt"`
	Routes        []Route    `json:"routes"`
	Redirects     []Redirect `json:"redirects,omitempty"`
	NotFound      string     `json:"notFound,omitempty"`

	state tableState // lazily built redirect table
}

// Route is one URL the site answers, backed by a file in the build.
type Route struct {
	Path       string            `json:"path"`
	File       string            `json:"file"`
	Kind       string            `json:"kind"` // "static" | "dynamic"
	Index      bool              `json:"index"`
	Canonical  string            `json:"canonical,omitempty"`
	Lastmod    string            `json:"lastmod,omitempty"` // YYYY-MM-DD or RFC 3339
	Alternates []Alternate       `json:"alternates,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	Head       *Head             `json:"head,omitempty"` // dynamic routes only
}

// Alternate points at another representation of a route.
type Alternate struct {
	Path string `json:"path"`
	Type string `json:"type"`
}

// Redirect sends From to To. From may use ":name" (one segment) and "*name"
// (the rest of the path); parameters used in To must be defined in From.
type Redirect struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Status int    `json:"status,omitempty"` // 301 (default) or 308
}

// Head has the same shape as Head in vite-seo (src/types.ts).
type Head struct {
	Meta    []map[string]string `json:"meta,omitempty"`
	Links   []map[string]string `json:"links,omitempty"`
	Scripts []Script            `json:"scripts,omitempty"`
}

// Script is an inline script injected into the head of a dynamic route.
type Script struct {
	Type     string `json:"type"`
	Children string `json:"children"`
}

// Route kinds.
const (
	KindStatic  = "static"
	KindDynamic = "dynamic"
)

// Problem is one validation failure. Field is a path such as "routes[3].path".
type Problem struct {
	Field   string
	Message string
}

// ValidationError lists every problem found in a manifest.
type ValidationError struct {
	Problems []Problem
}

func (e *ValidationError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "invalid site manifest: %d problem(s)", len(e.Problems))
	for _, p := range e.Problems {
		fmt.Fprintf(&b, "\n  %s: %s", p.Field, p.Message)
	}
	return b.String()
}

// Parse decodes and validates a manifest. Unknown fields are an error.
func Parse(data []byte) (*Manifest, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			err = errors.New("unexpected end of JSON input")
		}
		return nil, fmt.Errorf("decode manifest: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("decode manifest: unexpected data after the top-level object")
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

// Load reads and validates ManifestFile from the root of fsys. The error
// always names the file.
func Load(fsys fs.FS) (*Manifest, error) {
	data, err := fs.ReadFile(fsys, ManifestFile)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	m, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	return m, nil
}

// Validate checks the manifest against the v2 rules and returns a
// *ValidationError listing every problem, or nil.
func (m *Manifest) Validate() error {
	var ps []Problem
	add := func(field, format string, args ...any) {
		ps = append(ps, Problem{Field: field, Message: fmt.Sprintf(format, args...)})
	}

	if m.Version != 2 {
		add("version", "must be 2, got %d", m.Version)
	}
	if msg := checkOrigin(m.Origin); msg != "" {
		add("origin", "%s", msg)
	}
	for i, a := range m.AliasHosts {
		if !isBareHost(a) {
			add(fmt.Sprintf("aliasHosts[%d]", i), "must be a bare hostname such as %q, without scheme, port, path or user, got %q", "www.example.com", a)
		}
	}
	policy := m.TrailingSlash
	switch policy {
	case "", TrailingSlashNever, TrailingSlashAlways, TrailingSlashIgnore:
	default:
		add("trailingSlash", "must be never, always or ignore, got %q", policy)
		policy = ""
	}

	seen := map[string]bool{}
	static := map[string]bool{}
	all := map[string]bool{}
	for i, r := range m.Routes {
		f := func(name string) string { return fmt.Sprintf("routes[%d].%s", i, name) }
		switch {
		case !strings.HasPrefix(r.Path, "/"):
			add(f("path"), "must start with %q, got %q", "/", r.Path)
		case NormalizePath(r.Path, policy) != r.Path:
			add(f("path"), "is not normalized: %q should be %q", r.Path, NormalizePath(r.Path, policy))
		case seen[r.Path]:
			add(f("path"), "duplicate path %q", r.Path)
		}
		seen[r.Path] = true
		all[r.Path] = true
		switch r.Kind {
		case KindStatic:
			static[r.Path] = true
		case KindDynamic:
		default:
			add(f("kind"), "must be static or dynamic, got %q", r.Kind)
		}
		// The matcher ignores a trailing slash, which "always" puts after *name too.
		if _, ok := patternParams(trimSlash(r.Path)); r.Kind == KindDynamic && !ok {
			add(f("path"), "invalid pattern %q: parameters need a name and *name must be the last segment", r.Path)
		}
		if c := r.Canonical; c != "" && (!strings.HasPrefix(c, "/") || NormalizePath(c, policy) != c) {
			add(f("canonical"), "must be a normalized route path, got %q", c)
		}
		if r.Head != nil && r.Kind != KindDynamic {
			add(f("head"), "is only allowed on dynamic routes")
		}
		if msg := checkRelFile(r.File); msg != "" {
			add(f("file"), "%s", msg)
		}
		if r.Lastmod != "" && !validLastmod(r.Lastmod) {
			add(f("lastmod"), "must be YYYY-MM-DD or RFC 3339, got %q", r.Lastmod)
		}
		for j, a := range r.Alternates {
			if a.Path == "" {
				add(f(fmt.Sprintf("alternates[%d].path", j)), "is required")
			}
		}
	}
	if m.NotFound != "" {
		if msg := checkRelFile(m.NotFound); msg != "" {
			add("notFound", "%s", msg)
		}
	}

	fromSeen := map[string]bool{}
	for i, r := range m.Redirects {
		f := func(name string) string { return fmt.Sprintf("redirects[%d].%s", i, name) }
		fromParams, ok := patternParams(r.From)
		switch {
		case !strings.HasPrefix(r.From, "/"):
			add(f("from"), "must start with %q, got %q", "/", r.From)
		case !ok:
			add(f("from"), "invalid pattern %q: parameters need a name and *name must be the last segment", r.From)
		case normalizeFrom(r.From, policy) != r.From:
			add(f("from"), "is not normalized: %q should be %q", r.From, normalizeFrom(r.From, policy))
		case fromSeen[r.From]:
			add(f("from"), "duplicate redirect from %q", r.From)
		case static[r.From]:
			add(f("from"), "%q is a static route and cannot be redirected", r.From)
		}
		fromSeen[r.From] = true
		switch r.Status {
		case 0, 301, 308:
		default:
			add(f("status"), "must be 301 or 308, got %d", r.Status)
		}
		head, tail := splitTarget(r.To)
		switch {
		case strings.Contains(r.To, "\\"):
			add(f("to"), "must not contain a backslash, got %q", r.To)
		case isAbsoluteURL(r.To):
			if strings.Contains(head, "*") {
				add(f("to"), "parameters are not allowed in the host of %q", r.To)
				break
			}
			checkToParams(add, f("to"), tail, r.From, fromParams)
		case !strings.HasPrefix(r.To, "/") || strings.HasPrefix(r.To, "//"):
			add(f("to"), "must be a route path or an absolute URL, got %q", r.To)
		default:
			toParams, toOK := patternParams(tail)
			if toOK && len(toParams) == 0 {
				if !all[tail] {
					add(f("to"), "%q is not a route", r.To)
				}
				break
			}
			checkToParams(add, f("to"), tail, r.From, fromParams)
		}
	}

	if len(ps) == 0 {
		return nil
	}
	return &ValidationError{Problems: ps}
}

func checkOrigin(o string) string {
	if o == "" {
		return "is required"
	}
	u, err := url.Parse(o)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return fmt.Sprintf("must be an absolute http or https URL, got %q", o)
	}
	if u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || strings.HasSuffix(o, "/") {
		return fmt.Sprintf("must have no path, query or trailing slash, got %q", o)
	}
	return ""
}

// isBareHost reports whether h is a host name and nothing else, in any case
// and with or without the trailing dot: what the server, the check and the
// baseline loader compare a request or URL host with. An internationalized name
// is written in its "xn--" form, as it arrives in a request.
func isBareHost(h string) bool {
	for _, label := range strings.Split(strings.TrimSuffix(h, "."), ".") {
		if label == "" || strings.ContainsFunc(label, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
		}) {
			return false
		}
	}
	return true
}

func checkRelFile(f string) string {
	if f == "" {
		return "is required"
	}
	if strings.HasPrefix(f, "/") || strings.Contains(f, "\\") {
		return fmt.Sprintf("must be a relative slash path, got %q", f)
	}
	for _, seg := range strings.Split(f, "/") {
		if seg == ".." {
			return fmt.Sprintf("must not contain '..', got %q", f)
		}
	}
	return ""
}

func validLastmod(s string) bool {
	if _, err := time.Parse("2006-01-02", s); err == nil {
		return true
	}
	_, err := time.Parse(time.RFC3339, s)
	return err == nil
}

func isAbsoluteURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

func contains(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

// splitTarget splits a redirect target into the part that cannot carry
// parameters (scheme and host of an absolute URL, empty for a path) and the
// path part, without query or fragment.
func splitTarget(to string) (head, tail string) {
	if isAbsoluteURL(to) {
		i := strings.Index(to, "://") + 3
		if j := strings.IndexAny(to[i:], "/?#"); j >= 0 {
			head, to = to[:i+j], to[i+j:]
		} else {
			return to, ""
		}
	}
	if j := strings.IndexAny(to, "?#"); j >= 0 {
		to = to[:j]
	}
	return head, to
}

// checkToParams reports a misplaced parameter in a redirect target path and
// every parameter that the pattern in from does not define.
func checkToParams(add func(field, format string, args ...any), field, tail, from string, fromParams []string) {
	toParams, ok := patternParams(tail)
	if !ok {
		add(field, "invalid pattern %q: parameters need a name and *name must be the last segment", tail)
		return
	}
	for _, p := range toParams {
		if !contains(fromParams, p) {
			add(field, "parameter %q is not defined in from %q", p, from)
		}
	}
}

// normalizeFrom is NormalizePath for a redirect source. A trailing "*name"
// matches the rest of the path, so it must not take part in the extension
// check that decides whether "always" adds a slash.
func normalizeFrom(from, policy string) string {
	i := strings.LastIndex(from, "/")
	if i < 0 || !strings.HasPrefix(from[i+1:], "*") {
		return NormalizePath(from, policy)
	}
	const marker = "splat.x"
	n := NormalizePath(from[:i+1]+marker, policy)
	return strings.TrimSuffix(n, marker) + from[i+1:]
}
