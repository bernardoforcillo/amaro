// Package oauth2 adds the OAuth 2.0 authorization code flow to an amaro app,
// built on golang.org/x/oauth2.
//
// [LoginHandler] redirects the browser to the provider's consent page and
// [CallbackHandler] receives the provider's redirect, exchanges the
// authorization code for a token and passes it to your
// [Config.SuccessHandler]:
//
//	cfg := &oauth2.Config{
//		Config: xoauth2.Config{
//			ClientID:     os.Getenv("OAUTH_CLIENT_ID"),
//			ClientSecret: os.Getenv("OAUTH_CLIENT_SECRET"),
//			RedirectURL:  "https://example.com/auth/callback",
//			Scopes:       []string{"openid", "email"},
//			Endpoint:     github.Endpoint,
//		},
//		SuccessHandler: startUserSession, // required
//	}
//	app.GET("/auth/login", oauth2.LoginHandler(cfg))
//	app.GET("/auth/callback", oauth2.CallbackHandler(cfg))
//
// Here xoauth2 is golang.org/x/oauth2 and github is
// golang.org/x/oauth2/github.
//
// Security: the state parameter protects the callback against login CSRF.
// By default LoginHandler generates a random state with crypto/rand and
// stores it in a 10-minute HttpOnly, SameSite=Lax cookie (Secure over
// HTTPS), and CallbackHandler compares it in constant time and clears the
// cookie, rejecting the callback with [ErrInvalidState] on a mismatch.
// [Config.StateGenerator] and [Config.StateValidator] override generation
// and checking, for example to keep the state in the session instead.
// Failures go to [Config.ErrorHandler], or [DefaultErrorHandler], which
// returns generic 400 and 401 errors. [Config.SuccessHandler] is required
// (CallbackHandler panics without it), so tokens are never sent to the
// browser by default. The token exchange uses the request's context and an
// HTTP client with a timeout (see [Config.HTTPClient]).
package oauth2
