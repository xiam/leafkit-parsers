package sql_test

import (
	"strings"
	"testing"

	p "github.com/xiam/leafkit/parser"

	"github.com/stretchr/testify/require"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/tsql"
	"github.com/xiam/leafkit/tree"
)

func TestSetOperationPrecedence(t *testing.T) {
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			const input = "SELECT id FROM t union all SELECT id FROM u intersect SELECT id FROM v"
			root := d.parseBoth(t, input)
			require.Empty(t, sql.Diagnostics(root))
			requireScriptKinds(t, root, sql.SetOperationKind)
			stmt, _ := root.Child(0)
			outer := stmt.(*sql.SetOperation)
			inner, ok := outer.Right().(*sql.SetOperation)
			require.True(t, ok)
			requireSetTokens(t, input, outer, "union", "all", "ALL")
			requireSetTokens(t, input, inner, "intersect", "", "DISTINCT")
			require.Equal(t, tree.Span{Source: root.Info().Span.Source, End: len(input)}, outer.Info().Span)
			require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: strings.Index(input, "SELECT id FROM u") - 1, End: len(input)}, inner.Info().Span)
			requireSelectFrom(t, outer.Left().(*sql.Select), "t")
			requireSelectFrom(t, inner.Left().(*sql.Select), "u")
			requireSelectFrom(t, inner.Right().(*sql.Select), "v")
			requireTableOrder(t, root, "t", "u", "v")
			requireCTERoundTrip(t, d, root, "SELECT id FROM t UNION ALL SELECT id FROM u INTERSECT SELECT id FROM v")

			for _, tc := range []struct {
				input, shape string
			}{
				{"SELECT 1 INTERSECT ALL SELECT 2 INTERSECT DISTINCT SELECT 3", "((1 INTERSECT ALL 2) INTERSECT DISTINCT 3)"},
				{"SELECT 1 UNION SELECT 2 EXCEPT ALL SELECT 3 UNION DISTINCT SELECT 4 EXCEPT DISTINCT SELECT 5", "((((1 UNION 2) EXCEPT ALL 3) UNION DISTINCT 4) EXCEPT DISTINCT 5)"},
				{"SELECT 1 INTERSECT SELECT 2 EXCEPT SELECT 3", "((1 INTERSECT 2) EXCEPT 3)"},
				{"SELECT 1 EXCEPT SELECT 2 INTERSECT SELECT 3 EXCEPT SELECT 4", "((1 EXCEPT (2 INTERSECT 3)) EXCEPT 4)"},
			} {
				root := d.parseBoth(t, tc.input)
				require.Empty(t, sql.Diagnostics(root), tc.input)
				stmt, _ := root.Child(0)
				require.Equal(t, tc.shape, setShape(t, stmt))
				requireCTERoundTrip(t, d, root, tc.input)
			}

			const spelled = "SELECT 1 intersect distinct SELECT 2 except all SELECT 3"
			root = d.parseBoth(t, spelled)
			require.Empty(t, sql.Diagnostics(root))
			stmt, _ = root.Child(0)
			outer = stmt.(*sql.SetOperation)
			requireSetTokens(t, spelled, outer, "except", "all", "ALL")
			requireSetTokens(t, spelled, outer.Left().(*sql.SetOperation), "intersect", "distinct", "DISTINCT")
			requireCTERoundTrip(t, d, root, "SELECT 1 INTERSECT DISTINCT SELECT 2 EXCEPT ALL SELECT 3")
		})
	}
}

func requireSetTokens(t *testing.T, input string, node *sql.SetOperation, operator, modifier, effective string) {
	t.Helper()
	check := func(token *sql.Lexeme, raw string) {
		t.Helper()
		require.NotNil(t, token)
		start := strings.Index(input, raw)
		require.Equal(t, raw, token.Raw())
		require.Equal(t, strings.ToUpper(raw), token.Value())
		require.Equal(t, tree.Span{Source: node.Info().Span.Source, Start: start, End: start + len(raw)}, token.Range())
	}
	check(node.Operator(), operator)
	if modifier == "" {
		require.Nil(t, node.Modifier())
	} else {
		check(node.Modifier(), modifier)
	}
	require.Equal(t, effective, node.EffectiveModifier())
}

func setShape(t *testing.T, node tree.Node) string {
	t.Helper()
	if compound, ok := node.(*sql.SetOperation); ok {
		op := compound.Operator().Value()
		if modifier := compound.Modifier(); modifier != nil {
			op += " " + modifier.Value()
		}
		return "(" + setShape(t, compound.Left()) + " " + op + " " + setShape(t, compound.Right()) + ")"
	}
	if group, ok := node.(*sql.SetGroup); ok {
		return "[" + setShape(t, group.Query()) + "]"
	}
	sel, ok := node.(*sql.Select)
	require.True(t, ok, "%T", node)
	return sel.Projections()[0].(*sql.Projection).One("expression").(*sql.Lexeme).Value()
}

func TestSetOperationBoundaries(t *testing.T) {
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			const names = "SELECT except FROM intersect; SELECT union FROM t"
			root := d.parseBoth(t, names)
			require.Empty(t, sql.Diagnostics(root))
			requireScriptKinds(t, root, sql.SelectKind, sql.SelectKind)
			requireTableOrder(t, root, "intersect", "t")
			requireCTERoundTrip(t, d, root, names)
			for _, op := range []string{"INTERSECT", "EXCEPT"} {
				for _, pattern := range []string{
					"SELECT 1 {op} (WITH c AS (SELECT 1) SELECT * FROM c)",
					"SELECT 1 {op} (SELECT id FROM t ORDER BY id)",
					"SELECT 1 {op} (SELECT id FROM t LIMIT 1)",
					"(SELECT 1 {op} SELECT 2)",
					"WITH c AS (SELECT 1) SELECT * FROM c {op} SELECT 2",
					"SELECT 1 {op} WITH c AS (SELECT 1) SELECT * FROM c",
					"SELECT (SELECT 1 {op} SELECT 2) AS v",
					"SELECT * FROM (SELECT 1 {op} SELECT 2) AS d",
					"WITH c AS (SELECT 1 {op} SELECT 2) SELECT * FROM c",
					"SELECT id FROM t ORDER BY id {op} SELECT id FROM u",
					"SELECT id FROM t {op} SELECT id FROM u ORDER BY id",
					"SELECT id FROM t {op} SELECT id FROM u LIMIT 1",
				} {
					input := strings.ReplaceAll(pattern, "{op}", op) + unionSentinel
					root := d.parseBoth(t, input)
					require.NotEmpty(t, sql.Diagnostics(root), input)
					requireUnionSentinel(t, root, input)
					_, err := d.print(root)
					require.Error(t, err, input)
				}
				for _, suffix := range []string{"", " ALL DISTINCT SELECT 2"} {
					input := "SELECT 1 UNION SELECT 2 " + op + suffix + unionSentinel
					root := d.parseBoth(t, input)
					problems := sql.Diagnostics(root)
					require.Len(t, problems, 1, input)
					require.Equal(t, strings.ToLower(op)+"-operand", problems[0].Slot())
					requireUnionSentinel(t, root, input)
				}
			}
		})
	}
	for _, op := range []string{"INTERSECT", "EXCEPT"} {
		input := "SELECT id FROM t " + op + " SELECT id FROM u"
		require.NotEmpty(t, sql.Diagnostics(parse(t, input, false)))
		root, err := tsql.Parse(snapshot(input))
		require.NoError(t, err)
		require.NotEmpty(t, sql.Diagnostics(root))
	}
}

func TestGroupedSetOperations(t *testing.T) {
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			for _, tc := range []struct{ input, shape string }{
				{"SELECT 1 UNION SELECT 2 INTERSECT SELECT 3", "(1 UNION (2 INTERSECT 3))"},
				{"(SELECT 1 UNION SELECT 2) INTERSECT SELECT 3", "([(1 UNION 2)] INTERSECT 3)"},
				{"SELECT 1 INTERSECT (SELECT 2 UNION SELECT 3)", "(1 INTERSECT [(2 UNION 3)])"},
				{"(SELECT 1) UNION (SELECT 2)", "([1] UNION [2])"},
				{"((SELECT 1 UNION ALL SELECT 2) EXCEPT SELECT 3) INTERSECT SELECT 4",
					"([([(1 UNION ALL 2)] EXCEPT 3)] INTERSECT 4)"},
				{"((SELECT 1)) UNION SELECT 2", "([[1]] UNION 2)"},
			} {
				t.Run(tc.input, func(t *testing.T) {
					root := d.parseBoth(t, tc.input)
					require.Empty(t, sql.Diagnostics(root))
					requireScriptKinds(t, root, sql.SetOperationKind)
					stmt, _ := root.Child(0)
					require.Equal(t, tc.shape, setShape(t, stmt))
					requireCTERoundTrip(t, d, root, tc.input)
				})
			}

			const input = " /* λ */ ( SELECT id FROM t UNION SELECT id FROM u ) INTERSECT (SELECT id FROM v EXCEPT SELECT id FROM w)"
			root := d.parseBoth(t, input)
			require.Empty(t, sql.Diagnostics(root))
			requireTableOrder(t, root, "t", "u", "v", "w")
			stmt, _ := root.Child(0)
			outer := stmt.(*sql.SetOperation)
			require.Equal(t, "INTERSECT", outer.Operator().Value())
			for _, tc := range []struct {
				node        tree.Node
				operator    string
				open, close int
			}{
				{outer.Left(), "UNION", strings.IndexByte(input, '('), strings.IndexByte(input, ')')},
				{outer.Right(), "EXCEPT", strings.LastIndexByte(input, '('), strings.LastIndexByte(input, ')')},
			} {
				group := tc.node.(*sql.SetGroup)
				query := group.Query().(*sql.SetOperation)
				require.Equal(t, tc.operator, query.Operator().Value())
				source := root.Info().Span.Source
				require.Equal(t, "(", group.Open().Raw())
				require.Equal(t, ")", group.Close().Raw())
				require.Equal(t, tree.Span{Source: source, Start: tc.open, End: tc.open + 1}, group.Open().Range())
				require.Equal(t, tree.Span{Source: source, Start: tc.close, End: tc.close + 1}, group.Close().Range())
				require.LessOrEqual(t, group.Info().Span.Start, tc.open)
				require.Equal(t, tc.close+1, group.Info().Span.End)
				require.Equal(t, []tree.Node{group.Open()}, group.Field("open"))
				require.Equal(t, []tree.Node{query}, group.Field("query"))
				require.Equal(t, []tree.Node{group.Close()}, group.Field("close"))
			}
			requireCTERoundTrip(t, d, root, "(SELECT id FROM t UNION SELECT id FROM u) INTERSECT (SELECT id FROM v EXCEPT SELECT id FROM w)")
		})
	}
}

func TestGroupedSetOperationBoundaries(t *testing.T) {
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			for _, invalid := range []string{
				"(SELECT 1)",
				"(SELECT 1 UNION SELECT 2)",
				"(WITH c AS (SELECT 1) SELECT * FROM c) UNION SELECT 2",
				"(SELECT id FROM t ORDER BY id) UNION SELECT 2",
				"(SELECT id FROM t LIMIT 1) UNION SELECT 2",
				"SELECT 1 UNION (SELECT 2 INTERSECT SELECT 3 ORDER BY 1)",
				"SELECT 1 UNION (SELECT 2 INTERSECT SELECT 3 LIMIT 1)",
				"(SELECT 1) UNION (SELECT 2) ORDER BY 1",
				"SELECT 1 UNION (SELECT 2) LIMIT 1",
				"SELECT 1 UNION ((SELECT 2 INTERSECT SELECT 3)",
				"(SELECT 1 UNION SELECT 2 INTERSECT SELECT 3",
			} {
				input := invalid + unionSentinel
				root := d.parseBoth(t, input)
				require.NotEmpty(t, sql.Diagnostics(root), invalid)
				requireUnionSentinel(t, root, input)
				_, err := d.print(root)
				require.Error(t, err, invalid)
			}
			const controls = "SELECT (1 + 2); SELECT (SELECT 1) AS x; SELECT * FROM (SELECT 1) AS d; WITH c AS (SELECT 1) SELECT * FROM c"
			root := d.parseBoth(t, controls)
			require.Empty(t, sql.Diagnostics(root))
			requireScriptKinds(t, root, sql.SelectKind, sql.SelectKind, sql.SelectKind, sql.SelectKind)
			requireCTERoundTrip(t, d, root, controls)
		})
	}

	const input = "SELECT id FROM t UNION (SELECT id FROM u)"
	require.NotEmpty(t, sql.Diagnostics(parse(t, input, false)))
	root, err := tsql.Parse(snapshot(input))
	require.NoError(t, err)
	require.NotEmpty(t, sql.Diagnostics(root))
	root = projectionOnlyDialects[0].parseBoth(t, input)
	for _, print := range []func(tree.Node, sql.ExtensionPrinter) (string, error){
		sql.PrintWithUnion, sql.PrintWithSetOperations,
	} {
		_, err := print(root, nil)
		require.Error(t, err)
	}
}

func TestGroupedSetOperationEdit(t *testing.T) {
	const query = "SELECT 'λ' UNION (SELECT 2 INTERSECT SELECT 3)"
	input := query + unionSentinel
	close := len(query) - 1
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			session, err := p.OpenEdit(input, d.edit)
			require.NoError(t, err)
			first := session.Current()
			require.Empty(t, first.Diagnostics())

			broken, err := session.Apply(p.Edit{Base: first.Revision(), Start: close, End: close + 1})
			require.NoError(t, err)
			require.Equal(t, query[:close]+unionSentinel, broken.Snapshot().Text())
			require.Len(t, broken.Diagnostics(), 1)
			diagnostic := broken.Diagnostics()[0]
			require.Equal(t, "union-operand", diagnostic.Slot)
			require.Equal(t, sql.Symbol(";"), diagnostic.Problem.Found.Token.Kind)
			require.Equal(t, close, diagnostic.Problem.Found.Point.Start)
			d.parseBoth(t, broken.Snapshot().Text())

			repaired, err := session.Apply(p.Edit{Base: broken.Revision(), Start: close, End: close, Text: ")"})
			require.NoError(t, err)
			require.Empty(t, repaired.Diagnostics())
			require.Equal(t, input, repaired.Snapshot().Text())
			require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(repaired.Root()))
			for _, result := range []p.EditResult[tree.Node]{broken, repaired} {
				snap := result.Snapshot()
				requireUnionSentinel(t, result.Root(), snap.Text())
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
