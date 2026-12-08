// Package sessions provides typed, cookie-identified server-side sessions
// for amaro, stored in any addons/cache [cache.Cache].
//
// A [Manager] creates, loads and saves sessions of a data type T of your
// choice; [Start] is the middleware that runs the lifecycle on every request,
// and [Get] returns the request's *[Session] from a handler:
//
//	type User struct{ ID string }
//
//	store := cache.NewMemoryCache()
//	manager := sessions.NewManager[User](store, "sid", 24*time.Hour)
//	app.Use(sessions.Start[User](manager))
//
//	app.GET("/me", func(c *amaro.Context) error {
//		s := sessions.Get[User](c)
//		return c.String(http.StatusOK, s.Data.ID)
//	})
//
// [New] is a shortcut for the untyped map[string]interface{} flavour, used
// with [Session.Get] and [Session.Set].
//
// Only a random session ID travels to the browser; the data stays in the
// cache under "session:" plus the ID ([KeyPrefix]). IDs are 32 bytes from
// crypto/rand, base64url-encoded. The cookie has Path "/", HttpOnly (not
// readable from JavaScript), SameSite=Lax (not sent on cross-site POSTs,
// which blocks most CSRF) and Secure when the request arrived over HTTPS,
// either directly (TLS) or through a proxy that sets
// "X-Forwarded-Proto: https". The browser keeps it until the TTL elapses,
// and every request pushes that expiry forward, so the TTL acts as an idle
// timeout. An unknown or expired ID yields a fresh session with a new ID, so
// a client cannot choose its own session ID.
//
// A new session is stored, and its cookie sent, only once the handler puts
// data in it (or calls [Session.Save]), so anonymous visitors create no
// cache entries. Make session changes before writing the response.
//
// Security: call [Session.Regenerate] when a user logs in and whenever their
// privileges change. It moves the session to a new ID and deletes the old
// one, so an ID planted in the browser beforehand (session fixation) is
// useless. Call [Session.Destroy] to log out; it deletes the session and
// expires the cookie:
//
//	app.POST("/login", func(c *amaro.Context) error {
//		user, err := authenticate(c)
//		if err != nil {
//			return err
//		}
//		s := sessions.Get[User](c)
//		if err := s.Regenerate(); err != nil {
//			return err
//		}
//		s.Data.ID = user.ID
//		return c.Redirect(http.StatusSeeOther, "/")
//	})
//
// With [cache.MemoryCache], sessions live in process memory: they are lost
// on restart and not shared between replicas.
package sessions
