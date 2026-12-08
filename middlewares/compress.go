package middlewares

import (
	"bufio"
	"compress/gzip"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"

	"github.com/bernardoforcillo/amaro"
)

var gzipPool = sync.Pool{
	New: func() any { return gzip.NewWriter(nil) },
}

// gzipResponseWriter decides whether to compress when the response starts
// (first WriteHeader or Write), once the handler has set its headers.
type gzipResponseWriter struct {
	http.ResponseWriter
	head    bool
	gz      *gzip.Writer
	decided bool
}

func (w *gzipResponseWriter) decide(code int) {
	if w.decided {
		return
	}
	w.decided = true
	h := w.ResponseWriter.Header()
	if w.head ||
		code < http.StatusOK || code == http.StatusNoContent || code == http.StatusNotModified ||
		h.Get("Content-Encoding") != "" || // already encoded, e.g. by ConnectRPC
		hasOwnCompression(h.Get("Content-Type")) {
		return
	}
	h.Set("Content-Encoding", "gzip")
	h.Add("Vary", "Accept-Encoding")
	h.Del("Content-Length") // no longer valid after compression
	w.gz = gzipPool.Get().(*gzip.Writer)
	w.gz.Reset(w.ResponseWriter)
}

// hasOwnCompression reports content types whose protocols compress
// messages themselves and must not be gzipped again at the HTTP layer:
// gRPC, gRPC-Web and ConnectRPC streaming.
func hasOwnCompression(contentType string) bool {
	return strings.HasPrefix(contentType, "application/grpc") ||
		strings.HasPrefix(contentType, "application/connect+")
}

func (w *gzipResponseWriter) WriteHeader(code int) {
	w.decide(code)
	w.ResponseWriter.WriteHeader(code)
}

func (w *gzipResponseWriter) Write(b []byte) (int, error) {
	w.decide(http.StatusOK)
	if w.gz != nil {
		return w.gz.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

// Flush implements http.Flusher so streaming responses work compressed.
func (w *gzipResponseWriter) Flush() {
	if w.gz != nil {
		w.gz.Flush()
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack implements http.Hijacker so connection upgrades (websockets) work.
func (w *gzipResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("compress: underlying ResponseWriter does not implement http.Hijacker")
	}
	if w.gz != nil {
		return nil, nil, errors.New("compress: cannot hijack after the response started")
	}
	w.decided = true
	return hj.Hijack()
}

func (w *gzipResponseWriter) close() {
	if w.gz != nil {
		w.gz.Close()
		w.gz.Reset(nil)
		gzipPool.Put(w.gz)
		w.gz = nil
	}
}

// Compress gzips responses for clients that accept it. It leaves alone
// responses that are already encoded or whose protocol compresses itself
// (gRPC, gRPC-Web, ConnectRPC streams), bodiless responses (HEAD, 1xx, 204,
// 304) and hijacked connections. Streaming (Flush) works compressed.
func Compress() amaro.Middleware {
	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			if !strings.Contains(c.Request.Header.Get("Accept-Encoding"), "gzip") {
				return next(c)
			}

			gzw := &gzipResponseWriter{
				ResponseWriter: c.Writer,
				head:           c.Request.Method == http.MethodHead,
			}
			originalWriter := c.Writer
			c.Writer = gzw

			err := next(c)

			c.Writer = originalWriter
			if err != nil && !gzw.decided {
				// Nothing written yet: let the error handler write a plain
				// response on the original writer.
				return err
			}
			gzw.close()
			return err
		}
	}
}
