package streaming_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/streaming"
	"github.com/bernardoforcillo/amaro/routers"
)

// ExampleStreamSSE sends three Server-Sent Events. A browser would read
// them with new EventSource("/events").
func ExampleStreamSSE() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/events", func(c *amaro.Context) error {
		return streaming.StreamSSE(c, func(s streaming.StreamSSEContext) {
			for i := 1; i <= 3; i++ {
				id := fmt.Sprint(i)
				msg := streaming.SSEMessage{ID: &id, Data: fmt.Sprintf(`{"n":%d}`, i)}
				if i == 3 {
					event := "done"
					msg.Event = &event
				}
				if err := s.Send(msg); err != nil {
					return // the client went away
				}
			}
		})
	})

	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/events", nil))
	fmt.Println(w.Header().Get("Content-Type"))
	fmt.Print(w.Body.String())
	// Output:
	// text/event-stream
	// id: 1
	// data: {"n":1}
	//
	// id: 2
	// data: {"n":2}
	//
	// event: done
	// id: 3
	// data: {"n":3}
}

// ExampleStreamText streams lines of plain text.
func ExampleStreamText() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/progress", func(c *amaro.Context) error {
		return streaming.StreamText(c, func(s *streaming.StreamTextContext) {
			for pct := 0; pct <= 100; pct += 50 {
				if _, err := s.WriteLn("progress: %d%%", pct); err != nil {
					return
				}
			}
		})
	})

	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/progress", nil))
	fmt.Print(w.Body.String())
	// Output:
	// progress: 0%
	// progress: 50%
	// progress: 100%
}
