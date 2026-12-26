package site

import (
	"net/url"
	"slices"
	"strings"
	"sync"
)

// redirectTable resolves a normalized request path to a redirect. Exact
// sources win over patterns; among patterns the first declared wins.
type redirectTable struct {
	exact    map[string]Redirect
	patterns []Redirect
}

func newRedirectTable(rs []Redirect) *redirectTable {
	t := &redirectTable{exact: make(map[string]Redirect, len(rs))}
	for _, r := range rs {
		if names, ok := patternParams(r.From); ok && len(names) > 0 {
			t.patterns = append(t.patterns, r)
			continue
		}
		if _, dup := t.exact[r.From]; !dup {
			t.exact[r.From] = r
		}
	}
	return t
}

// lookup returns the target and status of the redirect for path. A rooted
// target's path is returned path-escaped. Parameter values are always
// escaped, so they can never add a slash, a backslash or a host.
func (t *redirectTable) lookup(path string) (to string, status int, ok bool) {
	if r, hit := t.exact[path]; hit {
		return expandTarget(r.To, nil), statusOf(r), true
	}
	for _, r := range t.patterns {
		if params, hit := MatchPattern(r.From, path); hit {
			return expandTarget(r.To, params), statusOf(r), true
		}
	}
	return "", 0, false
}

func statusOf(r Redirect) int {
	if r.Status == 0 {
		return 301
	}
	return r.Status
}

// expandTarget replaces the ":name" and "*name" segments of the path part of
// to (never the host of an absolute URL) with escaped parameter values. The
// literal segments of a rooted target are decoded route paths and are escaped
// too; those of an absolute URL are already a URL and are left alone. With nil
// params nothing is replaced.
func expandTarget(to string, params map[string]string) string {
	head, tail := splitTarget(to)
	rest := to[len(head)+len(tail):]
	segs := strings.Split(tail, "/")
	for i, s := range segs {
		isParam := params != nil && len(s) > 1 && (s[0] == ':' || s[0] == '*')
		if !isParam {
			if head == "" {
				segs[i] = url.PathEscape(s)
			}
			continue
		}
		parts := strings.Split(params[s[1:]], "/")
		for j := range parts {
			parts[j] = url.PathEscape(parts[j])
		}
		segs[i] = strings.Join(parts, "/")
	}
	return head + strings.Join(segs, "/") + rest
}

// tableState builds the manifest's redirect table once.
type tableState struct {
	once  sync.Once
	table *redirectTable
}

func (m *Manifest) redirectTable() *redirectTable {
	m.state.once.Do(func() { m.state.table = newRedirectTable(m.Redirects) })
	return m.state.table
}

// ResolveRedirect returns where the normalized path is redirected to and with
// which status (301 unless the manifest says 308). The target is either an
// absolute URL or a rooted, path-escaped route path normalized with the
// manifest's trailing slash policy, followed by any query and fragment that the
// manifest's "to" carries.
//
// Under "ignore" a "from" matches the path with or without its trailing slash,
// an exact match of the path first. A redirect found through the other form is
// not applied when it would lead back to path, the slash aside, so that
// "/a" -> "/a/" stays a single hop. The table is built on first use and the manifest's Redirects
// must not change afterwards. It is safe for concurrent use. The server and
// the check command both call it, so they cannot disagree.
func (m *Manifest) ResolveRedirect(path string) (to string, status int, ok bool) {
	to, status, ok = m.resolve(path)
	if ok || m.TrailingSlash != TrailingSlashIgnore || path == "/" {
		return to, status, ok
	}
	other, had := strings.CutSuffix(path, "/")
	if !had {
		other = path + "/"
	}
	if to, status, ok = m.resolve(other); !ok || m.leadsTo(to, path) {
		return "", 0, false
	}
	return to, status, true
}

// resolve is ResolveRedirect for exactly this path.
func (m *Manifest) resolve(path string) (to string, status int, ok bool) {
	to, status, ok = m.redirectTable().lookup(path)
	if !ok {
		return "", 0, false
	}
	if strings.HasPrefix(to, "/") {
		p, suffix := to, ""
		if i := strings.IndexAny(to, "?#"); i >= 0 {
			p, suffix = to[:i], to[i:]
		}
		to = NormalizePath(p, m.TrailingSlash) + suffix
	}
	return to, status, true
}

// leadsTo reports whether the redirect target to is path on this site, a
// trailing slash aside.
func (m *Manifest) leadsTo(to, path string) bool {
	u, err := url.Parse(to)
	if err != nil {
		return false
	}
	if u.Host != "" {
		own := func(h string) bool { return hostName(h) == hostName(u.Host) }
		origin, err := url.Parse(m.Origin)
		if (err != nil || !own(origin.Host)) && !slices.ContainsFunc(m.AliasHosts, own) {
			return false
		}
	}
	return trimSlash(NormalizePath(u.Path, TrailingSlashNever)) == trimSlash(NormalizePath(path, TrailingSlashNever))
}
