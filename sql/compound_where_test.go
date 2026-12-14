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

func TestCompoundWhere(t *testing.T) {
	const prefix = "SELECT 'λ' FROM t WHERE "
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			check := func(input, printed string) tree.Node {
				t.Helper()
				root := d.parseBoth(t, prefix+input)
				require.Empty(t, sql.Diagnostics(root))
				require.NoError(t, tree.Validate(root))
				actual, err := d.print(root)
				require.NoError(t, err)
				require.Equal(t, prefix+printed, actual)
				fresh := d.parseBoth(t, actual)
				require.Empty(t, sql.Diagnostics(fresh))
				require.Equal(t, sql.Canonical(root), sql.Canonical(fresh))
				stmt, _ := root.Child(0)
				return stmt.(*sql.Select).One("where")
			}
			logical := func(node tree.Node, op string) *sql.Logical {
				t.Helper()
				require.IsType(t, &sql.Logical{}, node)
				result := node.(*sql.Logical)
				require.Equal(t, sql.LogicalKind, result.Info().Kind)
				require.Equal(t, op, result.Operator().Value())
				for i, expected := range []tree.Node{result.Left(), result.Operator(), result.Right()} {
					child, ok := result.Child(i)
					require.True(t, ok)
					require.Same(t, expected, child)
				}
				return result
			}
			comparison := func(node tree.Node, left, right string) {
				t.Helper()
				require.IsType(t, &sql.Comparison{}, node)
				cmp := node.(*sql.Comparison)
				require.Equal(t, left, cmp.One("left").(*sql.Identifier).Parts()[0].Value())
				require.Equal(t, "=", cmp.One("operator").(*sql.Lexeme).Value())
				require.Equal(t, right, cmp.One("right").(*sql.Lexeme).Value())
			}
			span := func(snap *sql.Snapshot, actual tree.Span, raw string) {
				t.Helper()
				start := strings.Index(snap.Text(), raw)
				require.GreaterOrEqual(t, start, 0)
				require.Equal(t, tree.Span{Source: snap.ID(), Start: start, End: start + len(raw)}, actual)
				got, err := snap.Raw(actual)
				require.NoError(t, err)
				require.Equal(t, raw, got)
			}

			const mixed = "a = 1 or b = 2 aNd c = 3"
			or := logical(check(mixed, "a = 1 OR b = 2 AND c = 3"), "OR")
			and := logical(or.Right(), "AND")
			comparison(or.Left(), "a", "1")
			comparison(and.Left(), "b", "2")
			comparison(and.Right(), "c", "3")
			snap := snapshot(prefix + mixed)
			span(snap, or.Info().Span, " "+mixed)
			span(snap, and.Info().Span, " b = 2 aNd c = 3")
			for _, op := range []*sql.Lexeme{or.Operator(), and.Operator()} {
				require.Equal(t, sql.OperatorKind, op.Info().Kind)
				require.Equal(t, op.Range(), op.Info().Span)
				span(snap, op.Range(), op.Raw())
			}
			span(snap, and.Right().(*sql.Comparison).One("right").(*sql.Lexeme).Range(), "3")

			const grouped = "(a = 1 OR b = 2) AND c = 3"
			and = logical(check(grouped, grouped), "AND")
			require.IsType(t, &sql.PredicateGroup{}, and.Left())
			group := and.Left().(*sql.PredicateGroup)
			require.Equal(t, sql.PredicateGroupKind, group.Info().Kind)
			span(snapshot(prefix+grouped), group.Info().Span, " (a = 1 OR b = 2)")
			or = logical(group.Predicate(), "OR")
			child, ok := group.Child(0)
			require.True(t, ok)
			require.Same(t, or, child)
			comparison(or.Left(), "a", "1")
			comparison(or.Right(), "b", "2")
			comparison(and.Right(), "c", "3")

			const operands = "(a + b) * c = 1 OR d = (e - 2)"
			or = logical(check(operands, operands), "OR")
			left := or.Left().(*sql.Comparison).One("left").(*sql.Binary)
			require.Equal(t, "*", left.Operator().Value())
			require.IsType(t, &sql.Group{}, left.Left())
			right := or.Right().(*sql.Comparison).One("right").(*sql.Group)
			require.Equal(t, "-", right.Expression().(*sql.Binary).Operator().Value())

			for _, op := range []string{"AND", "OR"} {
				text := strings.Join([]string{"a = 1", "b = 2", "c = 3"}, " "+op+" ")
				outer := logical(check(text, text), op)
				inner := logical(outer.Left(), op)
				comparison(inner.Left(), "a", "1")
				comparison(inner.Right(), "b", "2")
				comparison(outer.Right(), "c", "3")
			}
			comparison(check("a = 1", "a = 1"), "a", "1")
			const nested = "((a = 1)) AND (b = 2 OR (c = 3))"
			check(nested, nested)
		})
	}
}

func TestWhereNotAndNullTests(t *testing.T) {
	const prefix = "SELECT a FROM t WHERE "
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			parsePredicate := func(input string) tree.Node {
				t.Helper()
				root := d.parseBoth(t, prefix+input)
				require.Empty(t, sql.Diagnostics(root))
				_, err := sql.Print(root)
				require.Error(t, err)
				_, err = sql.PrintWithCompoundWhere(root, nil)
				require.NoError(t, err)
				printed, err := d.print(root)
				require.NoError(t, err)
				reparsed := d.parseBoth(t, printed)
				require.Equal(t, sql.Canonical(root), sql.Canonical(reparsed))
				statement, _ := root.Child(0)
				return statement.(*sql.Select).One("where")
			}

			not := parsePredicate("NOT NOT a = 1").(*sql.Not)
			require.Equal(t, sql.NotKind, not.Info().Kind)
			require.Equal(t, "NOT", not.Operator().Value())
			inner := not.Operand().(*sql.Not)
			require.Equal(t, "NOT", inner.Operator().Value())
			require.IsType(t, &sql.Comparison{}, inner.Operand())

			not = parsePredicate("NOT NOT NOT a = 1").(*sql.Not)
			inner = not.Operand().(*sql.Not)
			require.IsType(t, &sql.Not{}, inner.Operand())
			trivia := "SELECT 'λ' FROM t WHERE /*c*/ NOT  NOT /*d*/ NOT a = 1"
			triviaRoot := d.parseBoth(t, trivia)
			require.Empty(t, sql.Diagnostics(triviaRoot))
			triviaStatement, ok := triviaRoot.Child(0)
			require.True(t, ok)
			triviaNode := triviaStatement.(*sql.Select).One("where").(*sql.Not)
			notStarts := make([]int, 0, 3)
			searchFrom := 0
			for range 3 {
				next := strings.Index(trivia[searchFrom:], "NOT")
				require.GreaterOrEqual(t, next, 0)
				start := searchFrom + next
				notStarts = append(notStarts, start)
				searchFrom = start + len("NOT")
			}
			notNodes := []*sql.Not{triviaNode, triviaNode.Operand().(*sql.Not), triviaNode.Operand().(*sql.Not).Operand().(*sql.Not)}
			operandStart := strings.Index(trivia, "a = 1") - 1
			operandStarts := []int{notStarts[1], notStarts[2], operandStart}
			for i, notNode := range notNodes {
				require.Equal(t, tree.Span{Source: triviaRoot.Info().Span.Source, Start: notStarts[i], End: len(trivia)}, notNode.Info().Span)
				require.Equal(t, tree.Span{Source: triviaRoot.Info().Span.Source, Start: notStarts[i], End: notStarts[i] + len("NOT")}, notNode.Operator().Range())
				require.Equal(t, tree.Span{Source: triviaRoot.Info().Span.Source, Start: operandStarts[i], End: len(trivia)}, notNode.Operand().Info().Span)
			}

			for _, input := range []string{
				"a+b+c+d+e IS NULL",
				"a.b.c.d.e IS NOT NULL",
				"s.t.c + 1 + x.y IS NULL",
				"NOT a+b+c+d+e IS NULL",
				"(a+b+c+d+e IS NULL)",
				"(a) IS NULL",
				"(a + 1) IS NOT NULL",
				"(a) + 1 IS NULL",
				"NOT (a) IS NULL",
				"((a) IS NULL)",
			} {
				root := d.parseBoth(t, prefix+input)
				require.Empty(t, sql.Diagnostics(root), input)
				var nullTests int
				for node := range tree.Walk(root) {
					if node.Info().Kind == sql.NullTestKind {
						nullTests++
					}
				}
				require.Greater(t, nullTests, 0, input)
				printed, err := d.print(root)
				require.NoError(t, err)
				reparsed := d.parseBoth(t, printed)
				require.Empty(t, sql.Diagnostics(reparsed), input)
				require.Equal(t, sql.Canonical(root), sql.Canonical(reparsed), input)
			}

			not = parsePredicate("NOT (foo = 1 OR bar IS NULL)").(*sql.Not)
			require.IsType(t, &sql.PredicateGroup{}, not.Operand())
			group := not.Operand().(*sql.PredicateGroup)
			disjunction := group.Predicate().(*sql.Logical)
			require.IsType(t, &sql.Comparison{}, disjunction.Left())
			null := disjunction.Right().(*sql.NullTest)
			require.Equal(t, "IS", null.Operator().Value())
			require.Nil(t, null.Not())
			require.Equal(t, "NULL", null.Null().Value())
			not = parsePredicate("NOT a IS NULL").(*sql.Not)
			require.IsType(t, &sql.NullTest{}, not.Operand())
			logical := parsePredicate("NOT a = 1 AND b = 2").(*sql.Logical)
			require.IsType(t, &sql.Not{}, logical.Left())
			require.IsType(t, &sql.Comparison{}, logical.Right())

			null = parsePredicate("a IS NOT NULL").(*sql.NullTest)
			require.Equal(t, "IS", null.Operator().Value())
			require.Equal(t, "NOT", null.Not().Value())
			require.Equal(t, "NULL", null.Null().Value())
			require.IsType(t, &sql.Identifier{}, null.Operand())
			null = parsePredicate("a + 1 IS NOT NULL").(*sql.NullTest)
			require.IsType(t, &sql.Binary{}, null.Operand())
			null = parsePredicate("a IS NOT NULL").(*sql.NullTest)
			text := prefix + "a IS NOT NULL"
			snap := snapshot(text)
			require.Equal(t, tree.Span{Source: snap.ID(), Start: len(prefix) - 1, End: len(text)}, null.Info().Span)
			require.Equal(t, tree.Span{Source: snap.ID(), Start: len(prefix) + 2, End: len(prefix) + 4}, null.Operator().Range())
			require.Equal(t, tree.Span{Source: snap.ID(), Start: len(prefix) + 5, End: len(prefix) + 8}, null.Not().Range())
			require.Equal(t, tree.Span{Source: snap.ID(), Start: len(prefix) + 9, End: len(prefix) + 13}, null.Null().Range())
			for i, want := range []tree.Node{null.Operand(), null.Operator(), null.Not(), null.Null()} {
				child, ok := null.Child(i)
				require.True(t, ok)
				require.Same(t, want, child)
			}

			for _, input := range []string{
				"not = 1",
				"NOT = 1",
				"is = null",
				"t.not = 1 AND null = is",
			} {
				root := d.parseBoth(t, prefix+input)
				require.Empty(t, sql.Diagnostics(root), input)
			}
			root := d.parseBoth(t, "SELECT not FROM t")
			require.Empty(t, sql.Diagnostics(root))
			for _, input := range []string{
				"a IS NULL IS NULL",
				"a = 1 IS NULL",
				"a IS TRUE",
				"a IS",
				"NOT",
			} {
				rejected := d.parseBoth(t, prefix+input)
				require.NotEmpty(t, sql.Diagnostics(rejected), input)
			}
		})
	}
}

func TestCompoundWhereBoundaries(t *testing.T) {
	const join = "SELECT a FROM t INNER JOIN u ON t.id = u.id"
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			text := join + ` WHERE and_count = 1 AND "or" = 'AND' ORDER BY a`
			root := d.parseBoth(t, text)
			require.Empty(t, sql.Diagnostics(root))
			stmt, _ := root.Child(0)
			selectNode := stmt.(*sql.Select)
			require.IsType(t, &sql.Comparison{}, selectNode.One("joins").(*sql.Join).One("condition"))
			require.IsType(t, &sql.Logical{}, selectNode.One("where"))
			printed, err := d.print(root)
			require.NoError(t, err)
			require.Equal(t, text, printed)
			_, err = sql.PrintWithSelectArithmetic(root, nil)
			require.Error(t, err)

			for _, rejected := range []string{
				join + " AND t.a = u.a",
				"SELECT a FROM t INNER JOIN u ON (t.id = u.id)",
				"SELECT a FROM t INNER JOIN u ON NOT t.id = u.id",
				"SELECT a FROM t INNER JOIN u ON t.id IS NULL",
				"SELECT a FROM t INNER JOIN u ON t.id IS NOT NULL",
				"SELECT a FROM t WHERE a = 1 OR b",
				"SELECT a FROM t WHERE (a + b)",
			} {
				require.NotEmpty(t, sql.Diagnostics(d.parseBoth(t, rejected)), rejected)
			}
		})
	}

	postgres := projectionOnlyDialects[0]
	root := postgres.parseBoth(t, "SELECT a FROM t WHERE and$tag$ = 1 OR or$tag$ = 2 LIMIT 3")
	require.Empty(t, sql.Diagnostics(root))
	mysql := projectionOnlyDialects[1]
	const straight = "SELECT a FROM t STRAIGHT_JOIN u ON t.id = u.id"
	require.Empty(t, sql.Diagnostics(mysql.parseBoth(t, straight+" WHERE a = 1 OR a = 2")))
	require.NotEmpty(t, sql.Diagnostics(mysql.parseBoth(t, straight+" OR t.a = u.a")))
	for _, op := range []string{"&&", "||", "XOR"} {
		text := "SELECT a FROM t WHERE a = 1 " + op + " a = 2"
		require.NotEmpty(t, sql.Diagnostics(mysql.parseBoth(t, text)), text)
	}

	const bareNames = "SELECT and, or FROM t WHERE and = or"
	require.Empty(t, sql.Diagnostics(parse(t, bareNames, false)))
	server, err := tsql.Parse(snapshot(bareNames))
	require.NoError(t, err)
	require.Empty(t, sql.Diagnostics(server))
	for _, text := range []string{
		"SELECT a FROM t WHERE a = 1 AND b = 2",
		"SELECT a FROM t WHERE (a = 1)",
	} {
		require.NotEmpty(t, sql.Diagnostics(parse(t, text, false)))
		server, err := tsql.Parse(snapshot(text))
		require.NoError(t, err)
		require.NotEmpty(t, sql.Diagnostics(server))
	}
}

func TestCompoundWhereDeepPredicateGroups(t *testing.T) {
	text := "SELECT a FROM t WHERE " + strings.Repeat("(", 300) + "a = 1" + strings.Repeat(")", 300)
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			root := d.parseBoth(t, text)
			require.Empty(t, sql.Diagnostics(root))
		})
	}
}

func TestCompoundWhereEdit(t *testing.T) {
	for _, d := range projectionOnlyDialects {
		for _, tc := range []struct {
			name, prefix, removed, rest string
			expected                    p.Pattern
		}{
			{"dangling connector", "SELECT a FROM t WHERE a = 1 OR ", "b = 2", "", p.Kind(sql.NameToken)},
			{"predicate closer", "SELECT a FROM t WHERE (a = 1 OR b = 2", ")", "", p.Kind(sql.Symbol(")"))},
			{"arithmetic operand closer", "SELECT a FROM t WHERE (a + b", ")", " = 1 OR c = 2", p.Kind(sql.Symbol(")"))},
		} {
			t.Run(d.name+"/"+tc.name, func(t *testing.T) {
				original := tc.prefix + tc.removed + tc.rest + "; " + scriptSelect
				session, err := p.OpenEdit(original, d.edit)
				require.NoError(t, err)
				first := session.Current()
				require.Empty(t, first.Diagnostics())
				at := len(tc.prefix)
				broken, err := session.Apply(p.Edit{Base: first.Revision(), Start: at, End: at + len(tc.removed)})
				require.NoError(t, err)
				requireScriptKinds(t, broken.Root(), errorKind, sql.SelectKind)
				require.Len(t, broken.Diagnostics(), 1)
				problem := broken.Diagnostics()[0].Problem
				require.Equal(t, at+len(tc.rest), problem.Found.Point.Start)
				require.Equal(t, sql.Symbol(";"), problem.Found.Token.Kind)
				require.Contains(t, problem.Expected, tc.expected)

				repaired, err := session.Apply(p.Edit{Base: broken.Revision(), Start: at, End: at, Text: tc.removed})
				require.NoError(t, err)
				requireScriptKinds(t, repaired.Root(), sql.SelectKind, sql.SelectKind)
				require.Empty(t, repaired.Diagnostics())
				require.Equal(t, original, repaired.Snapshot().Text())
				require.NotEqual(t, first.Snapshot().ID(), repaired.Snapshot().ID())
				require.Equal(t, original, first.Snapshot().Text())
				require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(repaired.Root()))

				for _, result := range []p.EditResult[tree.Node]{broken, repaired} {
					snap := result.Snapshot()
					last, _ := result.Root().Child(1)
					require.Equal(t, tree.Span{Source: snap.ID(), Start: len(snap.Text()) - len(scriptSelect) - 1, End: len(snap.Text())},
						last.Info().Span)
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
}

func TestNullTestEditRepair(t *testing.T) {
	const original = "SELECT a FROM t WHERE a IS NOT NULL; SELECT sentinel FROM keep"
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			session, err := p.OpenEdit(original, d.edit)
			require.NoError(t, err)
			first := session.Current()
			require.Empty(t, first.Diagnostics())
			start := strings.Index(original, "NULL")
			broken, err := session.Apply(p.Edit{Base: first.Revision(), Start: start, End: start + len("NULL")})
			require.NoError(t, err)
			require.NotEmpty(t, broken.Diagnostics())
			require.Contains(t, sql.Canonical(broken.Root()), "sentinel")

			fresh, err := d.parse(sql.NewSnapshot(broken.Snapshot().ID(), broken.Snapshot().Text()))
			require.NoError(t, err)
			require.Equal(t, sql.Canonical(fresh), sql.Canonical(broken.Root()))
			require.Equal(t, regions(t, fresh), regions(t, broken.Root()))
			var diagnostics []p.Diagnostic
			for _, leaf := range sql.Diagnostics(fresh) {
				diagnostics = append(diagnostics, p.Diagnostic{Slot: leaf.Slot(), Problem: leaf.Problem()})
			}
			require.Equal(t, diagnostics, broken.Diagnostics())
			problem := broken.Diagnostics()[0].Problem
			require.Empty(t, problem.Expected, "contextual NULL cannot contribute an expected pattern")
			require.Equal(t, start, problem.Found.Point.Start)
			require.Equal(t, start, problem.Found.Point.End)

			repaired, err := session.Apply(p.Edit{Base: broken.Revision(), Start: start, End: start, Text: "NULL"})
			require.NoError(t, err)
			require.Empty(t, repaired.Diagnostics())
			require.Equal(t, original, repaired.Snapshot().Text())
			require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(repaired.Root()))
			freshRepaired, err := d.parse(sql.NewSnapshot(repaired.Snapshot().ID(), repaired.Snapshot().Text()))
			require.NoError(t, err)
			require.Empty(t, sql.Diagnostics(freshRepaired))
			require.Equal(t, sql.Canonical(freshRepaired), sql.Canonical(repaired.Root()))
			require.Equal(t, regions(t, freshRepaired), regions(t, repaired.Root()))
		})
	}
}

func TestNotOperandEditRepairAndUTF8Diagnostics(t *testing.T) {
	const original = "SELECT 'λ' FROM t WHERE NOT a = 1; SELECT sentinel FROM keep"
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			session, err := p.OpenEdit(original, d.edit)
			require.NoError(t, err)
			first := session.Current()
			require.Empty(t, first.Diagnostics())
			start := strings.Index(original, "a = 1")
			broken, err := session.Apply(p.Edit{Base: first.Revision(), Start: start, End: start + len("a = 1")})
			require.NoError(t, err)
			require.NotEmpty(t, broken.Diagnostics())
			require.Contains(t, sql.Canonical(broken.Root()), "sentinel")
			fresh, err := d.parse(sql.NewSnapshot(broken.Snapshot().ID(), broken.Snapshot().Text()))
			require.NoError(t, err)
			require.Equal(t, sql.Canonical(fresh), sql.Canonical(broken.Root()))
			require.Equal(t, regions(t, fresh), regions(t, broken.Root()))
			var diagnostics []p.Diagnostic
			for _, leaf := range sql.Diagnostics(fresh) {
				diagnostics = append(diagnostics, p.Diagnostic{Slot: leaf.Slot(), Problem: leaf.Problem()})
			}
			require.Equal(t, diagnostics, broken.Diagnostics())
			repaired, err := session.Apply(p.Edit{Base: broken.Revision(), Start: start, End: start, Text: "a = 1"})
			require.NoError(t, err)
			require.Empty(t, repaired.Diagnostics())
			require.Equal(t, original, repaired.Snapshot().Text())
			require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(repaired.Root()))
			freshRepaired, err := d.parse(sql.NewSnapshot(repaired.Snapshot().ID(), repaired.Snapshot().Text()))
			require.NoError(t, err)
			require.Empty(t, sql.Diagnostics(freshRepaired))
			require.Equal(t, sql.Canonical(freshRepaired), sql.Canonical(repaired.Root()))
			require.Equal(t, regions(t, freshRepaired), regions(t, repaired.Root()))
		})
	}
}

func TestCompoundWhereQuoteRecovery(t *testing.T) {
	const text = "SELECT a FROM t WHERE a = 1 AND b = \"λ\n; " + scriptSelect
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			root := d.parseBoth(t, text)
			requireScriptKinds(t, root, sql.SelectKind, sql.SelectKind)
			stmt, _ := root.Child(0)
			and := stmt.(*sql.Select).One("where").(*sql.Logical)
			cmp := and.Right().(*sql.Comparison)
			diagnostics := sql.Diagnostics(root)
			require.Len(t, diagnostics, 1)
			require.Same(t, cmp.One("right"), diagnostics[0])
			diagnostic := diagnostics[0]
			require.Equal(t, "quoted-operand", diagnostic.Slot())
			require.Equal(t, sql.UnterminatedNameToken, diagnostic.Problem().Found.Token.Kind)
			require.Equal(t, strings.Index(text, "\""), diagnostic.Problem().Found.Point.Start)
			_, err := d.print(root)
			require.Error(t, err)
		})
	}
}

func BenchmarkCompoundWhere(b *testing.B) {
	grouped := func(depth int, inner string) string {
		return strings.Repeat("(", depth) + inner + strings.Repeat(")", depth)
	}
	for _, d := range projectionOnlyDialects {
		for _, tc := range []struct{ name, where string }{
			{"flat-comparison", "a = " + strings.Repeat("1 + ", 1999) + "1"},
			{"flat-boolean-1000", strings.Repeat("a = 1 OR ", 999) + "a = 1"},
			{"flat-boolean-2000", strings.Repeat("a = 1 OR ", 1999) + "a = 1"},
			{"arithmetic-groups-256", grouped(256, "a") + " = 1"},
			{"arithmetic-groups-512", grouped(512, "a") + " = 1"},
			{"predicate-groups-256", grouped(256, "a = 1")},
			{"predicate-groups-512", grouped(512, "a = 1")},
			{"boolean-groups-256", grouped(256, "a = 1 OR b = 2 AND c = 3")},
			{"boolean-groups-512", grouped(512, "a = 1 OR b = 2 AND c = 3")},
		} {
			b.Run(d.name+"/"+tc.name, func(b *testing.B) {
				snap := snapshot("SELECT a FROM t WHERE " + tc.where)
				b.ReportAllocs()
				b.ResetTimer()
				for range b.N {
					root, err := d.parse(snap)
					require.NoError(b, err)
					require.Empty(b, sql.Diagnostics(root))
				}
			})
		}
	}
}
