# Parser interface contract

Every parser in this module satisfies one interface, `Parser`, in the root
package `github.com/xiam/leafkit-parsers`. A language package provides a
`New` function of type `Constructor`. The `Config` given to `New` selects
the level, and the level selects what the parser does.

## Levels

| Level | The sequence adds | Malformed input |
| --- | --- | --- |
| `Tokens` | Token events and lexical diagnostics | Never an error |
| `Recognize` | A verdict | Never an error, with or without a grammar |
| `Grammar` | A tree event and syntax diagnostics | Diagnostics; an error only when the grammar engine refuses the input |
| `Strict` | The same events as `Grammar` | A final `ErrNotValid` when any diagnostic exists |

- `New` returns an error that matches `ErrUnsupportedLevel` when the parser
  does not provide the level, and for a level that does not exist. The
  error comes from `New`, never from a sequence. `parsertest` checks it for
  every level.
- `ErrUnsupportedLevel` means that the parser has no such level. A grammar
  that covers part of a language reports input outside its coverage as
  diagnostics.
- `NewStrict` implements `Strict` once, on top of any parser at the
  `Grammar` level. A language package returns `NewStrict(grammarParser)`
  and does not implement `Strict` itself.
- A `Verdict` has a `Match` (`MatchYes`, `MatchClose`, `MatchNo`) and a
  `Basis` (`BasisTokens`, `BasisGrammar`). A parser without a grammar gives a
  verdict with basis tokens and runs no LeafKit code. A parser with a grammar
  can run it for a verdict with basis grammar. When the grammar engine
  refuses the input, `Recognize` yields no error: it gives the verdict from
  token evidence, with basis tokens, and a diagnostic that names the
  refusal. Each language's contract states its criteria. No parser in this
  module implements `Recognize` yet.

## The event sequence

`Parse(r io.Reader)` returns an `iter.Seq2[Event, error]`. `ParseText`
calls `Parse` over a byte slice. `Collect` drains a sequence into one
`Result`.

- `Parse` starts no goroutine. Reading starts when the caller ranges over
  the sequence.
- When the caller stops ranging, the parser stops reading, yields nothing
  more and returns. `parsertest` checks that the reader is not read after
  the stop.
- A parser without a declared input size limit streams: `parsertest` checks
  that it does not read the reader to the end before the first event. A
  parser that declares a maximum input size may read its whole input, up to
  the limit plus one byte, before its first event. See
  [Bounded parsers](#bounded-parsers).
- Token events come in input order. A diagnostic comes as soon as the
  parser knows it, so it can follow tokens after its own span. A verdict and
  a tree come after the last token.
- A sequence that read the whole input without an error ends with exactly
  one `EndEvent`. Its `Revision` is `"sha256:<hex>"` of every byte read.
- An error is the last item of a sequence. No `EndEvent` comes with it.
  Events already yielded stay valid. An error means an operational failure:
  the reader failed, a token or the input passed a documented size limit,
  the grammar engine refused the input, or `Strict` found diagnostics.
- A reader error is yielded wrapped, so `errors.Is` matches it.
- `Parse` can be called again on the same parser with another reader. A
  sequence is ranged at most once.
- `Collect` returns the first error together with the partial `Result`
  built so far.

`parsertest.Check` checks these rules on any sequence.

## Engine refusal and Strict

The grammar engine can refuse an input: LeafKit stops at a limit
(`parser.ErrLimit`) and can reject invalid UTF-8.

- **Grammar.** The sequence yields an error that wraps the engine's error,
  so `errors.Is` and `errors.As` reach it. No tree event and no `EndEvent`
  follow.
- **Strict.** The engine's error takes precedence and is yielded unchanged.
  `Strict` yields `ErrNotValid` only when the grammar ran to completion and
  diagnostics exist. Then the tree event comes first, and the error, a
  `*NotValidError`, replaces the `EndEvent`. It carries the revision and the
  number of diagnostics, and `Collect` keeps the revision in the `Result`.
  `TestStrict` checks the four cases: clean success, diagnostics only,
  engine error only, and diagnostics with an engine error.

## Token guarantees

These guarantees cover token production. They hold for the token events of
every level.

- **Exact partition.** The token events cover every byte read, in order,
  with no gap and no overlap. Whitespace and comments are tokens.
- **Any bytes.** Invalid UTF-8 and NUL bytes are classified, not refused.
  Offsets are `int64` byte offsets and stay exact.
- **Linear time** in the number of bytes read, for token production only.
  This contract makes no time claim for grammar execution.
- **Bounded memory at the Tokens level.** The parser keeps the bytes of the
  current token and a fixed amount of state, not the input read so far. A
  parser can document a maximum token size. A longer token yields an error
  that matches `ErrTokenTooLarge`. A bounded parser is the one exception: it
  may keep its whole input, up to its limit plus one byte. See
  [Bounded parsers](#bounded-parsers).
- **Grammar levels hold the input.** A LeafKit tree is built from the whole
  input, so `Grammar`, `Strict` and a grammar-backed `Recognize` may keep it
  in memory. They still read from the reader.
- **No LeafKit code runs** to produce tokens.
- **Documented size limits.** A parser can document an input size limit.
  Input past the limit yields an error.

`Token.Kind` names the language's kind with the language as prefix, for
example `sql:name`. `Token.Parts` holds named sub-ranges, when the kind has
them.

## Bounded parsers

A parser can declare a maximum input size: the most bytes of input that it
accepts. `markdown` does, with 1 MiB. The rules for such a parser differ from
the streaming rules above in these points only.

- **Early stop.** It may read its whole input, up to the limit plus one
  byte, before its first event. After the caller stops ranging, it reads
  nothing more and yields nothing more, as every parser.
- **Memory.** At the `Tokens` level it may keep the input that it read, up
  to the limit plus one byte, instead of only the current token. The limit
  bounds the input bytes that the parser holds. It is not a ceiling on the
  heap: the parser's state and the tokens that it builds allocate more
  memory. The language's contract says how much.
- **Over the limit.** Input past the limit yields the parser's documented
  error, wrapped so that `errors.Is` finds it, as the last item of the
  sequence. No `EndEvent` comes with it.

A parser without a declared limit keeps the streaming rules unchanged. A
very large file reaches only such a parser, so it still streams.

`parsertest.Options.MaxInputBytes` and `parsertest.Options.ErrInputTooLarge`
declare the limit to `parsertest.Run`. With them set:

- every ordinary check runs on inputs within the limit;
- the early-stop check counts the bytes read: at most the limit plus one,
  no read after the stop, and no item after the stop;
- the limit checks replace the memory check: an input of exactly the limit
  succeeds at the `Tokens` level with one `EndEvent`; an input one byte over
  yields the declared error as its last item, with no `EndEvent`, at every
  level; and from an input far over the limit the parser reads at most the
  limit plus one byte.

`parsertest.FuzzWithin` cuts each fuzz input to the limit.

## Shared classes

Every token has one `Class`: `identifier`, `keyword`, `string`, `number`,
`comment`, `space`, `open`, `close`, `separator`, `operator`, `text`,
`other`.

- `string` covers string and character literals.
- `text` covers content that is not code, such as Markdown prose.
- `other` covers bytes that the parser does not recognize. A parser that
  recognizes more of its language yields fewer `other` tokens; the partition
  holds either way.

A consumer rule written against classes works for every language.

## Diagnostics

A `Diagnostic` has a language-prefixed `Code`, a `Stage` (`Lexical` from
token production, `Syntax` from the grammar), a byte range and a message.
Malformed input produces diagnostics, never a sequence error.

## What a new language provides

- A `New(Config) (Parser, error)` function. It provides `Tokens` at least,
  and returns `ErrUnsupportedLevel` for every other level it lacks.
- A test that calls `parsertest.Run` with `New`, well-formed and malformed
  samples, and a repeated sample for the memory check. The check scans
  64 MiB at the `Tokens` level through a reader that never holds it, with a
  peak heap below 16 MiB. It is skipped under the race detector;
  `make check` runs it in a pass without `-race`. A bounded parser declares
  its limit in the options instead, and the limit checks replace the memory
  check.
- A fuzz target that calls `parsertest.Fuzz` with `New`, or
  `parsertest.FuzzWithin` with the limit for a bounded parser.
- Token scaling benchmarks on hostile inputs, with `parsertest.BenchmarkTokens`.
- When it has a grammar with an older entry point, a test that calls
  `parsertest.CheckGrammar` against it.
- A contract that states its kinds, their classes, its size limits and its
  `Recognize` criteria.

## SQL packages

`sql.New`, `postgresql.New`, `mysql.New` and `tsql.New` provide `Tokens`,
`Grammar` and `Strict`. `Recognize` returns `ErrUnsupportedLevel`. The
existing `Parse`, `Engine`, `EditBinding` and `Scanner` functions keep their
signatures; editing stays outside this interface.

- Tokens come from each package's existing `Scanner`. Bytes that it does not
  recognize become `sql:unknown` tokens of class `other`, one rune or one
  invalid byte each.
- Unterminated strings and quoted names are tokens of class `string` and
  `identifier`, each followed by a lexical diagnostic with the token's kind
  as code.
- At the `Grammar` level the parser keeps a copy of the input, runs the
  package's `Parse` with the revision as source ID, and yields one
  `sql:syntax` diagnostic per diagnostic leaf of the tree.
  `TestNewGrammarMatchesParse` checks that the tree and diagnostics equal
  those of `Parse` on the corpus.
- The `Tokens` level retains at most `sql.MaxRetainedBytes` of input. Four
  consecutive tokens of `sql.MaxTokenBytes` (1 MiB) fit; a token that needs
  more yields `ErrTokenTooLarge`. `TestNewTokenTooLarge` checks both.
