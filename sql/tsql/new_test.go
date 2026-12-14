package tsql_test

import (
	"errors"
	"testing"

	parsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/parsertest"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/tsql"
	"github.com/xiam/leafkit/tree"
)

var malformed = []string{
	"",
	"SELECT foo FORM bar",
	"SELECT 'unterminated",
	"SELECT \"unterminated\nFROM t",
	"SELECT a FROM t /* unterminated",
	"SELECT @x, #y FROM t",
	"SELECT a\x00b FROM \xff\xfe t",
	"SELECT a FROM t; ;;",
	"\xe2\x82",
	"SELECT [unterminated",
}

func newSamples(tb testing.TB) [][]byte {
	inputs := parsertest.Corpus(tb, "sql", "../testdata/common.json", "testdata/dialect.json")
	for _, text := range malformed {
		inputs = append(inputs, []byte(text))
	}
	return inputs
}

func TestNewConformance(t *testing.T) {
	parsertest.Run(t, tsql.New, parsertest.Options{
		Samples:    newSamples(t),
		Large:      []byte("SELECT TOP (5) u.id, [name] AS n FROM app.users AS u WHERE u.age >= 21.5; -- note\n"),
		OtherKinds: []string{string(sql.UnknownToken)},
	})
}

func TestNewGrammarMatchesParse(t *testing.T) {
	parsertest.CheckGrammar(t, tsql.New, newSamples(t), func(id tree.SourceID, text string) (tree.Node, error) {
		return tsql.Parse(sql.NewSnapshot(id, text))
	})
}

func TestNewRecognizeUnsupported(t *testing.T) {
	parser, err := tsql.New(parsers.Config{Level: parsers.Recognize})
	if parser != nil || !errors.Is(err, parsers.ErrUnsupportedLevel) {
		t.Fatalf("New(Recognize) = %v, %v; want ErrUnsupportedLevel", parser, err)
	}
}

func FuzzNewTokens(f *testing.F) {
	parsertest.Fuzz(f, tsql.New, newSamples(f))
}
