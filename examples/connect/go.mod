module github.com/bernardoforcillo/amaro/examples/connect

go 1.26.0

replace github.com/bernardoforcillo/amaro => ../..

require (
	connectrpc.com/connect v1.21.1
	github.com/bernardoforcillo/amaro v0.4.0
	google.golang.org/grpc v1.85.0
	google.golang.org/protobuf v1.36.12
)

require (
	github.com/golang-jwt/jwt/v5 v5.3.0 // indirect
	golang.org/x/net v0.60.0 // indirect
	golang.org/x/sys v0.48.0 // indirect
	golang.org/x/text v0.42.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260817212433-ac3dfec99bb1 // indirect
)
