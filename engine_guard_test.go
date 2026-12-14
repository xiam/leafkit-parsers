package leafkitparsers_test

import (
	goparser "go/parser"
	gotoken "go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	bytescanPrefix = "github.com/xiam/bytescan"
	leafkitPrefix  = "github.com/xiam/leafkit"
)

// forbiddenParserImports lists stdlib lexing/parsing packages that non-test
// parser code must not import. Lexing and parsing must build on ByteScan
// and/or LeafKit instead.
var forbiddenParserImports = map[string]bool{
	"bufio":        true,
	"go/parser":    true,
	"go/scanner":   true,
	"regexp":       true,
	"text/scanner": true,
}

// TestEngineImports locks the ByteScan/LeafKit-only lexing and parsing
// invariant across every non-test Go file in all parser packages (including
// internal parser helpers such as python/internal/pylex and mechanical proof
// packages).
func TestEngineImports(t *testing.T) {
	pkgFiles := discoverAllParserPackageFiles(t, ".")
	require.NotEmpty(t, pkgFiles, "expected at least one parser package")

	// Verify every known public parser package and shared internal lexer
	// package is covered by the dynamic discovery.
	expectedMin := append(append([]string(nil), parserPackages...), "python/internal/pylex")
	for _, pkg := range expectedMin {
		require.Contains(t, pkgFiles, pkg, "dynamic parser discovery missed %s", pkg)
	}

	pkgNames := make([]string, 0, len(pkgFiles))
	for pkg := range pkgFiles {
		pkgNames = append(pkgNames, pkg)
	}
	sort.Strings(pkgNames)

	pkgImports := make(map[string]map[string]bool, len(pkgFiles))
	fset := gotoken.NewFileSet()

	for _, pkg := range pkgNames {
		imports := map[string]bool{}
		for _, file := range pkgFiles[pkg] {
			parsed, err := goparser.ParseFile(fset, file, nil, goparser.ImportsOnly)
			require.NoError(t, err, "parse imports of %s", file)
			for _, spec := range parsed.Imports {
				imp, err := strconv.Unquote(spec.Path.Value)
				require.NoError(t, err, "unquote import %s in %s", spec.Path.Value, file)
				if forbiddenParserImports[imp] {
					t.Errorf("%s imports forbidden package %q; parser packages must use ByteScan and/or LeafKit", filepath.ToSlash(file), imp)
				}
				imports[imp] = true
			}
		}
		pkgImports[pkg] = imports
	}

	// Every parser package must depend on ByteScan and/or LeafKit directly or
	// through another parser package in this module.
	visiting := map[string]bool{}
	memo := map[string]bool{}
	var usesEngine func(pkg string) bool
	usesEngine = func(pkg string) bool {
		if v, ok := memo[pkg]; ok {
			return v
		}
		if visiting[pkg] {
			return false
		}
		visiting[pkg] = true
		defer delete(visiting, pkg)

		for imp := range pkgImports[pkg] {
			if hasEnginePrefix(imp) {
				memo[pkg] = true
				return true
			}
			if strings.HasPrefix(imp, modulePath+"/") {
				sub := strings.TrimPrefix(imp, modulePath+"/")
				if _, ok := pkgImports[sub]; ok && usesEngine(sub) {
					memo[pkg] = true
					return true
				}
			}
		}
		memo[pkg] = false
		return false
	}

	for _, pkg := range pkgNames {
		if !usesEngine(pkg) {
			t.Errorf("parser package %s does not build on %s or %s (directly or via an in-repo parser package)", pkg, bytescanPrefix, leafkitPrefix)
		}
	}
}

func hasEnginePrefix(imp string) bool {
	return imp == bytescanPrefix ||
		strings.HasPrefix(imp, bytescanPrefix+"/") ||
		imp == leafkitPrefix ||
		strings.HasPrefix(imp, leafkitPrefix+"/")
}

// discoverAllParserPackageFiles walks the repository for all non-test Go files
// belonging to parser packages, including internal parser packages (such as
// python/internal/pylex) while excluding root package files, examples,
// parsertest, and tools.
func discoverAllParserPackageFiles(t *testing.T, root string) map[string][]string {
	t.Helper()
	pkgFiles := map[string][]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "rawprobe" || name == "vendor") {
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
		pkgFiles[dir] = append(pkgFiles[dir], path)
		return nil
	})
	require.NoError(t, err)
	for _, files := range pkgFiles {
		sort.Strings(files)
	}
	return pkgFiles
}
