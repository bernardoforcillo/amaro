// Package amaro is a secure, zero-allocation web framework for Go with a
// Hono-like API, built on net/http.
//
// # Getting started
//
//	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
//	app.GET("/users/:id", func(c *amaro.Context) error {
//		return c.JSON(http.StatusOK, map[string]string{"id": c.PathParam("id")})
//	})
//	app.Run(":8080")
//
// Handlers return an error. Return an *HTTPError (see NewHTTPError) to send
// a status and message to the client; any other error is logged and the
// client receives only the status text.
//
// # Secure by default
//
// New enables panic recovery, a 4 MiB request-body limit (WithMaxBodyBytes)
// and slow-client timeouts (DefaultServerConfig). The middlewares package
// adds CSRF, CORS, security headers, rate limiting and authentication.
//
// # Performance
//
// Contexts are pooled and the request hot paths (routing, path and query
// parameters, String, HTML, 404s) make no allocations.
//
// # Interoperability
//
// App is an http.Handler, and Mount serves any http.Handler under a path
// prefix: ConnectRPC and gRPC services (with WithH2C for HTTP/2 without
// TLS), grpc-gateway, or existing net/http code. The addons/vite package
// serves React and other Vite single-page apps from the same binary.
//
// # Module path
//
// Versions up to v0.4.x were published as github.com/buildwithgo/amaro.
package amaro
