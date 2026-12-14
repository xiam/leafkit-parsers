package postgresql_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xiam/leafkit-parsers/sql"
	pg "github.com/xiam/leafkit-parsers/sql/postgresql"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

func TestEditQuoteRepair(t *testing.T) {
	const prefix = "SELECT DISTINCT ON (id) id FROM t WHERE v = "
	const tail = " ORDER BY id LIMIT 2"
	const partial = `(sql:file (sql:select (postgres:distinct-on (sql:identifier (sql:name "id"))) (sql:projection (sql:identifier (sql:name "id"))) (sql:table (sql:identifier (sql:name "t"))) (sql:comparison (sql:identifier (sql:name "v")) (sql:operator "=") (leafkit:error))))`

	for _, tc := range []struct {
		name, body, closer, value, printed string
	}{
		{"tagged", "$tag$λ $TAG$ $ta$\nORDER BY", "$tag$", "λ $TAG$ $ta$\nORDER BY", "'λ $TAG$ $ta$\nORDER BY'"},
		{"apostrophe", "'can''t λ\r\nORDER BY", "'", "can't λ\r\nORDER BY", "'can''t λ\r\nORDER BY'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			open := len(prefix)
			delimiterEnd := open + len(tc.body) + len(tc.closer)
			original := prefix + tc.body + tc.closer + tail
			wantPrinted := prefix + tc.printed + tail
			session, err := p.OpenEdit(original, pg.EditBinding)
			require.NoError(t, err)
			first := session.Current()
			roundtrip(t, first.Root(), wantPrinted)
			leaf := stringOperand(t, first.Root())
			require.Equal(t, tc.value, leaf.Value())
			require.Equal(t, tc.body+tc.closer, leaf.Raw())
			require.Equal(t, tree.Span{Source: first.Snapshot().ID(), Start: open, End: delimiterEnd}, leaf.Range())

			// Leave a partial closing tag, or remove the closing apostrophe.
			cut := delimiterEnd - 1
			broken := original[:cut] + tail
			deleted, err := session.Apply(p.Edit{Base: first.Revision(), Start: cut, End: delimiterEnd})
			require.NoError(t, err)
			require.Equal(t, broken, deleted.Snapshot().Text())
			require.Len(t, deleted.Diagnostics(), 1)
			require.Equal(t, deleted.Snapshot().ID(), deleted.Root().Info().Span.Source)

			for _, root := range []tree.Node{deleted.Root(), parse(t, broken, false), parse(t, broken, true)} {
				require.NoError(t, tree.Validate(root))
				require.Equal(t, partial, sql.Canonical(root))
				diagnostics := sql.Diagnostics(root)
				require.Len(t, diagnostics, 1)
				require.Equal(t, "quoted-operand", diagnostics[0].Slot())
				problem := diagnostics[0].Problem()
				id := root.Info().Span.Source
				require.Equal(t, tree.Span{Source: id, Start: open, End: open}, problem.Found.Point)
				require.Equal(t, tree.Span{Source: id, Start: open, End: len(broken)}, problem.Found.Token.Span)
				require.Equal(t, tree.Span{Source: id, Start: open - 1, End: len(broken)}, problem.Span)
				require.Equal(t, sql.UnterminatedStringToken, problem.Found.Token.Kind)
				require.Equal(t, broken[open:], problem.Found.Token.Text)
				require.Equal(t, []p.Token{problem.Found.Token}, problem.Skipped)
				_, err := pg.Print(root)
				require.Error(t, err)
			}
			fresh, err := pg.Parse(sql.NewSnapshot(deleted.Snapshot().ID(), broken))
			require.NoError(t, err)
			freshDiagnostics := sql.Diagnostics(fresh)
			require.Len(t, freshDiagnostics, 1)
			wantDiagnostic := freshDiagnostics[0]
			require.Equal(t, p.Diagnostic{Slot: wantDiagnostic.Slot(), Problem: wantDiagnostic.Problem()}, deleted.Diagnostics()[0])

			restored, err := session.Apply(p.Edit{Base: deleted.Revision(), Start: cut, End: cut, Text: original[cut:delimiterEnd]})
			require.NoError(t, err)
			require.Equal(t, original, restored.Snapshot().Text())
			require.NotEqual(t, first.Snapshot().ID(), restored.Snapshot().ID())
			require.Empty(t, restored.Diagnostics())
			require.NoError(t, tree.Validate(restored.Root()))
			require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(restored.Root()))
			require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(parse(t, original, true)))
			roundtrip(t, restored.Root(), wantPrinted)
			repaired := stringOperand(t, restored.Root())
			require.Equal(t, tc.value, repaired.Value())
			require.Equal(t, tree.Span{Source: restored.Snapshot().ID(), Start: open, End: delimiterEnd}, repaired.Range())

			raw, err := first.Snapshot().Slice(leaf.Range())
			require.NoError(t, err)
			require.Equal(t, tc.body+tc.closer, raw)
			_, err = restored.Snapshot().Slice(leaf.Range())
			require.Error(t, err)
		})
	}
}

func TestEditLimitOffsetRepair(t *testing.T) {
	const original = "SELECT id FROM t LIMIT 10 OFFSET 5; SELECT id FROM sentinel"
	editor, err := p.OpenEdit(original, pg.EditBinding)
	require.NoError(t, err)
	first := editor.Current()
	require.Empty(t, first.Diagnostics())
	digit := strings.Index(original, "5;")
	deleted, err := editor.Apply(p.Edit{Base: first.Revision(), Start: digit, End: digit + 1})
	require.NoError(t, err)
	require.NotEmpty(t, deleted.Diagnostics())
	assertEditMatchesParse(t, deleted)
	require.Contains(t, tableNames(deleted.Root()), "sentinel")
	restored, err := editor.Apply(p.Edit{Base: deleted.Revision(), Start: digit, End: digit, Text: "5"})
	require.NoError(t, err)
	require.Equal(t, original, restored.Snapshot().Text())
	require.Empty(t, restored.Diagnostics())
	assertEditMatchesParse(t, restored)
	require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(restored.Root()))
}

func TestEditStandaloneOffsetRepair(t *testing.T) {
	const original = "SELECT id FROM t OFFSET 5 ROWS; SELECT id FROM sentinel"
	editor, err := p.OpenEdit(original, pg.EditBinding)
	require.NoError(t, err)
	first := editor.Current()
	require.Empty(t, first.Diagnostics())
	digit := strings.Index(original, "5 ROWS")
	deleted, err := editor.Apply(p.Edit{Base: first.Revision(), Start: digit, End: digit + 1})
	require.NoError(t, err)
	require.NotEmpty(t, deleted.Diagnostics())
	assertEditMatchesParse(t, deleted)
	require.Contains(t, tableNames(deleted.Root()), "sentinel")
	restored, err := editor.Apply(p.Edit{Base: deleted.Revision(), Start: digit, End: digit, Text: "5"})
	require.NoError(t, err)
	require.Equal(t, original, restored.Snapshot().Text())
	require.Empty(t, restored.Diagnostics())
	assertEditMatchesParse(t, restored)
	require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(restored.Root()))
}

func TestEditFetchRepair(t *testing.T) {
	const original = "SELECT id FROM t FETCH NEXT 10 ROWS ONLY; SELECT id FROM sentinel"
	editor, err := p.OpenEdit(original, pg.EditBinding)
	require.NoError(t, err)
	first := editor.Current()
	require.Empty(t, first.Diagnostics())
	digit := strings.Index(original, "10")
	deleted, err := editor.Apply(p.Edit{Base: first.Revision(), Start: digit, End: digit + 2})
	require.NoError(t, err)
	require.NotEmpty(t, deleted.Diagnostics())
	assertEditMatchesParse(t, deleted)
	require.Contains(t, tableNames(deleted.Root()), "sentinel")
	restored, err := editor.Apply(p.Edit{Base: deleted.Revision(), Start: digit, End: digit, Text: "10"})
	require.NoError(t, err)
	require.Equal(t, original, restored.Snapshot().Text())
	require.Empty(t, restored.Diagnostics())
	assertEditMatchesParse(t, restored)
	require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(restored.Root()))
}

func TestEditBetweenRepair(t *testing.T) {
	const original = "SELECT id FROM users WHERE score NOT BETWEEN 1 AND 10; SELECT id FROM sentinel"
	for _, tc := range []struct {
		name, missing string
	}{
		{"operator", "BETWEEN"},
		{"separator", "AND"},
		{"lower", "1"},
		{"upper", "10"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			editor, err := p.OpenEdit(original, pg.EditBinding)
			require.NoError(t, err)
			first := editor.Current()
			require.Empty(t, first.Diagnostics())
			start := strings.Index(original, tc.missing)
			if tc.name == "upper" {
				start = strings.Index(original, "10;")
			}
			end := start + len(tc.missing)
			deleted, err := editor.Apply(p.Edit{Base: first.Revision(), Start: start, End: end})
			require.NoError(t, err)
			require.NotEmpty(t, deleted.Diagnostics())
			assertEditMatchesParse(t, deleted)
			require.Contains(t, tableNames(deleted.Root()), "sentinel")
			restored, err := editor.Apply(p.Edit{Base: deleted.Revision(), Start: start, End: start, Text: tc.missing})
			require.NoError(t, err)
			require.Empty(t, restored.Diagnostics())
			assertEditMatchesParse(t, restored)
			require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(restored.Root()))

			selectNode, ok := restored.Root().Child(0)
			require.True(t, ok)
			between := selectNode.(*sql.Select).One("where").(*pg.Between)
			require.Equal(t, "NOT", between.Not().Value())
			require.Equal(t, "BETWEEN", between.Operator().Value())
			require.Equal(t, "AND", between.Separator().Value())
			require.Equal(t, strings.Index(original, "BETWEEN"), between.Operator().Range().Start)
			require.Equal(t, strings.Index(original, "AND"), between.Separator().Range().Start)
			upperLexeme, ok := between.Upper().(*sql.Lexeme)
			require.True(t, ok)
			require.Equal(t, strings.Index(original, "10"), upperLexeme.Range().Start)
		})
	}
}

func TestEditFetchCommentRanges(t *testing.T) {
	for _, original := range []string{
		"SELECT id FROM t /* fetch */ FETCH FIRST 10 ROW ONLY; SELECT id FROM sentinel",
		"SELECT id FROM t /* ɱɱɱ */ FETCH FIRST 10 ROW ONLY; SELECT id FROM sentinel",
	} {
		editor, err := p.OpenEdit(original, pg.EditBinding)
		require.NoError(t, err)
		first := editor.Current()
		require.Empty(t, first.Diagnostics())
		selectNode, ok := first.Root().Child(0)
		require.True(t, ok)
		fetch := selectNode.(*sql.Select).One("suffix").(*pg.Fetch)
		require.Equal(t, strings.LastIndex(original, "FETCH"), fetch.Info().Span.Start)
		require.Equal(t, len(original[:strings.Index(original, ";")]), fetch.Info().Span.End)
		require.Equal(t, strings.Index(original, "FIRST"), fetch.Option().Range().Start)
		require.Equal(t, strings.Index(original, "10"), fetch.Count().Range().Start)

		count := strings.Index(original, "10")
		deleted, err := editor.Apply(p.Edit{Base: first.Revision(), Start: count, End: count + 2})
		require.NoError(t, err)
		require.NotEmpty(t, deleted.Diagnostics())
		assertEditMatchesParse(t, deleted)
		require.Contains(t, tableNames(deleted.Root()), "sentinel")
		restored, err := editor.Apply(p.Edit{Base: deleted.Revision(), Start: count, End: count, Text: "10"})
		require.NoError(t, err)
		require.Empty(t, restored.Diagnostics())
		assertEditMatchesParse(t, restored)
		selectNode, ok = restored.Root().Child(0)
		require.True(t, ok)
		fetch = selectNode.(*sql.Select).One("suffix").(*pg.Fetch)
		require.Equal(t, strings.LastIndex(original, "FETCH"), fetch.Info().Span.Start)
		require.Equal(t, len(original[:strings.Index(original, ";")]), fetch.Info().Span.End)
		require.Equal(t, strings.Index(original, "10"), fetch.Count().Range().Start)
	}
}

func assertEditMatchesParse(t *testing.T, result p.EditResult[tree.Node]) {
	t.Helper()
	fresh, err := pg.Parse(sql.NewSnapshot(result.Snapshot().ID(), result.Snapshot().Text()))
	require.NoError(t, err)
	require.Equal(t, fresh.Info().Span, result.Root().Info().Span)
	require.Equal(t, sql.Canonical(fresh), sql.Canonical(result.Root()))
	compareNodeSpans(t, fresh, result.Root())
	require.Len(t, sql.Diagnostics(result.Root()), len(sql.Diagnostics(fresh)))
	for i, want := range sql.Diagnostics(fresh) {
		got := sql.Diagnostics(result.Root())[i]
		require.Equal(t, want.Slot(), got.Slot())
		require.Equal(t, want.Problem(), got.Problem())
	}
}

func compareNodeSpans(t *testing.T, want, got tree.Node) {
	t.Helper()
	var expected, actual []tree.Node
	for n := range tree.Walk(want) {
		expected = append(expected, n)
	}
	for n := range tree.Walk(got) {
		actual = append(actual, n)
	}
	require.Len(t, actual, len(expected))
	for i := range expected {
		require.Equal(t, expected[i].Info().Kind, actual[i].Info().Kind)
		require.Equal(t, expected[i].Info().Span, actual[i].Info().Span)
	}
}

func tableNames(root tree.Node) []string {
	var names []string
	for _, table := range sql.Tables(root) {
		names = append(names, table.Name().Parts()[0].Value())
	}
	return names
}

func stringOperand(t *testing.T, root tree.Node) *sql.Lexeme {
	t.Helper()
	statement, ok := root.Child(0)
	require.True(t, ok)
	selectNode, ok := statement.(*sql.Select)
	require.True(t, ok)
	comparison, ok := selectNode.One("where").(*sql.Comparison)
	require.True(t, ok)
	operand, ok := comparison.One("right").(*sql.Lexeme)
	require.True(t, ok)
	require.Equal(t, sql.StringKind, operand.Info().Kind)
	return operand
}
