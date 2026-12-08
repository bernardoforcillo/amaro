package routers

import (
	"fmt"
	"io/fs"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/bernardoforcillo/amaro"
)

type node struct {
	// Static children
	children map[string]*node

	// Dynamic children
	paramNode *node
	paramName string

	catchAllNode *node
	catchAllName string

	amaro.Route
}

// clone returns a shallow copy of n with its own children map, so the copy
// can be modified without affecting readers of the original. A nil node
// clones to a fresh empty node.
func (n *node) clone() *node {
	if n == nil {
		return &node{}
	}
	cp := *n
	if n.children != nil {
		cp.children = make(map[string]*node, len(n.children)+1)
		for k, v := range n.children {
			cp.children[k] = v
		}
	}
	return &cp
}

// TrieRouter is an amaro.Router built on a prefix tree with one node per
// path segment and one tree per HTTP method. By default it supports :param
// and {param} parameters and a trailing *wildcard (see WithConfig).
//
// When several routes could match a segment, a static segment wins over a
// parameter, and a parameter over a wildcard. If the preferred branch does
// not lead to a route, the matcher backtracks and tries the next one: with
// routes "/users/new" and "/users/:id/edit", the path "/users/new/edit"
// matches the second route with id "new"; with "/a/:id" and "/a/*rest", the
// path "/a/1/2" matches the wildcard. A trailing slash in the request path is ignored,
// and a wildcard route such as "/files/*filepath" also matches "/files"
// itself (with an empty parameter) when that path has no route of its own.
//
// The trie is copy-on-write: Add copies the nodes along the path it changes
// and atomically publishes a new snapshot, so Find never takes a lock and
// routes can still be registered safely while requests are being served.
// The zero value is not usable; create one with NewTrieRouter.
type TrieRouter struct {
	root              atomic.Pointer[map[string]*node] // method -> root node
	globalMiddlewares []amaro.Middleware
	config            amaro.RouterConfig
	mu                sync.Mutex // serializes writers (Use, Add)
}

// TrieRouterOption configures a TrieRouter created with NewTrieRouter.
type TrieRouterOption func(*TrieRouter)

// WithConfig sets the route path syntax: config's ParamParser and
// WildcardParser decide which segments of a registered path are parameters
// and wildcards. The default is amaro.DefaultRouterConfig.
func WithConfig(config amaro.RouterConfig) TrieRouterOption {
	return func(r *TrieRouter) {
		r.config = config
	}
}

// NewTrieRouter returns an empty TrieRouter configured by opts.
func NewTrieRouter(opts ...TrieRouterOption) *TrieRouter {
	r := &TrieRouter{
		config: amaro.DefaultRouterConfig(),
	}
	empty := make(map[string]*node)
	r.root.Store(&empty)
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// Use adds a router-level middleware. It is compiled into every route
// registered after the call, before the route's own middlewares; routes
// added earlier are not affected, and unlike App.Use it does not run for
// requests that match no route. Most applications want App.Use instead.
func (r *TrieRouter) Use(middleware amaro.Middleware) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.globalMiddlewares = append(r.globalMiddlewares, middleware)
}

// Add registers handler for method and path. The router's middlewares (see
// Use) and then middlewares are compiled around handler once, here, so
// there is no per-request cost.
//
// A missing leading slash is added, and empty segments and a trailing slash
// are ignored. Registering the same method and path again replaces the
// earlier route. It returns an error, and leaves the router unchanged, if a
// parameter or wildcard at the same position was registered under a
// different name, such as "/users/:id" and "/users/:name/posts". Add is
// safe to call concurrently with Find and other Add calls.
func (r *TrieRouter) Add(method, path string, handler amaro.Handler, middlewares ...amaro.Middleware) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	// Prepend router-level middlewares to the route-specific middlewares
	if len(r.globalMiddlewares) > 0 {
		combined := make([]amaro.Middleware, 0, len(r.globalMiddlewares)+len(middlewares))
		combined = append(combined, r.globalMiddlewares...)
		combined = append(combined, middlewares...)
		middlewares = combined
	}
	// Copy-on-write: build the new snapshot from copies of the nodes on this
	// route's path. Nothing is published until the route is fully inserted,
	// so a failed Add leaves the live trie untouched.
	old := *r.root.Load()
	roots := make(map[string]*node, len(old)+1)
	for m, rn := range old {
		roots[m] = rn
	}
	n := roots[method].clone()
	roots[method] = n

	// Normalize path
	if path == "" {
		path = "/"
	}
	if path[0] != '/' {
		path = "/" + path
	}

	searchPath := strings.Trim(path, "/")

	if searchPath != "" {
		parts := strings.Split(searchPath, "/")
		for _, part := range parts {
			if part == "" {
				continue
			}

			// Use configured parsers
			isParam, paramName := false, ""
			if r.config.ParamParser != nil {
				isParam, paramName = r.config.ParamParser(part)
			}

			isWildcard, wildcardName := false, ""
			if !isParam && r.config.WildcardParser != nil {
				isWildcard, wildcardName = r.config.WildcardParser(part)
			}

			if isParam {
				if n.paramNode == nil {
					n.paramName = paramName
				} else if n.paramName != paramName {
					return fmt.Errorf("param name conflict: %s vs %s", n.paramName, paramName)
				}
				n.paramNode = n.paramNode.clone()
				n = n.paramNode
			} else if isWildcard {
				if n.catchAllNode == nil {
					n.catchAllName = wildcardName
				} else if n.catchAllName != wildcardName {
					return fmt.Errorf("wildcard name conflict: %s vs %s", n.catchAllName, wildcardName)
				}
				n.catchAllNode = n.catchAllNode.clone()
				n = n.catchAllNode
			} else {
				// Static
				if n.children == nil {
					n.children = make(map[string]*node, 1)
				}
				child := n.children[part].clone()
				n.children[part] = child
				n = child
			}
		}
	}

	// Compile middlewares into handler
	finalHandler := handler
	if len(middlewares) > 0 {
		finalHandler = amaro.Compile(handler, middlewares...)
	}

	n.Handler = finalHandler
	n.Middlewares = middlewares
	n.Path = path
	n.Method = method

	r.root.Store(&roots)
	return nil
}

// Find returns the route matching method and path, or amaro.ErrNotFound.
// When ctx is not nil, the captured path parameters are appended to it with
// AddParam; when nothing matches, ctx.Params is left as it was. A wildcard
// captures the rest of the path without its leading slash. Find takes no
// lock and does not allocate; it is safe for concurrent use.
func (r *TrieRouter) Find(method, path string, ctx *amaro.Context) (*amaro.Route, error) {
	n, ok := (*r.root.Load())[method]
	if !ok {
		return nil, amaro.ErrNotFound
	}

	searchPath := path
	if len(searchPath) > 0 && searchPath[0] == '/' {
		searchPath = searchPath[1:]
	}
	if len(searchPath) > 0 && searchPath[len(searchPath)-1] == '/' {
		searchPath = searchPath[:len(searchPath)-1]
	}

	mark := 0
	if ctx != nil {
		mark = len(ctx.Params)
	}
	// Fast path: follow the preferred branch at every segment. When it
	// succeeds it is the same route the backtracking search would find
	// first, since that search tries the branches in the same order.
	if route := n.matchGreedy(searchPath, ctx); route != nil {
		return route, nil
	}
	if ctx != nil {
		ctx.Params = ctx.Params[:mark]
	}
	if route := n.match(searchPath, ctx); route != nil {
		return route, nil
	}
	return nil, amaro.ErrNotFound
}

// matchGreedy matches path below n taking, at each segment, the static
// child if there is one, else the parameter, else the wildcard, without
// backtracking. It returns nil when that branch leads nowhere, possibly
// after appending parameters to ctx; Find then rolls them back and calls
// match.
func (n *node) matchGreedy(path string, ctx *amaro.Context) *amaro.Route {
	for {
		for len(path) > 0 && path[0] == '/' {
			path = path[1:]
		}
		if path == "" {
			if n.Handler != nil {
				return &n.Route
			}
			if n.catchAllNode != nil && n.catchAllNode.Handler != nil {
				if ctx != nil {
					ctx.AddParam(n.catchAllName, "")
				}
				return &n.catchAllNode.Route
			}
			return nil
		}

		part, rest := path, ""
		if i := strings.IndexByte(path, '/'); i >= 0 {
			part, rest = path[:i], path[i+1:]
		}

		if child := n.children[part]; child != nil {
			n, path = child, rest
			continue
		}
		if n.paramNode != nil {
			if ctx != nil {
				ctx.AddParam(n.paramName, part)
			}
			n, path = n.paramNode, rest
			continue
		}
		if n.catchAllNode != nil && n.catchAllNode.Handler != nil {
			if ctx != nil {
				ctx.AddParam(n.catchAllName, path)
			}
			return &n.catchAllNode.Route
		}
		return nil
	}
}

// match finds the route for path (the rest of the request path, without a
// leading slash) below n. At each segment it tries the static child, then
// the parameter, then the wildcard, backtracking to the next choice when the
// rest of the path does not match below the previous one. Parameters a
// failed branch appended to ctx are removed again. The recursion is one
// plain call per segment: no closures, no allocations.
func (n *node) match(path string, ctx *amaro.Context) *amaro.Route {
	// Skip empty segments, as in "/a//b".
	for len(path) > 0 && path[0] == '/' {
		path = path[1:]
	}

	if path == "" {
		if n.Handler != nil {
			return &n.Route
		}
		// "/files" matches "/files/*filepath" with an empty parameter.
		if n.catchAllNode != nil && n.catchAllNode.Handler != nil {
			if ctx != nil {
				ctx.AddParam(n.catchAllName, "")
			}
			return &n.catchAllNode.Route
		}
		return nil
	}

	part, rest := path, ""
	if i := strings.IndexByte(path, '/'); i >= 0 {
		part, rest = path[:i], path[i+1:]
	}

	// 1. Static
	if child := n.children[part]; child != nil {
		if route := child.match(rest, ctx); route != nil {
			return route
		}
	}

	// 2. Param
	if n.paramNode != nil {
		mark := 0
		if ctx != nil {
			mark = len(ctx.Params)
			ctx.AddParam(n.paramName, part)
		}
		if route := n.paramNode.match(rest, ctx); route != nil {
			return route
		}
		if ctx != nil {
			ctx.Params = ctx.Params[:mark]
		}
	}

	// 3. Wildcard: captures the rest of the path, this segment included.
	if n.catchAllNode != nil && n.catchAllNode.Handler != nil {
		if ctx != nil {
			ctx.AddParam(n.catchAllName, path)
		}
		return &n.catchAllNode.Route
	}
	return nil
}

// Routes returns a copy of every registered route, sorted by method and
// then by path segment, with static segments before parameters and
// wildcards. It reads a consistent snapshot and is safe to call while
// routes are being added.
func (r *TrieRouter) Routes() []amaro.Route {
	roots := *r.root.Load()

	var routes []amaro.Route

	// Sort methods for deterministic output
	var methods []string
	for m := range roots {
		methods = append(methods, m)
	}
	sort.Strings(methods)

	for _, method := range methods {
		walkNode(roots[method], &routes)
	}
	return routes
}

func walkNode(n *node, routes *[]amaro.Route) {
	if n == nil {
		return
	}
	if n.Handler != nil {
		*routes = append(*routes, n.Route)
	}

	// Walk static children (sorted for determinism)
	var staticKeys []string
	for k := range n.children {
		staticKeys = append(staticKeys, k)
	}
	sort.Strings(staticKeys)
	for _, k := range staticKeys {
		walkNode(n.children[k], routes)
	}

	// Walk param
	walkNode(n.paramNode, routes)

	// Walk wildcard
	walkNode(n.catchAllNode, routes)
}

// StaticFS serves the files in fsys under pathPrefix by registering an
// amaro.StaticHandler for GET and HEAD on pathPrefix and
// pathPrefix+"/*filepath". Router middlewares added with Use apply.
//
// StaticFS cannot return an error, so it panics if Add fails, for example
// when a wildcard with a different name is already registered under
// pathPrefix: that is a programming error in the route setup.
func (r *TrieRouter) StaticFS(pathPrefix string, fsys fs.FS) {
	handler := amaro.StaticHandler(amaro.StaticConfig{
		Root:   fsys,
		Prefix: pathPrefix,
	})

	path := strings.TrimRight(pathPrefix, "/")
	wildcardPath := path + "/*filepath"
	for _, p := range [...]string{path, wildcardPath} {
		for _, method := range [...]string{http.MethodGet, http.MethodHead} {
			if err := r.Add(method, p, handler); err != nil {
				panic(fmt.Sprintf("routers: StaticFS(%q): registering %s %s: %v", pathPrefix, method, p, err))
			}
		}
	}
}

// GET registers handler for GET requests to path. The router's middlewares
// run before the route's own. See Add.
func (r *TrieRouter) GET(path string, handler amaro.Handler, middlewares ...amaro.Middleware) error {
	return r.Add(http.MethodGet, path, handler, middlewares...)
}

// POST registers handler for POST requests to path. The router's
// middlewares run before the route's own. See Add.
func (r *TrieRouter) POST(path string, handler amaro.Handler, middlewares ...amaro.Middleware) error {
	return r.Add(http.MethodPost, path, handler, middlewares...)
}

// PUT registers handler for PUT requests to path. The router's middlewares
// run before the route's own. See Add.
func (r *TrieRouter) PUT(path string, handler amaro.Handler, middlewares ...amaro.Middleware) error {
	return r.Add(http.MethodPut, path, handler, middlewares...)
}

// DELETE registers handler for DELETE requests to path. The router's
// middlewares run before the route's own. See Add.
func (r *TrieRouter) DELETE(path string, handler amaro.Handler, middlewares ...amaro.Middleware) error {
	return r.Add(http.MethodDelete, path, handler, middlewares...)
}

// PATCH registers handler for PATCH requests to path. The router's
// middlewares run before the route's own. See Add.
func (r *TrieRouter) PATCH(path string, handler amaro.Handler, middlewares ...amaro.Middleware) error {
	return r.Add(http.MethodPatch, path, handler, middlewares...)
}

// OPTIONS registers handler for OPTIONS requests to path. The router's
// middlewares run before the route's own. See Add.
func (r *TrieRouter) OPTIONS(path string, handler amaro.Handler, middlewares ...amaro.Middleware) error {
	return r.Add(http.MethodOptions, path, handler, middlewares...)
}

// HEAD registers handler for HEAD requests to path. The router's
// middlewares run before the route's own. See Add.
func (r *TrieRouter) HEAD(path string, handler amaro.Handler, middlewares ...amaro.Middleware) error {
	return r.Add(http.MethodHead, path, handler, middlewares...)
}

// Group returns an amaro.Group that registers routes on r under prefix,
// with no middlewares of its own.
func (r *TrieRouter) Group(prefix string) *amaro.Group {
	return amaro.NewGroup(prefix, r)
}
