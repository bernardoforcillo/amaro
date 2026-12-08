// Package routers provides Router implementations for amaro.
//
// TrieRouter is the standard router: a prefix tree keyed by path segment,
// with :param and {param} parameters and a trailing *wildcard, matched
// without allocations. Install it with amaro.WithRouter:
//
//	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
//
// The route syntax can be changed with WithConfig and an amaro.RouterConfig.
package routers
