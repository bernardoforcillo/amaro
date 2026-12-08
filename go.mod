module github.com/bernardoforcillo/amaro

go 1.25

// Versions up to v0.4.x were published as github.com/buildwithgo/amaro;
// under this path they fail with a module path mismatch.
retract [v0.0.1, v0.4.1]

require github.com/golang-jwt/jwt/v5 v5.3.0

require (
	golang.org/x/net v0.50.0
	golang.org/x/oauth2 v0.34.0
)
