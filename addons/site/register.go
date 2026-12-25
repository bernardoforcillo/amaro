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

// otherMethods is the optional part of a Router that lets [Register] answer
// the methods a static site does not serve. *amaro.App and *amaro.Group have it.
type otherMethods interface {
	POST(path string, h amaro.Handler, mws ...amaro.Middleware) error
	PUT(path string, h amaro.Handler, mws ...amaro.Middleware) error
	PATCH(path string, h amaro.Handler, mws ...amaro.Middleware) error
	DELETE(path string, h amaro.Handler, mws ...amaro.Middleware) error
	OPTIONS(path string, h amaro.Handler, mws ...amaro.Middleware) error
}

// Register validates m, builds [Handler] and registers it on r for GET and
// HEAD at "/" and "/*path". Each route runs the security headers, then
// [Middleware] with opts, then mws; requests the middleware answers itself,
// such as redirects, never reach mws. Nothing is registered if the manifest is
// invalid or the build does not match it.
//
// If r also has POST, PUT, PATCH, DELETE and OPTIONS methods, as *amaro.App
// and *amaro.Group do, the same two paths are registered for them with the
// same chain, so Middleware answers 405 with "Allow: GET, HEAD" and the
// security and HSTS headers. More specific routes of yours still win, but do
// not register your own "/*path" or "/" for these methods next to this one:
// the later registration replaces the earlier. With a Router that only has GET
// and HEAD, other methods get whatever that router answers for them.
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

	methods := []func(string, amaro.Handler, ...amaro.Middleware) error{r.GET, r.HEAD}
	if o, ok := r.(otherMethods); ok {
		methods = append(methods, o.POST, o.PUT, o.PATCH, o.DELETE, o.OPTIONS)
	}
	for _, p := range []string{"/", "/*path"} {
		for _, register := range methods {
			if err := register(p, h, chain...); err != nil {
				return err
			}
		}
	}
	return nil
}
