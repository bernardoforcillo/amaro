package openapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"

	"github.com/bernardoforcillo/amaro"
)

// Bind decodes the request's JSON body into a new value of type T and
// returns a pointer to it, closing the body. If the request has no body it
// returns a pointer to T's zero value; an empty body or malformed JSON
// returns the decoding error (io.EOF for an empty body). Unknown fields are
// ignored, and the body size is not limited, so put a body-size limit in
// front of public endpoints.
func Bind[T any](c *amaro.Context) (*T, error) {
	var req T
	if c.Request.Body == nil {
		return &req, nil
	}
	defer c.Request.Body.Close()
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		return nil, err
	}
	return &req, nil
}

// TypedHandler is a handler that receives its decoded JSON request body as a
// *Req and returns a *Res to be encoded as the JSON response. Use it with
// [WrapHandler], which reflects Req and Res into the OpenAPI document.
type TypedHandler[Req any, Res any] func(*amaro.Context, *Req) (*Res, error)

// Handle is not implemented and always panics with "Use WrapHandler
// instead": Go methods cannot have type parameters, so a method cannot
// infer the request and response types. Use [WrapHandler].
//
// Deprecated: Use [WrapHandler].
func (g *Generator) Handle(method, path string, handler TypedHandler[any, any]) amaro.Handler {
	// This generic function signature is tricky because Go doesn't allow method generics easily
	// on non-generic types in the way we might want for inference if we want to extract Req/Res types
	// from the handler function itself without passing them as type params to Handle.
	//
	// However, to make it truly infer from the function, we need the function to be passed.
	// But `Handle[Req, Res]` requires instantiation at call site if not inferred.
	//
	// Let's try a wrapper function instead of a method on Generator if we want generics.
	panic("Use WrapHandler instead")
}

// WrapHandler records a JSON operation for method and path in g's document
// and returns an amaro.Handler that runs handler. Call it once per route, at
// registration time, passing the same method and path as the router.
//
// The recorded operation has path as its summary and a "200" response whose
// "application/json" schema is generated from Res by
// [Generator.GenerateSchema]. When Req is a struct with at least one field,
// a required "application/json" request body generated from Req is added
// too. When Req or Res is an interface type (such as any), it has no type to
// reflect: an interface Req adds no request body to the operation, and an
// interface Res gets an empty response schema, which accepts any value.
//
// At request time the returned handler decodes the body with [Bind] into a
// new Req and passes it to handler. Decoding is skipped, and handler gets
// Req's zero value, when Req is an empty struct (struct{}) or an interface
// type, or when the request has no body: Body is nil or http.NoBody,
// ContentLength is 0, or the body turns out to be empty. A body that is
// present is always decoded: if it is not valid JSON for Req the handler
// responds 400 with the text "Invalid Request" and does not call handler.
// So a GET route with Req struct{} works without a body. If handler
// returns an error, that error is returned unchanged
// to amaro's error handling (a handler that already wrote a response may
// return the result of that write). Otherwise the result is written with
// status 200 as JSON; a nil *Res is encoded as null.
func WrapHandler[Req any, Res any](g *Generator, method, path string, handler TypedHandler[Req, Res]) amaro.Handler {
	// 1. Generate Schema for Req
	var reqModel Req
	reqSchema := g.GenerateSchema(reqModel)

	// 2. Generate Schema for Res
	var resModel Res
	resSchema := g.GenerateSchema(resModel)

	// 3. Register Operation
	op := Operation{
		Summary: path,
		Responses: map[string]*Response{
			"200": {
				Description: "OK",
				Content: map[string]*MediaType{
					"application/json": {Schema: resSchema},
				},
			},
		},
	}

	// Add Request Body if Req is not struct{} (or check fields)
	// For simplicity, always add if not nil/empty struct?
	// Let's rely on type reflection.
	reqType := reflect.TypeOf(reqModel)
	skipDecode := reqType == nil || (reqType.Kind() == reflect.Struct && reqType.NumField() == 0)
	if reqType != nil && reqType.Kind() == reflect.Struct && reqType.NumField() > 0 {
		op.RequestBody = &RequestBody{
			Description: "Request Body",
			Required:    true,
			Content: map[string]*MediaType{
				"application/json": {Schema: reqSchema},
			},
		}
	}

	g.AddRoute(method, path, op)

	// 4. Return standard handler
	return func(c *amaro.Context) error {
		req := new(Req)
		body := c.Request.Body
		if !skipDecode && body != nil && body != http.NoBody && c.Request.ContentLength != 0 {
			decoded, err := Bind[Req](c)
			switch {
			case err == nil:
				req = decoded
			case errors.Is(err, io.EOF):
				// Empty body of unknown length: keep the zero value.
			default:
				return c.String(http.StatusBadRequest, "Invalid Request")
			}
		}
		res, err := handler(c, req)
		if err != nil {
			return err
		}
		return c.JSON(http.StatusOK, res)
	}
}
