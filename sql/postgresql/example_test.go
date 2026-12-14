package postgresql_test

import (
	"fmt"
	"strings"

	leafkitparsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/sql/postgresql"
)

func ExampleNew() {
	parser, err := postgresql.New(leafkitparsers.Config{Level: leafkitparsers.Grammar})
	if err != nil {
		panic(err)
	}
	src := strings.NewReader("SELECT DISTINCT ON (id) id FROM users LIMIT 1")
	for event, err := range parser.Parse(src) {
		if err != nil {
			panic(err)
		}
		if event.Kind == leafkitparsers.TreeEvent {
			text, err := postgresql.Print(event.Tree)
			if err != nil {
				panic(err)
			}
			fmt.Println(text)
		}
	}
	// Output:
	// SELECT DISTINCT ON (id) id FROM users LIMIT 1
}
