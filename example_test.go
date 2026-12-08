package amaro_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/routers"
)

// call sends a GET request to app and prints the status and body.
func call(app *amaro.App, path string) {
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	fmt.Printf("%d %s", w.Code, w.Body.String())
}

func ExampleNew() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/hello/:name", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "Hello, "+c.PathParam("name")+"!\n")
	})

	call(app, "/hello/amaro")
	// Output: 200 Hello, amaro!
}

func ExampleContext_JSON() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/users/:id", func(c *amaro.Context) error {
		return c.JSON(http.StatusOK, map[string]string{"id": c.PathParam("id")})
	})

	call(app, "/users/42")
	// Output: 200 {"id":"42"}
}

func ExampleNewHTTPError() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/admin", func(c *amaro.Context) error {
		// The message of an *HTTPError is sent to the client.
		return amaro.NewHTTPError(http.StatusForbidden, "admins only")
	})
	app.GET("/report", func(c *amaro.Context) error {
		// Any other error stays internal: it is logged, and the client
		// only sees the status text.
		return fmt.Errorf("query failed: connection refused")
	})

	call(app, "/admin")
	call(app, "/report")
	// Output:
	// 403 admins only
	// 500 Internal Server Error
}

func ExampleApp_Group() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))

	requireToken := func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			if c.GetHeader("Authorization") == "" {
				return amaro.NewHTTPError(http.StatusUnauthorized)
			}
			return next(c)
		}
	}

	api := app.Group("/api")
	api.Use(requireToken) // applies to every route registered on api below
	api.GET("/me", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "me\n")
	})

	call(app, "/api/me")
	// Output: 401 Unauthorized
}

func ExampleApp_Mount() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))

	// Any http.Handler: a ConnectRPC service, grpc-gateway, a net/http mux.
	legacy := http.NewServeMux()
	legacy.HandleFunc("/legacy/status", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "ok from net/http")
	})
	app.Mount("/legacy", legacy)

	call(app, "/legacy/status")
	// Output: 200 ok from net/http
}

func ExampleContext_QueryParam() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/search", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "q="+c.QueryParam("q")+"\n")
	})

	call(app, "/search?q=go+web")
	// Output: 200 q=go web
}
