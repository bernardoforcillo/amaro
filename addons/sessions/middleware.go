package sessions

import (
	"bufio"
	"log"
	"net"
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
//  4. calls the next handler with a response writer that, when the
//     response headers are written (or after the handler if it writes
//     nothing), sets the session cookie: Path "/", HttpOnly, SameSite=Lax,
//     Expires now plus the TTL, and Secure when the request came over TLS
//     or carries "X-Forwarded-Proto: https";
//  5. saves the session with p.Save.
//
// A new session is stored, and gets a cookie, only if the handler changed
// its Data from the zero value or called [Session.Save] or
// [Session.Regenerate]; anonymous visitors who never touch the session
// create no cache entry and receive no cookie. A session loaded from the
// store is saved and its cookie renewed on every request, so the TTL acts
// as an idle timeout. A session ended with [Session.Destroy] is not saved
// and its cookie is expired; one deleted from the store during the request
// (for example with [Manager.Delete]) is not saved again.
//
// The cookie is decided when the response headers are written, so modify
// the session, regenerate or destroy it before writing the response;
// changes to a new session made after that are not stored.
//
// If p.Save fails, its error is returned (when the handler returned nil)
// so the app's error handler can report it, or logged (when the handler
// already returned an error). Only trust X-Forwarded-Proto behind a proxy
// that sets it: a client can send it directly, though that only adds the
// Secure flag.
func Start[T any](p Provider[T]) amaro.Middleware {
	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			cookieName, ttl := p.CookieConfig()

			var requestedID string
			if cookie, err := c.GetCookie(cookieName); err == nil {
				requestedID = cookie.Value
			}

			session, err := p.Get(requestedID)
			if err != nil || session == nil {
				session = p.NewSession()
			}
			if session.store == nil {
				session.store = p
			}
			if requestedID == "" || session.ID != requestedID {
				session.isNew = true
			}
			loadedID := ""
			if !session.isNew {
				loadedID = session.ID
			}

			c.Set(ContextKey, session)

			secure := c.Request.TLS != nil || c.Request.Header.Get("X-Forwarded-Proto") == "https"
			sw := &sessionWriter{ResponseWriter: c.Writer}
			sw.commit = func() {
				switch {
				case session.destroyed:
					if requestedID != "" {
						http.SetCookie(sw.ResponseWriter, &http.Cookie{
							Name: cookieName, Value: "", Path: "/", MaxAge: -1,
							HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode,
						})
					}
				case session.shouldStore():
					sw.cookieID = session.ID
					http.SetCookie(sw.ResponseWriter, &http.Cookie{
						Name:     cookieName,
						Value:    session.ID,
						Path:     "/",
						HttpOnly: true,
						// Secure keeps the session ID off plain HTTP. Lax
						// stops it from riding along on cross-site POSTs
						// (CSRF) while still sending it when users follow
						// links to the site.
						Secure:   secure,
						SameSite: http.SameSiteLaxMode,
						Expires:  time.Now().Add(ttl),
					})
				}
			}

			orig := c.Writer
			c.Writer = sw
			err = next(c)
			sw.commitOnce()
			c.Writer = orig

			// Save only what the browser can come back to: the session
			// must still be wanted and its ID must be the one in the cookie.
			if session.destroyed || !session.shouldStore() || sw.cookieID != session.ID {
				return err
			}
			// Not re-created if deleted from the store during the request.
			if loadedID != "" && session.ID == loadedID {
				if cur, gerr := p.Get(loadedID); gerr != nil || cur == nil || cur.ID != loadedID {
					return err
				}
			}
			if saveErr := p.Save(session); saveErr != nil {
				if err == nil {
					return saveErr
				}
				log.Printf("sessions: saving session: %v", saveErr)
			}
			return err
		}
	}
}

// sessionWriter sets the session cookie just before the response headers
// are sent.
type sessionWriter struct {
	http.ResponseWriter
	commit    func()
	committed bool
	cookieID  string // the session ID sent in the cookie, if any
}

func (w *sessionWriter) commitOnce() {
	if !w.committed {
		w.committed = true
		w.commit()
	}
}

func (w *sessionWriter) WriteHeader(code int) {
	w.commitOnce()
	w.ResponseWriter.WriteHeader(code)
}

func (w *sessionWriter) Write(b []byte) (int, error) {
	w.commitOnce()
	return w.ResponseWriter.Write(b)
}

// Flush implements http.Flusher; it does nothing beyond sending the
// headers if the underlying writer cannot flush.
func (w *sessionWriter) Flush() {
	w.commitOnce()
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// Hijack implements http.Hijacker when the underlying writer supports it.
func (w *sessionWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.commitOnce()
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

// Unwrap returns the underlying writer, for http.ResponseController.
func (w *sessionWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// Get returns the request's session as stored by [Start]. T must match the
// type parameter given to Start: Get returns nil when no session is in the
// context (Start did not run for this route) or it holds a different type.
func Get[T any](c *amaro.Context) *Session[T] {
	if val, ok := c.Get(ContextKey); ok {
		if s, ok := val.(*Session[T]); ok {
			return s
		}
	}
	return nil
}
