package prosaproof

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	p "github.com/xiam/leafkit/parser"
)

type oracleCorpusFile struct {
	Schema        string             `json:"schema"`
	PostgreSQLTag string             `json:"postgresqlTag"`
	GramYSHA256   string             `json:"gramYSha256"`
	KWListSHA256  string             `json:"kwlistSha256"`
	Cases         []oracleCorpusCase `json:"cases"`
}

type oracleCorpusCase struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Root     string `json:"root"`
	SQL      string `json:"sql"`
	Expected string `json:"expected"`
	Grouping string `json:"grouping"`
}

func TestPG18OracleCorpus(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "pg18_oracle_corpus.json"))
	if err != nil {
		t.Fatal(err)
	}
	var corpus oracleCorpusFile
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatal(err)
	}
	if len(corpus.Cases) < 95 {
		t.Fatalf("expected full shared mandatory oracle corpus (>= 95 cases), got %d", len(corpus.Cases))
	}

	rawprobePath := os.Getenv("PROSA_PG18_RAWPROBE")
	if rawprobePath != "" {
		abs, err := filepath.Abs(rawprobePath)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(abs); err != nil {
			t.Fatalf("PROSA_PG18_RAWPROBE %q not accessible: %v", abs, err)
		}
		rawprobePath = abs
	}

	counts := map[Outcome]int{}
	for _, tc := range corpus.Cases {
		res := Parse(tc.SQL)
		if res.Outcome == OutcomeLimit {
			counts[OutcomeLimit]++
			t.Fatalf("%s: unexpected OutcomeLimit on %q: %v", tc.ID, tc.SQL, res.Err)
		}

		var rawOut string
		var rawOK bool
		if rawprobePath != "" {
			rawOut, rawOK = runRawprobe(rawprobePath, tc.SQL)
		}

		switch tc.Expected {
		case "accept":
			if res.Outcome != OutcomeAccepted || res.Root == nil || len(res.Diagnostics) != 0 || res.RecoveryNodes != 0 {
				t.Fatalf("%s: expected clean accept for %q, got outcome=%s diags=%d recovery=%d err=%v",
					tc.ID, tc.SQL, res.Outcome, len(res.Diagnostics), res.RecoveryNodes, res.Err)
			}
			counts[OutcomeAccepted]++

			gotCST, err := foldCST(res.Root, tc.SQL, tc.Category, tc.Root)
			if err != nil {
				t.Fatalf("%s: foldCST(%q) failed: %v", tc.ID, tc.SQL, err)
			}
			if gotCST != tc.Grouping {
				counts[OutcomeMismatch]++
				t.Fatalf("%s: CST grouping mismatch for %q:\n  got:  %s\n  want: %s", tc.ID, tc.SQL, gotCST, tc.Grouping)
			}
			if rawprobePath != "" {
				if !rawOK {
					t.Fatalf("%s: pinned rawprobe unexpectedly rejected %q: %s", tc.ID, tc.SQL, rawOut)
				}
				gotRaw, err := foldRawprobe(rawOut, tc.Category)
				if err != nil {
					t.Fatalf("%s: foldRawprobe(%q) failed: %v\nraw=%s", tc.ID, tc.SQL, err, rawOut)
				}
				if tc.Category == "dml-ddl-txn" {
					gotDMLCST, err := foldDMLDDLTxnCST(res.Root, tc.SQL)
					if err != nil {
						t.Fatalf("%s: foldDMLDDLTxnCST(%q) failed: %v", tc.ID, tc.SQL, err)
					}
					if gotDMLCST != gotRaw {
						counts[OutcomeMismatch]++
						t.Fatalf("%s: CST vs rawprobe dml-ddl-txn role divergence for %q:\n  cst:      %s\n  rawprobe: %s",
							tc.ID, tc.SQL, gotDMLCST, gotRaw)
					}
				} else if stripParen(gotCST) != gotRaw {
					counts[OutcomeMismatch]++
					t.Fatalf("%s: CST vs rawprobe grouping divergence for %q:\n  cst:      %s\n  rawprobe: %s",
						tc.ID, tc.SQL, stripParen(gotCST), gotRaw)
				}
				if tc.Category != "dml-ddl-txn" && tc.Category != "update-prec" && tc.Category != "join" && tc.Category != "set-op" {
					gotCSTLoc, err := foldCSTLoc(res.Root, tc.SQL, tc.Category, tc.Root, true)
					if err != nil {
						t.Fatalf("%s: foldCSTLoc(%q) failed: %v", tc.ID, tc.SQL, err)
					}
					gotRawLoc, err := foldRawprobeLoc(rawOut, tc.Category, true)
					if err != nil {
						t.Fatalf("%s: foldRawprobeLoc(%q) failed: %v", tc.ID, tc.SQL, err)
					}
					if stripParen(gotCSTLoc) != gotRawLoc {
						counts[OutcomeMismatch]++
						t.Fatalf("%s: CST vs rawprobe operator-path location divergence for %q:\n  cst:      %s\n  rawprobe: %s",
							tc.ID, tc.SQL, stripParen(gotCSTLoc), gotRawLoc)
					}
				}
				if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
					counts[OutcomeMismatch]++
					t.Fatalf("%s: CST vs rawprobe start-offset divergence for %q: %v", tc.ID, tc.SQL, err)
				}
			} else if tc.Category == "dml-ddl-txn" {
				if _, err := foldDMLDDLTxnCST(res.Root, tc.SQL); err != nil {
					t.Fatalf("%s: foldDMLDDLTxnCST(%q) failed: %v", tc.ID, tc.SQL, err)
				}
			}

		case "reject":
			if res.Outcome != OutcomeRejected {
				counts[OutcomeMismatch]++
				t.Fatalf("%s: expected reject for %q, got outcome=%s", tc.ID, tc.SQL, res.Outcome)
			}
			counts[OutcomeRejected]++
			if rawprobePath != "" {
				if rawOK {
					t.Fatalf("%s: pinned rawprobe unexpectedly accepted reject case %q: %s", tc.ID, tc.SQL, rawOut)
				}
				if !strings.HasPrefix(rawOut, "42601 ") || !strings.Contains(rawOut, "syntax error") {
					t.Fatalf("%s: expected rawprobe SQLSTATE 42601 syntax error for %q, got: %s", tc.ID, tc.SQL, rawOut)
				}
			}

		case "out-of-slice":
			// The committed shared oracle corpus fixture stays byte-identical to
			// pinned Prosa (where these 3 queries were out-of-slice under the
			// earlier 7-root pruned slice). Under the full unpruned stmtmulti
			// grammar they must now parse cleanly and match rawprobe.
			if res.Outcome != OutcomeAccepted || res.Root == nil || len(res.Diagnostics) != 0 || res.RecoveryNodes != 0 {
				counts[OutcomeMismatch]++
				t.Fatalf("%s: expected full stmtmulti accept for formerly out-of-slice %q, got outcome=%s diags=%d recovery=%d err=%v",
					tc.ID, tc.SQL, res.Outcome, len(res.Diagnostics), res.RecoveryNodes, res.Err)
			}
			counts[OutcomeAccepted]++
			if rawprobePath != "" {
				if !rawOK {
					t.Fatalf("%s: pinned rawprobe unexpectedly rejected %q: %s", tc.ID, tc.SQL, rawOut)
				}
				if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
					counts[OutcomeMismatch]++
					t.Fatalf("%s: CST vs rawprobe start-offset divergence for %q: %v", tc.ID, tc.SQL, err)
				}
			}

		case "action-only":
			if res.Outcome != OutcomeAccepted || res.Root == nil || len(res.Diagnostics) != 0 || res.RecoveryNodes != 0 {
				counts[OutcomeMismatch]++
				t.Fatalf("%s: expected grammar-valid accept for action-only case %q, got outcome=%s err=%v",
					tc.ID, tc.SQL, res.Outcome, res.Err)
			}
			counts[OutcomeActionOnly]++
			if rawprobePath != "" {
				if rawOK {
					t.Fatalf("%s: pinned rawprobe unexpectedly accepted action-only C-rejected query %q", tc.ID, tc.SQL)
				}
				if !strings.HasPrefix(rawOut, "42601 ") || strings.Contains(rawOut, "syntax error") {
					t.Fatalf("%s: expected non-syntax C-action 42601 error from rawprobe for %q, got: %s", tc.ID, tc.SQL, rawOut)
				}
			}

		default:
			t.Fatalf("%s: unknown expected outcome %q", tc.ID, tc.Expected)
		}
	}

	if counts[OutcomeAccepted] == 0 || counts[OutcomeRejected] == 0 || counts[OutcomeActionOnly] == 0 {
		t.Fatalf("incomplete outcome bucket coverage: %+v", counts)
	}
	if counts[OutcomeOutOfSlice] != 0 {
		t.Fatalf("unexpected out-of-slice outcomes under full stmtmulti: %+v", counts)
	}
	if counts[OutcomeMismatch] != 0 || counts[OutcomeLimit] != 0 {
		t.Fatalf("unexpected mismatches or limits: %+v", counts)
	}
	t.Logf("verified %d/%d corpus cases (rawprobe=%v): %+v", len(corpus.Cases), len(corpus.Cases), rawprobePath != "", counts)
}

func TestLexicalBindingRolesAndRawprobe(t *testing.T) {
	rawprobePath := os.Getenv("PROSA_PG18_RAWPROBE")

	t.Run("custom-multi-char-op", func(t *testing.T) {
		query := "SELECT 1 @> 2"
		res := Parse(query)
		if res.Outcome != OutcomeAccepted || res.Root == nil {
			t.Fatalf("Parse(%q) = %s (err=%v), want accepted", query, res.Outcome, res.Err)
		}
		got, err := foldCST(res.Root, query, "expr", "SelectStmt")
		if err != nil {
			t.Fatalf("foldCST(%q): %v", query, err)
		}
		if got != "Op(@>)(1, 2)" {
			t.Fatalf("foldCST(%q) = %q, want %q", query, got, "Op(@>)(1, 2)")
		}
		if rawprobePath != "" {
			rawOut, ok := runRawprobe(rawprobePath, query)
			if !ok {
				t.Fatalf("rawprobe rejected %q: %s", query, rawOut)
			}
			gotRaw, err := foldRawprobe(rawOut, "expr")
			if err != nil {
				t.Fatalf("foldRawprobe(%q): %v", query, err)
			}
			if gotRaw != got {
				t.Fatalf("CST vs rawprobe mismatch for %q: cst=%s raw=%s", query, got, gotRaw)
			}
			gotCSTLoc, err := foldCSTLoc(res.Root, query, "expr", "SelectStmt", true)
			if err != nil {
				t.Fatalf("foldCSTLoc(%q): %v", query, err)
			}
			gotRawLoc, err := foldRawprobeLoc(rawOut, "expr", true)
			if err != nil {
				t.Fatalf("foldRawprobeLoc(%q): %v", query, err)
			}
			if gotCSTLoc != gotRawLoc {
				t.Fatalf("CST vs rawprobe operator-location mismatch for %q: cst=%s raw=%s", query, gotCSTLoc, gotRawLoc)
			}
			if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
				t.Fatalf("verifyRawprobeLocations(%q): %v", query, err)
			}
		}
	})

	for _, tc := range []struct {
		name      string
		sql       string
		wantAlias string
		wantSpan  [2]int
		rawVal    string
	}{
		{"hex-literal-unaliased", "SELECT 0x10", "", [2]int{7, 11}, "16"},
		{"underscore-literal-unaliased", "SELECT 1_000", "", [2]int{7, 12}, "1000"},
		{"space-alias-control", "SELECT 1 abc", "abc", [2]int{7, 8}, "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := Parse(tc.sql)
			if res.Outcome != OutcomeAccepted || res.Root == nil {
				t.Fatalf("Parse(%q) = %s (err=%v), want accepted", tc.sql, res.Outcome, res.Err)
			}
			te := firstNode(res.Root, "target_el")
			if te == nil {
				t.Fatalf("Parse(%q): missing target_el", tc.sql)
			}
			ac := firstNode(te, "AexprConst")
			if ac == nil || ac.env.Span.Start != tc.wantSpan[0] || ac.env.Span.End != tc.wantSpan[1] {
				t.Fatalf("Parse(%q): AexprConst = %+v, want span %v", tc.sql, ac, tc.wantSpan)
			}
			gotAlias := ""
			if cl := firstNode(te, "ColLabel"); cl != nil {
				gotAlias = strings.ToLower(spanStr(cl, tc.sql))
			} else if bc := firstNode(te, "BareColLabel"); bc != nil {
				gotAlias = strings.ToLower(spanStr(bc, tc.sql))
			}
			if gotAlias != tc.wantAlias {
				t.Fatalf("Parse(%q) alias = %q, want %q", tc.sql, gotAlias, tc.wantAlias)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, tc.sql)
				if !ok {
					t.Fatalf("rawprobe rejected %q: %s", tc.sql, rawOut)
				}
				wantName := ":name <>"
				if tc.wantAlias != "" {
					wantName = ":name " + tc.wantAlias
				}
				if !strings.Contains(rawOut, wantName) || !strings.Contains(rawOut, ":val "+tc.rawVal+" ") {
					t.Fatalf("rawprobe(%q) missing %q or :val %s: %s", tc.sql, wantName, tc.rawVal, rawOut)
				}
				if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
					t.Fatalf("verifyRawprobeLocations(%q): %v", tc.sql, err)
				}
			}
		})
	}

	for _, bad := range []string{"SELECT 1abc", "SELECT $1abc"} {
		t.Run("reject-"+bad, func(t *testing.T) {
			if res := Parse(bad); res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q) = %s, want rejected", bad, res.Outcome)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, bad)
				if ok || !strings.HasPrefix(rawOut, "42601 ") {
					t.Fatalf("rawprobe(%q) = ok:%v %q, want 42601 rejection", bad, ok, rawOut)
				}
			}
		})
	}

	// Operator trailing-sign (^-, %-) vs spaced controls and 63/64-byte limits.
	op63 := strings.Repeat("@", 63)
	op64 := strings.Repeat("@", 64)
	for _, tc := range []struct {
		name     string
		sql      string
		wantFold string
	}{
		{"caret-minus-op", "SELECT 2^-3", "Op@8(^-)(2, 3)"},
		{"percent-minus-op", "SELECT 4%-2", "Op@8(%-)(4, 2)"},
		{"caret-minus-spaced", "SELECT 2 ^ -3", "Exp@9(2, Prefix@11(-, 3))"},
		{"percent-minus-spaced", "SELECT 4 % -2", "Op@9(%)(4, Prefix@11(-, 2))"},
		{"op-63-bytes", "SELECT 1 " + op63 + " 2", "Op@9(" + op63 + ")(1, 2)"},
		{"unicode-spaced-ampersand", `SELECT U & "foo"`, "Op@9(&)(U, \"foo\")"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := Parse(tc.sql)
			if res.Outcome != OutcomeAccepted || res.Root == nil {
				t.Fatalf("Parse(%q) = %s (err=%v), want accepted", tc.sql, res.Outcome, res.Err)
			}
			gotLoc, err := foldCSTLoc(res.Root, tc.sql, "expr", "SelectStmt", true)
			if err != nil {
				t.Fatalf("foldCSTLoc(%q): %v", tc.sql, err)
			}
			if gotLoc != tc.wantFold {
				t.Fatalf("foldCSTLoc(%q) = %q, want %q", tc.sql, gotLoc, tc.wantFold)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, tc.sql)
				if !ok {
					t.Fatalf("rawprobe rejected %q: %s", tc.sql, rawOut)
				}
				if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
					t.Fatalf("verifyRawprobeLocations(%q): %v", tc.sql, err)
				}
			}
		})
	}
	t.Run("op-64-bytes-rejected", func(t *testing.T) {
		q := "SELECT 1 " + op64 + " 2"
		if res := Parse(q); res.Outcome != OutcomeRejected {
			t.Fatalf("Parse(64-byte op) = %s, want rejected", res.Outcome)
		}
		if rawprobePath != "" {
			rawOut, ok := runRawprobe(rawprobePath, q)
			if ok || !strings.HasPrefix(rawOut, "42601 ") {
				t.Fatalf("rawprobe(64-byte op) = ok:%v %q, want 42601 rejection", ok, rawOut)
			}
		}
	})

	// Unicode-prefixed identifier/string roles (single columnref/AexprConst at byte 7,
	// never binary Op(&)) plus ASCII-only keyword lookup controls.
	for _, tc := range []struct {
		name     string
		sql      string
		wantNode string
		wantSpan [2]int
		rawSub   string
	}{
		{"uident-role", `SELECT U&"foo"`, "columnref", [2]int{7, 14}, `{COLUMNREF :fields ("foo") :location 7}`},
		{"uident-default-escape", `SELECT U&"d\0061t"`, "columnref", [2]int{7, 18}, `{COLUMNREF :fields ("dat") :location 7}`},
		{"usconst-role", "SELECT U&'foo'", "AexprConst", [2]int{7, 14}, `{A_CONST :val "foo" :location 7}`},
		{"usconst-default-escape", `SELECT U&'d\0061t'`, "AexprConst", [2]int{7, 18}, `{A_CONST :val "dat" :location 7}`},
		{"usconst-uescape-role", "SELECT U&'d!0061t' UESCAPE '!'", "AexprConst", [2]int{7, 30}, `{A_CONST :val "dat" :location 7}`},
		{"usconst-uescape-estring-role", `SELECT U&'!0061' UESCAPE E'\041'`, "AexprConst", [2]int{7, 32}, `{A_CONST :val "a" :location 7}`},
		{"esconst-role", `SELECT E'a\'b'`, "AexprConst", [2]int{7, 14}, `{A_CONST :val "a'b" :location 7}`},
		{"esconst-unicode-role", `SELECT E'\u0061'`, "AexprConst", [2]int{7, 16}, `{A_CONST :val "a" :location 7}`},
		{"esconst-hex-fallback-x", `SELECT E'\x'`, "AexprConst", [2]int{7, 12}, `{A_CONST :val "x" :location 7}`},
		{"esconst-hex-utf8-multibyte", `SELECT E'\xC3\xA9'`, "AexprConst", [2]int{7, 18}, `{A_CONST :val "é" :location 7}`},
		{"kelvin-ident-not-check", "SELECT chec\u212a", "columnref", [2]int{7, 7 + len("chec\u212a")}, `{COLUMNREF :fields ("chec` + "\u212a" + `") :location 7}`},
		{"utf8-combining-mark-ident", "SELECT a\u0301", "columnref", [2]int{7, 7 + len("a\u0301")}, `{COLUMNREF :fields ("a` + "\u0301" + `") :location 7}`},
		{"utf8-symbol-ident", "SELECT a\u2603b", "columnref", [2]int{7, 7 + len("a\u2603b")}, `{COLUMNREF :fields ("a` + "\u2603b" + `") :location 7}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := Parse(tc.sql)
			if res.Outcome != OutcomeAccepted || res.Root == nil {
				t.Fatalf("Parse(%q) = %s (err=%v), want accepted", tc.sql, res.Outcome, res.Err)
			}
			n := firstNode(res.Root, tc.wantNode)
			if n == nil || n.env.Span.Start != tc.wantSpan[0] || n.env.Span.End != tc.wantSpan[1] {
				t.Fatalf("Parse(%q): missing %s at %v (got %+v)", tc.sql, tc.wantNode, tc.wantSpan, n)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, tc.sql)
				if !ok || !strings.Contains(rawOut, tc.rawSub) {
					t.Fatalf("rawprobe(%q) = ok:%v %q, want %q", tc.sql, ok, rawOut, tc.rawSub)
				}
				if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
					t.Fatalf("verifyRawprobeLocations(%q): %v", tc.sql, err)
				}
			}
		})
	}

	// Malformed quoted escapes and Unicode-folded keyword rejections vs ASCII control.
	for _, tc := range []struct {
		name     string
		sql      string
		rawState string
	}{
		{"bad-usconst-escape", `SELECT U&'bad\x'`, "42601 "},
		{"bad-uident-escape", `SELECT U&"bad\x"`, "42601 "},
		{"bad-usconst-custom-escape", `SELECT U&'bad!x' UESCAPE '!'`, "42601 "},
		{"bad-multibyte-uescape", "SELECT U&'aé0062' UESCAPE 'é'", "42601 "},
		{"bad-usconst-uescape-vtab", `SELECT U&'!0061' UESCAPE E'\v'`, "42601 "},
		{"bad-uident-uescape-vtab", `SELECT U&"!0061" UESCAPE E'\v'`, "42601 "},
		{"bad-usconst-uescape-vtab-octal", `SELECT U&'!0061' UESCAPE E'\013'`, "42601 "},
		{"bad-esconst-unicode", `SELECT E'\uZZZZ'`, "22025 "},
		{"bad-esconst-octal-wrap-nul", `SELECT E'\400'`, "22021 "},
		{"bad-esconst-invalid-utf8-hex", `SELECT E'\xFF'`, "22021 "},
		{"kelvin-not-check-keyword", "CREATE TABLE t (x int CHEC\u212a (x > 0))", "42601 "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if res := Parse(tc.sql); res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q) = %s, want rejected", tc.sql, res.Outcome)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, tc.sql)
				if ok || !strings.HasPrefix(rawOut, tc.rawState) {
					t.Fatalf("rawprobe(%q) = ok:%v %q, want SQLSTATE %s", tc.sql, ok, rawOut, tc.rawState)
				}
			}
		})
	}
	t.Run("mixed-case-ascii-check-control", func(t *testing.T) {
		q := "CREATE TABLE t (x int ChEcK (x > 0))"
		res := Parse(q)
		if res.Outcome != OutcomeAccepted {
			t.Fatalf("Parse(%q) = %s (err=%v), want accepted", q, res.Outcome, res.Err)
		}
		if rawprobePath != "" {
			rawOut, ok := runRawprobe(rawprobePath, q)
			if !ok {
				t.Fatalf("rawprobe rejected %q: %s", q, rawOut)
			}
			gotCST, err := foldDMLDDLTxnCST(res.Root, q)
			if err != nil {
				t.Fatalf("foldDMLDDLTxnCST(%q): %v", q, err)
			}
			gotRaw, err := foldRawprobe(rawOut, "dml-ddl-txn")
			if err != nil {
				t.Fatalf("foldRawprobe(%q): %v", q, err)
			}
			if gotCST != gotRaw {
				t.Fatalf("CHECK role fold mismatch for %q:\n  cst: %s\n  raw: %s", q, gotCST, gotRaw)
			}
			if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
				t.Fatalf("verifyRawprobeLocations(%q): %v", q, err)
			}
		}
	})

	// Int32 token-class boundary in array bounds (Iconst-restricted) vs ordinary exprs.
	for _, tc := range []struct {
		name       string
		sql        string
		wantAccept bool
	}{
		{"array-bound-int32-max", "SELECT 1::int[2147483647]", true},
		{"array-bound-int32-overflow", "SELECT 1::int[2147483648]", false},
		{"array-bound-hex-int32-max", "SELECT 1::int[0x7fffffff]", true},
		{"array-bound-hex-int32-overflow", "SELECT 1::int[0x80000000]", false},
		{"expr-large-dec-fconst", "SELECT 2147483648", true},
		{"expr-large-hex-fconst", "SELECT 0x80000000", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := Parse(tc.sql)
			if tc.wantAccept && res.Outcome != OutcomeAccepted {
				t.Fatalf("Parse(%q) = %s (err=%v), want accepted", tc.sql, res.Outcome, res.Err)
			}
			if !tc.wantAccept && res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q) = %s, want rejected", tc.sql, res.Outcome)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, tc.sql)
				if tc.wantAccept && !ok {
					t.Fatalf("rawprobe rejected %q: %s", tc.sql, rawOut)
				}
				if !tc.wantAccept && (ok || !strings.HasPrefix(rawOut, "42601 ")) {
					t.Fatalf("rawprobe(%q) = ok:%v %q, want 42601 rejection", tc.sql, ok, rawOut)
				}
				if tc.wantAccept {
					if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
						t.Fatalf("verifyRawprobeLocations(%q): %v", tc.sql, err)
					}
				}
			}
		})
	}

	for _, tc := range []struct {
		name      string
		sql       string
		tokenKind string
		wantStart int
		wantEnd   int
		rawVal    string
	}{
		{"bit-constant", "SELECT B'101'", "BCONST", 7, 13, "b101"},
		{"hex-constant", "SELECT X'ff'", "XCONST", 7, 12, "xff"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := Parse(tc.sql)
			if res.Outcome != OutcomeAccepted || res.Root == nil {
				t.Fatalf("Parse(%q) = %s (err=%v), want accepted", tc.sql, res.Outcome, res.Err)
			}
			ac := firstNode(res.Root, "AexprConst")
			if ac == nil {
				t.Fatalf("Parse(%q): missing AexprConst node", tc.sql)
			}
			if ac.env.Span.Start != tc.wantStart || ac.env.Span.End != tc.wantEnd {
				t.Fatalf("AexprConst span = [%d,%d), want [%d,%d)", ac.env.Span.Start, ac.env.Span.End, tc.wantStart, tc.wantEnd)
			}
			if !hasTokenKind(ac, tc.tokenKind) {
				t.Fatalf("AexprConst in %q missing direct %s token; tokens=%+v children=%d", tc.sql, tc.tokenKind, ac.tokens, len(ac.children))
			}
			if firstNode(ac, "ConstTypename") != nil || firstNode(ac, "Sconst") != nil {
				t.Fatalf("Parse(%q) misclassified %s through ConstTypename+Sconst", tc.sql, tc.tokenKind)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, tc.sql)
				if !ok {
					t.Fatalf("rawprobe rejected %q: %s", tc.sql, rawOut)
				}
				if !strings.Contains(rawOut, ":val "+tc.rawVal+" ") {
					t.Fatalf("rawprobe output for %q missing :val %s: %s", tc.sql, tc.rawVal, rawOut)
				}
				if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
					t.Fatalf("verifyRawprobeLocations(%q): %v", tc.sql, err)
				}
			}
		})
	}
}

func TestRoleAndLocationMismatchDetected(t *testing.T) {
	cloneNode := func(n *Node) *Node {
		var rec func(*Node) *Node
		rec = func(cur *Node) *Node {
			if cur == nil {
				return nil
			}
			cp := &Node{
				env:      cur.env,
				tokens:   append([]p.Token(nil), cur.tokens...),
				children: make([]*Node, len(cur.children)),
			}
			for i, c := range cur.children {
				cp.children[i] = rec(c)
			}
			return cp
		}
		return rec(n)
	}

	t.Run("insert-shifted-relation-location-keeps-leaf-starts", func(t *testing.T) {
		query := "INSERT INTO t (a, b) VALUES (1, 'ok')"
		rawOut := `({RAWSTMT :stmt {INSERTSTMT :relation {RANGEVAR :catalogname <> :schemaname <> :relname t :inh true :relpersistence p :alias <> :location 12} :cols ({RESTARGET :name a :indirection <> :val <> :location 15} {RESTARGET :name b :indirection <> :val <> :location 18}) :selectStmt {SELECTSTMT :distinctClause <> :intoClause <> :targetList <> :fromClause <> :whereClause <> :groupClause <> :groupDistinct false :havingClause <> :windowClause <> :valuesLists (({A_CONST :val 1 :location 29} {A_CONST :val "ok" :location 32})) :sortClause <> :limitOffset <> :limitCount <> :limitOption 0 :lockingClause <> :withClause <> :op 0 :all false :larg <> :rarg <>} :onConflictClause <> :returningClause <> :withClause <> :override 0} :stmt_location 0 :stmt_len 0})`
		res := Parse(query)
		if res.Outcome != OutcomeAccepted {
			t.Fatalf("Parse(%q) failed: %v", query, res.Err)
		}
		if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
			t.Fatalf("baseline verifyRawprobeLocations failed: %v", err)
		}
		baseCST, err := foldDMLDDLTxnCST(res.Root, query)
		if err != nil {
			t.Fatalf("baseline foldDMLDDLTxnCST failed: %v", err)
		}
		baseRaw, err := foldRawprobe(rawOut, "dml-ddl-txn")
		if err != nil {
			t.Fatalf("baseline foldRawprobe failed: %v", err)
		}
		if baseCST != baseRaw {
			t.Fatalf("baseline role fold mismatch:\n  cst: %s\n  raw: %s", baseCST, baseRaw)
		}

		// Mutate only the relation role node spans (leaving InsertStmt root and
		// every leaf token span unchanged, including token 't' at byte 12).
		mutated := cloneNode(res.Root)
		for _, kind := range []string{"insert_target", "qualified_name"} {
			if n := firstNode(mutated, kind); n != nil {
				n.env.Span.Start = 15
				n.env.Span.End = 16
			}
		}
		if err := verifyRawprobeLocations(mutated, rawOut); err == nil {
			t.Fatal("verifyRawprobeLocations failed to detect shifted RANGEVAR role span")
		}
		mutCST, err := foldDMLDDLTxnCST(mutated, query)
		if err == nil && mutCST == baseRaw {
			t.Fatalf("foldDMLDDLTxnCST failed to detect shifted relation role: %s", mutCST)
		}
	})

	t.Run("insert-swapped-column-roles-keeps-root-and-starts", func(t *testing.T) {
		query := "INSERT INTO t (a, b) VALUES (1, 'ok')"
		rawOut := `({RAWSTMT :stmt {INSERTSTMT :relation {RANGEVAR :catalogname <> :schemaname <> :relname t :inh true :relpersistence p :alias <> :location 12} :cols ({RESTARGET :name a :indirection <> :val <> :location 15} {RESTARGET :name b :indirection <> :val <> :location 18}) :selectStmt {SELECTSTMT :distinctClause <> :intoClause <> :targetList <> :fromClause <> :whereClause <> :groupClause <> :groupDistinct false :havingClause <> :windowClause <> :valuesLists (({A_CONST :val 1 :location 29} {A_CONST :val "ok" :location 32})) :sortClause <> :limitOffset <> :limitCount <> :limitOption 0 :lockingClause <> :withClause <> :op 0 :all false :larg <> :rarg <>} :onConflictClause <> :returningClause <> :withClause <> :override 0} :stmt_location 0 :stmt_len 0})`
		res := Parse(query)
		if res.Outcome != OutcomeAccepted {
			t.Fatalf("Parse(%q) failed: %v", query, res.Err)
		}
		baseRaw, err := foldRawprobe(rawOut, "dml-ddl-txn")
		if err != nil {
			t.Fatal(err)
		}
		mutated := cloneNode(res.Root)
		cols := allNodes(mutated, "insert_column_item")
		if len(cols) != 2 {
			t.Fatalf("expected 2 insert_column_item nodes, got %d", len(cols))
		}
		cols[0].env.Span, cols[1].env.Span = cols[1].env.Span, cols[0].env.Span
		mutCST, err := foldDMLDDLTxnCST(mutated, query)
		if err == nil && mutCST == baseRaw {
			t.Fatalf("foldDMLDDLTxnCST failed to detect swapped column roles: %s", mutCST)
		}
	})

	t.Run("transaction-command-mismatch-keeps-root", func(t *testing.T) {
		rawBegin := `({RAWSTMT :stmt {TRANSACTIONSTMT :kind 0 :options <> :savepoint_name <> :gid <> :chain false :location -1} :stmt_location 0 :stmt_len 0})`
		res := Parse("BEGIN")
		if res.Outcome != OutcomeAccepted {
			t.Fatalf("Parse(BEGIN) failed: %v", res.Err)
		}
		wantRaw, err := foldRawprobe(rawBegin, "dml-ddl-txn")
		if err != nil {
			t.Fatal(err)
		}
		mutated := cloneNode(res.Root)
		txn := firstNode(mutated, "TransactionStmtLegacy")
		if txn == nil || len(txn.tokens) == 0 {
			t.Fatal("missing TransactionStmtLegacy token")
		}
		txn.tokens[0].Kind = "COMMIT"
		mutCST, err := foldDMLDDLTxnCST(mutated, "BEGIN")
		if err != nil {
			t.Fatalf("foldDMLDDLTxnCST unexpected err: %v", err)
		}
		if mutCST == wantRaw {
			t.Fatalf("foldDMLDDLTxnCST failed to detect BEGIN->COMMIT command mismatch: %s", mutCST)
		}
	})
	t.Run("expr-swapped-distinct-operator-locations", func(t *testing.T) {
		query := "SELECT 1 * 2 + 3"
		rawValid := `({RAWSTMT :stmt {SELECTSTMT :distinctClause <> :intoClause <> :targetList ({RESTARGET :name <> :indirection <> :val {A_EXPR :name ("+") :lexpr {A_EXPR :name ("*") :lexpr {A_CONST :val 1 :location 7} :rexpr {A_CONST :val 2 :location 11} :rexpr_list_start 0 :rexpr_list_end 0 :location 9} :rexpr {A_CONST :val 3 :location 15} :rexpr_list_start 0 :rexpr_list_end 0 :location 13} :location 7}) :fromClause <> :whereClause <> :groupClause <> :groupDistinct false :havingClause <> :windowClause <> :valuesLists <> :sortClause <> :limitOffset <> :limitCount <> :limitOption 0 :lockingClause <> :withClause <> :op 0 :all false :larg <> :rarg <>} :stmt_location 0 :stmt_len 0})`
		// Swap only the * (9) and + (13) operator locations while keeping tree
		// structure and every leaf token start intact.
		rawSwapped := `({RAWSTMT :stmt {SELECTSTMT :distinctClause <> :intoClause <> :targetList ({RESTARGET :name <> :indirection <> :val {A_EXPR :name ("+") :lexpr {A_EXPR :name ("*") :lexpr {A_CONST :val 1 :location 7} :rexpr {A_CONST :val 2 :location 11} :rexpr_list_start 0 :rexpr_list_end 0 :location 13} :rexpr {A_CONST :val 3 :location 15} :rexpr_list_start 0 :rexpr_list_end 0 :location 9} :location 7}) :fromClause <> :whereClause <> :groupClause <> :groupDistinct false :havingClause <> :windowClause <> :valuesLists <> :sortClause <> :limitOffset <> :limitCount <> :limitOption 0 :lockingClause <> :withClause <> :op 0 :all false :larg <> :rarg <>} :stmt_location 0 :stmt_len 0})`
		res := Parse(query)
		if res.Outcome != OutcomeAccepted {
			t.Fatalf("Parse(%q) failed: %v", query, res.Err)
		}
		gotCSTLoc, err := foldCSTLoc(res.Root, query, "expr", "SelectStmt", true)
		if err != nil {
			t.Fatal(err)
		}
		gotValidLoc, err := foldRawprobeLoc(rawValid, "expr", true)
		if err != nil {
			t.Fatal(err)
		}
		if gotCSTLoc != gotValidLoc {
			t.Fatalf("baseline operator-path location mismatch: cst=%s raw=%s", gotCSTLoc, gotValidLoc)
		}
		gotSwappedLoc, err := foldRawprobeLoc(rawSwapped, "expr", true)
		if err != nil {
			t.Fatal(err)
		}
		if gotCSTLoc == gotSwappedLoc {
			t.Fatalf("failed to detect swapped * and + operator locations: %s", gotSwappedLoc)
		}
	})

	t.Run("expr-swapped-identical-operator-locations", func(t *testing.T) {
		query := "SELECT 1 + 2 + 3"
		rawValid := `({RAWSTMT :stmt {SELECTSTMT :distinctClause <> :intoClause <> :targetList ({RESTARGET :name <> :indirection <> :val {A_EXPR :name ("+") :lexpr {A_EXPR :name ("+") :lexpr {A_CONST :val 1 :location 7} :rexpr {A_CONST :val 2 :location 11} :rexpr_list_start 0 :rexpr_list_end 0 :location 9} :rexpr {A_CONST :val 3 :location 15} :rexpr_list_start 0 :rexpr_list_end 0 :location 13} :location 7}) :fromClause <> :whereClause <> :groupClause <> :groupDistinct false :havingClause <> :windowClause <> :valuesLists <> :sortClause <> :limitOffset <> :limitCount <> :limitOption 0 :lockingClause <> :withClause <> :op 0 :all false :larg <> :rarg <>} :stmt_location 0 :stmt_len 0})`
		// Swap inner '+' (9) and outer '+' (13) while keeping identical spelling,
		// identical tree shape, and all leaf token starts intact.
		rawSwapped := `({RAWSTMT :stmt {SELECTSTMT :distinctClause <> :intoClause <> :targetList ({RESTARGET :name <> :indirection <> :val {A_EXPR :name ("+") :lexpr {A_EXPR :name ("+") :lexpr {A_CONST :val 1 :location 7} :rexpr {A_CONST :val 2 :location 11} :rexpr_list_start 0 :rexpr_list_end 0 :location 13} :rexpr {A_CONST :val 3 :location 15} :rexpr_list_start 0 :rexpr_list_end 0 :location 9} :location 7}) :fromClause <> :whereClause <> :groupClause <> :groupDistinct false :havingClause <> :windowClause <> :valuesLists <> :sortClause <> :limitOffset <> :limitCount <> :limitOption 0 :lockingClause <> :withClause <> :op 0 :all false :larg <> :rarg <>} :stmt_location 0 :stmt_len 0})`
		res := Parse(query)
		if res.Outcome != OutcomeAccepted {
			t.Fatalf("Parse(%q) failed: %v", query, res.Err)
		}
		gotCSTLoc, err := foldCSTLoc(res.Root, query, "expr", "SelectStmt", true)
		if err != nil {
			t.Fatal(err)
		}
		gotValidLoc, err := foldRawprobeLoc(rawValid, "expr", true)
		if err != nil {
			t.Fatal(err)
		}
		if gotCSTLoc != gotValidLoc {
			t.Fatalf("baseline identical-op location mismatch: cst=%s raw=%s", gotCSTLoc, gotValidLoc)
		}
		gotSwappedLoc, err := foldRawprobeLoc(rawSwapped, "expr", true)
		if err != nil {
			t.Fatal(err)
		}
		if gotCSTLoc == gotSwappedLoc {
			t.Fatalf("failed to detect swapped identical '+' operator locations: %s", gotSwappedLoc)
		}
	})

	t.Run("create-table-constraint-kind-mismatch-same-offset", func(t *testing.T) {
		query := "CREATE TABLE items (id integer NOT NULL, label text, ts timestamp WITH TIME ZONE, ts2 timestamp WITHOUT TIME ZONE)"
		rawValid := `({RAWSTMT :stmt {CREATESTMT :relation {RANGEVAR :catalogname <> :schemaname <> :relname items :inh true :relpersistence p :alias <> :location 13} :tableElts ({COLUMNDEF :colname id :typeName {TYPENAME :names ("pg_catalog" "int4") :typeOid 0 :setof false :pct_type false :typmods <> :typemod -1 :arrayBounds <> :location 23} :compression <> :inhcount 0 :is_local true :is_not_null false :is_from_type false :storage <> :storage_name <> :raw_default <> :cooked_default <> :identity <> :identitySequence <> :generated <> :collClause <> :collOid 0 :constraints ({CONSTRAINT :contype 1 :conname <> :location 31}) :fdwoptions <> :location 20} {COLUMNDEF :colname label :typeName {TYPENAME :names ("text") :typeOid 0 :setof false :pct_type false :typmods <> :typemod -1 :arrayBounds <> :location 47} :constraints <> :location 41} {COLUMNDEF :colname ts :typeName {TYPENAME :names ("pg_catalog" "timestamptz") :typeOid 0 :setof false :pct_type false :typmods <> :typemod -1 :arrayBounds <> :location 56} :constraints <> :location 53} {COLUMNDEF :colname ts2 :typeName {TYPENAME :names ("pg_catalog" "timestamp") :typeOid 0 :setof false :pct_type false :typmods <> :typemod -1 :arrayBounds <> :location 86} :constraints <> :location 82}) :inhRelations <> :partbound <> :partspec <> :ofTypename <> :constraints <> :nnconstraints <> :options <> :oncommit 0 :tablespacename <> :accessMethod <> :if_not_exists false} :stmt_location 0 :stmt_len 0})`
		// Mutate only :contype 1 (CONSTR_NOTNULL) -> :contype 0 (CONSTR_NULL) at the
		// exact same byte offset 31.
		rawMutated := strings.Replace(rawValid, ":contype 1", ":contype 0", 1)
		res := Parse(query)
		if res.Outcome != OutcomeAccepted {
			t.Fatalf("Parse(%q) failed: %v", query, res.Err)
		}
		gotCST, err := foldDMLDDLTxnCST(res.Root, query)
		if err != nil {
			t.Fatal(err)
		}
		gotValid, err := foldRawprobe(rawValid, "dml-ddl-txn")
		if err != nil {
			t.Fatal(err)
		}
		if gotCST != gotValid {
			t.Fatalf("baseline CREATE TABLE role fold mismatch:\n  cst: %s\n  raw: %s", gotCST, gotValid)
		}
		gotMutated, err := foldRawprobe(rawMutated, "dml-ddl-txn")
		if err != nil {
			t.Fatal(err)
		}
		if gotCST == gotMutated {
			t.Fatalf("failed to detect NOT NULL -> NULL constraint kind mutation at same offset: %s", gotMutated)
		}
	})
}

func TestExactByteSpans(t *testing.T) {
	// Verify exact [Start, End) UTF-8 byte spans on root statements and key subnodes.
	cases := []struct {
		name      string
		sql       string
		nodeKind  string
		wantStart int
		wantEnd   int
		wantText  string
	}{
		{
			name:      "utf8-string-and-select",
			sql:       "SELECT 'café'",
			nodeKind:  "SelectStmt",
			wantStart: 0,
			wantEnd:   len("SELECT 'café'"), // 14 bytes ('é' is 2 UTF-8 bytes)
			wantText:  "SELECT 'café'",
		},
		{
			name:      "utf8-expr-subspan",
			sql:       "  SELECT 'café'  ",
			nodeKind:  "a_expr",
			wantStart: 9,
			wantEnd:   9 + len("'café'"),
			wantText:  "'café'",
		},
		{
			name:      "typecast-full-span",
			sql:       "SELECT 1::integer",
			nodeKind:  "a_expr",
			wantStart: 7,
			wantEnd:   17,
			wantText:  "1::integer",
		},
		{
			name:      "update-relation-alias-span",
			sql:       "UPDATE t AS a SET x = 1",
			nodeKind:  "relation_expr_opt_alias__before_SET",
			wantStart: 7,
			wantEnd:   13,
			wantText:  "t AS a",
		},
		{
			name:      "join-table-ref-span",
			sql:       "SELECT * FROM a JOIN b ON a.x = b.x",
			nodeKind:  "table_ref",
			wantStart: 14,
			wantEnd:   35,
			wantText:  "a JOIN b ON a.x = b.x",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Parse(tc.sql)
			if res.Outcome != OutcomeAccepted || res.Root == nil {
				t.Fatalf("Parse(%q) failed: outcome=%s err=%v", tc.sql, res.Outcome, res.Err)
			}
			n := firstNode(res.Root, tc.nodeKind)
			if n == nil {
				t.Fatalf("Parse(%q): missing node %q", tc.sql, tc.nodeKind)
			}
			sp := n.Info().Span
			if sp.Start != tc.wantStart || sp.End != tc.wantEnd {
				t.Fatalf("Parse(%q) %s span = [%d,%d), want [%d,%d)", tc.sql, tc.nodeKind, sp.Start, sp.End, tc.wantStart, tc.wantEnd)
			}
			if got := tc.sql[sp.Start:sp.End]; got != tc.wantText {
				t.Fatalf("Parse(%q) %s text = %q, want %q", tc.sql, tc.nodeKind, got, tc.wantText)
			}
		})
	}
}

func TestBoundedLimitsReportErrLimit(t *testing.T) {
	tight := p.Limits{Steps: 5}
	res := ParseWithLimits("SELECT 1 + 2 * 3 FROM t WHERE a = 1 AND b = 2", tight)
	if res.Outcome != OutcomeLimit {
		t.Fatalf("expected OutcomeLimit with Steps=5, got outcome=%s err=%v", res.Outcome, res.Err)
	}
	if !errors.Is(res.Err, p.ErrLimit) {
		t.Fatalf("expected error wrapping parser.ErrLimit, got %v", res.Err)
	}
}

func TestEmptyAndTriviaOnlyEnvelopeSpan(t *testing.T) {
	cases := []struct {
		name string
		sql  string
	}{
		{"empty", ""},
		{"spaces", "   "},
		{"line-comment-and-whitespace", "  -- leading comment\n  "},
		{"block-comment-and-newline", "/* nested /* comment */ */ \t\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Parse(tc.sql)
			if res.Outcome != OutcomeAccepted || res.Root == nil || res.Err != nil {
				t.Fatalf("Parse(%q) = outcome:%s root:%v err:%v, want accepted", tc.sql, res.Outcome, res.Root, res.Err)
			}
			env := res.Root.Info()
			if string(env.Kind) != "$file" {
				t.Fatalf("Parse(%q) root kind = %q, want $file", tc.sql, env.Kind)
			}
			if env.Span.Start != 0 || env.Span.End != len(tc.sql) {
				t.Fatalf("Parse(%q) root span = [%d,%d), want [0,%d)", tc.sql, env.Span.Start, env.Span.End, len(tc.sql))
			}
		})
	}
}

func TestLexicalGapsAndRawprobe(t *testing.T) {
	rawprobePath := os.Getenv("PROSA_PG18_RAWPROBE")

	// Accepts: dollar-quoted strings, ANSI newline-continued strings (LF, CR,
	// -- comments, E'...', B'...', X'...', U&'...'), and valid 3-byte U+FFFD
	// unquoted identifiers.
	accepts := []struct {
		name     string
		sql      string
		wantNode string
		wantSpan [2]int
		rawSub   string
	}{
		{"dolq-empty-tag", "SELECT $$hello$$", "AexprConst", [2]int{7, 16}, `{A_CONST :val "hello" :location 7}`},
		{"dolq-tagged-verbatim", "SELECT $tag$a'b\\nc$tag$", "AexprConst", [2]int{7, 23}, `{A_CONST :val "a'b\\nc" :location 7}`},
		{"dolq-nested-distinct", "SELECT $a$$b$x$b$$a$", "AexprConst", [2]int{7, 20}, `{A_CONST :val "$b$x$b$" :location 7}`},
		{"dolq-adjacent-prefix", "SELECT $ab$x$a$ab$", "AexprConst", [2]int{7, 18}, `{A_CONST :val "x$a" :location 7}`},
		{"dolq-utf8-tag", "SELECT $café$x$café$", "AexprConst", [2]int{7, 7 + len("$café$x$café$")}, `{A_CONST :val "x" :location 7}`},
		{"dolq-fffd-tag", "SELECT $\uFFFD$x$\uFFFD$", "AexprConst", [2]int{7, 7 + len("$\uFFFD$x$\uFFFD$")}, `{A_CONST :val "x" :location 7}`},
		{"cont-plain-lf", "SELECT 'a'\n'b'", "AexprConst", [2]int{7, 14}, `{A_CONST :val "ab" :location 7}`},
		{"cont-plain-comment-lf", "SELECT 'a' -- c\n'b'", "AexprConst", [2]int{7, 19}, `{A_CONST :val "ab" :location 7}`},
		{"cont-plain-lf-comment-lf", "SELECT 'a'\n-- c\n'b'", "AexprConst", [2]int{7, 19}, `{A_CONST :val "ab" :location 7}`},
		{"cont-plain-cr", "SELECT 'a'\r'b'", "AexprConst", [2]int{7, 14}, `{A_CONST :val "ab" :location 7}`},
		{"cont-plain-comment-cr", "SELECT 'a' -- c\r'b'", "AexprConst", [2]int{7, 19}, `{A_CONST :val "ab" :location 7}`},
		{"cont-escape-lf", "SELECT E'a\\n'\n'b'", "AexprConst", [2]int{7, 17}, `:location 7}`},
		{"cont-escape-cr", "SELECT E'a'\r'b'", "AexprConst", [2]int{7, 15}, `{A_CONST :val "ab" :location 7}`},
		{"cont-escape-backslash-quote", "SELECT E'a'\n'b\\'c'", "AexprConst", [2]int{7, 18}, `{A_CONST :val "ab'c" :location 7}`},
		{"cont-escape-split-utf8", "SELECT E'\\xC3'\n'\\xA9'", "AexprConst", [2]int{7, 21}, `{A_CONST :val "é" :location 7}`},
		{"cont-bit-lf", "SELECT B'10'\n'11'", "AexprConst", [2]int{7, 17}, `{A_CONST :val b1011 :location 7}`},
		{"cont-hex-lf", "SELECT X'a'\n'f'", "AexprConst", [2]int{7, 15}, `{A_CONST :val xaf :location 7}`},
		{"cont-unicode-lf-uescape", "SELECT U&'\\0061'\n'b' UESCAPE '\\'", "AexprConst", [2]int{7, 32}, `{A_CONST :val "ab" :location 7}`},
		{"cont-unicode-custom-uescape", "SELECT U&'!0061'\n'!0062' UESCAPE '!'", "AexprConst", [2]int{7, 36}, `{A_CONST :val "ab" :location 7}`},
		{"cont-unicode-surrogate", "SELECT U&'\\D83D'\n'\\DE00'", "AexprConst", [2]int{7, 24}, `:location 7}`},
		{"cont-unicode-uescape-dolq", "SELECT U&'!0061' UESCAPE $$!$$", "AexprConst", [2]int{7, 30}, `{A_CONST :val "a" :location 7}`},
		{"fffd-ident-interior", "SELECT a\uFFFDb", "columnref", [2]int{7, 12}, `{COLUMNREF :fields ("a` + "\uFFFD" + `b") :location 7}`},
		{"fffd-ident-standalone", "SELECT \uFFFD", "columnref", [2]int{7, 10}, `{COLUMNREF :fields ("` + "\uFFFD" + `") :location 7}`},
	}
	for _, tc := range accepts {
		t.Run(tc.name, func(t *testing.T) {
			res := Parse(tc.sql)
			if res.Outcome != OutcomeAccepted || res.Root == nil {
				t.Fatalf("Parse(%q) = %s (err=%v), want accepted", tc.sql, res.Outcome, res.Err)
			}
			n := firstNode(res.Root, tc.wantNode)
			if n == nil || n.env.Span.Start != tc.wantSpan[0] || n.env.Span.End != tc.wantSpan[1] {
				t.Fatalf("Parse(%q): missing %s at %v (got %+v)", tc.sql, tc.wantNode, tc.wantSpan, n)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, tc.sql)
				if !ok || !strings.Contains(rawOut, tc.rawSub) {
					t.Fatalf("rawprobe(%q) = ok:%v %q, want substring %q", tc.sql, ok, rawOut, tc.rawSub)
				}
				if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
					t.Fatalf("verifyRawprobeLocations(%q): %v", tc.sql, err)
				}
			}
		})
	}

	// Rejects matching PostgreSQL 18.0 rawprobe SQLSTATEs.
	rejects := []struct {
		name     string
		sql      string
		rawState string
	}{
		{"dolq-digit-tag", "SELECT $1$x$1$", "42601 "},
		{"dolq-unterminated", "SELECT $$abc", "42601 "},
		{"dolq-triple-dollar", "SELECT $$$", "42601 "},
		{"cont-same-line", "SELECT 'a' 'b'", "42601 "},
		{"cont-block-comment-before-lf", "SELECT 'a' /* c */\n'b'", "42601 "},
		{"cont-block-comment-after-lf", "SELECT 'a'\n/* c */ 'b'", "42601 "},
		{"cont-dolq-then-sconst", "SELECT $$a$$\n'b'", "42601 "},
		{"cont-sconst-then-dolq", "SELECT 'a'\n$$b$$", "42601 "},
		{"cont-escape-bad-octal", "SELECT E'a'\n'\\400'", "22021 "},
		{"cont-escape-split-surrogate", "SELECT E'\\uD83D'\n'\\uDE00'", "42601 "},
		{"cont-unicode-bad-second-seg", "SELECT U&'\\0061'\n'\\x'", "42601 "},
		{"cont-unterminated-second-seg", "SELECT 'a'\n'b", "42601 "},
	}
	for _, tc := range rejects {
		t.Run("reject-"+tc.name, func(t *testing.T) {
			if res := Parse(tc.sql); res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q) = %s, want rejected", tc.sql, res.Outcome)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, tc.sql)
				if ok || !strings.HasPrefix(rawOut, tc.rawState) {
					t.Fatalf("rawprobe(%q) = ok:%v %q, want SQLSTATE %s", tc.sql, ok, rawOut, tc.rawState)
				}
			}
		})
	}

	// Documented encoding-layer divergence: ill-formed 1-byte UTF-8 (\xff) is
	// rejected by the proof scanner as UNKNOWN_TOKEN (matching PostgreSQL's
	// client-encoding validator), whereas calling raw_parser directly via
	// rawprobe accepts it as an unquoted identifier at byte 7.
	for _, tc := range []struct {
		name string
		sql  string
	}{
		{"encoding-divergence-standalone-ff", "SELECT \xff"},
		{"encoding-divergence-interior-ff", "SELECT a\xffb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if res := Parse(tc.sql); res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q) = %s, want rejected at proof scanner layer", tc.sql, res.Outcome)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, tc.sql)
				if !ok || !strings.Contains(rawOut, "{COLUMNREF ") || !strings.Contains(rawOut, ":location 7}") {
					t.Fatalf("expected rawprobe direct raw_parser to accept %q at byte 7, got ok:%v %q", tc.sql, ok, rawOut)
				}
			}
		})
	}
}

func TestFullStmtMultiAndRawprobe(t *testing.T) {
	rawprobePath := os.Getenv("PROSA_PG18_RAWPROBE")

	// Empty, trivia-only, and semicolon-only scripts accept cleanly matching rawprobe.
	for _, tc := range []struct {
		name string
		sql  string
	}{
		{"empty", ""},
		{"whitespace-only", "   \t\n  "},
		{"comment-only", "-- leading comment\n/* block */"},
		{"single-semicolon", ";"},
		{"double-semicolon", ";;"},
	} {
		t.Run("empty-script-"+tc.name, func(t *testing.T) {
			res := Parse(tc.sql)
			if res.Outcome != OutcomeAccepted || res.Root == nil || len(res.Diagnostics) != 0 || res.RecoveryNodes != 0 {
				t.Fatalf("Parse(%q) = %s (err=%v), want clean accepted", tc.sql, res.Outcome, res.Err)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, tc.sql)
				if !ok {
					t.Fatalf("rawprobe rejected %q: %s", tc.sql, rawOut)
				}
			}
		})
	}

	// Simple multi-statement scripts under DefaultLimits().
	t.Run("multi-stmt-two-selects-default-limits", func(t *testing.T) {
		sql := "SELECT 1; SELECT 2;"
		res := Parse(sql)
		if res.Outcome != OutcomeAccepted || res.Root == nil {
			t.Fatalf("Parse(%q) = %s (err=%v), want accepted under DefaultLimits", sql, res.Outcome, res.Err)
		}
		selects := allNodes(res.Root, "SelectStmt")
		if len(selects) != 2 {
			t.Fatalf("Parse(%q): got %d SelectStmt nodes, want 2", sql, len(selects))
		}
		if rawprobePath != "" {
			rawOut, ok := runRawprobe(rawprobePath, sql)
			if !ok {
				t.Fatalf("rawprobe rejected %q: %s", sql, rawOut)
			}
			if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
				t.Fatalf("verifyRawprobeLocations(%q): %v", sql, err)
			}
		}
	})

	t.Run("multi-stmt-trailing-semicolon", func(t *testing.T) {
		sql := "SELECT 1;"
		res := Parse(sql)
		if res.Outcome != OutcomeAccepted || res.Root == nil {
			t.Fatalf("Parse(%q) = %s (err=%v), want accepted", sql, res.Outcome, res.Err)
		}
		if len(allNodes(res.Root, "SelectStmt")) != 1 {
			t.Fatalf("Parse(%q): expected 1 SelectStmt", sql)
		}
		if rawprobePath != "" {
			rawOut, ok := runRawprobe(rawprobePath, sql)
			if !ok {
				t.Fatalf("rawprobe rejected %q: %s", sql, rawOut)
			}
			if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
				t.Fatalf("verifyRawprobeLocations(%q): %v", sql, err)
			}
		}
	})

	t.Run("multi-stmt-malformed-second", func(t *testing.T) {
		sql := "SELECT 1; SELECT FROM"
		if res := Parse(sql); res.Outcome != OutcomeRejected {
			t.Fatalf("Parse(%q) = %s, want rejected", sql, res.Outcome)
		}
		if rawprobePath != "" {
			rawOut, ok := runRawprobe(rawprobePath, sql)
			if ok || !strings.HasPrefix(rawOut, "42601 ") {
				t.Fatalf("rawprobe(%q) = ok:%v %q, want 42601", sql, ok, rawOut)
			}
		}
	})

	// Explicit step-budget boundaries: step cost grows linearly with statement
	// count and super-linearly with expression size/nesting within one statement,
	// so both a moderately sized single-statement expression and a two-statement
	// expression script return OutcomeLimit under DefaultLimits() (10M steps)
	// and accept cleanly matching rawprobe under a raised ParseWithLimits cap.
	t.Run("single-stmt-expr-step-budget-boundary", func(t *testing.T) {
		sql := "SELECT (a + b) * (a + b) * (a + b) * (a + b) * 1"
		resDefault := Parse(sql)
		if resDefault.Outcome != OutcomeLimit || !errors.Is(resDefault.Err, p.ErrLimit) {
			t.Fatalf("Parse(%q) under DefaultLimits = (%s, %v), want OutcomeLimit wrapping p.ErrLimit", sql, resDefault.Outcome, resDefault.Err)
		}
		resHigher := ParseWithLimits(sql, p.Limits{Steps: 20_000_000})
		if resHigher.Outcome != OutcomeAccepted || resHigher.Root == nil {
			t.Fatalf("ParseWithLimits(%q, 20M) = (%s, %v), want accepted", sql, resHigher.Outcome, resHigher.Err)
		}
		if len(allNodes(resHigher.Root, "SelectStmt")) != 1 {
			t.Fatalf("ParseWithLimits(%q, 20M): expected 1 SelectStmt node", sql)
		}
		if rawprobePath != "" {
			rawOut, ok := runRawprobe(rawprobePath, sql)
			if !ok {
				t.Fatalf("rawprobe rejected %q: %s", sql, rawOut)
			}
			if err := verifyRawprobeLocations(resHigher.Root, rawOut); err != nil {
				t.Fatalf("verifyRawprobeLocations(%q): %v", sql, err)
			}
		}
	})

	t.Run("multi-stmt-expr-step-budget-boundary", func(t *testing.T) {
		sql := "SELECT a FROM t WHERE (a + b) * (c - d) > 10; SELECT a FROM t WHERE (a + b) * (c - d) > 10;"
		resDefault := Parse(sql)
		if resDefault.Outcome != OutcomeLimit || !errors.Is(resDefault.Err, p.ErrLimit) {
			t.Fatalf("Parse(%q) under DefaultLimits = (%s, %v), want OutcomeLimit wrapping p.ErrLimit", sql, resDefault.Outcome, resDefault.Err)
		}
		resHigher := ParseWithLimits(sql, p.Limits{Steps: 50_000_000})
		if resHigher.Outcome != OutcomeAccepted || resHigher.Root == nil {
			t.Fatalf("ParseWithLimits(%q, 50M) = (%s, %v), want accepted", sql, resHigher.Outcome, resHigher.Err)
		}
		if len(allNodes(resHigher.Root, "SelectStmt")) != 2 {
			t.Fatalf("ParseWithLimits(%q, 50M): expected 2 SelectStmt nodes", sql)
		}
		if rawprobePath != "" {
			rawOut, ok := runRawprobe(rawprobePath, sql)
			if !ok {
				t.Fatalf("rawprobe rejected %q: %s", sql, rawOut)
			}
			if err := verifyRawprobeLocations(resHigher.Root, rawOut); err != nil {
				t.Fatalf("verifyRawprobeLocations(%q): %v", sql, err)
			}
		}
	})

	// All 27 single-statement PostgreSQL 18 categories must accept under
	// DefaultLimits() with zero ErrLimit, exact outer span, expected statement
	// CST root, and side-by-side rawprobe location parity.
	categories := []struct {
		name     string
		sql      string
		wantRoot string
		wantNode string
	}{
		{"with-cte-select", "WITH cte AS (SELECT 1 AS a) SELECT a FROM cte", "SelectStmt", "with_clause"},
		{"with-recursive-select", "WITH RECURSIVE r(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM r WHERE n < 5) SELECT n FROM r", "SelectStmt", "with_clause"},
		{"with-cte-insert", "WITH src AS (SELECT 1 AS a) INSERT INTO t (a) SELECT a FROM src", "InsertStmt", "with_clause"},
		{"with-cte-update", "WITH src AS (SELECT 1 AS id) UPDATE t SET v = 2 FROM src WHERE t.id = src.id", "UpdateStmt", "with_clause"},
		{"with-cte-delete", "WITH src AS (SELECT 1 AS id) DELETE FROM t USING src WHERE t.id = src.id", "DeleteStmt", "with_clause"},
		{"insert-on-conflict-returning", "INSERT INTO t (id, v) VALUES (1, 'a') ON CONFLICT (id) DO UPDATE SET v = EXCLUDED.v RETURNING *", "InsertStmt", "opt_on_conflict"},
		{"update-returning", "UPDATE t SET v = v + 1 WHERE id = 1 RETURNING id, v", "UpdateStmt", "returning_clause"},
		{"delete-returning", "DELETE FROM t WHERE id = 1 RETURNING id", "DeleteStmt", "returning_clause"},
		{"window-over-frame", "SELECT id, sum(v) OVER (PARTITION BY g ORDER BY id ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) FROM t", "SelectStmt", "window_specification"},
		{"window-named-clause", "SELECT sum(v) OVER w FROM t WINDOW w AS (PARTITION BY g ORDER BY id)", "SelectStmt", "window_clause"},
		{"lateral-join", "SELECT * FROM a CROSS JOIN LATERAL (SELECT * FROM b WHERE b.id = a.id) AS sub", "SelectStmt", "table_ref__join_tail"},
		{"lateral-from-func", "SELECT * FROM a, LATERAL generate_series(1, a.n) AS s(x)", "SelectStmt", "func_table"},
		{"create-table-inherits", "CREATE TABLE child (extra text) INHERITS (parent)", "CreateStmt", "OptInherit"},
		{"create-table-partition-by", "CREATE TABLE logs (id int, ts date) PARTITION BY RANGE (ts)", "CreateStmt", "OptPartitionSpec"},
		{"merge-into", "MERGE INTO target t USING src s ON t.id = s.id WHEN MATCHED THEN UPDATE SET v = s.v WHEN NOT MATCHED THEN INSERT (id, v) VALUES (s.id, s.v)", "MergeStmt", "merge_when_clause"},
		{"create-index-concurrently", "CREATE INDEX CONCURRENTLY idx_t_v ON t (v DESC NULLS LAST) WHERE active", "IndexStmt", "index_elem"},
		{"alter-table", "ALTER TABLE t ADD COLUMN note text NOT NULL DEFAULT ''", "AlterTableStmt", "alter_table_cmd"},
		{"drop-table", "DROP TABLE IF EXISTS t CASCADE", "DropStmt", "opt_drop_behavior"},
		{"create-view", "CREATE OR REPLACE VIEW v AS SELECT id, name FROM t WHERE active", "ViewStmt", "SelectStmt"},
		{"create-function-dollar-quoted", "CREATE FUNCTION add_one(x int) RETURNS int AS $$ SELECT x + 1 $$ LANGUAGE sql", "CreateFunctionStmt", "createfunc_opt_list"},
		{"do-dollar-quoted", "DO $body$ BEGIN NULL; END; $body$", "DoStmt", "dostmt_opt_list"},
		{"explain-analyze-buffers", "EXPLAIN (ANALYZE, BUFFERS) SELECT id FROM t WHERE id > 0", "ExplainStmt", "ExplainableStmt"},
		{"copy-stdin-csv", "COPY t (id, v) FROM STDIN WITH (FORMAT csv, HEADER true)", "CopyStmt", "copy_generic_opt_list"},
		{"grant-table", "GRANT SELECT, INSERT ON TABLE t TO app_role", "GrantStmt", "privileges"},
		{"revoke-table", "REVOKE INSERT ON TABLE t FROM app_role", "RevokeStmt", "privileges"},
		{"vacuum-analyze", "VACUUM (ANALYZE) t", "VacuumStmt", "utility_option_list"},
		{"json-table", "SELECT * FROM JSON_TABLE('[{\"a\":1}]', '$[*]' COLUMNS (a int PATH '$.a')) AS jt", "SelectStmt", "json_table"},
	}
	for _, tc := range categories {
		t.Run("cat-"+tc.name, func(t *testing.T) {
			res := Parse(tc.sql)
			if res.Outcome != OutcomeAccepted || res.Root == nil || len(res.Diagnostics) != 0 || res.RecoveryNodes != 0 {
				t.Fatalf("Parse(%q) = %s (err=%v), want accepted under DefaultLimits", tc.sql, res.Outcome, res.Err)
			}
			stmt := firstNode(res.Root, tc.wantRoot)
			if stmt == nil {
				t.Fatalf("Parse(%q): missing statement root %q", tc.sql, tc.wantRoot)
			}
			if stmt.env.Span.Start != 0 || stmt.env.Span.End != len(tc.sql) {
				t.Fatalf("Parse(%q): %s span = [%d,%d), want [0,%d)", tc.sql, tc.wantRoot, stmt.env.Span.Start, stmt.env.Span.End, len(tc.sql))
			}
			if tc.wantNode != "" && firstNode(stmt, tc.wantNode) == nil {
				t.Fatalf("Parse(%q): missing expected subnode %q under %s", tc.sql, tc.wantNode, tc.wantRoot)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, tc.sql)
				if !ok {
					t.Fatalf("rawprobe rejected %q: %s", tc.sql, rawOut)
				}
				if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
					t.Fatalf("verifyRawprobeLocations(%q): %v", tc.sql, err)
				}
			}
		})
	}
}

func TestUnfactoredNonOpPrecProbes(t *testing.T) {
	rawprobePath := os.Getenv("PROSA_PG18_RAWPROBE")

	// Targeted probes for all 5 grammar rules covering the 8 remaining
	// unfactoredNonOpPrec sites reported by yacc2prosa -report-detail full:
	//   - SelectStmt (lines 12823, 12824, UMINUS)
	//   - c_expr (line 15557, UMINUS)
	//   - opt_existing_window_name (line 16446, Op)
	//   - json_predicate_type_constraint (line 17135, UNBOUNDED)
	//   - json_key_uniqueness_constraint_opt (lines 17149, 17151, 17152, UNBOUNDED)
	cases := []struct {
		name       string
		sql        string
		wantAccept bool
		wantNode   string
	}{
		{"selectstmt-no-parens", "SELECT 1", true, "select_no_parens"},
		{"selectstmt-with-parens", "(SELECT 1)", true, "select_with_parens"},
		{"selectstmt-nested-parens-order", "((SELECT 1)) ORDER BY 1", true, "select_with_parens"},
		{"cexpr-scalar-subquery-arith", "SELECT (SELECT 1) + 2", true, "select_with_parens"},
		{"window-existing-name", "SELECT sum(x) OVER (w ORDER BY y) FROM t", true, "opt_existing_window_name"},
		{"window-partition-not-existing-name", "SELECT sum(x) OVER (PARTITION BY y ORDER BY z) FROM t", true, "opt_partition_clause"},
		{"json-pred-bare", "SELECT x IS JSON", true, "json_predicate_type_constraint"},
		{"json-pred-value", "SELECT x IS JSON VALUE", true, "json_predicate_type_constraint"},
		{"json-pred-array", "SELECT x IS JSON ARRAY", true, "json_predicate_type_constraint"},
		{"json-pred-object", "SELECT x IS JSON OBJECT", true, "json_predicate_type_constraint"},
		{"json-pred-scalar", "SELECT x IS JSON SCALAR", true, "json_predicate_type_constraint"},
		{"json-key-uniq-with-keys", "SELECT x IS JSON WITH UNIQUE KEYS", true, "json_key_uniqueness_constraint_opt"},
		{"json-key-uniq-with-no-keys", "SELECT x IS JSON WITH UNIQUE", true, "json_key_uniqueness_constraint_opt"},
		{"json-key-uniq-without-keys", "SELECT x IS JSON OBJECT WITHOUT UNIQUE KEYS", true, "json_key_uniqueness_constraint_opt"},
		{"json-key-uniq-without-no-keys", "SELECT x IS JSON OBJECT WITHOUT UNIQUE", true, "json_key_uniqueness_constraint_opt"},
		{"json-key-uniq-keys-consumed-not-alias", "SELECT x IS JSON WITH UNIQUE keys", true, "json_key_uniqueness_constraint_opt"},
		{"json-key-uniq-keys-followed-by-alias", "SELECT x IS JSON WITH UNIQUE KEYS k", true, "json_key_uniqueness_constraint_opt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Parse(tc.sql)
			if tc.wantAccept && (res.Outcome != OutcomeAccepted || res.Root == nil) {
				t.Fatalf("Parse(%q) = %s (err=%v), want accepted", tc.sql, res.Outcome, res.Err)
			}
			if !tc.wantAccept && res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q) = %s, want rejected", tc.sql, res.Outcome)
			}
			if tc.wantAccept && tc.wantNode != "" && firstNode(res.Root, tc.wantNode) == nil {
				t.Fatalf("Parse(%q): missing %q", tc.sql, tc.wantNode)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, tc.sql)
				if tc.wantAccept && !ok {
					t.Fatalf("rawprobe rejected %q: %s", tc.sql, rawOut)
				}
				if !tc.wantAccept && ok {
					t.Fatalf("rawprobe accepted %q: %s", tc.sql, rawOut)
				}
				if tc.wantAccept {
					if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
						t.Fatalf("verifyRawprobeLocations(%q): %v", tc.sql, err)
					}
				}
			}
		})
	}

	// Documented unfactoredNonOpPrec divergence (gram.y:16446 opt_existing_window_name %prec Op):
	// Bison's %prec Op precludes bare PARTITION/RANGE/ROWS/GROUPS as an existing
	// window name (so OVER (partition) is rejected with 42601 by rawprobe),
	// whereas the unfactored PEG rule accepts them as ColId. Valid window clauses
	// such as OVER (PARTITION BY y ORDER BY z) match rawprobe via longest-match.
	for _, kw := range []string{"partition", "range", "rows", "groups"} {
		sql := "SELECT sum(x) OVER (" + kw + ") FROM t"
		t.Run("unfactored-window-name-divergence-"+kw, func(t *testing.T) {
			if res := Parse(sql); res.Outcome != OutcomeAccepted {
				t.Fatalf("expected unfactored PEG proof to accept %q, got %s (err=%v)", sql, res.Outcome, res.Err)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, sql)
				if ok || !strings.HasPrefix(rawOut, "42601 ") {
					t.Fatalf("expected rawprobe to reject %q with 42601, got ok:%v %q", sql, ok, rawOut)
				}
			}
		})
	}
}

func TestCActionOnlyDivergenceProbes(t *testing.T) {
	rawprobePath := os.Getenv("PROSA_PG18_RAWPROBE")

	// Documented C-action-only divergence class: the mechanical PEG checks BNF
	// syntax only and does not reproduce PostgreSQL gram.y C semantic-action
	// ereport(ERROR) checks. Parse returns OutcomeAccepted (grammar-valid)
	// while pinned PostgreSQL 18.0 rawprobe rejects with non-syntax 42601.
	cases := []struct {
		name    string
		sql     string
		wantSub string
	}{
		{"multiple-order-by", "(SELECT 1 ORDER BY 1) ORDER BY 1", "multiple ORDER BY clauses not allowed"},
		{"multiple-limit", "(SELECT 1 LIMIT 1) LIMIT 1", "multiple LIMIT clauses not allowed"},
		{"mysql-style-limit-comma", "SELECT * FROM t LIMIT 1, 2", "LIMIT #,# syntax is not supported"},
		{"with-ties-without-order-by", "SELECT a FROM t FETCH FIRST 2 ROWS WITH TIES", "WITH TIES cannot be specified without ORDER BY clause"},
		{"overlaps-arity", "SELECT (1,2,3) OVERLAPS (1,2)", "wrong number of parameters on left side of OVERLAPS expression"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Parse(tc.sql)
			if res.Outcome != OutcomeAccepted || res.Root == nil || len(res.Diagnostics) != 0 || res.RecoveryNodes != 0 {
				t.Fatalf("Parse(%q) = %s (err=%v), want grammar-valid OutcomeAccepted", tc.sql, res.Outcome, res.Err)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, tc.sql)
				if ok || !strings.HasPrefix(rawOut, "42601 ") || !strings.Contains(rawOut, tc.wantSub) {
					t.Fatalf("rawprobe(%q) = ok:%v %q, want 42601 containing %q", tc.sql, ok, rawOut, tc.wantSub)
				}
			}
		})
	}
}

func TestTemporalFKPeriodParityProbes(t *testing.T) {
	rawprobePath := os.Getenv("PROSA_PG18_RAWPROBE")

	// PostgreSQL 18 temporal foreign key PERIOD forms (gram.y:4319,4426,4431),
	// enabled by Prosa's unified own-tail and continuation-guarded overlapping-suffix
	// list lowering (github/xiam/prosa#21), plus plain "period" column control.
	accepts := []struct {
		name string
		sql  string
	}{
		{
			name: "alter-table-temporal-fk-both-sides",
			sql:  "ALTER TABLE t ADD CONSTRAINT c FOREIGN KEY (a, PERIOD b) REFERENCES p (x, PERIOD y)",
		},
		{
			name: "create-table-temporal-fk-ref-side",
			sql:  "CREATE TABLE t (a int, FOREIGN KEY (a) REFERENCES p (x, PERIOD y))",
		},
		{
			name: "plain-period-column-control",
			sql:  "CREATE TABLE t (a int, period int, FOREIGN KEY (a, period) REFERENCES p)",
		},
	}
	for _, tc := range accepts {
		t.Run(tc.name, func(t *testing.T) {
			res := Parse(tc.sql)
			if res.Outcome != OutcomeAccepted || res.Root == nil || len(res.Diagnostics) != 0 || res.RecoveryNodes != 0 {
				t.Fatalf("Parse(%q) = %s (err=%v), want accepted", tc.sql, res.Outcome, res.Err)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, tc.sql)
				if !ok {
					t.Fatalf("rawprobe rejected %q: %s", tc.sql, rawOut)
				}
				if err := verifyRawprobeLocations(res.Root, rawOut); err != nil {
					t.Fatalf("verifyRawprobeLocations(%q): %v", tc.sql, err)
				}
			}
		})
	}

	// Negative malformed temporal FK forms must be rejected by both Parse and
	// pinned PostgreSQL 18.0 rawprobe (SQLSTATE 42601).
	rejects := []struct {
		name string
		sql  string
	}{
		{
			name: "malformed-trailing-column-after-period",
			sql:  "ALTER TABLE t ADD CONSTRAINT c FOREIGN KEY (a, PERIOD b, c) REFERENCES p (x)",
		},
		{
			name: "malformed-leading-period-without-column",
			sql:  "ALTER TABLE t ADD CONSTRAINT c FOREIGN KEY (PERIOD a) REFERENCES p (x)",
		},
	}
	for _, tc := range rejects {
		t.Run(tc.name, func(t *testing.T) {
			if res := Parse(tc.sql); res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q) = %s (err=%v), want OutcomeRejected", tc.sql, res.Outcome, res.Err)
			}
			if rawprobePath != "" {
				rawOut, ok := runRawprobe(rawprobePath, tc.sql)
				if ok || !strings.HasPrefix(rawOut, "42601 ") {
					t.Fatalf("rawprobe(%q) = ok:%v %q, want 42601 rejection", tc.sql, ok, rawOut)
				}
			}
		})
	}
}

func TestRegenerationDeterministicOptIn(t *testing.T) {
	gramPath := os.Getenv("PROSA_PG18_GRAM_Y")
	if gramPath == "" {
		t.Skip("set PROSA_PG18_GRAM_Y to verify deterministic end-to-end regeneration from pinned PG18 gram.y")
	}
	tmp := t.TempDir()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	prosaScript := filepath.Join(root, "tools", "prosa.sh")
	kwPath := filepath.Join(root, "sql", "postgresql", "testdata", "pg18_kwlist.h")

	outAug := filepath.Join(tmp, "pg18_kwlist_augment.json")
	outProsa := filepath.Join(tmp, "pg18_proof_gen.prosa")
	outProsaNoRep := filepath.Join(tmp, "pg18_proof_gen_norep.prosa")
	outReport := filepath.Join(tmp, "pg18_proof_report_full.json")
	outKW := filepath.Join(tmp, "kwlist_gen.go")
	outBindings := filepath.Join(tmp, "pg18_proof.bindings.json")
	outBindingsNoRep := filepath.Join(tmp, "pg18_proof_norep.bindings.json")
	outEntry := filepath.Join(tmp, "pg18_proof_entry.prosa")
	outGo := filepath.Join(tmp, "pg18_proof_gen.go")

	entryBytes, err := os.ReadFile("pg18_proof_entry.prosa")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outEntry, entryBytes, 0600); err != nil {
		t.Fatal(err)
	}

	runCmd := func(dir string, name string, args ...string) {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v failed: %v\n%s", name, args, err, out)
		}
	}

	runCmd(root, "go", "run", "./tools/pg18-keywords",
		"-kwlist", kwPath,
		"-kwlist-out", outKW,
		"-augment-out", outAug,
	)

	augRaw, err := os.ReadFile(outAug)
	if err != nil {
		t.Fatal(err)
	}
	augSHA := fmt.Sprintf("%x", sha256.Sum256(augRaw))

	// Run yacc2prosa with -report-detail full to verify upstream PG18 inventory and provenance.
	runCmd(root, "sh", prosaScript, "yacc2prosa",
		"-in", gramPath,
		"-verify-sha256", "7e548b673a1e03eb3a56c5eb9ad92d8e11095fac76e14cb258ca851f58274724",
		"-augment", outAug,
		"-augment-sha256", augSHA,
		"-select-manifest", filepath.Join(root, "sql", "postgresql", "prosaproof", "select_manifest.json"),
		"-choice-policy", "longest",
		"-out", outProsa,
		"-bindings-out", outBindings,
		"-report-detail", "full",
		"-report", outReport,
	)

	// Also verify no-report invocation produces byte-identical .prosa and .bindings.json.
	runCmd(root, "sh", prosaScript, "yacc2prosa",
		"-in", gramPath,
		"-verify-sha256", "7e548b673a1e03eb3a56c5eb9ad92d8e11095fac76e14cb258ca851f58274724",
		"-augment", outAug,
		"-augment-sha256", augSHA,
		"-select-manifest", filepath.Join(root, "sql", "postgresql", "prosaproof", "select_manifest.json"),
		"-choice-policy", "longest",
		"-out", outProsaNoRep,
		"-bindings-out", outBindingsNoRep,
	)
	for _, pair := range [][2]string{{outProsa, outProsaNoRep}, {outBindings, outBindingsNoRep}} {
		a, err := os.ReadFile(pair[0])
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a, b) {
			t.Fatalf("no-report output %s differs from full-report output %s", pair[1], pair[0])
		}
	}

	// Verify full upstream PG18 inventory, manifestCounts, lowerings, and augmentation provenance.
	repRaw, err := os.ReadFile(outReport)
	if err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Compilable        bool `json:"compilable"`
		TotalProductions  int  `json:"totalProductions"`
		TotalAlternatives int  `json:"totalAlternatives"`
		ManifestCounts    *struct {
			RetainedProductions  int `json:"retainedProductions"`
			ExcludedProductions  int `json:"excludedProductions"`
			RetainedAlternatives int `json:"retainedAlternatives"`
			ExcludedAlternatives int `json:"excludedAlternatives"`
		} `json:"manifestCounts"`
		Augmentations []struct {
			SourceName        string `json:"sourceName"`
			InputSHA256       string `json:"inputSha256"`
			AddedProductions  int    `json:"addedProductions"`
			AddedAlternatives int    `json:"addedAlternatives"`
		} `json:"augmentations"`
		RetainedRules []struct {
			Rule         string `json:"rule"`
			Line         int    `json:"line"`
			RetainedAlts []struct {
				AltIndex int `json:"altIndex"`
				Line     int `json:"line"`
			} `json:"retainedAlts"`
		} `json:"retainedRules"`
		ExcludedRules []struct {
			Rule   string `json:"rule"`
			Line   int    `json:"line"`
			Reason string `json:"reason"`
		} `json:"excludedRules"`
		ExcludedAlts []struct {
			Rule     string `json:"rule"`
			AltIndex int    `json:"altIndex"`
			Line     int    `json:"line"`
			Reason   string `json:"reason"`
		} `json:"excludedAlts"`
		LoweredPrecRules []struct {
			Rule string `json:"rule"`
			Kind string `json:"kind"`
		} `json:"loweredPrecRules"`
		LoweredSCCs []struct {
			Rules []string `json:"rules"`
			Kind  string   `json:"kind"`
		} `json:"loweredSCCs"`
		LoweredNonOpPrec []struct {
			Rule string `json:"rule"`
		} `json:"loweredNonOpPrec"`
		UnfactoredNonOpPrec []struct {
			Rule string `json:"rule"`
			Line int    `json:"line"`
			Prec string `json:"prec"`
		} `json:"unfactoredNonOpPrec"`
		NonListLeftRecursive  []string   `json:"nonListLeftRecursive"`
		IndirectLeftRecursive [][]string `json:"indirectLeftRecursive"`
	}
	if err := json.Unmarshal(repRaw, &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.Compilable {
		t.Fatal("expected full report compilable=true")
	}
	if rep.TotalProductions != 733 || rep.TotalAlternatives != 3434 {
		t.Fatalf("unexpected upstream PG18 totals: productions=%d alts=%d", rep.TotalProductions, rep.TotalAlternatives)
	}
	if rep.ManifestCounts == nil ||
		rep.ManifestCounts.RetainedProductions != 727 ||
		rep.ManifestCounts.ExcludedProductions != 6 ||
		rep.ManifestCounts.RetainedAlternatives != 3420 ||
		rep.ManifestCounts.ExcludedAlternatives != 14 {
		t.Fatalf("unexpected manifestCounts: %+v", rep.ManifestCounts)
	}
	if len(rep.Augmentations) != 1 ||
		rep.Augmentations[0].SourceName != "postgres-kwlist" ||
		rep.Augmentations[0].InputSHA256 != "fdcdf3694513cba63b4016f63032472b686e381bb35f17c5d645bc2f6f1dac16" {
		t.Fatalf("unexpected augmentation provenance: %+v", rep.Augmentations)
	}
	if len(rep.RetainedRules) != 727 || len(rep.ExcludedRules) != 6 {
		t.Fatalf("unexpected full stmtmulti rule counts: retained=%d excluded=%d (want 727/6)", len(rep.RetainedRules), len(rep.ExcludedRules))
	}
	if len(rep.RetainedRules)+len(rep.ExcludedRules) != rep.TotalProductions {
		t.Fatalf("production reconciliation mismatch: %d + %d != %d", len(rep.RetainedRules), len(rep.ExcludedRules), rep.TotalProductions)
	}
	wantExcluded := map[string]bool{
		"PLAssignStmt":        true,
		"PLpgSQL_Expr":        true,
		"opt_distinct_clause": true,
		"parse_toplevel":      true,
		"plassign_equals":     true,
		"plassign_target":     true,
	}
	for _, er := range rep.ExcludedRules {
		if !wantExcluded[er.Rule] {
			t.Fatalf("unexpected excluded rule %q (reason=%q): only PL/pgSQL parse_toplevel entry modes should be excluded", er.Rule, er.Reason)
		}
	}
	retainedAlts := 0
	for _, rr := range rep.RetainedRules {
		if rr.Line <= 0 {
			t.Fatalf("retained rule %s missing line", rr.Rule)
		}
		for _, ra := range rr.RetainedAlts {
			if ra.Line <= 0 {
				t.Fatalf("retained alt %s[%d] missing line", rr.Rule, ra.AltIndex)
			}
		}
		retainedAlts += len(rr.RetainedAlts)
	}
	if retainedAlts != 3420 || len(rep.ExcludedAlts) != 14 {
		t.Fatalf("unexpected full stmtmulti alternative counts: retained=%d excluded=%d (want 3420/14)", retainedAlts, len(rep.ExcludedAlts))
	}
	if retainedAlts+len(rep.ExcludedAlts) != rep.TotalAlternatives {
		t.Fatalf("alternative reconciliation mismatch: %d + %d != %d", retainedAlts, len(rep.ExcludedAlts), rep.TotalAlternatives)
	}
	if len(rep.NonListLeftRecursive) != 0 || len(rep.IndirectLeftRecursive) != 0 {
		t.Fatalf("unexpected remaining left recursion: direct=%v indirect=%v", rep.NonListLeftRecursive, rep.IndirectLeftRecursive)
	}
	if len(rep.LoweredPrecRules) != 2 || len(rep.LoweredSCCs) != 2 || len(rep.LoweredNonOpPrec) != 1 || len(rep.UnfactoredNonOpPrec) != 8 {
		t.Fatalf("unexpected lowerings: prec=%+v scc=%+v nonOp=%+v unfactored=%+v",
			rep.LoweredPrecRules, rep.LoweredSCCs, rep.LoweredNonOpPrec, rep.UnfactoredNonOpPrec)
	}

	runCmd(root, "sh", prosaScript, "generate-go",
		"-in", outEntry,
		"-select", "PG18Stmt",
		"-out", outGo,
		"-package", "prosaproof",
		"-bindings", outBindings,
		"-choice-policy", "longest",
	)

	if _, err := os.Stat("pg18_proof_report.json"); !os.IsNotExist(err) {
		t.Fatalf("committed pg18_proof_report.json must remain absent, stat err=%v", err)
	}

	pairs := [][2]string{
		{"pg18_proof_gen.prosa", outProsa},
		{"kwlist_gen.go", outKW},
		{"pg18_proof.bindings.json", outBindings},
		{"pg18_proof_gen.go", outGo},
	}
	for _, pair := range pairs {
		want, err := os.ReadFile(pair[0])
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(want, got) {
			t.Fatalf("regenerated %s differs from committed file", pair[0])
		}
	}
}

// --- Canonical CST folder (mirrors prosa yaccimport/pg18_optin_test.go) ---

func directChild(n *Node, kind string) *Node {
	if n == nil {
		return nil
	}
	for _, c := range n.children {
		if string(c.env.Kind) == kind {
			return c
		}
	}
	return nil
}

func firstNode(n *Node, kind string) *Node {
	if n == nil {
		return nil
	}
	if string(n.env.Kind) == kind {
		return n
	}
	for _, c := range n.children {
		if r := firstNode(c, kind); r != nil {
			return r
		}
	}
	return nil
}

func allNodes(n *Node, kind string) []*Node {
	var out []*Node
	var walk func(*Node)
	walk = func(cur *Node) {
		if cur == nil {
			return
		}
		if string(cur.env.Kind) == kind {
			out = append(out, cur)
		}
		for _, c := range cur.children {
			walk(c)
		}
	}
	walk(n)
	return out
}

func foldDMLDDLTxnCST(root *Node, sql string) (string, error) {
	if ins := firstNode(root, "InsertStmt"); ins != nil {
		tgt := firstNode(ins, "insert_target")
		if tgt == nil {
			return "", fmt.Errorf("InsertStmt missing insert_target")
		}
		relName := strings.ToLower(spanStr(tgt, sql))
		relLoc := tgt.env.Span.Start
		var cols []string
		for _, ci := range allNodes(ins, "insert_column_item") {
			cols = append(cols, fmt.Sprintf("%s@%d", strings.ToLower(spanStr(ci, sql)), ci.env.Span.Start))
		}
		var vals []string
		if vc := firstNode(ins, "values_clause"); vc != nil {
			for _, ae := range allNodes(vc, "a_expr") {
				// Collect top-level value expressions directly under expr_list.
				vals = append(vals, fmt.Sprintf("%s@%d", spanStr(ae, sql), ae.env.Span.Start))
			}
		}
		return fmt.Sprintf("Insert(rel=%s@%d, cols=[%s], vals=[%s])", relName, relLoc, strings.Join(cols, ", "), strings.Join(vals, ", ")), nil
	}
	if del := firstNode(root, "DeleteStmt"); del != nil {
		rel := firstNode(del, "relation_expr")
		if rel == nil {
			return "", fmt.Errorf("DeleteStmt missing relation_expr")
		}
		whereStr := "none"
		wc := firstNode(del, "where_or_current_clause")
		if wc == nil {
			wc = firstNode(del, "where_clause")
		}
		if wc != nil {
			if ae := firstNode(wc, "a_expr"); ae != nil {
				f, err := foldCSTExpr(ae, sql)
				if err != nil {
					return "", err
				}
				whereStr = f
			}
		}
		return fmt.Sprintf("Delete(rel=%s@%d, where=%s)", strings.ToLower(spanStr(rel, sql)), rel.env.Span.Start, whereStr), nil
	}
	if cr := firstNode(root, "CreateStmt"); cr != nil {
		qn := firstNode(cr, "qualified_name")
		if qn == nil {
			return "", fmt.Errorf("CreateStmt missing qualified_name")
		}
		var cols []string
		for _, cd := range allNodes(cr, "columnDef") {
			colID := firstNode(cd, "ColId")
			typ := firstNode(cd, "Typename")
			if colID == nil || typ == nil {
				return "", fmt.Errorf("CreateStmt columnDef missing ColId or Typename")
			}
			var cons []string
			for _, cc := range allNodes(cd, "ColConstraintElem") {
				kind := "OTHER"
				switch {
				case hasTokenKind(cc, "NOT") && hasTokenKind(cc, "NULL_P"):
					kind = "NOT_NULL"
				case hasTokenKind(cc, "NULL_P"):
					kind = "NULL"
				case hasTokenKind(cc, "CHECK"):
					kind = "CHECK"
				}
				cons = append(cons, fmt.Sprintf("%s@%d", kind, cc.env.Span.Start))
			}
			cols = append(cols, fmt.Sprintf("%s@%d:type@%d:cons=[%s]",
				strings.ToLower(spanStr(colID, sql)), colID.env.Span.Start, typ.env.Span.Start, strings.Join(cons, ", ")))
		}
		return fmt.Sprintf("Create(rel=%s@%d, cols=[%s])", strings.ToLower(spanStr(qn, sql)), qn.env.Span.Start, strings.Join(cols, ", ")), nil
	}
	if txn := firstNode(root, "TransactionStmtLegacy"); txn != nil {
		cmd, err := cstTxnCommand(txn)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Transaction(cmd=%s)", cmd), nil
	}
	if txn := firstNode(root, "TransactionStmt"); txn != nil {
		cmd, err := cstTxnCommand(txn)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Transaction(cmd=%s)", cmd), nil
	}
	if sel := firstNode(root, "SelectStmt"); sel != nil {
		var targets []string
		for _, te := range allNodes(sel, "target_el") {
			ae := firstNode(te, "a_expr")
			if ae == nil {
				targets = append(targets, fmt.Sprintf("%s@%d", spanStr(te, sql), te.env.Span.Start))
				continue
			}
			f, err := foldCSTExpr(ae, sql)
			if err != nil {
				return "", err
			}
			targets = append(targets, fmt.Sprintf("%s@%d", f, te.env.Span.Start))
		}
		var froms []string
		if fc := firstNode(sel, "from_clause"); fc != nil {
			for _, re := range allNodes(fc, "relation_expr") {
				froms = append(froms, fmt.Sprintf("%s@%d", strings.ToLower(spanStr(re, sql)), re.env.Span.Start))
			}
		}
		var orders []string
		if sc := firstNode(sel, "sort_clause"); sc != nil {
			for _, sb := range allNodes(sc, "sortby") {
				ae := firstNode(sb, "a_expr")
				val := spanStr(sb, sql)
				loc := sb.env.Span.Start
				if ae != nil {
					if f, err := foldCSTExpr(ae, sql); err == nil {
						val = f
						loc = ae.env.Span.Start
					}
				}
				nulls := ""
				if nf := firstNode(sb, "opt_nulls_order"); nf != nil {
					up := strings.ToUpper(leafTokensText(nf))
					if strings.Contains(up, "FIRST") {
						nulls = " NULLS FIRST"
					} else if strings.Contains(up, "LAST") {
						nulls = " NULLS LAST"
					}
				}
				orders = append(orders, fmt.Sprintf("%s@%d%s", val, loc, nulls))
			}
		}
		limitStr := "none"
		if sl := firstNode(sel, "select_limit"); sl != nil {
			if lc := firstNode(sl, "limit_clause"); lc != nil {
				if ae := firstNode(lc, "a_expr"); ae != nil {
					if f, err := foldCSTExpr(ae, sql); err == nil {
						limitStr = fmt.Sprintf("%s@%d", f, ae.env.Span.Start)
					}
				}
			}
		}
		return fmt.Sprintf("Select(targets=[%s], from=[%s], order=[%s], limit=%s)",
			strings.Join(targets, ", "), strings.Join(froms, ", "), strings.Join(orders, ", "), limitStr), nil
	}
	return "", fmt.Errorf("unrecognized dml-ddl-txn CST root")
}

func cstTxnCommand(n *Node) (string, error) {
	var found string
	var walk func(*Node)
	walk = func(cur *Node) {
		if cur == nil || found != "" {
			return
		}
		for _, tk := range cur.tokens {
			switch string(tk.Kind) {
			case "BEGIN_P":
				found = "BEGIN"
				return
			case "START":
				found = "START"
				return
			case "COMMIT", "END_P":
				found = "COMMIT"
				return
			case "ROLLBACK", "ABORT_P":
				found = "ROLLBACK"
				return
			}
		}
		for _, c := range cur.children {
			walk(c)
		}
	}
	walk(n)
	if found == "" {
		return "", fmt.Errorf("could not derive transaction command from CST node %s", n.env.Kind)
	}
	return found, nil
}

func spanStr(n *Node, sql string) string {
	return strings.TrimSpace(sql[n.env.Span.Start:n.env.Span.End])
}

func leafTokensText(n *Node) string {
	var parts []string
	var walk func(*Node)
	walk = func(cur *Node) {
		for _, tk := range cur.tokens {
			parts = append(parts, tk.Text)
		}
		for _, c := range cur.children {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(parts, " ")
}

func hasTokenKind(n *Node, kind string) bool {
	for _, tok := range n.tokens {
		if string(tok.Kind) == kind {
			return true
		}
	}
	return false
}

func opNameFromSymbol(sym string, quantified bool) string {
	switch sym {
	case "+":
		if quantified {
			return "AnyAdd"
		}
		return "Add"
	case "-":
		if quantified {
			return "AnySub"
		}
		return "Sub"
	case "*":
		if quantified {
			return "AnyMul"
		}
		return "Mul"
	case "/":
		if quantified {
			return "AnyDiv"
		}
		return "Div"
	case "^":
		if quantified {
			return "AnyExp"
		}
		return "Exp"
	case "=":
		if quantified {
			return "AnyEqual"
		}
		return "Equal"
	default:
		if quantified {
			return "AnyOp(" + sym + ")"
		}
		return "Op(" + sym + ")"
	}
}

func firstTokenStart(n *Node, kinds ...string) int {
	for _, tok := range n.tokens {
		for _, k := range kinds {
			if string(tok.Kind) == k {
				return tok.Span.Start
			}
		}
	}
	return -1
}

func tagLoc(name string, pos int, withLoc bool) string {
	if !withLoc || pos < 0 {
		return name
	}
	return fmt.Sprintf("%s@%d", name, pos)
}

func formatQualOpCallLoc(opName, lhs, rhs string, quantified bool, pos int, withLoc bool) string {
	if strings.Contains(opName, ".") {
		fn := "Op"
		if quantified {
			fn = "AnyOp"
		}
		return fmt.Sprintf("%s(%s, %s, %s)", tagLoc(fn, pos, withLoc), opName, lhs, rhs)
	}
	fn := opNameFromSymbol(opName, quantified)
	if withLoc && pos >= 0 {
		if idx := strings.IndexByte(fn, '('); idx >= 0 {
			fn = fmt.Sprintf("%s@%d%s", fn[:idx], pos, fn[idx:])
		} else {
			fn = fmt.Sprintf("%s@%d", fn, pos)
		}
	}
	return fmt.Sprintf("%s(%s, %s)", fn, lhs, rhs)
}

func formatQualOpCall(opName, lhs, rhs string, quantified bool) string {
	return formatQualOpCallLoc(opName, lhs, rhs, quantified, -1, false)
}

func stripParen(s string) string {
	for {
		idx := strings.Index(s, "Paren(")
		if idx < 0 {
			return s
		}
		depth := 0
		end := -1
		for i := idx + len("Paren("); i < len(s); i++ {
			if s[i] == '(' {
				depth++
			} else if s[i] == ')' {
				if depth == 0 {
					end = i
					break
				}
				depth--
			}
		}
		if end < 0 {
			return s
		}
		s = s[:idx] + s[idx+len("Paren("):end] + s[end+1:]
	}
}

func foldCST(root *Node, sql, category, wantRoot string) (string, error) {
	return foldCSTLoc(root, sql, category, wantRoot, false)
}

func foldCSTLoc(root *Node, sql, category, wantRoot string, withLoc bool) (string, error) {
	if category == "dml-ddl-txn" {
		if firstNode(root, wantRoot) == nil {
			return "", fmt.Errorf("missing expected root node %s", wantRoot)
		}
		return wantRoot, nil
	}
	if category == "update-prec" {
		upd := firstNode(root, "UpdateStmt")
		if upd == nil {
			return "", fmt.Errorf("missing UpdateStmt")
		}
		relOpt := firstNode(upd, "relation_expr_opt_alias__before_SET")
		if relOpt == nil {
			relOpt = firstNode(upd, "relation_expr_opt_alias")
		}
		if relOpt == nil {
			return "", fmt.Errorf("missing relation_expr_opt_alias")
		}
		relExpr := firstNode(relOpt, "relation_expr")
		if relExpr == nil {
			return "", fmt.Errorf("missing relation_expr")
		}
		table := spanStr(relExpr, sql)
		alias := "none"
		for _, c := range relOpt.children {
			k := string(c.env.Kind)
			if k == "ColId" || k == "ColId_except_SET" {
				alias = strings.ToLower(spanStr(c, sql))
				break
			}
		}
		col := ""
		if setTgt := firstNode(upd, "set_target"); setTgt != nil {
			col = strings.ToLower(spanStr(setTgt, sql))
		}
		if col == "set" {
			return fmt.Sprintf("Update(table=%s, alias=%s, col=%s)", table, alias, col), nil
		}
		return fmt.Sprintf("Update(table=%s, alias=%s)", table, alias), nil
	}
	if category == "join" {
		fromClause := firstNode(root, "from_clause")
		if fromClause == nil {
			return "", fmt.Errorf("missing from_clause")
		}
		tr := firstNode(fromClause, "table_ref")
		if tr == nil {
			return "", fmt.Errorf("missing table_ref")
		}
		return foldCSTJoin(tr, sql)
	}
	if category == "set-op" {
		if ss := firstNode(root, "simple_select"); ss != nil {
			return foldCSTSelect(ss, sql)
		}
		if swp := firstNode(root, "select_with_parens"); swp != nil {
			return foldCSTSelect(swp, sql)
		}
		return "", fmt.Errorf("missing simple_select/select_with_parens")
	}
	te := firstNode(root, "target_el")
	if te == nil {
		return "", fmt.Errorf("missing target_el")
	}
	ae := firstNode(te, "a_expr")
	if ae == nil {
		return "", fmt.Errorf("missing a_expr in target_el")
	}
	return foldCSTExprLoc(ae, sql, withLoc)
}

func foldCSTJoin(n *Node, sql string) (string, error) {
	k := string(n.env.Kind)
	switch k {
	case "table_ref":
		if len(n.children) == 0 {
			return "", fmt.Errorf("empty table_ref")
		}
		acc, err := foldCSTJoin(n.children[0], sql)
		if err != nil {
			return "", err
		}
		for _, rest := range n.children[1:] {
			acc, err = applyCSTJoinTail(acc, rest, sql)
			if err != nil {
				return "", err
			}
		}
		return acc, nil
	case "table_ref__atom":
		if jt := firstNode(n, "joined_table"); jt != nil {
			return foldCSTJoin(jt, sql)
		}
		if rel := firstNode(n, "relation_expr"); rel != nil {
			return strings.ToLower(spanStr(rel, sql)), nil
		}
		return strings.ToLower(spanStr(n, sql)), nil
	case "joined_table":
		if len(n.children) == 1 {
			return foldCSTJoin(n.children[0], sql)
		}
		acc, err := foldCSTJoin(n.children[0], sql)
		if err != nil {
			return "", err
		}
		for _, rest := range n.children[1:] {
			acc, err = applyCSTJoinTail(acc, rest, sql)
			if err != nil {
				return "", err
			}
		}
		return acc, nil
	default:
		return "", fmt.Errorf("unexpected join node %s", k)
	}
}

func applyCSTJoinTail(acc string, n *Node, sql string) (string, error) {
	k := string(n.env.Kind)
	switch k {
	case "table_ref__join_seq", "table_ref__join_tail_seq":
		var err error
		for _, c := range n.children {
			acc, err = applyCSTJoinTail(acc, c, sql)
			if err != nil {
				return "", err
			}
		}
		return acc, nil
	case "table_ref__join_tail":
		for _, c := range n.children {
			ck := string(c.env.Kind)
			if ck == "table_ref" || ck == "table_ref__atom" {
				rhs, err := foldCSTJoin(c, sql)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("Join(%s, %s)", acc, rhs), nil
			}
		}
		return "", fmt.Errorf("table_ref__join_tail missing rhs")
	default:
		return "", fmt.Errorf("unexpected join tail node %s", k)
	}
}

func foldCSTSelect(n *Node, sql string) (string, error) {
	k := string(n.env.Kind)
	switch {
	case k == "select_with_parens":
		for _, c := range n.children {
			ck := string(c.env.Kind)
			if ck == "select_no_parens" || ck == "select_with_parens" || ck == "select_clause" || ck == "simple_select" {
				inner, err := foldCSTSelect(c, sql)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("Paren(%s)", inner), nil
			}
		}
		return "", fmt.Errorf("select_with_parens missing inner select")
	case k == "select_no_parens":
		for _, c := range n.children {
			ck := string(c.env.Kind)
			if ck == "simple_select" || ck == "select_clause" || ck == "select_with_parens" {
				return foldCSTSelect(c, sql)
			}
		}
		return "", fmt.Errorf("select_no_parens missing inner select")
	case k == "simple_select__base":
		ae := firstNode(n, "a_expr")
		if ae == nil {
			return spanStr(n, sql), nil
		}
		v, err := foldCSTExpr(ae, sql)
		if err != nil {
			return "", err
		}
		return "SELECT " + v, nil
	case k == "select_clause" || k == "select_clause__atom" || k == "simple_select" || strings.HasPrefix(k, "select_clause__tier_"):
		if len(n.children) == 0 {
			return "", fmt.Errorf("empty select node %s", k)
		}
		acc, err := foldCSTSelect(n.children[0], sql)
		if err != nil {
			return "", err
		}
		for _, rest := range n.children[1:] {
			acc, err = applyCSTSelectTail(acc, rest, sql)
			if err != nil {
				return "", err
			}
		}
		return acc, nil
	default:
		return "", fmt.Errorf("unexpected select node %s", k)
	}
}

func applyCSTSelectTail(acc string, n *Node, sql string) (string, error) {
	k := string(n.env.Kind)
	if strings.HasSuffix(k, "_tail") {
		var err error
		for _, c := range n.children {
			acc, err = applyCSTSelectTail(acc, c, sql)
			if err != nil {
				return "", err
			}
		}
		return acc, nil
	}
	if strings.HasSuffix(k, "_step") {
		op := ""
		if hasTokenKind(n, "UNION") {
			op = "Union"
			if hasTokenKind(n, "ALL") {
				op = "UnionAll"
			} else {
				for _, c := range n.children {
					ck := string(c.env.Kind)
					if !strings.HasPrefix(ck, "select_clause") && ck != "simple_select" && ck != "select_with_parens" && strings.EqualFold(leafTokensText(c), "ALL") {
						op = "UnionAll"
						break
					}
				}
			}
		} else if hasTokenKind(n, "INTERSECT") {
			op = "Intersect"
		} else if hasTokenKind(n, "EXCEPT") {
			op = "Except"
		}
		var rhsNode *Node
		for i := len(n.children) - 1; i >= 0; i-- {
			ck := string(n.children[i].env.Kind)
			if strings.HasPrefix(ck, "select_clause") || ck == "simple_select" || ck == "select_with_parens" {
				rhsNode = n.children[i]
				break
			}
		}
		if op == "" || rhsNode == nil {
			return "", fmt.Errorf("incomplete select step %s (op=%q)", k, op)
		}
		rhs, err := foldCSTSelect(rhsNode, sql)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s(%s, %s)", op, acc, rhs), nil
	}
	return "", fmt.Errorf("unexpected select tail node %s", k)
}

func extractQualOpName(n *Node, sql string) string {
	s := strings.TrimSpace(spanStr(n, sql))
	if strings.HasPrefix(strings.ToUpper(s), "OPERATOR") {
		if l := strings.IndexByte(s, '('); l >= 0 {
			if r := strings.LastIndexByte(s, ')'); r > l {
				inner := strings.TrimSpace(s[l+1 : r])
				inner = strings.ReplaceAll(inner, " ", "")
				return inner
			}
		}
	}
	return s
}

func foldCSTExpr(n *Node, sql string) (string, error) {
	return foldCSTExprLoc(n, sql, false)
}

func foldCSTExprLoc(n *Node, sql string, withLoc bool) (string, error) {
	k := string(n.env.Kind)
	if k == "c_expr" {
		if hasTokenKind(n, "(") && hasTokenKind(n, ")") {
			if len(n.children) == 1 && string(n.children[0].env.Kind) == "a_expr" {
				inner, err := foldCSTExprLoc(n.children[0], sql, withLoc)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("Paren(%s)", inner), nil
			}
		}
		if hasTokenKind(n, "ARRAY") {
			return strings.ReplaceAll(spanStr(n, sql), " ", ""), nil
		}
		if swp := directChild(n, "select_with_parens"); swp != nil {
			s := strings.TrimSpace(spanStr(swp, sql))
			if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
				s = strings.TrimSpace(s[1 : len(s)-1])
			}
			return s, nil
		}
		if txt := leafTokensText(n); txt != "" {
			return txt, nil
		}
		return spanStr(n, sql), nil
	}
	if k == "a_expr__not_prefix" || ((hasTokenKind(n, "NOT") || hasTokenKind(n, "NOT_LA")) && len(n.children) == 1 && !hasTokenKind(n, "IS")) {
		if len(n.children) != 1 {
			return "", fmt.Errorf("not_prefix expects 1 child, got %d", len(n.children))
		}
		inner, err := foldCSTExprLoc(n.children[0], sql, withLoc)
		if err != nil {
			return "", err
		}
		pos := firstTokenStart(n, "NOT", "NOT_LA")
		return fmt.Sprintf("%s(%s)", tagLoc("Not", pos, withLoc), inner), nil
	}
	if k == "a_expr__op_prefix_pure" || k == "a_expr__op_prefix_rhs" || k == "b_expr__op_prefix" {
		if len(n.children) != 2 {
			return "", fmt.Errorf("%s expects 2 children, got %d", k, len(n.children))
		}
		op := extractQualOpName(n.children[0], sql)
		rhs, err := foldCSTExprLoc(n.children[1], sql, withLoc)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s(%s, %s)", tagLoc("Prefix", n.children[0].env.Span.Start, withLoc), op, rhs), nil
	}
	if strings.Contains(k, "Postfix") {
		if len(n.children) == 0 {
			return "", fmt.Errorf("empty postfix %s", k)
		}
		lhs, err := foldCSTExprLoc(n.children[0], sql, withLoc)
		if err != nil {
			return "", err
		}
		if hasTokenKind(n, "TYPECAST") {
			typ := spanStr(n.children[len(n.children)-1], sql)
			return fmt.Sprintf("%s(%s, %s)", tagLoc("TypeCast", firstTokenStart(n, "TYPECAST"), withLoc), lhs, typ), nil
		}
		if hasTokenKind(n, "AT") && hasTokenKind(n, "TIME") {
			rhs, err := foldCSTExprLoc(n.children[len(n.children)-1], sql, withLoc)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%s(%s, %s)", tagLoc("TimeZone", firstTokenStart(n, "AT"), withLoc), lhs, rhs), nil
		}
		return "", fmt.Errorf("unhandled expr postfix %s (%q)", k, spanStr(n, sql))
	}
	if strings.Contains(k, "Infix") {
		if len(n.children) != 2 || len(n.tokens) == 0 {
			return "", fmt.Errorf("bad infix %s: children=%d tokens=%d", k, len(n.children), len(n.tokens))
		}
		lhs, err := foldCSTExprLoc(n.children[0], sql, withLoc)
		if err != nil {
			return "", err
		}
		rhs, err := foldCSTExprLoc(n.children[1], sql, withLoc)
		if err != nil {
			return "", err
		}
		return formatQualOpCallLoc(string(n.tokens[0].Kind), lhs, rhs, false, n.tokens[0].Span.Start, withLoc), nil
	}
	if strings.Contains(k, "Prefix") {
		if len(n.children) != 1 || len(n.tokens) == 0 {
			return "", fmt.Errorf("bad prefix %s", k)
		}
		rhs, err := foldCSTExprLoc(n.children[0], sql, withLoc)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s(%s, %s)", tagLoc("Prefix", n.tokens[0].Span.Start, withLoc), n.tokens[0].Text, rhs), nil
	}
	if len(n.children) == 0 {
		if txt := leafTokensText(n); txt != "" {
			return txt, nil
		}
		return spanStr(n, sql), nil
	}
	if hasTokenKind(n, "BETWEEN") {
		notBetween := hasTokenKind(n, "NOT_LA")
		if len(n.children) < 3 {
			return "", fmt.Errorf("BETWEEN node %s has %d children", k, len(n.children))
		}
		lhs, err := foldCSTExprLoc(n.children[0], sql, withLoc)
		if err != nil {
			return "", err
		}
		lo, err := foldCSTExprLoc(n.children[1], sql, withLoc)
		if err != nil {
			return "", err
		}
		hi, err := foldCSTExprLoc(n.children[2], sql, withLoc)
		if err != nil {
			return "", err
		}
		fn := "Between"
		pos := firstTokenStart(n, "BETWEEN")
		if notBetween {
			fn = "NotBetween"
			pos = firstTokenStart(n, "NOT_LA")
		}
		acc := fmt.Sprintf("%s(%s, %s, %s)", tagLoc(fn, pos, withLoc), lhs, lo, hi)
		for _, extra := range n.children[3:] {
			acc, err = applyCSTExprTailLoc(acc, extra, sql, withLoc)
			if err != nil {
				return "", err
			}
		}
		return acc, nil
	}
	if hasTokenKind(n, "IS") && hasTokenKind(n, "DISTINCT") {
		if len(n.children) < 2 {
			return "", fmt.Errorf("IS DISTINCT node %s has %d children", k, len(n.children))
		}
		lhs, err := foldCSTExprLoc(n.children[0], sql, withLoc)
		if err != nil {
			return "", err
		}
		rhs, err := foldCSTExprLoc(n.children[1], sql, withLoc)
		if err != nil {
			return "", err
		}
		fn := "IsDistinctFrom"
		if hasTokenKind(n, "NOT") {
			fn = "IsNotDistinctFrom"
		}
		acc := fmt.Sprintf("%s(%s, %s)", tagLoc(fn, firstTokenStart(n, "IS"), withLoc), lhs, rhs)
		for _, extra := range n.children[2:] {
			acc, err = applyCSTExprTailLoc(acc, extra, sql, withLoc)
			if err != nil {
				return "", err
			}
		}
		return acc, nil
	}
	if hasTokenKind(n, "IN_P") {
		notIn := hasTokenKind(n, "NOT_LA")
		lhs, err := foldCSTExprLoc(n.children[0], sql, withLoc)
		if err != nil {
			return "", err
		}
		el := firstNode(n, "expr_list")
		if el == nil {
			return "", fmt.Errorf("IN node %s missing expr_list", k)
		}
		items := foldCSTExprListLoc(el, sql, withLoc)
		fn := "In"
		pos := firstTokenStart(n, "IN_P")
		if notIn {
			fn = "NotIn"
			pos = firstTokenStart(n, "NOT_LA")
		}
		acc := fmt.Sprintf("%s(%s, [%s])", tagLoc(fn, pos, withLoc), lhs, strings.Join(items, ", "))
		for _, extra := range n.children[1:] {
			if string(extra.env.Kind) == "in_expr" || string(extra.env.Kind) == "expr_list" {
				continue
			}
			acc, err = applyCSTExprTailLoc(acc, extra, sql, withLoc)
			if err != nil {
				return "", err
			}
		}
		return acc, nil
	}
	if hasTokenKind(n, "AND") || hasTokenKind(n, "OR") {
		lhs, err := foldCSTExprLoc(n.children[0], sql, withLoc)
		if err != nil {
			return "", err
		}
		rhs, err := foldCSTExprLoc(n.children[1], sql, withLoc)
		if err != nil {
			return "", err
		}
		fn := "And"
		pos := firstTokenStart(n, "AND")
		if hasTokenKind(n, "OR") {
			fn = "Or"
			pos = firstTokenStart(n, "OR")
		}
		return fmt.Sprintf("%s(%s, %s)", tagLoc(fn, pos, withLoc), lhs, rhs), nil
	}
	if op, pos := directBinaryOpWithStart(n); len(n.children) >= 2 && op != "" {
		lhs, err := foldCSTExprLoc(n.children[0], sql, withLoc)
		if err != nil {
			return "", err
		}
		rhs, err := foldCSTExprLoc(n.children[1], sql, withLoc)
		if err != nil {
			return "", err
		}
		acc := formatQualOpCallLoc(op, lhs, rhs, false, pos, withLoc)
		for _, extra := range n.children[2:] {
			acc, err = applyCSTExprTailLoc(acc, extra, sql, withLoc)
			if err != nil {
				return "", err
			}
		}
		return acc, nil
	}

	acc, err := foldCSTExprLoc(n.children[0], sql, withLoc)
	if err != nil {
		return "", err
	}
	for _, tail := range n.children[1:] {
		acc, err = applyCSTExprTailLoc(acc, tail, sql, withLoc)
		if err != nil {
			return "", err
		}
	}
	return acc, nil
}

func directBinaryOpWithStart(n *Node) (string, int) {
	for _, tok := range n.tokens {
		switch string(tok.Kind) {
		case "=", "<", ">", "+", "-", "*", "/", "%", "^":
			return string(tok.Kind), tok.Span.Start
		}
	}
	return "", -1
}

func foldCSTExprListLoc(n *Node, sql string, withLoc bool) []string {
	var out []string
	for _, c := range n.children {
		if string(c.env.Kind) == "a_expr" {
			v, err := foldCSTExprLoc(c, sql, withLoc)
			if err == nil {
				out = append(out, v)
			}
		} else {
			out = append(out, foldCSTExprListLoc(c, sql, withLoc)...)
		}
	}
	return out
}

func applyCSTExprTailLoc(acc string, n *Node, sql string, withLoc bool) (string, error) {
	k := string(n.env.Kind)
	if st := directChild(n, "sub_type"); st != nil {
		opSym := ""
		opPos := -1
		if hasTokenKind(n, "OPERATOR") {
			opPos = firstTokenStart(n, "OPERATOR")
			if ao := directChild(n, "any_operator"); ao != nil {
				opSym = strings.ReplaceAll(spanStr(ao, sql), " ", "")
			}
		}
		if opSym == "" {
			for _, c := range n.children {
				ck := string(c.env.Kind)
				if strings.Contains(ck, "subquery_Op") || strings.Contains(ck, "subq_op") || ck == "qual_Op" {
					opSym = extractQualOpName(c, sql)
					opPos = c.env.Span.Start
					break
				}
			}
		}
		if opSym == "" {
			opSym, opPos = directBinaryOpWithStart(n)
		}
		if opSym == "" {
			return "", fmt.Errorf("quantified tail %s missing operator (%q)", k, spanStr(n, sql))
		}
		rhs := ""
		if swp := directChild(n, "select_with_parens"); swp != nil {
			s := strings.TrimSpace(spanStr(swp, sql))
			if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
				s = strings.TrimSpace(s[1 : len(s)-1])
			}
			rhs = s
		} else if ae := directChild(n, "a_expr"); ae != nil {
			var err error
			rhs, err = foldCSTExprLoc(ae, sql, withLoc)
			if err != nil {
				return "", err
			}
		} else {
			return "", fmt.Errorf("quantified tail %s missing rhs (%q)", k, spanStr(n, sql))
		}
		return formatQualOpCallLoc(opSym, acc, rhs, true, opPos, withLoc), nil
	}
	if hasTokenKind(n, "IS") && hasTokenKind(n, "NULL_P") || hasTokenKind(n, "ISNULL") || hasTokenKind(n, "NOTNULL") {
		pos := firstTokenStart(n, "IS", "ISNULL", "NOTNULL")
		return fmt.Sprintf("%s(%s)", tagLoc("NullTest", pos, withLoc), acc), nil
	}
	if hasTokenKind(n, "IS") && hasTokenKind(n, "DISTINCT") {
		rhs, err := foldCSTExprLoc(n.children[len(n.children)-1], sql, withLoc)
		if err != nil {
			return "", err
		}
		fn := "IsDistinctFrom"
		if hasTokenKind(n, "NOT") {
			fn = "IsNotDistinctFrom"
		}
		return fmt.Sprintf("%s(%s, %s)", tagLoc(fn, firstTokenStart(n, "IS"), withLoc), acc, rhs), nil
	}
	if hasTokenKind(n, "BETWEEN") {
		notBetween := hasTokenKind(n, "NOT_LA")
		if len(n.children) < 2 {
			return "", fmt.Errorf("BETWEEN tail %s has %d children", k, len(n.children))
		}
		lo, err := foldCSTExprLoc(n.children[0], sql, withLoc)
		if err != nil {
			return "", err
		}
		hi, err := foldCSTExprLoc(n.children[1], sql, withLoc)
		if err != nil {
			return "", err
		}
		fn := "Between"
		pos := firstTokenStart(n, "BETWEEN")
		if notBetween {
			fn = "NotBetween"
			pos = firstTokenStart(n, "NOT_LA")
		}
		return fmt.Sprintf("%s(%s, %s, %s)", tagLoc(fn, pos, withLoc), acc, lo, hi), nil
	}
	if hasTokenKind(n, "LIKE") && hasTokenKind(n, "ESCAPE") {
		if len(n.children) < 2 {
			return "", fmt.Errorf("LIKE ESCAPE tail %s has %d children", k, len(n.children))
		}
		pat, err := foldCSTExprLoc(n.children[0], sql, withLoc)
		if err != nil {
			return "", err
		}
		esc, err := foldCSTExprLoc(n.children[1], sql, withLoc)
		if err != nil {
			return "", err
		}
		fn := "LikeEscape"
		pos := firstTokenStart(n, "LIKE")
		if hasTokenKind(n, "NOT_LA") {
			fn = "NotLikeEscape"
			pos = firstTokenStart(n, "NOT_LA")
		}
		return fmt.Sprintf("%s(%s, %s, %s)", tagLoc(fn, pos, withLoc), acc, pat, esc), nil
	}
	if hasTokenKind(n, "IN_P") {
		notIn := hasTokenKind(n, "NOT_LA")
		el := firstNode(n, "expr_list")
		if el == nil {
			return "", fmt.Errorf("IN tail %s missing expr_list", k)
		}
		items := foldCSTExprListLoc(el, sql, withLoc)
		fn := "In"
		pos := firstTokenStart(n, "IN_P")
		if notIn {
			fn = "NotIn"
			pos = firstTokenStart(n, "NOT_LA")
		}
		return fmt.Sprintf("%s(%s, [%s])", tagLoc(fn, pos, withLoc), acc, strings.Join(items, ", ")), nil
	}
	if hasTokenKind(n, "TYPECAST") {
		typ := spanStr(n.children[len(n.children)-1], sql)
		return fmt.Sprintf("%s(%s, %s)", tagLoc("TypeCast", firstTokenStart(n, "TYPECAST"), withLoc), acc, typ), nil
	}
	if hasTokenKind(n, "AT") && hasTokenKind(n, "TIME") {
		rhs, err := foldCSTExprLoc(n.children[len(n.children)-1], sql, withLoc)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s(%s, %s)", tagLoc("TimeZone", firstTokenStart(n, "AT"), withLoc), acc, rhs), nil
	}
	if hasTokenKind(n, "AND") || hasTokenKind(n, "OR") {
		rhs, err := foldCSTExprLoc(n.children[len(n.children)-1], sql, withLoc)
		if err != nil {
			return "", err
		}
		fn := "And"
		pos := firstTokenStart(n, "AND")
		if hasTokenKind(n, "OR") {
			fn = "Or"
			pos = firstTokenStart(n, "OR")
		}
		return fmt.Sprintf("%s(%s, %s)", tagLoc(fn, pos, withLoc), acc, rhs), nil
	}
	if qop := directChild(n, "qual_Op"); qop != nil {
		rhs, err := foldCSTExprLoc(n.children[len(n.children)-1], sql, withLoc)
		if err != nil {
			return "", err
		}
		return formatQualOpCallLoc(extractQualOpName(qop, sql), acc, rhs, false, qop.env.Span.Start, withLoc), nil
	}
	if op, pos := directBinaryOpWithStart(n); op != "" {
		rhs, err := foldCSTExprLoc(n.children[len(n.children)-1], sql, withLoc)
		if err != nil {
			return "", err
		}
		return formatQualOpCallLoc(op, acc, rhs, false, pos, withLoc), nil
	}
	if len(n.children) > 0 {
		var err error
		for _, c := range n.children {
			acc, err = applyCSTExprTailLoc(acc, c, sql, withLoc)
			if err != nil {
				return "", err
			}
		}
		return acc, nil
	}
	return "", fmt.Errorf("unhandled tail node %s (%q)", k, spanStr(n, sql))
}

// --- PostgreSQL 18.0 rawprobe nodeToString() parser & canonical folder ---

type pgVal struct {
	kind    string
	nodeTyp string
	subkind string
	fields  map[string]*pgVal
	list    []*pgVal
	atom    string
}

type pgParser struct {
	s string
	i int
}

func (pp *pgParser) skipWS() {
	for pp.i < len(pp.s) && (pp.s[pp.i] == ' ' || pp.s[pp.i] == '\t' || pp.s[pp.i] == '\r' || pp.s[pp.i] == '\n') {
		pp.i++
	}
}

func (pp *pgParser) parseVal() (*pgVal, error) {
	pp.skipWS()
	if pp.i >= len(pp.s) {
		return nil, fmt.Errorf("unexpected EOF in rawprobe output")
	}
	switch pp.s[pp.i] {
	case '{':
		pp.i++
		pp.skipWS()
		typ := pp.readWord()
		node := &pgVal{kind: "node", nodeTyp: typ, fields: map[string]*pgVal{}}
		pp.skipWS()
		if pp.i < len(pp.s) && pp.s[pp.i] != ':' && pp.s[pp.i] != '}' {
			node.subkind = pp.readWord()
		}
		for {
			pp.skipWS()
			if pp.i >= len(pp.s) {
				return nil, fmt.Errorf("unterminated {%s", typ)
			}
			if pp.s[pp.i] == '}' {
				pp.i++
				return node, nil
			}
			if pp.s[pp.i] != ':' {
				return nil, fmt.Errorf("expected :field in {%s at %q", typ, pp.s[pp.i:min(len(pp.s), pp.i+20)])
			}
			pp.i++
			fname := pp.readWord()
			val, err := pp.parseVal()
			if err != nil {
				return nil, err
			}
			node.fields[fname] = val
		}
	case '(':
		pp.i++
		list := &pgVal{kind: "list"}
		for {
			pp.skipWS()
			if pp.i >= len(pp.s) {
				return nil, fmt.Errorf("unterminated list")
			}
			if pp.s[pp.i] == ')' {
				pp.i++
				return list, nil
			}
			el, err := pp.parseVal()
			if err != nil {
				return nil, err
			}
			list.list = append(list.list, el)
		}
	default:
		w := pp.readWord()
		if w == "<>" {
			return &pgVal{kind: "nil"}, nil
		}
		if len(w) >= 2 && w[0] == '"' && w[len(w)-1] == '"' {
			w = w[1 : len(w)-1]
		}
		return &pgVal{kind: "atom", atom: w}, nil
	}
}

func (pp *pgParser) readWord() string {
	var b strings.Builder
	for pp.i < len(pp.s) {
		c := pp.s[pp.i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '{' || c == '}' || c == '(' || c == ')' {
			break
		}
		if c == '\\' && pp.i+1 < len(pp.s) {
			pp.i++
			b.WriteByte(pp.s[pp.i])
			pp.i++
			continue
		}
		b.WriteByte(c)
		pp.i++
	}
	return b.String()
}

func pgStringList(v *pgVal) []string {
	if v == nil || v.kind != "list" {
		return nil
	}
	out := make([]string, 0, len(v.list))
	for _, el := range v.list {
		out = append(out, strings.ReplaceAll(el.atom, "\\ ", " "))
	}
	return out
}

func foldRawprobe(out, category string) (string, error) {
	return foldRawprobeLoc(out, category, false)
}

func foldRawprobeLoc(out, category string, withLoc bool) (string, error) {
	pp := &pgParser{s: strings.TrimSpace(out)}
	top, err := pp.parseVal()
	if err != nil {
		return "", err
	}
	if top.kind != "list" || len(top.list) != 1 || top.list[0].nodeTyp != "RAWSTMT" {
		return "", fmt.Errorf("unexpected rawprobe top: %+v", top)
	}
	stmt := top.list[0].fields["stmt"]
	if stmt == nil || stmt.kind != "node" {
		return "", fmt.Errorf("missing RAWSTMT.stmt")
	}
	if category == "dml-ddl-txn" {
		return foldRawprobeDMLDDLTxn(stmt)
	}
	if category == "update-prec" {
		if stmt.nodeTyp != "UPDATESTMT" {
			return "", fmt.Errorf("expected UPDATESTMT, got %s", stmt.nodeTyp)
		}
		rel := stmt.fields["relation"]
		table := rel.fields["relname"].atom
		alias := "none"
		if al := rel.fields["alias"]; al != nil && al.kind == "node" {
			alias = al.fields["aliasname"].atom
		}
		col := ""
		if tl := stmt.fields["targetList"]; tl != nil && tl.kind == "list" && len(tl.list) > 0 {
			col = tl.list[0].fields["name"].atom
		}
		if col == "set" {
			return fmt.Sprintf("Update(table=%s, alias=%s, col=%s)", table, alias, col), nil
		}
		return fmt.Sprintf("Update(table=%s, alias=%s)", table, alias), nil
	}
	if category == "join" {
		fc := stmt.fields["fromClause"]
		if fc == nil || fc.kind != "list" || len(fc.list) != 1 {
			return "", fmt.Errorf("unexpected fromClause")
		}
		return foldRawprobeJoin(fc.list[0])
	}
	if category == "set-op" {
		return foldRawprobeSelect(stmt)
	}
	tl := stmt.fields["targetList"]
	if tl == nil || tl.kind != "list" || len(tl.list) != 1 {
		return "", fmt.Errorf("unexpected targetList")
	}
	val := tl.list[0].fields["val"]
	return foldRawprobeExprLoc(val, withLoc)
}

func foldRawprobeJoin(v *pgVal) (string, error) {
	switch v.nodeTyp {
	case "RANGEVAR":
		return v.fields["relname"].atom, nil
	case "JOINEXPR":
		l, err := foldRawprobeJoin(v.fields["larg"])
		if err != nil {
			return "", err
		}
		r, err := foldRawprobeJoin(v.fields["rarg"])
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Join(%s, %s)", l, r), nil
	default:
		return "", fmt.Errorf("unexpected join node %s", v.nodeTyp)
	}
}

func foldRawprobeSelect(v *pgVal) (string, error) {
	if v.nodeTyp != "SELECTSTMT" {
		return "", fmt.Errorf("expected SELECTSTMT, got %s", v.nodeTyp)
	}
	op := v.fields["op"].atom
	if op == "0" {
		tl := v.fields["targetList"]
		e, err := foldRawprobeExpr(tl.list[0].fields["val"])
		if err != nil {
			return "", err
		}
		return "SELECT " + e, nil
	}
	l, err := foldRawprobeSelect(v.fields["larg"])
	if err != nil {
		return "", err
	}
	r, err := foldRawprobeSelect(v.fields["rarg"])
	if err != nil {
		return "", err
	}
	all := v.fields["all"].atom == "true"
	switch op {
	case "1":
		if all {
			return fmt.Sprintf("UnionAll(%s, %s)", l, r), nil
		}
		return fmt.Sprintf("Union(%s, %s)", l, r), nil
	case "2":
		return fmt.Sprintf("Intersect(%s, %s)", l, r), nil
	case "3":
		return fmt.Sprintf("Except(%s, %s)", l, r), nil
	default:
		return "", fmt.Errorf("unknown setop %s", op)
	}
}

func pgLocInt(v *pgVal) int {
	if v == nil || v.fields["location"] == nil || v.fields["location"].kind != "atom" {
		return -1
	}
	n, err := strconv.Atoi(v.fields["location"].atom)
	if err != nil {
		return -1
	}
	return n
}

func foldRawprobeExpr(v *pgVal) (string, error) {
	return foldRawprobeExprLoc(v, false)
}

func foldRawprobeExprLoc(v *pgVal, withLoc bool) (string, error) {
	loc := pgLocInt(v)
	switch v.nodeTyp {
	case "A_CONST":
		val := v.fields["val"]
		if val.atom == "true" || val.atom == "false" {
			return val.atom, nil
		}
		if len(val.atom) > 0 && val.atom[0] >= '0' && val.atom[0] <= '9' {
			return val.atom, nil
		}
		return "'" + val.atom + "'", nil
	case "COLUMNREF":
		return strings.Join(pgStringList(v.fields["fields"]), "."), nil
	case "A_ARRAYEXPR":
		elems := v.fields["elements"].list
		parts := make([]string, len(elems))
		for i, el := range elems {
			s, err := foldRawprobeExprLoc(el, withLoc)
			if err != nil {
				return "", err
			}
			parts[i] = s
		}
		return "ARRAY[" + strings.Join(parts, ",") + "]", nil
	case "NULLTEST":
		arg, err := foldRawprobeExprLoc(v.fields["arg"], withLoc)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s(%s)", tagLoc("NullTest", loc, withLoc), arg), nil
	case "TYPECAST":
		arg, err := foldRawprobeExprLoc(v.fields["arg"], withLoc)
		if err != nil {
			return "", err
		}
		names := pgStringList(v.fields["typeName"].fields["names"])
		typ := names[len(names)-1]
		if typ == "int4" {
			typ = "integer"
		}
		return fmt.Sprintf("%s(%s, %s)", tagLoc("TypeCast", loc, withLoc), arg, typ), nil
	case "FUNCCALL":
		names := pgStringList(v.fields["funcname"])
		if len(names) > 0 && names[len(names)-1] == "timezone" {
			args := v.fields["args"].list
			tz, err := foldRawprobeExprLoc(args[0], withLoc)
			if err != nil {
				return "", err
			}
			expr, err := foldRawprobeExprLoc(args[1], withLoc)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%s(%s, %s)", tagLoc("TimeZone", loc, withLoc), expr, tz), nil
		}
		return "", fmt.Errorf("unexpected FUNCCALL %v", names)
	case "BOOLEXPR":
		op := v.fields["boolop"].atom
		args := v.fields["args"].list
		if op == "not" {
			inner, err := foldRawprobeExprLoc(args[0], withLoc)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%s(%s)", tagLoc("Not", loc, withLoc), inner), nil
		}
		l, err := foldRawprobeExprLoc(args[0], withLoc)
		if err != nil {
			return "", err
		}
		r, err := foldRawprobeExprLoc(args[1], withLoc)
		if err != nil {
			return "", err
		}
		if op == "and" {
			return fmt.Sprintf("%s(%s, %s)", tagLoc("And", loc, withLoc), l, r), nil
		}
		return fmt.Sprintf("%s(%s, %s)", tagLoc("Or", loc, withLoc), l, r), nil
	case "SUBLINK":
		op := strings.Join(pgStringList(v.fields["operName"]), ".")
		lhs, err := foldRawprobeExprLoc(v.fields["testexpr"], withLoc)
		if err != nil {
			return "", err
		}
		sub, err := foldRawprobeSelect(v.fields["subselect"])
		if err != nil {
			return "", err
		}
		return formatQualOpCallLoc(op, lhs, sub, true, loc, withLoc), nil
	case "A_EXPR":
		names := pgStringList(v.fields["name"])
		op := strings.Join(names, ".")
		switch v.subkind {
		case "BETWEEN", "NOT_BETWEEN":
			lhs, err := foldRawprobeExprLoc(v.fields["lexpr"], withLoc)
			if err != nil {
				return "", err
			}
			lo, err := foldRawprobeExprLoc(v.fields["rexpr"].list[0], withLoc)
			if err != nil {
				return "", err
			}
			hi, err := foldRawprobeExprLoc(v.fields["rexpr"].list[1], withLoc)
			if err != nil {
				return "", err
			}
			fn := "Between"
			if v.subkind == "NOT_BETWEEN" {
				fn = "NotBetween"
			}
			return fmt.Sprintf("%s(%s, %s, %s)", tagLoc(fn, loc, withLoc), lhs, lo, hi), nil
		case "LIKE":
			lhs, err := foldRawprobeExprLoc(v.fields["lexpr"], withLoc)
			if err != nil {
				return "", err
			}
			rexpr := v.fields["rexpr"]
			if rexpr.nodeTyp == "FUNCCALL" {
				names := pgStringList(rexpr.fields["funcname"])
				if len(names) > 0 && names[len(names)-1] == "like_escape" {
					args := rexpr.fields["args"].list
					pat, err := foldRawprobeExprLoc(args[0], withLoc)
					if err != nil {
						return "", err
					}
					esc, err := foldRawprobeExprLoc(args[1], withLoc)
					if err != nil {
						return "", err
					}
					fn := "LikeEscape"
					if strings.Contains(op, "!") {
						fn = "NotLikeEscape"
					}
					return fmt.Sprintf("%s(%s, %s, %s)", tagLoc(fn, loc, withLoc), lhs, pat, esc), nil
				}
			}
			rhs, err := foldRawprobeExprLoc(rexpr, withLoc)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%s(%s, %s)", tagLoc("Like", loc, withLoc), lhs, rhs), nil
		case "IN":
			lhs, err := foldRawprobeExprLoc(v.fields["lexpr"], withLoc)
			if err != nil {
				return "", err
			}
			items := make([]string, len(v.fields["rexpr"].list))
			for i, el := range v.fields["rexpr"].list {
				s, err := foldRawprobeExprLoc(el, withLoc)
				if err != nil {
					return "", err
				}
				items[i] = s
			}
			fn := "In"
			if strings.Contains(op, "<>") {
				fn = "NotIn"
			}
			return fmt.Sprintf("%s(%s, [%s])", tagLoc(fn, loc, withLoc), lhs, strings.Join(items, ", ")), nil
		case "DISTINCT":
			lhs, err := foldRawprobeExprLoc(v.fields["lexpr"], withLoc)
			if err != nil {
				return "", err
			}
			rhs, err := foldRawprobeExprLoc(v.fields["rexpr"], withLoc)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%s(%s, %s)", tagLoc("IsDistinctFrom", loc, withLoc), lhs, rhs), nil
		case "ANY":
			lhs, err := foldRawprobeExprLoc(v.fields["lexpr"], withLoc)
			if err != nil {
				return "", err
			}
			rhs, err := foldRawprobeExprLoc(v.fields["rexpr"], withLoc)
			if err != nil {
				return "", err
			}
			return formatQualOpCallLoc(op, lhs, rhs, true, loc, withLoc), nil
		default:
			if v.fields["lexpr"].kind == "nil" {
				rhs, err := foldRawprobeExprLoc(v.fields["rexpr"], withLoc)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("%s(%s, %s)", tagLoc("Prefix", loc, withLoc), op, rhs), nil
			}
			lhs, err := foldRawprobeExprLoc(v.fields["lexpr"], withLoc)
			if err != nil {
				return "", err
			}
			rhs, err := foldRawprobeExprLoc(v.fields["rexpr"], withLoc)
			if err != nil {
				return "", err
			}
			return formatQualOpCallLoc(op, lhs, rhs, false, loc, withLoc), nil
		}
	default:
		return "", fmt.Errorf("unhandled rawprobe expr node %s", v.nodeTyp)
	}
}

func foldRawprobeDMLDDLTxn(stmt *pgVal) (string, error) {
	pgLoc := func(v *pgVal) string {
		if v == nil || v.fields["location"] == nil {
			return "-1"
		}
		return v.fields["location"].atom
	}
	switch stmt.nodeTyp {
	case "INSERTSTMT":
		rel := stmt.fields["relation"]
		if rel == nil || rel.kind != "node" {
			return "", fmt.Errorf("INSERTSTMT missing relation")
		}
		var cols []string
		if cl := stmt.fields["cols"]; cl != nil && cl.kind == "list" {
			for _, el := range cl.list {
				cols = append(cols, fmt.Sprintf("%s@%s", strings.ToLower(el.fields["name"].atom), pgLoc(el)))
			}
		}
		var vals []string
		if sel := stmt.fields["selectStmt"]; sel != nil && sel.kind == "node" {
			if vl := sel.fields["valuesLists"]; vl != nil && vl.kind == "list" {
				for _, row := range vl.list {
					if row.kind != "list" {
						continue
					}
					for _, item := range row.list {
						f, err := foldRawprobeExpr(item)
						if err != nil {
							return "", err
						}
						vals = append(vals, fmt.Sprintf("%s@%s", f, pgLoc(item)))
					}
				}
			}
		}
		return fmt.Sprintf("Insert(rel=%s@%s, cols=[%s], vals=[%s])",
			strings.ToLower(rel.fields["relname"].atom), pgLoc(rel), strings.Join(cols, ", "), strings.Join(vals, ", ")), nil

	case "DELETESTMT":
		rel := stmt.fields["relation"]
		if rel == nil || rel.kind != "node" {
			return "", fmt.Errorf("DELETESTMT missing relation")
		}
		whereStr := "none"
		if wc := stmt.fields["whereClause"]; wc != nil && wc.kind == "node" {
			f, err := foldRawprobeExpr(wc)
			if err != nil {
				return "", err
			}
			whereStr = f
		}
		return fmt.Sprintf("Delete(rel=%s@%s, where=%s)", strings.ToLower(rel.fields["relname"].atom), pgLoc(rel), whereStr), nil

	case "CREATESTMT":
		rel := stmt.fields["relation"]
		if rel == nil || rel.kind != "node" {
			return "", fmt.Errorf("CREATESTMT missing relation")
		}
		var cols []string
		if elts := stmt.fields["tableElts"]; elts != nil && elts.kind == "list" {
			for _, el := range elts.list {
				if el.nodeTyp != "COLUMNDEF" {
					continue
				}
				var cons []string
				if cl := el.fields["constraints"]; cl != nil && cl.kind == "list" {
					for _, c := range cl.list {
						if c.nodeTyp != "CONSTRAINT" {
							continue
						}
						kind := "OTHER"
						if ct := c.fields["contype"]; ct != nil {
							switch ct.atom {
							case "0":
								kind = "NULL"
							case "1":
								kind = "NOT_NULL"
							case "5":
								kind = "CHECK"
							}
						}
						cons = append(cons, fmt.Sprintf("%s@%s", kind, pgLoc(c)))
					}
				}
				cols = append(cols, fmt.Sprintf("%s@%s:type@%s:cons=[%s]",
					strings.ToLower(el.fields["colname"].atom), pgLoc(el), pgLoc(el.fields["typeName"]), strings.Join(cons, ", ")))
			}
		}
		return fmt.Sprintf("Create(rel=%s@%s, cols=[%s])", strings.ToLower(rel.fields["relname"].atom), pgLoc(rel), strings.Join(cols, ", ")), nil

	case "TRANSACTIONSTMT":
		kindField := stmt.fields["kind"]
		if kindField == nil || kindField.kind != "atom" {
			return "", fmt.Errorf("TRANSACTIONSTMT missing :kind")
		}
		switch kindField.atom {
		case "0":
			return "Transaction(cmd=BEGIN)", nil
		case "1":
			return "Transaction(cmd=START)", nil
		case "2":
			return "Transaction(cmd=COMMIT)", nil
		case "3":
			return "Transaction(cmd=ROLLBACK)", nil
		default:
			return "", fmt.Errorf("unexpected TRANSACTIONSTMT :kind %q", kindField.atom)
		}

	case "SELECTSTMT":
		var targets []string
		if tl := stmt.fields["targetList"]; tl != nil && tl.kind == "list" {
			for _, el := range tl.list {
				f, err := foldRawprobeExpr(el.fields["val"])
				if err != nil {
					return "", err
				}
				targets = append(targets, fmt.Sprintf("%s@%s", f, pgLoc(el)))
			}
		}
		var froms []string
		if fc := stmt.fields["fromClause"]; fc != nil && fc.kind == "list" {
			for _, el := range fc.list {
				if el.nodeTyp == "RANGEVAR" {
					froms = append(froms, fmt.Sprintf("%s@%s", strings.ToLower(el.fields["relname"].atom), pgLoc(el)))
				}
			}
		}
		var orders []string
		if sc := stmt.fields["sortClause"]; sc != nil && sc.kind == "list" {
			for _, sb := range sc.list {
				if sb.nodeTyp != "SORTBY" {
					continue
				}
				node := sb.fields["node"]
				f, err := foldRawprobeExpr(node)
				if err != nil {
					return "", err
				}
				nulls := ""
				if nf := sb.fields["sortby_nulls"]; nf != nil {
					if nf.atom == "1" {
						nulls = " NULLS FIRST"
					} else if nf.atom == "2" {
						nulls = " NULLS LAST"
					}
				}
				orders = append(orders, fmt.Sprintf("%s@%s%s", f, pgLoc(node), nulls))
			}
		}
		limitStr := "none"
		if lc := stmt.fields["limitCount"]; lc != nil && lc.kind == "node" {
			f, err := foldRawprobeExpr(lc)
			if err != nil {
				return "", err
			}
			limitStr = fmt.Sprintf("%s@%s", f, pgLoc(lc))
		}
		return fmt.Sprintf("Select(targets=[%s], from=[%s], order=[%s], limit=%s)",
			strings.Join(targets, ", "), strings.Join(froms, ", "), strings.Join(orders, ", "), limitStr), nil

	default:
		return "", fmt.Errorf("unexpected rawprobe dml-ddl-txn stmt %s", stmt.nodeTyp)
	}
}

func runRawprobe(rawprobePath, sql string) (string, bool) {
	cmd := exec.Command(rawprobePath, "--raw-probe", sql)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err == nil
}

type cstLocationIndex struct {
	nodesByStart  map[int]map[string]bool
	tokensByStart map[int]map[string]bool
}

func buildCSTLocationIndex(root *Node) *cstLocationIndex {
	idx := &cstLocationIndex{
		nodesByStart:  map[int]map[string]bool{},
		tokensByStart: map[int]map[string]bool{},
	}
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		if n.env.Span.End > n.env.Span.Start {
			pos := n.env.Span.Start
			if idx.nodesByStart[pos] == nil {
				idx.nodesByStart[pos] = map[string]bool{}
			}
			idx.nodesByStart[pos][string(n.env.Kind)] = true
		}
		for _, tk := range n.tokens {
			if tk.Span.End > tk.Span.Start {
				pos := tk.Span.Start
				if idx.tokensByStart[pos] == nil {
					idx.tokensByStart[pos] = map[string]bool{}
				}
				idx.tokensByStart[pos][string(tk.Kind)] = true
			}
		}
		for _, c := range n.children {
			walk(c)
		}
	}
	walk(root)
	return idx
}

func (idx *cstLocationIndex) hasAnyNode(pos int, kinds ...string) bool {
	m := idx.nodesByStart[pos]
	if m == nil {
		return false
	}
	for _, k := range kinds {
		if m[k] {
			return true
		}
	}
	return false
}

func (idx *cstLocationIndex) hasAnyToken(pos int, kinds ...string) bool {
	m := idx.tokensByStart[pos]
	if m == nil {
		return false
	}
	for _, k := range kinds {
		if m[k] {
			return true
		}
	}
	return false
}

func verifyRawprobeLocations(root *Node, rawOut string) error {
	pp := &pgParser{s: rawOut}
	val, err := pp.parseVal()
	if err != nil {
		return err
	}
	idx := buildCSTLocationIndex(root)
	var mismatches []string
	var walk func(*pgVal)
	walk = func(v *pgVal) {
		if v == nil {
			return
		}
		switch v.kind {
		case "list":
			for _, el := range v.list {
				walk(el)
			}
		case "node":
			if loc, ok := v.fields["location"]; ok && loc != nil && loc.kind == "atom" {
				if pos, err := strconv.Atoi(loc.atom); err == nil && pos >= 0 {
					matched := false
					switch v.nodeTyp {
					case "RANGEVAR":
						matched = idx.hasAnyNode(pos, "relation_expr", "insert_target", "qualified_name", "RangeVar")
					case "A_CONST":
						matched = idx.hasAnyNode(pos, "AexprConst", "Iconst", "Sconst") ||
							idx.hasAnyToken(pos, "ICONST", "FCONST", "SCONST", "BCONST", "XCONST", "TRUE_P", "FALSE_P", "NULL_P")
						if !matched && v.fields["val"] != nil && strings.HasPrefix(v.fields["val"].atom, "-") {
							// PostgreSQL folds unary '-' + numeric constant into a negative A_CONST at '-'.
							matched = idx.hasAnyToken(pos, "-")
						}
					case "COLUMNREF":
						matched = idx.hasAnyNode(pos, "columnref")
						if !matched {
							if fl := v.fields["fields"]; fl != nil && fl.kind == "list" && len(fl.list) == 1 && fl.list[0].nodeTyp == "A_STAR" {
								matched = idx.hasAnyNode(pos, "target_el") && idx.hasAnyToken(pos, "*")
							}
						}
					case "RESTARGET":
						matched = idx.hasAnyNode(pos, "target_el", "set_target", "insert_column_item")
					case "COLUMNDEF":
						matched = idx.hasAnyNode(pos, "columnDef")
					case "TYPENAME":
						matched = idx.hasAnyNode(pos, "Typename", "SimpleTypename", "GenericType", "Numeric", "Bit", "Character", "ConstDatetime", "ConstInterval", "JsonType")
					case "TYPECAST":
						matched = idx.hasAnyToken(pos, "TYPECAST") || idx.hasAnyNode(pos, "a_expr", "b_expr", "c_expr")
					case "A_EXPR":
						matched = idx.hasAnyToken(pos, "+", "-", "*", "/", "%", "^", "<", ">", "=",
							"LESS_EQUALS", "GREATER_EQUALS", "NOT_EQUALS", "Op", "OPERATOR",
							"BETWEEN", "NOT_LA", "NOT", "LIKE", "ILIKE", "SIMILAR", "IN_P", "IS") ||
							idx.hasAnyNode(pos, "qual_Op", "qual_all_Op", "subquery_Op", "math_op", "a_expr", "b_expr")
					case "BOOLEXPR", "BOOLEANTEST", "NULLTEST":
						matched = idx.hasAnyToken(pos, "AND", "OR", "NOT", "NOT_LA", "IS", "ISNULL", "NOTNULL") ||
							idx.hasAnyNode(pos, "a_expr", "b_expr")
					case "SUBLINK":
						matched = idx.hasAnyToken(pos, "ANY", "SOME", "ALL", "IN_P", "NOT_LA", "(",
							"+", "-", "*", "/", "%", "^", "<", ">", "=",
							"LESS_EQUALS", "GREATER_EQUALS", "NOT_EQUALS", "Op", "OPERATOR", "LIKE", "ILIKE") ||
							idx.hasAnyNode(pos, "select_with_parens", "subquery_Op", "qual_Op", "qual_all_Op", "a_expr", "c_expr")
					case "A_ARRAYEXPR":
						matched = idx.hasAnyToken(pos, "ARRAY", "[") || idx.hasAnyNode(pos, "array_expr", "c_expr")
					case "SORTBY":
						matched = idx.hasAnyNode(pos, "sortby")
					case "JOINEXPR":
						matched = idx.hasAnyNode(pos, "joined_table", "table_ref", "table_ref__join_tail")
					case "FUNCCALL":
						fnNames := pgStringList(v.fields["funcname"])
						last := ""
						if len(fnNames) > 0 {
							last = fnNames[len(fnNames)-1]
						}
						switch last {
						case "timezone":
							matched = idx.hasAnyToken(pos, "AT")
						case "like_escape", "similar_to_escape":
							matched = idx.hasAnyToken(pos, "LIKE", "ILIKE", "SIMILAR", "NOT_LA")
						default:
							matched = idx.hasAnyNode(pos, "func_application", "func_expr", "func_expr_common_subexpr")
						}
					case "CONSTRAINT":
						matched = idx.hasAnyNode(pos, "ColConstraint", "ColConstraintElem", "TableConstraint")
					default:
						matched = len(idx.nodesByStart[pos]) > 0
					}
					if !matched {
						mismatches = append(mismatches, fmt.Sprintf("%s@%d(nodes=%v,tokens=%v)",
							v.nodeTyp, pos, idx.nodesByStart[pos], idx.tokensByStart[pos]))
					}
				}
			}
			for _, fv := range v.fields {
				walk(fv)
			}
		}
	}
	walk(val)
	if len(mismatches) > 0 {
		return fmt.Errorf("rawprobe role-bound :location mismatches: %v", mismatches)
	}
	return nil
}
