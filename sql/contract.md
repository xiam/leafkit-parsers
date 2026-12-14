# SQL core contract

## Subset

`Grammar` accepts a script of SELECT statements. Each SELECT requires
FROM. Semicolons separate statements, and empty slots are ignored. The
final semicolon is optional. Keywords are case insensitive.
`TestCommonFixtures` and `TestRejectedSubset` check the boundaries of
these productions. Dialects may add row-limit suffixes only in their
documented statement-level grammar.

```ebnf
file       = [select] {";" [select]} EOF ;
select     = SELECT [DISTINCT] projection {"," projection}
             FROM table {join}
             [WHERE comparison] [ORDER BY order {"," order}] ;
projection = "*" | expression [AS name] ;
table      = identifier [AS name] ;
join       = INNER JOIN table ON comparison ;
comparison = expression ("=" | "<>" | "!=" | "<" | "<=" | ">" | ">=") expression ;
order      = expression [ASC | DESC] ;
expression = identifier | string | number ;
identifier = name {"." name} ;
name       = bare_name | quoted_name ;
```

The parser checks syntax. Accepted comparisons can still fail type
analysis or catalog lookup in a database. The subset excludes function
calls, qualified wildcards, boolean combinations, arithmetic, parentheses,
implicit aliases, outer joins, grouping, subqueries, NULL and row limits.
`TestRejectedSubset` covers unsupported forms. INNER must appear explicitly
before JOIN. Only expression projections accept aliases.

## Fixed lexical modes

`Scanner` recognizes ASCII bare names
`[A-Za-z_][A-Za-z_0-9]*`. Core keywords are reserved and use the same ASCII
word boundary. Double quotes delimit nonempty identifiers; single quotes
delimit strings, including an empty string. Doubling the delimiter escapes
it. Backslashes have no escape meaning. Quoted text can contain Unicode,
but cannot cross CR or LF. Numbers contain digits with an optional decimal
point followed by digits; signs and exponents are excluded. Whitespace is
space, tab, CR or LF. Comments are `--` through the line end and non-nested
`/* ... */`. `Scanner`, `TestCommonFixtures`, `TestRejectedSubset` and
`TestLexemeReferencesAndReadOnlyAccess` verify this mode. Unrecognized input
becomes a Bytescan unknown token and produces a syntax diagnostic.

`StringRules` and `QuotedNameRules` treat doubled delimiters as escapes
before deciding whether a quote closes. A core unfinished quote ends before
CR, LF or final EOF and uses `UnterminatedStringToken` or
`UnterminatedNameToken`. Temporary chunk exhaustion pauses scanning.
`Grammar` supplies local recovery for unfinished right-hand comparison
operands and initial FROM names. `Problem.Found.Point` identifies the
opening byte, and the diagnostic span includes leading trivia and the
unfinished token. Words inside that token cannot start a clause.
`TestEditQuoteContext` checks deletion and restoration with the core string
and name delimiters.

Shared token and node kinds use `sql:`. `NameToken`,
`QuotedNameToken`, `StringToken`, `NumberToken`, `Keyword` and `Symbol` name
the token contract. Dialect-only kinds must use a separate prefix, such as
`demo:` in `TestComposition`. Extra `LexRule` entries precede core rules;
Bytescan chooses the longest token, with registration order breaking equal
length ties. Use an explicit keyword boundary when adding reserved words.
`Scanner` combines the unfinished-name alternatives from
`QuotedNameRules` into one shared token rule at the first alternative's
registration position. Closed quote forms keep distinct token kinds.
`TestQuotedNameRuleComposition` checks core double quotes alongside
backtick and bracket rules with whole and bytewise input. `TestComposition` verifies keyword precedence
without changing the common corpus.

## Trees and source storage

`Builders` publishes private, read-only structure as
`File`, `Select`, `Identifier`, `Projection`, `Table`, `Join`, `Comparison`,
`Order`, `Distinct` and `Star` pointers. Arithmetic opt-in also exposes
`Binary` and `Group` pointers. Leaves are `Lexeme` pointers.
`Child` preserves syntax order; `Field` and `Identifier.Parts` copy child
references. `One` returns the sole child of a field, or nil. Accessors do not
expose writable backing slices. `TestLexemeReferencesAndReadOnlyAccess`
verifies these properties and the public `tree.Validate` contract.

| Node | Named fields in child order |
| --- | --- |
| Select | with, modifiers, projections, from, joins, where, order, suffix |
| SetOperation | left, operator, modifier, right |
| SetGroup | open, query, close |
| Projection | expression, alias |
| Table | name, alias |
| Join | table, condition |
| Comparison | left, operator, right |
| Not | operator, operand |
| NullTest | operand, operator, not, null |
| Binary | left, operator, right |
| Group | expression |
| ScalarSubquery | query |
| DerivedTable | query, alias |
| WithClause | entries |
| CTE | name, columns, query |
| Order | expression, direction |

Absent optional fields have zero children. `Select.From()` returns the
initial named table of that SELECT. In the projection-only form it
returns nil and the `from` field is empty. A derived relation makes
`From()` return nil and occupies the `from` field as a `DerivedTable`.
Use `Select.DerivedFrom()` to get that relation. The optional `with` field contains a `WithClause`. An explicit
FROM can also recover with a diagnostic in the field. Lists preserve
all children in syntax order. An identifier has unnamed `Lexeme` children
for its name parts. A File covers the full source revision and has unnamed
children in statement order. Each successful statement contributes one
`*Select` or, with a set-operation opt-in, one `*SetOperation`. Empty, trivia-only and separator-only scripts have no children.
`TestCommonFixtures` checks single-statement tree shape.
`TestScriptBoundaries` checks file and statement ranges.

`Snapshot` names immutable text with a nonempty
`tree.SourceID`. Reusing an ID for different text violates the caller
contract. Every lexeme retains the snapshot pointer and its token byte range. `Lexeme.Raw` slices this range; `Range` excludes
leading trivia, while `Info().Span` retains the grammar production span.
`Snapshot.Raw` rejects foreign or invalid ranges. `Value` decodes doubled
quotes, folds bare ASCII names to lower case and normalizes `!=` to `<>`.
It uppercases AND, OR, set operators and explicit set modifiers in the opt-in grammars. It preserves
quoted identifier case and the spelling of numbers.
`TestLexemeReferencesAndReadOnlyAccess` checks a large Unicode value, shared
snapshot references and token ranges.

`Canonical` serializes kind, decoded scalar values
and ordered children of a successful tree. It ignores source identity,
byte offsets, node identity, trivia, quote spelling and keyword case.
Its syntax comparison keeps `1` and `1.0` distinct. Extension leaves with scalar values must implement
`SQLValue() string`; extension structural nodes expose children normally.
Diagnostics require a separate comparison of `parser.Problem`.
`TestCanonicalSourceIndependence` and `TestCommonFixtures` verify this rule.

## Composition

The named `projection-only` rule supplies a projection node in each SELECT
path without FROM, including nested and set SELECT forms. Its default is the
existing expression projection with optional AS alias. Dialects may opt into
an additional whole-projection arm independently of `projection` (the
FROM-bearing slot); replacing these slots does not widen scalar `operand`,
`expression` or arithmetic rules. PostgreSQL opts in for bounded ordinary calls;
shared SQL, MySQL and T-SQL retain their default projections.

Dialect packages depend on the public `sql` package and on LeafKit's public
parser, tree and Bytescan adapter APIs. The core imports no dialect
packages. Each dialect owns its namespaced kinds and any rules, builders
and printer hooks that interpret them.

| Dialect | Extensions owned by its package |
| --- | --- |
| PostgreSQL | Statement-level UNION, INTERSECT and EXCEPT with grouped operands, nonrecursive CTEs, aliased derived FROM tables, scalar projection subqueries, compound WHERE, SELECT arithmetic and projection-only SELECT, ordinary leaf-argument calls in both projection slots, DISTINCT ON in `modifiers`, dollar strings in `operand`, PostgreSQL single-quote boundaries through `ScannerWithStrings`, and LIMIT in `suffix` |
| MySQL | Statement-level UNION, INTERSECT and EXCEPT with grouped operands, nonrecursive CTEs, aliased derived FROM tables, scalar projection subqueries, compound WHERE, SELECT arithmetic, projection-only SELECT, integer LIMIT in `suffix`, backtick identifiers in `name` and STRAIGHT_JOIN in `join` |
| SQL Server | Bracket identifiers in `name`, TOP and WITH TIES in `modifiers`, and the ORDER BY requirement for WITH TIES in `select` |

Each `Grammar` call returns a fresh rule map.
Replace named entries before `parser.Configure`. Calls use `parser.Ref`,
so changes reach nested uses as well unless a dialect intentionally splits
statement and nested composition. The slots are `name`, `identifier`,
`operand`, `expression`, `comparison`, `where`, `modifiers`, `projection`, `projection-only`, `table`,
`join`, `order`, `suffix`, `nested-suffix`, `select` and `file`. A set-operation opt-in also
exposes [`statement`](#statement-level-set-operations). The default `where` rule
references `comparison`. `modifiers` runs immediately
after SELECT; `suffix` is empty by default and runs after ORDER BY. A
replacement modifier is responsible for allowing ordinary DISTINCT if its
dialect supports it. `TestComposition` replaces lexical, modifier, join
and expression rules and checks every valid common fixture, both whole
and chunked.

`GrammarWithProjectionOnlySelect` adds the following form alongside the
FROM-bearing SELECT.

```ebnf
projection_only_select = SELECT expression [AS name]
                         {"," expression [AS name]} ;
```

The default projection list must end at a semicolon or final EOF. Its
`projection-only` rule uses the dialect's `expression` and `name` rules. Modifiers, wildcards,
empty lists, and clauses after the list require a different production.
`TestProjectionOnlySelect` and `TestProjectionOnlyBoundaries` check the
typed fields, spans, printing, and syntax boundaries.

### SELECT arithmetic

`GrammarWithSelectArithmetic` also enables projection-only SELECT.
PostgreSQL and MySQL enable both through `GrammarWithGroupedSetOperations`.
The `arithmetic` rule replaces the
expression in value projections and on both sides of comparisons in WHERE
and JOIN ON. Each atom uses the dialect's `expression` rule or a
parenthesized arithmetic expression. Multiplication binds more tightly
than addition and subtraction. Each operator associates to the left.
ORDER BY and PostgreSQL DISTINCT ON continue to use the scalar
`expression` rule. Unary operators, calls, and casts are outside this grammar.

`Binary.Left`, `Binary.Operator` and `Binary.Right` expose children in
syntax order. The operator is an `OperatorKind` lexeme whose span and
range cover the operator token only. `Group.Expression` exposes the
inner expression. The group span includes both parentheses and any
leading trivia. `PrintWithSelectArithmetic` preserves explicit groups
and prints spaces around binary operators. `ArithmeticOperatorRules`
supplies the extra scanner rules for `+` and `-` to the opt-in dialects.
The core scanner already supplies `*`.

`TestSelectArithmetic` checks grouping, spans, bytewise input, and
canonical round trips. `TestSelectArithmeticBoundaries` checks the
opt-in boundary and comment adjacency. `TestSelectArithmeticEdit` checks
recovery at the statement separator and fresh-parse equivalence after
deleting and restoring a parenthesis or right operand.

Use `Scanner(cur, extra...)` with the same cursor
passed to the public Bytescan adapter. `Trivia` returns fresh adapter
options. `Builders(snapshot, extension, decoders...)` constructs all shared
node kinds. An `ExtensionBuilder` constructs dialect-owned node kinds;
its children can include shared nodes so visitors can descend through it.
A `TokenDecoder` maps a namespaced dialect token to a shared `Lexeme` value
and marks whether it is quoted. The decoder is a pure function of raw text;
it does not change snapshot storage. Builders copy decoder entries. Missing
or nil decoders for dialect tokens in shared leaves return construction
errors. `TestNamespacedLexicalValue` checks an artificial asymmetric quoted
name, its shared identifier node, raw spelling, decoded value, portable
quoting and split-token behavior. Extensions need no library API change.

### Compound WHERE

`GrammarWithCompoundWhere` extends the FROM-bearing SELECT's `where` rule.
Its layered productions are:

```ebnf
predicate      = or_predicate ;
or_predicate   = and_predicate {OR and_predicate} ;
and_predicate  = not_predicate {AND not_predicate} ;
not_predicate  = {NOT} atom ;
atom           = comparison | expression IS [NOT] NULL | "(" predicate ")"
               | dialect_atom ;
```

Each atom is the existing `Comparison` with arithmetic operands, a
parenthesized predicate, or a scalar `IS [NOT] NULL` test. A contextual
`NOT` is a prefix applied to an atom. AND binds more tightly than OR. Prefix NOT binds more tightly
than AND. Both operators
associate to the left. For example, `a = 1 OR b = 2 AND c = 3` has OR at
the root. `(a = 1 OR b = 2) AND c = 3` has AND at the root.
JOIN ON still uses one comparison. Dialects may add a bounded `dialect_atom`
with `WithCompoundWhereAtom`; the shared comparison, grouped predicate and
NULL-test arms retain their existing order and the extension is tried after
those arms. Other predicates such as IN and BETWEEN remain outside the
shared subset. Contextual NOT, IS and NULL preserve ordinary
name behavior outside these WHERE positions. Precedence follows the
[PostgreSQL operator precedence rules](https://www.postgresql.org/docs/18/sql-syntax-lexical.html#SQL-PRECEDENCE)
and [MySQL operator precedence rules](https://dev.mysql.com/doc/refman/8.4/en/operator-precedence.html).
The MySQL `HIGH_NOT_PRECEDENCE` mode is not supported; the supported
oracle mode is `ANSI_QUOTES,NO_BACKSLASH_ESCAPES`.

`Logical.Left`, `Logical.Operator` and `Logical.Right` expose children in
syntax order. The operator's span and range cover its token only.
`PredicateGroup.Predicate` exposes the grouped predicate. The group span
covers both parentheses and any leading trivia. Arithmetic parentheses
inside a comparison still use `Group`. `Not.Operand` and `Not.Operator`
expose prefix NOT. Every `Not` span starts at its own NOT token (excluding
leading trivia) and ends at its operand; nested NOT nodes use the same rule.
`NullTest.Operand`, `NullTest.Operator`, `NullTest.Not`
and `NullTest.Null` expose the scalar test and its exact keyword tokens.
The contextual `NULL` rule intentionally preserves the word as a name outside
this WHERE position. Because that rule is a non-reserved-word matcher, its
rejection does not add a `NULL` pattern to parser recovery; deleting `NULL`
therefore reports the found byte position with an empty expected-pattern list.
This is a grammar-only diagnostic limit, covered by the edit tests, and does
not change the accepted syntax.
`PrintWithCompoundWhere` preserves
explicit groups and emits uppercase connectors. `CompoundWhereKeywordRules`
registers the whole-word connectors for the opt-in scanners. The
standalone core and SQL Server continue to accept `and` and `or` as names.

An atom beginning with a parenthesis can open an arithmetic operand, a
predicate group, or a parenthesized scalar NULL test. The parser tries the
comparison first, then the predicate group, then the NULL test. Deeply nested
predicate groups can repeat the first two readings at each level.
`BenchmarkCompoundWhere` exercises these readings and flat connector chains.

`TestCompoundWhere` checks precedence, spans, bytewise input and canonical
round trips. `TestCompoundWhereBoundaries` checks the dialect, keyword and
JOIN boundaries. `TestCompoundWhereEdit` checks the diagnostic at the
statement separator, preservation of the next statement and fresh-parse
equivalence after repair. `TestCompoundWhereQuoteRecovery` checks that an
unfinished quoted right operand can still recover inside a typed comparison.

### Scalar projection subqueries

`GrammarWithScalarSubqueries` extends the compound WHERE grammar with
`(SELECT ...)` as an entire projection expression, with an optional
explicit AS alias on that projection. Both SELECT forms can use it in
their projection lists. The inner SELECT uses the same dialect rules
and can itself contain scalar projections. A projection-only inner
SELECT ends at the enclosing closing parenthesis and still requires
value projections. At the top level, projection-only SELECT still
ends at a semicolon or final EOF.

When composing a dialect, use the `nested-select` rule to replace the
SELECT body inside the parentheses. Use `select` to replace standalone
script SELECTs. Both rules reuse the shared SELECT productions and
lower-level dialect references. With a set-operation opt-in, `statement` is
the script entry for both standalone SELECTs and compounds.

`ScalarSubquery.Query()` returns the inner `Select`. The subquery span
includes both parentheses and any leading trivia. The inner SELECT
span covers the query body. The `Projection` holds the alias separately.
For example, `SELECT (SELECT id FROM u) AS k FROM t` has an inner SELECT
from `u`, projection alias `k` and outer `Select.From()` of `t`.
`PrintWithScalarSubqueries` preserves the parentheses. A scalar subquery
is outside the grammar for arithmetic operands, WHERE and JOIN ON.

`TestScalarSubqueryProjections` checks typed roles, nested table order,
byte spans and canonical round trips. `TestScalarSubqueryBoundaries`
checks arithmetic grouping and the supported syntax and dialects.
`TestScalarSubqueryRecovery` and `TestScalarSubqueryQuoteRecovery` check
bytewise and edit recovery, diagnostics and preservation of the following
statement when a semicolon separates it from the malformed input.

### Aliased derived FROM tables

`GrammarWithDerivedTables` extends the scalar subquery grammar so the
initial FROM accepts a named table or `(SELECT ...) AS name`. The body
uses the same `nested-select` rule as a scalar projection subquery and
can contain scalar projections, including in a projection-only SELECT.
JOIN operands still use the named `table` rule. The supported derived
form requires AS and one alias. LATERAL and column alias lists are outside
this grammar.

`DerivedTable.Query()` and `DerivedTable.Alias()` expose the read-only
children in syntax order. The wrapper span covers the parentheses, AS
and alias, with any leading trivia. The query span covers the body.
Walk through `DerivedFrom().Query()` to inspect the body directly, or
use the full-tree visitor to descend through the relation's children.
`Tables` visits named tables inside the body in syntax order and returns
only named `Table` nodes. A caller that checks `From()` for nil skips
the derived relation itself.

`PrintWithDerivedTables` emits the parentheses and explicit AS alias.
`TestDerivedTableRoles` checks the typed roles, byte spans, nested named
table traversal and round trips with complete and bytewise input.
`TestDerivedTableBoundaries` checks the opt-in boundary and the required
syntax. `TestDerivedTableRecovery` checks diagnostics, sentinel
preservation and fresh-parse equivalence after deleting and restoring
the closing parenthesis or the AS alias.

### Statement-level SELECT CTEs

`GrammarWithCTEs` extends the derived table grammar with an optional
leading WITH clause on a SELECT statement. PostgreSQL and MySQL enable it
through `GrammarWithGroupedSetOperations`.

```ebnf
select-statement = [WITH cte {"," cte}] select ;
cte              = name ["(" name {"," name} ")"] AS "(" nested-select ")" ;
```

WITH is case insensitive and recognized as a whole bare token at statement
start. Each body uses the existing parenthesized SELECT rules. The trailing
SELECT uses the dialect's statement SELECT rules, including the
projection-only form. Nested WITH clauses, WITH RECURSIVE,
materialization hints, data-modifying bodies and semantic binding are
outside this subset.

For compatibility, both dialects keep their existing bare-name rules
for WITH and RECURSIVE, including when parsing CTE names and columns.
LeafKit accepts `WITH with AS (SELECT 1) SELECT 1` in both dialects.
Both upstreams reserve WITH and reject this spelling.
[PostgreSQL keywords](https://www.postgresql.org/docs/18/sql-keywords-appendix.html) ·
[MySQL keywords](https://dev.mysql.com/doc/refman/8.4/en/keywords.html)

LeafKit also accepts `WITH recursive AS (SELECT 1) SELECT 1` in both
dialects. Here `recursive` names the CTE. PostgreSQL treats RECURSIVE as
non-reserved and accepts this spelling. MySQL reserves it and rejects
the bare name. Use quoted identifiers for portable spellings of these
names.

A successful WITH statement contributes one `*Select` child to its file.
`Select.With()` returns its read-only `*WithClause` or nil. The clause's
`Entries()` returns the ordered `*CTE` definitions. Each definition exposes
`Name()`, `Columns()` and `Query()`. The entry and column slices are copies.
The CTE span includes the closing parenthesis and any leading trivia.
The query span covers the SELECT body and the lexeme ranges identify the
exact name and column tokens. The WITH clause precedes the outer SELECT's
other children in tree traversal. For
`WITH q(k) AS (SELECT id FROM t) SELECT k FROM q`, `Tables` yields
`t, q` and `Select.From()` returns the outer `q`.

`PrintWithCTEs` prints the clause and the trailing SELECT.
`TestCTERoles` and `TestCTECompositionAndBoundaries` cover typed roles, byte
spans, syntax boundaries, composition and canonical print/reparse with
complete and bytewise input. `TestCTERecovery` verifies diagnostics,
sentinel preservation and fresh-parse equivalence after delimiter edits.

<a id="statement-level-union"></a>

### Statement-level set operations

PostgreSQL and MySQL use `GrammarWithGroupedSetOperations`.
`GrammarWithSetOperations` accepts flat chains, and `GrammarWithUnion`
accepts flat UNION chains.

The `file` rule calls `statement`, which recognizes compounds and calls
`select` for standalone SELECTs. Wrap or replace `statement` to constrain
the complete script statement in either form. A `select` replacement
applies to standalone SELECTs. Compound operands use the shared lower-level
rules directly. For example, changes to `projection` or `table` reach both
forms. The `nested-select` slot still governs SELECTs inside existing subqueries.

```ebnf
query-expression = term {(UNION | EXCEPT) [modifier] term} ;
term             = operand {INTERSECT [modifier] operand} ;
operand          = bare-select | "(" query-expression ")" ;
modifier         = ALL | DISTINCT ;
```

A compound statement has at least one set operator outside parentheses. Each tier associates left to
right. INTERSECT binds more tightly than UNION and EXCEPT, so
`SELECT 1 EXCEPT SELECT 2 INTERSECT SELECT 3` has EXCEPT at the root
with INTERSECT as its right child.

Each bare SELECT uses the existing FROM-bearing or projection-only form.
FROM-bearing operands can include existing joins and WHERE predicates.
Projection-only operands end at an enabled set operator, a group closing
parenthesis, a script separator or EOF. UNION, INTERSECT, EXCEPT and ALL are case-insensitive contextual
keywords. Identifier positions keep their existing scanner rules.

A clean compound is a `*SetOperation` with SELECT, compound or group children.
Its span covers both operands and any leading trivia. `Operator().Range()`
and, when present, `Modifier().Range()` give exact token byte ranges.
The modifier is nil when omitted, and `EffectiveModifier()` returns DISTINCT
in that case. `Tables` visits left then right and preserves the internal
syntax order of each operand.

A `*SetGroup` exposes its content through `Query()`. The content can be a
SELECT, a set operation or another group. `Open().Range()` and
`Close().Range()` give the exact delimiter byte ranges. The group has
three children in source order, including the delimiter lexemes.

`PrintWithGroupedSetOperations` preserves explicit parentheses and emits
uppercase operators and written modifiers. `PrintWithSetOperations`
and `PrintWithUnion` correspond to the flat grammar opt-ins. A missing
or invalid operand can contribute a diagnostic in the right field of its
operator. Recovery leaves the next semicolon available to the script.
Print rejects trees with diagnostics.

The subset excludes WITH on either operand, compound ORDER BY and LIMIT
tails, tails inside grouped operands, standalone parenthesized queries,
and compounds in scalar, derived and CTE-body queries. Standalone SELECTs
retain their WITH and dialect tail rules.
Existing simple nested SELECTs are allowed within an operand. The base SQL
and SQL Server grammars retain their SELECT subset.

The UNION and set-operation tests cover typed roles, byte ranges, whole and
bytewise parsing, canonical printing, diagnostic recovery and fresh-parse
equivalence after editing.

## Parse and edit bindings

Use `Parse(sql.NewSnapshot(id, text))` for a complete core script. For streamed
core input, build an `Engine(snapshot)` and pass a source made with
`Scanner`, the same Bytescan cursor, and `Trivia()` to `Engine.Start`.
Use the same source ID and bytes in the snapshot and source. Continue
`Session.Run` on that session when an input pause ends.

For edits, call `parser.OpenEdit(initial, sql.EditBinding)` and apply
`parser.Edit` with the current opaque revision and a half-open byte range.
`EditBinding` uses the LeafKit snapshot's ID and text for the SQL builders
and the complete final source. A byte-identical edit retains the current
publication. A changed edit binds a fresh parser and publishes the new
result once parsing completes. Each previous result retains its own tree
and snapshot. Resolve spans with the matching snapshot's `Slice` or
`Lexeme.Snapshot().Raw`. Span offsets are zero-based byte offsets, including
for text containing Unicode. Node and source identities are revision-local.

A dialect can supply a `parser.EditBinding[tree.Node]` with its own grammar,
scanner, builders and trivia options. For each supplied snapshot, configure
a new engine, use the snapshot ID and bytes in its factories and source,
and return a fresh final source starting at byte zero with the grammar's
initial state. Use `parser.Configure`, the public Bytescan adapter and the
shared hooks above, keeping dialect construction in the dialect package.

## Printing, visiting and diagnostics

`Print` emits uppercase keywords, explicit aliases
and comparison operators, with normalized spacing. It joins statements
with a semicolon and space and omits the final semicolon. An empty file
prints as an empty string.
It emits ANSI doubled-quote escaping from decoded delimited values. It
rejects diagnostic and dialect-owned nodes. `PrintWith` delegates only
unknown nodes to an extension printer, which can call the shared recursive
printer. `PrintWithProjectionOnlySelect` also accepts the projection-only
form and omits FROM when the field is absent. It still rejects a recovered
FROM diagnostic. `Tables` walks the full tree and returns named FROM and
joined tables in syntax order, including those in CTE bodies, scalar
subqueries, derived SELECT bodies and dialect extensions. Each result has a name.
The visitor omits derived relations and reports syntax without resolving
aliases, expression qualifiers or catalog names.
`ExampleParse`, `TestCommonFixtures`, `TestComposition` and
`TestScriptBoundaries` verify these contracts and parse/print/parse equality.

A decoded scalar prints its shared value rather than
its dialect token spelling. `TestDecodedNumberPortablePrint` maps raw `0x10`
to the shared numeric value `16`, verifies the original snapshot range, and
requires diagnostic-free core reparsing with the same canonical tree. Raw
spelling remains available through `Lexeme.Raw` and `Lexeme.Range`.

`Parse` distinguishes operational errors from SQL
diagnostics: a non-nil Go error reports a configuration, source, limit or
construction failure. On malformed SQL, LeafKit returns a diagnostic tree.
Callers must check `Diagnostics(root)` before consuming or printing it.
A statement that cannot be recognized contributes an error child. A valid
SELECT prefix can precede an error child for unexpected input, including
a second SELECT with a missing separator. Recovery resumes after the
next semicolon token or stops at final EOF. Semicolons inside quoted
tokens and comments stay within their lexical spans. Local recovery can
also keep an error inside a typed SELECT. `Diagnostics(root)` traverses
error nodes in tree order. An edit result also exposes
`EditResult.Diagnostics()` in parser construction order.

When the initial FROM table is absent before WHERE, ORDER or final EOF,
the `missing-table` recovery leaves the boundary available to the grammar.
Its diagnostic span and found point are zero-width at the start of the
clause token or at the end of the buffer. The tree retains the projection
and can parse the following clause. `TestEditMissingTable` checks deletion
before ORDER, the partial tree and restoration across revisions.
`TestCommonFixtures` checks matched expected trees,
diagnostic byte positions, found tokens and ordered expected token kinds.
`TestRejectedSubset` checks additional rejected syntax and whole/chunked
diagnostic equality. Both drive the same parser session through every byte
boundary, including multibyte text, comments and doubled delimiters, then
finalize EOF through public source APIs. `TestScriptRecovery` and
`TestScriptEdit` verify script recovery, bytewise input and retained
revisions across PostgreSQL, MySQL and SQL Server. `TestProjectionOnlyAliasEdit`
checks that a dangling AS leaves the following statement available and that
repair matches a fresh parse in tree, spans, and diagnostics.
