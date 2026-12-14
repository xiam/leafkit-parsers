package markdown

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/bytesource"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/bytescan/rules/core"
)

func runCases(t *testing.T, cases []lexCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := Lex([]byte(tc.text))
			require.NoError(t, err)
			require.NoError(t, checkPartition(result.Regions, 0, len(tc.text)))

			assert.Equal(t, tc.want, render(tc.text, result.Regions))
			assert.Equal(t, tc.rejected, renderRejected(tc.text, result.Rejected))
			assert.Zero(t, result.RejectedDropped)
		})
	}
}

func TestEachKind(t *testing.T) { runCases(t, kindCases) }

func TestNestedAndAdjacentRegions(t *testing.T) { runCases(t, nestingCases) }

func TestUnsureIsProse(t *testing.T) { runCases(t, unsureCases) }

func TestEndOfInput(t *testing.T) { runCases(t, endCases) }

// TestContractDetails checks statements of contract.md that the other
// tables do not.
func TestContractDetails(t *testing.T) { runCases(t, contractCases) }

// TestDoubtIsKept checks each state of doubt against each kind that it must
// keep out, and each event that ends it.
func TestDoubtIsKept(t *testing.T) { runCases(t, doubtCases) }

// allCases are the tables of cases_test.go.
var allCases = [][]lexCase{kindCases, nestingCases, unsureCases, endCases, contractCases, doubtCases}

// TestAHiddenCommentIsNeverCode is the property the unsure cases and the
// doubt cases exist for: in each of them a renderer may hide the marker
// comment, so the lexer must call it a comment. It must not put it in a code
// region, and not in a title or a destination either.
func TestAHiddenCommentIsNeverCode(t *testing.T) {
	const comment = "<!-- undertext fixture marker -->"
	// In these cases a renderer shows the comment, or hides all of the
	// construct that holds it.
	shown := map[string]bool{
		"an attribute value does not hold a fence line":            true,
		"a definition with a comment in its title is a definition": true,
	}
	checked := 0
	for _, cases := range [][]lexCase{unsureCases, doubtCases} {
		for _, tc := range cases {
			if shown[tc.name] {
				continue
			}
			result, err := Lex([]byte(tc.text))
			require.NoError(t, err)
			for at := 0; ; at += len(comment) {
				next := strings.Index(tc.text[at:], comment)
				if next < 0 {
					break
				}
				at += next
				checked++
				var kind Kind
				for _, r := range result.Regions {
					if r.Offset <= at && at < r.Offset+r.Length {
						kind = r.Kind
					}
				}
				assert.Equal(t, HTMLComment, kind, "%s: the marker comment at %d is in a region of this kind", tc.name, at)
			}
		}
	}
	require.Greater(t, checked, 60)
}

// TestNothingInRawHTMLIsCode wraps every fixture in raw HTML, as the fuzz
// test does for its texts.
func TestNothingInRawHTMLIsCode(t *testing.T) {
	wrappings := 0
	for _, cases := range allCases {
		for _, tc := range cases {
			for _, wrapped := range rawWrappings([]byte(tc.text)) {
				wrappings++
				result, err := Lex(wrapped)
				require.NoError(t, err)
				require.NoError(t, checkPartition(result.Regions, 0, len(wrapped)))
				kind, found := codeIn(result.Regions)
				assert.False(t, found, "Lex(%q): a %s region in raw HTML", wrapped, kind)
			}
			if row, ok := tableWrapping([]byte(tc.text)); ok {
				wrappings++
				result, err := Lex(row)
				require.NoError(t, err)
				at, found := pipeInCode(row, result.Regions)
				assert.False(t, found, "Lex(%q): the code span at %d runs over the end of a table cell", row, at)
			}
		}
	}
	require.Greater(t, wrappings, 500)
}

func TestEmptyTextHasNoRegions(t *testing.T) {
	for _, text := range [][]byte{nil, {}} {
		result, err := Lex(text)
		require.NoError(t, err)
		assert.NotNil(t, result.Regions)
		assert.Empty(t, result.Regions)
		assert.Empty(t, result.Rejected)
	}
}

func TestTextOverTheLimitIsTheOnlyError(t *testing.T) {
	atLimit := bytes.Repeat([]byte("a"), MaxTextBytes)
	result, err := Lex(atLimit)
	require.NoError(t, err)
	assert.Equal(t, []Region{{Kind: Prose, Offset: 0, Length: MaxTextBytes}}, result.Regions)

	result, err = Lex(append(atLimit, 'a'))
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrTooLarge))
	assert.Empty(t, result.Regions, "a text over the limit has no result")
}

// TestOffsetsAreExactOnInvalidUTF8 puts bytes that are not valid UTF-8
// before, inside and after each construct. The lexer reads bytes, so every
// offset is an offset in the text whatever the bytes are.
func TestOffsetsAreExactOnInvalidUTF8(t *testing.T) {
	text := "\xff\xfe `a\x80b` \xc3 <!-- \xed\xa0\x80 --> \xf4\x90 <i t=\"\xff\"> [x\xfe](y\xc0 \"\x80\")\n" +
		"```\xff\n\xfe\x80\n```\n[l\xff]: /u\xfe '\x80'\n\xe2\x82"
	result, err := Lex([]byte(text))
	require.NoError(t, err)
	require.NoError(t, checkPartition(result.Regions, 0, len(text)))
	assert.Empty(t, result.Rejected)

	assert.Equal(t, []string{
		"prose \"\\xff\\xfe \"",
		"inline-code \"`a\\x80b`\"",
		"prose \" \\xc3 \"",
		"html-comment \"<!-- \\xed\\xa0\\x80 -->\"",
		"prose \" \\xf4\\x90 \"",
		"html-tag \"<i t=\\\"\\xff\\\">\" name=\"i\" attribute-name=\"t\" attribute-value=\"\\xff\"",
		"prose \" \"",
		"link \"[x\\xfe](y\\xc0 \\\"\\x80\\\")\" text=\"x\\xfe\" destination=\"y\\xc0\" title=\"\\x80\"",
		"  prose \"x\\xfe\"",
		"prose \"\\n\"",
		"fenced-code \"```\\xff\\n\\xfe\\x80\\n```\" info=\"\\xff\"",
		"prose \"\\n\"",
		"link-reference-definition \"[l\\xff]: /u\\xfe '\\x80'\" label=\"l\\xff\" destination=\"/u\\xfe\" title=\"\\x80\"",
		"prose \"\\n\\xe2\\x82\"",
	}, render(text, result.Regions))
}

// TestWhyTheLexerReadsBytes records how the text cursor of bytescan reads a
// byte that is not valid UTF-8, which is why this lexer uses the byte cursor.
// The text cursor keeps the offset and the size of the byte exact, and gives
// it the rune U+FFFD. A rule then cannot tell it from a real U+FFFD, and the
// text of the token is three bytes long where the input has one.
func TestWhyTheLexerReadsBytes(t *testing.T) {
	const replacement = "\xef\xbf\xbd" // U+FFFD in UTF-8
	input := "a\xffb" + replacement + "c"

	read := func(cur bytescan.Cursor) (texts []string, offsets, sizes []int) {
		scanner := bytescan.NewWithCursor(cur)
		scanner.MustAddRule("ANY", core.Rune(core.AnyRune))
		for {
			token, err := scanner.Next()
			if err == io.EOF {
				return texts, offsets, sizes
			}
			require.NoError(t, err)
			texts = append(texts, token.Text())
			offsets = append(offsets, token.ByteOffset())
			sizes = append(sizes, token.Span().Bytes())
		}
	}

	texts, offsets, sizes := read(cursor.New(strings.NewReader(input)))
	assert.Equal(t, []string{"a", replacement, "b", replacement, "c"}, texts,
		"the invalid byte and the real U+FFFD read as the same rune")
	assert.Equal(t, []int{0, 1, 2, 3, 6}, offsets, "the offsets stay exact")
	assert.Equal(t, []int{1, 1, 1, 3, 1}, sizes, "the span keeps the size of the byte")

	// The byte cursor reads each byte as one rune, U+0000 to U+00FF.
	texts, offsets, sizes = read(bytesource.NewCursor(strings.NewReader(input)))
	assert.Equal(t, 7, len(texts))
	assert.Equal(t, []int{0, 1, 2, 3, 4, 5, 6}, offsets)
	assert.Equal(t, []int{1, 1, 1, 1, 1, 1, 1}, sizes)
	assert.Equal(t, []byte(input), bytesource.Bytes(strings.Join(texts, "")))
}

func TestRejectedCandidatesAreCapped(t *testing.T) {
	// Every backtick on its own line is an unclosed code span.
	text := strings.Repeat("`\n", MaxRejected+500)
	result, err := Lex([]byte(text))
	require.NoError(t, err)

	assert.Equal(t, []Region{{Kind: Prose, Offset: 0, Length: len(text)}}, result.Regions)
	assert.Len(t, result.Rejected, MaxRejected)
	assert.Equal(t, 500, result.RejectedDropped)
	assert.Equal(t, Rejected{Kind: InlineCode, Offset: 0, Length: 1, Reason: ReasonUnclosed}, result.Rejected[0])

	// Open brackets are dropped all at once, at the blank line.
	text = strings.Repeat("[", MaxRejected+500) + "\n\n"
	result, err = Lex([]byte(text))
	require.NoError(t, err)
	assert.Len(t, result.Rejected, MaxRejected)
	assert.Equal(t, 500, result.RejectedDropped)
}

func TestRejectedCandidatesAreInsideTheText(t *testing.T) {
	for name, text := range hostile(8 << 10) {
		result, err := Lex(text)
		require.NoError(t, err)
		for _, r := range result.Rejected {
			require.True(t, r.Length >= 1 && r.Offset >= 0 && r.Offset+r.Length <= len(text),
				"%s: rejected range %d+%d", name, r.Offset, r.Length)
			require.NotEqual(t, ReasonLexerFailure, r.Reason, name)
		}
	}
}

// measure runs the lexer and returns the tokens it read and the bytes it
// read, where a byte counts each time it is read.
func measure(text []byte) (steps, work int) {
	l := newLexer(text)
	l.run()
	return l.steps, l.work
}

// TestWorkIsLinear measures the work of the lexer on the hostile texts. A
// candidate that fails makes the lexer read some bytes again, and a careless
// lexer reads the rest of the text again for every candidate. The bound is
// a constant number of tokens and of bytes read per byte of text, for texts
// of two sizes.
func TestWorkIsLinear(t *testing.T) {
	const tokensPerByte, readsPerByte = 4, 12
	for _, size := range []int{8 << 10, 64 << 10} {
		for name, text := range hostile(size) {
			require.LessOrEqual(t, len(text), size, "%s is over its size", name)
			steps, work := measure(text)
			assert.LessOrEqual(t, steps, tokensPerByte*len(text)+64,
				"%s, %d bytes: %d tokens read", name, len(text), steps)
			assert.LessOrEqual(t, work, readsPerByte*len(text)+64,
				"%s, %d bytes: %d bytes read", name, len(text), work)
		}
	}
}

// TestNoFamilyOfCandidatesIsQuadratic is a guard for failure paths that
// nobody thought of. It builds texts from every pair of a set of fragments
// that open, continue or break a construct, repeats each pair, and puts a
// head before and a tail after: the tail is what makes every candidate fail
// at the same place. For each text it measures the work at two sizes. Work
// that is linear doubles; work that reads the rest of the text again for
// every candidate quadruples.
func TestNoFamilyOfCandidatesIsQuadratic(t *testing.T) {
	fragments := []string{
		"[", "![", "](", "]", "(", ")", "<a ", " b=", "\"", "'", ">", "<", "`", "``",
		"\n", " ", "\\", "x", "\x01", "<!--", "-->", "<?", "<!a", "```\n", "[a]:", "- ",
		"<pre>", "\n\n", "<div>", "\r", "> ", "|", "```",
	}
	heads := []string{"", "<pre>\n", "- a\n", "x <!--", "<div>\n", "a|b\n-|-\n"}
	tails := []string{"", "\x01", "\n", ")", "\"", ">", "`", "<!--", "\n\n"}
	if raceEnabled {
		// The race detector makes this test ten times slower. The pairs
		// that the heads and tails change are the ones with a link in
		// them.
		heads, tails = heads[:1], []string{"", "\x01", "<!--"}
	}
	const readsPerByte = 12

	units := append([]string{}, fragments...)
	for _, a := range fragments {
		for _, b := range fragments {
			units = append(units, a+b)
		}
	}
	// The texts are independent, so they are measured in parallel.
	var wg sync.WaitGroup
	queue := make(chan string)
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for unit := range queue {
				for _, head := range heads {
					for _, tail := range tails {
						n := 512 / len(unit)
						small := []byte(head + strings.Repeat(unit, n) + tail)
						large := []byte(head + strings.Repeat(unit, 2*n) + tail)
						_, smallWork := measure(small)
						_, largeWork := measure(large)
						if largeWork > 5*smallWork/2+64 || largeWork > readsPerByte*len(large)+64 {
							t.Errorf("%q + %d or %d times %q + %q: %d and %d bytes read",
								head, n, 2*n, unit, tail, smallWork, largeWork)
						}
					}
				}
			}
		}()
	}
	for _, unit := range units {
		queue <- unit
	}
	close(queue)
	wg.Wait()
}

// TestTheWorkOfAReportedFamily keeps the numbers of a family that was
// quadratic: an open destination, repeated, and then a control character,
// where every destination fails.
func TestTheWorkOfAReportedFamily(t *testing.T) {
	for _, n := range []int{64, 128, 256, 512} {
		text := []byte(strings.Repeat("[a](b", n) + "\x01")
		steps, work := measure(text)
		assert.LessOrEqual(t, steps, 2*len(text), "%d bytes: %d tokens read", len(text), steps)
		assert.LessOrEqual(t, work, 4*len(text), "%d bytes: %d bytes read", len(text), work)
	}
}

func TestLexIsSafeForConcurrentUse(t *testing.T) {
	texts := hostile(2 << 10)
	want := map[string]Result{}
	for name, text := range texts {
		want[name], _ = Lex(text)
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for name, text := range texts {
				got, err := Lex(text)
				assert.NoError(t, err)
				assert.Equal(t, want[name], got, name)
			}
		}()
	}
	wg.Wait()
}

func TestAFailedLexIsOneProseRegion(t *testing.T) {
	result := failed([]byte("abc"))
	assert.Equal(t, []Region{{Kind: Prose, Offset: 0, Length: 3}}, result.Regions)
	assert.Equal(t, []Rejected{{Kind: Prose, Offset: 0, Length: 3, Reason: ReasonLexerFailure}}, result.Rejected)

	// Code in a place of doubt is a failure too. The lexer checks every
	// code region it makes, so a path that forgets a doubt cannot return
	// one.
	for name, doubt := range map[string]func(l *lexer){
		"lasting doubt":       func(l *lexer) { l.unsure = true },
		"HTML block":          func(l *lexer) { l.zone = zoneBlock },
		"raw text block":      func(l *lexer) { l.zone = zoneRawText },
		"possible HTML block": func(l *lexer) { l.zone = zoneMaybe },
		"rest of a line":      func(l *lexer) { l.lineNoCode = true },
	} {
		for _, kind := range []Kind{FencedCode, InlineCode} {
			l := newLexer([]byte("abc"))
			doubt(l)
			assert.Panics(t, func() { l.emit(Region{Kind: kind, Offset: 0, Length: 3}) }, "%s, %s", name, kind)
			assert.NotPanics(t, func() { l.emit(Region{Kind: HTMLComment, Offset: 0, Length: 3}) }, name)
		}
	}

	// Regions out of order are a failure, not a result.
	_, ok := fill([]Region{{Kind: InlineCode, Offset: 2, Length: 2}, {Kind: InlineCode, Offset: 3, Length: 1}}, 0, 5)
	assert.False(t, ok)
	_, ok = fill([]Region{{Kind: InlineCode, Offset: 2, Length: 4}}, 0, 5)
	assert.False(t, ok)
}

var update = flag.Bool("update", false, "rewrite the expected regions of the corpus")

// corpusPath is the corpus: a JSON list of cases, in the shape of the SQL
// corpus of this repository.
const corpusPath = "testdata/markdown.json"

// corpusCase is one case of the corpus: a text and what Lex returns for it.
type corpusCase struct {
	// Name names the case in test output.
	Name string `json:"name"`
	// About says what the text is, for a reader of the file.
	About string `json:"about"`
	// Markdown is the text.
	Markdown string `json:"markdown"`
	// Regions and Rejected are the expected result.
	Regions  []Region   `json:"regions"`
	Rejected []Rejected `json:"rejected,omitempty"`
}

func corpus(t testing.TB) []corpusCase {
	t.Helper()
	raw, err := os.ReadFile(corpusPath)
	require.NoError(t, err)
	var cases []corpusCase
	require.NoError(t, json.Unmarshal(raw, &cases), corpusPath)
	require.NotEmpty(t, cases, "the corpus is empty")
	names := map[string]bool{}
	for _, tc := range cases {
		require.NotEmpty(t, tc.Name, "a corpus case has no name")
		require.False(t, names[tc.Name], "two corpus cases have the name %q", tc.Name)
		names[tc.Name] = true
	}
	return cases
}

func TestCorpus(t *testing.T) {
	cases := corpus(t)
	for i := range cases {
		tc := &cases[i]
		t.Run(tc.Name, func(t *testing.T) {
			result, err := Lex([]byte(tc.Markdown))
			require.NoError(t, err)
			require.NoError(t, checkPartition(result.Regions, 0, len(tc.Markdown)))
			require.Zero(t, result.RejectedDropped)

			if *update {
				tc.Regions, tc.Rejected = result.Regions, result.Rejected
				return
			}
			assert.Equal(t, render(tc.Markdown, tc.Regions), render(tc.Markdown, result.Regions))
			assert.Equal(t, tc.Regions, result.Regions)
			assert.Equal(t, renderRejected(tc.Markdown, tc.Rejected), renderRejected(tc.Markdown, result.Rejected))
		})
	}
	if *update && !t.Failed() {
		raw, err := json.MarshalIndent(cases, "", "  ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(corpusPath, append(raw, '\n'), 0o644))
	}
}

// TestPartitionOverEveryFixture lexes every text the tests know and checks
// the partition of each: the table cases, the corpus and the hostile texts.
func TestPartitionOverEveryFixture(t *testing.T) {
	texts := map[string][]byte{}
	for _, cases := range allCases {
		for _, tc := range cases {
			texts[tc.name] = []byte(tc.text)
		}
	}
	for _, tc := range corpus(t) {
		texts["corpus: "+tc.Name] = []byte(tc.Markdown)
	}
	for name, text := range hostile(4 << 10) {
		texts["hostile: "+name] = text
	}
	require.Greater(t, len(texts), 150)

	for name, text := range texts {
		result, err := Lex(text)
		require.NoError(t, err, name)
		require.NoError(t, checkPartition(result.Regions, 0, len(text)), name)
		// Every prefix of a fixture is a text too, and ends in the middle
		// of whatever construct was open there.
		if len(text) <= 512 {
			for cut := 0; cut < len(text); cut++ {
				result, err := Lex(text[:cut])
				require.NoError(t, err, name)
				require.NoError(t, checkPartition(result.Regions, 0, cut), "%s, first %d bytes", name, cut)
			}
		}
	}
}

func TestASCIIOnlyTagNameFolding(t *testing.T) {
	// Inside an HTML block or raw-text HTML block, backtick code spans stay prose.
	// Outside them, backtick code spans become inline-code regions.
	// ASCII mixed-case block-open and raw-end tags must still match.
	t.Run("mixed-case raw script open and close", func(t *testing.T) {
		text := "<ScRiPt>\n`inside`\n</ScRiPt>\n`after`\n"
		res, err := Lex([]byte(text))
		require.NoError(t, err)
		assert.Equal(t, []string{
			`html-tag "<ScRiPt>" name="ScRiPt"`,
			`prose "\n` + "`inside`" + `\n"`,
			`html-tag "</ScRiPt>" name="ScRiPt"`,
			`prose "\n"`,
			`inline-code "` + "`after`" + `"`,
			`prose "\n"`,
		}, render(text, res.Regions))
	})

	t.Run("mixed-case block div", func(t *testing.T) {
		text := "<DiV>\n`inside`\n\n`after`\n"
		res, err := Lex([]byte(text))
		require.NoError(t, err)
		assert.Equal(t, []string{
			`html-tag "<DiV>" name="DiV"`,
			`prose "\n` + "`inside`" + `\n\n"`,
			`inline-code "` + "`after`" + `"`,
			`prose "\n"`,
		}, render(text, res.Regions))
	})

	t.Run("mixed-case block link", func(t *testing.T) {
		text := "<LiNk>\n`inside`\n\n`after`\n"
		res, err := Lex([]byte(text))
		require.NoError(t, err)
		assert.Equal(t, []string{
			`html-tag "<LiNk>" name="LiNk"`,
			`prose "\n` + "`inside`" + `\n\n"`,
			`inline-code "` + "`after`" + `"`,
			`prose "\n"`,
		}, render(text, res.Regions))
	})

	// Non-ASCII fold lookalikes (U+017F long s for 's', U+212A Kelvin sign for 'k')
	// must NOT match HTML block-opening (lineRules) or raw-text closing (rawEndRules) tags.
	t.Run("long-s does not open raw script block", func(t *testing.T) {
		text := "<\u017fcript>\n`code`\n"
		res, err := Lex([]byte(text))
		require.NoError(t, err)
		assert.Equal(t, []string{
			"prose \"<\u017fcript>\\n\"",
			`inline-code "` + "`code`" + `"`,
			`prose "\n"`,
		}, render(text, res.Regions))
	})

	t.Run("long-s does not close raw script block", func(t *testing.T) {
		text := "<script>\n</\u017fcript>\n`still-raw`\n</script>\n`after`\n"
		res, err := Lex([]byte(text))
		require.NoError(t, err)
		assert.Equal(t, []string{
			`html-tag "<script>" name="script"`,
			"prose \"\\n</\u017fcript>\\n`still-raw`\\n\"",
			`html-tag "</script>" name="script"`,
			`prose "\n"`,
			`inline-code "` + "`after`" + `"`,
			`prose "\n"`,
		}, render(text, res.Regions))
	})

	t.Run("kelvin-sign does not open html block link", func(t *testing.T) {
		text := "<lin\u212a>\n`code`\n"
		res, err := Lex([]byte(text))
		require.NoError(t, err)
		assert.Equal(t, []string{
			"prose \"<lin\u212a>\\n\"",
			`inline-code "` + "`code`" + `"`,
			`prose "\n"`,
		}, render(text, res.Regions))
	})

	t.Run("kelvin-sign does not open html block blockquote", func(t *testing.T) {
		text := "<bloc\u212aquote>\n`code`\n"
		res, err := Lex([]byte(text))
		require.NoError(t, err)
		assert.Equal(t, []string{
			"prose \"<bloc\u212aquote>\\n\"",
			`inline-code "` + "`code`" + `"`,
			`prose "\n"`,
		}, render(text, res.Regions))
	})
}

func TestExplicitBlankReferenceLabels(t *testing.T) {
	for _, tc := range []struct {
		name      string
		text      string
		malformed bool
	}{
		{"ascii spaces and tabs", "[ \t\v\f]: /url\n", true},
		{"nbsp and ideographic space", "[\u00a0\u3000]: /url\n", true},
		{"non-blank label", "[a]: /url\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Lex([]byte(tc.text))
			require.NoError(t, err)
			if tc.malformed {
				assert.Contains(t, renderRejected(tc.text, res.Rejected), `link-reference-definition "[" malformed`)
			} else {
				assert.Empty(t, res.Rejected)
				assert.Equal(t, LinkReferenceDefinition, res.Regions[0].Kind)
			}
		})
	}
}
