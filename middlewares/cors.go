package middlewares

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/bernardoforcillo/amaro"
)

// CORSConfig configures the CORS middleware. Zero-valued fields keep the
// values from DefaultCORSConfig.
type CORSConfig struct {
	// AllowOrigins lists the origins (scheme://host[:port], matched exactly)
	// allowed to make cross-origin requests. The special value "*" allows
	// every origin and is sent back literally as Access-Control-Allow-Origin:
	// *. The default is []string{"*"}.
	AllowOrigins []string

	// AllowOriginFunc, if set, decides whether an origin is allowed and
	// replaces AllowOrigins entirely. An allowed origin is reflected back in
	// Access-Control-Allow-Origin, so the function must only accept origins
	// you trust, especially together with AllowCredentials.
	AllowOriginFunc func(origin string) bool

	// AllowMethods is sent in Access-Control-Allow-Methods on preflight
	// responses. The default is GET, HEAD, PUT, PATCH, POST and DELETE.
	AllowMethods []string

	// AllowHeaders is sent in Access-Control-Allow-Headers on preflight
	// responses: the request headers a cross-origin caller may send. The
	// default is Origin, Content-Length, Content-Type and Authorization.
	AllowHeaders []string

	// AllowCredentials sends Access-Control-Allow-Credentials: true, letting
	// browsers include cookies, HTTP authentication or client certificates
	// and expose the response to the calling page. It cannot be combined with
	// AllowOrigins "*" (CORS panics) unless AllowOriginFunc is set. The
	// default is false.
	AllowCredentials bool

	// ExposeHeaders is sent in Access-Control-Expose-Headers: the response
	// headers, beyond the CORS-safelisted ones, that the calling page may
	// read. The default is none.
	ExposeHeaders []string

	// MaxAge is how long, in seconds, browsers may cache a preflight result
	// (Access-Control-Max-Age). The default is 86400 (one day); values of
	// zero or less keep the default.
	MaxAge int
}

var allowedMethodsDefault = []string{"GET", "HEAD", "PUT", "PATCH", "POST", "DELETE"}

// DefaultCORSConfig returns the configuration CORS uses when called without
// arguments: every origin allowed ("*") without credentials; methods GET,
// HEAD, PUT, PATCH, POST and DELETE; request headers Origin, Content-Length,
// Content-Type and Authorization; and a preflight cache of 86400 seconds.
//
// Allowing every origin is only appropriate for public APIs that do not rely
// on cookies or other ambient credentials.
func DefaultCORSConfig() CORSConfig {
	return CORSConfig{
		AllowOrigins: []string{"*"},
		AllowMethods: allowedMethodsDefault,
		AllowHeaders: []string{"Origin", "Content-Length", "Content-Type", "Authorization"},
		MaxAge:       86400,
	}
}

// CORS returns a Cross-Origin Resource Sharing middleware. With no argument
// it uses DefaultCORSConfig. A config passed in is merged field by field over
// the defaults: empty slices, a nil AllowOriginFunc and a MaxAge of zero or
// less keep the default value, so the defaults cannot be cleared this way.
// Only the first config is used.
//
// CORS panics at startup if AllowCredentials is combined with an
// AllowOrigins list containing "*" and no AllowOriginFunc: that would let
// any website make logged-in requests as your users and read the responses.
//
// On every request it adds Vary: Origin. If the request's Origin is allowed,
// it sets Access-Control-Allow-Origin (the origin itself, or "*" when "*" is
// listed), Access-Control-Allow-Credentials when AllowCredentials is set,
// and Access-Control-Expose-Headers. A preflight request, an OPTIONS request
// with both an Origin and an Access-Control-Request-Method header, is
// answered directly with 204 No Content, carrying
// Access-Control-Allow-Methods, -Allow-Headers and -Max-Age when the origin
// is allowed, whether or not an OPTIONS route exists; the handler does not
// run. Every other request, including an OPTIONS request that is not a
// preflight, continues to the next handler (so OPTIONS routes still run):
// CORS does not reject it, it only withholds the headers from origins that
// are not allowed, and the browser then refuses to expose the response to
// the calling page. Server-side protection against cross-site writes is the job
// of CSRF.
//
// Register it with App.Use, before authentication middlewares, so that
// preflight requests are answered even for routes that require credentials
// and even for paths with no OPTIONS route.
func CORS(config ...CORSConfig) amaro.Middleware {
	cfg := DefaultCORSConfig()
	if len(config) > 0 {
		c := config[0]
		// Merge with default if empty
		if len(c.AllowOrigins) > 0 {
			cfg.AllowOrigins = c.AllowOrigins
		}
		if c.AllowOriginFunc != nil {
			cfg.AllowOriginFunc = c.AllowOriginFunc
		}
		if len(c.AllowMethods) > 0 {
			cfg.AllowMethods = c.AllowMethods
		}
		if len(c.AllowHeaders) > 0 {
			cfg.AllowHeaders = c.AllowHeaders
		}
		if c.AllowCredentials {
			cfg.AllowCredentials = true
		}
		if len(c.ExposeHeaders) > 0 {
			cfg.ExposeHeaders = c.ExposeHeaders
		}
		if c.MaxAge > 0 {
			cfg.MaxAge = c.MaxAge
		}
	}

	// Allowing every origin to send credentials lets any website make
	// logged-in requests as your users and read the responses. Browsers
	// refuse "*" with credentials for this reason; reflecting the request's
	// Origin would silently defeat that, so refuse the configuration.
	if cfg.AllowCredentials && cfg.AllowOriginFunc == nil {
		for _, o := range cfg.AllowOrigins {
			if o == "*" {
				panic(`middlewares.CORS: AllowCredentials cannot be combined with AllowOrigins "*"; ` +
					`list the trusted origins or use AllowOriginFunc`)
			}
		}
	}

	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			req := c.Request
			res := c.Writer
			origin := req.Header.Get("Origin")
			allowOrigin := ""

			// A preflight is an OPTIONS request from a browser announcing
			// the method it wants to use; any other OPTIONS request is an
			// ordinary request for the route's OPTIONS handler.
			preflight := req.Method == http.MethodOptions && origin != "" &&
				req.Header.Get("Access-Control-Request-Method") != ""

			c.Writer.Header().Add("Vary", "Origin")

			if cfg.AllowOriginFunc != nil {
				if cfg.AllowOriginFunc(origin) {
					allowOrigin = origin
				}
			} else {
				for _, o := range cfg.AllowOrigins {
					if o == "*" || o == origin {
						allowOrigin = o
						if o == "*" {
							allowOrigin = "*"
						}
						break
					}
				}
			}

			if allowOrigin != "" {
				res.Header().Set("Access-Control-Allow-Origin", allowOrigin)
				if cfg.AllowCredentials {
					res.Header().Set("Access-Control-Allow-Credentials", "true")
				}
				if len(cfg.ExposeHeaders) > 0 {
					res.Header().Set("Access-Control-Expose-Headers", strings.Join(cfg.ExposeHeaders, ","))
				}
			} else {
				// Origin not allowed
				if preflight {
					return c.String(http.StatusNoContent, "")
				}
				return next(c)
			}

			if preflight {
				res.Header().Set("Access-Control-Allow-Methods", strings.Join(cfg.AllowMethods, ","))
				res.Header().Set("Access-Control-Allow-Headers", strings.Join(cfg.AllowHeaders, ","))
				res.Header().Set("Access-Control-Max-Age", strconv.Itoa(cfg.MaxAge))
				return c.String(http.StatusNoContent, "")
			}

			return next(c)
		}
	}
}
