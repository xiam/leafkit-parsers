package sql

import (
	"fmt"
	"strings"

	"github.com/xiam/bytescan/cursor"
	adapter "github.com/xiam/leafkit/adapter/bytescan"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

// Engine compiles a fresh grammar and binds construction to one snapshot.
// For a dialect, configure Grammar/Scanner/Builders directly with public APIs.
func Engine(snapshot *Snapshot) (*p.Engine[tree.Node], error) {
	if snapshot == nil || snapshot.ID() == "" {
		return nil, fmt.Errorf("sql: snapshot requires a source ID")
	}
	return p.Configure(Grammar(), Builders(snapshot, nil), p.Limits{})
}

// Parse accepts a complete script of supported SELECT statements. Inspect
// Diagnostics before consuming the returned tree.
func Parse(snapshot *Snapshot) (tree.Node, error) {
	engine, source, state, err := bind(snapshot)
	if err != nil {
		return nil, err
	}
	root, status, err := engine.Start(source, state).Run()
	if err == nil && status != p.Done {
		return nil, fmt.Errorf("sql: complete input paused")
	}
	return root, err
}

// EditBinding binds a fresh engine and final source to a LeafKit revision.
// Pass it to parser.OpenEdit to parse and publish each edited snapshot.
func EditBinding(snapshot p.Snapshot) (*p.Engine[tree.Node], p.Source, p.State, error) {
	return bind(NewSnapshot(snapshot.ID(), snapshot.Text()))
}

func bind(snapshot *Snapshot) (*p.Engine[tree.Node], p.Source, p.State, error) {
	engine, err := Engine(snapshot)
	if err != nil {
		return nil, nil, "", err
	}
	cur := cursor.NewReader(strings.NewReader(snapshot.Text()))
	source, err := adapter.New(snapshot.ID(), Scanner(cur), cur, p.Request{}, Trivia())
	return engine, source, "", err
}

// Diagnostics returns diagnostic leaves in source traversal order. Local
// recovery can preserve part of a SELECT. Always check the entire file
// before printing or consuming its SQL nodes.
func Diagnostics(root tree.Node) []*p.ErrorNode {
	var result []*p.ErrorNode
	if root == nil {
		return result
	}
	for node := range tree.Walk(root) {
		if e, ok := node.(*p.ErrorNode); ok {
			result = append(result, e)
		}
	}
	return result
}

// Tables visits named relations in syntax order across the full tree,
// including joined tables and tables inside CTE, scalar subquery and derived
// table bodies.
// It uses shared Table nodes through the public tree visitor and needs no
// dialect switch. Derived relations, aliases and qualifiers are omitted.
func Tables(root tree.Node) []*Table {
	var result []*Table
	if root == nil {
		return result
	}
	for node := range tree.Walk(root) {
		if table, ok := node.(*Table); ok {
			result = append(result, table)
		}
	}
	return result
}
