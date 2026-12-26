package check

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/bernardoforcillo/amaro/addons/site"
)

const (
	baselineRule    = "baseline-unavailable"
	baselineTimeout = 10 * time.Second // for one ref, sitemaps of its index included
	baselineLimit   = 50 << 20         // bytes of one file or response body
)

// baselineError is why one ref of [LoadBaseline] could not be used.
type baselineError struct {
	Source string // the ref as given; Error shows it redacted
	Err    error
}

func (e *baselineError) Error() string { return displayRef(e.Source) + ": " + e.Err.Error() }

// Unwrap returns the cause.
func (e *baselineError) Unwrap() error { return e.Err }

// LoadBaseline returns the URL paths of the previous release, read from the
// first of refs that loads. A ref is a local file or an http(s) URL of a
// version 2 manifest (its static routes; only version, path and kind are read,
// so a manifest of a newer or older producer still loads), of a sitemap, or of a sitemap index,
// which is followed for one level. A local index names files relative to its
// own directory. A nil client is a default [http.Client].
//
// The paths are decoded, normalized without trailing slash, sorted and unique.
// A sitemap URL on a host other than the one of origin or one of aliasHosts is
// ignored; a ref whose sitemaps list URLs and none on those hosts does not load.
//
// A ref may be a signed or credentialed URL: Baseline.Source and the warning
// show it without user information, query and fragment. The raw ref is only
// used for the request. Surrounding space is ignored, and a ref with "://" and
// a scheme other than http or https is not opened as a file. A ref starting
// with "//" or a scheme of two characters or more is a URL too; one that cannot
// be redacted safely, a real "@" in a path included, shows as "<redacted url>".
//
// Without refs there is nothing to load and both results are nil. When no ref
// loads, the baseline is nil, so url-lost is skipped, and there is one
// baseline-unavailable warning. It is not a [Rule]: append it to the report of
// [Run].
func LoadBaseline(ctx context.Context, refs []string, origin string, aliasHosts []string, client *http.Client) (*Baseline, []Finding) {
	if len(refs) == 0 {
		return nil, nil
	}
	if client == nil {
		client = &http.Client{}
	}
	l := baselineLoader{client: client, origin: origin, hosts: map[string]bool{}}
	if u, err := url.Parse(origin); err == nil && u.Host != "" {
		l.origin = hostKey(u)
		l.hosts[l.origin] = true
	}
	for _, a := range aliasHosts {
		l.hosts[hostKey(&url.URL{Host: a})] = true
	}

	var failed []string
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		paths, err := l.load(ctx, ref)
		if err == nil {
			slices.Sort(paths)
			return &Baseline{Source: displayRef(ref), Paths: slices.Compact(paths)}, nil
		}
		failed = append(failed, (&baselineError{Source: ref, Err: err}).Error())
	}
	return nil, []Finding{{
		Rule:    baselineRule,
		Level:   LevelWarn,
		Message: "no previous release could be loaded, url-lost is skipped: " + strings.Join(failed, "; "),
		Source:  sourceMoves,
	}}
}

// hostKey is the host of u in the form used to compare hosts: lower case,
// without a trailing dot or a default port. A URL without a scheme loses
// either default port.
func hostKey(u *url.URL) string {
	name := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	switch port := u.Port(); {
	case port == "",
		port == "80" && u.Scheme != "https",
		port == "443" && u.Scheme != "http":
		return name
	default:
		return name + ":" + port
	}
}

type baselineLoader struct {
	client *http.Client
	origin string          // the origin's host
	hosts  map[string]bool // the origin's and its aliases'
}

type sitemapEntry struct {
	Loc string `xml:"loc"`
}

type sitemapDocument struct {
	XMLName  xml.Name
	URLs     []sitemapEntry `xml:"url"`
	Sitemaps []sitemapEntry `xml:"sitemap"`
}

var errNotBaseline = errors.New("neither a site manifest nor a sitemap")

func (l baselineLoader) load(ctx context.Context, ref string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, baselineTimeout)
	defer cancel()

	data, err := l.read(ctx, ref)
	if err != nil {
		return nil, err
	}
	if t := bytes.TrimSpace(data); len(t) > 0 && t[0] == '{' {
		return manifestPaths(t)
	}
	doc, err := parseSitemap(data)
	if err != nil {
		return nil, err
	}
	if doc.XMLName.Local == "urlset" {
		var found listedURLs
		l.add(&found, doc)
		return l.result(found)
	}

	var found listedURLs
	for _, s := range doc.Sitemaps {
		child, ok, err := l.childRef(ref, strings.TrimSpace(s.Loc))
		if err != nil {
			return nil, err
		}
		if !ok {
			found.ignore(strings.TrimSpace(s.Loc)) // its URLs are on another host
			continue
		}
		// A loc comes from the document and is never shown as it is, not even
		// as the file name it stands for in a local index.
		shown := redactURL(child)
		if !isHTTP(child) {
			shown = redactURL(strings.TrimSpace(s.Loc))
		}
		data, err := l.read(ctx, child)
		if err != nil {
			var pe *fs.PathError
			if !isHTTP(child) && errors.As(err, &pe) {
				err = pe.Err // without the path
			}
			return nil, fmt.Errorf("sitemap %s: %w", shown, err)
		}
		d, err := parseSitemap(data)
		if err == nil && d.XMLName.Local != "urlset" {
			err = errors.New("a sitemap index is followed for one level only")
		}
		if err != nil {
			return nil, fmt.Errorf("sitemap %s: %w", shown, err)
		}
		l.add(&found, d)
	}
	return l.result(found)
}

func isHTTP(ref string) bool {
	scheme, _, ok := strings.Cut(ref, "://")
	return ok && (strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https"))
}

// childRef turns a <loc> of the index at ref into a ref of its own, and
// returns false for a sitemap of another site.
func (l baselineLoader) childRef(ref, loc string) (string, bool, error) {
	u, err := url.Parse(loc)
	if err != nil {
		// The parse error quotes the loc.
		return "", false, fmt.Errorf("sitemap index: %s: invalid URL", redactURL(loc))
	}
	if isHTTP(ref) {
		base, err := url.Parse(ref)
		if err != nil {
			return "", false, sanitizeError(err)
		}
		u = base.ResolveReference(u)
		if !isHTTP(u.String()) || (hostKey(u) != hostKey(base) && !l.hosts[hostKey(u)]) {
			return "", false, nil
		}
		return u.String(), true, nil
	}
	if u.Host != "" && !l.hosts[hostKey(u)] {
		return "", false, nil
	}
	// Localize keeps the name inside the directory of the index.
	name, err := filepath.Localize(strings.TrimPrefix(path.Clean("/"+u.Path), "/"))
	if err != nil {
		return "", false, fmt.Errorf("sitemap index: %s: %w", redactURL(loc), err)
	}
	return filepath.Join(filepath.Dir(ref), name), true, nil
}

const redactedURL = "<redacted url>"

// schemePrefix needs two characters, so that a drive letter stays a path.
var schemePrefix = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]+:`)

// isURL reports whether a ref is meant as a URL rather than a local path.
func isURL(ref string) bool {
	return strings.Contains(ref, "://") || strings.HasPrefix(ref, "//") || schemePrefix.MatchString(ref)
}

// displayRef is ref as it may be logged: a local path as it is, a URL redacted.
func displayRef(ref string) string {
	if !isURL(ref) {
		return ref
	}
	return redactURL(ref)
}

// redactURL keeps the scheme, host and path of a URL and marks a query as
// "?…". It gives up on the whole value when it does not parse, is opaque or has
// an "@" outside its user information: an unescaped "/", "?" or "#" in a
// password ends the host early, and what looks like the host or the path is
// then a secret. A real "@" in a path is hidden with it.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || strings.Contains(u.Host+u.Path+u.RawQuery+u.Fragment, "@") {
		return redactedURL
	}
	v := url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}
	if u.RawQuery != "" || u.ForceQuery {
		v.RawQuery = "…"
	}
	return v.String()
}

// sanitizeError removes credentials from the URLs that net/http and net/url
// put in their errors; on their own they only mask the password.
func sanitizeError(err error) error {
	var e *url.Error
	if !errors.As(err, &e) {
		return err
	}
	cause := e.Err
	switch {
	case e.Op == "parse":
		cause = errors.New("invalid URL") // the cause can quote any part of it
	case strings.Contains(cause.Error(), "Location header"):
		cause = errors.New("invalid Location header in redirect")
	}
	return &url.Error{Op: e.Op, URL: redactURL(e.URL), Err: cause}
}

// read returns the content of a file or of a 2xx response.
func (l baselineLoader) read(ctx context.Context, ref string) ([]byte, error) {
	data, err := l.fetch(ctx, ref)
	if err != nil && displayRef(ref) == redactedURL {
		// The cause may name what was taken for a host, part of a password.
		return nil, errors.New("cannot load this URL")
	}
	return data, err
}

// fetch is read before the causes of untrusted URLs are dropped.
func (l baselineLoader) fetch(ctx context.Context, ref string) ([]byte, error) {
	if !isHTTP(ref) {
		if isURL(ref) {
			// Opening it would put the whole ref in the error.
			return nil, errors.New("unsupported URL scheme")
		}
		f, err := os.Open(ref)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return readLimited(f)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ref, nil)
	if err != nil {
		return nil, sanitizeError(err)
	}
	res, err := l.client.Do(req)
	if err != nil {
		return nil, sanitizeError(err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil, fmt.Errorf("unexpected status %s", res.Status)
	}
	data, err := readLimited(res.Body)
	if err != nil {
		return nil, sanitizeError(err)
	}
	return data, nil
}

func readLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, baselineLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > baselineLimit {
		return nil, fmt.Errorf("larger than %d bytes", baselineLimit)
	}
	return data, nil
}

// manifestPaths returns the static routes of a manifest. It reads only what it
// needs and does not validate: the previous release may come from a newer
// producer or predate a stricter rule, and must not disable url-lost.
func manifestPaths(data []byte) ([]string, error) {
	var probe struct {
		Version json.RawMessage `json:"version"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, fmt.Errorf("decode manifest: %w", err)
	}
	if probe.Version == nil {
		return nil, errNotBaseline
	}
	var m struct {
		Version int `json:"version"`
		Routes  []struct {
			Path string `json:"path"`
			Kind string `json:"kind"`
		} `json:"routes"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("decode manifest: %w", err)
	}
	if m.Version != 2 {
		return nil, fmt.Errorf("manifest version must be 2, got %d", m.Version)
	}
	var paths []string
	for _, r := range m.Routes {
		if r.Kind == site.KindStatic {
			paths = append(paths, baselinePath(r.Path))
		}
	}
	return paths, nil
}

func parseSitemap(data []byte) (sitemapDocument, error) {
	var d sitemapDocument
	if err := xml.Unmarshal(data, &d); err != nil {
		return d, fmt.Errorf("%w: %w", errNotBaseline, err)
	}
	if n := d.XMLName.Local; n != "urlset" && n != "sitemapindex" {
		return d, errNotBaseline
	}
	return d, nil
}

// listedURLs is what one ref's sitemaps have listed so far.
type listedURLs struct {
	paths   []string // of the URLs on this site
	ignored bool     // whether any URL was left out
	host    string   // the host of one left out, if it has one
}

func (s *listedURLs) ignore(loc string) {
	s.ignored = true
	if u, err := url.Parse(loc); err == nil && s.host == "" && redactURL(loc) != redactedURL {
		s.host = u.Host
	}
}

// add collects the URLs of d.
func (l baselineLoader) add(found *listedURLs, d sitemapDocument) {
	for _, e := range d.URLs {
		loc := strings.TrimSpace(e.Loc)
		if loc == "" {
			continue
		}
		u, err := url.Parse(loc)
		if err != nil || u.Opaque != "" || (u.Host != "" && !l.hosts[hostKey(u)]) {
			found.ignore(loc)
			continue
		}
		// u.Path is decoded and has neither query nor fragment.
		found.paths = append(found.paths, site.NormalizePath(u.Path, site.TrailingSlashNever))
	}
}

// result fails when URLs were listed and none is on this site: an empty
// baseline would let url-lost pass without having looked at anything.
func (l baselineLoader) result(found listedURLs) ([]string, error) {
	if len(found.paths) > 0 || !found.ignored {
		return found.paths, nil
	}
	if found.host == "" {
		return nil, fmt.Errorf("no URLs on origin %s", l.origin)
	}
	return nil, fmt.Errorf("no URLs on origin %s, but some on %s", l.origin, found.host)
}

// baselinePath normalizes a route path of a manifest. url-lost applies the
// trailing slash policy of the new build on top.
func baselinePath(p string) string {
	p, _, _ = strings.Cut(p, "#")
	return site.NormalizePath(p, site.TrailingSlashNever)
}
