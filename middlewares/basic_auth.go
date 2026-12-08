package middlewares

import (
	"encoding/base64"
	"net/http"
	"strings"

	"github.com/bernardoforcillo/amaro"
)

// BasicAuthConfig configures BasicAuthWithConfig.
type BasicAuthConfig struct {
	// Validator checks a decoded username and password and reports whether
	// they are valid. It is required: BasicAuthWithConfig panics if it is
	// nil. Returning false yields a 401; returning a non-nil error aborts the
	// request with that error, which the app's error handler renders.
	//
	// Compare secrets in constant time (crypto/subtle.ConstantTimeCompare)
	// so that response timing does not reveal how much of a password matched.
	Validator func(username, password string, c *amaro.Context) (bool, error)

	// Realm is sent in the WWW-Authenticate challenge. The default is
	// "Restricted". It is inserted into the header verbatim, so it must not
	// contain double quotes.
	Realm string

	// Skipper, if it returns true, lets the request through unauthenticated.
	// The default never skips.
	Skipper func(c *amaro.Context) bool
}

// BasicAuthValidator is the signature of a BasicAuth credential check. It
// reports whether username and password are valid; a non-nil error aborts
// the request with that error.
type BasicAuthValidator func(username, password string, c *amaro.Context) (bool, error)

// DefaultBasicAuthConfig returns the defaults BasicAuth starts from: realm
// "Restricted", a Skipper that never skips and no Validator.
func DefaultBasicAuthConfig() BasicAuthConfig {
	return BasicAuthConfig{
		Realm:   "Restricted",
		Skipper: func(c *amaro.Context) bool { return false },
	}
}

// BasicAuth returns a middleware that requires HTTP Basic authentication
// (RFC 7617), checking credentials with validator and the defaults from
// DefaultBasicAuthConfig. See BasicAuthWithConfig for the full behaviour.
//
// Basic credentials are only base64-encoded, not encrypted: serve the
// protected routes over HTTPS only.
func BasicAuth(validator BasicAuthValidator) amaro.Middleware {
	config := DefaultBasicAuthConfig()
	config.Validator = validator
	return BasicAuthWithConfig(config)
}

// BasicAuthWithConfig returns a middleware that requires HTTP Basic
// authentication as configured by config. It panics if config.Validator is
// nil; an empty Realm or nil Skipper takes the default.
//
// The middleware returns an *amaro.HTTPError with status 401 when the
// Authorization header is missing, is not a "Basic" credential, is not valid
// base64, has no colon separating user and password, or is rejected by the
// Validator. A missing header and rejected credentials also set a
// WWW-Authenticate: Basic realm="..." challenge so browsers prompt for a
// login; malformed headers do not. Valid credentials call the next handler.
//
// Place it after CORS so that preflight requests, which carry no
// credentials, are answered, and before any RBAC or ACL middleware.
func BasicAuthWithConfig(config BasicAuthConfig) amaro.Middleware {
	if config.Validator == nil {
		panic("BasicAuth: validator function is required")
	}
	if config.Skipper == nil {
		config.Skipper = DefaultBasicAuthConfig().Skipper
	}
	if config.Realm == "" {
		config.Realm = "Restricted"
	}

	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			if config.Skipper(c) {
				return next(c)
			}

			auth := c.GetHeader("Authorization")
			if auth == "" {
				c.SetHeader("WWW-Authenticate", `Basic realm="`+config.Realm+`"`)
				return amaro.NewHTTPError(http.StatusUnauthorized, "Unauthorized")
			}

			const prefix = "Basic "
			if !strings.HasPrefix(auth, prefix) {
				return amaro.NewHTTPError(http.StatusUnauthorized, "Invalid authorization header")
			}

			decoded, err := base64.StdEncoding.DecodeString(auth[len(prefix):])
			if err != nil {
				return amaro.NewHTTPError(http.StatusUnauthorized, "Invalid base64")
			}

			creds := strings.SplitN(string(decoded), ":", 2)
			if len(creds) != 2 {
				return amaro.NewHTTPError(http.StatusUnauthorized, "Invalid credentials format")
			}

			valid, err := config.Validator(creds[0], creds[1], c)
			if err != nil {
				return err
			}
			if !valid {
				c.SetHeader("WWW-Authenticate", `Basic realm="`+config.Realm+`"`)
				return amaro.NewHTTPError(http.StatusUnauthorized, "Unauthorized")
			}

			return next(c)
		}
	}
}
