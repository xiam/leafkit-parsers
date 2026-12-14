// Run from the module root with go run ./examples/sql-edit.
package main

import (
	"fmt"
	"log"

	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/mysql"
	"github.com/xiam/leafkit-parsers/sql/postgresql"
	"github.com/xiam/leafkit-parsers/sql/tsql"
	"github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

const (
	firstSelect  = "SELECT id FROM categories; "
	selectPrefix = firstSelect + "SELECT id FROM "
	tableName    = "items"
	selectSuffix = " ORDER BY id"
	query        = selectPrefix + tableName + selectSuffix
)

var dialects = []struct {
	name string
	bind parser.EditBinding[tree.Node]
}{
	{"PostgreSQL", postgresql.EditBinding},
	{"MySQL", mysql.EditBinding},
	{"SQL Server", tsql.EditBinding},
}

func main() {
	for _, dialect := range dialects {
		session, err := parser.OpenEdit(query, dialect.bind)
		if err != nil {
			log.Fatal(err)
		}
		deleted, restored, err := editTable(session)
		if err != nil {
			log.Fatal(err)
		}

		fmt.Println(dialect.name)
		for _, diagnostic := range deleted.Diagnostics() {
			fmt.Printf("  %s at byte %d\n", diagnostic.Slot, diagnostic.Problem.Found.Point.Start)
		}
		if diagnostics := restored.Diagnostics(); len(diagnostics) != 0 {
			log.Fatalf("%s repair: %v", dialect.name, diagnostics)
		}
		text, err := sql.Print(restored.Root())
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("  %s\n", text)
	}
}

func editTable(session *parser.EditSession[tree.Node]) (deleted, restored parser.EditResult[tree.Node], err error) {
	const start = len(selectPrefix)
	deleted, err = session.Apply(parser.Edit{
		Base:  session.Current().Revision(),
		Start: start,
		End:   start + len(tableName),
	})
	if err != nil {
		return deleted, restored, err
	}
	restored, err = session.Apply(parser.Edit{
		Base:  deleted.Revision(),
		Start: start,
		End:   start,
		Text:  tableName,
	})
	return deleted, restored, err
}
