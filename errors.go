package amaro

import (
	"errors"
	"fmt"
	"log"
	"net/http"
)

// HTTPError is an error that carries the HTTP status and the message to send
// to the client. Return one from a handler (see NewHTTPError) to control
// the response; the default error handler recognises it even when wrapped
// with fmt.Errorf and %w.
type HTTPError struct {
	// Code is the HTTP status code, such as http.StatusBadRequest.
	Code int
	// Message is shown to the client by the default error handler when it
	// is a string; for any other type the client gets the status text. It
	// must not contain secrets or internal details.
	Message interface{}
	// Internal is the underlying cause, for logs only. It is never sent to
	// the client; the default error handler logs it for 5xx codes. It is
	// returned by Unwrap, so errors.Is and errors.As see it.
	Internal error
}

// Error returns a description of e with its code and message, such as
// "code=404, message=Not Found". It does not include Internal.
func (e *HTTPError) Error() string {
	return fmt.Sprintf("code=%d, message=%v", e.Code, e.Message)
}

// ErrNotFound is returned by routers when no route matches the request.
// It is shared: compare with errors.Is and never modify it.
var ErrNotFound = NewHTTPError(http.StatusNotFound)

// ErrRequestTooLarge is returned when a request body exceeds the App's
// limit (see WithMaxBodyBytes). It is shared: never modify it.
var ErrRequestTooLarge = NewHTTPError(http.StatusRequestEntityTooLarge)

// NewHTTPError returns an *HTTPError with the status code. The optional
// message becomes Message (only the first one is used); without it, Message
// is the standard status text, such as "Not Found". The message is shown to
// clients, so keep internal details in SetInternal.
func NewHTTPError(code int, message ...interface{}) *HTTPError {
	he := &HTTPError{Code: code, Message: http.StatusText(code)}
	if len(message) > 0 {
		he.Message = message[0]
	}
	return he
}

// SetInternal records err as the internal cause of e and returns e, so it
// can be chained: NewHTTPError(500).SetInternal(err). It modifies e in
// place; never call it on the shared ErrNotFound or ErrRequestTooLarge.
func (e *HTTPError) SetInternal(err error) *HTTPError {
	e.Internal = err
	return e
}

// Unwrap returns the internal cause, so errors.Is and errors.As look
// through an HTTPError.
func (e *HTTPError) Unwrap() error {
	return e.Internal
}

// defaultErrorHandler writes errors as plain text.
//
// An *HTTPError's Message is shown to the client: the application chose it.
// Any other error is internal (a database error, a file path, a decoder
// message quoting request data), so the client gets only the status text
// and the error is logged. 5xx HTTPErrors log their Internal error too.
func defaultErrorHandler(c *Context, err error, code int) {
	he, ok := err.(*HTTPError) // fast path: no allocation
	if !ok {
		// Wrapped, e.g. fmt.Errorf("...: %w", httpErr). A separate variable
		// keeps errors.As's heap allocation off the fast path.
		var wrapped *HTTPError
		if errors.As(err, &wrapped) {
			he, ok = wrapped, true
		}
	}
	if ok {
		code = he.Code
		if code >= http.StatusInternalServerError && he.Internal != nil {
			logRequestError(c, he.Internal)
		}
		if msg, ok := he.Message.(string); ok {
			writePlainError(c.Writer, msg, code)
		} else {
			writePlainError(c.Writer, http.StatusText(code), code)
		}
		return
	}
	logRequestError(c, err)
	writePlainError(c.Writer, http.StatusText(code), code)
}

func logRequestError(c *Context, err error) {
	if c.Request != nil {
		// %q keeps attacker-influenced text on one log line.
		log.Printf("amaro: %s %q: %q", c.Request.Method, c.Request.URL.Path, err.Error())
		return
	}
	log.Printf("amaro: %q", err.Error())
}
