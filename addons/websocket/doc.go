// Package websocket serves WebSocket connections from amaro routes, using
// golang.org/x/net/websocket for the handshake and framing.
//
// [New] turns a function that receives a *websocket.Conn (from
// golang.org/x/net/websocket) into an amaro handler for a GET route:
//
//	app.GET("/ws", websocket.New(func(ws *xws.Conn) {
//		defer ws.Close()
//		var msg string
//		for xws.Message.Receive(ws, &msg) == nil {
//			xws.Message.Send(ws, "echo: "+msg)
//		}
//	}))
//
// Here xws is golang.org/x/net/websocket; use its Message and JSON codecs, or
// the Conn's Read and Write methods, to exchange messages.
//
// The upgrade takes over the underlying connection, so the response writer
// must implement http.Hijacker. The net/http server's writer does, and
// amaro's Logger, Compress and Timeout middleware pass Hijack through, so
// those may wrap websocket routes; a middleware whose writer does not
// support Hijack breaks the upgrade.
//
// Security: the handshake requires an Origin header but accepts any origin,
// so any web page can open a connection to the route with the user's
// cookies (cross-site WebSocket hijacking). Authenticate the connection, for
// example with a token sent in the first message, or check
// ws.Request().Header.Get("Origin") at the start of the handler and close
// the connection if it is not one of your sites.
package websocket
