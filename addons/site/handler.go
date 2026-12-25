package site

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/bernardoforcillo/amaro"
)

// dynamicRoute is a route pattern and its shell, prepared at startup.
type dynamicRoute struct {
	pattern string
	shell   *asset
}

// Handler serves the build in fsys as described by m, which must be valid
// (see [Manifest.Validate]). Files are read, hashed and compressed once, here,
// and an error is returned if a file the manifest names is missing or a dynamic
// shell has no </head> to receive its head.
//
// A request is resolved to, in order: the file or static route at its
// normalized path; the first dynamic route whose pattern matches, served as its
// shell with the route's head injected and "X-Robots-Tag: noindex"; the
// manifest's notFound file with status 404, or a plain text 404.
//
// Files are negotiated from Accept-Encoding (br, then gzip) and answer
// conditional requests; ranges are served for the identity encoding only. The
// handler does not redirect or check the method: use [Middleware] or
// [Register] for that.
func Handler(m *Manifest, fsys fs.FS) (amaro.Handler, error) {
	index, err := buildIndex(fsys, m)
	if err != nil {
		return nil, err
	}
	policy := m.TrailingSlash

	var dynamic []dynamicRoute
	var patterns []string // index keys of the dynamic routes
	for _, r := range m.Routes {
		if r.Kind != KindDynamic {
			continue
		}
		key := NormalizePath(r.Path, policy)
		shell := index[key]
		patterns = append(patterns, key)
		if r.Head != nil {
			body := injectHead(shell.body, r.Head)
			if len(r.Head.Meta)+len(r.Head.Links)+len(r.Head.Scripts) > 0 && bytes.Equal(body, shell.body) {
				return nil, fmt.Errorf("site: route %q: file %q has no </head>", r.Path, r.File)
			}
			shell = withBody(shell, body)
		}
		dynamic = append(dynamic, dynamicRoute{pattern: trimSlash(r.Path), shell: shell})
	}
	// A pattern is not a file: its raw shell must not be reachable.
	for _, key := range patterns {
		delete(index, key)
	}

	var notFound *asset
	if m.NotFound != "" {
		name := strings.TrimPrefix(path.Clean("/"+m.NotFound), "/")
		files := map[string]fs.DirEntry{}
		for _, n := range []string{name, name + ".br", name + ".gz"} {
			if info, err := fs.Stat(fsys, n); err == nil && !info.IsDir() {
				files[n] = fs.FileInfoToDirEntry(info)
			}
		}
		if files[name] == nil {
			return nil, fmt.Errorf("site: notFound: file %q not in build", m.NotFound)
		}
		if notFound, err = loadAsset(fsys, files, name, m.GeneratedAt); err != nil {
			return nil, err
		}
	}

	lookup := func(p string) *asset {
		if a, ok := index[p]; ok {
			return a
		}
		// "ignore" serves a URL with and without its trailing slash.
		if policy == TrailingSlashIgnore && p != "/" {
			other := p + "/"
			if strings.HasSuffix(p, "/") {
				other = strings.TrimSuffix(p, "/")
			}
			if a, ok := index[other]; ok {
				return a
			}
		}
		trimmed := trimSlash(p)
		for _, d := range dynamic {
			if _, ok := MatchPattern(d.pattern, trimmed); ok {
				return d.shell
			}
		}
		return nil
	}

	return func(c *amaro.Context) error {
		// Also set by Register, ahead of Middleware; set here too because
		// Handler can be used on its own.
		setSecurityHeaders(c.Writer.Header())
		if a := lookup(NormalizePath(c.Request.URL.Path, policy)); a != nil {
			serveAsset(c, a)
			return nil
		}
		return serveNotFound(c, notFound)
	}, nil
}

// trimSlash drops a trailing slash, so that patterns match under any policy.
func trimSlash(p string) string {
	if p == "/" {
		return p
	}
	return strings.TrimSuffix(p, "/")
}

// withBody is a with a different content. Precompressed variants and the
// modification time belong to the old content, so they are not kept.
func withBody(a *asset, body []byte) *asset {
	c := *a
	sum := sha256.Sum256(body)
	c.body = body
	c.etag = `"` + hex.EncodeToString(sum[:16]) + `"`
	c.br, c.gzip = nil, nil
	c.modtime = time.Time{}
	if len(body) >= compressMinSize && isCompressible(c.contentType) {
		if z, ok := gzipBytes(body); ok {
			c.gzip = z
		}
	}
	return &c
}

// setSecurityHeaders stamps the headers a static site needs on every response.
func setSecurityHeaders(h http.Header) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("X-Frame-Options", "DENY")
}

// negotiate picks the representation of a for the request's Accept-Encoding:
// br if accepted, else gzip, else identity. The server's preference wins: br
// is chosen over gzip even when the client gives gzip a higher q.
// It also sets the headers that depend on the choice. Vary is added even for the identity
// response, so a shared cache does not hand it to every client.
func negotiate(c *amaro.Context, a *asset) (body []byte, coding string) {
	accept := strings.Join(c.Request.Header.Values("Accept-Encoding"), ",")
	body = a.body
	switch {
	case a.br != nil && acceptsEncoding(accept, "br"):
		body, coding = a.br, "br"
	case a.gzip != nil && acceptsEncoding(accept, "gzip"):
		body, coding = a.gzip, "gzip"
	}
	h := c.Writer.Header()
	h.Add("Vary", "Accept-Encoding")
	h.Set("Content-Type", a.contentType)
	if coding != "" {
		h.Set("Content-Encoding", coding)
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	return body, coding
}

// acceptsEncoding reports whether Accept-Encoding allows coding, by name or
// through "*", with a quality above zero. A q that does not parse counts as 0.
func acceptsEncoding(header, coding string) bool {
	wildcard := false
	for _, part := range strings.Split(header, ",") {
		name, params, _ := strings.Cut(part, ";")
		name = strings.TrimSpace(name)
		allowed := true
		if k, v, ok := strings.Cut(params, "="); ok && strings.EqualFold(strings.TrimSpace(k), "q") {
			q, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			allowed = err == nil && q > 0 // an unreadable quality refuses
		}
		if strings.EqualFold(name, coding) {
			return allowed
		}
		if name == "*" {
			wildcard = allowed
		}
	}
	return wildcard
}

// serveAsset writes a, leaving conditional and range requests to
// http.ServeContent. The route's headers are set first, so every status,
// 304 and 206 included, carries them along with Link and X-Robots-Tag.
func serveAsset(c *amaro.Context, a *asset) {
	h := c.Writer.Header()
	h.Set("Cache-Control", a.cacheControl)
	if a.link != "" {
		h.Set("Link", a.link)
	}
	body, coding := negotiate(c, a)
	for k, v := range a.headers {
		if http.CanonicalHeaderKey(k) == "Vary" {
			h.Add(k, v)
			continue
		}
		h.Set(k, v)
	}
	// A route header may say more than noindex, but never less.
	if a.noindex && !strings.Contains(strings.ToLower(h.Get("X-Robots-Tag")), "noindex") {
		h.Add("X-Robots-Tag", "noindex")
	}
	h.Set("ETag", a.etagFor(coding))

	r := c.Request
	if coding != "" && r.Header.Get("Range") != "" {
		// Ranges of a compressed variant are not worth supporting; ignoring
		// Range is always allowed.
		r = r.Clone(r.Context())
		r.Header.Del("Range")
	}
	http.ServeContent(c.Writer, r, "", a.modtime, bytes.NewReader(body))
}

// serveNotFound writes the notFound file, or a plain text message, with status
// 404. It has no validators: an error page is never revalidated.
func serveNotFound(c *amaro.Context, a *asset) error {
	c.SetHeader("Cache-Control", revalidateCacheControl)
	if a == nil {
		c.SetHeader("Content-Type", "text/plain; charset=utf-8")
		if c.Request.Method == http.MethodHead {
			c.Writer.WriteHeader(http.StatusNotFound)
			return nil
		}
		return c.String(http.StatusNotFound, "not found")
	}
	body, _ := negotiate(c, a)
	c.Writer.WriteHeader(http.StatusNotFound)
	if c.Request.Method == http.MethodHead {
		return nil
	}
	_, err := c.Writer.Write(body)
	return err
}
