package postgresql_test

import (
	"strings"
	"testing"

	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/leafkit-parsers/sql"
	"github.com/xiam/leafkit-parsers/sql/postgresql"
	adapter "github.com/xiam/leafkit/adapter/bytescan"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

// TestDistinctOnRawBuilderSingleExpressionsField verifies that postgresql.Grammar()
// emits a single "expressions" builder field for DISTINCT ON (a, b, c) containing
// all three expression nodes and all five identifier/comma tokens.
func TestDistinctOnRawBuilderSingleExpressionsField(t *testing.T) {
	query := "SELECT DISTINCT ON (a, b, c) a FROM t"
	snapshot := sql.NewSnapshot("distinct-on-raw", query)

	var seenDistinctOn int
	var gotFieldCount int
	var gotNodeCount int
	var gotTokens []string

	type rawNode struct {
		env      tree.Envelope
		children []tree.Node
	}
	makeNode := func(kind tree.Kind, span tree.Span, children []tree.Node) tree.Node {
		return &rawNodeWrapper{env: tree.NewEnvelope(kind, span), children: children}
	}
	_ = rawNode{}

	eng, err := p.Configure(postgresql.Grammar(), p.Builders[tree.Node]{
		Node: func(b p.Build[tree.Node]) (tree.Node, error) {
			if b.Kind == postgresql.DistinctOnKind {
				seenDistinctOn++
				for _, f := range b.Fields {
					if f.Name == "expressions" {
						gotFieldCount++
						gotNodeCount += len(f.Nodes)
						for i := 0; i < f.Tokens.Len(); i++ {
							tok, _ := f.Tokens.At(i)
							gotTokens = append(gotTokens, tok.Text)
						}
					}
				}
			}
			var kids []tree.Node
			for _, f := range b.Fields {
				kids = append(kids, f.Nodes...)
			}
			return makeNode(b.Kind, b.Span, kids), nil
		},
		File: func(sp tree.Span, items []tree.Node, _ []p.Trivia) (tree.Node, error) {
			return makeNode("file", sp, items), nil
		},
		Error: func(_ string, prob p.Problem) (tree.Node, error) {
			return makeNode("error", prob.Span, nil), nil
		},
	}, p.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	cur := cursor.NewReader(strings.NewReader(snapshot.Text()))
	src, err := adapter.New(snapshot.ID(), postgresql.Scanner(cur), cur, p.Request{}, sql.Trivia())
	if err != nil {
		t.Fatal(err)
	}
	_, status, err := eng.Start(src, "").Run()
	if err != nil || status != p.Done {
		t.Fatalf("parse failed: status=%v err=%v", status, err)
	}
	if seenDistinctOn != 1 {
		t.Fatalf("expected 1 DistinctOn node, saw %d", seenDistinctOn)
	}
	if gotFieldCount != 1 {
		t.Fatalf("expected 1 expressions field on DistinctOn, got %d", gotFieldCount)
	}
	if gotNodeCount != 3 {
		t.Fatalf("expected 3 expression nodes in expressions field, got %d", gotNodeCount)
	}
	wantTokens := []string{"a", ",", "b", ",", "c"}
	if len(gotTokens) != len(wantTokens) {
		t.Fatalf("expected tokens %v, got %v", wantTokens, gotTokens)
	}
	for i := range wantTokens {
		if gotTokens[i] != wantTokens[i] {
			t.Fatalf("token[%d] = %q, want %q (all=%v)", i, gotTokens[i], wantTokens[i], gotTokens)
		}
	}
}

type rawNodeWrapper struct {
	env      tree.Envelope
	children []tree.Node
}

func (n *rawNodeWrapper) Info() tree.Envelope { return n.env }
func (n *rawNodeWrapper) Child(i int) (tree.Node, bool) {
	if i < 0 || i >= len(n.children) {
		return nil, false
	}
	return n.children[i], true
}
