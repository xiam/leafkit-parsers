# Building language parsers

Use this guide when adding an editor-facing parser for a programming language.
It applies to open-source languages with a published grammar, a maintained
reference implementation, or both. It is a method, not an automatic importer.
Keep the first implementation bounded: name the supported production path,
the recovery boundary, the source revision and the deliberate exclusions.

## Make the edition decision first

Before reading rules, choose one target identity. Record the language edition
or standard, implementation release or commit, enabled feature flags and
scanner modes, and the exact compiler or reference executable used by the
oracle. The grammar source, handwritten parser, AST behavior and oracle must
describe that same target. For example, a Go parser must choose a Go language
version and compiler behavior; a Python parser must choose a CPython release
and PEG feature set. Do not compare a current implementation with an older
language edition and call the difference a parser bug.

If the reference and implementation disagree, keep both claims visible:
record the normative rule, the implementation's observed behavior and the
chosen LeafKit policy. Then either follow the standard and report an
implementation deviation, or follow the named implementation release and
document the compatibility choice as a bounded exclusion or extension. Pin
the oracle to that decision and add the disagreement to the acceptance matrix.

## Start with the language's authority

Choose the strongest public sources available, and record the exact release or
commit before translating anything:

1. Read the language reference and its notation. For example, the [Go
   specification's EBNF notation](https://go.dev/ref/spec#Notation) defines
   the notation used by the Go grammar.
2. Read the lexer and parser implementation. Go's standard library is a useful
   handwritten-parser example: [`go/parser`](https://go.dev/src/go/parser/parser.go)
   exposes a parser API while its implementation performs recursive descent
   over tokens rather than consuming a generated grammar.
3. For declarative grammars, inspect the real grammar and its actions. The
   [CPython PEG grammar](https://github.com/python/cpython/blob/v3.13.0/Grammar/python.gram)
   shows PEG rules, lookahead, cuts and actions in a maintained open-source
   implementation.
4. Record the project version, immutable source identifiers, license and
   redistribution terms. Separate language guarantees from behavior that is
   only an implementation choice. A parser can intentionally support a useful
   subset, but it must say so.

Do not infer a grammar from examples alone. Follow one bounded production from
its public entry point through lexer, precedence, associativity, recursion,
semantic actions and AST construction. Record whether each translation is
mechanical or a LeafKit design decision.

Declarative references can omit contextual lexing, error recovery and semantic
checks that the implementation performs outside the grammar file. Compare the
grammar with lexer/parser source and conformance tests before treating a rule
as complete.

When no generator grammar exists, walk the upstream tree by responsibility:
find the scanner or lexer, the parser entry points, the AST or syntax-node
definitions, and the parser/conformance tests. The [Go source tree](https://go.dev/src/)
places these under `src/go/scanner`, `src/go/parser`, `src/go/ast` and their
tests. CPython separates the PEG grammar and generated parser support under
`Grammar/` and `Parser/`, the AST definitions under `Parser/` and `Python/`,
and language tests under `Lib/test`; inspect the selected [CPython release
tree](https://github.com/python/cpython/tree/v3.13.0) at those paths. These
paths identify where to look; the selected release and commit remain the
provenance contract.

## Map the path to LeafKit

Start at the package boundary. Each language package should expose `New` with
the shared `leafkitparsers.Config` and document the levels it supports. Check
`go.mod` for the LeafKit and ByteScan versions before copying an API example.

At the token level, `Parser.Parse(io.Reader)` returns an `iter.Seq2[Event,
error]`. `Token.Start` and `Token.End` are zero-based, half-open byte offsets,
and tokens cover every byte read without gaps. Shared classes such as
`ClassIdentifier`, `ClassKeyword`, `ClassString`, `ClassNumber`,
`ClassComment` and `ClassSpace` let editor features work across languages.
Keep language-specific `Token.Kind` and `Diagnostic.Code` names prefixed by the
language. Lexical diagnostics are events, not sequence errors.

At the grammar level, build a LeafKit tree only after the token and recovery
contracts are explicit. Give public node roles stable names and decide which
children own delimiters, trivia, semantic actions and exact spans. Preserve
source text when an editor needs lossless behavior; use canonical values only
where the contract promises normalization. A byte range is not a character
index: UTF-8 names still advance spans by their encoded byte length.

The current PostgreSQL implementation demonstrates the boundary:
`postgresql.New` selects `Tokens`, `Grammar` or `Strict`; `postgresql.Parse`
parses a complete `sql.Snapshot`; and `postgresql.EditBinding` supplies the
engine, source and state expected by LeafKit's `parser.OpenEdit`. The
[PostgreSQL FETCH recipe](../sql/postgresql/porting-recipe.md) is a
worked example of tracing one production, mapping contextual names and
delimiters, preserving a `Fetch` role and defining recovery. It covers that
one feature; it is not a general SQL recipe.

### A concrete rule-to-API map

The following small grammar is the real bounded suffix documented in the
[PostgreSQL contract](../sql/postgresql/contract.md):

```ebnf
suffix = [LIMIT count [OFFSET offset]]
       | [OFFSET offset [ROW | ROWS]]
       | [FETCH (FIRST | NEXT) count (ROW | ROWS) ONLY] ;
```

Translate it into the pinned parser API with an explicit map. The `p.*` calls
below are schematic mapping notation, not a complete copy-paste grammar; the
local package tests are the executable examples.

- `p.Ref("suffix")` names the recursive or shared entry; `p.Seq` holds the
  ordered tokens and `p.Opt` holds each optional tail. Use `p.Many` only for a
  body that must consume input or stop, so a successful empty body cannot loop.
- `p.Choose(p.ChoiceSpec{Policy: p.First, Lookahead: 2}, ...)` records the
  alternative policy and bounded lookahead needed to distinguish a contextual
  word. Use `p.All` or `p.Longest` only when the language permits competing
  readings and the choice is tested.
- `p.Expr("expression", atom, p.Operator{Form: p.Infix, Power: 10,
  Assoc: p.Left, ...})` records binding power and associativity. Use named
  `p.Make` roles for reductions whose tree shape matters; do not hide operator
  precedence in an unrecorded callback.
- `p.Bind("count", ...)` passes a matched child to the builder, while
  `p.Make("suffix", "limit", ...)` constructs the public role. The builder
  action must state which tokens are retained, which are trivia, and which
  values are canonicalized.
- `p.Recover("suffix", body, p.Boundary{At: ..., Consume: ...})` defines the
  diagnostic slot and synchronization boundary. `p.Boundary` stops at the
  selected token or EOF; it is the grammar-level recovery contract.
- The ByteScan bridge is explicit in the local implementation:
  `adapter.New(snapshot.ID(), Scanner(cur), cur, p.Request{}, sql.Trivia())`
  connects the ByteScan scanner and cursor to LeafKit's parser source. The
  [adapter and split-input examples](../sql/script_test.go) verify that whole
  and chunked sources yield equivalent canonical results and diagnostics.

The checked LeafKit dependency's expression and recovery tests exercise these
rule forms. The local contract and tests remain authoritative for this
repository's builders and token kinds.

## Context, names and incomplete edits

Do not make every word globally reserved. A name can be ordinary in one
production and a keyword in another. Use the grammar context and scanner mode
to decide when a token starts a production. State the precedence and
associativity of operators, and test both nested and ambiguous forms. For
recursive constructs, define the termination and the node ownership before
implementing the recursive branch.

An editor parser must also define its incomplete-input behavior. Select a
stable synchronization point such as a delimiter, statement boundary or
closing token. Publish completed nodes before the error, attach a diagnostic to
the broken span, and preserve a following sentinel when recovery promises to
continue. Keep the token stream lossless even when the tree is incomplete.
Distinguish:

- lossless tokens and source ranges, which retain spelling, case, trivia and
  Unicode byte positions;
- the canonical tree or printer, which may normalize names, operators or
  whitespace only when its contract says so; and
- fresh parsing versus edit parsing, which must agree on the same source text
  unless the edit contract explicitly describes a temporary diagnostic state.

## Verification before widening scope

Write the bounded recipe and its examples first. Use a pinned upstream
parser, published corpus or reference implementation as the oracle. Verify
all of the following for the bounded path:

- accepted examples, upstream-rejected examples and intentional local
  exclusions;
- token coverage, trivia, contextual names, precedence and associativity;
- Unicode and byte ranges, empty and boundary values, and malformed edits;
- chunked or split input at every parser boundary;
- fresh parse and all-node edit/fresh parity;
- diagnostics, recovery sentinels and surviving following statements;
- canonical print/reparse behavior and any lossless-print promise;
- depth limits, hostile-input performance and resource bounds; and
- license, source revision, oracle invocation and the exact API versions.

Do not let an implementation quietly redefine the recipe: change the recipe
and its acceptance matrix first, then the code. Run the relevant package tests
and then `make check`. The PostgreSQL recipe covers bounded `FETCH` only; the
[OFFSET contract](../sql/postgresql/contract.md#syntax-and-tree) is the
separate source for standalone OFFSET behavior. Write a recipe so that a
reader can reproduce the source trace, examples, exclusions and checks from
it alone.

## Minimal token-level example

This example uses only the public parser interface and counts keyword
tokens. It deliberately does not consume a tree:

```go
import (
	"io"

	leafkitparsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/sql/postgresql"
)

func countKeywords(r io.Reader) (int, error) {
	parser, err := postgresql.New(leafkitparsers.Config{Level: leafkitparsers.Tokens})
	if err != nil {
		return 0, err
	}
	count := 0
	for event, err := range parser.Parse(r) {
		if err != nil {
			return 0, err
		}
		if event.Kind == leafkitparsers.TokenEvent && event.Token.Class == leafkitparsers.ClassKeyword {
			count++
		}
	}
	return count, nil
}
```

For a grammar snapshot, call `postgresql.Parse(sql.NewSnapshot(id, text))`,
inspect diagnostics before consuming the tree, and use
`parser.OpenEdit(initial, postgresql.EditBinding)` for an editable buffer.
`Parse` and `OpenEdit` operate on complete snapshots. They are different from
stream continuation: a chunked source uses `Engine.Start(...).Run()` and
continues the same session after an input pause, as described in the
[parse/edit contract](../sql/contract.md#parse-and-edit-bindings). Both forms
use absolute zero-based byte offsets for their current snapshot; an edit
creates a new revision with new, revision-local spans. The [verified edit
example](../sql/postgresql/edit_test.go) deletes and restores a quoted suffix
and compares the edited result with a fresh parse.
Keep the API calls tied to the module versions in `go.mod` and update this
guide when those contracts change.

## Generate Prosa grammars and mechanical proofs

The [Prosa consumer contract](../prosa-contract.md) defines the repository's
Prosa generation boundary, regeneration commands, and drift checks. Production
packages keep typed host bindings, guards, and recovery in this repository and
compile their `.prosa` sources offline into committed Go:

- Pure ByteScan `-lexical-only` rules (`markdown/rules.prosa` -> `markdown/rules_gen.go`) with zero LeafKit imports.
- Shared SQL core (`sql/core.prosa` -> `sql/core_gen.go`) and SQL dialect fragments (`sql/mysql/{name,join,limit}.prosa`, `sql/tsql/top.prosa`, `sql/postgresql/{function_call,dialect}.prosa`) sharing `sql/shared/count.prosa`.

The PostgreSQL [rootless projection-call example](../sql/postgresql/porting-recipe.md#ordinary-function-call-trace)
shows `-select FunctionCall`, a required typed name, ordered concrete scalar/call captures, finite recursive
rule registration, local keyword classification and a raw-parser exclusion matrix.

For additive mechanical grammar proofs imported directly from pinned upstream
Bison/Yacc or PEG grammars via Prosa's `yacc2prosa` and `peg2prosa` tools, see
[`sql/postgresql/prosaproof`](../sql/postgresql/prosaproof/README.md),
[`sql/mysql/prosaproof`](../sql/mysql/prosaproof/README.md), and
[`python/prosaproof`](../python/prosaproof/README.md). These proof packages
remain strictly separate from production editor parsers and claim no
incremental recovery credit.
