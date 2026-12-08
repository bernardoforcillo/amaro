package openapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/bernardoforcillo/amaro"
	"github.com/bernardoforcillo/amaro/addons/openapi"
	"github.com/bernardoforcillo/amaro/routers"
)

// GreetRequest is the request body of the greet endpoint.
type GreetRequest struct {
	Name string `json:"name"`
}

// Greeting is the response of the greet endpoint.
type Greeting struct {
	Message string `json:"message"`
}

// ExampleWrapHandler registers a typed JSON handler, serves the generated
// document, and calls the endpoint.
func ExampleWrapHandler() {
	app := amaro.New(amaro.WithRouter(routers.NewTrieRouter()))
	gen := openapi.NewGenerator(openapi.Info{Title: "Greeter", Version: "1.0.0"})

	greet := func(c *amaro.Context, req *GreetRequest) (*Greeting, error) {
		return &Greeting{Message: "hello, " + req.Name}, nil
	}
	app.POST("/greet", openapi.WrapHandler(gen, "POST", "/greet", greet))
	app.GET("/openapi.json", func(c *amaro.Context) error {
		return c.JSON(http.StatusOK, gen.Spec)
	})

	// Call the endpoint.
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/greet", strings.NewReader(`{"name":"amaro"}`)))
	fmt.Print(w.Body.String())

	// Fetch and inspect the document.
	w = httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	var spec openapi.OpenAPI
	if err := json.Unmarshal(w.Body.Bytes(), &spec); err != nil {
		fmt.Println(err)
		return
	}
	op := spec.Paths["/greet"].Post
	fmt.Println(spec.OpenAPI, spec.Info.Title)
	fmt.Println(op.RequestBody.Content["application/json"].Schema.Ref)
	fmt.Println(op.Responses["200"].Content["application/json"].Schema.Ref)
	fmt.Println(spec.Components.Schemas["Greeting"].Properties["message"].Type)
	// Output:
	// {"message":"hello, amaro"}
	// 3.0.0 Greeter
	// #/components/schemas/GreetRequest
	// #/components/schemas/Greeting
	// string
}

// ExampleGenerator_AddRoute records a hand-written operation, here one with a
// path parameter, and prints the resulting document.
func ExampleGenerator_AddRoute() {
	gen := openapi.NewGenerator(openapi.Info{Title: "Users", Version: "1.0.0"})
	gen.AddRoute("get", "/users/{id}", openapi.Operation{
		Summary: "Get a user",
		Parameters: []*openapi.Parameter{
			{Name: "id", In: "path", Required: true, Schema: &openapi.Schema{Type: "string"}},
		},
		Responses: map[string]*openapi.Response{
			"200": {Description: "The user"},
			"404": {Description: "No such user"},
		},
	})

	out, _ := json.MarshalIndent(gen.Spec.Paths, "", "  ")
	fmt.Println(string(out))
	// Output:
	// {
	//   "/users/{id}": {
	//     "get": {
	//       "summary": "Get a user",
	//       "parameters": [
	//         {
	//           "name": "id",
	//           "in": "path",
	//           "required": true,
	//           "schema": {
	//             "type": "string"
	//           }
	//         }
	//       ],
	//       "responses": {
	//         "200": {
	//           "description": "The user"
	//         },
	//         "404": {
	//           "description": "No such user"
	//         }
	//       }
	//     }
	//   }
	// }
}

// ExampleGenerator_GenerateSchema shows how Go types map to schemas: named
// structs are registered under components/schemas and referenced.
func ExampleGenerator_GenerateSchema() {
	gen := openapi.NewGenerator(openapi.Info{Title: "Types", Version: "1.0.0"})

	fmt.Println(gen.GenerateSchema(42).Type)
	fmt.Println(gen.GenerateSchema([]string{}).Items.Type)
	fmt.Println(gen.GenerateSchema(Greeting{}).Ref)
	fmt.Println(gen.Spec.Components.Schemas["Greeting"].Properties["message"].Type)
	// Output:
	// integer
	// string
	// #/components/schemas/Greeting
	// string
}
