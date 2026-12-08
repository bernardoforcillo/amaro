package amaro_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing/fstest"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/routers"
)

// trace returns a middleware that prints name before calling the next
// handler, to show the order middlewares run in.
func trace(name string) amaro.Middleware {
	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			fmt.Println(name)
			return next(c)
		}
	}
}

// post sends a POST request with a JSON body to app and prints the status
// and body.
func post(app *amaro.App, path, body string) {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	app.ServeHTTP(w, req)
	fmt.Printf("%d %s", w.Code, w.Body.String())
}

// App middlewares run first and for every request, even one that matches no
// route; group and route middlewares follow, only for the matched route.
func ExampleApp_Use() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.Use(trace("app"))

	api := app.Group("/api")
	api.Use(trace("group"))
	api.GET("/items", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "handler\n")
	}, trace("route"))

	call(app, "/api/items")
	call(app, "/missing")
	// Output:
	// app
	// group
	// route
	// 200 handler
	// app
	// 404 Not Found
}

// A sub-group copies its parent's middlewares when it is created; Use calls
// on the parent after that do not reach it.
func ExampleGroup_Group() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))

	api := app.Group("/api")
	api.Use(trace("api"))
	v1 := api.Group("/v1")
	api.Use(trace("api, added later"))

	v1.GET("/ping", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "pong\n")
	})

	call(app, "/api/v1/ping")
	// Output:
	// api
	// 200 pong
}

// Middlewares pass request-scoped values to handlers with Set and Get.
func ExampleContext_Set() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))

	app.Use(func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			// A real middleware would look the user up from a session or token.
			c.Set("user", "ada")
			return next(c)
		}
	})
	app.GET("/me", func(c *amaro.Context) error {
		user, ok := c.Get("user")
		if !ok {
			return amaro.NewHTTPError(http.StatusUnauthorized)
		}
		return c.String(http.StatusOK, "hello "+user.(string)+"\n")
	})

	call(app, "/me")
	// Output: 200 hello ada
}

// BindJSON decodes the body and checks validate tags. Its errors are
// *HTTPError values, so they can be returned as is.
func ExampleContext_BindJSON() {
	type signup struct {
		Name string `json:"name" validate:"required"`
		Age  int    `json:"age" validate:"min=18"`
	}

	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.POST("/signup", func(c *amaro.Context) error {
		var in signup
		if err := c.BindJSON(&in); err != nil {
			return err
		}
		return c.JSON(http.StatusCreated, in)
	})

	post(app, "/signup", `{"name":"Ada","age":36}`)
	post(app, "/signup", `{"name":"","age":12}`)
	post(app, "/signup", `{"name":`)
	// Output:
	// 201 {"name":"Ada","age":36}
	// 400 field 'Name' is required; field 'Age' must be at least 18
	// 400 invalid request body
}

// A custom ErrorHandler can render errors as JSON. It should still keep
// messages of errors that are not *HTTPError away from the client.
func ExampleWithErrorHandler() {
	jsonErrors := func(c *amaro.Context, err error, code int) {
		msg := http.StatusText(code)
		var he *amaro.HTTPError
		if errors.As(err, &he) {
			code = he.Code
			if s, ok := he.Message.(string); ok {
				msg = s
			}
		}
		c.JSON(code, map[string]string{"error": msg})
	}

	app := amaro.New(
		amaro.WithRouter(routers.NewTrieRouter()),
		amaro.WithErrorHandler(jsonErrors),
	)
	app.POST("/users", func(c *amaro.Context) error {
		return amaro.NewHTTPError(http.StatusConflict, "email already registered")
	})
	app.GET("/report", func(c *amaro.Context) error {
		return errors.New("db: connection refused") // not shown to the client
	})

	post(app, "/users", `{}`)
	call(app, "/report")
	call(app, "/missing")
	// Output:
	// 409 {"error":"email already registered"}
	// 500 {"error":"Internal Server Error"}
	// 404 {"error":"Not Found"}
}

// WithMaxBodyBytes limits request bodies. A body declared too large is
// refused before the handler runs; one that only turns out too large while
// being read makes BindJSON return a 413.
func ExampleWithMaxBodyBytes() {
	app := amaro.New(
		amaro.WithRouter(routers.NewTrieRouter()),
		amaro.WithMaxBodyBytes(16),
	)
	app.POST("/notes", func(c *amaro.Context) error {
		var note struct{ Text string }
		if err := c.BindJSON(&note); err != nil {
			return err
		}
		return c.String(http.StatusOK, "saved\n")
	})

	body := `{"Text":"far too long for the limit"}`
	post(app, "/notes", `{"Text":"hi"}`)
	post(app, "/notes", body)

	// Without a Content-Length (for example, a chunked upload).
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/notes", strings.NewReader(body))
	req.ContentLength = -1
	app.ServeHTTP(w, req)
	fmt.Printf("%d %s", w.Code, w.Body.String())
	// Output:
	// 200 saved
	// 413 Request Entity Too Large
	// 413 Request Entity Too Large
}

// StaticFS serves any fs.FS, such as an embed.FS; fstest.MapFS stands in
// for one here.
func ExampleApp_StaticFS() {
	files := fstest.MapFS{
		"index.html":   {Data: []byte("<h1>home</h1>\n")},
		"css/site.css": {Data: []byte("body { margin: 0 }\n")},
	}

	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.StaticFS("/assets", files)

	call(app, "/assets/css/site.css")
	call(app, "/assets/css")
	call(app, "/assets/missing.js")
	// Output:
	// 200 body { margin: 0 }
	// 404 File Not Found
	// 404 File Not Found
}

// Chain bundles middlewares to reuse them as one; the first runs first.
func ExampleChain() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	admin := amaro.Chain(trace("authenticate"), trace("authorize"))

	app.DELETE("/users/:id", func(c *amaro.Context) error {
		c.Status(http.StatusNoContent)
		return nil
	}, admin)

	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/users/7", nil))
	fmt.Println(w.Code)
	// Output:
	// authenticate
	// authorize
	// 204
}

// Redirect sets Location and the status; it writes no body.
func ExampleContext_Redirect() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/old", func(c *amaro.Context) error {
		return c.Redirect(http.StatusMovedPermanently, "/new")
	})

	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/old", nil))
	fmt.Println(w.Code, w.Header().Get("Location"))
	// Output: 301 /new
}
