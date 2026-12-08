package middlewares

import (
	"errors"
	"net/http"
	"strings"

	"github.com/bernardoforcillo/amaro"
)

// KeyAuthConfig configures KeyAuthWithConfig.
type KeyAuthConfig struct {
	// KeyLookup says where to read the key, as "source:name" with source
	// "header", "query" or "cookie", for example "header:X-API-Key",
	// "query:api_key" or "cookie:api_key". The default, also used by
	// KeyAuthWithConfig when it is empty, is "header:X-API-Key". Any other
	// form (an unknown source, a missing or empty name) makes
	// KeyAuthWithConfig panic at setup.
	//
	// Prefer a header: keys in query strings end up in access logs, browser
	// history and Referer headers.
	KeyLookup string

	// AuthScheme, when set, requires a header key to be prefixed with the
	// scheme and a space (for example "Bearer"), and strips that prefix
	// before validation. It applies to header lookups only. The default is
	// empty: the whole header value is the key.
	AuthScheme string

	// Validator reports whether key is valid. It is required:
	// KeyAuthWithConfig panics if it is nil. Compare keys in constant time
	// (crypto/subtle.ConstantTimeCompare).
	Validator func(key string, c *amaro.Context) (bool, error)

	// ErrorHandler is called when the key is missing, has the wrong scheme,
	// is rejected by the Validator, or the Validator returns an error; its
	// return value is returned by the middleware. The default returns an
	// *amaro.HTTPError with status 401 whose message is err's text.
	ErrorHandler func(c *amaro.Context, err error) error

	// Skipper, if it returns true, lets the request through unauthenticated.
	// The default never skips.
	Skipper func(c *amaro.Context) bool
}

// DefaultKeyAuthConfig returns the defaults KeyAuth starts from: the key is
// read from the X-API-Key header, no auth scheme, a Skipper that never skips,
// an ErrorHandler that returns a 401 *amaro.HTTPError, and no Validator.
func DefaultKeyAuthConfig() KeyAuthConfig {
	return KeyAuthConfig{
		KeyLookup: "header:X-API-Key",
		Skipper:   func(c *amaro.Context) bool { return false },
		ErrorHandler: func(c *amaro.Context, err error) error {
			return amaro.NewHTTPError(http.StatusUnauthorized, err.Error())
		},
	}
}

// KeyAuth returns a middleware that requires an API key in the X-API-Key
// request header, checked by validator. A missing or rejected key yields a
// 401 *amaro.HTTPError, rendered by the app's error handler. Use
// KeyAuthWithConfig to read the key from elsewhere or customise errors.
func KeyAuth(validator func(key string, c *amaro.Context) (bool, error)) amaro.Middleware {
	config := DefaultKeyAuthConfig()
	config.Validator = validator
	return KeyAuthWithConfig(config)
}

// KeyAuthWithConfig returns an API-key middleware configured by config. It
// panics if config.Validator is nil or config.KeyLookup is malformed; an
// empty KeyLookup and a nil Skipper or ErrorHandler take the default.
// KeyLookup is parsed once, here.
//
// For each request it extracts the key as KeyLookup describes and calls the
// Validator. If the key is missing or malformed, the Validator returns false,
// or the Validator returns an error, the middleware returns whatever
// config.ErrorHandler returns (a 401 by default) and the handler does not
// run. Otherwise it calls the next handler.
//
// Place it after CORS, so that preflight requests are answered, and before
// any RBAC or ACL middleware.
func KeyAuthWithConfig(config KeyAuthConfig) amaro.Middleware {
	if config.Validator == nil {
		panic("KeyAuth: validator function is required")
	}
	if config.Skipper == nil {
		config.Skipper = DefaultKeyAuthConfig().Skipper
	}
	if config.ErrorHandler == nil {
		config.ErrorHandler = DefaultKeyAuthConfig().ErrorHandler
	}

	if config.KeyLookup == "" {
		config.KeyLookup = DefaultKeyAuthConfig().KeyLookup
	}

	invalidLookup := `middlewares.KeyAuthWithConfig: invalid KeyLookup "` + config.KeyLookup +
		`"; want "header:<name>", "query:<name>" or "cookie:<name>"`
	parts := strings.Split(config.KeyLookup, ":")
	if len(parts) != 2 || parts[1] == "" {
		panic(invalidLookup)
	}

	var extractor func(c *amaro.Context) (string, error)
	switch parts[0] {
	case "header":
		extractor = func(c *amaro.Context) (string, error) {
			key := c.GetHeader(parts[1])
			if key == "" {
				return "", errors.New("missing key in header")
			}
			if config.AuthScheme != "" {
				if !strings.HasPrefix(key, config.AuthScheme+" ") {
					return "", errors.New("invalid key scheme")
				}
				return key[len(config.AuthScheme)+1:], nil
			}
			return key, nil
		}
	case "query":
		extractor = func(c *amaro.Context) (string, error) {
			key := c.QueryParam(parts[1])
			if key == "" {
				return "", errors.New("missing key in query")
			}
			return key, nil
		}
	case "cookie":
		extractor = func(c *amaro.Context) (string, error) {
			cookie, err := c.GetCookie(parts[1])
			if err != nil {
				return "", errors.New("missing key in cookie")
			}
			return cookie.Value, nil
		}
	default:
		panic(invalidLookup)
	}

	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			if config.Skipper(c) {
				return next(c)
			}

			key, err := extractor(c)
			if err != nil {
				return config.ErrorHandler(c, err)
			}

			valid, err := config.Validator(key, c)
			if err != nil {
				return config.ErrorHandler(c, err)
			}
			if !valid {
				return config.ErrorHandler(c, errors.New("invalid key"))
			}

			return next(c)
		}
	}
}
