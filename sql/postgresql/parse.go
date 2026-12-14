package postgresql

import (
	"fmt"
	"strings"

	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/leafkit-parsers/sql"
	adapter "github.com/xiam/leafkit/adapter/bytescan"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

// Parse accepts the bounded grammar in one complete snapshot. Check
// sql.Diagnostics before consuming or printing a returned tree.
func Parse(snapshot *sql.Snapshot) (tree.Node, error) {
	engine, source, state, err := bind(snapshot)
	if err != nil {
		return nil, err
	}
	root, status, err := engine.Start(source, state).Run()
	if err == nil && status != p.Done {
		return nil, fmt.Errorf("postgresql: complete input paused")
	}
	return root, err
}

// EditBinding binds the dialect's engine and final source to a LeafKit revision.
// Pass it to parser.OpenEdit to parse and publish edited PostgreSQL snapshots.
func EditBinding(snapshot p.Snapshot) (*p.Engine[tree.Node], p.Source, p.State, error) {
	return bind(sql.NewSnapshot(snapshot.ID(), snapshot.Text()))
}

func bind(snapshot *sql.Snapshot) (*p.Engine[tree.Node], p.Source, p.State, error) {
	engine, err := Engine(snapshot)
	if err != nil {
		return nil, nil, "", err
	}
	cur := cursor.NewReader(strings.NewReader(snapshot.Text()))
	source, err := adapter.New(snapshot.ID(), Scanner(cur), cur, p.Request{}, sql.Trivia())
	return engine, source, "", err
}
