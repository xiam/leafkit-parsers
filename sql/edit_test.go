package sql_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xiam/leafkit-parsers/sql"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

const (
	projectionID = `(sql:projection (sql:identifier (sql:name "id")))`
	tableT       = `(sql:table (sql:identifier (sql:name "t")))`
	orderID      = `(sql:order (sql:identifier (sql:name "id")))`
)

func TestEditMissingTable(t *testing.T) {
	const before = "SELECT id FROM "
	const tail = " ORDER BY id"
	const original = before + "t" + tail
	const valid = "(sql:file (sql:select " + projectionID + " " + tableT + " " + orderID + "))"
	const partial = "(sql:file (sql:select " + projectionID + " (leafkit:error) " + orderID + "))"

	session, err := p.OpenEdit(original, sql.EditBinding)
	require.NoError(t, err)
	first := session.Current()
	require.Equal(t, valid, sql.Canonical(first.Root()))
	oldTable := sql.Tables(first.Root())[0].Name().Parts()[0]

	deleted, err := session.Apply(p.Edit{Base: first.Revision(), Start: len(before), End: len(before) + 1})
	require.NoError(t, err)
	require.Equal(t, before+tail, deleted.Snapshot().Text())
	checkEditParse(t, deleted)
	for _, root := range []tree.Node{deleted.Root(), parse(t, before+tail, true)} {
		require.Equal(t, partial, sql.Canonical(root))
		problems := sql.Diagnostics(root)
		require.Len(t, problems, 1)
		require.Equal(t, "missing-table", problems[0].Slot())
		problem := problems[0].Problem()
		const at = len(before) + 1
		point := tree.Span{Source: root.Info().Span.Source, Start: at, End: at}
		require.Equal(t, point, problem.Span)
		require.Equal(t, point, problem.Found.Point)
		require.Equal(t, sql.Keyword("ORDER"), problem.Found.Token.Kind)
		require.Equal(t, []p.Pattern{p.Kind(sql.NameToken), p.Kind(sql.QuotedNameToken)}, problem.Expected)
		require.Empty(t, problem.Skipped)
	}

	restored, err := session.Apply(p.Edit{Base: deleted.Revision(), Start: len(before), End: len(before), Text: "t"})
	require.NoError(t, err)
	require.Equal(t, original, restored.Snapshot().Text())
	require.Equal(t, valid, sql.Canonical(restored.Root()))
	checkEditParse(t, restored)
	require.Empty(t, restored.Diagnostics())

	require.NotEqual(t, first.Snapshot().ID(), restored.Snapshot().ID())
	raw, err := first.Snapshot().Slice(oldTable.Range())
	require.NoError(t, err)
	require.Equal(t, "t", raw)
	require.Equal(t, raw, oldTable.Raw())
	_, err = restored.Snapshot().Slice(oldTable.Range())
	require.Error(t, err)
}

func TestEditQuoteContext(t *testing.T) {
	const tail = " ORDER BY id"
	const comparison = `(sql:comparison (sql:identifier (sql:name "v")) (sql:operator "=") (leafkit:error))`
	for _, tc := range []struct {
		name, prefix, body, closer, value, partial, slot string
		kind                                             p.TokenKind
	}{
		{
			name: "string operand", prefix: "SELECT id FROM t WHERE v = ",
			body: "'can''t λ ORDER BY", closer: "'", value: "can't λ ORDER BY",
			partial: "(sql:file (sql:select " + projectionID + " " + tableT + " " + comparison + "))",
			slot:    "quoted-operand", kind: sql.UnterminatedStringToken,
		},
		{
			name: "quoted table", prefix: "SELECT id FROM ",
			body: `"a""b λ ORDER BY`, closer: `"`, value: `a"b λ ORDER BY`,
			partial: "(sql:file (sql:select " + projectionID + " (leafkit:error)))",
			slot:    "quoted-table", kind: sql.UnterminatedNameToken,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			open := len(tc.prefix)
			close := open + len(tc.body)
			original := tc.prefix + tc.body + tc.closer + tail
			session, err := p.OpenEdit(original, sql.EditBinding)
			require.NoError(t, err)
			first := session.Current()

			deleted, err := session.Apply(p.Edit{Base: first.Revision(), Start: close, End: close + len(tc.closer)})
			require.NoError(t, err)
			unfinished := tc.prefix + tc.body + tail
			require.Equal(t, unfinished, deleted.Snapshot().Text())
			checkEditParse(t, deleted)
			for _, root := range []tree.Node{deleted.Root(), parse(t, unfinished, true)} {
				require.Equal(t, tc.partial, sql.Canonical(root))
				leaf := sql.Diagnostics(root)
				require.Len(t, leaf, 1)
				require.Equal(t, tc.slot, leaf[0].Slot())
				problem := leaf[0].Problem()
				id := root.Info().Span.Source
				require.Equal(t, tree.Span{Source: id, Start: open, End: open}, problem.Found.Point)
				require.Equal(t, tree.Span{Source: id, Start: open, End: len(unfinished)}, problem.Found.Token.Span)
				require.Equal(t, tree.Span{Source: id, Start: open - 1, End: len(unfinished)}, problem.Span)
				require.Equal(t, tc.kind, problem.Found.Token.Kind)
				require.Equal(t, unfinished[open:], problem.Found.Token.Text)
				require.Equal(t, []p.Token{problem.Found.Token}, problem.Skipped)
			}

			restored, err := session.Apply(p.Edit{Base: deleted.Revision(), Start: close, End: close, Text: tc.closer})
			require.NoError(t, err)
			require.Equal(t, original, restored.Snapshot().Text())
			checkEditParse(t, first)
			checkEditParse(t, restored)
			for _, root := range []tree.Node{first.Root(), restored.Root(), parse(t, original, true)} {
				require.Empty(t, sql.Diagnostics(root))
				require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(root))
				require.Equal(t, regions(t, first.Root()), regions(t, root))
				file := root.(*sql.File)
				sel, _ := file.Child(0)
				require.Len(t, sel.(*sql.Select).Field("order"), 1)
				for node := range tree.Walk(root) {
					if leaf, ok := node.(*sql.Lexeme); ok && leaf.Quoted() {
						require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: open, End: close + len(tc.closer)}, leaf.Range())
						require.Equal(t, tc.value, leaf.Value())
						require.Equal(t, tc.body+tc.closer, leaf.Raw())
					}
				}
			}
		})
	}
}

func TestQuoteLineBoundary(t *testing.T) {
	const prefix = "SELECT id FROM "
	for _, boundary := range []string{"\r", "\n", "\r\n"} {
		// The final pair escapes a quote. Only the ORDER after the line
		// break is available to the grammar as a clause.
		const name = `"a ORDER BY ""`
		text := prefix + name + boundary + "ORDER BY id"
		for _, chunked := range []bool{false, true} {
			root := parse(t, text, chunked)
			require.Equal(t, "(sql:file (sql:select "+projectionID+" (leafkit:error) "+orderID+"))", sql.Canonical(root))
			problems := sql.Diagnostics(root)
			require.Len(t, problems, 1)
			token := problems[0].Problem().Found.Token
			require.Equal(t, sql.UnterminatedNameToken, token.Kind)
			require.Equal(t, name, token.Text)
			require.Equal(t, len(prefix)+len(name), token.Span.End)
		}
	}
}

type region struct {
	kind       tree.Kind
	start, end int
}

func regions(t *testing.T, root tree.Node) []region {
	t.Helper()
	var result []region
	for node := range tree.Walk(root) {
		info := node.Info()
		require.Equal(t, root.Info().Span.Source, info.Span.Source)
		result = append(result, region{info.Kind, info.Span.Start, info.Span.End})
	}
	return result
}

func checkEditParse(t *testing.T, result p.EditResult[tree.Node]) {
	t.Helper()
	revision := result.Snapshot()
	fresh, err := sql.Parse(sql.NewSnapshot(revision.ID(), revision.Text()))
	require.NoError(t, err)
	require.Equal(t, revision.ID(), result.Root().Info().Span.Source)
	require.Equal(t, sql.Canonical(fresh), sql.Canonical(result.Root()))
	require.Equal(t, regions(t, fresh), regions(t, result.Root()))
	var diagnostics []p.Diagnostic
	for _, leaf := range sql.Diagnostics(fresh) {
		diagnostics = append(diagnostics, p.Diagnostic{Slot: leaf.Slot(), Problem: leaf.Problem()})
	}
	require.Equal(t, diagnostics, result.Diagnostics())
}
