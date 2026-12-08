package middlewares_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/middlewares"
	"github.com/bernardoforcillo/amaro/routers"
)

func TestTimeoutRace(t *testing.T) {
	// This test attempts to trigger the data race in Timeout middleware.
	// Run with 'go test -race'

	// Create a handler that takes longer than the timeout
	longRunningHandler := func(c *amaro.Context) error {
		time.Sleep(50 * time.Millisecond)
		return c.String(http.StatusOK, "Too late")
	}

	// Apply Timeout middleware
	m := middlewares.Timeout(10 * time.Millisecond)
	h := m(longRunningHandler)

	req := httptest.NewRequest("GET", "/", nil)
	w := httptest.NewRecorder()

	// Create context
	ctx := amaro.NewContext(w, req)

	// Execute handler
	_ = h(ctx)
}

func TestTimeoutPanic(t *testing.T) {
	// A panic in the handler goroutine is re-raised on the request goroutine
	// (where Recovery can catch it) instead of crashing the process.
	m := middlewares.Timeout(100 * time.Millisecond)

	handler := m(func(c *amaro.Context) error {
		panic("oops")
	})

	req := httptest.NewRequest("GET", "/", nil)
	w := httptest.NewRecorder()
	ctx := amaro.NewContext(w, req)

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected the handler panic to be re-raised")
		}
		if s := fmt.Sprint(r); !strings.Contains(s, "oops") || !strings.Contains(s, "handler goroutine stack") {
			t.Fatalf("re-raised panic lost its value or stack: %q", s)
		}
	}()
	_ = handler(ctx)
}

// Through a full app the panic reaches Recovery: the client gets a generic
// 500 and never sees the panic value.
func TestTimeoutPanicDoesNotLeak(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.Use(middlewares.Timeout(100 * time.Millisecond))
	app.GET("/boom", func(c *amaro.Context) error {
		panic("db password is hunter2")
	})
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("GET", "/boom", nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "hunter2") {
		t.Fatalf("panic value leaked to client: %q", w.Body.String())
	}
}

// Responses larger than the buffer limit stream through instead of being
// held in memory, and arrive intact.
func TestTimeoutLargeResponseStreams(t *testing.T) {
	const limit = 1024
	big := strings.Repeat("x", 10*limit)
	var sawBuffered bool
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.Use(middlewares.Timeout(time.Second, middlewares.WithTimeoutMaxBuffer(limit)))
	app.GET("/big", func(c *amaro.Context) error {
		c.SetHeader("X-Big", "1")
		c.Writer.WriteHeader(http.StatusAccepted)
		for i := 0; i < len(big); i += 512 {
			if _, err := io.WriteString(c.Writer, big[i:i+512]); err != nil {
				return err
			}
		}
		// After overflowing, headers live on the real writer.
		sawBuffered = c.Writer.Header().Get("X-Big") == "1"
		return nil
	})
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("GET", "/big", nil))
	if w.Code != http.StatusAccepted || w.Body.String() != big || w.Header().Get("X-Big") != "1" {
		t.Fatalf("got %d, %d bytes, X-Big=%q", w.Code, w.Body.Len(), w.Header().Get("X-Big"))
	}
	if !sawBuffered {
		t.Fatal("headers set before overflow were lost")
	}
}

// Once the 503 has been sent, the handler's writes fail instead of piling up
// in memory.
func TestTimeoutWritesAfterTimeoutFail(t *testing.T) {
	writeErr := make(chan error, 1)
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.Use(middlewares.Timeout(10 * time.Millisecond))
	app.GET("/slow", func(c *amaro.Context) error {
		<-c.Request.Context().Done()
		_, err := c.Writer.Write([]byte("late"))
		writeErr <- err
		return err
	})
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("GET", "/slow", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
	select {
	case err := <-writeErr:
		if !errors.Is(err, http.ErrHandlerTimeout) {
			t.Fatalf("expected http.ErrHandlerTimeout, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("handler never returned")
	}
}

func TestTimeoutErrorDiscard(t *testing.T) {
	// Ensure buffer is discarded on error
	m := middlewares.Timeout(100 * time.Millisecond)

	handler := m(func(c *amaro.Context) error {
		c.String(http.StatusOK, "should be discarded")
		return fmt.Errorf("handler error")
	})

	req := httptest.NewRequest("GET", "/", nil)
	w := httptest.NewRecorder()
	ctx := amaro.NewContext(w, req)

	err := handler(ctx)
	if err == nil {
		t.Fatal("Expected error, got nil")
	}

	// Body should be empty (discarded)
	if w.Body.Len() > 0 {
		t.Errorf("Expected empty body, got '%s'", w.Body.String())
	}
}

// Streaming handlers must still see an http.Flusher through Timeout, and a
// handler that has started streaming is no longer subject to the deadline.
func TestTimeoutStreamingPassesThrough(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.Use(middlewares.Timeout(30 * time.Millisecond))
	app.GET("/sse", func(c *amaro.Context) error {
		f, ok := c.Writer.(http.Flusher)
		if !ok {
			return fmt.Errorf("writer does not implement http.Flusher")
		}
		c.SetHeader("Content-Type", "text/event-stream")
		for i := 0; i < 3; i++ {
			fmt.Fprintf(c.Writer, "data: %d\n\n", i)
			f.Flush()
			time.Sleep(20 * time.Millisecond) // total 60ms > 30ms timeout
		}
		return nil
	})
	srv := httptest.NewServer(app)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/sse")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", resp.StatusCode, body)
	}
	if got, want := string(body), "data: 0\n\ndata: 1\n\ndata: 2\n\n"; got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}
}

// Connection upgrades (websockets) must be able to hijack through Timeout.
func TestTimeoutHijackPassesThrough(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.Use(middlewares.Timeout(30 * time.Millisecond))
	app.GET("/ws", func(c *amaro.Context) error {
		hj, ok := c.Writer.(http.Hijacker)
		if !ok {
			return fmt.Errorf("writer does not implement http.Hijacker")
		}
		conn, rw, err := hj.Hijack()
		if err != nil {
			return err
		}
		defer conn.Close()
		time.Sleep(50 * time.Millisecond) // outlive the timeout
		rw.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 6\r\nConnection: close\r\n\r\nhijack")
		return rw.Flush()
	})
	srv := httptest.NewServer(app)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/ws")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "hijack" {
		t.Fatalf("got %d %q, want 200 \"hijack\"", resp.StatusCode, body)
	}
}

// A slow handler that has not started responding still gets a 503.
func TestTimeoutStillFiresBeforeResponse(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.Use(middlewares.Timeout(20 * time.Millisecond))
	app.GET("/slow", func(c *amaro.Context) error {
		select {
		case <-c.Request.Context().Done():
		case <-time.After(time.Second):
		}
		return c.String(http.StatusOK, "too late")
	})
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("GET", "/slow", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d (%q)", w.Code, w.Body.String())
	}
	if got := w.Body.String(); got != "Service Unavailable\n" {
		t.Fatalf("expected a single 503 body, got %q", got)
	}
}

// A fast handler's buffered response, status and headers arrive intact.
func TestTimeoutFastHandlerBuffered(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.Use(middlewares.Timeout(time.Second))
	app.GET("/ok", func(c *amaro.Context) error {
		c.SetHeader("X-Test", "1")
		return c.String(http.StatusCreated, "made")
	})
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("GET", "/ok", nil))
	if w.Code != http.StatusCreated || w.Body.String() != "made" || w.Header().Get("X-Test") != "1" {
		t.Fatalf("got %d %q X-Test=%q", w.Code, w.Body.String(), w.Header().Get("X-Test"))
	}
}
