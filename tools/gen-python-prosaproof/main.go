// Command gen-python-prosaproof drives the neutral Prosa peg2prosa CLI against
// a pinned unmodified CPython Grammar/python.gram and applies Python-specific
// soft-keyword operand bindings (DQ_match, DQ_case, DQ_type, DQ_u_5f -> p.Word)
// so soft keywords remain ordinary NAME tokens everywhere outside their
// contextual grammar positions.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	pinnedCPythonTag    = "v3.12.3"
	pinnedGrammarSHA256 = "d7aa9691655c941c4db497fe4461fc033b6e958b8aa39644ebdd0e2a214ab883"
)

// softKeywordTokens maps the neutral double-quoted literal token names emitted
// by peg2prosa for CPython's soft keywords to their exact case-sensitive token text.
var softKeywordTokens = map[string]string{
	"DQ_match": "match",
	"DQ_case":  "case",
	"DQ_type":  "type",
	"DQ_u_5f":  "_",
}

type operandSpec struct {
	Kind    string `json:"kind"`
	Rule    string `json:"rule"`
	Pattern string `json:"pattern,omitempty"`
}

func rewriteSoftKeywordBindings(raw []byte) ([]byte, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse bindings JSON: %w", err)
	}
	opsRaw, ok := doc["operands"]
	if !ok {
		return nil, fmt.Errorf("bindings JSON missing operands object")
	}
	var ops map[string]operandSpec
	if err := json.Unmarshal(opsRaw, &ops); err != nil {
		return nil, fmt.Errorf("parse operands map: %w", err)
	}
	for tokName, word := range softKeywordTokens {
		if _, exists := ops[tokName]; !exists {
			return nil, fmt.Errorf("expected soft-keyword operand %q in peg2prosa bindings", tokName)
		}
		ops[tokName] = operandSpec{
			Kind:    "token",
			Rule:    fmt.Sprintf("p.Tok(p.Word(%q))", word),
			Pattern: fmt.Sprintf("p.Word(%q)", word),
		}
	}
	newOps, err := json.Marshal(ops)
	if err != nil {
		return nil, err
	}
	doc["operands"] = newOps

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func run(args []string) error {
	fs := flag.NewFlagSet("gen-python-prosaproof", flag.ContinueOnError)
	prosaSh := fs.String("prosa-sh", "tools/prosa.sh", "path to tools/prosa.sh")
	gramPath := fs.String("gram", "", "path to unmodified pinned CPython "+pinnedCPythonTag+" Grammar/python.gram")
	verifySHA := fs.String("verify-sha256", pinnedGrammarSHA256, "expected SHA-256 hex digest of Grammar/python.gram")
	manifestPath := fs.String("manifest", "python/prosaproof/select_manifest.json", "path to select_manifest.json")
	prosaOut := fs.String("prosa-out", "python/prosaproof/python_proof_gen.prosa", "output path for generated .prosa fragment")
	bindingsOut := fs.String("bindings-out", "python/prosaproof/python_proof.bindings.json", "output path for generated bindings JSON")
	reportOut := fs.String("report-out", "", "optional output path for peg2prosa -report-detail full JSON (never committed)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*gramPath) == "" {
		return fmt.Errorf("-gram is required (path to unmodified CPython %s Grammar/python.gram)", pinnedCPythonTag)
	}

	tmpDir, err := os.MkdirTemp("", "gen-python-prosaproof-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	rawBindingsPath := filepath.Join(tmpDir, "raw.bindings.json")
	cmdArgs := []string{
		*prosaSh, "peg2prosa",
		"-in", *gramPath,
		"-verify-sha256", *verifySHA,
		"-select-manifest", *manifestPath,
		"-out", *prosaOut,
		"-bindings-out", rawBindingsPath,
	}
	if *reportOut != "" {
		cmdArgs = append(cmdArgs, "-report-detail", "full", "-report-out", *reportOut)
	}
	cmd := exec.Command("sh", cmdArgs...)
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("peg2prosa failed: %w\n%s", err, strings.TrimSpace(string(out)))
	}

	rawBindings, err := os.ReadFile(rawBindingsPath)
	if err != nil {
		return fmt.Errorf("read raw bindings: %w", err)
	}
	finalBindings, err := rewriteSoftKeywordBindings(rawBindings)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*bindingsOut, finalBindings, 0644); err != nil {
		return fmt.Errorf("write bindings %s: %w", *bindingsOut, err)
	}
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "gen-python-prosaproof: %v\n", err)
		os.Exit(1)
	}
}
