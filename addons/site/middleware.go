package site

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/bernardoforcillo/amaro"
)

// Options configures [Middleware].
type Options struct {
	HSTS       string // Strict-Transport-Security value, e.g. "max-age=31536000"; empty sends no header
	HealthPath string // e.g. "/healthz"; empty disables it. Answers 200 "ok", uncached
	// ForceHTTPS redirects to https when X-Forwarded-Proto is http. The proxy
	// in front must set or overwrite that header: only its rightmost value,
	// the one appended by the nearest proxy, is read. Responses then carry
	// "Vary: X-Forwarded-Proto" and these redirects are not cacheable.
	ForceHTTPS bool
}

// Middleware answers the requests that never reach a file: the health check,
// methods other than GET and HEAD (405), http to https, alias hosts, trailing
// slash and double slash normalization, and the manifest's redirects. Each
// step computes the final URL, so a request gets at most one redirect.
//
// A Location is absolute, on the manifest origin, only when the scheme or host
// has to change; otherwise it is a rooted path. The query string is kept and a
// fragment is never added. The host is never taken from the request, and a
// rooted Location never starts with "//" or contains a backslash.
//
// Middleware panics if m.Origin does not parse or has no host, which
// [Manifest.Validate] rules out.
func Middleware(m *Manifest, opts Options) amaro.Middleware {
	u, err := url.Parse(m.Origin)
	if err != nil || u.Hostname() == "" {
		panic(fmt.Sprintf("site: invalid manifest origin %q; call Validate", m.Origin))
	}
	scheme, originHost := u.Scheme, u.Host
	originName := hostName(originHost)
	aliases := make(map[string]bool, len(m.AliasHosts))
	for _, a := range m.AliasHosts {
		aliases[hostName(a)] = true
	}
	m.redirectTable() // build before the first request

	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			r := c.Request
			if opts.ForceHTTPS {
				c.Writer.Header().Add("Vary", "X-Forwarded-Proto")
			}
			if opts.HealthPath != "" && r.URL.Path == opts.HealthPath {
				c.SetHeader("Cache-Control", "no-store")
				c.SetHeader("Content-Type", "text/plain; charset=utf-8")
				return c.String(http.StatusOK, "ok")
			}
			if opts.HSTS != "" {
				c.SetHeader("Strict-Transport-Security", opts.HSTS)
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				c.SetHeader("Allow", "GET, HEAD")
				c.SetHeader("Content-Type", "text/plain; charset=utf-8")
				return c.String(http.StatusMethodNotAllowed, "method not allowed")
			}

			force := opts.ForceHTTPS && strings.EqualFold(lastValue(r.Header.Values("X-Forwarded-Proto")), "http")
			name := hostName(r.Host)
			alias := name != originName && aliases[name]
			p := NormalizePath(r.URL.Path, m.TrailingSlash)
			to, status, redirected := m.ResolveRedirect(p)
			if !force && !alias && !redirected && p == r.URL.Path {
				return next(c)
			}

			var loc string
			switch {
			case redirected && !strings.HasPrefix(to, "/"):
				loc = to // absolute URL chosen by the manifest author
			default:
				if redirected {
					loc = to
				} else {
					loc = (&url.URL{Path: p}).EscapedPath()
				}
				loc = safeRooted(loc)
				if force || alias {
					s := scheme
					if force {
						s = "https"
					}
					loc = s + "://" + originHost + loc
				}
			}
			loc = withQuery(loc, r.URL.RawQuery)
			if !redirected {
				status = http.StatusMovedPermanently
			}
			if force {
				// A shared cache must not hand this to https clients.
				c.SetHeader("Cache-Control", "no-store")
			}
			return c.Redirect(status, loc)
		}
	}
}

// withQuery appends the request's query to loc, before any fragment that the
// manifest put in the target. A "#" sent inside the query is escaped so the
// request can never add a fragment.
func withQuery(loc, query string) string {
	if query == "" {
		return loc
	}
	fragment := ""
	if i := strings.IndexByte(loc, '#'); i >= 0 {
		loc, fragment = loc[:i], loc[i:]
	}
	sep := "?"
	if strings.Contains(loc, "?") {
		sep = "&"
	}
	return loc + sep + strings.ReplaceAll(query, "#", "%23") + fragment
}

// safeRooted guarantees that a path used as a Location is rooted but not
// protocol-relative, and has no backslash, which browsers read as a slash.
func safeRooted(p string) string {
	p = strings.ReplaceAll(p, "\\", "%5C")
	p = "/" + strings.TrimLeft(p, "/")
	return p
}

// lastValue returns the rightmost comma-separated value of the last header
// line, or "" if there is none.
func lastValue(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	v := lines[len(lines)-1]
	return strings.TrimSpace(v[strings.LastIndexByte(v, ',')+1:])
}

// hostName lowercases a host and drops the port and a trailing dot.
func hostName(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.Trim(h, "[]")
	return strings.TrimSuffix(strings.ToLower(h), ".")
}
