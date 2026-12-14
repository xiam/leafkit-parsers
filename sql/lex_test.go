package sql_test

import (
	"io"
	"slices"
	"strings"
	"testing"

	scan "github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/leafkit-parsers/sql"
)

type scannedToken struct {
	kind scan.TokenType
	text string
}

func scanAll(t *testing.T, input string, extra ...sql.LexRule) []scannedToken {
	t.Helper()
	cur := cursor.NewReader(strings.NewReader(input))
	s := sql.Scanner(cur, extra...)
	var out []scannedToken
	for {
		tok, err := s.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("scanner.Next() error: %v", err)
		}
		span := tok.Span()
		out = append(out, scannedToken{
			kind: tok.Type(),
			text: input[span.Start().ByteOffset():span.End().ByteOffset()],
		})
	}
}

func TestScannerProsaStaticTokens(t *testing.T) {
	cases := []struct {
		name  string
		input string
		extra []sql.LexRule
		want  []scannedToken
	}{
		{
			name:  "whitespace and comments",
			input: " \t\r\n-- line\n/**//***//* * a *//* /* */ */--eof",
			want: []scannedToken{
				{"sql:space", " \t\r\n"},
				{"sql:comment", "-- line"},
				{"sql:space", "\n"},
				{"sql:comment", "/**/"},
				{"sql:comment", "/***/"},
				{"sql:comment", "/* * a */"},
				{"sql:comment", "/* /* */"},
				{"sql:space", " "},
				{"sql:*", "*"},
				{scan.TokenTypeUnknown, "/"},
				{"sql:comment", "--eof"},
			},
		},
		{
			name:  "unterminated block comment does not match",
			input: "/* unclosed",
			want: []scannedToken{
				{scan.TokenTypeUnknown, "/"},
				{"sql:*", "*"},
				{"sql:space", " "},
				{"sql:name", "unclosed"},
			},
		},
		{
			name:  "numbers and dot boundary",
			input: "0 42 3.14 5.",
			want: []scannedToken{
				{"sql:number", "0"},
				{"sql:space", " "},
				{"sql:number", "42"},
				{"sql:space", " "},
				{"sql:number", "3.14"},
				{"sql:space", " "},
				{"sql:number", "5"},
				{"sql:.", "."},
			},
		},
		{
			name:  "comparison punctuation and arithmetic",
			input: "<= >= <> != = < > . , * ; ( ) + -",
			extra: sql.ArithmeticOperatorRules(),
			want: []scannedToken{
				{"sql:<=", "<="},
				{"sql:space", " "},
				{"sql:>=", ">="},
				{"sql:space", " "},
				{"sql:<>", "<>"},
				{"sql:space", " "},
				{"sql:!=", "!="},
				{"sql:space", " "},
				{"sql:=", "="},
				{"sql:space", " "},
				{"sql:<", "<"},
				{"sql:space", " "},
				{"sql:>", ">"},
				{"sql:space", " "},
				{"sql:.", "."},
				{"sql:space", " "},
				{"sql:,", ","},
				{"sql:space", " "},
				{"sql:*", "*"},
				{"sql:space", " "},
				{"sql:;", ";"},
				{"sql:space", " "},
				{"sql:(", "("},
				{"sql:space", " "},
				{"sql:)", ")"},
				{"sql:space", " "},
				{"sql:+", "+"},
				{"sql:space", " "},
				{"sql:-", "-"},
			},
		},
		{
			name:  "keyword unicode fold and guard parity",
			input: "SELECT ſelect SELECTED _id1",
			want: []scannedToken{
				{"sql:SELECT", "SELECT"},
				{"sql:space", " "},
				{"sql:SELECT", "ſelect"},
				{"sql:space", " "},
				{"sql:name", "SELECTED"},
				{"sql:space", " "},
				{"sql:name", "_id1"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := scanAll(t, tc.input, tc.extra...)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("tokens mismatch:\ngot:  %#v\nwant: %#v", got, tc.want)
			}
		})
	}
}

type spannedToken struct {
	kind  scan.TokenType
	start int
	end   int
	text  string
}

func scanAllSpanned(t *testing.T, input string, extra ...sql.LexRule) []spannedToken {
	t.Helper()
	cur := cursor.NewReader(strings.NewReader(input))
	s := sql.Scanner(cur, extra...)
	var out []spannedToken
	for {
		tok, err := s.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("scanner.Next() error: %v", err)
		}
		span := tok.Span()
		start := span.Start().ByteOffset()
		end := span.End().ByteOffset()
		out = append(out, spannedToken{
			kind:  tok.Type(),
			start: start,
			end:   end,
			text:  input[start:end],
		})
	}
}

func TestScannerKeywordUnicodeFoldingAndContinuationSpans(t *testing.T) {
	// Preserves SQL's documented Unicode simple-fold + ASCII continuation-guard
	// host boundary (lex.KeywordsIgnoreCaseWithGuard). U+017F (ſ) is 2 UTF-8 bytes.
	input := "SeLeCt \u017felect a\u017f de\u017fc SELECTED fRoM_1 aNd ANDED oR(1)"
	extra := sql.CompoundWhereKeywordRules(sql.ProsaASCIIWord())
	got := scanAllSpanned(t, input, extra...)
	want := []spannedToken{
		{kind: "sql:SELECT", start: 0, end: 6, text: "SeLeCt"},
		{kind: "sql:space", start: 6, end: 7, text: " "},
		{kind: "sql:SELECT", start: 7, end: 14, text: "\u017felect"},
		{kind: "sql:space", start: 14, end: 15, text: " "},
		{kind: "sql:AS", start: 15, end: 18, text: "a\u017f"},
		{kind: "sql:space", start: 18, end: 19, text: " "},
		{kind: "sql:DESC", start: 19, end: 24, text: "de\u017fc"},
		{kind: "sql:space", start: 24, end: 25, text: " "},
		{kind: "sql:name", start: 25, end: 33, text: "SELECTED"},
		{kind: "sql:space", start: 33, end: 34, text: " "},
		{kind: "sql:name", start: 34, end: 40, text: "fRoM_1"},
		{kind: "sql:space", start: 40, end: 41, text: " "},
		{kind: "sql:AND", start: 41, end: 44, text: "aNd"},
		{kind: "sql:space", start: 44, end: 45, text: " "},
		{kind: "sql:name", start: 45, end: 50, text: "ANDED"},
		{kind: "sql:space", start: 50, end: 51, text: " "},
		{kind: "sql:OR", start: 51, end: 53, text: "oR"},
		{kind: "sql:(", start: 53, end: 54, text: "("},
		{kind: "sql:number", start: 54, end: 55, text: "1"},
		{kind: "sql:)", start: 55, end: 56, text: ")"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("spanned tokens mismatch:\ngot:  %#v\nwant: %#v", got, want)
	}
}
