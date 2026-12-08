package streaming

import (
	"errors"
	"fmt"
	"net/http"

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

// Write flushes everything written so far to the client and then writes
// data to the response. Because the flush comes first, data itself is sent
// on the next Write or when the handler returns. It returns the number of
// bytes written and any write error, such as when the client has gone away.
// StreamContext implements io.Writer through this method.
func (c *StreamContext) Write(data []byte) (int, error) {
	if c.flusher != nil {
		c.flusher.Flush()
	}
	return c.Context.Writer.Write(data)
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

// WriteLn formats line with args as fmt.Sprintf does, appends "\n" and
// writes the result, flushing earlier output first (see
// [StreamContext.Write]). line is always treated as a format string, so pass
// untrusted text as an argument: WriteLn("%s", text). It returns the number
// of bytes written and any write error.
func (s *StreamTextContext) WriteLn(line string, args ...any) (int, error) {
	return s.sc.Write([]byte(fmt.Sprintf(line, args...) + "\n"))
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
// Values are written verbatim and must not contain line breaks: a newline
// in any field ends that field early and lets the rest be read as other
// fields or another event. Split multi-line data into separate messages or
// encode it, for example as JSON, especially when it includes user input.
type SSEMessage struct {
	// Data is the event payload, sent as the "data:" line. It is required.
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
// lines for the fields that are set, in that order, then "data: <Data>" and
// a blank line, for example
//
//	event: update
//	id: 7
//	data: {"n":7}
//
// Each line is a separate flushing write (see [StreamContext.Write]). Send
// returns an error, writing nothing, when msg.Data is empty, and returns the
// first write error otherwise, which usually means the client disconnected.
func (s *StreamSSEContext) Send(msg SSEMessage) error {
	if msg.Data == "" {
		return errors.New("data field cannot be empty")
	}

	if msg.Event != nil {
		_, err := s.sc.Write([]byte(fmt.Sprintf("event: %s\n", *msg.Event)))
		if err != nil {
			return err
		}
	}

	if msg.ID != nil {
		_, err := s.sc.Write([]byte(fmt.Sprintf("id: %s\n", *msg.ID)))
		if err != nil {
			return err
		}
	}

	if msg.Retry != nil {
		_, err := s.sc.Write([]byte(fmt.Sprintf("retry: %d\n", *msg.Retry)))
		if err != nil {
			return err
		}
	}

	_, err := s.sc.Write([]byte(fmt.Sprintf("data: %s\n\n", msg.Data)))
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
