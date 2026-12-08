package middlewares_test

import (
	"crypto/subtle"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/middlewares"
	"github.com/golang-jwt/jwt/v5"
)

// Protect a route with HTTP Basic authentication. Compare secrets in
// constant time.
func ExampleBasicAuth() {
	app := newExampleApp()
	auth := middlewares.BasicAuth(func(user, pass string, c *amaro.Context) (bool, error) {
		okUser := subtle.ConstantTimeCompare([]byte(user), []byte("admin")) == 1
		okPass := subtle.ConstantTimeCompare([]byte(pass), []byte("s3cret")) == 1
		return okUser && okPass, nil
	})
	app.GET("/admin", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "welcome")
	}, auth)

	w := exampleDo(app, httptest.NewRequest(http.MethodGet, "/admin", nil))
	fmt.Println("no credentials:", w.Code, w.Header().Get("WWW-Authenticate"))

	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.SetBasicAuth("admin", "wrong")
	fmt.Println("wrong password:", exampleDo(app, req).Code)

	req = httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.SetBasicAuth("admin", "s3cret")
	w = exampleDo(app, req)
	fmt.Println("valid:", w.Code, w.Body.String())

	// Output:
	// no credentials: 401 Basic realm="Restricted"
	// wrong password: 401
	// valid: 200 welcome
}

// KeyAuth reads an API key from the X-API-Key header by default.
func ExampleKeyAuth() {
	app := newExampleApp()
	apiKey := []byte("k-123")
	auth := middlewares.KeyAuth(func(key string, c *amaro.Context) (bool, error) {
		return subtle.ConstantTimeCompare([]byte(key), apiKey) == 1, nil
	})
	app.GET("/data", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "data")
	}, auth)

	for _, key := range []string{"", "nope", "k-123"} {
		req := httptest.NewRequest(http.MethodGet, "/data", nil)
		if key != "" {
			req.Header.Set("X-API-Key", key)
		}
		w := exampleDo(app, req)
		fmt.Printf("key %q: %d %s\n", key, w.Code, strings.TrimSpace(w.Body.String()))
	}

	// Output:
	// key "": 401 missing key in header
	// key "nope": 401 invalid key
	// key "k-123": 200 data
}

// Read the key from a query parameter with KeyAuthWithConfig and return a
// generic error that does not reveal why the key was refused.
func ExampleKeyAuthWithConfig() {
	app := newExampleApp()
	auth := middlewares.KeyAuthWithConfig(middlewares.KeyAuthConfig{
		KeyLookup: "query:api_key",
		Validator: func(key string, c *amaro.Context) (bool, error) {
			return subtle.ConstantTimeCompare([]byte(key), []byte("k-123")) == 1, nil
		},
		ErrorHandler: func(c *amaro.Context, err error) error {
			return amaro.NewHTTPError(http.StatusUnauthorized)
		},
	})
	app.GET("/feed", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "feed")
	}, auth)

	fmt.Println(exampleDo(app, httptest.NewRequest(http.MethodGet, "/feed?api_key=bad", nil)).Code)
	fmt.Println(exampleDo(app, httptest.NewRequest(http.MethodGet, "/feed?api_key=k-123", nil)).Code)

	// Output:
	// 401
	// 200
}

// JWT verifies a bearer token and stores the verified *jwt.Token under
// the context key "user".
func ExampleJWT() {
	const secret = "an-example-secret-of-at-least-32-bytes"

	app := newExampleApp()
	app.GET("/me", func(c *amaro.Context) error {
		tok, _ := c.Get("user")
		claims := tok.(*jwt.Token).Claims.(jwt.MapClaims)
		return c.String(http.StatusOK, "hello "+claims["sub"].(string))
	}, middlewares.JWT(middlewares.WithSecret(secret)))

	// Issue a token (normally done by your login endpoint).
	cfg := middlewares.DefaultJWTConfig()
	middlewares.WithSecret(secret)(cfg)
	token, err := middlewares.CreateToken(jwt.MapClaims{"sub": "alice"}, cfg)
	if err != nil {
		fmt.Println(err)
		return
	}

	w := exampleDo(app, httptest.NewRequest(http.MethodGet, "/me", nil))
	fmt.Println("no token:", w.Code, strings.TrimSpace(w.Body.String()))

	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w = exampleDo(app, req)
	fmt.Println("valid token:", w.Code, w.Body.String())

	// Output:
	// no token: 401 {"error":"unauthorized","message":"missing authorization header"}
	// valid token: 200 hello alice
}

// ACL allows a request when the role found by an earlier authentication
// step is in the list. Here a tiny stand-in for an authentication
// middleware stores the role in the context.
func ExampleACL() {
	authenticate := func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			if role := c.GetHeader("X-Demo-Role"); role != "" {
				c.Set("role", role)
			}
			return next(c)
		}
	}
	roleOf := func(c *amaro.Context) (string, error) {
		if role, ok := c.Get("role"); ok {
			return role.(string), nil
		}
		return "", fmt.Errorf("not authenticated")
	}

	app := newExampleApp(authenticate)
	app.DELETE("/posts/1", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "deleted")
	}, middlewares.ACL([]string{"admin", "editor"}, roleOf))

	for _, role := range []string{"", "viewer", "editor"} {
		req := httptest.NewRequest(http.MethodDelete, "/posts/1", nil)
		if role != "" {
			req.Header.Set("X-Demo-Role", role)
		}
		fmt.Printf("role %q: %d\n", role, exampleDo(app, req).Code)
	}

	// Output:
	// role "": 401
	// role "viewer": 403
	// role "editor": 200
}
