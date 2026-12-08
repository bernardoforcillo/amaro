// Command react serves a React + TanStack Router + TanStack Query frontend
// and a ConnectRPC API from one amaro app and one binary.
//
// Production: build the frontend, then build Go; the frontend is embedded.
//
//	(cd frontend && npm ci && npm run build) && go build .
//
// Development: run Vite, and point the Go server at it. Open
// http://localhost:8080; edits hot-reload through the Go server.
//
//	(cd frontend && npm run dev) &
//	VITE_DEV_SERVER=http://localhost:5173 go run .
package main

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"log"
	"os"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/vite"
	"github.com/bernardoforcillo/amaro/middlewares"
	"github.com/bernardoforcillo/amaro/routers"
)

//go:embed all:frontend/dist
var dist embed.FS

const greetProcedure = "/greet.v1.GreetService/Greet"

// contentSecurityPolicy allows only the app's own scripts, styles and API.
// Vite's production build needs nothing more. The dev server injects inline
// scripts for hot reload, so the policy is applied in production only.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; " +
	"img-src 'self' data:; connect-src 'self'; object-src 'none'; " +
	"base-uri 'self'; form-action 'self'; frame-ancestors 'self'"

func greet(_ context.Context, req *connect.Request[wrapperspb.StringValue]) (*connect.Response[wrapperspb.StringValue], error) {
	name := req.Msg.GetValue()
	if name == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("name is required"))
	}
	return connect.NewResponse(wrapperspb.String("Hello, " + name + "!")), nil
}

func newApp(devServer string) (*amaro.App, error) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))

	secure := middlewares.DefaultSecureConfig()
	if devServer == "" {
		secure.ContentSecurityPolicy = contentSecurityPolicy
	}
	app.Use(middlewares.Secure(secure))
	app.Use(middlewares.CSRF())
	app.Use(middlewares.Compress())
	app.Use(middlewares.Timeout(10 * time.Second))

	// The API: with generated code, app.Mount(greetv1connect.NewGreetServiceHandler(svc)).
	if err := app.Mount(greetProcedure, connect.NewUnaryHandler(greetProcedure, greet)); err != nil {
		return nil, err
	}

	// The frontend: every other GET path.
	sub, err := fs.Sub(dist, "frontend/dist")
	if err != nil {
		return nil, err
	}
	if err := vite.Register(app, vite.Config{Dist: sub, DevServer: devServer}); err != nil {
		return nil, err
	}
	return app, nil
}

func main() {
	devServer := os.Getenv("VITE_DEV_SERVER")
	app, err := newApp(devServer)
	if err != nil {
		log.Fatal(err)
	}
	addr := ":8080"
	if devServer != "" {
		// The dev server exposes your source code: keep it off the network.
		addr = "127.0.0.1:8080"
	}
	log.Fatal(app.Run(addr))
}
