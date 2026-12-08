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
// and a status below 400. Replayed responses carry an "X-Cache: HIT" header.
// The default key is the request URL (path and query), so responses must not
// depend on anything else about the request, such as cookies, the
// Authorization header or Accept-Encoding: see [CachePage] for the security
// implications and [KeyGenerator] to change the key.
package cache
