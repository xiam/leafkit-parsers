package leafkitparsers_test

import (
	"fmt"

	parsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/sql/mysql"
	"github.com/xiam/leafkit-parsers/sql/postgresql"
	"github.com/xiam/leafkit-parsers/sql/tsql"
)

// countClasses works unchanged with any language's New function.
func countClasses(newParser parsers.Constructor, src string) (map[parsers.Class]int, error) {
	parser, err := newParser(parsers.Config{Level: parsers.Tokens})
	if err != nil {
		return nil, err
	}
	counts := map[parsers.Class]int{}
	for event, err := range parsers.ParseText(parser, []byte(src)) {
		if err != nil {
			return nil, err
		}
		if event.Kind == parsers.TokenEvent {
			counts[event.Token.Class]++
		}
	}
	return counts, nil
}

func Example() {
	for _, newParser := range []parsers.Constructor{postgresql.New, mysql.New, tsql.New} {
		counts, err := countClasses(newParser, "SELECT id FROM users WHERE id = 1")
		fmt.Println(counts[parsers.ClassKeyword], counts[parsers.ClassIdentifier], counts[parsers.ClassOperator], err)
	}
	_, err := postgresql.New(parsers.Config{Level: parsers.Recognize})
	fmt.Println(err)
	// Output:
	// 3 3 1 <nil>
	// 3 3 1 <nil>
	// 3 3 1 <nil>
	// postgresql: leafkitparsers: unsupported level: recognize
}
