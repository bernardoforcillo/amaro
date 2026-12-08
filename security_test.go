package amaro_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/routers"
)

func newSecApp(opts ...amaro.AppOption) *amaro.App {
	return amaro.New(append([]amaro.AppOption{amaro.WithRouter(routers.NewTrieRouter())}, opts...)...)
}

// Internal errors must never reach the client.
func TestDefaultErrorHandlerHidesInternalErrors(t *testing.T) {
	app := newSecApp()
	app.GET("/db", func(c *amaro.Context) error {
		return errors.New("pq: password authentication failed for user admin")
	})
	app.GET("/wrapped", func(c *amaro.Context) error {
		return amaro.NewHTTPError(http.StatusBadGateway, "upstream unavailable").
			SetInternal(errors.New("dial tcp 10.0.0.7:5432: refused"))
	})

	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("GET", "/db", nil))
	if w.Code != 500 || w.Body.String() != "Internal Server Error\n" {
		t.Fatalf("got %d %q, want generic 500", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("GET", "/wrapped", nil))
	if w.Code != 502 || w.Body.String() != "upstream unavailable\n" {
		t.Fatalf("got %d %q, want the HTTPError's own message", w.Code, w.Body.String())
	}
}

func TestBodyLimit(t *testing.T) {
	read := func(c *amaro.Context) error {
		var v map[string]any
		if err := c.BindJSON(&v); err != nil {
			return err
		}
		return c.String(200, "ok")
	}
	big := `{"a":"` + strings.Repeat("x", 2048) + `"}`

	t.Run("declared too large is refused", func(t *testing.T) {
		app := newSecApp(amaro.WithMaxBodyBytes(1024))
		app.POST("/", read)
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest("POST", "/", strings.NewReader(big)))
		if w.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("got %d, want 413", w.Code)
		}
	})

	t.Run("undeclared length is cut off while reading", func(t *testing.T) {
		app := newSecApp(amaro.WithMaxBodyBytes(1024))
		app.POST("/", read)
		req := httptest.NewRequest("POST", "/", strings.NewReader(big))
		req.ContentLength = -1 // chunked: size unknown up front
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		if w.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("got %d %q, want 413", w.Code, w.Body.String())
		}
	})

	t.Run("within limit and disabled limit pass", func(t *testing.T) {
		for _, app := range []*amaro.App{newSecApp(), newSecApp(amaro.WithMaxBodyBytes(0))} {
			app.POST("/", read)
			w := httptest.NewRecorder()
			app.ServeHTTP(w, httptest.NewRequest("POST", "/", strings.NewReader(big)))
			if w.Code != 200 {
				t.Fatalf("got %d %q, want 200", w.Code, w.Body.String())
			}
		}
	})
}

// Malformed input is the client's fault: 400, without echoing the
// decoder's message (which can quote request data).
func TestBindErrorsAreClientErrors(t *testing.T) {
	type in struct {
		Name string `json:"name" validate:"required"`
	}
	app := newSecApp()
	app.POST("/", func(c *amaro.Context) error {
		var v in
		return c.BindJSON(&v)
	})
	cases := map[string]string{
		`{"name": <script>`: "invalid request body\n",
		`{}`:                 "field 'Name' is required\n",
	}
	for body, want := range cases {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest("POST", "/", strings.NewReader(body)))
		if w.Code != 400 || w.Body.String() != want {
			t.Errorf("body %q: got %d %q, want 400 %q", body, w.Code, w.Body.String(), want)
		}
	}
}

func TestDefaultServerConfigIsStreamingSafe(t *testing.T) {
	cfg := amaro.DefaultServerConfig()
	if cfg.ReadHeaderTimeout <= 0 || cfg.IdleTimeout <= 0 || cfg.MaxHeaderBytes <= 0 {
		t.Fatalf("slowloris protections missing: %+v", cfg)
	}
	if cfg.ReadTimeout != 0 || cfg.WriteTimeout != 0 {
		t.Fatalf("whole-request timeouts would cut off streams and uploads: %+v", cfg)
	}
	_ = time.Second
}
