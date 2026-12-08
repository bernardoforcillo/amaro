package middlewares

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/bernardoforcillo/amaro"
)

var bufferPool = sync.Pool{
	New: func() interface{} {
		return new(bytes.Buffer)
	},
}

// timeoutWriter buffers the handler's response so that a timeout can still
// replace it with a 503. When the handler calls Flush or Hijack it takes
// ownership of the connection: the buffered response is sent, later writes go
// straight to the client, and the timeout no longer applies.
//
// Only the handler goroutine calls Header, Write, WriteHeader, Flush and
// Hijack. The middleware reads committed/timedOut under mu, and touches the
// buffer only after the handler goroutine has finished.
type timeoutWriter struct {
	w      http.ResponseWriter
	header http.Header
	code   int
	buf    *bytes.Buffer
	stop   func() bool // stops the deadline timer

	mu        sync.Mutex
	committed bool // handler owns the connection (flushed or hijacked)
	timedOut  bool // the middleware already answered with a 503
}

func (tw *timeoutWriter) Header() http.Header {
	if tw.committed {
		return tw.w.Header()
	}
	return tw.header
}

func (tw *timeoutWriter) WriteHeader(statusCode int) {
	if tw.committed {
		tw.w.WriteHeader(statusCode)
		return
	}
	if tw.code == 0 {
		tw.code = statusCode
	}
}

func (tw *timeoutWriter) Write(b []byte) (int, error) {
	if tw.committed {
		return tw.w.Write(b)
	}
	if tw.code == 0 {
		tw.code = http.StatusOK
	}
	return tw.buf.Write(b)
}

// commit hands the connection to the handler unless the middleware has
// already timed out. It reports whether the handler now owns the connection.
func (tw *timeoutWriter) commit(sendBuffered bool) bool {
	tw.mu.Lock()
	defer tw.mu.Unlock()
	if tw.timedOut {
		return false
	}
	if tw.committed {
		return true
	}
	tw.committed = true
	tw.stop()
	if sendBuffered {
		copyHeader(tw.w.Header(), tw.header)
		if tw.code != 0 {
			tw.w.WriteHeader(tw.code)
		}
		if tw.buf.Len() > 0 {
			tw.w.Write(tw.buf.Bytes())
		}
	}
	return true
}

// Flush implements http.Flusher so streaming handlers (SSE, chunked
// responses) work behind Timeout.
func (tw *timeoutWriter) Flush() {
	if !tw.commit(true) {
		return // timed out: the client already got a 503
	}
	if f, ok := tw.w.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack implements http.Hijacker so connection upgrades (websockets) work
// behind Timeout.
func (tw *timeoutWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := tw.w.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("timeout: underlying ResponseWriter does not implement http.Hijacker")
	}
	if !tw.commit(false) {
		return nil, nil, http.ErrHandlerTimeout
	}
	return hj.Hijack()
}

func copyHeader(dst, src http.Header) {
	for k, vv := range src {
		dst[k] = append(dst[k][:0:0], vv...)
	}
}

// Timeout bounds how long a handler may take before it starts responding.
//
// The handler runs with a request context that is cancelled when the timeout
// expires; if it has not responded by then, the client receives a 503 and
// whatever the handler writes afterwards is discarded. The 503 is returned
// as an *amaro.HTTPError wrapping context.DeadlineExceeded, so the app's
// error handler renders it. Responses are buffered
// until the handler returns, so a timeout can always replace them cleanly.
//
// A handler that calls Flush (streaming, SSE) or Hijack (websockets) takes
// ownership of the connection: the timeout stops applying from that point
// and the middleware waits for the handler to finish.
func Timeout(timeout time.Duration) amaro.Middleware {
	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			ctx, cancel := context.WithCancelCause(c.Request.Context())
			defer cancel(nil)

			c.Request = c.Request.WithContext(ctx)

			buf := bufferPool.Get().(*bytes.Buffer)
			buf.Reset()

			timer := time.NewTimer(timeout)
			defer timer.Stop()

			tw := &timeoutWriter{
				w:      c.Writer,
				header: make(http.Header),
				buf:    buf,
				stop:   timer.Stop,
			}

			// The handler gets its own copy of the context: if we time out
			// and return, c goes back to the pool while the handler may still
			// be running.
			cClone := c.Clone()
			cClone.Writer = tw

			done := make(chan error, 1)
			go func() {
				defer func() {
					if r := recover(); r != nil {
						done <- fmt.Errorf("panic in timeout handler: %v", r)
					}
				}()
				done <- next(cClone)
			}()

			finish := func(err error) error {
				if tw.committed {
					// Already sent to the client; nothing to copy.
					bufferPool.Put(buf)
					return err
				}
				if err != nil {
					// Discard the partial response so the error handler can
					// write its own.
					bufferPool.Put(buf)
					return err
				}
				copyHeader(c.Writer.Header(), tw.header)
				code := tw.code
				if code == 0 {
					code = http.StatusOK
				}
				c.Writer.WriteHeader(code)
				_, werr := c.Writer.Write(buf.Bytes())
				bufferPool.Put(buf)
				return werr
			}

			select {
			case err := <-done:
				return finish(err)
			case <-timer.C:
				tw.mu.Lock()
				if tw.committed {
					// The handler took over the connection just as the timer
					// fired; it owns the response now.
					tw.mu.Unlock()
					return finish(<-done)
				}
				tw.timedOut = true
				tw.mu.Unlock()

				cancel(context.DeadlineExceeded)
				// The handler may still be writing into buf, so it is not
				// returned to the pool. The app's error handler writes the
				// 503; errors.Is(err, context.DeadlineExceeded) holds.
				return amaro.NewHTTPError(http.StatusServiceUnavailable).
					SetInternal(context.DeadlineExceeded)
			}
		}
	}
}
