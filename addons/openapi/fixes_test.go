package openapi_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/openapi"
	"github.com/bernardoforcillo/amaro/routers"
)

type listResponse struct {
	Items []string `json:"items"`
}

func TestWrapHandlerWithoutBody(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	gen := openapi.NewGenerator(openapi.Info{Title: "t", Version: "1"})

	list := func(c *amaro.Context, _ *struct{}) (*listResponse, error) {
		return &listResponse{Items: []string{"a"}}, nil
	}
	create := func(c *amaro.Context, req *CreateUserRequest) (*UserResponse, error) {
		return &UserResponse{Name: req.Name}, nil
	}
	app.GET("/items", openapi.WrapHandler(gen, "GET", "/items", list))
	app.POST("/users", openapi.WrapHandler(gen, "POST", "/users", create))

	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/items", nil))
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"items":["a"]}` {
		t.Fatalf("GET without body: %d %q", w.Code, w.Body.String())
	}

	// A struct{} request type ignores any body.
	w = httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/items", strings.NewReader("not json")))
	if w.Code != http.StatusOK {
		t.Fatalf("GET struct{} with junk body: %d", w.Code)
	}

	// An empty body (chunked, unknown length) decodes to the zero value.
	req := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(""))
	req.ContentLength = -1
	w = httptest.NewRecorder()
	app.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("POST with empty body: %d %q", w.Code, w.Body.String())
	}

	// A body that is present is still checked.
	w = httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/users", strings.NewReader("{bad")))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("POST with malformed body: %d, want 400", w.Code)
	}
}

func TestWrapHandlerInterfaceTypes(t *testing.T) {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	gen := openapi.NewGenerator(openapi.Info{Title: "t", Version: "1"})

	h := func(c *amaro.Context, req *any) (*any, error) {
		var out any = "ok"
		return &out, nil
	}
	var handler amaro.Handler
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("WrapHandler panicked on interface types: %v", r)
			}
		}()
		handler = openapi.WrapHandler(gen, "POST", "/any", h)
	}()
	app.POST("/any", handler)

	if op := gen.Spec.Paths["/any"].Post; op.RequestBody != nil {
		t.Errorf("interface request type produced a request body schema")
	}
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/any", strings.NewReader(`{"x":1}`)))
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `"ok"` {
		t.Fatalf("%d %q", w.Code, w.Body.String())
	}

	if s := gen.GenerateSchema(nil); s == nil {
		t.Error("GenerateSchema(nil) returned nil")
	}
}

func TestParseDocsSkipsTestFiles(t *testing.T) {
	dir := t.TempDir()
	src := "package p\n\n// Real is documented.\ntype Real struct{}\n"
	test := "package p\n\n// OnlyInTest is a test helper.\ntype OnlyInTest struct{}\n"
	if err := os.WriteFile(filepath.Join(dir, "p.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "p_test.go"), []byte(test), 0o644); err != nil {
		t.Fatal(err)
	}
	cp := openapi.NewCommentParser()
	if err := cp.ParseDocs(dir); err != nil {
		t.Fatal(err)
	}
	if _, ok := cp.TypeDocs["OnlyInTest"]; ok {
		t.Error("ParseDocs read a _test.go file")
	}
	if cp.TypeDocs["Real"] != "Real is documented." {
		t.Errorf("TypeDocs[Real] = %q", cp.TypeDocs["Real"])
	}
}
