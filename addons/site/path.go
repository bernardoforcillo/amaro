package site

import (
	"path"
	"strings"
)

// Trailing slash policies accepted by the manifest.
const (
	TrailingSlashNever  = "never"
	TrailingSlashAlways = "always"
	TrailingSlashIgnore = "ignore"
)

// NormalizePath cleans p (dot segments, repeated slashes) and applies the
// trailing slash policy. The result always starts with "/", and "/" stays "/".
//
// With "never" (also the default for an empty policy) a trailing slash is
// dropped; with "always" it is added, except for paths whose last segment has
// a file extension (/a.md); with "ignore" a trailing slash is kept if p had
// one and is not added otherwise.
func NormalizePath(p string, trailingSlash string) string {
	hadSlash := strings.HasSuffix(p, "/")
	c := path.Clean("/" + p)
	if c == "/" {
		return "/"
	}
	switch trailingSlash {
	case TrailingSlashAlways:
		if !strings.Contains(path.Base(c), ".") {
			return c + "/"
		}
	case TrailingSlashIgnore:
		if hadSlash {
			return c + "/"
		}
	}
	return c
}

// patternParams returns the parameter names of a ":name"/"*name" pattern and
// whether the pattern is syntactically valid.
func patternParams(p string) ([]string, bool) {
	var names []string
	segs := strings.Split(p, "/")
	for i, s := range segs {
		if len(s) == 0 || (s[0] != ':' && s[0] != '*') {
			continue
		}
		if len(s) == 1 || (s[0] == '*' && i != len(segs)-1) {
			return names, false
		}
		names = append(names, s[1:])
	}
	return names, true
}

// MatchPattern matches a normalized path against a pattern whose segments are
// literals, ":name" (exactly one non-empty segment) or a final "*name" (the
// non-empty rest of the path, slashes included). It returns the captured
// values and true on a match; an invalid pattern never matches. Both the
// redirect table and dynamic routes use it, so the server and the checks agree.
func MatchPattern(pattern, path string) (params map[string]string, ok bool) {
	if _, valid := patternParams(pattern); !valid {
		return nil, false
	}
	ps := strings.Split(pattern, "/")
	xs := strings.Split(path, "/")
	params = map[string]string{}
	for i, p := range ps {
		if strings.HasPrefix(p, "*") {
			rest := strings.Join(xs[min(i, len(xs)):], "/")
			if i >= len(xs) || rest == "" {
				return nil, false
			}
			params[p[1:]] = rest
			return params, true
		}
		if i >= len(xs) {
			return nil, false
		}
		if strings.HasPrefix(p, ":") {
			if xs[i] == "" {
				return nil, false
			}
			params[p[1:]] = xs[i]
			continue
		}
		if p != xs[i] {
			return nil, false
		}
	}
	if len(ps) != len(xs) {
		return nil, false
	}
	return params, true
}
