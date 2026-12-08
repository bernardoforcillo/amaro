package openapi

import (
	"go/doc"
	"go/parser"
	"go/token"
	"os"
	"strings"
)

// CommentParser extracts the doc comments of Go type declarations from
// source files, so they can be used as schema descriptions. It reads source
// code at run time, so the files must be present on the machine running the
// program (they usually are not inside a deployed binary's container).
type CommentParser struct {
	// TypeDocs maps a type name to its doc comment, with surrounding white
	// space trimmed. Names are unqualified, so same-named types from
	// different packages overwrite each other.
	TypeDocs map[string]string
}

// NewCommentParser returns a CommentParser with an empty TypeDocs map.
func NewCommentParser() *CommentParser {
	return &CommentParser{
		TypeDocs: make(map[string]string),
	}
}

// ParseDocs parses every .go file in the directory root, except _test.go
// files, and records the doc comment of each type declared there in
// TypeDocs, including unexported types. Subdirectories are not scanned. It
// returns the first parse error, if any.
func (cp *CommentParser) ParseDocs(root string) error {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, root, func(fi os.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, parser.ParseComments)
	if err != nil {
		return err
	}

	for _, pkg := range pkgs {
		d := doc.New(pkg, root, doc.AllDecls)
		for _, t := range d.Types {
			// t.Name is the struct name
			// t.Doc is the comment block
			cp.TypeDocs[t.Name] = strings.TrimSpace(t.Doc)
		}
	}
	return nil
}

// ApplyComments parses the Go files in the directory root with a
// [CommentParser] and sets the Description of every schema in
// gen.Spec.Components.Schemas whose name matches a type declared there to
// that type's doc comment. Call it after all routes are registered, since
// only schemas that already exist are updated. It returns any parse error,
// leaving the schemas unchanged.
func ApplyComments(gen *Generator, root string) error {
	cp := NewCommentParser()
	if err := cp.ParseDocs(root); err != nil {
		return err
	}

	for name, schema := range gen.Spec.Components.Schemas {
		if doc, ok := cp.TypeDocs[name]; ok {
			schema.Description = doc
		}
	}
	return nil
}
