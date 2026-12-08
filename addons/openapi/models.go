package openapi

// OpenAPI represents the root document of the OpenAPI v3 specification.
// Its JSON encoding is a valid OpenAPI document.
type OpenAPI struct {
	// OpenAPI is the version of the OpenAPI Specification the document
	// uses ("openapi"); NewGenerator sets "3.0.0".
	OpenAPI string `json:"openapi"`
	// Info is the API metadata ("info").
	Info Info `json:"info"`
	// Servers lists the base URLs serving the API ("servers"). When empty,
	// tools assume the URL the document was loaded from.
	Servers []Server `json:"servers,omitempty"`
	// Paths maps each relative path to its operations ("paths").
	Paths Paths `json:"paths"`
	// Components holds reusable schemas and security schemes
	// ("components").
	Components *Components `json:"components,omitempty"`
}

// Info is the OpenAPI Info object: metadata about the API.
type Info struct {
	// Title is the name of the API (required).
	Title string `json:"title"`
	// Description is a longer description of the API; CommonMark is
	// allowed.
	Description string `json:"description,omitempty"`
	// Version is the version of the API document, such as "1.0.0"
	// (required; not the OpenAPI version).
	Version string `json:"version"`
}

// Server is the OpenAPI Server object: a base URL where the API is served.
type Server struct {
	// URL is the server's base URL, absolute or relative to the document's
	// location, such as "https://api.example.com/v1".
	URL string `json:"url"`
	// Description describes the server, such as "Production".
	Description string `json:"description,omitempty"`
}

// Paths is the OpenAPI Paths object. Keys are paths relative to a server
// URL, beginning with "/" and using "{name}" for path parameters.
type Paths map[string]*PathItem

// PathItem is the OpenAPI Path Item object: the operations available on one
// path, at most one per HTTP method. A nil operation is omitted.
type PathItem struct {
	// Summary is a short summary that applies to all operations on the
	// path.
	Summary string `json:"summary,omitempty"`
	// Description is a longer description that applies to all operations
	// on the path.
	Description string `json:"description,omitempty"`
	// Get is the GET operation on the path.
	Get *Operation `json:"get,omitempty"`
	// Put is the PUT operation on the path.
	Put *Operation `json:"put,omitempty"`
	// Post is the POST operation on the path.
	Post *Operation `json:"post,omitempty"`
	// Delete is the DELETE operation on the path.
	Delete *Operation `json:"delete,omitempty"`
	// Options is the OPTIONS operation on the path.
	Options *Operation `json:"options,omitempty"`
	// Head is the HEAD operation on the path.
	Head *Operation `json:"head,omitempty"`
	// Patch is the PATCH operation on the path.
	Patch *Operation `json:"patch,omitempty"`
	// Trace is the TRACE operation on the path. Generator.AddRoute never
	// sets it; assign it directly if needed.
	Trace *Operation `json:"trace,omitempty"`
}

// Operation is the OpenAPI Operation object: a single API operation on a
// path.
type Operation struct {
	// Tags group the operation in documentation tools.
	Tags []string `json:"tags,omitempty"`
	// Summary is a short summary of what the operation does. WrapHandler
	// and WrapStream set it to the route path.
	Summary string `json:"summary,omitempty"`
	// Description is a longer explanation of the operation's behaviour.
	Description string `json:"description,omitempty"`
	// OperationID is a unique identifier for the operation ("operationId"),
	// used by code generators.
	OperationID string `json:"operationId,omitempty"`
	// Parameters are the path, query, header and cookie parameters the
	// operation accepts.
	Parameters []*Parameter `json:"parameters,omitempty"`
	// RequestBody describes the request body, if the operation takes one.
	RequestBody *RequestBody `json:"requestBody,omitempty"`
	// Responses maps HTTP status codes (as strings, such as "200", or
	// "default") to the possible responses. At least one is required.
	Responses map[string]*Response `json:"responses"`
	// Security lists the security requirements that may authorize the
	// operation: each map names schemes from Components.SecuritySchemes
	// with their required scopes. Any one map satisfied is enough.
	Security []map[string][]string `json:"security,omitempty"`
}

// Parameter is the OpenAPI Parameter object: a single operation parameter,
// identified by Name and In.
type Parameter struct {
	// Name is the parameter's name; for a path parameter it matches the
	// "{name}" segment of the path.
	Name string `json:"name"`
	// In is the parameter's location: "query", "header", "path" or
	// "cookie".
	In string `json:"in"`
	// Description describes the parameter.
	Description string `json:"description,omitempty"`
	// Required reports whether the parameter must be present; it must be
	// true for path parameters.
	Required bool `json:"required,omitempty"`
	// Schema is the type of the parameter's value.
	Schema *Schema `json:"schema,omitempty"`
}

// RequestBody is the OpenAPI Request Body object.
type RequestBody struct {
	// Description describes the body.
	Description string `json:"description,omitempty"`
	// Content maps media types, such as "application/json", to the body's
	// schema for that type.
	Content map[string]*MediaType `json:"content"`
	// Required reports whether the body must be sent.
	Required bool `json:"required,omitempty"`
}

// Response is the OpenAPI Response object: one possible response of an
// operation.
type Response struct {
	// Description describes the response (required).
	Description string `json:"description"`
	// Content maps media types to the response body's schema for that
	// type. Empty for responses without a body.
	Content map[string]*MediaType `json:"content,omitempty"`
}

// MediaType is the OpenAPI Media Type object: the schema of a body in one
// media type.
type MediaType struct {
	// Schema is the type of the body.
	Schema *Schema `json:"schema,omitempty"`
}

// Components is the OpenAPI Components object: reusable definitions that
// other parts of the document reference with $ref.
type Components struct {
	// Schemas maps schema names to definitions, referenced as
	// "#/components/schemas/<name>". The Generator adds named struct types
	// here.
	Schemas map[string]*Schema `json:"schemas,omitempty"`
	// SecuritySchemes maps scheme names to definitions, referenced by name
	// from Operation.Security.
	SecuritySchemes map[string]*SecurityScheme `json:"securitySchemes,omitempty"`
}

// SecurityScheme is the OpenAPI Security Scheme object: one way of
// authenticating requests. The OAuth2 and OpenID Connect fields of the
// specification are not modelled.
type SecurityScheme struct {
	// Type is the scheme type: "apiKey", "http", "oauth2" or
	// "openIdConnect".
	Type string `json:"type"`
	// Name is the header, query or cookie parameter carrying the key, for
	// Type "apiKey".
	Name string `json:"name,omitempty"`
	// In is where the API key goes, "query", "header" or "cookie", for
	// Type "apiKey".
	In string `json:"in,omitempty"`
	// Scheme is the HTTP authorization scheme, such as "bearer" or
	// "basic", for Type "http".
	Scheme string `json:"scheme,omitempty"`
	// Bearer is a hint about how bearer tokens are formatted, such as
	// "JWT" ("bearerFormat"), for Scheme "bearer".
	Bearer string `json:"bearerFormat,omitempty"`
}

// Schema is a subset of the OpenAPI Schema object, describing a data type.
// Either Ref is set, pointing at a schema in Components, or the other fields
// describe the type inline.
type Schema struct {
	// Type is the data type: "string", "integer", "number", "boolean",
	// "array" or "object".
	Type string `json:"type,omitempty"`
	// Format refines Type, such as "date-time" or "binary" for strings.
	Format string `json:"format,omitempty"`
	// Items is the schema of the elements, for Type "array".
	Items *Schema `json:"items,omitempty"`
	// Properties maps property names to their schemas, for Type "object".
	Properties map[string]*Schema `json:"properties,omitempty"`
	// Ref references another schema ("$ref"), such as
	// "#/components/schemas/User"; the other fields are then ignored.
	Ref string `json:"$ref,omitempty"`
	// Description describes the type. ApplyComments fills it from Go doc
	// comments.
	Description string `json:"description,omitempty"`
	// Required lists the properties that must be present, for Type
	// "object". The Generator never sets it.
	Required []string `json:"required,omitempty"`
	// Enum restricts the value to one of the listed values.
	Enum []interface{} `json:"enum,omitempty"`
	// Example is a sample value, shown by documentation tools.
	Example interface{} `json:"example,omitempty"`
}
