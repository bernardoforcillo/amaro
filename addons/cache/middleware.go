package cache

import (
	"bufio"
	"bytes"
	"encoding/gob"
	"errors"
	"log"
	"net"
	"net/http"
	"strings"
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
	// handler returned, replayed on every cache hit. Set-Cookie is never
	// stored, and never replayed even if present.
	Headers http.Header
	// Body is the complete response body.
	Body []byte
}

// responseRecorder captures the response status, headers, and body for
// caching. It passes Flush and Hijack through to the underlying writer and
// remembers that it did, since such a response is a stream or a protocol
// switch and must not be cached.
type responseRecorder struct {
	http.ResponseWriter
	statusCode int
	body       *bytes.Buffer
	streamed   bool
}

func (r *responseRecorder) WriteHeader(statusCode int) {
	r.statusCode = statusCode
	r.ResponseWriter.WriteHeader(statusCode)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	r.body.Write(b)
	return r.ResponseWriter.Write(b)
}

// Flush implements http.Flusher. A flushed response is not cached.
func (r *responseRecorder) Flush() {
	r.streamed = true
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack implements http.Hijacker when the underlying writer does. A
// hijacked response is not cached.
func (r *responseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	r.streamed = true
	h, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("cache: underlying ResponseWriter does not implement http.Hijacker")
	}
	return h.Hijack()
}

// Unwrap returns the underlying writer, for http.ResponseController.
func (r *responseRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// KeyGenerator computes the cache key for a request in [CachePage]. Two
// requests with the same key receive the same cached response, so a custom
// generator must include every request attribute the response depends on
// (for example the user ID for per-user pages, or Accept-Encoding when a
// compression middleware runs inside the cache). Prefix keys to avoid
// collisions with other users of the same [Cache].
//
// Passing a KeyGenerator to CachePage is also the opt-in for caching
// requests that carry an Authorization or Cookie header, which the default
// configuration passes straight to the handler: see [CachePage].
type KeyGenerator func(c *amaro.Context) string

// DefaultKeyGenerator is the [KeyGenerator] used when [CachePage] is given
// none. It returns "route_cache:" followed by the request method, a space
// and the request URL as received by the server (normally the path and
// query string, e.g. "route_cache:GET /items?page=2"). It ignores headers
// and cookies; CachePage therefore does not cache credentialed requests
// when it uses this generator.
func DefaultKeyGenerator(c *amaro.Context) string {
	return "route_cache:" + c.Request.Method + " " + c.Request.URL.String()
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
// run. Entries that fail to decode are treated as misses; an encoding
// failure is logged with the standard log package and the response is
// simply not cached.
//
// A response is never stored when it:
//
//   - has a Set-Cookie header (including one set on the writer by an outer
//     middleware, such as a session cookie);
//   - has a Cache-Control header with the private or no-store directive;
//   - was flushed (http.Flusher) or hijacked (http.Hijacker) by the
//     handler, as streaming and websocket handlers do. The recording writer
//     passes Flush and Hijack through, so such routes keep working.
//
// Set-Cookie is also never stored or replayed from an existing entry.
//
// Credentialed requests: with the default key, a request that carries an
// Authorization or Cookie header bypasses the cache entirely (it neither
// reads nor fills an entry), because the response may be specific to that
// user and the key cannot tell users apart. To cache such requests, pass a
// [KeyGenerator]: doing so declares that the key covers everything the
// response depends on, so credentialed requests are then cached under that
// key. For a page that is the same for everybody, a generator that ignores
// the credentials, such as DefaultKeyGenerator itself, is enough:
//
//	cache.CachePage(store, time.Minute, cache.DefaultKeyGenerator)
//
// For per-user pages, include the user's identity in the key.
func CachePage(store Cache, ttl time.Duration, keyGen ...KeyGenerator) amaro.Middleware {
	getKey := DefaultKeyGenerator
	customKey := false
	if len(keyGen) > 0 && keyGen[0] != nil {
		getKey = keyGen[0]
		customKey = true
	}

	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			// Only cache GET requests
			if c.Request.Method != http.MethodGet {
				return next(c)
			}
			// Without an explicit key, credentialed requests may get
			// per-user responses: never share them.
			if !customKey && (c.Request.Header.Get("Authorization") != "" || c.Request.Header.Get("Cookie") != "") {
				return next(c)
			}

			key := getKey(c)

			// Check cache
			if val, ok := store.Get(key); ok {
				if cachedBytes, ok := val.([]byte); ok {
					var cached CachedResponse
					buf := bytes.NewBuffer(cachedBytes)
					if err := gob.NewDecoder(buf).Decode(&cached); err == nil {
						for k, v := range cached.Headers {
							if http.CanonicalHeaderKey(k) == "Set-Cookie" {
								continue
							}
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
			orig := c.Writer
			recorder := &responseRecorder{
				ResponseWriter: orig,
				statusCode:     http.StatusOK, // Default
				body:           &bytes.Buffer{},
			}
			c.Writer = recorder
			err := next(c)
			c.Writer = orig

			if err == nil && recorder.statusCode < 400 && cacheable(recorder) {
				headers := recorder.Header().Clone()
				headers.Del("Set-Cookie")
				resp := CachedResponse{
					StatusCode: recorder.statusCode,
					Headers:    headers,
					Body:       recorder.body.Bytes(),
				}

				var buf bytes.Buffer
				if encErr := gob.NewEncoder(&buf).Encode(resp); encErr == nil {
					store.Set(key, buf.Bytes(), ttl)
				} else {
					log.Printf("cache: encoding response for %q: %v", key, encErr)
				}
			}

			return err
		}
	}
}

// cacheable reports whether the recorded response may be shared.
func cacheable(r *responseRecorder) bool {
	if r.streamed {
		return false
	}
	h := r.Header()
	if len(h.Values("Set-Cookie")) > 0 {
		return false
	}
	for _, v := range h.Values("Cache-Control") {
		for _, d := range strings.Split(v, ",") {
			d = strings.TrimSpace(d)
			if i := strings.IndexByte(d, '='); i >= 0 {
				d = strings.TrimSpace(d[:i])
			}
			if strings.EqualFold(d, "private") || strings.EqualFold(d, "no-store") {
				return false
			}
		}
	}
	return true
}
