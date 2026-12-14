package leafkitparsers_test

import (
	"github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

// Compile against the editing API required by the dialect packages.
var (
	_ func(string, parser.EditBinding[tree.Node]) (*parser.EditSession[tree.Node], error)     = parser.OpenEdit[tree.Node]
	_ func(*parser.EditSession[tree.Node]) parser.EditResult[tree.Node]                       = (*parser.EditSession[tree.Node]).Current
	_ func(*parser.EditSession[tree.Node], parser.Edit) (parser.EditResult[tree.Node], error) = (*parser.EditSession[tree.Node]).Apply
)
