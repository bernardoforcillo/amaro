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
// and lookups, so the server and any checker agree on what a URL is.
//
// [Register] serves a build on an amaro app: [Middleware] answers redirects and
// URL normalization, and [Handler] serves the files with their SEO, caching and
// security headers.
package site
