# SQL Server SELECT parser

Import `github.com/xiam/leafkit-parsers/sql/tsql` to parse SELECT queries
with TOP and bracket identifiers using the shared SQL tree.

```go
package main

import (
	"fmt"
	"log"
	"os"

	leafkitparsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/sql/tsql"
	"github.com/xiam/leafkit/tree"
)

func main() {
	file, err := os.Open("query.sql")
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()

	parser, err := tsql.New(leafkitparsers.Config{Level: leafkitparsers.Grammar})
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
		text, err := tsql.Print(root)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(text)
	}
}
```

`tsql.New` provides `Tokens`, `Grammar`, and `Strict`. For in-memory snapshots
and incremental editing, call `tsql.Parse(sql.NewSnapshot(...))` and check
`sql.Diagnostics(root)`.

The [runnable example](tsql_test.go) shows the public imports and shared
table visitor. For editing, pass `tsql.EditBinding` to `parser.OpenEdit`.
See the [contract](contract.md) for accepted syntax, scanner settings,
diagnostics, and revision behavior. Run the examples and fixtures from the
module root with `go test ./sql/tsql`.

## Regenerate the TOP clause

MySQL LIMIT, SQL Server TOP, and PostgreSQL dialect LIMIT/FETCH import the same
[Count node](../shared/count.prosa). After editing it, run `go generate ./sql/...`
to rebuild all three dialects.


Edit [top.prosa](top.prosa) and run `go generate ./sql/tsql` from the module
root. Commit the definition and generated Go together. The pinned Prosa CLI and its dependencies are installed by the generation wrapper.
Check freshness and run the dialect, edit and
regeneration tests with `go test ./sql/tsql ./sql/internal/prosacheck`.

The fragment describes the syntax of the clause. Its [binding contract](contract.md#prosa-fragment)
explains how a node uses an existing token kind and where the semantic guards run.

This package and its [dialect fixtures](testdata/dialect.json) adapt the SQL
Server reference of [LeafKit](https://github.com/xiam/leafkit). The edit tests adapt its quote recovery
fixtures
and use the shared package's approach to bytewise test input. The repository's
[MIT license](../../LICENSE.md) carries the same copyright and permission
notice as the reference and applies to this port.

See the [consumer contract](../../prosa-contract.md) for pinned CLI installation
and clean regeneration. Applications need only the committed Go.
