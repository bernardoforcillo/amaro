// Command connect serves a ConnectRPC service with amaro. The same handler
// answers Connect, gRPC and gRPC-Web clients.
//
// With generated code (buf generate) you would mount the service with
//
//	app.Mount(greetv1connect.NewGreetServiceHandler(&greeter{}), requireToken)
//
// This example builds the handlers by hand, using protobuf's well-known
// wrapper types as messages, so it needs no code generation.
package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/middlewares"
	"github.com/bernardoforcillo/amaro/routers"
)

const (
	servicePath    = "/greet.v1.GreetService/"
	greetProcedure = servicePath + "Greet"
	countProcedure = servicePath + "Count"
)

func greet(_ context.Context, req *connect.Request[wrapperspb.StringValue]) (*connect.Response[wrapperspb.StringValue], error) {
	name := req.Msg.GetValue()
	if name == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("name is required"))
	}
	return connect.NewResponse(wrapperspb.String("Hello, " + name + "!")), nil
}

// count streams n numbers, one per message.
func count(ctx context.Context, req *connect.Request[wrapperspb.Int32Value], stream *connect.ServerStream[wrapperspb.Int32Value]) error {
	for i := int32(1); i <= req.Msg.GetValue(); i++ {
		if err := stream.Send(wrapperspb.Int32(i)); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	return nil
}

// requireToken guards the service. A 401 reaches Connect and gRPC clients
// as the Unauthenticated code. The comparison is constant-time so response
// timing does not reveal how much of a guess was right.
func requireToken(token string) amaro.Middleware {
	want := []byte("Bearer " + token)
	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			if subtle.ConstantTimeCompare([]byte(c.GetHeader("Authorization")), want) != 1 {
				return amaro.NewHTTPError(http.StatusUnauthorized)
			}
			return next(c)
		}
	}
}

func newApp(token string) *amaro.App {
	// WithH2C lets gRPC clients use HTTP/2 without TLS (behind a proxy that
	// terminates TLS). With RunTLS, HTTP/2 is on without it.
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()), amaro.WithH2C())
	app.Use(middlewares.Secure())
	app.Use(middlewares.CSRF())
	app.Use(middlewares.Compress())
	app.Use(middlewares.Timeout(5 * time.Second))

	mux := http.NewServeMux()
	// Greet has no side effects, so Connect may serve it over GET (cacheable).
	// GET skips CSRF checks, which is only safe for side-effect-free calls.
	mux.Handle(greetProcedure, connect.NewUnaryHandler(greetProcedure, greet,
		connect.WithIdempotency(connect.IdempotencyNoSideEffects)))
	mux.Handle(countProcedure, connect.NewServerStreamHandler(countProcedure, count))
	if err := app.Mount(servicePath, mux, requireToken(token)); err != nil {
		log.Fatal(err)
	}

	app.GET("/healthz", func(c *amaro.Context) error { return c.String(http.StatusOK, "ok") })
	return app
}

func main() {
	app := newApp("dev-token")
	fmt.Println("serving Connect, gRPC and gRPC-Web on :8080")
	log.Fatal(app.Run(":8080"))
}
