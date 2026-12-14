package postgresql_test

import (
	parsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/parsertest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
	"github.com/xiam/leafkit-parsers/sql"
	pg "github.com/xiam/leafkit-parsers/sql/postgresql"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

func TestNestedFunctionCallChildren(t *testing.T) {
	for _, query := range []string{"SELECT f(g, g())", "SELECT f(g(x), y)"} {
		root := parse(t, query, false)
		require.Empty(t, sql.Diagnostics(root))
		outer := calls(root)[0]
		require.Len(t, outer.Arguments(), 2)
		require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: 7, End: len(query)}, outer.Info().Span)
		require.Equal(t, "f", outer.Name().Value())
		if strings.Contains(query, "g, g()") {
			scalar := outer.Arguments()[0].(*sql.Identifier)
			require.Equal(t, "g", scalar.Parts()[0].Value())
			require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: 9, End: 10}, scalar.Info().Span)
			inner := outer.Arguments()[1].(*pg.FunctionCall)
			require.Empty(t, inner.Arguments())
			require.Equal(t, "g", inner.Name().Value())
			require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: 12, End: 15}, inner.Info().Span)
			require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: 12, End: 13}, inner.Name().Range())
		} else {
			inner := outer.Arguments()[0].(*pg.FunctionCall)
			require.Equal(t, "g", inner.Name().Value())
			require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: 9, End: 13}, inner.Info().Span)
			require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: 9, End: 10}, inner.Name().Range())
			x := inner.Arguments()[0].(*sql.Identifier)
			require.Equal(t, "x", x.Parts()[0].Value())
			require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: 11, End: 12}, x.Parts()[0].Range())
			y := outer.Arguments()[1].(*sql.Identifier)
			require.Equal(t, "y", y.Parts()[0].Value())
			// Scalar reduction spans keep inherited leading trivia; token ranges do not.
			require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: 14, End: 16}, y.Info().Span)
			require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: 15, End: 16}, y.Parts()[0].Range())
		}
		for i, want := range append([]tree.Node{outer.Name()}, outer.Arguments()...) {
			got, ok := outer.Child(i)
			require.True(t, ok)
			require.Same(t, want, got)
		}
		_, ok := outer.Child(3)
		require.False(t, ok)
	}
}

func TestNestedFunctionCallTrivia(t *testing.T) {
	const query = "SELECT f /* outer */ ( g /* inner */ (x), /* gap */ g() ) AS z FROM t"
	root := parse(t, query, false)
	require.Empty(t, sql.Diagnostics(root))
	require.Equal(t, sql.Canonical(root), sql.Canonical(parse(t, query, true)))
	outer := calls(root)[0]
	require.Len(t, outer.Arguments(), 2)
	for i, text := range []string{"g /* inner */ (x)", "g()"} {
		inner := outer.Arguments()[i].(*pg.FunctionCall)
		start := strings.Index(query, text)
		require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: start, End: start + len(text)}, inner.Info().Span)
		require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: start, End: start + 1}, inner.Name().Range())
	}
	text, err := pg.Print(root)
	require.NoError(t, err)
	require.Equal(t, "SELECT f(g(x), g()) AS z FROM t", text)
	require.Equal(t, sql.Canonical(root), sql.Canonical(parse(t, text, false)))
}

func TestNestedFunctionCallBoundaries(t *testing.T) {
	for _, expr := range []string{"f(g(x+1))", "f(g() AS x)", "f(g((x)))", "f(g(x => 1))", "f(left(x,1))", "f(s.g(x))", `f("g"(x))`, "f(g(x)) + 1", "f(g(x),)", "f(g(x)", "f(g(x"} {
		for _, suffix := range []string{"", " FROM t"} {
			query := "SELECT " + expr + suffix
			root := parse(t, query, false)
			require.NotEmpty(t, sql.Diagnostics(root), query)
			require.Equal(t, sql.Canonical(root), sql.Canonical(parse(t, query, true)))
		}
	}
	for _, query := range []string{"SELECT x FROM t WHERE f(g(x)) = 1", "SELECT x FROM t INNER JOIN u ON f(g(x)) = 1", "SELECT x FROM t ORDER BY f(g(x))", "SELECT DISTINCT ON (f(g(x))) x FROM t", "SELECT x FROM t WHERE x BETWEEN f(g(x)) AND 2"} {
		require.NotEmpty(t, sql.Diagnostics(parse(t, query, false)), query)
	}
}

func TestNestedFunctionCallEditRepair(t *testing.T) {
	const original = "SELECT f(g /* inner */ (x), y) AS z FROM t; SELECT id FROM sentinel"
	editor, err := p.OpenEdit(original, pg.EditBinding)
	require.NoError(t, err)
	first := editor.Current()
	require.Empty(t, first.Diagnostics())
	oldInner := calls(first.Root())[1]
	cut := strings.Index(original, ")")
	broken, err := editor.Apply(p.Edit{Base: first.Revision(), Start: cut, End: cut + 1})
	require.NoError(t, err)
	require.NotEmpty(t, broken.Diagnostics())
	require.Equal(t, []string{"sentinel"}, tableValues(broken.Root()))
	require.LessOrEqual(t, broken.Diagnostics()[0].Problem.Span.End, strings.Index(broken.Snapshot().Text(), ";"))
	fresh, err := pg.Parse(sql.NewSnapshot(broken.Snapshot().ID(), broken.Snapshot().Text()))
	require.NoError(t, err)
	require.Equal(t, sql.Canonical(fresh), sql.Canonical(broken.Root()))
	require.Equal(t, sql.Diagnostics(fresh)[0].Problem(), broken.Diagnostics()[0].Problem)
	repaired, err := editor.Apply(p.Edit{Base: broken.Revision(), Start: cut, End: cut, Text: ")"})
	require.NoError(t, err)
	require.Empty(t, repaired.Diagnostics())
	fresh, err = pg.Parse(sql.NewSnapshot(repaired.Snapshot().ID(), original))
	require.NoError(t, err)
	require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(repaired.Root()))
	require.Equal(t, sql.Canonical(fresh), sql.Canonical(repaired.Root()))
	require.Equal(t, sql.Canonical(repaired.Root()), sql.Canonical(parse(t, original, true)))
	inner := calls(repaired.Root())[1]
	require.Equal(t, repaired.Snapshot().ID(), inner.Info().Span.Source)
	require.Equal(t, oldInner.Info().Span.Start, inner.Info().Span.Start)
	require.Equal(t, oldInner.Info().Span.End, inner.Info().Span.End)
	raw, err := first.Snapshot().Slice(oldInner.Info().Span)
	require.NoError(t, err)
	require.Equal(t, "g /* inner */ (x)", raw)
	_, err = repaired.Snapshot().Slice(oldInner.Info().Span)
	require.Error(t, err)
}

func TestNestedFunctionCallChunkedIterator(t *testing.T) {
	parser, err := pg.New(parsers.Config{Level: parsers.Grammar})
	require.NoError(t, err)
	for _, query := range []string{"SELECT f(g, g())", "SELECT f( g /* gap */ (h(t.x), 2), y) AS z FROM t", "SELECT f(g(x, y) AS z FROM t; SELECT id FROM sentinel"} {
		result, err := parsers.Collect(parser.Parse(iotest.OneByteReader(strings.NewReader(query))))
		require.NoError(t, err)
		require.NotNil(t, result.Tree)
		fresh, err := pg.Parse(sql.NewSnapshot(result.Tree.Info().Span.Source, query))
		require.NoError(t, err)
		parsertest.SameTree(t, result.Tree, fresh)
		require.Equal(t, sql.Canonical(fresh), sql.Canonical(result.Tree))
		require.Equal(t, len(sql.Diagnostics(fresh)), len(result.Diagnostics))
	}
}
