package middlewares_test

import (
	"crypto/tls"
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

func secApp(mw ...amaro.Middleware) *amaro.App {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	for _, m := range mw {
		app.Use(m)
	}
	ok := func(c *amaro.Context) error { return c.String(200, "ok") }
	app.GET("/", ok)
	app.POST("/", ok)
	return app
}

func serve(app *amaro.App, req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	return w
}

func TestCORSRefusesWildcardWithCredentials(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal(`expected a panic for AllowOrigins "*" with AllowCredentials`)
		}
	}()
	middlewares.CORS(middlewares.CORSConfig{AllowCredentials: true})
}

func TestCORSCredentialsWithListedOrigins(t *testing.T) {
	app := secApp(middlewares.CORS(middlewares.CORSConfig{
		AllowOrigins:     []string{"https://app.example.com"},
		AllowCredentials: true,
	}))
	for origin, allowed := range map[string]bool{
		"https://app.example.com": true,
		"https://evil.example":    false,
	} {
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("Origin", origin)
		got := serve(app, req).Header().Get("Access-Control-Allow-Origin")
		if allowed && got != origin {
			t.Errorf("%s: Allow-Origin = %q, want it allowed", origin, got)
		}
		if !allowed && got != "" {
			t.Errorf("%s: Allow-Origin = %q, want it refused", origin, got)
		}
	}
}

func TestJWTDoesNotLeakClaims(t *testing.T) {
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": "42", "role": "admin", "exp": time.Now().Add(time.Hour).Unix(),
	}).SignedString([]byte("test-secret"))
	if err != nil {
		t.Fatal(err)
	}
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.Use(middlewares.JWT(middlewares.WithSecret("test-secret")))
	app.GET("/me", func(c *amaro.Context) error {
		v, ok := c.Get("user")
		token, _ := v.(*jwt.Token)
		if !ok || token == nil {
			return c.String(500, "token missing from context")
		}
		sub, _ := token.Claims.GetSubject()
		return c.String(200, sub)
	})
	req := httptest.NewRequest("GET", "/me", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w := serve(app, req)
	if w.Code != 200 || w.Body.String() != "42" {
		t.Fatalf("got %d %q, want the subject from the context", w.Code, w.Body.String())
	}
	for k, v := range w.Header() {
		if strings.Contains(strings.Join(v, ","), "admin") {
			t.Fatalf("claims leaked in response header %s: %v", k, v)
		}
	}
}

func TestSecureHeaders(t *testing.T) {
	app := secApp(middlewares.Secure())

	h := serve(app, httptest.NewRequest("GET", "/", nil)).Header()
	want := map[string]string{
		"X-Content-Type-Options":     "nosniff",
		"X-Frame-Options":            "SAMEORIGIN",
		"X-Xss-Protection":           "0",
		"Referrer-Policy":            "strict-origin-when-cross-origin",
		"Cross-Origin-Opener-Policy": "same-origin",
	}
	for k, v := range want {
		if got := h.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if h.Get("Strict-Transport-Security") != "" {
		t.Error("HSTS must not be sent over plain HTTP")
	}

	req := httptest.NewRequest("GET", "/", nil)
	req.TLS = &tls.ConnectionState{}
	if got := serve(app, req).Header().Get("Strict-Transport-Security"); got != "max-age=31536000; includeSubDomains" {
		t.Errorf("HSTS = %q", got)
	}

	custom := secApp(middlewares.Secure(middlewares.SecureConfig{HSTSMaxAge: 600, HSTSExcludeSubdomains: true}))
	if got := serve(custom, req).Header().Get("Strict-Transport-Security"); got != "max-age=600" {
		t.Errorf("custom HSTS = %q, want max-age=600 without includeSubDomains", got)
	}
}

func TestCSRF(t *testing.T) {
	app := secApp(middlewares.CSRF("https://app.example.com"))
	cases := []struct {
		name    string
		method  string
		headers map[string]string
		want    int
	}{
		{"cross-site POST", "POST", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, 403},
		{"cross-site POST, Origin only", "POST", map[string]string{"Origin": "https://evil.example"}, 403},
		{"same-origin POST", "POST", map[string]string{"Sec-Fetch-Site": "same-origin"}, 200},
		{"trusted origin POST", "POST", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://app.example.com"}, 200},
		{"non-browser POST", "POST", nil, 200},
		{"cross-site GET", "GET", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, 200},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, "http://api.example.com/", nil)
		for k, v := range tc.headers {
			req.Header.Set(k, v)
		}
		if got := serve(app, req).Code; got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestCSRFRejectsInvalidTrustedOrigin(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected a panic for an invalid trusted origin")
		}
	}()
	middlewares.CSRF("not an origin")
}

func TestRequestIDValidation(t *testing.T) {
	app := secApp(middlewares.RequestID())
	cases := map[string]bool{
		"abc-123": true,
		"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01": true,
		"evil\" injected=\"1":    false,
		strings.Repeat("a", 129): false,
	}
	for in, keep := range cases {
		req := httptest.NewRequest("GET", "/", nil)
		req.Header.Set("X-Request-ID", in)
		got := serve(app, req).Header().Get("X-Request-ID")
		if keep && got != in {
			t.Errorf("valid ID %q replaced by %q", in, got)
		}
		if !keep && (got == in || got == "") {
			t.Errorf("invalid ID %q was kept (or no ID issued): %q", in, got)
		}
	}
}
