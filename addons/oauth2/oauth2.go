package oauth2

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"github.com/bernardoforcillo/amaro"
	"golang.org/x/oauth2"
)

// DefaultStateCookieName is the cookie that holds the state between
// [LoginHandler] and [CallbackHandler] when [Config.StateValidator] is nil
// and [Config.StateCookieName] is empty.
const DefaultStateCookieName = "oauth2_state"

// stateCookieMaxAge bounds how long a login may take at the provider.
const stateCookieMaxAge = 10 * time.Minute

// ErrInvalidState is the error passed to [Config.ErrorHandler] when the
// callback's state parameter does not match the one issued for the browser.
var ErrInvalidState = errors.New("invalid state")

// defaultHTTPClient sends the token exchange when neither Config.HTTPClient
// nor the request context supplies a client. Unlike http.DefaultClient it
// has a timeout, so a slow provider cannot hold the request forever.
var defaultHTTPClient = &http.Client{Timeout: 30 * time.Second}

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
	// handler's result. It is required: [CallbackHandler] panics if it is
	// nil, since sending the token to the browser would expose the access
	// and refresh tokens.
	SuccessHandler func(c *amaro.Context, token *oauth2.Token) error

	// ErrorHandler is called when state validation fails (with
	// [ErrInvalidState]) or the code exchange fails, and its return value
	// is the handler's result. If nil, [DefaultErrorHandler] is used.
	ErrorHandler func(c *amaro.Context, err error) error

	// StateGenerator returns the state value LoginHandler sends to the
	// provider. If nil, a random 32-byte value from crypto/rand is used,
	// which is what most applications want. A custom generator must also
	// return an unguessable value.
	StateGenerator func(c *amaro.Context) string

	// StateValidator reports whether the state returned by the provider in
	// the callback's "state" query parameter is the one issued for this
	// browser. If nil, the default check is used: LoginHandler stores the
	// state in a short-lived cookie (see StateCookieName) and
	// CallbackHandler compares it in constant time, then clears the
	// cookie. Set it only together with your own storage of the state,
	// for example in the session; no cookie is set then.
	StateValidator func(c *amaro.Context, state string) bool

	// StateCookieName names the state cookie used when StateValidator is
	// nil. If empty, [DefaultStateCookieName] is used.
	StateCookieName string

	// HTTPClient sends the token exchange request. If nil, the client
	// stored in the request context under golang.org/x/oauth2.HTTPClient is
	// used when present, and otherwise a client with a 30-second timeout.
	HTTPClient *http.Client
}

func (config *Config) stateCookieName() string {
	if config.StateCookieName != "" {
		return config.StateCookieName
	}
	return DefaultStateCookieName
}

// DefaultErrorHandler is used by [CallbackHandler] when
// [Config.ErrorHandler] is nil. It returns a 400 *amaro.HTTPError for
// [ErrInvalidState] and a 401 *amaro.HTTPError for any other failure, such
// as a rejected code exchange. The client sees only a generic message; the
// cause is kept in the error's Internal field for logging.
func DefaultErrorHandler(c *amaro.Context, err error) error {
	if errors.Is(err, ErrInvalidState) {
		return amaro.NewHTTPError(http.StatusBadRequest, "invalid OAuth2 state").SetInternal(err)
	}
	return amaro.NewHTTPError(http.StatusUnauthorized, "OAuth2 login failed").SetInternal(err)
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func randomState() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// LoginHandler returns a handler that starts the authorization code flow:
// it obtains a state from config.StateGenerator, or generates a random one
// when that is nil, and responds 307 Temporary Redirect to the provider URL
// built by config.AuthCodeURL. Register it on a GET route, such as
// /auth/login.
//
// When config.StateValidator is nil, the state is also stored in a cookie
// (see [Config.StateCookieName]) with Path "/", HttpOnly, SameSite=Lax, a
// 10-minute lifetime, and Secure when the request came over TLS or carries
// "X-Forwarded-Proto: https", for [CallbackHandler] to check.
func LoginHandler(config *Config) amaro.Handler {
	return func(c *amaro.Context) error {
		var state string
		if config.StateGenerator != nil {
			state = config.StateGenerator(c)
		} else {
			s, err := randomState()
			if err != nil {
				return amaro.NewHTTPError(http.StatusInternalServerError).SetInternal(err)
			}
			state = s
		}
		if config.StateValidator == nil {
			http.SetCookie(c.Writer, &http.Cookie{
				Name:     config.stateCookieName(),
				Value:    state,
				Path:     "/",
				MaxAge:   int(stateCookieMaxAge / time.Second),
				HttpOnly: true,
				Secure:   isHTTPS(c.Request),
				SameSite: http.SameSiteLaxMode,
			})
		}
		url := config.AuthCodeURL(state)
		return c.Redirect(http.StatusTemporaryRedirect, url)
	}
}

// CallbackHandler returns a handler for the provider's redirect back to
// config.RedirectURL. It reads the "code" and "state" query parameters and
// checks the state: with config.StateValidator when one is set, and
// otherwise against the cookie set by [LoginHandler], compared in constant
// time and then cleared (an empty or missing state never matches). It then
// exchanges the code for a token with config.Exchange and passes the token
// to config.SuccessHandler. Validation and exchange failures go to
// config.ErrorHandler, or [DefaultErrorHandler] when that is nil.
//
// CallbackHandler panics if config.SuccessHandler is nil: there is no safe
// default for what to do with the token.
//
// The token exchange is a request from the server to the provider's token
// endpoint. It runs with the request's context, so it is cancelled when the
// client disconnects or a timeout middleware fires, and is sent with
// config.HTTPClient, the client in the request context under
// golang.org/x/oauth2.HTTPClient, or a client with a 30-second timeout, in
// that order of preference.
func CallbackHandler(config *Config) amaro.Handler {
	if config.SuccessHandler == nil {
		panic("amaro/addons/oauth2: Config.SuccessHandler is required; " +
			"it must turn the token into a session instead of sending it to the browser")
	}
	return func(c *amaro.Context) error {
		onError := config.ErrorHandler
		if onError == nil {
			onError = DefaultErrorHandler
		}
		code := c.QueryParam("code")
		state := c.QueryParam("state")

		if config.StateValidator != nil {
			if !config.StateValidator(c, state) {
				return onError(c, ErrInvalidState)
			}
		} else if !checkStateCookie(c, config, state) {
			return onError(c, ErrInvalidState)
		}

		ctx := c.Request.Context()
		if config.HTTPClient != nil {
			ctx = context.WithValue(ctx, oauth2.HTTPClient, config.HTTPClient)
		} else if _, ok := ctx.Value(oauth2.HTTPClient).(*http.Client); !ok {
			ctx = context.WithValue(ctx, oauth2.HTTPClient, defaultHTTPClient)
		}

		token, err := config.Exchange(ctx, code)
		if err != nil {
			return onError(c, err)
		}
		return config.SuccessHandler(c, token)
	}
}

// checkStateCookie compares state with the state cookie in constant time
// and clears the cookie, which is single-use.
func checkStateCookie(c *amaro.Context, config *Config, state string) bool {
	name := config.stateCookieName()
	cookie, err := c.GetCookie(name)
	if err != nil {
		return false
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isHTTPS(c.Request),
		SameSite: http.SameSiteLaxMode,
	})
	if state == "" || cookie.Value == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(state), []byte(cookie.Value)) == 1
}
