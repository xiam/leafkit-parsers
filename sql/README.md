# Shared SQL SELECT parser

Import `github.com/xiam/leafkit-parsers/sql` to parse a script of SELECT statements,
print it, and find its table references with public LeafKit APIs.

```go
package main

import (
	"fmt"
	"log"
	"os"

	leafkitparsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit/tree"
)

func main() {
	file, err := os.Open("query.sql")
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()

	parser, err := sql.New(leafkitparsers.Config{Level: leafkitparsers.Grammar})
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
		text, err := sql.Print(root)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(text)
	}
}
```

`sql.New` provides `Tokens`, `Grammar`, and `Strict`. For in-memory snapshots
and incremental editing, call `sql.Parse(sql.NewSnapshot("script-1", "..."))`
and check `sql.Diagnostics(root)`.

See [the runnable example](core_test.go) for table traversal and
[the contract](contract.md) for the supported syntax, editing and dialect
hooks. The [common corpus](testdata/common.json) pairs queries with
handwritten trees, diagnostics and printed output. Run it with
`go test ./sql`.

The code, prose and corpus are adapted from the shared SQL reference tests
of [LeafKit](https://github.com/xiam/leafkit), with its fixture helper and its edit and quote fixtures.
The repository's [MIT license](../LICENSE.md) includes the identical LeafKit
copyright and permission notice and applies to this port.
