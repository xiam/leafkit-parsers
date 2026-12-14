package prosaproof

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	p "github.com/xiam/leafkit/parser"
)

const (
	pinnedYaccSHA256 = "09c33e9144fdd95d73f4a864a55baa1e3002ce6769ae1057cc06240ab70cee74"
)

func firstNode(n *Node, kind string) *Node {
	if n == nil {
		return nil
	}
	if string(n.env.Kind) == kind {
		return n
	}
	for _, c := range n.children {
		if found := firstNode(c, kind); found != nil {
			return found
		}
	}
	return nil
}

func hasNodeKind(n *Node, kind string) bool {
	return firstNode(n, kind) != nil
}

func textOf(n *Node) string {
	var parts []string
	var walk func(*Node)
	walk = func(cur *Node) {
		for _, tok := range cur.tokens {
			parts = append(parts, tok.Text)
		}
		for _, c := range cur.children {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(parts, " ")
}

func foldSimpleExpr(n *Node) string {
	if n == nil {
		return ""
	}
	k := string(n.env.Kind)
	switch {
	case strings.Contains(k, "simple_expr_Postfix_"):
		return fmt.Sprintf("Collate(%s, %s)", foldSimpleExpr(n.children[0]), textOf(n.children[1]))
	case k == "simple_expr__op_prefix":
		op := ""
		if len(n.tokens) > 0 {
			op = n.tokens[0].Text
		} else if len(n.children) > 1 {
			op = textOf(n.children[0])
		}
		target := n.children[len(n.children)-1]
		if op == "-" {
			return fmt.Sprintf("Neg(%s)", foldSimpleExpr(target))
		}
		return fmt.Sprintf("Prefix(%s, %s)", op, foldSimpleExpr(target))
	case strings.HasPrefix(k, "simple_expr__tier_"):
		if len(n.children) == 1 {
			return foldSimpleExpr(n.children[0])
		}
		acc := foldSimpleExpr(n.children[0])
		for _, c := range n.children[1:] {
			acc = fmt.Sprintf("Concat(%s, %s)", acc, foldSimpleExpr(c))
		}
		return acc
	case k == "expr_rule" || strings.HasPrefix(k, "expr__tier_"):
		if len(n.children) == 1 {
			return foldSimpleExpr(n.children[0])
		}
		if hasNodeKind(n, "or") {
			var operands []*Node
			operands = append(operands, n.children[0])
			var walkTail func(*Node)
			walkTail = func(cur *Node) {
				ck := string(cur.env.Kind)
				if ck == "or" {
					return
				}
				if strings.HasSuffix(ck, "_tail") || strings.HasSuffix(ck, "_step") {
					for _, c := range cur.children {
						walkTail(c)
					}
					return
				}
				operands = append(operands, cur)
			}
			for _, c := range n.children[1:] {
				walkTail(c)
			}
			if len(operands) >= 2 {
				acc := foldSimpleExpr(operands[0])
				for _, rhs := range operands[1:] {
					acc = fmt.Sprintf("Or(%s, %s)", acc, foldSimpleExpr(rhs))
				}
				return acc
			}
		}
	}
	if len(n.children) == 0 {
		return textOf(n)
	}
	if len(n.children) == 1 {
		return foldSimpleExpr(n.children[0])
	}
	return textOf(n)
}

func collectJoinTailSteps(seq *Node) []*Node {
	var out []*Node
	for _, c := range seq.children {
		switch string(c.env.Kind) {
		case "table_reference__join_tail":
			out = append(out, c)
		case "table_reference__join_seq":
			out = append(out, collectJoinTailSteps(c)...)
		}
	}
	return out
}

func spanText(sql string, n *Node) string {
	return strings.TrimSpace(sql[n.env.Span.Start:n.env.Span.End])
}

func foldMySQLJoin(sql string, n *Node) string {
	k := string(n.env.Kind)
	switch k {
	case "table_reference":
		if len(n.children) == 1 {
			return foldMySQLJoin(sql, n.children[0])
		}
		return fmt.Sprintf("(%s %s %s)", foldMySQLJoin(sql, n.children[0]), spanText(sql, n.children[1]), foldMySQLJoin(sql, n.children[2]))
	case "table_reference__qual":
		if len(n.children) == 1 {
			return foldMySQLJoin(sql, n.children[0])
		}
		acc := foldMySQLJoin(sql, n.children[0])
		for _, step := range collectJoinTailSteps(n.children[1]) {
			op := spanText(sql, step.children[0])
			hasON := false
			hasUSING := false
			for _, tok := range step.tokens {
				if tok.Kind == "ON_SYM" {
					hasON = true
				}
				if tok.Kind == "USING" {
					hasUSING = true
				}
			}
			rhs := foldMySQLJoin(sql, step.children[1])
			if hasON && len(step.children) >= 3 {
				acc = fmt.Sprintf("(%s %s %s ON %s)", acc, op, rhs, spanText(sql, step.children[2]))
			} else if hasUSING && len(step.children) >= 3 {
				acc = fmt.Sprintf("(%s %s %s USING %s)", acc, op, rhs, spanText(sql, step.children[2]))
			} else {
				acc = fmt.Sprintf("(%s %s %s)", acc, op, rhs)
			}
		}
		return acc
	case "table_reference__atom":
		return foldMySQLJoin(sql, n.children[0])
	}
	return spanText(sql, n)
}

func TestMySQL84EightRootCorpusAndSQLModes(t *testing.T) {
	t.Run("PIPES_AS_CONCAT switches || between Concat and Or", func(t *testing.T) {
		query := "SELECT a || b COLLATE utf8mb4_bin"
		resConcat := ParseWithMode(query, SQLMode{PipesAsConcat: true})
		if resConcat.Outcome != OutcomeAccepted || resConcat.Root == nil {
			t.Fatalf("PIPES_AS_CONCAT=true failed: %+v", resConcat)
		}
		if got := foldSimpleExpr(firstNode(resConcat.Root, "simple_expr")); got != "Concat(a, Collate(b, utf8mb4_bin))" {
			t.Fatalf("PIPES_AS_CONCAT=true grouping: got %q, want Concat(a, Collate(b, utf8mb4_bin))", got)
		}

		resDefault := Parse(query)
		if resDefault.Outcome != OutcomeAccepted || resDefault.Root == nil {
			t.Fatalf("PIPES_AS_CONCAT=false failed: %+v", resDefault)
		}
		if !hasNodeKind(resDefault.Root, "or") {
			t.Fatalf("PIPES_AS_CONCAT=false did not route '||' through or node")
		}
		if got := foldSimpleExpr(firstNode(resDefault.Root, "expr_rule")); got != "Or(a, Collate(b, utf8mb4_bin))" {
			t.Fatalf("PIPES_AS_CONCAT=false grouping: got %q, want Or(a, Collate(b, utf8mb4_bin))", got)
		}
	})

	t.Run("ANSI_QUOTES accepts double-quoted table and column identifiers", func(t *testing.T) {
		query := `SELECT "id" FROM "users"`
		if res := Parse(query); res.Outcome != OutcomeRejected {
			t.Fatalf("default mode unexpectedly accepted double-quoted table identifier: %+v", res)
		}
		if res := ParseWithMode(query, SQLMode{ANSIQuotes: true}); res.Outcome != OutcomeAccepted {
			t.Fatalf("ANSI_QUOTES=true rejected valid query: %+v", res)
		}
	})

	t.Run("IGNORE_SPACE allows whitespace but not comments between COUNT and (", func(t *testing.T) {
		query := "SELECT COUNT (DISTINCT a) FROM t"
		if res := Parse(query); res.Outcome != OutcomeRejected {
			t.Fatalf("default mode unexpectedly accepted spaced COUNT (DISTINCT a): %+v", res)
		}
		if res := ParseWithMode(query, SQLMode{IgnoreSpace: true}); res.Outcome != OutcomeAccepted {
			t.Fatalf("IGNORE_SPACE=true rejected COUNT (DISTINCT a): %+v", res)
		}
		commentGap := "SELECT COUNT /* gap */ (DISTINCT a) FROM t"
		if res := ParseWithMode(commentGap, SQLMode{IgnoreSpace: true}); res.Outcome != OutcomeRejected {
			t.Fatalf("IGNORE_SPACE=true unexpectedly accepted comment gap before '(': %+v", res)
		}
	})

	t.Run("dash comment at LF, quoted hex validation, and qualified reserved words", func(t *testing.T) {
		if res := Parse("SELECT --\n 1"); res.Outcome != OutcomeAccepted {
			t.Fatalf("expected SELECT --\\n 1 to parse: %+v", res)
		}
		if res := Parse("SELECT 1 --\n FROM"); res.Outcome != OutcomeRejected {
			t.Fatalf("expected SELECT 1 --\\n FROM to be rejected: %+v", res)
		}
		for _, okHex := range []string{"SELECT x'ff'", "SELECT x''", "SELECT 0xf"} {
			if res := Parse(okHex); res.Outcome != OutcomeAccepted {
				t.Fatalf("expected valid hex %q to parse: %+v", okHex, res)
			}
		}
		for _, badHex := range []string{"SELECT x'f'", "SELECT x'gg'", "SELECT b'2'"} {
			if res := Parse(badHex); res.Outcome != OutcomeRejected {
				t.Fatalf("expected malformed hex/bit %q to be rejected: %+v", badHex, res)
			}
		}
		if res := Parse("SELECT t.select FROM t"); res.Outcome != OutcomeAccepted {
			t.Fatalf("expected adjacent qualified reserved word SELECT t.select FROM t to parse: %+v", res)
		}
		if res := Parse("SELECT t. `select` FROM t"); res.Outcome != OutcomeAccepted {
			t.Fatalf("expected quoted qualified name SELECT t. `select` FROM t to parse: %+v", res)
		}
		for _, badGap := range []string{"SELECT t. select FROM t", "SELECT t./* gap */select FROM t"} {
			if res := Parse(badGap); res.Outcome != OutcomeRejected {
				t.Fatalf("expected gapped reserved word %q to be rejected: %+v", badGap, res)
			}
		}
		for _, okQualAlias := range []string{"SELECT t.x'alias' FROM t", "SELECT t.b'alias' FROM t"} {
			if res := Parse(okQualAlias); res.Outcome != OutcomeAccepted {
				t.Fatalf("expected qualified alias %q to parse: %+v", okQualAlias, res)
			}
		}
	})

	t.Run("simple_expr COLLATE and unary groupings", func(t *testing.T) {
		for _, tc := range []struct{ sql, want string }{
			{"SELECT -a COLLATE utf8mb4_bin", "Neg(Collate(a, utf8mb4_bin))"},
			{"SELECT a COLLATE c1 COLLATE c2", "Collate(Collate(a, c1), c2)"},
		} {
			res := ParseWithMode(tc.sql, SQLMode{PipesAsConcat: true})
			if res.Outcome != OutcomeAccepted {
				t.Fatalf("failed to parse %q: %+v", tc.sql, res)
			}
			if got := foldSimpleExpr(firstNode(res.Root, "simple_expr")); got != tc.want {
				t.Fatalf("%q: got %q, want %q", tc.sql, got, tc.want)
			}
		}
	})

	t.Run("Bison syntax-level JOIN nesting and qualifier ownership", func(t *testing.T) {
		for _, tc := range []struct{ sql, want string }{
			{
				"SELECT * FROM t1 JOIN t2 ON t1.a = t2.a JOIN t3 ON t2.a = t3.a",
				"((t1 JOIN t2 ON t1.a = t2.a) JOIN t3 ON t2.a = t3.a)",
			},
			{
				"SELECT * FROM t1 JOIN t2 JOIN t3 ON t2.a = t3.a ON t1.a = t2.a",
				"(t1 JOIN (t2 JOIN t3 ON t2.a = t3.a) ON t1.a = t2.a)",
			},
			{
				"SELECT * FROM t1 JOIN t2 JOIN t3 ON t2.a = t3.a",
				"(t1 JOIN (t2 JOIN t3 ON t2.a = t3.a))",
			},
			{
				"SELECT * FROM t1 CROSS JOIN t2",
				"(t1 CROSS JOIN t2)",
			},
			{
				"SELECT * FROM t1 NATURAL JOIN t2",
				"(t1 NATURAL JOIN t2)",
			},
			{
				"SELECT * FROM t1 STRAIGHT_JOIN t2 ON t1.a = t2.a",
				"(t1 STRAIGHT_JOIN t2 ON t1.a = t2.a)",
			},
			{
				"SELECT * FROM t1 LEFT JOIN t2 USING (id)",
				"(t1 LEFT JOIN t2 USING id)",
			},
		} {
			res := Parse(tc.sql)
			if res.Outcome != OutcomeAccepted {
				t.Fatalf("JOIN query failed to parse %q: %+v", tc.sql, res)
			}
			tref := firstNode(res.Root, "table_reference")
			if tref == nil {
				t.Fatalf("missing table_reference in %q", tc.sql)
			}
			if got := foldMySQLJoin(tc.sql, tref); got != tc.want {
				t.Fatalf("%q: JOIN CST got %q, want %q", tc.sql, got, tc.want)
			}
		}
	})

	t.Run("all 8 core SQL statement roots and UTF-8 byte spans", func(t *testing.T) {
		cases := []struct {
			root string
			sql  string
		}{
			{"select_stmt", "SELECT a IS NULL"},
			{"select_stmt", "SELECT a IS NOT NULL"},
			{"select_stmt", "SELECT a = b"},
			{"select_stmt", "SELECT a = b IS NULL"},
			{"select_stmt", "SELECT a = ANY (SELECT 1)"},
			{"select_stmt", "SELECT +a, -a, ~a, BINARY a"},
			{"select_stmt", "SELECT a OR b XOR c AND NOT d"},
			{"select_stmt", "SELECT (1 | 2 & 3 << 1 >> 1) + 4 - 5 * 6 / 2 % 3 DIV 1 MOD 2 ^ 1"},
			{"select_stmt", "SELECT 1 UNION SELECT 2 INTERSECT SELECT 3 EXCEPT SELECT 4"},
			{"select_stmt", "SELECT COUNT(a) FROM t1 GROUP BY a WITH ROLLUP"},
			{"select_stmt", "SELECT * FROM t1 JOIN t2"},
			{"select_stmt", "SELECT 'café' AS label, `col_1` FROM t1 WHERE x = 0x1a"},
			{"insert_stmt", "INSERT INTO t (a, b) VALUES (1, 2)"},
			{"update_stmt", "UPDATE t SET a = 1 WHERE b = 2"},
			{"delete_stmt", "DELETE FROM t WHERE a = 1"},
			{"create_table_stmt", "CREATE TABLE t (id INT NOT NULL, name VARCHAR(50), INDEX idx_name (name))"},
			{"begin_stmt", "BEGIN"},
			{"commit", "COMMIT"},
			{"rollback", "ROLLBACK"},
		}
		for _, tc := range cases {
			res := Parse(tc.sql)
			if res.Outcome != OutcomeAccepted || res.Root == nil {
				t.Fatalf("expected %q to parse: %+v", tc.sql, res)
			}
			if !hasNodeKind(res.Root, tc.root) {
				t.Fatalf("%q: expected CST node %q", tc.sql, tc.root)
			}
			if res.ConsumedBytes != len(tc.sql) {
				t.Fatalf("%q: consumed %d bytes, want %d", tc.sql, res.ConsumedBytes, len(tc.sql))
			}
			if sp := res.Root.Info().Span; sp.Start < 0 || sp.End != len(tc.sql) {
				t.Fatalf("%q: root span %+v does not match byte length %d", tc.sql, sp, len(tc.sql))
			}
		}
	})

	t.Run("malformed syntax and unqualified JOIN rejections", func(t *testing.T) {
		rejects := []string{
			"",
			"   -- comment only",
			"SELECT * FROM t1 LEFT JOIN t2",
			"SELECT * FROM t1 LEFT JOIN t2 JOIN t3 ON t1.a = t2.a",
			"SELECT FROM",
			"INSERT INTO",
			"UPDATE t SET",
			"SELECT 1 +",
			"SELECT 'unterminated",
		}
		for _, q := range rejects {
			res := Parse(q)
			if res.Outcome != OutcomeRejected {
				t.Fatalf("expected %q to be rejected, got outcome=%q err=%v", q, res.Outcome, res.Err)
			}
		}
	})

	t.Run("ErrLimit classifies into OutcomeLimit", func(t *testing.T) {
		res := ParseWithLimits("SELECT * FROM t1 JOIN t2 ON t1.a = t2.a WHERE t1.b = 1", p.Limits{Steps: 5})
		if res.Outcome != OutcomeLimit {
			t.Fatalf("expected OutcomeLimit, got %q (err=%v)", res.Outcome, res.Err)
		}
		if !errors.Is(res.Err, p.ErrLimit) {
			t.Fatalf("expected parser.ErrLimit, got %v", res.Err)
		}
	})
}

// TestPinnedMySQL84RegenerationAndFullReconciliationOptIn verifies on unmodified
// pinned MySQL 8.4.0 sql/sql_yacc.yy and sql/lex.h:
//   - exact SHA-256 verification of both files
//   - full 945-production / 3,125-alternative conversion reconciliation
//     (compilable=true, zero recursion blockers, bool_pri/simple_expr/JOIN SCC)
//   - byte-for-byte deterministic regeneration of lex_gen.go,
//     mysql84_proof_gen.prosa, mysql84_proof.bindings.json, and
//     mysql84_proof_gen.go.
func TestPinnedMySQL84RegenerationAndFullReconciliationOptIn(t *testing.T) {
	yaccPath := os.Getenv("PROSA_MYSQL84_YACC")
	lexPath := os.Getenv("PROSA_MYSQL84_LEX_H")
	if yaccPath == "" || lexPath == "" {
		t.Skip("set PROSA_MYSQL84_YACC and PROSA_MYSQL84_LEX_H to run pinned MySQL 8.4.0 verification")
	}

	verifyDigest := func(path, want string) {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Fatalf("%s sha256 = %s, want %s", path, got, want)
		}
	}
	verifyDigest(yaccPath, pinnedYaccSHA256)
	verifyDigest(lexPath, pinnedLexHSHA256)

	rootDir, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	prosaSh := filepath.Join(rootDir, "tools", "prosa.sh")
	tmpDir := t.TempDir()

	// 1. Full 945-production / 3,125-alternative conversion reconciliation.
	fullProsa := filepath.Join(tmpDir, "full.prosa")
	fullReportPath := filepath.Join(tmpDir, "full_report.json")
	cmd := exec.Command("sh", prosaSh, "yacc2prosa",
		"-in", yaccPath,
		"-verify-sha256", pinnedYaccSHA256,
		"-choice-policy", "longest",
		"-report-detail", "full",
		"-report", fullReportPath,
		"-out", fullProsa,
	)
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("full yacc2prosa failed: %v\n%s", err, out)
	}

	reportBytes, err := os.ReadFile(fullReportPath)
	if err != nil {
		t.Fatal(err)
	}
	var rep struct {
		TotalProductions      int      `json:"totalProductions"`
		TotalAlternatives     int      `json:"totalAlternatives"`
		Compilable            bool     `json:"compilable"`
		NonListLeftRecursive  []string `json:"nonListLeftRecursive"`
		IndirectLeftRecursive []string `json:"indirectLeftRecursive"`
		DesugaredLists        []string `json:"desugaredLists"`
		LoweredPrecRules      []struct {
			Rule string `json:"rule"`
		} `json:"loweredPrecRules"`
		LoweredSCCs []struct {
			Rules []string `json:"rules"`
		} `json:"loweredSCCs"`
	}
	if err := json.Unmarshal(reportBytes, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.TotalProductions != 945 || rep.TotalAlternatives != 3125 {
		t.Fatalf("unexpected MySQL 8.4.0 scale: prods=%d alts=%d", rep.TotalProductions, rep.TotalAlternatives)
	}
	if !rep.Compilable || len(rep.NonListLeftRecursive) != 0 || len(rep.IndirectLeftRecursive) != 0 {
		t.Fatalf("expected compilable=true with zero recursion blockers: %+v", rep)
	}
	if !slices.Contains(rep.DesugaredLists, "bool_pri") {
		t.Fatalf("expected bool_pri in desugaredLists")
	}
	foundSimpleExpr := false
	for _, lp := range rep.LoweredPrecRules {
		if lp.Rule == "simple_expr" {
			foundSimpleExpr = true
		}
	}
	if !foundSimpleExpr {
		t.Fatalf("expected simple_expr in loweredPrecRules")
	}
	foundJoinSCC := false
	for _, scc := range rep.LoweredSCCs {
		if slices.Contains(scc.Rules, "joined_table") && slices.Contains(scc.Rules, "table_reference") {
			foundJoinSCC = true
		}
	}
	if !foundJoinSCC {
		t.Fatalf("expected joined_table + table_reference in loweredSCCs")
	}

	// 2. Byte-for-byte regeneration determinism against committed artifacts.
	lexOut := filepath.Join(tmpDir, "lex_gen.go")
	lexCmd := exec.Command("go", "run", "./tools/gen-mysql84-prosaproof",
		"-lex-h", lexPath,
		"-verify-sha256", pinnedLexHSHA256,
		"-out", lexOut,
		"-package", "prosaproof",
	)
	lexCmd.Dir = rootDir
	lexCmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := lexCmd.CombinedOutput(); err != nil {
		t.Fatalf("gen-mysql84-prosaproof failed: %v\n%s", err, out)
	}

	sliceProsa := filepath.Join(tmpDir, "mysql84_proof_gen.prosa")
	sliceBindings := filepath.Join(tmpDir, "mysql84_proof.bindings.json")
	sliceReportPath := filepath.Join(tmpDir, "mysql84_proof_report.json")
	sliceEntry := filepath.Join(tmpDir, "mysql84_proof_entry.prosa")
	sliceGo := filepath.Join(tmpDir, "mysql84_proof_gen.go")

	entrySrc, err := os.ReadFile("mysql84_proof_entry.prosa")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sliceEntry, entrySrc, 0o600); err != nil {
		t.Fatal(err)
	}

	yaccCmd := exec.Command("sh", prosaSh, "yacc2prosa",
		"-in", yaccPath,
		"-verify-sha256", pinnedYaccSHA256,
		"-select-manifest", "select_manifest.json",
		"-choice-policy", "longest",
		"-report-detail", "full",
		"-report", sliceReportPath,
		"-out", sliceProsa,
		"-bindings-out", sliceBindings,
	)
	yaccCmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := yaccCmd.CombinedOutput(); err != nil {
		t.Fatalf("slice yacc2prosa failed: %v\n%s", err, out)
	}

	// Verify 100% production/alternative accounting and residual diagnostics on
	// the selected 8-root manifest slice (keeping the report strictly temporary).
	sliceReportBytes, err := os.ReadFile(sliceReportPath)
	if err != nil {
		t.Fatal(err)
	}
	var sliceRep struct {
		TotalProductions      int      `json:"totalProductions"`
		TotalAlternatives     int      `json:"totalAlternatives"`
		Compilable            bool     `json:"compilable"`
		NonListLeftRecursive  []string `json:"nonListLeftRecursive"`
		IndirectLeftRecursive []string `json:"indirectLeftRecursive"`
		ManifestCounts        *struct {
			RetainedProductions  int `json:"retainedProductions"`
			ExcludedProductions  int `json:"excludedProductions"`
			RetainedAlternatives int `json:"retainedAlternatives"`
			ExcludedAlternatives int `json:"excludedAlternatives"`
		} `json:"manifestCounts"`
		RetainedRules       []json.RawMessage `json:"retainedRules"`
		ExcludedRules       []json.RawMessage `json:"excludedRules"`
		UnfactoredNonOpPrec []struct {
			Rule string `json:"rule"`
			Prec string `json:"prec"`
		} `json:"unfactoredNonOpPrec"`
	}
	if err := json.Unmarshal(sliceReportBytes, &sliceRep); err != nil {
		t.Fatal(err)
	}
	if sliceRep.TotalProductions != 945 || sliceRep.TotalAlternatives != 3125 || !sliceRep.Compilable {
		t.Fatalf("unexpected selected slice totals: prods=%d alts=%d compilable=%v", sliceRep.TotalProductions, sliceRep.TotalAlternatives, sliceRep.Compilable)
	}
	if sliceRep.ManifestCounts == nil {
		t.Fatalf("selected slice report missing manifestCounts")
	}
	mc := sliceRep.ManifestCounts
	if mc.RetainedProductions != 386 || mc.ExcludedProductions != 559 || mc.RetainedProductions+mc.ExcludedProductions != 945 {
		t.Fatalf("unexpected selected production accounting: %+v", mc)
	}
	if mc.RetainedAlternatives != 1636 || mc.ExcludedAlternatives != 1489 || mc.RetainedAlternatives+mc.ExcludedAlternatives != 3125 {
		t.Fatalf("unexpected selected alternative accounting: %+v", mc)
	}
	if len(sliceRep.RetainedRules) != mc.RetainedProductions || len(sliceRep.ExcludedRules) != mc.ExcludedProductions {
		t.Fatalf("detailed rule lists (%d retained, %d excluded) do not match manifestCounts (%+v)", len(sliceRep.RetainedRules), len(sliceRep.ExcludedRules), mc)
	}
	if len(sliceRep.UnfactoredNonOpPrec) != 27 {
		t.Fatalf("expected 27 residual unfactoredNonOpPrec entries on selected slice, got %d", len(sliceRep.UnfactoredNonOpPrec))
	}

	genCmd := exec.Command("sh", prosaSh, "generate-go",
		"-in", sliceEntry,
		"-select", "MySQL84Stmt",
		"-out", sliceGo,
		"-package", "prosaproof",
		"-bindings", sliceBindings,
		"-choice-policy", "longest",
	)
	genCmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("generate-go failed: %v\n%s", err, out)
	}

	for _, pair := range [][2]string{
		{"lex_gen.go", lexOut},
		{"mysql84_proof_gen.prosa", sliceProsa},
		{"mysql84_proof.bindings.json", sliceBindings},
		{"mysql84_proof_gen.go", sliceGo},
	} {
		want, err := os.ReadFile(pair[0])
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(want, got) {
			t.Fatalf("%s differs from regenerated output; run tools/generate-mysql84-prosaproof.sh", pair[0])
		}
	}
}
