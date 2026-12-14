package mysql_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/mysql"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

const (
	projectionID = `(sql:projection (sql:identifier (sql:name "id")))`
	orderID      = `(sql:order (sql:identifier (sql:name "id")))`
)

func TestEditBacktick(t *testing.T) {
	const (
		prefix     = "SELECT id FROM "
		quoted     = "`a``b λ ORDER BY"
		tail       = " ORDER BY id"
		valid      = prefix + quoted + "`" + tail
		unfinished = prefix + quoted + tail
		open       = len(prefix)
		close      = open + len(quoted)
		complete   = `(sql:file (sql:select ` + projectionID + " (sql:table (sql:identifier (sql:name \"a`b λ ORDER BY\"))) " + orderID + "))"
		partial    = `(sql:file (sql:select ` + projectionID + ` (leafkit:error)))`
	)

	editor, err := p.OpenEdit(valid, mysql.EditBinding)
	require.NoError(t, err)
	first := editor.Current()
	oldName := sql.Tables(first.Root())[0].Name().Parts()[0]

	broken, err := editor.Apply(p.Edit{Base: first.Revision(), Start: close, End: close + 1})
	require.NoError(t, err)
	require.Equal(t, unfinished, broken.Snapshot().Text())
	assertEditMatchesParse(t, broken)
	for _, root := range []tree.Node{broken.Root(), parse(t, unfinished, true)} {
		require.Equal(t, partial, sql.Canonical(root))
		checkUnfinishedName(t, root, open, len(unfinished), unfinished[open:])
	}

	repaired, err := editor.Apply(p.Edit{Base: broken.Revision(), Start: close, End: close, Text: "`"})
	require.NoError(t, err)
	require.Equal(t, valid, repaired.Snapshot().Text())
	assertEditMatchesParse(t, repaired)
	for _, root := range []tree.Node{first.Root(), repaired.Root(), parse(t, valid, true)} {
		require.Empty(t, sql.Diagnostics(root))
		require.Equal(t, complete, sql.Canonical(root))
		name := sql.Tables(root)[0].Name().Parts()[0]
		require.Equal(t, "a`b λ ORDER BY", name.Value())
		require.Equal(t, quoted+"`", name.Raw())
		require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: open, End: close + 1}, name.Range())
	}
	require.NotEqual(t, first.Snapshot().ID(), repaired.Snapshot().ID())
	oldRaw, err := first.Snapshot().Slice(oldName.Range())
	require.NoError(t, err)
	require.Equal(t, quoted+"`", oldRaw)
	_, err = repaired.Snapshot().Slice(oldName.Range())
	require.Error(t, err)
}

func TestEditLimitOffsetRepair(t *testing.T) {
	const original = "SELECT id FROM t LIMIT 10 OFFSET 5; SELECT id FROM sentinel"
	editor, err := p.OpenEdit(original, mysql.EditBinding)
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

func TestEditCommaLimitOffsetRepair(t *testing.T) {
	const original = "SELECT id FROM t LIMIT 5, 10; SELECT id FROM sentinel"
	editor, err := p.OpenEdit(original, mysql.EditBinding)
	require.NoError(t, err)
	first := editor.Current()
	require.Empty(t, first.Diagnostics())
	digit := strings.Index(original, "5,")
	deleted, err := editor.Apply(p.Edit{Base: first.Revision(), Start: digit, End: digit + 1})
	require.NoError(t, err)
	require.NotEmpty(t, deleted.Diagnostics())
	assertEditMatchesParse(t, deleted)
	require.Contains(t, tableNames(deleted.Root()), "sentinel")
	restored, err := editor.Apply(p.Edit{Base: deleted.Revision(), Start: digit, End: digit, Text: "5"})
	require.NoError(t, err)
	require.Empty(t, restored.Diagnostics())
	assertEditMatchesParse(t, restored)
	require.Equal(t, sql.Canonical(first.Root()), sql.Canonical(restored.Root()))
}

func TestBacktickBoundaries(t *testing.T) {
	const prefix = "SELECT id FROM "
	// The final pair escapes a backtick. The next clause can begin only
	// after a line break because the ORDER in the token belongs to the name.
	const name = "`a ORDER BY ``"
	for _, tc := range []struct {
		name, tail, order string
	}{
		{name: "EOF"},
		{name: "CR", tail: "\rORDER BY id", order: " " + orderID},
		{name: "LF", tail: "\nORDER BY id", order: " " + orderID},
		{name: "CRLF", tail: "\r\nORDER BY id", order: " " + orderID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, streamed := range []bool{false, true} {
				root := parse(t, prefix+name+tc.tail, streamed)
				require.Equal(t, `(sql:file (sql:select `+projectionID+` (leafkit:error)`+tc.order+`))`, sql.Canonical(root))
				checkUnfinishedName(t, root, len(prefix), len(prefix)+len(name), name)
			}
		})
	}
}

func checkUnfinishedName(t *testing.T, root tree.Node, start, end int, raw string) {
	t.Helper()
	diagnostics := sql.Diagnostics(root)
	require.Len(t, diagnostics, 1)
	require.Equal(t, "quoted-table", diagnostics[0].Slot())
	problem := diagnostics[0].Problem()
	id := root.Info().Span.Source
	require.Equal(t, tree.Span{Source: id, Start: start - 1, End: end}, problem.Span)
	require.Equal(t, tree.Span{Source: id, Start: start, End: start}, problem.Found.Point)
	token := problem.Found.Token
	require.Equal(t, tree.Span{Source: id, Start: start, End: end}, token.Span)
	require.Equal(t, sql.UnterminatedNameToken, token.Kind)
	require.Equal(t, raw, token.Text)
	require.Equal(t, []p.Pattern{p.Kind(sql.NameToken), p.Kind(sql.QuotedNameToken), p.Kind(mysql.BacktickNameToken)}, problem.Expected)
	require.Equal(t, []p.Token{token}, problem.Skipped)
}

func assertEditMatchesParse(t *testing.T, result p.EditResult[tree.Node]) {
	t.Helper()
	snapshot := result.Snapshot()
	fresh, err := mysql.Parse(sql.NewSnapshot(snapshot.ID(), snapshot.Text()))
	require.NoError(t, err)
	require.NoError(t, tree.Validate(result.Root()))
	require.Equal(t, fresh.Info().Span, result.Root().Info().Span)
	require.Equal(t, sql.Canonical(fresh), sql.Canonical(result.Root()))
	compareNodeSpans(t, fresh, result.Root())
	var diagnostics []p.Diagnostic
	for _, leaf := range sql.Diagnostics(fresh) {
		diagnostics = append(diagnostics, p.Diagnostic{Slot: leaf.Slot(), Problem: leaf.Problem()})
	}
	require.Equal(t, diagnostics, result.Diagnostics())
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
