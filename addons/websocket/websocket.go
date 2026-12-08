package websocket

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/websocket"

	"github.com/bernardoforcillo/amaro"
)

// Handler handles one WebSocket connection. It runs for the lifetime of the
// connection, on the request's goroutine; when it returns the connection is
// closed. ws.Request() gives the original upgrade request, including its
// headers, cookies and URL.
type Handler func(*websocket.Conn)

// Option configures [New].
type Option func(*config)

type config struct {
	allowedOrigins map[string]bool
}

// WithAllowedOrigins lets browsers on the given origins open connections in
// addition to the same origin, which is always allowed. Each origin is a
// scheme and host, with an optional port, such as "https://app.example" or
// "http://localhost:5173"; case and a trailing slash are ignored, and any
// path is ignored. Use it when the page that opens the WebSocket is served
// from a different host than the WebSocket route.
func WithAllowedOrigins(origins ...string) Option {
	return func(c *config) {
		for _, o := range origins {
			if n, ok := normalizeOrigin(o); ok {
				c.allowedOrigins[n] = true
			}
		}
	}
}

// normalizeOrigin returns "scheme://host[:port]" in lower case.
func normalizeOrigin(origin string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", false
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), true
}

// New returns an amaro handler that upgrades the request to a WebSocket with
// golang.org/x/net/websocket and runs handler on the connection. Register it
// on a GET route.
//
// The handshake checks the Origin header against cross-site WebSocket
// hijacking: it is accepted only when the Origin's host (with port) equals
// the request's Host, ignoring case, or the Origin is one of those given
// with [WithAllowedOrigins]. A missing or unparsable Origin is rejected too.
// A rejected handshake gets 403 Forbidden, and an invalid WebSocket upgrade
// gets an error response such as 400 Bad Request; both are written directly
// to the hijacked connection, which is then closed, and handler is not
// called. Non-browser clients must therefore send an Origin header matching
// the server (x/net/websocket's Dial takes it as an argument).
//
// The response writer must support hijacking, directly or through an
// Unwrap method (see http.ResponseController). If it does not (as with
// HTTP/2 connections or httptest.ResponseRecorder), the handler returns a
// 501 Not Implemented *amaro.HTTPError; if hijacking fails, a 500
// *amaro.HTTPError. In both cases handler is not called. The connection is
// closed when handler returns.
//
// Otherwise the returned amaro handler returns nil, once handler has
// returned or the handshake failed, so connection errors never reach
// amaro's error handling.
func New(handler Handler, opts ...Option) amaro.Handler {
	cfg := &config{allowedOrigins: make(map[string]bool)}
	for _, opt := range opts {
		opt(cfg)
	}

	srv := websocket.Server{
		Handler: websocket.Handler(handler),
		Handshake: func(wc *websocket.Config, req *http.Request) error {
			origin, err := websocket.Origin(wc, req)
			if err != nil {
				return err
			}
			if origin == nil {
				return errors.New("websocket: missing Origin header")
			}
			wc.Origin = origin
			if strings.EqualFold(origin.Host, req.Host) {
				return nil
			}
			if n, ok := normalizeOrigin(origin.String()); ok && cfg.allowedOrigins[n] {
				return nil
			}
			return fmt.Errorf("websocket: origin %q not allowed", origin.String())
		},
	}

	return func(c *amaro.Context) error {
		conn, rw, err := http.NewResponseController(c.Writer).Hijack()
		if err != nil {
			if errors.Is(err, http.ErrNotSupported) {
				return amaro.NewHTTPError(http.StatusNotImplemented, "WebSocket upgrade not supported").SetInternal(err)
			}
			return amaro.NewHTTPError(http.StatusInternalServerError).SetInternal(err)
		}
		// The connection is already hijacked: hand it to x/net/websocket
		// through a writer whose Hijack returns it, so the library cannot
		// panic on a writer without hijack support.
		srv.ServeHTTP(&hijackedWriter{conn: conn, rw: rw}, c.Request)
		return nil
	}
}

// hijackedWriter is the http.ResponseWriter given to x/net/websocket after
// the connection was hijacked. Only Hijack is meaningful.
type hijackedWriter struct {
	conn net.Conn
	rw   *bufio.ReadWriter
	h    http.Header
}

func (w *hijackedWriter) Header() http.Header {
	if w.h == nil {
		w.h = make(http.Header)
	}
	return w.h
}

func (w *hijackedWriter) Write([]byte) (int, error) { return 0, http.ErrHijacked }

func (w *hijackedWriter) WriteHeader(int) {}

func (w *hijackedWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.conn, w.rw, nil
}
