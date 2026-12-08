package amaro_test

import (
	"io"
	"net"
	"net/http"
	"testing"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/routers"
)

// serveApp serves app on a random local port and returns its base URL.
func serveApp(t *testing.T, app *amaro.App) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := app.Server("")
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return "http://" + l.Addr().String()
}

// h2cClient speaks only HTTP/2 over plain TCP (prior knowledge), as gRPC
// clients do without TLS.
func h2cClient() *http.Client {
	var p http.Protocols
	p.SetUnencryptedHTTP2(true)
	return &http.Client{Transport: &http.Transport{Protocols: &p}}
}

func TestH2C(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()), amaro.WithH2C())
	app.GET("/", func(c *amaro.Context) error {
		return c.String(http.StatusOK, c.Request.Proto)
	})
	url := serveApp(t, app)

	resp, err := h2cClient().Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.ProtoMajor != 2 || string(body) != "HTTP/2.0" {
		t.Fatalf("got %s with body %q, want HTTP/2.0", resp.Proto, body)
	}

	// HTTP/1.1 clients still work on the same port.
	resp, err = http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.ProtoMajor != 1 {
		t.Fatalf("HTTP/1.1 client got %s", resp.Proto)
	}
}

func TestWithoutH2CRefusesCleartextHTTP2(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/", func(c *amaro.Context) error { return c.String(200, "ok") })
	url := serveApp(t, app)
	if resp, err := h2cClient().Get(url); err == nil {
		resp.Body.Close()
		t.Fatalf("cleartext HTTP/2 should be off by default, got %s", resp.Proto)
	}
}
