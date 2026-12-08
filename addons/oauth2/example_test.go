package oauth2_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/oauth2"
	"github.com/bernardoforcillo/amaro/routers"
	xoauth2 "golang.org/x/oauth2"
)

// ExampleLoginHandler wires the login and callback routes and shows the
// redirect to the provider. It fixes the state only to keep the output
// stable: leave StateGenerator and StateValidator nil to get a random state
// checked through a cookie, or make a custom StateGenerator return a fresh
// random value stored for the browser (for example in its session) and the
// StateValidator compare against that stored value.
func ExampleLoginHandler() {
	cfg := &oauth2.Config{
		Config: xoauth2.Config{
			ClientID:     "my-client",
			ClientSecret: "my-secret",
			RedirectURL:  "https://app.example/auth/callback",
			Scopes:       []string{"email"},
			Endpoint: xoauth2.Endpoint{
				AuthURL:  "https://provider.example/authorize",
				TokenURL: "https://provider.example/token",
			},
		},
		// Fixed only to keep the example's output stable.
		StateGenerator: func(c *amaro.Context) string { return "state-123" },
		StateValidator: func(c *amaro.Context, state string) bool { return state == "state-123" },
		ErrorHandler: func(c *amaro.Context, err error) error {
			return c.String(http.StatusUnauthorized, "login failed")
		},
		SuccessHandler: func(c *amaro.Context, token *xoauth2.Token) error {
			// Look up the user, start a session, then enter the app.
			return c.Redirect(http.StatusSeeOther, "/")
		},
	}

	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/auth/login", oauth2.LoginHandler(cfg))
	app.GET("/auth/callback", oauth2.CallbackHandler(cfg))

	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
	fmt.Println(w.Code)
	fmt.Println(w.Header().Get("Location"))

	// A callback whose state does not match goes to ErrorHandler.
	w = httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/auth/callback?code=abc&state=forged", nil))
	fmt.Println(w.Code, w.Body.String())
	// Output:
	// 307
	// https://provider.example/authorize?client_id=my-client&redirect_uri=https%3A%2F%2Fapp.example%2Fauth%2Fcallback&response_type=code&scope=email&state=state-123
	// 401 login failed
}
