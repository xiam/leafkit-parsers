package postgresql_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/leafkit-parsers/sql"
	pg "github.com/xiam/leafkit-parsers/sql/postgresql"
	adapter "github.com/xiam/leafkit/adapter/bytescan"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

func roundtrip(t testing.TB, root tree.Node, want string) {
	t.Helper()
	require.Len(t, sql.Diagnostics(root), 0, "unexpected diagnostics: %+v", sql.Diagnostics(root))
	printed, err := pg.Print(root)
	require.NoError(t, err, "Print=%q,%v want %q", printed, err, want)
	require.Equal(t, want, printed, "Print=%q,%v want %q", printed, err, want)
	again, err := pg.Parse(sql.NewSnapshot("roundtrip", printed))
	require.NoError(t, err, "roundtrip changed tree: %s -> %v (%v)", sql.Canonical(root), again, err)
	require.Len(t, sql.Diagnostics(again), 0, "roundtrip changed tree: %s -> %v (%v)", sql.Canonical(root), again, err)
	require.Equal(t, sql.Canonical(again), sql.Canonical(root), "roundtrip changed tree: %s -> %v (%v)", sql.Canonical(root), again, err)
}

type fixture struct {
	Name, SQL, Tree, Printed string
	Diagnostic               *struct {
		Start, End, At int
		Found          string
	}
}

func fixtures(t testing.TB, path string) []fixture {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var cases []fixture
	require.NoError(t, json.Unmarshal(data, &cases))
	return cases
}

func TestPortableFixtures(t *testing.T) {
	for _, tc := range fixtures(t, "../testdata/common.json") {
		// LIMIT is the one core-negative fixture accepted by this extension.
		// TestLimit pins its target tree, rendering and whole/chunk behavior.
		if tc.Name == "unsupported tail" {
			continue
		}
		t.Run(tc.Name, func(t *testing.T) {
			for _, chunked := range []bool{false, true} {
				root := parse(t, tc.SQL, chunked)
				require.Equal(t, tc.Tree, sql.Canonical(root), "changed portable tree: %s", sql.Canonical(root))
				if tc.Diagnostic == nil {
					roundtrip(t, root, tc.Printed)
				} else {
					checkDiagnostic(t, root, tc)
				}
			}
		})
	}
}
func checkDiagnostic(t testing.TB, root tree.Node, tc fixture) {
	t.Helper()
	ds := sql.Diagnostics(root)
	require.Len(t, ds, 1, "diagnostics=%v", ds)
	d := ds[0].Problem()
	found := d.Found.Token.Text
	if d.Found.End {
		found = "<eof>"
	}
	require.Equal(t, tc.Diagnostic.Start, d.Span.Start, "diagnostic=%+v want %+v", d, tc.Diagnostic)
	require.Equal(t, tc.Diagnostic.End, d.Span.End, "diagnostic=%+v want %+v", d, tc.Diagnostic)
	require.Equal(t, tc.Diagnostic.At, d.Found.Point.Start, "diagnostic=%+v want %+v", d, tc.Diagnostic)
	require.Equal(t, tc.Diagnostic.Found, found, "diagnostic=%+v want %+v", d, tc.Diagnostic)
	_, err := pg.Print(root)
	require.Error(t, err, "printer accepted diagnostic")
}
func TestDialectFixtures(t *testing.T) {
	for _, tc := range fixtures(t, "testdata/postgres.json") {
		t.Run(tc.Name, func(t *testing.T) {
			whole, chunked := parse(t, tc.SQL, false), parse(t, tc.SQL, true)
			require.Equal(t, tc.Tree, sql.Canonical(whole), "tree=%s streamed=%s want %s", sql.Canonical(whole), sql.Canonical(chunked), tc.Tree)
			require.Equal(t, tc.Tree, sql.Canonical(chunked), "tree=%s streamed=%s want %s", sql.Canonical(whole), sql.Canonical(chunked), tc.Tree)
			for _, root := range []tree.Node{whole, chunked} {
				if tc.Diagnostic == nil {
					roundtrip(t, root, tc.Printed)
				} else {
					checkDiagnostic(t, root, tc)
				}
			}
			if tc.Diagnostic != nil {
				require.Equal(t, sql.Diagnostics(whole)[0].Problem(), sql.Diagnostics(chunked)[0].Problem(), "streamed diagnostic differs")
			}
		})
	}
}

func TestTypedModifierAndSharedVisitor(t *testing.T) {
	text := "SELECT DISTINCT ON (u.id, t.name) u.id FROM app.users AS u INNER JOIN teams AS t ON u.team_id = t.id ORDER BY u.id, t.name, t.id DESC"
	for _, chunked := range []bool{false, true} {
		root := parse(t, text, chunked)
		roundtrip(t, root, text)
		selNode, exists := root.Child(0)
		require.True(t, exists, "missing select")
		sel, ok := selNode.(*sql.Select)
		require.True(t, ok, "select type=%T", selNode)
		require.NotNil(t, sel)
		modifier, ok := sel.One("modifiers").(*pg.DistinctOn)
		require.True(t, ok, "modifier=%v", modifier)
		require.NotNil(t, modifier)
		require.Len(t, modifier.Expressions(), 2, "modifier=%v", modifier)
		require.Equal(t, pg.DistinctOnKind, modifier.Info().Kind, "modifier=%v", modifier)
		parts := modifier.Expressions()
		_, ok = parts[0].(*sql.Identifier)
		require.True(t, ok, "expression type=%T", parts[0])
		parts[0] = nil
		require.False(t, modifier.Expressions()[0] == nil, "mutable children")
		for _, i := range []int{-1, 2} {
			n, ok := modifier.Child(i)
			require.False(t, ok, "out of bounds child")
			require.True(t, n == nil, "out of bounds child")
		}
		raw, err := snapshot(text).Raw(modifier.Info().Span)
		require.NoError(t, err, "modifier span=%q,%v", raw, err)
		require.Equal(t, "DISTINCT ON (u.id, t.name)", strings.TrimSpace(raw), "modifier span=%q,%v", raw, err)
		var tables []string
		for _, table := range sql.Tables(root) {
			var names []string
			for _, part := range table.Name().Parts() {
				names = append(names, part.Value())
			}
			tables = append(tables, strings.Join(names, "."))
		}
		require.Equal(t, []string{"app.users", "teams"}, tables, "tables=%v", tables)
		_, err = sql.Print(root)
		require.Error(t, err, "core printer dropped dialect modifier")
	}
	coreRoot, err := sql.Parse(snapshot(text))
	require.NoError(t, err, "core acquired dialect grammar")
	require.NotEmpty(t, sql.Diagnostics(coreRoot), "core acquired dialect grammar")
}

func TestDollarSpellingValueAndReuse(t *testing.T) {
	for _, raw := range []string{"$$$$", "$tag$it'$other$\\λ\n$tag$", "$Tag_2$a$tag_2$b$Tag_2$", "$a$a$ax$aa$a$"} {
		text := "SELECT " + raw + " FROM users"
		for _, chunked := range []bool{false, true} {
			root := parse(t, text, chunked)
			require.Len(t, sql.Diagnostics(root), 0, "dollar literal rejected: %q", raw)
			var literal *sql.Lexeme
			for n := range tree.Walk(root) {
				if leaf, ok := n.(*sql.Lexeme); ok && leaf.Info().Kind == sql.StringKind {
					literal = leaf
				}
			}
			width := strings.IndexByte(raw[1:], '$') + 2
			value := raw[width : len(raw)-width]
			require.NotNil(t, literal, "literal=%+v", literal)
			require.Equal(t, raw, literal.Raw(), "literal=%+v", literal)
			require.Equal(t, value, literal.Value(), "literal=%+v", literal)
			require.True(t, literal.Quoted(), "literal=%+v", literal)
			require.Equal(t, (tree.Span{Source: snapshot(text).ID(), Start: 7, End: 7 + len(raw)}), literal.Range(), "literal=%+v", literal)
			require.Equal(t, text, literal.Snapshot().Text(), "snapshot reference lost")
			roundtrip(t, root, "SELECT '"+strings.ReplaceAll(value, "'", "''")+"' FROM users")
		}
	}
	text := "SELECT $a$first$a$, $$second$$, $b$third$b$ FROM users"
	roundtrip(t, parse(t, text, true), "SELECT 'first', 'second', 'third' FROM users")
	large := strings.Repeat("λ '$x$ ", 4096)
	snap := sql.NewSnapshot("large", "SELECT $payload$"+large+"$payload$ FROM users")
	root, err := pg.Parse(snap)
	require.NoError(t, err, "large literal parse=%v", err)
	require.Len(t, sql.Diagnostics(root), 0, "large literal parse=%v", err)
	for n := range tree.Walk(root) {
		if leaf, ok := n.(*sql.Lexeme); ok && leaf.Info().Kind == sql.StringKind {
			require.Same(t, snap, leaf.Snapshot(), "large value or snapshot changed")
			require.Equal(t, large, leaf.Value(), "large value or snapshot changed")
		}
	}
}

func TestLongDollarTag(t *testing.T) {
	tag := "$" + strings.Repeat("Tag_0", 8192) + "$"
	root := parse(t, "SELECT "+tag+"body"+tag+" FROM t", false)
	roundtrip(t, root, "SELECT 'body' FROM t")
}

func TestRejectedDialectSyntax(t *testing.T) {
	for _, text := range []string{
		"SELECT DISTINCT ON () id FROM users", "SELECT DISTINCT ON (id,) id FROM users", "SELECT DISTINCT ON id FROM users", "SELECT DISTINCT ON (id id FROM users", "SELECT DISTINCT ON (id) FROM users", "SELECT DISTINCT ON (*) id FROM users", "SELECT DISTINCT ON (id) DISTINCT id FROM users",
		"SELECT $x$unclosed FROM users", "SELECT $x$wrong$X$ FROM users", "SELECT $1$bad$1$ FROM users", "SELECT $x-y$bad$x-y$ FROM users", "SELECT$x$body$x$ FROM users", "SELECT $x$a\x00b$x$ FROM users", "SELECT $$a$$x FROM users", "SELECT ALL id FROM users",
	} {
		t.Run(text, func(t *testing.T) {
			whole, chunked := parse(t, text, false), parse(t, text, true)
			require.Len(t, sql.Diagnostics(whole), 1, "invalid syntax accepted")
			require.Len(t, sql.Diagnostics(chunked), 1, "invalid syntax accepted")
			require.Equal(t, sql.Diagnostics(chunked)[0].Problem(), sql.Diagnostics(whole)[0].Problem(), "diagnostics differ")
			_, err := pg.Print(whole)
			require.Error(t, err, "printer accepted diagnostic")
		})
	}
}

func ExampleParse() {
	root, err := pg.Parse(sql.NewSnapshot("example", "SELECT DISTINCT ON (u.id) u.id, $tag$it's ready$tag$ FROM users AS u ORDER BY u.id, u.updated DESC"))
	if err != nil || len(sql.Diagnostics(root)) != 0 {
		panic("invalid example")
	}
	text, err := pg.Print(root)
	if err != nil {
		panic(err)
	}
	fmt.Println(text)
	fmt.Println(sql.Tables(root)[0].Name().Parts()[0].Value())
	// Output:
	// SELECT DISTINCT ON (u.id) u.id, 'it''s ready' FROM users AS u ORDER BY u.id, u.updated DESC
	// users
}

func TestDollarNamesAndBoundaries(t *testing.T) {
	text := "SELECT foo$Bar, selected$tag$ FROM order$By"
	root := parse(t, text, true)
	roundtrip(t, root, "SELECT foo$bar, selected$tag$ FROM order$by")
	var names []string
	for n := range tree.Walk(root) {
		if leaf, ok := n.(*sql.Lexeme); ok {
			names = append(names, leaf.Value())
		}
	}
	require.Equal(t, []string{"foo$bar", "selected$tag$", "order$by"}, names, "names=%v", names)
}

func TestLimit(t *testing.T) {
	for _, count := range []string{"0", "0003", "3", "9223372036854775807"} {
		text := "SELECT id FROM users ORDER BY id LIMIT " + count
		for _, chunked := range []bool{false, true} {
			root := parse(t, text, chunked)
			roundtrip(t, root, text)
			selNode, ok := root.Child(0)
			require.True(t, ok, "missing select")
			sel, ok := selNode.(*sql.Select)
			require.True(t, ok, "select type=%T", selNode)
			require.NotNil(t, sel)
			limit, ok := sel.One("suffix").(*pg.Limit)
			require.True(t, ok, "missing LIMIT")
			require.NotNil(t, limit)
			require.Equal(t, count, limit.Count().Value(), "lost LIMIT count")
			require.Equal(t, pg.LimitKind, limit.Info().Kind, "lost LIMIT count")
			for _, i := range []int{-1, 1} {
				_, ok := limit.Child(i)
				require.False(t, ok, "invalid LIMIT child")
			}
		}
	}
	for _, text := range []string{
		"SELECT id FROM users LIMIT 0 OFFSET 0",
		"SELECT id FROM users LIMIT 1 OFFSET 9223372036854775807",
	} {
		root := parse(t, text, false)
		require.Empty(t, sql.Diagnostics(root))
		roundtrip(t, root, text)
	}
	for _, tail := range []string{"LIMIT", "LIMIT -1", "LIMIT 1.5", "LIMIT ALL", "LIMIT 9223372036854775808", "LIMIT (1)", "LIMIT 1 LIMIT 2", "LIMIT 1 OFFSET", "LIMIT 1 OFFSET -1", "LIMIT 1 OFFSET 1.5", "LIMIT 1 OFFSET ALL", "LIMIT 1 OFFSET 9223372036854775808", "LIMIT 1 OFFSET 2 OFFSET 3", "LIMIT 1 OFFSET id", "LIMIT 1, 2", "LIMIT 1 UNION SELECT id FROM t"} {
		whole, chunked := parse(t, "SELECT id FROM users "+tail, false), parse(t, "SELECT id FROM users "+tail, true)
		require.Len(t, sql.Diagnostics(whole), 1, "accepted %s", tail)
		require.Len(t, sql.Diagnostics(chunked), 1, "accepted %s", tail)
		require.Equal(t, sql.Diagnostics(chunked)[0].Problem(), sql.Diagnostics(whole)[0].Problem(), "LIMIT chunk diagnostic changed")
	}
	for _, text := range []string{
		"SELECT id FROM users LIMIT 10 OFFSET 5",
		"SELECT id FROM users LIMIT 10 OFFSET 5; SELECT id FROM sentinel",
	} {
		for _, chunked := range []bool{false, true} {
			root := parse(t, text, chunked)
			require.Len(t, sql.Diagnostics(root), 0)
			node, ok := root.Child(0)
			require.True(t, ok)
			limit := node.(*sql.Select).One("suffix").(*pg.Limit)
			require.Equal(t, "10", limit.Count().Value())
			require.Equal(t, "5", limit.Offset().Value())
			require.Equal(t, tree.Span{Source: snapshot(text).ID(), Start: 27, End: 29}, limit.Count().Range())
			require.Equal(t, tree.Span{Source: snapshot(text).ID(), Start: 37, End: 38}, limit.Offset().Range())
			roundtrip(t, root, "SELECT id FROM users LIMIT 10 OFFSET 5"+func() string {
				if strings.Contains(text, ";") {
					return "; SELECT id FROM sentinel"
				}
				return ""
			}())
		}
	}
	for _, text := range []string{
		"SELECT (SELECT id FROM t LIMIT 1) FROM u",
		"SELECT (SELECT id FROM t LIMIT 1 OFFSET 2) FROM u",
		"SELECT id FROM (SELECT id FROM t LIMIT 1 OFFSET 2) AS d",
		"WITH c AS (SELECT id FROM t LIMIT 1 OFFSET 2) SELECT id FROM c",
	} {
		root := parse(t, text, false)
		if strings.Contains(text, "LIMIT 1)") && !strings.Contains(text, "OFFSET") {
			require.Empty(t, sql.Diagnostics(root), text)
		} else {
			require.NotEmpty(t, sql.Diagnostics(root), text)
		}
	}
	for _, text := range []string{
		"SELECT offset FROM t",
		"SELECT id AS offset FROM t",
		"SELECT t.offset FROM t",
		"SELECT id FROM offset",
		"SELECT offset",
	} {
		for _, chunked := range []bool{false, true} {
			root := parse(t, text, chunked)
			require.Empty(t, sql.Diagnostics(root), text)
			roundtrip(t, root, text)
		}
	}
	roundtrip(t, parse(t, "SELECT limit$tag$, limited FROM t", true), "SELECT limit$tag$, limited FROM t")
}

func TestOffset(t *testing.T) {
	for _, value := range []string{"0", "0003", "3", "9223372036854775807"} {
		for _, rows := range []string{"", " ROW", " ROWS"} {
			text := "SELECT id FROM users OFFSET " + value + rows
			for _, chunked := range []bool{false, true} {
				root := parse(t, text, chunked)
				require.Empty(t, sql.Diagnostics(root), text)
				roundtrip(t, root, "SELECT id FROM users OFFSET "+value)
				sel, ok := root.Child(0)
				require.True(t, ok)
				offset := sel.(*sql.Select).One("suffix").(*pg.Offset)
				require.Equal(t, pg.OffsetKind, offset.Info().Kind)
				require.Equal(t, value, offset.Value().Value())
				require.Equal(t, tree.Span{Source: snapshot(text).ID(), Start: strings.Index(text, "OFFSET"), End: len(text)}, offset.Info().Span)
				valueStart := strings.Index(text, value)
				require.Equal(t, tree.Span{Source: snapshot(text).ID(), Start: valueStart, End: valueStart + len(value)}, offset.Value().Range())
				child, ok := offset.Child(0)
				require.True(t, ok)
				require.Same(t, offset.Value(), child)
				_, ok = offset.Child(1)
				require.False(t, ok)
			}
			whole := parse(t, text, false)
			streamed := parse(t, text, true)
			compareNodeSpans(t, whole, streamed)
		}
	}
	for _, text := range []string{
		"SELECT id FROM users OFFSET",
		"SELECT id FROM users OFFSET -1",
		"SELECT id FROM users OFFSET 1.5",
		"SELECT id FROM users OFFSET 9223372036854775808",
		"SELECT id FROM users OFFSET ALL",
		"SELECT id FROM users OFFSET id",
		"SELECT id FROM users OFFSET 1 OFFSET 2",
		"SELECT id FROM users OFFSET 1 LIMIT 2",
		"SELECT id FROM users OFFSET 1 FETCH FIRST 2 ROW ONLY",
	} {
		whole, chunked := parse(t, text, false), parse(t, text, true)
		require.NotEmpty(t, sql.Diagnostics(whole), text)
		require.NotEmpty(t, sql.Diagnostics(chunked), text)
		require.Equal(t, sql.Diagnostics(whole)[0].Problem(), sql.Diagnostics(chunked)[0].Problem(), text)
	}
	for _, text := range []string{
		"SELECT 1 OFFSET 1",
		"SELECT 1 OFFSET 1 ROWS; SELECT id FROM sentinel",
	} {
		root := parse(t, text, false)
		require.NotEmpty(t, sql.Diagnostics(root), text)
	}
	for _, text := range []string{
		"SELECT id FROM users /* offset */ OFFSET /*x*/ 1 ROW; SELECT id FROM sentinel",
		"SELECT id FROM users OFFSET 1 ROWS; SELECT id FROM sentinel",
	} {
		root := parse(t, text, true)
		require.Empty(t, sql.Diagnostics(root), text)
		require.Contains(t, tableNames(root), "sentinel")
	}
}

func TestFetch(t *testing.T) {
	for _, option := range []string{"FIRST", "NEXT", "first", "next"} {
		for _, rows := range []string{"ROW", "ROWS", "row", "rows"} {
			text := "SELECT id FROM users FETCH " + option + " 0002 " + rows + " ONLY"
			for _, chunked := range []bool{false, true} {
				root := parse(t, text, chunked)
				roundtrip(t, root, "SELECT id FROM users FETCH "+strings.ToUpper(option)+" 0002 ROWS ONLY")
				selectNode, ok := root.Child(0)
				require.True(t, ok)
				sel := selectNode.(*sql.Select)
				fetch, ok := sel.One("suffix").(*pg.Fetch)
				require.True(t, ok, "suffix=%T", sel.One("suffix"))
				require.Equal(t, "0002", fetch.Count().Value())
				require.Equal(t, strings.ToLower(option), fetch.Option().Value())
				require.Equal(t, tree.Span{Source: snapshot(text).ID(), Start: strings.Index(text, "FETCH"), End: len(text)}, fetch.Info().Span)
				countStart := strings.Index(text, "0002")
				require.Equal(t, tree.Span{Source: snapshot(text).ID(), Start: countStart, End: countStart + 4}, fetch.Count().Range())
			}
		}
	}
	root := parse(t, "SELECT id FROM users FETCH FIRST 9223372036854775807 ROW ONLY", false)
	require.Empty(t, sql.Diagnostics(root))
	roundtrip(t, root, "SELECT id FROM users FETCH FIRST 9223372036854775807 ROWS ONLY")
	t.Run("raw-syntax-errors", func(t *testing.T) {
		// PostgreSQL reports syntax errors for these forms; they are not local exclusions.
		for _, text := range []string{
			"SELECT id FROM users FETCH FIRST 1+1 ROW ONLY",
			"SELECT id FROM users FETCH ROW ONLY",
			"SELECT id FROM users LIMIT 2 FETCH FIRST 1 ROW ONLY",
			"SELECT id FROM users FETCH FIRST 1 ROWS ONLY FETCH NEXT 2 ROWS ONLY",
		} {
			whole, chunked := parse(t, text, false), parse(t, text, true)
			require.NotEmpty(t, sql.Diagnostics(whole), "accepted %s", text)
			require.NotEmpty(t, sql.Diagnostics(chunked), "accepted %s", text)
			require.Equal(t, sql.Diagnostics(whole)[0].Problem(), sql.Diagnostics(chunked)[0].Problem(), "chunking changed diagnostic")
		}
	})
	for _, text := range []string{
		"SELECT id FROM t /* fetch */ FETCH FIRST 1 ROW ONLY",
		"SELECT id FROM t /* ɱɱɱ */ FETCH FIRST 1 ROW ONLY",
		"SELECT id FROM t FETCH /*x*/ FIRST /*y*/ 1 ROW ONLY",
	} {
		for _, chunked := range []bool{false, true} {
			root := parse(t, text, chunked)
			selectNode, ok := root.Child(0)
			require.True(t, ok)
			fetch := selectNode.(*sql.Select).One("suffix").(*pg.Fetch)
			start := strings.LastIndex(text, "FETCH")
			require.Equal(t, start, fetch.Info().Span.Start, text)
			require.Equal(t, len(text), fetch.Info().Span.End, text)
			require.Equal(t, strings.Index(text, "FIRST"), fetch.Option().Range().Start, text)
			require.Equal(t, strings.Index(text, "1"), fetch.Count().Range().Start, text)
		}
	}
	t.Run("oracle-accepted-local-exclusions", func(t *testing.T) {
		// PostgreSQL accepts these forms, but the bounded local grammar excludes them.
		for _, text := range []string{
			"SELECT 1 FETCH FIRST 1 ROW ONLY",
			"SELECT id FROM users FETCH FIRST ROW ONLY",
			"SELECT id FROM users FETCH FIRST (1+1) ROW ONLY",
			"SELECT id FROM users FETCH FIRST 1.5 ROWS ONLY",
			"SELECT id FROM users FETCH FIRST -1 ROWS ONLY",
			"SELECT id FROM users FETCH FIRST 9223372036854775808 ROW ONLY",
			"SELECT id FROM users FETCH FIRST 1 ROW WITH TIES",
			"SELECT id FROM users FETCH FIRST 1 ROW ONLY OFFSET 2",
		} {
			whole, chunked := parse(t, text, false), parse(t, text, true)
			require.NotEmpty(t, sql.Diagnostics(whole), "accepted %s", text)
			require.NotEmpty(t, sql.Diagnostics(chunked), "accepted %s", text)
			require.Equal(t, sql.Diagnostics(whole)[0].Problem(), sql.Diagnostics(chunked)[0].Problem(), "chunking changed diagnostic")
		}
	})
	for _, text := range []string{
		"SELECT fetch, first, next, row, rows, only FROM users",
		"SELECT id FROM fetch",
		"SELECT id FROM users WHERE fetch = first",
	} {
		root := parse(t, text, true)
		require.Empty(t, sql.Diagnostics(root), text)
		roundtrip(t, root, text)
	}
	for _, text := range []string{
		"SELECT id FROM users FETCH FIRST 1 ROWS ONLY; SELECT id FROM sentinel",
		"SELECT id FROM (SELECT id FROM users FETCH FIRST 1 ROW ONLY) AS d",
	} {
		root := parse(t, text, false)
		if strings.Contains(text, ";") {
			require.Empty(t, sql.Diagnostics(root), text)
			require.Contains(t, tableNames(root), "sentinel", "following statement must survive recovery")
		} else {
			require.NotEmpty(t, sql.Diagnostics(root), text)
		}
	}
}

func TestBetween(t *testing.T) {
	cases := []struct {
		name, text, printed string
	}{
		{"asymmetric", "SELECT id FROM users WHERE score BETWEEN 1 AND 10", "SELECT id FROM users WHERE score BETWEEN 1 AND 10"},
		{"not", "SELECT id FROM users WHERE score NOT BETWEEN 1 + 2 AND (10 * 2)", "SELECT id FROM users WHERE score NOT BETWEEN 1 + 2 AND (10 * 2)"},
		{"logical", "SELECT id FROM users WHERE score BETWEEN 1 AND 10 AND id = 2 OR id = 3", "SELECT id FROM users WHERE score BETWEEN 1 AND 10 AND id = 2 OR id = 3"},
		{"names", `SELECT id FROM users WHERE "NOT" BETWEEN 1 AND 10`, `SELECT id FROM users WHERE "NOT" BETWEEN 1 AND 10`},
		{"lexical", `SELECT id FROM users /* λ */ WHERE score$bound not between "low" and upper$bound`, `SELECT id FROM users WHERE score$bound NOT BETWEEN "low" AND upper$bound`},
		{"grouped-value", "SELECT id FROM users WHERE /* é */ (score + 1) BETWEEN 1 AND 10", "SELECT id FROM users WHERE (score + 1) BETWEEN 1 AND 10"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, chunked := range []bool{false, true} {
				root := parse(t, tc.text, chunked)
				roundtrip(t, root, tc.printed)
				var between *pg.Between
				for node := range tree.Walk(root) {
					if candidate, ok := node.(*pg.Between); ok {
						between = candidate
						break
					}
				}
				require.NotNil(t, between)
				require.Equal(t, pg.BetweenKind, between.Info().Kind)
				require.NotNil(t, between.Value())
				require.NotNil(t, between.Lower())
				require.NotNil(t, between.Upper())
				require.Equal(t, "BETWEEN", between.Operator().Value())
				require.Equal(t, "AND", between.Separator().Value())
				operatorRaw, err := snapshot(tc.text).Raw(between.Operator().Range())
				require.NoError(t, err)
				require.Equal(t, tc.text[between.Operator().Range().Start:between.Operator().Range().End], operatorRaw)
				separatorRaw, err := snapshot(tc.text).Raw(between.Separator().Range())
				require.NoError(t, err)
				require.Equal(t, tc.text[between.Separator().Range().Start:between.Separator().Range().End], separatorRaw)
				if strings.Contains(strings.ToUpper(tc.text), " NOT BETWEEN") {
					require.Equal(t, "NOT", between.Not().Value())
				} else {
					require.Nil(t, between.Not())
				}
				start := strings.Index(tc.text, "score")
				end := len(tc.text)
				if tc.name == "logical" {
					end = strings.Index(tc.text, " AND id")
				}
				if tc.name == "names" {
					start = strings.Index(tc.text, `"NOT"`)
				}
				if tc.name == "lexical" {
					start = strings.Index(tc.text, "score$bound")
				}
				if tc.name == "grouped-value" {
					start = strings.Index(tc.text, "(")
				}
				require.Equal(t, tree.Span{Source: snapshot(tc.text).ID(), Start: start, End: end}, between.Info().Span)
				if tc.name == "grouped-value" {
					value := between.Value().(*sql.Group)
					require.Equal(t, strings.Index(tc.text, ")")+1, value.Info().Span.End)
					require.Equal(t, strings.Index(tc.text, "BETWEEN 1")+len("BETWEEN "), between.Lower().(*sql.Lexeme).Range().Start)
					require.Equal(t, strings.Index(tc.text, "10"), between.Upper().(*sql.Lexeme).Range().Start)
				}
				offset := 0
				if between.Not() != nil {
					offset = 1
				}
				children := make([]tree.Node, 0, 6)
				for i := 0; ; i++ {
					child, ok := between.Child(i)
					if !ok {
						break
					}
					children = append(children, child)
				}
				require.Len(t, children, 5+offset)
				require.Same(t, between.Value(), children[0])
				require.Same(t, between.Operator(), children[1+offset])
				require.Same(t, between.Lower(), children[2+offset])
				require.Same(t, between.Separator(), children[3+offset])
				require.Same(t, between.Upper(), children[4+offset])
				if tc.name == "logical" {
					selectNode, ok := root.Child(0)
					require.True(t, ok)
					outer := selectNode.(*sql.Select).One("where").(*sql.Logical)
					require.Equal(t, "OR", outer.Operator().Value())
					inner := outer.Left().(*sql.Logical)
					require.Equal(t, "AND", inner.Operator().Value())
					require.Same(t, between, inner.Left())
					require.NotEqual(t, between.Separator().Range(), inner.Operator().Range())
				}
			}
		})
	}

	for _, text := range []string{
		"SELECT id FROM users WHERE score 1 AND 10",
		"SELECT id FROM users WHERE score NOT 1 AND 10",
		"SELECT id FROM users WHERE score BETWEEN 1 10",
		"SELECT id FROM users WHERE score BETWEEN ASYMMETRIC 1 AND 10",
		"SELECT id FROM users WHERE score BETWEEN SYMMETRIC 1 AND 10",
		"SELECT id FROM users WHERE score BETWEEN 1 AND 10 BETWEEN 2 AND 3",
		"SELECT id FROM users WHERE score BETWEEN 1 = 2 AND 3",
		"SELECT id FROM users WHERE score BETWEEN 1 AND",
	} {
		whole, chunked := parse(t, text, false), parse(t, text, true)
		require.NotEmpty(t, sql.Diagnostics(whole), text)
		require.NotEmpty(t, sql.Diagnostics(chunked), text)
		require.Equal(t, sql.Diagnostics(whole)[0].Problem(), sql.Diagnostics(chunked)[0].Problem(), text)
	}
	prefix := parse(t, "SELECT id FROM users WHERE NOT score BETWEEN 1 AND 10", false)
	selectNode, ok := prefix.Child(0)
	require.True(t, ok)
	not := selectNode.(*sql.Select).One("where").(*sql.Not)
	require.IsType(t, &pg.Between{}, not.Operand())
	require.Nil(t, not.Operand().(*pg.Between).Not())
}

type testBetween struct {
	info     tree.Envelope
	children []tree.Node
}

func (n *testBetween) Info() tree.Envelope { return n.info }
func (n *testBetween) Child(i int) (tree.Node, bool) {
	if i < 0 || i >= len(n.children) {
		return nil, false
	}
	return n.children[i], true
}

func TestBetweenKeepsComparisonCompositionSlot(t *testing.T) {
	grammar := pg.Grammar()
	grammar.Rules["comparison"] = p.Make("comparison", sql.ComparisonKind, p.Seq(
		p.Bind("left", p.Ref("arithmetic")),
		p.Bind("operator", p.Make("operator", sql.OperatorKind, sql.Token(sql.Symbol("=")))),
		p.Bind("right", p.Ref("arithmetic")),
	))
	text := "SELECT a FROM t INNER JOIN u ON a = u.a WHERE score BETWEEN 1 AND 2"
	snap := snapshot(text)
	build := func(b p.Build[tree.Node]) (tree.Node, error) {
		if b.Kind != pg.BetweenKind {
			return nil, nil
		}
		var children []tree.Node
		for _, field := range b.Fields {
			children = append(children, field.Nodes...)
		}
		return &testBetween{info: tree.NewEnvelope(b.Kind, b.Span), children: children}, nil
	}
	engine, err := p.Configure(grammar, sql.Builders(snap, build), p.Limits{})
	require.NoError(t, err)
	cur := cursor.NewReader(strings.NewReader(text))
	source, err := adapter.New(snap.ID(), pg.Scanner(cur), cur, p.Request{}, sql.Trivia())
	require.NoError(t, err)
	root, status, err := engine.Start(source, "").Run()
	require.NoError(t, err)
	require.Equal(t, p.Done, status)
	require.Empty(t, sql.Diagnostics(root))

	bad := "SELECT a FROM t INNER JOIN u ON a < u.a WHERE score BETWEEN 1 AND 2"
	badSnap := snapshot(bad)
	badEngine, err := p.Configure(grammar, sql.Builders(badSnap, build), p.Limits{})
	require.NoError(t, err)
	badCur := cursor.NewReader(strings.NewReader(bad))
	badSource, err := adapter.New(badSnap.ID(), pg.Scanner(badCur), badCur, p.Request{}, sql.Trivia())
	require.NoError(t, err)
	badRoot, _, err := badEngine.Start(badSource, "").Run()
	require.NoError(t, err)
	require.NotEmpty(t, sql.Diagnostics(badRoot))
}
