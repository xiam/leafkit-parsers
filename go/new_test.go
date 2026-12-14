package goparser_test

import (
	"errors"
	"testing"

	parsers "github.com/xiam/leafkit-parsers"
	goparser "github.com/xiam/leafkit-parsers/go"
	"github.com/xiam/leafkit-parsers/parsertest"
)

// wellFormedGo are complete Go files.
var wellFormedGo = []string{
	"package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hello, world\")\n}\n",
	"package p\r\n\r\n// Doc.\r\nvar x = `raw\r\nstring` /* c\r\n */\r\n",
	"\xef\xbb\xbfpackage p\n\nconst (\n\ta = 0x1p-2\n\tb = 1_000i\n\tc = '\\u00e9'\n\td = .5e+3\n)\n",
	"package p\n\ntype T[P ~int | ~string] struct{ f <-chan P }\n\nfunc (t *T[P]) m(xs ...P) { x := xs[0]; _ = x &^ 1 }\n",
}

// malformedGo covers each malformed-input case of the contract.
var malformedGo = []string{
	"",
	"package p\nvar s = \"unterminated\nvar r = 'x\n",
	"package p\nvar s = `unterminated raw",
	"package p\n/* unterminated comment",
	"x := \"\\q\" + '\\400' + \"\\xZZ\" + '\\uD800'",
	"'' 'ab' 0b12 0o8 09 0x 1e 0x1.8 0b1.0 1__0 _1 1_ 0b1p2 1.5e3x",
	"a\x00b \xff\xfe \xef\xbb\xbf @ $ ? \\ \u20ac",
	"// \x00 \xff \xef\xbb\xbf\n\"\x00\xff\"",
	"\xe2\x82",
}

func samples() [][]byte {
	var inputs [][]byte
	for _, text := range append(append([]string{}, wellFormedGo...), malformedGo...) {
		inputs = append(inputs, []byte(text))
	}
	return inputs
}

func TestNewConformance(t *testing.T) {
	parsertest.Run(t, goparser.New, parsertest.Options{
		Samples:    samples(),
		Large:      []byte("func f(a []int) (n int) { for _, v := range a { n += v * 0x1F } // sum\n\treturn n /* done */ }\nvar s = \"x\\ty\" + `raw`\n"),
		OtherKinds: []string{goparser.IllegalKind},
	})
}

func TestNewUnsupportedLevels(t *testing.T) {
	for _, level := range []parsers.Level{parsers.Recognize, parsers.Grammar, parsers.Strict} {
		parser, err := goparser.New(parsers.Config{Level: level})
		if parser != nil || !errors.Is(err, parsers.ErrUnsupportedLevel) {
			t.Errorf("New(%v) = %v, %v; want ErrUnsupportedLevel", level, parser, err)
		}
	}
}

func TestKindsHaveClasses(t *testing.T) {
	kinds := goparser.Kinds()
	// 12 named kinds, 25 keywords and 48 operators and punctuation tokens.
	if len(kinds) != 12+25+48 {
		t.Errorf("%d kinds, want %d", len(kinds), 12+25+48)
	}
	for _, kind := range kinds {
		class, ok := goparser.Class(kind)
		if !ok || !class.Valid() {
			t.Errorf("kind %q has class %q", kind, class)
		}
	}
}

func TestNewTokenTooLarge(t *testing.T) {
	parser := newTokens(t)
	input := parsertest.Fill(goparser.MaxRetainedBytes+1, "`", "x", "")
	if _, err := parsers.Collect(parsers.ParseText(parser, input)); !errors.Is(err, parsers.ErrTokenTooLarge) {
		t.Fatalf("got %v, want ErrTokenTooLarge", err)
	}
	// Four tokens of MaxTokenBytes in a row fit in the retained input.
	var four []byte
	for range 4 {
		four = append(four, parsertest.Fill(goparser.MaxTokenBytes, "/*", "x", "*/")...)
	}
	if _, err := parsers.Collect(parsers.ParseText(parser, four)); err != nil {
		t.Fatalf("four tokens of MaxTokenBytes failed: %v", err)
	}
}

func FuzzNewTokens(f *testing.F) {
	parsertest.Fuzz(f, goparser.New, samples())
}

func newTokens(tb testing.TB) parsers.Parser {
	tb.Helper()
	parser, err := goparser.New(parsers.Config{Level: parsers.Tokens})
	if err != nil {
		tb.Fatal(err)
	}
	return parser
}
