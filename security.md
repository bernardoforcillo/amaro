# Security

## Reporting a vulnerability

Please report vulnerabilities privately through
[GitHub security advisories](https://github.com/bernardoforcillo/amaro/security/advisories/new),
not in public issues.

## On by default

Every `amaro.New()` app gets these without configuration:

| Protection | Default | Change it with |
|---|---|---|
| Panic recovery: a panicking handler returns a generic 500 and the stack is logged | on | — |
| Internal errors stay internal: only `*amaro.HTTPError` messages reach clients; other errors return the status text and are logged | on | `WithErrorHandler` |
| Request-body limit: larger bodies get 413 | 4 MiB | `WithMaxBodyBytes` (`0` disables) |
| Slow-client protection: header read timeout, idle timeout, header size cap | 5 s, 120 s, 1 MiB | `WithReadHeaderTimeout`, `WithIdleTimeout`, `WithMaxHeaderBytes` |
| Bind errors are 400/413 and don't echo request data | on | — |
| Plain-text errors carry `X-Content-Type-Options: nosniff` | on | — |

Whole-request `ReadTimeout`/`WriteTimeout` are off by default because they cut
off uploads, streaming responses and websockets. Bound handler time per route
with `middlewares.Timeout`.

## Add these to browser-facing apps

```go
app.Use(middlewares.Secure(middlewares.SecureConfig{
    // Start from middlewares.DefaultSecureConfig() and add a CSP for your app.
}))
app.Use(middlewares.CSRF("https://app.example.com")) // trusted cross-origin frontends, if any
```

- **`Secure`**: `nosniff`, `X-Frame-Options`, `Referrer-Policy`,
  `Cross-Origin-Opener-Policy`, HSTS on HTTPS. Set `ContentSecurityPolicy`
  yourself: it depends on your app.
- **`CSRF`**: rejects state-changing cross-origin browser requests using
  `Sec-Fetch-Site`/`Origin` (net/http's `CrossOriginProtection`). No tokens
  needed. `GET`, `HEAD` and `OPTIONS` are never checked, so they must not
  change state.
- **`CORS`**: list your origins. `AllowOrigins: "*"` with `AllowCredentials`
  panics at startup, because it would let any site act as your logged-in users.
- **`RateLimiter`**: keyed by the client IP (`RemoteAddr` without the port),
  so new connections do not reset the limit. Behind a trusted proxy, every
  client shares the proxy's address: pass `WithRateLimitKey` with the client
  address your proxy sets. Over-limit requests get a 429.

## Notes for middleware users

- `JWT` pins the signing method you configure and stores the verified
  `*jwt.Token` in the context (`c.Get("user")` by default). Claims are never
  written to response headers, and failures get a generic
  `401 invalid or missing token` (the reason stays in `HTTPError.Internal`).
  `WithRSAPublicKeyFromPEM` panics at startup on an invalid key.
- `sessions` cookies are `HttpOnly`, `SameSite=Lax`, and `Secure` on HTTPS. A
  session is stored, and its cookie set, only once it holds data. Call
  `Session.Regenerate()` at login and on privilege changes (against session
  fixation) and `Session.Destroy()` at logout.
- `cache.CachePage` never caches responses that set cookies or are marked
  `private`/`no-store`, and with the default key it skips requests carrying
  cookies or an `Authorization` header, so one user's page is never served to
  another. Pass a `KeyGenerator` only for pages you know are public.
- `oauth2` generates and verifies the `state` parameter (in a short-lived
  `HttpOnly` cookie) against login CSRF, and requires a `SuccessHandler`: tokens
  are never sent to the browser.
- `websocket` accepts handshakes only from the page's own origin by default;
  allow others with `websocket.WithAllowedOrigins`.
- `streaming` SSE events split multi-line data into `data:` lines and reject
  line breaks in event names and IDs, so data cannot inject events.
- `CORS` treats only real preflights (`OPTIONS` with `Origin` and
  `Access-Control-Request-Method`) as preflights; your own `OPTIONS` routes
  still run.
- `RequestID` accepts a client-supplied `X-Request-ID` only if it is at most
  128 characters of `[A-Za-z0-9-_.:/]`. Otherwise it generates a new ID.
- `Timeout` never shows a handler's panic to the client and buffers at most
  64 KiB of a response (`WithTimeoutMaxBuffer`).
