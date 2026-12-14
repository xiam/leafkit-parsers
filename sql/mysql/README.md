# MySQL SELECT parser

Import `github.com/xiam/leafkit-parsers/sql/mysql` to parse SELECT queries
with backtick identifiers and ordered joins.

```go
package main

import (
	"fmt"
	"log"
	"os"

	leafkitparsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/sql/mysql"
	"github.com/xiam/leafkit/tree"
)

func main() {
	file, err := os.Open("query.sql")
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()

	parser, err := mysql.New(leafkitparsers.Config{Level: leafkitparsers.Grammar})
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
		text, err := mysql.Print(root)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(text)
	}
}
```

`mysql.New` provides `Tokens`, `Grammar`, and `Strict`. For in-memory
snapshots and incremental editing, call `mysql.Parse(sql.NewSnapshot(...))` and
check the Go error and `sql.Diagnostics(root)` before using the tree.
`mysql.Print` preserves the join instruction, and `sql.Tables` finds the
relations in syntax order. See the [runnable example](mysql_test.go) and
the [dialect contract](contract.md).

The parser and fixtures adapt the MySQL reference of [LeafKit](https://github.com/xiam/leafkit). The
tests adapt its input driver and quote edit cases.
This port uses the repository's [MIT license](../../LICENSE.md), whose
copyright and permission notice matches the LeafKit source.

## Regenerate the dialect rules

MySQL LIMIT, SQL Server TOP, and PostgreSQL dialect LIMIT/FETCH import the same
[Count node](../shared/count.prosa). After editing it, run `go generate ./sql/...`
to rebuild all three dialects.


Edit [name.prosa](name.prosa), [join.prosa](join.prosa), or [limit.prosa](limit.prosa).
Run `go generate ./sql/...` from the module root to regenerate the SQL core and
dialects. Run `go test ./sql/internal/prosacheck ./sql/mysql ./sql/tsql ./sql/postgresql` to
check the generated files, compile temporary grammar edits, and test the parsers.

See the [consumer contract](../../prosa-contract.md) for pinned CLI installation
and clean regeneration. Applications need only the committed Go.
