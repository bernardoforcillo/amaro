module github.com/bernardoforcillo/amaro/examples/react

go 1.26.0

replace github.com/bernardoforcillo/amaro => ../..

require (
	connectrpc.com/connect v1.21.1
	github.com/bernardoforcillo/amaro v0.4.0
	google.golang.org/protobuf v1.36.12
)

require github.com/golang-jwt/jwt/v5 v5.3.0 // indirect
