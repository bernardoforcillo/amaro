package streaming_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/streaming"
	"github.com/bernardoforcillo/amaro/routers"
)

func run(t *testing.T, h amaro.Handler) *httptest.ResponseRecorder {
	t.Helper()
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/", h)
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	return w
}

func TestSSEDataNewlinesBecomeDataLines(t *testing.T) {
	var sendErr error
	w := run(t, func(c *amaro.Context) error {
		return streaming.StreamSSE(c, func(s streaming.StreamSSEContext) {
			sendErr = s.Send(streaming.SSEMessage{Data: "a\nevent: evil\r\ndata: x\rb"})
		})
	})
	if sendErr != nil {
		t.Fatal(sendErr)
	}
	want := "data: a\ndata: event: evil\ndata: data: x\ndata: b\n\n"
	if got := w.Body.String(); got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

func TestSSERejectsLineBreaksInEventAndID(t *testing.T) {
	bad := []string{"x\ny", "x\ry", "x\r\ny"}
	for _, v := range bad {
		v := v
		var evErr, idErr error
		w := run(t, func(c *amaro.Context) error {
			return streaming.StreamSSE(c, func(s streaming.StreamSSEContext) {
				evErr = s.Send(streaming.SSEMessage{Data: "d", Event: &v})
				idErr = s.Send(streaming.SSEMessage{Data: "d", ID: &v})
			})
		})
		if evErr == nil || idErr == nil {
			t.Errorf("%q: event err=%v id err=%v, want both non-nil", v, evErr, idErr)
		}
		if w.Body.Len() != 0 {
			t.Errorf("%q: wrote %q for a rejected message", v, w.Body.String())
		}
	}
	nul := "a\x00b"
	var err error
	run(t, func(c *amaro.Context) error {
		return streaming.StreamSSE(c, func(s streaming.StreamSSEContext) {
			err = s.Send(streaming.SSEMessage{Data: "d", ID: &nul})
		})
	})
	if err == nil {
		t.Error("ID with NUL accepted")
	}
}

func TestWriteLnIsLiteral(t *testing.T) {
	w := run(t, func(c *amaro.Context) error {
		return streaming.StreamText(c, func(s *streaming.StreamTextContext) {
			s.WriteLn("100% done %s")
		})
	})
	if got := w.Body.String(); got != "100% done %s\n" {
		t.Fatalf("body = %q", got)
	}
}

// flushRecorder records the body length at each Flush.
type flushRecorder struct {
	*httptest.ResponseRecorder
	atFlush []int
}

func (f *flushRecorder) Flush() {
	f.atFlush = append(f.atFlush, f.Body.Len())
	f.ResponseRecorder.Flush()
}

func TestStreamWriteFlushesAfterWriting(t *testing.T) {
	fr := &flushRecorder{ResponseRecorder: httptest.NewRecorder()}
	c := amaro.NewContext(fr, httptest.NewRequest(http.MethodGet, "/", nil))
	err := streaming.Stream(c, func(s streaming.StreamContext) {
		s.Write([]byte("one"))
		s.Write([]byte("two"))
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(fr.atFlush) != 2 || fr.atFlush[0] != 3 || fr.atFlush[1] != 6 {
		t.Fatalf("body length at each flush = %v, want [3 6]", fr.atFlush)
	}
	if !strings.HasPrefix(fr.Body.String(), "onetwo") {
		t.Fatalf("body = %q", fr.Body.String())
	}
}
