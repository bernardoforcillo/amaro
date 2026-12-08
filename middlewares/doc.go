// Package middlewares provides ready-made amaro.Middleware values for
// security headers, cross-origin and CSRF protection, rate limiting,
// authentication and authorisation, request IDs, logging, timeouts and
// response compression.
//
// Every constructor returns an amaro.Middleware. Register it for the whole
// app with App.Use, for a group with Group.Use, or for one route by passing
// it after the handler, as in app.GET(path, handler, mw...). Middlewares run
// in the order they are added: the first one added is the outermost.
//
// # Security
//
//   - Secure sets defensive response headers (X-Content-Type-Options,
//     X-Frame-Options, Referrer-Policy, Cross-Origin-Opener-Policy, and HSTS
//     on HTTPS requests only). It has no default Content-Security-Policy:
//     set one for your app.
//   - CSRF rejects state-changing cross-origin browser requests with 403,
//     using net/http's CrossOriginProtection (Sec-Fetch-Site, falling back to
//     Origin versus Host). It needs no tokens. GET, HEAD and OPTIONS are never
//     checked, and requests without those headers (non-browser clients) pass.
//   - CORS answers preflight requests and sets Access-Control-* headers for
//     the origins you allow. Combining AllowCredentials with AllowOrigins "*"
//     panics at startup.
//   - RateLimiter is a per-client token bucket that answers 429. It keys
//     clients by the IP address in Request.RemoteAddr, so behind a reverse
//     proxy every client shares the proxy's address unless you pass
//     WithRateLimitKey.
//
// # Authentication and authorisation
//
//   - BasicAuth checks HTTP Basic credentials with your validator.
//   - KeyAuth checks an API key read from a header, query parameter or cookie.
//   - JWT verifies a JSON Web Token with a pinned signing method and stores
//     the verified *jwt.Token in the context under ContextKey ("user" by
//     default).
//   - SessionAuth requires a valid session started by the sessions addon.
//   - RBAC and ACL allow a request only if a role extracted from the context
//     (typically set by one of the middlewares above) matches.
//
// Authentication failures are returned as *amaro.HTTPError values with
// status 401 (403 for a role that is not allowed) and rendered by the app's
// error handler. JWT's default answer is a generic "invalid or missing
// token" that does not reveal why the token was refused.
//
// # Operations
//
//   - RequestID gives every request an X-Request-ID, reusing a safe
//     client-supplied one, and stores it in the context under RequestIDKey.
//   - Logger logs the method, path, status code and latency of each request.
//   - Timeout bounds how long a handler may take before it responds and
//     answers 503 otherwise.
//   - Compress gzips responses for clients that accept it.
//
// # A baseline for browser-facing apps
//
// amaro.New already installs panic recovery as the outermost middleware.
// A reasonable stack on top of it is:
//
//	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
//	app.Use(middlewares.RequestID())  // first, so everything after can log the ID
//	app.Use(middlewares.Logger())
//	cfg := middlewares.DefaultSecureConfig()
//	cfg.ContentSecurityPolicy = "default-src 'self'"
//	app.Use(middlewares.Secure(cfg))
//	app.Use(middlewares.CORS(middlewares.CORSConfig{ // only if other origins call the API
//		AllowOrigins: []string{"https://app.example.com"},
//	}))
//	app.Use(middlewares.CSRF())       // pass trusted cross-origin frontends, if any
//	app.Use(middlewares.Compress())
//
//	app.GET("/report", report, middlewares.Timeout(5*time.Second)) // close to the handler
//
// Ordering advice:
//
//   - Put RequestID and Logger first, so that every request, including
//     rejected ones, gets an ID and a log line.
//   - Put Secure, CORS and CSRF before authentication and handlers, so that
//     their headers are set and cross-origin requests are rejected early.
//     CORS must come before any authentication middleware so that preflight
//     OPTIONS requests, which carry no credentials, are answered.
//   - A frontend on another origin that CORS allows must also be passed to
//     CSRF as a trusted origin, or its POST, PUT, PATCH and DELETE requests
//     are rejected with 403.
//   - Put authentication (BasicAuth, KeyAuth, JWT, SessionAuth) before RBAC
//     or ACL, which read what authentication stored.
//   - Put Timeout as close to the handler as possible, usually on the route
//     itself: it runs the rest of the chain on another goroutine and buffers
//     the response.
//
// The security.md file at the repository root summarises which protections
// amaro enables by default and which of these middlewares to add.
package middlewares
