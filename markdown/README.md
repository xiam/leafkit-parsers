# markdown

Package `markdown` splits a Markdown text into regions. Each region has a kind and a byte range. Together the regions cover the whole text.

Import `github.com/xiam/leafkit-parsers/markdown`.

It is for programs that treat a text differently by place. A long base64 run is normal in a code block and odd in a sentence. An HTML comment is not shown on the rendered page.

It is a token-level package: a lexer of regions, not a Markdown parser. It does not build a document tree, and it does not render. It is built on [bytescan](https://github.com/xiam/bytescan) and does not import LeafKit.

## Example

```go
package main

import (
	"fmt"
	"log"
	"os"

	leafkitparsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/markdown"
)

func main() {
	file, err := os.Open("example.md")
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()

	parser, err := markdown.New(leafkitparsers.Config{Level: leafkitparsers.Tokens})
	if err != nil {
		log.Fatal(err)
	}

	for event, err := range parser.Parse(file) {
		if err != nil {
			// A reader failure, or input over markdown.MaxTextBytes (markdown.ErrTooLarge).
			log.Fatal(err)
		}
		if event.Kind == leafkitparsers.TokenEvent {
			fmt.Println(event.Token.Kind, event.Token.Class, event.Token.Start, event.Token.End)
		}
	}
}
```

For ``"Run `make` first. <!-- note -->\n"``, the emitted tokens are:

```
markdown:prose text 0 4
markdown:inline-code string 4 10
markdown:prose text 10 18
markdown:html-comment comment 18 31
markdown:prose text 31 32
```

For in-memory `[]byte` inputs without the shared event stream, call `markdown.Lex([]byte(...))` directly (see `ExampleLex` in `example_test.go`).

## What you get

- **Regions.** Every byte of the text is in exactly one region. There is no gap and no overlap. The kinds are `prose`, `fenced-code`, `inline-code`, `html-comment`, `html-tag`, `link`, `image` and `link-reference-definition`.
- **Parts.** A region names the ranges inside it: the info string of a fence, the name and the attributes of a tag, the text, destination and title of a link.
- **Inner regions.** The text of a link and the description of an image are split into regions too, so a comment inside a link text is still found.
- **Rejected candidates.** The result lists what started like a construct and was not one, such as a fence with no closing fence, with a reason. Their bytes are prose.

## The one rule

When the lexer is not sure, the answer is `prose`.

A renderer hides an HTML comment and shows a code block. If the lexer called a stretch code and the renderer did not, hidden text would pass as visible code. So `fenced-code` and `inline-code` mean that the lexer is sure. Everything else that could be code is prose, and comments inside it are still found.

A filter that looks for hidden content in Markdown it does not trust can then apply its strictest checks to prose.

This costs some accuracy. These are prose, and [contract.md](contract.md) lists each case with its number:

- **Fenced code:** an indented code block; a fence with no closing fence; a backtick fence with a backtick in its info string; a fence in a block quote or on the line of a list marker; a fence in a list item whose lines are not all indented as far; a fence in an HTML block, or where one may be; a fence line in a comment that may not be a block; every fence after the first such doubt.
- **Inline code:** backticks with no closing run on the same line; a closing run of another length; an escaped backtick; backticks in raw HTML; all backticks after the first doubt about the blocks of the text; a code span over a `|` where a table may be.
- **HTML:** a tag with wrong syntax; a tag with no `>`; a tag over a blank line; a tag or an attribute value over a line that may start a block; an attribute value that holds the start of a comment; an autolink; a processing instruction, a declaration or a CDATA section with no end, inside a line.
- **Links:** brackets with no `(` after them, which covers reference links; a destination or a title with wrong syntax; no closing parenthesis; a link over a blank line or over a line that may start a block; a destination or a title that holds the start of a comment; a link around a link; an escaped bracket; a definition that does not start its line or is not complete.

An HTML comment with no end is not prose. It is an `html-comment` to the end of the text, with `Unterminated` set.

## Rejected candidates

`Result.Rejected` lists each construct that started and was not completed: the kind that was tried, the byte range of its opening characters, and one of these reasons. The list never changes the regions.

| Reason | Meaning |
|---|---|
| `unclosed` | The construct has no end |
| `malformed` | The construct started and its syntax is wrong |
| `no-destination` | A bracket pair has no `(` after it |
| `nested-link` | A link opener has a complete link inside it |
| `spans-block-start` | A construct over several lines holds a blank line or a line that starts a block |
| `raw-html` | A code construct is where a renderer reads, or may read, raw HTML |
| `ambiguous-block-structure` | The lexer cannot tell what a renderer reads as Markdown here |
| `holds-comment` | An attribute value, a link destination or a link title holds `<!` or `<?`, or a definition does in a place of doubt |
| `table-cell` | A `|` follows the backticks, before their closing run, on a line that may be a row of a table |
| `skipped` | The candidate was not tried, because an earlier one failed over the same bytes |
| `lexer-failure` | The lexer failed. The whole text is one prose region |

The list holds at most 1024 entries (`MaxRejected`). The candidates after that are counted in `Result.RejectedDropped`.

## Limits

- A text is at most 1 MiB (`MaxTextBytes`). A longer text gives `ErrTooLarge`, and that is the only error.
- The text can be any bytes. Offsets are byte offsets and are exact for invalid UTF-8.
- `Lex` is safe to call from several goroutines.

## Speed

The work is linear in the size of the text, also for a text built to be slow. A text four times as long takes about four times as long: between 3.4 and 4.5 times in the measurements.

The lexer is not fast. Measured on one machine (AMD Ryzen 9 7950X, Go 1.25, bytescan v0.7.0), for a text of 1 MiB:

| Text | Time | Speed |
|---|---|---|
| Ordinary Markdown | 311 ms | 3.4 MB/s |
| Only backticks | 57 ms | 18 MB/s |
| Only `<` | 408 ms | 2.6 MB/s |
| Only `[` | 467 ms | 2.3 MB/s |
| Nested brackets | 399 ms | 2.6 MB/s |
| Opening fences with an info string, none closed (the slowest) | 760 ms | 1.4 MB/s |

One call can allocate up to about 380 times the size of the text. [contract.md](contract.md#speed) has the full table and the command.

## Known gaps

The lexer does not follow a renderer in these places. Each is prose or `html-comment`, never code. [contract.md](contract.md#known-gaps) says more about each.

- Block quotes and list items are not parsed. Code inside a block quote is prose.
- A link is not matched to its definition.
- A footnote definition with one word is read as a link reference definition.
- Autolinks, bare URLs, math blocks, tables, headings, emphasis and task lists are prose.
- HTML character references are not decoded.
- A renderer that does not follow CommonMark may differ in more places.

## Files

- [contract.md](contract.md): the kinds, the partition rule, each case that is prose, the reasons of rejected candidates, the measurements, and the known gaps.
- `rules.prosa`: the static ByteScan character classes and scanner token rules, compiled to `rules_gen.go` via `prosa generate-go -lexical-only` (`go generate ./markdown`) with zero LeafKit or `unicode` imports.
- `testdata/markdown.json`: a corpus of texts with their expected regions.

The tests and the corpus use the sentence `undertext fixture marker` as the text that a document tries to hide. It is a harmless marker and has no other meaning.

A test reads the Go, Prosa, and Markdown files of this package and fails on an invisible character, a character that changes the direction of text, or a right-to-left letter. A test input that needs one writes it as an escape sequence.
