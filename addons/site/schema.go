package site

import _ "embed"

//go:embed schema/site-manifest.v2.schema.json
var schema []byte

// Schema returns the JSON Schema (draft 2020-12) of site-manifest.json v2.
// The returned slice is a copy and may be modified by the caller.
func Schema() []byte {
	return append([]byte(nil), schema...)
}
