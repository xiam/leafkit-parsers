package goparser_test

import (
	"go/build"
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	parsers "github.com/xiam/leafkit-parsers"
	goparser "github.com/xiam/leafkit-parsers/go"
)

// referencePackages is the fixed list of standard library packages whose
// .go files the reference comparison scans, with the files of this
// repository. Testdata directories are not included.
var referencePackages = []string{
	"bufio", "bytes", "encoding/json", "fmt", "go/ast", "go/parser", "go/scanner",
	"go/token", "io", "math", "math/big", "net/http", "os", "regexp/syntax", "runtime",
	"sort", "strconv", "strings", "text/template/parse", "time", "unicode", "unicode/utf8",
}

// refToken is a token that go/scanner reports, with its physical span.
type refToken struct {
	kind       string
	start, end int
}

// reference scans src with go/scanner in its comment-reporting mode. It
// leaves out the semicolons that go/scanner inserts, whose literal is "\n",
// and keeps explicit ones, whose literal is ";". It returns the number of
// errors go/scanner reported.
func reference(src []byte) ([]refToken, int) {
	fset := token.NewFileSet()
	file := fset.AddFile("input.go", -1, len(src))
	var s scanner.Scanner
	s.Init(file, src, nil, scanner.ScanComments)
	var tokens []refToken
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return tokens, s.ErrorCount
		}
		if tok == token.SEMICOLON && lit == "\n" {
			continue
		}
		start := file.Offset(pos)
		tokens = append(tokens, refToken{kind: referenceKind(tok, lit), start: start, end: physicalEnd(src, start, tok, lit)})
	}
}

func referenceKind(tok token.Token, lit string) string {
	switch {
	case tok == token.IDENT:
		return goparser.IdentifierKind
	case tok.IsKeyword(), tok.IsOperator():
		return "go:" + tok.String()
	}
	switch tok {
	case token.INT:
		return goparser.IntKind
	case token.FLOAT:
		return goparser.FloatKind
	case token.IMAG:
		return goparser.ImaginaryKind
	case token.CHAR:
		return goparser.RuneKind
	case token.STRING:
		if lit[0] == '`' {
			return goparser.RawStringKind
		}
		return goparser.StringKind
	case token.COMMENT:
		if lit[1] == '/' {
			return goparser.LineCommentKind
		}
		return goparser.GeneralCommentKind
	case token.ILLEGAL:
		return goparser.IllegalKind
	}
	return "unknown:" + tok.String()
}

// physicalEnd returns the offset in src where the token ends. go/scanner
// gives no end offset, and the literal of a raw string or a comment has its
// carriage returns removed, so start+len(lit) is not the end in general: the
// end is found by matching the literal against the source bytes.
func physicalEnd(src []byte, start int, tok token.Token, lit string) int {
	switch {
	case tok == token.COMMENT || tok == token.STRING && lit[0] == '`':
		i := start
		for j := 0; j < len(lit); i++ {
			if src[i] == lit[j] {
				j++
			} else if src[i] != '\r' {
				panic("go/scanner literal does not match the source")
			}
		}
		if tok == token.COMMENT && lit[1] == '/' {
			// A line comment keeps its trailing carriage returns in the
			// source; go/scanner removes them from the literal.
			for i < len(src) && src[i] == '\r' {
				i++
			}
		}
		return i
	case tok == token.ILLEGAL:
		_, size := utf8.DecodeRune(src[start:])
		return start + size
	case lit != "" && tok != token.SEMICOLON:
		return start + len(lit)
	default:
		return start + len(tok.String())
	}
}

// compare fails the test at the first token where the parser and go/scanner
// differ. Spaces and the BOM at offset 0 have no go/scanner token. It also
// checks that the parser's tokens cover src. With clean set, it fails when
// either scanner reports a diagnostic.
func compare(t *testing.T, name string, src []byte, clean bool) {
	t.Helper()
	result, err := parsers.Collect(parsers.ParseText(newTokens(t), src))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var got []parsers.Token
	next := int64(0)
	for _, token := range result.Tokens {
		if token.Start != next {
			t.Fatalf("%s: token at %d, want %d", name, token.Start, next)
		}
		next = token.End
		if token.Kind != goparser.SpaceKind && token.Kind != goparser.BOMKind {
			got = append(got, token)
		}
	}
	if next != int64(len(src)) {
		t.Fatalf("%s: tokens cover %d of %d bytes", name, next, len(src))
	}
	want, errors := reference(src)
	if clean && (errors != 0 || len(result.Diagnostics) != 0) {
		t.Fatalf("%s: go/scanner reported %d errors and the parser %d diagnostics, want none: %+v", name, errors, len(result.Diagnostics), result.Diagnostics)
	}
	for i := 0; i < max(len(got), len(want)); i++ {
		var g, w string
		if i < len(got) {
			g = describe(src, got[i].Kind, int(got[i].Start), int(got[i].End))
		}
		if i < len(want) {
			w = describe(src, want[i].kind, want[i].start, want[i].end)
		}
		if g != w {
			t.Fatalf("%s: token %d differs\n parser:     %s\n go/scanner: %s", name, i, g, w)
		}
	}
}

func describe(src []byte, kind string, start, end int) string {
	text := string(src[start:end])
	if len(text) > 40 {
		text = text[:40] + "..."
	}
	return kind + " [" + strconv.Itoa(start) + "," + strconv.Itoa(end) + ") " + strings.ReplaceAll(strings.ReplaceAll(text, "\n", `\n`), "\r", `\r`)
}

// TestReferenceRepository compares every .go file of this repository.
func TestReferenceRepository(t *testing.T) {
	files := 0
	err := filepath.WalkDir("..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && (entry.Name() == ".git" || entry.Name() == "testdata") {
			return filepath.SkipDir
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		compare(t, path, src, true)
		files++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("compared %d files of this repository with go/scanner of %s", files, runtime.Version())
}

// TestReferenceGOROOT compares the .go files of referencePackages.
func TestReferenceGOROOT(t *testing.T) {
	root := filepath.Join(build.Default.GOROOT, "src")
	files, size := 0, 0
	for _, pkg := range referencePackages {
		paths, err := filepath.Glob(filepath.Join(root, pkg, "*.go"))
		if err != nil || len(paths) == 0 {
			t.Fatalf("package %s: no .go files under %s: %v", pkg, root, err)
		}
		for _, path := range paths {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			compare(t, path, src, true)
			files++
			size += len(src)
		}
	}
	t.Logf("compared %d files (%d bytes) of %d GOROOT packages with go/scanner of %s", files, size, len(referencePackages), runtime.Version())
}

// TestReferenceCases compares inputs that the files above may not have:
// carriage returns, a BOM, explicit semicolons and malformed literals that
// go/scanner reports with an error and still ends.
func TestReferenceCases(t *testing.T) {
	clean := []string{
		"package p\r\n// line\r\n/* general\r\n\r\n */\r\nvar x = `raw\r\n\r\nstring`\r\n",
		"// trailing returns\r\r\n",
		"\xef\xbb\xbfpackage p; var a, b = 1, 2;",
		"package p\n//line foo.go:10\nvar x = 1 /*line bar.go:1:1*/ + 2\n",
		"package p\nfunc f() { x := 0x1p-2 + 1_000i + .5e+3 + 0o17 + 0b_1 + 'a' + '\\x41'; _ = x }\n",
		"package p\ntype T[P ~int] struct{}\nvar c <-chan int\nvar _ = a &^ b &^= c\n",
	}
	for i, src := range clean {
		compare(t, "clean case "+strconv.Itoa(i), []byte(src), true)
	}
	malformed := []string{
		"x := \"\\q\" + '\\400' + \"\\xZZ\" + '\\uD800'",
		"'' 'ab' 0b12 0o8 09 0x 1e 0x1.8 0b1.0 1__0 1_ 0b1p2 1.5e3x 1ei 0x.p1",
		"\"unterminated\nx 'r\ny `raw\nz",
		"/* unterminated\ncomment",
		"a @ $ ? \\ \x00 \xff \xef\xbb\xbf b",
		"\"a\\\"\n\"b\\\n",
	}
	for i, src := range malformed {
		compare(t, "malformed case "+strconv.Itoa(i), []byte(src), false)
	}
}
