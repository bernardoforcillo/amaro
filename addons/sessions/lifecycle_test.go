package sessions_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/cache"
	"github.com/bernardoforcillo/amaro/addons/sessions"
	"github.com/bernardoforcillo/amaro/routers"
)

// countingCache records the keys written to it.
type countingCache struct {
	cache.Cache
	mu   sync.Mutex
	sets []string
}

func (c *countingCache) Set(key string, value interface{}, ttl time.Duration) {
	c.mu.Lock()
	c.sets = append(c.sets, key)
	c.mu.Unlock()
	c.Cache.Set(key, value, ttl)
}

func newCountingCache() *countingCache {
	return &countingCache{Cache: cache.NewMemoryCache()}
}

func do(app *amaro.App, method, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if cookie != nil {
		req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	}
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	return w
}

func sessionCookie(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

type authApp struct {
	app   *amaro.App
	store *countingCache
}

func newAuthApp(t *testing.T) authApp {
	t.Helper()
	store := newCountingCache()
	mgr := sessions.NewManager[UserData](store, "sid", time.Hour)
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.Use(sessions.Start[UserData](mgr))
	app.GET("/anon", func(c *amaro.Context) error {
		_ = sessions.Get[UserData](c).Data.Username // read only
		return c.String(http.StatusOK, "hello")
	})
	app.GET("/me", func(c *amaro.Context) error {
		return c.String(http.StatusOK, "user="+sessions.Get[UserData](c).Data.Username)
	})
	app.GET("/prefs", func(c *amaro.Context) error {
		sessions.Get[UserData](c).Data.Views = 1
		return c.String(http.StatusOK, "ok")
	})
	app.GET("/login", func(c *amaro.Context) error {
		s := sessions.Get[UserData](c)
		if err := s.Regenerate(); err != nil {
			return err
		}
		s.Data.Username = "alice"
		return c.String(http.StatusOK, "logged in")
	})
	app.GET("/logout", func(c *amaro.Context) error {
		if err := sessions.Get[UserData](c).Destroy(); err != nil {
			return err
		}
		return c.String(http.StatusOK, "bye")
	})
	app.GET("/logout-manager", func(c *amaro.Context) error {
		mgr.Delete(sessions.Get[UserData](c).ID)
		return c.String(http.StatusOK, "bye")
	})
	return authApp{app: app, store: store}
}

func TestAnonymousSessionsAreNotStored(t *testing.T) {
	a := newAuthApp(t)
	w := do(a.app, "GET", "/anon", nil)
	if c := sessionCookie(w, "sid"); c != nil {
		t.Errorf("anonymous request got a session cookie %v", c)
	}
	if len(a.store.sets) != 0 {
		t.Errorf("anonymous request stored %v", a.store.sets)
	}

	w = do(a.app, "GET", "/prefs", nil)
	if sessionCookie(w, "sid") == nil || len(a.store.sets) != 1 {
		t.Fatalf("modified session: cookie=%v sets=%v", sessionCookie(w, "sid"), a.store.sets)
	}
}

func TestSessionKeysArePrefixed(t *testing.T) {
	a := newAuthApp(t)
	w := do(a.app, "GET", "/prefs", nil)
	c := sessionCookie(w, "sid")
	if c == nil {
		t.Fatal("no cookie")
	}
	if len(a.store.sets) != 1 || a.store.sets[0] != "session:"+c.Value {
		t.Fatalf("stored keys %v, want [session:%s]", a.store.sets, c.Value)
	}
}

func TestRegeneratePreventsFixation(t *testing.T) {
	a := newAuthApp(t)
	// The attacker obtains a session and plants its ID in the victim's browser.
	planted := sessionCookie(do(a.app, "GET", "/prefs", nil), "sid")

	w := do(a.app, "GET", "/login", planted)
	fresh := sessionCookie(w, "sid")
	if fresh == nil || fresh.Value == planted.Value {
		t.Fatalf("login kept the session ID: %v", fresh)
	}
	if body := do(a.app, "GET", "/me", fresh).Body.String(); body != "user=alice" {
		t.Fatalf("new ID: %q", body)
	}
	if body := do(a.app, "GET", "/me", planted).Body.String(); body != "user=" {
		t.Fatalf("old (planted) ID still logged in: %q", body)
	}
}

func TestDestroyIsNotUndoneByStart(t *testing.T) {
	for _, path := range []string{"/logout", "/logout-manager"} {
		a := newAuthApp(t)
		cookie := sessionCookie(do(a.app, "GET", "/login", nil), "sid")
		w := do(a.app, "GET", path, cookie)
		if path == "/logout" {
			c := sessionCookie(w, "sid")
			if c == nil || c.MaxAge >= 0 {
				t.Errorf("%s: cookie not expired: %v", path, c)
			}
		}
		if body := do(a.app, "GET", "/me", cookie).Body.String(); body != "user=" {
			t.Errorf("%s: session still alive: %q", path, body)
		}
	}
}

// failingStore is a Manager whose Save fails.
type failingStore struct {
	*sessions.Manager[UserData]
}

func (failingStore) Save(*sessions.Session[UserData]) error {
	return errors.New("backend down")
}

func TestSaveErrorsAreReturned(t *testing.T) {
	p := failingStore{sessions.NewManager[UserData](cache.NewMemoryCache(), "sid", time.Hour)}
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.Use(sessions.Start[UserData](p))
	var got error
	app.GET("/", func(c *amaro.Context) error {
		sessions.Get[UserData](c).Data.Views = 1
		return nil // writes nothing, so the error can still be reported
	})
	outer := func(next amaro.Handler) amaro.Handler {
		return func(c *amaro.Context) error {
			got = next(c)
			return got
		}
	}
	app2 := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app2.GET("/", func(c *amaro.Context) error {
		sessions.Get[UserData](c).Data.Views = 1
		return nil
	}, outer, sessions.Start[UserData](p))

	w := do(app, "GET", "/", nil)
	if w.Code != http.StatusInternalServerError {
		t.Errorf("code = %d, want 500 from the save error", w.Code)
	}
	do(app2, "GET", "/", nil)
	if got == nil || !strings.Contains(got.Error(), "backend down") {
		t.Errorf("middleware returned %v, want the save error", got)
	}
}
