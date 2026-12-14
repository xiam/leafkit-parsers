package mysql_test

import (
	"fmt"

	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/mysql"
	"github.com/xiam/leafkit/tree"
)

// Applications parse and walk checked-in Go; this path never invokes Prosa.
func Example_prosaConsumer() {
	root, err := mysql.Parse(sql.NewSnapshot("query", "SELECT id FROM users LIMIT 3"))
	if err != nil {
		panic(err)
	}
	if len(sql.Diagnostics(root)) != 0 {
		panic("invalid SQL")
	}
	for node := range tree.Walk(root) {
		if table, ok := node.(*sql.Table); ok {
			for _, part := range table.Name().Parts() {
				fmt.Println(part.Value())
			}
		}
	}
	// Output: users
}
