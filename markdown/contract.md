# Contract

This page says what `Lex` and `New` of the package `github.com/xiam/leafkit-parsers/markdown` promise. The tests of the package check each statement.

The package says what each stretch of bytes is. It provides the `Tokens` level of the [parser contract](../contract.md) of this repository, with `New`. It is built on bytescan and runs no LeafKit code. It does not import LeafKit itself; the root package that it implements names LeafKit's tree type in its `Event`. It has no syntax tree and no `EditBinding`.

## Input and errors

- `Lex` accepts any bytes, valid UTF-8 or not, up to `MaxTextBytes` (1 MiB).
- A longer text gives `ErrTooLarge` and no result. This is the only error.
- Every other text gives a result. If the lexer itself fails, the result is one `prose` region over the whole text and one rejected candidate with the reason `lexer-failure`.
- An empty text gives no regions.
- The same text always gives the same result. The regions do not depend on the Go version: no non-test file of this package reads Unicode tables from the Go toolchain (directly or through ByteScan's Unicode-folding constructors), kept true by `TestNoToolchainUnicodeTables`.
- A line ends at `\n`, at `\r\n` or at a `\r` alone.

## New: the common parser interface

`New(Config)` returns a parser of the root package at the `Tokens` level. For `Recognize`, `Grammar` and `Strict` it returns an error that matches `ErrUnsupportedLevel`. `TestNewConformance` runs `parsertest` on it, with the size limit declared.

- **The input is buffered.** `Parse` reads its whole input, up to `MaxTextBytes` plus one byte, before its first event, and lexes it with `Lex`. The lexer is not incremental. This is the [bounded-parser](../contract.md#bounded-parsers) rule of the root contract. When the caller stops ranging, the parser reads nothing more and yields nothing more.
- **Memory.** `MaxTextBytes` bounds the input bytes that the parser holds: at most 1 MiB and one byte. It is not a ceiling on the heap. The lexer's state, its regions and the events allocate more: up to about 380 MiB for a text of 1 MiB (see [Speed](#speed)).
- **The size limit is a sequence error.** Input over `MaxTextBytes` yields one error that matches `ErrTooLarge` with `errors.Is`. It is the only item of the sequence: no token comes before it and no `EndEvent` after it.
- **A reader error** is yielded wrapped, so `errors.Is` finds it. No `EndEvent` follows.
- **Success.** The tokens come first, in order, with the diagnostic of an unterminated comment right after its token. The rejected candidates follow the last token, and the `EndEvent` comes last. Its `Revision` is `"sha256:<hex>"` of the text.

### Tokens

Each region becomes one token, in the same order, with the same byte range, so the tokens cover the input as the regions do. The token kind is the region kind with the prefix `markdown:`; `TokenKind` returns it.

| Region kind | Token kind | Class |
|---|---|---|
| `prose` | `markdown:prose` | `text` |
| `fenced-code` | `markdown:fenced-code` | `string` |
| `inline-code` | `markdown:inline-code` | `string` |
| `html-comment` | `markdown:html-comment` | `comment` |
| `html-tag` | `markdown:html-tag` | `other` |
| `link` | `markdown:link` | `other` |
| `image` | `markdown:image` | `other` |
| `link-reference-definition` | `markdown:link-reference-definition` | `other` |

A tag, a link, an image and a definition are recognized, and no shared class fits them, so their class is `other`. No other kind has class `other`; `TestNewConformance` checks this.

### Parts

The parts of a region become the parts of its token, with the same names: `info`, `name`, `attribute-name`, `attribute-value`, `text`, `label`, `destination`, `title`.

The inner regions of a link text or an image description become parts too. Each is named with its token kind, such as `markdown:html-comment`, and comes after the `text` part that holds it, in text order. The parts and inner regions of an inner region follow it. So a part whose name starts with `markdown:` is an inner region, and the parts after it that lie inside its range belong to it.

### Diagnostics

Every diagnostic is `Lexical`.

| Code | Range | When |
|---|---|---|
| `markdown:<kind>:<reason>`, such as `markdown:link:no-destination` | The opening bytes of the candidate | One for each rejected candidate, in the order of `Result.Rejected`. `RejectedCode` returns the code |
| `markdown:unterminated-html-comment` | The comment | Right after the token of an `html-comment` region with `Unterminated` set |
| `markdown:rejected-dropped` | Empty, at the end of the text | After the rejected candidates, when `Result.RejectedDropped` is not 0. The message gives the number |

`TestNewMatchesLex` rebuilds a `Result` from the tokens, parts and diagnostics of `New` and checks that it equals the result of `Lex`, for the whole corpus, every table case and the hostile texts.

## The partition

- The regions are in text order.
- Every byte of the text is in exactly one region. There is no gap and no overlap.
- A region is at least one byte long.
- Two `prose` regions are never next to each other.
- Every offset is a byte offset in the text.
- The parts of a region are in text order and inside the region. A part can be empty.
- The inner regions of a link or an image cover its `text` part in the same way. They are absent when that part is empty.

## Kinds

| Kind | What it covers | Parts |
|---|---|---|
| `prose` | Every byte that is in no other region | none |
| `fenced-code` | From the start of the line of the opening fence to the end of the closing fence. The line ending after the closing fence is not in it | `info`, if the info string is not empty |
| `inline-code` | A code span on one line, with its backticks | none |
| `html-comment` | `<!-- ... -->`, and also `<? ... ?>`, `<!x ... >` and `<![CDATA[ ... ]]>`: a browser shows none of them | none |
| `html-tag` | One opening or closing tag, from `<` to `>` | `name`, then for each attribute `attribute-name` and, if it has a value, `attribute-value` without quotes |
| `link` | `[text](destination "title")` | `text`, `destination`, `title` if present |
| `image` | `![text](destination "title")` | the same as a link |
| `link-reference-definition` | `[label]: destination "title"`, from `[` to the end of the destination or the title | `label`, `destination`, `title` if present |

An `html-comment` region with `Unterminated` set has no end. It runs to the end of the text.

Reference links such as `[text][label]` and `[label]` are prose. They hide nothing: their destination and title are in the definition.

### Nesting

- A comment, a tag, a link or a definition inside a fence or inside inline code is code.
- A fence, inline code, a tag or a link inside a comment is comment.
- An attribute value, a link destination and a link title never hold a comment. If `<!` or `<?` is in one, there is no tag or no link, and the comment is a comment (case 29).
- A comment inside the title of a definition is part of the definition, except in a place of doubt (case 30).
- Inline code, a comment, a tag and an image inside a link text are inner regions of the link. The same holds for an image description, which can also hold a link.
- A link cannot hold a link. The inner one is the link.

## Unsure means prose

`fenced-code` and `inline-code` say that a renderer shows the bytes. The lexer gives these kinds only when it is sure. Each case below is prose. Comments, tags and links inside such a stretch are still recognized.

### Fenced code

1. **Indented code.** A line indented four spaces or a tab is prose, and so is a fence indented that far.
2. **No closing fence.** The opening line is prose and the lines after it are read as usual. A closing fence is a line of at most three spaces, a run of the same character at least as long as the opening run, and blanks.
3. **A backtick fence with a backtick in its info string.** It is not a fence.
4. **A fence in a block quote**, or on the line of a list marker. Only a fence at the start of a line, after at most three spaces, is a fence.
5. **A fence in a list item.** After a list marker, a fence indented two or three spaces is code only if its closing fence and every line between are indented at least as far. Otherwise a renderer may end the block where the list item ends.
6. **A fence in an HTML block.** From a line that starts with a block tag such as `<div>` to the next blank line, and from `<pre>`, `<script>` or `<style>` to the line with a closing tag of one of them, a renderer reads no Markdown. Versions of CommonMark differ on `<textarea>`, so a line that starts with it is a lasting doubt (case 9).
7. **A fence where an HTML block may be.** A tag alone on its line starts an HTML block, unless it continues a paragraph. The lexer knows that no paragraph is open only after a blank line, or after a block it read itself. The same doubt holds for a block tag after a block quote marker, after a list marker or after four spaces.
8. **A fence line inside a comment that may not be a block.** A comment that starts a line, after at most three spaces, is a block, and a fence line in it is comment. In a comment that starts later in a line, or in a list item, a renderer may see the fence.
9. **Everything after the first doubt.** Cases 5, 7 and 8 mean that the lexer no longer knows what a renderer reads as Markdown. From there to the end of the text nothing is code: no fence and no inline code. The section "Doubt" below lists what starts this.

### Inline code

10. **No closing run on the same line.** A code span is on one line. A renderer ends a paragraph at some line starts, and a code span cannot cross that.
11. **A closing run of another length.**
12. **An escaped backtick.** `` \` `` does not open a code span.
13. **Inline code in raw HTML**: in an HTML block (case 6), where one may be (case 7), and on the rest of a line after a comment that started the line.
14. **Inline code after the first doubt** (case 9).
15. **A code span over a `|` in a row of a table.** A renderer ends a table cell at the `|`, also between backticks, and what follows is then not code. The lexer does not parse tables. A line may be a row from the line before a possible delimiter row to the next blank line. A possible delimiter row is a line with a `-` and nothing but `-`, `:`, `|`, blanks and `>`: a thematic break and a heading underline look the same. A code span inside one cell is code.

### HTML

16. **A tag with wrong syntax** is prose: a name that does not start with a letter, an attribute with no blank before it, a value with no end, a closing tag with an attribute.
17. **A tag with no `>`** before the end of the text.
18. **A tag over a blank line.**
19. **A tag or an attribute value over a line that may start a block.** A renderer reads that block first, and the tag is then not a tag. A line may start a block when its first character, after blanks, is one of ``# > ` ~ - + * _ = < | :``, or when it starts with a list marker. So a tag whose `>` is alone on a line is prose: that line starts a block quote.
20. **An autolink** such as `<https://example.com>` is not a tag.
21. **A processing instruction, a declaration or a CDATA section with no end**, inside a line. At the start of a line it is an `html-comment` to the end of the text, because a renderer starts an HTML block there.

A backslash never hides a comment or a tag: `\<!-- x -->` is a comment. In raw HTML a backslash is an ordinary character, and the lexer cannot always know that it is in raw HTML.

Three cases are decided the other way, because there the strict answer is `html-comment`:

- An HTML comment with no end is an `html-comment` to the end of the text, wherever it starts.
- A comment inside an HTML block that is still open when the block ends is an `html-comment` to the end of the text. A browser hides what follows, up to an end that the lexer cannot find.
- Only `-->` ends a comment. `<!-->` and `--!>` do not.
- A comment that is still open when a `<pre>`, `<script>`, `<style>` or `<textarea>` block may have ended is an `html-comment` to the end of the text. This holds also where the lexer only suspects such a block.

### Links, images and definitions

22. **Brackets with no `(` after them.** This covers reference links.
23. **A destination or a title with wrong syntax**: a blank in a bare destination, an open parenthesis that is not closed, text after the title, a title with no blank before it.
24. **No closing parenthesis.**
25. **A link text, a destination or a title over a blank line**, or over a line that may start a block (case 19). A link text can run over lines that start with a letter.
26. **A link around a link.** The inner one is the link.
27. **An escaped bracket.**
28. **A second try in the same run.** When a bare destination fails at a blank, at a control character or at the start of a comment, another `](` before that place is not tried. Trying would read the same bytes again for each one. A link after that place is found.
29. **A destination, a title or an attribute value that holds `<!` or `<?`.** These start a comment, a declaration, a CDATA section or a processing instruction. Where a renderer reads no link or no tag, for example in a table cell that ends inside the title, it reads the comment and hides it. So the lexer reads the comment, and the link or the tag is prose.
30. **A definition** that does not start its line, has an empty label, has no destination, or has text after its destination or title. A definition may follow block quote markers and list markers. In a place of doubt, a definition that holds `<!` or `<?` is prose, and the comment in it is a comment: in raw HTML a definition is ordinary text.

For definitions the strict answer is the definition: a renderer shows nothing of it. So the lexer accepts more than CommonMark does, on purpose:

- It does not check that a definition starts a paragraph.
- It does not check that the parentheses in a bare destination are balanced. `[x]: /a(b` and `[x]: /a)b` are definitions here. CommonMark says that they are not, and a renderer that follows it shows them as text. Renderers differ in such details, and the lexer cannot ask each one. A caller that needs the exact rule must check the `destination` part itself.

## Doubt

The lexer keeps a few facts about the blocks of the text. Each one says where a renderer may not read Markdown. This table says what each one keeps out and what ends it.

| State | Starts at | Keeps out | Ends at |
|---|---|---|---|
| HTML block | A line that starts, after at most three spaces, with a block tag such as `<div>`, or a tag alone on its line after a blank line | Fences and inline code | The next blank line |
| Raw text block | A line that starts, after at most three spaces, with `<pre>`, `<script>` or `<style>` | Fences and inline code | The end of the line that holds `</pre>`, `</script>`, `</style>` or `</textarea>` |
| Possible HTML block | A tag alone on its line after a line of text; a block tag after a quote marker, a list marker or four spaces; a block tag before a vertical tab or a form feed; `<search>` or `<source>`, on which versions of CommonMark differ; the end of a comment that is not surely a block and held a line starting with `<` | Inline code. A fence line turns it into lasting doubt | The next blank line |
| Rest of a line | The end of a comment that started its line or ran over lines | Inline code | The end of the line |
| Lasting doubt | A fence line in a possible HTML block; a fence in a list item that is not indented throughout (case 5); a `<pre>`, `<script>`, `<style>` or `<textarea>` line that is not surely a block of its own, and any `<textarea>` line; a comment that is not surely a block and holds a fence line or a line starting with `<`; a construct over several lines inside a raw text block | Fences and inline code | Never |
| Possible raw text block | With lasting doubt, at a `<pre>`, `<script>`, `<style>` or `<textarea>` line, or at a comment that held a line starting with `<` | A comment that runs over a line becomes a comment to the end of the text | The end of a line that holds one of the four closing tags |
| Table | The line before a possible delimiter row (case 15) | A code span over a `|` | The next blank line |
| List item | A line that starts with a list marker, after blanks and quote markers | A fence indented two or three spaces is code only under case 5; a block tag or a comment indented that far is not surely a block | A line of text indented at most one space, after a blank line or a block |

In every state of the first six rows, a definition that holds `<!` or `<?` is prose (case 30). An attribute value, a link destination or a link title that holds one is never a tag or a link (case 29).

A comment is surely a block when it starts its line after at most three spaces, outside every state above, and a renderer cannot end it on its first line: `<!-->`, `<!--->` and `<?>` are not sure, and a declaration that starts with a small letter is not sure, because versions of CommonMark differ on it.

If the lexer ever found code in a place of doubt, that would be a fault in the lexer. It checks this for every code region it makes, and treats it as a failure: the whole text is then prose, with the reason `lexer-failure`.

## Rejected candidates

A rejected candidate is a construct that started and was not completed. `Result.Rejected` lists them in the order the lexer rejected them. Each has the kind that was tried, the byte range of its opening characters, and a reason. Rejected candidates never change the regions.

| Reason | Meaning |
|---|---|
| `unclosed` | The construct has no end: no closing fence, no closing backticks on the line, no partner for a bracket, or the text ends inside it |
| `malformed` | The construct started and its syntax is wrong |
| `no-destination` | A bracket pair has no `(` after it |
| `nested-link` | A link opener has a complete link inside it |
| `spans-block-start` | A construct over several lines holds a blank line or a line that starts a block |
| `raw-html` | A code construct is where a renderer reads, or may read, raw HTML |
| `ambiguous-block-structure` | The lexer cannot tell what a renderer reads as Markdown here: a fence it cannot place, or any code after the first doubt |
| `holds-comment` | An attribute value, a link destination or a link title holds `<!` or `<?`, or a definition does in a place of doubt |
| `table-cell` | A `|` follows the backticks, before their closing run, on a line that may be a row of a table |
| `skipped` | The candidate was not tried, because an earlier one failed over the same bytes |
| `lexer-failure` | The lexer failed. The whole text is one prose region |

One stretch can give two candidates. An opening fence with no closing fence is rejected as `fenced-code`, and then its backticks are rejected as `inline-code`.

`Rejected` holds at most `MaxRejected` (1024) entries. The candidates after that are counted in `RejectedDropped`. A text of 1 MiB can hold a million candidates, and the list would then be larger than the text.

## Speed

The work is linear in the size of the text. The lexer goes back in the text when a candidate fails, and each way of going back is bounded:

- A code span looks for its closing run to the end of the line once, or in a row of a table to the next `|` once. The lexer remembers where the runs of each length are, so later candidates in that stretch cost nothing.
- The first fence lists every line that can close a fence. A later fence finds its closing line in fewer steps than its opening run is long.
- A quoted value or title looks for its closing quote. Two such searches for the same kind of quote never cover the same bytes.
- A bare destination that fails at a blank, at a control character or at the start of a comment stops later tries before that place (case 28).
- A comment-like construct with no end is searched for once per kind.

Two tests measure this without a clock. The lexer counts the tokens it reads and the bytes it reads, where a byte counts each time a rule or the lexer looks at it. `TestWorkIsLinear` runs texts built to be slow at two sizes: at most four tokens and twelve bytes read for each byte of text. `TestNoFamilyOfCandidatesIsQuadratic` builds texts from every pair of 33 fragments, each repeated and followed by a tail that makes every candidate fail at the same place. It fails when twice the text costs more than two and a half times the work. A failure path that reads the rest of the text again for each candidate fails this test.

A benchmark measures the same texts at 256 KiB and at 1 MiB.

```sh
go test -run '^$' -bench BenchmarkLexHostile -benchtime 5x ./markdown/
```

These are the results of one run on an AMD Ryzen 9 7950X with Go 1.25.4 and bytescan v0.7.0. The ratio is the time at 1 MiB divided by the time at 256 KiB. Linear work gives a ratio near 4. The last column is the memory that one call allocates for 1 MiB.

| Text | 256 KiB, ms | MB/s | 1 MiB, ms | MB/s | Ratio | Allocated, MiB |
|---|---|---|---|---|---|---|
| open fences, info | 198 | 1.32 | 759 | 1.38 | 3.83 | 383 |
| tags over lines | 161 | 1.63 | 664 | 1.58 | 4.12 | 258 |
| table pipes | 154 | 1.70 | 641 | 1.63 | 4.16 | 256 |
| open labels | 155 | 1.69 | 629 | 1.67 | 4.06 | 283 |
| fences in list | 158 | 1.66 | 605 | 1.73 | 3.83 | 304 |
| tags over block lines | 151 | 1.74 | 604 | 1.74 | 4.01 | 243 |
| open attribute | 141 | 1.86 | 587 | 1.78 | 4.16 | 243 |
| open attributes | 143 | 1.83 | 583 | 1.80 | 4.08 | 248 |
| quote markers | 164 | 1.60 | 581 | 1.80 | 3.54 | 220 |
| open titles | 154 | 1.70 | 581 | 1.81 | 3.76 | 231 |
| tag starts | 143 | 1.83 | 574 | 1.83 | 4.01 | 230 |
| angle destinations | 141 | 1.85 | 548 | 1.91 | 3.87 | 278 |
| definitions in raw HTML | 137 | 1.91 | 534 | 1.96 | 3.89 | 247 |
| table cells | 128 | 2.05 | 518 | 2.03 | 4.06 | 235 |
| link text over blocks | 127 | 2.06 | 499 | 2.10 | 3.93 | 177 |
| open parentheses | 120 | 2.18 | 462 | 2.27 | 3.84 | 204 |
| backtick pairs | 117 | 2.23 | 451 | 2.32 | 3.84 | 338 |
| open brackets | 110 | 2.39 | 447 | 2.35 | 4.08 | 335 |
| raw text tags | 129 | 2.04 | 444 | 2.36 | 3.45 | 265 |
| destinations, comment | 109 | 2.41 | 431 | 2.43 | 3.96 | 175 |
| destinations, block | 113 | 2.32 | 429 | 2.45 | 3.80 | 175 |
| less-than | 104 | 2.51 | 426 | 2.46 | 4.08 | 144 |
| links in links | 90 | 2.56 | 373 | 2.46 | 4.17 | 254 |
| titles with comments | 103 | 2.54 | 426 | 2.46 | 4.12 | 168 |
| destinations, control | 110 | 2.39 | 424 | 2.47 | 3.86 | 175 |
| carriage returns | 110 | 2.38 | 421 | 2.49 | 3.82 | 144 |
| open destinations | 107 | 2.44 | 421 | 2.49 | 3.93 | 175 |
| definitions, control | 104 | 2.53 | 399 | 2.63 | 3.85 | 144 |
| values with comments | 103 | 2.55 | 399 | 2.63 | 3.89 | 210 |
| nested brackets | 104 | 2.53 | 393 | 2.67 | 3.79 | 242 |
| definition openers | 95 | 2.77 | 391 | 2.68 | 4.14 | 144 |
| line endings | 98 | 2.68 | 388 | 2.70 | 3.97 | 149 |
| block tags | 109 | 2.41 | 385 | 2.72 | 3.54 | 241 |
| open fences | 95 | 2.76 | 369 | 2.84 | 3.89 | 329 |
| destinations, nested | 51 | 2.55 | 182 | 2.89 | 3.53 | 75 |
| ordinary | 77 | 3.41 | 333 | 3.15 | 4.32 | 172 |
| definition lines | 78 | 3.34 | 321 | 3.26 | 4.10 | 186 |
| raw text in a list | 76 | 3.46 | 310 | 3.38 | 4.09 | 152 |
| falling fences | 71 | 3.49 | 246 | 4.06 | 3.44 | 151 |
| image openers | 57 | 4.56 | 227 | 4.61 | 3.96 | 170 |
| invalid UTF-8 | 56 | 4.65 | 218 | 4.81 | 3.86 | 151 |
| instruction openers | 53 | 4.99 | 206 | 5.08 | 3.92 | 146 |
| escapes | 49 | 5.33 | 199 | 5.28 | 4.04 | 72 |
| link middles | 56 | 4.72 | 197 | 5.32 | 3.55 | 72 |
| comment openers | 48 | 5.46 | 168 | 6.23 | 3.50 | 110 |
| comments in raw text | 44 | 5.99 | 161 | 6.52 | 3.67 | 118 |
| comments over tags | 33 | 7.99 | 121 | 8.65 | 3.70 | 98 |
| backticks | 15 | 17.91 | 60 | 17.40 | 4.12 | 52 |
| backtick runs | 13 | 20.53 | 52 | 20.30 | 4.05 | 11 |
| table backtick row | 15 | 18.05 | 49 | 21.51 | 3.36 | 11 |
| section openers | 7 | 36.63 | 26 | 40.44 | 3.62 | 26 |
| declaration openers | 6 | 40.33 | 24 | 42.85 | 3.77 | 26 |

Every ratio is between 3.3 and 4.4, so the time grows with the size and not faster. The lexer is slow and allocates much: `ordinary` is plain Markdown and runs at about 3.2 MB/s. A program that reads many texts at once must count on up to about 380 MiB for each text of 1 MiB.

## Corpus

`testdata/markdown.json` is a list of cases, in the shape of the SQL corpus of this repository: each case has a `name`, the text in a field named after the language (`markdown`), and the expected result. The expected result is `regions` and, when there are any, `rejected`, in the JSON form of `Result`.

Two things differ from the SQL corpus. A case also has an `about` field, which says in a sentence what the text is. And the expected result is a list of ranges, not a printed tree, because this package has no tree.

`go test ./markdown/ -run TestCorpus -update` writes the expected results again from what `Lex` returns. Read the difference before you keep it.

The cases use the sentence `undertext fixture marker` as the text that a document tries to hide. It is a harmless marker and has no other meaning.

## Source files

No Go, Prosa, or Markdown file of this package holds a literal invisible character, a character that changes the direction of text, or a right-to-left letter. A test input that needs one writes it as a Go escape sequence. `TestSourceHasNoInvisibleOrBidirectionalCharacters` checks this and has the list of code points.

## Known gaps

The lexer does not follow a renderer in these places. Each is prose or `html-comment`, never code, unless said otherwise.

- **Containers.** Block quotes and list items are not parsed. Code inside a block quote is prose. The lexer only watches list markers, to doubt fences after them. A definition inside a block quote or a list item is found only if it is on one line: a title on the next line, after the marker, is prose although a renderer hides it.
- **Reference links.** The lexer does not match a link to its definition, so it cannot say whether a definition is used.
- **Footnotes.** A footnote definition with one word is read as a link reference definition. A longer one is prose.
- **Autolinks and bare URLs** are prose.
- **Tables** are not parsed. Every line of dashes counts as a possible delimiter row, so after a thematic break a code span with a `|` in it is prose up to the next blank line.
- **Math blocks, tables, headings, emphasis and task lists** are prose. The lexer does not know whether a renderer reads backticks inside a math block.
- **HTML character references** are not decoded.
- **A tag alone on its line** with a vertical tab or a form feed in it is read as a tag, as CommonMark does.
- **A multi-line tag inside a `<pre>` block** stops the search for the end of the block. From there nothing is code.
- **A tag whose `>` is alone on its line**, and a tag, a link or a definition that runs over a line starting with one of the characters of case 19, are prose. Some of them are valid: a line that starts with `:` or `|` starts a block only in a table.
- **A definition whose destination is on the next line and in angle brackets** is prose, because a line that starts with `<` may start an HTML block. A renderer hides such a definition.
- **In a place of doubt, a definition that holds a comment** is prose around the comment. If a renderer reads Markdown there, it hides the whole definition, and the lexer reports only the comment.
- **After a destination that fails**, a link that starts before the place of the failure is prose (case 28).
- **A renderer other than a CommonMark one** may differ in more places. The rules above follow CommonMark and the HTML block rules that GitHub uses.
