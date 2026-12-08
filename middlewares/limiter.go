package middlewares

import (
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bernardoforcillo/amaro"
)

type rateLimiter struct {
	rate      float64 // tokens per second
	burst     int
	tokens    float64
	lastCheck time.Time
	mu        sync.Mutex
}

// Allow checks if a token is available
func (l *rateLimiter) Allow() bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	elapsed := now.Sub(l.lastCheck).Seconds()
	l.lastCheck = now

	// Refill
	l.tokens += elapsed * l.rate
	if l.tokens > float64(l.burst) {
		l.tokens = float64(l.burst)
	}

	// Consume
	if l.tokens >= 1.0 {
		l.tokens -= 1.0
		return true
	}
	return false
}

// RateLimitOption configures RateLimiter.
type RateLimitOption func(*rateLimitConfig)

type rateLimitConfig struct {
	key func(*amaro.Context) string
}

// WithRateLimitKey replaces the function that identifies the client of a
// request; requests with the same key share one bucket. The default,
// RemoteAddrIP, uses the IP address of the connection's peer.
//
// Behind a reverse proxy or load balancer every request comes from the
// proxy's address, so use a key derived from the header your proxy sets
// (for example X-Real-IP or the last X-Forwarded-For entry it appends).
// Only do so when every request reaches the app through that proxy:
// otherwise clients can send the header themselves and pick a fresh bucket
// for each request. An empty key is a valid key, shared by all requests
// that return it. key must not be nil.
func WithRateLimitKey(key func(*amaro.Context) string) RateLimitOption {
	return func(cfg *rateLimitConfig) {
		cfg.key = key
	}
}

// RemoteAddrIP returns the IP address part of c.Request.RemoteAddr, without
// the port, so that every connection from one address shares a bucket. If
// RemoteAddr has no port it is returned unchanged. It is RateLimiter's
// default key.
func RemoteAddrIP(c *amaro.Context) string {
	addr := c.Request.RemoteAddr
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}

// RateLimiter returns a middleware that limits each client to
// requestsPerSecond requests per second on average, with bursts of up to
// burst requests, using an in-memory token bucket per client. A new client
// starts with a full bucket. A request over the limit makes the middleware
// return a 429 *amaro.HTTPError ("Too Many Requests"), rendered by the
// app's error handler, and the handler does not run.
//
// By default clients are keyed by the IP address in Request.RemoteAddr
// (see RemoteAddrIP), so opening new connections does not give a client a
// new bucket. Behind a reverse proxy or load balancer, RemoteAddr is the
// proxy's address and all clients would share its bucket; forwarded headers
// such as X-Forwarded-For are not consulted unless you pass WithRateLimitKey.
// Buckets live in the memory of one process, so each replica of a scaled
// service counts separately.
//
// Each call starts a background goroutine that, every minute, forgets
// clients idle for more than three minutes. It cannot be stopped and runs
// for the life of the process, so create the middleware once at startup
// rather than per request or per test.
//
// Register it early with App.Use, after RequestID and Logger, so that
// rejected requests are still logged but do no further work.
func RateLimiter(requestsPerSecond float64, burst int, opts ...RateLimitOption) amaro.Middleware {
	cfg := rateLimitConfig{key: RemoteAddrIP}
	for _, opt := range opts {
		opt(&cfg)
	}
	if cfg.key == nil {
		panic("middlewares.RateLimiter: WithRateLimitKey requires a non-nil key function")
	}

	type client struct {
		limiter  *rateLimiter
		lastSeen atomic.Int64 // UnixNano
	}

	var mu sync.RWMutex
	clients := make(map[string]*client)

	// Cleanup routine (leak prevention) - strictly primitive
	go func() {
		for {
			time.Sleep(1 * time.Minute)
			limit := int64(3 * time.Minute)

			// Snapshot expired keys
			mu.RLock()
			var toDelete []string
			now := time.Now().UnixNano()
			for ip, c := range clients {
				if now-c.lastSeen.Load() > limit {
					toDelete = append(toDelete, ip)
				}
			}
			mu.RUnlock()

			if len(toDelete) > 0 {
				mu.Lock()
				now = time.Now().UnixNano()
				for _, ip := range toDelete {
					if c, ok := clients[ip]; ok {
						if now-c.lastSeen.Load() > limit {
							delete(clients, ip)
						}
					}
				}
				mu.Unlock()
			}
		}
	}()

	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			ip := cfg.key(c)

			mu.RLock()
			cli, exists := clients[ip]
			mu.RUnlock()

			if !exists {
				mu.Lock()
				cli, exists = clients[ip]
				if !exists {
					cli = &client{
						limiter: &rateLimiter{
							rate:      requestsPerSecond,
							burst:     burst,
							tokens:    float64(burst),
							lastCheck: time.Now(),
						},
					}
					cli.lastSeen.Store(time.Now().UnixNano())
					clients[ip] = cli
				}
				mu.Unlock()
			}

			cli.lastSeen.Store(time.Now().UnixNano())

			if !cli.limiter.Allow() {
				// A fresh error each time: callers may SetInternal on it.
				return amaro.NewHTTPError(http.StatusTooManyRequests)
			}

			return next(c)
		}
	}
}
