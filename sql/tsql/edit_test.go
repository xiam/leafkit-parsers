package tsql_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/tsql"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

const (
	projectionID = `(sql:projection (sql:identifier (sql:name "id")))`
	orderID      = `(sql:order (sql:identifier (sql:name "id")))`
)

func TestEditQuoteContext(t *testing.T) {
	const tail = " ORDER BY id"
	const top = `(tsql:top (sql:number "2"))`
	const table = `(sql:table (sql:identifier (sql:name "t")))`
	const comparison = `(sql:comparison (sql:identifier (sql:name "v")) (sql:operator "=")`
	for _, tc := range []struct {
		name, prefix, body, closer, value, valid, partial, slot string
		kind                                                    p.TokenKind
	}{
		{
			name: "bracket table", prefix: "SELECT TOP (2) id FROM ",
			body: "[a]]b λ ORDER BY", closer: "]", value: "a]b λ ORDER BY",
			valid: "(sql:file (sql:select " + top + " " + projectionID +
				` (sql:table (sql:identifier (sql:name "a]b λ ORDER BY"))) ` + orderID + "))",
			partial: "(sql:file (sql:select " + top + " " + projectionID + " (leafkit:error)))",
			slot:    "quoted-table", kind: sql.UnterminatedNameToken,
		},
		{
			name: "string operand", prefix: "SELECT id FROM t WHERE v = ",
			body: "'can''t λ ORDER BY", closer: "'", value: "can't λ ORDER BY",
			valid: "(sql:file (sql:select " + projectionID + " " + table + " " +
				comparison + ` (sql:string "can't λ ORDER BY")) ` + orderID + "))",
			partial: "(sql:file (sql:select " + projectionID + " " + table + " " +
				comparison + " (leafkit:error))))",
			slot: "quoted-operand", kind: sql.UnterminatedStringToken,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			open, closeAt := len(tc.prefix), len(tc.prefix)+len(tc.body)
			original := tc.prefix + tc.body + tc.closer + tail
			session, err := p.OpenEdit(original, tsql.EditBinding)
			require.NoError(t, err)
			first := session.Current()

			broken, err := session.Apply(p.Edit{Base: first.Revision(), Start: closeAt, End: closeAt + 1})
			require.NoError(t, err)
			unfinished := tc.prefix + tc.body + tail
			require.Equal(t, unfinished, broken.Snapshot().Text())
			for _, root := range []tree.Node{broken.Root(), parse(t, unfinished, true)} {
				require.NoError(t, tree.Validate(root))
				require.Equal(t, tc.partial, sql.Canonical(root))
				diagnostics := sql.Diagnostics(root)
				require.Len(t, diagnostics, 1)
				require.Equal(t, tc.slot, diagnostics[0].Slot())
				require.Equal(t, tc.kind, diagnostics[0].Problem().Found.Token.Kind)
				checkUnfinished(t, root, diagnostics[0].Problem(), unfinished, open, len(unfinished))
				_, err := tsql.Print(root)
				require.Error(t, err)
			}
			require.Equal(t, []p.Diagnostic{{Slot: tc.slot, Problem: sql.Diagnostics(broken.Root())[0].Problem()}}, broken.Diagnostics())

			restored, err := session.Apply(p.Edit{Base: broken.Revision(), Start: closeAt, End: closeAt, Text: tc.closer})
			require.NoError(t, err)
			require.Equal(t, original, restored.Snapshot().Text())
			require.Empty(t, restored.Diagnostics())
			require.NotEqual(t, first.Snapshot().ID(), broken.Snapshot().ID())
			require.NotEqual(t, broken.Snapshot().ID(), restored.Snapshot().ID())
			require.NotEqual(t, first.Snapshot().ID(), restored.Snapshot().ID())
			for _, root := range []tree.Node{first.Root(), restored.Root(), parse(t, original, true)} {
				require.NoError(t, tree.Validate(root))
				require.Empty(t, sql.Diagnostics(root))
				require.Equal(t, tc.valid, sql.Canonical(root))
				leaf := quotedLeaf(t, root)
				require.Equal(t, tc.value, leaf.Value())
				require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: open, End: closeAt + 1}, leaf.Range())
				require.Equal(t, tc.body+tc.closer, leaf.Raw())
			}

			oldRange := quotedLeaf(t, first.Root()).Range()
			oldText, err := first.Snapshot().Slice(oldRange)
			require.NoError(t, err)
			require.Equal(t, tc.body+tc.closer, oldText)
			_, err = restored.Snapshot().Slice(oldRange)
			require.Error(t, err)
		})
	}
}

func TestBracketLineBoundary(t *testing.T) {
	const prefix = "SELECT TOP (2) WITH TIES id FROM "
	const bracket = "[a ORDER BY ]]"
	const partial = "(sql:file (sql:select (tsql:top (sql:number \"2\") (tsql:with-ties)) " +
		projectionID + " (leafkit:error) " + orderID + "))"
	for _, newline := range []string{"\r", "\n", "\r\n"} {
		text := prefix + bracket + newline + "ORDER BY id"
		for _, chunked := range []bool{false, true} {
			root := parse(t, text, chunked)
			require.Equal(t, partial, sql.Canonical(root))
			diagnostics := sql.Diagnostics(root)
			require.Len(t, diagnostics, 1)
			require.Equal(t, "quoted-table", diagnostics[0].Slot())
			require.Equal(t, sql.UnterminatedNameToken, diagnostics[0].Problem().Found.Token.Kind)
			checkUnfinished(t, root, diagnostics[0].Problem(), text, len(prefix), len(prefix)+len(bracket))
		}
	}
}

func TestEscapedCloserAtEOF(t *testing.T) {
	const prefix = "SELECT id FROM "
	const text = prefix + "[a]]"
	for _, chunked := range []bool{false, true} {
		root := parse(t, text, chunked)
		require.Equal(t, "(sql:file (sql:select "+projectionID+" (leafkit:error)))", sql.Canonical(root))
		diagnostics := sql.Diagnostics(root)
		require.Len(t, diagnostics, 1)
		require.Equal(t, "quoted-table", diagnostics[0].Slot())
		problem := diagnostics[0].Problem()
		require.Equal(t, sql.UnterminatedNameToken, problem.Found.Token.Kind)
		checkUnfinished(t, root, problem, text, len(prefix), len(text))
	}
}

func checkUnfinished(t *testing.T, root tree.Node, problem p.Problem, text string, start, end int) {
	t.Helper()
	source := root.Info().Span.Source
	require.Equal(t, tree.Span{Source: source, Start: start, End: start}, problem.Found.Point)
	require.Equal(t, tree.Span{Source: source, Start: start, End: end}, problem.Found.Token.Span)
	require.Equal(t, tree.Span{Source: source, Start: start - 1, End: end}, problem.Span)
	require.Equal(t, text[start:end], problem.Found.Token.Text)
	require.Equal(t, []p.Token{problem.Found.Token}, problem.Skipped)
}

func quotedLeaf(t *testing.T, root tree.Node) *sql.Lexeme {
	t.Helper()
	var leaves []*sql.Lexeme
	for node := range tree.Walk(root) {
		if leaf, ok := node.(*sql.Lexeme); ok && leaf.Quoted() {
			leaves = append(leaves, leaf)
		}
	}
	require.Len(t, leaves, 1)
	return leaves[0]
}
