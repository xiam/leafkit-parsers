# PostgreSQL SELECT contract

## Syntax and tree

`Grammar` composes the [shared SELECT subset](../contract.md) with these
productions and enables the shared
[projection-only SELECT](../contract.md#composition) form. That form
accepts a nonempty list of expressions with optional
explicit AS aliases. DISTINCT, DISTINCT ON, wildcards, WHERE, ORDER BY and
LIMIT remain in the FROM-bearing form. An explicit FROM requires an initial
relation. Scripts use the shared semicolon separators and recovery.

`Grammar` enables [SELECT arithmetic](../contract.md#select-arithmetic)
in projections and on both sides of WHERE and INNER JOIN ON comparisons.
ORDER BY and DISTINCT ON use scalar expressions. `Print` retains explicit
arithmetic groups.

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
predicate parentheses. It also accepts the bounded PostgreSQL-only
`value [NOT] BETWEEN lower AND upper` atom described below. INNER JOIN ON
continues to accept one comparison. Other predicates remain outside the
subset; contextual keyword spellings remain names outside their WHERE
positions.

`Between` is a read-only node with `Value()`, `Lower()` and `Upper()` arithmetic
children. `Operator()` and `Separator()` retain the exact `BETWEEN` and internal
`AND` lexeme ranges; `Not()` is the optional infix `NOT` lexeme. `Child` visits
value, optional NOT, BETWEEN, lower, internal AND and upper in source order.
The node span starts at the first value lexeme and ends at the upper bound.
Internal AND is a separator, so a following logical AND remains an enclosing
`Logical` node and binds tighter than OR. Prefix NOT remains the shared `Not`
node. Bounds are the existing arithmetic subset only. Explicit
ASYMMETRIC/SYMMETRIC, BETWEEN within bounds, comparisons or NULL tests in
bounds, comparison/NULL tests of a BETWEEN result, and non-WHERE positions are
deliberate local exclusions even where PostgreSQL accepts them. The grammar
uses the existing shared comparison slot and does not change JOIN ON.

```ebnf
modifier = DISTINCT [ON "(" expression {"," expression} ")"] ;
operand  = core_operand | dollar_string ;
suffix   = [LIMIT nonnegative_bigint_literal [OFFSET nonnegative_bigint_literal]]
         | [OFFSET nonnegative_bigint_literal [ROW | ROWS]]
         | [FETCH (FIRST | NEXT) nonnegative_bigint_literal (ROW | ROWS) ONLY] ;
```

Two-token lookahead distinguishes ordinary DISTINCT from DISTINCT ON.
`DistinctOn` occupies the shared Select's `modifiers` field and exposes
an ordered copy of its shared expressions. `Limit` occupies `suffix`
after the optional ORDER BY and exposes a shared count lexeme.
The count and optional offset are decimal integer literals in 0 through
9223372036854775807. Signs, fractions, expressions, ALL, nested offset forms,
and compound-query tails are outside the subset;
nested count-only LIMIT is supported. The printer uses
`LIMIT count OFFSET offset` as canonical spelling. `Count()` is child 0, as in the
count-only form; `Offset()` is child 1 when present.
`FETCH` is supported only after a FROM-bearing top-level SELECT. Projection-only
SELECT remains suffix-free and its PostgreSQL-accepted FETCH spelling is a
tested exclusion. Standalone `OFFSET` is supported only after a FROM-bearing
top-level SELECT; projection-only `OFFSET` remains a tested PostgreSQL-accepted
exclusion. `Offset` exposes `Value()`. `Fetch` exposes `Option()` (`FIRST` or
`NEXT`) and `Count()`;
its clause and child ranges are byte-precise. The raw PostgreSQL tree records
`limitOption=LIMIT_OPTION_COUNT` for this `ONLY` form but discards FIRST/NEXT,
so the local option child is retained for editor roles and repair. The printer
uses canonical `FETCH FIRST|NEXT count ROWS ONLY` spelling and parse/print/
reparse preserves the local canonical tree. `Option()` intentionally uses the
existing `sql:name` lexeme kind: the public shared builder fallback only
constructs its established scalar kinds, and introducing a dialect-only
lexeme kind would require a change to the shared builder. See
[`porting-recipe.md`](porting-recipe.md) for the upstream trace and the
oracle. Deliberate local exclusions of PostgreSQL-accepted forms are
projection-only FETCH, implicit count, parenthesized count expressions, signed
or fractional counts, overflow beyond uint63, `WITH TIES`, and FETCH with
`OFFSET`. Raw syntax errors remain distinct: unparenthesized `1+1`, missing
`FIRST`/`NEXT` as in `FETCH ROW ONLY`, `LIMIT` followed by FETCH, and a second
FETCH are not PostgreSQL-accepted forms.
`TestTypedModifierAndSharedVisitor` verifies the shared nodes and traversal.
`TestLimit` and `TestEditLimitOffsetRepair` check bounds, keyword boundaries,
typed count and offset, spans, streaming, nested/compound exclusions, edit
sentinel recovery, and canonical round trips. The PostgreSQL 18.0 `REL_18_0` raw
parser is the upstream oracle for the accepted clause forms.

The grammar checks syntax. Type resolution, catalog lookup, and the
relationship between DISTINCT ON and the leftmost ORDER BY expressions
belong to the database. PostgreSQL 18 is the dialect reference.
[PostgreSQL 18 SELECT](https://www.postgresql.org/docs/18/sql-select.html#SQL-DISTINCT)

## Scanner modes

`Scanner` extends the ASCII bare-name rules with dollar signs after the
first character. The longest name consumes any adjoining dollar
delimiter and preserves the normal lowercase decoding for unquoted names. AND and OR are reserved
whole words. Dollar signs count as name continuations in their keyword
guards. `TestDollarNamesAndBoundaries` and `TestCompoundWhereBoundaries`
check keyword and name boundaries.

A dollar string opens with `$$` or `$tag$` and ends at the first identical,
case-sensitive delimiter. Tags follow ASCII `[A-Za-z_][A-Za-z_0-9]*`.
The body can contain apostrophes, backslashes, line breaks, Unicode,
other tags, and partial delimiter matches. The scanner treats all of
these as literal content without escape or nesting rules. Once the opening
delimiter is complete, an unfinished dollar string consumes through final
EOF or up to, and excluding, NUL. Temporary input exhaustion pauses scanning.
`TestDollarSpellingValueAndReuse` and `TestDialectFixtures` check matching,
storage, token reuse, and bytewise input.

Single-quoted strings allow line breaks and use doubled apostrophes.
Backslashes remain literal, matching `standard_conforming_strings = on`.
Unfinished single-quoted strings continue across line breaks through final
EOF. Escape and Unicode prefixes, adjacent-string concatenation, non-ASCII
bare names, and other server lexical modes are outside the subset.
Double-quoted names and comments retain the core restrictions.
[PostgreSQL 18 lexical structure](https://www.postgresql.org/docs/18/sql-syntax-lexical.html#SQL-SYNTAX-DOLLAR-QUOTING)

## Parsing, edits, and printing

`Parse` accepts a complete `sql.Snapshot`. For streaming, use
`Engine(snapshot)` with a public Bytescan adapter source built from
`Scanner(cur)`, that same cursor, and `sql.Trivia()`. In either case,
use `sql.Diagnostics` to detect SQL syntax errors in the returned tree.
Go errors report operational failures.

Pass `EditBinding` to `parser.OpenEdit` for downstream edit sessions.
Each publication uses its own snapshot ID and byte spans, including those
on shared string lexemes. `Raw` retains the delimiters and `Value` removes
them and decodes doubled apostrophes for single-quoted strings.
In an unfinished right-hand comparison operand, recovery keeps
the finished portion of the SELECT and reports the quote opening and
unfinished token span. A clause inside that token remains literal content.
`TestEditQuoteRepair` verifies both delimiter forms, revision-local spans,
and restoration of the tree, ORDER BY, and LIMIT on repair.

`Print` uses the shared printer for common nodes and renders DISTINCT ON,
LIMIT, and bounded FETCH. It omits FROM for projection-only SELECT. It normalizes dollar
strings to decoded single-quoted values, retaining literal line breaks and
doubling apostrophes.
`sql.Canonical` compares parse/print/parse trees independent of source
spelling. The printer returns an error for a tree with diagnostics.

## Ordinary projection calls

The rootless [FunctionCall fragment](function_call.prosa) is selected with
`-select FunctionCall` by the pinned [Prosa workflow](../../prosa-contract.md).
Its [host bindings](function_call.bindings.json) require one directly captured
CallName and a directly captured ordered list of concrete Scalar or FunctionCall
arguments. `fieldOperands` declares both allowed identities; grouped choice
captures introduce no anonymous wrapper. Prosa owns
matching and compilation; the host supplies the existing `operand` rule,
name classification and typed builder.

```ebnf
projection_call = call [AS name] ;
call = IDENT "(" [argument {"," argument}] ")" ;
argument = call | scalar ;
```

Only PostgreSQL opts into this arm of `projection` and `projection-only`.
It is the complete projection expression in either SELECT form, including
nested SELECTs, CTE bodies and set operands. Existing non-call projection
restrictions are unchanged. Calls do not extend the `operand`, `expression`,
`arithmetic`, comparison, WHERE, JOIN ON, ORDER BY, DISTINCT ON or BETWEEN slots.
Arguments are nested ordinary calls or existing scalar leaves: identifiers (including qualified and
quoted column references), numbers and supported strings including dollar
strings. Nested calls follow the same call-name and placement-independent
argument rules recursively. Arithmetic/grouped arguments, scalar-subquery arguments
and arithmetic over calls remain excluded. Named arguments, wildcard or
aggregate decorations, sort clauses, windows and casts remain excluded.
The consuming recursive host rule is generated by Prosa. Left recursion and
new operator precedence remain outside this contract.

A call name is an unquoted ASCII unqualified identifier scanned as IDENT by
PostgreSQL REL_18_0: `[A-Za-z_][A-Za-z_0-9$]*`, excluding every keyword class
case-insensitively. The pinned scanner permits dollar signs after the first
character. Classification is local to this call arm; existing name/scanner
behavior elsewhere is unchanged. Qualified, quoted and non-ASCII call names
are excluded. Keyword forms such as COALESCE, NULLIF, GREATEST and LEFT, and
unreserved keyword names such as ABORT, are deliberately excluded even where
upstream accepts them. Arguments retain the existing scalar interpretation;
this pass adds no catalog lookup or semantic function resolution. It retains
full source names rather than applying the server's NAMEDATALEN truncation.
In particular, inherited scalar names can be bare PostgreSQL keywords in
argument position: `f(ALL)`, `f(NOT)` and `f(x, VARIADIC)` are accepted locally
as identifier arguments, while the pinned raw parser rejects those incomplete
keyword forms with SQLSTATE 42601. This is an intentional direction of
inherited scalar-subset divergence, not support for ALL/VARIADIC decorations
or NOT expressions. Call-name IDENT filtering does not apply to arguments.
Quoted `f("ALL")` and qualified `f(t.variadic)` arguments succeed in both.
`TestFunctionKeywordArguments` pins these inherited interpretations; future
argument-expression work must reconcile them before broadening the rule.

`FunctionCall` exposes `Name() *sql.Lexeme` and an ordered defensive copy from
`Arguments() []tree.Node`. Entries retain their actual `*FunctionCall`,
`*sql.Identifier` or `*sql.Lexeme` kinds in source order. `Child` visits the name
then each argument. Its span
starts at the call name's first byte and ends after the closing parenthesis;
children retain their existing token and production spans, with leading trivia
excluded from each lexeme's `Range()`. Punctuation and intervening trivia belong
to the call's source range, rather than added AST children. The printer emits
the call name and comma-separated arguments followed by the optional shared AS
alias. `TestFunctionCalls` verifies captures, ranges, bytewise input and
canonical print/reparse. `TestFunctionCallEditRepair` deletes/restores the
closing delimiter: ordinary statement recovery diagnoses the malformed first
statement and preserves the following sentinel SELECT. Repaired and fresh trees,
ranges and diagnostics agree; old source ranges remain revision-local.

The keyword distribution consists of `testdata/pg18_kwlist.h` and its derived
`keywords_gen.go`, from PostgreSQL REL_18_0, under
[testdata/POSTGRESQL-LICENSE](testdata/POSTGRESQL-LICENSE). The source SHA-256 is
`fdcdf3694513cba63b4016f63032472b686e381bb35f17c5d645bc2f6f1dac16`.
`go generate ./sql/postgresql` verifies that digest and extracts the keyword
names with `tools/pg18-keywords`, then invokes Prosa for the call grammar.
This table extraction performs no grammar matching or expression compilation.
The existing [porting recipe](porting-recipe.md#ordinary-function-call-trace)
records the upstream mapping and reproducible oracle matrix.


### Recursive registration, punctuation and limits

`Grammar` invokes generated `prosaRegisterRules` on its fresh rule table before
configuration. The finite table contains `prosaFunctionCall`; recursive links
use `p.Ref` rather than recursively invoking Go constructors. Registration
rejects existing generated names before any insertion. A collision in the fixed
internal grammar is a programming error and panics during construction, never
as a result of SQL input. Repeated independent `Grammar` calls get fresh tables.

The opener uses Prosa's default `p.Tok(p.Word("("))`. It matches token text,
including the SQL scanner's `sql:(` kind, after the adapter handles whitespace
and comment trivia. It also proves one token of progress before the recursive
argument, without trusting an arbitrary Go literal override. Comma and closing
parenthesis keep their existing SQL Drop bindings. The retained opener supplies
no extra AST child. Two-token ordered lookahead distinguishes scalar `g` from
call `g()` in `f(g, g())`.

Call syntax spans start at their own name token, even for an inner call preceded
by trivia. For `SELECT f(g, g())`, the inner call is [12,15) and its name is
[12,13). For `SELECT f(g(x), y)`, g(x) is [9,13), x is [11,12), and y's inherited
identifier reduction is [14,16) while its name token is [15,16). Comments and
whitespace inside a call remain within its syntax range. These are the
consumer's normalized syntax spans, distinct from the upstream generator
fixture's leading-trivia reduction spans.

Public `Engine` and parser APIs retain LeafKit's default finite depth/work and
forest budgets (depth 65,536, steps 10,000,000, descriptors 250,000). These are
engine-frame/resource limits, not an advertised number of supported SQL nesting
levels; another budget can stop parsing first. A controlled low-budget host test
uses the real SQL grammar/scanner and concrete call builder with depth 256:
1,000 nested calls return `parser.ErrLimit` naming depth and no tree, while a
shallow repaired query parses normally. `TestRecursiveCallDepthLimit` and
`TestRecursiveCallRegistration` cover limits and finite/collision-safe setup.
`TestNestedFunctionCallChildren`, `TestNestedFunctionCallTrivia`,
`TestNestedFunctionCallBoundaries` and `TestNestedFunctionCallEditRepair` cover
concrete choice children, mixed arguments, default punctuation, chunked input,
printing and nested delimiter repair with a following statement.
