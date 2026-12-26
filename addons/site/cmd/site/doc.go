// Command site checks a static site build before it is deployed.
//
//	site check <dist> [--previous REF]... [--format text|json|sarif]
//	    [--output FILE] [--build-date YYYY-MM-DD] [--html-weight-limit BYTES]
//
// <dist> is the build directory, with site-manifest.json at its root. The
// rules of [github.com/bernardoforcillo/amaro/addons/site/check] run on it,
// and the server of [github.com/bernardoforcillo/amaro/addons/site] is built
// from it without listening: a build the server would refuse to start with,
// such as one missing the file of a route, is a build-files error.
//
// --previous is a file or URL of the previous release's manifest or sitemap.
// It may be repeated; the first that loads is used. When none does, url-lost is
// skipped with a baseline-unavailable warning, and without the flag it is
// skipped silently.
//
// The report goes to standard output, or to the --output file, in which case
// only a summary line is printed, on standard error. --build-date is the day of
// the build, today in UTC by default.
//
// The exit status is 0 without errors (warnings included), 1 with at least one
// error, and 2 when nothing could be checked or reported: wrong usage, a
// manifest that cannot be read or is invalid, or an output that cannot be
// written. "go run" turns every non-zero status into 1.
//
// In a Dockerfile:
//
//	RUN go run github.com/bernardoforcillo/amaro/addons/site/cmd/site check ./dist \
//	    --previous https://example.com/site-manifest.json \
//	    --previous https://example.com/sitemap.xml
package main
