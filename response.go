package amaro

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// Shared header values, assigned directly into the header map so that
// setting a content type does not allocate per request. Each slice has
// len == cap, so a later Header().Add on the same key copies into a new
// array instead of writing into these. Never modify their elements.
var (
	headerJSON      = []string{"application/json"}
	headerHTML      = []string{"text/html"}
	headerPlainText = []string{"text/plain; charset=utf-8"}
	headerNoSniff   = []string{"nosniff"}
)

// maxPooledJSONBuffer keeps unusually large encode buffers out of the pool.
const maxPooledJSONBuffer = 64 << 10

type jsonBuffer struct {
	buf bytes.Buffer
	enc *json.Encoder
}

var jsonPool = sync.Pool{
	New: func() any {
		jb := &jsonBuffer{}
		jb.enc = json.NewEncoder(&jb.buf)
		return jb
	},
}

// writePlainError writes msg as a plain-text error response. It matches
// http.Error's output without its per-call allocations.
func writePlainError(w http.ResponseWriter, msg string, code int) {
	h := w.Header()
	h.Del("Content-Length")
	h["Content-Type"] = headerPlainText
	h["X-Content-Type-Options"] = headerNoSniff
	w.WriteHeader(code)
	io.WriteString(w, msg)
	io.WriteString(w, "\n")
}

// lookupQuery returns the first value for key in a raw (still escaped) URL
// query, with the same semantics as url.ParseQuery(rawQuery).Get(key):
// pairs containing ';' or invalid escapes are skipped, and keys and values
// are unescaped. It allocates only when a matching value needs unescaping.
func lookupQuery(rawQuery, key string) string {
	for rawQuery != "" {
		var pair string
		pair, rawQuery, _ = strings.Cut(rawQuery, "&")
		if pair == "" || strings.IndexByte(pair, ';') >= 0 {
			continue
		}
		k, v, _ := strings.Cut(pair, "=")
		if !queryComponentEquals(k, key) {
			continue
		}
		if !needsUnescape(v) {
			return v
		}
		if uv, err := url.QueryUnescape(v); err == nil {
			return uv
		}
		// Invalid escape: url.ParseQuery drops the pair; keep looking.
	}
	return ""
}

func needsUnescape(s string) bool {
	return strings.IndexByte(s, '%') >= 0 || strings.IndexByte(s, '+') >= 0
}

// queryComponentEquals reports whether the escaped query component raw
// unescapes to want, without allocating in the common unescaped case.
func queryComponentEquals(raw, want string) bool {
	if !needsUnescape(raw) {
		return raw == want
	}
	u, err := url.QueryUnescape(raw)
	return err == nil && u == want
}
