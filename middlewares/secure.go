package middlewares

import (
	"strconv"

	"github.com/bernardoforcillo/amaro"
)

// SecureConfig sets the security headers the Secure middleware sends.
// An empty string (or zero HSTSMaxAge) leaves that header out.
type SecureConfig struct {
	// XSSProtection sets X-XSS-Protection. The legacy browser XSS auditor
	// it controls could itself be abused to leak data, so the default "0"
	// turns it off; use ContentSecurityPolicy to defend against XSS.
	XSSProtection string
	// ContentTypeOptions sets X-Content-Type-Options ("nosniff").
	ContentTypeOptions string
	// FrameOptions sets X-Frame-Options, against clickjacking.
	FrameOptions string
	// HSTSMaxAge is the Strict-Transport-Security max-age in seconds. It is
	// only sent on HTTPS requests (TLS or X-Forwarded-Proto: https).
	HSTSMaxAge int
	// HSTSExcludeSubdomains leaves includeSubDomains out of the HSTS header.
	HSTSExcludeSubdomains bool
	// HSTSPreload adds the preload directive (see hstspreload.org first).
	HSTSPreload bool
	// ContentSecurityPolicy sets Content-Security-Policy. It is
	// application-specific, so there is no default; set one.
	ContentSecurityPolicy string
	// ReferrerPolicy sets Referrer-Policy.
	ReferrerPolicy string
	// CrossOriginOpenerPolicy sets Cross-Origin-Opener-Policy, which keeps
	// other origins' windows from holding a reference to yours.
	CrossOriginOpenerPolicy string
	// PermissionsPolicy sets Permissions-Policy.
	PermissionsPolicy string
}

// DefaultSecureConfig returns headers that suit most applications.
func DefaultSecureConfig() SecureConfig {
	return SecureConfig{
		XSSProtection:           "0",
		ContentTypeOptions:      "nosniff",
		FrameOptions:            "SAMEORIGIN",
		HSTSMaxAge:              31536000, // one year
		ReferrerPolicy:          "strict-origin-when-cross-origin",
		CrossOriginOpenerPolicy: "same-origin",
	}
}

// Secure sets security headers on every response. With no argument it uses
// DefaultSecureConfig; a config passed in replaces the defaults entirely.
func Secure(config ...SecureConfig) amaro.Middleware {
	cfg := DefaultSecureConfig()
	if len(config) > 0 {
		cfg = config[0]
	}

	// Build header values once, not per request.
	type header struct{ key, value string }
	var always []header
	add := func(key, value string) {
		if value != "" {
			always = append(always, header{key, value})
		}
	}
	add("X-XSS-Protection", cfg.XSSProtection)
	add("X-Content-Type-Options", cfg.ContentTypeOptions)
	add("X-Frame-Options", cfg.FrameOptions)
	add("Content-Security-Policy", cfg.ContentSecurityPolicy)
	add("Referrer-Policy", cfg.ReferrerPolicy)
	add("Cross-Origin-Opener-Policy", cfg.CrossOriginOpenerPolicy)
	add("Permissions-Policy", cfg.PermissionsPolicy)

	hsts := ""
	if cfg.HSTSMaxAge > 0 {
		hsts = "max-age=" + strconv.Itoa(cfg.HSTSMaxAge)
		if !cfg.HSTSExcludeSubdomains {
			hsts += "; includeSubDomains"
		}
		if cfg.HSTSPreload {
			hsts += "; preload"
		}
	}

	return func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			h := c.Writer.Header()
			for _, kv := range always {
				h.Set(kv.key, kv.value)
			}
			// Browsers ignore HSTS on plain HTTP, so trusting the forwarded
			// scheme here cannot be abused.
			if hsts != "" && (c.Request.TLS != nil || c.Request.Header.Get("X-Forwarded-Proto") == "https") {
				h.Set("Strict-Transport-Security", hsts)
			}
			return next(c)
		}
	}
}
