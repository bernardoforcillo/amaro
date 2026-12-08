package middlewares_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/middlewares"
)

// Allow one frontend origin to call the API with cookies. Preflight requests
// are answered by the middleware; requests from other origins still reach
// the handler but get no Access-Control-Allow-Origin header, so the browser
// hides the response from the calling page.
func ExampleCORS() {
	app := newExampleApp(middlewares.CORS(middlewares.CORSConfig{
		AllowOrigins:     []string{"https://app.example.com"},
		AllowCredentials: true,
	}))
	app.POST("/api/items", func(c *amaro.Context) error {
		return c.String(http.StatusCreated, "created")
	})

	// Preflight from the allowed origin.
	req := httptest.NewRequest(http.MethodOptions, "/api/items", nil)
	req.Header.Set("Origin", "https://app.example.com")
	req.Header.Set("Access-Control-Request-Method", "POST")
	w := exampleDo(app, req)
	fmt.Println("preflight:", w.Code)
	fmt.Println("  Allow-Origin:", w.Header().Get("Access-Control-Allow-Origin"))
	fmt.Println("  Allow-Credentials:", w.Header().Get("Access-Control-Allow-Credentials"))
	fmt.Println("  Allow-Methods:", w.Header().Get("Access-Control-Allow-Methods"))

	// Actual request from an origin that is not listed.
	req = httptest.NewRequest(http.MethodPost, "/api/items", nil)
	req.Header.Set("Origin", "https://evil.example")
	w = exampleDo(app, req)
	fmt.Printf("other origin: %d, Allow-Origin=%q\n", w.Code, w.Header().Get("Access-Control-Allow-Origin"))

	// Output:
	// preflight: 204
	//   Allow-Origin: https://app.example.com
	//   Allow-Credentials: true
	//   Allow-Methods: GET,HEAD,PUT,PATCH,POST,DELETE
	// other origin: 201, Allow-Origin=""
}

// CSRF rejects state-changing requests that a browser sends from another
// site, lets same-origin and non-browser requests through, and accepts the
// origins passed as trusted.
func ExampleCSRF() {
	app := newExampleApp(middlewares.CSRF("https://app.example.com"))
	app.POST("/transfer", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "ok")
	})

	post := func(label string, headers map[string]string) {
		req := httptest.NewRequest(http.MethodPost, "http://bank.example/transfer", nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		fmt.Println(label, exampleDo(app, req).Code)
	}

	post("cross-site form:", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"})
	post("same origin:    ", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://bank.example"})
	post("trusted origin: ", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://app.example.com"})
	post("curl (no headers):", nil)

	// Output:
	// cross-site form: 403
	// same origin:     200
	// trusted origin:  200
	// curl (no headers): 200
}

// Start from DefaultSecureConfig and add a Content-Security-Policy, which has
// no default. HSTS is only sent on HTTPS requests, here signalled by a TLS
// terminating proxy through X-Forwarded-Proto.
func ExampleSecure() {
	cfg := middlewares.DefaultSecureConfig()
	cfg.ContentSecurityPolicy = "default-src 'self'"
	app := newExampleApp(middlewares.Secure(cfg))
	app.GET("/", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "home")
	})

	w := exampleDo(app, httptest.NewRequest(http.MethodGet, "/", nil))
	for _, h := range []string{
		"Content-Security-Policy",
		"X-Content-Type-Options",
		"X-Frame-Options",
		"Referrer-Policy",
		"Cross-Origin-Opener-Policy",
	} {
		fmt.Printf("%s: %s\n", h, w.Header().Get(h))
	}
	fmt.Printf("HSTS over HTTP: %q\n", w.Header().Get("Strict-Transport-Security"))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	w = exampleDo(app, req)
	fmt.Printf("HSTS over HTTPS: %q\n", w.Header().Get("Strict-Transport-Security"))

	// Output:
	// Content-Security-Policy: default-src 'self'
	// X-Content-Type-Options: nosniff
	// X-Frame-Options: SAMEORIGIN
	// Referrer-Policy: strict-origin-when-cross-origin
	// Cross-Origin-Opener-Policy: same-origin
	// HSTS over HTTP: ""
	// HSTS over HTTPS: "max-age=31536000; includeSubDomains"
}

// Each client (keyed by the IP address in RemoteAddr) gets a bucket of burst
// requests that refills at the given rate; requests over the limit get 429.
func ExampleRateLimiter() {
	app := newExampleApp(middlewares.RateLimiter(0.1, 2)) // 1 request per 10s, bursts of 2
	app.GET("/", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "ok")
	})

	for i := 1; i <= 3; i++ {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "203.0.113.7:51000"
		fmt.Printf("request %d: %d\n", i, exampleDo(app, req).Code)
	}

	// Another client has its own bucket.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "198.51.100.9:42000"
	fmt.Println("other client:", exampleDo(app, req).Code)

	// Output:
	// request 1: 200
	// request 2: 200
	// request 3: 429
	// other client: 200
}
