package oauth2_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/oauth2"
	"github.com/bernardoforcillo/amaro/routers"
	xoauth2 "golang.org/x/oauth2"
)

// tokenServer is a fake provider token endpoint.
func tokenServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"access_token":"at","token_type":"bearer","refresh_token":"rt"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newConfig(tokenURL string) *oauth2.Config {
	return &oauth2.Config{
		Config: xoauth2.Config{
			ClientID:    "id",
			RedirectURL: "https://app.example/auth/callback",
			Endpoint: xoauth2.Endpoint{
				AuthURL:  "https://provider.example/authorize",
				TokenURL: tokenURL,
			},
		},
		SuccessHandler: func(c *amaro.Context, tok *xoauth2.Token) error {
			return c.String(http.StatusOK, "welcome")
		},
	}
}

func newApp(cfg *oauth2.Config) *amaro.App {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.GET("/auth/login", oauth2.LoginHandler(cfg))
	app.GET("/auth/callback", oauth2.CallbackHandler(cfg))
	return app
}

func login(t *testing.T, app *amaro.App) (state string, cookie *http.Cookie) {
	t.Helper()
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	state = loc.Query().Get("state")
	for _, c := range w.Result().Cookies() {
		if c.Name == oauth2.DefaultStateCookieName {
			cookie = c
		}
	}
	return state, cookie
}

func TestDefaultStateIsGeneratedAndStored(t *testing.T) {
	app := newApp(newConfig(tokenServer(t).URL))
	state, cookie := login(t, app)
	if len(state) < 32 {
		t.Fatalf("state %q is too short or missing", state)
	}
	if cookie == nil {
		t.Fatal("no state cookie set")
	}
	if cookie.Value != state || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode ||
		cookie.Path != "/" || cookie.MaxAge <= 0 || cookie.MaxAge > 600 {
		t.Fatalf("bad state cookie: %+v", cookie)
	}
	state2, _ := login(t, app)
	if state2 == state {
		t.Fatal("state is not random")
	}
}

func TestDefaultStateCookieSecureOnHTTPS(t *testing.T) {
	app := newApp(newConfig(tokenServer(t).URL))
	req := httptest.NewRequest(http.MethodGet, "/auth/login", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	cs := w.Result().Cookies()
	if len(cs) != 1 || !cs[0].Secure {
		t.Fatalf("cookies = %+v, want one Secure cookie", cs)
	}
}

func callback(app *amaro.App, state string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/auth/callback?code=c&state="+url.QueryEscape(state), nil)
	if cookie != nil {
		req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	}
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	return w
}

func TestDefaultStateIsVerified(t *testing.T) {
	app := newApp(newConfig(tokenServer(t).URL))

	state, cookie := login(t, app)
	w := callback(app, state, cookie)
	if w.Code != http.StatusOK || w.Body.String() != "welcome" {
		t.Fatalf("valid callback: %d %q", w.Code, w.Body.String())
	}
	cleared := false
	for _, c := range w.Result().Cookies() {
		if c.Name == oauth2.DefaultStateCookieName && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Error("state cookie not cleared after callback")
	}

	_, cookie = login(t, app)
	if w := callback(app, "forged", cookie); w.Code != http.StatusBadRequest {
		t.Errorf("forged state: %d %q, want 400", w.Code, w.Body.String())
	}
	state, _ = login(t, app)
	if w := callback(app, state, nil); w.Code != http.StatusBadRequest {
		t.Errorf("missing cookie: %d %q, want 400", w.Code, w.Body.String())
	}
	if w := callback(app, "", nil); w.Code != http.StatusBadRequest {
		t.Errorf("empty state and cookie: %d, want 400", w.Code)
	}
}

func TestStateValidatorWithoutErrorHandler(t *testing.T) {
	cfg := newConfig(tokenServer(t).URL)
	cfg.StateGenerator = func(c *amaro.Context) string { return "s" }
	cfg.StateValidator = func(c *amaro.Context, s string) bool { return s == "s" }
	app := newApp(cfg)

	var w *httptest.ResponseRecorder
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("panicked: %v", r)
			}
		}()
		w = callback(app, "bad", nil)
	}()
	if w.Code != http.StatusBadRequest {
		t.Fatalf("code = %d, want 400", w.Code)
	}
	if strings.Contains(w.Body.String(), "at") && strings.Contains(w.Body.String(), "token") {
		t.Fatalf("body leaks detail: %q", w.Body.String())
	}
	// A custom validator replaces the cookie: none is set at login.
	if _, cookie := login(t, app); cookie != nil {
		t.Error("state cookie set although StateValidator is configured")
	}
	if w := callback(app, "s", nil); w.Code != http.StatusOK {
		t.Fatalf("custom validator accepted state but got %d", w.Code)
	}
}

func TestDefaultErrorHandlerOnExchangeFailure(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"invalid_grant","error_description":"secret detail"}`, http.StatusBadRequest)
	}))
	defer bad.Close()
	app := newApp(newConfig(bad.URL))
	state, cookie := login(t, app)
	w := callback(app, state, cookie)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("code = %d, want 401", w.Code)
	}
	if strings.Contains(w.Body.String(), "secret detail") {
		t.Fatalf("body leaks provider detail: %q", w.Body.String())
	}
}

func TestCallbackHandlerRequiresSuccessHandler(t *testing.T) {
	cfg := newConfig("http://unused")
	cfg.SuccessHandler = nil
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("CallbackHandler accepted a Config without SuccessHandler")
		}
		if !strings.Contains(r.(string), "SuccessHandler") {
			t.Fatalf("panic message %q does not name SuccessHandler", r)
		}
	}()
	oauth2.CallbackHandler(cfg)
}

type ctxKey struct{}

type recordingTransport struct {
	sawValue bool
	base     http.RoundTripper
}

func (rt *recordingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	rt.sawValue = r.Context().Value(ctxKey{}) == "from-request"
	return rt.base.RoundTrip(r)
}

func TestExchangeUsesRequestContextAndClient(t *testing.T) {
	rt := &recordingTransport{base: http.DefaultTransport}
	cfg := newConfig(tokenServer(t).URL)
	cfg.HTTPClient = &http.Client{Transport: rt}
	app := newApp(cfg)

	state, cookie := login(t, app)
	req := httptest.NewRequest(http.MethodGet, "/auth/callback?code=c&state="+url.QueryEscape(state), nil)
	req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	req = req.WithContext(context.WithValue(req.Context(), ctxKey{}, "from-request"))
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("code = %d %q", w.Code, w.Body.String())
	}
	if !rt.sawValue {
		t.Fatal("token exchange did not use the request's context or the configured client")
	}

	// A cancelled request cancels the exchange.
	var gotErr error
	cfg.ErrorHandler = func(c *amaro.Context, err error) error {
		gotErr = err
		return c.String(http.StatusUnauthorized, "no")
	}
	state, cookie = login(t, app)
	req = httptest.NewRequest(http.MethodGet, "/auth/callback?code=c&state="+url.QueryEscape(state), nil)
	req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	ctx, cancel := context.WithCancel(req.Context())
	cancel()
	app.ServeHTTP(httptest.NewRecorder(), req.WithContext(ctx))
	if !errors.Is(gotErr, context.Canceled) {
		t.Fatalf("exchange error = %v, want context.Canceled", gotErr)
	}
}
