package main

import (
	"bytes"
	"strings"
	"testing"
)

const sampleLexH = `/*
 * SYM("IGNORED_IN_BLOCK_COMMENT", FAKE_SYM)
 */
#define SYM(T, A) {T, A, SG_KEYWORDS} \
  /* continuation SYM("IGNORED_IN_MACRO", FAKE2_SYM) */
// SYM("IGNORED_IN_LINE_COMMENT", FAKE3_SYM)

static const SYMBOL symbols[] = {
  {SYM("SELECT", SELECT_SYM)},
  {SYM("INDEX", INDEX_SYM)},
  {SYM("MERGE", MERGE_SYM)},
  {SYM(
      "MULTI_LINE",
      MULTI_LINE_SYM)},
  {SYM_FN("COUNT", COUNT_SYM)},
  {SYM_HK("UPDATE", UPDATE_SYM)},
  {SYM_H("INDEX", INDEX_HINT)},
  {SYM_H("MERGE", MERGE_HINT)},
  {SYM_H("NO_MERGE", NO_MERGE_HINT)},
};
`

func TestParseLexHSingleMultiLineCommentsAndCrossGroup(t *testing.T) {
	tbl, err := ParseLexH(sampleLexH)
	if err != nil {
		t.Fatalf("ParseLexH failed: %v", err)
	}
	if len(tbl.Entries) != 9 {
		t.Fatalf("got %d entries, want 9: %+v", len(tbl.Entries), tbl.Entries)
	}
	if len(tbl.ByGroup[LexGroupKeyword]) != 4 ||
		len(tbl.ByGroup[LexGroupFunction]) != 1 ||
		len(tbl.ByGroup[LexGroupHintableKeyword]) != 1 ||
		len(tbl.ByGroup[LexGroupHint]) != 3 {
		t.Fatalf("unexpected group counts: kw=%d fn=%d hk=%d h=%d",
			len(tbl.ByGroup[LexGroupKeyword]),
			len(tbl.ByGroup[LexGroupFunction]),
			len(tbl.ByGroup[LexGroupHintableKeyword]),
			len(tbl.ByGroup[LexGroupHint]))
	}

	keywords, functions, err := tbl.SQLKeywordMaps()
	if err != nil {
		t.Fatalf("SQLKeywordMaps failed: %v", err)
	}
	if keywords["INDEX"] != "INDEX_SYM" || keywords["MERGE"] != "MERGE_SYM" {
		t.Fatalf("cross-group SQL words corrupted: INDEX=%q MERGE=%q", keywords["INDEX"], keywords["MERGE"])
	}
	if keywords["MULTI_LINE"] != "MULTI_LINE_SYM" {
		t.Fatalf("multi-line SYM missing: %q", keywords["MULTI_LINE"])
	}
	if keywords["UPDATE"] != "UPDATE_SYM" {
		t.Fatalf("SYM_HK entry missing from SQL keywords: %q", keywords["UPDATE"])
	}
	if functions["COUNT"] != "COUNT_SYM" {
		t.Fatalf("SYM_FN entry missing from SQL functions: %q", functions["COUNT"])
	}
	if _, leaked := keywords["COUNT"]; leaked {
		t.Fatalf("SYM_FN leaked into ordinary SQL keywords")
	}
	if _, leaked := keywords["NO_MERGE"]; leaked {
		t.Fatalf("SYM_H leaked into SQL keywords")
	}
	if _, leaked := functions["NO_MERGE"]; leaked {
		t.Fatalf("SYM_H leaked into SQL functions")
	}
}

func TestParseLexHVerifiedSHA256(t *testing.T) {
	want := sha256Hex([]byte(sampleLexH))
	if _, err := ParseLexHVerified(sampleLexH, want); err != nil {
		t.Fatalf("expected matching digest to pass: %v", err)
	}
	if _, err := ParseLexHVerified(sampleLexH, strings.Repeat("0", 64)); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch error, got %v", err)
	}
}

func TestParseLexHRejectsDuplicates(t *testing.T) {
	dupSameGroup := `
	{SYM("SELECT", SELECT_SYM)},
	{SYM("select", SELECT_SYM)},
	`
	if _, err := ParseLexH(dupSameGroup); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate (word, group) rejection, got %v", err)
	}

	dupAcrossSQLGroups := `
	{SYM("COUNT", COUNT_SYM)},
	{SYM_FN("COUNT", COUNT_SYM)},
	`
	tbl, err := ParseLexH(dupAcrossSQLGroups)
	if err != nil {
		t.Fatalf("ParseLexH unexpectedly rejected cross-group entry: %v", err)
	}
	if _, _, err := tbl.SQLKeywordMaps(); err == nil || !strings.Contains(err.Error(), "duplicate SQL word") {
		t.Fatalf("expected duplicate SQL word error across SG_KEYWORDS/SG_FUNCTIONS, got %v", err)
	}
}

func TestRenderGoDeterministic(t *testing.T) {
	tbl, err := ParseLexH(sampleLexH)
	if err != nil {
		t.Fatal(err)
	}
	out1, err := RenderGo("prosaproof", tbl)
	if err != nil {
		t.Fatal(err)
	}
	out2, err := RenderGo("prosaproof", tbl)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out1, out2) {
		t.Fatalf("RenderGo output is not deterministic")
	}
	if !bytes.Contains(out1, []byte(`{"INDEX", "INDEX_SYM"}`)) || bytes.Contains(out1, []byte(`"NO_MERGE"`)) {
		t.Fatalf("unexpected RenderGo output:\n%s", out1)
	}
}
