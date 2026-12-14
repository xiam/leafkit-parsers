package goparser_test

import (
	"fmt"
	"strings"
	"testing"

	parsers "github.com/xiam/leafkit-parsers"
	goparser "github.com/xiam/leafkit-parsers/go"
)

// lex returns each token of src as "text=kind", spaces left out, and the
// diagnostics as "code@start:end".
func lex(t *testing.T, src string) (tokens, diags []string) {
	t.Helper()
	result, err := parsers.Collect(parsers.ParseText(newTokens(t), []byte(src)))
	if err != nil {
		t.Fatalf("%q: %v", src, err)
	}
	for _, token := range result.Tokens {
		if token.Kind != goparser.SpaceKind {
			tokens = append(tokens, src[token.Start:token.End]+"="+token.Kind)
		}
	}
	for _, d := range result.Diagnostics {
		diags = append(diags, fmt.Sprintf("%s@%d:%d", d.Code, d.Start, d.End))
	}
	return tokens, diags
}

func equal(a, b []string) bool {
	return strings.Join(a, "\x00") == strings.Join(b, "\x00") && len(a) == len(b)
}

type lexCase struct {
	src    string
	tokens []string
	diags  []string
}

func runCases(t *testing.T, cases []lexCase) {
	t.Helper()
	for _, c := range cases {
		tokens, diags := lex(t, c.src)
		if !equal(tokens, c.tokens) {
			t.Errorf("%q: tokens\n got: %q\nwant: %q", c.src, tokens, c.tokens)
		}
		if !equal(diags, c.diags) {
			t.Errorf("%q: diagnostics\n got: %q\nwant: %q", c.src, diags, c.diags)
		}
	}
}

func TestIdentifiersAndKeywords(t *testing.T) {
	runCases(t, []lexCase{
		{src: "a _x ThisVariableIsExported αβ x9 x٣", tokens: []string{"a=go:identifier", "_x=go:identifier", "ThisVariableIsExported=go:identifier", "αβ=go:identifier", "x9=go:identifier", "x٣=go:identifier"}},
		{src: "breaks funcs gofmt", tokens: []string{"breaks=go:identifier", "funcs=go:identifier", "gofmt=go:identifier"}},
	})
	words := "break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var"
	var want []string
	for _, word := range strings.Fields(words) {
		want = append(want, word+"=go:"+word)
	}
	runCases(t, []lexCase{{src: words, tokens: want}})
}

func TestOperators(t *testing.T) {
	ops := "+ & += &= && == != ( ) - | -= |= || < <= [ ] * ^ *= ^= <- > >= { } / << /= <<= ++ = := , ; % >> %= >>= -- ! ... . : &^ &^= ~"
	var want []string
	for _, op := range strings.Fields(ops) {
		want = append(want, op+"=go:"+op)
	}
	runCases(t, []lexCase{
		{src: ops, tokens: want},
		// Longest match, and ".." is two periods.
		{src: "a&^=b<<=c...d..e<-f&&^g", tokens: []string{
			"a=go:identifier", "&^==go:&^=", "b=go:identifier", "<<==go:<<=", "c=go:identifier", "...=go:...", "d=go:identifier",
			".=go:.", ".=go:.", "e=go:identifier", "<-=go:<-", "f=go:identifier", "&&=go:&&", "^=go:^", "g=go:identifier",
		}},
	})
}

func TestClasses(t *testing.T) {
	src := "func f(a, b) { x[0] = \"s\"; y := 'r' + 1.5 // c\n}"
	result, err := parsers.Collect(parsers.ParseText(newTokens(t), []byte(src)))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, token := range result.Tokens {
		got = append(got, src[token.Start:token.End]+"="+string(token.Class))
	}
	want := []string{
		"func=keyword", " =space", "f=identifier", "(=open", "a=identifier", ",=separator", " =space", "b=identifier", ")=close",
		" =space", "{=open", " =space", "x=identifier", "[=open", "0=number", "]=close", " =space", "==operator", " =space",
		"\"s\"=string", ";=separator", " =space", "y=identifier", " =space", ":==operator", " =space", "'r'=string", " =space",
		"+=operator", " =space", "1.5=number", " =space", "// c=comment", "\n=space", "}=close",
	}
	if !equal(got, want) {
		t.Errorf("classes\n got: %q\nwant: %q", got, want)
	}
}

// TestNumbers covers every integer, floating-point and imaginary literal
// example of the Go specification.
func TestNumbers(t *testing.T) {
	ints := "42 4_2 0600 0_600 0o600 0O600 0xBadFace 0xBad_Face 0x_67_7a_2f_cc_40_c6 170141183460469231731687303715884105727 170_141183_460469_231731_687303_715884_105727 0b1011 0B_1 0"
	floats := "0. 72.40 072.40 2.71828 1.e+0 6.67428e-11 1E6 .25 .12345E+5 1_5. 0.15e+0_2 0x1p-2 0x2.p10 0x1.Fp+0 0X.8p-0 0X_1FFFP-16 0x15e-2 08.5"
	imags := "0i 0123i 0o123i 0xabci 0.i 2.71828i 1.e+0i 6.67428e-11i 1E6i .25i .12345E+5i 0x1p-2i 0b101i 0789i"
	var want []string
	for _, n := range strings.Fields(ints) {
		want = append(want, n+"=go:int")
	}
	for _, n := range strings.Fields(floats) {
		want = append(want, n+"=go:float")
	}
	// 0x15e-2 is the integer 0x15e, minus, 2.
	for i, w := range want {
		if w == "0x15e-2=go:float" {
			want = append(want[:i], append([]string{"0x15e=go:int", "-=go:-", "2=go:int"}, want[i+1:]...)...)
			break
		}
	}
	for _, n := range strings.Fields(imags) {
		want = append(want, n+"=go:imaginary")
	}
	runCases(t, []lexCase{{src: ints + " " + floats + " " + imags, tokens: want}})
}

func TestNumberDiagnostics(t *testing.T) {
	runCases(t, []lexCase{
		// The specification's invalid examples.
		{src: "_42", tokens: []string{"_42=go:identifier"}},
		{src: "42_", tokens: []string{"42_=go:int"}, diags: []string{"go:invalid-separator@2:3"}},
		{src: "4__2", tokens: []string{"4__2=go:int"}, diags: []string{"go:invalid-separator@2:3"}},
		{src: "0_xBadFace", tokens: []string{"0_=go:int", "xBadFace=go:identifier"}, diags: []string{"go:invalid-separator@1:2"}},
		{src: "1_.5", tokens: []string{"1_.5=go:float"}, diags: []string{"go:invalid-separator@1:2"}},
		{src: "1._5", tokens: []string{"1._5=go:float"}, diags: []string{"go:invalid-separator@2:3"}},
		{src: "1.5_e1", tokens: []string{"1.5_e1=go:float"}, diags: []string{"go:invalid-separator@3:4"}},
		{src: "1.5e_1", tokens: []string{"1.5e_1=go:float"}, diags: []string{"go:invalid-separator@4:5"}},
		{src: "1.5e1_", tokens: []string{"1.5e1_=go:float"}, diags: []string{"go:invalid-separator@5:6"}},
		{src: "0x1.5e-2", tokens: []string{"0x1.5e=go:float", "-=go:-", "2=go:int"}, diags: []string{"go:invalid-exponent@0:6"}},
		{src: "0x.p1", tokens: []string{"0x.p1=go:float"}, diags: []string{"go:missing-digits@0:5"}},
		{src: "1p-2", tokens: []string{"1p-2=go:float"}, diags: []string{"go:invalid-exponent@1:2"}},
		{src: "0x_1FFFp-16", tokens: []string{"0x_1FFFp-16=go:float"}},
		// Digits outside the base, and missing digits.
		{src: "0b12 0o78 09 0b", tokens: []string{"0b12=go:int", "0o78=go:int", "09=go:int", "0b=go:int"}, diags: []string{"go:invalid-digit@3:4", "go:invalid-digit@8:9", "go:invalid-digit@11:12", "go:missing-digits@13:15"}},
		{src: "0b12i", tokens: []string{"0b12i=go:imaginary"}, diags: []string{"go:invalid-digit@3:4"}},
		{src: "0b1.0 0o1e2", tokens: []string{"0b1.0=go:float", "0o1e2=go:float"}, diags: []string{"go:invalid-radix-point@3:4", "go:invalid-exponent@9:10"}},
		{src: "1e 1e+ 1ei", tokens: []string{"1e=go:float", "1e+=go:float", "1ei=go:imaginary"}, diags: []string{"go:missing-digits@0:2", "go:missing-digits@3:6", "go:missing-digits@7:10"}},
		// A malformed number ends where go/scanner ends it, and the scan
		// continues.
		{src: "0x1g 1.5.5 1ii", tokens: []string{"0x1=go:int", "g=go:identifier", "1.5=go:float", ".5=go:float", "1i=go:imaginary", "i=go:identifier"}},
	})
}

func TestRunesAndStrings(t *testing.T) {
	runCases(t, []lexCase{
		{src: `'a' 'ä' '本' '\t' '\000' '\007' '\377' '\x07' '\xff' '\u12e4' '\U00101234' '\'' '\\'`, tokens: []string{
			`'a'=go:rune`, `'ä'=go:rune`, `'本'=go:rune`, `'\t'=go:rune`, `'\000'=go:rune`, `'\007'=go:rune`, `'\377'=go:rune`,
			`'\x07'=go:rune`, `'\xff'=go:rune`, `'\u12e4'=go:rune`, `'\U00101234'=go:rune`, `'\''=go:rune`, `'\\'=go:rune`,
		}},
		{src: "`abc` `\\n\n\\n` \"\\n\" \"\\\"\" \"Hello, world!\\n\" \"日本語\" \"\\u65e5本\\U00008a9e\" \"\\xff\\u00FF\"", tokens: []string{
			"`abc`=go:raw-string", "`\\n\n\\n`=go:raw-string", `"\n"=go:string`, `"\""=go:string`, `"Hello, world!\n"=go:string`,
			`"日本語"=go:string`, `"\u65e5本\U00008a9e"=go:string`, `"\xff\u00FF"=go:string`,
		}},
		// The specification's invalid examples, each closed.
		{src: `'aa' '\k' '\xa' '\0' '\400' '\uDFFF' '\U00110000'`, tokens: []string{
			`'aa'=go:rune`, `'\k'=go:rune`, `'\xa'=go:rune`, `'\0'=go:rune`, `'\400'=go:rune`, `'\uDFFF'=go:rune`, `'\U00110000'=go:rune`,
		}, diags: []string{
			"go:invalid-rune-literal@0:4", "go:invalid-escape@6:7", "go:invalid-escape@11:14", "go:invalid-escape@17:19",
			"go:invalid-escape@22:26", "go:invalid-escape@29:35", "go:invalid-escape@38:48",
		}},
		{src: `"\uD800" "\U00110000" "\'"`, tokens: []string{`"\uD800"=go:string`, `"\U00110000"=go:string`, `"\'"=go:string`},
			diags: []string{"go:invalid-escape@1:7", "go:invalid-escape@10:20", "go:invalid-escape@23:24"}},
		// Eight-digit escapes are checked as unsigned 32-bit values.
		{src: `"\U0010FFFF" "\U00110000" "\U80000000" "\UFFFFFFFF" '\U80000000' '\UFFFFFFFF'`, tokens: []string{
			`"\U0010FFFF"=go:string`, `"\U00110000"=go:string`, `"\U80000000"=go:string`, `"\UFFFFFFFF"=go:string`, `'\U80000000'=go:rune`, `'\UFFFFFFFF'=go:rune`,
		}, diags: []string{"go:invalid-escape@14:24", "go:invalid-escape@27:37", "go:invalid-escape@40:50", "go:invalid-escape@53:63", "go:invalid-escape@66:76"}},
		{src: `'' "a" ''`, tokens: []string{`''=go:rune`, `"a"=go:string`, `''=go:rune`}, diags: []string{"go:invalid-rune-literal@0:2", "go:invalid-rune-literal@7:9"}},
	})
}

func TestUnterminated(t *testing.T) {
	runCases(t, []lexCase{
		// An interpreted string or a rune ends at the end of its line.
		{src: "\"abc\nx", tokens: []string{`"abc=go:string`, "x=go:identifier"}, diags: []string{"go:unterminated-string@0:4"}},
		{src: "'a\nx", tokens: []string{`'a=go:rune`, "x=go:identifier"}, diags: []string{"go:unterminated-rune@0:2"}},
		{src: "\"abc\\\nx", tokens: []string{`"abc\=go:string`, "x=go:identifier"}, diags: []string{"go:unterminated-string@0:5", "go:invalid-escape@4:5"}},
		{src: "\"a\\\"", tokens: []string{`"a\"=go:string`}, diags: []string{"go:unterminated-string@0:4"}},
		{src: "\"", tokens: []string{`"=go:string`}, diags: []string{"go:unterminated-string@0:1"}},
		// A raw string or a general comment runs to the end of the input.
		{src: "`abc\n\"x\" /* y", tokens: []string{"`abc\n\"x\" /* y=go:raw-string"}, diags: []string{"go:unterminated-raw-string@0:13"}},
		{src: "/* abc\n\"x\" `y", tokens: []string{"/* abc\n\"x\" `y=go:general-comment"}, diags: []string{"go:unterminated-comment@0:13"}},
		{src: "/*/ x", tokens: []string{"/*/ x=go:general-comment"}, diags: []string{"go:unterminated-comment@0:5"}},
		{src: "/**", tokens: []string{"/**=go:general-comment"}, diags: []string{"go:unterminated-comment@0:3"}},
		{src: "/**/x/***/", tokens: []string{"/**/=go:general-comment", "x=go:identifier", "/***/=go:general-comment"}},
	})
}

func TestNestedAndAdjacent(t *testing.T) {
	runCases(t, []lexCase{
		// A quote inside a comment is comment.
		{src: "// \"x' `y\nz", tokens: []string{"// \"x' `y=go:line-comment", "z=go:identifier"}},
		{src: "/* \"x\n' `y */z", tokens: []string{"/* \"x\n' `y */=go:general-comment", "z=go:identifier"}},
		// A comment marker inside a string is string.
		{src: "\"// x /* y\" `/* z` '/'", tokens: []string{"\"// x /* y\"=go:string", "`/* z`=go:raw-string", "'/'=go:rune"}},
		// Comments end at the first end marker and do not nest.
		{src: "/* a /* b */ c */", tokens: []string{"/* a /* b */=go:general-comment", "c=go:identifier", "*=go:*", "/=go:/"}},
		// Adjacent tokens with no space between them.
		{src: "a//b\n/*c*/\"d\"`e`'f'1.5i", tokens: []string{"a=go:identifier", "//b=go:line-comment", "/*c*/=go:general-comment", "\"d\"=go:string", "`e`=go:raw-string", "'f'=go:rune", "1.5i=go:imaginary"}},
		{src: "x/y/=z", tokens: []string{"x=go:identifier", "/=go:/", "y=go:identifier", "/==go:/=", "z=go:identifier"}},
	})
}

func TestIllegalBytes(t *testing.T) {
	runCases(t, []lexCase{
		{src: "a\x00b\xff@\xef\xbb\xbf€", tokens: []string{"a=go:identifier", "\x00=go:illegal", "b=go:identifier", "\xff=go:illegal", "@=go:illegal", "\xef\xbb\xbf=go:illegal", "€=go:illegal"},
			diags: []string{"go:nul@1:2", "go:invalid-utf8@3:4", "go:illegal-character@4:5", "go:misplaced-bom@5:8", "go:illegal-character@8:11"}},
		// Inside a literal or a comment the bytes stay part of the token.
		{src: "\"\x00\xff\" // \xef\xbb\xbf", tokens: []string{"\"\x00\xff\"=go:string", "// \xef\xbb\xbf=go:line-comment"},
			diags: []string{"go:nul@1:2", "go:invalid-utf8@2:3", "go:misplaced-bom@8:11"}},
		{src: "\xe2\x82", tokens: []string{"\xe2=go:illegal", "\x82=go:illegal"}, diags: []string{"go:invalid-utf8@0:1", "go:invalid-utf8@1:2"}},
	})
}

func TestBOM(t *testing.T) {
	runCases(t, []lexCase{
		{src: "\xef\xbb\xbfpackage p", tokens: []string{"\xef\xbb\xbf=go:bom", "package=go:package", "p=go:identifier"}},
		{src: "\xef\xbb\xbf\xef\xbb\xbf", tokens: []string{"\xef\xbb\xbf=go:bom", "\xef\xbb\xbf=go:illegal"}, diags: []string{"go:misplaced-bom@3:6"}},
	})
	result, err := parsers.Collect(parsers.ParseText(newTokens(t), []byte("\xef\xbb\xbfx")))
	if err != nil || result.Tokens[0].Class != parsers.ClassSpace {
		t.Fatalf("BOM token %+v, %v; want class space", result.Tokens, err)
	}
}

// TestNoSemicolonInsertion checks that the tokens hold only the bytes of the
// input: a line break after an identifier stays space.
func TestNoSemicolonInsertion(t *testing.T) {
	runCases(t, []lexCase{
		{src: "x\ny;\nreturn\n}", tokens: []string{"x=go:identifier", "y=go:identifier", ";=go:;", "return=go:return", "}=go:}"}},
	})
}

func TestCRLF(t *testing.T) {
	runCases(t, []lexCase{
		{src: "// a\r\n/* b\r\n */`c\r\n`", tokens: []string{"// a\r=go:line-comment", "/* b\r\n */=go:general-comment", "`c\r\n`=go:raw-string"}},
	})
}
