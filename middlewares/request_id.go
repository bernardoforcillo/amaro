package middlewares

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/bernardoforcillo/amaro"
)

const RequestIDKey = "request_id"

// maxRequestIDLen bounds client-supplied request IDs.
const maxRequestIDLen = 128

// RequestID adds an X-Request-ID header to the response and context.
//
// A client-supplied X-Request-ID (from a proxy or the caller) is kept only
// if it is at most 128 characters of letters, digits and -_.:/ so that it
// cannot inject arbitrary text into logs; otherwise a new ID is generated.
func RequestID() amaro.Middleware {
	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			rid := c.Request.Header.Get("X-Request-ID")
			if !validRequestID(rid) {
				id := make([]byte, 16)
				rand.Read(id)
				rid = hex.EncodeToString(id)
			}
			c.Writer.Header().Set("X-Request-ID", rid)
			c.Set(RequestIDKey, rid)
			return next(c)
		}
	}
}

func validRequestID(s string) bool {
	if s == "" || len(s) > maxRequestIDLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch b := s[i]; {
		case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
		case b == '-' || b == '_' || b == '.' || b == ':' || b == '/':
		default:
			return false
		}
	}
	return true
}
