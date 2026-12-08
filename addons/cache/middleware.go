package cache

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"net/http"
	"time"

	"github.com/bernardoforcillo/amaro"
)

// CachedResponse is a response captured by [CachePage]. The middleware
// gob-encodes it and stores the resulting []byte in the [Cache], so a value
// written under the same key by anything else is ignored on lookup.
type CachedResponse struct {
	// StatusCode is the status the handler wrote (200 if it wrote none).
	StatusCode int
	// Headers is a copy of the response headers as they were when the
	// handler returned, replayed on every cache hit.
	Headers http.Header
	// Body is the complete response body.
	Body []byte
}

// responseRecorder captures the response status, headers, and body for caching.
type responseRecorder struct {
	http.ResponseWriter
	statusCode int
	body       *bytes.Buffer
}

func (r *responseRecorder) WriteHeader(statusCode int) {
	r.statusCode = statusCode
	r.ResponseWriter.WriteHeader(statusCode)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	r.body.Write(b)
	return r.ResponseWriter.Write(b)
}

// KeyGenerator computes the cache key for a request in [CachePage]. Two
// requests with the same key receive the same cached response, so a custom
// generator must include every request attribute the response depends on
// (for example the user ID for per-user pages, or Accept-Encoding when a
// compression middleware runs inside the cache). Prefix keys to avoid
// collisions with other users of the same [Cache].
type KeyGenerator func(c *amaro.Context) string

// DefaultKeyGenerator is the [KeyGenerator] used when [CachePage] is given
// none. It returns "route_cache:" followed by the request URL as received by
// the server (normally the path and query string, e.g.
// "route_cache:/items?page=2"). It ignores headers and cookies.
func DefaultKeyGenerator(c *amaro.Context) string {
	return "route_cache:" + c.Request.URL.String()
}

// CachePage returns a middleware that caches complete responses in store for
// ttl (zero or less: no expiry). An optional [KeyGenerator] replaces
// [DefaultKeyGenerator]; only the first one passed is used.
//
// Only GET requests are cached; other methods, including HEAD, go straight
// to the handler. On a miss the handler runs with a writer that both sends
// the response and records it; the response is stored when the handler
// returns a nil error and a status below 400 (so 2xx and 3xx responses are
// cached, 4xx and 5xx are not). On a hit the stored headers, status and body
// are replayed with an added "X-Cache: HIT" header, and the handler does not
// run. Entries that fail to decode are treated as misses; an encoding failure
// is printed to standard output and the response is simply not cached.
//
// The recording writer does not implement http.Flusher or http.Hijacker, so
// do not use CachePage on streaming or websocket routes.
//
// Security: every stored header is replayed to every client that hits the
// same key, including any Set-Cookie header. Headers already set on the
// writer by outer middleware are captured too, so a session cookie set by
// sessions.Start would be handed to other clients whichever order the two
// middlewares run in. Use CachePage only on public responses that are
// identical for all users and on routes without cookie-setting middleware,
// or supply a [KeyGenerator] that separates users.
func CachePage(store Cache, ttl time.Duration, keyGen ...KeyGenerator) amaro.Middleware {
	getKey := DefaultKeyGenerator
	if len(keyGen) > 0 {
		getKey = keyGen[0]
	}

	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			// Only cache GET requests
			if c.Request.Method != http.MethodGet {
				return next(c)
			}

			key := getKey(c)

			// Check cache
			if val, ok := store.Get(key); ok {
				if cachedBytes, ok := val.([]byte); ok {
					var cached CachedResponse
					// Use Gob for simple serialization of struct with headers
					buf := bytes.NewBuffer(cachedBytes)
					if err := gob.NewDecoder(buf).Decode(&cached); err == nil {
						// Replay headers
						for k, v := range cached.Headers {
							for _, h := range v {
								c.Writer.Header().Add(k, h)
							}
						}
						c.Writer.Header().Set("X-Cache", "HIT")
						c.Writer.WriteHeader(cached.StatusCode)
						c.Writer.Write(cached.Body)
						return nil
					}
				}
			}

			// Miss
			recorder := &responseRecorder{
				ResponseWriter: c.Writer,
				statusCode:     http.StatusOK, // Default
				body:           &bytes.Buffer{},
			}
			c.Writer = recorder

			// Process request
			err := next(c)

			// If successful, cache the result
			if err == nil && recorder.statusCode < 400 {
				// Create cached response
				resp := CachedResponse{
					StatusCode: recorder.statusCode,
					Headers:    recorder.Header().Clone(), // Copy headers
					Body:       recorder.body.Bytes(),
				}

				var buf bytes.Buffer
				if err := gob.NewEncoder(&buf).Encode(resp); err == nil {
					store.Set(key, buf.Bytes(), ttl)
				} else {
					fmt.Println("Cache encode error:", err)
				}
			}

			return err
		}
	}
}
