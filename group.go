package amaro

import (
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// Group registers routes under a common path prefix with shared
// middlewares. Create one with App.Group or Group.Group.
//
// For a request to a group route, the App's middlewares run first, then the
// group's (in the order of Use), then the route's own. Group middlewares are
// compiled into each route when it is registered, so they only run for
// routes that matched: a 404 inside the prefix does not run them.
type Group struct {
	prefix      string
	router      Router
	middlewares []Middleware
}

// NewGroup returns a Group with no middlewares that registers routes on
// router under prefix. Router implementations call it from their Group
// method; applications use App.Group instead.
func NewGroup(prefix string, router Router) *Group {
	return &Group{
		prefix:      prefix,
		router:      router,
		middlewares: make([]Middleware, 0),
	}
}

// Use adds a middleware to the group. It applies only to routes registered
// on the group after this call, and to sub-groups created after it (a
// sub-group copies the parent's middlewares when it is created), so call
// Use before registering routes.
func (g *Group) Use(middleware Middleware) {
	g.middlewares = append(g.middlewares, middleware)
}

// Add registers handler for method at the group's prefix followed by path
// (the two are concatenated as is, so start path with "/"). The group's
// middlewares run first, then the route's own, all after the App's
// middlewares. It returns the Router's error.
func (g *Group) Add(method, path string, handler Handler, middlewares ...Middleware) error {
	return g.addFull(method, g.calculatePath(path), handler, middlewares...)
}

// addFull registers handler at fullPath, which already includes the group's
// prefix, with the group's middlewares before middlewares.
func (g *Group) addFull(method, fullPath string, handler Handler, middlewares ...Middleware) error {
	if len(g.middlewares) > 0 {
		combined := make([]Middleware, 0, len(g.middlewares)+len(middlewares))
		combined = append(combined, g.middlewares...)
		middlewares = append(combined, middlewares...)
	}
	return g.router.Add(method, fullPath, handler, middlewares...)
}

// GET registers handler for GET requests to the group's prefix plus path.
// The group's middlewares run before the route's own. See Add.
func (g *Group) GET(path string, handler Handler, middlewares ...Middleware) error {
	return g.Add(http.MethodGet, path, handler, middlewares...)
}

// POST registers handler for POST requests to the group's prefix plus path.
// The group's middlewares run before the route's own. See Add.
func (g *Group) POST(path string, handler Handler, middlewares ...Middleware) error {
	return g.Add(http.MethodPost, path, handler, middlewares...)
}

// PUT registers handler for PUT requests to the group's prefix plus path.
// The group's middlewares run before the route's own. See Add.
func (g *Group) PUT(path string, handler Handler, middlewares ...Middleware) error {
	return g.Add(http.MethodPut, path, handler, middlewares...)
}

// DELETE registers handler for DELETE requests to the group's prefix plus
// path. The group's middlewares run before the route's own. See Add.
func (g *Group) DELETE(path string, handler Handler, middlewares ...Middleware) error {
	return g.Add(http.MethodDelete, path, handler, middlewares...)
}

// PATCH registers handler for PATCH requests to the group's prefix plus
// path. The group's middlewares run before the route's own. See Add.
func (g *Group) PATCH(path string, handler Handler, middlewares ...Middleware) error {
	return g.Add(http.MethodPatch, path, handler, middlewares...)
}

// OPTIONS registers handler for OPTIONS requests to the group's prefix plus
// path. The group's middlewares run before the route's own. See Add.
func (g *Group) OPTIONS(path string, handler Handler, middlewares ...Middleware) error {
	return g.Add(http.MethodOptions, path, handler, middlewares...)
}

// HEAD registers handler for HEAD requests to the group's prefix plus path.
// The group's middlewares run before the route's own. See Add.
func (g *Group) HEAD(path string, handler Handler, middlewares ...Middleware) error {
	return g.Add(http.MethodHead, path, handler, middlewares...)
}

// Any registers handler under the group's prefix for each standard method:
// GET, POST, PUT, DELETE, PATCH, OPTIONS and HEAD. It stops at, and
// returns, the first registration error.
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

// Group creates a sub-group under g's prefix followed by prefix. It
// inherits the middlewares g has now; later Use calls on either group do
// not affect the other.
func (g *Group) Group(prefix string) *Group {
	sub := NewGroup(g.prefix+prefix, g.router)
	sub.middlewares = append(sub.middlewares, g.middlewares...)
	return sub
}

// Find returns the route registered for method at the group's prefix plus
// path, or an error such as ErrNotFound. Like App.Find, it does not extract
// path parameters.
func (g *Group) Find(method, path string) (*Route, error) {
	return g.router.Find(method, g.calculatePath(path), nil)
}

// StaticFS serves the files in fs under the group's prefix plus pathPrefix,
// as App.StaticFS does: it registers a StaticHandler for GET and HEAD on
// that path and on the path followed by "/*filepath". The routes are
// registered through the group, so the group's middlewares (such as
// authentication) run for them. StaticFS cannot return an error, so it
// panics if the Router rejects a route, for example because a wildcard with
// a different name is already registered there.
func (g *Group) StaticFS(pathPrefix string, fs fs.FS) {
	prefix := path.Clean("/" + g.calculatePath(pathPrefix))
	if prefix == "/" {
		prefix = ""
	}
	handler := StaticHandler(StaticConfig{Root: fs, Prefix: prefix})

	root := prefix
	if root == "" {
		root = "/"
	}
	for _, p := range [...]string{root, prefix + "/*filepath"} {
		for _, method := range [...]string{http.MethodGet, http.MethodHead} {
			if err := g.addFull(method, p, handler); err != nil {
				panic(fmt.Sprintf("amaro: Group.StaticFS(%q): registering %s %s: %v", pathPrefix, method, p, err))
			}
		}
	}
}

func (g *Group) calculatePath(path string) string {
	var fullPath strings.Builder
	fullPath.Grow(len(g.prefix) + len(path))
	fullPath.WriteString(g.prefix)
	fullPath.WriteString(path)
	return fullPath.String()
}
