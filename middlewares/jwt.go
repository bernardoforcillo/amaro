package middlewares

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/bernardoforcillo/amaro"
	"github.com/golang-jwt/jwt/v5"
)

// JWTConfig holds the settings of the JWT middleware. JWT builds one from
// DefaultJWTConfig and the JWTOption values passed to it; CreateToken also
// reads it.
type JWTConfig struct {
	// Secret is the HMAC key used to verify HS256, HS384 and HS512 tokens.
	// Use at least 32 random bytes; a short or guessable secret lets anyone
	// forge tokens.
	Secret []byte

	// PublicKey is the RSA public key used to verify RS256, RS384 and RS512
	// tokens.
	PublicKey *rsa.PublicKey

	// JKSConfig describes a Java KeyStore to take the RSA public key from
	// when PublicKey is nil. JKS loading is not implemented: a JWT
	// middleware relying on it rejects every token.
	JKSConfig *JKSConfig

	// TokenLookup says where to read the token, as "source:name" with source
	// "header", "query" or "cookie", for example "header:Authorization",
	// "query:token" or "cookie:jwt". The default is "header:Authorization".
	TokenLookup string

	// AuthScheme, for header lookups, is the scheme that must precede the
	// token, followed by a space; it is stripped before parsing. Empty means
	// the whole header value is the token. The default is "Bearer".
	AuthScheme string

	// ContextKey is the key under which the verified *jwt.Token is stored
	// with c.Set; read it with c.Get(ContextKey). The default is "user".
	ContextKey string

	// ErrorHandler is called when the token is missing, malformed, signed
	// with another method, fails verification, or is rejected by
	// SuccessHandler; its return value is returned by the middleware. The
	// default returns a 401 *amaro.HTTPError with the generic message
	// "invalid or missing token", rendered by the app's error handler; the
	// reason is kept in its Internal field for logs and never sent to the
	// client.
	ErrorHandler func(*amaro.Context, error) error

	// SuccessHandler, if set, is called with a copy of the verified token
	// after it has been stored in the context. Returning an error rejects
	// the request through ErrorHandler; use it for extra checks such as
	// audience or issuer. The default is nil.
	SuccessHandler func(*amaro.Context, jwt.Token) error

	// Skipper, if it returns true, lets the request through without a
	// token. The default never skips.
	Skipper func(*amaro.Context) bool

	// SigningMethod is the only algorithm tokens may be signed with; a
	// token whose header names any other algorithm (including "none") is
	// rejected. The default is HS256. WithSecret and WithSecretBytes set
	// HS256; WithRSAPublicKey, WithRSAPublicKeyFromPEM and WithJKS set RS256.
	SigningMethod jwt.SigningMethod
}

// jwtErrorMessage is what the default JWT error handler tells the client,
// whatever the reason: details would help an attacker probe the verifier.
const jwtErrorMessage = "invalid or missing token"

// JKSConfig identifies a key in a Java KeyStore. JKS is not supported: it is
// a placeholder, extracting a key from a keystore always fails, so tokens
// verified through a JKSConfig are always rejected.
type JKSConfig struct {
	// KeystoreData is the raw keystore file.
	KeystoreData []byte
	// Password unlocks the keystore.
	Password string
	// Alias names the certificate entry holding the RSA public key.
	Alias string
}

// JWTOption configures the JWT middleware. Options are applied in order, so
// a later option overrides an earlier one, including the SigningMethod that
// the key options set.
type JWTOption func(*JWTConfig)

// DefaultJWTConfig returns a new copy of the configuration JWT starts from:
// the token is read from the Authorization header with the "Bearer" scheme,
// stored under the context key "user", must be signed with HS256, failures
// return a generic 401 *amaro.HTTPError, and nothing is skipped. It has no key: set one
// with WithSecret, WithSecretBytes or WithRSAPublicKey, otherwise every
// token is rejected.
func DefaultJWTConfig() *JWTConfig {
	return &JWTConfig{
		TokenLookup:   "header:Authorization",
		AuthScheme:    "Bearer",
		ContextKey:    "user",
		SigningMethod: jwt.SigningMethodHS256,
		ErrorHandler: func(c *amaro.Context, err error) error {
			return amaro.NewHTTPError(http.StatusUnauthorized, jwtErrorMessage).SetInternal(err)
		},
		Skipper: func(c *amaro.Context) bool {
			return false
		},
	}
}

// WithSecret sets the HMAC key used to verify tokens and pins the signing
// method to HS256. Use a long random secret, loaded from configuration
// rather than hard-coded.
func WithSecret(secret string) JWTOption {
	return func(config *JWTConfig) {
		config.Secret = []byte(secret)
		config.SigningMethod = jwt.SigningMethodHS256
	}
}

// WithSecretBytes is like WithSecret but takes the key as bytes, which suits
// a random key. The slice is used as is, not copied, so do not modify it.
// It pins the signing method to HS256.
func WithSecretBytes(secret []byte) JWTOption {
	return func(config *JWTConfig) {
		config.Secret = secret
		config.SigningMethod = jwt.SigningMethodHS256
	}
}

// WithRSAPublicKey sets the RSA public key used to verify tokens and pins
// the signing method to RS256. Follow it with WithSigningMethod to accept
// RS384 or RS512 instead.
func WithRSAPublicKey(publicKey *rsa.PublicKey) JWTOption {
	return func(config *JWTConfig) {
		config.PublicKey = publicKey
		config.SigningMethod = jwt.SigningMethodRS256
	}
}

// WithRSAPublicKeyFromPEM is like WithRSAPublicKey but parses the key from a
// PEM-encoded PKIX ("PUBLIC KEY") block, and pins the signing method to
// RS256. Since an option cannot return an error, a pemStr that cannot be
// decoded or does not hold an RSA public key makes JWT panic at setup, so a
// misconfigured key is noticed at startup instead of rejecting every token.
// Parse the key yourself and use WithRSAPublicKey to handle the error
// differently.
func WithRSAPublicKeyFromPEM(pemStr string) JWTOption {
	return func(config *JWTConfig) {
		block, _ := pem.Decode([]byte(pemStr))
		if block == nil {
			panic("middlewares.WithRSAPublicKeyFromPEM: no PEM block found in the key")
		}

		pubKey, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			panic("middlewares.WithRSAPublicKeyFromPEM: cannot parse PKIX public key: " + err.Error())
		}

		rsaPubKey, ok := pubKey.(*rsa.PublicKey)
		if !ok {
			panic(fmt.Sprintf("middlewares.WithRSAPublicKeyFromPEM: key is %T, not an RSA public key", pubKey))
		}
		config.PublicKey = rsaPubKey
		config.SigningMethod = jwt.SigningMethodRS256
	}
}

// WithJKS sets a Java KeyStore as the source of the RSA public key and pins
// the signing method to RS256. JKS is not supported: loading is not
// implemented, so with this option alone every token is rejected; use
// WithRSAPublicKey instead.
func WithJKS(keystoreData []byte, password, alias string) JWTOption {
	return func(config *JWTConfig) {
		config.JKSConfig = &JKSConfig{
			KeystoreData: keystoreData,
			Password:     password,
			Alias:        alias,
		}
		config.SigningMethod = jwt.SigningMethodRS256
	}
}

// WithTokenLookup sets where to read the token, as "header:<name>",
// "query:<name>" or "cookie:<name>" (default "header:Authorization"). Any
// other form makes every request fail. Tokens in query strings leak into
// logs and Referer headers, and tokens in cookies are sent automatically by
// browsers, so cookie-based setups also need CSRF.
func WithTokenLookup(lookup string) JWTOption {
	return func(config *JWTConfig) {
		config.TokenLookup = lookup
	}
}

// WithAuthScheme sets the scheme that must precede a token read from a
// header (default "Bearer"). An empty scheme takes the whole header value as
// the token.
func WithAuthScheme(scheme string) JWTOption {
	return func(config *JWTConfig) {
		config.AuthScheme = scheme
	}
}

// WithContextKey sets the key under which the verified *jwt.Token is stored
// on the request context (default "user"); read it with c.Get(key).
func WithContextKey(key string) JWTOption {
	return func(config *JWTConfig) {
		config.ContextKey = key
	}
}

// WithErrorHandler replaces the JWT error handler, which receives the reason
// a request was rejected; the middleware returns its result. Returning an
// *amaro.HTTPError, for example amaro.NewHTTPError(http.StatusUnauthorized),
// lets the app's error handler render the failure without revealing why the
// token was refused. Returning nil without writing a response sends an empty
// 200, and the handler still does not run. It must not be nil.
//
// Despite its name, this option belongs to the JWT middleware, not to
// amaro.App; see amaro.WithErrorHandler for the app-wide error handler.
func WithErrorHandler(handler func(*amaro.Context, error) error) JWTOption {
	return func(config *JWTConfig) {
		config.ErrorHandler = handler
	}
}

// WithSuccessHandler sets a function called with a copy of each verified
// token, after it is stored in the context and before the handler runs.
// Returning an error rejects the request through the error handler, which
// makes it the place for extra checks such as issuer, audience or scopes.
func WithSuccessHandler(handler func(*amaro.Context, jwt.Token) error) JWTOption {
	return func(config *JWTConfig) {
		config.SuccessHandler = handler
	}
}

// WithSkipper sets a function that, when it returns true, lets a request
// through without a token, for example for public paths under a protected
// group. It must not be nil.
func WithSkipper(skipper func(*amaro.Context) bool) JWTOption {
	return func(config *JWTConfig) {
		config.Skipper = skipper
	}
}

// WithSigningMethod sets the only signing method tokens may use. Supported
// methods are HS256, HS384 and HS512 (with a secret) and RS256, RS384 and
// RS512 (with an RSA public key); any other method makes every token fail.
// Apply it after the key option, which would otherwise reset the method.
func WithSigningMethod(method jwt.SigningMethod) JWTOption {
	return func(config *JWTConfig) {
		config.SigningMethod = method
	}
}

// JWT returns a middleware that requires a valid JSON Web Token, configured
// by DefaultJWTConfig and then opts in order.
//
// For each request not skipped, it reads the token as TokenLookup and
// AuthScheme describe and verifies it with github.com/golang-jwt/jwt/v5: the
// header's algorithm must be exactly the configured SigningMethod (so "none"
// and algorithm-confusion attacks fail), the signature must match the
// configured key, and exp, nbf and iat are checked against the current time
// with no leeway. Claims are decoded as jwt.MapClaims.
//
// On success the verified *jwt.Token is stored with c.Set under ContextKey
// ("user" by default), the SuccessHandler (if any) runs, and the next
// handler is called. Claims are never written to response headers. On any
// failure the middleware returns what the ErrorHandler returns; the default
// returns a 401 *amaro.HTTPError with the message "invalid or missing
// token", rendered by the app's error handler, and keeps the failure reason
// in its Internal field for logging only.
//
// Place it after CORS, so that preflight requests are answered, and before
// any RBAC or ACL middleware that reads the token.
//
//	tok, _ := c.Get("user")
//	claims := tok.(*jwt.Token).Claims.(jwt.MapClaims)
func JWT(opts ...JWTOption) amaro.Middleware {
	config := DefaultJWTConfig()

	for _, opt := range opts {
		opt(config)
	}

	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			// Skip if skipper returns true
			if config.Skipper(c) {
				return next(c)
			}

			// Extract token from request
			token, err := extractToken(c, config)
			if err != nil {
				return config.ErrorHandler(c, err)
			}

			// Parse and validate token
			parsedToken, err := parseToken(token, config)
			if err != nil {
				return config.ErrorHandler(c, err)
			}

			// Make the verified token available to handlers via
			// c.Get(ContextKey). Claims stay server-side: they are never
			// echoed in response headers.
			c.Set(config.ContextKey, parsedToken)

			// Call success handler if provided
			if config.SuccessHandler != nil {
				if err := config.SuccessHandler(c, *parsedToken); err != nil {
					return config.ErrorHandler(c, err)
				}
			}

			return next(c)
		}
	}
}

// extractToken extracts the JWT token from the request
func extractToken(c *amaro.Context, config *JWTConfig) (string, error) {
	parts := strings.Split(config.TokenLookup, ":")
	if len(parts) != 2 {
		return "", errors.New("invalid token lookup format")
	}

	method := parts[0]
	key := parts[1]

	switch method {
	case "header":
		auth := c.GetHeader(key)
		if auth == "" {
			return "", errors.New("missing authorization header")
		}

		if config.AuthScheme != "" {
			prefix := config.AuthScheme + " "
			if !strings.HasPrefix(auth, prefix) {
				return "", fmt.Errorf("invalid authorization scheme, expected %s", config.AuthScheme)
			}
			return strings.TrimPrefix(auth, prefix), nil
		}
		return auth, nil

	case "query":
		token := c.QueryParam(key)
		if token == "" {
			return "", errors.New("missing token in query parameters")
		}
		return token, nil

	case "cookie":
		cookie, err := c.GetCookie(key)
		if err != nil {
			return "", errors.New("missing token in cookie")
		}
		return cookie.Value, nil

	default:
		return "", errors.New("unsupported token lookup method")
	}
}

// parseToken parses and validates the JWT token
func parseToken(tokenString string, config *JWTConfig) (*jwt.Token, error) {
	keyFunc := func(token *jwt.Token) (interface{}, error) {
		// Validate the signing method
		if token.Method != config.SigningMethod {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}

		switch config.SigningMethod {
		case jwt.SigningMethodHS256, jwt.SigningMethodHS384, jwt.SigningMethodHS512:
			if config.Secret == nil {
				return nil, errors.New("HMAC secret not configured")
			}
			return config.Secret, nil

		case jwt.SigningMethodRS256, jwt.SigningMethodRS384, jwt.SigningMethodRS512:
			if config.PublicKey != nil {
				return config.PublicKey, nil
			}

			if config.JKSConfig != nil {
				// Extract public key from JKS
				pubKey, err := extractPublicKeyFromJKS(config.JKSConfig)
				if err != nil {
					return nil, fmt.Errorf("failed to extract public key from JKS: %v", err)
				}
				return pubKey, nil
			}

			return nil, errors.New("RSA public key not configured")

		default:
			return nil, fmt.Errorf("unsupported signing method: %v", config.SigningMethod)
		}
	}

	token, err := jwt.Parse(tokenString, keyFunc)
	if err != nil {
		return nil, fmt.Errorf("failed to parse token: %v", err)
	}

	// Validate token
	if !token.Valid {
		return nil, errors.New("invalid token")
	}

	// Check standard claims
	if claims, ok := token.Claims.(jwt.MapClaims); ok {
		// Check expiration
		if exp, ok := claims["exp"].(float64); ok {
			if time.Now().Unix() > int64(exp) {
				return nil, errors.New("token has expired")
			}
		}

		// Check not before
		if nbf, ok := claims["nbf"].(float64); ok {
			if time.Now().Unix() < int64(nbf) {
				return nil, errors.New("token not valid yet")
			}
		}

		// Check issued at (optional validation)
		if iat, ok := claims["iat"].(float64); ok {
			if time.Now().Unix() < int64(iat) {
				return nil, errors.New("token issued in the future")
			}
		}
	}

	return token, nil
}

// extractPublicKeyFromJKS extracts a public key from JKS keystore
// Note: This is a simplified implementation. For production use,
// consider using a proper JKS library like github.com/pavel-v-chernykh/keystore-go
func extractPublicKeyFromJKS(_ *JKSConfig) (*rsa.PublicKey, error) {
	// This is a placeholder implementation
	// In a real scenario, you would need to:
	// 1. Parse the JKS file format
	// 2. Extract the certificate for the given alias
	// 3. Get the public key from the certificate

	return nil, errors.New("JKS support requires additional implementation - consider using github.com/pavel-v-chernykh/keystore-go")
}

// Helper functions for creating JWT tokens (useful for testing)

// CreateToken signs claims with config's SigningMethod and Secret and
// returns the compact token string. Only HMAC methods (HS256, HS384, HS512)
// are supported, since config holds no private key; RSA methods and a nil
// Secret return an error. It is meant for tests and simple setups where the
// same service issues and verifies tokens.
//
//	cfg := middlewares.DefaultJWTConfig()
//	middlewares.WithSecret(secret)(cfg)
//	token, err := middlewares.CreateToken(jwt.MapClaims{"sub": "42"}, cfg)
func CreateToken(claims jwt.MapClaims, config *JWTConfig) (string, error) {
	token := jwt.NewWithClaims(config.SigningMethod, claims)

	switch config.SigningMethod {
	case jwt.SigningMethodHS256, jwt.SigningMethodHS384, jwt.SigningMethodHS512:
		if config.Secret == nil {
			return "", errors.New("HMAC secret not configured")
		}
		return token.SignedString(config.Secret)

	case jwt.SigningMethodRS256, jwt.SigningMethodRS384, jwt.SigningMethodRS512:
		// For token creation, you would typically use a private key
		// This is just for demonstration - in practice, token creation
		// would be done by an authentication service with access to private keys
		return "", errors.New("RSA token creation requires private key")

	default:
		return "", fmt.Errorf("unsupported signing method: %v", config.SigningMethod)
	}
}
