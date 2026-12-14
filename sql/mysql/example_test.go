package mysql_test

import (
	"fmt"
	"strings"

	leafkitparsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/sql/mysql"
)

func ExampleNew() {
	parser, err := mysql.New(leafkitparsers.Config{Level: leafkitparsers.Grammar})
	if err != nil {
		panic(err)
	}
	src := strings.NewReader("SELECT id FROM users STRAIGHT_JOIN teams ON users.team_id = teams.id")
	for event, err := range parser.Parse(src) {
		if err != nil {
			panic(err)
		}
		if event.Kind == leafkitparsers.TreeEvent {
			text, err := mysql.Print(event.Tree)
			if err != nil {
				panic(err)
			}
			fmt.Println(text)
		}
	}
	// Output:
	// SELECT id FROM users STRAIGHT_JOIN teams ON users.team_id = teams.id
}
