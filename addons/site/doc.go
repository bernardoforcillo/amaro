// Package site serves a static site build described by a site-manifest.json
// (version 2).
//
// The manifest is the contract between the build and the server: it lists
// every route with its file, whether it is indexable, its canonical URL,
// alternates and extra headers, plus the redirects the site relies on. This
// package defines the manifest types, parses and validates it, and ships its
// JSON Schema (see [Schema]).
//
// [Load] reads site-manifest.json from the root of a build and fails with an
// error naming the file and the problem, so a server never starts with a
// missing or corrupt manifest. [Parse] does the same for raw bytes: unknown
// fields are rejected and every validation problem is reported at once as a
// [*ValidationError].
//
// [NormalizePath] is the single path normalization used for routes, redirects
// and lookups, so the server and any checker agree on what a URL is. Under
// trailingSlash "ignore", routes and redirect sources match with and without
// the trailing slash. Under "always" the slash is added after a final *name
// too, so a dynamic route is written "/files/*path/".
//
// [Register] serves a build on an amaro app: [Middleware] answers redirects and
// URL normalization, and [Handler] serves the files with their SEO, caching and
// security headers.
//
// # Tutorial
//
// A build needs a site-manifest.json at its root. This is a minimal one, for a
// build with a single index.html:
//
//	{
//		"version": 2,
//		"origin": "https://example.com",
//		"generatedAt": "2026-12-25T10:00:00Z",
//		"routes": [{"path": "/", "file": "index.html", "kind": "static", "index": true}],
//		"redirects": [{"from": "/home", "to": "/"}]
//	}
//
// Serve it by loading the manifest and registering the build, usually an
// embed.FS narrowed with fs.Sub:
//
//	m, err := site.Load(build)
//	if err != nil {
//		log.Fatal(err) // do not start without the redirects
//	}
//	if err := site.Register(app, m, build, site.Options{HealthPath: "/healthz"}); err != nil {
//		log.Fatal(err)
//	}
//
// Before deploying, check the build in CI against the previous release:
//
//	go install github.com/bernardoforcillo/amaro/addons/site/cmd/site@latest
//	site check ./dist --previous https://example.com/site-manifest.json
//
// The first release has no previous one: leave --previous out, and the report
// warns (baseline-unavailable) that url-lost was skipped.
//
// url-lost compares with static routes, alternates and files: a URL that only
// a dynamic route still answers is lost, because it is served with noindex.
//
// The command exits with 0 without errors, 1 with errors and 2 when nothing
// could be checked. See [github.com/bernardoforcillo/amaro/addons/site/check]
// for the rules.
package site
