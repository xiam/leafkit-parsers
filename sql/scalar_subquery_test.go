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

func requireScalarProjection(t *testing.T, snap *sql.Snapshot, selectNode *sql.Select, queryText, alias string) *sql.Select {
	t.Helper()
	projections := selectNode.Projections()
	require.Len(t, projections, 1)
	projection := projections[0].(*sql.Projection)
	subquery := projection.One("expression").(*sql.ScalarSubquery)
	require.Equal(t, sql.ScalarSubqueryKind, subquery.Info().Kind)
	query := subquery.Query()
	require.NotNil(t, query)
	require.Equal(t, []tree.Node{query}, subquery.Field("query"))
	child, ok := subquery.Child(0)
	require.True(t, ok)
	require.Same(t, query, child)
	_, ok = subquery.Child(1)
	require.False(t, ok)

	start := selectNode.Info().Span.Start + len("SELECT")
	end := start + len(" ("+queryText+")")
	require.Equal(t, tree.Span{Source: snap.ID(), Start: start, End: end}, subquery.Info().Span)
	require.Equal(t, tree.Span{Source: snap.ID(), Start: start + 2, End: end - 1}, query.Info().Span)
	raw, err := snap.Raw(subquery.Info().Span)
	require.NoError(t, err)
	require.Equal(t, " ("+queryText+")", raw)

	name := projection.One("alias").(*sql.Lexeme)
	aliasStart := end + len(" AS ")
	require.Equal(t, alias, name.Value())
	require.Equal(t, tree.Span{Source: snap.ID(), Start: aliasStart, End: aliasStart + len(alias)}, name.Range())
	require.Equal(t, tree.Span{Source: snap.ID(), Start: start, End: name.Range().End}, projection.Info().Span)
	return query
}

func requireSelectFrom(t *testing.T, sel *sql.Select, name string) {
	t.Helper()
	if name == "" {
		require.Nil(t, sel.From())
		require.Empty(t, sel.Field("from"))
		return
	}
	require.NotNil(t, sel.From())
	require.Equal(t, name, sel.From().Name().Parts()[0].Value())
}

func TestScalarSubqueryProjections(t *testing.T) {
	for _, d := range projectionOnlyDialects {
		for _, tc := range []struct {
			name, query, from                    string
			bodyFrom                             string
			nestedQuery, nestedFrom, nestedAlias string
			value, valueAlias                    string
			tables                               []string
		}{
			{name: "upstream roles", query: "SELECT id FROM u", from: "t", bodyFrom: "u", value: "id", tables: []string{"u", "t"}},
			{name: "nested named tables", query: "SELECT (SELECT id FROM v) AS n FROM u", from: "t",
				bodyFrom: "u", nestedQuery: "SELECT id FROM v", nestedFrom: "v", nestedAlias: "n", value: "id", tables: []string{"v", "u", "t"}},
			{name: "projection-only host", query: "SELECT id FROM u", bodyFrom: "u", value: "id", tables: []string{"u"}},
			{name: "projection-only nesting", query: "SELECT (SELECT 1) AS x", from: "t",
				nestedQuery: "SELECT 1", nestedAlias: "x", value: "1", tables: []string{"t"}},
			{name: "projection-only body", query: "SELECT 1", from: "t", value: "1", tables: []string{"t"}},
			{name: "independent aliases", query: "SELECT 1 AS x", from: "t", value: "1", valueAlias: "x", tables: []string{"t"}},
		} {
			t.Run(d.name+"/"+tc.name, func(t *testing.T) {
				text := "SELECT (" + tc.query + ") AS k"
				if tc.from != "" {
					text += " FROM " + tc.from
				}
				snap := snapshot(text)
				root := d.parseBoth(t, text)
				require.Empty(t, sql.Diagnostics(root))
				requireScriptKinds(t, root, sql.SelectKind)
				stmt, _ := root.Child(0)
				outer := stmt.(*sql.Select)
				requireSelectFrom(t, outer, tc.from)
				inner := requireScalarProjection(t, snap, outer, tc.query, "k")
				requireSelectFrom(t, inner, tc.bodyFrom)
				if tc.nestedQuery != "" {
					inner = requireScalarProjection(t, snap, inner, tc.nestedQuery, tc.nestedAlias)
					requireSelectFrom(t, inner, tc.nestedFrom)
				}
				require.Len(t, inner.Projections(), 1)
				projection := inner.Projections()[0].(*sql.Projection)
				var value *sql.Lexeme
				if tc.value == "id" {
					value = projection.One("expression").(*sql.Identifier).Parts()[0]
					require.Equal(t, sql.NameKind, value.Info().Kind)
				} else {
					value = projection.One("expression").(*sql.Lexeme)
					require.Equal(t, sql.NumberKind, value.Info().Kind)
				}
				start := inner.Info().Span.Start + len("SELECT ")
				require.Equal(t, tc.value, value.Raw())
				require.Equal(t, tree.Span{Source: snap.ID(), Start: start, End: start + len(tc.value)}, value.Range())
				if tc.valueAlias == "" {
					require.Empty(t, projection.Field("alias"))
				} else {
					alias := projection.One("alias").(*sql.Lexeme)
					aliasStart := value.Range().End + len(" AS ")
					require.Equal(t, tc.valueAlias, alias.Value())
					require.Equal(t, tree.Span{Source: snap.ID(), Start: aliasStart, End: aliasStart + len(tc.valueAlias)}, alias.Range())
				}

				var names []string
				for _, table := range sql.Tables(root) {
					name := table.Name().Parts()[0]
					names = append(names, name.Value())
					start := strings.LastIndex(text, "FROM "+name.Raw()) + len("FROM ")
					require.Equal(t, tree.Span{Source: snap.ID(), Start: start, End: start + len(name.Raw())}, name.Range())
				}
				require.Equal(t, tc.tables, names)
				printed, err := d.print(root)
				require.NoError(t, err)
				require.Equal(t, text, printed)
				fresh := d.parseBoth(t, printed)
				require.Empty(t, sql.Diagnostics(fresh))
				require.Equal(t, sql.Canonical(root), sql.Canonical(fresh))
			})
		}
	}
}

func TestScalarSubqueryBoundaries(t *testing.T) {
	const scalar = "SELECT (SELECT id FROM u) AS k FROM t"
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			for _, input := range []string{
				"SELECT *",
				"SELECT (SELECT *) AS k FROM t",
				"SELECT (SELECT id FROM u) + 1 AS k FROM t",
				"SELECT 1 + (SELECT id FROM u) AS k FROM t",
				"SELECT a FROM t WHERE a = (SELECT id FROM u)",
				"SELECT a FROM t WHERE (SELECT id FROM u) = a",
				"SELECT a FROM t INNER JOIN v ON v.a = (SELECT id FROM u)",
			} {
				require.NotEmpty(t, sql.Diagnostics(d.parseBoth(t, input)), input)
			}
			root := d.parseBoth(t, "SELECT (a + b) * c AS k FROM t")
			require.Empty(t, sql.Diagnostics(root))
			stmt, _ := root.Child(0)
			product := stmt.(*sql.Select).Projections()[0].(*sql.Projection).One("expression").(*sql.Binary)
			require.IsType(t, &sql.Group{}, product.Left())

			// Both projection list paths can combine a scalar subquery with ordinary values.
			for _, input := range []string{
				"SELECT 1, (SELECT 2), 3",
				"SELECT *, (SELECT 2), 3 FROM t",
				"SELECT (SELECT 1 -- inner trivia\n) AS k",
			} {
				require.Empty(t, sql.Diagnostics(d.parseBoth(t, input)), input)
			}
		})
	}

	postgres, mysql := projectionOnlyDialects[0], projectionOnlyDialects[1]
	for _, tc := range []struct {
		yes, no scriptDialect
		text    string
	}{
		{postgres, mysql, "SELECT (SELECT DISTINCT ON (id) id FROM u LIMIT 1) AS k FROM t"},
		{mysql, postgres, "SELECT (SELECT id FROM `u` STRAIGHT_JOIN v) AS k FROM t"},
	} {
		root := tc.yes.parseBoth(t, tc.text)
		require.Empty(t, sql.Diagnostics(root))
		require.NotEmpty(t, sql.Diagnostics(tc.no.parseBoth(t, tc.text)))
		printed, err := tc.yes.print(root)
		require.NoError(t, err)
		fresh := tc.yes.parseBoth(t, printed)
		require.Empty(t, sql.Diagnostics(fresh))
		require.Equal(t, sql.Canonical(root), sql.Canonical(fresh))
	}

	require.NotEmpty(t, sql.Diagnostics(parse(t, scalar, false)))
	root, err := tsql.Parse(snapshot(scalar))
	require.NoError(t, err)
	require.NotEmpty(t, sql.Diagnostics(root))
	root = postgres.parseBoth(t, scalar)
	for _, print := range []func(tree.Node) (string, error){sql.Print, tsql.Print} {
		_, err = print(root)
		require.Error(t, err)
	}
}

func TestScalarSubqueryRecovery(t *testing.T) {
	const sentinel = "SELECT id FROM sentinel"
	for _, d := range projectionOnlyDialects {
		for _, tc := range []struct {
			name, body, suffix string
			found              p.TokenKind
		}{
			{"FROM-bearing", "SELECT 'a''λ' AS x FROM u WHERE id = 1", " AS k FROM t", sql.Keyword("AS")},
			{"projection-only", "SELECT 'a''λ' AS x", "", sql.Symbol(";")},
		} {
			t.Run(d.name+"/"+tc.name, func(t *testing.T) {
				const head = "SELECT ("
				closeAt := len(head + tc.body)
				tail := tc.suffix + "; " + sentinel
				original := head + tc.body + ")" + tail
				brokenText := head + tc.body + tail
				root := d.parseBoth(t, original)
				require.Empty(t, sql.Diagnostics(root))
				printed, err := d.print(root)
				require.NoError(t, err)
				require.Equal(t, original, printed)
				requireScriptKinds(t, d.parseBoth(t, brokenText), errorKind, sql.SelectKind)

				session, err := p.OpenEdit(original, d.edit)
				require.NoError(t, err)
				first := session.Current()
				require.Empty(t, first.Diagnostics())
				broken, err := session.Apply(p.Edit{Base: first.Revision(), Start: closeAt, End: closeAt + 1})
				require.NoError(t, err)
				require.Equal(t, brokenText, broken.Snapshot().Text())
				requireScriptKinds(t, broken.Root(), errorKind, sql.SelectKind)
				require.Len(t, broken.Diagnostics(), 1)
				problem := broken.Diagnostics()[0].Problem
				require.Equal(t, tc.found, problem.Found.Token.Kind)
				require.Contains(t, problem.Expected, p.Kind(sql.Symbol(")")))
				at := closeAt + len(tail) - len(strings.TrimLeft(tail, " "))
				require.Equal(t, at, problem.Found.Point.Start)

				repaired, err := session.Apply(p.Edit{Base: broken.Revision(), Start: closeAt, End: closeAt, Text: ")"})
				require.NoError(t, err)
				require.Empty(t, repaired.Diagnostics())
				require.Equal(t, original, repaired.Snapshot().Text())
				require.NotEqual(t, first.Snapshot().ID(), repaired.Snapshot().ID())
				require.Equal(t, original, first.Snapshot().Text())
				require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(repaired.Root()))

				for _, result := range []p.EditResult[tree.Node]{first, broken, repaired} {
					snap := result.Snapshot()
					last, ok := result.Root().Child(1)
					require.True(t, ok)
					requireSelectFrom(t, last.(*sql.Select), "sentinel")
					require.Equal(t, tree.Span{Source: snap.ID(), Start: len(snap.Text()) - len(sentinel) - 1, End: len(snap.Text())}, last.Info().Span)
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

				stmt, _ := first.Root().Child(0)
				sub := stmt.(*sql.Select).Projections()[0].(*sql.Projection).One("expression").(*sql.ScalarSubquery)
				literal := sub.Query().Projections()[0].(*sql.Projection).One("expression").(*sql.Lexeme)
				require.Equal(t, "'a''λ'", literal.Raw())
				require.Equal(t, "a'λ", literal.Value())
				literalStart := len(head + "SELECT ")
				require.Equal(t, tree.Span{Source: first.Snapshot().ID(), Start: literalStart, End: literalStart + len("'a''λ'")}, literal.Range())
			})
		}
	}
}

func TestScalarSubqueryQuoteRecovery(t *testing.T) {
	const text = "SELECT (SELECT id FROM u WHERE id = \"λ\n) AS k FROM t; SELECT id FROM sentinel"
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			root := d.parseBoth(t, text)
			requireScriptKinds(t, root, sql.SelectKind, sql.SelectKind)
			stmt, _ := root.Child(0)
			subquery := stmt.(*sql.Select).Projections()[0].(*sql.Projection).One("expression").(*sql.ScalarSubquery)
			where := subquery.Query().One("where").(*sql.Comparison)
			diagnostics := sql.Diagnostics(root)
			require.Len(t, diagnostics, 1)
			require.Same(t, diagnostics[0], where.One("right"))
			require.Equal(t, "quoted-operand", diagnostics[0].Slot())
			found := diagnostics[0].Problem().Found
			require.Equal(t, sql.UnterminatedNameToken, found.Token.Kind)
			require.Equal(t, strings.IndexByte(text, '"'), found.Point.Start)
			_, err := d.print(root)
			require.Error(t, err)
		})
	}
}
