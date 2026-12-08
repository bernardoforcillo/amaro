package amaro

import (
	"io/fs"
	"net/http"
	"strings"
)

// Group represents a route group with a common path prefix and shared middlewares.
type Group struct {
	prefix      string
	router      Router
	middlewares []Middleware
}

func NewGroup(prefix string, router Router) *Group {
	return &Group{
		prefix:      prefix,
		router:      router,
		middlewares: make([]Middleware, 0),
	}
}

// Use adds a middleware to the group. It applies to routes registered on
// the group (and on groups created from it) after this call, so call Use
// before registering routes.
func (g *Group) Use(middleware Middleware) {
	g.middlewares = append(g.middlewares, middleware)
}

// Add registers a route under the group's prefix. The group's middlewares
// run first, then the route's own.
func (g *Group) Add(method, path string, handler Handler, middlewares ...Middleware) error {
	var fullPath strings.Builder
	fullPath.Grow(len(g.prefix) + len(path)) // Pre-allocate capacity
	fullPath.WriteString(g.prefix)
	fullPath.WriteString(path)

	if len(g.middlewares) > 0 {
		combined := make([]Middleware, 0, len(g.middlewares)+len(middlewares))
		combined = append(combined, g.middlewares...)
		middlewares = append(combined, middlewares...)
	}
	return g.router.Add(method, fullPath.String(), handler, middlewares...)
}

func (g *Group) GET(path string, handler Handler, middlewares ...Middleware) error {
	return g.Add(http.MethodGet, path, handler, middlewares...)
}

func (g *Group) POST(path string, handler Handler, middlewares ...Middleware) error {
	return g.Add(http.MethodPost, path, handler, middlewares...)
}

func (g *Group) PUT(path string, handler Handler, middlewares ...Middleware) error {
	return g.Add(http.MethodPut, path, handler, middlewares...)
}

func (g *Group) DELETE(path string, handler Handler, middlewares ...Middleware) error {
	return g.Add(http.MethodDelete, path, handler, middlewares...)
}

func (g *Group) PATCH(path string, handler Handler, middlewares ...Middleware) error {
	return g.Add(http.MethodPatch, path, handler, middlewares...)
}

func (g *Group) OPTIONS(path string, handler Handler, middlewares ...Middleware) error {
	return g.Add(http.MethodOptions, path, handler, middlewares...)
}

func (g *Group) HEAD(path string, handler Handler, middlewares ...Middleware) error {
	return g.Add(http.MethodHead, path, handler, middlewares...)
}

// Any registers a route that matches all standard HTTP methods.
func (g *Group) Any(path string, handler Handler, middlewares ...Middleware) error {
	methods := []string{
		http.MethodGet,
		http.MethodPost,
		http.MethodPut,
		http.MethodDelete,
		http.MethodPatch,
		http.MethodOptions,
		http.MethodHead,
	}
	for _, method := range methods {
		if err := g.Add(method, path, handler, middlewares...); err != nil {
			return err
		}
	}
	return nil
}

// Mount serves an http.Handler at path (under the group's prefix) and
// everything below it, for all standard methods. The group's middlewares
// run first, then middlewares. See App.Mount.
func (g *Group) Mount(path string, handler http.Handler, middlewares ...Middleware) error {
	h := WrapHTTPHandler(handler)

	// Exact match
	if err := g.Any(path, h, middlewares...); err != nil {
		return err
	}

	// Wildcard match for subpaths
	wildcardPath := path
	if !strings.HasSuffix(wildcardPath, "/") {
		wildcardPath += "/"
	}
	wildcardPath += "*filepath"

	return g.Any(wildcardPath, h, middlewares...)
}

// Group creates a sub-group. It inherits the middlewares g has now; later
// Use calls on either group do not affect the other.
func (g *Group) Group(prefix string) *Group {
	sub := NewGroup(g.prefix+prefix, g.router)
	sub.middlewares = append(sub.middlewares, g.middlewares...)
	return sub
}

func (g *Group) Find(method, path string) (*Route, error) {
	return g.router.Find(method, g.calculatePath(path), nil)
}

func (g *Group) StaticFS(pathPrefix string, fs fs.FS) {
	g.router.StaticFS(g.calculatePath(pathPrefix), fs)
}

func (g *Group) calculatePath(path string) string {
	var fullPath strings.Builder
	fullPath.Grow(len(g.prefix) + len(path))
	fullPath.WriteString(g.prefix)
	fullPath.WriteString(path)
	return fullPath.String()
}
