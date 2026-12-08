package oauth2

import (
	"context"
	"fmt"
	"net/http"

	"github.com/bernardoforcillo/amaro"
	"golang.org/x/oauth2"
)

// Config configures [LoginHandler] and [CallbackHandler]. It embeds
// golang.org/x/oauth2.Config, which supplies the client ID and secret,
// provider endpoint, redirect URL and scopes, and the AuthCodeURL and
// Exchange methods the handlers use. A Config is read, never modified, by
// the handlers, so one value can serve concurrent requests.
type Config struct {
	oauth2.Config

	// SuccessHandler is called with the token after a successful code
	// exchange. It typically looks up or creates the user, starts a
	// session and redirects into the app; its return value is the
	// handler's result. If nil, the callback responds 200 with the token
	// serialized as JSON, which exposes the access and refresh tokens to
	// the browser: set it in production.
	SuccessHandler func(c *amaro.Context, token *oauth2.Token) error

	// ErrorHandler is called when state validation fails (with an
	// "invalid state" error) or the code exchange fails, and its return
	// value is the handler's result. If nil, an exchange error is returned
	// to amaro's error handling unchanged. It must be set whenever
	// StateValidator is set: a failed state check calls it without a nil
	// check.
	ErrorHandler func(c *amaro.Context, err error) error

	// StateGenerator returns the state value LoginHandler sends to the
	// provider. If nil, the state is empty. It should return an
	// unguessable value tied to the user's browser (for example stored in
	// the session) so StateValidator can check it.
	StateGenerator func(c *amaro.Context) string

	// StateValidator reports whether the state returned by the provider in
	// the callback's "state" query parameter is the one issued for this
	// browser. If nil, the state is not checked at all, which leaves the
	// callback open to login CSRF.
	StateValidator func(c *amaro.Context, state string) bool
}

// LoginHandler returns a handler that starts the authorization code flow:
// it obtains a state from config.StateGenerator (empty if nil) and responds
// 307 Temporary Redirect to the provider URL built by config.AuthCodeURL.
// Register it on a GET route, such as /auth/login.
func LoginHandler(config *Config) amaro.Handler {
	return func(c *amaro.Context) error {
		state := ""
		if config.StateGenerator != nil {
			state = config.StateGenerator(c)
		}
		url := config.AuthCodeURL(state)
		return c.Redirect(http.StatusTemporaryRedirect, url)
	}
}

// CallbackHandler returns a handler for the provider's redirect back to
// config.RedirectURL. It reads the "code" and "state" query parameters,
// checks the state with config.StateValidator when one is set, exchanges the
// code for a token with config.Exchange, and passes the token to
// config.SuccessHandler (or, if nil, responds 200 with the token as JSON).
// Validation and exchange failures go to config.ErrorHandler; see [Config]
// for the behaviour when the handlers are nil.
//
// The token exchange is a request from the server to the provider's token
// endpoint. It runs with context.Background rather than the request's
// context, so it is not cancelled when the client disconnects or a timeout
// middleware fires, and golang.org/x/oauth2 then sends it with
// http.DefaultClient, which has no timeout.
func CallbackHandler(config *Config) amaro.Handler {
	return func(c *amaro.Context) error {
		code := c.QueryParam("code")
		state := c.QueryParam("state")

		if config.StateValidator != nil {
			if !config.StateValidator(c, state) {
				return config.ErrorHandler(c, fmt.Errorf("invalid state"))
			}
		}

		token, err := config.Exchange(context.Background(), code)
		if err != nil {
			if config.ErrorHandler != nil {
				return config.ErrorHandler(c, err)
			}
			return err
		}

		if config.SuccessHandler != nil {
			return config.SuccessHandler(c, token)
		}

		return c.JSON(http.StatusOK, token)
	}
}
