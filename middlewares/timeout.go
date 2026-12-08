package middlewares

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bernardoforcillo/amaro"
)

// DefaultTimeoutMaxBuffer is how much of a response Timeout holds in memory
// before it starts streaming the response to the client instead.
const DefaultTimeoutMaxBuffer = 64 << 10 // 64 KiB

// maxPooledBuffer keeps unusually large buffers out of the pool.
const maxPooledBuffer = 256 << 10

var bufferPool = sync.Pool{
	New: func() any {
		return new(bytes.Buffer)
	},
}

func putBuffer(b *bytes.Buffer) {
	if b.Cap() <= maxPooledBuffer {
		bufferPool.Put(b)
	}
}

// TimeoutOption configures the Timeout middleware; see WithTimeoutMaxBuffer.
type TimeoutOption func(*timeoutConfig)

type timeoutConfig struct {
	maxBuffer int
}

// WithTimeoutMaxBuffer sets how many bytes of a response Timeout buffers
// before streaming it straight to the client. Once a response streams, the
// timeout stops applying to it. The default is DefaultTimeoutMaxBuffer;
// values of zero or less keep it. A larger buffer lets the timeout cover
// larger responses at the cost of memory per in-flight request.
func WithTimeoutMaxBuffer(n int) TimeoutOption {
	return func(c *timeoutConfig) {
		if n > 0 {
			c.maxBuffer = n
		}
	}
}

// timeoutPanic carries a handler panic, with the stack of the goroutine it
// happened on, back to the request goroutine.
type timeoutPanic struct {
	value any
	stack []byte
}

func (p timeoutPanic) String() string {
	return fmt.Sprintf("%v\n\nhandler goroutine stack:\n%s", p.value, p.stack)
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
	max    int         // buffer limit before the response streams
	stop   func() bool // stops the deadline timer

	mu        sync.Mutex
	committed bool        // handler owns the connection (flushed, hijacked or over max)
	timedOut  atomic.Bool // the middleware already answered with a 503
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
	if tw.timedOut.Load() {
		// The client already got a 503; tell the handler to stop.
		return 0, http.ErrHandlerTimeout
	}
	if tw.code == 0 {
		tw.code = http.StatusOK
	}
	if tw.buf.Len()+len(b) > tw.max {
		// Too large to hold in memory: stream it instead.
		if !tw.commit(true) {
			return 0, http.ErrHandlerTimeout
		}
		return tw.w.Write(b)
	}
	return tw.buf.Write(b)
}

// commit hands the connection to the handler unless the middleware has
// already timed out. It reports whether the handler now owns the connection.
func (tw *timeoutWriter) commit(sendBuffered bool) bool {
	tw.mu.Lock()
	defer tw.mu.Unlock()
	if tw.timedOut.Load() {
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
// A handler that calls Flush (streaming, SSE) or Hijack (websockets), or
// whose response outgrows the buffer limit (see WithTimeoutMaxBuffer), takes
// ownership of the connection: the timeout stops applying from that point
// and the middleware waits for the handler to finish.
//
// A panic in the handler is re-raised on the request goroutine, with the
// handler's stack attached, so the app's Recovery middleware handles it.
//
// The rest of the chain runs on a separate goroutine with a copy of the
// amaro.Context, so values it stores with c.Set are not visible to
// middlewares outside Timeout. After a timeout that goroutine keeps running
// until the handler returns: handlers should watch c.Request.Context(),
// whose cancellation cause is context.DeadlineExceeded, and stop work. If
// the handler returns an error before it has streamed anything, its
// buffered output is discarded and the error is returned for the app's
// error handler to render.
//
// Place Timeout as close to the handler as possible, usually on the route
// itself, after logging, security and authentication middlewares. It does
// not bound reading the request body or the time to send the response; use
// the server's ReadTimeout and WriteTimeout for that.
func Timeout(timeout time.Duration, opts ...TimeoutOption) amaro.Middleware {
	cfg := timeoutConfig{maxBuffer: DefaultTimeoutMaxBuffer}
	for _, opt := range opts {
		opt(&cfg)
	}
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
				max:    cfg.maxBuffer,
				stop:   timer.Stop,
			}

			// The handler gets its own copy of the context: if we time out
			// and return, c goes back to the pool while the handler may still
			// be running.
			cClone := c.Clone()
			cClone.Writer = tw

			done := make(chan error, 1)
			panicked := make(chan timeoutPanic, 1)
			go func() {
				defer func() {
					if r := recover(); r != nil {
						panicked <- timeoutPanic{value: r, stack: debug.Stack()}
					}
				}()
				done <- next(cClone)
			}()

			finish := func(err error) error {
				if tw.committed {
					// Already sent to the client; nothing to copy.
					putBuffer(buf)
					return err
				}
				if err != nil {
					// Discard the partial response so the error handler can
					// write its own.
					putBuffer(buf)
					return err
				}
				copyHeader(c.Writer.Header(), tw.header)
				code := tw.code
				if code == 0 {
					code = http.StatusOK
				}
				c.Writer.WriteHeader(code)
				_, werr := c.Writer.Write(buf.Bytes())
				putBuffer(buf)
				return werr
			}

			// wait blocks until the handler finishes, re-raising its panic.
			wait := func() error {
				select {
				case err := <-done:
					return err
				case p := <-panicked:
					panic(p)
				}
			}

			select {
			case err := <-done:
				return finish(err)
			case p := <-panicked:
				panic(p)
			case <-timer.C:
				tw.mu.Lock()
				if tw.committed {
					// The handler took over the connection just as the timer
					// fired; it owns the response now.
					tw.mu.Unlock()
					return finish(wait())
				}
				tw.timedOut.Store(true)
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
