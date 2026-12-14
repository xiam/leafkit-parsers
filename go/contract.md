# Go tokens contract

Package `goparser` satisfies the [parser interface contract](../contract.md)
at the `Tokens` level. It follows the lexical elements of the
[Go specification](https://go.dev/ref/spec#Lexical_elements). It has no
grammar, and it checks no rule beyond single tokens.

## Levels

`New` provides `Tokens`. `Recognize`, `Grammar` and `Strict` return an error
that matches `ErrUnsupportedLevel`, from `New`.

## Kinds and classes

Every kind has the prefix `go:`. `Kinds()` lists them and `Class(kind)`
gives each class.

| Kind | Class | Tokens |
| --- | --- | --- |
| `go:identifier` | `identifier` | `[\p{L}_][\p{L}_\p{Nd}]*` that is not a keyword |
| `go:break` ... `go:var` | `keyword` | each of the 25 keywords, one kind per keyword |
| `go:int` | `number` | integer literals of every base, with `_` separators |
| `go:float` | `number` | decimal and hexadecimal floating-point literals |
| `go:imaginary` | `number` | a number with the suffix `i` |
| `go:rune` | `string` | rune literals |
| `go:string` | `string` | interpreted string literals |
| `go:raw-string` | `string` | raw string literals |
| `go:line-comment` | `comment` | `//` to the end of the line; the line break is not part of it |
| `go:general-comment` | `comment` | `/*` to the first `*/`; comments do not nest |
| `go:space` | `space` | a run of space, tab, carriage return and line feed |
| `go:bom` | `space` | a byte order mark at offset 0 |
| `go:(` `go:[` `go:{` | `open` | |
| `go:)` `go:]` `go:}` | `close` | |
| `go:,` `go:;` | `separator` | |
| `go:+` `go::=` `go:...` and the rest | `operator` | every other operator and punctuation token of the specification, 48 in all with the brackets and separators |
| `go:illegal` | `other` | one rune, or one byte of invalid UTF-8, that no Go token starts with |

An operator's kind is `go:` followed by its text. The longest operator
wins: `&^=` is one token, and `..` is two `go:.` tokens.

### Token boundaries

Each token ends where the standard library's `go/scanner` ends it, also on
malformed input. The tests check this on valid and malformed inputs.

- A number reads the prefix, the digits of any base up to 16 with `_`, an
  optional radix point and fraction, an optional exponent and an optional
  `i`. So `0b12` and `1e` are one token each, with a diagnostic; `0x1g` is
  `0x1` followed by the identifier `g`.
- `0x15e-2` is the integer `0x15e`, `-` and `2`: `e` is a hexadecimal digit.
- A string or rune literal ends at its closing quote. A backslash takes the
  rune after it, unless that rune is a line break.

### No semicolon insertion

The parser reports the bytes that exist. It inserts no semicolon: a line
break after an identifier is part of a `go:space` token. A `;` in the input
is a `go:;` token.

### Byte order mark

A byte order mark (U+FEFF) at offset 0 is a `go:bom` token of class `space`,
with no diagnostic. A byte order mark at any other offset is a diagnostic.

## Malformed input

Malformed input is never an error of the sequence. It produces a token and
one or more lexical diagnostics, which follow the token. Each diagnostic has
one of these codes.

| Code | Case | Token | Diagnostic span |
| --- | --- | --- | --- |
| `go:unterminated-string` | an interpreted string without its closing quote | `go:string` up to the end of its line, line break excluded, or the end of the input | the token |
| `go:unterminated-rune` | a rune literal without its closing quote | `go:rune`, as above | the token |
| `go:unterminated-raw-string` | a raw string without its closing backtick | `go:raw-string` to the end of the input | the token |
| `go:unterminated-comment` | a general comment without `*/` | `go:general-comment` to the end of the input | the token |
| `go:invalid-escape` | an unknown escape, too few or invalid escape digits, an octal escape above 255, a surrogate half or a value above U+10FFFF | the closed literal | the escape |
| `go:invalid-rune-literal` | a closed rune literal with zero or more than one character, and no invalid escape | `go:rune` | the token |
| `go:invalid-digit` | a digit outside the base: `0b2`, `0o8`, an integer `09` | the number | the digit |
| `go:invalid-separator` | a `_` that does not separate two digits, or a base prefix and a digit | the number | the `_` |
| `go:missing-digits` | a literal or an exponent without digits: `0x`, `1e` | the number | the token |
| `go:invalid-exponent` | `e` after a binary or octal mantissa, `p` after a non-hexadecimal one, or a hexadecimal mantissa with a radix point and no `p` exponent | the number | the exponent letter, or the token |
| `go:invalid-radix-point` | a radix point in a binary or octal literal | the number | the point |
| `go:nul` | a NUL byte | `go:illegal`, or part of a literal or comment | the byte |
| `go:invalid-utf8` | a byte of invalid UTF-8 | as above | the byte |
| `go:misplaced-bom` | a byte order mark after the first byte | as above | the mark |
| `go:illegal-character` | any other rune that starts no token, such as `@`, `$`, `?`, `\` or `€` | `go:illegal` | the token |

- A NUL byte, a byte of invalid UTF-8 or a misplaced byte order mark outside
  a literal or a comment is a `go:illegal` token of class `other`, one per
  rune or byte. Inside a literal or a comment it stays part of that token,
  as in `go/scanner`, and gets a diagnostic of its own.
- A legacy octal digit `8` or `9` is valid in a float (`08.5`) and an
  imaginary literal (`0789i`), as the specification states.
- A diagnostic does not stop the scan. The next token starts where the
  malformed one ends.

## Size and memory

There is no input size limit. The parser keeps at most `MaxRetainedBytes`
of input: the current token, the three tokens before it and the cursor's
read-ahead. Four consecutive tokens of `MaxTokenBytes` (1 MiB) always fit. A
token that needs more yields an error that matches `ErrTokenTooLarge`; in
practice a long literal, comment or run of white space. `TestNewTokenTooLarge` checks both cases.

Every scanner rule that can read a long run accepts each prefix of it, so
the scanner never reads a long run twice. The operator rule and a number's
leading `.` read ahead at most two runes. The time is linear in the input;
the benchmarks show a constant time per byte from 16 KiB to 1 MiB.

## Reference comparison

`reference_test.go` scans files with this parser and with `go/scanner` in its
comment-reporting mode, and compares each `go/scanner` token, except the
semicolons it inserts, by start offset, end offset and kind. Offsets are
physical byte offsets in the file. `go/scanner` removes carriage returns from
the literal of a raw string or a comment, so the test finds the end by
matching the literal against the source bytes. A mismatch fails with the
file, the token index and both tokens.

- `TestReferenceRepository` compares every `.go` file of this repository.
- `TestReferenceGOROOT` compares the `.go` files of a fixed list of standard
  library packages, `referencePackages`, from the running toolchain's
  `GOROOT/src`, without their testdata. Both scanners must report no
  diagnostic on these files.
- `TestReferenceCases` covers carriage returns, an initial byte order mark,
  explicit semicolons, `//line` comments and malformed literals.

## Not provided

A Go grammar or syntax tree, bracket matching, line grouping, function
boundaries, and the meaning of build constraints and directives. Directives
such as `//go:build` and `//line` are `go:line-comment` or
`go:general-comment` tokens.
