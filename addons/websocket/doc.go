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
// must support hijacking. The net/http server's writer does, and amaro's
// Logger, Compress and Timeout middleware pass Hijack through, so those may
// wrap websocket routes; when the writer does not support it, the handler
// returns a 501 *amaro.HTTPError instead of upgrading.
//
// Security: to prevent cross-site WebSocket hijacking (another site's page
// opening a connection with the user's cookies), the handshake requires an
// Origin header whose host matches the request's Host and rejects other
// origins with 403 Forbidden. Allow further origins, such as a front end
// served from another host, with [WithAllowedOrigins]:
//
//	app.GET("/ws", websocket.New(handle, websocket.WithAllowedOrigins("https://app.example")))
//
// The Origin check only stops browsers acting for other sites; still
// authenticate the connection when it carries private data.
package websocket
