package openapi

import (
	"reflect"
	"strings"
	"time"
)

// Generator builds an OpenAPI document as routes and types are added to it.
// It is not safe for concurrent use; build the document during start-up.
type Generator struct {
	// Spec is the document being built. It encodes directly to OpenAPI
	// JSON, so a handler can serve it with c.JSON; it may also be edited
	// by hand, for example to add Servers or SecuritySchemes.
	Spec *OpenAPI
}

// NewGenerator returns a Generator whose document declares OpenAPI version
// "3.0.0", uses info as its info object, and starts with no paths and an
// empty components/schemas map.
func NewGenerator(info Info) *Generator {
	return &Generator{
		Spec: &OpenAPI{
			OpenAPI: "3.0.0",
			Info:    info,
			Paths:   make(Paths),
			Components: &Components{
				Schemas: make(map[string]*Schema),
			},
		},
	}
}

// AddRoute records op as the operation for method (case-insensitive) on
// path, creating the path item if needed and replacing any operation already
// recorded for that method and path. Supported methods are GET, POST, PUT,
// DELETE, PATCH, OPTIONS and HEAD; any other method, TRACE included, is
// silently ignored. path is stored verbatim, so write path parameters in
// OpenAPI form ("/users/{id}").
func (g *Generator) AddRoute(method, path string, op Operation) {
	if g.Spec.Paths[path] == nil {
		g.Spec.Paths[path] = &PathItem{}
	}
	item := g.Spec.Paths[path]
	method = strings.ToUpper(method)
	switch method {
	case "GET":
		item.Get = &op
	case "POST":
		item.Post = &op
	case "PUT":
		item.Put = &op
	case "DELETE":
		item.Delete = &op
	case "PATCH":
		item.Patch = &op
	case "OPTIONS":
		item.Options = &op
	case "HEAD":
		item.Head = &op
	}
}

// GenerateSchema returns the schema for the dynamic type of v, found by
// reflection; pointers are dereferenced. Strings, integers, floats and bools
// map to "string", "integer", "number" and "boolean"; []byte to a "binary"
// string; time.Time to a "date-time" string; other slices and arrays to
// "array" with an items schema; maps to a plain "object"; and any other kind
// falls back to "string".
//
// A named struct type is registered once under components/schemas by its
// unqualified type name, and a $ref to it is returned; an anonymous struct is
// returned inline. A struct's properties are its exported fields, named by
// the first part of their json tag (fields tagged "-" are skipped) or else by
// the field name; tag options such as omitempty are ignored and no field is
// marked required. Two types with the same name in different packages share
// one schema entry, the first one registered.
//
// A nil v (for example the zero value of an interface type such as any) has
// no type to reflect, so GenerateSchema(nil) returns an empty schema, which
// accepts any value.
func (g *Generator) GenerateSchema(v interface{}) *Schema {
	t := reflect.TypeOf(v)
	return g.generateSchemaType(t)
}

func (g *Generator) generateSchemaType(t reflect.Type) *Schema {
	if t == nil {
		return &Schema{}
	}
	if t.Kind() == reflect.Ptr {
		t = t.Elem() // Dereference pointer
	}

	switch t.Kind() {
	case reflect.String:
		return &Schema{Type: "string"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return &Schema{Type: "integer"}
	case reflect.Float32, reflect.Float64:
		return &Schema{Type: "number"}
	case reflect.Bool:
		return &Schema{Type: "boolean"}
	case reflect.Slice, reflect.Array:
		// Special case for byte slice -> string/binary
		if t.Elem().Kind() == reflect.Uint8 {
			return &Schema{Type: "string", Format: "binary"}
		}
		return &Schema{
			Type:  "array",
			Items: g.generateSchemaType(t.Elem()),
		}
	case reflect.Map:
		return &Schema{
			Type: "object",
			// AdditionalProperties? For now simple object
		}
	case reflect.Struct:
		// Check for time.Time
		if t == reflect.TypeOf(time.Time{}) {
			return &Schema{Type: "string", Format: "date-time"}
		}

		name := t.Name()
		// If unnamed struct, generate inline
		if name == "" {
			return g.generateStructSchema(t)
		}

		// Register in Components if not exists
		if _, ok := g.Spec.Components.Schemas[name]; !ok {
			// Placeholder to prevent infinite recursion
			g.Spec.Components.Schemas[name] = &Schema{}
			schema := g.generateStructSchema(t)
			g.Spec.Components.Schemas[name] = schema
		}
		return &Schema{Ref: "#/components/schemas/" + name}

	default:
		return &Schema{Type: "string"} // Fallback
	}
}

func (g *Generator) generateStructSchema(t reflect.Type) *Schema {
	schema := &Schema{
		Type:       "object",
		Properties: make(map[string]*Schema),
	}

	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		// Ignore unexported fields
		if field.PkgPath != "" {
			continue
		}

		jsonTag := field.Tag.Get("json")
		if jsonTag == "-" {
			continue
		}
		name := field.Name
		if jsonTag != "" {
			parts := strings.Split(jsonTag, ",")
			name = parts[0]
		}

		schema.Properties[name] = g.generateSchemaType(field.Type)
	}
	return schema
}
