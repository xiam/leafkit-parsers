package prosaproof

import (
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/postgresql"
)

func TestTokenizeTypecastAndOperators(t *testing.T) {
	input := "SELECT 1::integer, a <= b, c >= d, e <> f, g != h"
	toks, err := SignificantTokens("sql", input)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		kind string
		text string
	}{
		{"SELECT", "SELECT"},
		{"ICONST", "1"},
		{"TYPECAST", "::"},
		{"INTEGER", "integer"},
		{",", ","},
		{"IDENT", "a"},
		{"LESS_EQUALS", "<="},
		{"IDENT", "b"},
		{",", ","},
		{"IDENT", "c"},
		{"GREATER_EQUALS", ">="},
		{"IDENT", "d"},
		{",", ","},
		{"IDENT", "e"},
		{"NOT_EQUALS", "<>"},
		{"IDENT", "f"},
		{",", ","},
		{"IDENT", "g"},
		{"NOT_EQUALS", "!="},
		{"IDENT", "h"},
	}
	if len(toks) != len(want) {
		t.Fatalf("got %d tokens, want %d: %+v", len(toks), len(want), toks)
	}
	for i, w := range want {
		got := toks[i]
		if string(got.Kind) != w.kind || got.Text != w.text {
			t.Fatalf("tok[%d] = (%s, %q), want (%s, %q)", i, got.Kind, got.Text, w.kind, w.text)
		}
		if input[got.Span.Start:got.Span.End] != w.text {
			t.Fatalf("tok[%d] span [%d,%d) = %q, want %q", i, got.Span.Start, got.Span.End, input[got.Span.Start:got.Span.End], w.text)
		}
	}
}

func TestTokenizeUTF8ByteSpans(t *testing.T) {
	// Multi-byte UTF-8 characters inside both quoted string and identifier.
	input := "SELECT 'café', 日本語 FROM t"
	toks, err := SignificantTokens("sql", input)
	if err != nil {
		t.Fatal(err)
	}
	if len(toks) != 6 {
		t.Fatalf("got %d tokens, want 6: %+v", len(toks), toks)
	}
	strTok := toks[1]
	wantStr := "'café'"
	if string(strTok.Kind) != "SCONST" || strTok.Text != wantStr {
		t.Fatalf("string tok = (%s, %q), want (SCONST, %q)", strTok.Kind, strTok.Text, wantStr)
	}
	if strTok.Span.Start != 7 || strTok.Span.End != 7+len(wantStr) || input[strTok.Span.Start:strTok.Span.End] != wantStr {
		t.Fatalf("string byte span = [%d,%d) (%q), want [%d,%d)", strTok.Span.Start, strTok.Span.End, input[strTok.Span.Start:strTok.Span.End], 7, 7+len(wantStr))
	}
	idTok := toks[3]
	wantID := "日本語"
	wantIDStart := strings.Index(input, wantID)
	if string(idTok.Kind) != "IDENT" || idTok.Span.Start != wantIDStart || idTok.Span.End != wantIDStart+len(wantID) {
		t.Fatalf("utf8 ident tok = (%s, [%d,%d)), want (IDENT, [%d,%d))", idTok.Kind, idTok.Span.Start, idTok.Span.End, wantIDStart, wantIDStart+len(wantID))
	}
}

func TestLookaheadFiveTokenContract(t *testing.T) {
	// Verify all 5 PostgreSQL 18 *_LA lookahead rewrites and their base forms,
	// with and without intervening whitespace and comments.
	cases := []struct {
		name      string
		sql       string
		wantTok   string
		forbidTok string
	}{
		// FORMAT / FORMAT_LA
		{"format-la-direct", "SELECT x FORMAT JSON", "FORMAT_LA", "FORMAT"},
		{"format-la-comment", "SELECT x FORMAT /* gap */ JSON", "FORMAT_LA", "FORMAT"},
		{"format-la-line-comment", "SELECT x FORMAT -- gap\nJSON", "FORMAT_LA", "FORMAT"},
		{"format-base", "SELECT x FORMAT y", "FORMAT", "FORMAT_LA"},

		// NOT / NOT_LA
		{"not-la-between", "SELECT a NOT BETWEEN 1 AND 2", "NOT_LA", "NOT"},
		{"not-la-between-comment", "SELECT a NOT /* gap */ BETWEEN 1 AND 2", "NOT_LA", "NOT"},
		{"not-la-between-col", "SELECT true = NOT /* gap */ between FROM t", "NOT_LA", "NOT"},
		{"not-la-in", "SELECT a NOT IN (1, 2)", "NOT_LA", "NOT"},
		{"not-la-like", "SELECT a NOT LIKE 'x'", "NOT_LA", "NOT"},
		{"not-la-ilike", "SELECT a NOT ILIKE 'x'", "NOT_LA", "NOT"},
		{"not-la-similar", "SELECT a NOT SIMILAR TO 'x'", "NOT_LA", "NOT"},
		{"not-base-ident", "SELECT NOT a", "NOT", "NOT_LA"},
		{"not-base-is-not-null", "SELECT a IS NOT NULL", "NOT", "NOT_LA"},
		{"not-base-not-between-col", "SELECT NOT between FROM t", "NOT_LA", "NOT"},

		// NULLS_P / NULLS_LA
		{"nulls-la-first", "SELECT 1 FROM t ORDER BY 1 NULLS FIRST", "NULLS_LA", "NULLS_P"},
		{"nulls-la-last-comment", "SELECT 1 FROM t ORDER BY 1 NULLS /* gap */ LAST", "NULLS_LA", "NULLS_P"},
		{"nulls-base", "SELECT 1 FROM t ORDER BY nulls", "NULLS_P", "NULLS_LA"},

		// WITHOUT / WITHOUT_LA
		{"without-la-time", "CREATE TABLE t (ts timestamp WITHOUT TIME ZONE)", "WITHOUT_LA", "WITHOUT"},
		{"without-la-comment", "CREATE TABLE t (ts timestamp WITHOUT /* gap */ TIME ZONE)", "WITHOUT_LA", "WITHOUT"},
		{"without-base", "SELECT x WITHOUT y", "WITHOUT", "WITHOUT_LA"},

		// WITH / WITH_LA
		{"with-la-time", "CREATE TABLE t (ts timestamp WITH TIME ZONE)", "WITH_LA", "WITH"},
		{"with-la-ordinality-comment", "SELECT x WITH /* gap */ ORDINALITY", "WITH_LA", "WITH"},
		{"with-base", "SELECT x WITH y", "WITH", "WITH_LA"},
	}

	seenLA := map[string]bool{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toks, err := SignificantTokens("sql", tc.sql)
			if err != nil {
				t.Fatalf("SignificantTokens(%q) failed: %v", tc.sql, err)
			}
			foundWant := false
			for _, tk := range toks {
				if string(tk.Kind) == tc.wantTok {
					foundWant = true
					seenLA[tc.wantTok] = true
				}
				if tc.forbidTok != "" && string(tk.Kind) == tc.forbidTok {
					t.Fatalf("unexpected token %s in %q: %+v", tc.forbidTok, tc.sql, toks)
				}
			}
			if !foundWant {
				t.Fatalf("expected token %s in %q, got %+v", tc.wantTok, tc.sql, toks)
			}
		})
	}
	for _, la := range PG18LookaheadTokens() {
		if !seenLA[la] {
			t.Fatalf("lookahead token %s was not exercised", la)
		}
	}
}

func TestTokenizeNULFallbackAndUnknownKeyword(t *testing.T) {
	// Malformed NUL bytes must normalize to UnknownTokenKind at their exact byte
	// offset across standalone, quoted string, quoted identifier, bit/hex literal,
	// line comment, and block comment contexts — never colliding with PostgreSQL's
	// UNKNOWN keyword or slipping into quoted tokens/trivia.
	nulCases := []struct {
		name    string
		sql     string
		wantPos int
	}{
		{"standalone-suffix", "SELECT 1\x00", 8},
		{"single-quoted-string", "SELECT 'a\x00b'", 9},
		{"double-quoted-ident", "SELECT \"a\x00b\"", 9},
		{"bit-literal", "SELECT B'1\x000'", 10},
		{"line-comment", "SELECT 1 -- a\x00b", 13},
		{"block-comment", "SELECT 1 /* a\x00b */", 13},
	}
	for _, tc := range nulCases {
		t.Run(tc.name, func(t *testing.T) {
			stream, err := Tokenize(tc.sql)
			if err != nil {
				t.Fatalf("Tokenize(%q) failed: %v", tc.sql, err)
			}
			foundNUL := false
			for _, st := range stream {
				if st.Kind == "UNKNOWN" {
					t.Fatalf("NUL input %q collided with UNKNOWN keyword token: %+v", tc.sql, stream)
				}
				if strings.ContainsRune(st.Text, 0) {
					if st.Kind != UnknownTokenKind || st.Trivia || st.Start != tc.wantPos || st.End != tc.wantPos+1 {
						t.Fatalf("NUL token in %q = %+v, want %s at [%d,%d) non-trivia",
							tc.sql, st, UnknownTokenKind, tc.wantPos, tc.wantPos+1)
					}
					foundNUL = true
				}
			}
			if !foundNUL {
				t.Fatalf("NUL byte at %d missing from token stream of %q: %+v", tc.wantPos, tc.sql, stream)
			}
			res := Parse(tc.sql)
			if res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q) = %s, want rejected", tc.sql, res.Outcome)
			}
			if res.Err == nil || !strings.Contains(res.Err.Error(), "lexical error at byte ") {
				t.Fatalf("Parse(%q) err = %v, want lexical error at NUL offset", tc.sql, res.Err)
			}
		})
	}

	// Control: genuine PostgreSQL UNKNOWN keyword still tokenizes as UNKNOWN
	// and parses cleanly.
	for _, query := range []string{"SELECT 1 IS UNKNOWN", "SELECT 1 UNKNOWN"} {
		qt, err := SignificantTokens("sql", query)
		if err != nil {
			t.Fatalf("SignificantTokens(%q) failed: %v", query, err)
		}
		foundUnknown := false
		for _, tk := range qt {
			if string(tk.Kind) == "UNKNOWN" {
				foundUnknown = true
			}
			if string(tk.Kind) == UnknownTokenKind {
				t.Fatalf("unexpected %s in valid query %q", UnknownTokenKind, query)
			}
		}
		if !foundUnknown {
			t.Fatalf("expected UNKNOWN keyword token in %q, got %+v", query, qt)
		}
		if res := Parse(query); res.Outcome != OutcomeAccepted {
			t.Fatalf("Parse(%q) = %s (err=%v), want accepted", query, res.Outcome, res.Err)
		}
	}
}

func TestTokenizeNumericAndParameterBoundaries(t *testing.T) {
	// Adjacent junk after numbers or parameters must fail lexing as UnknownTokenKind
	// instead of splitting into constant + implicit alias.
	rejects := []struct {
		name    string
		sql     string
		badText string
		start   int
	}{
		{"int-trailing-junk", "SELECT 1abc", "1abc", 7},
		{"param-trailing-junk", "SELECT $1abc", "$1abc", 7},
		{"trailing-underscore", "SELECT 1_", "1_", 7},
		{"double-underscore", "SELECT 1__0", "1__0", 7},
		{"hex-missing-digits", "SELECT 0x", "0x", 7},
		{"hex-bad-digit", "SELECT 0x1g", "0x1g", 7},
		{"bin-bad-digit", "SELECT 0b2", "0b2", 7},
		{"incomplete-exp", "SELECT 1e+", "1e", 7},
		{"param-overflow-int32", "SELECT $2147483648", "$2147483648", 7},
		{"zero-length-delimited-ident", `SELECT ""`, `""`, 7},
	}
	for _, tc := range rejects {
		t.Run(tc.name, func(t *testing.T) {
			toks, err := SignificantTokens("sql", tc.sql)
			if err != nil {
				t.Fatalf("SignificantTokens(%q) failed: %v", tc.sql, err)
			}
			if len(toks) < 2 || string(toks[1].Kind) != UnknownTokenKind || toks[1].Text != tc.badText || toks[1].Span.Start != tc.start {
				t.Fatalf("SignificantTokens(%q) = %+v, want %s(%q) at %d", tc.sql, toks, UnknownTokenKind, tc.badText, tc.start)
			}
			if res := Parse(tc.sql); res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q) = %s, want rejected", tc.sql, res.Outcome)
			}
		})
	}

	// Valid PostgreSQL 18 radix/underscore/float literals and whitespace-separated
	// alias control must retain exact token kinds, byte ranges, and CST roles.
	type wantTok struct {
		kind  string
		text  string
		start int
		end   int
	}
	accepts := []struct {
		name string
		sql  string
		want []wantTok
	}{
		{
			name: "hex-int",
			sql:  "SELECT 0x10",
			want: []wantTok{{"SELECT", "SELECT", 0, 6}, {"ICONST", "0x10", 7, 11}},
		},
		{
			name: "underscore-int",
			sql:  "SELECT 1_000",
			want: []wantTok{{"SELECT", "SELECT", 0, 6}, {"ICONST", "1_000", 7, 12}},
		},
		{
			name: "octal-and-binary",
			sql:  "SELECT 0o755, 0b1010",
			want: []wantTok{
				{"SELECT", "SELECT", 0, 6},
				{"ICONST", "0o755", 7, 12},
				{",", ",", 12, 13},
				{"ICONST", "0b1010", 14, 20},
			},
		},
		{
			name: "hex-plus-not-exponent",
			sql:  "SELECT 0x1e+2",
			want: []wantTok{
				{"SELECT", "SELECT", 0, 6},
				{"ICONST", "0x1e", 7, 11},
				{"+", "+", 11, 12},
				{"ICONST", "2", 12, 13},
			},
		},
		{
			name: "float-exp-and-dot-dot",
			sql:  "SELECT 1.5e-2, .5, 1.",
			want: []wantTok{
				{"SELECT", "SELECT", 0, 6},
				{"FCONST", "1.5e-2", 7, 13},
				{",", ",", 13, 14},
				{"FCONST", ".5", 15, 17},
				{",", ",", 17, 18},
				{"FCONST", "1.", 19, 21},
			},
		},
		{
			name: "valid-whitespace-alias-control",
			sql:  "SELECT 1 abc",
			want: []wantTok{
				{"SELECT", "SELECT", 0, 6},
				{"ICONST", "1", 7, 8},
				{"IDENT", "abc", 9, 12},
			},
		},
		{
			name: "valid-param",
			sql:  "SELECT $1",
			want: []wantTok{{"SELECT", "SELECT", 0, 6}, {"PARAM", "$1", 7, 9}},
		},
	}
	for _, tc := range accepts {
		t.Run(tc.name, func(t *testing.T) {
			toks, err := SignificantTokens("sql", tc.sql)
			if err != nil {
				t.Fatalf("SignificantTokens(%q) failed: %v", tc.sql, err)
			}
			if len(toks) != len(tc.want) {
				t.Fatalf("SignificantTokens(%q) got %d toks, want %d: %+v", tc.sql, len(toks), len(tc.want), toks)
			}
			for i, w := range tc.want {
				got := toks[i]
				if string(got.Kind) != w.kind || got.Text != w.text || got.Span.Start != w.start || got.Span.End != w.end {
					t.Fatalf("tok[%d] = (%s,%q,[%d,%d)), want (%s,%q,[%d,%d))",
						i, got.Kind, got.Text, got.Span.Start, got.Span.End, w.kind, w.text, w.start, w.end)
				}
			}
			if res := Parse(tc.sql); res.Outcome != OutcomeAccepted {
				t.Fatalf("Parse(%q) = %s (err=%v), want accepted", tc.sql, res.Outcome, res.Err)
			}
		})
	}
	// Verify DOT_DOT is preserved in 1..2.
	toks, err := SignificantTokens("sql", "1..2")
	if err != nil {
		t.Fatal(err)
	}
	if len(toks) != 3 || string(toks[0].Kind) != "ICONST" || string(toks[1].Kind) != "DOT_DOT" || string(toks[2].Kind) != "ICONST" {
		t.Fatalf("1..2 tokens = %+v, want ICONST DOT_DOT ICONST", toks)
	}
}

func TestTokenizeCustomOperatorsAndBitHexLiterals(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want []struct {
			kind  string
			text  string
			start int
			end   int
		}
	}{
		{
			name: "multi-char-op-contains",
			sql:  "SELECT 1 @> 2",
			want: []struct {
				kind  string
				text  string
				start int
				end   int
			}{
				{"SELECT", "SELECT", 0, 6},
				{"ICONST", "1", 7, 8},
				{"Op", "@>", 9, 11},
				{"ICONST", "2", 12, 13},
			},
		},
		{
			name: "multi-char-op-arrow-and-comment-boundary",
			sql:  "SELECT a -> 'k', 1+-2, 1+--gap\n2, 1/*gap*/2",
			want: []struct {
				kind  string
				text  string
				start int
				end   int
			}{
				{"SELECT", "SELECT", 0, 6},
				{"IDENT", "a", 7, 8},
				{"Op", "->", 9, 11},
				{"SCONST", "'k'", 12, 15},
				{",", ",", 15, 16},
				{"ICONST", "1", 17, 18},
				{"+", "+", 18, 19},
				{"-", "-", 19, 20},
				{"ICONST", "2", 20, 21},
				{",", ",", 21, 22},
				{"ICONST", "1", 23, 24},
				{"+", "+", 24, 25},
				{"ICONST", "2", 31, 32},
				{",", ",", 32, 33},
				{"ICONST", "1", 34, 35},
				{"ICONST", "2", 42, 43},
			},
		},
		{
			name: "bit-and-hex-constants",
			sql:  "SELECT B'101', b'01', X'ff', x'a0', b, x",
			want: []struct {
				kind  string
				text  string
				start int
				end   int
			}{
				{"SELECT", "SELECT", 0, 6},
				{"BCONST", "B'101'", 7, 13},
				{",", ",", 13, 14},
				{"BCONST", "b'01'", 15, 20},
				{",", ",", 20, 21},
				{"XCONST", "X'ff'", 22, 27},
				{",", ",", 27, 28},
				{"XCONST", "x'a0'", 29, 34},
				{",", ",", 34, 35},
				{"IDENT", "b", 36, 37},
				{",", ",", 37, 38},
				{"IDENT", "x", 39, 40},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toks, err := SignificantTokens("sql", tc.sql)
			if err != nil {
				t.Fatalf("SignificantTokens(%q) failed: %v", tc.sql, err)
			}
			if len(toks) != len(tc.want) {
				t.Fatalf("got %d tokens, want %d: %+v", len(toks), len(tc.want), toks)
			}
			for i, w := range tc.want {
				got := toks[i]
				if string(got.Kind) != w.kind || got.Text != w.text || got.Span.Start != w.start || got.Span.End != w.end {
					t.Fatalf("tok[%d] = (%s, %q, [%d,%d)), want (%s, %q, [%d,%d))",
						i, got.Kind, got.Text, got.Span.Start, got.Span.End, w.kind, w.text, w.start, w.end)
				}
			}
		})
	}

	// Unterminated bit/hex literals must fail lexing as UnknownTokenKind.
	for _, bad := range []string{"SELECT B'101", "SELECT X'ff", "SELECT U&'foo", `SELECT U&"foo`, `SELECT U&""`, "SELECT E'abc\\"} {
		if res := Parse(bad); res.Outcome != OutcomeRejected {
			t.Fatalf("Parse(%q) = %s, want rejected", bad, res.Outcome)
		}
	}
}

func TestTokenizeOperatorLengthAndTrailingSignRules(t *testing.T) {
	// ^ and % are non-SQL operator characters in PostgreSQL scan.l, so ^- and %-
	// remain single Op tokens while spaced ^ - and % - split into binary + unary.
	for _, tc := range []struct {
		name     string
		sql      string
		wantKind []string
		wantText []string
	}{
		{"caret-minus-adjacent", "SELECT 2^-3", []string{"SELECT", "ICONST", "Op", "ICONST"}, []string{"SELECT", "2", "^-", "3"}},
		{"caret-minus-spaced", "SELECT 2 ^ -3", []string{"SELECT", "ICONST", "^", "-", "ICONST"}, []string{"SELECT", "2", "^", "-", "3"}},
		{"percent-minus-adjacent", "SELECT 4%-2", []string{"SELECT", "ICONST", "Op", "ICONST"}, []string{"SELECT", "4", "%-", "2"}},
		{"percent-minus-spaced", "SELECT 4 % -2", []string{"SELECT", "ICONST", "%", "-", "ICONST"}, []string{"SELECT", "4", "%", "-", "2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			toks, err := SignificantTokens("sql", tc.sql)
			if err != nil {
				t.Fatalf("SignificantTokens(%q): %v", tc.sql, err)
			}
			if len(toks) != len(tc.wantKind) {
				t.Fatalf("got %d tokens, want %d: %+v", len(toks), len(tc.wantKind), toks)
			}
			for i := range tc.wantKind {
				if string(toks[i].Kind) != tc.wantKind[i] || toks[i].Text != tc.wantText[i] {
					t.Fatalf("tok[%d] = (%s,%q), want (%s,%q)", i, toks[i].Kind, toks[i].Text, tc.wantKind[i], tc.wantText[i])
				}
			}
		})
	}

	// Operator length limit: 63 bytes accepted, 64 bytes rejected.
	op63 := strings.Repeat("@", 63)
	op64 := strings.Repeat("@", 64)
	toks63, err := SignificantTokens("sql", "SELECT 1 "+op63+" 2")
	if err != nil {
		t.Fatal(err)
	}
	if len(toks63) != 4 || string(toks63[2].Kind) != "Op" || len(toks63[2].Text) != 63 {
		t.Fatalf("63-byte op tokens = %+v, want Op(len=63)", toks63)
	}
	if res := Parse("SELECT 1 " + op63 + " 2"); res.Outcome != OutcomeAccepted {
		t.Fatalf("63-byte op Parse = %s (err=%v), want accepted", res.Outcome, res.Err)
	}
	toks64, err := SignificantTokens("sql", "SELECT 1 "+op64+" 2")
	if err != nil {
		t.Fatal(err)
	}
	if len(toks64) != 4 || string(toks64[2].Kind) != UnknownTokenKind {
		t.Fatalf("64-byte op tokens = %+v, want %s", toks64, UnknownTokenKind)
	}
	if res := Parse("SELECT 1 " + op64 + " 2"); res.Outcome != OutcomeRejected {
		t.Fatalf("64-byte op Parse = %s, want rejected", res.Outcome)
	}
}

func TestTokenizeUnicodeQuotesAndInt32Boundary(t *testing.T) {
	// Unicode-prefixed identifiers and strings stay single lexemes, while spaced
	// U & "foo" stays a binary expression.
	for _, tc := range []struct {
		name     string
		sql      string
		wantKind []string
		wantSpan [][2]int
	}{
		{"uident", `SELECT U&"foo"`, []string{"SELECT", "IDENT"}, [][2]int{{0, 6}, {7, 14}}},
		{"usconst", "SELECT U&'foo'", []string{"SELECT", "SCONST"}, [][2]int{{0, 6}, {7, 14}}},
		{"usconst-uescape", "SELECT U&'d!0061t' UESCAPE '!'", []string{"SELECT", "SCONST"}, [][2]int{{0, 6}, {7, 30}}},
		{"escape-sconst", `SELECT E'a\'b'`, []string{"SELECT", "SCONST"}, [][2]int{{0, 6}, {7, 14}}},
		{"spaced-ampersand", `SELECT U & "foo"`, []string{"SELECT", "IDENT", "Op", "IDENT"}, [][2]int{{0, 6}, {7, 8}, {9, 10}, {11, 16}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			toks, err := SignificantTokens("sql", tc.sql)
			if err != nil {
				t.Fatalf("SignificantTokens(%q): %v", tc.sql, err)
			}
			if len(toks) != len(tc.wantKind) {
				t.Fatalf("got %d tokens, want %d: %+v", len(toks), len(tc.wantKind), toks)
			}
			for i := range tc.wantKind {
				if string(toks[i].Kind) != tc.wantKind[i] || toks[i].Span.Start != tc.wantSpan[i][0] || toks[i].Span.End != tc.wantSpan[i][1] {
					t.Fatalf("tok[%d] = (%s,[%d,%d)), want (%s,%v)", i, toks[i].Kind, toks[i].Span.Start, toks[i].Span.End, tc.wantKind[i], tc.wantSpan[i])
				}
			}
		})
	}

	// Malformed Unicode escapes, multi-byte UESCAPE delimiters, and invalid E'...'
	// escapes must normalize to UnknownTokenKind and fail Parse.
	for _, bad := range []string{
		`SELECT U&'bad\x'`,
		`SELECT U&"bad\x"`,
		`SELECT U&'bad!x' UESCAPE '!'`,
		"SELECT U&'aé0062' UESCAPE 'é'",
		`SELECT E'\uZZZZ'`,
		`SELECT E'\U00110000'`,
		`SELECT E'\x00'`,
	} {
		if res := Parse(bad); res.Outcome != OutcomeRejected {
			t.Fatalf("Parse(%q) = %s, want rejected", bad, res.Outcome)
		}
	}

	// PostgreSQL kwlookup.c uses ASCII-only case folding: Kelvin sign 'K' (U+212A)
	// must NOT fold to ASCII 'k' for CHECK, while mixed-case ASCII ChEcK must.
	toksKelvin, err := SignificantTokens("sql", "SELECT chec\u212a")
	if err != nil {
		t.Fatal(err)
	}
	if len(toksKelvin) != 2 || string(toksKelvin[1].Kind) != "IDENT" || toksKelvin[1].Span.Start != 7 || toksKelvin[1].Span.End != 7+len("chec\u212a") {
		t.Fatalf("SELECT checK tokens = %+v, want IDENT at [7,%d)", toksKelvin, 7+len("chec\u212a"))
	}
	if res := Parse("SELECT chec\u212a"); res.Outcome != OutcomeAccepted {
		t.Fatalf("Parse(SELECT checK) = %s (err=%v), want accepted", res.Outcome, res.Err)
	}
	if res := Parse("CREATE TABLE t (x int CHEC\u212a (x > 0))"); res.Outcome != OutcomeRejected {
		t.Fatalf("Parse(CHECK constraint) = %s, want rejected", res.Outcome)
	}
	toksASCII, err := SignificantTokens("sql", "CREATE TABLE t (x int ChEcK (x > 0))")
	if err != nil {
		t.Fatal(err)
	}
	foundCheck := false
	for _, tk := range toksASCII {
		if string(tk.Kind) == "CHECK" {
			foundCheck = true
		}
	}
	if !foundCheck {
		t.Fatalf("mixed-case ASCII ChEcK missing CHECK token: %+v", toksASCII)
	}
	if res := Parse("CREATE TABLE t (x int ChEcK (x > 0))"); res.Outcome != OutcomeAccepted {
		t.Fatalf("Parse(ChEcK constraint) = %s (err=%v), want accepted", res.Outcome, res.Err)
	}

	// PostgreSQL int32 boundary: <= 2147483647 -> ICONST, > 2147483647 -> FCONST.
	for _, tc := range []struct {
		lit  string
		want string
	}{
		{"2147483647", "ICONST"},
		{"2147483648", "FCONST"},
		{"0x7fffffff", "ICONST"},
		{"0x80000000", "FCONST"},
		{"0o17777777777", "ICONST"},
		{"0o20000000000", "FCONST"},
		{"0b1111111111111111111111111111111", "ICONST"},
		{"0b10000000000000000000000000000000", "FCONST"},
	} {
		toks, err := SignificantTokens("sql", tc.lit)
		if err != nil {
			t.Fatalf("SignificantTokens(%q): %v", tc.lit, err)
		}
		if len(toks) != 1 || string(toks[0].Kind) != tc.want {
			t.Fatalf("token(%q) = %+v, want %s", tc.lit, toks, tc.want)
		}
	}
}

func TestExistingPostgreSQLScannerUnchanged(t *testing.T) {
	// Confirm that sql/postgresql.Scanner retains its existing core dialect
	// tokenization behavior and was not mutated by prosaproof.
	cur := cursor.NewReader(strings.NewReader("SELECT 1 LIMIT 5"))
	sc := postgresql.Scanner(cur)
	defer sc.Release()

	var kinds []string
	for {
		tok, err := sc.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if string(tok.Type()) == "sql:space" {
			continue
		}
		kinds = append(kinds, string(tok.Type()))
	}
	want := []string{
		string(sql.Keyword("SELECT")),
		string(sql.NumberToken),
		string(postgresql.LimitToken),
		string(sql.NumberToken),
	}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Fatalf("sql/postgresql.Scanner changed: got %v, want %v", kinds, want)
	}
}

func TestTokenizeDollarQuotedStrings(t *testing.T) {
	accepts := []struct {
		name      string
		sql       string
		wantText  string
		wantStart int
		wantEnd   int
	}{
		{"empty-tag", "SELECT $$hello$$", "$$hello$$", 7, 16},
		{"tagged-verbatim", "SELECT $tag$a'b\\nc$tag$", "$tag$a'b\\nc$tag$", 7, 23},
		{"nested-distinct-tags", "SELECT $a$$b$x$b$$a$", "$a$$b$x$b$$a$", 7, 20},
		{"quad-dollar-empty-body", "SELECT $$$$", "$$$$", 7, 11},
		{"dollar-inside-body", "SELECT $$a$b$$", "$$a$b$$", 7, 14},
		{"adjacent-tag-prefix", "SELECT $ab$x$a$ab$", "$ab$x$a$ab$", 7, 18},
		{"underscore-tag", "SELECT $_$hello$_$", "$_$hello$_$", 7, 18},
		{"digit-cont-tag", "SELECT $a123$hello$a123$", "$a123$hello$a123$", 7, 24},
		{"utf8-tag", "SELECT $café$x$café$", "$café$x$café$", 7, 7 + len("$café$x$café$")},
		{"valid-fffd-tag", "SELECT $\uFFFD$x$\uFFFD$", "$\uFFFD$x$\uFFFD$", 7, 7 + len("$\uFFFD$x$\uFFFD$")},
	}
	for _, tc := range accepts {
		t.Run(tc.name, func(t *testing.T) {
			toks, err := SignificantTokens("sql", tc.sql)
			if err != nil {
				t.Fatalf("SignificantTokens(%q): %v", tc.sql, err)
			}
			if len(toks) != 2 {
				t.Fatalf("SignificantTokens(%q) got %d toks, want 2: %+v", tc.sql, len(toks), toks)
			}
			got := toks[1]
			if string(got.Kind) != "SCONST" || got.Text != tc.wantText || got.Span.Start != tc.wantStart || got.Span.End != tc.wantEnd {
				t.Fatalf("tok[1] = (%s,%q,[%d,%d)), want (SCONST,%q,[%d,%d))",
					got.Kind, got.Text, got.Span.Start, got.Span.End, tc.wantText, tc.wantStart, tc.wantEnd)
			}
			if res := Parse(tc.sql); res.Outcome != OutcomeAccepted {
				t.Fatalf("Parse(%q) = %s (err=%v), want accepted", tc.sql, res.Outcome, res.Err)
			}
		})
	}

	// Rejects: digit-starting tag, unterminated dollar quote, mismatched tags,
	// triple-dollar, and ill-formed UTF-8 byte in tag.
	for _, bad := range []string{
		"SELECT $1$x$1$",
		"SELECT $$abc",
		"SELECT $$$",
		"SELECT $a$x$b$",
		"SELECT $\xff$x$\xff$",
	} {
		if res := Parse(bad); res.Outcome != OutcomeRejected {
			t.Fatalf("Parse(%q) = %s, want rejected", bad, res.Outcome)
		}
	}

	// Proof-local embedded-NUL check (excluded from rawprobe argv comparisons):
	// embedded NUL inside dollar-quoted string must surface as UnknownTokenKind
	// at its exact byte offset.
	t.Run("embedded-nul-exact-offset", func(t *testing.T) {
		sql := "SELECT $$a\x00b$$"
		const wantPos = 10
		stream, err := Tokenize(sql)
		if err != nil {
			t.Fatalf("Tokenize(%q): %v", sql, err)
		}
		foundNUL := false
		for _, st := range stream {
			if strings.ContainsRune(st.Text, 0) {
				if st.Kind != UnknownTokenKind || st.Trivia || st.Start != wantPos || st.End != wantPos+1 {
					t.Fatalf("NUL token = %+v, want %s at [%d,%d) non-trivia", st, UnknownTokenKind, wantPos, wantPos+1)
				}
				foundNUL = true
			}
		}
		if !foundNUL {
			t.Fatalf("NUL byte at %d missing from token stream: %+v", wantPos, stream)
		}
		res := Parse(sql)
		if res.Outcome != OutcomeRejected || res.Err == nil || !strings.Contains(res.Err.Error(), "lexical error at byte 10") {
			t.Fatalf("Parse(%q) = (%s, %v), want lexical error at byte 10", sql, res.Outcome, res.Err)
		}
	})
}

func TestTokenizeANSINewlineContinuedStrings(t *testing.T) {
	accepts := []struct {
		name     string
		sql      string
		wantKind string
	}{
		{"plain-lf", "SELECT 'a'\n'b'", "SCONST"},
		{"plain-line-comment-before-lf", "SELECT 'a' -- c\n'b'", "SCONST"},
		{"plain-line-comment-after-lf", "SELECT 'a'\n-- c\n'b'", "SCONST"},
		{"plain-cr", "SELECT 'a'\r'b'", "SCONST"},
		{"plain-line-comment-before-cr", "SELECT 'a' -- c\r'b'", "SCONST"},
		{"plain-ff-vt-nl", "SELECT 'a'\f\v\n\t 'b'", "SCONST"},
		{"escape-lf", "SELECT E'a\\n'\n'b'", "SCONST"},
		{"escape-cr", "SELECT E'a'\r'b'", "SCONST"},
		{"escape-cont-backslash-quote", "SELECT E'a'\n'b\\'c'", "SCONST"},
		{"escape-split-utf8-bytes", "SELECT E'\\xC3'\n'\\xA9'", "SCONST"},
		{"bit-lf", "SELECT B'10'\n'11'", "BCONST"},
		{"hex-lf", "SELECT X'a'\n'f'", "XCONST"},
		{"unicode-default-escape-lf", "SELECT U&'\\0061'\n'b' UESCAPE '\\'", "SCONST"},
		{"unicode-custom-escape-lf", "SELECT U&'!0061'\n'!0062' UESCAPE '!'", "SCONST"},
		{"unicode-split-surrogate-lf", "SELECT U&'\\D83D'\n'\\DE00'", "SCONST"},
		{"unicode-uescape-continued-arg", "SELECT U&'!0061' UESCAPE '!'\n''", "SCONST"},
		{"unicode-uescape-dollar-quoted", "SELECT U&'!0061' UESCAPE $$!$$", "SCONST"},
	}
	for _, tc := range accepts {
		t.Run(tc.name, func(t *testing.T) {
			toks, err := SignificantTokens("sql", tc.sql)
			if err != nil {
				t.Fatalf("SignificantTokens(%q): %v", tc.sql, err)
			}
			if len(toks) != 2 {
				t.Fatalf("SignificantTokens(%q) got %d toks, want 2: %+v", tc.sql, len(toks), toks)
			}
			got := toks[1]
			if string(got.Kind) != tc.wantKind || got.Span.Start != 7 || got.Span.End != len(tc.sql) {
				t.Fatalf("tok[1] = (%s,[%d,%d)), want (%s,[7,%d))", got.Kind, got.Span.Start, got.Span.End, tc.wantKind, len(tc.sql))
			}
			if res := Parse(tc.sql); res.Outcome != OutcomeAccepted {
				t.Fatalf("Parse(%q) = %s (err=%v), want accepted", tc.sql, res.Outcome, res.Err)
			}
		})
	}

	rejects := []struct {
		name string
		sql  string
	}{
		{"same-line-sconst", "SELECT 'a' 'b'"},
		{"block-comment-before-lf", "SELECT 'a' /* c */\n'b'"},
		{"block-comment-after-lf", "SELECT 'a'\n/* c */ 'b'"},
		{"dolq-then-sconst", "SELECT $$a$$\n'b'"},
		{"sconst-then-dolq", "SELECT 'a'\n$$b$$"},
		{"escape-bad-octal-second-seg", "SELECT E'a'\n'\\400'"},
		{"escape-split-surrogate-across-seg", "SELECT E'\\uD83D'\n'\\uDE00'"},
		{"unicode-bad-escape-second-seg", "SELECT U&'\\0061'\n'\\x'"},
		{"unicode-uescape-too-long-continued", "SELECT U&'a' UESCAPE '!'\n'b'"},
		{"unterminated-plain-second-seg", "SELECT 'a'\n'b"},
		{"unterminated-escape-second-seg", "SELECT E'a'\n'b"},
		{"unterminated-bit-second-seg", "SELECT B'10'\n'11"},
	}
	for _, tc := range rejects {
		t.Run("reject-"+tc.name, func(t *testing.T) {
			if res := Parse(tc.sql); res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q) = %s, want rejected", tc.sql, res.Outcome)
			}
		})
	}

	// Ensure non-continued string followed by newline/comment/token preserves
	// exact boundaries without over-consuming lookahead.
	for _, tc := range []struct {
		name      string
		sql       string
		wantKinds []string
	}{
		{"string-then-lf-comma-int", "SELECT 'a'\n, 1", []string{"SELECT", "SCONST", ",", "ICONST"}},
		{"string-then-minus-int", "SELECT 'a' - 1", []string{"SELECT", "SCONST", "-", "ICONST"}},
		{"string-then-line-comment-eof", "SELECT 'a' -- trailing", []string{"SELECT", "SCONST"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			toks, err := SignificantTokens("sql", tc.sql)
			if err != nil {
				t.Fatalf("SignificantTokens(%q): %v", tc.sql, err)
			}
			if len(toks) != len(tc.wantKinds) {
				t.Fatalf("SignificantTokens(%q) = %+v, want %v", tc.sql, toks, tc.wantKinds)
			}
			for i, wk := range tc.wantKinds {
				if string(toks[i].Kind) != wk {
					t.Fatalf("tok[%d] = %s, want %s", i, toks[i].Kind, wk)
				}
			}
			if toks[1].Text != "'a'" || toks[1].Span.Start != 7 || toks[1].Span.End != 10 {
				t.Fatalf("SCONST = (%q,[%d,%d)), want ('a',[7,10))", toks[1].Text, toks[1].Span.Start, toks[1].Span.End)
			}
		})
	}

	// Embedded NUL inside second continuation segment surfaces at exact offset.
	t.Run("embedded-nul-in-second-segment", func(t *testing.T) {
		sql := "SELECT 'a'\n'b\x00c'"
		const wantPos = 13
		stream, err := Tokenize(sql)
		if err != nil {
			t.Fatalf("Tokenize(%q): %v", sql, err)
		}
		foundNUL := false
		for _, st := range stream {
			if strings.ContainsRune(st.Text, 0) {
				if st.Kind != UnknownTokenKind || st.Trivia || st.Start != wantPos || st.End != wantPos+1 {
					t.Fatalf("NUL token = %+v, want %s at [%d,%d) non-trivia", st, UnknownTokenKind, wantPos, wantPos+1)
				}
				foundNUL = true
			}
		}
		if !foundNUL {
			t.Fatalf("NUL byte at %d missing from token stream: %+v", wantPos, stream)
		}
		if res := Parse(sql); res.Outcome != OutcomeRejected {
			t.Fatalf("Parse(%q) = %s, want rejected", sql, res.Outcome)
		}
	})
}

func TestTokenizeValidUFFFDVsIllFormedUTF8(t *testing.T) {
	// Valid 3-byte UTF-8 U+FFFD (\xef\xbf\xbd) is admitted in unquoted identifiers.
	for _, tc := range []struct {
		name     string
		sql      string
		wantText string
		wantEnd  int
	}{
		{"fffd-interior", "SELECT a\uFFFDb", "a\uFFFDb", 12},
		{"fffd-standalone", "SELECT \uFFFD", "\uFFFD", 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			toks, err := SignificantTokens("sql", tc.sql)
			if err != nil {
				t.Fatalf("SignificantTokens(%q): %v", tc.sql, err)
			}
			if len(toks) != 2 || string(toks[1].Kind) != "IDENT" || toks[1].Text != tc.wantText || toks[1].Span.Start != 7 || toks[1].Span.End != tc.wantEnd {
				t.Fatalf("SignificantTokens(%q) = %+v, want IDENT(%q,[7,%d))", tc.sql, toks, tc.wantText, tc.wantEnd)
			}
			if res := Parse(tc.sql); res.Outcome != OutcomeAccepted {
				t.Fatalf("Parse(%q) = %s (err=%v), want accepted", tc.sql, res.Outcome, res.Err)
			}
		})
	}

	// Ill-formed 1-byte UTF-8 (\xff) remains rejected as UnknownTokenKind in the
	// proof scanner (documented encoding-layer divergence vs direct raw_parser).
	for _, tc := range []struct {
		name string
		sql  string
	}{
		{"ill-formed-standalone", "SELECT \xff"},
		{"ill-formed-interior", "SELECT a\xffb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			toks, err := SignificantTokens("sql", tc.sql)
			if err != nil {
				t.Fatalf("SignificantTokens(%q): %v", tc.sql, err)
			}
			hasUnknown := false
			for _, tk := range toks {
				if string(tk.Kind) == UnknownTokenKind {
					hasUnknown = true
				}
			}
			if !hasUnknown {
				t.Fatalf("expected %s in %q, got %+v", UnknownTokenKind, tc.sql, toks)
			}
			if res := Parse(tc.sql); res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q) = %s, want rejected", tc.sql, res.Outcome)
			}
		})
	}
}

func TestProsaNumberClassificationAndConcurrency(t *testing.T) {
	numCases := []struct {
		text string
		want string
	}{
		// Decimal integers and int32 boundary
		{"0", "ICONST"},
		{"1_000_000", "ICONST"},
		{"2147483647", "ICONST"},
		{"2_147_483_647", "ICONST"},
		{"2147483648", "FCONST"},
		{"99999999999999999999999999", "FCONST"},
		// Hex integers and int32 boundary
		{"0x0", "ICONST"},
		{"0X_7fff_ffff", "ICONST"},
		{"0x80000000", "FCONST"},
		{"0x_dead_beef", "FCONST"},
		// Octal integers and int32 boundary
		{"0o0", "ICONST"},
		{"0O_177_777_777_77", "ICONST"},
		{"0o20000000000", "FCONST"},
		// Binary integers and int32 boundary
		{"0b0", "ICONST"},
		{"0B_1111111111111111111111111111111", "ICONST"},
		{"0b10000000000000000000000000000000", "FCONST"},
		// Decimal floats
		{"1.", "FCONST"},
		{"1.5", "FCONST"},
		{".5", "FCONST"},
		{"1_0.2_5", "FCONST"},
		{"1.e5", "FCONST"},
		{"1.5e+5", "FCONST"},
		{".5E-5", "FCONST"},
		{"1e5", "FCONST"},
		{"1_0E+2_0", "FCONST"},
		// Malformed / rejected
		{"", UnknownTokenKind},
		{".", UnknownTokenKind},
		{".e5", UnknownTokenKind},
		{"_1", UnknownTokenKind},
		{"1_", UnknownTokenKind},
		{"1__0", UnknownTokenKind},
		{"0x", UnknownTokenKind},
		{"0x_", UnknownTokenKind},
		{"0x__1", UnknownTokenKind},
		{"0x1_", UnknownTokenKind},
		{"0x1g", UnknownTokenKind},
		{"0o", UnknownTokenKind},
		{"0o_", UnknownTokenKind},
		{"0o__7", UnknownTokenKind},
		{"0o8", UnknownTokenKind},
		{"0b", UnknownTokenKind},
		{"0b_", UnknownTokenKind},
		{"0b__1", UnknownTokenKind},
		{"0b2", UnknownTokenKind},
		{"1_.5", UnknownTokenKind},
		{"1._5", UnknownTokenKind},
		{"1.5_", UnknownTokenKind},
		{"1e", UnknownTokenKind},
		{"1e+", UnknownTokenKind},
		{"1e_5", UnknownTokenKind},
		{"1e+_5", UnknownTokenKind},
		{"1e5_", UnknownTokenKind},
		{"1abc", UnknownTokenKind},
		{"1\xff", UnknownTokenKind},
		{"1é", UnknownTokenKind},
	}

	for _, tc := range numCases {
		if got := classifyPGNumber(tc.text); got != tc.want {
			t.Errorf("classifyPGNumber(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}

	mantissaCases := []struct {
		text string
		want bool
	}{
		{"1", true},
		{"1_000", true},
		{"1.", true},
		{"1.5", true},
		{"1_0.2_5", true},
		{".5", true},
		{".5_0", true},
		{"", false},
		{".", false},
		{"1_", false},
		{"1_.5", false},
		{"1._5", false},
		{"1e5", false},
		{"1.5e2", false},
		{"0x1", false},
	}
	for _, tc := range mantissaCases {
		if got := isValidDecMantissa([]rune(tc.text)); got != tc.want {
			t.Errorf("isValidDecMantissa(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}

	// Verify shared package-level ByteScan rules are race-free under concurrent access.
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				for _, tc := range numCases {
					if got := classifyPGNumber(tc.text); got != tc.want {
						t.Errorf("concurrent classifyPGNumber(%q) = %q, want %q", tc.text, got, tc.want)
					}
				}
				for _, tc := range mantissaCases {
					if got := isValidDecMantissa([]rune(tc.text)); got != tc.want {
						t.Errorf("concurrent isValidDecMantissa(%q) = %v, want %v", tc.text, got, tc.want)
					}
				}
			}
		}()
	}
	wg.Wait()
}

func BenchmarkTokenizeNumbers(b *testing.B) {
	const input = "SELECT 0, 1, 42, 1_000_000, 2147483647, 2147483648, 0x0, 0X_7fff_ffff, 0x80000000, 0o0, 0O_177_777_777_77, 0b0, 0B_1010_0101, 1., 1.5, .5, 1_0.2_5, 1.e5, 1.5e+5, .5E-5, 1e5, 1_0E+2_0"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := Tokenize(input); err != nil {
			b.Fatal(err)
		}
	}
}
