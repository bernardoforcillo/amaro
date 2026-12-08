package websocket_test

import (
	"fmt"
	"net/http/httptest"
	"strings"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/websocket"
	"github.com/bernardoforcillo/amaro/routers"
	xws "golang.org/x/net/websocket"
)

// ExampleNew serves an echo WebSocket and talks to it with the
// golang.org/x/net/websocket client. The upgrade needs a real connection to
// hijack, so the app runs on an httptest.Server.
func ExampleNew() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/ws", websocket.New(func(ws *xws.Conn) {
		var msg string
		for xws.Message.Receive(ws, &msg) == nil {
			if err := xws.Message.Send(ws, "echo: "+msg); err != nil {
				return
			}
		}
	}))

	srv := httptest.NewServer(app)
	defer srv.Close()

	url := strings.Replace(srv.URL, "http", "ws", 1) + "/ws"
	ws, err := xws.Dial(url, "", srv.URL) // the last argument is the Origin: same origin is allowed
	if err != nil {
		fmt.Println(err)
		return
	}
	defer ws.Close()

	for _, msg := range []string{"hello", "amaro"} {
		var reply string
		if err := xws.Message.Send(ws, msg); err != nil {
			fmt.Println(err)
			return
		}
		if err := xws.Message.Receive(ws, &reply); err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(reply)
	}
	// Output:
	// echo: hello
	// echo: amaro
}
