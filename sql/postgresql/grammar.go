// Package postgresql parses a bounded PostgreSQL SELECT dialect over the shared SQL core.
package postgresql

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/xiam/leafkit-parsers/sql"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

const DistinctOnKind tree.Kind = "postgres:distinct-on"

const LimitKind tree.Kind = "postgres:limit"

const FetchKind tree.Kind = "postgres:fetch"

const OffsetKind tree.Kind = "postgres:offset"

const BetweenKind tree.Kind = "postgres:between"

// Limit retains a nonnegative bigint row count. Its span refers to the input,
// including when a translation constructs it from a source TOP count.
type Limit struct {
	info   tree.Envelope
	count  *sql.Lexeme
	offset *sql.Lexeme
}

// Offset retains a nonnegative bigint standalone OFFSET value. Its span
// covers the complete clause, while Value retains the source range of the
// integer literal for editor consumers.
type Offset struct {
	info  tree.Envelope
	value *sql.Lexeme
}

func (n *Offset) Info() tree.Envelope { return n.info }
func (n *Offset) Value() *sql.Lexeme  { return n.value }
func (n *Offset) Child(i int) (tree.Node, bool) {
	if i == 0 {
		return n.value, true
	}
	return nil, false
}

func (n *Limit) Info() tree.Envelope { return n.info }
func (n *Limit) Count() *sql.Lexeme  { return n.count }
func (n *Limit) Offset() *sql.Lexeme { return n.offset }
func (n *Limit) Child(i int) (tree.Node, bool) {
	if i == 0 {
		return n.count, true
	}
	if i == 1 && n.offset != nil {
		return n.offset, true
	}
	return nil, false
}

// Fetch retains the bounded PostgreSQL FETCH row count and FIRST/NEXT option.
// Its span covers the complete clause, while Count and Option retain their
// source ranges for editor consumers.
type Fetch struct {
	info   tree.Envelope
	count  *sql.Lexeme
	option *sql.Lexeme
}

// Between retains a bounded PostgreSQL BETWEEN predicate. Value, lower and
// upper are arithmetic expressions; the operator and separator lexemes retain
// the exact BETWEEN, optional NOT and internal AND ranges.
type Between struct {
	info      tree.Envelope
	value     tree.Node
	not       *sql.Lexeme
	operator  *sql.Lexeme
	lower     tree.Node
	separator *sql.Lexeme
	upper     tree.Node
}

func (n *Between) Info() tree.Envelope    { return n.info }
func (n *Between) Value() tree.Node       { return n.value }
func (n *Between) Not() *sql.Lexeme       { return n.not }
func (n *Between) Operator() *sql.Lexeme  { return n.operator }
func (n *Between) Lower() tree.Node       { return n.lower }
func (n *Between) Separator() *sql.Lexeme { return n.separator }
func (n *Between) Upper() tree.Node       { return n.upper }
func (n *Between) Child(i int) (tree.Node, bool) {
	children := []tree.Node{n.value}
	if n.not != nil {
		children = append(children, n.not)
	}
	children = append(children, n.operator, n.lower, n.separator, n.upper)
	if i < 0 || i >= len(children) {
		return nil, false
	}
	return children[i], true
}

func firstBuildTokenStart(field p.Field[tree.Node], fallback int) int {
	if token, ok := field.Tokens.At(0); ok {
		return token.Span.Start
	}
	return fallback
}

func (n *Fetch) Info() tree.Envelope { return n.info }
func (n *Fetch) Count() *sql.Lexeme  { return n.count }
func (n *Fetch) Option() *sql.Lexeme { return n.option }
func (n *Fetch) Child(i int) (tree.Node, bool) {
	switch i {
	case 0:
		return n.option, true
	case 1:
		return n.count, true
	default:
		return nil, false
	}
}

// NewLimit shares an immutable count lexeme without copying source text.
func NewLimit(count *sql.Lexeme) (*Limit, error) {
	if count == nil || count.Info().Kind != sql.NumberKind {
		return nil, fmt.Errorf("postgresql: LIMIT requires an integer count")
	}
	if _, err := strconv.ParseUint(count.Value(), 10, 63); err != nil {
		return nil, fmt.Errorf("postgresql: invalid LIMIT count")
	}
	return &Limit{info: tree.NewEnvelope(LimitKind, count.Info().Span), count: count}, nil
}

// NewOffset shares an immutable offset lexeme without copying source text.
func NewOffset(value *sql.Lexeme) (*Offset, error) {
	if value == nil || value.Info().Kind != sql.NumberKind {
		return nil, fmt.Errorf("postgresql: OFFSET requires an integer value")
	}
	if _, err := strconv.ParseUint(value.Value(), 10, 63); err != nil {
		return nil, fmt.Errorf("postgresql: invalid OFFSET value")
	}
	return &Offset{info: tree.NewEnvelope(OffsetKind, value.Info().Span), value: value}, nil
}

// DistinctOn retains shared expression children in source order. Its storage is
// private; Expressions returns a copy of the child references.
type DistinctOn struct {
	info        tree.Envelope
	expressions []tree.Node
}

func (n *DistinctOn) Info() tree.Envelope { return n.info }
func (n *DistinctOn) Child(i int) (tree.Node, bool) {
	if i < 0 || i >= len(n.expressions) {
		return nil, false
	}
	return n.expressions[i], true
}
func (n *DistinctOn) Expressions() []tree.Node { return append([]tree.Node(nil), n.expressions...) }

func validPostgresCount(v p.View) bool {
	tokens := v.Parts.Tokens("")
	if len(tokens) != 1 {
		return false
	}
	_, err := strconv.ParseUint(tokens[0].Text, 10, 63)
	return err == nil
}

// Grammar enables statement-level set operations and CTEs, derived FROM tables, scalar projection
// subqueries, compound WHERE, SELECT arithmetic and projection-only SELECT. It
// extends the modifier, operand, name and suffix slots.
func Grammar() p.Grammar {
	g := sql.WithCompoundWhereAtom(sql.GrammarWithGroupedSetOperations(), prosaDialectBetween())
	// This fresh table has no generated names; collision is an internal error,
	// rather than silently replacing a host rule. Input parsing cannot reach it.
	if err := prosaRegisterRules(g.Rules); err != nil {
		panic(err)
	}
	// Two-token lookahead distinguishes DISTINCT ON from ordinary DISTINCT.
	g.Rules["modifiers"] = prosaDialectModifiers(g.Rules["modifiers"])
	g.Rules["operand"] = prosaDialectOperand(g.Rules["operand"])
	// Call syntax opts into both projection slots without widening scalar or
	// arithmetic operands. Two-token lookahead distinguishes a name from a call.
	for _, slot := range []string{"projection", "projection-only"} {
		g.Rules[slot] = prosaDialectProjection(g.Rules[slot])
	}
	g.Rules["name"] = prosaDialectNameRule(g.Rules["name"])
	g.Rules["nested-suffix"] = prosaDialectNestedSuffix()
	g.Rules["suffix"] = prosaDialectSuffix()
	return g
}

// Engine binds immutable source storage and dialect construction to a fresh
// public parser engine. SQL syntax errors are diagnostics, not Go errors.
func Engine(snapshot *sql.Snapshot) (*p.Engine[tree.Node], error) {
	if snapshot == nil || snapshot.ID() == "" {
		return nil, fmt.Errorf("postgresql: snapshot requires a source ID")
	}

	build := func(b p.Build[tree.Node]) (tree.Node, error) {
		if b.Kind == FunctionCallKind {
			return buildFunctionCall(b)
		}
		if b.Kind == LimitKind {
			for _, field := range b.Fields {
				if field.Name == "count" && len(field.Nodes) == 1 {
					count, _ := field.Nodes[0].(*sql.Lexeme)
					n, err := NewLimit(count)
					if err != nil {
						return nil, err
					}
					for _, f := range b.Fields {
						if f.Name == "offset" && len(f.Nodes) == 1 {
							n.offset, _ = f.Nodes[0].(*sql.Lexeme)
						}
					}
					n.info = tree.NewEnvelope(b.Kind, b.Span)
					return n, nil
				}
			}
			return nil, fmt.Errorf("postgresql: missing LIMIT count")
		}
		if b.Kind == OffsetKind {
			var value *sql.Lexeme
			for _, field := range b.Fields {
				if field.Name == "value" && len(field.Nodes) == 1 {
					value, _ = field.Nodes[0].(*sql.Lexeme)
				}
			}
			n, err := NewOffset(value)
			if err != nil {
				return nil, err
			}
			n.info = tree.NewEnvelope(b.Kind, b.Span)
			for i := 0; i < b.Tokens.Len(); i++ {
				token, _ := b.Tokens.At(i)
				if strings.EqualFold(token.Text, "OFFSET") {
					span := b.Span
					span.Start = token.Span.Start
					n.info = tree.NewEnvelope(b.Kind, span)
					break
				}
			}
			return n, nil
		}
		if b.Kind == FetchKind {
			n := &Fetch{info: tree.NewEnvelope(b.Kind, b.Span)}
			for _, field := range b.Fields {
				if len(field.Nodes) != 1 {
					return nil, fmt.Errorf("postgresql: invalid FETCH field %q", field.Name)
				}
				switch field.Name {
				case "count":
					n.count, _ = field.Nodes[0].(*sql.Lexeme)
				case "option":
					n.option, _ = field.Nodes[0].(*sql.Lexeme)
				}
			}
			if n.count == nil || n.option == nil {
				return nil, fmt.Errorf("postgresql: incomplete FETCH clause")
			}
			for i := 0; i < b.Tokens.Len(); i++ {
				token, _ := b.Tokens.At(i)
				if strings.EqualFold(token.Text, "FETCH") {
					span := b.Span
					span.Start = token.Span.Start
					n.info = tree.NewEnvelope(b.Kind, span)
					break
				}
			}
			return n, nil
		}
		if b.Kind == BetweenKind {
			n := &Between{info: tree.NewEnvelope(b.Kind, b.Span)}
			valueStart := b.Span.Start
			for _, field := range b.Fields {
				if len(field.Nodes) != 1 {
					return nil, fmt.Errorf("postgresql: invalid BETWEEN field %q", field.Name)
				}
				switch field.Name {
				case "value":
					n.value = field.Nodes[0]
					valueStart = firstBuildTokenStart(field, valueStart)
				case "not":
					n.not, _ = field.Nodes[0].(*sql.Lexeme)
				case "operator":
					n.operator, _ = field.Nodes[0].(*sql.Lexeme)
				case "lower":
					n.lower = field.Nodes[0]
				case "separator":
					n.separator, _ = field.Nodes[0].(*sql.Lexeme)
				case "upper":
					n.upper = field.Nodes[0]
				}
			}
			if n.value == nil || n.operator == nil || n.lower == nil || n.separator == nil || n.upper == nil {
				return nil, fmt.Errorf("postgresql: incomplete BETWEEN predicate")
			}
			span := b.Span
			span.Start = valueStart
			n.info = tree.NewEnvelope(b.Kind, span)
			return n, nil
		}

		if b.Kind != DistinctOnKind {
			return nil, fmt.Errorf("postgresql: unknown node %q", b.Kind)
		}
		var expressions []tree.Node
		for _, f := range b.Fields {
			expressions = append(expressions, f.Nodes...)
		}
		return &DistinctOn{info: tree.NewEnvelope(b.Kind, b.Span), expressions: expressions}, nil
	}

	decoder := sql.TokenDecoder{Kind: DollarStringToken, Quoted: true, Decode: func(raw string) string {
		width := strings.IndexByte(raw[1:], '$') + 2
		return raw[width : len(raw)-width]
	}}

	return p.Configure(Grammar(), sql.Builders(snapshot, build, decoder,
		sql.TokenDecoder{Kind: QuotedStringToken, Quoted: true, Decode: func(raw string) string { return strings.ReplaceAll(raw[1:len(raw)-1], "''", "'") }},
		sql.TokenDecoder{Kind: DollarNameToken, Decode: strings.ToLower}), p.Limits{})
}

// Print renders set operations, DISTINCT ON, LIMIT, standalone OFFSET and bounded FETCH. Dollar strings print as
// standard single-quoted values, with doubled apostrophes and literal newlines.
// Parse/print/parse preserves the canonical tree, not the original spelling.
func Print(root tree.Node) (string, error) {
	return sql.PrintWithGroupedSetOperations(root, func(n tree.Node, recur func(tree.Node) (string, error)) (string, error) {
		if call, ok := n.(*FunctionCall); ok {
			name, err := recur(call.Name())
			if err != nil {
				return "", err
			}
			args := make([]string, len(call.arguments))
			for i, arg := range call.arguments {
				args[i], err = recur(arg)
				if err != nil {
					return "", err
				}
			}
			return name + "(" + strings.Join(args, ", ") + ")", nil
		}
		if limit, ok := n.(*Limit); ok {
			count, err := recur(limit.Count())
			if err != nil {
				return "", err
			}
			if limit.Offset() != nil {
				offset, e := recur(limit.Offset())
				return "LIMIT " + count + " OFFSET " + offset, e
			}
			return "LIMIT " + count, nil
		}
		if offset, ok := n.(*Offset); ok {
			value, err := recur(offset.Value())
			return "OFFSET " + value, err
		}
		if fetch, ok := n.(*Fetch); ok {
			count, err := recur(fetch.Count())
			if err != nil {
				return "", err
			}
			return "FETCH " + strings.ToUpper(fetch.Option().Value()) + " " + count + " ROWS ONLY", nil
		}
		if between, ok := n.(*Between); ok {
			value, err := recur(between.Value())
			if err != nil {
				return "", err
			}
			lower, err := recur(between.Lower())
			if err != nil {
				return "", err
			}
			upper, err := recur(between.Upper())
			if err != nil {
				return "", err
			}
			betweenText := value
			if between.Not() != nil {
				betweenText += " " + between.Not().Value()
			}
			betweenText += " " + between.Operator().Value()
			betweenText += " " + lower + " " + between.Separator().Value() + " " + upper
			return betweenText, nil
		}
		modifier, ok := n.(*DistinctOn)
		if !ok {
			return "", fmt.Errorf("postgresql: unsupported node %q", n.Info().Kind)
		}
		parts := make([]string, len(modifier.expressions))
		for i, child := range modifier.expressions {
			var err error
			parts[i], err = recur(child)
			if err != nil {
				return "", err
			}
		}
		return "DISTINCT ON (" + strings.Join(parts, ", ") + ")", nil
	})
}
