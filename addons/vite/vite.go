// Package vite serves a Vite-built frontend (React, TanStack Router and
// Query, or any other single-page app) from an amaro app.
//
// In production it serves the `vite build` output, usually embedded in the
// binary. In development it proxies to the Vite dev server, hot reload
// included, so the browser talks to one origin in both cases: API calls,
// cookies and CSRF protection behave the same, with no CORS setup.
//
//	//go:embed all:frontend/dist
//	var dist embed.FS
//
//	sub, _ := fs.Sub(dist, "frontend/dist")
//	vite.Register(app, vite.Config{
//		Dist:      sub,
//		DevServer: os.Getenv("VITE_DEV_SERVER"), // e.g. http://localhost:5173
//	})
//
// Register serves every GET and HEAD path that no other route matches, so
// register API routes under their own prefix (e.g. /api): a mistyped API
// path then returns 404 instead of the app's HTML.
package vite

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strings"

	"github.com/bernardoforcillo/amaro"
)

// Config configures the frontend handler.
type Config struct {
	// Dist is the `vite build` output directory (containing index.html).
	Dist fs.FS

	// DevServer is the Vite dev server URL, such as http://localhost:5173.
	// When set, requests are proxied there instead of served from Dist.
	// Leave it empty in production. The proxy forwards the browser's Host
	// header, so Vite's own host check (server.allowedHosts) still guards
	// the dev server; serve the app on a loopback address while developing.
	DevServer string

	// AssetsDir is the folder under Dist holding Vite's content-hashed
	// files, which are cached for a year. Default "assets" (Vite's
	// build.assetsDir default).
	AssetsDir string
}

const (
	cacheImmutable  = "public, max-age=31536000, immutable"
	cacheRevalidate = "no-cache"
)

// Router is satisfied by *amaro.App and *amaro.Group.
type Router interface {
	GET(path string, handler amaro.Handler, middlewares ...amaro.Middleware) error
	HEAD(path string, handler amaro.Handler, middlewares ...amaro.Middleware) error
}

// Register serves the frontend on r for GET and HEAD at "/" and every path
// below it that no other route claims.
func Register(r Router, cfg Config, middlewares ...amaro.Middleware) error {
	h, err := Handler(cfg)
	if err != nil {
		return err
	}
	for _, p := range []string{"/", "/*path"} {
		if err := r.GET(p, h, middlewares...); err != nil {
			return err
		}
		if err := r.HEAD(p, h, middlewares...); err != nil {
			return err
		}
	}
	return nil
}

// Handler returns the frontend handler without registering it.
func Handler(cfg Config) (amaro.Handler, error) {
	if cfg.DevServer != "" {
		return devProxy(cfg.DevServer)
	}
	if cfg.Dist == nil {
		return nil, errors.New("vite: Config.Dist is required when DevServer is not set")
	}
	if _, err := fs.Stat(cfg.Dist, "index.html"); err != nil {
		return nil, fmt.Errorf("vite: Dist has no index.html (run `vite build` first): %w", err)
	}
	assets := strings.Trim(cfg.AssetsDir, "/")
	if assets == "" {
		assets = "assets"
	}
	return distHandler(cfg.Dist, assets+"/"), nil
}

func distHandler(dist fs.FS, assetsPrefix string) amaro.Handler {
	return func(c *amaro.Context) error {
		// path.Clean on a rooted path removes any ".." segments.
		name := strings.TrimPrefix(path.Clean("/"+c.Request.URL.Path), "/")

		if name != "" {
			if info, err := fs.Stat(dist, name); err == nil && !info.IsDir() {
				if strings.HasPrefix(name, assetsPrefix) {
					c.SetHeader("Cache-Control", cacheImmutable)
				} else {
					c.SetHeader("Cache-Control", cacheRevalidate)
				}
				http.ServeFileFS(c.Writer, c.Request, dist, name)
				return nil
			}
			// A missing file (it has an extension) is a real 404; serving
			// the app's HTML in place of a script or image hides the error.
			if path.Ext(name) != "" {
				return amaro.ErrNotFound
			}
		}

		// Anything else is a client-side route: let the app's router
		// (TanStack Router, React Router...) handle it.
		c.SetHeader("Cache-Control", cacheRevalidate)
		http.ServeFileFS(c.Writer, c.Request, dist, "index.html")
		return nil
	}
}

func devProxy(devServer string) (amaro.Handler, error) {
	target, err := url.Parse(devServer)
	if err != nil || target.Scheme == "" || target.Host == "" {
		return nil, fmt.Errorf("vite: invalid DevServer URL %q", devServer)
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.SetXForwarded()
			// Keep the browser's Host. Vite checks it (server.allowedHosts)
			// to stop DNS rebinding, where a malicious site points its own
			// domain at your machine and reads the dev server's source.
			// SetURL rewrites Host to the dev server's address, which would
			// turn that check off.
			pr.Out.Host = pr.In.Host
		},
	}
	// ReverseProxy also forwards the websocket Vite uses for hot reload.
	return func(c *amaro.Context) error {
		proxy.ServeHTTP(c.Writer, c.Request)
		return nil
	}, nil
}
