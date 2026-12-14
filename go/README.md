# Go tokens

Import `github.com/xiam/leafkit-parsers/go` (package `goparser`) to get every
token of a Go source file with its kind and shared class. The parser has no
Go grammar: it labels bytes and never checks that a file is valid Go.

```go
package main

import (
	"fmt"
	"log"
	"os"

	leafkitparsers "github.com/xiam/leafkit-parsers"
	goparser "github.com/xiam/leafkit-parsers/go"
)

func main() {
	file, err := os.Open("example.go")
	if err != nil {
		log.Fatal(err)
	}
	defer file.Close()

	parser, err := goparser.New(leafkitparsers.Config{Level: leafkitparsers.Tokens})
	if err != nil {
		log.Fatal(err)
	}

	for event, err := range parser.Parse(file) {
		if err != nil {
			log.Fatal(err) // a reader failure, or a token longer than the documented bound
		}
		switch event.Kind {
		case leafkitparsers.TokenEvent:
			// event.Token.Kind is "go:func", "go:identifier", "go:(" ...
			// event.Token.Class is keyword, identifier, open ...
			fmt.Println(event.Token.Kind, event.Token.Start, event.Token.End)
		case leafkitparsers.DiagnosticEvent:
			// malformed input, such as an unterminated string
			fmt.Printf("diagnostic %s: %s\n", event.Diagnostic.Code, event.Diagnostic.Message)
		}
	}
}
```

- Only the `Tokens` level exists. `New` returns `ErrUnsupportedLevel` for
  every other level.
- The tokens cover every byte, so white space and comments are tokens too.
- Malformed input is never an error. It gives tokens and lexical
  diagnostics, and the scan continues.
- No semicolon is inserted. A line break is white space.
- The parser reads from an `io.Reader` and keeps the current token, not the
  whole file.

The [contract](contract.md) lists every kind, its class, each malformed-input
case and its diagnostic code, and the size bound. The tests compare the
tokens with the standard library's `go/scanner` on this repository's Go
files and on a fixed list of standard library packages; see
`reference_test.go`.

Run the tests from the repository root with `go test ./go`, or `make check`
for every check.
