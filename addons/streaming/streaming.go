package streaming

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/bernardoforcillo/amaro"
)

// StreamContext is the value [Stream] passes to its callback. It embeds a
// copy of the request's amaro.Context, so the request, the writer and the
// context helpers are available, and adds flushing writes. Header changes
// take effect only before the first write. It must not be used after the
// callback returns or from several goroutines at once.
type StreamContext struct {
	amaro.Context
	flusher http.Flusher
}

// Write writes data to the response and then flushes it, so it reaches the
// client immediately. It returns the number of bytes written and any write
// error, such as when the client has gone away; on an error nothing is
// flushed. StreamContext implements io.Writer through this method.
func (c *StreamContext) Write(data []byte) (int, error) {
	n, err := c.Context.Writer.Write(data)
	if err != nil {
		return n, err
	}
	if c.flusher != nil {
		c.flusher.Flush()
	}
	return n, nil
}

// Stream starts a raw streaming response. It sets "Cache-Control: no-cache"
// and "Connection: keep-alive" but no Content-Type, so set one yourself (with
// SetHeader on the StreamContext) before the first write. It then calls call
// with a [StreamContext] whose Write sends data incrementally, and returns
// nil when call returns.
//
// Stream returns an error without calling call when ctx is nil or the
// response writer does not implement http.Flusher; the headers are already
// set in the second case.
func Stream(ctx *amaro.Context, call func(StreamContext)) error {
	if ctx == nil {
		return errors.New("context cannot be nil")
	}

	ctx.Writer.Header().Set("Cache-Control", "no-cache")
	ctx.Writer.Header().Set("Connection", "keep-alive")

	flusher, ok := ctx.Writer.(http.Flusher)
	if !ok {
		return errors.New("streaming not supported by the response writer")
	}

	streamCtx := StreamContext{
		Context: *ctx,
		flusher: flusher,
	}

	call(streamCtx)

	return nil
}

// StreamTextContext is the value [StreamText] passes to its callback for
// writing lines of text. It must not be used after the callback returns or
// from several goroutines at once.
type StreamTextContext struct {
	sc *StreamContext
}

// WriteLn appends "\n" to line and writes it, flushing it to the client
// (see [StreamContext.Write]). Without args, line is written literally, so
// text containing '%' is safe to pass as is. With args, line is a format
// string and the result is fmt.Sprintf(line, args...). It returns the
// number of bytes written and any write error.
func (s *StreamTextContext) WriteLn(line string, args ...any) (int, error) {
	if len(args) > 0 {
		line = fmt.Sprintf(line, args...)
	}
	return s.sc.Write([]byte(line + "\n"))
}

// StreamText starts a plain-text streaming response. It sets
// "Content-Type: text/plain", "Cache-Control: no-cache",
// "Connection: keep-alive", "Transfer-Encoding: chunked" and
// "X-Content-Type-Options: nosniff", then calls call with a
// [StreamTextContext] for writing lines, and returns nil when call returns.
//
// StreamText returns an error without calling call when ctx is nil or the
// response writer does not implement http.Flusher.
func StreamText(ctx *amaro.Context, call func(*StreamTextContext)) error {
	if ctx == nil {
		return errors.New("context cannot be nil")
	}

	ctx.Writer.Header().Set("Content-Type", "text/plain")
	ctx.Writer.Header().Set("Cache-Control", "no-cache")
	ctx.Writer.Header().Set("Connection", "keep-alive")
	ctx.Writer.Header().Set("Transfer-Encoding", "chunked")
	ctx.Writer.Header().Set("X-Content-Type-Options", "nosniff")

	flusher, ok := ctx.Writer.(http.Flusher)
	if !ok {
		return errors.New("streaming not supported by the response writer")
	}

	streamCtx := &StreamContext{
		Context: *ctx,
		flusher: flusher,
	}

	streamText := &StreamTextContext{sc: streamCtx}
	call(streamText)

	return nil
}

// SSEMessage is one Server-Sent Event. Optional fields are pointers; nil
// leaves the corresponding line out.
//
// Line breaks cannot inject fields or events: Data is split on line breaks
// ("\n", "\r\n" or "\r") into one "data:" line per line, which the browser
// joins back with "\n", and [StreamSSEContext.Send] rejects an Event or ID
// containing a line break (or, for ID, a NUL byte).
type SSEMessage struct {
	// Data is the event payload, sent as one "data:" line per line of
	// text. It is required.
	Data string `json:"data"`
	// Event is the event type, sent as the "event:" line; EventSource
	// dispatches it to listeners registered for that name. If nil, the
	// browser fires a "message" event.
	Event *string `json:"event,omitempty"`
	// ID is the event ID, sent as the "id:" line. The browser sends the
	// last ID back in the Last-Event-ID header when it reconnects.
	ID *string `json:"id,omitempty"`
	// Retry is the reconnection delay in milliseconds, sent as the
	// "retry:" line.
	Retry *int `json:"retry,omitempty"`
}

// StreamSSEContext is the value [StreamSSE] passes to its callback for
// sending events. It must not be used after the callback returns or from
// several goroutines at once.
type StreamSSEContext struct {
	sc *StreamContext
}

// Send writes msg as one Server-Sent Event: the "event:", "id:" and "retry:"
// lines for the fields that are set, in that order, then a "data:" line for
// each line of Data and a blank line, for example
//
//	event: update
//	id: 7
//	data: {"n":7}
//
// The event is written and flushed in a single write (see
// [StreamContext.Write]). Send returns an error, writing nothing, when
// msg.Data is empty, when *msg.Event or *msg.ID contains "\r" or "\n", or
// when *msg.ID contains a NUL byte; otherwise it returns the write error,
// which usually means the client disconnected.
func (s *StreamSSEContext) Send(msg SSEMessage) error {
	if msg.Data == "" {
		return errors.New("data field cannot be empty")
	}
	if msg.Event != nil && strings.ContainsAny(*msg.Event, "\r\n") {
		return errors.New("event field cannot contain line breaks")
	}
	if msg.ID != nil && strings.ContainsAny(*msg.ID, "\r\n\x00") {
		return errors.New("id field cannot contain line breaks or NUL")
	}

	var b strings.Builder
	if msg.Event != nil {
		b.WriteString("event: " + *msg.Event + "\n")
	}
	if msg.ID != nil {
		b.WriteString("id: " + *msg.ID + "\n")
	}
	if msg.Retry != nil {
		b.WriteString("retry: " + strconv.Itoa(*msg.Retry) + "\n")
	}
	data := strings.ReplaceAll(msg.Data, "\r\n", "\n")
	data = strings.ReplaceAll(data, "\r", "\n")
	for _, line := range strings.Split(data, "\n") {
		b.WriteString("data: " + line + "\n")
	}
	b.WriteString("\n")

	_, err := s.sc.Write([]byte(b.String()))
	return err
}

// StreamSSE starts a Server-Sent Events response. It sets
// "Content-Type: text/event-stream", "Cache-Control: no-cache",
// "Connection: keep-alive" and "Transfer-Encoding: chunked", then calls call
// with a [StreamSSEContext] for sending events, and returns nil when call
// returns. Return from call to end the stream; the browser's EventSource
// will then reconnect unless the page closes it.
//
// StreamSSE returns an error without calling call when c is nil or the
// response writer does not implement http.Flusher.
func StreamSSE(c *amaro.Context, call func(StreamSSEContext)) error {
	if c == nil {
		return errors.New("context cannot be nil")
	}

	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("Transfer-Encoding", "chunked")

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		return errors.New("streaming not supported by the response writer")
	}

	streamCtx := StreamContext{
		Context: *c,
		flusher: flusher,
	}

	sseCtx := StreamSSEContext{sc: &streamCtx}
	call(sseCtx)

	return nil
}
