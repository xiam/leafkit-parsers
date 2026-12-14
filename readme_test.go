package leafkitparsers_test

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const modulePath = "github.com/xiam/leafkit-parsers"

// parserPackages lists every public parser package in this module.
var parserPackages = []string{
	"go",
	"markdown",
	"python",
	"python/prosaproof",
	"sql",
	"sql/mysql",
	"sql/mysql/prosaproof",
	"sql/postgresql",
	"sql/postgresql/prosaproof",
	"sql/tsql",
}

// nonParserPackageRoots are directories that contain Go packages which are not
// language parser packages (test harnesses, runnable examples, codegen tools).
var nonParserPackageRoots = map[string]bool{
	"examples":   true,
	"parsertest": true,
	"tools":      true,
}

func TestParserPackagesDocumented(t *testing.T) {
	// Ensure no new public parser package can be added without updating
	// parserPackages and providing a README.md with a file-parsing example.
	discovered := discoverParserPackages(t, ".")
	expected := append([]string(nil), parserPackages...)
	sort.Strings(expected)
	require.Equal(t, expected, discovered,
		"discovered parser packages differ from parserPackages; add README.md and update parserPackages")

	for _, pkg := range expected {
		pkg := pkg
		t.Run(pkg, func(t *testing.T) {
			readmePath := filepath.Join(filepath.FromSlash(pkg), "README.md")
			raw, err := os.ReadFile(readmePath)
			require.NoError(t, err, "parser package %s must have a README.md", pkg)

			blocks := extractFencedGoBlocks(t, readmePath, string(raw))
			require.NotEmpty(t, blocks, "%s must contain at least one fenced ```go example block", readmePath)

			wantImport := `"` + modulePath + "/" + pkg + `"`
			var hasCompiledFileParseExample bool
			for i, code := range blocks {
				isMain := strings.HasPrefix(strings.TrimSpace(code), "package main")
				if isMain {
					compileGoSnippet(t, pkg, i, code)
				}
				if isMain &&
					(strings.Contains(code, "os.Open(") || strings.Contains(code, "os.ReadFile(")) &&
					strings.Contains(code, "Parse(") &&
					strings.Contains(code, wantImport) {
					hasCompiledFileParseExample = true
				}
			}
			require.True(t, hasCompiledFileParseExample,
				"%s must contain a complete package main Go file-parsing example importing %s and using os.Open or os.ReadFile with Parse",
				readmePath, wantImport)
		})
	}
}

func discoverParserPackages(t *testing.T, root string) []string {
	t.Helper()
	pkgDirs := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (strings.HasPrefix(name, ".") || name == "internal" || name == "testdata" || name == "rawprobe" || name == "vendor") {
				return filepath.SkipDir
			}
			rel := filepath.ToSlash(path)
			if nonParserPackageRoots[rel] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		dir := filepath.ToSlash(filepath.Dir(path))
		if dir == "." {
			return nil
		}
		pkgDirs[dir] = true
		return nil
	})
	require.NoError(t, err)

	out := make([]string, 0, len(pkgDirs))
	for dir := range pkgDirs {
		out = append(out, dir)
	}
	sort.Strings(out)
	return out
}

func extractFencedGoBlocks(t *testing.T, path, md string) []string {
	t.Helper()
	var blocks []string
	lines := strings.Split(md, "\n")
	inGo := false
	var buf strings.Builder
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inGo {
			if trimmed == "```go" {
				inGo = true
				buf.Reset()
			}
			continue
		}
		if trimmed == "```" {
			blocks = append(blocks, buf.String())
			inGo = false
			continue
		}
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	require.False(t, inGo, "%s has an unclosed ```go code fence", path)
	return blocks
}

func compileGoSnippet(t *testing.T, pkg string, idx int, code string) {
	t.Helper()
	tmpDir := t.TempDir()
	srcPath := filepath.Join(tmpDir, "main.go")
	binPath := filepath.Join(tmpDir, "example.bin")
	require.NoError(t, os.WriteFile(srcPath, []byte(code), 0o600))

	cmd := exec.Command("go", "build", "-o", binPath, srcPath)
	cmd.Dir = "."
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	require.NoError(t, err, "README.md Go example #%d in %s failed to compile:\n%s", idx+1, pkg, out.String())
}
