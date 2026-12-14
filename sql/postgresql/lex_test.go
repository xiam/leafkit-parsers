package postgresql_test

import (
	"io"
	"slices"
	"strings"
	"testing"

	scan "github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/leafkit-parsers/sql/postgresql"
)

type pgToken struct {
	kind scan.TokenType
	text string
}

func scanPG(t *testing.T, input string) []pgToken {
	t.Helper()
	cur := cursor.NewReader(strings.NewReader(input))
	s := postgresql.Scanner(cur)
	var out []pgToken
	for {
		tok, err := s.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("scanner.Next() error: %v", err)
		}
		span := tok.Span()
		out = append(out, pgToken{
			kind: tok.Type(),
			text: input[span.Start().ByteOffset():span.End().ByteOffset()],
		})
	}
}

func TestScannerProsaDollarNameAndGuards(t *testing.T) {
	got := scanPG(t, "SELECT$tag$ LIMIT$1 LIMIT ſelect $tag$hello$tag$")
	want := []pgToken{
		{"postgres:dollar-name", "SELECT$tag$"},
		{"sql:space", " "},
		{"postgres:dollar-name", "LIMIT$1"},
		{"sql:space", " "},
		{"postgres:LIMIT", "LIMIT"},
		{"sql:space", " "},
		{"sql:SELECT", "ſelect"},
		{"sql:space", " "},
		{"postgres:dollar-string", "$tag$hello$tag$"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("tokens mismatch:\ngot:  %#v\nwant: %#v", got, want)
	}
}

type pgSpannedToken struct {
	kind  scan.TokenType
	start int
	end   int
	text  string
}

func scanPGSpanned(t *testing.T, input string) []pgSpannedToken {
	t.Helper()
	cur := cursor.NewReader(strings.NewReader(input))
	s := postgresql.Scanner(cur)
	var out []pgSpannedToken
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
		out = append(out, pgSpannedToken{
			kind:  tok.Type(),
			start: start,
			end:   end,
			text:  input[start:end],
		})
	}
}

func TestScannerKeywordUnicodeFoldingAndDollarGuardSpans(t *testing.T) {
	// Verifies ASCII mixed-case keywords, Unicode simple-fold equivalents (U+017F ſ,
	// 2 UTF-8 bytes), and PostgreSQL's '$'-extended continuation guard.
	input := "SeLeCt \u017felect lImIt AnD oR SELECT$tag$ LIMIT$1 AND$x OR$0 $tag$body$tag$"
	got := scanPGSpanned(t, input)
	want := []pgSpannedToken{
		{kind: "sql:SELECT", start: 0, end: 6, text: "SeLeCt"},
		{kind: "sql:space", start: 6, end: 7, text: " "},
		{kind: "sql:SELECT", start: 7, end: 14, text: "\u017felect"},
		{kind: "sql:space", start: 14, end: 15, text: " "},
		{kind: "postgres:LIMIT", start: 15, end: 20, text: "lImIt"},
		{kind: "sql:space", start: 20, end: 21, text: " "},
		{kind: "sql:AND", start: 21, end: 24, text: "AnD"},
		{kind: "sql:space", start: 24, end: 25, text: " "},
		{kind: "sql:OR", start: 25, end: 27, text: "oR"},
		{kind: "sql:space", start: 27, end: 28, text: " "},
		{kind: "postgres:dollar-name", start: 28, end: 39, text: "SELECT$tag$"},
		{kind: "sql:space", start: 39, end: 40, text: " "},
		{kind: "postgres:dollar-name", start: 40, end: 47, text: "LIMIT$1"},
		{kind: "sql:space", start: 47, end: 48, text: " "},
		{kind: "postgres:dollar-name", start: 48, end: 53, text: "AND$x"},
		{kind: "sql:space", start: 53, end: 54, text: " "},
		{kind: "postgres:dollar-name", start: 54, end: 58, text: "OR$0"},
		{kind: "sql:space", start: 58, end: 59, text: " "},
		{kind: "postgres:dollar-string", start: 59, end: 73, text: "$tag$body$tag$"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("spanned tokens mismatch:\ngot:  %#v\nwant: %#v", got, want)
	}
}
