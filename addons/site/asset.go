package site

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"time"
)

const (
	// immutableCacheControl is served for content-hashed files under assets/.
	immutableCacheControl = "public, max-age=31536000, immutable"
	// revalidateCacheControl is served for everything else.
	revalidateCacheControl = "no-cache"
	// assetsPrefix is the directory of content-hashed build output.
	assetsPrefix = "assets/"
	// compressMinSize is the smallest body worth gzipping at startup.
	compressMinSize = 1024
)

// asset is one fully prepared response: reading, hashing and compressing all
// happen once, at startup.
type asset struct {
	name         string // file name inside the build, slash separated
	contentType  string
	etag         string // quoted strong ETag of the uncompressed content
	cacheControl string
	modtime      time.Time
	body         []byte
	gzip         []byte // nil when there is no gzip variant
	br           []byte // nil when there is no brotli variant
	link         string // Link header value, set on alternates of a route
	noindex      bool   // serve X-Robots-Tag: noindex
	headers      map[string]string
}

// etagFor returns the ETag of the representation for a content coding
// ("gzip", "br") or the identity ETag for anything else. Each variant is a
// different representation, so it gets its own suffix.
func (a *asset) etagFor(coding string) string {
	suffix := ""
	switch coding {
	case "br":
		suffix = "-br"
	case "gzip":
		suffix = "-gz"
	}
	return strings.TrimSuffix(a.etag, `"`) + suffix + `"`
}

// buildIndex prepares every file of the build, keyed by normalized URL path.
// Route files are keyed by their route path, alternates by their own path and
// every other file by "/"+name. Pre-compressed .br/.gz siblings are attached
// to their file and never served on their own. A route or alternate whose file
// is missing from fsys is an error.
func buildIndex(fsys fs.FS, m *Manifest) (map[string]*asset, error) {
	policy := m.TrailingSlash
	index := make(map[string]*asset)
	files := map[string]fs.DirEntry{}

	err := fs.WalkDir(fsys, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			files[name] = entry
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	load := func(name string) (*asset, error) {
		return loadAsset(fsys, files, name, m.GeneratedAt)
	}
	cleanName := func(p string) string { return strings.TrimPrefix(path.Clean("/"+p), "/") }
	copyOf := func(a *asset) *asset {
		c := *a
		return &c
	}

	for _, r := range m.Routes {
		file := cleanName(r.File)
		if _, ok := files[file]; !ok {
			return nil, fmt.Errorf("site: route %q: file %q not in build", r.Path, r.File)
		}
		a, err := load(file)
		if err != nil {
			return nil, err
		}
		a = copyOf(a)
		noindex := !r.Index || r.Kind == KindDynamic
		a.noindex = noindex
		if len(r.Headers) > 0 {
			a.headers = make(map[string]string, len(r.Headers))
			for k, v := range r.Headers {
				a.headers[k] = v
			}
		}
		index[NormalizePath(r.Path, policy)] = a

		canonical := r.Canonical
		if canonical == "" {
			canonical = r.Path
		}
		for _, alt := range r.Alternates {
			name := cleanName(alt.Path)
			if _, ok := files[name]; !ok {
				return nil, fmt.Errorf("site: route %q: alternate %q: file %q not in build", r.Path, alt.Path, name)
			}
			b, err := load(name)
			if err != nil {
				return nil, err
			}
			b = copyOf(b)
			b.noindex = noindex // another representation of the same page
			b.link = "<" + escapeURI(m.Origin, ":/[]") + escapeURI(canonical, ":/@") + `>; rel="canonical"`
			index[NormalizePath(alt.Path, policy)] = b
		}
	}

	public := m.PublicFiles(slices.Collect(maps.Keys(files)))
	for _, key := range slices.Sorted(maps.Keys(public)) {
		a, err := load(public[key])
		if err != nil {
			return nil, err
		}
		index[key] = a
	}
	return index, nil
}

// escapeURI percent-encodes, as UTF-8 bytes, what a URI may not carry
// (RFC 3986): everything but unreserved characters, sub-delimiters, the
// characters of extra and existing "%XX" escapes.
func escapeURI(s, extra string) string {
	const keep = "-._~!$&'()*+,;="
	isHex := func(c byte) bool { return strings.IndexByte("0123456789abcdefABCDEF", c) >= 0 }
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			strings.IndexByte(keep, c) >= 0, strings.IndexByte(extra, c) >= 0,
			c == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]):
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// PublicFiles returns, keyed by URL path, the files of a build that [Handler]
// serves by their own name. names are slash-separated file names inside the
// build. Files that back a route or an alternate (dynamic shells included) are
// served at that path only, and pre-compressed .br/.gz siblings never on their
// own (a .br or .gz file without its uncompressed file is an ordinary one); a path taken by a route or an alternate is not given to a file. The
// server and the check command both call it, so they cannot disagree.
func (m *Manifest) PublicFiles(names []string) map[string]string {
	policy := m.TrailingSlash
	backing := map[string]bool{}
	taken := map[string]bool{}
	claim := func(urlPath, file string) {
		backing[strings.TrimPrefix(path.Clean("/"+file), "/")] = true
		taken[NormalizePath(urlPath, policy)] = true
	}
	for _, r := range m.Routes {
		claim(r.Path, r.File)
		for _, alt := range r.Alternates {
			claim(alt.Path, alt.Path)
		}
	}

	present := make(map[string]bool, len(names))
	for _, name := range names {
		present[name] = true
	}
	public := map[string]string{}
	for _, name := range slices.Sorted(slices.Values(names)) {
		if backing[name] || isSidecar(name, present) {
			continue
		}
		key := NormalizePath("/"+name, policy)
		if _, dup := public[key]; !dup && !taken[key] {
			public[key] = name
		}
	}
	return public
}

// isSidecar reports whether name is the pre-compressed copy of a file that is
// also in the build.
func isSidecar(name string, present map[string]bool) bool {
	for _, ext := range []string{".br", ".gz"} {
		if base, ok := strings.CutSuffix(name, ext); ok && present[base] {
			return true
		}
	}
	return false
}

func loadAsset(fsys fs.FS, files map[string]fs.DirEntry, name string, fallback time.Time) (*asset, error) {
	body, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	contentType := contentTypeFor(name)
	a := &asset{
		name:         name,
		contentType:  contentType,
		etag:         `"` + hex.EncodeToString(sum[:16]) + `"`,
		cacheControl: cacheControlFor(name),
		modtime:      fallback,
		body:         body,
	}
	if info, err := files[name].Info(); err == nil && !info.ModTime().IsZero() {
		a.modtime = info.ModTime()
	}
	if _, ok := files[name+".br"]; ok {
		if a.br, err = fs.ReadFile(fsys, name+".br"); err != nil {
			return nil, err
		}
	}
	if _, ok := files[name+".gz"]; ok {
		if a.gzip, err = fs.ReadFile(fsys, name+".gz"); err != nil {
			return nil, err
		}
	} else if len(body) >= compressMinSize && isCompressible(contentType) {
		if z, ok := gzipBytes(body); ok {
			a.gzip = z
		}
	}
	return a, nil
}

// cacheControlFor classifies a file by its path inside the build.
func cacheControlFor(name string) string {
	if strings.HasPrefix(name, assetsPrefix) {
		return immutableCacheControl
	}
	return revalidateCacheControl
}

// gzipBytes compresses body at the highest level and reports false when the
// result is not smaller than the input.
func gzipBytes(body []byte) ([]byte, bool) {
	var buf bytes.Buffer
	w, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, false
	}
	if _, err := w.Write(body); err != nil {
		return nil, false
	}
	if err := w.Close(); err != nil {
		return nil, false
	}
	if buf.Len() >= len(body) {
		return nil, false
	}
	return buf.Bytes(), true
}

// contentTypes is explicit because mime.TypeByExtension consults the operating
// system, so the same build would otherwise be labelled differently per host.
var contentTypes = map[string]string{
	".avif":        "image/avif",
	".css":         "text/css; charset=utf-8",
	".gif":         "image/gif",
	".gz":          "application/gzip",
	".html":        "text/html; charset=utf-8",
	".ico":         "image/x-icon",
	".jpeg":        "image/jpeg",
	".jpg":         "image/jpeg",
	".js":          "text/javascript; charset=utf-8",
	".json":        "application/json; charset=utf-8",
	".md":          "text/markdown; charset=utf-8",
	".map":         "application/json; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".png":         "image/png",
	".svg":         "image/svg+xml",
	".txt":         "text/plain; charset=utf-8",
	".wasm":        "application/wasm",
	".webmanifest": "application/manifest+json",
	".webp":        "image/webp",
	".woff":        "font/woff",
	".woff2":       "font/woff2",
	".xml":         "application/xml",
}

// contentTypeFor returns the Content-Type for a file name; unknown extensions
// are application/octet-stream so nosniff stays meaningful.
func contentTypeFor(name string) string {
	if ct, ok := contentTypes[strings.ToLower(path.Ext(name))]; ok {
		return ct
	}
	return "application/octet-stream"
}

// isCompressible reports whether gzipping a body of this type is worthwhile.
func isCompressible(contentType string) bool {
	base, _, _ := strings.Cut(contentType, ";")
	base = strings.TrimSpace(base)
	if strings.HasPrefix(base, "text/") {
		return true
	}
	switch base {
	case "application/json", "application/xml", "application/wasm",
		"application/manifest+json", "image/svg+xml":
		return true
	}
	return false
}
