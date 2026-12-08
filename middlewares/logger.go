package middlewares

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/bernardoforcillo/amaro"
)

// ANSI color codes
const (
	green   = "\033[97;42m"
	white   = "\033[90;47m"
	yellow  = "\033[90;43m"
	red     = "\033[97;41m"
	blue    = "\033[97;44m"
	magenta = "\033[97;45m"
	cyan    = "\033[97;46m"
	reset   = "\033[0m"
)

// LoggerOption configures the Logger middleware.
type LoggerOption func(*loggerConfig)

// LoggerPrintFunc writes the log line for one finished request. It receives
// the *log.Logger configured with WithLogger, the time the rest of the chain
// took, the request's context, and the response status code (see Logger for
// how it is determined).
// It runs on the request goroutine after the handler returns, so it should
// be fast; values stored with c.Set (such as RequestIDKey) are available.
type LoggerPrintFunc func(logger *log.Logger, duration time.Duration, c *amaro.Context, statusCode int)

type loggerConfig struct {
	logger    *log.Logger
	printFunc LoggerPrintFunc
}

// WithLogger makes Logger write to logger instead of log.Default().
func WithLogger(logger *log.Logger) LoggerOption {
	return func(cfg *loggerConfig) {
		cfg.logger = logger
	}
}

// WithLoggerLogFunc replaces the default log line with logFunc, for example
// to drop the ANSI colours, add the request ID, or emit structured logs.
func WithLoggerLogFunc(logFunc LoggerPrintFunc) LoggerOption {
	return func(cfg *loggerConfig) {
		cfg.printFunc = logFunc
	}
}

// statusColor returns the ANSI color code for a given HTTP status code.
func statusColor(code int) string {
	switch {
	case code >= http.StatusOK && code < http.StatusMultipleChoices:
		return green
	case code >= http.StatusMultipleChoices && code < http.StatusBadRequest:
		return white
	case code >= http.StatusBadRequest && code < http.StatusInternalServerError:
		return yellow
	default:
		return red
	}
}

// methodColor returns the ANSI color code for a given HTTP method.
func methodColor(method string) string {
	switch method {
	case http.MethodGet:
		return blue
	case http.MethodPost:
		return cyan
	case http.MethodPut:
		return yellow
	case http.MethodDelete:
		return red
	case http.MethodPatch:
		return green
	case http.MethodHead:
		return magenta
	case http.MethodOptions:
		return white
	default:
		return reset
	}
}

// Logger returns a middleware that logs one line per request after the rest
// of the chain returns. By default it writes to log.Default() a line with
// the status code and method highlighted with ANSI colour codes, followed by
// the URL path (without the query string) and the duration. Options replace
// the destination (WithLogger) or the whole line (WithLoggerLogFunc).
//
// The status code is the first final one passed to WriteHeader before the
// chain returns, or 200 if the body was written without one; a hijacked
// connection (websocket upgrade) is logged as 101. When the chain returns an
// error without having written a response, the app's error handler writes
// the response only after Logger returns, so Logger logs the status the
// default error handler will send: the Code of an *amaro.HTTPError (also
// when wrapped), or 500 for any other error. A custom app error handler that
// picks other codes is not consulted. Logger returns the chain's error
// unchanged.
//
// The response writer it installs passes Flush and Hijack through, so
// streaming responses and websockets work behind it.
//
// Register it with App.Use, right after RequestID, so that every request,
// including those rejected by later middlewares, is logged.
func Logger(opts ...LoggerOption) amaro.Middleware {
	cfg := &loggerConfig{
		logger: log.Default(),
		printFunc: func(logger *log.Logger, duration time.Duration, c *amaro.Context, statusCode int) {
			statusColor := statusColor(statusCode)
			methodColor := methodColor(c.Request.Method)
			resetColor := reset

			// Format: [STATUS] METHOD PATH - LATENCY
			// Example: [200] GET /users - 12ms
			logMsg := fmt.Sprintf("%s %3d %s %s %s %s %s %s",
				statusColor, statusCode, resetColor,
				methodColor, c.Request.Method, resetColor,
				c.Request.URL.Path,
				duration,
			)
			logger.Println(logMsg)
		},
	}
	for _, opt := range opts {
		opt(cfg)
	}
	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			start := time.Now()
			// Default status code to 200.
			lrw := &loggingResponseWriter{ResponseWriter: c.Writer, statusCode: http.StatusOK}
			c.Writer = lrw

			err := next(c)
			duration := time.Since(start)

			status := lrw.statusCode
			if err != nil && !lrw.wroteHeader {
				// The app's error handler writes the response after we
				// return: log the status it will send.
				status = errorStatus(err)
			}
			cfg.printFunc(cfg.logger, duration, c, status)
			return err
		}
	}
}

// errorStatus returns the status the default error handler sends for err:
// the code of an *amaro.HTTPError (also when wrapped), else 500.
func errorStatus(err error) int {
	if he, ok := err.(*amaro.HTTPError); ok {
		return he.Code
	}
	var he *amaro.HTTPError
	if errors.As(err, &he) {
		return he.Code
	}
	return http.StatusInternalServerError
}

type loggingResponseWriter struct {
	http.ResponseWriter
	statusCode  int
	wroteHeader bool
}

func (lrw *loggingResponseWriter) WriteHeader(code int) {
	if !lrw.wroteHeader {
		lrw.statusCode = code
		// 1xx informational responses (other than 101) precede the real one.
		lrw.wroteHeader = code >= http.StatusOK || code == http.StatusSwitchingProtocols
	}
	lrw.ResponseWriter.WriteHeader(code)
}

func (lrw *loggingResponseWriter) Write(b []byte) (int, error) {
	lrw.wroteHeader = true
	return lrw.ResponseWriter.Write(b)
}

// Flush implements the http.Flusher interface to allow streaming.
func (lrw *loggingResponseWriter) Flush() {
	if flusher, ok := lrw.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Hijack implements http.Hijacker so connection upgrades (websockets, the
// Vite dev server's hot reload) work behind Logger.
func (lrw *loggingResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := lrw.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("logger: underlying ResponseWriter does not implement http.Hijacker")
	}
	lrw.statusCode = http.StatusSwitchingProtocols
	lrw.wroteHeader = true
	return hj.Hijack()
}
