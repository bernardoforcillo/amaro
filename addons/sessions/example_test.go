package sessions_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/cache"
	"github.com/bernardoforcillo/amaro/addons/sessions"
	"github.com/bernardoforcillo/amaro/routers"
)

// cart is the typed data each example session holds.
type cart struct {
	Items []string
}

// ExampleStart keeps a typed shopping cart in the session. The second request
// sends back the cookie from the first and sees the same cart.
func ExampleStart() {
	manager := sessions.NewManager[cart](cache.NewMemoryCache(), "sid", time.Hour)

	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.Use(sessions.Start[cart](manager))
	app.POST("/cart/:item", func(c *amaro.Context) error {
		s := sessions.Get[cart](c)
		s.Data.Items = append(s.Data.Items, c.PathParam("item"))
		return c.String(http.StatusOK, fmt.Sprint(s.Data.Items))
	})

	// First request: no cookie, so a new session is created.
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/cart/apple", nil))
	fmt.Println(w.Body.String())

	cookie := w.Result().Cookies()[0]
	fmt.Println(cookie.Name, cookie.HttpOnly, cookie.SameSite == http.SameSiteLaxMode, cookie.Secure)

	// Second request: the browser sends the cookie back.
	req := httptest.NewRequest(http.MethodPost, "/cart/pear", nil)
	req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	w = httptest.NewRecorder()
	app.ServeHTTP(w, req)
	fmt.Println(w.Body.String())
	// Output:
	// [apple]
	// sid true true false
	// [apple pear]
}

// ExampleNew uses the untyped map flavour with Session.Get and Session.Set.
func ExampleNew() {
	manager := sessions.New(cache.NewMemoryCache(), "sid", time.Hour)

	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	app.Use(sessions.Start[map[string]interface{}](manager))
	app.GET("/visit", func(c *amaro.Context) error {
		s := sessions.Get[map[string]interface{}](c)
		visits, _ := s.Get("visits").(int)
		s.Set("visits", visits+1)
		return c.String(http.StatusOK, fmt.Sprintf("visit %d", visits+1))
	})

	var cookie *http.Cookie
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodGet, "/visit", nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		cookie = w.Result().Cookies()[0]
		fmt.Println(w.Body.String())
	}
	// Output:
	// visit 1
	// visit 2
	// visit 3
}
