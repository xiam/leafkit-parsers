// Command gen-mysql84-prosaproof parses pinned upstream MySQL 8.4.0 sql/lex.h
// (verified against its pinned SHA-256 digest) and emits deterministic Go
// keyword/function lookup tables for sql/mysql/prosaproof.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"go/format"
	"os"
	"sort"
	"strings"
)

const (
	// PinnedLexHSHA256 is the exact SHA-256 digest of unmodified upstream
	// MySQL 8.4.0 sql/lex.h.
	PinnedLexHSHA256 = "1114ccc9781bff96a80940090f21afa9ea690363899fea3669c51bbbcd1faa03"

	LexGroupKeyword         = "SG_KEYWORDS"
	LexGroupFunction        = "SG_FUNCTIONS"
	LexGroupHintableKeyword = "SG_HINTABLE_KEYWORDS"
	LexGroupHint            = "SG_HINTS"
)

var mysqlLexMacroGroups = map[string]string{
	"SYM":    LexGroupKeyword,
	"SYM_FN": LexGroupFunction,
	"SYM_HK": LexGroupHintableKeyword,
	"SYM_H":  LexGroupHint,
}

// LexEntry represents one SYM / SYM_FN / SYM_HK / SYM_H record from MySQL sql/lex.h.
type LexEntry struct {
	Word  string
	Token string
	Group string
	Macro string
	Line  int
}

// LexTable holds parsed MySQL sql/lex.h symbol entries in declaration order.
type LexTable struct {
	InputSHA256 string
	Entries     []LexEntry
	ByGroup     map[string][]LexEntry
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// SQLKeywordMaps splits SQL lexer entries into ordinary SQL keywords
// (SG_KEYWORDS + SG_HINTABLE_KEYWORDS) and function keywords (SG_FUNCTIONS),
// excluding optimizer-hint-only SG_HINTS. Returns an error if two distinct SQL
// groups define the same case-insensitive word.
func (t *LexTable) SQLKeywordMaps() (keywords map[string]string, functions map[string]string, err error) {
	keywords = map[string]string{}
	functions = map[string]string{}
	if t == nil {
		return keywords, functions, nil
	}
	seenSQL := map[string]LexEntry{}
	for _, e := range t.Entries {
		if e.Group == LexGroupHint {
			continue
		}
		key := strings.ToUpper(e.Word)
		if prev, exists := seenSQL[key]; exists {
			return nil, nil, fmt.Errorf("mysql lex.h duplicate SQL word %q across groups %s (line %d) and %s (line %d)",
				e.Word, prev.Group, prev.Line, e.Group, e.Line)
		}
		seenSQL[key] = e
		if e.Group == LexGroupFunction {
			functions[key] = e.Token
		} else {
			keywords[key] = e.Token
		}
	}
	return keywords, functions, nil
}

// ParseLexHVerified verifies src against expectedSHA256 (when non-empty)
// before parsing MySQL sql/lex.h macro entries.
func ParseLexHVerified(src, expectedSHA256 string) (*LexTable, error) {
	actual := sha256Hex([]byte(src))
	if expectedSHA256 != "" && !strings.EqualFold(actual, strings.TrimSpace(expectedSHA256)) {
		return nil, fmt.Errorf("mysql lex.h sha256 mismatch: got %s, want %s", actual, expectedSHA256)
	}
	return ParseLexH(src)
}

// ParseLexH parses SYM, SYM_FN, SYM_HK, and SYM_H macro entries from
// MySQL sql/lex.h. It supports single- and multi-line macro entries, skips
// C/C++ comments and # preprocessor directives, preserves cross-group
// duplicates (e.g. INDEX and MERGE in both SYM and SYM_H), and rejects
// duplicate identical (word, group) pairs.
func ParseLexH(src string) (*LexTable, error) {
	tbl := &LexTable{
		InputSHA256: sha256Hex([]byte(src)),
		ByGroup:     map[string][]LexEntry{},
	}

	type wordGroupKey struct {
		word  string
		group string
	}
	seen := map[wordGroupKey]int{}

	i := 0
	line := 1
	n := len(src)

	skipSpaceAndComments := func() error {
		for i < n {
			c := src[i]
			if c == ' ' || c == '\t' || c == '\r' {
				i++
				continue
			}
			if c == '\n' {
				i++
				line++
				continue
			}
			if c == '/' && i+1 < n && src[i+1] == '*' {
				startLine := line
				i += 2
				closed := false
				for i+1 < n {
					if src[i] == '\n' {
						line++
					}
					if src[i] == '*' && src[i+1] == '/' {
						i += 2
						closed = true
						break
					}
					i++
				}
				if !closed {
					return fmt.Errorf("mysql lex.h line %d: unterminated block comment", startLine)
				}
				continue
			}
			if c == '/' && i+1 < n && src[i+1] == '/' {
				i += 2
				for i < n && src[i] != '\n' {
					i++
				}
				continue
			}
			if c == '#' {
				for i < n {
					if src[i] == '\\' && i+1 < n && src[i+1] == '\n' {
						i += 2
						line++
						continue
					}
					if src[i] == '\\' && i+2 < n && src[i+1] == '\r' && src[i+2] == '\n' {
						i += 3
						line++
						continue
					}
					if src[i] == '\n' {
						break
					}
					i++
				}
				continue
			}
			break
		}
		return nil
	}

	readIdent := func() string {
		start := i
		for i < n && (src[i] == '_' || (src[i] >= 'A' && src[i] <= 'Z') || (src[i] >= 'a' && src[i] <= 'z') || (src[i] >= '0' && src[i] <= '9')) {
			i++
		}
		return src[start:i]
	}

	readString := func() (string, error) {
		if i >= n || src[i] != '"' {
			return "", fmt.Errorf("mysql lex.h line %d: expected quoted symbol string", line)
		}
		startLine := line
		i++
		var b strings.Builder
		for i < n {
			c := src[i]
			i++
			if c == '\\' {
				if i >= n {
					return "", fmt.Errorf("mysql lex.h line %d: unterminated escape in string", startLine)
				}
				b.WriteByte(src[i])
				if src[i] == '\n' {
					line++
				}
				i++
				continue
			}
			if c == '"' {
				return b.String(), nil
			}
			if c == '\n' {
				line++
			}
			b.WriteByte(c)
		}
		return "", fmt.Errorf("mysql lex.h line %d: unterminated string literal", startLine)
	}

	for i < n {
		if err := skipSpaceAndComments(); err != nil {
			return nil, err
		}
		if i >= n {
			break
		}
		c := src[i]
		if c == '"' {
			if _, err := readString(); err != nil {
				return nil, err
			}
			continue
		}
		if c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
			entryLine := line
			ident := readIdent()
			group, isSymMacro := mysqlLexMacroGroups[ident]
			if !isSymMacro {
				continue
			}
			if err := skipSpaceAndComments(); err != nil {
				return nil, err
			}
			if i >= n || src[i] != '(' {
				continue
			}
			i++ // consume '('
			if err := skipSpaceAndComments(); err != nil {
				return nil, err
			}
			word, err := readString()
			if err != nil {
				return nil, err
			}
			if word == "" {
				return nil, fmt.Errorf("mysql lex.h line %d: empty symbol spelling in %s", entryLine, ident)
			}
			if err := skipSpaceAndComments(); err != nil {
				return nil, err
			}
			if i >= n || src[i] != ',' {
				return nil, fmt.Errorf("mysql lex.h line %d: expected ',' after %q in %s", line, word, ident)
			}
			i++ // consume ','
			if err := skipSpaceAndComments(); err != nil {
				return nil, err
			}
			tok := readIdent()
			if tok == "" {
				return nil, fmt.Errorf("mysql lex.h line %d: expected token identifier in %s(%q, ...)", line, ident, word)
			}
			if err := skipSpaceAndComments(); err != nil {
				return nil, err
			}
			if i >= n || src[i] != ')' {
				return nil, fmt.Errorf("mysql lex.h line %d: expected ')' closing %s(%q, %s)", line, ident, word, tok)
			}
			i++ // consume ')'

			key := wordGroupKey{word: strings.ToUpper(word), group: group}
			if prevLine, dup := seen[key]; dup {
				return nil, fmt.Errorf("mysql lex.h line %d: duplicate (%q, %s) entry (previously declared at line %d)", entryLine, word, group, prevLine)
			}
			seen[key] = entryLine

			entry := LexEntry{
				Word:  word,
				Token: tok,
				Group: group,
				Macro: ident,
				Line:  entryLine,
			}
			tbl.Entries = append(tbl.Entries, entry)
			tbl.ByGroup[group] = append(tbl.ByGroup[group], entry)
			continue
		}
		i++
	}

	if len(tbl.Entries) == 0 {
		return nil, fmt.Errorf("mysql lex.h: no SYM/SYM_FN/SYM_HK/SYM_H entries found")
	}
	return tbl, nil
}

// RenderGo emits deterministic, gofmt-formatted Go source containing the
// separated SQL keyword and function-keyword lookup tables.
func RenderGo(pkg string, tbl *LexTable) ([]byte, error) {
	keywords, functions, err := tbl.SQLKeywordMaps()
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "// Code generated by tools/gen-mysql84-prosaproof from MySQL 8.4.0 sql/lex.h; DO NOT EDIT.\n\n")
	fmt.Fprintf(&buf, "package %s\n\n", pkg)
	fmt.Fprintf(&buf, "const (\n")
	fmt.Fprintf(&buf, "\tpinnedLexHSHA256 = %q\n", tbl.InputSHA256)
	fmt.Fprintf(&buf, "\tlexTotalEntries = %d\n", len(tbl.Entries))
	fmt.Fprintf(&buf, "\tlexKeywordCount = %d\n", len(tbl.ByGroup[LexGroupKeyword]))
	fmt.Fprintf(&buf, "\tlexFunctionCount = %d\n", len(tbl.ByGroup[LexGroupFunction]))
	fmt.Fprintf(&buf, "\tlexHintableKeywordCount = %d\n", len(tbl.ByGroup[LexGroupHintableKeyword]))
	fmt.Fprintf(&buf, "\tlexHintCount = %d\n", len(tbl.ByGroup[LexGroupHint]))
	fmt.Fprintf(&buf, ")\n\n")

	fmt.Fprintf(&buf, "func buildLexKeywordMap(pairs [][2]string) map[string]string {\n")
	fmt.Fprintf(&buf, "\tm := make(map[string]string, len(pairs))\n")
	fmt.Fprintf(&buf, "\tfor _, p := range pairs {\n")
	fmt.Fprintf(&buf, "\t\tm[p[0]] = p[1]\n")
	fmt.Fprintf(&buf, "\t}\n")
	fmt.Fprintf(&buf, "\treturn m\n")
	fmt.Fprintf(&buf, "}\n\n")

	writeMap := func(name, doc string, m map[string]string) {
		fmt.Fprintf(&buf, "// %s %s\n", name, doc)
		fmt.Fprintf(&buf, "var %s = buildLexKeywordMap([][2]string{\n", name)
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&buf, "\t{%q, %q},\n", k, m[k])
		}
		fmt.Fprintf(&buf, "})\n\n")
	}

	writeMap("sqlKeywords", "maps uppercase MySQL SG_KEYWORDS and SG_HINTABLE_KEYWORDS to Bison token names (excluding SG_HINTS).", keywords)
	writeMap("sqlFunctionKeywords", "maps uppercase MySQL SG_FUNCTIONS words to Bison token names (contextually disambiguated by '(' and IGNORE_SPACE).", functions)

	formatted, err := format.Source(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("format generated Go source: %w", err)
	}
	return formatted, nil
}

func main() {
	lexPath := flag.String("lex-h", "", "path to unmodified pinned MySQL 8.4.0 sql/lex.h")
	verifySHA := flag.String("verify-sha256", PinnedLexHSHA256, "expected SHA-256 digest of sql/lex.h (empty disables digest check)")
	outPath := flag.String("out", "", "output Go file path (e.g. sql/mysql/prosaproof/lex_gen.go)")
	pkgName := flag.String("package", "prosaproof", "Go package name for generated output")
	flag.Parse()

	if *lexPath == "" || *outPath == "" {
		fmt.Fprintln(os.Stderr, "gen-mysql84-prosaproof: -lex-h and -out are required")
		os.Exit(2)
	}
	raw, err := os.ReadFile(*lexPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gen-mysql84-prosaproof: %v\n", err)
		os.Exit(1)
	}
	tbl, err := ParseLexHVerified(string(raw), *verifySHA)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gen-mysql84-prosaproof: %v\n", err)
		os.Exit(1)
	}
	out, err := RenderGo(*pkgName, tbl)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gen-mysql84-prosaproof: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*outPath, out, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "gen-mysql84-prosaproof: %v\n", err)
		os.Exit(1)
	}
}
