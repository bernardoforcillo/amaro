package middlewares_test

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/middlewares"
	"github.com/bernardoforcillo/amaro/routers"
)

// RequestID keeps a safe client-supplied X-Request-ID and replaces anything
// else with a random 32-character hex ID. Handlers read it from the context.
func ExampleRequestID() {
	app := newExampleApp(middlewares.RequestID())
	app.GET("/", func(c *amaro.Context) error {
		id, _ := c.Get(middlewares.RequestIDKey)
		return c.String(http.StatusOK, id.(string))
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Request-ID", "lb-7f3a:42")
	w := exampleDo(app, req)
	fmt.Println("kept:", w.Header().Get("X-Request-ID"), w.Body.String())

	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Request-ID", "fake\" injected=1")
	w = exampleDo(app, req)
	fmt.Println("replaced, length:", len(w.Header().Get("X-Request-ID")))

	// Output:
	// kept: lb-7f3a:42 lb-7f3a:42
	// replaced, length: 32
}

// Logger with a custom line format: here without colours or durations, and
// including the request ID set by RequestID.
func ExampleLogger() {
	app := newExampleApp(
		middlewares.RequestID(),
		middlewares.Logger(
			middlewares.WithLogger(log.New(os.Stdout, "", 0)),
			middlewares.WithLoggerLogFunc(func(l *log.Logger, d time.Duration, c *amaro.Context, status int) {
				id, _ := c.Get(middlewares.RequestIDKey)
				l.Printf("%s %s %d id=%v", c.Request.Method, c.Request.URL.Path, status, id)
			}),
		),
	)
	app.GET("/hello", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "hi")
	})

	req := httptest.NewRequest(http.MethodGet, "/hello", nil)
	req.Header.Set("X-Request-ID", "req-1")
	exampleDo(app, req)

	req = httptest.NewRequest(http.MethodGet, "/missing", nil)
	req.Header.Set("X-Request-ID", "req-2")
	exampleDo(app, req)

	// Output:
	// GET /hello 200 id=req-1
	// GET /missing 404 id=req-2
}

// Timeout answers 503 when a handler has not responded in time, and cancels
// the request context so the handler can stop.
func ExampleTimeout() {
	app := newExampleApp()
	app.GET("/fast", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "done")
	}, middlewares.Timeout(time.Second))
	app.GET("/slow", func(c *amaro.Context) error {
		ctx := c.Request.Context()
		<-ctx.Done() // a real handler would be doing work here
		return context.Cause(ctx)
	}, middlewares.Timeout(20*time.Millisecond))

	w := exampleDo(app, httptest.NewRequest(http.MethodGet, "/fast", nil))
	fmt.Println("fast:", w.Code, w.Body.String())

	w = exampleDo(app, httptest.NewRequest(http.MethodGet, "/slow", nil))
	fmt.Println("slow:", w.Code, strings.TrimSpace(w.Body.String()))

	// Output:
	// fast: 200 done
	// slow: 503 Service Unavailable
}

// A custom app error handler can recognise a timeout with errors.Is.
func ExampleTimeout_errorHandler() {
	app := amaro.New(
		amaro.WithRouter(routers.NewTrieRouter()),
		amaro.WithErrorHandler(func(c *amaro.Context, err error, code int) {
			if errors.Is(err, context.DeadlineExceeded) {
				c.String(http.StatusServiceUnavailable, "try again later")
				return
			}
			c.String(code, http.StatusText(code))
		}),
	)
	app.GET("/report", func(c *amaro.Context) error {
		<-c.Request.Context().Done()
		return nil
	}, middlewares.Timeout(20*time.Millisecond))

	w := exampleDo(app, httptest.NewRequest(http.MethodGet, "/report", nil))
	fmt.Println(w.Code, w.Body.String())

	// Output:
	// 503 try again later
}

// Compress gzips responses for clients that send Accept-Encoding: gzip.
func ExampleCompress() {
	app := newExampleApp(middlewares.Compress())
	app.GET("/text", func(c *amaro.Context) error {
		return c.String(http.StatusOK, strings.Repeat("amaro ", 3))
	})

	req := httptest.NewRequest(http.MethodGet, "/text", nil)
	req.Header.Set("Accept-Encoding", "gzip, br")
	w := exampleDo(app, req)
	fmt.Println("Content-Encoding:", w.Header().Get("Content-Encoding"))
	fmt.Println("Vary:", w.Header().Get("Vary"))
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		fmt.Println(err)
		return
	}
	body, _ := io.ReadAll(zr)
	fmt.Printf("body: %q\n", body)

	// Without Accept-Encoding the response is sent as is.
	w = exampleDo(app, httptest.NewRequest(http.MethodGet, "/text", nil))
	fmt.Printf("plain: %q %q\n", w.Header().Get("Content-Encoding"), w.Body.String())

	// Output:
	// Content-Encoding: gzip
	// Vary: Accept-Encoding
	// body: "amaro amaro amaro "
	// plain: "" "amaro amaro amaro "
}
