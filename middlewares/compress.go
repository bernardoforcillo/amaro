package middlewares

import (
	"bufio"
	"compress/gzip"
	"errors"
	"net"
	"net/http"
	"strconv"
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

// acceptsGzip reports whether an Accept-Encoding header value accepts gzip
// (RFC 9110, section 12.5.3). It does not allocate.
func acceptsGzip(header string) bool {
	gzipQ, starQ := -1, -1 // -1: not listed; 0: refused; 1: accepted
	for header != "" {
		var item string
		item, header, _ = strings.Cut(header, ",")
		coding, params, _ := strings.Cut(item, ";")
		coding = strings.TrimSpace(coding)
		var q int
		switch {
		case strings.EqualFold(coding, "gzip"), strings.EqualFold(coding, "x-gzip"):
			q = qAccepts(params)
			if gzipQ < q {
				gzipQ = q
			}
		case coding == "*":
			q = qAccepts(params)
			if starQ < q {
				starQ = q
			}
		}
	}
	if gzipQ >= 0 {
		return gzipQ > 0
	}
	return starQ > 0
}

// qAccepts returns 1 if the parameters of an Accept-Encoding item give a
// quality above zero (or none, which means 1), and 0 if q is zero or
// malformed.
func qAccepts(params string) int {
	for params != "" {
		var p string
		p, params, _ = strings.Cut(params, ";")
		name, value, ok := strings.Cut(p, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(name), "q") {
			continue
		}
		q, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil || q <= 0 || q > 1 {
			return 0
		}
		return 1
	}
	return 1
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
//
// A response is compressed when the request's Accept-Encoding header
// accepts gzip: it lists "gzip" (or "x-gzip") with a quality value above
// zero, or does not list gzip but lists "*" with a quality above zero. An
// explicit "gzip;q=0" refuses gzip even if "*" is accepted, and a malformed
// quality value counts as zero. The decision is made when the handler first
// calls WriteHeader or Write, so it sees the headers the handler set: a
// response with a Content-Encoding header, or with a
// Content-Type starting with "application/grpc" or "application/connect+",
// is sent unchanged. A compressed response gets Content-Encoding: gzip and
// Vary: Accept-Encoding, and loses its Content-Length.
//
// The response writer it installs implements http.Flusher (flushing the
// gzip stream) and http.Hijacker, so server-sent events and websocket
// upgrades work behind it; a hijack after compressed output has started
// fails. If the handler returns an error before writing anything, the app's
// error handler writes an uncompressed response.
//
// Place it after Logger and the security middlewares. Compressing responses
// that mix secrets (such as CSRF tokens) with attacker-controlled input can
// expose them to BREACH-style attacks.
func Compress() amaro.Middleware {
	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			if !acceptsGzip(c.Request.Header.Get("Accept-Encoding")) {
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
