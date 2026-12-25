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
