package sql_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/mysql"
	"github.com/xiam/leafkit-parsers/sql/tsql"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

const aliasedProjection = "SELECT 1 AS k"

func requireAliasedProjection(t *testing.T, root tree.Node) {
	t.Helper()
	node, ok := root.Child(0)
	require.True(t, ok)
	selectNode := node.(*sql.Select)
	require.Nil(t, selectNode.From())
	require.Empty(t, selectNode.Field("from"))
	source := root.Info().Span.Source
	require.Equal(t, tree.Span{Source: source, End: len(aliasedProjection)}, selectNode.Info().Span)
	projections := selectNode.Projections()
	require.Len(t, projections, 1)
	projection := projections[0].(*sql.Projection)
	number := projection.One("expression").(*sql.Lexeme)
	alias := projection.One("alias").(*sql.Lexeme)
	require.Equal(t, sql.NumberKind, number.Info().Kind)
	require.Equal(t, sql.NameKind, alias.Info().Kind)
	require.Equal(t, "1", number.Raw())
	require.Equal(t, "k", alias.Raw())
	require.Equal(t, tree.Span{Source: source, Start: 7, End: 8}, number.Range())
	require.Equal(t, tree.Span{Source: source, Start: 12, End: 13}, alias.Range())
}

func TestProjectionOnlySelect(t *testing.T) {
	const mixed = "SELECT 1, 'λ' AS label, q.id"
	const script = aliasedProjection + "; SELECT 1; " + scriptSelect + "; " + mixed
	const mixedTree = `(sql:select (sql:projection (sql:number "1")) (sql:projection (sql:string "λ") (sql:name "label")) (sql:projection (sql:identifier (sql:name "q") (sql:name "id"))))`
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			require.Empty(t, sql.Diagnostics(d.parseBoth(t, "SELECT 1")))
			root := d.parseBoth(t, script)
			require.Empty(t, sql.Diagnostics(root))
			requireScriptKinds(t, root, sql.SelectKind, sql.SelectKind, sql.SelectKind, sql.SelectKind)
			requireAliasedProjection(t, root)
			plain, _ := root.Child(1)
			require.Equal(t, `(sql:select (sql:projection (sql:number "1")))`, sql.Canonical(plain))
			last, _ := root.Child(3)
			require.Nil(t, last.(*sql.Select).From())
			require.Equal(t, mixedTree, sql.Canonical(last))
			require.Len(t, sql.Tables(root), 1)

			printed, err := d.print(root)
			require.NoError(t, err)
			require.Equal(t, script, printed)
			fresh := d.parseBoth(t, printed)
			require.Empty(t, sql.Diagnostics(fresh))
			require.Equal(t, sql.Canonical(root), sql.Canonical(fresh))
			_, err = sql.Print(root)
			require.Error(t, err)
			_, err = tsql.Print(root)
			require.Error(t, err)
		})
	}
	require.NotEmpty(t, sql.Diagnostics(parse(t, aliasedProjection, false)))
	root, err := tsql.Parse(snapshot(aliasedProjection))
	require.NoError(t, err)
	require.NotEmpty(t, sql.Diagnostics(root))
}

func TestProjectionOnlyBoundaries(t *testing.T) {
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			for _, text := range []string{
				"SELECT", "SELECT *", "SELECT 1, *", "SELECT DISTINCT 1",
				"SELECT 1 WHERE id = 2", "SELECT 1 ORDER BY 1", "SELECT 1 LIMIT 1",
			} {
				root := d.parseBoth(t, text)
				require.Len(t, sql.Diagnostics(root), 1, text)
			}
			for _, text := range []string{"SELECT 1 AS", "SELECT 1,"} {
				root := d.parseBoth(t, text)
				require.Len(t, sql.Diagnostics(root), 1)
				require.True(t, sql.Diagnostics(root)[0].Problem().Found.End)
				root = d.parseBoth(t, text+"; "+scriptSelect)
				requireScriptKinds(t, root, errorKind, sql.SelectKind)
				problems := sql.Diagnostics(root)
				require.Len(t, problems, 1)
				require.Equal(t, sql.Symbol(";"), problems[0].Problem().Found.Token.Kind)
				require.Equal(t, len(text), problems[0].Problem().Found.Point.Start)
			}

			const missingTable = "SELECT 1 FROM"
			root := d.parseBoth(t, missingTable+"; "+scriptSelect)
			requireScriptKinds(t, root, errorKind, sql.SelectKind)
			require.Len(t, sql.Diagnostics(root), 1)
			require.Equal(t, len(missingTable), sql.Diagnostics(root)[0].Problem().Found.Point.Start)

			for _, tail := range []string{"", " WHERE id = 2; " + scriptSelect} {
				root := d.parseBoth(t, missingTable+tail)
				first, _ := root.Child(0)
				recovered := first.(*sql.Select)
				problems := sql.Diagnostics(root)
				require.Len(t, problems, 1)
				require.Equal(t, "missing-table", problems[0].Slot())
				require.Same(t, problems[0], recovered.One("from"))
				_, err := d.print(root)
				require.Error(t, err)
				if tail != "" {
					requireScriptKinds(t, root, sql.SelectKind, sql.SelectKind)
					require.IsType(t, &sql.Comparison{}, recovered.One("where"))
				}
			}
		})
	}

	// The fixed MySQL scanner inherits the core line-comment rule.
	root, err := mysql.Parse(snapshot("SELECT 1--1"))
	require.NoError(t, err)
	require.Empty(t, sql.Diagnostics(root))
	printed, err := mysql.Print(root)
	require.NoError(t, err)
	require.Equal(t, "SELECT 1", printed)
}

func TestProjectionOnlyAliasEdit(t *testing.T) {
	const original = aliasedProjection + "; " + scriptSelect
	const aliasAt = len(aliasedProjection) - 1
	for _, d := range projectionOnlyDialects {
		t.Run(d.name, func(t *testing.T) {
			session, err := p.OpenEdit(original, d.edit)
			require.NoError(t, err)
			first := session.Current()
			require.Empty(t, first.Diagnostics())
			requireAliasedProjection(t, first.Root())

			broken, err := session.Apply(p.Edit{Base: first.Revision(), Start: aliasAt, End: aliasAt + 1})
			require.NoError(t, err)
			require.Equal(t, "SELECT 1 AS ; "+scriptSelect, broken.Snapshot().Text())
			requireScriptKinds(t, broken.Root(), errorKind, sql.SelectKind)
			require.Len(t, broken.Diagnostics(), 1)
			require.Equal(t, aliasAt, broken.Diagnostics()[0].Problem.Found.Point.Start)

			repaired, err := session.Apply(p.Edit{Base: broken.Revision(), Start: aliasAt, End: aliasAt, Text: "k"})
			require.NoError(t, err)
			require.Equal(t, original, repaired.Snapshot().Text())
			requireScriptKinds(t, repaired.Root(), sql.SelectKind, sql.SelectKind)
			require.Empty(t, repaired.Diagnostics())
			requireAliasedProjection(t, repaired.Root())
			require.NotEqual(t, first.Snapshot().ID(), repaired.Snapshot().ID())
			requireAliasedProjection(t, first.Root())

			for _, result := range []p.EditResult[tree.Node]{broken, repaired} {
				snap := result.Snapshot()
				last, _ := result.Root().Child(1)
				start := strings.IndexByte(snap.Text(), ';') + 1
				require.Equal(t, tree.Span{Source: snap.ID(), Start: start, End: len(snap.Text())}, last.Info().Span)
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
