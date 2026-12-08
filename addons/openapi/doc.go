// Package openapi builds an OpenAPI 3.0 specification for an amaro app from
// Go types, with no dependencies beyond the standard library and amaro.
//
// A [Generator] holds the specification in its Spec field. Routes are added
// to it explicitly, in one of three ways:
//
//   - [WrapHandler] takes a typed handler, func(*amaro.Context, *Req)
//     (*Res, error), records the operation with JSON request and response
//     schemas reflected from Req and Res, and returns an ordinary
//     amaro.Handler that decodes the JSON body and encodes the result.
//   - [WrapStream] records a text/event-stream operation and returns the
//     handler unchanged.
//   - [Generator.AddRoute] records a hand-written [Operation].
//
// Named struct types become reusable schemas under components/schemas,
// referenced with $ref; [ApplyComments] can then copy each type's Go doc
// comment into its schema description.
//
// The package does not serve the document itself. Spec is a plain struct
// that encodes to OpenAPI JSON, so serve it from any route:
//
//	gen := openapi.NewGenerator(openapi.Info{Title: "Users API", Version: "1.0.0"})
//	app.POST("/users", openapi.WrapHandler(gen, "POST", "/users", createUser))
//	app.GET("/openapi.json", func(c *amaro.Context) error {
//		return c.JSON(http.StatusOK, gen.Spec)
//	})
//
// The method and path given to the generator are recorded as is and are not
// checked against the router, so keep them in sync with the registration
// (amaro's ":id" path parameters are not rewritten to OpenAPI's "{id}").
// A Generator is not safe for concurrent use: build the specification while
// registering routes, before the server starts.
package openapi
