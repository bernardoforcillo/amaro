// Package streaming sends responses to the client incrementally from an
// amaro handler: raw chunks ([Stream]), lines of plain text ([StreamText])
// and Server-Sent Events ([StreamSSE]).
//
// Each function sets the response headers, then runs a callback that writes
// the stream; when the callback returns, the handler should return too and
// the response ends:
//
//	app.GET("/events", func(c *amaro.Context) error {
//		return streaming.StreamSSE(c, func(s streaming.StreamSSEContext) {
//			for i := 0; i < 3; i++ {
//				if err := s.Send(streaming.SSEMessage{Data: fmt.Sprint(i)}); err != nil {
//					return // client gone
//				}
//				time.Sleep(time.Second)
//			}
//		})
//	})
//
// Streaming needs a response writer that implements http.Flusher. The
// net/http server's writer does, and so do amaro's Logger, Compress and
// Timeout middleware wrappers; a writer that does not makes each function
// return an error before calling the callback. Every write is flushed as
// soon as it is written, so each chunk reaches the client immediately.
//
// SSE messages use the text/event-stream format: optional "event:", "id:"
// and "retry:" lines, then one "data:" line per line of data and a blank
// line. Multi-line data is split safely, and an event name or ID containing
// a line break is rejected, so user input cannot inject extra fields or
// events. Browsers consume the stream with EventSource.
//
// The callback should stop when the client disconnects: watch
// c.Request.Context().Done() or the errors returned by writes. Server write
// timeouts (http.Server.WriteTimeout) apply to the whole stream, so long
// streams need them disabled or raised for these routes.
package streaming
