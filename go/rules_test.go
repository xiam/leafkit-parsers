package goparser_test

import (
	"go/parser"
	gotoken "go/token"
	"strconv"
	"testing"
)

// TestRulesGenImportsOnlyByteScan enforces that Prosa-generated rules_gen.go
// stays pure ByteScan (plus stdlib unicode for \p{L}/\p{Nd} identifier classes)
// with zero LeafKit imports.
func TestRulesGenImportsOnlyByteScan(t *testing.T) {
	fset := gotoken.NewFileSet()
	file, err := parser.ParseFile(fset, "rules_gen.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("parse rules_gen.go: %v", err)
	}
	allowed := map[string]bool{
		"github.com/xiam/bytescan":            true,
		"github.com/xiam/bytescan/rules/core": true,
		"unicode":                             true,
	}
	if len(file.Imports) == 0 {
		t.Fatal("rules_gen.go has no imports")
	}
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			t.Fatalf("unquote import %q: %v", imp.Path.Value, err)
		}
		if !allowed[path] {
			t.Errorf("rules_gen.go imports %q; only bytescan, bytescan/rules/core, and unicode are allowed", path)
		}
	}
}
