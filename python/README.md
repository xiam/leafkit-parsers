# Python parser

Import `github.com/xiam/leafkit-parsers/python` to stream lossless lexical
tokens and build LeafKit grammar trees for UTF-8 Python source files.

```go
package main

import (
	"fmt"
	"log"
	"os"

	leafkitparsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/python"
)

func main() {
	file, err := os.Open("example.py")
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()

	parser, err := python.New(leafkitparsers.Config{Level: leafkitparsers.Grammar})
	if err != nil {
		log.Fatal(err)
	}

	for event, err := range parser.Parse(file) {
		if err != nil {
			log.Fatal(err)
		}
		switch event.Kind {
		case leafkitparsers.TokenEvent:
			// event.Token.Kind is "python:def", "python:identifier", "python:string" ...
			// event.Token.Class is keyword, identifier, string ...
		case leafkitparsers.TreeEvent:
			fmt.Println("root:", event.Tree.Info().Kind)
		case leafkitparsers.DiagnosticEvent:
			fmt.Printf("diagnostic %s [%d:%d]: %s\n",
				event.Diagnostic.Code, event.Diagnostic.Start, event.Diagnostic.End, event.Diagnostic.Message)
		}
	}
}
```

- `Tokens` streams lossless Python 3.14 lexical tokens and lexical diagnostics
  from any `io.Reader` with bounded memory and no Python runtime dependency.
- `Grammar` streams the same tokens and lexical diagnostics, then parses the
  module into a LeafKit `tree.Node` (`TreeEvent`) via the mechanically
  generated CPython `v3.12.3` grammar in [`python/prosaproof`](prosaproof/README.md),
  or emits a `python:syntax` diagnostic on invalid input.
- `Strict` yields the same events as `Grammar` and fails with
  `leafkitparsers.ErrNotValid` if any lexical or syntax diagnostic occurred.
- `Recognize` and unknown levels return `leafkitparsers.ErrUnsupportedLevel`.
- Static ByteScan lexical rules and Unicode identifier helpers are shared with
  `python/prosaproof` via `python/internal/pylex`.

See the [contract](contract.md) for the full token table, lexical diagnostics,
grammar levels, and limits, and [`prosaproof/README.md`](prosaproof/README.md)
for the mechanical CPython `v3.12.3` grammar proof details.

Run the tests from the repository root with `go test ./python`, or `make check`
for every check.
