# PostgreSQL 18 Mechanical Prosa Parser Proof (`sql/postgresql/prosaproof`)

`prosaproof` is an additive proof package demonstrating end-to-end mechanical
conversion of pinned PostgreSQL `REL_18_0` `gram.y` (`sha256:7e548b673a1e03eb3a56c5eb9ad92d8e11095fac76e14cb258ca851f58274724`)
and checked-in `sql/postgresql/testdata/pg18_kwlist.h` (`sha256:fdcdf3694513cba63b4016f63032472b686e381bb35f17c5d645bc2f6f1dac16`)
into a working ByteScan + LeafKit Go parser via the pinned `github/xiam/prosa`
toolchain (`yacc2prosa -augment -bindings-out` + `prosa generate-go -choice-policy longest`,
pinned at `2a50867e0cd2d25de7febfad2220b5b1e7aef3f0`).

Existing `sql/postgresql` `Scanner`, `ScannerWithStrings`, `Parse`, and editor
recovery APIs are untouched.

## Example

```go
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/xiam/leafkit-parsers/sql/postgresql/prosaproof"
)

func main() {
	src, err := os.ReadFile("query.sql")
	if err != nil {
		log.Fatal(err)
	}

	res := prosaproof.Parse(string(src))
	if res.Outcome != prosaproof.OutcomeAccepted {
		log.Fatalf("parse %s: %v", res.Outcome, res.Err)
	}
	fmt.Println(res.Root.Info().Kind, res.ConsumedBytes)
}
```

## Scope & Limits

- **Full unpruned `stmtmulti` root (`select_manifest.json`):** zero rule or
  alternative exclusions. Full-report opt-in verification (`yacc2prosa
  -report-detail full`, checked in `TestRegenerationDeterministicOptIn`)
  reconciles 100% of upstream PostgreSQL 18.0 productions (`727` retained + `6`
  unreachable PL/pgSQL `parse_toplevel` entry-mode productions = `733`) and
  alternatives (`3,420` retained + `14` unreachable = `3,434`) with 1-based
  `gram.y` line anchors, zero remaining direct non-list or indirect left
  recursion, `postgres-kwlist` augmentation provenance, and `compilable: true`.
- **Proof-local scanner (`scanner.go`):** uses ByteScan (`v0.7.0`) and the
  pinned `pg18_kwlist.h` table (`kwlist_gen.go`) with ASCII-only keyword case
  folding (`kwlookup.c:65`) plus the 5-token `*_LA` significant-token lookahead
  contract (`FORMAT_LA`, `NOT_LA`, `NULLS_LA`, `WITHOUT_LA`, `WITH_LA`, matching
  `src/backend/parser/parser.c:194-250` across intervening trivia). Supports:
  - ordinary `'...'`, `E'...'` (with decoded UTF-8/NUL/surrogate validation),
    `U&'...'` / `U&"..."` (with optional validated `UESCAPE`), `B'...'`, and
    `X'...'` literals;
  - dollar-quoted string literals (`$$...$$`, `$tag$...$tag$`) with verbatim
    bodies, nested distinct tags, and exact-offset embedded-NUL rejection;
  - ANSI newline-continued string literals (`scan.l:206-214`: `newline = [\n\r]`,
    `horiz_space = [ \t\f\v]`, `--` line comments only; `/* ... */` block
    comments on either side of the newline and dollar-quoted continuations are
    rejected);
  - PostgreSQL `scan.l` operator runs, numeric/parameter boundaries, and valid
    3-byte UTF-8 `U+FFFD` (`\xef\xbf\xbd`) in unquoted identifiers and
    dollar-quote tags.
- **Documented encoding-layer divergence:** ill-formed 1-byte UTF-8 bytes (such
  as `\xff`) are rejected as `UNKNOWN_TOKEN` by the proof scanner (mirroring
  PostgreSQL's client-encoding validator), whereas invoking `raw_parser`
  directly via `rawprobe` accepts `SELECT \xff` and `SELECT a\xffb` as unquoted
  identifiers at byte 7.
- **Empty scripts & strict acceptance:** empty, trivia-only, and semicolon-only
  scripts (`""`, `"   "`, `";"`, `";;"`) are accepted as empty `stmtmulti`
  parses matching `rawprobe`. Non-empty scripts are accepted only on complete
  consumption of all significant tokens with zero diagnostics and zero recovery
  nodes.
- **Step-budget / `ErrLimit` envelope:** `Parse` uses `DefaultLimits()` (10M
  LeafKit steps), which accepts all 95/95 shared oracle corpus cases, all 27
  tested single-statement PostgreSQL 18 categories, and simple multi-statement
  scripts (`SELECT 1; SELECT 2;`) with zero `ErrLimit`. Step cost grows linearly
  with statement count and super-linearly with expression size and nesting
  within a single statement, so budget pressure is driven primarily by
  expression size/nesting rather than statement count alone: even a moderately
  sized single-statement expression (for example,
  `SELECT (a + b) * (a + b) * (a + b) * (a + b) * 1`) or two back-to-back
  expression statements (`SELECT a FROM t WHERE (a + b) * (c - d) > 10; SELECT a FROM t WHERE (a + b) * (c - d) > 10;`)
  hits `DefaultLimits()` and cleanly reports `OutcomeLimit` (`parser.ErrLimit`).
  Callers can raise the cap via `ParseWithLimits` (for example,
  `p.Limits{Steps: 20_000_000}` for the single-statement expression and
  `p.Limits{Steps: 50_000_000}` for the two-statement expression script), both
  of which parse cleanly matching `rawprobe`.
- **Remaining `unfactoredNonOpPrec` sites (8 sites across 5 rules):**
  `SelectStmt` (`gram.y:12823,12824`, `%prec UMINUS`), `c_expr` (`15557`,
  `%prec UMINUS`), `opt_existing_window_name` (`16446`, `%prec Op`),
  `json_predicate_type_constraint` (`17135`, `%prec UNBOUNDED`), and
  `json_key_uniqueness_constraint_opt` (`17149,17151,17152`, `%prec UNBOUNDED`).
  All 5 rules are probed side-by-side against `rawprobe` in
  `TestUnfactoredNonOpPrecProbes`. One concrete divergence is documented and
  tested: under `opt_existing_window_name` (`gram.y:16446`), Bison's `%prec Op`
  precludes bare `PARTITION`/`RANGE`/`ROWS`/`GROUPS` as an existing window name
  (`SELECT sum(x) OVER (partition) FROM t` returns `42601` in `rawprobe`),
  whereas the unfactored PEG rule accepts them as `ColId`; valid window clauses
  such as `OVER (PARTITION BY ...)` match `rawprobe` via longest-match.
- **C-action-only checks (`gram.y` semantic actions not reproduced):** the
  mechanical PEG converts only the BNF productions and does not execute C
  semantic-action `ereport(ERROR)` checks (84 sites in pinned `REL_18_0`
  `gram.y`). Accordingly, `OutcomeAccepted` means *grammar-valid*, not
  *`raw_parser`-accepted*, for inputs rejected only inside C actions (tracked
  as `OutcomeActionOnly` in the oracle corpus and locked against `rawprobe` in
  `TestCActionOnlyDivergenceProbes`). Concrete `rawprobe`-verified examples
  where `Parse` returns `OutcomeAccepted` while PostgreSQL 18.0 `raw_parser`
  rejects with SQLSTATE `42601` include:
  - `(SELECT 1 ORDER BY 1) ORDER BY 1` (`multiple ORDER BY clauses not allowed`)
  - `(SELECT 1 LIMIT 1) LIMIT 1` (`multiple LIMIT clauses not allowed`)
  - `SELECT * FROM t LIMIT 1, 2` (`LIMIT #,# syntax is not supported`)
  - `SELECT a FROM t FETCH FIRST 2 ROWS WITH TIES` (`WITH TIES cannot be specified without ORDER BY clause`)
  - `SELECT (1,2,3) OVERLAPS (1,2)` (`wrong number of parameters on left side of OVERLAPS expression`)
- **No editor recovery credit:** this proof provides mechanical syntax, CST
  grouping, and UTF-8 byte-range evidence only; it does not implement or claim
  verified incremental editor recovery.

## Regeneration & Verification

Offline regeneration of `kwlist_gen.go` and `pg18_proof_gen.go` from the
committed `.prosa`, `.bindings.json`, and `pg18_kwlist.h` (requires the
preinstalled pinned tool cache and cached Go module dependencies):

```sh
GOWORK=off go generate ./sql/postgresql/prosaproof
```

Full end-to-end regeneration from an unmodified local copy of pinned
PostgreSQL `REL_18_0` `src/backend/parser/gram.y` (never vendored into Git):

```sh
PROSA_PG18_GRAM_Y=/path/to/gram.y sh tools/generate-pg18-prosaproof.sh
```

Run tests (including all 95/95 shared corpus cases, 27 full-`stmtmulti`
categories, lexical suites, and `unfactoredNonOpPrec` probes):

```sh
go test -v -race -count=1 ./sql/postgresql/prosaproof
```

Run side-by-side against pinned PostgreSQL 18.0 `rawprobe` and verify
end-to-end regeneration determinism:

```sh
PROSA_PG18_RAWPROBE=/path/to/postgres \
PROSA_PG18_GRAM_Y=/path/to/gram.y \
  go test -v -race -count=1 ./sql/postgresql/prosaproof
```
