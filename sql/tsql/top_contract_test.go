package tsql_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	parsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/tsql"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

// These expectations were captured from the handwritten production before
// migrating it. Source IDs are per revision; positions below are byte offsets.
func TestProsaTOPBaseline(t *testing.T) {
	parser, err := tsql.New(parsers.Config{Level: parsers.Grammar})
	require.NoError(t, err)
	for _, tc := range []struct {
		input, count, problem string
		end, countStart       int
		ties                  bool
	}{
		{"select top (0002) with ties id from users order by id", "0002", "", 27, 12, true},
		{"SELECT TOP (9223372036854775807) id FROM t", "9223372036854775807", "", 32, 12, false},
		{"SELECT TOP (9223372036854775808) id FROM t", "", "unexpected sql:) \")\"", 0, 0, false},
		{"SELECT TOP (2) WITH TIES id FROM t", "", "unexpected end of input", 0, 0, false},
		{"SELECT TOP () id FROM t", "", "unexpected sql:) \")\"", 0, 0, false},
	} {
		t.Run(tc.input, func(t *testing.T) {
			var order []parsers.EventKind
			var root tree.Node
			var diagnostics []parsers.Diagnostic
			var tokenEnd int64
			for e, err := range parser.Parse(strings.NewReader(tc.input)) {
				require.NoError(t, err)
				if e.Kind == parsers.TokenEvent {
					require.Empty(t, order)
					require.Equal(t, tokenEnd, e.Token.Start)
					tokenEnd = e.Token.End
					continue
				}
				order = append(order, e.Kind)
				if e.Kind == parsers.TreeEvent {
					root = e.Tree
				}
				if e.Kind == parsers.DiagnosticEvent {
					diagnostics = append(diagnostics, e.Diagnostic)
				}
			}
			require.Equal(t, int64(len(tc.input)), tokenEnd)
			if tc.problem != "" {
				require.Equal(t, []parsers.EventKind{parsers.DiagnosticEvent, parsers.TreeEvent, parsers.EndEvent}, order)
				require.Equal(t, []parsers.Diagnostic{{Code: "sql:syntax", Stage: parsers.Syntax, Start: 0, End: int64(len(tc.input)), Message: tc.problem}}, diagnostics)
				require.Equal(t, "(sql:file (leafkit:error))", sql.Canonical(root))
				return
			}
			require.Equal(t, []parsers.EventKind{parsers.TreeEvent, parsers.EndEvent}, order)
			var tops []*tsql.Top
			for top := range tree.All[*tsql.Top](root) {
				tops = append(tops, top)
			}
			require.Len(t, tops, 1)
			top := tops[0]
			require.Equal(t, tc.count, top.Count().Value())
			require.Equal(t, tc.ties, top.WithTies())
			id := root.Info().Span.Source
			require.Equal(t, tree.Span{Source: id, Start: 6, End: tc.end}, top.Info().Span)
			require.Equal(t, tree.Span{Source: id, Start: tc.countStart, End: tc.countStart + len(tc.count)}, top.Count().Range())
		})
	}
}

func TestEditProsaTOP(t *testing.T) {
	const invalid = "SELECT TOP (2) WITH TIES id FROM t"
	session, err := p.OpenEdit(invalid, tsql.EditBinding)
	require.NoError(t, err)
	before := session.Current()
	require.Equal(t, "(sql:file (leafkit:error))", sql.Canonical(before.Root()))
	require.NotEmpty(t, before.Diagnostics())
	const suffix = " ORDER BY id"
	after, err := session.Apply(p.Edit{Base: before.Revision(), Start: len(invalid), End: len(invalid), Text: suffix})
	require.NoError(t, err)
	require.Empty(t, after.Diagnostics())
	require.Equal(t, `(sql:file (sql:select (tsql:top (sql:number "2") (tsql:with-ties)) (sql:projection (sql:identifier (sql:name "id"))) (sql:table (sql:identifier (sql:name "t"))) (sql:order (sql:identifier (sql:name "id")))))`, sql.Canonical(after.Root()))
}
