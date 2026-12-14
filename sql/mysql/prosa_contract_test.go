package mysql_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	parsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/mysql"
	p "github.com/xiam/leafkit/parser"
)

// The handwritten grammar reports expected kinds in choice order.
func TestProsaDiagnosticParity(t *testing.T) {
	parser, err := mysql.New(parsers.Config{Level: parsers.Grammar})
	require.NoError(t, err)
	for _, tc := range []struct {
		input   string
		at      int
		kinds   string
		message string
	}{
		{"SELECT id FROM t LIMIT 3,", 25, "sql:number", "unexpected end of input"},
		{"SELECT id FROM t STRAIGHT_JOIN u ON", 35, "sql:name sql:quoted-name mysql:backtick-name sql:string sql:number sql:(", "unexpected end of input"},
		{"SELECT `broken FROM t", 7, "sql:* sql:name sql:quoted-name mysql:backtick-name sql:string sql:number sql:(", "unexpected sql:unterminated-name \"`broken FROM t\""},
	} {
		t.Run(tc.input, func(t *testing.T) {
			var got []parsers.Diagnostic
			treeCount := 0
			for event, err := range parser.Parse(strings.NewReader(tc.input)) {
				require.NoError(t, err)
				switch event.Kind {
				case parsers.DiagnosticEvent:
					got = append(got, event.Diagnostic)
				case parsers.TreeEvent:
					treeCount++
					require.Equal(t, "(sql:file (leafkit:error))", sql.Canonical(event.Tree))
					problems := sql.Diagnostics(event.Tree)
					require.Len(t, problems, 1)
					problem := problems[0].Problem()
					require.Equal(t, tc.at, problem.Found.Point.Start)
					require.Equal(t, 0, problem.Span.Start)
					require.Equal(t, len(tc.input), problem.Span.End)
					var expected []p.Pattern
					for _, kind := range strings.Fields(tc.kinds) {
						expected = append(expected, p.Kind(p.TokenKind(kind)))
					}
					require.Equal(t, expected, problem.Expected)
				}
			}
			require.Equal(t, 1, treeCount)
			var want []parsers.Diagnostic
			if strings.Contains(tc.input, "`") {
				want = append(want, parsers.Diagnostic{Code: "sql:unterminated-name", Stage: parsers.Lexical, Start: 7, End: 21, Message: "quoted name is not terminated"})
			}
			want = append(want, parsers.Diagnostic{Code: "sql:syntax", Stage: parsers.Syntax, End: int64(len(tc.input)), Message: tc.message})
			require.Equal(t, want, got)
		})
	}
}
