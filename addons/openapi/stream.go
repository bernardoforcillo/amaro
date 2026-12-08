package openapi

import "github.com/bernardoforcillo/amaro"

// WrapStream records a streaming operation for method and path in g's
// document, with path as its summary and a single "200" response whose
// content is a "text/event-stream" string, and returns handler unchanged.
// Use it with handlers built on the streaming addon's StreamSSE. As with
// [Generator.AddRoute], an existing operation for the same method and path
// is replaced.
func WrapStream(g *Generator, method, path string, handler amaro.Handler) amaro.Handler {
	op := Operation{
		Summary: path,
		Responses: map[string]*Response{
			"200": {
				Description: "Stream Response",
				Content: map[string]*MediaType{
					"text/event-stream": {
						Schema: &Schema{Type: "string"},
					},
				},
			},
		},
	}
	g.AddRoute(method, path, op)
	return handler
}
