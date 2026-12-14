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

func TestDerivedTableRoles(t *testing.T) {
	for _, d := range projectionOnlyDialects {
		for _, tc := range []struct {
			projection, body, join, source string
			scalar                         bool
			names                          []string
		}{
			{"q.id", "SELECT id FROM t", "", "t", false, []string{"t"}},
			{"q.k", "SELECT (SELECT id FROM u) AS k", "", "u", true, []string{"u"}},
			{"q.id", "SELECT id FROM t INNER JOIN u ON t.id = u.id", " INNER JOIN v ON q.id = v.id", "t", false, []string{"t", "u", "v"}},
		} {
			t.Run(d.name+"/"+tc.body, func(t *testing.T) {
				head := "SELECT " + tc.projection + " FROM"
				relationText := " (" + tc.body + ") AS q"
				input := head + relationText + tc.join
				snap := snapshot(input)
				root := d.parseBoth(t, input)
				require.Empty(t, sql.Diagnostics(root))
				requireScriptKinds(t, root, sql.SelectKind)
				first, _ := root.Child(0)
				outer := first.(*sql.Select)
				require.Nil(t, outer.From())
				derived := outer.DerivedFrom()
				require.NotNil(t, derived)
				require.Same(t, derived, outer.One("from"))
				require.Equal(t, sql.DerivedTableKind, derived.Info().Kind)
				relationSpan := tree.Span{Source: snap.ID(), Start: len(head), End: len(head + relationText)}
				require.Equal(t, relationSpan, derived.Info().Span)
				raw, err := snap.Raw(relationSpan)
				require.NoError(t, err)
				require.Equal(t, relationText, raw)

				inner := derived.Query()
				require.NotNil(t, inner)
				require.Same(t, inner, derived.One("query"))
				bodyStart := len(head) + len(" (")
				require.Equal(t, tree.Span{Source: snap.ID(), Start: bodyStart, End: bodyStart + len(tc.body)}, inner.Info().Span)
				alias := derived.Alias()
				require.NotNil(t, alias)
				require.Same(t, alias, derived.One("alias"))
				require.Equal(t, "q", alias.Value())
				require.Equal(t, tree.Span{Source: snap.ID(), Start: relationSpan.End - 1, End: relationSpan.End}, alias.Range())
				queryChild, ok := derived.Child(0)
				require.True(t, ok)
				require.Same(t, inner, queryChild)
				aliasChild, ok := derived.Child(1)
				require.True(t, ok)
				require.Same(t, alias, aliasChild)
				_, ok = derived.Child(2)
				require.False(t, ok)

				parts := outer.Projections()[0].(*sql.Projection).One("expression").(*sql.Identifier).Parts()
				require.Equal(t, tc.projection, parts[0].Value()+"."+parts[1].Value())
				if tc.scalar {
					requireSelectFrom(t, inner, "")
					inner = requireScalarProjection(t, snap, inner, "SELECT id FROM u", "k")
				}
				requireSelectFrom(t, inner, tc.source)
				require.Nil(t, inner.DerivedFrom())
				var names []string
				for _, table := range sql.Tables(root) {
					require.NotNil(t, table.Name())
					name := table.Name().Parts()[0]
					names = append(names, name.Value())
					prefix := "FROM "
					if len(names) > 1 {
						prefix = "JOIN "
					}
					start := strings.Index(input, prefix+name.Raw()) + len(prefix)
					require.Equal(t, tree.Span{Source: snap.ID(), Start: start, End: start + len(name.Raw())}, name.Range())
				}
				require.Equal(t, tc.names, names)

				printed, err := d.print(root)
				require.NoError(t, err)
				require.Equal(t, input, printed)
				reparsed := d.parseBoth(t, printed)
				require.Empty(t, sql.Diagnostics(reparsed))
				require.Equal(t, sql.Canonical(root), sql.Canonical(reparsed))
			})
		}
	}
}

func TestDerivedTableBoundaries(t *testing.T) {
	const derived = "SELECT q.id FROM (SELECT id FROM t) AS q"
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			for _, input := range []string{
				"SELECT id FROM (SELECT id FROM t)",
				"SELECT q.id FROM (SELECT id FROM t) q",
				"SELECT q.id FROM (SELECT id FROM t) AS",
				"SELECT q.id FROM (SELECT id FROM t) AS q(id)",
				"SELECT q.id FROM LATERAL (SELECT id FROM t) AS q",
				"SELECT q.id FROM t INNER JOIN (SELECT id FROM u) AS q ON t.id = q.id",
				"SELECT q.id FROM t STRAIGHT_JOIN (SELECT id FROM u) AS q",
			} {
				require.NotEmpty(t, sql.Diagnostics(d.parseBoth(t, input)), input)
			}
			const incomplete = "SELECT q.id FROM (SELECT id FROM t; SELECT id FROM sentinel"
			root := d.parseBoth(t, incomplete)
			requireScriptKinds(t, root, errorKind, sql.SelectKind)
			diagnostics := sql.Diagnostics(root)
			require.Len(t, diagnostics, 1)
			problem := diagnostics[0].Problem()
			require.Equal(t, strings.IndexByte(incomplete, ';'), problem.Found.Point.Start)
			require.Contains(t, problem.Expected, p.Kind(sql.Symbol(")")))
			sentinel, _ := root.Child(1)
			requireSelectFrom(t, sentinel.(*sql.Select), "sentinel")

			named := d.parseBoth(t, "SELECT t.id FROM t INNER JOIN u ON t.id = u.id")
			stmt, _ := named.Child(0)
			require.Nil(t, stmt.(*sql.Select).DerivedFrom())
			require.Equal(t, "t", stmt.(*sql.Select).From().Name().Parts()[0].Value())
			tables := sql.Tables(named)
			require.Len(t, tables, 2)
			require.Equal(t, "t", tables[0].Name().Parts()[0].Value())
			require.Equal(t, "u", tables[1].Name().Parts()[0].Value())
		})
	}

	require.NotEmpty(t, sql.Diagnostics(parse(t, derived, false)))
	root, err := tsql.Parse(snapshot(derived))
	require.NoError(t, err)
	require.NotEmpty(t, sql.Diagnostics(root))
	root = projectionOnlyDialects[0].parseBoth(t, derived)
	for _, print := range []func(tree.Node) (string, error){
		sql.Print, tsql.Print, func(n tree.Node) (string, error) { return sql.PrintWithScalarSubqueries(n, nil) },
	} {
		_, err = print(root)
		require.Error(t, err)
	}
}

func TestDerivedTableRecovery(t *testing.T) {
	const body = "SELECT id FROM t WHERE id = 1"
	const head = "SELECT \"λ\".id FROM (" + body
	const suffix = "; SELECT id FROM sentinel"
	const input = head + ") AS \"λ\"" + suffix
	for _, d := range projectionOnlyDialects {
		for _, tc := range []struct {
			name    string
			start   int
			removed string
			found   p.TokenKind
			expect  p.TokenKind
		}{
			{"closing delimiter", len(head), ")", sql.Keyword("AS"), sql.Symbol(")")},
			{"explicit alias", len(head) + 1, " AS \"λ\"", sql.Symbol(";"), sql.Keyword("AS")},
		} {
			t.Run(d.name+"/"+tc.name, func(t *testing.T) {
				root := d.parseBoth(t, input)
				require.Empty(t, sql.Diagnostics(root))
				printed, err := d.print(root)
				require.NoError(t, err)
				require.Equal(t, input, printed)

				session, err := p.OpenEdit(input, d.edit)
				require.NoError(t, err)
				first := session.Current()
				require.Empty(t, first.Diagnostics())
				end := tc.start + len(tc.removed)
				brokenText := input[:tc.start] + input[end:]
				broken, err := session.Apply(p.Edit{Base: first.Revision(), Start: tc.start, End: end})
				require.NoError(t, err)
				require.Equal(t, brokenText, broken.Snapshot().Text())
				requireScriptKinds(t, d.parseBoth(t, brokenText), errorKind, sql.SelectKind)
				requireScriptKinds(t, broken.Root(), errorKind, sql.SelectKind)
				require.Len(t, broken.Diagnostics(), 1)
				problem := broken.Diagnostics()[0].Problem
				require.Equal(t, tc.found, problem.Found.Token.Kind)
				require.Contains(t, problem.Expected, p.Kind(tc.expect))
				remaining := brokenText[tc.start:]
				at := len(brokenText) - len(strings.TrimLeft(remaining, " "))
				require.Equal(t, at, problem.Found.Point.Start)

				repaired, err := session.Apply(p.Edit{Base: broken.Revision(), Start: tc.start, End: tc.start, Text: tc.removed})
				require.NoError(t, err)
				require.Empty(t, repaired.Diagnostics())
				require.Equal(t, input, repaired.Snapshot().Text())
				require.NotEqual(t, first.Snapshot().ID(), repaired.Snapshot().ID())
				require.Equal(t, input, first.Snapshot().Text())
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

				for _, result := range []p.EditResult[tree.Node]{first, repaired} {
					stmt, _ := result.Root().Child(0)
					alias := stmt.(*sql.Select).DerivedFrom().Alias()
					require.Equal(t, "λ", alias.Value())
					require.Equal(t, tree.Span{Source: result.Snapshot().ID(), Start: len(head + ") AS "), End: len(input) - len(suffix)}, alias.Range())
				}
			})
		}
	}
}
