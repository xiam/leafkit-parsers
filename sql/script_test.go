package sql_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	scan "github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/mysql"
	"github.com/xiam/leafkit-parsers/sql/postgresql"
	"github.com/xiam/leafkit-parsers/sql/tsql"
	adapter "github.com/xiam/leafkit/adapter/bytescan"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

const (
	scriptSelect = "SELECT foo FROM bar"
	scriptBroken = "SELECTfoo FROM bar"
	script       = scriptSelect + "; " + scriptSelect + "; " + scriptBroken + "; " + scriptSelect
	errorKind    = tree.Kind("leafkit:error")
)

type scriptDialect struct {
	name           string
	engine         func(*sql.Snapshot) (*p.Engine[tree.Node], error)
	scanner        func(*cursor.Reader) *scan.Scanner
	parse          func(*sql.Snapshot) (tree.Node, error)
	print          func(tree.Node) (string, error)
	edit           p.EditBinding[tree.Node]
	quotedOperand  string
	unfinished     string
	unfinishedKind p.TokenKind
}

var projectionOnlyDialects = []scriptDialect{
	{"PostgreSQL", postgresql.Engine, postgresql.Scanner, postgresql.Parse, postgresql.Print,
		postgresql.EditBinding, "$tag$a;λ$tag$", "$tag$a;λ", sql.UnterminatedStringToken},
	{"MySQL", mysql.Engine, mysql.Scanner, mysql.Parse, mysql.Print,
		mysql.EditBinding, "`a;λ`", "`a;λ", sql.UnterminatedNameToken},
}

var scriptDialects = append(projectionOnlyDialects, scriptDialect{
	"SQL Server", tsql.Engine, tsql.Scanner, tsql.Parse, tsql.Print,
	tsql.EditBinding, "[a;λ]", "[a;λ", sql.UnterminatedNameToken,
})

func (d scriptDialect) parseBoth(t *testing.T, text string) tree.Node {
	t.Helper()
	snap := snapshot(text)
	whole, err := d.parse(snap)
	require.NoError(t, err)
	require.Equal(t, tree.Span{Source: snap.ID(), End: len(text)}, whole.Info().Span)
	require.NoError(t, tree.Validate(whole))

	engine, err := d.engine(snap)
	require.NoError(t, err)
	chunked := parseInput(t, engine, func(in *testInput) (p.Source, error) {
		cur := cursor.NewReader(in)
		return adapter.New(in.ID(), d.scanner(cur), cur, p.Request{}, sql.Trivia())
	}, text, true)
	require.Equal(t, sql.Canonical(whole), sql.Canonical(chunked))
	require.Equal(t, regions(t, whole), regions(t, chunked))
	wholeErrors, chunkedErrors := sql.Diagnostics(whole), sql.Diagnostics(chunked)
	require.Len(t, chunkedErrors, len(wholeErrors))
	for i, diagnostic := range wholeErrors {
		require.Equal(t, diagnostic.Slot(), chunkedErrors[i].Slot())
		require.Equal(t, diagnostic.Problem(), chunkedErrors[i].Problem())
	}
	return whole
}

func requireScriptKinds(t *testing.T, root tree.Node, kinds ...tree.Kind) {
	t.Helper()
	require.IsType(t, &sql.File{}, root)
	for i, kind := range kinds {
		child, ok := root.Child(i)
		require.True(t, ok, "child %d", i)
		require.Equal(t, kind, child.Info().Kind, "child %d", i)
	}
	_, ok := root.Child(len(kinds))
	require.False(t, ok, "unexpected child %d", len(kinds))
}

func TestScriptBoundaries(t *testing.T) {
	for _, d := range scriptDialects {
		t.Run(d.name, func(t *testing.T) {
			for _, text := range []string{"", " \t-- ;\n/* ; */", "; ;;;"} {
				root := d.parseBoth(t, text)
				requireScriptKinds(t, root)
				require.Empty(t, sql.Diagnostics(root))
				printed, err := d.print(root)
				require.NoError(t, err)
				require.Empty(t, printed)
			}

			// Separators and trailing trivia are outside the SELECT span.
			const single = "  " + scriptSelect + " ; /* ; */"
			root := d.parseBoth(t, single)
			requireScriptKinds(t, root, sql.SelectKind)
			require.Empty(t, sql.Diagnostics(root))
			child, _ := root.Child(0)
			require.Equal(t, tree.Span{Source: root.Info().Span.Source, End: 2 + len(scriptSelect)}, child.Info().Span)
			printed, err := d.print(root)
			require.NoError(t, err)
			require.Equal(t, scriptSelect, printed)

			text := ";; SELECT " + d.quotedOperand + ", 'x;y', \"a;b\" FROM bar; /* ; */ ; -- ;\n" + scriptSelect + ";;"
			root = d.parseBoth(t, text)
			requireScriptKinds(t, root, sql.SelectKind, sql.SelectKind)
			require.Empty(t, sql.Diagnostics(root))
			printed, err = d.print(root)
			require.NoError(t, err)
			require.True(t, strings.HasSuffix(printed, "; "+scriptSelect), printed)
			reparsed := d.parseBoth(t, printed)
			require.Empty(t, sql.Diagnostics(reparsed))
			require.Equal(t, sql.Canonical(root), sql.Canonical(reparsed))

			text = scriptSelect + " " + scriptSelect + "; " + scriptSelect
			root = d.parseBoth(t, text)
			requireScriptKinds(t, root, sql.SelectKind, errorKind, sql.SelectKind)
			diagnostics := sql.Diagnostics(root)
			require.Len(t, diagnostics, 1)
			require.Equal(t, len(scriptSelect)+1, diagnostics[0].Problem().Found.Point.Start)
			require.Equal(t, sql.Keyword("SELECT"), diagnostics[0].Problem().Found.Token.Kind)
			_, err = d.print(root)
			require.Error(t, err)
		})
	}
}

func TestScriptRecovery(t *testing.T) {
	for _, d := range scriptDialects {
		t.Run(d.name, func(t *testing.T) {
			root := d.parseBoth(t, script)
			requireBrokenScript(t, root)
			_, err := d.print(root)
			require.Error(t, err)

			text := "SELECTfoo " + d.quotedOperand + " ';' \";\" /* ; */ -- ;\n; " + scriptSelect + "; SELECT foo FROM bar WHERE foo ="
			root = d.parseBoth(t, text)
			requireScriptKinds(t, root, errorKind, sql.SelectKind, errorKind)
			diagnostics := sql.Diagnostics(root)
			require.Len(t, diagnostics, 2)
			require.Equal(t, "SELECTfoo", diagnostics[0].Problem().Found.Token.Text)
			require.True(t, diagnostics[1].Problem().Found.End)
			require.Equal(t, len(text), diagnostics[1].Problem().Found.Point.Start)

			const prefix = scriptSelect + "; SELECT foo FROM bar WHERE foo = "
			unfinished := d.unfinished + "; " + scriptSelect
			text = prefix + unfinished
			root = d.parseBoth(t, text)
			requireScriptKinds(t, root, sql.SelectKind, sql.SelectKind)
			diagnostics = sql.Diagnostics(root)
			require.Len(t, diagnostics, 1)
			require.Equal(t, "quoted-operand", diagnostics[0].Slot())
			problem := diagnostics[0].Problem()
			require.Equal(t, d.unfinishedKind, problem.Found.Token.Kind)
			require.Equal(t, unfinished, problem.Found.Token.Text)
			require.Equal(t, tree.Span{Source: root.Info().Span.Source, Start: len(prefix), End: len(text)}, problem.Found.Token.Span)
			_, err = d.print(root)
			require.Error(t, err, "printer accepted a diagnostic inside SELECT")
		})
	}
}

func requireBrokenScript(t *testing.T, root tree.Node) {
	t.Helper()
	requireScriptKinds(t, root, sql.SelectKind, sql.SelectKind, errorKind, sql.SelectKind)
	diagnostics := sql.Diagnostics(root)
	require.Len(t, diagnostics, 1)
	problem := diagnostics[0].Problem()
	require.Equal(t, "SELECTfoo", problem.Found.Token.Text)
	require.Equal(t, 2*(len(scriptSelect)+2), problem.Found.Point.Start)
	require.Equal(t, problem.Found.Point.Start+len(scriptBroken), problem.Span.End)
}

func TestScriptEdit(t *testing.T) {
	const at = 2*(len(scriptSelect)+2) + len("SELECT")
	for _, d := range scriptDialects {
		t.Run(d.name, func(t *testing.T) {
			session, err := p.OpenEdit(script, d.edit)
			require.NoError(t, err)
			first := session.Current()
			requireBrokenScript(t, first.Root())
			retained := sql.Diagnostics(first.Root())[0].Problem().Found.Token.Span

			fixed, err := session.Apply(p.Edit{Base: first.Revision(), Start: at, End: at, Text: " "})
			require.NoError(t, err)
			requireScriptKinds(t, fixed.Root(), sql.SelectKind, sql.SelectKind, sql.SelectKind, sql.SelectKind)
			require.Empty(t, fixed.Diagnostics())
			fixedSource := fixed.Snapshot()
			require.Equal(t, script[:at]+" "+script[at:], fixedSource.Text())
			require.NotEqual(t, first.Snapshot().ID(), fixedSource.ID())
			tables := sql.Tables(fixed.Root())
			require.Len(t, tables, 4)
			for i, table := range tables {
				name := table.Name().Parts()[0]
				end := i*(len(scriptSelect)+2) + len(scriptSelect)
				require.Equal(t, tree.Span{Source: fixedSource.ID(), Start: end - len("bar"), End: end}, name.Range())
			}

			undone, err := session.Apply(p.Edit{Base: fixed.Revision(), Start: at, End: at + 1})
			require.NoError(t, err)
			require.Equal(t, script, undone.Snapshot().Text())
			require.NotEqual(t, first.Snapshot().ID(), undone.Snapshot().ID())
			requireBrokenScript(t, undone.Root())
			for _, revision := range []p.EditResult[tree.Node]{fixed, undone} {
				snap := revision.Snapshot()
				fresh, err := d.parse(sql.NewSnapshot(snap.ID(), snap.Text()))
				require.NoError(t, err)
				require.Equal(t, tree.Span{Source: snap.ID(), End: len(snap.Text())}, revision.Root().Info().Span)
				require.Equal(t, sql.Canonical(fresh), sql.Canonical(revision.Root()))
				require.Equal(t, regions(t, fresh), regions(t, revision.Root()))
				var diagnostics []p.Diagnostic
				for _, leaf := range sql.Diagnostics(fresh) {
					diagnostics = append(diagnostics, p.Diagnostic{Slot: leaf.Slot(), Problem: leaf.Problem()})
				}
				require.Equal(t, diagnostics, revision.Diagnostics())
				_, err = snap.Slice(retained)
				require.Error(t, err)
			}
			raw, err := first.Snapshot().Slice(retained)
			require.NoError(t, err)
			require.Equal(t, "SELECTfoo", raw)
			requireBrokenScript(t, first.Root())
		})
	}
}
