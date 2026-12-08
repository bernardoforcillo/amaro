package amaro

import (
	"context"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Handler handles an HTTP request. It writes the response through the
// Context and returns an error to report a failure: middlewares see the
// error first, and the App's ErrorHandler turns whatever reaches it into a
// response (see WithErrorHandler). Return an *HTTPError to choose the status
// code and the message shown to the client.
type Handler func(*Context) error

// Middleware wraps a Handler with extra behaviour. It returns a Handler that
// usually does some work and then calls next; it can also stop the chain by
// not calling next, or inspect and replace the error next returns.
type Middleware func(next Handler) Handler

// ErrorHandler writes the response for an error that a handler returned or
// that the App raised itself (404 for an unmatched route, 413 for an
// oversized body). code is the status the App suggests: 500 for handler
// errors, 404 or 413 otherwise. An ErrorHandler may use a different status,
// for example the Code of an *HTTPError. See WithErrorHandler.
type ErrorHandler func(c *Context, err error, code int)

// ServerConfig holds the settings New and Server apply to the underlying
// *http.Server. Zero durations and sizes mean the net/http defaults (no
// timeout, 1 MiB of headers). DefaultServerConfig returns the values New
// starts from.
type ServerConfig struct {
	// ReadHeaderTimeout is how long the server waits to read a request's
	// headers. It protects against slowloris-style clients.
	ReadHeaderTimeout time.Duration
	// ReadTimeout limits the time to read the whole request, body included.
	ReadTimeout time.Duration
	// WriteTimeout limits the time from the end of the request headers to
	// the end of the response write.
	WriteTimeout time.Duration
	// IdleTimeout is how long a keep-alive connection may stay idle.
	IdleTimeout time.Duration
	// MaxHeaderBytes caps the size of the request headers.
	MaxHeaderBytes int
	// EnableH2C serves HTTP/2 over plain TCP (prior knowledge) in addition
	// to HTTP/1.1 and HTTP/2 over TLS. See WithH2C.
	EnableH2C bool
}

// DefaultServerConfig returns the server configuration New uses.
//
// ReadHeaderTimeout and IdleTimeout stop slow or idle clients from holding
// connections open (slowloris). ReadTimeout and WriteTimeout stay off: they
// cap the whole request, which would cut off large uploads, streaming
// responses and websockets. Bound handler time per route with
// middlewares.Timeout instead.
func DefaultServerConfig() ServerConfig {
	return ServerConfig{
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20, // 1 MiB
	}
}

// DefaultMaxBodyBytes is the request-body size limit New applies.
const DefaultMaxBodyBytes = 4 << 20 // 4 MiB

// WithMaxBodyBytes sets the largest request body the App accepts. n <= 0
// removes the limit. The default is DefaultMaxBodyBytes.
//
// A request whose Content-Length already exceeds n is refused with 413
// Request Entity Too Large before routing and before any route handler or
// route middleware runs: the App middlewares (see App.Use) see
// ErrRequestTooLarge returned from the chain, so CORS and logging
// middlewares still apply, and the ErrorHandler then receives it with code
// 413. The connection is marked to close. In every case the body is wrapped
// with http.MaxBytesReader, so reading past n fails; the Bind methods report
// that as a 413 *HTTPError.
func WithMaxBodyBytes(n int64) AppOption {
	return func(app *App) {
		app.maxBodyBytes = n
	}
}

// App is an amaro application and an http.Handler. Create one with New,
// register routes and middlewares, then serve it with Run, RunTLS, Server
// or any net/http server.
//
// Register routes and middlewares before serving. The middleware chain is
// built once, on the first request (or the first call to Server, Run or
// RunTLS); Use panics after that. Routes can still be added
// later if the Router supports it (routers.TrieRouter does). An App is safe
// for concurrent use by multiple goroutines once it is serving.
type App struct {
	router       Router
	middlewares  []Middleware
	pool         *sync.Pool
	handler      Handler
	once         sync.Once
	started      atomic.Bool // set when the middleware chain is built
	errorHandler ErrorHandler
	serverConfig ServerConfig
	maxBodyBytes int64
}

// WithErrorHandler replaces the App's ErrorHandler. It receives every error
// a handler returns (after middlewares had their chance to handle it), 404s
// for unmatched routes and 413s for oversized bodies.
//
// The default handler writes a plain-text response. For an *HTTPError
// (also when wrapped) it uses the error's Code and, if Message is a string,
// shows that message to the client; 5xx HTTPErrors with an Internal error
// are logged. Any other error is treated as internal: it is logged and the
// client only receives the status text, so database errors or file paths
// never leak. A custom handler should keep that distinction.
func WithErrorHandler(handler ErrorHandler) AppOption {
	return func(app *App) {
		app.errorHandler = handler
	}
}

// WithServerConfig replaces the whole ServerConfig, including the defaults
// from DefaultServerConfig: fields left zero fall back to the net/http
// defaults (no timeouts). Start from DefaultServerConfig to change only some
// fields, or use the single-field options such as WithIdleTimeout. Options
// are applied in order, so a later single-field option overrides this one.
func WithServerConfig(config ServerConfig) AppOption {
	return func(app *App) {
		app.serverConfig = config
	}
}

// WithReadHeaderTimeout sets ServerConfig.ReadHeaderTimeout, the time
// allowed to read request headers. The default is 5 seconds.
func WithReadHeaderTimeout(timeout time.Duration) AppOption {
	return func(app *App) {
		app.serverConfig.ReadHeaderTimeout = timeout
	}
}

// WithReadTimeout sets ServerConfig.ReadTimeout, the time allowed to read
// the whole request including its body. It is off by default because it
// also cuts off slow but legitimate uploads and websockets.
func WithReadTimeout(timeout time.Duration) AppOption {
	return func(app *App) {
		app.serverConfig.ReadTimeout = timeout
	}
}

// WithWriteTimeout sets ServerConfig.WriteTimeout, the time allowed to
// write the response. It is off by default because it also cuts off
// streaming responses and websockets.
func WithWriteTimeout(timeout time.Duration) AppOption {
	return func(app *App) {
		app.serverConfig.WriteTimeout = timeout
	}
}

// WithIdleTimeout sets ServerConfig.IdleTimeout, how long a keep-alive
// connection may stay idle. The default is 120 seconds.
func WithIdleTimeout(timeout time.Duration) AppOption {
	return func(app *App) {
		app.serverConfig.IdleTimeout = timeout
	}
}

// WithMaxHeaderBytes sets ServerConfig.MaxHeaderBytes, the largest request
// header block the server reads. The default is 1 MiB.
func WithMaxHeaderBytes(maxBytes int) AppOption {
	return func(app *App) {
		app.serverConfig.MaxHeaderBytes = maxBytes
	}
}

// WithH2C enables HTTP/2 over plain TCP (h2c, prior knowledge), alongside
// HTTP/1.1 and HTTP/2 over TLS. Use it for gRPC or ConnectRPC clients that
// connect without TLS, typically behind a proxy that terminates TLS. Do not
// expose an h2c listener directly to untrusted networks without TLS.
func WithH2C() AppOption {
	return func(app *App) {
		app.serverConfig.EnableH2C = true
	}
}

// Use adds an application-wide middleware. App middlewares run for every
// request, in the order they were added, before routing: they also run for
// requests that match no route (404s), which is what CORS, logging and
// security-header middlewares need. Route and group middlewares run after
// them, inside the matched route.
//
// New installs Recovery as the first middleware. Call Use before the App
// starts serving: the chain is built once, on the first request or the
// first call to Server, Run or RunTLS, and Use panics after that rather
// than silently adding a middleware that would never run.
func (a *App) Use(middleware Middleware) {
	if a.started.Load() {
		panic("amaro: Use called after the app started serving; register middlewares before serving")
	}
	a.middlewares = append(a.middlewares, middleware)
}

// GET registers handler for GET requests to path. The optional middlewares
// apply to this route only and run after the App's middlewares (see Use),
// in the order given. path may contain parameters such as :id and a
// trailing wildcard such as *filepath, depending on the Router. It returns
// the Router's error, for example on a conflicting parameter name.
func (a *App) GET(path string, handler Handler, middlewares ...Middleware) error {
	return a.router.Add(http.MethodGet, path, handler, middlewares...)
}

// POST registers handler for POST requests to path. Route middlewares run
// after the App's middlewares, in the order given. See GET.
func (a *App) POST(path string, handler Handler, middlewares ...Middleware) error {
	return a.router.Add(http.MethodPost, path, handler, middlewares...)
}

// PUT registers handler for PUT requests to path. Route middlewares run
// after the App's middlewares, in the order given. See GET.
func (a *App) PUT(path string, handler Handler, middlewares ...Middleware) error {
	return a.router.Add(http.MethodPut, path, handler, middlewares...)
}

// DELETE registers handler for DELETE requests to path. Route middlewares
// run after the App's middlewares, in the order given. See GET.
func (a *App) DELETE(path string, handler Handler, middlewares ...Middleware) error {
	return a.router.Add(http.MethodDelete, path, handler, middlewares...)
}

// PATCH registers handler for PATCH requests to path. Route middlewares run
// after the App's middlewares, in the order given. See GET.
func (a *App) PATCH(path string, handler Handler, middlewares ...Middleware) error {
	return a.router.Add(http.MethodPatch, path, handler, middlewares...)
}

// OPTIONS registers handler for OPTIONS requests to path. Route middlewares
// run after the App's middlewares, in the order given. See GET.
func (a *App) OPTIONS(path string, handler Handler, middlewares ...Middleware) error {
	return a.router.Add(http.MethodOptions, path, handler, middlewares...)
}

// HEAD registers handler for HEAD requests to path. Route middlewares run
// after the App's middlewares, in the order given. A GET route does not
// answer HEAD requests by itself; register both if needed. See GET.
func (a *App) HEAD(path string, handler Handler, middlewares ...Middleware) error {
	return a.router.Add(http.MethodHead, path, handler, middlewares...)
}

// Any registers handler for path under each standard method: GET, POST,
// PUT, DELETE, PATCH, OPTIONS and HEAD. It stops at, and returns, the first
// registration error.
func (a *App) Any(path string, handler Handler, middlewares ...Middleware) error {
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
		if err := a.Add(method, path, handler, middlewares...); err != nil {
			return err
		}
	}
	return nil
}

// Mount serves an http.Handler at path and everything below it, for all
// standard methods. middlewares run before the handler, after the App's own.
//
// The handler sees the full request path. It fits handlers that route on
// the full path themselves, such as ConnectRPC:
//
//	app.Mount(greetv1connect.NewGreetServiceHandler(svc))
//
// or a mux behind http.StripPrefix, such as grpc-gateway.
func (a *App) Mount(path string, handler http.Handler, middlewares ...Middleware) error {
	h := WrapHTTPHandler(handler)

	// Exact match
	if err := a.Any(path, h, middlewares...); err != nil {
		return err
	}

	// Wildcard match for subpaths
	wildcardPath := path
	if !strings.HasSuffix(wildcardPath, "/") {
		wildcardPath += "/"
	}
	wildcardPath += "*filepath"

	return a.Any(wildcardPath, h, middlewares...)
}

// Server returns an *http.Server for the App, configured with its
// ServerConfig: timeouts, header limit and, with WithH2C, cleartext HTTP/2.
// Run and RunTLS use it; call it directly to serve on your own listener:
//
//	srv := app.Server("")
//	srv.Serve(listener)
func (a *App) Server(address string) *http.Server {
	a.setup()
	srv := &http.Server{
		Addr:              address,
		Handler:           a,
		ReadHeaderTimeout: a.serverConfig.ReadHeaderTimeout,
		ReadTimeout:       a.serverConfig.ReadTimeout,
		WriteTimeout:      a.serverConfig.WriteTimeout,
		IdleTimeout:       a.serverConfig.IdleTimeout,
		MaxHeaderBytes:    a.serverConfig.MaxHeaderBytes,
	}
	if a.serverConfig.EnableH2C {
		// HTTP/1.1, HTTP/2 over TLS, and HTTP/2 over plain TCP with prior
		// knowledge (what gRPC clients use without TLS).
		var p http.Protocols
		p.SetHTTP1(true)
		p.SetHTTP2(true)
		p.SetUnencryptedHTTP2(true)
		srv.Protocols = &p
	}
	return srv
}

// Add registers handler for requests with the given method (any string,
// including non-standard methods) to path. Route middlewares run after the
// App's middlewares, in the order given. It returns the Router's error.
func (a *App) Add(method, path string, handler Handler, middlewares ...Middleware) error {
	return a.router.Add(method, path, handler, middlewares...)
}

// Group returns a Group whose routes are registered under prefix, for
// example "/api". Middlewares added with Group.Use apply to the group's
// routes and run after the App's middlewares. The App's own middlewares are
// not copied into the group: they already run for every request.
func (a *App) Group(prefix string) *Group {
	return a.router.Group(prefix)
}

// StaticFS serves the files in fsys under pathPrefix for GET and HEAD
// requests: a request for pathPrefix+"/css/site.css" opens "css/site.css"
// in fsys. A subdirectory is served through its index.html; directories
// without one, and missing files, return 404. Responses support Range and
// If-Modified-Since through http.ServeContent. Paths are cleaned, so a
// request cannot escape fsys. Use StaticHandler for more options, such as a
// single-page-app fallback.
func (a *App) StaticFS(pathPrefix string, fs fs.FS) {
	a.router.StaticFS(pathPrefix, fs)
}

// Static serves the directory root of the local filesystem under
// pathPrefix, using os.DirFS. Everything readable below root becomes
// public, so point it at a dedicated directory. See StaticFS.
func (a *App) Static(pathPrefix, root string) {
	a.StaticFS(pathPrefix, os.DirFS(root))
}

// Find returns the route the Router would use for method and path, or an
// error such as ErrNotFound. It does not extract path parameters and does
// not run any handler; it is meant for introspection and tests.
func (a *App) Find(method, path string) (*Route, error) {
	return a.router.Find(method, path, nil)
}

// Test serves req with the App and returns the recorded response. It is a
// helper for tests; build the request with httptest.NewRequest.
func (a *App) Test(req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	a.ServeHTTP(w, req)
	return w
}

// AppOption configures an App. Pass options to New; they are applied in
// order.
type AppOption func(*App)

// New creates an App configured by options.
//
// The App starts secure by default: the Recovery middleware is installed,
// request bodies are limited to DefaultMaxBodyBytes (WithMaxBodyBytes),
// the server uses DefaultServerConfig timeouts, and the default
// ErrorHandler hides internal error messages from clients
// (WithErrorHandler).
//
// New does not install a Router: pass one with WithRouter, usually
// routers.NewTrieRouter(), before registering routes.
func New(options ...AppOption) *App {
	app := &App{
		middlewares: []Middleware{Recovery()}, // Add Recovery middleware by default
		pool: &sync.Pool{
			New: func() interface{} {
				// We can't fully init here because we need w/r, but we create the struct
				// The slice capacity is set in context.go
				return NewContext(nil, nil)
			},
		},
		errorHandler: defaultErrorHandler,
		serverConfig: DefaultServerConfig(),
		maxBodyBytes: DefaultMaxBodyBytes,
	}

	for _, option := range options {
		option(app)
	}

	return app
}

// Run serves HTTP on address, such as ":8080" or "localhost:8080"; a bare
// port like "8080" is accepted too. The server is built with Server, so the
// ServerConfig applies.
//
// Run blocks until the server fails or the process receives SIGINT or
// SIGTERM. On a signal it shuts down gracefully, giving in-flight requests
// up to 5 seconds, and returns nil, or an error if the shutdown timed out.
// If the listener fails (for example, the port is in use) it returns that
// error.
func (a *App) Run(address string) error {
	return a.startServer(address, "", "")
}

// RunTLS is like Run but serves HTTPS, using the certificate and private
// key in the PEM files certFile and keyFile.
func (a *App) RunTLS(address, certFile, keyFile string) error {
	return a.startServer(address, certFile, keyFile)
}

func (a *App) startServer(address, certFile, keyFile string) error {
	if !strings.Contains(address, ":") {
		address = ":" + address // a bare port, e.g. "8080"
	}

	srv := a.Server(address)

	// Channel to listen for errors coming from the listener.
	serverErrors := make(chan error, 1)

	go func() {
		a.setup() // Ensure middlewares are compiled before starting
		log.Printf("Server is starting on %s...", address)
		if certFile != "" && keyFile != "" {
			serverErrors <- srv.ListenAndServeTLS(certFile, keyFile)
		} else {
			serverErrors <- srv.ListenAndServe()
		}
	}()

	// Buffered channel to receive OS signals.
	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, os.Interrupt, syscall.SIGTERM)

	// Block until a signal is received or an error occurs
	select {
	case err := <-serverErrors:
		return fmt.Errorf("server error: %w", err)

	case sig := <-shutdown:
		log.Printf("shutdown started: signal %v", sig)

		// Create a context with a timeout for the shutdown process.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// Ask the server to shut down gracefully.
		if err := srv.Shutdown(ctx); err != nil {
			// Force close if graceful shutdown fails
			srv.Close()
			return fmt.Errorf("could not stop server gracefully: %w", err)
		}
	}

	return nil
}

// ServeHTTP implements http.Handler. It takes a Context from the App's pool,
// applies the request-body limit, runs the App's middlewares and the
// matched route, and passes any returned error to the ErrorHandler. The
// Context goes back to the pool when ServeHTTP returns.
//
// The first call builds the middleware chain; see App.
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Build the handler chain on first use. sync.Once makes this safe when
	// the first requests arrive concurrently; after that it is one atomic load.
	a.setup()

	ctx := a.pool.Get().(*Context)
	ctx.Reset(w, r)
	defer a.pool.Put(ctx)

	if a.maxBodyBytes > 0 && r.Body != nil && r.Body != http.NoBody {
		// A body declared too large is refused in dispatch, inside the
		// middleware chain; the reader cap also guards middlewares that
		// read the body before that.
		r.Body = http.MaxBytesReader(w, r.Body, a.maxBodyBytes)
	}

	if err := a.handler(ctx); err != nil {
		code := http.StatusInternalServerError
		if err == ErrRequestTooLarge {
			code = http.StatusRequestEntityTooLarge
		}
		a.errorHandler(ctx, err, code)
		return
	}
}

func (a *App) setup() {
	a.once.Do(func() {
		a.started.Store(true)
		// Compile the global middlewares with the router handler (dispatch)
		// This ensures that global middlewares run even if the route is not found
		a.handler = Compile(a.dispatch, a.middlewares...)
	})
}

func (a *App) dispatch(c *Context) error {
	if a.maxBodyBytes > 0 && c.Request.ContentLength > a.maxBodyBytes {
		// Declared too large: refuse before reading any of it. Returning the
		// error lets the App middlewares (CORS, logging) see the 413.
		c.Writer.Header().Set("Connection", "close")
		return ErrRequestTooLarge
	}

	// Pass ctx to Find so it can populate params without allocation
	route, err := a.router.Find(c.Request.Method, c.Request.URL.Path, c)
	if err != nil {
		a.errorHandler(c, err, http.StatusNotFound)
		return nil
	}
	// route.Middlewares are already compiled into route.Handler
	return route.Handler(c)
}

// Chain combines middlewares into a single Middleware. The first one is the
// outermost: Chain(a, b)(h) runs a, then b, then h, the same order Use and
// route middlewares follow.
func Chain(middlewares ...Middleware) Middleware {
	return func(next Handler) Handler {
		for i := len(middlewares) - 1; i >= 0; i-- {
			next = middlewares[i](next)
		}
		return next
	}
}

// Compile wraps handler in middlewares and returns the resulting Handler.
// The first middleware is the outermost and runs first. Routers use it to
// build a route's handler once, at registration, rather than per request.
func Compile(handler Handler, middlewares ...Middleware) Handler {
	for i := len(middlewares) - 1; i >= 0; i-- {
		handler = middlewares[i](handler)
	}
	return handler
}

// WrapHTTPHandler adapts an http.Handler to a Handler. The wrapped handler
// writes to c.Writer and reads c.Request directly, and the returned Handler
// always returns nil: h reports failures through the response it writes.
func WrapHTTPHandler(h http.Handler) Handler {
	return func(c *Context) error {
		h.ServeHTTP(c.Writer, c.Request)
		return nil
	}
}
