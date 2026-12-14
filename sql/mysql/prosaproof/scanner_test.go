package prosaproof

import (
	"testing"

	p "github.com/xiam/leafkit/parser"
)

func TestScannerSQLModesAndLexTable(t *testing.T) {
	if lexTotalEntries != 823 ||
		lexKeywordCount != 741 ||
		lexFunctionCount != 35 ||
		lexHintableKeywordCount != 5 ||
		lexHintCount != 42 {
		t.Fatalf("unexpected lex_gen counts: total=%d kw=%d fn=%d hk=%d h=%d",
			lexTotalEntries, lexKeywordCount, lexFunctionCount, lexHintableKeywordCount, lexHintCount)
	}

	t.Run("PIPES_AS_CONCAT toggles || token kind", func(t *testing.T) {
		toksDefault, err := SignificantTokens("test", "a || b")
		if err != nil {
			t.Fatal(err)
		}
		if len(toksDefault) != 3 || toksDefault[1].Kind != "OR2_SYM" {
			t.Fatalf("default mode ||: got %+v, want OR2_SYM", toksDefault)
		}

		toksConcat, err := SignificantTokensWithMode("test", "a || b", SQLMode{PipesAsConcat: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(toksConcat) != 3 || toksConcat[1].Kind != "OR_OR_SYM" {
			t.Fatalf("PIPES_AS_CONCAT ||: got %+v, want OR_OR_SYM", toksConcat)
		}
	})

	t.Run("ANSI_QUOTES toggles double-quoted token kind", func(t *testing.T) {
		toksDefault, err := SignificantTokens("test", `"hello"`)
		if err != nil {
			t.Fatal(err)
		}
		if len(toksDefault) != 1 || toksDefault[0].Kind != "TEXT_STRING" {
			t.Fatalf("default mode double quote: got %+v, want TEXT_STRING", toksDefault)
		}

		toksANSI, err := SignificantTokensWithMode("test", `"hello"`, SQLMode{ANSIQuotes: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(toksANSI) != 1 || toksANSI[0].Kind != "IDENT_QUOTED" {
			t.Fatalf("ANSI_QUOTES double quote: got %+v, want IDENT_QUOTED", toksANSI)
		}
	})

	t.Run("SG_FUNCTIONS and IGNORE_SPACE lookahead", func(t *testing.T) {
		// Adjacent "(" yields COUNT_SYM in default mode.
		toksAdj, err := SignificantTokens("test", "COUNT(a)")
		if err != nil {
			t.Fatal(err)
		}
		if len(toksAdj) < 1 || toksAdj[0].Kind != "COUNT_SYM" {
			t.Fatalf("COUNT(a): got %+v, want COUNT_SYM", toksAdj)
		}

		// Space before "(" yields IDENT when IGNORE_SPACE=false.
		toksSpaced, err := SignificantTokens("test", "COUNT (a)")
		if err != nil {
			t.Fatal(err)
		}
		if len(toksSpaced) < 1 || toksSpaced[0].Kind != "IDENT" {
			t.Fatalf("default COUNT (a): got %+v, want IDENT", toksSpaced)
		}

		// Whitespace before "(" yields COUNT_SYM when IGNORE_SPACE=true.
		toksIgnoreSpace, err := SignificantTokensWithMode("test", "COUNT \t (a)", SQLMode{IgnoreSpace: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(toksIgnoreSpace) < 1 || toksIgnoreSpace[0].Kind != "COUNT_SYM" {
			t.Fatalf("IGNORE_SPACE COUNT (a): got %+v, want COUNT_SYM", toksIgnoreSpace)
		}

		// Comment between COUNT and "(" stops lookahead even when IGNORE_SPACE=true.
		toksCommentGap, err := SignificantTokensWithMode("test", "COUNT /* gap */ (a)", SQLMode{IgnoreSpace: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(toksCommentGap) < 1 || toksCommentGap[0].Kind != "IDENT" {
			t.Fatalf("IGNORE_SPACE COUNT /* gap */ (a): got %+v, want IDENT", toksCommentGap)
		}

		// Bare COUNT without "(" is IDENT in both modes.
		toksBare, err := SignificantTokensWithMode("test", "SELECT count FROM t", SQLMode{IgnoreSpace: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(toksBare) != 4 || toksBare[1].Kind != "IDENT" {
			t.Fatalf("bare count: got %+v, want IDENT", toksBare)
		}
	})

	t.Run("dash comment followed by LF does not swallow next line", func(t *testing.T) {
		toks1, err := SignificantTokens("test", "SELECT --\n 1")
		if err != nil {
			t.Fatal(err)
		}
		if len(toks1) != 2 || toks1[0].Kind != "SELECT_SYM" || toks1[1].Kind != "NUM" || toks1[1].Span.Start != 11 {
			t.Fatalf("SELECT --\\n 1: got %+v", toks1)
		}
		toks2, err := SignificantTokens("test", "SELECT 1 --\n FROM")
		if err != nil {
			t.Fatal(err)
		}
		if len(toks2) != 3 || toks2[2].Kind != "FROM" || toks2[2].Span.Start != 13 {
			t.Fatalf("SELECT 1 --\\n FROM: got %+v", toks2)
		}
	})

	t.Run("quoted hex validation and qualified reserved words", func(t *testing.T) {
		// Valid hex forms: even-digit x'ff', empty x'', and 0xf.
		toksValid, err := SignificantTokens("test", "SELECT x'ff', x'', 0xf")
		if err != nil {
			t.Fatal(err)
		}
		if len(toksValid) != 6 || toksValid[1].Kind != "HEX_NUM" || toksValid[3].Kind != "HEX_NUM" || toksValid[5].Kind != "HEX_NUM" {
			t.Fatalf("valid hex literals: got %+v", toksValid)
		}
		// Malformed odd-length or non-hex quoted forms must emit UNKNOWN.
		for _, bad := range []string{"SELECT x'f'", "SELECT x'gg'", "SELECT X'123'", "SELECT b'2'"} {
			toksBad, err := SignificantTokens("test", bad)
			if err != nil {
				t.Fatalf("%q: %v", bad, err)
			}
			if len(toksBad) != 2 || string(toksBad[1].Kind) != UnknownTokenKind {
				t.Fatalf("%q: expected UNKNOWN literal token, got %+v", bad, toksBad)
			}
		}
		// Byte-adjacent post-dot reserved word becomes IDENT; whitespace or comment gap keeps it reserved.
		toksQual, err := SignificantTokens("test", "SELECT t.select FROM t")
		if err != nil {
			t.Fatal(err)
		}
		if len(toksQual) != 6 || toksQual[3].Kind != "IDENT" || toksQual[3].Text != "select" {
			t.Fatalf("adjacent qualified reserved word: got %+v", toksQual)
		}
		for _, gapped := range []string{"SELECT t. select FROM t", "SELECT t./* gap */select FROM t"} {
			toksGap, err := SignificantTokens("test", gapped)
			if err != nil {
				t.Fatalf("%q: %v", gapped, err)
			}
			if len(toksGap) != 6 || toksGap[3].Kind != "SELECT_SYM" {
				t.Fatalf("%q: expected SELECT_SYM after gap, got %+v", gapped, toksGap)
			}
		}
		// Post-dot x'alias' and b'alias' split into IDENT + TEXT_STRING with exact spans.
		for _, q := range []struct {
			sql     string
			wantCol string
		}{
			{"SELECT t.x'alias' FROM t", "x"},
			{"SELECT t.b'alias' FROM t", "b"},
		} {
			toks, err := SignificantTokens("test", q.sql)
			if err != nil {
				t.Fatalf("%q: %v", q.sql, err)
			}
			if len(toks) != 7 || toks[3].Kind != "IDENT" || toks[3].Text != q.wantCol || toks[4].Kind != "TEXT_STRING" || toks[4].Text != "'alias'" {
				t.Fatalf("%q: expected IDENT(%q)+TEXT_STRING('alias'), got %+v", q.sql, q.wantCol, toks)
			}
			if q.sql[toks[3].Span.Start:toks[3].Span.End] != q.wantCol || q.sql[toks[4].Span.Start:toks[4].Span.End] != "'alias'" {
				t.Fatalf("%q: mismatched spans %+v %+v", q.sql, toks[3].Span, toks[4].Span)
			}
		}
	})

	t.Run("SYM_H excluded from SQL keyword lookup", func(t *testing.T) {
		toks, err := SignificantTokens("test", "INDEX MERGE NO_MERGE")
		if err != nil {
			t.Fatal(err)
		}
		want := []p.TokenKind{"INDEX_SYM", "MERGE_SYM", "IDENT"}
		if len(toks) != len(want) {
			t.Fatalf("got %d tokens (%+v), want %d", len(toks), toks, len(want))
		}
		for i, k := range want {
			if toks[i].Kind != k {
				t.Fatalf("tok[%d] (%q) kind = %q, want %q", i, toks[i].Text, toks[i].Kind, k)
			}
		}
	})

	t.Run("literals, comments, and byte spans", func(t *testing.T) {
		input := "SELECT `col`, 0x1a, x'ff', 0b101, b'10', 12.34, 1e5, 'é' -- dash\n# hash\n/* block */"
		toks, err := SignificantTokens("test", input)
		if err != nil {
			t.Fatal(err)
		}
		wantKinds := []p.TokenKind{
			"SELECT_SYM", "IDENT_QUOTED", ",", "HEX_NUM", ",", "HEX_NUM", ",",
			"BIN_NUM", ",", "BIN_NUM", ",", "DECIMAL_NUM", ",", "FLOAT_NUM", ",", "TEXT_STRING",
		}
		if len(toks) != len(wantKinds) {
			t.Fatalf("got %d tokens (%+v), want %d", len(toks), toks, len(wantKinds))
		}
		for i, wk := range wantKinds {
			if toks[i].Kind != wk {
				t.Fatalf("tok[%d] (%q) kind = %q, want %q", i, toks[i].Text, toks[i].Kind, wk)
			}
			gotSlice := input[toks[i].Span.Start:toks[i].Span.End]
			if gotSlice != toks[i].Text {
				t.Fatalf("tok[%d] span %d..%d = %q, want %q", i, toks[i].Span.Start, toks[i].Span.End, gotSlice, toks[i].Text)
			}
		}
	})

	t.Run("WITH ROLLUP merges into WITH_ROLLUP_SYM", func(t *testing.T) {
		toks, err := SignificantTokens("test", "GROUP BY a WITH /* c */ ROLLUP")
		if err != nil {
			t.Fatal(err)
		}
		if len(toks) != 4 || toks[3].Kind != "WITH_ROLLUP_SYM" {
			t.Fatalf("expected WITH_ROLLUP_SYM, got %+v", toks)
		}
	})

	t.Run("closed quotes and block comments followed by more tokens", func(t *testing.T) {
		toks, err := SignificantTokens("test", "SELECT /* a */ 'x', \"y\", `z` /* b */ FROM t")
		if err != nil {
			t.Fatal(err)
		}
		want := []p.TokenKind{"SELECT_SYM", "TEXT_STRING", ",", "TEXT_STRING", ",", "IDENT_QUOTED", "FROM", "IDENT"}
		if len(toks) != len(want) {
			t.Fatalf("got %d tokens (%+v), want %d", len(toks), toks, len(want))
		}
		for i, wk := range want {
			if toks[i].Kind != wk {
				t.Fatalf("tok[%d] (%q) kind = %q, want %q", i, toks[i].Text, toks[i].Kind, wk)
			}
		}
	})

	t.Run("unterminated literals and comments emit UNKNOWN", func(t *testing.T) {
		for _, bad := range []string{"SELECT 'unterminated", "SELECT `unterminated", `SELECT "unterminated`, "SELECT /* unterminated"} {
			toks, err := SignificantTokens("test", bad)
			if err != nil {
				t.Fatalf("%q: unexpected error %v", bad, err)
			}
			foundUnknown := false
			for _, tk := range toks {
				if string(tk.Kind) == UnknownTokenKind {
					foundUnknown = true
				}
			}
			if !foundUnknown {
				t.Fatalf("%q: expected UNKNOWN token, got %+v", bad, toks)
			}
		}
	})

	t.Run("post-dot x/b/n followed by quoted alias preserves full string literal rules", func(t *testing.T) {
		validCases := []struct {
			name      string
			query     string
			wantIdent string
			wantAlias string
		}{
			{"x doubled quote", "SELECT t.x'a''b' FROM t", "x", "'a''b'"},
			{"b doubled quote", "SELECT t.b'a''b' FROM t", "b", "'a''b'"},
			{"n doubled quote", "SELECT t.n'a''b' FROM t", "n", "'a''b'"},
			{"x backslash escape", `SELECT t.x'a\'b' FROM t`, "x", `'a\'b'`},
			{"b backslash escape", `SELECT t.b'a\'b' FROM t`, "b", `'a\'b'`},
			{"X uppercase doubled quote", "SELECT t.X'a''b' FROM t", "X", "'a''b'"},
			{"B uppercase backslash escape", `SELECT t.B'a\'b' FROM t`, "B", `'a\'b'`},
		}
		for _, tc := range validCases {
			t.Run(tc.name, func(t *testing.T) {
				toks, err := SignificantTokens("test", tc.query)
				if err != nil {
					t.Fatal(err)
				}
				wantKinds := []p.TokenKind{"SELECT_SYM", "IDENT", ".", "IDENT", "TEXT_STRING", "FROM", "IDENT"}
				if len(toks) != len(wantKinds) {
					t.Fatalf("got %d tokens (%+v), want %d", len(toks), toks, len(wantKinds))
				}
				for i, wk := range wantKinds {
					if toks[i].Kind != wk {
						t.Fatalf("tok[%d] (%q) kind = %q, want %q", i, toks[i].Text, toks[i].Kind, wk)
					}
					if got := tc.query[toks[i].Span.Start:toks[i].Span.End]; got != toks[i].Text {
						t.Fatalf("tok[%d] span %d..%d = %q, want %q", i, toks[i].Span.Start, toks[i].Span.End, got, toks[i].Text)
					}
				}
				if toks[3].Text != tc.wantIdent || toks[4].Text != tc.wantAlias {
					t.Fatalf("got ident=%q alias=%q, want %q %q", toks[3].Text, toks[4].Text, tc.wantIdent, tc.wantAlias)
				}
				if res := Parse(tc.query); res.Outcome != OutcomeAccepted {
					t.Fatalf("Parse(%q) outcome = %q (err=%v), want %q", tc.query, res.Outcome, res.Err, OutcomeAccepted)
				}
			})
		}

		invalidCases := []string{
			`SELECT t.x'a\'`,
			`SELECT t.b'a\'`,
			`SELECT t.n'a\'`,
			`SELECT t.x'unclosed`,
			`SELECT t.b'unclosed`,
			`SELECT x'f'`,
			`SELECT x'gg'`,
			`SELECT b'2'`,
		}
		for _, bad := range invalidCases {
			toks, err := SignificantTokens("test", bad)
			if err != nil {
				t.Fatalf("%q: unexpected scanner error %v", bad, err)
			}
			hasUnknown := false
			for _, tk := range toks {
				if string(tk.Kind) == UnknownTokenKind {
					hasUnknown = true
				}
			}
			if !hasUnknown {
				t.Fatalf("%q: expected UNKNOWN token, got %+v", bad, toks)
			}
			if res := Parse(bad); res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q): outcome = %q (err=%v), want %q", bad, res.Outcome, res.Err, OutcomeRejected)
			}
		}
	})

	t.Run("numeric-leading identifiers preserve single IDENT token and column-reference AST", func(t *testing.T) {
		unqualified := []struct {
			query string
			ident string
		}{
			{"SELECT 123abc FROM t", "123abc"},
			{"SELECT 0x1g FROM t", "0x1g"},
			{"SELECT 0x1field FROM t", "0x1field"},
			{"SELECT 0b12 FROM t", "0b12"},
			{"SELECT 0b1flag FROM t", "0b1flag"},
			{"SELECT 1efoo FROM t", "1efoo"},
		}
		for _, tc := range unqualified {
			toks, err := SignificantTokens("test", tc.query)
			if err != nil {
				t.Fatalf("%q: %v", tc.query, err)
			}
			wantKinds := []p.TokenKind{"SELECT_SYM", "IDENT", "FROM", "IDENT"}
			if len(toks) != len(wantKinds) {
				t.Fatalf("%q: got %d tokens (%+v), want %d", tc.query, len(toks), toks, len(wantKinds))
			}
			for i, wk := range wantKinds {
				if toks[i].Kind != wk {
					t.Fatalf("%q: tok[%d] (%q) kind = %q, want %q", tc.query, i, toks[i].Text, toks[i].Kind, wk)
				}
				if got := tc.query[toks[i].Span.Start:toks[i].Span.End]; got != toks[i].Text {
					t.Fatalf("%q: tok[%d] span = %q, want %q", tc.query, i, got, toks[i].Text)
				}
			}
			if toks[1].Text != tc.ident {
				t.Fatalf("%q: tok[1] = %q, want %q", tc.query, toks[1].Text, tc.ident)
			}
			res := Parse(tc.query)
			if res.Outcome != OutcomeAccepted || res.Root == nil {
				t.Fatalf("Parse(%q): outcome=%q err=%v", tc.query, res.Outcome, res.Err)
			}
			// Verify the AST parsed a column reference without an implicit alias (select_alias absent).
			var walkCheck func(*Node) (sawIdent, sawAlias bool)
			walkCheck = func(n *Node) (bool, bool) {
				if n == nil {
					return false, false
				}
				ident := false
				alias := string(n.Info().Kind) == "select_alias"
				for _, tk := range n.tokens {
					if tk.Kind == "IDENT" && tk.Text == tc.ident {
						ident = true
					}
				}
				for _, ch := range n.children {
					ci, ca := walkCheck(ch)
					ident = ident || ci
					alias = alias || ca
				}
				return ident, alias
			}
			sawIdent, sawAlias := walkCheck(res.Root)
			if !sawIdent || sawAlias {
				t.Fatalf("%q: sawIdent=%v sawAlias=%v (expected single column ref without implicit alias)", tc.query, sawIdent, sawAlias)
			}
		}

		// Complete unqualified scientific-notation exponents end at the exponent digits
		// so trailing text lexes as an implicit alias (`1e2foo`) or keyword (`1e2FROM`).
		t.Run("unqualified exponent boundary preserves float plus alias or keyword", func(t *testing.T) {
			aliasQuery := "SELECT 1e2foo FROM t"
			toks, err := SignificantTokens("test", aliasQuery)
			if err != nil {
				t.Fatal(err)
			}
			wantKinds := []p.TokenKind{"SELECT_SYM", "FLOAT_NUM", "IDENT", "FROM", "IDENT"}
			wantTexts := []string{"SELECT", "1e2", "foo", "FROM", "t"}
			if len(toks) != len(wantKinds) {
				t.Fatalf("%q: got %d tokens (%+v), want %d", aliasQuery, len(toks), toks, len(wantKinds))
			}
			for i := range wantKinds {
				if toks[i].Kind != wantKinds[i] || toks[i].Text != wantTexts[i] {
					t.Fatalf("%q: tok[%d] = (%q,%q), want (%q,%q)", aliasQuery, i, toks[i].Kind, toks[i].Text, wantKinds[i], wantTexts[i])
				}
				if got := aliasQuery[toks[i].Span.Start:toks[i].Span.End]; got != toks[i].Text {
					t.Fatalf("%q: tok[%d] span = %q, want %q", aliasQuery, i, got, toks[i].Text)
				}
			}
			res := Parse(aliasQuery)
			if res.Outcome != OutcomeAccepted || res.Root == nil {
				t.Fatalf("Parse(%q): outcome=%q err=%v", aliasQuery, res.Outcome, res.Err)
			}
			var checkFloatAlias func(*Node) (sawFloat, sawAlias bool)
			checkFloatAlias = func(n *Node) (bool, bool) {
				if n == nil {
					return false, false
				}
				fl := false
				al := string(n.Info().Kind) == "select_alias"
				for _, tk := range n.tokens {
					if tk.Kind == "FLOAT_NUM" && tk.Text == "1e2" {
						fl = true
					}
				}
				for _, ch := range n.children {
					cf, ca := checkFloatAlias(ch)
					fl = fl || cf
					al = al || ca
				}
				return fl, al
			}
			sawFloat, sawAlias := checkFloatAlias(res.Root)
			if !sawFloat || !sawAlias {
				t.Fatalf("%q: sawFloat=%v sawAlias=%v (expected FLOAT_NUM literal + select_alias)", aliasQuery, sawFloat, sawAlias)
			}

			kwQuery := "SELECT 1e2FROM t"
			kwToks, err := SignificantTokens("test", kwQuery)
			if err != nil {
				t.Fatal(err)
			}
			wantKWKinds := []p.TokenKind{"SELECT_SYM", "FLOAT_NUM", "FROM", "IDENT"}
			wantKWTexts := []string{"SELECT", "1e2", "FROM", "t"}
			if len(kwToks) != len(wantKWKinds) {
				t.Fatalf("%q: got %d tokens (%+v), want %d", kwQuery, len(kwToks), kwToks, len(wantKWKinds))
			}
			for i := range wantKWKinds {
				if kwToks[i].Kind != wantKWKinds[i] || kwToks[i].Text != wantKWTexts[i] {
					t.Fatalf("%q: tok[%d] = (%q,%q), want (%q,%q)", kwQuery, i, kwToks[i].Kind, kwToks[i].Text, wantKWKinds[i], wantKWTexts[i])
				}
				if got := kwQuery[kwToks[i].Span.Start:kwToks[i].Span.End]; got != kwToks[i].Text {
					t.Fatalf("%q: tok[%d] span = %q, want %q", kwQuery, i, got, kwToks[i].Text)
				}
			}
			if kwRes := Parse(kwQuery); kwRes.Outcome != OutcomeAccepted {
				t.Fatalf("Parse(%q): outcome=%q err=%v", kwQuery, kwRes.Outcome, kwRes.Err)
			}
		})

		qualified := []struct {
			query string
			ident string
		}{
			{"SELECT t.123 FROM t", "123"},
			{"SELECT t.123abc FROM t", "123abc"},
			{"SELECT t.0x1field FROM t", "0x1field"},
			{"SELECT t.0x1f FROM t", "0x1f"},
			{"SELECT t.0b1flag FROM t", "0b1flag"},
			{"SELECT t.1e2 FROM t", "1e2"},
			{"SELECT t.1e2foo FROM t", "1e2foo"},
		}
		for _, tc := range qualified {
			toks, err := SignificantTokens("test", tc.query)
			if err != nil {
				t.Fatalf("%q: %v", tc.query, err)
			}
			wantKinds := []p.TokenKind{"SELECT_SYM", "IDENT", ".", "IDENT", "FROM", "IDENT"}
			if len(toks) != len(wantKinds) {
				t.Fatalf("%q: got %d tokens (%+v), want %d", tc.query, len(toks), toks, len(wantKinds))
			}
			for i, wk := range wantKinds {
				if toks[i].Kind != wk {
					t.Fatalf("%q: tok[%d] (%q) kind = %q, want %q", tc.query, i, toks[i].Text, toks[i].Kind, wk)
				}
				if got := tc.query[toks[i].Span.Start:toks[i].Span.End]; got != toks[i].Text {
					t.Fatalf("%q: tok[%d] span = %q, want %q", tc.query, i, got, toks[i].Text)
				}
			}
			if toks[3].Text != tc.ident {
				t.Fatalf("%q: tok[3] = %q, want %q", tc.query, toks[3].Text, tc.ident)
			}
			if res := Parse(tc.query); res.Outcome != OutcomeAccepted {
				t.Fatalf("Parse(%q): outcome=%q err=%v", tc.query, res.Outcome, res.Err)
			}
		}

		// Quoted qualifier resets to MY_LEX_START: `t`.123abc lexes .123 as DECIMAL_NUM
		// and rejects, whereas `t`.abc and ordinary .123 literal remain accepted.
		t.Run("quoted qualifier resets to normal dot-digit lexing", func(t *testing.T) {
			badQuoted := "SELECT `t`.123abc FROM t"
			toks, err := SignificantTokens("test", badQuoted)
			if err != nil {
				t.Fatal(err)
			}
			wantKinds := []p.TokenKind{"SELECT_SYM", "IDENT_QUOTED", "DECIMAL_NUM", "IDENT", "FROM", "IDENT"}
			wantTexts := []string{"SELECT", "`t`", ".123", "abc", "FROM", "t"}
			if len(toks) != len(wantKinds) {
				t.Fatalf("%q: got %d tokens (%+v), want %d", badQuoted, len(toks), toks, len(wantKinds))
			}
			for i := range wantKinds {
				if toks[i].Kind != wantKinds[i] || toks[i].Text != wantTexts[i] {
					t.Fatalf("%q: tok[%d] = (%q,%q), want (%q,%q)", badQuoted, i, toks[i].Kind, toks[i].Text, wantKinds[i], wantTexts[i])
				}
			}
			if res := Parse(badQuoted); res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q): outcome=%q (err=%v), want %q", badQuoted, res.Outcome, res.Err, OutcomeRejected)
			}

			goodQuoted := "SELECT `t`.abc FROM t"
			if res := Parse(goodQuoted); res.Outcome != OutcomeAccepted {
				t.Fatalf("Parse(%q): outcome=%q err=%v", goodQuoted, res.Outcome, res.Err)
			}

			decLit := "SELECT .123 FROM t"
			decToks, err := SignificantTokens("test", decLit)
			if err != nil {
				t.Fatal(err)
			}
			if len(decToks) != 4 || decToks[1].Kind != "DECIMAL_NUM" || decToks[1].Text != ".123" {
				t.Fatalf("%q: unexpected tokens %+v", decLit, decToks)
			}
			if res := Parse(decLit); res.Outcome != OutcomeAccepted {
				t.Fatalf("Parse(%q): outcome=%q err=%v", decLit, res.Outcome, res.Err)
			}
		})

		// Adjacent word-dot-ident bypasses keyword lookup on the left word too
		// (MySQL 8.4 sql_lex.cc:1572-1582), while a whitespace gap preserves keyword lookup.
		t.Run("keyword qualifier adjacent to dot-ident bypasses keyword lookup", func(t *testing.T) {
			for _, tc := range []struct {
				query string
				col   string
			}{
				{"SELECT select.abc FROM t AS `select`", "abc"},
				{"SELECT select.123 FROM t AS `select`", "123"},
			} {
				toks, err := SignificantTokens("test", tc.query)
				if err != nil {
					t.Fatalf("%q: %v", tc.query, err)
				}
				wantKinds := []p.TokenKind{"SELECT_SYM", "IDENT", ".", "IDENT", "FROM", "IDENT", "AS", "IDENT_QUOTED"}
				if len(toks) != len(wantKinds) {
					t.Fatalf("%q: got %d tokens (%+v), want %d", tc.query, len(toks), toks, len(wantKinds))
				}
				for i, wk := range wantKinds {
					if toks[i].Kind != wk {
						t.Fatalf("%q: tok[%d] (%q) = %q, want %q", tc.query, i, toks[i].Text, toks[i].Kind, wk)
					}
				}
				if toks[1].Text != "select" || toks[3].Text != tc.col {
					t.Fatalf("%q: unexpected qualifier tokens %q.%q", tc.query, toks[1].Text, toks[3].Text)
				}
				if res := Parse(tc.query); res.Outcome != OutcomeAccepted {
					t.Fatalf("Parse(%q): outcome=%q err=%v", tc.query, res.Outcome, res.Err)
				}
			}

			// Whitespace gap preserves keyword lookup on `select`.
			gapQuery := "SELECT select .abc FROM t AS `select`"
			gapToks, err := SignificantTokens("test", gapQuery)
			if err != nil {
				t.Fatal(err)
			}
			if len(gapToks) < 2 || gapToks[0].Kind != "SELECT_SYM" || gapToks[1].Kind != "SELECT_SYM" {
				t.Fatalf("%q: expected SELECT_SYM for space-separated keyword, got %+v", gapQuery, gapToks)
			}
			if res := Parse(gapQuery); res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q): outcome=%q (err=%v), want %q", gapQuery, res.Outcome, res.Err, OutcomeRejected)
			}
		})

		// Malformed dotted exponents (1.2efoo, .5efoo) reject instead of falling back
		// to DECIMAL_NUM + implicit alias, while complete dotted exponents and space-separated
		// decimals remain accepted.
		t.Run("malformed dotted exponent rejects while complete dotted exponent and decimal alias accept", func(t *testing.T) {
			for _, bad := range []string{
				"SELECT 1.2efoo FROM t",
				"SELECT .5efoo FROM t",
				"SELECT 1.2e+foo FROM t",
				"SELECT .5e-foo FROM t",
			} {
				toks, err := SignificantTokens("test", bad)
				if err != nil {
					t.Fatalf("%q: %v", bad, err)
				}
				hasUnknown := false
				for _, tk := range toks {
					if string(tk.Kind) == UnknownTokenKind {
						hasUnknown = true
					}
				}
				if !hasUnknown {
					t.Fatalf("%q: expected UNKNOWN token, got %+v", bad, toks)
				}
				if res := Parse(bad); res.Outcome != OutcomeRejected {
					t.Fatalf("Parse(%q): outcome=%q (err=%v), want %q", bad, res.Outcome, res.Err, OutcomeRejected)
				}
			}

			for _, good := range []struct {
				query     string
				wantKind  p.TokenKind
				wantText  string
				wantAlias string
			}{
				{"SELECT 1.2e2foo FROM t", "FLOAT_NUM", "1.2e2", "foo"},
				{"SELECT .5e2foo FROM t", "FLOAT_NUM", ".5e2", "foo"},
				{"SELECT 1.2 foo FROM t", "DECIMAL_NUM", "1.2", "foo"},
			} {
				toks, err := SignificantTokens("test", good.query)
				if err != nil {
					t.Fatalf("%q: %v", good.query, err)
				}
				if len(toks) != 5 || toks[1].Kind != good.wantKind || toks[1].Text != good.wantText || toks[2].Kind != "IDENT" || toks[2].Text != good.wantAlias {
					t.Fatalf("%q: unexpected tokens %+v", good.query, toks)
				}
				if res := Parse(good.query); res.Outcome != OutcomeAccepted {
					t.Fatalf("Parse(%q): outcome=%q err=%v", good.query, res.Outcome, res.Err)
				}
			}
		})

		// Valid numeric, decimal, exponent, hex, and bit literals remain intact.
		numQuery := "SELECT .5, .5e2, 1.5, 1e2, 1e+2, 1e-2, 0x1f, 0b10, x'1a', b'101', 123 FROM t"
		numToks, err := SignificantTokens("test", numQuery)
		if err != nil {
			t.Fatal(err)
		}
		wantNum := []p.TokenKind{
			"SELECT_SYM",
			"DECIMAL_NUM", ",", "FLOAT_NUM", ",", "DECIMAL_NUM", ",",
			"FLOAT_NUM", ",", "FLOAT_NUM", ",", "FLOAT_NUM", ",",
			"HEX_NUM", ",", "BIN_NUM", ",", "HEX_NUM", ",", "BIN_NUM", ",",
			"NUM", "FROM", "IDENT",
		}
		if len(numToks) != len(wantNum) {
			t.Fatalf("numeric control got %d tokens (%+v), want %d", len(numToks), numToks, len(wantNum))
		}
		for i, wk := range wantNum {
			if numToks[i].Kind != wk {
				t.Fatalf("numeric control tok[%d] (%q) = %q, want %q", i, numToks[i].Text, numToks[i].Kind, wk)
			}
		}
		if res := Parse(numQuery); res.Outcome != OutcomeAccepted {
			t.Fatalf("Parse(%q): outcome=%q err=%v", numQuery, res.Outcome, res.Err)
		}
	})
}
