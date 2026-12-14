package sql_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/leafkit-parsers/sql"
	adapter "github.com/xiam/leafkit/adapter/bytescan"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

type recordedField struct {
	name   string
	kinds  []tree.Kind
	tokens []string
}

type recordedBuild struct {
	kind   tree.Kind
	fields []recordedField
}

func parseWithGrammar(t *testing.T, g p.Grammar, text string) tree.Node {
	t.Helper()
	root, _ := parseWithRecorder(t, g, text)
	return root
}

func parseWithRecorder(t *testing.T, g p.Grammar, text string) (tree.Node, []recordedBuild) {
	t.Helper()
	snap := sql.NewSnapshot("core-prosa", text)
	base := sql.Builders(snap, nil)
	var builds []recordedBuild
	wrapped := base
	wrapped.Node = func(b p.Build[tree.Node]) (tree.Node, error) {
		rec := recordedBuild{kind: b.Kind}
		for _, f := range b.Fields {
			rf := recordedField{name: f.Name}
			for _, n := range f.Nodes {
				rf.kinds = append(rf.kinds, n.Info().Kind)
			}
			for i := 0; i < f.Tokens.Len(); i++ {
				if tk, ok := f.Tokens.At(i); ok {
					rf.tokens = append(rf.tokens, tk.Text)
				}
			}
			rec.fields = append(rec.fields, rf)
		}
		builds = append(builds, rec)
		return base.Node(b)
	}
	engine, err := p.Configure(g, wrapped, p.Limits{})
	require.NoError(t, err)
	cur := cursor.NewReader(strings.NewReader(text))
	src, err := adapter.New(snap.ID(), sql.Scanner(cur, sql.ArithmeticOperatorRules()...), cur, p.Request{}, sql.Trivia())
	require.NoError(t, err)
	root, status, err := engine.Start(src, "").Run()
	require.NoError(t, err)
	require.Equal(t, p.Done, status)
	return root, builds
}

func fileStatements(file *sql.File) []tree.Node {
	var stmts []tree.Node
	for i := 0; ; i++ {
		child, ok := file.Child(i)
		if !ok {
			return stmts
		}
		stmts = append(stmts, child)
	}
}

func findBuilds(builds []recordedBuild, kind tree.Kind) []recordedBuild {
	var out []recordedBuild
	for _, b := range builds {
		if b.kind == kind {
			out = append(out, b)
		}
	}
	return out
}

func fieldsNamed(b recordedBuild, name string) []recordedField {
	var out []recordedField
	for _, f := range b.fields {
		if f.name == name {
			out = append(out, f)
		}
	}
	return out
}

// TestCoreProsaRawBuilderListFields verifies at the raw LeafKit Builders.Node
// boundary that every comma-separated SQL list (SELECT projections, ORDER BY,
// CTE columns, WITH entries, nested SELECT lists, and set-operand lists) is
// delivered as ONE raw p.Field with all children in order and full token
// coverage including comma separators.
func TestCoreProsaRawBuilderListFields(t *testing.T) {
	t.Run("plain SELECT multi-item projections and ORDER BY", func(t *testing.T) {
		query := "SELECT a, b FROM t ORDER BY x, y DESC"
		root, builds := parseWithRecorder(t, sql.Grammar(), query)
		require.Empty(t, sql.Diagnostics(root))

		sels := findBuilds(builds, sql.SelectKind)
		require.Len(t, sels, 1)
		sel := sels[0]

		projs := fieldsNamed(sel, "projections")
		require.Len(t, projs, 1, "projections must be delivered as a single raw builder field")
		require.Equal(t, []tree.Kind{sql.ProjectionKind, sql.ProjectionKind}, projs[0].kinds)
		require.Equal(t, []string{"a", ",", "b"}, projs[0].tokens)

		orders := fieldsNamed(sel, "order")
		require.Len(t, orders, 1, "order must be delivered as a single raw builder field")
		require.Equal(t, []tree.Kind{sql.OrderKind, sql.OrderKind}, orders[0].kinds)
		require.Equal(t, []string{"x", ",", "y", "DESC"}, orders[0].tokens)
	})

	t.Run("CTE columns, WITH entries, nested projection-only, and outer lists", func(t *testing.T) {
		query := "WITH c1 (x, y) AS (SELECT 1, 2), c2 AS (SELECT 3) SELECT a, b FROM c1 ORDER BY a, b"
		root, builds := parseWithRecorder(t, sql.GrammarWithCTEs(), query)
		require.Empty(t, sql.Diagnostics(root))

		withs := findBuilds(builds, sql.WithClauseKind)
		require.Len(t, withs, 1)
		entries := fieldsNamed(withs[0], "entries")
		require.Len(t, entries, 1, "WITH entries must be delivered as a single raw builder field")
		require.Equal(t, []tree.Kind{sql.CTEKind, sql.CTEKind}, entries[0].kinds)
		require.Contains(t, entries[0].tokens, ",")

		ctes := findBuilds(builds, sql.CTEKind)
		require.Len(t, ctes, 2)
		cols := fieldsNamed(ctes[0], "columns")
		require.Len(t, cols, 1, "CTE columns must be delivered as a single raw builder field")
		require.Equal(t, []tree.Kind{sql.NameKind, sql.NameKind}, cols[0].kinds)
		require.Equal(t, []string{"x", ",", "y"}, cols[0].tokens)

		sels := findBuilds(builds, sql.SelectKind)
		require.Len(t, sels, 3)
		// First nested SELECT: SELECT 1, 2
		nestedProjs := fieldsNamed(sels[0], "projections")
		require.Len(t, nestedProjs, 1)
		require.Equal(t, []tree.Kind{sql.ProjectionKind, sql.ProjectionKind}, nestedProjs[0].kinds)
		require.Equal(t, []string{"1", ",", "2"}, nestedProjs[0].tokens)
		// Outer SELECT: SELECT a, b FROM c1 ORDER BY a, b
		outerProjs := fieldsNamed(sels[2], "projections")
		require.Len(t, outerProjs, 1)
		require.Equal(t, []tree.Kind{sql.ProjectionKind, sql.ProjectionKind}, outerProjs[0].kinds)
		require.Equal(t, []string{"a", ",", "b"}, outerProjs[0].tokens)
		outerOrders := fieldsNamed(sels[2], "order")
		require.Len(t, outerOrders, 1)
		require.Equal(t, []tree.Kind{sql.OrderKind, sql.OrderKind}, outerOrders[0].kinds)
		require.Equal(t, []string{"a", ",", "b"}, outerOrders[0].tokens)
	})

	t.Run("set-operand SELECT multi-item projections", func(t *testing.T) {
		query := "SELECT a, b FROM t UNION SELECT c, d FROM u"
		root, builds := parseWithRecorder(t, sql.GrammarWithSetOperations(), query)
		require.Empty(t, sql.Diagnostics(root))

		sels := findBuilds(builds, sql.SelectKind)
		require.Len(t, sels, 2)
		leftProjs := fieldsNamed(sels[0], "projections")
		require.Len(t, leftProjs, 1)
		require.Equal(t, []tree.Kind{sql.ProjectionKind, sql.ProjectionKind}, leftProjs[0].kinds)
		require.Equal(t, []string{"a", ",", "b"}, leftProjs[0].tokens)

		rightProjs := fieldsNamed(sels[1], "projections")
		require.Len(t, rightProjs, 1)
		require.Equal(t, []tree.Kind{sql.ProjectionKind, sql.ProjectionKind}, rightProjs[0].kinds)
		require.Equal(t, []string{"c", ",", "d"}, rightProjs[0].tokens)
	})
}

// TestCoreProsaSelectDirectFieldsAndRecovery verifies that the capture-preserving
// sql/core.prosa split preserves direct builder fields, tree.Kinds, byte spans,
// and exact recovery diagnostics (slot, span, ordered Expected slice, and
// recovered/following statements) at missing-table, quoted-table, quoted-operand,
// and semicolon boundaries across plain, projection-only, CTE, nested, and
// set-operand SELECTs.
func TestCoreProsaSelectDirectFieldsAndRecovery(t *testing.T) {
	t.Run("plain SELECT direct fields and spans", func(t *testing.T) {
		query := "SELECT DISTINCT id AS uid FROM users INNER JOIN orders ON users.id = orders.uid WHERE id = 1 ORDER BY id DESC"
		root, err := sql.Parse(sql.NewSnapshot("plain", query))
		require.NoError(t, err)
		require.Empty(t, sql.Diagnostics(root))
		file := root.(*sql.File)
		require.Len(t, fileStatements(file), 1)
		sel := fileStatements(file)[0].(*sql.Select)
		require.Equal(t, sql.SelectKind, sel.Info().Kind)
		require.Equal(t, 0, sel.Info().Span.Start)
		require.Equal(t, len(query), sel.Info().Span.End)
		require.Len(t, sel.Field("modifiers"), 1)
		require.Equal(t, sql.DistinctKind, sel.Field("modifiers")[0].Info().Kind)
		require.Len(t, sel.Field("projections"), 1)
		require.Equal(t, sql.ProjectionKind, sel.Field("projections")[0].Info().Kind)
		require.Len(t, sel.Field("from"), 1)
		require.Equal(t, sql.TableKind, sel.Field("from")[0].Info().Kind)
		require.Len(t, sel.Field("joins"), 1)
		require.Equal(t, sql.JoinKind, sel.Field("joins")[0].Info().Kind)
		require.Len(t, sel.Field("where"), 1)
		require.Equal(t, sql.ComparisonKind, sel.Field("where")[0].Info().Kind)
		require.Len(t, sel.Field("order"), 1)
		require.Equal(t, sql.OrderKind, sel.Field("order")[0].Info().Kind)
	})

	t.Run("projection-only SELECT direct fields and spans", func(t *testing.T) {
		query := "SELECT 1 + 2 AS sum, 'ok'"
		root := parseWithGrammar(t, sql.GrammarWithSelectArithmetic(), query)
		require.Empty(t, sql.Diagnostics(root))
		file := root.(*sql.File)
		require.Len(t, fileStatements(file), 1)
		sel := fileStatements(file)[0].(*sql.Select)
		require.Equal(t, sql.SelectKind, sel.Info().Kind)
		require.Equal(t, 0, sel.Info().Span.Start)
		require.Equal(t, len(query), sel.Info().Span.End)
		require.Len(t, sel.Field("projections"), 2)
		require.Equal(t, sql.ProjectionKind, sel.Field("projections")[0].Info().Kind)
		require.Equal(t, sql.ProjectionKind, sel.Field("projections")[1].Info().Kind)
		require.Empty(t, sel.Field("from"))
	})

	t.Run("CTE SELECT direct fields and spans", func(t *testing.T) {
		query := "WITH active AS (SELECT id FROM users WHERE active = 1) SELECT id FROM active ORDER BY id ASC"
		root := parseWithGrammar(t, sql.GrammarWithCTEs(), query)
		require.Empty(t, sql.Diagnostics(root))
		file := root.(*sql.File)
		require.Len(t, fileStatements(file), 1)
		sel := fileStatements(file)[0].(*sql.Select)
		require.Equal(t, sql.SelectKind, sel.Info().Kind)
		require.Equal(t, 0, sel.Info().Span.Start)
		require.Equal(t, len(query), sel.Info().Span.End)
		require.Len(t, sel.Field("with"), 1)
		withClause := sel.Field("with")[0].(*sql.WithClause)
		require.Equal(t, sql.WithClauseKind, withClause.Info().Kind)
		require.Len(t, withClause.Entries(), 1)
		cteQuery := withClause.Entries()[0].One("query").(*sql.Select)
		require.Equal(t, sql.SelectKind, cteQuery.Info().Kind)
		require.Equal(t, "SELECT id FROM users WHERE active = 1", query[cteQuery.Info().Span.Start:cteQuery.Info().Span.End])
		require.Len(t, cteQuery.Field("projections"), 1)
		require.Len(t, cteQuery.Field("from"), 1)
		require.Len(t, cteQuery.Field("where"), 1)
		require.Len(t, sel.Field("projections"), 1)
		require.Len(t, sel.Field("from"), 1)
		require.Len(t, sel.Field("order"), 1)
	})

	t.Run("nested scalar subquery and derived table SELECT direct fields and spans", func(t *testing.T) {
		query := "SELECT (SELECT 1) AS one FROM (SELECT id FROM users) AS sub WHERE id = 1"
		root := parseWithGrammar(t, sql.GrammarWithDerivedTables(), query)
		require.Empty(t, sql.Diagnostics(root))
		file := root.(*sql.File)
		require.Len(t, fileStatements(file), 1)
		sel := fileStatements(file)[0].(*sql.Select)
		require.Equal(t, sql.SelectKind, sel.Info().Kind)
		require.Equal(t, 0, sel.Info().Span.Start)
		require.Equal(t, len(query), sel.Info().Span.End)
		require.Len(t, sel.Field("projections"), 1)
		proj := sel.Field("projections")[0].(*sql.Projection)
		require.Equal(t, sql.ProjectionKind, proj.Info().Kind)
		require.Len(t, proj.Field("expression"), 1)
		sq := proj.Field("expression")[0].(*sql.ScalarSubquery)
		require.Equal(t, sql.ScalarSubqueryKind, sq.Info().Kind)
		require.Equal(t, " (SELECT 1)", query[sq.Info().Span.Start:sq.Info().Span.End])
		innerScalar := sq.Query()
		require.NotNil(t, innerScalar)
		require.Equal(t, sql.SelectKind, innerScalar.Info().Kind)
		require.Equal(t, "SELECT 1", query[innerScalar.Info().Span.Start:innerScalar.Info().Span.End])
		require.Len(t, innerScalar.Field("projections"), 1)
		require.Equal(t, sql.ProjectionKind, innerScalar.Field("projections")[0].Info().Kind)
		require.Empty(t, innerScalar.Field("from"))
		require.Len(t, proj.Field("alias"), 1)

		require.Len(t, sel.Field("from"), 1)
		dt := sel.Field("from")[0].(*sql.DerivedTable)
		require.Equal(t, sql.DerivedTableKind, dt.Info().Kind)
		require.Equal(t, " (SELECT id FROM users) AS sub", query[dt.Info().Span.Start:dt.Info().Span.End])
		require.Equal(t, "sub", dt.Alias().Value())
		innerDerived := dt.Query()
		require.NotNil(t, innerDerived)
		require.Equal(t, sql.SelectKind, innerDerived.Info().Kind)
		require.Equal(t, "SELECT id FROM users", query[innerDerived.Info().Span.Start:innerDerived.Info().Span.End])
		require.Len(t, innerDerived.Field("projections"), 1)
		require.Equal(t, sql.ProjectionKind, innerDerived.Field("projections")[0].Info().Kind)
		require.Len(t, innerDerived.Field("from"), 1)
		require.Equal(t, sql.TableKind, innerDerived.Field("from")[0].Info().Kind)
		require.Len(t, sel.Field("where"), 1)
	})

	t.Run("set-operand SELECT direct fields and spans", func(t *testing.T) {
		query := "(SELECT id FROM a UNION ALL SELECT id FROM b) INTERSECT SELECT id FROM c"
		root := parseWithGrammar(t, sql.GrammarWithGroupedSetOperations(), query)
		require.Empty(t, sql.Diagnostics(root))
		file := root.(*sql.File)
		require.Len(t, fileStatements(file), 1)
		setOp := fileStatements(file)[0].(*sql.SetOperation)
		require.Equal(t, sql.SetOperationKind, setOp.Info().Kind)
		require.Equal(t, 0, setOp.Info().Span.Start)
		require.Equal(t, len(query), setOp.Info().Span.End)
		require.Equal(t, "INTERSECT", setOp.Operator().Value())
		require.Equal(t, "DISTINCT", setOp.EffectiveModifier())

		group := setOp.Left().(*sql.SetGroup)
		require.Equal(t, sql.SetGroupKind, group.Info().Kind)
		require.Equal(t, "(SELECT id FROM a UNION ALL SELECT id FROM b)", query[group.Info().Span.Start:group.Info().Span.End])
		innerSet := group.Query().(*sql.SetOperation)
		require.Equal(t, sql.SetOperationKind, innerSet.Info().Kind)
		require.Equal(t, "SELECT id FROM a UNION ALL SELECT id FROM b", query[innerSet.Info().Span.Start:innerSet.Info().Span.End])
		leftSel := innerSet.Left().(*sql.Select)
		require.Equal(t, "SELECT id FROM a", query[leftSel.Info().Span.Start:leftSel.Info().Span.End])
		require.Len(t, leftSel.Field("projections"), 1)
		require.Len(t, leftSel.Field("from"), 1)
		midSel := innerSet.Right().(*sql.Select)
		require.Equal(t, " SELECT id FROM b", query[midSel.Info().Span.Start:midSel.Info().Span.End])
		require.Len(t, midSel.Field("projections"), 1)
		require.Len(t, midSel.Field("from"), 1)

		rightSel := setOp.Right().(*sql.Select)
		require.Equal(t, sql.SelectKind, rightSel.Info().Kind)
		require.Equal(t, " SELECT id FROM c", query[rightSel.Info().Span.Start:rightSel.Info().Span.End])
		require.Len(t, rightSel.Field("projections"), 1)
		require.Len(t, rightSel.Field("from"), 1)
	})

	t.Run("recovery at missing-table, quoted-table, quoted-operand, and semicolon", func(t *testing.T) {
		cases := []struct {
			name         string
			query        string
			wantStmts    int
			wantSlot     string
			wantSpan     [2]int
			wantExpected []p.Pattern
			checkStmts   func(t *testing.T, stmts []tree.Node)
		}{
			{
				name:         "missing-table",
				query:        "SELECT id FROM WHERE id = 1; SELECT id FROM t",
				wantStmts:    2,
				wantSlot:     "missing-table",
				wantSpan:     [2]int{15, 15},
				wantExpected: []p.Pattern{p.Kind(sql.NameToken), p.Kind(sql.QuotedNameToken)},
				checkStmts: func(t *testing.T, stmts []tree.Node) {
					first := stmts[0].(*sql.Select)
					require.Equal(t, sql.SelectKind, first.Info().Kind)
					require.Len(t, first.Field("from"), 1)
					_, isErr := first.Field("from")[0].(*p.ErrorNode)
					require.True(t, isErr)
					require.Len(t, first.Field("where"), 1)
					second := stmts[1].(*sql.Select)
					require.Equal(t, sql.SelectKind, second.Info().Kind)
					require.Empty(t, sql.Diagnostics(second))
					require.Equal(t, " SELECT id FROM t", "SELECT id FROM WHERE id = 1; SELECT id FROM t"[second.Info().Span.Start:second.Info().Span.End])
				},
			},
			{
				name:         "quoted-table",
				query:        "SELECT id FROM \"broken\n; SELECT id FROM t",
				wantStmts:    2,
				wantSlot:     "quoted-table",
				wantSpan:     [2]int{14, 22},
				wantExpected: []p.Pattern{p.Kind(sql.NameToken), p.Kind(sql.QuotedNameToken)},
				checkStmts: func(t *testing.T, stmts []tree.Node) {
					first := stmts[0].(*sql.Select)
					require.Len(t, first.Field("from"), 1)
					_, isErr := first.Field("from")[0].(*p.ErrorNode)
					require.True(t, isErr)
					second := stmts[1].(*sql.Select)
					require.Equal(t, sql.SelectKind, second.Info().Kind)
					require.Empty(t, sql.Diagnostics(second))
					require.Equal(t, " SELECT id FROM t", "SELECT id FROM \"broken\n; SELECT id FROM t"[second.Info().Span.Start:second.Info().Span.End])
				},
			},
			{
				name:         "quoted-operand",
				query:        "SELECT id FROM t WHERE id = 'broken\n; SELECT id FROM u",
				wantStmts:    2,
				wantSlot:     "quoted-operand",
				wantSpan:     [2]int{27, 35},
				wantExpected: []p.Pattern{p.Kind(sql.NameToken), p.Kind(sql.QuotedNameToken), p.Kind(sql.StringToken), p.Kind(sql.NumberToken)},
				checkStmts: func(t *testing.T, stmts []tree.Node) {
					first := stmts[0].(*sql.Select)
					require.Len(t, first.Field("where"), 1)
					cmp := first.Field("where")[0].(*sql.Comparison)
					_, isErr := cmp.One("right").(*p.ErrorNode)
					require.True(t, isErr)
					second := stmts[1].(*sql.Select)
					require.Equal(t, sql.SelectKind, second.Info().Kind)
					require.Empty(t, sql.Diagnostics(second))
					require.Equal(t, " SELECT id FROM u", "SELECT id FROM t WHERE id = 'broken\n; SELECT id FROM u"[second.Info().Span.Start:second.Info().Span.End])
				},
			},
			{
				name:         "semicolon-recovery",
				query:        "SELECT FROM t; SELECT id FROM u",
				wantStmts:    2,
				wantSlot:     "file",
				wantSpan:     [2]int{0, 13},
				wantExpected: []p.Pattern{p.Kind(sql.Symbol("*")), p.Kind(sql.NameToken), p.Kind(sql.QuotedNameToken), p.Kind(sql.StringToken), p.Kind(sql.NumberToken)},
				checkStmts: func(t *testing.T, stmts []tree.Node) {
					_, isErr := stmts[0].(*p.ErrorNode)
					require.True(t, isErr)
					second := stmts[1].(*sql.Select)
					require.Equal(t, sql.SelectKind, second.Info().Kind)
					require.Empty(t, sql.Diagnostics(second))
					require.Equal(t, " SELECT id FROM u", "SELECT FROM t; SELECT id FROM u"[second.Info().Span.Start:second.Info().Span.End])
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				root, err := sql.Parse(sql.NewSnapshot(tree.SourceID(tc.name), tc.query))
				require.NoError(t, err)
				file := root.(*sql.File)
				stmts := fileStatements(file)
				require.Len(t, stmts, tc.wantStmts)
				diags := sql.Diagnostics(root)
				require.Len(t, diags, 1)
				d := diags[0]
				require.Equal(t, tc.wantSlot, d.Slot())
				require.Equal(t, tc.wantSpan[0], d.Problem().Span.Start)
				require.Equal(t, tc.wantSpan[1], d.Problem().Span.End)
				require.Equal(t, tc.wantExpected, d.Problem().Expected)
				tc.checkStmts(t, stmts)
			})
		}
	})
}
