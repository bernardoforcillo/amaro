package websocket

import (
	"golang.org/x/net/websocket"

	"github.com/bernardoforcillo/amaro"
)

// Handler handles one WebSocket connection. It runs for the lifetime of the
// connection, on the request's goroutine; when it returns the connection is
// closed. ws.Request() gives the original upgrade request, including its
// headers, cookies and URL.
type Handler func(*websocket.Conn)

// New returns an amaro handler that upgrades the request to a WebSocket with
// golang.org/x/net/websocket and runs handler on the connection. Register it
// on a GET route.
//
// The work is done by websocket.Handler, which hijacks the connection before
// checking the handshake: a request that is not a valid WebSocket upgrade,
// or has no Origin header, gets an error response (such as 400 Bad Request)
// written directly to the hijacked connection, which is then closed, and
// handler is not called. Any Origin value is accepted; see the package
// documentation for the security implications.
//
// The response writer must implement http.Hijacker: if it does not (as with
// HTTP/2 connections or httptest.ResponseRecorder) or Hijack fails,
// x/net/websocket panics, so keep a recovery middleware in front of
// websocket routes. The connection is closed when handler returns.
//
// The returned amaro handler always returns nil, once handler has returned
// or the handshake failed, so connection errors never reach amaro's error
// handling.
func New(handler Handler) amaro.Handler {
	return func(c *amaro.Context) error {
		// Create the websocket.Handler
		wsHandler := websocket.Handler(handler)

		// ServeHTTP will handle the upgrade and hijacking.
		// NOTE: x/net/websocket's ServeHTTP expects a ResponseWriter and Request.
		// It will take over the connection.
		wsHandler.ServeHTTP(c.Writer, c.Request)

		// After the websocket handler returns (connection closed), we return nil.
		return nil
	}
}
