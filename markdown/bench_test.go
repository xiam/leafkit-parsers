package markdown

import (
	"fmt"
	"strings"
	"testing"
)

// hostile returns texts of about size bytes that are built to make a naive
// lexer read the same bytes again and again: openers with no closer, closers
// with no opener, and runs of every length.
func hostile(size int) map[string][]byte {
	repeat := func(unit string) []byte {
		return []byte(strings.Repeat(unit, size/len(unit)))
	}
	// around puts a head before and a tail after a repeated unit.
	around := func(head, unit, tail string) []byte {
		return []byte(head + strings.Repeat(unit, (size-len(head)-len(tail))/len(unit)) + tail)
	}
	// Runs of backticks of every length, each once: no run has a partner.
	var runs strings.Builder
	for n := 1; runs.Len() < size; n++ {
		runs.WriteString(strings.Repeat("`", n))
		runs.WriteString(" ")
	}
	// Opening fences of decreasing length: none has a closing fence.
	var fences strings.Builder
	for n := 3; fences.Len() < size/2; n++ {
		fences.WriteString(strings.Repeat("`", n))
		fences.WriteString("\n")
	}
	lines := strings.Split(strings.TrimSpace(fences.String()), "\n")
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	falling := strings.Join(lines, "x\n") + "x\n" + strings.Repeat("```x\n~~~\n", size/20)

	return map[string][]byte{
		"backticks":           repeat("`"),
		"backtick runs":       []byte(runs.String()[:size]),
		"backtick pairs":      repeat("` "),
		"less-than":           repeat("<"),
		"tag starts":          repeat("<a "),
		"open attribute":      repeat(`<a b="`),
		"open attributes":     repeat(`<a b="<a b='`),
		"open brackets":       repeat("["),
		"nested brackets":     []byte(strings.Repeat("[", size/2) + strings.Repeat("]", size/2)),
		"image openers":       repeat("!["),
		"link middles":        repeat("]("),
		"open destinations":   repeat("[a](b"),
		"open titles":         repeat(`[a](b "`),
		"open parentheses":    repeat("[a](("),
		"links in links":      []byte(strings.Repeat("[", size/8) + strings.Repeat("[a](b)", size/8)),
		"comment openers":     repeat("<!--"),
		"instruction openers": repeat("<?"),
		"declaration openers": repeat("<!a"),
		"section openers":     repeat("<![CDATA["),
		"open fences":         repeat("```\n"),
		"open fences, info":   repeat("```a\n"),
		"falling fences":      []byte(falling),
		"fences in list":      repeat("- a\n  ```\n"),
		"definition openers":  repeat("[a]: "),
		"definition lines":    repeat("[a]:\n"),
		"open labels":         repeat("[a\n"),
		"block tags":          repeat("<div>\n"),
		"raw text tags":       repeat("<pre>\n"),
		"line endings":        repeat("\n"),
		"carriage returns":    repeat("\r"),
		"quote markers":       repeat("> \n"),
		"escapes":             repeat("\\`"),
		"invalid UTF-8":       repeat("\xff\xfe`<[\x80"),
		// Candidates that all fail at the same place, at the end.
		"destinations, control":   around("", "[a](b", "\x01"),
		"destinations, comment":   around("", "[a](b", "<!--"),
		"destinations, block":     around("", "[a](b", "\n# c"),
		"destinations, nested":    []byte(strings.Repeat("[a](b", size/12) + "<!" + strings.Repeat(")", size/12)),
		"angle destinations":      around("", "[a](<b> ", "\x01"),
		"titles with comments":    repeat(`[a](b "<!c") `),
		"values with comments":    repeat(`<a b="<!c"> `),
		"definitions, control":    around("", "[a]: b", "\x01"),
		"definitions in raw HTML": around("<div>\n", "[a]: b \"<!c>\"\n", ""),
		"tags over lines":         repeat("<a\n"),
		"tags over block lines":   repeat("<a b\n> "),
		// Doubt that lasts to the end of the text.
		"raw text in a list":    around("- a\n  <pre>\n\n", "`b` <!-- c -->\n", ""),
		"comments over tags":    repeat("d <!--\n<b>\n-->\n`e`\n"),
		"comments in raw text":  around("- a\n  <pre>\n", "<!-- b\n", ""),
		"link text over blocks": repeat("[a\n# b\n"),
		// Code spans in the rows of a table.
		"table cells":        around("a|b\n-|-\n", "`c` | `d | e` |\n", ""),
		"table backtick row": []byte("a|b\n-|-\n" + runs.String()[:size-16] + "|\n"),
		"table pipes":        around("a|b\n-|-\n", "`|", ""),
		"ordinary":           repeat("Some `code`, a [link](https://example.com \"t\") and <b>bold</b> text.\n\n```go\nx := 1\n```\n"),
	}
}

func BenchmarkLexHostile(b *testing.B) {
	for _, size := range []int{MaxTextBytes / 4, MaxTextBytes} {
		for name, text := range hostile(size) {
			b.Run(fmt.Sprintf("%s/%dKiB", name, size>>10), func(b *testing.B) {
				b.SetBytes(int64(len(text)))
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					if _, err := Lex(text); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
