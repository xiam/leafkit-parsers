package main

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

func TestEditAcrossDialects(t *testing.T) {
	const (
		projection = `(sql:projection (sql:identifier (sql:name "id")))`
		table      = `(sql:table (sql:identifier (sql:name "items")))`
		order      = `(sql:order (sql:identifier (sql:name "id")))`
		first      = "(sql:select " + projection + ` (sql:table (sql:identifier (sql:name "categories"))))`
		complete   = "(sql:file " + first + " (sql:select " + projection + " " + table + " " + order + "))"
		partial    = "(sql:file " + first + " (sql:select " + projection + " (leafkit:error) " + order + "))"
	)

	for _, dialect := range dialects {
		t.Run(dialect.name, func(t *testing.T) {
			session, err := parser.OpenEdit(query, dialect.bind)
			require.NoError(t, err)
			first := session.Current()
			require.Empty(t, first.Diagnostics())
			require.Equal(t, complete, sql.Canonical(first.Root()))
			tables := sql.Tables(first.Root())
			require.Len(t, tables, 2)
			parts := tables[1].Name().Parts()
			require.Len(t, parts, 1)
			retained := parts[0].Range()
			require.Equal(t, tree.Span{
				Source: first.Snapshot().ID(),
				Start:  len(selectPrefix),
				End:    len(selectPrefix) + len(tableName),
			}, retained)

			deleted, restored, err := editTable(session)
			require.NoError(t, err)
			require.Equal(t, selectPrefix+selectSuffix, deleted.Snapshot().Text())
			require.Equal(t, partial, sql.Canonical(deleted.Root()))
			diagnostics := deleted.Diagnostics()
			require.Len(t, diagnostics, 1)
			require.Equal(t, "missing-table", diagnostics[0].Slot)
			// Deleting the name leaves a space before the ORDER token.
			const orderStart = len(selectPrefix) + 1
			insertion := tree.Span{Source: deleted.Snapshot().ID(), Start: orderStart, End: orderStart}
			require.Equal(t, insertion, diagnostics[0].Problem.Span)
			require.Equal(t, insertion, diagnostics[0].Problem.Found.Point)
			require.Equal(t, sql.Keyword("ORDER"), diagnostics[0].Problem.Found.Token.Kind)

			require.Equal(t, query, restored.Snapshot().Text())
			require.Equal(t, complete, sql.Canonical(restored.Root()))
			require.Empty(t, restored.Diagnostics())
			printed, err := sql.Print(restored.Root())
			require.NoError(t, err)
			require.Equal(t, query, printed)

			require.Equal(t, query, first.Snapshot().Text())
			raw, err := first.Snapshot().Slice(retained)
			require.NoError(t, err)
			require.Equal(t, tableName, raw)
			_, err = deleted.Snapshot().Slice(retained)
			require.Error(t, err)
			_, err = restored.Snapshot().Slice(retained)
			require.Error(t, err)
		})
	}
}
