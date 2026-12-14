package sql_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/tsql"
	adapter "github.com/xiam/leafkit/adapter/bytescan"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

func TestUnionRoles(t *testing.T) {
	const first = "SELECT 1"
	const second = "SELECT 2"
	const third = "SELECT 3"
	const leftChain = first + " union all " + second
	const input = leftChain + " UNION distinct " + third
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			root := d.parseBoth(t, input)
			require.Empty(t, sql.Diagnostics(root))
			requireScriptKinds(t, root, sql.SetOperationKind)
			stmt, _ := root.Child(0)
			outer := stmt.(*sql.SetOperation)
			inner := outer.Left().(*sql.SetOperation)
			id := root.Info().Span.Source
			require.Equal(t, tree.Span{Source: id, End: len(input)}, outer.Info().Span)
			require.Equal(t, tree.Span{Source: id, End: len(leftChain)}, inner.Info().Span)
			for _, arm := range []struct {
				node       tree.Node
				start, end int
				value      string
			}{
				{inner.Left(), 0, len(first), "1"},
				{inner.Right(), strings.Index(input, second) - 1, len(leftChain), "2"},
				{outer.Right(), strings.Index(input, third) - 1, len(input), "3"},
			} {
				sel := arm.node.(*sql.Select)
				require.Nil(t, sel.With())
				require.Empty(t, sel.Field("from"))
				require.Equal(t, tree.Span{Source: id, Start: arm.start, End: arm.end}, sel.Info().Span)
				require.Equal(t, arm.value, sel.Projections()[0].(*sql.Projection).One("expression").(*sql.Lexeme).Value())
			}
			for _, op := range []struct {
				node           *sql.SetOperation
				word, modifier string
			}{
				{inner, "union", "all"},
				{outer, "UNION", "distinct"},
			} {
				children := []tree.Node{op.node.Left(), op.node.Operator(), op.node.Modifier(), op.node.Right()}
				for i, child := range children {
					actual, ok := op.node.Child(i)
					require.True(t, ok)
					require.Same(t, child, actual)
				}
				_, ok := op.node.Child(len(children))
				require.False(t, ok)
				for _, token := range []struct {
					lexeme *sql.Lexeme
					text   string
				}{
					{op.node.Operator(), op.word},
					{op.node.Modifier(), op.modifier},
				} {
					start := strings.Index(input, token.text)
					require.Equal(t, token.text, token.lexeme.Raw())
					require.Equal(t, strings.ToUpper(token.text), token.lexeme.Value())
					require.Equal(t, tree.Span{Source: id, Start: start, End: start + len(token.text)}, token.lexeme.Range())
				}
				require.Equal(t, strings.ToUpper(op.modifier), op.node.EffectiveModifier())
			}
			requireCTERoundTrip(t, d, root, first+" UNION ALL "+second+" UNION DISTINCT "+third)

			const mixed = "SELECT id FROM t UNION SELECT 1 UNION ALL SELECT id FROM u"
			root = d.parseBoth(t, mixed)
			require.Empty(t, sql.Diagnostics(root))
			stmt, _ = root.Child(0)
			outer = stmt.(*sql.SetOperation)
			inner = outer.Left().(*sql.SetOperation)
			require.Nil(t, inner.Modifier())
			require.Equal(t, "DISTINCT", inner.EffectiveModifier())
			requireSelectFrom(t, inner.Left().(*sql.Select), "t")
			require.Nil(t, inner.Right().(*sql.Select).From())
			requireSelectFrom(t, outer.Right().(*sql.Select), "u")
			requireCTERoundTrip(t, d, root, mixed)

			const nested = "SELECT (SELECT id FROM p) FROM t UNION SELECT id FROM (SELECT id FROM u) AS q UNION SELECT id FROM v"
			root = d.parseBoth(t, nested)
			require.Empty(t, sql.Diagnostics(root))
			requireTableOrder(t, root, "p", "t", "u", "v")
			requireCTERoundTrip(t, d, root, nested)
		})
	}
}

func requireTableOrder(t *testing.T, root tree.Node, want ...string) {
	t.Helper()
	var names []string
	for _, table := range sql.Tables(root) {
		names = append(names, table.Name().Parts()[0].Value())
	}
	require.Equal(t, want, names)
}

const unionSentinel = "; SELECT id FROM sentinel"

func requireUnionSentinel(t *testing.T, root tree.Node, input string) {
	t.Helper()
	file := root.(*sql.File)
	children := file.Field("")
	require.NotEmpty(t, children)
	last := children[len(children)-1].(*sql.Select)
	require.Empty(t, sql.Diagnostics(last))
	requireSelectFrom(t, last, "sentinel")
	require.Equal(t, tree.Span{
		Source: root.Info().Span.Source, Start: len(input) - len(unionSentinel) + 1, End: len(input),
	}, last.Info().Span)
}

func TestUnionBoundaries(t *testing.T) {
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			const names = `SELECT union; SELECT a, union FROM t AS union; SELECT q.union AS all FROM union AS q; SELECT "UNION" AS union; SELECT unionized`
			root := d.parseBoth(t, names)
			require.Empty(t, sql.Diagnostics(root))
			requireScriptKinds(t, root, sql.SelectKind, sql.SelectKind, sql.SelectKind, sql.SelectKind, sql.SelectKind)
			requireCTERoundTrip(t, d, root, names)
			root = d.parseBoth(t, oneCTE)
			require.Empty(t, sql.Diagnostics(root))
			stmt, _ := root.Child(0)
			require.NotNil(t, stmt.(*sql.Select).With())
			requireTableOrder(t, root, "t", "q")

			standalone := "SELECT id FROM t ORDER BY id"
			if d.name == "PostgreSQL" {
				standalone += " LIMIT 1"
			}
			root = d.parseBoth(t, standalone)
			require.Empty(t, sql.Diagnostics(root))
			requireCTERoundTrip(t, d, root, standalone)

			for _, invalid := range []string{
				"SELECT 1 UNION",
				"SELECT 1 UNION ALL DISTINCT SELECT 2",
				"SELECT 1 UNION all all SELECT 2",
				"SELECT 1 UNION nonsense",
				"SELECT 1 UNION SELECT 2 nonsense",
				"SELECT 1 unionized SELECT 2",
				"SELECT 1 \"UNION\" SELECT 2",
				"SELECT id FROM t ORDER BY id UNION SELECT id FROM u",
				"SELECT id FROM t UNION SELECT id FROM u ORDER BY id",
				"SELECT id FROM t UNION SELECT id FROM u LIMIT 1",
				"SELECT 1 UNION SELECT 2 ORDER BY 1",
				"SELECT 1 UNION SELECT 2 LIMIT 1",
				"WITH c AS (SELECT 1) SELECT * FROM c UNION SELECT * FROM c",
				"SELECT 1 UNION WITH c AS (SELECT 1) SELECT * FROM c",
				"SELECT 1 UNION (WITH c AS (SELECT 1) SELECT * FROM c)",
				"SELECT 1 UNION (SELECT id FROM t ORDER BY id)",
				"SELECT 1 UNION (SELECT id FROM t LIMIT 1)",
				"SELECT (SELECT 1 UNION SELECT 2) AS v",
				"SELECT * FROM (SELECT 1 UNION SELECT 2) AS d",
				"WITH c AS (SELECT 1 UNION SELECT 2) SELECT * FROM c",
			} {
				input := invalid + unionSentinel
				root = d.parseBoth(t, input)
				require.NotEmpty(t, sql.Diagnostics(root), invalid)
				requireUnionSentinel(t, root, input)
				for node := range tree.Walk(root) {
					if op, ok := node.(*sql.SetOperation); ok {
						for _, child := range []tree.Node{op.Left(), op.Right()} {
							if sel, ok := child.(*sql.Select); ok {
								require.Nil(t, sel.With(), invalid)
								require.Empty(t, sel.Field("order"), invalid)
								require.Empty(t, sel.Field("suffix"), invalid)
							}
						}
					}
				}
				_, err := d.print(root)
				require.Error(t, err, invalid)
			}

			for _, tc := range []struct{ input, found string }{
				{"SELECT 1 UNION ALL DISTINCT SELECT 2", "DISTINCT"},
				{"SELECT 1 UNION all all SELECT 2", "all"},
				{"SELECT 1 UNION nonsense", "nonsense"},
			} {
				root = d.parseBoth(t, tc.input+unionSentinel)
				problems := sql.Diagnostics(root)
				require.Len(t, problems, 1)
				require.Equal(t, "union-operand", problems[0].Slot())
				require.Equal(t, tc.found, problems[0].Problem().Found.Token.Text)
				require.Equal(t, strings.LastIndex(tc.input, tc.found), problems[0].Problem().Found.Point.Start)
			}

			root = d.parseBoth(t, "SELECT 1 UNION")
			problems := sql.Diagnostics(root)
			require.Len(t, problems, 1)
			require.True(t, problems[0].Problem().Found.End)
			require.Equal(t, "union-operand", problems[0].Slot())
		})
	}

	const input = "SELECT id FROM t UNION SELECT id FROM u"
	require.NotEmpty(t, sql.Diagnostics(parse(t, input, false)))
	root, err := tsql.Parse(snapshot(input))
	require.NoError(t, err)
	require.NotEmpty(t, sql.Diagnostics(root))
	root = projectionOnlyDialects[0].parseBoth(t, input)
	for _, print := range []func(tree.Node) (string, error){sql.Print, tsql.Print} {
		_, err = print(root)
		require.Error(t, err)
	}
}

func TestNarrowUnionOptIn(t *testing.T) {
	parseSet := func(grammar p.Grammar, text string) tree.Node {
		t.Helper()
		engine, err := p.Configure(grammar, sql.Builders(snapshot(text), nil), p.Limits{})
		require.NoError(t, err)
		return parseInput(t, engine, func(in *testInput) (p.Source, error) {
			cur := cursor.NewReader(in)
			return adapter.New(in.ID(), sql.Scanner(cur), cur, p.Request{}, sql.Trivia())
		}, text, false)
	}

	const accepted = "SELECT 1 UNION ALL SELECT 2 UNION DISTINCT SELECT 3; SELECT except FROM intersect; SELECT union FROM t"
	root := parseSet(sql.GrammarWithUnion(), accepted)
	require.Empty(t, sql.Diagnostics(root))
	requireScriptKinds(t, root, sql.SetOperationKind, sql.SelectKind, sql.SelectKind)
	printed, err := sql.PrintWithUnion(root, nil)
	require.NoError(t, err)
	require.Equal(t, accepted, printed)

	for _, operator := range []string{"INTERSECT", "EXCEPT"} {
		input := "SELECT 1 UNION SELECT 2 " + operator + " SELECT 3" + unionSentinel
		root = parseSet(sql.GrammarWithUnion(), input)
		require.NotEmpty(t, sql.Diagnostics(root), operator)
		requireUnionSentinel(t, root, input)

		full := projectionOnlyDialects[0].parseBoth(t, input)
		require.Empty(t, sql.Diagnostics(full), operator)
		_, err := sql.PrintWithUnion(full, nil)
		require.Error(t, err, operator)
	}
	for _, grammar := range []p.Grammar{sql.GrammarWithUnion(), sql.GrammarWithSetOperations()} {
		input := "SELECT 1 UNION (SELECT 2)" + unionSentinel
		root := parseSet(grammar, input)
		require.NotEmpty(t, sql.Diagnostics(root))
		requireUnionSentinel(t, root, input)
	}
}

func TestUnionOperandEdit(t *testing.T) {
	testSetOperandEdit(t, "SELECT 'λ' ", "UNION", "ALL", " SELECT 2")
}

func TestMixedSetOperandEdit(t *testing.T) {
	testSetOperandEdit(t, "SELECT 'λ' EXCEPT SELECT 2 ", "INTERSECT", "DISTINCT", " SELECT 3")
}

func testSetOperandEdit(t *testing.T, before, operator, modifier, operand string) {
	t.Helper()
	prefix := before + operator + " " + modifier
	input := prefix + operand + unionSentinel
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			session, err := p.OpenEdit(input, d.edit)
			require.NoError(t, err)
			first := session.Current()
			require.Empty(t, first.Diagnostics())

			broken, err := session.Apply(p.Edit{Base: first.Revision(), Start: len(prefix), End: len(prefix) + len(operand)})
			require.NoError(t, err)
			require.Equal(t, prefix+unionSentinel, broken.Snapshot().Text())
			require.Len(t, broken.Diagnostics(), 1)
			require.Equal(t, strings.ToLower(operator)+"-operand", broken.Diagnostics()[0].Slot)
			require.Equal(t, len(prefix), broken.Diagnostics()[0].Problem.Found.Point.Start)
			require.Equal(t, sql.Symbol(";"), broken.Diagnostics()[0].Problem.Found.Token.Kind)

			repaired, err := session.Apply(p.Edit{Base: broken.Revision(), Start: len(prefix), End: len(prefix), Text: operand})
			require.NoError(t, err)
			require.Empty(t, repaired.Diagnostics())
			require.Equal(t, input, repaired.Snapshot().Text())
			require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(repaired.Root()))
			require.NotEqual(t, first.Snapshot().ID(), repaired.Snapshot().ID())
			stmt, _ := first.Root().Child(0)
			op := stmt.(*sql.SetOperation)
			if right, ok := op.Right().(*sql.SetOperation); ok {
				op = right
			}
			require.Equal(t, operator, op.Operator().Value())
			require.Equal(t, tree.Span{Source: first.Snapshot().ID(), Start: len(before), End: len(before) + len(operator)}, op.Operator().Range())

			for _, result := range []p.EditResult[tree.Node]{first, broken, repaired} {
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
