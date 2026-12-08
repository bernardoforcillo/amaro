package routers_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/routers"
)

func noop(c *amaro.Context) error { return nil }

// Static segments take priority over parameters, and parameters over
// wildcards. Find fills the Context with the captured parameters.
func ExampleNewTrieRouter() {
	r := routers.NewTrieRouter()
	r.GET("/users/new", noop)
	r.GET("/users/:id", noop)
	r.GET("/files/*filepath", noop)

	for _, path := range []string{"/users/new", "/users/42", "/files/css/site.css", "/nope"} {
		ctx := amaro.NewContext(nil, nil)
		route, err := r.Find(http.MethodGet, path, ctx)
		if err != nil {
			fmt.Println(path, "->", err)
			continue
		}
		fmt.Println(path, "->", route.Path, ctx.Params)
	}
	// Output:
	// /users/new -> /users/new []
	// /users/42 -> /users/:id [{id 42}]
	// /files/css/site.css -> /files/*filepath [{filepath css/site.css}]
	// /nope -> code=404, message=Not Found
}

// WithConfig changes the route syntax, here to <name> parameters.
func ExampleWithConfig() {
	angle := func(segment string) (bool, string) {
		if len(segment) > 2 && segment[0] == '<' && segment[len(segment)-1] == '>' {
			return true, segment[1 : len(segment)-1]
		}
		return false, ""
	}

	r := routers.NewTrieRouter(routers.WithConfig(amaro.RouterConfig{
		ParamParser:    angle,
		WildcardParser: amaro.DefaultWildcardParser,
	}))
	app := amaro.New(amaro.WithRouter(r))
	app.GET("/posts/<slug>", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "post "+c.PathParam("slug")+"\n")
	})

	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/posts/hello-world", nil))
	fmt.Print(w.Code, " ", w.Body.String())
	// Output: 200 post hello-world
}

// Routes lists the registered routes, sorted by method and path.
func ExampleTrieRouter_Routes() {
	r := routers.NewTrieRouter()
	r.POST("/users", noop)
	r.GET("/users/:id", noop)
	r.GET("/users", noop)
	r.GET("/health", noop)

	for _, route := range r.Routes() {
		fmt.Println(route.Method, route.Path)
	}
	// Output:
	// GET /health
	// GET /users
	// GET /users/:id
	// POST /users
}
