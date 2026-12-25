package site

import (
	"io/fs"

	"github.com/bernardoforcillo/amaro"
)

// Router is the part of a route registry that [Register] needs. It is
// satisfied by *amaro.App and *amaro.Group, and is the same as vite.Router.
type Router interface {
	GET(path string, h amaro.Handler, mws ...amaro.Middleware) error
	HEAD(path string, h amaro.Handler, mws ...amaro.Middleware) error
}

// Register validates m, builds [Handler] and registers it on r for GET and
// HEAD at "/" and "/*path". Each route runs the security headers, then
// [Middleware] with opts, then mws; requests the middleware answers itself,
// such as redirects, never reach mws. Nothing is registered if the manifest is
// invalid or the build does not match it.
func Register(r Router, m *Manifest, fsys fs.FS, opts Options, mws ...amaro.Middleware) error {
	if err := m.Validate(); err != nil {
		return err
	}
	h, err := Handler(m, fsys)
	if err != nil {
		return err
	}
	secure := func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			setSecurityHeaders(c.Writer.Header())
			return next(c)
		}
	}
	chain := append([]amaro.Middleware{secure, Middleware(m, opts)}, mws...)
	for _, p := range []string{"/", "/*path"} {
		if err := r.GET(p, h, chain...); err != nil {
			return err
		}
		if err := r.HEAD(p, h, chain...); err != nil {
			return err
		}
	}
	return nil
}
