# SQL Server SELECT contract

The dialect extends the [shared SELECT syntax](../contract.md) with the TOP
modifier and bracket identifiers. Its reference is SQL Server 2025 (17.x).
The parser checks the bounded syntax and produces trees for callers. Query
execution, result ordering, catalog resolution and SQL Server identifier
length limits are outside this contract.

## Syntax

```ebnf
modifiers    = [DISTINCT] [TOP "(" integer ")" [WITH TIES]] ;
integer      = digit {digit} ;
bracket_name = "[" nonempty_bracket_body "]" ;
```

TOP takes a nonnegative decimal bigint literal through
9223372036854775807. The tree preserves leading zeros. WITH TIES requires
ORDER BY and uses its complete ordering list to determine ties at the
cutoff. Plain TOP permits an absent ORDER BY, in which case the chosen
rows are unspecified. The supported literal form requires parentheses.
Signs, decimals, parameters, arithmetic, PERCENT, OFFSET/FETCH, LIMIT,
UNION and repeated or misplaced modifiers are outside the subset.
`TestDialectFixtures`, `TestRejectedSyntax` and `TestParseAndIsolation`
cover those boundaries.
[SQL Server TOP reference](https://learn.microsoft.com/en-us/sql/t-sql/queries/top-transact-sql?view=sql-server-ver17)

## Prosa fragment

The SQL Server grammar inserts the root of [top.prosa](top.prosa) as an
optional modifier after the shared modifiers. The surrounding SQL script
still owns the full-input entry point. This generator accepts a node-only
fragment of Prosa. Use the header `language TSQLTop`, one declaration per
line, named references, sequences, ordered choice (`|`), grouping, `?`, and `->field` captures.
An optional capture is written `(WithTies->ties)?`. The fragment may include
blank lines and `//` comments. References may point forward within an acyclic
set of node declarations.

The existing scanner supplies the external terms. `TopKeyword`, `WithKeyword`
and `TiesKeyword` match case-insensitive keyword kinds. The exact literals
`"("` and `")"` match their SQL symbol kinds. These five terms consume input
without adding a field. `Number` retains the scanner's number token in the
`Count` node. The generator validates all declarations written in the entry and the
imported declarations they use. Each must have a SQL host binding.

The entry imports `"../shared/count"`. Its `count.Count->count` captures
the shared [Count production](../shared/count.prosa) in the dialect's field.
The dialect supplies the `Number` token and validates its numeric range.

The [Go bindings](top.bindings.json) map `Top`, `Count` and `WithTies`
to the existing typed builders and slots. The `count` and `ties` captures
supply the corresponding children of `Top`. The generator requires one
unconditional count capture and permits at most one ties capture. Each child
reference must be captured directly by `Top`, and `Count` retains one `Number`.
The `requireDirectCaptures` binding rejects extra bare Count or WithTies
references even when the required captures remain present.
A matched `WithTies` must consume `TiesKeyword` on every alternative so the SELECT guard can detect it.
The count guard wraps the generated `Count` rule. The enclosing SELECT guard checks the ORDER BY
requirement after the clause matches.

## Scanner

`Scanner` uses a fixed `QUOTED_IDENTIFIER ON` mode. Double quotes delimit
names and apostrophes delimit strings. Bracket identifiers are also
accepted, including Unicode, with `]]` decoded as one `]`. An opening
bracket inside the body is literal. Bracket names must be nonempty and
stop at CR, LF or final EOF. TOP, WITH, TIES and PERCENT are reserved
with the same ASCII word boundary as the core. PERCENT remains reserved
even though the grammar excludes percentage modifiers. Shared bare names,
strings, comments and trivia keep their core rules.
[SQL Server identifier reference](https://learn.microsoft.com/en-us/sql/relational-databases/databases/database-identifiers?view=sql-server-ver17)

The scanner emits `sql.UnterminatedNameToken` for an unfinished bracket
name. A doubled closing bracket is part of its body. At temporary chunk
exhaustion the scanner pauses. On CR, LF or final EOF, the unfinished
token ends at the boundary. During initial FROM table or right comparison
operand recovery, the diagnostic points to the opening delimiter, spans
the token and its leading trivia, and preserves the surrounding SELECT
where the core grammar can continue. Clause-like text in the unfinished
token stays inside that token. `TestEditQuoteContext` verifies the
malformed and repaired trees and spans. `TestBracketLineBoundary` verifies
that ORDER BY after a line break remains available to the grammar.

## Public trees, printing and binding

`Grammar` composes fresh core rules for names, modifiers and SELECT. The
SELECT guard checks ORDER token kinds, so ORDER inside a name, string or
comment cannot enable WITH TIES. `Builders` decodes bracket names into
shared `sql.Lexeme` values and constructs `*Top` under SELECT's
`modifiers` field. Its first child is the shared count lexeme. Its optional
second child is the `tsql:with-ties` marker. Other syntax keeps the shared
types, including the tables returned by `sql.Tables`.

Use `Parse` for a complete `sql.Snapshot` with a nonempty source ID.
Check `sql.Diagnostics` before consumption. An operational failure returns
a Go error. `Print` preserves TOP and WITH TIES and emits ANSI double
quotes for delimited names. `Engine` and `Scanner` also support a
caller-supplied streaming source using the same bytes and source ID as the
snapshot. The fixtures check canonical trees and parse/print/parse across
whole input and every byte boundary.

Use `parser.OpenEdit(initial, tsql.EditBinding)` with the LeafKit revision
API. Each changed revision configures a fresh engine and final source
from its own snapshot. Previously published lexemes retain their raw
text and revision-local ranges. `TestEditQuoteContext` checks exact
diagnostic positions, repaired trees, and rejection of an old range by a
new snapshot.

The repository [Prosa consumer contract](../../prosa-contract.md) defines generator
ownership, the immutable CLI revision, checked-in outputs and regeneration checks.
