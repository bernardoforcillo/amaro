package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const token = "test-token"

func start(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := newApp(token).Server("")
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return l.Addr().String()
}

// h2cClient speaks HTTP/2 over plain TCP, as gRPC needs without TLS.
func h2cClient() *http.Client {
	var p http.Protocols
	p.SetUnencryptedHTTP2(true)
	return &http.Client{Transport: &http.Transport{Protocols: &p}}
}

func withToken[T any](msg *T) *connect.Request[T] {
	req := connect.NewRequest(msg)
	req.Header().Set("Authorization", "Bearer "+token)
	return req
}

// Every protocol a Connect handler speaks, through amaro's middleware.
func TestProtocols(t *testing.T) {
	addr := start(t)
	base := "http://" + addr
	protocols := map[string][]connect.ClientOption{
		"connect":       nil,
		"connect+gzip":  {connect.WithSendGzip()},
		"connect+json":  {connect.WithProtoJSON()},
		"connect GET":   {connect.WithHTTPGet()},
		"grpc":          {connect.WithGRPC()},
		"grpc-web":      {connect.WithGRPCWeb()},
		"grpc-web+gzip": {connect.WithGRPCWeb(), connect.WithSendGzip()},
	}
	for name, opts := range protocols {
		t.Run(name, func(t *testing.T) {
			client := connect.NewClient[wrapperspb.StringValue, wrapperspb.StringValue](
				h2cClient(), base+greetProcedure, append(opts, connect.WithIdempotency(connect.IdempotencyNoSideEffects))...)
			res, err := client.CallUnary(context.Background(), withToken(wrapperspb.String("amaro")))
			if err != nil {
				t.Fatal(err)
			}
			if got := res.Msg.GetValue(); got != "Hello, amaro!" {
				t.Fatalf("got %q", got)
			}

			_, err = client.CallUnary(context.Background(), withToken(wrapperspb.String("")))
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("handler error: got %v, want InvalidArgument", err)
			}

			_, err = client.CallUnary(context.Background(), connect.NewRequest(wrapperspb.String("amaro")))
			if connect.CodeOf(err) != connect.CodeUnauthenticated {
				t.Fatalf("without token: got %v, want Unauthenticated", err)
			}
		})
	}
}

func TestServerStreaming(t *testing.T) {
	base := "http://" + start(t)
	for name, opts := range map[string][]connect.ClientOption{
		"connect":  nil,
		"grpc":     {connect.WithGRPC()},
		"grpc-web": {connect.WithGRPCWeb()},
	} {
		t.Run(name, func(t *testing.T) {
			client := connect.NewClient[wrapperspb.Int32Value, wrapperspb.Int32Value](h2cClient(), base+countProcedure, opts...)
			stream, err := client.CallServerStream(context.Background(), withToken(wrapperspb.Int32(5)))
			if err != nil {
				t.Fatal(err)
			}
			var got []int32
			for stream.Receive() {
				got = append(got, stream.Msg().GetValue())
			}
			if err := stream.Err(); err != nil {
				t.Fatal(err)
			}
			if len(got) != 5 || got[4] != 5 {
				t.Fatalf("got %v, want 1..5", got)
			}
		})
	}
}

// The official gRPC client, over cleartext HTTP/2.
func TestGoogleGRPCClient(t *testing.T) {
	conn, err := grpc.NewClient(start(t), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	authed := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)

	out := new(wrapperspb.StringValue)
	if err := conn.Invoke(authed, greetProcedure, wrapperspb.String("grpc"), out); err != nil {
		t.Fatal(err)
	}
	if out.GetValue() != "Hello, grpc!" {
		t.Fatalf("got %q", out.GetValue())
	}

	err = conn.Invoke(ctx, greetProcedure, wrapperspb.String("grpc"), out)
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("without token: got %v, want Unauthenticated", err)
	}

	desc := &grpc.StreamDesc{ServerStreams: true}
	stream, err := conn.NewStream(authed, desc, countProcedure)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.SendMsg(wrapperspb.Int32(3)); err != nil {
		t.Fatal(err)
	}
	stream.CloseSend()
	var n int
	for {
		msg := new(wrapperspb.Int32Value)
		if err := stream.RecvMsg(msg); err != nil {
			if !errors.Is(err, context.Canceled) && status.Code(err) != codes.OK && err.Error() != "EOF" {
				t.Fatal(err)
			}
			break
		}
		n++
	}
	if n != 3 {
		t.Fatalf("got %d streamed messages, want 3", n)
	}
}

// A browser on another site cannot call the service: CSRF rejects it.
func TestCrossSiteBrowserCallRejected(t *testing.T) {
	base := "http://" + start(t)
	req, _ := http.NewRequest("POST", base+greetProcedure, strings.NewReader(`"amaro"`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("got %d, want 403", resp.StatusCode)
	}
}
