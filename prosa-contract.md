# Prosa consumer contract

LeafKit-parsers owns the `.prosa` grammars, JSON host bindings and typed
Go hooks. Prosa is the generator; ByteScan supplies matching and scanning;
LeafKit supplies parsing, AST construction, traversal and edit sessions.
Applications use the committed Go sources and need no Prosa installation.

## Inputs and generated distribution

The maintained generated distribution is:

- `go/rules_gen.go` (pure ByteScan `-lexical-only` output with zero LeafKit
  imports)
- `markdown/rules_gen.go` (pure ByteScan `-lexical-only` output with zero
  LeafKit or `unicode` imports)
- `python/internal/pylex/rules_gen.go` (pure ByteScan `-lexical-only` output
  with zero LeafKit imports, shared by `python` and `python/prosaproof`)
- `sql/core_gen.go`
- `sql/lex_gen.go` (pure ByteScan `-lexical-only` output with zero LeafKit imports)
- `sql/mysql/{name,join,limit}_gen.go`
- `sql/tsql/{name,top}_gen.go`
- `sql/postgresql/{function_call,dialect}_gen.go` (plus `sql/postgresql/keywords_gen.go`
  from pinned `sql/postgresql/testdata/pg18_kwlist.h`)
- `sql/postgresql/lex_gen.go` (pure ByteScan `-lexical-only` output with zero
  LeafKit imports)
- the additive mechanical PostgreSQL 18 proof package `sql/postgresql/prosaproof`
  (`pg18_proof_gen.prosa`, `kwlist_gen.go`, `num_rules_gen.go`,
  `pg18_proof.bindings.json`, and `pg18_proof_gen.go`)
- the additive mechanical MySQL 8.4 proof package `sql/mysql/prosaproof`
  (`mysql84_proof_gen.prosa`, `lex_gen.go`, `mysql84_proof.bindings.json`, and
  `mysql84_proof_gen.go`)
- the mechanical Python 3.12.3 proof package `python/prosaproof`
  (`python_proof_gen.prosa`, `python_proof.bindings.json`, and
  `python_proof_gen.go`, also wired behind `python.New` at `Grammar`/`Strict`)

This repository's own grammars, host bindings, and generated code are
distributed under its [MIT license](LICENSE.md); the tracked PostgreSQL header
`sql/postgresql/testdata/pg18_kwlist.h` and both derived keyword tables
(`sql/postgresql/keywords_gen.go` and `sql/postgresql/prosaproof/kwlist_gen.go`)
carry the PostgreSQL license and copyright notice in
[`sql/postgresql/testdata/POSTGRESQL-LICENSE`](sql/postgresql/testdata/POSTGRESQL-LICENSE).
Each Prosa-generated Go file comes from its adjacent `.prosa` grammar (and
`.bindings.json` for parser rules), rendered by the pinned Prosa toolchain
revision `v0.2.0` (`4bb7898c6d469da894209efd3365ed9cee812e00`) configured in
`tools/prosa.sh`. For production fragments, edit the authored `.prosa` and
`.bindings.json` inputs and regenerate with `go generate`. Never hand-edit
generated Go (`*_gen.go`), generated proof `.prosa` (`*_gen.prosa`), or
converter-generated proof bindings
(`sql/postgresql/prosaproof/pg18_proof.bindings.json`,
`sql/mysql/prosaproof/mysql84_proof.bindings.json`,
`python/prosaproof/python_proof.bindings.json`); route intentional proof
grammar or binding changes through the corresponding full conversion script
(`tools/generate-{pg18,mysql84,python}-prosaproof.sh`).

`sql/shared/count.prosa` remains rootless and is imported by MySQL LIMIT, SQL Server TOP,
and PostgreSQL dialect LIMIT/FETCH.
Its Count must consume exactly one Number. The binding files give it
different builder slots and guards: MySQL permits unsigned 64-bit integers
(including zero); SQL Server TOP and PostgreSQL LIMIT/FETCH require nonnegative signed 64-bit integers (`uint63`).
`WithTies` must consume TiesKeyword on every alternative. Capture shapes,
inherited rule parameters, literal rules and lookahead are host binding data.
`requireDirectCaptures` requires every written use of Count/Offset in LIMIT,
Count/WithTies in TOP, and Table/Comparison in STRAIGHT_JOIN to be directly
captured by a matching declared field. A valid capture cannot conceal an extra
bare operand that the typed builder would discard.
Prosa owns grammar matching, imports, expression compilation, invariant checking,
and template rendering. Lexers, builders and semantic predicates remain typed
Go in the dialect packages. No local grammar compiler or linker is maintained.
`TestSharedCountMutation`, `TestRejectIncompatibleBuilderShape` and
`TestLimitCaptureCardinality` exercise this boundary through the external CLI.

## Regeneration and drift

Install Go 1.23+, Git, `flock` (`util-linux`), and configure access to the
pinned Prosa source referenced by `tools/prosa.sh`. From the module root run:

```sh
GOWORK=off go generate ./go ./markdown ./python/... ./sql/...
GOWORK=off go test -count=1 -run '^TestEngineImports$' .
GOWORK=off go test -count=1 ./sql/internal/prosacheck
GOWORK=off go test -count=1 -run '^Test(NoToolchainUnicodeTables|NoLeafKitImports|SourceHasNoInvisibleOrBidirectionalCharacters)$' ./markdown
git diff --exit-code -- \
  go/rules_gen.go \
  markdown/rules_gen.go \
  python/internal/pylex/rules_gen.go \
  python/prosaproof/python_proof_gen.go \
  sql/core_gen.go \
  sql/lex_gen.go \
  sql/mysql/name_gen.go \
  sql/mysql/join_gen.go \
  sql/mysql/limit_gen.go \
  sql/mysql/prosaproof/mysql84_proof_gen.go \
  sql/tsql/name_gen.go \
  sql/tsql/top_gen.go \
  sql/postgresql/function_call_gen.go \
  sql/postgresql/dialect_gen.go \
  sql/postgresql/keywords_gen.go \
  sql/postgresql/lex_gen.go \
  sql/postgresql/prosaproof/num_rules_gen.go \
  sql/postgresql/prosaproof/pg18_proof_gen.go \
  sql/postgresql/prosaproof/kwlist_gen.go
```

The shared core SQL fragment (`sql/core.prosa` + `sql/core.bindings.json` ->
`sql/core_gen.go`) uses `-select Core` with a capture-preserving split: every
rule declaring `->field` captures carries its concrete `slot` and `tree.Kind`
directly (zero transparent capture helpers and zero intermediate wrapper nodes),
while recovery (`recoverAt`, `script`), `p.Program` helpers (`statementEnd`,
`selectEnd`, `contextualKeyword`, `notProgram`), `p.Not`/`p.At` lookahead
guards, and `p.Expr` wiring over opaque `p.Ref` composition slots (`arithmetic`
over `p.Ref("expression")` / `prosaGroup`, and compound `where` over
`p.Ref("not")`) remain host-owned in `sql/grammar.go` (at pinned Prosa
`e06255c`, binding an opaque host `p.Ref(...)` as an `expr` atom fails
statically with `expression atom must consume at least one token`, and
replacing `p.Ref(...)` would break live SQL dialect composition slots; locked
by `TestHostOwnedExprRefBoundary`). In `sql/tsql/tsql.go`, `WITH TIES` /
`ORDER BY` token-kind validation also remains a host-owned `p.Guard`.

The dialect-root directives invoke `tools/prosa.sh generate-go -in FILE.prosa -out
FILE_gen.go -package DIALECT -bindings FILE.bindings.json -entry-rule ROOT`.
PostgreSQL selects the rootless `FunctionCall` with `-select FunctionCall`
and binds CallName plus the concrete FunctionCall/Scalar choice with required
direct captures, and selects the rootless `Dialect` fragment (`sql/postgresql/dialect.prosa` +
`sql/postgresql/dialect.bindings.json` -> `sql/postgresql/dialect_gen.go`, prefix `prosaDialect`)
covering `Between`, `DistinctOn` (`Modifiers`), `PostgresString` (`Operand`),
`FunctionProjection` (`Projection`), `DollarName` (`NameRule`), `Limit`,
`LimitCountOnly` (`NestedSuffix`), `StandaloneOffset`, and `Fetch` (`Suffix`)
while sharing `sql/shared/count.prosa`. The generated finite recursive table is registered in each
fresh PostgreSQL grammar; default opener punctuation proves progress. Its keyword
table is generated from the tracked, pinned, licensed `sql/postgresql/testdata/pg18_kwlist.h`
source, described in the [dialect contract](sql/postgresql/contract.md#ordinary-projection-calls).

Three mechanical proof packages reuse the same pinned Prosa toolchain: the two
SQL proof packages remain additive and experimental without modifying
production SQL packages, while `python/prosaproof` also backs `python.New` at
the `Grammar` and `Strict` levels (via `prosaproof.ParseSourceWithLimits`):

- **`sql/postgresql/prosaproof`** imports `pg18_proof_gen.prosa` via
  `pg18_proof_entry.prosa` (`-select PG18Stmt -choice-policy longest`) with
  bindings emitted by `yacc2prosa -bindings-out` from a neutral
  `CategoryAugmentation` JSON generated by `tools/pg18-keywords -augment`.
  `go generate ./sql/postgresql/prosaproof` regenerates `kwlist_gen.go` and
  `pg18_proof_gen.go` offline; full upstream regeneration from an external local
  copy of pinned PostgreSQL `REL_18_0` `gram.y` runs via
  `PROSA_PG18_GRAM_Y=/path/to/gram.y sh tools/generate-pg18-prosaproof.sh`.
- **`sql/mysql/prosaproof`** imports `mysql84_proof_gen.prosa` via
  `mysql84_proof_entry.prosa` (`-select MySQL84Stmt -choice-policy longest`)
  with `lex_gen.go` and bindings emitted from pinned MySQL `8.4.0` `sql/lex.h`
  and `sql/sql_yacc.yy` via `tools/gen-mysql84-prosaproof` and `yacc2prosa`.
  `go generate ./sql/mysql/prosaproof` regenerates `mysql84_proof_gen.go`
  offline; full upstream regeneration from external local copies runs via
  `PROSA_MYSQL84_YACC=/path/to/sql_yacc.yy PROSA_MYSQL84_LEX_H=/path/to/lex.h sh tools/generate-mysql84-prosaproof.sh`.
- **`python/prosaproof`** imports `python_proof_gen.prosa` via
  `python_proof_entry.prosa` (`-select PythonFile -choice-policy first`,
  `unboundedLookahead: true`) with bindings emitted by `peg2prosa -bindings-out`
  and soft keywords (`DQ_match`/`DQ_case`/`DQ_type`/`DQ_u_5f`) bound via
  `p.Word(...)` by `tools/gen-python-prosaproof`. `go generate ./python/prosaproof`
  regenerates `python_proof_gen.go` offline; full upstream regeneration from an
  external local copy of pinned CPython `v3.12.3` `Grammar/python.gram` runs via
  `PROSA_PYTHON_GRAM=/path/to/python.gram sh tools/generate-python-prosaproof.sh`.

External upstream grammar sources (`gram.y`, `sql_yacc.yy`, `lex.h`,
`python.gram`) and conversion report JSONs are never committed to Git.

`tools/prosa.sh` installs `./cmd/prosa`, `./cmd/yacc2prosa`, and
`./cmd/peg2prosa` at the pinned revision into ignored `.tools/prosa-REV/bin`
(serialized by a revision-specific `flock`, with no sibling repository or
workspace replacement; delete `.tools/` to reinstall). Normal consumer
`go build ./...` uses only `go.mod`/`go.sum` and committed Go; the clean check
executes the public parse/walk example before installing Prosa.

### Documented host-owned boundaries

Every non-test parser package builds exclusively on ByteScan and/or LeafKit
(enforced by `TestEngineImports` in `engine_guard_test.go`). Static lexical
rules and declarative grammar fragments live in `.prosa` sources; the
following boundaries remain intentionally host-owned in typed Go:

- **Dynamic or stateful lexing:** PostgreSQL `$tag$...$tag$` dollar-quoted
  strings (`sql/postgresql/lexer.go`), Markdown `untilRules` and region-mode
  tracking (`markdown/lexer.go`, `markdown/rules.go`), and Python indentation
  stack (`INDENT`/`DEDENT`), explicit/implicit line-joining, and string/f-string
  state (`python/lexer.go`, `python/prosaproof/scanner.go`).
- **LeafKit recovery and grammar-composition hooks:** recovery rules
  (`recoverAt`, `script`), `p.Program` / `p.Guard` helpers (`sql/grammar.go`,
  `sql/tsql/tsql.go`), and `p.Expr` wiring over opaque `p.Ref` dialect
  composition slots (`sql/grammar.go`, locked by `TestHostOwnedExprRefBoundary`).
- **SQL Unicode-fold keyword-continuation guards:** `KeywordsIgnoreCaseWithGuard`
  rules in `sql/lexer.go`, `sql/postgresql/lexer.go`, `sql/mysql/mysql.go`, and
  `sql/tsql/tsql.go` (intentionally preserved for Unicode simple-fold +
  continuation-guard semantics rather than Prosa's ASCII-only `ascii:"..."`
  folding).
- **Experimental SQL `prosaproof` ByteScan scanners:** mode-sensitive and
  lookahead-filtering proof scanners in `sql/postgresql/prosaproof/scanner.go`
  and `sql/mysql/prosaproof/scanner.go` (pending upstream dialect proof work
  tracked in `#47` and `#12`).

### Verification layers

Four distinct checks cover engine invariants and generation drift at different
boundaries:

1. **`TestEngineImports` (`engine_guard_test.go`)** parses all non-test Go
   imports across every discovered parser package (including
   `python/internal/pylex` and all `prosaproof` packages), fails on stdlib
   lexing/parsing imports (`regexp`, `text/scanner`, `go/scanner`, `go/parser`,
   `bufio`), and asserts that every parser package builds on `bytescan` and/or
   `leafkit`.
2. **`tools/check-prosa-clean.sh EMPTY_DIRECTORY`** extracts `HEAD` into a
   clean directory, verifies consumer builds before installing Prosa, runs
   concurrent cold-cache `go generate` across Go, Markdown, Python, and SQL
   packages (`./go`, `./markdown`, `./python/...`, `./sql/...`) with
   `GOWORK=off`, byte-compares all **19** offline-regenerated Go outputs listed
   in the `git diff --exit-code` command above (17 Prosa-emitted `*_gen.go`
   plus `sql/postgresql/keywords_gen.go` and
   `sql/postgresql/prosaproof/kwlist_gen.go`), verifies no proof report JSONs
   exist, and runs `TestEngineImports`, `./sql/internal/prosacheck`, and the
   Markdown contract guards. Upstream-derived proof artifacts that offline
   `go generate` does not rewrite (`sql/mysql/prosaproof/lex_gen.go`,
   `*_proof_gen.prosa`, and `*_proof.bindings.json`) are outside the offline
   `cmp` list; when `PROSA_MYSQL84_YACC` and `PROSA_MYSQL84_LEX_H` are set,
   `tools/check-prosa-clean.sh` also runs
   `TestPinnedMySQL84RegenerationAndFullReconciliationOptIn`
   (`sql/mysql/prosaproof/corpus_test.go`) to verify `lex_gen.go` and the MySQL
   proof bindings/grammar against pinned MySQL 8.4.0 sources, and otherwise
   notes that pinned-source verification is required separately. Use a managed
   scratch directory on shared runners.
3. **`TestGeneratedFileCurrent` (`sql/internal/prosacheck/main_test.go`)**
   independently regenerates and byte-compares all **17** Prosa-emitted Go
   outputs: `go/rules_gen.go`, `markdown/rules_gen.go`,
   `python/internal/pylex/rules_gen.go`, `python/prosaproof/python_proof_gen.go`,
   `sql/core_gen.go`, `sql/lex_gen.go`, `sql/postgresql/lex_gen.go`,
   `sql/postgresql/prosaproof/num_rules_gen.go`, all seven SQL dialect parser
   outputs (`sql/tsql/{name,top}_gen.go`, `sql/mysql/{name,join,limit}_gen.go`,
   `sql/postgresql/{function_call,dialect}_gen.go`), plus
   `sql/postgresql/prosaproof/pg18_proof_gen.go` and
   `sql/mysql/prosaproof/mysql84_proof_gen.go`, and verifies that every
   committed `*_gen.go` file in the repository is accounted for.
4. **Full upstream regeneration scripts**
   (`tools/generate-{pg18,mysql84,python}-prosaproof.sh`) additionally rebuild
   the converted `.prosa`, `.bindings.json`, `kwlist_gen.go`, and `lex_gen.go`
   artifacts from external pinned upstream grammar files.

The mutation tests change TOP's WITH TIES and STRAIGHT_JOIN's ON optionality,
update their corresponding host field contracts, then compile and execute the
public parser using Go overlays. Replacing shared Count with Number? in
`TestSharedCountMutation` fails all three consumers (MySQL, SQL Server, and
PostgreSQL) at the shared source file and physical line.
`TestRejectUncapturedFieldOperands` retains each required Count capture, adds
a bare Count in TOP, LIMIT, and PostgreSQL dialect LIMIT/FETCH, and requires a
defining-source CLI diagnostic. `make check` also exercises the existing AST
fixtures, token captures, byte spans, diagnostics, iterator conformance,
edit/fresh parity, and dialect integer boundaries.

## Application API

`mysql.Parse` and `tsql.Parse` return `tree.Node` containing a `*sql.File`;
grammar-level iterator tree events use that same public root. Prosa's private generated
rules feed the existing typed builders, so `mysql.Limit`, `mysql.StraightJoin`,
`tsql.Top`, and shared SQL nodes retain their accessors and child order.
Applications can parse and traverse committed code directly:

```go
root, err := mysql.Parse(sql.NewSnapshot("query", "SELECT id FROM users LIMIT 3"))
if err != nil { return err }
if len(sql.Diagnostics(root)) != 0 { return fmt.Errorf("invalid SQL") }
for node := range tree.Walk(root) {
    if table, ok := node.(*sql.Table); ok {
        for _, part := range table.Name().Parts() { fmt.Println(part.Value()) }
    }
}
```

This uses `fmt`, `github.com/xiam/leafkit-parsers/sql`, and
`github.com/xiam/leafkit-parsers/sql/mysql`, and `github.com/xiam/leafkit/tree`.
`Example_prosaConsumer` executes this traversal. All nodes implement LeafKit's
`tree.Node`: `Info()` supplies their envelope and `Child(i)` traverses children.
`mysql.New`/`tsql.New` expose the shared event iterator; `EditBinding` supplies
LeafKit's `parser.OpenEdit`. The dialect contracts specify scanner, recovery,
printing and edit semantics; regeneration does not widen their SQL subsets.
