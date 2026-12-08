package middlewares_test

import (
	"bytes"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/middlewares"
	"github.com/bernardoforcillo/amaro/routers"
	"github.com/golang-jwt/jwt/v5"
)

func auditApp(mws ...amaro.Middleware) *amaro.App {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	for _, mw := range mws {
		app.Use(mw)
	}
	return app
}

func mustPanic(t *testing.T, name string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s: expected a panic", name)
		}
	}()
	f()
}

// --- RateLimiter ---

func TestRateLimiterKeysByIPNotPort(t *testing.T) {
	app := auditApp(middlewares.RateLimiter(0.001, 1))
	app.GET("/", func(c *amaro.Context) error { return c.String(http.StatusOK, "ok") })

	do := func(addr string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = addr
		return serve(app, req)
	}
	if code := do("203.0.113.7:1000").Code; code != http.StatusOK {
		t.Fatalf("first request: got %d, want 200", code)
	}
	// A new connection (new port) from the same IP shares the bucket.
	if code := do("203.0.113.7:1001").Code; code != http.StatusTooManyRequests {
		t.Fatalf("new port, same IP: got %d, want 429", code)
	}
	// IPv6 with port.
	if code := do("[2001:db8::1]:1000").Code; code != http.StatusOK {
		t.Fatalf("ipv6 first: got %d", code)
	}
	if code := do("[2001:db8::1]:2000").Code; code != http.StatusTooManyRequests {
		t.Fatalf("ipv6 new port: got %d, want 429", code)
	}
	// A RemoteAddr without a port is used as is.
	if code := do("unix-socket").Code; code != http.StatusOK {
		t.Fatalf("raw addr: got %d", code)
	}
}

func TestRateLimiterReturnsHTTPError(t *testing.T) {
	var logged int
	app := auditApp(
		middlewares.Logger(middlewares.WithLoggerLogFunc(func(_ *log.Logger, _ time.Duration, _ *amaro.Context, status int) {
			logged = status
		})),
		middlewares.RateLimiter(0.001, 1),
	)
	var handlerErr error
	app.GET("/", func(c *amaro.Context) error { return c.String(http.StatusOK, "ok") })

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	serve(app, req)
	w := serve(app, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("got %d, want 429", w.Code)
	}
	if logged != http.StatusTooManyRequests {
		t.Errorf("Logger saw %d, want 429", logged)
	}

	// Called directly, the middleware returns an *amaro.HTTPError.
	mw := middlewares.RateLimiter(0.001, 1)(func(c *amaro.Context) error { return nil })
	for i := 0; i < 2; i++ {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		handlerErr = mw(amaro.NewContext(httptest.NewRecorder(), r))
	}
	var he *amaro.HTTPError
	if !errors.As(handlerErr, &he) || he.Code != http.StatusTooManyRequests {
		t.Fatalf("got %v, want a 429 *amaro.HTTPError", handlerErr)
	}
}

func TestRateLimiterCustomKey(t *testing.T) {
	app := auditApp(middlewares.RateLimiter(0.001, 1, middlewares.WithRateLimitKey(func(c *amaro.Context) string {
		return c.GetHeader("X-Real-IP")
	})))
	app.GET("/", func(c *amaro.Context) error { return c.String(http.StatusOK, "ok") })

	do := func(realIP string) int {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "10.0.0.1:443" // the proxy
		req.Header.Set("X-Real-IP", realIP)
		return serve(app, req).Code
	}
	if do("198.51.100.1") != http.StatusOK || do("198.51.100.2") != http.StatusOK {
		t.Fatal("distinct clients behind the proxy should have their own buckets")
	}
	if do("198.51.100.1") != http.StatusTooManyRequests {
		t.Fatal("repeat client should be limited")
	}
}

// --- JWT ---

func TestJWTDefaultErrorDoesNotLeakDetails(t *testing.T) {
	const secret = "a-test-secret-of-at-least-32-bytes!!"
	app := auditApp()
	app.GET("/me", func(c *amaro.Context) error { return c.String(http.StatusOK, "ok") },
		middlewares.JWT(middlewares.WithSecret(secret)))

	other, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": "x"}).SignedString([]byte("another-secret"))
	for name, auth := range map[string]string{
		"missing":       "",
		"garbage":       "Bearer not.a.token",
		"bad signature": "Bearer " + other,
		"wrong scheme":  "Basic abc",
	} {
		req := httptest.NewRequest(http.MethodGet, "/me", nil)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		w := serve(app, req)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: got %d, want 401", name, w.Code)
		}
		body := w.Body.String()
		if !strings.Contains(body, "invalid or missing token") {
			t.Errorf("%s: body %q lacks the generic message", name, body)
		}
		for _, leak := range []string{"signature", "parse", "malformed", "scheme", "header"} {
			if strings.Contains(strings.ToLower(body), leak) {
				t.Errorf("%s: body %q leaks %q", name, body, leak)
			}
		}
	}

	// The detail stays available to logs as Internal.
	mw := middlewares.JWT(middlewares.WithSecret(secret))(func(c *amaro.Context) error { return nil })
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Bearer "+other)
	err := mw(amaro.NewContext(httptest.NewRecorder(), req))
	var he *amaro.HTTPError
	if !errors.As(err, &he) || he.Code != http.StatusUnauthorized || he.Internal == nil {
		t.Fatalf("got %#v, want a 401 *amaro.HTTPError with Internal set", err)
	}
}

func TestJWTInvalidPEMPanics(t *testing.T) {
	mustPanic(t, "not PEM", func() { middlewares.JWT(middlewares.WithRSAPublicKeyFromPEM("not a pem")) })
	bad := "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n"
	mustPanic(t, "bad key", func() { middlewares.JWT(middlewares.WithRSAPublicKeyFromPEM(bad)) })
}

// --- Logger ---

func TestLoggerLogsErrorStatus(t *testing.T) {
	var buf bytes.Buffer
	app := auditApp(middlewares.Logger(
		middlewares.WithLogger(log.New(&buf, "", 0)),
		middlewares.WithLoggerLogFunc(func(l *log.Logger, _ time.Duration, c *amaro.Context, status int) {
			l.Printf("%s %d", c.Request.URL.Path, status)
		}),
	))
	app.GET("/notfound", func(c *amaro.Context) error { return amaro.ErrNotFound })
	app.GET("/forbidden", func(c *amaro.Context) error {
		return errors.Join(errors.New("ctx"), amaro.NewHTTPError(http.StatusForbidden))
	})
	app.GET("/plain", func(c *amaro.Context) error { return errors.New("db down") })
	app.GET("/written", func(c *amaro.Context) error {
		_ = c.String(http.StatusAccepted, "partial")
		return errors.New("late failure")
	})

	for _, p := range []string{"/notfound", "/forbidden", "/plain", "/written"} {
		serve(app, httptest.NewRequest(http.MethodGet, p, nil))
	}
	want := "/notfound 404\n/forbidden 403\n/plain 500\n/written 202\n"
	if buf.String() != want {
		t.Fatalf("log:\n%s\nwant:\n%s", buf.String(), want)
	}
}

// --- CORS ---

func TestCORSPlainOptionsReachesHandler(t *testing.T) {
	app := auditApp(middlewares.CORS())
	app.OPTIONS("/res", func(c *amaro.Context) error {
		c.SetHeader("Allow", "GET, OPTIONS")
		return c.String(http.StatusOK, "options handler")
	})

	// OPTIONS without Access-Control-Request-Method is not a preflight.
	req := httptest.NewRequest(http.MethodOptions, "/res", nil)
	req.Header.Set("Origin", "https://a.example")
	w := serve(app, req)
	if w.Code != http.StatusOK || w.Body.String() != "options handler" {
		t.Fatalf("got %d %q, want the OPTIONS handler's response", w.Code, w.Body.String())
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Error("allowed origin should still get CORS headers")
	}
	if w.Header().Get("Access-Control-Allow-Methods") != "" {
		t.Error("non-preflight response should not carry preflight headers")
	}

	// Without Origin either.
	w = serve(app, httptest.NewRequest(http.MethodOptions, "/res", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("no origin: got %d, want 200", w.Code)
	}

	// A real preflight is still answered by CORS.
	req = httptest.NewRequest(http.MethodOptions, "/res", nil)
	req.Header.Set("Origin", "https://a.example")
	req.Header.Set("Access-Control-Request-Method", "POST")
	w = serve(app, req)
	if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Methods") == "" {
		t.Fatalf("preflight: got %d %v", w.Code, w.Header())
	}
}

// --- Compress ---

func TestCompressHonoursQValues(t *testing.T) {
	app := compressApp(func(c *amaro.Context) error {
		return c.String(http.StatusOK, strings.Repeat("hello ", 50))
	})
	for ae, want := range map[string]bool{
		"gzip":                    true,
		"gzip;q=0":                false,
		"gzip; q=0.000":           false,
		"deflate, gzip;q=0.5":     true,
		"GZIP;Q=1":                true,
		"*":                       true,
		"*;q=0":                   false,
		"br, *;q=0.1":             true,
		"gzip;q=0, *":             false,
		"identity":                false,
		"x-gzip-like":             false,
		"":                        false,
		"br;q=1.0, gzip ; q=0.8 ": true,
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Accept-Encoding", ae)
		w := serve(app, req)
		got := w.Header().Get("Content-Encoding") == "gzip"
		if got != want {
			t.Errorf("Accept-Encoding %q: gzip=%v, want %v", ae, got, want)
		}
	}
}

// --- RBAC ---

func TestRBACWithConfigErrorHandler(t *testing.T) {
	var seen []int
	mw := middlewares.RBACWithConfig("admin", middlewares.RBACConfig{
		RoleExtractor: func(c *amaro.Context) (string, error) {
			if r := c.GetHeader("X-Role"); r != "" {
				return r, nil
			}
			return "", errors.New("no role")
		},
		ErrorHandler: func(c *amaro.Context, err error) error {
			var he *amaro.HTTPError
			if errors.As(err, &he) {
				seen = append(seen, he.Code)
			}
			return c.String(http.StatusTeapot, "custom")
		},
	})
	app := auditApp()
	app.GET("/", func(c *amaro.Context) error { return c.String(http.StatusOK, "ok") }, mw)

	for role, want := range map[string]int{"": http.StatusTeapot, "user": http.StatusTeapot, "admin": http.StatusOK} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if role != "" {
			req.Header.Set("X-Role", role)
		}
		if got := serve(app, req).Code; got != want {
			t.Errorf("role %q: got %d, want %d", role, got, want)
		}
	}
	if len(seen) != 2 || !(seen[0]+seen[1] == 401+403) {
		t.Errorf("error handler saw %v, want 401 and 403", seen)
	}

	// Without an ErrorHandler it behaves like RBAC.
	app2 := auditApp()
	app2.GET("/", func(c *amaro.Context) error { return c.String(http.StatusOK, "ok") },
		middlewares.RBACWithConfig("admin", middlewares.RBACConfig{
			RoleExtractor: func(c *amaro.Context) (string, error) { return "user", nil },
		}))
	if got := serve(app2, httptest.NewRequest(http.MethodGet, "/", nil)).Code; got != http.StatusForbidden {
		t.Errorf("default: got %d, want 403", got)
	}
	mustPanic(t, "nil extractor", func() { middlewares.RBACWithConfig("admin", middlewares.RBACConfig{}) })
}

// --- KeyAuth ---

func TestKeyAuthWithConfigKeyLookup(t *testing.T) {
	validator := func(key string, c *amaro.Context) (bool, error) { return key == "k", nil }

	app := auditApp()
	app.GET("/", func(c *amaro.Context) error { return c.String(http.StatusOK, "ok") },
		middlewares.KeyAuthWithConfig(middlewares.KeyAuthConfig{Validator: validator}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-API-Key", "k")
	if got := serve(app, req).Code; got != http.StatusOK {
		t.Fatalf("empty KeyLookup should default to header:X-API-Key, got %d", got)
	}

	for _, bad := range []string{"header", "header:", "body:key", "header:a:b", ":x"} {
		mustPanic(t, bad, func() {
			middlewares.KeyAuthWithConfig(middlewares.KeyAuthConfig{KeyLookup: bad, Validator: validator})
		})
	}
}
