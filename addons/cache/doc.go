// Package cache provides a small key/value cache abstraction and an amaro
// middleware that caches whole HTTP responses.
//
// The [Cache] interface is the storage contract; [MemoryCache] is the
// in-process implementation, safe for concurrent use. Other packages, such
// as addons/sessions, build on the same interface, so a single store can back
// several features (keys are not namespaced automatically; [CachePage] uses
// the "route_cache:" prefix by default).
//
// [CachePage] is a route middleware that stores the status code, headers and
// body of successful GET responses and replays them for later requests with
// the same key until the TTL expires:
//
//	store := cache.NewMemoryCache()
//	app.GET("/report", reportHandler, cache.CachePage(store, time.Minute))
//
// Only GET requests are cached, and only when the handler returns a nil error
// and a status below 400. Responses that set a cookie, are marked
// Cache-Control private or no-store, or are streamed or hijacked are never
// stored, and Set-Cookie is never replayed. Replayed responses carry an
// "X-Cache: HIT" header.
//
// The default key is the request method and URL (path and query), and
// requests carrying an Authorization or Cookie header bypass the cache,
// since their response may be per-user. Responses must not depend on
// anything else about the request, such as Accept-Encoding. Passing a
// [KeyGenerator] to [CachePage] opts in to caching credentialed requests
// under that key; see [CachePage].
//
// Call [MemoryCache.Close] to stop a MemoryCache's background sweep when the
// cache is discarded.
package cache
