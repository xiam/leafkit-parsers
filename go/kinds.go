package goparser

import (
	"sort"

	parsers "github.com/xiam/leafkit-parsers"
)

// Token kinds other than keywords and operators. A keyword's kind is "go:"
// followed by the keyword, such as "go:func". An operator's or punctuation
// token's kind is "go:" followed by its text, such as "go::=" or "go:(".
const (
	IdentifierKind     = "go:identifier"
	IntKind            = "go:int"
	FloatKind          = "go:float"
	ImaginaryKind      = "go:imaginary"
	RuneKind           = "go:rune"
	StringKind         = "go:string" // interpreted string literal
	RawStringKind      = "go:raw-string"
	LineCommentKind    = "go:line-comment"
	GeneralCommentKind = "go:general-comment"
	SpaceKind          = "go:space"
	BOMKind            = "go:bom" // a byte order mark at offset 0
	IllegalKind        = "go:illegal"
)

// keywords are the 25 keywords of the Go specification.
var keywords = []string{
	"break", "case", "chan", "const", "continue", "default", "defer", "else",
	"fallthrough", "for", "func", "go", "goto", "if", "import", "interface",
	"map", "package", "range", "return", "select", "struct", "switch", "type",
	"var",
}

// operators are the operators and punctuation of the Go specification.
var operators = []string{
	"+", "&", "+=", "&=", "&&", "==", "!=", "(", ")",
	"-", "|", "-=", "|=", "||", "<", "<=", "[", "]",
	"*", "^", "*=", "^=", "<-", ">", ">=", "{", "}",
	"/", "<<", "/=", "<<=", "++", "=", ":=", ",", ";",
	"%", ">>", "%=", ">>=", "--", "!", "...", ".", ":",
	"&^", "&^=", "~",
}

// keywordKinds maps a keyword's text to its kind.
var keywordKinds = func() map[string]string {
	kinds := make(map[string]string, len(keywords))
	for _, word := range keywords {
		kinds[word] = "go:" + word
	}
	return kinds
}()

// operatorKinds maps an operator's text to its kind.
var operatorKinds = func() map[string]string {
	kinds := make(map[string]string, len(operators))
	for _, op := range operators {
		kinds[op] = "go:" + op
	}
	return kinds
}()

// classes maps every kind to its shared class.
var classes = func() map[string]parsers.Class {
	m := map[string]parsers.Class{
		IdentifierKind:     parsers.ClassIdentifier,
		IntKind:            parsers.ClassNumber,
		FloatKind:          parsers.ClassNumber,
		ImaginaryKind:      parsers.ClassNumber,
		RuneKind:           parsers.ClassString,
		StringKind:         parsers.ClassString,
		RawStringKind:      parsers.ClassString,
		LineCommentKind:    parsers.ClassComment,
		GeneralCommentKind: parsers.ClassComment,
		SpaceKind:          parsers.ClassSpace,
		BOMKind:            parsers.ClassSpace,
		IllegalKind:        parsers.ClassOther,
	}
	for _, kind := range keywordKinds {
		m[kind] = parsers.ClassKeyword
	}
	for op, kind := range operatorKinds {
		switch op {
		case "(", "[", "{":
			m[kind] = parsers.ClassOpen
		case ")", "]", "}":
			m[kind] = parsers.ClassClose
		case ",", ";":
			m[kind] = parsers.ClassSeparator
		default:
			m[kind] = parsers.ClassOperator
		}
	}
	return m
}()

// Kinds returns every token kind of the parser, sorted.
func Kinds() []string {
	kinds := make([]string, 0, len(classes))
	for kind := range classes {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	return kinds
}

// Class returns the shared class of kind, and false for a kind that the
// parser does not produce.
func Class(kind string) (parsers.Class, bool) {
	class, ok := classes[kind]
	return class, ok
}
