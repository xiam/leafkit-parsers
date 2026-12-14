package prosaproof

import (
	"testing"

	p "github.com/xiam/leafkit/parser"
)

func TestScannerIndentationLineJoiningAndSoftKeywords(t *testing.T) {
	t.Run("indent_dedent_newline_and_blank_comment_lines", func(t *testing.T) {
		src := "# header\n\nif x:\n    # body comment\n\n    if y:\n        pass\n    z = 1\n"
		toks, err := SignificantTokens("test.py", src)
		if err != nil {
			t.Fatal(err)
		}
		want := []p.TokenKind{
			"SQ_if", "NAME", "SQ_u_3a", "NEWLINE",
			"INDENT",
			"SQ_if", "NAME", "SQ_u_3a", "NEWLINE",
			"INDENT",
			"SQ_pass", "NEWLINE",
			"DEDENT",
			"NAME", "SQ_u_3d", "NUMBER", "NEWLINE",
			"DEDENT",
			"ENDMARKER",
		}
		if len(toks) != len(want) {
			t.Fatalf("got %d tokens (%+v), want %d", len(toks), toks, len(want))
		}
		for i, wk := range want {
			if toks[i].Kind != wk {
				t.Fatalf("tok[%d] (%q) = %q, want %q", i, toks[i].Text, toks[i].Kind, wk)
			}
			if toks[i].Span.End > toks[i].Span.Start {
				if got := src[toks[i].Span.Start:toks[i].Span.End]; got != toks[i].Text {
					t.Fatalf("tok[%d] span text %q != %q", i, got, toks[i].Text)
				}
			}
		}
	})

	t.Run("no_trailing_newline_emits_synthetic_newline_and_dedents", func(t *testing.T) {
		src := "if a:\n    if b:\n        pass"
		toks, err := SignificantTokens("test.py", src)
		if err != nil {
			t.Fatal(err)
		}
		wantTail := []p.TokenKind{"SQ_pass", "NEWLINE", "DEDENT", "DEDENT", "ENDMARKER"}
		if len(toks) < len(wantTail) {
			t.Fatalf("too few tokens: %+v", toks)
		}
		tail := toks[len(toks)-len(wantTail):]
		for i, wk := range wantTail {
			if tail[i].Kind != wk {
				t.Fatalf("tail[%d] = %q, want %q (all=%+v)", i, tail[i].Kind, wk, toks)
			}
		}
	})

	t.Run("explicit_and_implicit_line_joining", func(t *testing.T) {
		src := "x = 1 + \\\n    2\ny = (\n    1 +\n    2\n)\n"
		toks, err := SignificantTokens("test.py", src)
		if err != nil {
			t.Fatal(err)
		}
		want := []p.TokenKind{
			"NAME", "SQ_u_3d", "NUMBER", "SQ_u_2b", "NUMBER", "NEWLINE",
			"NAME", "SQ_u_3d", "SQ_u_28", "NUMBER", "SQ_u_2b", "NUMBER", "SQ_u_29", "NEWLINE",
			"ENDMARKER",
		}
		if len(toks) != len(want) {
			t.Fatalf("got %d tokens (%+v), want %d", len(toks), toks, len(want))
		}
		for i, wk := range want {
			if toks[i].Kind != wk {
				t.Fatalf("tok[%d] = %q, want %q", i, toks[i].Kind, wk)
			}
		}
	})

	t.Run("indented_explicit_line_continuation_and_eof", func(t *testing.T) {
		// Indentation before '\' on the first physical line of a logical line
		// determines the logical line's indent; whitespace on continued lines is
		// trivia rather than summed, and a blank/comment line after '\' emits no
		// spurious INDENT.
		for _, src := range []string{
			"if True:\n    \\\n    pass\n    pass\n",
			"if True:\n  \\\n    pass\n  \\\n\n  pass\n",
			"    \\\n\n",
			"x = 1\\\n   ",
		} {
			if res := Parse(src); res.Outcome != OutcomeAccepted {
				t.Fatalf("Parse(%q) = %q (%v), want accepted", src, res.Outcome, res.Err)
			}
		}

		// Verify single INDENT on indented explicit continuation.
		toks, err := SignificantTokens("test.py", "if True:\n    \\\n    pass\n    pass\n")
		if err != nil {
			t.Fatal(err)
		}
		indentCount := 0
		for _, tk := range toks {
			if tk.Kind == "INDENT" {
				indentCount++
			}
		}
		if indentCount != 1 {
			t.Fatalf("expected exactly 1 INDENT, got %d (%+v)", indentCount, toks)
		}

		// Explicit backslash-newline directly at LF, CRLF, or CR EOF is a
		// SyntaxError in CPython 3.12.
		for _, bad := range []string{
			"x = 1\\\n",
			"x = 1\\\r\n",
			"x = 1\\\r",
			"\\\n",
			"if True:\n    \\\n",
		} {
			toks, err := SignificantTokens("test.py", bad)
			if err != nil {
				t.Fatalf("%q: unexpected error: %v", bad, err)
			}
			hasUnknown := false
			for _, tk := range toks {
				if string(tk.Kind) == UnknownTokenKind {
					hasUnknown = true
				}
			}
			if !hasUnknown {
				t.Fatalf("%q: expected UNKNOWN token at EOF after line continuation, got %+v", bad, toks)
			}
			if res := Parse(bad); res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q) = %q, want rejected", bad, res.Outcome)
			}
		}
	})

	t.Run("soft_keywords_remain_NAME_while_hard_keywords_use_SQ_tokens", func(t *testing.T) {
		src := "match = case + type + _ + async_name\nasync def f():\n    return await g()\n"
		toks, err := SignificantTokens("test.py", src)
		if err != nil {
			t.Fatal(err)
		}
		// Verify soft keywords match/case/type/_ all emit Kind == "NAME".
		for _, idx := range []int{0, 2, 4, 6, 8} {
			if toks[idx].Kind != "NAME" {
				t.Fatalf("soft keyword tok[%d] (%q) kind = %q, want NAME", idx, toks[idx].Text, toks[idx].Kind)
			}
		}
		// Verify hard keywords async/def/return/await emit their reserved token kinds.
		if toks[10].Kind != "ASYNC" || toks[11].Kind != "SQ_def" {
			t.Fatalf("expected ASYNC SQ_def, got %+v %+v", toks[10], toks[11])
		}
	})

	t.Run("tab_expansion_and_mixed_tab_space_rejection", func(t *testing.T) {
		goodTabs := "if True:\n\tpass\n\tpass\n"
		if res := Parse(goodTabs); res.Outcome != OutcomeAccepted {
			t.Fatalf("expected consistent tab indentation to pass, got %q (%v)", res.Outcome, res.Err)
		}
		mixedTabs := "if True:\n\tpass\n        pass\n"
		toks, err := SignificantTokens("test.py", mixedTabs)
		if err != nil {
			t.Fatal(err)
		}
		foundUnknown := false
		for _, tk := range toks {
			if string(tk.Kind) == UnknownTokenKind {
				foundUnknown = true
			}
		}
		if !foundUnknown {
			t.Fatalf("expected TabError UNKNOWN token for mixed tab/space indent, got %+v", toks)
		}
		if res := Parse(mixedTabs); res.Outcome != OutcomeRejected {
			t.Fatalf("expected mixed tab/space indent rejection, got %q", res.Outcome)
		}
	})

	t.Run("triple_quoted_strings_with_quotes_before_escapes", func(t *testing.T) {
		for _, src := range []string{
			"s = '''a'\\\\'''\n",
			"s = '''a''\\\\'''\n",
			"s = '''a'\\''''\n",
			"s = \"\"\"a\"\\\\\"\"\"\n",
		} {
			toks, err := SignificantTokens("test.py", src)
			if err != nil {
				t.Fatalf("%q: %v", src, err)
			}
			if len(toks) != 5 || toks[2].Kind != "STRING" {
				t.Fatalf("%q: expected STRING at tok[2], got %+v", src, toks)
			}
			if res := Parse(src); res.Outcome != OutcomeAccepted {
				t.Fatalf("Parse(%q): got %q (%v)", src, res.Outcome, res.Err)
			}
		}
	})

	t.Run("out_of_slice_fstring_and_invalid_literals_emit_UNKNOWN", func(t *testing.T) {
		badCases := []string{
			`x = f"hello {name}"`,
			`x = rf"raw {name}"`,
			`x = 01`,
			`x = 123abc`,
			`x = 1.real`,
			`x = 0x1g`,
			`x = 0b12`,
			"x = b'é'",
			"x = 'unterminated\n",
			"x = 1 \\ \n + 2\n",
		}
		for _, src := range badCases {
			toks, err := SignificantTokens("test.py", src)
			if err != nil {
				t.Fatalf("%q: unexpected scanner error: %v", src, err)
			}
			hasUnknown := false
			for _, tk := range toks {
				if string(tk.Kind) == UnknownTokenKind {
					hasUnknown = true
				}
			}
			if !hasUnknown {
				t.Fatalf("%q: expected UNKNOWN token, got %+v", src, toks)
			}
			if res := Parse(src); res.Outcome != OutcomeRejected {
				t.Fatalf("Parse(%q): got %q, want %q", src, res.Outcome, OutcomeRejected)
			}
		}
	})
}
