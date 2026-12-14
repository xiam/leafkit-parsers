package tsql_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xiam/bytescan/cursor"
	parsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/tsql"
	adapter "github.com/xiam/leafkit/adapter/bytescan"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

func TestProsaNameContract(t *testing.T) {
	const input = `SELECT [a]]b], plain_col, "q""col" FROM [dbo]."User""s"`
	root, err := tsql.Parse(sql.NewSnapshot("name-contract", input))
	require.NoError(t, err)
	require.Empty(t, sql.Diagnostics(root))
	require.NoError(t, tree.Validate(root))

	type wantName struct {
		raw       string
		value     string
		quoted    bool
		spanStart int
	}
	want := []wantName{
		{raw: "[a]]b]", value: "a]b", quoted: true, spanStart: 6},
		{raw: "plain_col", value: "plain_col", quoted: false, spanStart: 14},
		{raw: `"q""col"`, value: `q"col`, quoted: true, spanStart: 25},
		{raw: "[dbo]", value: "dbo", quoted: true, spanStart: 39},
		{raw: `"User""s"`, value: `User"s`, quoted: true, spanStart: 46},
	}

	var got []*sql.Lexeme
	for lex := range tree.All[*sql.Lexeme](root) {
		if lex.Info().Kind == sql.NameKind {
			got = append(got, lex)
		}
	}
	require.Len(t, got, len(want))

	offset := 0
	for i, w := range want {
		lex := got[i]
		require.Equal(t, sql.NameKind, lex.Info().Kind)
		require.Equal(t, w.raw, lex.Raw())
		require.Equal(t, w.value, lex.Value())
		require.Equal(t, w.quoted, lex.Quoted())

		idx := strings.Index(input[offset:], w.raw)
		require.GreaterOrEqual(t, idx, 0)
		start := offset + idx
		end := start + len(w.raw)
		offset = end

		wantRange := tree.Span{Source: "name-contract", Start: start, End: end}
		require.Equal(t, tree.Span{Source: "name-contract", Start: w.spanStart, End: end}, lex.Info().Span)
		require.Equal(t, wantRange, lex.Range())
		raw, err := lex.Snapshot().Raw(lex.Range())
		require.NoError(t, err)
		require.Equal(t, w.raw, raw)
	}
}

// The handwritten grammar reports expected kinds in choice order.
func TestProsaNameDiagnosticParity(t *testing.T) {
	parser, err := tsql.New(parsers.Config{Level: parsers.Grammar})
	require.NoError(t, err)
	for _, tc := range []struct {
		input   string
		at      int
		kinds   string
		message string
		lexical bool
	}{
		{
			input:   "SELECT [broken FROM t",
			at:      7,
			kinds:   "sql:* tsql:bracket-name sql:name sql:quoted-name sql:string sql:number",
			message: `unexpected sql:unterminated-name "[broken FROM t"`,
			lexical: true,
		},
		{
			input:   "SELECT id FROM t INNER JOIN u ON",
			at:      32,
			kinds:   "tsql:bracket-name sql:name sql:quoted-name sql:string sql:number",
			message: "unexpected end of input",
		},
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
			if tc.lexical {
				want = append(want, parsers.Diagnostic{
					Code:    "sql:unterminated-name",
					Stage:   parsers.Lexical,
					Start:   int64(tc.at),
					End:     int64(len(tc.input)),
					Message: "quoted name is not terminated",
				})
			}
			want = append(want, parsers.Diagnostic{
				Code:    "sql:syntax",
				Stage:   parsers.Syntax,
				End:     int64(len(tc.input)),
				Message: tc.message,
			})
			require.Equal(t, want, got)
		})
	}
}

func TestEditProsaName(t *testing.T) {
	const initial = `SELECT [a]]b] FROM users`
	session, err := p.OpenEdit(initial, tsql.EditBinding)
	require.NoError(t, err)
	cur := session.Current()
	require.Empty(t, cur.Diagnostics())

	// Replace bracket name with double-quoted name, then with bare name.
	for _, tc := range []struct {
		start, end int
		insert     string
		wantSQL    string
	}{
		{7, 13, `"a""b"`, `SELECT "a""b" FROM users`},
		{7, 13, `plain_id`, `SELECT plain_id FROM users`},
	} {
		cur, err = session.Apply(p.Edit{Base: cur.Revision(), Start: tc.start, End: tc.end, Text: tc.insert})
		require.NoError(t, err)
		require.Empty(t, cur.Diagnostics())
		fresh, err := tsql.Parse(sql.NewSnapshot("fresh", tc.wantSQL))
		require.NoError(t, err)
		require.Empty(t, sql.Diagnostics(fresh))
		require.Equal(t, sql.Canonical(fresh), sql.Canonical(cur.Root()))
	}
}

// Preserves the historical Build.Slot == "name" observed by custom LeafKit
// builders across bracketed, bare, and double-quoted T-SQL identifiers.
func TestProsaNameBuilderSlot(t *testing.T) {
	const input = `SELECT [bracket], bare, "quoted" FROM t`
	snap := sql.NewSnapshot("slot-contract", input)
	base := tsql.Builders(snap)
	var seen []struct {
		slot string
		raw  string
	}
	wrapped := base
	wrapped.Node = func(b p.Build[tree.Node]) (tree.Node, error) {
		node, err := base.Node(b)
		if err == nil && b.Kind == sql.NameKind {
			lex, ok := node.(*sql.Lexeme)
			require.True(t, ok)
			seen = append(seen, struct {
				slot string
				raw  string
			}{slot: b.Slot, raw: lex.Raw()})
		}
		return node, err
	}

	engine, err := p.Configure(tsql.Grammar(), wrapped, p.Limits{})
	require.NoError(t, err)
	cur := cursor.NewReader(strings.NewReader(input))
	source, err := adapter.New(snap.ID(), tsql.Scanner(cur), cur, p.Request{}, sql.Trivia())
	require.NoError(t, err)
	root, status, err := engine.Start(source, "").Run()
	require.NoError(t, err)
	require.Equal(t, p.Done, status)
	require.Empty(t, sql.Diagnostics(root))

	require.Equal(t, []struct {
		slot string
		raw  string
	}{
		{slot: "name", raw: "[bracket]"},
		{slot: "name", raw: "bare"},
		{slot: "name", raw: `"quoted"`},
		{slot: "name", raw: "t"},
	}, seen)
}
