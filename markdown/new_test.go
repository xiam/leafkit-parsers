package markdown

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	parsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/parsertest"
)

// malformedMarkdown are texts with rejected candidates, unterminated
// constructs and bytes that are not UTF-8.
var malformedMarkdown = []string{
	"",
	"```go\nno closing fence\n",
	"`unclosed code span\n[no destination] and [link](open \"title\n\n",
	"<div title=\"no end\nText <!-- comment with no end",
	"\xff\xfe`\x80<!--\xc3[\xed\xa0\x80](\xf4\x90)",
	"a\x00b <span\x00> \r\n``` \r",
}

// otherKinds are the region kinds with no shared class.
var otherKinds = []string{
	TokenKind(HTMLTag),
	TokenKind(Link),
	TokenKind(Image),
	TokenKind(LinkReferenceDefinition),
}

func newSamples(tb testing.TB) [][]byte {
	var samples [][]byte
	for _, tc := range corpus(tb) {
		samples = append(samples, []byte(tc.Markdown))
	}
	for _, text := range malformedMarkdown {
		samples = append(samples, []byte(text))
	}
	return samples
}

func TestNewConformance(t *testing.T) {
	parsertest.Run(t, New, parsertest.Options{
		Samples:          newSamples(t),
		Large:            []byte("Text with `code`, <!-- a comment --> and [a link](/x \"t\").\n\n```sh\nmake\n```\n"),
		OtherKinds:       otherKinds,
		MaxInputBytes:    MaxTextBytes,
		ErrInputTooLarge: ErrTooLarge,
	})
}

func FuzzNew(f *testing.F) {
	parsertest.FuzzWithin(f, New, newSamples(f), MaxTextBytes)
}

func TestNewProvidesOnlyTokens(t *testing.T) {
	for _, level := range []parsers.Level{parsers.Recognize, parsers.Grammar, parsers.Strict} {
		parser, err := New(parsers.Config{Level: level})
		assert.Nil(t, parser, level.String())
		assert.True(t, errors.Is(err, parsers.ErrUnsupportedLevel), "%v: %v", level, err)
	}
}

func collectNew(tb testing.TB, text []byte) (parsers.Result, error) {
	tb.Helper()
	parser, err := New(parsers.Config{Level: parsers.Tokens})
	require.NoError(tb, err)
	return parsers.Collect(parsers.ParseText(parser, text))
}

func TestNewKindsAndClasses(t *testing.T) {
	text := "Prose `code` <!-- c --> <b x=\"1\"> [l](/d \"t\") ![i](/p)\n\n[r]: /dest\n\n```go\nx\n```\n"
	result, err := collectNew(t, []byte(text))
	require.NoError(t, err)
	var got []string
	for _, token := range result.Tokens {
		got = append(got, fmt.Sprintf("%s %s %q", token.Kind, token.Class, text[token.Start:token.End]))
	}
	assert.Equal(t, []string{
		`markdown:prose text "Prose "`,
		"markdown:inline-code string \"`code`\"",
		`markdown:prose text " "`,
		`markdown:html-comment comment "<!-- c -->"`,
		`markdown:prose text " "`,
		`markdown:html-tag other "<b x=\"1\">"`,
		`markdown:prose text " "`,
		`markdown:link other "[l](/d \"t\")"`,
		`markdown:prose text " "`,
		`markdown:image other "![i](/p)"`,
		`markdown:prose text "\n\n"`,
		`markdown:link-reference-definition other "[r]: /dest"`,
		`markdown:prose text "\n\n"`,
		"markdown:fenced-code string \"```go\\nx\\n```\"",
		`markdown:prose text "\n"`,
	}, got)
	assert.Empty(t, result.Diagnostics)
}

func TestNewPartsAndInnerRegions(t *testing.T) {
	text := "[a <!-- c --> `x`](/d \"t\")"
	result, err := collectNew(t, []byte(text))
	require.NoError(t, err)
	require.Len(t, result.Tokens, 1)
	var got []string
	for _, part := range result.Tokens[0].Parts {
		got = append(got, fmt.Sprintf("%s %q", part.Name, text[part.Start:part.End]))
	}
	assert.Equal(t, []string{
		`text "a <!-- c --> ` + "`x`" + `"`,
		`markdown:prose "a "`,
		`markdown:html-comment "<!-- c -->"`,
		`markdown:prose " "`,
		"markdown:inline-code \"`x`\"",
		`destination "/d"`,
		`title "t"`,
	}, got)
}

func TestNewDiagnostics(t *testing.T) {
	text := "[no destination] <!-- no end"
	result, err := collectNew(t, []byte(text))
	require.NoError(t, err)
	assert.Equal(t, []parsers.Diagnostic{
		{Code: UnterminatedDiagnostic, Stage: parsers.Lexical, Start: 17, End: 28, Message: "the HTML comment has no end and runs to the end of the text"},
		{Code: "markdown:link:no-destination", Stage: parsers.Lexical, Start: 0, End: 1, Message: "link candidate rejected: no-destination"},
	}, result.Diagnostics)

	text = strings.Repeat("`\n", MaxRejected+500)
	result, err = collectNew(t, []byte(text))
	require.NoError(t, err)
	require.Len(t, result.Diagnostics, MaxRejected+1)
	assert.Equal(t, parsers.Diagnostic{
		Code: DroppedDiagnostic, Stage: parsers.Lexical, Start: int64(len(text)), End: int64(len(text)),
		Message: "500 more rejected candidates are not listed",
	}, result.Diagnostics[MaxRejected])
}

func TestNewSizeLimit(t *testing.T) {
	parser, err := New(parsers.Config{Level: parsers.Tokens})
	require.NoError(t, err)

	atLimit := bytes.Repeat([]byte("a"), MaxTextBytes)
	result, err := parsers.Collect(parsers.ParseText(parser, atLimit))
	require.NoError(t, err)
	assert.Len(t, result.Tokens, 1)
	assert.Equal(t, parsertest.Revision(atLimit), result.Revision)

	over := append(atLimit, 'a')
	var items int
	var last error
	for event, err := range parsers.ParseText(parser, over) {
		items++
		last = err
		assert.NotEqual(t, parsers.EndEvent, event.Kind)
	}
	assert.Equal(t, 1, items, "the error is the only item")
	assert.True(t, errors.Is(last, ErrTooLarge), "%v", last)
}

// fromTokens rebuilds a Result of Lex from what Collect gives over New: the
// tokens become regions, their parts become parts and inner regions, and the
// diagnostics become rejected candidates and flags.
func fromTokens(tb testing.TB, result parsers.Result) Result {
	tb.Helper()
	out := Result{Regions: []Region{}}
	for _, token := range result.Tokens {
		kind, ok := strings.CutPrefix(token.Kind, "markdown:")
		require.True(tb, ok, token.Kind)
		region := Region{Kind: Kind(kind), Offset: int(token.Start), Length: int(token.End - token.Start)}
		fromParts(&region, token.Parts)
		out.Regions = append(out.Regions, region)
	}
	for _, d := range result.Diagnostics {
		require.Equal(tb, parsers.Lexical, d.Stage)
		switch d.Code {
		case UnterminatedDiagnostic:
			i := len(out.Regions) - 1
			for i >= 0 && out.Regions[i].Offset != int(d.Start) {
				i--
			}
			require.GreaterOrEqual(tb, i, 0, "no region at the unterminated comment")
			out.Regions[i].Unterminated = true
		case DroppedDiagnostic:
			_, err := fmt.Sscanf(d.Message, "%d more", &out.RejectedDropped)
			require.NoError(tb, err)
		default:
			fields := strings.Split(d.Code, ":")
			require.Len(tb, fields, 3, d.Code)
			out.Rejected = append(out.Rejected, Rejected{
				Kind: Kind(fields[1]), Offset: int(d.Start), Length: int(d.End - d.Start), Reason: Reason(fields[2]),
			})
		}
	}
	return out
}

// fromParts rebuilds the parts and inner regions of root. A part named with
// a token kind is an inner region; the parts after it that lie inside it are
// its own.
func fromParts(root *Region, parts []parsers.Part) {
	stack := []*Region{root}
	for _, part := range parts {
		start, end := int(part.Start), int(part.End)
		for len(stack) > 1 {
			top := stack[len(stack)-1]
			if start >= top.Offset && end <= top.Offset+top.Length {
				break
			}
			stack = stack[:len(stack)-1]
		}
		top := stack[len(stack)-1]
		if kind, ok := strings.CutPrefix(part.Name, "markdown:"); ok {
			top.Inner = append(top.Inner, Region{Kind: Kind(kind), Offset: start, Length: end - start})
			stack = append(stack, &top.Inner[len(top.Inner)-1])
			continue
		}
		top.Parts = append(top.Parts, Part{Kind: PartKind(part.Name), Offset: start, Length: end - start})
	}
}

// TestNewMatchesLex checks that New gives the same regions, parts, inner
// regions and rejected candidates as Lex for every text the tests know: the
// whole corpus, the table cases and the hostile texts.
func TestNewMatchesLex(t *testing.T) {
	texts := map[string][]byte{}
	for _, tc := range corpus(t) {
		texts["corpus: "+tc.Name] = []byte(tc.Markdown)
	}
	for _, cases := range allCases {
		for _, tc := range cases {
			texts["case: "+tc.name] = []byte(tc.text)
		}
	}
	for name, text := range hostile(4 << 10) {
		texts["hostile: "+name] = text
	}
	for i, text := range malformedMarkdown {
		texts[fmt.Sprintf("malformed %d", i)] = []byte(text)
	}
	texts["dropped"] = []byte(strings.Repeat("`\n", MaxRejected+500))

	corpusCases, withInner := 0, 0
	for name, text := range texts {
		want, err := Lex(text)
		require.NoError(t, err, name)
		got, err := collectNew(t, text)
		require.NoError(t, err, name)
		require.Equal(t, want, fromTokens(t, got), name)
		if strings.HasPrefix(name, "corpus: ") {
			corpusCases++
		}
		for _, region := range want.Regions {
			if len(region.Inner) > 0 {
				withInner++
				break
			}
		}
	}
	require.Equal(t, len(corpus(t)), corpusCases)
	require.Greater(t, withInner, 0, "no text has inner regions")
}

func ExampleNew() {
	parser, err := New(parsers.Config{Level: parsers.Tokens})
	if err != nil {
		panic(err)
	}
	text := []byte("Run `make` first. <!-- note -->\n")
	for event, err := range parsers.ParseText(parser, text) {
		if err != nil {
			// The text is over MaxTextBytes, or the reader failed.
			panic(err)
		}
		if event.Kind == parsers.TokenEvent {
			fmt.Println(event.Token.Kind, event.Token.Class, event.Token.Start, event.Token.End)
		}
	}
	// Output:
	// markdown:prose text 0 4
	// markdown:inline-code string 4 10
	// markdown:prose text 10 18
	// markdown:html-comment comment 18 31
	// markdown:prose text 31 32
}
