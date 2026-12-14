// Package mysql parses a bounded MySQL SELECT dialect over the shared SQL core.
package mysql

import (
	"fmt"
	"strconv"
	"strings"

	scan "github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	lex "github.com/xiam/bytescan/rules/core"
	"github.com/xiam/leafkit-parsers/sql"
	adapter "github.com/xiam/leafkit/adapter/bytescan"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

//go:generate sh ../../tools/prosa.sh generate-go -in name.prosa -out name_gen.go -package mysql -bindings name.bindings.json -entry-rule Name
//go:generate sh ../../tools/prosa.sh generate-go -in join.prosa -out join_gen.go -package mysql -bindings join.bindings.json -entry-rule Join
//go:generate sh ../../tools/prosa.sh generate-go -in limit.prosa -out limit_gen.go -package mysql -bindings limit.bindings.json -entry-rule Limit

const (
	BacktickNameToken p.TokenKind = "mysql:backtick-name"
	StraightJoinToken p.TokenKind = "mysql:STRAIGHT_JOIN"
	StraightJoinKind  tree.Kind   = "mysql:straight-join"
	LimitKind         tree.Kind   = "mysql:limit"
)

type Limit struct {
	info          tree.Envelope
	count, offset *sql.Lexeme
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

// StraightJoin retains the ordered-join instruction. Its left input is the
// preceding FROM/join sequence; its right input and optional ON remain children.
type StraightJoin struct {
	info      tree.Envelope
	table     *sql.Table
	condition *sql.Comparison
}

func (n *StraightJoin) Info() tree.Envelope        { return n.info }
func (n *StraightJoin) Table() *sql.Table          { return n.table }
func (n *StraightJoin) Condition() *sql.Comparison { return n.condition }
func (n *StraightJoin) Child(i int) (tree.Node, bool) {
	switch {
	case i == 0:
		return n.table, true
	case i == 1 && n.condition != nil:
		return n.condition, true
	default:
		return nil, false
	}
}

// Grammar enables statement-level set operations and CTEs, derived FROM tables, scalar projection subqueries,
// compound WHERE, SELECT arithmetic and projection-only SELECT. It
// extends the name and join slots.
func Grammar() p.Grammar {
	g := sql.GrammarWithGroupedSetOperations()
	g.Rules["name"] = prosaName(g.Rules["name"])
	g.Rules["join"] = prosaJoin(g.Rules["join"])
	g.Rules["suffix"] = p.Opt(prosaLimit())
	return g
}

func validLimitInteger(v p.View) bool {
	ts := v.Parts.Tokens("")
	if len(ts) != 1 || ts[0].Text == "" {
		return false
	}
	for _, r := range ts[0].Text {
		if r < '0' || r > '9' {
			return false
		}
	}
	_, err := strconv.ParseUint(ts[0].Text, 10, 64)
	return err == nil
}

var (
	mysqlWord               = sql.ProsaASCIIWord()
	mysqlStraightJoinRule   = lex.KeywordsIgnoreCaseWithGuard(mysqlWord, "STRAIGHT_JOIN")
	mysqlCompoundWhereRules = sql.CompoundWhereKeywordRules(mysqlWord)
)

// Scanner fixes ANSI_QUOTES and NO_BACKSLASH_ESCAPES, as well as the core's
// bounded lexical subset. Backticks double to escape; dialect-specific rules
// are host-owned doubled-quote delimiters and Unicode-fold keyword guards over
// sql.ProsaASCIIWord(), while shared static tokens come from sql/lex.prosa.
func Scanner(cur *cursor.Reader) *scan.Scanner {
	rules := sql.QuotedNameRules(BacktickNameToken, '`', '`')
	rules = append(rules, sql.LexRule{
		Kind: scan.TokenType(StraightJoinToken),
		Rule: mysqlStraightJoinRule,
	})
	rules = append(rules, mysqlCompoundWhereRules...)
	return sql.Scanner(cur, append(rules, sql.ArithmeticOperatorRules()...)...)
}

// Builders retains shared nodes and snapshot-backed names, including raw quotes.
func Builders(snapshot *sql.Snapshot) p.Builders[tree.Node] {
	return sql.Builders(snapshot, func(b p.Build[tree.Node]) (tree.Node, error) {
		if b.Kind == LimitKind {
			n := &Limit{info: tree.NewEnvelope(b.Kind, b.Span)}
			for _, f := range b.Fields {
				if len(f.Nodes) != 1 {
					return nil, fmt.Errorf("mysql: invalid LIMIT field")
				}
				x, ok := f.Nodes[0].(*sql.Lexeme)
				if !ok {
					return nil, fmt.Errorf("mysql: invalid LIMIT value")
				}
				if f.Name == "count" {
					n.count = x
				}
				if f.Name == "offset" {
					n.offset = x
				}
			}
			if n.count == nil {
				return nil, fmt.Errorf("mysql: missing LIMIT count")
			}
			return n, nil
		}
		if b.Kind != StraightJoinKind {
			return nil, fmt.Errorf("mysql: unknown node %q", b.Kind)
		}

		n := &StraightJoin{info: tree.NewEnvelope(b.Kind, b.Span)}
		for _, f := range b.Fields {
			if len(f.Nodes) != 1 {
				return nil, fmt.Errorf("mysql: invalid %s field", f.Name)
			}
			switch f.Name {
			case "table":
				n.table, _ = f.Nodes[0].(*sql.Table)
			case "condition":
				condition, ok := f.Nodes[0].(*sql.Comparison)
				if !ok || condition == nil {
					return nil, fmt.Errorf("mysql: invalid condition")
				}
				n.condition = condition
			default:
				return nil, fmt.Errorf("mysql: unknown field %q", f.Name)
			}
		}

		if n.table == nil {
			return nil, fmt.Errorf("mysql: missing table")
		}
		return n, nil
	}, sql.TokenDecoder{Kind: BacktickNameToken, Quoted: true,
		Decode: func(raw string) string { return strings.ReplaceAll(raw[1:len(raw)-1], "``", "`") }})
}

// Engine compiles a fresh grammar and binds construction to one snapshot.
func Engine(snapshot *sql.Snapshot) (*p.Engine[tree.Node], error) {
	if snapshot == nil || snapshot.ID() == "" {
		return nil, fmt.Errorf("mysql: snapshot requires a source ID")
	}
	return p.Configure(Grammar(), Builders(snapshot), p.Limits{})
}

// Parse returns operational errors separately from syntax diagnostic trees.
func Parse(snapshot *sql.Snapshot) (tree.Node, error) {
	engine, source, state, err := bind(snapshot)
	if err != nil {
		return nil, err
	}
	root, status, err := engine.Start(source, state).Run()
	if err == nil && status != p.Done {
		return nil, fmt.Errorf("mysql: complete input paused")
	}
	return root, err
}

// EditBinding binds a fresh MySQL parser and final source to a LeafKit revision.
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

// Print renders set operations and uses ANSI identifier quotes in the fixed mode, retaining STRAIGHT_JOIN.
// The portable core printer rejects this join instead of erasing its semantics.
func Print(root tree.Node) (string, error) {
	return sql.PrintWithGroupedSetOperations(root, func(n tree.Node, recur func(tree.Node) (string, error)) (string, error) {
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
		join, ok := n.(*StraightJoin)
		if !ok {
			return "", fmt.Errorf("mysql: cannot print %q", n.Info().Kind)
		}
		table, err := recur(join.Table())
		if err != nil {
			return "", err
		}
		text := "STRAIGHT_JOIN " + table
		if join.Condition() != nil {
			condition, err := recur(join.Condition())
			if err != nil {
				return "", err
			}
			text += " ON " + condition
		}
		return text, nil
	})
}
