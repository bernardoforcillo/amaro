package amaro

import "io/fs"

// Route is a registered route, as returned by Router.Find and
// Router.Routes. Treat it as read-only.
type Route struct {
	// Method is the HTTP method, such as "GET".
	Method string
	// Path is the pattern the route was registered with, such as
	// "/users/:id" (with a leading slash added if it was missing).
	Path string
	// Handler is the route's handler with Middlewares already compiled
	// around it; calling it runs the route middlewares too.
	Handler Handler
	// Middlewares lists the middlewares compiled into Handler (router,
	// group and route middlewares, outermost first), for introspection.
	Middlewares []Middleware
}

// ParamParser reports whether a route path segment declares a parameter
// and, if so, returns the parameter's name. For example the default parser
// returns (true, "id") for ":id" and (false, "") for "users".
type ParamParser func(segment string) (bool, string)

// WildcardParser reports whether a route path segment declares a wildcard
// (catch-all) parameter and, if so, returns its name. For example the
// default parser returns (true, "filepath") for "*filepath".
type WildcardParser func(segment string) (bool, string)

// RouterConfig sets the route path syntax a Router understands. Pass it to
// routers.WithConfig to use, for example, "<id>" instead of ":id".
type RouterConfig struct {
	// ParamParser recognises parameter segments. Nil disables parameters.
	ParamParser ParamParser
	// WildcardParser recognises wildcard segments. It is consulted only for
	// segments ParamParser rejected. Nil disables wildcards.
	WildcardParser WildcardParser
}

// DefaultParamParser implements the standard :param and {param} syntax.
// A segment starting with ':' is a parameter named by the rest of the
// segment; so is a segment wrapped in braces with a non-empty name.
func DefaultParamParser(segment string) (bool, string) {
	if len(segment) > 0 && segment[0] == ':' {
		return true, segment[1:]
	}
	if len(segment) > 2 && segment[0] == '{' && segment[len(segment)-1] == '}' {
		return true, segment[1 : len(segment)-1]
	}
	return false, ""
}

// DefaultWildcardParser implements the standard *wildcard syntax: a segment
// starting with '*' is a wildcard named by the rest of the segment. A
// wildcard should be the last segment of a route; it matches the rest of
// the request path.
func DefaultWildcardParser(segment string) (bool, string) {
	if len(segment) > 0 && segment[0] == '*' {
		return true, segment[1:]
	}
	return false, ""
}

// DefaultRouterConfig returns the configuration routers use when none is
// given: DefaultParamParser and DefaultWildcardParser.
func DefaultRouterConfig() RouterConfig {
	return RouterConfig{
		ParamParser:    DefaultParamParser,
		WildcardParser: DefaultWildcardParser,
	}
}

// Router stores routes and matches requests to them. Install one with
// WithRouter; routers.TrieRouter is the standard implementation.
//
// The verb methods (GET, POST and so on) are shorthands for Add. Add
// compiles the router's own middlewares (Use) and the route's middlewares
// around the handler. Find matches a request path, appending the captured
// path parameters to ctx when ctx is not nil, and returns ErrNotFound when
// nothing matches. Group returns a Group bound to the router, StaticFS
// serves a file system under a prefix, and Routes lists the registered
// routes. Implementations must allow Find to be called concurrently.
type Router interface {
	GET(path string, handler Handler, middlewares ...Middleware) error
	POST(path string, handler Handler, middlewares ...Middleware) error
	PUT(path string, handler Handler, middlewares ...Middleware) error
	DELETE(path string, handler Handler, middlewares ...Middleware) error
	PATCH(path string, handler Handler, middlewares ...Middleware) error
	OPTIONS(path string, handler Handler, middlewares ...Middleware) error
	HEAD(path string, handler Handler, middlewares ...Middleware) error
	Add(method, path string, handler Handler, middlewares ...Middleware) error
	Use(middleware Middleware)
	Group(prefix string) *Group
	Find(method, path string, ctx *Context) (*Route, error)
	StaticFS(pathPrefix string, fs fs.FS)
	Routes() []Route
}

// WithRouter sets the Router the App registers routes on and matches
// requests with. New installs none, so this option is required, typically
// as WithRouter(routers.NewTrieRouter()).
func WithRouter(router Router) AppOption {
	return func(app *App) {
		app.router = router
	}
}
