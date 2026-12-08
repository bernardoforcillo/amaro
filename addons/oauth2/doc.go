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
//		StateGenerator: newStateAndStoreInSession,
//		StateValidator: checkStateFromSession,
//		ErrorHandler:   showLoginError,
//		SuccessHandler: startUserSession,
//	}
//	app.GET("/auth/login", oauth2.LoginHandler(cfg))
//	app.GET("/auth/callback", oauth2.CallbackHandler(cfg))
//
// Here xoauth2 is golang.org/x/oauth2 and github is
// golang.org/x/oauth2/github.
//
// Security: the state parameter is what protects the callback against
// login CSRF, and this package does not generate or check it on its own.
// Always set [Config.StateGenerator] to return an unguessable value (for
// example from crypto/rand) bound to the user's browser, such as stored in
// the session or a short-lived HttpOnly cookie, and set
// [Config.StateValidator] to compare against it. Set [Config.ErrorHandler]
// whenever a StateValidator is set, and set [Config.SuccessHandler]: the
// default success response writes the raw token, including the access and
// refresh tokens, to the browser as JSON.
package oauth2
