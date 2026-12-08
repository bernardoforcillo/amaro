package websocket_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/websocket"
	"github.com/bernardoforcillo/amaro/routers"
	xws "golang.org/x/net/websocket"
)

func echoServer(opts ...websocket.Option) *httptest.Server {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/ws", websocket.New(func(ws *xws.Conn) {
		var msg string
		for xws.Message.Receive(ws, &msg) == nil {
			xws.Message.Send(ws, msg)
		}
	}, opts...))
	return httptest.NewServer(app)
}

func dial(t *testing.T, srv *httptest.Server, origin string) error {
	t.Helper()
	ws, err := xws.Dial(strings.Replace(srv.URL, "http", "ws", 1)+"/ws", "", origin)
	if err == nil {
		ws.Close()
	}
	return err
}

func TestWebSocketRejectsCrossOrigin(t *testing.T) {
	srv := echoServer()
	defer srv.Close()

	if err := dial(t, srv, "http://evil.example/"); err == nil {
		t.Fatal("cross-origin handshake accepted")
	}
	if err := dial(t, srv, srv.URL); err != nil {
		t.Fatalf("same-origin handshake rejected: %v", err)
	}
}

func TestWebSocketAllowedOrigins(t *testing.T) {
	srv := echoServer(websocket.WithAllowedOrigins("https://app.example"))
	defer srv.Close()

	if err := dial(t, srv, "https://app.example"); err != nil {
		t.Fatalf("allowed origin rejected: %v", err)
	}
	if err := dial(t, srv, "https://APP.example/"); err != nil {
		t.Fatalf("allowed origin (case/slash variant) rejected: %v", err)
	}
	if err := dial(t, srv, "https://other.example"); err == nil {
		t.Fatal("unlisted origin accepted")
	}
	if err := dial(t, srv, srv.URL); err != nil {
		t.Fatalf("same origin rejected: %v", err)
	}
}

func TestWebSocketWithoutHijacker(t *testing.T) {
	h := websocket.New(func(ws *xws.Conn) {})
	req := httptest.NewRequest(http.MethodGet, "/ws", nil)
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	req.Header.Set("Origin", "http://example.com")

	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("panicked: %v", r)
			}
		}()
		err = h(amaro.NewContext(httptest.NewRecorder(), req))
	}()
	var he *amaro.HTTPError
	if !errors.As(err, &he) || he.Code != http.StatusNotImplemented {
		t.Fatalf("err = %v, want a 501 *amaro.HTTPError", err)
	}
}
