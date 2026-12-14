// Command pg18-keywords extracts PostgreSQL REL_18_0 keyword outputs from the
// checked-in pinned sql/postgresql/testdata/pg18_kwlist.h after verifying its
// SHA-256 digest:
//   - -predicate-out: sql/postgresql/keywords_gen.go (postgresKeyword predicate)
//   - -kwlist-out:    sql/postgresql/prosaproof/kwlist_gen.go (pg18KeywordTokens map)
//   - -augment-out:   grammar-neutral CategoryAugmentation JSON for yacc2prosa -augment
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"os"
	"regexp"
	"sort"
	"strings"
)

const pinnedKWListSHA256 = "fdcdf3694513cba63b4016f63032472b686e381bb35f17c5d645bc2f6f1dac16"

var kwPattern = regexp.MustCompile(`PG_KEYWORD\("([a-z_]+)",\s*([A-Z0-9_]+),\s*([A-Z_]+),\s*([A-Z_]+)\)`)

var pg18RuleOrder = []string{
	"unreserved_keyword",
	"col_name_keyword",
	"type_func_name_keyword",
	"reserved_keyword",
	"bare_label_keyword",
}

var pg18CategoryRule = map[string]string{
	"UNRESERVED_KEYWORD":     "unreserved_keyword",
	"COL_NAME_KEYWORD":       "col_name_keyword",
	"TYPE_FUNC_NAME_KEYWORD": "type_func_name_keyword",
	"RESERVED_KEYWORD":       "reserved_keyword",
}

type kwEntry struct {
	word      string
	token     string
	category  string
	bareLabel string
	line      int
}

type augmentedToken struct {
	Token string `json:"token"`
	Line  int    `json:"line,omitempty"`
}

type categoryAugmentation struct {
	SourceName  string                      `json:"sourceName,omitempty"`
	InputSHA256 string                      `json:"inputSha256,omitempty"`
	RuleOrder   []string                    `json:"ruleOrder"`
	RuleTokens  map[string][]augmentedToken `json:"ruleTokens"`
}

func main() {
	kwlistPath := flag.String("kwlist", "", "path to pinned PostgreSQL REL_18_0 kwlist.h")
	predicateOut := flag.String("predicate-out", "", "output Go file for postgresKeyword predicate")
	kwlistOut := flag.String("kwlist-out", "", "output Go file for keyword-to-token map")
	augmentOut := flag.String("augment-out", "", "output JSON file for neutral CategoryAugmentation")
	flag.Parse()

	if err := run(*kwlistPath, *predicateOut, *kwlistOut, *augmentOut); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(kwlistPath, predicateOut, kwlistOut, augmentOut string) error {
	if kwlistPath == "" {
		return fmt.Errorf("-kwlist is required")
	}
	if predicateOut == "" && kwlistOut == "" && augmentOut == "" {
		return fmt.Errorf("at least one of -predicate-out, -kwlist-out, or -augment-out is required")
	}
	raw, err := os.ReadFile(kwlistPath)
	if err != nil {
		return err
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != pinnedKWListSHA256 {
		return fmt.Errorf("unexpected PostgreSQL REL_18_0 kwlist.h sha256: got %s, want %s", got, pinnedKWListSHA256)
	}
	entries, err := parseKWList(raw, kwlistPath)
	if err != nil {
		return err
	}
	if predicateOut != "" {
		formatted, err := renderPredicateGo(entries)
		if err != nil {
			return err
		}
		if err := os.WriteFile(predicateOut, formatted, 0644); err != nil {
			return err
		}
	}
	if kwlistOut != "" {
		formatted, err := renderKWListGo(entries)
		if err != nil {
			return err
		}
		if err := os.WriteFile(kwlistOut, formatted, 0644); err != nil {
			return err
		}
	}
	if augmentOut != "" {
		data, err := renderAugmentJSON(entries, pinnedKWListSHA256)
		if err != nil {
			return err
		}
		if err := os.WriteFile(augmentOut, data, 0644); err != nil {
			return err
		}
	}
	return nil
}

func parseKWList(raw []byte, srcName string) ([]kwEntry, error) {
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	var entries []kwEntry
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "PG_KEYWORD(") {
			continue
		}
		m := kwPattern.FindStringSubmatch(trimmed)
		if m == nil {
			return nil, fmt.Errorf("%s:%d: malformed PG_KEYWORD entry: %s", srcName, lineNo, trimmed)
		}
		cat := m[3]
		if _, ok := pg18CategoryRule[cat]; !ok {
			return nil, fmt.Errorf("%s:%d: unknown PG_KEYWORD category %q", srcName, lineNo, cat)
		}
		bare := m[4]
		if bare != "BARE_LABEL" && bare != "AS_LABEL" {
			return nil, fmt.Errorf("%s:%d: unknown PG_KEYWORD bare-label status %q", srcName, lineNo, bare)
		}
		entries = append(entries, kwEntry{
			word:      m[1],
			token:     m[2],
			category:  cat,
			bareLabel: bare,
			line:      lineNo,
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("no PG_KEYWORD entries found in %s", srcName)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].word != entries[j].word {
			return entries[i].word < entries[j].word
		}
		return entries[i].token < entries[j].token
	})
	return entries, nil
}

func renderPredicateGo(entries []kwEntry) ([]byte, error) {
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if len(names) > 0 && names[len(names)-1] == e.word {
			continue
		}
		names = append(names, e.word)
	}
	code := "// Code generated by tools/pg18-keywords from PostgreSQL REL_18_0 kwlist.h; DO NOT EDIT.\n" +
		"// PostgreSQL license and copyright: testdata/POSTGRESQL-LICENSE.\n" +
		"package postgresql\n\n" +
		"import \"strings\"\n\n" +
		"func postgresKeyword(name string) bool {\n" +
		"\treturn strings.Contains(" + fmt.Sprintf("%q", " "+strings.Join(names, " ")+" ") + ", \" \"+name+\" \")\n" +
		"}\n"
	return format.Source([]byte(code))
}

func renderKWListGo(entries []kwEntry) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("// Code generated by tools/pg18-keywords from PostgreSQL REL_18_0 kwlist.h; DO NOT EDIT.\n")
	buf.WriteString("// PostgreSQL license and copyright: ../testdata/POSTGRESQL-LICENSE.\n")
	buf.WriteString("package prosaproof\n\n")
	buf.WriteString("var pg18KeywordTokens = func(pairs [][2]string) map[string]string {\n")
	buf.WriteString("\tm := make(map[string]string, len(pairs))\n")
	buf.WriteString("\tfor _, p := range pairs {\n")
	buf.WriteString("\t\tm[p[0]] = p[1]\n")
	buf.WriteString("\t}\n")
	buf.WriteString("\treturn m\n")
	buf.WriteString("}([][2]string{\n")
	for _, e := range entries {
		fmt.Fprintf(&buf, "\t{%q, %q},\n", e.word, e.token)
	}
	buf.WriteString("})\n")
	return format.Source(buf.Bytes())
}

func renderAugmentJSON(entries []kwEntry, inputSHA string) ([]byte, error) {
	ruleTokens := make(map[string][]augmentedToken, len(pg18RuleOrder))
	seen := make(map[string]map[string]bool, len(pg18RuleOrder))
	for _, r := range pg18RuleOrder {
		seen[r] = map[string]bool{}
	}
	add := func(rule string, e kwEntry) {
		if seen[rule][e.token] {
			return
		}
		seen[rule][e.token] = true
		ruleTokens[rule] = append(ruleTokens[rule], augmentedToken{
			Token: e.token,
			Line:  e.line,
		})
	}
	for _, e := range entries {
		add(pg18CategoryRule[e.category], e)
		if e.bareLabel == "BARE_LABEL" {
			add("bare_label_keyword", e)
		}
	}
	aug := categoryAugmentation{
		SourceName:  "postgres-kwlist",
		InputSHA256: inputSHA,
		RuleOrder:   append([]string(nil), pg18RuleOrder...),
		RuleTokens:  ruleTokens,
	}
	data, err := json.MarshalIndent(aug, "", "  ")
	if err != nil {
		return nil, err
	}
	data = append(data, '\n')
	return data, nil
}
