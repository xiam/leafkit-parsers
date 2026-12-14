package sql_test

import (
	"errors"
	"testing"

	parsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/parsertest"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit/tree"
)

// malformedSQL is shared by the dialect tests: lexical and syntax errors and
// bytes that no scanner rule recognizes.
var malformedSQL = []string{
	"",
	"SELECT foo FORM bar",
	"SELECT 'unterminated",
	"SELECT \"unterminated\nFROM t",
	"SELECT a FROM t /* unterminated",
	"SELECT @x, #y FROM t",
	"SELECT a\x00b FROM \xff\xfe t",
	"SELECT a FROM t; ;;",
	"\xe2\x82",
}

func samples(tb testing.TB, malformed []string, paths ...string) [][]byte {
	inputs := parsertest.Corpus(tb, "sql", paths...)
	for _, text := range malformed {
		inputs = append(inputs, []byte(text))
	}
	return inputs
}

func TestNewConformance(t *testing.T) {
	parsertest.Run(t, sql.New, parsertest.Options{
		Samples:    samples(t, malformedSQL, "testdata/common.json"),
		Large:      []byte("SELECT u.id, 'name' AS n FROM app.users AS u WHERE u.age >= 21.5; -- note\n"),
		OtherKinds: []string{string(sql.UnknownToken)},
	})
}

func TestNewGrammarMatchesParse(t *testing.T) {
	parsertest.CheckGrammar(t, sql.New, samples(t, malformedSQL, "testdata/common.json"), func(id tree.SourceID, text string) (tree.Node, error) {
		return sql.Parse(sql.NewSnapshot(id, text))
	})
}

func TestNewRecognizeUnsupported(t *testing.T) {
	parser, err := sql.New(parsers.Config{Level: parsers.Recognize})
	if parser != nil || !errors.Is(err, parsers.ErrUnsupportedLevel) {
		t.Fatalf("New(Recognize) = %v, %v; want ErrUnsupportedLevel", parser, err)
	}
}

func TestNewClasses(t *testing.T) {
	parser, err := sql.New(parsers.Config{Level: parsers.Tokens})
	if err != nil {
		t.Fatal(err)
	}
	input := "SELECT a.b, 'x', \"q\", 1.5 FROM (t) WHERE a <> 2; -- c\n@"
	result, err := parsers.Collect(parsers.ParseText(parser, []byte(input)))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, token := range result.Tokens {
		got = append(got, input[token.Start:token.End]+"="+string(token.Class))
	}
	want := []string{
		"SELECT=keyword", " =space", "a=identifier", ".=separator", "b=identifier", ",=separator", " =space",
		"'x'=string", ",=separator", " =space", "\"q\"=identifier", ",=separator", " =space", "1.5=number", " =space",
		"FROM=keyword", " =space", "(=open", "t=identifier", ")=close", " =space", "WHERE=keyword", " =space",
		"a=identifier", " =space", "<>=operator", " =space", "2=number", ";=separator", " =space", "-- c=comment",
		"\n=space", "@=other",
	}
	if len(got) != len(want) {
		t.Fatalf("tokens\n got: %q\nwant: %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("token %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestNewLexicalDiagnostics(t *testing.T) {
	parser, err := sql.New(parsers.Config{Level: parsers.Tokens})
	if err != nil {
		t.Fatal(err)
	}
	result, err := parsers.Collect(parsers.ParseText(parser, []byte("SELECT 'abc\nFROM \"t")))
	if err != nil {
		t.Fatal(err)
	}
	want := []parsers.Diagnostic{
		{Code: string(sql.UnterminatedStringToken), Stage: parsers.Lexical, Start: 7, End: 11, Message: "string is not terminated"},
		{Code: string(sql.UnterminatedNameToken), Stage: parsers.Lexical, Start: 17, End: 19, Message: "quoted name is not terminated"},
	}
	if len(result.Diagnostics) != len(want) {
		t.Fatalf("diagnostics %+v, want %+v", result.Diagnostics, want)
	}
	for i := range want {
		if result.Diagnostics[i] != want[i] {
			t.Errorf("diagnostic %d: %+v, want %+v", i, result.Diagnostics[i], want[i])
		}
	}
}

func TestNewTokenTooLarge(t *testing.T) {
	parser, err := sql.New(parsers.Config{Level: parsers.Tokens})
	if err != nil {
		t.Fatal(err)
	}
	input := parsertest.Fill(sql.MaxRetainedBytes+1, "'", "x", "'")
	_, err = parsers.Collect(parsers.ParseText(parser, input))
	if !errors.Is(err, parsers.ErrTokenTooLarge) {
		t.Fatalf("got %v, want ErrTokenTooLarge", err)
	}
	// Four tokens of MaxTokenBytes in a row fit in the retained input.
	var four []byte
	for range 4 {
		four = append(four, parsertest.Fill(sql.MaxTokenBytes, "'", "x", "'")...)
	}
	if _, err := parsers.Collect(parsers.ParseText(parser, four)); err != nil {
		t.Fatalf("four tokens of MaxTokenBytes failed: %v", err)
	}
}

func FuzzNewTokens(f *testing.F) {
	parsertest.Fuzz(f, sql.New, samples(f, malformedSQL, "testdata/common.json"))
}
