# Python parser contract

Import `github.com/xiam/leafkit-parsers/python` and call
`python.New(leafkitparsers.Config{Level: ...})`.
The parser follows the shared [event contract](../contract.md).
It provides `Tokens`, `Grammar`, and `Strict`. `Recognize` and unknown levels
fail at construction with `ErrUnsupportedLevel`.

No incremental editor recovery (`EditBinding`) is provided for Python.

## Lexical contract (`Tokens`, `Grammar`, `Strict`)

The lexical reference is [Python 3.14](https://docs.python.org/3.14/reference/lexical_analysis.html).
Source encoding and string prefixes follow the corresponding
[CPython v3.14.0 tokenizer](https://github.com/python/cpython/tree/v3.14.0/Parser/tokenizer)
within the coverage below. The Go implementation has no Python runtime dependency.
Static ByteScan lexical rules and Unicode identifier helpers are shared between
`python` and `python/prosaproof` via `python/internal/pylex`.

All three levels (`Tokens`, `Grammar`, and `Strict`) stream identical lossless
`TokenEvent`s and lexical `DiagnosticEvent`s as bytes arrive from the reader,
before EOF is reached.

| Kind | Class | Source |
| --- | --- | --- |
| `python:identifier` | identifier | Names, including contextual keywords such as `match`, `case` and `type` |
| `python:if`, `python:True`, etc. | keyword | Reserved words |
| `python:number` | number | Integers, decimal floats and imaginary numbers |
| `python:string` | string | Single- or triple-quoted text with an optional raw or Unicode prefix |
| `python:bytes` | string | Single- or triple-quoted bytes with a bytes or raw bytes prefix |
| `python:comment` | comment | `#` through the end of the physical line, excluding the terminator |
| `python:space` | space | Runs of spaces, tabs or form feeds |
| `python:newline` | space | One LF, CRLF or CR outside a literal |
| `python:continuation` | space | A backslash before a physical newline. The newline has its own token |
| `python:bom` | space | The initial UTF-8 byte-order mark |
| `python:(`, `python:[`, `python:{` | open | Opening delimiters |
| `python:)`, `python:]`, `python:}` | close | Closing delimiters |
| `python:,`, `python:;`, `python::` | separator | Comma, semicolon and colon |
| `python:.`, `python::=`, etc. | operator | Other punctuation and operators, with the longest spelling first |
| `python:illegal` | other | A character or byte that starts no token |
| `python:opaque` | other | Source whose lexical interpretation is unsupported |

Adjacent literals remain separate tokens, including when one ends at the
next token's first byte. Quotes, prefixes, escape text and any internal line
breaks belong to the literal. Brackets and other punctuation outside a literal
or comment have their own tokens. Offsets are zero-based, half-open byte
ranges in the original source. Line endings and Unicode text keep their
original bytes.

### Lexical diagnostics

The parser reports a lexical diagnostic (`Stage: Lexical`) immediately after an
affected token. Use the full event stream to decide whether to publish
source-pattern findings. Treat a diagnostic as evidence that the file may be
outside the rule's lexical coverage.

- `python:unsupported-literal` covers formatted strings and template strings,
  including raw combinations (`f`, `rf`, `fr`, `t`, `rt`, `tr`). The diagnostic
  spans the prefix and opening quotes. The rest of the input produces opaque
  spans and physical newline tokens, since quotes inside interpolation can be
  ambiguous without a parser for the interpolation.
- `python:unsupported-encoding` covers UTF-16/32 BOMs and encoding
  declarations outside the supported UTF-8 spellings. A declaration can
  appear in the first two lines, before any code. The parser accepts
  `utf-8` and spellings beginning with `utf-8-` after folding case and
  changing underscores to hyphens. Without a BOM it also accepts
  `utf8`, `utf`, `u8` and `cp65001`. The diagnostic spans the BOM or the
  encoding name. The remaining bytes produce opaque spans and physical
  newline tokens.
- `python:invalid-utf8`, `python:nul` and `python:non-ascii-bytes` report
  source characters that cannot appear in their context. The byte stays
  within its literal or comment when applicable.
- `python:unterminated-literal` spans the literal up to EOF or, for a
  literal with single-character quotes, an unescaped physical newline.
- `python:invalid-number` reports malformed bases, exponents, leading
  zeroes, underscores or identifier suffixes. `python:illegal-character`
  reports a character that starts no token.

At `Tokens`, escape decoding and value checks, NFKC identifier validation,
logical lines, indentation tokens, grammar validation, bracket matching and
implicit string concatenation are outside lexical coverage. Names use Python's
Unicode identifier categories with the Go toolchain's Unicode tables.

## Grammar and Strict levels

At `Grammar` and `Strict`, the parser tees every byte read into the revision
hash and an in-memory buffer while immediately streaming lossless Python 3.14
`TokenEvent`s and lexical `DiagnosticEvent`s before EOF. If the caller stops
ranging early, reading stops immediately without reaching EOF or invoking the
grammar.

Once EOF is reached cleanly without a reader error, the parser invokes the
mechanically generated CPython `v3.12.3` LeafKit grammar in
`python/prosaproof` over its synthesized significant-token view (including
logical `NEWLINE`, `INDENT`/`DEDENT` with tabstop=8 and mixed tab/space
detection, explicit `\` and implicit `()`/`[]`/`{}` line joining, and
`ENDMARKER`):

- **Accepted (`OutcomeAccepted`):** emits a `TreeEvent` carrying the LeafKit
  `tree.Node` root (with `SourceID` set to the input revision) followed by
  `EndEvent`.
- **Rejected (`OutcomeRejected`):** emits a syntax `DiagnosticEvent` with
  `Code: "python:syntax"` (`SyntaxDiagnostic`), `Stage: Syntax`, and the byte
  span of the grammar problem or lexical/indentation failure, followed by
  `EndEvent`. Malformed input is never yielded as a Go error at `Grammar`.
- **Engine limit (`OutcomeLimit`):** yields an error wrapping `parser.ErrLimit`
  as the final sequence item, with no `TreeEvent` and no `EndEvent`.

`Strict` wraps `Grammar` via `leafkitparsers.NewStrict`: when the grammar runs
to completion and any lexical or syntax diagnostic was emitted, the final
`EndEvent` is replaced by `*NotValidError` (matching `ErrNotValid`). Operational
errors (`parser.ErrLimit`, `ErrTokenTooLarge`, or reader errors) take precedence
over `ErrNotValid` and propagate unchanged.

### Admitted CPython 3.12.3 grammar slice and exclusions

The grammar is mechanically generated from unmodified CPython `v3.12.3`
`Grammar/python.gram` (see [prosaproof/README.md](prosaproof/README.md) for full
manifest accounting and oracle parity details).

- **Admitted syntax:** module-level `file` statements and expressions, including
  imports, assignments/annotated/augmented/unpacking, `def`/`async def` with
  decorators, PEP 695 type parameters and `type` aliases, `class`, `if`/`elif`/`else`,
  `for`/`async for`/`else`, `while`/`else`, `try`/`except`/`except*`/`else`/`finally`,
  `with`/`async with`, `match`/`case` (literal, capture, wildcard `_`, sequence,
  single-name class, guard, OR, AS), comprehensions and generator expressions,
  `lambda`, walrus `:=`, ternary, operators, calls, subscripts/slices, literals,
  and soft keywords (`match`, `case`, `type`, `_`).
- **Out-of-slice constructs (fail closed with `python:syntax`):**
  - F-strings and template strings (`f"..."`, `rf"..."`, `t"..."`, etc.), which
    also emit `python:unsupported-literal` during lexical streaming.
  - Dotted `match`/`case` `value_pattern` (`case Color.RED:`) and mapping
    key-value patterns (`case {'k': v}:`).
  - Warned numeric-keyword adjacency (`x = 1and 2`), which fails closed lexically.
- **Exclusions outside the token grammar (may still emit a `TreeEvent` at `Grammar`):**
  - Semantic checks outside the CFG/PEG token grammar (such as mixed `str` +
    `bytes` implicit concatenation `'a' b'b'`), which are accepted by the token
    grammar with no diagnostic at `Grammar` or `Strict`.
  - Legacy PEP 484 `TYPE_COMMENT` tokenization (comments are treated as trivia).
  - Non-UTF-8 `# coding:` declarations: emit `python:unsupported-encoding`
    (`Stage: Lexical`) during streaming. When the remaining bytes are valid
    UTF-8 syntax, `Grammar` still emits a `TreeEvent` while `Strict` fails with
    `*NotValidError` because of the lexical diagnostic; when invalid UTF-8 bytes
    are present, `Grammar` also emits `python:syntax`.
  - Full NFKC identifier normalization (beyond rejecting non-XID `Other_ID_Start`
    code points such as `U+309B` and `U+309C` on the grammar path).

### Step-budget envelope (`parser.ErrLimit`)

The generated PEG grammar runs under LeafKit's finite default step budget
(`prosaproof.DefaultLimits()`, 10,000,000 steps). Deeply nested parenthesized or
bracketed expressions can exceed this budget due to backtracking without packrat
memoization; when that happens, `Grammar` and `Strict` fail closed by yielding
an error matching `errors.Is(err, parser.ErrLimit)` without an `EndEvent`.

## Size and streaming

There is no file-size limit. A token over `MaxTokenBytes` (1 MiB) ends the
sequence with an error matching `ErrTokenTooLarge`.

- At `Tokens`, scanner state is fixed size apart from a possible encoding
  declaration comment, which is bounded by the same token limit. Opaque runs
  are split at physical line endings and at `MaxTokenBytes`. The scanner uses
  fixed lookahead and processes bytes in linear time.
- At `Grammar` and `Strict`, tokens still stream before EOF with the same
  `MaxTokenBytes` bound, while raw source bytes are buffered in memory so the
  whole-module grammar can run at EOF.

The conformance, fuzz and hostile-input benchmarks in this package exercise
partitioning, streaming, grammar parity and scaling.
