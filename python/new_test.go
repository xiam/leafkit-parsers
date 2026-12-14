package python_test

import (
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	parsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/parsertest"
	"github.com/xiam/leafkit-parsers/python"
	p "github.com/xiam/leafkit/parser"
)

type piece struct {
	kind  string
	class parsers.Class
	text  string
}

var validSamples = []struct {
	name   string
	source string
	want   []piece
}{
	{
		name:   "adjacent list items",
		source: "[\"left\" 'right', \"next\"]\n",
		want: []piece{
			{"python:[", parsers.ClassOpen, "["},
			{python.StringKind, parsers.ClassString, "\"left\""},
			{python.SpaceKind, parsers.ClassSpace, " "},
			{python.StringKind, parsers.ClassString, "'right'"},
			{"python:,", parsers.ClassSeparator, ","},
			{python.SpaceKind, parsers.ClassSpace, " "},
			{python.StringKind, parsers.ClassString, "\"next\""},
			{"python:]", parsers.ClassClose, "]"},
			{python.NewlineKind, parsers.ClassSpace, "\n"},
		},
	},
	{
		name:   "explicit grouping with Unicode, comments and physical lines",
		source: "[(\r\n  \"café\" # λ\r  '茶'\n)]",
		want: []piece{
			{"python:[", parsers.ClassOpen, "["},
			{"python:(", parsers.ClassOpen, "("},
			{python.NewlineKind, parsers.ClassSpace, "\r\n"},
			{python.SpaceKind, parsers.ClassSpace, "  "},
			{python.StringKind, parsers.ClassString, "\"café\""},
			{python.SpaceKind, parsers.ClassSpace, " "},
			{python.CommentKind, parsers.ClassComment, "# λ"},
			{python.NewlineKind, parsers.ClassSpace, "\r"},
			{python.SpaceKind, parsers.ClassSpace, "  "},
			{python.StringKind, parsers.ClassString, "'茶'"},
			{python.NewlineKind, parsers.ClassSpace, "\n"},
			{"python:)", parsers.ClassClose, ")"},
			{"python:]", parsers.ClassClose, "]"},
		},
	},
	{
		name:   "raw, legacy Unicode, bytes, escaped quotes and triple quotes",
		source: "R'can\\'t'U\"xx\"\"\"\"a\r\n# not a comment\n[b]\"\"\"Br'raw'",
		want: []piece{
			{python.StringKind, parsers.ClassString, "R'can\\'t'"},
			{python.StringKind, parsers.ClassString, "U\"xx\""},
			{python.StringKind, parsers.ClassString, "\"\"\"a\r\n# not a comment\n[b]\"\"\""},
			{python.BytesKind, parsers.ClassString, "Br'raw'"},
		},
	},
	{
		name:   "explicit continuation outside a literal and escaped newlines inside",
		source: "r'a\\\r\nb'\\\r\n'c\\\nd'",
		want: []piece{
			{python.StringKind, parsers.ClassString, "r'a\\\r\nb'"},
			{python.ContinuationKind, parsers.ClassSpace, "\\"},
			{python.NewlineKind, parsers.ClassSpace, "\r\n"},
			{python.StringKind, parsers.ClassString, "'c\\\nd'"},
		},
	},
	{
		name:   "numbers, names, delimiters and keyword",
		source: "if café:= (.2e+1J,0b_10,1_000.,09.0,0xF,00,...):",
		want: []piece{
			{"python:if", parsers.ClassKeyword, "if"},
			{python.SpaceKind, parsers.ClassSpace, " "},
			{python.IdentifierKind, parsers.ClassIdentifier, "café"},
			{"python::=", parsers.ClassOperator, ":="},
			{python.SpaceKind, parsers.ClassSpace, " "},
			{"python:(", parsers.ClassOpen, "("},
			{python.NumberKind, parsers.ClassNumber, ".2e+1J"},
			{"python:,", parsers.ClassSeparator, ","},
			{python.NumberKind, parsers.ClassNumber, "0b_10"},
			{"python:,", parsers.ClassSeparator, ","},
			{python.NumberKind, parsers.ClassNumber, "1_000."},
			{"python:,", parsers.ClassSeparator, ","},
			{python.NumberKind, parsers.ClassNumber, "09.0"},
			{"python:,", parsers.ClassSeparator, ","},
			{python.NumberKind, parsers.ClassNumber, "0xF"},
			{"python:,", parsers.ClassSeparator, ","},
			{python.NumberKind, parsers.ClassNumber, "00"},
			{"python:,", parsers.ClassSeparator, ","},
			{"python:...", parsers.ClassOperator, "..."},
			{"python:)", parsers.ClassClose, ")"},
			{"python::", parsers.ClassSeparator, ":"},
		},
	},
	{
		name:   "BOM and encoding declaration",
		source: "\xef\xbb\xbf\n\t# -*- coding: UTF_8 -*-\nx",
		want: []piece{
			{python.BOMKind, parsers.ClassSpace, "\xef\xbb\xbf"},
			{python.NewlineKind, parsers.ClassSpace, "\n"},
			{python.SpaceKind, parsers.ClassSpace, "\t"},
			{python.CommentKind, parsers.ClassComment, "# -*- coding: UTF_8 -*-"},
			{python.NewlineKind, parsers.ClassSpace, "\n"},
			{python.IdentifierKind, parsers.ClassIdentifier, "x"},
		},
	},
	{
		name:   "ignore encoding text after code or the second line",
		source: "x # coding=latin-1\n# coding=latin-1\n# coding=latin-1\n",
		want: []piece{
			{python.IdentifierKind, parsers.ClassIdentifier, "x"},
			{python.SpaceKind, parsers.ClassSpace, " "},
			{python.CommentKind, parsers.ClassComment, "# coding=latin-1"},
			{python.NewlineKind, parsers.ClassSpace, "\n"},
			{python.CommentKind, parsers.ClassComment, "# coding=latin-1"},
			{python.NewlineKind, parsers.ClassSpace, "\n"},
			{python.CommentKind, parsers.ClassComment, "# coding=latin-1"},
			{python.NewlineKind, parsers.ClassSpace, "\n"},
		},
	},
	{
		name:   "triple-quote edge cases and valid U+FFFD",
		source: "'''''' '''a\\'''b''' '''a\\'''' # \xef\xbf\xbd\n",
		want: []piece{
			{python.StringKind, parsers.ClassString, "''''''"},
			{python.SpaceKind, parsers.ClassSpace, " "},
			{python.StringKind, parsers.ClassString, "'''a\\'''b'''"},
			{python.SpaceKind, parsers.ClassSpace, " "},
			{python.StringKind, parsers.ClassString, "'''a\\''''"},
			{python.SpaceKind, parsers.ClassSpace, " "},
			{python.CommentKind, parsers.ClassComment, "# \xef\xbf\xbd"},
			{python.NewlineKind, parsers.ClassSpace, "\n"},
		},
	},
	{
		name:   "utf8 alias accepted without BOM",
		source: "# coding: utf8\nx",
		want: []piece{
			{python.CommentKind, parsers.ClassComment, "# coding: utf8"},
			{python.NewlineKind, parsers.ClassSpace, "\n"},
			{python.IdentifierKind, parsers.ClassIdentifier, "x"},
		},
	},
}

var malformedSamples = []struct {
	name     string
	source   string
	code     string
	spanText string
}{
	{"f-string with nested quotes", `[f"{d["x"]}" "suffix"]`, "unsupported-literal", `f"`},
	{"template string", `[Rt'''{d["x"]}''']`, "unsupported-literal", "Rt'''"},
	{"non-UTF-8 encoding", "#!python\n# coding: latin-1\nx = '\xe9'", "unsupported-encoding", "latin-1"},
	{"encoding conflicts with BOM", "\xef\xbb\xbf# coding: cp1252\n", "unsupported-encoding", "cp1252"},
	{"UTF-16 BOM", "\xff\xfex\x00", "unsupported-encoding", "\xff\xfe"},
	{"UTF-32 BOM", "\xff\xfe\x00\x00x\x00\x00\x00", "unsupported-encoding", "\xff\xfe\x00\x00"},
	{"invalid UTF-8 in literal", "'\xff'", "invalid-utf8", "\xff"},
	{"invalid UTF-8 in comment", "# \xe2\x82", "invalid-utf8", "\xe2"},
	{"NUL in comment", "# \x00", "nul", "\x00"},
	{"non-ASCII bytes literal", "b'é'", "non-ascii-bytes", "é"},
	{"unterminated short literal", "'broken\n'sentinel'", "unterminated-literal", "'broken"},
	{"unterminated triple literal", "'''open\r\n", "unterminated-literal", "'''open\r\n"},
	{"invalid numeric separator", "1__0", "invalid-number", "_"},
	{"numeric suffix", "0b12", "invalid-number", "0b1"},
	{"illegal character", "€", "illegal-character", "€"},
	{"valid U+FFFD outside literal is illegal not invalid-utf8", "\xef\xbf\xbd", "illegal-character", "\xef\xbf\xbd"},
	{"UTF-8 BOM rejects utf8 alias", "\xef\xbb\xbf# coding: utf8\n", "unsupported-encoding", "utf8"},
	{"UTF-16 BE BOM", "\xfe\xff\x00x", "unsupported-encoding", "\xfe\xff"},
	{"UTF-32 BE BOM", "\x00\x00\xfe\xff\x00\x00\x00x", "unsupported-encoding", "\x00\x00\xfe\xff"},
	{"coding cookie overrides incidental invalid UTF-8", "# \xff coding: latin-1\n", "unsupported-encoding", "latin-1"},
	{"base prefix without digit", "0b", "invalid-number", "0b"},
	{"leading zero nonzero integer", "01", "invalid-number", "01"},
	{"exponent without digit", "1e+", "invalid-number", "1e+"},
	{"exponent without digit before imaginary suffix", "1ej", "invalid-number", "1e"},
	{"signed exponent without digit before imaginary suffix", "1e+j", "invalid-number", "1e+"},
	{"fraction followed by underscore", "1._", "invalid-number", "1."},
	{"unicode identifier suffix on number", "123é", "invalid-number", "123"},
	{"unterminated triple quote ending in quotes and backslash", "'''a''\\", "unterminated-literal", "'''a''\\"},
}

func TestTokenBoundaries(t *testing.T) {
	p := newTokens(t)
	for _, test := range validSamples {
		t.Run(test.name, func(t *testing.T) {
			result, err := parsers.Collect(p.Parse(iotest.OneByteReader(strings.NewReader(test.source))))
			if err != nil || len(result.Diagnostics) != 0 {
				t.Fatalf("parse: diagnostics %v, error %v", result.Diagnostics, err)
			}
			if len(result.Tokens) != len(test.want) {
				t.Fatalf("got tokens %+v, want %+v", result.Tokens, test.want)
			}
			var offset int64
			for i, want := range test.want {
				end := offset + int64(len(want.text))
				token := result.Tokens[i]
				if token.Kind != want.kind || token.Class != want.class ||
					token.Start != offset || token.End != end || test.source[offset:end] != want.text {
					t.Errorf("token %d got %+v, want %s %s [%d,%d) for %q", i, token, want.kind, want.class, offset, end, want.text)
				}
				offset = end
			}
		})
	}
}

func TestDiagnostics(t *testing.T) {
	p := newTokens(t)
	for _, test := range malformedSamples {
		t.Run(test.name, func(t *testing.T) {
			result, err := parsers.Collect(p.Parse(iotest.OneByteReader(strings.NewReader(test.source))))
			if err != nil || len(result.Diagnostics) != 1 {
				t.Fatalf("parse: diagnostics %v, error %v", result.Diagnostics, err)
			}
			d := result.Diagnostics[0]
			if d.Code != "python:"+test.code || d.Stage != parsers.Lexical || test.source[d.Start:d.End] != test.spanText {
				t.Errorf("got %+v over %q, want %s over %q", d, test.source[d.Start:d.End], test.code, test.spanText)
			}
			if test.code == "unsupported-literal" || test.code == "unsupported-encoding" {
				for _, token := range result.Tokens {
					if token.Start >= d.End && token.Kind != python.OpaqueKind && token.Kind != python.NewlineKind {
						t.Errorf("unsupported source exposed token %+v after diagnostic", token)
					}
				}
			}
		})
	}
}

func TestNewConformance(t *testing.T) {
	parsertest.Run(t, python.New, parsertest.Options{
		Samples:    samples(),
		Large:      []byte("for cafés in range(1_000): # loop\r\n  print(['x' 'y', r'z'])\r\n"),
		OtherKinds: []string{python.IllegalKind, python.OpaqueKind},
	})
}

func TestNewTokenLimit(t *testing.T) {
	p := newTokens(t)
	input := "# " + strings.Repeat("x", python.MaxTokenBytes-2)
	if _, err := parsers.Collect(p.Parse(strings.NewReader(input))); err != nil {
		t.Fatalf("token at the limit: %v", err)
	}
	result, err := parsers.Collect(p.Parse(strings.NewReader("x\n" + input + "x")))
	if !errors.Is(err, parsers.ErrTokenTooLarge) || result.Revision != "" {
		t.Fatalf("token beyond the limit: revision %q, error %v", result.Revision, err)
	}
	want := []parsers.Token{
		{Kind: python.IdentifierKind, Class: parsers.ClassIdentifier, Start: 0, End: 1},
		{Kind: python.NewlineKind, Class: parsers.ClassSpace, Start: 1, End: 2},
	}
	if !reflect.DeepEqual(result.Tokens, want) {
		t.Fatalf("tokens before the limit error: got %v, want %v", result.Tokens, want)
	}

	// Exact MaxTokenBytes followed by a delimiter must succeed; one byte over
	// must fail with ErrTokenTooLarge.
	exactCases := []struct {
		name      string
		token     string
		wantKind  string
		wantClass parsers.Class
		delim     string
		delimKind string
	}{
		{"identifier", strings.Repeat("a", python.MaxTokenBytes), python.IdentifierKind, parsers.ClassIdentifier, "\n", python.NewlineKind},
		{"space", strings.Repeat(" ", python.MaxTokenBytes), python.SpaceKind, parsers.ClassSpace, "\n", python.NewlineKind},
		{"comment", "#" + strings.Repeat("x", python.MaxTokenBytes-1), python.CommentKind, parsers.ClassComment, "\n", python.NewlineKind},
		{"number", strings.Repeat("9", python.MaxTokenBytes), python.NumberKind, parsers.ClassNumber, "\n", python.NewlineKind},
		{"unterminated-string", "'" + strings.Repeat("a", python.MaxTokenBytes-1), python.StringKind, parsers.ClassString, "\n", python.NewlineKind},
	}
	for _, tc := range exactCases {
		t.Run("exact/"+tc.name, func(t *testing.T) {
			res, err := parsers.Collect(p.Parse(strings.NewReader(tc.token + tc.delim)))
			if err != nil {
				t.Fatalf("exact limit with delimiter failed: %v", err)
			}
			wantExact := []parsers.Token{
				{Kind: tc.wantKind, Class: tc.wantClass, Start: 0, End: python.MaxTokenBytes},
				{Kind: tc.delimKind, Class: parsers.ClassSpace, Start: python.MaxTokenBytes, End: python.MaxTokenBytes + int64(len(tc.delim))},
			}
			if !reflect.DeepEqual(res.Tokens, wantExact) {
				t.Fatalf("tokens = %+v, want %+v", res.Tokens, wantExact)
			}
			over := tc.token + tc.token[len(tc.token)-1:] + tc.delim
			if _, err := parsers.Collect(p.Parse(strings.NewReader(over))); !errors.Is(err, parsers.ErrTokenTooLarge) {
				t.Fatalf("one byte over limit: got err %v, want ErrTokenTooLarge", err)
			}
		})
	}
}

func TestOpaqueSplitAtTokenLimit(t *testing.T) {
	p := newTokens(t)
	// Multibyte boundary: f" (2) + 1,048,575 ASCII bytes + é (2) + LF (1).
	// The first opaque body must split at exact MaxTokenBytes (1,048,576),
	// leaving the remaining byte in the second opaque token before LF.
	input := `f"` + strings.Repeat("a", python.MaxTokenBytes-1) + "é\n"
	result, err := parsers.Collect(p.Parse(strings.NewReader(input)))
	if err != nil {
		t.Fatalf("opaque split: %v", err)
	}
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != "python:unsupported-literal" {
		t.Fatalf("diagnostics: got %+v", result.Diagnostics)
	}
	want := []parsers.Token{
		{Kind: python.OpaqueKind, Class: parsers.ClassOther, Start: 0, End: 2},
		{Kind: python.OpaqueKind, Class: parsers.ClassOther, Start: 2, End: 2 + python.MaxTokenBytes},
		{Kind: python.OpaqueKind, Class: parsers.ClassOther, Start: 2 + python.MaxTokenBytes, End: 2 + python.MaxTokenBytes + 1},
		{Kind: python.NewlineKind, Class: parsers.ClassSpace, Start: 2 + python.MaxTokenBytes + 1, End: 2 + python.MaxTokenBytes + 2},
	}
	if !reflect.DeepEqual(result.Tokens, want) {
		t.Fatalf("tokens = %+v, want %+v", result.Tokens, want)
	}
}

func TestMissingExponentBeforeImaginarySuffix(t *testing.T) {
	p := newTokens(t)
	cases := []struct {
		source   string
		tokEnd   int64
		diagEnd  int64
		diagText string
	}{
		{"1ej", 3, 2, "1e"},
		{"1e+j", 4, 3, "1e+"},
	}
	for _, tc := range cases {
		result, err := parsers.Collect(p.Parse(strings.NewReader(tc.source)))
		if err != nil {
			t.Fatalf("%q: %v", tc.source, err)
		}
		wantTokens := []parsers.Token{
			{Kind: python.NumberKind, Class: parsers.ClassNumber, Start: 0, End: tc.tokEnd},
		}
		if !reflect.DeepEqual(result.Tokens, wantTokens) {
			t.Fatalf("%q: tokens = %+v, want %+v", tc.source, result.Tokens, wantTokens)
		}
		if len(result.Diagnostics) != 1 {
			t.Fatalf("%q: diagnostics = %+v, want 1", tc.source, result.Diagnostics)
		}
		d := result.Diagnostics[0]
		if d.Code != "python:invalid-number" || d.Start != 0 || d.End != tc.diagEnd || tc.source[d.Start:d.End] != tc.diagText {
			t.Fatalf("%q: diagnostic = %+v (%q), want python:invalid-number [0,%d) (%q)",
				tc.source, d, tc.source[d.Start:d.End], tc.diagEnd, tc.diagText)
		}
	}
}

type countingErrReader struct {
	err   error
	calls int
}

func (r *countingErrReader) Read([]byte) (int, error) {
	r.calls++
	return 0, r.err
}

func TestWrappedEOFReaderError(t *testing.T) {
	p := newTokens(t)
	readErr := fmt.Errorf("read interrupted: %w", io.EOF)
	r := io.MultiReader(strings.NewReader("a = 1\n"), iotest.ErrReader(readErr))
	result, err := parsers.Collect(p.Parse(r))
	if !errors.Is(err, readErr) {
		t.Fatalf("error = %v, want wrapped %v", err, readErr)
	}
	if result.Revision != "" {
		t.Fatalf("unexpected revision %q after reader error", result.Revision)
	}
	if len(result.Tokens) == 0 || result.Tokens[len(result.Tokens)-1].Kind != python.NewlineKind {
		t.Fatalf("tokens before error = %+v, want trailing newline", result.Tokens)
	}
}

func TestBOMProbeDoesNotReadPastFirstToken(t *testing.T) {
	p := newTokens(t)
	failReader := &countingErrReader{err: errors.New("boom")}
	r := io.MultiReader(strings.NewReader("a\n"), failReader)
	var first parsers.Event
	var firstErr error
	seen := 0
	for ev, err := range p.Parse(r) {
		first = ev
		firstErr = err
		seen++
		break
	}
	if seen != 1 || firstErr != nil {
		t.Fatalf("first event = %+v, err = %v, seen = %d", first, firstErr, seen)
	}
	want := parsers.Token{Kind: python.IdentifierKind, Class: parsers.ClassIdentifier, Start: 0, End: 1}
	if first.Kind != parsers.TokenEvent || !reflect.DeepEqual(first.Token, want) {
		t.Fatalf("first event = %+v, want token %+v", first, want)
	}
	if failReader.calls != 0 {
		t.Fatalf("failure reader called %d times, want 0", failReader.calls)
	}
}

func TestWrappedEOFPartialLiteral(t *testing.T) {
	p := newTokens(t)
	readErr := fmt.Errorf("read interrupted: %w", io.EOF)
	failReader := &countingErrReader{err: readErr}
	r := io.MultiReader(strings.NewReader("x = 'open"), failReader)
	result, err := parsers.Collect(p.Parse(r))
	if !errors.Is(err, readErr) {
		t.Fatalf("error = %v, want wrapped %v", err, readErr)
	}
	if result.Revision != "" {
		t.Fatalf("unexpected revision %q after reader error", result.Revision)
	}
	if len(result.Diagnostics) != 0 {
		t.Fatalf("diagnostics = %+v, want none on reader error", result.Diagnostics)
	}
	wantTokens := []parsers.Token{
		{Kind: python.IdentifierKind, Class: parsers.ClassIdentifier, Start: 0, End: 1},
		{Kind: python.SpaceKind, Class: parsers.ClassSpace, Start: 1, End: 2},
		{Kind: "python:=", Class: parsers.ClassOperator, Start: 2, End: 3},
		{Kind: python.SpaceKind, Class: parsers.ClassSpace, Start: 3, End: 4},
	}
	if !reflect.DeepEqual(result.Tokens, wantTokens) {
		t.Fatalf("tokens = %+v, want %+v", result.Tokens, wantTokens)
	}
	if failReader.calls != 1 {
		t.Fatalf("failure reader called %d times, want 1", failReader.calls)
	}
}

func TestOpaqueByteCapDoesNotReadPastCompleteSpan(t *testing.T) {
	p := newTokens(t)
	readErr := errors.New("tail read error")
	prefix := `f"` + "é" + strings.Repeat("a", python.MaxTokenBytes-2)

	// Early-stopping caller receives opener + diagnostic + complete 1 MiB opaque
	// body with zero calls to the follow-up failing reader.
	failEarly := &countingErrReader{err: readErr}
	var events []parsers.Event
	for ev, err := range p.Parse(io.MultiReader(strings.NewReader(prefix), failEarly)) {
		if err != nil {
			t.Fatalf("unexpected early error: %v", err)
		}
		events = append(events, ev)
		if len(events) == 3 {
			break
		}
	}
	if len(events) != 3 {
		t.Fatalf("events = %+v, want 3", events)
	}
	wantBody := parsers.Token{Kind: python.OpaqueKind, Class: parsers.ClassOther, Start: 2, End: 2 + python.MaxTokenBytes}
	if events[2].Kind != parsers.TokenEvent || !reflect.DeepEqual(events[2].Token, wantBody) {
		t.Fatalf("third event = %+v, want token %+v", events[2], wantBody)
	}
	if failEarly.calls != 0 {
		t.Fatalf("early-stop failure reader called %d times, want 0", failEarly.calls)
	}

	// Full-range caller receives the same complete opaque span before the error.
	failFull := &countingErrReader{err: readErr}
	result, err := parsers.Collect(p.Parse(io.MultiReader(strings.NewReader(prefix), failFull)))
	if !errors.Is(err, readErr) {
		t.Fatalf("full-range error = %v, want %v", err, readErr)
	}
	if result.Revision != "" {
		t.Fatalf("unexpected revision %q after reader error", result.Revision)
	}
	wantTokens := []parsers.Token{
		{Kind: python.OpaqueKind, Class: parsers.ClassOther, Start: 0, End: 2},
		wantBody,
	}
	if !reflect.DeepEqual(result.Tokens, wantTokens) {
		t.Fatalf("full-range tokens = %+v, want %+v", result.Tokens, wantTokens)
	}
}

func TestNewLevels(t *testing.T) {
	for _, level := range []parsers.Level{parsers.Tokens, parsers.Grammar, parsers.Strict} {
		p, err := python.New(parsers.Config{Level: level})
		if err != nil || p == nil {
			t.Fatalf("New(%v) = (%v, %v), want non-nil parser and nil error", level, p, err)
		}
	}
	for _, level := range []parsers.Level{0, parsers.Recognize, parsers.Strict + 1} {
		p, err := python.New(parsers.Config{Level: level})
		if p != nil || !errors.Is(err, parsers.ErrUnsupportedLevel) {
			t.Fatalf("New(%v) = (%v, %v), want (nil, ErrUnsupportedLevel)", level, p, err)
		}
	}
}

func TestGrammarAndStrictStreamingBeforeEOFAndEarlyStop(t *testing.T) {
	for _, level := range []parsers.Level{parsers.Grammar, parsers.Strict} {
		t.Run(level.String(), func(t *testing.T) {
			p, err := python.New(parsers.Config{Level: level})
			if err != nil {
				t.Fatalf("New(%v): %v", level, err)
			}
			failReader := &countingErrReader{err: errors.New("should not read EOF")}
			r := io.MultiReader(strings.NewReader("x = 1\n"), failReader)
			var first parsers.Event
			var firstErr error
			seen := 0
			for ev, err := range p.Parse(r) {
				first = ev
				firstErr = err
				seen++
				break
			}
			if seen != 1 || firstErr != nil {
				t.Fatalf("first event = %+v, err = %v, seen = %d", first, firstErr, seen)
			}
			want := parsers.Token{Kind: python.IdentifierKind, Class: parsers.ClassIdentifier, Start: 0, End: 1}
			if first.Kind != parsers.TokenEvent || !reflect.DeepEqual(first.Token, want) {
				t.Fatalf("first event = %+v, want token %+v", first, want)
			}
			if failReader.calls != 0 {
				t.Fatalf("trailing reader called %d times, want 0 (early-stop must not read EOF)", failReader.calls)
			}
		})
	}
}

func TestLosslessTokenAndLexicalDiagnosticParityAcrossLevels(t *testing.T) {
	tokP, err := python.New(parsers.Config{Level: parsers.Tokens})
	if err != nil {
		t.Fatal(err)
	}
	gramP, err := python.New(parsers.Config{Level: parsers.Grammar})
	if err != nil {
		t.Fatal(err)
	}
	strictP, err := python.New(parsers.Config{Level: parsers.Strict})
	if err != nil {
		t.Fatal(err)
	}

	lexicalOnly := func(diags []parsers.Diagnostic) []parsers.Diagnostic {
		var out []parsers.Diagnostic
		for _, d := range diags {
			if d.Stage == parsers.Lexical {
				out = append(out, d)
			}
		}
		return out
	}

	for i, sample := range samples() {
		tokRes, tokErr := parsers.Collect(parsers.ParseText(tokP, sample))
		if tokErr != nil {
			t.Fatalf("sample %d Tokens err: %v", i, tokErr)
		}
		gramRes, gramErr := parsers.Collect(parsers.ParseText(gramP, sample))
		if gramErr != nil && !errors.Is(gramErr, p.ErrLimit) {
			t.Fatalf("sample %d Grammar err: %v", i, gramErr)
		}
		strictRes, strictErr := parsers.Collect(parsers.ParseText(strictP, sample))
		if errors.Is(gramErr, p.ErrLimit) {
			if !errors.Is(strictErr, p.ErrLimit) || errors.Is(strictErr, parsers.ErrNotValid) {
				t.Fatalf("sample %d: Grammar hit p.ErrLimit, Strict err = %v, want p.ErrLimit (not ErrNotValid)", i, strictErr)
			}
		} else if strictErr != nil && !errors.Is(strictErr, parsers.ErrNotValid) {
			t.Fatalf("sample %d Strict unexpected err: %v", i, strictErr)
		}

		if !reflect.DeepEqual(gramRes.Tokens, tokRes.Tokens) {
			t.Fatalf("sample %d: Grammar tokens differ from Tokens", i)
		}
		if !reflect.DeepEqual(strictRes.Tokens, tokRes.Tokens) {
			t.Fatalf("sample %d: Strict tokens differ from Tokens", i)
		}
		if !reflect.DeepEqual(lexicalOnly(gramRes.Diagnostics), tokRes.Diagnostics) {
			t.Fatalf("sample %d: Grammar lexical diagnostics %+v != Tokens %+v", i, lexicalOnly(gramRes.Diagnostics), tokRes.Diagnostics)
		}
		if !reflect.DeepEqual(lexicalOnly(strictRes.Diagnostics), tokRes.Diagnostics) {
			t.Fatalf("sample %d: Strict lexical diagnostics %+v != Tokens %+v", i, lexicalOnly(strictRes.Diagnostics), tokRes.Diagnostics)
		}
	}
}

func TestGrammarSyntaxDiagnosticsAndStrict(t *testing.T) {
	gramP, err := python.New(parsers.Config{Level: parsers.Grammar})
	if err != nil {
		t.Fatal(err)
	}
	strictP, err := python.New(parsers.Config{Level: parsers.Strict})
	if err != nil {
		t.Fatal(err)
	}

	validModules := []struct {
		name   string
		source string
	}{
		{"empty", ""},
		{"function_and_control_flow", "def add(a: int, b: int) -> int:\n    if a > 0:\n        return a + b\n    return b\n"},
		{"match_case_and_soft_keywords", "match = 1\ncase = 2\ntype = 3\nmatch cmd:\n    case [head, *tail]:\n        handle(head, tail)\n    case _:\n        pass\n"},
		{"comprehensions", "xs = [x * 2 for x in items if x > 0]\n"},
		{"valid_other_id_start_u2118", "\u2118 = 1\n"},
	}
	for _, tc := range validModules {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			gRes, gErr := parsers.Collect(parsers.ParseText(gramP, []byte(tc.source)))
			if gErr != nil {
				t.Fatalf("Grammar err: %v", gErr)
			}
			if gRes.Tree == nil {
				t.Fatal("Grammar returned nil Tree for valid module")
			}
			if len(gRes.Diagnostics) != 0 {
				t.Fatalf("Grammar diagnostics = %+v, want none", gRes.Diagnostics)
			}
			if string(gRes.Tree.Info().Span.Source) != gRes.Revision {
				t.Fatalf("tree source = %q, want revision %q", gRes.Tree.Info().Span.Source, gRes.Revision)
			}
			sRes, sErr := parsers.Collect(parsers.ParseText(strictP, []byte(tc.source)))
			if sErr != nil {
				t.Fatalf("Strict err: %v", sErr)
			}
			if sRes.Tree == nil || len(sRes.Diagnostics) != 0 || sRes.Revision != gRes.Revision {
				t.Fatalf("Strict result mismatch: tree=%v diags=%+v rev=%q", sRes.Tree != nil, sRes.Diagnostics, sRes.Revision)
			}
		})
	}

	invalidModules := []struct {
		name   string
		source string
	}{
		{"missing_colon", "if x\n    pass\n"},
		{"bad_unindent", "if x:\n    a = 1\n  b = 2\n"},
		{"mixed_tabs_spaces", "if True:\n\tpass\n        pass\n"},
		{"unclosed_paren", "x = (1 + 2\n"},
		{"out_of_slice_fstring", "x = f'hello {name}'\n"},
		{"invalid_number", "x = 01\n"},
		{"non_xid_other_id_start_u309b", "\u309b = 1\n"},
		{"non_xid_other_id_start_u309c", "\u309c = 1\n"},
	}
	for _, tc := range invalidModules {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			gRes, gErr := parsers.Collect(parsers.ParseText(gramP, []byte(tc.source)))
			if gErr != nil {
				t.Fatalf("Grammar must not yield Go error on malformed input, got %v", gErr)
			}
			if gRes.Tree != nil {
				t.Fatalf("Grammar returned non-nil Tree for invalid input %q", tc.source)
			}
			if gRes.Revision == "" {
				t.Fatal("Grammar missing Revision on rejected input")
			}
			var syntaxDiags []parsers.Diagnostic
			for _, d := range gRes.Diagnostics {
				if d.Stage == parsers.Syntax {
					syntaxDiags = append(syntaxDiags, d)
				}
			}
			if len(syntaxDiags) != 1 {
				t.Fatalf("syntax diagnostics = %+v, want 1", syntaxDiags)
			}
			sd := syntaxDiags[0]
			if sd.Code != python.SyntaxDiagnostic || sd.Start < 0 || sd.End < sd.Start || sd.End > int64(len(tc.source)) {
				t.Fatalf("unexpected syntax diagnostic %+v for len %d", sd, len(tc.source))
			}

			sRes, sErr := parsers.Collect(parsers.ParseText(strictP, []byte(tc.source)))
			var notValid *parsers.NotValidError
			if !errors.As(sErr, &notValid) || !errors.Is(sErr, parsers.ErrNotValid) {
				t.Fatalf("Strict err = %v, want *NotValidError", sErr)
			}
			if notValid.Revision != gRes.Revision || notValid.Diagnostics != len(gRes.Diagnostics) {
				t.Fatalf("NotValidError = %+v, want rev=%q diags=%d", notValid, gRes.Revision, len(gRes.Diagnostics))
			}
			if sRes.Revision != gRes.Revision {
				t.Fatalf("Strict Collect Revision = %q, want %q", sRes.Revision, gRes.Revision)
			}
		})
	}
}

func TestGrammarLexicalFailureSyntaxSpans(t *testing.T) {
	gramP, err := python.New(parsers.Config{Level: parsers.Grammar})
	if err != nil {
		t.Fatal(err)
	}
	strictP, err := python.New(parsers.Config{Level: parsers.Strict})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		source    string
		wantCode  string
		wantStart int64
		wantEnd   int64
	}{
		{
			name:      "invalid_utf8_byte",
			source:    "x = 1\ny = '\xff'\nz = 3\n",
			wantCode:  "python:invalid-utf8",
			wantStart: 11,
			wantEnd:   12,
		},
		{
			name:      "malformed_number_double_underscore",
			source:    "x = 1\ny = 12__3\nz = 3\n",
			wantCode:  "python:invalid-number",
			wantStart: 12,
			wantEnd:   13,
		},
		{
			name:      "non_ascii_bytes_literal",
			source:    "x = 1\ny = b'é'\nz = 3\n",
			wantCode:  "python:non-ascii-bytes",
			wantStart: 12,
			wantEnd:   14,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gRes, gErr := parsers.Collect(parsers.ParseText(gramP, []byte(tc.source)))
			if gErr != nil {
				t.Fatalf("Grammar err = %v, want nil", gErr)
			}
			if gRes.Revision == "" {
				t.Fatal("Grammar missing Revision")
			}
			if gRes.Tree != nil {
				t.Fatal("Grammar returned non-nil Tree")
			}
			if len(gRes.Diagnostics) != 2 {
				t.Fatalf("Grammar diagnostics = %+v, want 2 (lexical + syntax)", gRes.Diagnostics)
			}
			lexDiag := gRes.Diagnostics[0]
			if lexDiag.Code != tc.wantCode || lexDiag.Stage != parsers.Lexical || lexDiag.Start != tc.wantStart || lexDiag.End != tc.wantEnd {
				t.Fatalf("lexical diagnostic = %+v, want %s [%d,%d)", lexDiag, tc.wantCode, tc.wantStart, tc.wantEnd)
			}
			synDiag := gRes.Diagnostics[1]
			if synDiag.Code != python.SyntaxDiagnostic || synDiag.Stage != parsers.Syntax || synDiag.Start != tc.wantStart || synDiag.End != tc.wantEnd {
				t.Fatalf("syntax diagnostic = %+v, want python:syntax [%d,%d)", synDiag, tc.wantStart, tc.wantEnd)
			}

			sRes, sErr := parsers.Collect(parsers.ParseText(strictP, []byte(tc.source)))
			var notValid *parsers.NotValidError
			if !errors.As(sErr, &notValid) || !errors.Is(sErr, parsers.ErrNotValid) {
				t.Fatalf("Strict err = %v, want *NotValidError", sErr)
			}
			if notValid.Revision != gRes.Revision || notValid.Diagnostics != 2 {
				t.Fatalf("NotValidError = %+v, want rev=%q diags=2", notValid, gRes.Revision)
			}
			if sRes.Revision != gRes.Revision {
				t.Fatalf("Strict Collect Revision = %q, want %q", sRes.Revision, gRes.Revision)
			}
		})
	}
}

func TestNoRegexpOrBufioImports(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Clean(name), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if path == "regexp" || path == "bufio" {
				t.Errorf("%s imports forbidden package %q", name, path)
			}
		}
	}
}

func FuzzNewTokens(f *testing.F) {
	// The partition property assumes success. The test above covers the
	// separately permitted token-size error.
	parsertest.FuzzWithin(f, python.New, samples(), python.MaxTokenBytes)
}

func samples() [][]byte {
	inputs := [][]byte{nil}
	for _, test := range validSamples {
		inputs = append(inputs, []byte(test.source))
	}
	for _, test := range malformedSamples {
		inputs = append(inputs, []byte(test.source))
	}
	return inputs
}

func newTokens(t testing.TB) parsers.Parser {
	t.Helper()
	p, err := python.New(parsers.Config{Level: parsers.Tokens})
	if err != nil {
		t.Fatal(err)
	}
	return p
}
