package middlewares

import (
	"fmt"
	"net/http"

	"github.com/bernardoforcillo/amaro"
)

// ErrCrossOriginRequest is returned by CSRF when it rejects a request.
// It is shared: compare with errors.Is and never modify it.
var ErrCrossOriginRequest = amaro.NewHTTPError(http.StatusForbidden, "cross-origin request rejected")

// CSRF protects against cross-site request forgery by rejecting state-changing
// requests (anything but GET, HEAD and OPTIONS) that a browser sends from
// another origin. It needs no tokens or cookies: it relies on the
// Sec-Fetch-Site header every current browser sends, falling back to
// comparing Origin with Host. Requests without either header (curl, server
// to server, mobile apps) are not browser-driven and pass.
//
// It is built on net/http's CrossOriginProtection. trustedOrigins lists
// other origins allowed to make such requests, such as a frontend served
// from a separate domain ("https://app.example.com"); an invalid origin
// panics at startup.
//
// GET, HEAD and OPTIONS are never checked, so they must not change state.
//
// A rejected request gets ErrCrossOriginRequest, a 403 *amaro.HTTPError
// rendered by the app's error handler, and the handler does not run.
// Register it with App.Use, before authentication and handlers. A frontend
// that CORS allows from another origin must also be listed here, or its
// state-changing requests are rejected.
func CSRF(trustedOrigins ...string) amaro.Middleware {
	p := http.NewCrossOriginProtection()
	for _, origin := range trustedOrigins {
		if err := p.AddTrustedOrigin(origin); err != nil {
			panic(fmt.Sprintf("middlewares.CSRF: invalid trusted origin %q: %v", origin, err))
		}
	}
	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			if err := p.Check(c.Request); err != nil {
				return ErrCrossOriginRequest
			}
			return next(c)
		}
	}
}
