# PostgreSQL SELECT parser

Import `github.com/xiam/leafkit-parsers/sql/postgresql` to parse and edit
the shared SELECT subset with PostgreSQL DISTINCT ON, LIMIT, standalone OFFSET,
bounded FETCH, and
dollar strings.

```go
package main

import (
	"fmt"
	"log"
	"os"

	leafkitparsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/sql/postgresql"
	"github.com/xiam/leafkit/tree"
)

func main() {
	file, err := os.Open("query.sql")
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()

	parser, err := postgresql.New(leafkitparsers.Config{Level: leafkitparsers.Grammar})
	if err != nil {
		log.Fatal(err)
	}

	var root tree.Node
	var hasDiagnostics bool
	for event, err := range parser.Parse(file) {
		if err != nil {
			log.Fatal(err)
		}
		switch event.Kind {
		case leafkitparsers.TreeEvent:
			root = event.Tree
		case leafkitparsers.DiagnosticEvent:
			hasDiagnostics = true
			fmt.Fprintf(os.Stderr, "diagnostic %s: %s\n", event.Diagnostic.Code, event.Diagnostic.Message)
		}
	}
	if hasDiagnostics {
		os.Exit(1)
	}
	if root != nil {
		text, err := postgresql.Print(root)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(text)
	}
}
```

`postgresql.New` provides `Tokens`, `Grammar`, and `Strict`. For in-memory
snapshots and incremental editing, call `postgresql.Parse(sql.NewSnapshot(...))`.
See the [PostgreSQL grammar porting recipe](porting-recipe.md) for the
upstream grammar path, the raw-parser oracle, and the translation decisions.
See [the runnable example](postgres_test.go) and the [package contract](contract.md)
for syntax, scanner modes, and edit binding. Run `go test ./sql/postgresql`
from the module root.

The implementation, docs, and fixtures adapt the PostgreSQL reference of
[LeafKit](https://github.com/xiam/leafkit). The edit tests adapt its quote edit fixtures.
The bytewise input driver adapts the [shared core driver](../input_test.go).
The repository's [MIT license](../../LICENSE.md) includes the identical
LeafKit copyright and permission notice and applies to this port.

Ordinary positional function calls, including nested calls such as
`SELECT f(g(x), y) FROM t`, are available as complete SELECT projections.
See the [call contract](contract.md#ordinary-projection-calls) for names,
arguments and exclusions. Dialect clauses (`dialect.prosa`) and function calls
(`function_call.prosa`) are compiled with `go generate ./sql/postgresql` (and
`go generate ./sql/...` after editing shared `../shared/count.prosa`);
applications use checked-in Go and need no Prosa installation. For the
additive mechanical PostgreSQL 18 grammar proof, see
[`prosaproof/README.md`](prosaproof/README.md).
