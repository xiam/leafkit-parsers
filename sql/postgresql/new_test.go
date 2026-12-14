package postgresql_test

import (
	"errors"
	"testing"

	parsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/parsertest"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/postgresql"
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
	"SELECT $tag$ unterminated",
	"SELECT $$ x",
	"SELECT $1$",
}

func newSamples(tb testing.TB) [][]byte {
	inputs := parsertest.Corpus(tb, "sql", "../testdata/common.json", "testdata/postgres.json")
	for _, text := range append([]string{"SELECT f(g, g())", "SELECT f(g(x), y) FROM t", "SELECT f()", "SELECT f(t.x, 2, $$λ$$) AS v FROM t", "SELECT f(x,)", "SELECT f(x FROM t; SELECT id FROM sentinel"}, malformed...) {
		inputs = append(inputs, []byte(text))
	}
	return inputs
}

func TestNewConformance(t *testing.T) {
	parsertest.Run(t, postgresql.New, parsertest.Options{
		Samples:    newSamples(t),
		Large:      []byte("SELECT u.id, $tag$ body $tag$ AS n FROM app.users AS u WHERE u.age >= 21.5 LIMIT 10; -- note\n"),
		OtherKinds: []string{string(sql.UnknownToken)},
	})
}

func TestNewGrammarMatchesParse(t *testing.T) {
	parsertest.CheckGrammar(t, postgresql.New, newSamples(t), func(id tree.SourceID, text string) (tree.Node, error) {
		return postgresql.Parse(sql.NewSnapshot(id, text))
	})
}

func TestNewRecognizeUnsupported(t *testing.T) {
	parser, err := postgresql.New(parsers.Config{Level: parsers.Recognize})
	if parser != nil || !errors.Is(err, parsers.ErrUnsupportedLevel) {
		t.Fatalf("New(Recognize) = %v, %v; want ErrUnsupportedLevel", parser, err)
	}
}

func FuzzNewTokens(f *testing.F) {
	parsertest.Fuzz(f, postgresql.New, newSamples(f))
}
