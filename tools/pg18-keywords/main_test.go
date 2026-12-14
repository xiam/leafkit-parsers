package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseAndRenderOutputs(t *testing.T) {
	// Deliberately unsorted entries including BARE_LABEL vs AS_LABEL and duplicate token.
	src := []byte(`/* header */
PG_KEYWORD("zebra", ZEBRA_P, UNRESERVED_KEYWORD, BARE_LABEL)
PG_KEYWORD("alpha", ALPHA_P, RESERVED_KEYWORD, AS_LABEL)
PG_KEYWORD("beta", BETA_P, COL_NAME_KEYWORD, BARE_LABEL)
PG_KEYWORD("gamma", GAMMA_P, TYPE_FUNC_NAME_KEYWORD, BARE_LABEL)
PG_KEYWORD("beta_alias", BETA_P, COL_NAME_KEYWORD, BARE_LABEL)
`)
	entries, err := parseKWList(src, "test_kwlist.h")
	if err != nil {
		t.Fatalf("parseKWList failed: %v", err)
	}
	wantWords := []string{"alpha", "beta", "beta_alias", "gamma", "zebra"}
	var gotWords []string
	for _, e := range entries {
		gotWords = append(gotWords, e.word)
	}
	if !reflect.DeepEqual(gotWords, wantWords) {
		t.Fatalf("sorted words = %v, want %v", gotWords, wantWords)
	}

	predGo, err := renderPredicateGo(entries)
	if err != nil {
		t.Fatalf("renderPredicateGo failed: %v", err)
	}
	if !strings.Contains(string(predGo), `" alpha beta beta_alias gamma zebra "`) {
		t.Fatalf("unexpected predicate Go output:\n%s", predGo)
	}
	if !strings.Contains(string(predGo), "package postgresql") {
		t.Fatalf("missing package postgresql:\n%s", predGo)
	}

	kwGo, err := renderKWListGo(entries)
	if err != nil {
		t.Fatalf("renderKWListGo failed: %v", err)
	}
	if !strings.Contains(string(kwGo), `{"alpha",`) || !strings.Contains(string(kwGo), `"ZEBRA_P"`) {
		t.Fatalf("unexpected kwlist Go output:\n%s", kwGo)
	}

	rawJSON, err := renderAugmentJSON(entries, "deadbeef")
	if err != nil {
		t.Fatalf("renderAugmentJSON failed: %v", err)
	}
	var aug categoryAugmentation
	if err := json.Unmarshal(rawJSON, &aug); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, rawJSON)
	}
	if aug.SourceName != "postgres-kwlist" || aug.InputSHA256 != "deadbeef" {
		t.Fatalf("unexpected provenance: %+v", aug)
	}
	if !reflect.DeepEqual(aug.RuleOrder, pg18RuleOrder) {
		t.Fatalf("ruleOrder = %v, want %v", aug.RuleOrder, pg18RuleOrder)
	}
	wantCol := []augmentedToken{{Token: "BETA_P", Line: 4}}
	if !reflect.DeepEqual(aug.RuleTokens["col_name_keyword"], wantCol) {
		t.Fatalf("col_name_keyword = %+v, want %+v", aug.RuleTokens["col_name_keyword"], wantCol)
	}
	wantBare := []augmentedToken{
		{Token: "BETA_P", Line: 4},
		{Token: "GAMMA_P", Line: 5},
		{Token: "ZEBRA_P", Line: 2},
	}
	if !reflect.DeepEqual(aug.RuleTokens["bare_label_keyword"], wantBare) {
		t.Fatalf("bare_label_keyword = %+v, want %+v", aug.RuleTokens["bare_label_keyword"], wantBare)
	}
}

func TestParseKWListRejectsInvalidEntries(t *testing.T) {
	badCases := []struct {
		name string
		src  string
	}{
		{"empty", "/* no keywords */\n"},
		{"malformed", "PG_KEYWORD(\"bad\", BAD_P)\n"},
		{"unknown-category", "PG_KEYWORD(\"a\", A_P, BOGUS_CATEGORY, BARE_LABEL)\n"},
		{"unknown-bare-label", "PG_KEYWORD(\"a\", A_P, UNRESERVED_KEYWORD, MAYBE_LABEL)\n"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseKWList([]byte(tc.src), tc.name+".h"); err == nil {
				t.Fatalf("parseKWList accepted invalid %s input", tc.name)
			}
		})
	}
}

func TestRunRejectsWrongSHA256AndGeneratesDeterministicOutputs(t *testing.T) {
	dir := t.TempDir()
	badPath := filepath.Join(dir, "bad.h")
	if err := os.WriteFile(badPath, []byte(`PG_KEYWORD("a", A_P, UNRESERVED_KEYWORD, BARE_LABEL)`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run("", filepath.Join(dir, "pred.go"), "", ""); err == nil {
		t.Fatal("run accepted missing -kwlist")
	}
	if err := run(badPath, "", "", filepath.Join(dir, "out.json")); err == nil {
		t.Fatal("run accepted kwlist.h with mismatched sha256")
	}
	if err := run(badPath, "", "", ""); err == nil {
		t.Fatal("run accepted missing output flags")
	}

	pinnedPath := filepath.Join("..", "..", "sql", "postgresql", "testdata", "pg18_kwlist.h")
	pred1 := filepath.Join(dir, "pred1.go")
	kw1 := filepath.Join(dir, "kw1.go")
	aug1 := filepath.Join(dir, "aug1.json")
	if err := run(pinnedPath, pred1, kw1, aug1); err != nil {
		t.Fatalf("first run on pinned pg18_kwlist.h failed: %v", err)
	}
	pred2 := filepath.Join(dir, "pred2.go")
	kw2 := filepath.Join(dir, "kw2.go")
	aug2 := filepath.Join(dir, "aug2.json")
	if err := run(pinnedPath, pred2, kw2, aug2); err != nil {
		t.Fatalf("second run on pinned pg18_kwlist.h failed: %v", err)
	}
	for _, pair := range [][2]string{{pred1, pred2}, {kw1, kw2}, {aug1, aug2}} {
		a, err := os.ReadFile(pair[0])
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a, b) {
			t.Fatalf("non-deterministic output between %s and %s", pair[0], pair[1])
		}
	}

	augRaw, err := os.ReadFile(aug1)
	if err != nil {
		t.Fatal(err)
	}
	var aug categoryAugmentation
	if err := json.Unmarshal(augRaw, &aug); err != nil {
		t.Fatal(err)
	}
	if aug.InputSHA256 != pinnedKWListSHA256 || aug.SourceName != "postgres-kwlist" {
		t.Fatalf("unexpected pinned augment provenance: %+v", aug)
	}
	for _, r := range pg18RuleOrder {
		if len(aug.RuleTokens[r]) == 0 {
			t.Fatalf("expected non-empty ruleTokens[%q]", r)
		}
	}
}
