package site

import _ "embed"

//go:embed schema/site-manifest.v2.schema.json
var schema []byte

// Schema returns the JSON Schema (draft 2020-12) of site-manifest.json v2.
// Its "required" lists only the fields [Manifest.Validate] rejects when
// missing, so the schema never refuses a manifest for a field the server does
// without.
// The returned slice is a copy and may be modified by the caller.
func Schema() []byte {
	return append([]byte(nil), schema...)
}
