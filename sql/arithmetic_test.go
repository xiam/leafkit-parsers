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

func TestSelectArithmetic(t *testing.T) {
	const text = "SELECT a + b * c, (a + b) * c AS total, a - b - c, a - (b - c); " +
		"SELECT * FROM t INNER JOIN u ON t.id + 1 = u.id WHERE (a + b) * c >= d - e ORDER BY a"
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			root := d.parseBoth(t, text)
			require.Empty(t, sql.Diagnostics(root))
			requireScriptKinds(t, root, sql.SelectKind, sql.SelectKind)
			first, _ := root.Child(0)
			projections := first.(*sql.Select).Projections()
			require.Len(t, projections, 4)

			name := func(n tree.Node) string { return n.(*sql.Identifier).Parts()[0].Value() }
			expression := func(i int) tree.Node { return projections[i].(*sql.Projection).One("expression") }
			checkBinary := func(node tree.Node, op string) *sql.Binary {
				t.Helper()
				require.IsType(t, &sql.Binary{}, node)
				binary := node.(*sql.Binary)
				require.Equal(t, sql.BinaryKind, binary.Info().Kind)
				require.Equal(t, op, binary.Operator().Value())
				for i, want := range []tree.Node{binary.Left(), binary.Operator(), binary.Right()} {
					child, ok := binary.Child(i)
					require.True(t, ok)
					require.Same(t, want, child)
				}
				return binary
			}
			sum := checkBinary(expression(0), "+")
			multiply := checkBinary(sum.Right(), "*")
			require.Equal(t, []string{"a", "b", "c"}, []string{name(sum.Left()), name(multiply.Left()), name(multiply.Right())})

			grouped := checkBinary(expression(1), "*")
			group := grouped.Left().(*sql.Group)
			require.Equal(t, sql.GroupKind, group.Info().Kind)
			inner := checkBinary(group.Expression(), "+")
			require.Equal(t, []string{"a", "b", "c"}, []string{name(inner.Left()), name(inner.Right()), name(grouped.Right())})
			alias := projections[1].(*sql.Projection).One("alias").(*sql.Lexeme)
			require.Equal(t, "total", alias.Value())
			snap := snapshot(text)
			groupAt := strings.Index(text, "(a + b)")
			atom := inner.Left().(*sql.Identifier).Parts()[0]
			require.Equal(t, tree.Span{Source: snap.ID(), Start: groupAt - 1, End: groupAt + len("(a + b)")}, group.Info().Span)
			require.Equal(t, tree.Span{Source: snap.ID(), Start: groupAt + 1, End: groupAt + 2}, atom.Range())
			require.Equal(t, tree.Span{Source: snap.ID(), Start: groupAt + 3, End: groupAt + 4}, inner.Operator().Range())
			require.Equal(t, inner.Operator().Range(), inner.Operator().Info().Span)
			require.Equal(t, tree.Span{Source: snap.ID(), Start: groupAt + 8, End: groupAt + 9}, grouped.Operator().Range())
			require.Equal(t, tree.Span{Source: snap.ID(), Start: groupAt + 15, End: groupAt + 20}, alias.Range())
			raw, err := snap.Raw(group.Info().Span)
			require.NoError(t, err)
			require.Equal(t, " (a + b)", raw)
			require.Equal(t, "+", inner.Operator().Raw())

			minus := checkBinary(expression(2), "-")
			left := checkBinary(minus.Left(), "-")
			require.Equal(t, []string{"a", "b", "c"}, []string{name(left.Left()), name(left.Right()), name(minus.Right())})
			minus = checkBinary(expression(3), "-")
			right := checkBinary(minus.Right().(*sql.Group).Expression(), "-")
			require.Equal(t, []string{"a", "b", "c"}, []string{name(minus.Left()), name(right.Left()), name(right.Right())})

			second, _ := root.Child(1)
			selectNode := second.(*sql.Select)
			require.Equal(t, sql.StarKind, selectNode.Projections()[0].(*sql.Projection).One("expression").Info().Kind)
			where := selectNode.One("where").(*sql.Comparison)
			checkBinary(where.One("left"), "*")
			checkBinary(where.One("right"), "-")
			join := selectNode.One("joins").(*sql.Join).One("condition").(*sql.Comparison)
			checkBinary(join.One("left"), "+")

			printed, err := d.print(root)
			require.NoError(t, err)
			require.Equal(t, text, printed)
			fresh := d.parseBoth(t, printed)
			require.Empty(t, sql.Diagnostics(fresh))
			require.Equal(t, sql.Canonical(root), sql.Canonical(fresh))
			_, err = sql.Print(second)
			require.Error(t, err)
		})
	}
}

func TestSelectArithmeticBoundaries(t *testing.T) {
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			for _, text := range []string{
				"SELECT -a FROM t", "SELECT a + -b FROM t", "SELECT f(a) + 1 FROM t",
				"SELECT CAST(a AS int) FROM t", "SELECT a / b FROM t",
				"SELECT a FROM t ORDER BY a * b", "SELECT a FROM t ORDER BY (a)",
			} {
				require.NotEmpty(t, sql.Diagnostics(d.parseBoth(t, text)), text)
			}

			// Ordinary calls opt into PostgreSQL projections, without adding
			// calls as arithmetic operands in any dialect.
			callDiagnostics := sql.Diagnostics(d.parseBoth(t, "SELECT f(a) FROM t"))
			if d.name == "PostgreSQL" {
				require.Empty(t, callDiagnostics)
			} else {
				require.NotEmpty(t, callDiagnostics)
			}

			// Longest matches still keep comment openers and delimited text intact.
			text := "SELECT a--1 + b\n, a-/* + */b; SELECT " + d.quotedOperand + "/* - */+'+*-';"
			root := d.parseBoth(t, text)
			require.Empty(t, sql.Diagnostics(root))
			printed, err := d.print(root)
			require.NoError(t, err)
			require.Contains(t, printed, "SELECT a, a - b; SELECT ")
			require.Equal(t, sql.Canonical(root), sql.Canonical(d.parseBoth(t, printed)))
		})
	}

	require.NotEmpty(t, sql.Diagnostics(projectionOnlyDialects[0].parseBoth(t,
		"SELECT DISTINCT ON (a + b) a FROM t")))
	mysql := projectionOnlyDialects[1]
	require.Empty(t, sql.Diagnostics(mysql.parseBoth(t,
		"SELECT a FROM t STRAIGHT_JOIN u ON t.id + 1 = u.id")))
	for _, text := range []string{
		"SELECT a + b FROM t", "SELECT a - b FROM t", "SELECT a * b FROM t",
		"SELECT (a) FROM t", "SELECT a FROM t WHERE a = b * c",
	} {
		require.NotEmpty(t, sql.Diagnostics(parse(t, text, false)), text)
		root, err := tsql.Parse(snapshot(text))
		require.NoError(t, err)
		require.NotEmpty(t, sql.Diagnostics(root), text)
	}
}

func TestSelectArithmeticEdit(t *testing.T) {
	for _, d := range projectionOnlyDialects {
		for _, tc := range []struct {
			name, prefix, removed, suffix string
			found                         p.TokenKind
			expected                      p.Pattern
		}{
			{"closing parenthesis", "SELECT (1 + 2", ")", " AS total", sql.Keyword("AS"), p.Kind(sql.Symbol(")"))},
			{"right operand", "SELECT a FROM t WHERE a = b + ", "2", "", sql.Symbol(";"), p.Kind(sql.NumberToken)},
		} {
			t.Run(d.name+"/"+tc.name, func(t *testing.T) {
				const sentinel = "; " + scriptSelect
				original := tc.prefix + tc.removed + tc.suffix + sentinel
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
				require.Equal(t, at+len(tc.suffix)-len(strings.TrimLeft(tc.suffix, " ")), problem.Found.Point.Start)
				require.Equal(t, tc.found, problem.Found.Token.Kind)
				require.Contains(t, problem.Expected, tc.expected)

				repaired, err := session.Apply(p.Edit{Base: broken.Revision(), Start: at, End: at, Text: tc.removed})
				require.NoError(t, err)
				requireScriptKinds(t, repaired.Root(), sql.SelectKind, sql.SelectKind)
				require.Empty(t, repaired.Diagnostics())
				require.Equal(t, original, repaired.Snapshot().Text())
				require.NotEqual(t, first.Snapshot().ID(), repaired.Snapshot().ID())
				require.Equal(t, original, first.Snapshot().Text())
				require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(repaired.Root()))

				for _, result := range []p.EditResult[tree.Node]{first, broken, repaired} {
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
