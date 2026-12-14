package sql_test

import (
	"fmt"
	"strings"

	leafkitparsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/sql"
)

func ExampleNew() {
	parser, err := sql.New(leafkitparsers.Config{Level: leafkitparsers.Grammar})
	if err != nil {
		panic(err)
	}
	src := strings.NewReader("SELECT id FROM users")
	for event, err := range parser.Parse(src) {
		if err != nil {
			panic(err)
		}
		if event.Kind == leafkitparsers.TreeEvent {
			text, err := sql.Print(event.Tree)
			if err != nil {
				panic(err)
			}
			fmt.Println(text)
		}
	}
	// Output:
	// SELECT id FROM users
}
