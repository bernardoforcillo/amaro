package site

import _ "embed"

//go:embed schema/site-manifest.v2.schema.json
var schema []byte

// Schema returns the JSON Schema (draft 2020-12) of site-manifest.json v2.
// It is the contract for producers: at least as strict as [Manifest.Validate],
// never looser. It also requires fields the server could do without, such as a
// route's index, which Validate cannot tell from false and whose absence would
// silently mean noindex.
// The returned slice is a copy and may be modified by the caller.
func Schema() []byte {
	return append([]byte(nil), schema...)
}
