package middlewares

import (
	"net/http"

	"github.com/bernardoforcillo/amaro"
)

// RBACConfig groups the settings of a role check made by RBACWithConfig.
// RBAC and ACL take the role extractor as an argument instead and always
// answer with the fixed 401 and 403 errors they document.
type RBACConfig struct {
	// RoleExtractor returns the role of the current request, usually from a
	// value an authentication middleware (JWT, BasicAuth, SessionAuth) stored
	// in the context. An error means the request is unauthenticated. It is
	// required.
	RoleExtractor func(c *amaro.Context) (string, error)

	// ErrorHandler, if set, handles a denied request: it receives the 401
	// or 403 *amaro.HTTPError RBAC would return, and the middleware returns
	// its result. Nil returns that error unchanged.
	ErrorHandler func(c *amaro.Context, err error) error
}

// RBAC returns a middleware that lets a request through only if its role,
// as returned by roleExtractor, equals requiredRole exactly. There is no role
// hierarchy: an "admin" does not satisfy RBAC("editor", ...); use ACL to
// allow several roles.
//
// If roleExtractor returns an error the middleware returns a 401
// *amaro.HTTPError ("Unauthorized"); if the role does not match it returns a
// 403 ("Forbidden"). Both are rendered by the app's error handler and the
// handler does not run. Use RBACWithConfig to customise the denial.
//
// Place it after the authentication middleware that establishes the role,
// typically on a route or group.
func RBAC(requiredRole string, roleExtractor func(c *amaro.Context) (string, error)) amaro.Middleware {
	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			role, err := roleExtractor(c)
			if err != nil {
				return amaro.NewHTTPError(http.StatusUnauthorized, "Unauthorized")
			}

			if role != requiredRole {
				// Simple check. Could be hierarchical or list check.
				return amaro.NewHTTPError(http.StatusForbidden, "Forbidden")
			}

			return next(c)
		}
	}
}

// RBACWithConfig is like RBAC, with the role extractor and an optional
// error handler taken from config. It panics if config.RoleExtractor is nil.
//
// When a request is denied, the middleware builds the error RBAC would
// return, a 401 *amaro.HTTPError whose Internal is the extractor's error or
// a 403 *amaro.HTTPError, and returns config.ErrorHandler's result for it;
// with a nil ErrorHandler it returns that error unchanged, exactly as RBAC.
func RBACWithConfig(requiredRole string, config RBACConfig) amaro.Middleware {
	if config.RoleExtractor == nil {
		panic("middlewares.RBACWithConfig: RoleExtractor is required")
	}
	extract := config.RoleExtractor
	onError := config.ErrorHandler
	if onError == nil {
		onError = func(_ *amaro.Context, err error) error { return err }
	}
	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			role, err := extract(c)
			if err != nil {
				return onError(c, amaro.NewHTTPError(http.StatusUnauthorized, "Unauthorized").SetInternal(err))
			}
			if role != requiredRole {
				return onError(c, amaro.NewHTTPError(http.StatusForbidden, "Forbidden"))
			}
			return next(c)
		}
	}
}

// ACL returns a middleware that lets a request through only if its role, as
// returned by roleExtractor, is one of allowedRoles (exact, case-sensitive
// match). An extractor error yields a 401 *amaro.HTTPError and a role not in
// the list yields a 403, as with RBAC. An empty allowedRoles denies every
// authenticated request.
func ACL(allowedRoles []string, roleExtractor func(c *amaro.Context) (string, error)) amaro.Middleware {
	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			role, err := roleExtractor(c)
			if err != nil {
				return amaro.NewHTTPError(http.StatusUnauthorized, "Unauthorized")
			}

			for _, allowed := range allowedRoles {
				if role == allowed {
					return next(c)
				}
			}

			return amaro.NewHTTPError(http.StatusForbidden, "Forbidden")
		}
	}
}
