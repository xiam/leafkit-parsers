package tsql_test

import (
	"fmt"
	"strings"

	leafkitparsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/sql/tsql"
)

func ExampleNew() {
	parser, err := tsql.New(leafkitparsers.Config{Level: leafkitparsers.Grammar})
	if err != nil {
		panic(err)
	}
	src := strings.NewReader("SELECT TOP (2) [id] FROM [users]")
	for event, err := range parser.Parse(src) {
		if err != nil {
			panic(err)
		}
		if event.Kind == leafkitparsers.TreeEvent {
			text, err := tsql.Print(event.Tree)
			if err != nil {
				panic(err)
			}
			fmt.Println(text)
		}
	}
	// Output:
	// SELECT TOP (2) "id" FROM "users"
}
