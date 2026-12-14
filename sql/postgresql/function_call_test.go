package postgresql_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/mysql"
	pg "github.com/xiam/leafkit-parsers/sql/postgresql"
	"github.com/xiam/leafkit-parsers/sql/tsql"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

func calls(root tree.Node) []*pg.FunctionCall {
	var result []*pg.FunctionCall
	for node := range tree.Walk(root) {
		if n, ok := node.(*pg.FunctionCall); ok {
			result = append(result, n)
		}
	}
	return result
}
func TestFunctionCalls(t *testing.T) {
	for _, query := range []string{
		"SELECT f()", "SELECT f() FROM t", "SELECT f(x, 2) AS result", "SELECT f(t.x, 'can''t', $q$λ$q$) AS result FROM t",
		"SELECT F$tail(x)", "SELECT left$tail(x)", "SELECT aborted()", "SELECT (SELECT f(x)) FROM t", "SELECT (SELECT f())", "SELECT id, f(2) FROM t",
		"WITH c AS (SELECT f()) SELECT f(x) FROM c", "SELECT f() UNION SELECT g(2)", "SELECT f(g, g())", "SELECT f(g(x), y)", "SELECT f( g( h(t.x), 2 ), y) AS result FROM t",
	} {
		t.Run(query, func(t *testing.T) {
			root := parse(t, query, false)
			require.Empty(t, sql.Diagnostics(root))
			require.NotEmpty(t, calls(root))
			require.Equal(t, sql.Canonical(root), sql.Canonical(parse(t, query, true)))
			text, err := pg.Print(root)
			require.NoError(t, err)
			require.Equal(t, sql.Canonical(root), sql.Canonical(parse(t, text, false)))
			for _, call := range calls(root) {
				span := call.Info().Span
				require.Equal(t, ')', rune(query[span.End-1]))
				require.True(t, strings.HasPrefix(query[span.Start:span.End], call.Name().Raw()))
				for _, arg := range call.Arguments() {
					require.GreaterOrEqual(t, arg.Info().Span.Start, span.Start)
					require.LessOrEqual(t, arg.Info().Span.End, span.End)
				}
			}
		})
	}
	root := parse(t, "SELECT F(t.x, 2, 'λ') FROM t", false)
	call := calls(root)[0]
	require.Equal(t, "f", call.Name().Value())
	require.Equal(t, "F", call.Name().Raw())
	require.Len(t, call.Arguments(), 3)
	require.IsType(t, &sql.Identifier{}, call.Arguments()[0])
	require.Equal(t, "2", call.Arguments()[1].(*sql.Lexeme).Value())
	require.Equal(t, "λ", call.Arguments()[2].(*sql.Lexeme).Value())
	args := call.Arguments()
	args[0] = nil
	require.NotNil(t, call.Arguments()[0])
	require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: 7, End: 22}, call.Info().Span)
}

func TestFunctionCallExclusions(t *testing.T) {
	for _, expr := range []string{
		"coalesce(a,b)", "nullif(a,b)", "greatest(a,b)", "left(x,1)", "abort()", "ABORT()", "select()",
		"s.f(x)", `"f"(x)`, "f(x => 1)", "f(x := 1)", "f(x+1)", "f((x))", "f((SELECT x))", "f()*2", "f(*)", "f(DISTINCT x)", "f(x ORDER BY x)", "f(x) OVER ()", "f(x)::int",
		"f(,)", "f(x,)", "f( x", "λ()",
	} {
		for _, suffix := range []string{"", " FROM t"} {
			query := "SELECT " + expr + suffix
			t.Run(query, func(t *testing.T) {
				root := parse(t, query, false)
				require.NotEmpty(t, sql.Diagnostics(root))
				require.Equal(t, sql.Canonical(root), sql.Canonical(parse(t, query, true)))
			})
		}
	}
	for _, query := range []string{
		"SELECT x FROM t WHERE f(x) = 1", "SELECT x FROM t INNER JOIN u ON f(x) = 1", "SELECT x FROM t ORDER BY f(x)", "SELECT DISTINCT ON (f(x)) x FROM t", "SELECT x FROM t WHERE x BETWEEN f(1) AND 2",
	} {
		require.NotEmpty(t, sql.Diagnostics(parse(t, query, false)), query)
	}
	// Keyword classification is local to call names, leaving ordinary scalar
	// identifiers and keyword-prefix names unchanged.
	for _, query := range []string{"SELECT abort FROM t", "SELECT left FROM t", "SELECT f$tail FROM t"} {
		require.Empty(t, sql.Diagnostics(parse(t, query, false)), query)
	}
	// Only PostgreSQL opts into the new projection arm.
	for _, query := range []string{"SELECT f()", "SELECT f(x, 2) FROM t"} {
		for _, parseOther := range []func(*sql.Snapshot) (tree.Node, error){sql.Parse, mysql.Parse, tsql.Parse} {
			root, err := parseOther(sql.NewSnapshot("other", query))
			require.NoError(t, err)
			require.NotEmpty(t, sql.Diagnostics(root))
		}
	}
}

func TestFunctionCallEditRepair(t *testing.T) {
	const original = "SELECT f(t.x, 'λ') FROM t; SELECT id FROM sentinel"
	editor, err := p.OpenEdit(original, pg.EditBinding)
	require.NoError(t, err)
	first := editor.Current()
	require.Empty(t, first.Diagnostics())
	oldCall := calls(first.Root())[0]
	cut := strings.Index(original, ")")
	broken, err := editor.Apply(p.Edit{Base: first.Revision(), Start: cut, End: cut + 1})
	require.NoError(t, err)
	require.NotEmpty(t, broken.Diagnostics())
	require.Equal(t, strings.Index(broken.Snapshot().Text(), "FROM t"), broken.Diagnostics()[0].Problem.Found.Point.Start)
	require.LessOrEqual(t, broken.Diagnostics()[0].Problem.Span.End, strings.Index(broken.Snapshot().Text(), ";"))
	require.Equal(t, []string{"sentinel"}, tableValues(broken.Root()))
	fresh, err := pg.Parse(sql.NewSnapshot(broken.Snapshot().ID(), broken.Snapshot().Text()))
	require.NoError(t, err)
	require.Equal(t, sql.Canonical(fresh), sql.Canonical(broken.Root()))
	require.Equal(t, sql.Diagnostics(fresh)[0].Problem(), broken.Diagnostics()[0].Problem)
	repaired, err := editor.Apply(p.Edit{Base: broken.Revision(), Start: cut, End: cut, Text: ")"})
	require.NoError(t, err)
	require.Empty(t, repaired.Diagnostics())
	require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(repaired.Root()))
	require.Equal(t, sql.Canonical(repaired.Root()), sql.Canonical(parse(t, original, true)))
	oldRaw, err := first.Snapshot().Slice(oldCall.Info().Span)
	require.NoError(t, err)
	require.Equal(t, "f(t.x, 'λ')", oldRaw)
	_, err = repaired.Snapshot().Slice(oldCall.Info().Span)
	require.Error(t, err)
	repairedCall := calls(repaired.Root())[0]
	require.Equal(t, repaired.Snapshot().ID(), repairedCall.Info().Span.Source)
	require.Equal(t, oldCall.Info().Span.Start, repairedCall.Info().Span.Start)
	require.Equal(t, oldCall.Info().Span.End, repairedCall.Info().Span.End)
}
func tableValues(root tree.Node) []string {
	var result []string
	for _, table := range sql.Tables(root) {
		result = append(result, table.Name().Parts()[0].Value())
	}
	return result
}

// The scoped host Scalar is the existing operand rule. Call-name keyword
// filtering intentionally does not reinterpret or restrict argument names.
func TestFunctionKeywordArguments(t *testing.T) {
	for _, query := range []string{`SELECT f(ALL)`, `SELECT f(NOT)`, `SELECT f(x, VARIADIC) FROM t`, `SELECT f("ALL")`, `SELECT f(t.variadic)`} {
		t.Run(query, func(t *testing.T) {
			root := parse(t, query, false)
			require.Empty(t, sql.Diagnostics(root))
			require.Equal(t, sql.Canonical(root), sql.Canonical(parse(t, query, true)))
			for _, arg := range calls(root)[0].Arguments() {
				require.IsType(t, &sql.Identifier{}, arg)
			}
			text, err := pg.Print(root)
			require.NoError(t, err)
			require.Equal(t, sql.Canonical(root), sql.Canonical(parse(t, text, false)))
		})
	}
}
