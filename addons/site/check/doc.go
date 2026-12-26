// Package check verifies a site build against its site-manifest.json and the
// Google Search guidelines behind it, so that a CI job or a deploy can fail
// before a regression is published.
//
// [Run] applies a set of [Rule] values, usually [DefaultRules], to an [Input]
// and returns a [Report]. Every finding names its rule and the Source the rule
// comes from. A deploy should be blocked when [Report.Errors] is not zero;
// warnings never block.
//
//	ID                   level  fails when
//	url-lost             error  a baseline path is no longer served or redirected
//	redirect-chain       error  a redirect points at another redirect
//	redirect-loop        error  redirects form a cycle or never end
//	redirect-shadow      error  a redirect takes over an existing route
//	canonical-target     error  a canonical is not an indexable static route
//	sitemap-fragment     error  a sitemap URL has a "#", or the sitemap cannot be read
//	sitemap-noindex      error  the sitemap lists a URL served with noindex
//	lastmod-uniform      warn   every lastmod is the same date
//	lastmod-build-date   warn   more than half of the lastmod values are the build date
//	title-missing        error  an indexable page has no <title>, or cannot be read
//	description-missing  error  an indexable page has no meta description
//	html-weight          warn   an HTML page is over the size limit
//	manifest-schema      error  the manifest is not a valid version 2 manifest
//
// Two more findings are not in [DefaultRules]:
//
//	ID                    level  reported when
//	build-files           error  the server would not start with the build (command only)
//	baseline-unavailable  warn   url-lost is skipped: no previous release loaded or given
//
// Redirects and paths are resolved with [site.NormalizePath] and
// [site.Manifest.ResolveRedirect], the functions the server uses.
//
// Chains and loops are followed from the target of each redirect. A target
// with ":name" or "*name" parameters depends on the request, so it is not
// followed; a redirect from a pattern to a literal target is. An absolute URL
// on another host ends the chain.
//
// url-lost keeps a baseline path that is a static route, an alternate or a file
// the server serves by name (see [site.Manifest.PublicFiles]), or whose
// redirects end on one of those. A redirect to another host also keeps it: an
// external 301 is a deliberate move. A path that only a dynamic route answers,
// directly or after redirects, is lost: dynamic routes are served with noindex.
//
// The lastmod rules look at the routes that declare a lastmod and compare
// calendar dates. The sitemap rules read sitemap.xml, and the sitemaps of the
// same build listed by a sitemap index; a build without sitemap.xml passes.
//
// [LoadBaseline] returns nothing without refs: the "no previous release was
// given" warning is added by the command line tool.
//
// [LoadBaseline] reads the previous release for url-lost, from its manifest or
// its sitemap. When it cannot, it returns a baseline-unavailable warning and
// url-lost is skipped.
//
// The package takes a parsed manifest. A file that cannot be decoded is for
// the caller to report: the command line tool does that itself.
package check
