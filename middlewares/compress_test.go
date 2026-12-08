package middlewares_test

import (
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/middlewares"
	"github.com/bernardoforcillo/amaro/routers"
)

func compressApp(h amaro.Handler) *amaro.App {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.Use(middlewares.Compress())
	app.GET("/", h)
	app.HEAD("/", h)
	return app
}

func gzipGet(app *amaro.App, method string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	return w
}

func gunzip(t *testing.T, b []byte) string {
	t.Helper()
	r, err := gzip.NewReader(strings.NewReader(string(b)))
	if err != nil {
		t.Fatalf("not gzip: %v (%q)", err, b)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestCompressPlainResponse(t *testing.T) {
	w := gzipGet(compressApp(func(c *amaro.Context) error { return c.String(200, "hello hello hello") }), "GET")
	if w.Header().Get("Content-Encoding") != "gzip" {
		t.Fatal("expected gzip")
	}
	if got := gunzip(t, w.Body.Bytes()); got != "hello hello hello" {
		t.Fatalf("body = %q", got)
	}
}

// Error responses written after the handler fails must not claim gzip.
func TestCompressErrorResponseIsReadable(t *testing.T) {
	w := gzipGet(compressApp(func(c *amaro.Context) error { return errors.New("boom") }), "GET")
	if w.Code != 500 || w.Header().Get("Content-Encoding") != "" || w.Body.String() != "Internal Server Error\n" {
		t.Fatalf("got %d CE=%q %q", w.Code, w.Header().Get("Content-Encoding"), w.Body.String())
	}
}

func TestCompressSkips(t *testing.T) {
	cases := map[string]amaro.Handler{
		"already encoded": func(c *amaro.Context) error {
			c.SetHeader("Content-Encoding", "br")
			return c.String(200, "pre-encoded")
		},
		"gRPC": func(c *amaro.Context) error {
			c.SetHeader("Content-Type", "application/grpc+proto")
			return c.String(200, "frame")
		},
		"gRPC-Web": func(c *amaro.Context) error {
			c.SetHeader("Content-Type", "application/grpc-web+proto")
			return c.String(200, "frame")
		},
		"Connect stream": func(c *amaro.Context) error {
			c.SetHeader("Content-Type", "application/connect+proto")
			return c.String(200, "frame")
		},
		"204": func(c *amaro.Context) error { c.Status(http.StatusNoContent); return nil },
	}
	for name, h := range cases {
		w := gzipGet(compressApp(h), "GET")
		if ce := w.Header().Get("Content-Encoding"); ce == "gzip" {
			t.Errorf("%s: compressed, want untouched", name)
		}
		if name == "204" && w.Body.Len() != 0 {
			t.Errorf("204 has a body: %q", w.Body.Bytes())
		}
	}
	if w := gzipGet(compressApp(func(c *amaro.Context) error { return c.String(200, "x") }), "HEAD"); w.Header().Get("Content-Encoding") == "gzip" {
		t.Error("HEAD: compressed")
	}
}

func TestCompressKeepsFlusherAndHijacker(t *testing.T) {
	var flusher, hijacker bool
	gzipGet(compressApp(func(c *amaro.Context) error {
		_, flusher = c.Writer.(http.Flusher)
		_, hijacker = c.Writer.(http.Hijacker)
		return nil
	}), "GET")
	if !flusher || !hijacker {
		t.Fatalf("Flusher=%v Hijacker=%v, want both", flusher, hijacker)
	}
}
