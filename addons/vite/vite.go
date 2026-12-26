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
// Register serves every GET and HEAD path that no other route matches.
// Unknown paths get the app's index.html only for page loads (requests that
// accept text/html, as browser navigations do); fetch and API clients get a
// 404, so a mistyped API path is never answered with the app's HTML.
//
// A build that carries a site-manifest.json can instead be served as a static
// site by addons/site, with its redirects, SEO headers and real 404s. This is
// opt-in: load the manifest with [LoadManifest] and set [Config.Manifest].
// Register and Handler never read the file on their own.
//
//	manifest, err := vite.LoadManifest(sub) // nil if the build has none
//	if err != nil {
//		log.Fatal(err) // corrupt manifest: do not start without its redirects
//	}
//	vite.Register(app, vite.Config{Dist: sub, Manifest: manifest})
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
	"github.com/bernardoforcillo/amaro/addons/site"
)

// Config configures [Register] and [Handler].
type Config struct {
	// Dist is the `vite build` output directory (containing index.html),
	// usually an embed.FS narrowed with fs.Sub. Required unless DevServer
	// is set.
	Dist fs.FS

	// DevServer is the Vite dev server URL, such as http://localhost:5173.
	// When set, requests are proxied there instead of served from Dist.
	// Leave it empty in production. The proxy forwards the browser's Host
	// header, so Vite's own host check (server.allowedHosts) still guards
	// the dev server; serve the app on a loopback address while developing.
	DevServer string

	// AssetsDir is the folder under Dist holding Vite's content-hashed
	// files, which are cached for a year. Default "assets" (Vite's
	// build.assetsDir default). Ignored with Manifest, where addons/site
	// caches the files under "assets/".
	AssetsDir string

	// Manifest, when set and DevServer is empty, serves Dist with addons/site
	// as the manifest describes, with no single-page fallback. Get it from
	// [LoadManifest]; Dist is required.
	Manifest *site.Manifest

	// Site configures addons/site (HSTS, health check, https redirect). It
	// is only used with Manifest, by Register.
	Site site.Options
}

const (
	cacheImmutable  = "public, max-age=31536000, immutable"
	cacheRevalidate = "no-cache"
)

var errNoDist = errors.New("vite: Config.Dist is required when DevServer is not set")

// Router is the part of a route registry that [Register] needs. It is
// satisfied by *amaro.App and *amaro.Group.
type Router interface {
	GET(path string, handler amaro.Handler, middlewares ...amaro.Middleware) error
	HEAD(path string, handler amaro.Handler, middlewares ...amaro.Middleware) error
}

// LoadManifest reads and validates site-manifest.json at the root of dist, for
// [Config.Manifest]. It returns nil and no error if the build has no manifest.
// A nil dist, or a manifest that cannot be read, parsed or validated, is an
// error.
func LoadManifest(dist fs.FS) (*site.Manifest, error) {
	if dist == nil {
		return nil, errors.New("vite: LoadManifest: dist is nil")
	}
	m, err := site.Load(dist)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("vite: %w", err)
	}
	return m, nil
}

// Register builds the frontend handler with [Handler] and registers it on r
// for GET and HEAD at "/" and at the catch-all "/*path", so it serves the
// root and every path below it that no other route claims; the optional
// middlewares wrap those four routes only. Register more specific routes
// (such as an /api group) alongside it in any order. It returns the error
// from Handler or from the first failed route registration.
//
// See [Handler] for what is served. Only GET and HEAD are registered, so
// other methods on unmatched paths still get the router's 404 or 405.
//
// With Manifest set and DevServer empty, Register is [site.Register] with
// Dist, Site and the middlewares instead. That adds redirects, URL
// normalization and security headers, and, on an r that has those methods,
// also registers the two paths for POST, PUT, PATCH, DELETE and OPTIONS to
// answer 405. The middlewares passed to Register do not see the redirects, 405
// and health check responses that site's middleware answers itself.
func Register(r Router, cfg Config, middlewares ...amaro.Middleware) error {
	if cfg.DevServer == "" && cfg.Manifest != nil {
		if cfg.Dist == nil {
			return errNoDist
		}
		return site.Register(r, cfg.Manifest, cfg.Dist, cfg.Site, middlewares...)
	}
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

// Handler returns the frontend handler without registering it, for custom
// routing. Which mode it uses depends on cfg:
//
// With DevServer set, every request is reverse-proxied to the Vite dev
// server (Dist is ignored), including the websocket Vite uses for hot
// reload. The browser's Host header is kept, so Vite's server.allowedHosts
// check still protects the dev server against DNS rebinding, and
// X-Forwarded-For, -Host and -Proto are set. It returns an error if
// DevServer is not an absolute URL with a scheme and host.
//
// Otherwise, with Manifest set, it is [site.Handler] for Manifest and Dist:
// the manifest must be valid, as LoadManifest returns it, and the handler
// does not redirect, check the method or apply Site. Use Register, or
// site.Middleware, for that.
//
// Otherwise it serves the build in Dist, and returns an error if Dist is nil
// or has no index.html. The request path is cleaned, so ".." cannot escape
// Dist. For each request:
//
//   - an existing file is served with http.ServeFileFS (Content-Type by
//     extension, Range and conditional requests supported). Files under
//     AssetsDir, whose names Vite content-hashes, get
//     "Cache-Control: public, max-age=31536000, immutable"; every other file
//     gets "Cache-Control: no-cache", so browsers revalidate index.html and
//     pick up new deployments;
//   - a missing path whose last segment has an extension, such as
//     /assets/old-hash.js or /favicon.ico, returns amaro.ErrNotFound, a real
//     404, rather than HTML that the browser would fail to parse as a script
//     or image;
//   - any other path, including "/" and directories, gets index.html with
//     "Cache-Control: no-cache", so the client-side router (TanStack Router,
//     React Router...) handles deep links.
//
// Directories are never listed.
func Handler(cfg Config) (amaro.Handler, error) {
	if cfg.DevServer != "" {
		return devProxy(cfg.DevServer)
	}
	if cfg.Dist == nil {
		return nil, errNoDist
	}
	if cfg.Manifest != nil {
		return site.Handler(cfg.Manifest, cfg.Dist)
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
		// (TanStack Router, React Router...) handle it. Only page loads
		// get the app: browsers send Accept: text/html for those, while
		// fetch and API clients do not, so a mistyped API path (which the
		// router may route here when nothing else matches) gets a 404
		// instead of HTML with a 200.
		// "/" is the app itself, not a fallback, so it is always served.
		if name != "" && !acceptsHTML(c.Request.Header.Get("Accept")) {
			return amaro.ErrNotFound
		}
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

// acceptsHTML reports whether an Accept header asks for an HTML page, as a
// browser navigation does ("text/html,application/xhtml+xml,..."). A bare
// "*/*", which fetch and most HTTP clients send, does not count.
func acceptsHTML(accept string) bool {
	for accept != "" {
		var part string
		part, accept, _ = strings.Cut(accept, ",")
		mediaType, params, _ := strings.Cut(part, ";")
		mediaType = strings.TrimSpace(mediaType)
		if !strings.EqualFold(mediaType, "text/html") && !strings.EqualFold(mediaType, "application/xhtml+xml") {
			continue
		}
		// Honour an explicit refusal such as "text/html;q=0".
		for params != "" {
			var p string
			p, params, _ = strings.Cut(params, ";")
			if k, v, ok := strings.Cut(strings.TrimSpace(p), "="); ok && strings.EqualFold(k, "q") {
				v = strings.TrimSpace(v)
				if v == "0" || strings.Trim(v, "0.") == "" {
					return false
				}
			}
		}
		return true
	}
	return false
}
