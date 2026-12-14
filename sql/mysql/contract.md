# MySQL dialect contract

`Grammar` adds backtick names and ordered joins to the
[shared SELECT subset](../contract.md) through its `name` and `join` slots
and enables [projection-only SELECT](../contract.md#composition).

```ebnf
join = INNER JOIN table ON comparison
     | STRAIGHT_JOIN table [ON comparison] ;
```

Both join forms use shared table and comparison rules. A projection-only
SELECT accepts a nonempty list of expressions with
optional explicit AS aliases. Modifiers, wildcards, WHERE and ORDER BY
remain in the FROM-bearing form. An explicit FROM requires an initial relation.
SELECT-level STRAIGHT_JOIN and USING fall outside this subset. A FROM-bearing
SELECT accepts integer `LIMIT count`, `LIMIT count OFFSET offset`, and MySQL's
written `LIMIT offset, count`. The tree exposes canonical `Count()` then
optional `Offset()` children; the printer emits `LIMIT count OFFSET offset`.
Both values are decimal unsigned integers bounded by MySQL 8.4's
`18446744073709551615` LIMIT sentinel. Expressions, signs, fractions, ALL,
leading standalone OFFSET, nested LIMIT forms, and compound-query tails remain
outside the subset. This literal-only subset is deliberately narrower than
MySQL 8.4: MySQL also permits parameter markers (`?`) and stored-program
variables as LIMIT operands, and has additional query-level placements that this
subset does not support. General expressions are not part of the upstream `limit_option`
grammar. `LIMIT` is contextual in this subset: bare and qualified names such
as `limit`, `t.limit`, aliases and tables retain the inherited name behavior;
the word has limit meaning only at the statement-level suffix position.
The parser preserves the ordered join instruction in the tree for downstream
consumers. `TestFixtures`
checks both forms against handwritten trees, and `TestRejectedSyntax`
checks the boundaries.

`Grammar` enables [SELECT arithmetic](../contract.md#select-arithmetic)
in projections and on both sides of WHERE and JOIN ON comparisons,
including STRAIGHT_JOIN ON. ORDER BY uses scalar expressions. `mysql.Print`
retains explicit arithmetic groups.

Each projection can be a [scalar subquery](../contract.md#scalar-projection-subqueries).
Both SELECT forms accept a parenthesized SELECT as the full projection
expression with an optional explicit AS alias. The inner query uses the
same dialect rules, and the printer preserves its parentheses.

The initial FROM also accepts an [aliased derived table](../contract.md#aliased-derived-from-tables)
with a parenthesized SELECT and required explicit AS alias. Named tables
inside its query remain visible through `sql.Tables`. JOIN operands use
the named-table form.

A SELECT statement can begin with a [nonrecursive WITH clause](../contract.md#statement-level-select-ctes).
Use `Select.With()` to visit the ordered CTE definitions and their SELECT
bodies. `Select.From()` still describes the trailing SELECT's initial
named relation. `sql.Tables` visits named relations in CTE bodies before
the trailing SELECT's named relations. The dialect printer includes the
WITH clause in canonical output.

At script statement level, [UNION, INTERSECT and EXCEPT](../contract.md#statement-level-set-operations)
combine supported SELECT blocks with optional ALL or DISTINCT.
INTERSECT binds more tightly than UNION and EXCEPT. Both tiers associate left to right.
Inspect the ordered operands and original tokens with `sql.SetOperation`.
Parenthesized operands expose their query and delimiter ranges through
`sql.SetGroup`. The dialect printer preserves grouping and written modifiers.

WHERE accepts [compound predicates](../contract.md#compound-where) made
of comparisons, contextual NOT, scalar IS [NOT] NULL, AND, OR, and
predicate parentheses. INNER JOIN ON and STRAIGHT_JOIN ON continue to
accept one comparison each. Other predicates and MySQL logical spellings
`&&`, `||`, and `XOR` remain outside the subset. Contextual keyword
spellings remain names outside their WHERE positions.

## Scanner

The scanner uses fixed semantics corresponding to `ANSI_QUOTES` and
`NO_BACKSLASH_ESCAPES`. Double quotes delimit identifiers, single quotes
delimit strings, and backslashes are ordinary characters. A backtick
identifier has a nonempty body, supports Unicode and doubled backticks,
and ends before CR, LF or final EOF if the closer is missing. The scanner
uses the core's ASCII word boundary for case-insensitive STRAIGHT_JOIN.
AND and OR are also reserved whole words. The same words inside quoted
names retain their ordinary meaning. For example, `straight_joined`
and quoted STRAIGHT_JOIN are names.
`TestLexicalMode` checks these rules. The scanner inherits the core line-comment
rule. It treats `--` as a comment opener even when the next byte is a digit,
so `SELECT 1--1` parses as `SELECT 1`. MySQL requires whitespace or a
control character after `--` for a line comment. `TestProjectionOnlyBoundaries`
covers the inherited behavior.

A closed backtick name uses `BacktickNameToken`. It becomes a shared
`sql.Lexeme`, with a decoded value and a byte range for the original
spelling. An unfinished backtick name uses `sql.UnterminatedNameToken`.
Temporary chunk exhaustion pauses scanning. At the initial FROM name,
the core recovers at `quoted-table`. The found point is the opening
backtick and the diagnostic span includes leading trivia. Words inside
the token cannot start a clause. `TestBacktickBoundaries` checks EOF and
line endings with whole-buffer and bytewise input.

## Tree, printing and edits

`StraightJoin` exposes its right table and optional ON comparison as
read-only children in syntax order. Its left input is the preceding FROM
and join sequence in the parent `sql.Select`. The shared `sql.Tables`
visitor follows these children, including in mixed join chains.
`mysql.Print` emits STRAIGHT_JOIN and normalizes delimited names to
ANSI double quotes in the fixed scanner mode. It omits FROM for projection-only
SELECT. The portable core printer reports an error on ordered joins. Both
printers reject diagnostic trees.
`TestStraightJoinAndRanges` checks the typed operands and their spans.
`TestFixtures` verifies canonical trees, diagnostic ranges, relation
lists and print/parse round trips.

Call `mysql.Parse` with a `sql.Snapshot` for complete input. Check the
returned Go error and then `sql.Diagnostics` before consuming the tree.
For streamed input use `mysql.Engine` and `mysql.Scanner`
with the public Bytescan adapter and `sql.Trivia()`, using the same ID and
bytes for the snapshot and the input. For complete revisions of an
editable buffer use `parser.OpenEdit(initial, mysql.EditBinding)`. Each
changed result has a fresh source ID, and old results retain their original
ranges. `TestEditBacktick` compares edited results with fresh parses and
checks that restoring the delimiter restores the tree and ORDER BY clause.

## Prosa fragments

Each dialect extension has one Prosa fragment. Its root supplies a LeafKit
rule for one slot in the shared SQL grammar. The fragment profile supports
one declaration per line, named or quoted operands, parentheses, sequence,
ordered choice (`|`), optional groups (`?`), named captures (`->field`),
and line comments (`//`). Sequence binds more tightly than choice.
The scanner and typed builders are supplied by the host. The compiler rejects
unsupported expressions, unbound operands and incompatible captures.

| Fragment | Slot and bindings |
| --- | --- |
| [name.prosa](name.prosa) | The name slot tries the inherited name rule before the backtick token. The quoted-name builder retains the token for decoding. |
| [join.prosa](join.prosa) | The join slot tries the ordered join before the inherited rule. Its table and condition captures refer to the shared table and comparison rules. |
| [limit.prosa](limit.prosa) | The suffix slot wraps the generated LIMIT rule in an optional. LIMIT and OFFSET are contextual keywords. The alternatives share an initial integer, so their LeafKit choice uses two-token lookahead. |

The entry imports `"../shared/count"`. Its `count.Count->count` captures
the shared [Count production](../shared/count.prosa) in the dialect's field.
The dialect supplies the `Number` token and validates its numeric range.

The [host bindings](limit.bindings.json) map the two number
nodes to the `limit-count` and `limit-offset` builder slots. The captures
name the fields `count` and `offset` in both syntaxes. Each alternative
must supply exactly one count and at most one offset. `requireDirectCaptures`
requires every written Count and Offset reference to be directly captured; the
STRAIGHT_JOIN binding applies the same rule to Table and Comparison. A valid
capture beside an extra bare operand is rejected by the Prosa CLI. Each integer passes
the existing unsigned 64-bit guard. The [generation instructions](README.md#regenerate-the-dialect-rules)
also apply to the SQL Server fragment.

The repository [Prosa consumer contract](../../prosa-contract.md) defines generator
ownership, the immutable CLI revision, checked-in outputs and regeneration checks.
