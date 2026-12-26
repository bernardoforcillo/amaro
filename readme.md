# Amaro

<div align="center">
  <h3>🔥 Secure, zero-allocation Go web framework</h3>
  <p>net/http compatible · ConnectRPC and gRPC ready · React, Vite and TanStack in one binary</p>

[![Go Reference](https://pkg.go.dev/badge/github.com/bernardoforcillo/amaro.svg)](https://pkg.go.dev/github.com/bernardoforcillo/amaro)
[![Tests](https://github.com/bernardoforcillo/amaro/actions/workflows/coverage.yml/badge.svg)](https://github.com/bernardoforcillo/amaro/actions/workflows/coverage.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/bernardoforcillo/amaro)](https://goreportcard.com/report/github.com/bernardoforcillo/amaro)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](license.md)
</div>

---

**Amaro** is a web framework for Go with a Hono-like API. Request hot paths make zero allocations, security protections are on by default, and it is plain `net/http`, so any `http.Handler` (ConnectRPC, grpc-gateway, your existing middleware) plugs in.

> **Moved:** amaro was previously published as `github.com/buildwithgo/amaro` (up to v0.4.x). See [Migrating from buildwithgo/amaro](#-migrating-from-buildwithgoamaro).

## 🚀 Features

- **Secure by Default**: Panic recovery, internal errors kept from clients, request-body limit, slow-client timeouts; CSRF, CORS, security headers and auth middleware ready. See [security.md](security.md).
- **Small Dependency Footprint**: The core package uses only the Go standard library; addons that need more (JWT, OAuth2) bring their own.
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

// Cache public pages (addons/cache). Requests with cookies or an
// Authorization header, and responses that set cookies, are never cached.
store := cache.NewMemoryCache()
defer store.Close()
app.GET("/cached-data", handler, cache.CachePage(store, 5*time.Minute))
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

### Static sites: `addons/site`

`addons/site` serves a static site build described by a `site-manifest.json` (version 2) at its root. The manifest is the contract between the build and the server: every route with its file, whether it is indexable, its canonical URL, alternates and extra headers, plus the redirects the site relies on. Its JSON Schema is [`site-manifest.v2.schema.json`](addons/site/schema/site-manifest.v2.schema.json).

`site.Load` reads and validates the manifest and `site.Register` serves the build on an app or a group. A missing or invalid manifest, or a build that does not match it, is an error, so a server never starts without its redirects.

```go
func ExampleRegister() {
	build := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><head></head><h1>Home</h1>")},
		"site-manifest.json": {Data: []byte(`{
			"version": 2,
			"origin": "https://example.com",
			"generatedAt": "2026-12-25T10:00:00Z",
			"routes": [{"path": "/", "file": "index.html", "kind": "static", "index": true}],
			"redirects": [{"from": "/home", "to": "/"}]
		}`)},
	}

	m, err := site.Load(build)
	if err != nil {
		fmt.Println(err)
		return
	}
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	err = site.Register(app, m, build, site.Options{
		HSTS:       "max-age=31536000",
		HealthPath: "/healthz",
		ForceHTTPS: true, // behind a proxy that sets X-Forwarded-Proto
	})
	if err != nil {
		fmt.Println(err)
		return
	}

	for _, r := range []struct{ method, path, proto string }{
		{http.MethodGet, "/healthz", ""},
		{http.MethodGet, "/home?utm=x", "https"},
		{http.MethodGet, "/", "http"},
		{http.MethodPost, "/", "https"},
	} {
		req := httptest.NewRequest(r.method, r.path, nil)
		if r.proto != "" {
			req.Header.Set("X-Forwarded-Proto", r.proto)
		}
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		fmt.Printf("%-4s %-11s %d %q\n", r.method, r.path, w.Code, w.Header().Get("Location"))
	}
	// Output:
	// GET  /healthz    200 ""
	// GET  /home?utm=x 301 "/?utm=x"
	// GET  /           301 "https://example.com/"
	// POST /           405 ""
}
```

`Register` handles GET and HEAD (other methods get 405), redirects, trailing slash and double slash normalization, alias hosts (`aliasHosts` in the manifest), security, caching and SEO headers, and real 404s. `Options` has three fields, all off by default:

| Field | Effect |
|-------|--------|
| `HSTS` | the `Strict-Transport-Security` value to send |
| `HealthPath` | a path that answers `200 ok`, uncached |
| `ForceHTTPS` | redirects to https when `X-Forwarded-Proto` is `http`; the proxy in front must set or overwrite that header |

Middlewares passed to `Register` do not see the redirects, 405 and health check responses.

### Pre-deploy SEO check: `site check`

The `site check` command checks a build before it is published: lost URLs, redirect chains and loops, canonicals, the sitemap, `lastmod` dates, missing titles and descriptions, and more. Each finding links its source, a Google Search guideline or, for `manifest-schema`, the manifest's JSON Schema; the findings are listed in the [`check` package documentation](https://pkg.go.dev/github.com/bernardoforcillo/amaro/addons/site/check).

```bash
go install github.com/bernardoforcillo/amaro/addons/site/cmd/site@latest
```

```text
site check <dist> [--previous REF]... [--format text|json|sarif]
    [--output FILE] [--build-date YYYY-MM-DD] [--html-weight-limit BYTES]
```

- `<dist>` is the build directory, with `site-manifest.json` at its root.
- `--previous` is a file or URL of the previous release's manifest or sitemap, used to find URLs that would disappear. It may be repeated and the first that loads is used. If none loads, or without the flag, `url-lost` is skipped with a `baseline-unavailable` warning, which does not change the exit code.
- A URL that only a dynamic route still answers counts as lost: dynamic routes are served with `noindex`.
- A manifest that decodes but is invalid is reported as `manifest-schema` errors (exit `1`); no other rule runs.
- `--format` is `text` (default), `json` or `sarif` (for GitHub Code Scanning). `--output` writes the report to a file.

| Exit code | Meaning |
|-----------|---------|
| `0` | no errors (warnings included) |
| `1` | at least one error |
| `2` | nothing could be checked or reported: wrong usage, unreadable or unparseable manifest, unwritable output |

`go run` reports any non-zero status as `1`; install the binary when a script needs to tell `1` from `2`.

As a CI step:

```yaml
- name: Check the site
  run: |
    go install github.com/bernardoforcillo/amaro/addons/site/cmd/site@latest
    site check ./dist/client --previous https://example.com/site-manifest.json
```

Or in a Dockerfile, in a module that requires Amaro:

```dockerfile
RUN go run github.com/bernardoforcillo/amaro/addons/site/cmd/site check ./dist \
    --previous https://example.com/site-manifest.json \
    --previous https://example.com/sitemap.xml
```

The rules are also a Go package, `addons/site/check`:

```go
func ExampleRun() {
	m := &site.Manifest{
		Version: 2,
		Origin:  "https://example.com",
		Routes:  []site.Route{{Path: "/", File: "index.html", Kind: site.KindStatic, Index: true}},
	}
	build := fstest.MapFS{"index.html": {Data: []byte("<title>Home</title>")}}

	report := check.Run(check.Input{
		Manifest: m,
		Dist:     build,
		Baseline: &check.Baseline{Source: "previous deploy", Paths: []string{"/", "/old"}},
	}, check.DefaultRules())

	for _, f := range report.Findings {
		fmt.Println(f.Level, f.Rule, f.Path)
	}
	fmt.Println("errors:", report.Errors())
	// Output:
	// error url-lost /old
	// error description-missing /
	// errors: 2
}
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

### Builds with a site manifest

A build that carries a `site-manifest.json` can be served as a static site instead of a single-page app. It is opt-in: load it with `vite.LoadManifest` and set `Config.Manifest`. `vite.Register` then delegates to `addons/site`, with its redirects, headers and real 404s and no `index.html` fallback; `Config.Site` holds the `site.Options`. The development proxy (`DevServer`) is unaffected, and a build without the file yields a nil manifest, which keeps the behaviour above. The middlewares passed to `Register` do not see the redirects, 405 and health check responses that `site` answers itself.

```go
func ExampleLoadManifest() {
	build := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><p>home</p>")},
		"site-manifest.json": {Data: []byte(`{
			"version": 2,
			"origin": "https://example.com",
			"generatedAt": "2026-01-02T03:04:05Z",
			"routes": [{"path": "/", "file": "index.html", "kind": "static", "index": true}],
			"redirects": [{"from": "/home", "to": "/"}]
		}`)},
	}

	manifest, err := vite.LoadManifest(build)
	if err != nil {
		fmt.Println(err) // a corrupt manifest: do not start
		return
	}
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	if err := vite.Register(app, vite.Config{Dist: build, Manifest: manifest}); err != nil {
		fmt.Println(err)
		return
	}

	for _, path := range []string{"/", "/home", "/users/42"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept", "text/html")
		app.ServeHTTP(w, req)
		fmt.Printf("%-9s %d %q\n", path, w.Code, w.Header().Get("Location"))
	}
	// Output:
	// /         200 ""
	// /home     301 "/"
	// /users/42 404 ""
}
```

## 🔀 Migrating from buildwithgo/amaro

Versions up to v0.4.x were published as `github.com/buildwithgo/amaro`. v0.5.0 is the first release at the new path. Update imports and dependencies with:

```bash
grep -rl 'github.com/buildwithgo/amaro' --include='*.go' . \
  | xargs sed -i 's#github.com/buildwithgo/amaro#github.com/bernardoforcillo/amaro#g'
go get github.com/bernardoforcillo/amaro@latest
go mod tidy
```

v0.5.0 also tightens defaults; read [security.md](security.md) before upgrading. In particular, plain errors returned by handlers now reach clients as `Internal Server Error`, request bodies are limited to 4 MiB, and `Group.Use` middleware now applies to the group's routes.

## 🤝 Contributing

Contributions are welcome! Please feel free to submit a Pull Request.

## 📄 License

This project is licensed under the MIT License - see the [license](license.md) file for details.
