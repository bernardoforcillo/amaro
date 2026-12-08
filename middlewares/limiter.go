package middlewares

import (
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

// RateLimiter returns a middleware that limits each client to
// requestsPerSecond requests per second on average, with bursts of up to
// burst requests, using an in-memory token bucket per client. A new client
// starts with a full bucket. A request over the limit gets a 429 Too Many
// Requests response with the body "Too Many Requests", written directly
// (not through the app's error handler), and the handler does not run.
//
// Clients are keyed by Request.RemoteAddr exactly as the server reports it,
// which is normally "ip:port", so the limit applies per connection rather
// than per IP address. Behind a reverse proxy or load balancer, RemoteAddr
// is the proxy's address, so clients share the proxy's connections and
// buckets; forwarded headers such as X-Forwarded-For are not consulted.
// Buckets live in the memory of one process, so each replica of a scaled
// service counts separately.
//
// Each call starts a background goroutine that, every minute, forgets
// clients idle for more than three minutes. It runs for the life of the
// process, so create the middleware once at startup rather than per request.
//
// Register it early with App.Use, after RequestID and Logger, so that
// rejected requests are still logged but do no further work.
func RateLimiter(requestsPerSecond float64, burst int) amaro.Middleware {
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
			ip := c.Request.RemoteAddr
			// Simplified IP matching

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
				c.String(http.StatusTooManyRequests, "Too Many Requests")
				return nil
			}

			return next(c)
		}
	}
}
