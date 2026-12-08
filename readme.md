# Amaro

<div align="center">
  <h3>🔥 The blazing fast, zero-dependency Go HTTP framework</h3>
  <p>Inspired by Hono.js, built for performance and simplicity.</p>
</div>

---

**Amaro** is a lightweight, high-performance web framework for Go. It prioritizes zero allocations in the hot path, zero external dependencies, and a developer-friendly API that feels like modern JavaScript frameworks but with the power of Go.

## 🚀 Features

- **Zero Dependency**: Runs on pure Go standard library.
- **Blazing Fast**: Optimized Trie-based router with zero-allocation context pooling.
- **Decoupled Architecture**: Router implementation is fully decoupled from the core framework.
- **Configurable Syntax**: Support for customizable parameter delimiters (e.g. `:id` or `{id}`) via pluggable parsers.
- **Robust Static Serving**: Built-in support for serving static files, SPAs, and directory browsing (configurable).
- **Production-Grade Middlewares**: Includes Auth (Basic, Key, Session, RBAC), CORS, Cache, and more.
- **Group Routing**: Organize routes with prefixes and shared middlewares.
- **Context Pooling**: Reuses request contexts to minimize GC pressure.
- **Addon System**: Extensible with powerful addons like OpenAPI generation and Streaming.

## 📦 Installation

```bash
go get github.com/bernardoforcillo/amaro
```

## ⚡ Quick Start

```go
package main

import (
    "net/http"
    "github.com/bernardoforcillo/amaro"
    "github.com/bernardoforcillo/amaro/routers"
)

func main() {
    // Initialize with the optimized TrieRouter
    app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))

    app.GET("/", func(c *amaro.Context) error {
        return c.String(http.StatusOK, "Hello, Amaro! 🔥")
    })

    app.GET("/json", func(c *amaro.Context) error {
        return c.JSON(http.StatusOK, map[string]string{
            "message": "Blazing fast JSON",
        })
    })

    app.Run("8080")
}
```

## 🛠️ Advanced Configuration

### Customizing Router Syntax

Amaro's TrieRouter is fully decoupled from the syntax it parses. You can define custom rules for identifying parameters using `ParamParser` functions.

```go
// Custom parser for <id> syntax
customParser := func(segment string) (bool, string) {
    if len(segment) > 2 && segment[0] == '<' && segment[len(segment)-1] == '>' {
        return true, segment[1 : len(segment)-1]
    }
    return false, ""
}

config := routers.DefaultTrieRouterConfig()
config.ParamParser = customParser

r := routers.NewTrieRouter(routers.WithConfig(config))
app := amaro.New(amaro.WithRouter(r))

app.GET("/users/<id>", handler) // Matches /users/123
```

### Static File Serving

Serve static files with robust support for SPAs (Single Page Applications).

```go
app.StaticFS("/assets", os.DirFS("./public"))

// Or using the robust Static handler manually for more control
app.GET("/app/*filepath", amaro.StaticHandler(amaro.StaticConfig{
    Root: os.DirFS("./dist"),
    SPA:  true, // Serve index.html on 404
    Index: "index.html",
}))
```

## 🛡️ Middlewares

Amaro comes with a suite of production-grade middlewares.

### Authentication & Authorization

```go
import "github.com/bernardoforcillo/amaro/middlewares"

// Basic Auth
app.Use(middlewares.BasicAuth(func(user, pass string, c *amaro.Context) (bool, error) {
    return user == "admin" && pass == "secret", nil
}))

// API Key Auth
app.Use(middlewares.KeyAuth(func(key string, c *amaro.Context) (bool, error) {
    return key == "valid-api-key", nil
}))

// Session Auth (requires addons/sessions)
app.Use(middlewares.SessionAuth[User](validatorFunc))

// RBAC (Role-Based Access Control)
app.GET("/admin", middlewares.RBAC("admin", roleExtractor), adminHandler)
```

### CORS & Caching

```go
// CORS with options
app.Use(middlewares.CORS(middlewares.CORSConfig{
    AllowOrigins: []string{"https://example.com"},
    AllowCredentials: true,
}))

// Cache responses
store := cache.NewMemoryCache()
app.GET("/cached-data", middlewares.CachePage(store, 5*time.Minute), handler)
```

## 📖 Cookbook

### Accessing Path Parameters

```go
app.GET("/user/:id", func(c *amaro.Context) error {
    id := c.PathParam("id") // Works with :id or {id} or configured syntax
    return c.String(200, "User ID: "+id)
})
```

### Accessing Query Parameters

```go
// GET /search?q=golang
app.GET("/search", func(c *amaro.Context) error {
    query := c.QueryParam("q")
    return c.String(200, "Searching for: "+query)
})
```

## 🔌 Addons

### OpenAPI Generator

Amaro includes a built-in OpenAPI v3 generator to automatically document your API.

```go
import "github.com/bernardoforcillo/amaro/addons/openapi"

// Create generator
gen := openapi.NewGenerator(openapi.Info{
    Title:   "My API",
    Version: "1.0.0",
})
// ... (see full docs for usage)
```

## 📡 gRPC and ConnectRPC

A [ConnectRPC](https://connectrpc.com) handler answers Connect, gRPC and gRPC-Web clients from one `http.Handler`. Mount it with any middleware the service needs:

```go
app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()), amaro.WithH2C())
app.Use(middlewares.CSRF())

app.Mount(greetv1connect.NewGreetServiceHandler(&greeter{}), requireAuth)

app.Run(":8080")
```

- **HTTP/2:** gRPC requires it. `RunTLS` serves HTTP/2 automatically. Behind a proxy that terminates TLS, `WithH2C()` adds HTTP/2 over plain TCP.
- **Middleware works with RPCs:** `Compress` leaves gRPC and Connect streams alone (they compress themselves). `Timeout` lets streams pass once they start. A `401` from your middleware reaches gRPC clients as `Unauthenticated`.
- **grpc-gateway** or any mux expecting a stripped prefix: `app.Mount("/api", http.StripPrefix("/api", mux))`.

[`examples/connect`](examples/connect) runs Connect, gRPC and gRPC-Web clients, the official `grpc-go` client included, against an amaro app with `Secure`, `CSRF`, `Compress`, `Timeout` and auth middleware.

## ⚛️ React, Vite and TanStack

`addons/vite` serves a Vite-built single-page app (React with TanStack Router and TanStack Query, or any other) from the same server and binary as your API:

```go
//go:embed all:frontend/dist
var dist embed.FS

sub, _ := fs.Sub(dist, "frontend/dist")
vite.Register(app, vite.Config{
    Dist:      sub,
    DevServer: os.Getenv("VITE_DEV_SERVER"), // http://localhost:5173 in development
})
```

- **Production:** serves the embedded build. Hashed `/assets/*` files are cached for a year; `index.html` is always revalidated. Client-side routes (`/users/42`) get the app; missing files (`/assets/typo.js`) get a real 404.
- **Development:** proxies to the Vite dev server, hot reload included. The browser uses one origin in both modes, so API calls, cookies and `CSRF` work the same with no CORS setup.
- Register API routes under their own prefix (e.g. `/api`, or a Connect service path) so a mistyped API path returns 404, not HTML.

[`examples/react`](examples/react) is a complete app: React, TanStack Router and Query calling a Connect API, a strict Content-Security-Policy in production, and one Go binary.

TanStack Start's server-side rendering needs a Node server; run it separately and `Mount` a reverse proxy to it if you need SSR.

## 🤝 Contributing

Contributions are welcome! Please feel free to submit a Pull Request.

## 📄 License

This project is licensed under the MIT License - see the [license](license.md) file for details.
