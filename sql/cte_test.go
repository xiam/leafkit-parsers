package sql_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/tsql"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

const (
	oneCTE = "WITH q(k) AS (SELECT id FROM t) SELECT k FROM q"
	twoCTE = "WITH q(k) AS (SELECT id FROM t), r(a, b) AS (SELECT k, k FROM q) SELECT a, b FROM r"
)

func TestCTERoles(t *testing.T) {
	type entry struct {
		source, name, body, from string
		columns, projections     []string
	}
	q := entry{"q(k) AS (SELECT id FROM t)", "q", "SELECT id FROM t", "t", []string{"k"}, []string{"id"}}
	r := entry{"r(a, b) AS (SELECT k, k FROM q)", "r", "SELECT k, k FROM q", "q", []string{"a", "b"}, []string{"k", "k"}}
	for _, d := range projectionOnlyDialects {
		for _, tc := range []struct {
			input, outerFrom string
			entries          []entry
			outerProjections []string
			tables           []string
		}{
			{oneCTE, "q", []entry{q}, []string{"k"}, []string{"t", "q"}},
			{twoCTE, "r", []entry{q, r}, []string{"a", "b"}, []string{"t", "q", "r"}},
		} {
			t.Run(d.name+"/"+tc.outerFrom, func(t *testing.T) {
				root := d.parseBoth(t, tc.input)
				require.Empty(t, sql.Diagnostics(root))
				requireScriptKinds(t, root, sql.SelectKind)
				stmt, _ := root.Child(0)
				outer := stmt.(*sql.Select)
				snap := snapshot(tc.input)
				require.Equal(t, tree.Span{Source: snap.ID(), End: len(tc.input)}, outer.Info().Span)
				requireSelectFrom(t, outer, tc.outerFrom)
				requireCTEProjectionNames(t, outer, tc.outerProjections)
				with := outer.With()
				require.NotNil(t, with)
				first, _ := outer.Child(0)
				require.Same(t, with, first)
				require.Same(t, with, outer.One("with"))
				entries := with.Entries()
				require.Len(t, entries, len(tc.entries))
				lastText := tc.entries[len(tc.entries)-1].source
				withEnd := strings.Index(tc.input, lastText) + len(lastText)
				require.Equal(t, tree.Span{Source: snap.ID(), End: withEnd}, with.Info().Span)
				for i, want := range tc.entries {
					cte := entries[i]
					child, _ := with.Child(i)
					require.Same(t, child, cte)
					nameStart := strings.Index(tc.input, want.source)
					start := nameStart - 1 // production span includes the leading space
					require.Equal(t, tree.Span{Source: snap.ID(), Start: start, End: nameStart + len(want.source)}, cte.Info().Span)
					require.Equal(t, want.name, cte.Name().Value())
					require.Equal(t, tree.Span{Source: snap.ID(), Start: nameStart, End: nameStart + len(want.name)}, cte.Name().Range())
					columns := cte.Columns()
					require.Len(t, columns, len(want.columns))
					columnStart := nameStart + len(want.name) + 1
					for j, name := range want.columns {
						require.Equal(t, name, columns[j].Value())
						require.Equal(t, tree.Span{Source: snap.ID(), Start: columnStart, End: columnStart + len(name)}, columns[j].Range())
						columnStart += len(name) + len(", ")
					}
					columns[0] = nil
					require.Equal(t, want.columns[0], cte.Columns()[0].Value())

					body := cte.Query()
					bodyStart := nameStart + strings.Index(want.source, want.body)
					require.Equal(t, tree.Span{Source: snap.ID(), Start: bodyStart, End: bodyStart + len(want.body)}, body.Info().Span)
					require.Nil(t, body.With())
					requireSelectFrom(t, body, want.from)
					requireCTEProjectionNames(t, body, want.projections)
				}
				entries[0] = nil
				require.Equal(t, "q", with.Entries()[0].Name().Value())
				var names []string
				for _, table := range sql.Tables(root) {
					names = append(names, table.Name().Parts()[0].Value())
				}
				require.Equal(t, tc.tables, names)
				requireCTERoundTrip(t, d, root, tc.input)
			})
		}
	}
}

func requireCTEProjectionNames(t *testing.T, query *sql.Select, names []string) {
	t.Helper()
	projections := query.Projections()
	require.Len(t, projections, len(names))
	for i, node := range projections {
		identifier := node.(*sql.Projection).One("expression").(*sql.Identifier)
		require.Len(t, identifier.Parts(), 1)
		require.Equal(t, names[i], identifier.Parts()[0].Value())
	}
}

func requireCTERoundTrip(t *testing.T, d scriptDialect, root tree.Node, expected string) {
	t.Helper()
	text, err := d.print(root)
	require.NoError(t, err)
	require.Equal(t, expected, text)
	fresh := d.parseBoth(t, text)
	require.Empty(t, sql.Diagnostics(fresh))
	require.Equal(t, sql.Canonical(root), sql.Canonical(fresh))
}

func TestCTECompositionAndBoundaries(t *testing.T) {
	const body = "SELECT (SELECT id FROM t) AS k"
	const input = "with \"Qλ\" AS (" + body + ") SELECT q.k FROM (SELECT k FROM \"Qλ\") AS q"
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			root := d.parseBoth(t, input)
			require.Empty(t, sql.Diagnostics(root))
			stmt, _ := root.Child(0)
			outer := stmt.(*sql.Select)
			cte := outer.With().Entries()[0]
			require.Equal(t, "Qλ", cte.Name().Value())
			require.Equal(t, tree.Span{Source: snapshot(input).ID(), Start: 5, End: len("with \"Qλ\"")}, cte.Name().Range())
			require.Empty(t, cte.Columns())
			requireSelectFrom(t, cte.Query(), "")
			requireSelectFrom(t, requireScalarProjection(t, snapshot(input), cte.Query(), "SELECT id FROM t", "k"), "t")
			requireSelectFrom(t, outer.DerivedFrom().Query(), "Qλ")
			requireCTERoundTrip(t, d, root, "WITH"+input[4:])

			const named = "SELECT within_name FROM withhold"
			root = d.parseBoth(t, named)
			require.Empty(t, sql.Diagnostics(root))
			stmt, _ = root.Child(0)
			require.Nil(t, stmt.(*sql.Select).With())
			requireSelectFrom(t, stmt.(*sql.Select), "withhold")
			requireCTERoundTrip(t, d, root, named)

			variants := []string{
				"WITHIN q AS (SELECT 1) SELECT 1",
				"WITH$tag$ q AS (SELECT 1) SELECT 1",
				"\"WITH\" q AS (SELECT 1) SELECT 1",
				"WITH a AS (WITH b AS (SELECT 1) SELECT 1) SELECT 1",
				"SELECT (WITH a AS (SELECT 1) SELECT 1)",
				"SELECT q.id FROM (WITH a AS (SELECT id FROM t) SELECT id FROM a) AS q",
				"WITH RECURSIVE a AS (SELECT 1) SELECT 1",
				"WITH a AS MATERIALIZED (SELECT 1) SELECT 1",
				"WITH a AS (DELETE FROM t) SELECT 1",
			}
			for _, invalid := range variants {
				require.NotEmpty(t, sql.Diagnostics(d.parseBoth(t, invalid)), invalid)
			}
			projectionOnly := d.parseBoth(t, "WITH a AS (SELECT 1) SELECT (SELECT 2)")
			require.Empty(t, sql.Diagnostics(projectionOnly))
			requireCTERoundTrip(t, d, projectionOnly, "WITH a AS (SELECT 1) SELECT (SELECT 2)")
		})
	}

	require.NotEmpty(t, sql.Diagnostics(parse(t, oneCTE, false)))
	root, err := tsql.Parse(snapshot(oneCTE))
	require.NoError(t, err)
	require.NotEmpty(t, sql.Diagnostics(root))
	root = projectionOnlyDialects[0].parseBoth(t, oneCTE)
	for _, print := range []func(tree.Node) (string, error){
		sql.Print, tsql.Print, func(n tree.Node) (string, error) { return sql.PrintWithDerivedTables(n, nil) },
	} {
		_, err = print(root)
		require.Error(t, err)
	}
}

func TestCTERecovery(t *testing.T) {
	const prefix = "WITH \"Qλ\"(k) AS (SELECT id FROM t"
	const suffix = "; SELECT id FROM sentinel"
	const text = prefix + ") SELECT k FROM \"Qλ\"" + suffix
	const closing = len(prefix)
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			for _, part := range []string{
				"WITH",
				"WITH a AS (SELECT 1),",
				"WITH a(k, ) AS (SELECT 1) SELECT 1",
				prefix,
			} {
				input := part + suffix
				root := d.parseBoth(t, input)
				requireScriptKinds(t, root, errorKind, sql.SelectKind)
				require.Len(t, sql.Diagnostics(root), 1)
				sentinel, _ := root.Child(1)
				requireSelectFrom(t, sentinel.(*sql.Select), "sentinel")
			}

			session, err := p.OpenEdit(text, d.edit)
			require.NoError(t, err)
			first := session.Current()
			require.Empty(t, first.Diagnostics())
			broken, err := session.Apply(p.Edit{Base: first.Revision(), Start: closing, End: closing + 1})
			require.NoError(t, err)
			requireScriptKinds(t, broken.Root(), errorKind, sql.SelectKind)
			require.Len(t, broken.Diagnostics(), 1)
			problem := broken.Diagnostics()[0].Problem
			require.Equal(t, sql.Keyword("SELECT"), problem.Found.Token.Kind)
			require.Equal(t, closing+1, problem.Found.Point.Start)
			require.Contains(t, problem.Expected, p.Kind(sql.Symbol(")")))

			repaired, err := session.Apply(p.Edit{Base: broken.Revision(), Start: closing, End: closing, Text: ")"})
			require.NoError(t, err)
			require.Empty(t, repaired.Diagnostics())
			require.Equal(t, text, repaired.Snapshot().Text())
			require.NotEqual(t, first.Snapshot().ID(), repaired.Snapshot().ID())
			require.Equal(t, text, first.Snapshot().Text())
			require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(repaired.Root()))

			for _, result := range []p.EditResult[tree.Node]{first, broken, repaired} {
				snap := result.Snapshot()
				last, ok := result.Root().Child(1)
				require.True(t, ok)
				requireSelectFrom(t, last.(*sql.Select), "sentinel")
				require.Equal(t, tree.Span{Source: snap.ID(), Start: len(snap.Text()) - len(suffix) + 1, End: len(snap.Text())}, last.Info().Span)
				fresh, err := d.parse(sql.NewSnapshot(snap.ID(), snap.Text()))
				require.NoError(t, err)
				require.NoError(t, tree.Validate(result.Root()))
				require.Equal(t, sql.Canonical(fresh), sql.Canonical(result.Root()))
				require.Equal(t, regions(t, fresh), regions(t, result.Root()))
				var diagnostics []p.Diagnostic
				for _, leaf := range sql.Diagnostics(fresh) {
					diagnostics = append(diagnostics, p.Diagnostic{Slot: leaf.Slot(), Problem: leaf.Problem()})
				}
				require.Equal(t, diagnostics, result.Diagnostics())
			}
		})
	}
}
