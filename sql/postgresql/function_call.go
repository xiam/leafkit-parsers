package postgresql

import (
	"fmt"
	"strings"

	"github.com/xiam/leafkit-parsers/sql"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

//go:generate go run ../../tools/pg18-keywords -kwlist testdata/pg18_kwlist.h -predicate-out keywords_gen.go
//go:generate sh ../../tools/prosa.sh generate-go -in function_call.prosa -select FunctionCall -out function_call_gen.go -package postgresql -bindings function_call.bindings.json
//go:generate sh ../../tools/prosa.sh generate-go -in dialect.prosa -select Dialect -out dialect_gen.go -package postgresql -bindings dialect.bindings.json

const FunctionCallKind tree.Kind = "postgres:function-call"

// FunctionCall retains an ordinary unqualified call and its ordered scalar or call
// arguments. Delimiters belong to the call's span, not its child nodes.
type FunctionCall struct {
	info      tree.Envelope
	name      *sql.Lexeme
	arguments []tree.Node
}

func (n *FunctionCall) Info() tree.Envelope    { return n.info }
func (n *FunctionCall) Name() *sql.Lexeme      { return n.name }
func (n *FunctionCall) Arguments() []tree.Node { return append([]tree.Node(nil), n.arguments...) }
func (n *FunctionCall) Child(i int) (tree.Node, bool) {
	if i == 0 {
		return n.name, true
	}
	if i > 0 && i <= len(n.arguments) {
		return n.arguments[i-1], true
	}
	return nil, false
}

func functionCallName() p.Rule {
	return p.Guard(p.Make("function-call-name", sql.NameKind,
		p.Choose(p.ChoiceSpec{}, sql.Token(sql.NameToken), sql.Token(DollarNameToken))), func(v p.View) bool {
		tokens := v.Parts.Tokens("")
		return len(tokens) == 1 && !postgresKeyword(strings.ToLower(tokens[0].Text))
	})
}

func buildFunctionCall(b p.Build[tree.Node]) (tree.Node, error) {
	n := &FunctionCall{info: tree.NewEnvelope(b.Kind, b.Span)}
	for _, f := range b.Fields {
		switch f.Name {
		case "name":
			if len(f.Nodes) != 1 {
				return nil, fmt.Errorf("postgresql: invalid call name")
			}
			n.name, _ = f.Nodes[0].(*sql.Lexeme)
		case "arguments":
			n.arguments = append(n.arguments, f.Nodes...)
		}
	}
	if n.name == nil {
		return nil, fmt.Errorf("postgresql: missing call name")
	}
	span := b.Span
	span.Start = n.name.Range().Start
	n.info = tree.NewEnvelope(b.Kind, span)
	return n, nil
}
