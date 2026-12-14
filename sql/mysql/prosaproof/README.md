# MySQL 8.4.0 Mechanical Grammar Proof (`sql/mysql/prosaproof`)

`sql/mysql/prosaproof` is an additive, mechanically generated MySQL 8.4.0 SQL
parser proof built from unmodified pinned upstream MySQL `8.4.0` sources via
the strictly language-neutral `github/xiam/prosa` toolchain
(`tools/prosa.sh yacc2prosa -choice-policy longest -bindings-out` and
`tools/prosa.sh generate-go -choice-policy longest`), paired with a downstream
`sql/lex.h` adapter (`tools/gen-mysql84-prosaproof`) and a proof-local ByteScan
scanner (`scanner.go`).

Existing production `sql/mysql/` editor-parser APIs (`Scanner`, `Grammar`,
`Engine`, `Parse`, `New`, `EditBinding`, `Print`) are untouched.

## Example

```go
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/xiam/leafkit-parsers/sql/mysql/prosaproof"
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

## Pinned Upstream Inputs (Never Vendored into Git)

Regeneration and opt-in upstream verification consume local unmodified copies
of MySQL `8.4.0` supplied via environment variables (`PROSA_MYSQL84_YACC` and
`PROSA_MYSQL84_LEX_H`):

| File | Upstream Source (`mysql-8.4.0`) | Pinned SHA-256 | Scale |
| --- | --- | --- | --- |
| `sql/sql_yacc.yy` | `mysql/mysql-server@mysql-8.4.0` | `09c33e9144fdd95d73f4a864a55baa1e3002ce6769ae1057cc06240ab70cee74` | `945` productions, `3,125` alternatives |
| `sql/lex.h` | `mysql/mysql-server@mysql-8.4.0` | `1114ccc9781bff96a80940090f21afa9ea690363899fea3669c51bbbcd1faa03` | `823` entries (`SG_KEYWORDS`=741, `SG_FUNCTIONS`=35, `SG_HINTABLE_KEYWORDS`=5, `SG_HINTS`=42) |

Upstream MySQL source files and full JSON conversion reports
(`mysql84_proof_report.json`) are intentionally never committed to Git.

## Scope & Limits

- **Selected statement slice (`select_manifest.json`):** 8 core SQL statement
  roots (`select_stmt`, `insert_stmt`, `update_stmt`, `delete_stmt`,
  `create_table_stmt`, `begin_stmt`, `commit`, `rollback`) compiled under
  `-choice-policy longest`, retaining `386` of `945` productions (`559`
  excluded) and `1,636` of `3,125` alternatives (`1,489` excluded).
- **Full-grammar reconciliation:** Opt-in test
  `TestPinnedMySQL84RegenerationAndFullReconciliationOptIn` verifies that full
  unmodified `sql/sql_yacc.yy` (`945` productions, `3,125` alternatives)
  converts with `compilable: true`, zero non-list direct left recursion, zero
  indirect cycles, `bool_pri` list desugaring, `simple_expr` precedence
  lowering, and the `joined_table`/`table_reference` SCC lowering, and asserts
  the selected slice's `386`/`559` production and `1,636`/`1,489` alternative
  accounting in `-report-detail full`.
- **SQL-mode lexical support (`scanner.go`):**
  - `PIPES_AS_CONCAT`: toggles `||` between `OR2_SYM` (default logical OR) and
    `OR_OR_SYM` (string concatenation).
  - `ANSI_QUOTES`: toggles `"..."` between `TEXT_STRING` (default) and
    `IDENT_QUOTED`.
  - `IGNORE_SPACE`: toggles whether `SG_FUNCTIONS` keywords (such as `COUNT`)
    require an immediately adjacent `(` (`false`, MySQL default) or permit
    intervening whitespace (`true`, matching MySQL `MY_LEX_SKIP` — comments do
    not bridge the lookahead).
  - `SG_HINTS` (`SYM_H`) entries are excluded from SQL keyword lookup while
    preserving cross-group entries (`INDEX` → `INDEX_SYM`, `MERGE` →
    `MERGE_SYM`).
  - `WITH ROLLUP` lookahead merges adjacent `WITH` + `ROLLUP` into
    `WITH_ROLLUP_SYM` (matching MySQL `sql_lex.cc`).
  - Post-dot qualified identifiers treat an unquoted word byte-adjacent to `.`
    (with no intervening whitespace or comment) as `IDENT` (e.g.
    `SELECT t.select FROM t`, `SELECT t.x'alias' FROM t`), while quoted hex
    literals (`x'...'` / `X'...'`) enforce an even number of hex digits.
- **Known divergences, step-budget envelope & non-goals:**
  - **Representative corpus, not full server parity:** The offline tests cover
    representative statements, SQL modes, JOIN nesting, and rejections across
    the 8 selected roots; they do not claim full MySQL server parser parity.
  - **Residual `unfactoredNonOpPrec` rules:** The selected 8-root full-detail
    report records `27` residual `unfactoredNonOpPrec` entries (including
    `IS`, `LIKE`, and `SET_VAR` precedence annotations on non-operator rules)
    where Bison `%prec` directives cannot be mechanically factored into a pure
    operator precedence ladder.
  - **Step-budget envelope:** `DefaultLimits()` passes `parser.Limits{}` to
    pinned LeafKit `v0.2.0`, whose default finite budget (`Steps: 10_000_000`,
    `Depth: 65_536`, `VirtualTokens: 1_024`) suffices for the offline 8-root
    corpus; callers needing custom budgets use `ParseWithLimits` /
    `ParseWithOptions`, which classify `parser.ErrLimit` into `OutcomeLimit`
    (verified at `Steps: 5`).
  - **Single-statement entry:** `MySQL84Stmt` parses one statement without
    script-level `;` splitting; empty or trivia-only input returns
    `OutcomeRejected`.
  - **Bison semantic-action checks & contextual lexer state:** Checks enforced
    only inside Bison C++ actions or MySQL's server-side lexer state (such as
    optimizer hint `/*+ ... */` sub-lexing, conditional `/*!50000 ... */`
    comments, charset introducer `_charset` resolution, and `NO_BACKSLASH_ESCAPES`)
    are outside this syntax-only proof.
  - **No incremental editor recovery:** This proof package claims no
    incremental editor recovery credit.

## Regeneration & Verification

Offline regeneration of `mysql84_proof_gen.go` from the committed `.prosa` and
`.bindings.json` files:

```sh
go generate ./sql/mysql/prosaproof
go test -race -count=1 ./sql/mysql/prosaproof
```

Full regeneration and opt-in upstream reconciliation from local pinned MySQL
`8.4.0` files:

```sh
PROSA_MYSQL84_YACC=/path/to/sql_yacc.yy \
PROSA_MYSQL84_LEX_H=/path/to/lex.h \
  sh tools/generate-mysql84-prosaproof.sh

PROSA_MYSQL84_YACC=/path/to/sql_yacc.yy \
PROSA_MYSQL84_LEX_H=/path/to/lex.h \
  go test -v -race -count=1 ./sql/mysql/prosaproof -run TestPinnedMySQL84RegenerationAndFullReconciliationOptIn
```
