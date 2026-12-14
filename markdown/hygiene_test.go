package markdown

import (
	"fmt"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runeRange is a range of code points, both ends included.
type runeRange struct {
	first, last rune
	what        string
}

// forbiddenInSource lists the characters that no source file of this package
// may hold as a literal: a reader of the file does not see them, or they
// change the order in which the reader sees the text. A test input that needs
// one writes it as a Go escape sequence. The bounds are numbers so that this
// file holds none of the characters itself.
var forbiddenInSource = []runeRange{
	{0x0000, 0x0008, "C0 control"},
	{0x000B, 0x000C, "C0 control"},
	{0x000E, 0x001F, "C0 control"},
	{0x007F, 0x009F, "delete or C1 control"},
	{0x00A0, 0x00A0, "no-break space"},
	{0x00AD, 0x00AD, "soft hyphen"},
	{0x034F, 0x034F, "combining grapheme joiner"},
	{0x061C, 0x061C, "Arabic letter mark"},
	{0x180E, 0x180E, "Mongolian vowel separator"},
	{0x2000, 0x200F, "space, zero-width or direction mark"},
	{0x2028, 0x202F, "separator, direction control or narrow space"},
	{0x205F, 0x206F, "space, invisible operator or direction control"},
	{0x3000, 0x3000, "ideographic space"},
	{0xFE00, 0xFE0F, "variation selector"},
	{0xFEFF, 0xFEFF, "byte order mark"},
	{0xFFF9, 0xFFFB, "interlinear annotation"},
	{0xE0000, 0xE0FFF, "tag or variation selector"},

	{0x0590, 0x08FF, "right-to-left letter"},
	{0xFB1D, 0xFDFF, "right-to-left letter"},
	{0xFE70, 0xFEFC, "right-to-left letter"},
	{0x10800, 0x10FFF, "right-to-left letter"},
	{0x1E800, 0x1EFFF, "right-to-left letter"},
}

// forbidden says whether r may not be a literal in a source file, and why.
func forbidden(r rune) (string, bool) {
	for _, rr := range forbiddenInSource {
		if rr.first <= r && r <= rr.last {
			return rr.what, true
		}
	}
	return "", false
}

// hygieneFindings lists each forbidden character of src, with its line.
func hygieneFindings(src []byte) []string {
	var findings []string
	line := 1
	for at := 0; at < len(src); {
		r, size := utf8.DecodeRune(src[at:])
		switch {
		case r == utf8.RuneError && size == 1:
			findings = append(findings, fmt.Sprintf("line %d: byte 0x%02X is not valid UTF-8", line, src[at]))
		case r == '\n':
			line++
		default:
			if what, bad := forbidden(r); bad {
				findings = append(findings, fmt.Sprintf("line %d: U+%04X (%s)", line, r, what))
			}
		}
		at += size
	}
	return findings
}

func TestForbiddenCharacters(t *testing.T) {
	for _, r := range []rune{
		0x00, 0x08, 0x0B, 0x0C, 0x1B, 0x7F, 0x85, 0x9F, 0xA0, 0xAD, 0x034F, 0x061C, 0x180E,
		0x2000, 0x200B, 0x200D, 0x200E, 0x200F, 0x2028, 0x202A, 0x202E, 0x202F, 0x205F, 0x2060,
		0x2066, 0x2069, 0x206F, 0x3000, 0xFE00, 0xFE0F, 0xFEFF, 0xFFF9, 0xFFFB, 0xE0001, 0xE0020,
		0xE007F, 0xE0100, 0xE0FFF,
		0x0590, 0x05D0, 0x0627, 0x08FF, 0xFB1D, 0xFDFF, 0xFE70, 0xFEFC, 0x10800, 0x10FFF, 0x1E800, 0x1E900, 0x1EFFF,
	} {
		_, bad := forbidden(r)
		assert.True(t, bad, "U+%04X is forbidden", r)
	}
	for _, r := range []rune{
		'\t', '\n', '\r', ' ', 'a', '~', 0xA1, 0xE9, 0xEF, 0x03BB, 0x058F, 0x0900, 0x1FFF, 0x2010, 0x2027,
		0x2030, 0x205E, 0x2070, 0x2192, 0x3001, 0x4E2D, 0xFB1C, 0xFE10, 0xFE6F, 0xFEFD, 0xFFFC, 0xFFFD,
		0x107FF, 0x11000, 0x1F600, 0xE1000,
	} {
		what, bad := forbidden(r)
		assert.False(t, bad, "U+%04X is allowed, not %s", r, what)
	}

	assert.Equal(t, []string{
		"line 2: U+200B (space, zero-width or direction mark)",
		"line 3: U+05D0 (right-to-left letter)",
		"line 3: byte 0xFF is not valid UTF-8",
	}, hygieneFindings([]byte("a\tb\r\nc\U0000200Bd\n\U000005D0\xff")))
}

// TestSourceHasNoInvisibleOrBidirectionalCharacters reads every Go, Prosa, and
// Markdown file of this package. The package is used to find hidden text, so
// its own source must show a reader every character it holds. The corpus
// under testdata is JSON and is not read here: JSON escapes are data.
func TestSourceHasNoInvisibleOrBidirectionalCharacters(t *testing.T) {
	checked := 0
	prosaChecked := 0
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		isProsa := strings.HasSuffix(path, ".prosa")
		if !strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, ".md") && !isProsa {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		checked++
		if isProsa {
			prosaChecked++
		}
		for _, finding := range hygieneFindings(src) {
			assert.Fail(t, "a forbidden character is in a source file", "%s, %s", path, finding)
		}
		return nil
	})
	require.NoError(t, err)
	// The package has more than ten Go, Prosa, and Markdown files.
	require.GreaterOrEqual(t, checked, 10, "the walk found too few files")
	require.GreaterOrEqual(t, prosaChecked, 1, "expected at least one .prosa source file")
}

// forbiddenUnicodeHelpers lists standard-library and ByteScan selectors that
// read Go toolchain Unicode tables (case folding, categories, or white space).
var forbiddenUnicodeHelpers = map[string]map[string]bool{
	"bytes": {
		"EqualFold":      true,
		"Fields":         true,
		"FieldsSeq":      true,
		"Title":          true,
		"ToLower":        true,
		"ToLowerSpecial": true,
		"ToTitle":        true,
		"ToTitleSpecial": true,
		"ToUpper":        true,
		"ToUpperSpecial": true,
		"TrimSpace":      true,
	},
	"strings": {
		"EqualFold":      true,
		"Fields":         true,
		"FieldsSeq":      true,
		"Title":          true,
		"ToLower":        true,
		"ToLowerSpecial": true,
		"ToTitle":        true,
		"ToTitleSpecial": true,
		"ToUpper":        true,
		"ToUpperSpecial": true,
		"TrimSpace":      true,
	},
	"github.com/xiam/bytescan/rules/core": {
		"AnyLiteralIgnoreCase":        true,
		"KeywordsIgnoreCase":          true,
		"KeywordsIgnoreCaseWithGuard": true,
		"LiteralIgnoreCase":           true,
	},
}

func toolchainUnicodeFindings(filename string, src any) ([]string, error) {
	fset := gotoken.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, 0)
	if err != nil {
		return nil, err
	}
	var findings []string
	aliases := map[string]string{}
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, err
		}
		if path == "unicode" || (strings.HasPrefix(path, "unicode/") && path != "unicode/utf8") {
			pos := fset.Position(imp.Pos())
			findings = append(findings, fmt.Sprintf("%s:%d: forbidden import %q reads Go toolchain Unicode tables", pos.Filename, pos.Line, path))
			continue
		}
		if _, watched := forbiddenUnicodeHelpers[path]; !watched {
			continue
		}
		name := filepath.Base(path)
		if imp.Name != nil {
			if imp.Name.Name == "." {
				pos := fset.Position(imp.Pos())
				findings = append(findings, fmt.Sprintf("%s:%d: dot import %q cannot be checked for toolchain Unicode helpers", pos.Filename, pos.Line, path))
				continue
			}
			if imp.Name.Name == "_" {
				continue
			}
			name = imp.Name.Name
		}
		aliases[name] = path
	}
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		pkgPath, watched := aliases[id.Name]
		if !watched {
			return true
		}
		if forbiddenUnicodeHelpers[pkgPath][sel.Sel.Name] {
			pos := fset.Position(sel.Pos())
			findings = append(findings, fmt.Sprintf("%s:%d: forbidden call %s.%s reads Go toolchain Unicode tables", pos.Filename, pos.Line, pkgPath, sel.Sel.Name))
		}
		return true
	})
	return findings, nil
}

// TestNoToolchainUnicodeTables checks that no non-test Go file of this package
// reads Unicode tables from the Go toolchain directly or through ByteScan's
// Unicode-folding constructors. unicode/utf8 is allowed.
func TestNoToolchainUnicodeTables(t *testing.T) {
	checked := 0
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		checked++
		findings, parseErr := toolchainUnicodeFindings(path, nil)
		require.NoError(t, parseErr)
		for _, finding := range findings {
			assert.Fail(t, "non-test file reads Go toolchain Unicode tables", "%s", finding)
		}
		return nil
	})
	require.NoError(t, err)
	require.GreaterOrEqual(t, checked, 4, "expected at least four non-test Go files")
}

func TestNoToolchainUnicodeTablesGuard(t *testing.T) {
	badCases := []struct {
		name    string
		src     string
		wantSub string
	}{
		{
			name:    "unicode import",
			src:     "package p\nimport \"unicode\"\nvar _ = unicode.IsSpace\n",
			wantSub: `forbidden import "unicode"`,
		},
		{
			name:    "bytes.EqualFold",
			src:     "package p\nimport \"bytes\"\nvar _ = bytes.EqualFold\n",
			wantSub: "bytes.EqualFold",
		},
		{
			name:    "bytes.TrimSpace",
			src:     "package p\nimport \"bytes\"\nvar _ = bytes.TrimSpace\n",
			wantSub: "bytes.TrimSpace",
		},
		{
			name:    "strings.ToLower",
			src:     "package p\nimport s \"strings\"\nvar _ = s.ToLower\n",
			wantSub: "strings.ToLower",
		},
		{
			name:    "bytescan AnyLiteralIgnoreCase",
			src:     "package p\nimport \"github.com/xiam/bytescan/rules/core\"\nvar _ = core.AnyLiteralIgnoreCase\n",
			wantSub: "github.com/xiam/bytescan/rules/core.AnyLiteralIgnoreCase",
		},
		{
			name:    "bytescan LiteralIgnoreCase",
			src:     "package p\nimport c \"github.com/xiam/bytescan/rules/core\"\nvar _ = c.LiteralIgnoreCase\n",
			wantSub: "github.com/xiam/bytescan/rules/core.LiteralIgnoreCase",
		},
		{
			name:    "bytescan KeywordsIgnoreCase",
			src:     "package p\nimport \"github.com/xiam/bytescan/rules/core\"\nvar _ = core.KeywordsIgnoreCase\n",
			wantSub: "github.com/xiam/bytescan/rules/core.KeywordsIgnoreCase",
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			findings, err := toolchainUnicodeFindings("bad.go", tc.src)
			require.NoError(t, err)
			require.NotEmpty(t, findings)
			assert.Contains(t, strings.Join(findings, "\n"), tc.wantSub)
		})
	}

	okSrc := "package p\nimport (\n\t\"bytes\"\n\t\"unicode/utf8\"\n\t\"github.com/xiam/bytescan/rules/core\"\n)\nvar _ = bytes.IndexByte\nvar _ = utf8.DecodeRune\nvar _ = core.Literal\n"
	findings, err := toolchainUnicodeFindings("ok.go", okSrc)
	require.NoError(t, err)
	assert.Empty(t, findings)
}

// TestNoLeafKitImports enforces markdown/contract.md: non-test files of package
// markdown (including Prosa-generated rules_gen.go) must stay pure ByteScan and
// must never import github.com/xiam/leafkit or any subpackage.
func TestNoLeafKitImports(t *testing.T) {
	checked := 0
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		checked++
		fset := gotoken.NewFileSet()
		file, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		require.NoError(t, parseErr)
		for _, imp := range file.Imports {
			p, unqErr := strconv.Unquote(imp.Path.Value)
			require.NoError(t, unqErr)
			if p == "github.com/xiam/leafkit" || strings.HasPrefix(p, "github.com/xiam/leafkit/") {
				assert.Fail(t, "markdown non-test file must not import leafkit", "%s imports %q", path, p)
			}
		}
		return nil
	})
	require.NoError(t, err)
	require.GreaterOrEqual(t, checked, 5, "expected at least five non-test Go files including rules_gen.go")
}
