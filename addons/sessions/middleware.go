package sessions

import (
	"net/http"
	"time"

	"github.com/bernardoforcillo/amaro"
)

// ContextKey is the amaro.Context key under which [Start] stores the
// request's *Session[T]. Use [Get] rather than reading it directly, and do
// not use the key for other values.
const ContextKey = "session"

// Start returns a middleware that gives every request a session of type T
// from p. For each request it:
//
//  1. reads the session ID from the cookie named by p.CookieConfig;
//  2. loads that session with p.Get, which yields a new session (new ID)
//     when the ID is missing or unknown; if p.Get fails, p.NewSession is
//     used instead;
//  3. stores the session in the context under [ContextKey];
//  4. sets the session cookie before calling the handler, so it is sent
//     even if the handler writes the response: Path "/", HttpOnly,
//     SameSite=Lax, Expires now plus the TTL, and Secure when the request
//     came over TLS or carries "X-Forwarded-Proto: https";
//  5. calls the next handler and then saves the session with p.Save,
//     whether or not the handler returned an error.
//
// The handler's error is returned; an error from p.Save is ignored. Because
// every request saves its session, each new visitor creates a cache entry
// that lives for the TTL. Only trust X-Forwarded-Proto behind a proxy that
// sets it: a client can send it directly, though that only adds the Secure
// flag. Do not put addons/cache CachePage on routes behind Start; see its
// documentation.
func Start[T any](p Provider[T]) amaro.Middleware {
	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			cookieName, ttl := p.CookieConfig()

			// 1. Extract Session ID from Cookie
			cookie, err := c.GetCookie(cookieName)
			var sessionID string
			if err == nil {
				sessionID = cookie.Value
			}

			// 2. Retrieve/Create Session (Typed)
			session, err := p.Get(sessionID)
			if err != nil {
				session = p.NewSession()
			}

			// 3. Inject into Context
			c.Set(ContextKey, session)

			// 4. Set Cookie (Header)
			http.SetCookie(c.Writer, &http.Cookie{
				Name:     cookieName,
				Value:    session.ID,
				Path:     "/",
				HttpOnly: true,
				// Secure keeps the session ID off plain HTTP. Lax stops it
				// from riding along on cross-site POSTs (CSRF) while still
				// sending it when users follow links to the site.
				Secure:   c.Request.TLS != nil || c.Request.Header.Get("X-Forwarded-Proto") == "https",
				SameSite: http.SameSiteLaxMode,
				Expires:  time.Now().Add(ttl),
			})

			// 5. Call Next Handler
			err = next(c)

			// 6. Save Session
			p.Save(session)

			return err
		}
	}
}

// Get returns the request's session as stored by [Start]. T must match the
// type parameter given to Start: Get returns nil when no session is in the
// context (Start did not run for this route) or it holds a different type.
func Get[T any](c *amaro.Context) *Session[T] {
	if val, ok := c.Get(ContextKey); ok {
		// Type assertion to *Session[T]
		if s, ok := val.(*Session[T]); ok {
			return s
		}
	}
	return nil
}
