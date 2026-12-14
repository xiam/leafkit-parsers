# PostgreSQL grammar porting recipe: bounded FETCH

This worked example translates one PostgreSQL grammar path into the
editor-facing parser. It is limited to `FETCH FIRST|NEXT n ROW|ROWS ONLY`
after a FROM-bearing top-level SELECT. Projection-only SELECT remains
suffix-free, although PostgreSQL accepts that spelling; it is a deliberate
local exclusion. Nested SELECTs, `WITH TIES`, expressions, OFFSET combinations,
other dialects, importers and the engine are outside this recipe.

## Two-layer PostgreSQL workflow: editor fragments vs. mechanical proof

This repository maintains two complementary PostgreSQL 18 grammar layers over
the same pinned `REL_18_0` sources (`gram.y` and `testdata/pg18_kwlist.h`,
extracted by the single SHA-256-verified generator `tools/pg18-keywords`):

1. **Bounded editor-facing parser (`sql/postgresql/`):** hand-authored,
   rootless Prosa fragments and typed LeafKit builders (documented by the
   worked examples below) that own public AST structs, exact trivia-trimmed
   spans, canonical printing, and verified incremental edit recovery.
2. **Additive mechanical proof ([`prosaproof/README.md`](prosaproof/README.md)):**
   full unpruned `REL_18_0` `stmtmulti` conversion via the neutral Prosa
   `yacc2prosa -augment -bindings-out` pipeline (`tools/generate-pg18-prosaproof.sh`).
   Against `rawprobe`, its oracle tests provide syntax, normalized CST grouping,
   and selected UTF-8 start-offset evidence across the covered cases, subject to
   the documented proof boundaries and known divergences in
   [`prosaproof/README.md#scope--limits`](prosaproof/README.md#scope--limits)
   (such as Bison action-only rejections and `unfactoredNonOpPrec` cases like
   `SELECT sum(x) OVER (partition) FROM t`, where PostgreSQL rejects with
   SQLSTATE `42601`). It leaves `sql/postgresql/` APIs untouched and claims no
   incremental editor-recovery credit.

## Reusable ordered procedure

Apply these steps to a bounded grammar path. Record the result for each step
before moving to the next one.

1. Locate the actual upstream attachment path from the named start production
   to its parent and leaf productions. Record the source revision, file and
   line anchors, and the token classes offered at each boundary.
2. Classify every alternative and its ordering. Record precedence, associativity,
   recursion, lookahead, delimiters and semantic actions. Mark each mapping as
   mechanical or as a local design decision.
3. Map the path into the editor grammar. Choose public roles, child ownership,
   clause ownership and exact byte spans. Decide which syntax is skipped,
   retained or normalized, and why the choice is stable for edits.
4. Define malformed-input recovery before writing the implementation. State
   which completed nodes remain published, where diagnostics attach, and which
   following sentinel or statement must remain visible.
5. Build an oracle matrix containing accepted inputs, PostgreSQL-accepted local
   exclusions, malformed inputs and boundary values. Compare raw tree roles and
   spans without copying upstream structure that the editor needs to retain.
6. Verify fresh parsing, every input split used by the package, canonical
   print/reparse, bytewise case and trivia, edit deletion and repair, node
   ranges, diagnostics and surviving following input.
7. Document the pinned source, oracle invocation, exclusions, public API
   roles, recovery behavior and all mechanical-versus-design decisions.

## Pinned source and oracle

The upstream source is PostgreSQL `REL_18_0` from the official
[`postgresql-18.0.tar.bz2` source archive](https://ftp.postgresql.org/pub/source/v18.0/postgresql-18.0.tar.bz2)
and the matching [REL_18_0 grammar](https://github.com/postgres/postgres/blob/REL_18_0/src/backend/parser/gram.y).

| Artifact | SHA-256 |
| --- | --- |
| `postgresql-18.0.tar.bz2` | `0d5b903b1e5fe361bca7aa9507519933773eb34266b1357c4e7780fdee6d6078` |
| `src/backend/parser/gram.y` | `7e548b673a1e03eb3a56c5eb9ad92d8e11095fac76e14cb258ca851f58274724` |

The release tag resolves to PostgreSQL commit
`3d6a828938a5fa0444275d3d2f67b64ec3199eb7`.

The raw oracle is the backend executable built from that source with the
`--raw-probe` entry point in [`rawprobe/`](rawprobe/README.md). Verify the
source digests before use. The digest of the built executable depends on the
toolchain, so compare source digests and probe output:

```sh
sha256sum postgresql-18.0.tar.bz2
sha256sum postgresql-18.0/src/backend/parser/gram.y
sha256sum postgresql-18.0/src/backend/postgres
file postgresql-18.0/src/backend/postgres
postgresql-18.0/src/backend/postgres --raw-probe \
  'SELECT id FROM users FETCH FIRST 2 ROWS ONLY'
```

The repeatable invocation emits the raw parse tree and does not execute a
database:

```sh
./postgresql-18.0/src/backend/postgres --raw-probe "$sql"
```

The probe entry point and its build steps are in
[`rawprobe/`](rawprobe/README.md). Obtain the archive, apply that entry
point to a pristine `REL_18_0` tree and build `src/backend/postgres`.

A known-good toolchain is GCC 13.3.0, Bison 3.8.2, Flex 2.6.4 and GNU M4
1.4.19 with `LC_ALL=C`, and Go 1.23.12 for this parser. The probe uses UTF-8
client and database encodings, no database cluster and no SQL execution.
Configure and build PostgreSQL with:

```sh
./configure --without-icu --without-readline --without-zlib --without-llvm
make -j4 -C src/backend generated-headers
make -j4 -C src/port libpgport_srv.a
make -j4 -C src/common libpgcommon_srv.a
make -j4 -C src/backend
```

The raw-probe entry point is the small `src/backend/main/main.c` injection
in [`rawprobe/`](rawprobe/README.md): it sets UTF-8 encodings and PostgreSQL string
modes, calls `raw_parser(sql, RAW_PARSE_DEFAULT)`, serializes with
`nodeToStringWithLocations`, and prints SQLSTATE/cursor/message on parser
error. It uses no catalog, parse analysis, cluster or execution.

## Trace and translation

Start at the `select_no_parens` alternatives in `REL_18_0` `gram.y:12843-12900`.
The alternatives attach `select_clause`, optional sort/locking and
`select_limit` to `SelectStmt` through `insertSelectOptions`; this parser
uses the existing top-level suffix attachment only. Continue at
`select_limit` `gram.y:13261-13290`, then the `limit_clause` alternatives at
`gram.y:13297-13374`. The bounded source production is
`FETCH first_or_next select_fetch_first_value row_or_rows ONLY` at
`gram.y:13326-13337`. Its action assigns `$3` to `limitCount` and records
`LIMIT_OPTION_COUNT`; FIRST/NEXT is not retained in the PostgreSQL raw tree.
The source comment explains the `ONLY` lookahead: because ONLY is fully
reserved, PostgreSQL defers the ROW versus ROWS reduction until ONLY is seen.
No precedence, associativity or recursion is needed for this bounded
alternative. The surrounding `select_limit` alternatives do support OFFSET,
but combined FETCH/OFFSET is excluded locally. The raw action assigns the
count to `SelectStmt.limitCount` and records `LIMIT_OPTION_COUNT` in
`SelectStmt.limitOption`; `FIRST` and `NEXT` are syntax choices and are not
retained in the PostgreSQL raw tree.
The source keyword table at `src/include/parser/kwlist.h:174,177,292,319,393-394`
classifies FETCH and ONLY as reserved, FIRST/NEXT/ROWS as unreserved, and ROW
as a column-name keyword. LeafKit intentionally uses contextual matching for
all five words because its scanner preserves identifier spelling and scope.

## Oracle matrix

The table compares the raw-probe executable with this parser. `raw accepted` means the raw tree contained `limitCount` and
`limitOption=LIMIT_OPTION_COUNT`; `raw syntax error` means the oracle rejected
the input before a raw tree. `local exclusion` is a deliberate bounded-parser
rejection of PostgreSQL-accepted syntax, not an oracle mismatch.

| Input shape | Raw oracle | Local result | Classification |
| --- | --- | --- | --- |
| `FETCH FIRST 2 ROWS ONLY` | accepted; count 2, count option | accepted; `Option=first`, `Count=2` | supported |
| `FETCH NEXT 2 ROW ONLY` | accepted; count 2, count option | accepted; `Option=next`, `Count=2` | supported |
| `FETCH FIRST ROW ONLY` | accepted; implicit `limitCount=1`, `limitOption=LIMIT_OPTION_COUNT` (raw enum value `0`) | rejected; no implicit count rule | PostgreSQL-accepted local exclusion |
| `FETCH FIRST (1+1) ROW ONLY` | accepted; expression `limitCount=(1+1)`, `limitOption=LIMIT_OPTION_COUNT` (raw enum value `0`) | rejected; parenthesized expressions are outside the local value grammar | PostgreSQL-accepted local exclusion |
| `FETCH FIRST 9223372036854775808 ROW ONLY` | accepted; count constant | rejected by uint63 guard | PostgreSQL-accepted local exclusion |
| `FETCH FIRST -1 ROW ONLY` | accepted; signed constant | rejected by unsigned guard | PostgreSQL-accepted local exclusion |
| `FETCH FIRST 1.5 ROW ONLY` | accepted; float constant | rejected by integer guard | PostgreSQL-accepted local exclusion |
| `FETCH FIRST 1+1 ROW ONLY` | syntax error at `+` | rejected | raw syntax error |
| `FETCH ROW ONLY` | syntax error | rejected | raw syntax error |
| `FETCH FIRST 1 ROW ONLY OFFSET 2` | accepted; count 1, count option | rejected | PostgreSQL-accepted local exclusion |
| `LIMIT 2 FETCH FIRST 1 ROW ONLY` | syntax error | rejected | raw syntax error |
| `FETCH FIRST 1 ROW ONLY FETCH NEXT 2 ROWS ONLY` | syntax error | rejected | raw syntax error |
| `ORDER BY id FETCH FIRST 1 ROW WITH TIES` | accepted; `LIMIT_OPTION_WITH_TIES` | rejected | PostgreSQL-accepted feature excluded locally |
| `SELECT 1 FETCH FIRST 1 ROW ONLY` | accepted | rejected | PostgreSQL-accepted projection-only exclusion |

The value trace is `select_fetch_first_value` at `gram.y:13413-13419`: `c_expr`
or a signed `I_or_F_const`; `I_or_F_const` is `Iconst|FCONST` at
`gram.y:13421-13424`. `first_or_next` is `FIRST_P|NEXT` at
`gram.y:13431-13433`, and `row_or_rows` is `ROW|ROWS` at `gram.y:13427-13429`.
This parser intentionally narrows the value to an unsigned decimal
integer within bigint and excludes expressions, signs, fractions, implicit
count and WITH TIES. The matrix labels raw syntax errors separately from these
PostgreSQL-accepted local exclusions.

| Upstream decision | LeafKit decision | Decision type |
| --- | --- | --- |
| `FETCH` begins `select_limit` | contextual word in the PostgreSQL suffix slot | mechanical placement, local token policy |
| `FIRST` or `NEXT` chooses `first_or_next` | contextual `sql:name` child named `option` | local editor design; shared fallback tradeoff |
| unsigned decimal value | guarded `NumberKind` child named `count`, bounded to uint63 | mechanical bound, local public role |
| `ROW` or `ROWS` chooses `row_or_rows` | contextual word, skipped from the tree | mechanical syntax choice |
| `ONLY` closes the production | contextual word, skipped from the tree | mechanical syntax choice |

ByteScan lexes these words as ordinary bare-name tokens. Contextual grammar
rules assign keyword meaning only in this suffix position, so names `fetch`,
`first`, `next`, `row`, `rows` and `only` remain identifiers elsewhere. The
`Fetch` node starts at the first byte of `FETCH`; `Option()` and `Count()` keep
their exact child byte ranges. Recovery keeps later script statements visible
when the clause is malformed.

The raw parser's `limitOption=LIMIT_OPTION_COUNT` is the count/`ONLY` semantic
for this non-`WITH TIES` form. It does not supply a `FIRST`/`NEXT` child. LeafKit
retains `Option()` because an editor must preserve the local clause role and
range while users inspect or repair spelling. The printer emits canonical
`FETCH FIRST|NEXT ... ROWS ONLY`; print/reparse tests assert that this retained
role remains structurally stable while the raw oracle treats FIRST and NEXT as
equivalent count options.

## Worked example

```sql
SELECT id FROM users FETCH NEXT 0002 ROW ONLY
```

The parser produces a `postgres:fetch` suffix with `Option()` equal to `next`
and `Count()` equal to `0002`. Its clause range begins at `FETCH`, and the
count range begins at the first `0`. Canonical printing produces
`SELECT id FROM users FETCH NEXT 0002 ROWS ONLY`; parsing that output produces
the same canonical tree. The raw oracle reports `limitCount=2` and
`limitOption=LIMIT_OPTION_COUNT`, but not `NEXT`, which is why the local option
child is an editor contract rather than an upstream-tree copy.

## Ordinary function-call trace

The projection-call pass uses the same REL_18_0 source, digests, raw probe,
UTF-8 encoding and standard string settings described above. Trace
`stmt -> SelectStmt -> select_no_parens -> simple_select -> target_list ->
target_el -> a_expr -> c_expr -> func_expr -> func_application` in
[`gram.y`](https://github.com/postgres/postgres/blob/REL_18_0/src/backend/parser/gram.y).
`func_application` at line 15658 has the empty-call and positional-list
alternatives. `func_arg_list` at line 16705 constructs `list_make1` then
`lappend`, preserving argument order; `func_arg_expr` admits broader `a_expr`
and named argument alternatives. `scan.l`'s identifier rule (line 335) checks
`kwlist.h` before returning IDENT, and folds unquoted spelling. The source
keyword list and digest are declared in the [contract](contract.md#ordinary-projection-calls).

The rootless Prosa sequence maps call name, parentheses and comma order
mechanically, capturing each scalar argument once. Two-token host lookahead
separates a call from a scalar name. The host design narrows `func_name` to
ASCII unqualified IDENT and arguments to either the existing scalar operand or another ordinary
FunctionCall. It adds only a whole-projection arm. Keyword classes, qualified/quoted
names, richer expressions, named args, aggregates, windows and casts are local
exclusions. Prosa emits consuming recursive references as a finite host rule
table for this bounded editor-AST fragment; full mechanical `gram.y`
conversion lives separately in [`prosaproof/`](prosaproof/README.md).

Upstream `FuncCall.funcname` and `args` correspond to the local typed Name and
Arguments. For `SELECT f(x, 2) FROM t`, the raw call starts at byte 7; its
ColumnRef x starts at 9 and its A_Const 2 at 12. The local AST preserves that
order and exact lexeme ranges, and additionally retains the closing delimiter
through the call's full span. Raw PostgreSQL does not provide a complete call
end range. The local statement recovery policy and repaired-source behavior are
specified and tested in the contract.

Replay these representative queries through `postgres --raw-probe QUERY`
after building and verifying the oracle above. They describe raw syntax;
no function existence or type checking is performed.

| Queries | Raw parser | Local policy |
| --- | --- | --- |
| `SELECT f()`; `SELECT f(x, 2) FROM t`; `SELECT f(t.x, 'a', $$λ$$)`; `SELECT f$tail(x)`; `SELECT (SELECT f())` | FuncCall, ordered args | Supported |
| `SELECT coalesce(a,b)` | CoalesceExpr | Excluded special keyword form |
| `SELECT nullif(a,b)` | A_Expr NULLIF | Excluded special keyword form |
| `SELECT greatest(a,b)` | MinMaxExpr | Excluded special keyword form |
| `SELECT left(x,1)`; `SELECT abort()` | FuncCall | Excluded keyword names |
| `SELECT s.f(x)`; `SELECT "f"(x)` | FuncCall | Excluded call-name forms |
| `SELECT f(x => 1)` | FuncCall with NamedArgExpr | Excluded named args |
| `SELECT f(g(x))`; `SELECT f(g, g())`; `SELECT f(g(x), y)` | Nested FuncCall with concrete call/scalar args | Supported nested calls |
| `SELECT f(x+1)` | FuncCall with arithmetic arg | Excluded arithmetic arg |
| `SELECT f(*)`; `SELECT f(x) OVER ()` | Aggregate/star or window decoration | Excluded decorations |
| `SELECT f(,)`; `SELECT f(x,)`; `SELECT f(x` | Syntax error | Rejected |
| `SELECT f(ALL)`; `SELECT f(NOT)`; `SELECT f(x, VARIADIC) FROM t` | SQLSTATE 42601: incomplete keyword form | Accepted inherited identifier arguments; intentional local over-acceptance |
| `SELECT f("ALL")`; `SELECT f(t.variadic)` | FuncCall with ColumnRef arguments | Supported quoted/qualified scalar controls |

`TestFunctionCalls`, `TestFunctionCallExclusions` and
`TestFunctionCallEditRepair` and `TestFunctionKeywordArguments` exercise the local boundary in both SELECT forms,
non-projection positions, chunked input and malformed edits. Execution evidence
belongs in the delivery MR and coverage coordinator, rather than copied raw
parse-tree transcripts in Git. Arithmetic argument expressions remain outside
the bounded editor call slice until explicit precedence and AST ownership rules
are scoped for widening the scalar/call argument arm.


### Consuming nested-call mapping

The selected rootless node now captures `(FunctionCall | Scalar)->arguments`
and repeats the comma-delimited capture. The allowed-identity set preserves the
matched concrete child; it does not turn a call into a Scalar or add a grouping
node. Raw PostgreSQL likewise nests `FuncCall` values directly in its ordered
`args` list. `f(g, g())` distinguishes a ColumnRef g from a FuncCall g, while
`f(g(x), y)` preserves the inner call followed by ColumnRef y. Name and argument
locations remain byte offsets; the consumer adds closing-delimiter syntax
ranges and strips only the call's leading trivia from that range.

Prosa's progress proof treats opaque host expressions conservatively. The
consumer therefore leaves the opener on the default text matcher; overriding it
with `sql.Skip(sql.Symbol("("))` would remove the proven progress before the
recursive edge. The SQL scanner's namespaced punctuation kinds are compatible
with `p.Word`, and its adapter skips whitespace/comments. Tests exercise both
trivia immediately before the opener and before an inner call. Generated
registration runs once on each fresh SQL rule map; it installs finite named
rules and refuses collisions. No generator or engine changes belong to this
consumer pass.

Replay `SELECT f(g, g())`, `SELECT f(g(x), y)`,
`SELECT f( g( h(t.x), 2 ), y) AS result FROM t`, and calls with comments around
their openers through the pinned raw probe above. Named/qualified/quoted call
names, arithmetic/grouped arguments, and non-projection call positions retain
their previous local exclusions even when PostgreSQL accepts them. The existing
bare-keyword scalar divergence is also inherited inside nested calls. Malformed
nested delimiters diagnose the first statement without swallowing its following
sentinel; repaired versus fresh trees and diagnostic/range data agree. Parser
resource exhaustion is a controlled `ErrLimit`, not syntax acceptance or a
partially published tree. The dialect contract distinguishes default resource
budgets from the explicit low-depth test fixture.
