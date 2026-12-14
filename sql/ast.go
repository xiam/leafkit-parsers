package sql

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

// Snapshot owns the immutable SQL text. Lexemes retain this one pointer and a
// byte range instead of copying large literal payloads into structural nodes.
type Snapshot struct {
	id   tree.SourceID
	text string
}

func NewSnapshot(id tree.SourceID, text string) *Snapshot { return &Snapshot{id: id, text: text} }
func (s *Snapshot) ID() tree.SourceID                     { return s.id }
func (s *Snapshot) Text() string                          { return s.text }
func (s *Snapshot) Raw(span tree.Span) (string, error) {
	if span.Source != s.id || s.id == "" || span.Start < 0 || span.End < span.Start || span.End > len(s.text) {
		return "", fmt.Errorf("sql: range outside snapshot: %+v", span)
	}
	return s.text[span.Start:span.End], nil
}

// Lexeme is a reference-backed leaf. Raw preserves quoting and case; Value
// decodes doubled quotes and folds ASCII bare identifiers to lower case.
type Lexeme struct {
	info      tree.Envelope
	snapshot  *Snapshot
	rangeSpan tree.Span
	quoted    bool
	decode    func(string) string
}

func (n *Lexeme) Info() tree.Envelope       { return n.info }
func (*Lexeme) Child(int) (tree.Node, bool) { return nil, false }
func (n *Lexeme) Snapshot() *Snapshot       { return n.snapshot }

// Range excludes leading trivia in the grammar production span.
func (n *Lexeme) Range() tree.Span { return n.rangeSpan }
func (n *Lexeme) Raw() string      { text, _ := n.snapshot.Raw(n.rangeSpan); return text }
func (n *Lexeme) Quoted() bool     { return n.quoted }
func (n *Lexeme) Value() string {
	raw := n.Raw()
	if n.decode != nil {
		return n.decode(raw)
	}

	if n.quoted {
		q := raw[:1]
		return strings.ReplaceAll(raw[1:len(raw)-1], q+q, q)
	}

	switch n.info.Kind {
	case NameKind:
		return strings.ToLower(raw)
	case OperatorKind:
		if raw == "!=" {
			return "<>"
		}
		switch upper := strings.ToUpper(raw); upper {
		case "AND", "OR", "IS", "NOT", "NULL", "BETWEEN", "UNION", "INTERSECT", "EXCEPT":
			return upper
		}
	case DirectionKind, SetModifierKind:
		return strings.ToUpper(raw)
	}
	return raw
}

// structure is private so a published node's envelope, fields and children
// cannot be replaced. Field returns a copy of child references.
type structure struct {
	info     tree.Envelope
	children []tree.Node
	fields   map[string][]tree.Node
}

func (n *structure) Info() tree.Envelope { return n.info }
func (n *structure) Child(i int) (tree.Node, bool) {
	if i < 0 || i >= len(n.children) {
		return nil, false
	}
	return n.children[i], true
}
func (n *structure) Field(name string) []tree.Node {
	return append([]tree.Node(nil), n.fields[name]...)
}
func (n *structure) One(name string) tree.Node {
	if nodes := n.fields[name]; len(nodes) == 1 {
		return nodes[0]
	}
	return nil
}

// Structural types share the tree.Node contract and read-only named accessors.
type File struct{ *structure }
type Select struct{ *structure }

// SetOperation is a compound query with children in source order.
// An incomplete right operand may be a diagnostic node.
type SetOperation struct{ *structure }

// Left returns the left SELECT, compound or explicit set group.
func (n *SetOperation) Left() tree.Node { return n.One("left") }

// Right returns the right SELECT, compound, explicit set group or recovery diagnostic.
func (n *SetOperation) Right() tree.Node { return n.One("right") }

// Operator returns the set operator lexeme with its original token range.
func (n *SetOperation) Operator() *Lexeme {
	operator, _ := n.One("operator").(*Lexeme)
	return operator
}

// Modifier returns the written ALL or DISTINCT lexeme, or nil if omitted.
func (n *SetOperation) Modifier() *Lexeme {
	modifier, _ := n.One("modifier").(*Lexeme)
	return modifier
}

// EffectiveModifier returns ALL or DISTINCT. All set operators default to DISTINCT.
func (n *SetOperation) EffectiveModifier() string {
	if modifier := n.Modifier(); modifier != nil {
		return modifier.Value()
	}
	return "DISTINCT"
}

func buildSetOperation(b p.Build[tree.Node]) (tree.Node, error) {
	if len(b.Fields) == 0 || b.Fields[0].Name != "left" || len(b.Fields[0].Nodes) != 1 {
		return nil, fmt.Errorf("sql: missing left set operand")
	}

	term := b.Fields[0].Nodes[0]
	var left tree.Node
	var pending []tree.Node

	// Complete the current INTERSECT tier before folding a lower-tier link.
	// Keeping the grammar flat avoids recursive trials for long chains.
	for _, link := range b.Fields[1:] {
		nodes := link.Nodes
		if link.Name != "link" || len(nodes) < 2 || len(nodes) > 3 {
			return nil, fmt.Errorf("sql: invalid set operation link")
		}
		operator, ok := nodes[0].(*Lexeme)
		if !ok {
			return nil, fmt.Errorf("sql: invalid set operator")
		}

		right := nodes[len(nodes)-1]
		if operator.Value() == "INTERSECT" {
			term = newSetOperation(term, nodes, right)
			continue
		}

		if pending != nil {
			term = newSetOperation(left, pending, term)
		}
		left, pending, term = term, nodes, right
	}

	if pending != nil {
		term = newSetOperation(left, pending, term)
	}
	return term, nil
}

func newSetOperation(left tree.Node, link []tree.Node, right tree.Node) *SetOperation {
	fields := []p.Field[tree.Node]{
		{Name: "left", Nodes: []tree.Node{left}},
		{Name: "operator", Nodes: link[:1]},
	}
	if len(link) == 3 {
		fields = append(fields, p.Field[tree.Node]{Name: "modifier", Nodes: link[1:2]})
	}
	fields = append(fields, p.Field[tree.Node]{Name: "right", Nodes: []tree.Node{right}})
	span := left.Info().Span
	span.End = right.Info().Span.End
	return &SetOperation{newStructure(SetOperationKind, span, fields)}
}

// SetGroup is an explicitly parenthesized operand in a set query.
type SetGroup struct{ *structure }

// Query returns the grouped SELECT, set operation or nested set group.
func (n *SetGroup) Query() tree.Node { return n.One("query") }

// Open returns the opening parenthesis with its exact token range.
func (n *SetGroup) Open() *Lexeme { return n.One("open").(*Lexeme) }

// Close returns the closing parenthesis with its exact token range.
func (n *SetGroup) Close() *Lexeme { return n.One("close").(*Lexeme) }

type Identifier struct{ *structure }
type Projection struct{ *structure }
type Table struct{ *structure }
type Join struct{ *structure }
type Comparison struct{ *structure }

// Binary is a binary arithmetic expression with children in syntax order.
type Binary struct{ *structure }

// Group retains explicit parentheses around an expression.
type Group struct{ *structure }

func (n *Binary) Left() tree.Node { return n.One("left") }
func (n *Binary) Operator() *Lexeme {
	operator, _ := n.One("operator").(*Lexeme)
	return operator
}
func (n *Binary) Right() tree.Node     { return n.One("right") }
func (n *Group) Expression() tree.Node { return n.One("expression") }

// ScalarSubquery is a whole projection expression with a parenthesized SELECT.
type ScalarSubquery struct{ *structure }

// Query returns the SELECT inside the parentheses.
func (n *ScalarSubquery) Query() *Select {
	query, _ := n.One("query").(*Select)
	return query
}

// DerivedTable is an initial FROM relation with a parenthesized SELECT and
// an explicit AS alias. Its children are the query and alias in syntax order.
type DerivedTable struct{ *structure }

// Query returns the SELECT inside the parentheses.
func (n *DerivedTable) Query() *Select {
	query, _ := n.One("query").(*Select)
	return query
}

// Alias returns the explicit relation alias.
func (n *DerivedTable) Alias() *Lexeme {
	alias, _ := n.One("alias").(*Lexeme)
	return alias
}

// WithClause contains a statement's nonrecursive CTE definitions.
type WithClause struct{ *structure }

// Entries returns a copy of the CTE references in source order.
func (n *WithClause) Entries() []*CTE {
	nodes := n.fields["entries"]
	entries := make([]*CTE, len(nodes))
	for i, node := range nodes {
		entries[i] = node.(*CTE)
	}
	return entries
}

// CTE is a named common table expression with optional column names and a
// parenthesized SELECT body.
type CTE struct{ *structure }

// Name returns the CTE's unqualified name.
func (n *CTE) Name() *Lexeme {
	name, _ := n.One("name").(*Lexeme)
	return name
}

// Columns returns a copy of the column references in source order.
func (n *CTE) Columns() []*Lexeme {
	nodes := n.fields["columns"]
	if len(nodes) == 0 {
		return nil
	}
	columns := make([]*Lexeme, len(nodes))
	for i, node := range nodes {
		columns[i] = node.(*Lexeme)
	}
	return columns
}

// Query returns the SELECT inside the parentheses.
func (n *CTE) Query() *Select {
	query, _ := n.One("query").(*Select)
	return query
}

// Logical is a binary AND or OR with children in syntax order.
type Logical struct{ *structure }

func (n *Logical) Left() tree.Node { return n.One("left") }
func (n *Logical) Operator() *Lexeme {
	operator, _ := n.One("operator").(*Lexeme)
	return operator
}
func (n *Logical) Right() tree.Node { return n.One("right") }

// Not is a prefix NOT over one WHERE predicate.
type Not struct{ *structure }

func (n *Not) Operand() tree.Node { return n.One("operand") }
func (n *Not) Operator() *Lexeme {
	operator, _ := n.One("operator").(*Lexeme)
	return operator
}

func buildNot(b p.Build[tree.Node], lexeme func(tree.Kind, tree.Span, p.TokenRange) (*Lexeme, error)) (tree.Node, error) {
	var operators []*Lexeme
	var operand tree.Node
	for _, field := range b.Fields {
		switch field.Name {
		case "operator":
			operator, err := lexeme(OperatorKind, tree.Span{}, field.Tokens)
			if err != nil {
				return nil, err
			}
			operators = append(operators, operator)
		case "operand":
			if len(field.Nodes) != 1 {
				return nil, fmt.Errorf("sql: invalid NOT operand")
			}
			operand = field.Nodes[0]
		}
	}
	if len(operators) == 0 || operand == nil {
		return nil, fmt.Errorf("sql: incomplete NOT predicate")
	}
	for i := len(operators) - 1; i >= 0; i-- {
		span := tree.Span{Source: operators[i].Info().Span.Source, Start: operators[i].Range().Start, End: operand.Info().Span.End}
		operand = &Not{newStructure(NotKind, span, []p.Field[tree.Node]{
			{Name: "operator", Nodes: []tree.Node{operators[i]}},
			{Name: "operand", Nodes: []tree.Node{operand}},
		})}
	}
	return operand, nil
}

// NullTest is a scalar IS NULL or IS NOT NULL predicate.
type NullTest struct{ *structure }

func (n *NullTest) Operand() tree.Node { return n.One("operand") }
func (n *NullTest) Operator() *Lexeme {
	operator, _ := n.One("operator").(*Lexeme)
	return operator
}
func (n *NullTest) Not() *Lexeme {
	not, _ := n.One("not").(*Lexeme)
	return not
}
func (n *NullTest) Null() *Lexeme {
	null, _ := n.One("null").(*Lexeme)
	return null
}

// PredicateGroup retains explicit parentheses around a WHERE predicate.
type PredicateGroup struct{ *structure }

func (n *PredicateGroup) Predicate() tree.Node { return n.One("predicate") }

type Order struct{ *structure }
type Distinct struct{ *structure }
type Star struct{ *structure }

func (n *Identifier) Parts() []*Lexeme {
	result := make([]*Lexeme, len(n.children))
	for i, child := range n.children {
		result[i], _ = child.(*Lexeme)
	}
	return result
}
func (n *Table) Name() *Identifier         { value, _ := n.One("name").(*Identifier); return value }
func (n *Table) Alias() *Lexeme            { value, _ := n.One("alias").(*Lexeme); return value }
func (n *Select) Projections() []tree.Node { return n.Field("projections") }

// With returns this statement's WITH clause if present, or nil.
func (n *Select) With() *WithClause {
	clause, _ := n.One("with").(*WithClause)
	return clause
}

// From returns this SELECT's initial named table if present. It returns nil
// for a derived table, a projection-only SELECT or a recovered FROM diagnostic.
func (n *Select) From() *Table { value, _ := n.One("from").(*Table); return value }

// DerivedFrom returns this SELECT's initial derived table if present, or nil.
func (n *Select) DerivedFrom() *DerivedTable {
	relation, _ := n.One("from").(*DerivedTable)
	return relation
}

// TokenDecoder maps a namespaced dialect token to a shared scalar value.
// Decode must be pure. Quoted marks a delimited name or string, so the portable
// printer can emit ANSI quoting from the decoded value.
type TokenDecoder struct {
	Kind   p.TokenKind
	Quoted bool
	Decode func(string) string
}

// ExtensionBuilder handles only dialect-owned kinds. Core kinds always use
// the shared factory, ensuring unchanged syntax produces the same node types.
type ExtensionBuilder func(p.Build[tree.Node]) (tree.Node, error)

func newStructure(kind tree.Kind, span tree.Span, fields []p.Field[tree.Node]) *structure {
	s := &structure{info: tree.NewEnvelope(kind, span), fields: map[string][]tree.Node{}}
	for _, field := range fields {
		s.children = append(s.children, field.Nodes...)
		s.fields[field.Name] = append(s.fields[field.Name], field.Nodes...)
	}
	return s
}

// Builders binds lexemes to their snapshot. The callback inputs and all
// published data remain immutable. No scanner token text is retained.
func Builders(snapshot *Snapshot, extension ExtensionBuilder, decoders ...TokenDecoder) p.Builders[tree.Node] {
	decoding := make(map[p.TokenKind]TokenDecoder, len(decoders))
	for _, decoder := range decoders {
		decoding[decoder.Kind] = decoder
	}
	lexeme := func(kind tree.Kind, span tree.Span, tokens p.TokenRange) (*Lexeme, error) {
		if tokens.Len() != 1 {
			return nil, fmt.Errorf("sql: %s requires one token", kind)
		}
		token, _ := tokens.At(0)
		if _, err := snapshot.Raw(token.Span); err != nil {
			return nil, err
		}
		if span == (tree.Span{}) {
			span = token.Span
		}
		quoted := token.Kind == QuotedNameToken || token.Kind == StringToken
		var decode func(string) string
		if decoder, ok := decoding[token.Kind]; ok {
			if decoder.Decode == nil {
				return nil, fmt.Errorf("sql: nil decoder for %q", token.Kind)
			}
			quoted, decode = decoder.Quoted, decoder.Decode
		} else if !strings.HasPrefix(string(token.Kind), "sql:") {
			return nil, fmt.Errorf("sql: no decoder for dialect token %q", token.Kind)
		}
		return &Lexeme{info: tree.NewEnvelope(kind, span), snapshot: snapshot, rangeSpan: token.Span, quoted: quoted, decode: decode}, nil
	}
	return p.Builders[tree.Node]{
		Node: func(b p.Build[tree.Node]) (tree.Node, error) {
			switch b.Kind {
			case NameKind, StringKind, NumberKind, OperatorKind, DirectionKind, SetModifierKind, SetDelimiterKind:
				return lexeme(b.Kind, b.Span, b.Tokens)
			case SetOperationKind:
				return buildSetOperation(b)
			case NotKind:
				return buildNot(b, lexeme)
			}
			fields := b.Fields
			if b.Kind == BinaryKind || b.Kind == LogicalKind {
				// Expr contributes an operator token but no operator child.
				operator, err := lexeme(OperatorKind, tree.Span{}, b.Tokens)
				if err != nil {
					return nil, err
				}
				fields = slices.Clone(fields)
				for i, field := range fields {
					if field.Name == "operator" {
						fields[i].Nodes = []tree.Node{operator}
					}
				}
			}
			s := newStructure(b.Kind, b.Span, fields)
			switch b.Kind {
			case SetGroupKind:
				return &SetGroup{s}, nil
			case SelectKind:
				return &Select{s}, nil
			case IdentifierKind:
				return &Identifier{s}, nil
			case ProjectionKind:
				return &Projection{s}, nil
			case TableKind:
				return &Table{s}, nil
			case JoinKind:
				return &Join{s}, nil
			case ComparisonKind:
				return &Comparison{s}, nil
			case BinaryKind:
				return &Binary{s}, nil
			case GroupKind:
				return &Group{s}, nil
			case ScalarSubqueryKind:
				return &ScalarSubquery{s}, nil
			case DerivedTableKind:
				return &DerivedTable{s}, nil
			case WithClauseKind:
				return &WithClause{s}, nil
			case CTEKind:
				return &CTE{s}, nil
			case LogicalKind:
				return &Logical{s}, nil
			case PredicateGroupKind:
				return &PredicateGroup{s}, nil
			case NullTestKind:
				return &NullTest{s}, nil
			case OrderKind:
				return &Order{s}, nil
			case DistinctKind:
				return &Distinct{s}, nil
			case StarKind:
				return &Star{s}, nil
			}
			if extension != nil {
				return extension(b)
			}
			return nil, fmt.Errorf("sql: no builder for %q", b.Kind)
		},
		File: func(span tree.Span, children []tree.Node, _ []p.Trivia) (tree.Node, error) {
			return &File{newStructure(FileKind, span, []p.Field[tree.Node]{{Nodes: children}})}, nil
		},
	}
}

// Canonical compares structure and decoded scalar values, ignoring source IDs,
// byte ranges, node IDs, trivia, quote spelling and keyword case. It is a
// structural oracle, not SQL semantic equivalence (e.g. 1 and 1.0 differ).
// An extension leaf must implement SQLValue() string to participate.
func Canonical(root tree.Node) string {
	var out strings.Builder
	var visit func(tree.Node)
	visit = func(n tree.Node) {
		out.WriteByte('(')
		out.WriteString(string(n.Info().Kind))

		switch v := n.(type) {
		case *Lexeme:
			out.WriteByte(' ')
			out.WriteString(strconv.Quote(v.Value()))
		case interface{ SQLValue() string }:
			out.WriteByte(' ')
			out.WriteString(strconv.Quote(v.SQLValue()))
		}

		for i := 0; ; i++ {
			child, ok := n.Child(i)
			if !ok {
				break
			}
			out.WriteByte(' ')
			visit(child)
		}
		out.WriteByte(')')
	}

	visit(root)
	return out.String()
}
