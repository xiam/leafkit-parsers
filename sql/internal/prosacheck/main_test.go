package prosacheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestGeneratedFileCurrent(t *testing.T) {
	checked := map[string]bool{}
	for _, fragment := range []string{"core", "tsql/name", "tsql/top", "mysql/name", "mysql/join", "mysql/limit", "postgresql/function_call", "postgresql/dialect"} {
		checked["sql/"+fragment+"_gen.go"] = true
		t.Run(fragment, func(t *testing.T) {
			stem := filepath.Join("../..", fragment)
			got, err := generateFile(stem + ".prosa")
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, read(t, stem+"_gen.go")) {
				t.Fatal("stale rules: run go generate ./sql/...")
			}
		})
	}
	checked["sql/postgresql/prosaproof/pg18_proof_gen.go"] = true
	t.Run("postgresql/prosaproof/pg18_proof", func(t *testing.T) {
		out, err := os.CreateTemp("", "prosa-pg18-proof-*.go")
		if err != nil {
			t.Fatal(err)
		}
		name := out.Name()
		out.Close()
		defer os.Remove(name)
		script, err := filepath.Abs("../../../tools/prosa.sh")
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join("../..", "postgresql", "prosaproof")
		cmd := exec.Command("sh", script, "generate-go",
			"-in", filepath.Join(dir, "pg18_proof_entry.prosa"),
			"-select", "PG18Stmt",
			"-out", name,
			"-package", "prosaproof",
			"-bindings", filepath.Join(dir, "pg18_proof.bindings.json"),
			"-choice-policy", "longest",
		)
		cmd.Env = append(os.Environ(), "GOWORK=off")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s", strings.TrimSpace(string(output)))
		}
		got := read(t, name)
		if !bytes.Equal(got, read(t, filepath.Join(dir, "pg18_proof_gen.go"))) {
			t.Fatal("stale prosaproof rules: run go generate ./sql/...")
		}
	})
	for _, tc := range []struct {
		name  string
		rel   string
		in    string
		out   string
		pkg   string
		regen string
	}{
		{name: "go/rules", rel: "go", in: "rules.prosa", out: "rules_gen.go", pkg: "goparser", regen: "go generate ./go"},
		{name: "markdown/rules", rel: "markdown", in: "rules.prosa", out: "rules_gen.go", pkg: "markdown", regen: "go generate ./markdown"},
		{name: "python/internal/pylex/rules", rel: "python/internal/pylex", in: "rules.prosa", out: "rules_gen.go", pkg: "pylex", regen: "go generate ./python/..."},
		{name: "sql/lex", rel: "sql", in: "lex.prosa", out: "lex_gen.go", pkg: "sql", regen: "go generate ./sql/..."},
		{name: "sql/postgresql/lex", rel: "sql/postgresql", in: "lex.prosa", out: "lex_gen.go", pkg: "postgresql", regen: "go generate ./sql/..."},
		{name: "sql/postgresql/prosaproof/num_rules", rel: "sql/postgresql/prosaproof", in: "num_rules.prosa", out: "num_rules_gen.go", pkg: "prosaproof", regen: "go generate ./sql/..."},
	} {
		checked[tc.rel+"/"+tc.out] = true
		t.Run(tc.name, func(t *testing.T) {
			outPath := filepath.Join(t.TempDir(), tc.out)
			script, err := filepath.Abs("../../../tools/prosa.sh")
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join("../../..", filepath.FromSlash(tc.rel))
			cmd := exec.Command("sh", script, "generate-go",
				"-lexical-only",
				"-in", filepath.Join(dir, tc.in),
				"-out", outPath,
				"-package", tc.pkg,
			)
			cmd.Env = append(os.Environ(), "GOWORK=off")
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s", strings.TrimSpace(string(output)))
			}
			got := read(t, outPath)
			if !bytes.Equal(got, read(t, filepath.Join(dir, tc.out))) {
				t.Fatalf("stale %s/%s: run %s", tc.rel, tc.out, tc.regen)
			}
		})
	}
	checked["sql/mysql/prosaproof/mysql84_proof_gen.go"] = true
	t.Run("mysql/prosaproof/mysql84_proof", func(t *testing.T) {
		out, err := os.CreateTemp("", "prosa-mysql84-proof-*.go")
		if err != nil {
			t.Fatal(err)
		}
		name := out.Name()
		out.Close()
		defer os.Remove(name)
		script, err := filepath.Abs("../../../tools/prosa.sh")
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join("../..", "mysql", "prosaproof")
		cmd := exec.Command("sh", script, "generate-go",
			"-in", filepath.Join(dir, "mysql84_proof_entry.prosa"),
			"-select", "MySQL84Stmt",
			"-out", name,
			"-package", "prosaproof",
			"-bindings", filepath.Join(dir, "mysql84_proof.bindings.json"),
			"-choice-policy", "longest",
		)
		cmd.Env = append(os.Environ(), "GOWORK=off")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s", strings.TrimSpace(string(output)))
		}
		got := read(t, name)
		if !bytes.Equal(got, read(t, filepath.Join(dir, "mysql84_proof_gen.go"))) {
			t.Fatal("stale mysql prosaproof rules: run go generate ./sql/...")
		}
	})
	checked["python/prosaproof/python_proof_gen.go"] = true
	t.Run("python/prosaproof/python_proof", func(t *testing.T) {
		outPath := filepath.Join(t.TempDir(), "python_proof_gen.go")
		script, err := filepath.Abs("../../../tools/prosa.sh")
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join("../../..", "python", "prosaproof")
		cmd := exec.Command("sh", script, "generate-go",
			"-in", filepath.Join(dir, "python_proof_entry.prosa"),
			"-select", "PythonFile",
			"-out", outPath,
			"-package", "prosaproof",
			"-bindings", filepath.Join(dir, "python_proof.bindings.json"),
			"-choice-policy", "first",
		)
		cmd.Env = append(os.Environ(), "GOWORK=off")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s", strings.TrimSpace(string(output)))
		}
		got := read(t, outPath)
		if !bytes.Equal(got, read(t, filepath.Join(dir, "python_proof_gen.go"))) {
			t.Fatal("stale python/prosaproof/python_proof_gen.go: run go generate ./python/prosaproof")
		}
	})
	t.Run("all_generated_files_accounted", func(t *testing.T) {
		nonProsaGenerated := map[string]bool{
			"sql/mysql/prosaproof/lex_gen.go":         true,
			"sql/postgresql/keywords_gen.go":          true,
			"sql/postgresql/prosaproof/kwlist_gen.go": true,
		}
		repoRoot := filepath.Join("..", "..", "..")
		err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				name := d.Name()
				if path != repoRoot && (strings.HasPrefix(name, ".") || name == "testdata" || name == "vendor") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), "_gen.go") {
				return nil
			}
			rel, err := filepath.Rel(repoRoot, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if !checked[rel] && !nonProsaGenerated[rel] {
				t.Errorf("unverified generated file %s: add it to TestGeneratedFileCurrent", rel)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

// Compile a temporary grammar whose WITH TIES suffix is mandatory. Run the
// real public parser against it without modifying the worktree.
func TestRegeneratedParser(t *testing.T) {
	src := string(read(t, "../../tsql/top.prosa"))
	mutated := strings.Replace(src, "(WithTies->ties)?", "(WithTies->ties)", 1)
	if src == mutated {
		t.Fatal("missing optional suffix")
	}
	code, err := generateSource(t, "tsql/top", mutated, "Top", "ties")
	if err != nil {
		t.Fatal(err)
	}
	runMutation(t, "tsql", "top", code, `package tsql_test
import ("testing"; "github.com/xiam/leafkit-parsers/sql"; "github.com/xiam/leafkit-parsers/sql/tsql")
func TestModifiedProsa(t *testing.T) {
 for _, c := range []struct{query string; valid bool}{
  {"SELECT TOP (1) id FROM t",false},
  {"SELECT TOP (1) WITH TIES id FROM t ORDER BY id",true},
  {"SELECT id FROM t",true},
 } {
  root, err := tsql.Parse(sql.NewSnapshot("mutation",c.query))
  if err != nil { t.Fatal(err) }
  if got := len(sql.Diagnostics(root))==0; got != c.valid { t.Errorf("%q valid: got %v, want %v",c.query,got,c.valid) }
 }
}
`)
}

func TestRegeneratedMySQLJoin(t *testing.T) {
	src := string(read(t, "../../mysql/join.prosa"))
	mutated := strings.Replace(src, "(OnKeyword Comparison->condition)?", "(OnKeyword Comparison->condition)", 1)
	if mutated == src {
		t.Fatal("missing optional ON clause")
	}
	code, err := generateSource(t, "mysql/join", mutated, "StraightJoin", "condition")
	if err != nil {
		t.Fatal(err)
	}
	runMutation(t, "mysql", "join", code, `package mysql_test
import (
 "testing"
 "github.com/xiam/leafkit-parsers/sql"
 "github.com/xiam/leafkit-parsers/sql/mysql"
)
func TestModifiedProsa(t *testing.T) {
 for _, tc := range []struct{query string; valid bool}{
  {"SELECT * FROM a STRAIGHT_JOIN b", false},
  {"SELECT * FROM a STRAIGHT_JOIN b ON a.id = b.id", true},
  {"SELECT * FROM a INNER JOIN b ON a.id = b.id", true},
 } {
  root,err:=mysql.Parse(sql.NewSnapshot("mutation",tc.query))
  if err!=nil {t.Fatal(err)}
  if got:=len(sql.Diagnostics(root))==0;got!=tc.valid {t.Errorf("%q valid = %v",tc.query,got)}
 }
}
`)
}

func runMutation(t *testing.T, dialect, fragment string, code []byte, test string) {
	t.Helper()
	dir := t.TempDir()
	pkg, err := filepath.Abs(filepath.Join("../..", dialect))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for name, body := range map[string][]byte{fragment + "_gen.go": code, "prosa_mutation_test.go": []byte(test)} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
		files[filepath.Join(pkg, name)] = path
	}
	overlay := filepath.Join(dir, "overlay.json")
	data, err := json.Marshal(map[string]any{"Replace": files})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(overlay, data, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-overlay", overlay, "-vet=off", "-count=1", "-v", "-run", "^TestModifiedProsa$", ".")
	cmd.Dir = pkg
	output, err := cmd.CombinedOutput()
	passBanner := []byte("--- PASS" + ": TestModifiedProsa")
	if err != nil || !bytes.Contains(output, passBanner) {
		t.Fatalf("modified parser: %v\n%s", err, output)
	}
}

func TestRejectedSource(t *testing.T) {
	for _, body := range []string{"Missing", `"TOP"`, `TopKeyword*`, "(TopKeyword", "Top", "Number->", "TopKeyword->typo", "TopKeyword | Number"} {
		source := string(read(t, "../../tsql/top.prosa"))
		lines := strings.Split(source, "\n")
		for i, line := range lines {
			if strings.HasPrefix(line, "root Top =") {
				lines[i] = "root Top = " + body
			}
		}
		if _, err := generateSource(t, "tsql/top", strings.Join(lines, "\n")); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

func TestRejectIncompatibleBuilderShape(t *testing.T) {
	base := string(read(t, "../../tsql/top.prosa"))
	for _, change := range [][2]string{
		{"count.Count->count", "count.Count"},
		{"count.Count->count", "TopKeyword"},
		{"count.Count->count", "(count.Count->count)?"},
		{"count.Count->count", "count.Count->count count.Count->count"},
		{"WithTies->ties", "WithTies->ties WithTies->ties"},
		{"WithKeyword TiesKeyword", "WithKeyword Count TiesKeyword"},

		{"WithKeyword TiesKeyword", "WithKeyword"},
		{"WithKeyword TiesKeyword", "WithKeyword | TiesKeyword"},
		{"WithKeyword TiesKeyword", "(WithKeyword TiesKeyword)?"},
		{"WithKeyword TiesKeyword", "WithKeyword? TiesKeyword?"},
	} {
		input := strings.Replace(base, change[0], change[1], 1)
		if input == base {
			t.Fatalf("missing test input %q", change[0])
		}
		if _, err := generateSource(t, "tsql/top", input); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
}

func TestLimitCaptureCardinality(t *testing.T) {
	base := string(read(t, "../../mysql/limit.prosa"))
	for _, replacement := range []string{"Offset->offset", "count.Count->count count.Count->count", "count.Count->offset", "Missing->count"} {
		src := strings.Replace(base, "count.Count->count |", replacement+" |", 1)
		if src == base {
			t.Fatal("missing comma alternative")
		}
		if _, err := generateSource(t, "mysql/limit", src); err == nil {
			t.Errorf("accepted %q in comma alternative", replacement)
		}
	}
}

// Run the actual file-based compiler with the same relative layout as sql/.
func generateSource(t *testing.T, stem, source string, required ...string) ([]byte, error) {
	t.Helper()
	dir := t.TempDir()
	writeGrammar(t, dir, "shared/count", string(read(t, "../../shared/count.prosa")))
	writeBindings(t, dir, stem)
	if len(required) == 2 {
		path := filepath.Join(dir, stem+".bindings.json")
		var b map[string]any
		if err := json.Unmarshal(read(t, path), &b); err != nil {
			t.Fatal(err)
		}
		b["rules"].(map[string]any)[required[0]].(map[string]any)["fields"].(map[string]any)[required[1]].(map[string]any)["shape"] = "required"
		data, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return generateFile(writeGrammar(t, dir, stem, source))
}
func writeGrammar(t *testing.T, dir, stem, source string) string {
	t.Helper()
	path := filepath.Join(dir, stem+".prosa")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func TestSharedCountMutation(t *testing.T) {
	dir := t.TempDir()
	shared := writeGrammar(t, dir, "shared/count", "node Count = Number?\n")
	expected, err := os.Stat(shared)
	if err != nil {
		t.Fatal(err)
	}
	for _, stem := range []string{"mysql/limit", "tsql/top", "postgresql/dialect"} {
		writeBindings(t, dir, stem)
		entry := writeGrammar(t, dir, stem, string(read(t, "../../"+stem+".prosa")))
		_, err := generateFile(entry)
		if err == nil {
			t.Fatalf("%s accepted optional Number", stem)
		}
		file, _, ok := strings.Cut(err.Error(), ":1 at byte")
		if !ok || !strings.Contains(err.Error(), "Count must consume exactly one Number token") {
			t.Fatalf("%s: %v", stem, err)
		}
		actual, err := os.Stat(file)
		if err != nil || !os.SameFile(expected, actual) {
			t.Errorf("%s: expected diagnostic at %s, got %s", stem, shared, file)
		}
	}
}

func TestUnusedEntryBindings(t *testing.T) {
	for _, tc := range []struct{ name, body, diagnostic string }{
		{"Unbound", "Number", "binding"},
		{"WithTies", "WithKeyword", "TiesKeyword"},
	} {
		source := string(read(t, "../../tsql/top.prosa"))
		if tc.name == "Unbound" {
			source += "\nnode Unbound = " + tc.body
		} else {
			source = strings.Replace(source, "WithKeyword TiesKeyword", tc.body, 1)
			source = strings.Replace(source, " (WithTies->ties)?", "", 1)
		}
		var err error
		if tc.name == "WithTies" {
			dir := t.TempDir()
			writeGrammar(t, dir, "shared/count", string(read(t, "../../shared/count.prosa")))
			writeBindings(t, dir, "tsql/top")
			path := filepath.Join(dir, "tsql/top.bindings.json")
			var b map[string]any
			if err := json.Unmarshal(read(t, path), &b); err != nil {
				t.Fatal(err)
			}
			delete(b["rules"].(map[string]any)["Top"].(map[string]any)["fields"].(map[string]any), "ties")
			data, e := json.Marshal(b)
			if e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(path, data, 0600); e != nil {
				t.Fatal(e)
			}
			_, err = generateFile(writeGrammar(t, dir, "tsql/top", source))
		} else {
			_, err = generateSource(t, "tsql/top", source)
		}
		if err == nil || !strings.Contains(err.Error(), "top.prosa:") || !strings.Contains(err.Error(), tc.diagnostic) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func writeBindings(t *testing.T, dir, stem string) {
	t.Helper()
	path := filepath.Join(dir, stem+".bindings.json")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, read(t, "../../"+stem+".bindings.json"), 0600); err != nil {
		t.Fatal(err)
	}
}

// All compilation, matching and rendering goes through the pinned external CLI.
func generateFile(path string) ([]byte, error) {
	out, err := os.CreateTemp("", "prosa-output-*.go")
	if err != nil {
		return nil, err
	}
	name := out.Name()
	out.Close()
	defer os.Remove(name)
	stem := strings.TrimSuffix(path, ".prosa")
	pkg := filepath.Base(filepath.Dir(path))
	script, err := filepath.Abs("../../../tools/prosa.sh")
	if err != nil {
		return nil, err
	}
	selection, entry := "-entry-rule", strings.ToUpper(filepath.Base(stem)[:1])+filepath.Base(stem)[1:]
	if filepath.Base(stem) == "function_call" {
		selection, entry = "-select", "FunctionCall"
	} else if filepath.Base(stem) == "dialect" {
		selection, entry = "-select", "Dialect"
	} else if filepath.Base(stem) == "core" {
		selection, entry = "-select", "Core"
		pkg = "sql"
	}
	cmd := exec.Command("sh", script, "generate-go", "-in", path, "-out", name, "-package", pkg, "-bindings", stem+".bindings.json", selection, entry)
	cmd.Env = append(os.Environ(), "GOWORK=off")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%s", strings.TrimSpace(string(output)))
	}
	return os.ReadFile(name)
}

// A valid required capture must not conceal an extra operand that the typed
// builder would otherwise discard. This invariant belongs to Prosa's compiler.
func TestRejectUncapturedFieldOperands(t *testing.T) {
	for _, stem := range []string{"tsql/top", "mysql/limit", "postgresql/dialect"} {
		t.Run(stem, func(t *testing.T) {
			base := string(read(t, "../../"+stem+".prosa"))
			source := strings.Replace(base, "count.Count->count", "count.Count->count count.Count", 1)
			if source == base {
				t.Fatal("missing required Count capture")
			}
			_, err := generateSource(t, stem, source)
			if err == nil {
				t.Fatal("accepted an uncaptured Count beside the required count capture")
			}
			if !strings.Contains(err.Error(), filepath.Base(stem)+".prosa:") || !strings.Contains(err.Error(), "Count") || !strings.Contains(err.Error(), "captur") {
				t.Fatalf("expected defining-source uncaptured Count diagnostic, got %v", err)
			}
		})
	}
}

func TestFunctionCallCaptures(t *testing.T) {
	base := string(read(t, "../../postgresql/function_call.prosa"))
	for _, replacement := range []string{"CallName", "CallName->name CallName"} {
		source := strings.Replace(base, "CallName->name", replacement, 1)
		_, err := generateSource(t, "postgresql/function_call", source)
		if err == nil || !strings.Contains(err.Error(), "captur") {
			t.Errorf("accepted missing direct capture %q: %v", replacement, err)
		}
	}
}

func TestRecursiveFunctionCallCaptures(t *testing.T) {
	base := string(read(t, "../../postgresql/function_call.prosa"))
	for _, replacement := range []string{"(FunctionCall | Scalar)", "(FunctionCall | Scalar)->arguments FunctionCall", "(FunctionCall | Scalar)->arguments Scalar"} {
		source := strings.Replace(base, "(FunctionCall | Scalar)->arguments", replacement, 1)
		_, err := generateSource(t, "postgresql/function_call", source)
		if err == nil || !strings.Contains(err.Error(), "captur") {
			t.Errorf("accepted missing direct recursive capture %q: %v", replacement, err)
		}
	}
}

func TestCoreSQLCaptureAndTransparentContracts(t *testing.T) {
	base := string(read(t, "../../core.prosa"))
	// Removing a required direct capture on Table must fail compilation.
	missingCap := strings.Replace(base, "IdentifierRef->name", "IdentifierRef", 1)
	if missingCap == base {
		t.Fatal("missing Table IdentifierRef->name")
	}
	if _, err := generateSource(t, "core", missingCap); err == nil || !strings.Contains(err.Error(), "core.prosa:") {
		t.Fatalf("accepted uncaptured Table name: %v", err)
	}
	// Adding a capture to a transparent rule (Core) must be rejected by Prosa.
	transparentCap := strings.Replace(base, "node Core = {", "node Core = {\n    Name->leak |", 1)
	if _, err := generateSource(t, "core", transparentCap); err == nil || !strings.Contains(err.Error(), "transparent") {
		t.Fatalf("accepted capture in transparent host rule: %v", err)
	}
}

func TestRegeneratedSQLCoreMutation(t *testing.T) {
	// Mutating Table to require an explicit AS alias proves sql/core.prosa drives sql.Parse.
	base := string(read(t, "../../core.prosa"))
	mutated := strings.Replace(base, `node Table = IdentifierRef->name ("AS" NameRef->alias)?`, `node Table = IdentifierRef->name "AS" NameRef->alias`, 1)
	if mutated == base {
		t.Fatal("missing Table production")
	}
	dir := t.TempDir()
	writeBindings(t, dir, "core")
	path := filepath.Join(dir, "core.bindings.json")
	var b map[string]any
	if err := json.Unmarshal(read(t, path), &b); err != nil {
		t.Fatal(err)
	}
	b["rules"].(map[string]any)["Table"].(map[string]any)["fields"].(map[string]any)["alias"].(map[string]any)["shape"] = "required"
	data, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	code, err := generateFile(writeGrammar(t, dir, "core", mutated))
	if err != nil {
		t.Fatal(err)
	}
	runMutation(t, ".", "core", code, `package sql_test
import ("testing"; "github.com/xiam/leafkit-parsers/sql")
func TestModifiedProsa(t *testing.T) {
 for _, tc := range []struct{query string; valid bool}{
  {"SELECT id FROM users", false},
  {"SELECT id FROM users AS u", true},
 } {
  root, err := sql.Parse(sql.NewSnapshot("mutation", tc.query))
  if err != nil { t.Fatal(err) }
  if got := len(sql.Diagnostics(root)) == 0; got != tc.valid { t.Errorf("%q valid = %v, want %v", tc.query, got, tc.valid) }
 }
}
`)
}

func TestPostgresDialectCaptureAndCardinality(t *testing.T) {
	base := string(read(t, "../../postgresql/dialect.prosa"))
	cases := [][2]string{
		// Removing required direct capture on Between
		{"Arithmetic->value", "Arithmetic"},
		// Extra uncaptured Arithmetic beside required capture on Between
		{"Arithmetic->upper", "Arithmetic->upper Arithmetic"},
		// Removing required direct capture on DistinctOn
		{"ExpressionListOp->expressions", "ExpressionListOp"},
		// Removing required direct capture on FunctionProjection
		{"FunctionCall->expression", "FunctionCall"},
		// Removing required direct capture on StandaloneOffset
		{"OffsetCount->value", "OffsetCount"},
		// Removing required direct capture on LimitCountOnly
		{"LimitKeyword count.Count->count", "LimitKeyword count.Count"},
		// Duplicate count capture in Limit (violates required shape)
		{"LimitKeyword count.Count->count (OffsetKeyword", "LimitKeyword count.Count->count count.Count->count (OffsetKeyword"},
		// Removing required direct capture on Fetch
		{"FetchOption->option", "FetchOption"},
	}
	for _, tc := range cases {
		mutated := strings.Replace(base, tc[0], tc[1], 1)
		if mutated == base {
			t.Fatalf("missing target %q in dialect.prosa", tc[0])
		}
		if _, err := generateSource(t, "postgresql/dialect", mutated); err == nil {
			t.Errorf("accepted invalid postgres dialect mutation %q -> %q", tc[0], tc[1])
		}
	}
}

func TestRegeneratedPostgresDialectMutation(t *testing.T) {
	// Mutating Between to require NOT proves sql/postgresql/dialect.prosa drives postgresql.Parse.
	base := string(read(t, "../../postgresql/dialect.prosa"))
	mutated := strings.Replace(base, "(NotOperator->not)?", "NotOperator->not", 1)
	if mutated == base {
		t.Fatal("missing optional NotOperator->not in Between")
	}
	code, err := generateSource(t, "postgresql/dialect", mutated, "Between", "not")
	if err != nil {
		t.Fatal(err)
	}
	runMutation(t, "postgresql", "dialect", code, `package postgresql_test
import ("testing"; "github.com/xiam/leafkit-parsers/sql"; "github.com/xiam/leafkit-parsers/sql/postgresql")
func TestModifiedProsa(t *testing.T) {
 for _, tc := range []struct{query string; valid bool}{
  {"SELECT id FROM t WHERE id BETWEEN 1 AND 10", false},
  {"SELECT id FROM t WHERE id NOT BETWEEN 1 AND 10", true},
 } {
  root, err := postgresql.Parse(sql.NewSnapshot("mutation", tc.query))
  if err != nil { t.Fatal(err) }
  if got := len(sql.Diagnostics(root)) == 0; got != tc.valid { t.Errorf("%q valid = %v, want %v", tc.query, got, tc.valid) }
 }
}
`)
}

// Locks the host-owned p.Expr boundary in sql/grammar.go: pinned Prosa e06255c
// rejects binding an opaque host p.Ref(...) as an expr atom, so arithmetic and
// compound where remain host-owned to preserve live SQL dialect composition.
func TestHostOwnedExprRefBoundary(t *testing.T) {
	dir := t.TempDir()
	prosaPath := writeGrammar(t, dir, "sql/expr_ref", `language ExprRefBoundary

expr Where = {
  atom NotRef;
  infix left 1 "OR" as Or;
  infix left 2 "AND" as And;
}

root Entry = Where
`)
	bindings := `{
  "prefix": "prosa",
  "operands": {
    "NotRef": {
      "kind": "node",
      "rule": "p.Ref(\"not\")"
    }
  },
  "literals": {
    "OR": "kw(\"OR\")",
    "AND": "kw(\"AND\")"
  },
  "rules": {
    "Where": { "slot": "\"where\"" }
  }
}`
	bindingsPath := filepath.Join(dir, "sql/expr_ref.bindings.json")
	if err := os.WriteFile(bindingsPath, []byte(bindings), 0600); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("../../../tools/prosa.sh")
	if err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(dir, "expr_ref_gen.go")
	cmd := exec.Command("sh", script, "generate-go",
		"-in", prosaPath,
		"-out", outPath,
		"-package", "sql",
		"-bindings", bindingsPath,
		"-entry-rule", "Entry",
	)
	cmd.Env = append(os.Environ(), "GOWORK=off")
	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("expected pinned Prosa to reject opaque host p.Ref expr atom")
	}
	if !strings.Contains(string(output), "expression atom must consume at least one token") {
		t.Fatalf("unexpected diagnostic for opaque host p.Ref expr atom:\n%s", strings.TrimSpace(string(output)))
	}
}
