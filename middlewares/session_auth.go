package middlewares

import (
	"fmt"
	"net/http"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/sessions"
)

// SessionAuthConfig configures SessionAuthWithConfig. T is the session data
// type and must match the T used with sessions.Start.
type SessionAuthConfig[T any] struct {
	// Validator reports whether the session data belongs to an authenticated
	// user, for example by checking that a user ID is present. It is
	// required: SessionAuthWithConfig panics if it is nil.
	Validator func(data T, c *amaro.Context) (bool, error)

	// ErrorHandler is called when there is no session in the context, the
	// Validator returns false, or the Validator returns an error; its return
	// value is returned by the middleware. The default ignores err and
	// returns a 401 *amaro.HTTPError ("Unauthorized").
	ErrorHandler func(c *amaro.Context, err error) error

	// Skipper, if it returns true, lets the request through unauthenticated.
	// The default never skips.
	Skipper func(c *amaro.Context) bool
}

// DefaultSessionAuthConfig returns the defaults SessionAuth starts from: a
// Skipper that never skips, an ErrorHandler that returns a 401
// *amaro.HTTPError, and no Validator.
func DefaultSessionAuthConfig[T any]() SessionAuthConfig[T] {
	return SessionAuthConfig[T]{
		Skipper: func(c *amaro.Context) bool { return false },
		ErrorHandler: func(c *amaro.Context, err error) error {
			return amaro.NewHTTPError(http.StatusUnauthorized, "Unauthorized")
		},
	}
}

// SessionAuth returns a middleware that requires a session whose data
// validator accepts, answering 401 otherwise. It reads the session that the
// sessions addon's Start middleware placed in the context, so sessions.Start
// must run before it, with the same type parameter T; without it every
// request is rejected. See SessionAuthWithConfig for details.
//
// Session cookies are sent automatically by browsers, so routes protected
// this way also need CSRF protection for state-changing requests.
func SessionAuth[T any](validator func(data T, c *amaro.Context) (bool, error)) amaro.Middleware {
	config := DefaultSessionAuthConfig[T]()
	config.Validator = validator
	return SessionAuthWithConfig(config)
}

// SessionAuthWithConfig returns a session-authentication middleware
// configured by config. It panics if config.Validator is nil; a nil Skipper
// or ErrorHandler takes the default.
//
// For each request it fetches the session with sessions.Get[T]. If there is
// none, or the Validator returns false or an error, it returns whatever
// config.ErrorHandler returns (a 401 by default) and the handler does not
// run. Otherwise it calls the next handler.
func SessionAuthWithConfig[T any](config SessionAuthConfig[T]) amaro.Middleware {
	if config.Validator == nil {
		panic("SessionAuth: validator function is required")
	}
	if config.Skipper == nil {
		config.Skipper = DefaultSessionAuthConfig[T]().Skipper
	}
	if config.ErrorHandler == nil {
		config.ErrorHandler = DefaultSessionAuthConfig[T]().ErrorHandler
	}

	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			if config.Skipper(c) {
				return next(c)
			}

			// Retrieve session
			// Note: This relies on sessions package generic Get function
			// We assume T matches the T used in sessions.Start
			sess := sessions.Get[T](c)
			if sess == nil {
				return config.ErrorHandler(c, fmt.Errorf("session not found"))
			}

			// Validate
			valid, err := config.Validator(sess.Data, c)
			if err != nil {
				return config.ErrorHandler(c, err)
			}
			if !valid {
				return config.ErrorHandler(c, fmt.Errorf("invalid session"))
			}

			return next(c)
		}
	}
}
