package middlewares_test

import (
	"net/http"
	"net/http/httptest"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/routers"
)

// newExampleApp returns an app with the trie router and the given global
// middlewares.
func newExampleApp(mws ...amaro.Middleware) *amaro.App {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	for _, mw := range mws {
		app.Use(mw)
	}
	return app
}

// exampleDo sends req through app and returns the recorded response.
func exampleDo(app *amaro.App, req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	return w
}
