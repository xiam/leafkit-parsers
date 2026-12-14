package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRewriteSoftKeywordBindings(t *testing.T) {
	input := `{
  "operands": {
    "DQ_case": {"kind": "token", "rule": "p.Tok(p.Kind(\"DQ_case\"))", "pattern": "p.Kind(\"DQ_case\")"},
    "DQ_match": {"kind": "token", "rule": "p.Tok(p.Kind(\"DQ_match\"))", "pattern": "p.Kind(\"DQ_match\")"},
    "DQ_type": {"kind": "token", "rule": "p.Tok(p.Kind(\"DQ_type\"))", "pattern": "p.Kind(\"DQ_type\")"},
    "DQ_u_5f": {"kind": "token", "rule": "p.Tok(p.Kind(\"DQ_u_5f\"))", "pattern": "p.Kind(\"DQ_u_5f\")"},
    "NAME": {"kind": "token", "rule": "p.Tok(p.Kind(\"NAME\"))", "pattern": "p.Kind(\"NAME\")"}
  }
}`
	got, err := rewriteSoftKeywordBindings([]byte(input))
	if err != nil {
		t.Fatalf("rewriteSoftKeywordBindings failed: %v", err)
	}
	var parsed struct {
		Operands map[string]operandSpec `json:"operands"`
	}
	if err := json.Unmarshal(got, &parsed); err != nil {
		t.Fatal(err)
	}
	for tok, word := range softKeywordTokens {
		op := parsed.Operands[tok]
		wantRule := `p.Tok(p.Word("` + word + `"))`
		wantPat := `p.Word("` + word + `")`
		if op.Rule != wantRule || op.Pattern != wantPat {
			t.Fatalf("%s: got %+v, want rule=%q pattern=%q", tok, op, wantRule, wantPat)
		}
	}
	if parsed.Operands["NAME"].Rule != `p.Tok(p.Kind("NAME"))` {
		t.Fatalf("non-soft-keyword NAME was unexpectedly altered: %+v", parsed.Operands["NAME"])
	}
}

func TestRewriteSoftKeywordBindingsMissingOperandFails(t *testing.T) {
	if _, err := rewriteSoftKeywordBindings([]byte(`{"operands": {"NAME": {"kind": "token", "rule": "x"}}}`)); err == nil || !strings.Contains(err.Error(), "expected soft-keyword operand") {
		t.Fatalf("expected missing soft-keyword error, got %v", err)
	}
}
