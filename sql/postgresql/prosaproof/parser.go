package prosaproof

//go:generate go run ../../../tools/pg18-keywords -kwlist ../testdata/pg18_kwlist.h -kwlist-out kwlist_gen.go
//go:generate sh ../../../tools/prosa.sh generate-go -lexical-only -in num_rules.prosa -out num_rules_gen.go -package prosaproof
//go:generate sh ../../../tools/prosa.sh generate-go -in pg18_proof_entry.prosa -select PG18Stmt -out pg18_proof_gen.go -package prosaproof -bindings pg18_proof.bindings.json -choice-policy longest

import (
	"errors"
	"fmt"
	"sync"

	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

// Outcome classifies a proof parse attempt into explicit, non-overlapping buckets.
type Outcome string

const (
	OutcomeAccepted   Outcome = "accepted"
	OutcomeRejected   Outcome = "rejected"
	OutcomeOutOfSlice Outcome = "out-of-slice"
	OutcomeActionOnly Outcome = "action-only"
	OutcomeLimit      Outcome = "limit"
	OutcomeMismatch   Outcome = "mismatch"
)

// Node is a concrete syntax tree node emitted by the generated LeafKit parser.
type Node struct {
	env      tree.Envelope
	tokens   []p.Token
	children []*Node
}

// Info returns the node's LeafKit envelope (kind and exact UTF-8 byte span).
func (n *Node) Info() tree.Envelope { return n.env }

// Child returns the i-th child node.
func (n *Node) Child(i int) (tree.Node, bool) {
	if i < 0 || i >= len(n.children) {
		return nil, false
	}
	return n.children[i], true
}

// Tokens returns a copy of the direct leaf tokens captured by n.
func (n *Node) Tokens() []p.Token { return append([]p.Token(nil), n.tokens...) }

// Children returns a copy of n's direct child nodes.
func (n *Node) Children() []*Node { return append([]*Node(nil), n.children...) }

// Result reports the complete outcome of parsing one SQL statement with the
// mechanically generated PostgreSQL 18 proof parser.
type Result struct {
	Root          *Node
	Outcome       Outcome
	Diagnostics   []p.Problem
	Err           error
	RecoveryNodes int
	TotalBytes    int
	ConsumedBytes int
}

// DefaultLimits returns LeafKit's finite default limits for the proof parser.
func DefaultLimits() p.Limits {
	return p.Limits{}
}

type tokenSource struct {
	source  tree.SourceID
	toks    []p.Token
	endByte int
}

func (s *tokenSource) Begin() (tree.SourceID, p.Mark) { return s.source, p.Mark{} }
func (*tokenSource) DiscardBefore(int)                {}

func (s *tokenSource) Read(m p.Mark, _ p.Request) (p.Read, error) {
	for _, tok := range s.toks {
		if tok.Span.Start >= m.Byte {
			return p.Read{
				Status: p.TokenReady,
				Token:  tok,
				Next:   p.Mark{Byte: tok.Span.End},
			}, nil
		}
	}
	return p.Read{
		Status: p.EndOfInput,
		Next:   p.Mark{Byte: s.endByte},
	}, nil
}

var (
	baseGrammarOnce   sync.Once
	baseGrammar       p.Grammar
	baseGrammarErr    error
	defaultEngineOnce sync.Once
	defaultEngine     *p.Engine[*Node]
	defaultEngineErr  error
)

type syntaxProblemError struct {
	prob p.Problem
}

func (e *syntaxProblemError) Error() string {
	return fmt.Sprintf("syntax error at byte %d: %v", e.prob.Span.Start, e.prob)
}

func proofBuilders() p.Builders[*Node] {
	return p.Builders[*Node]{
		Node: func(b p.Build[*Node]) (*Node, error) {
			var directToks []p.Token
			for i := 0; i < b.Tokens.Len(); i++ {
				tk, _ := b.Tokens.At(i)
				directToks = append(directToks, tk)
			}
			var kids []*Node
			for _, f := range b.Fields {
				kids = append(kids, f.Nodes...)
			}
			sp := b.Span
			hasSpan := false
			extend := func(cand tree.Span) {
				if cand.End <= cand.Start {
					return
				}
				if !hasSpan {
					sp = cand
					hasSpan = true
					return
				}
				if cand.Start < sp.Start {
					sp.Start = cand.Start
				}
				if cand.End > sp.End {
					sp.End = cand.End
				}
			}
			for _, tk := range directToks {
				extend(tk.Span)
			}
			for _, c := range kids {
				extend(c.env.Span)
			}
			return &Node{
				env:      tree.NewEnvelope(b.Kind, sp),
				tokens:   directToks,
				children: kids,
			}, nil
		},
		File: func(sp tree.Span, kids []*Node, _ []p.Trivia) (*Node, error) {
			return &Node{
				env:      tree.NewEnvelope("$file", sp),
				children: kids,
			}, nil
		},
		Error: func(_ string, prob p.Problem) (*Node, error) {
			return nil, &syntaxProblemError{prob: prob}
		},
	}
}

func proofEngine(limits p.Limits) (*p.Engine[*Node], error) {
	if limits == DefaultLimits() {
		defaultEngineOnce.Do(func() {
			g, err := proofGrammar()
			if err != nil {
				defaultEngineErr = err
				return
			}
			defaultEngine, defaultEngineErr = p.Configure(g, proofBuilders(), limits)
		})
		return defaultEngine, defaultEngineErr
	}
	g, err := proofGrammar()
	if err != nil {
		return nil, err
	}
	return p.Configure(g, proofBuilders(), limits)
}

func proofGrammar() (p.Grammar, error) {
	baseGrammarOnce.Do(func() {
		g := p.Grammar{
			Start: "PG18Stmt",
			Rules: map[string]p.Rule{
				"PG18Stmt": ProsaPG18Stmt(),
			},
		}
		if err := ProsaRegisterRules(g.Rules); err != nil {
			baseGrammarErr = err
			return
		}
		baseGrammar = g
	})
	return baseGrammar, baseGrammarErr
}

// Parse runs the mechanically generated full PostgreSQL 18 stmtmulti proof
// parser over sql using DefaultLimits. Empty and trivia-only scripts are
// accepted as an empty stmtmulti parse (matching PostgreSQL raw_parser);
// non-empty scripts are accepted only on complete consumption of all
// significant tokens with zero diagnostics and zero recovery nodes.
func Parse(sql string) Result {
	return ParseWithLimits(sql, DefaultLimits())
}

// ParseWithLimits runs the generated proof parser with caller-supplied LeafKit
// limits (for example p.Limits{Steps: 50_000_000} for heavier multi-statement
// scripts), separating parser.ErrLimit cleanly into OutcomeLimit.
func ParseWithLimits(sql string, limits p.Limits) Result {
	res := Result{TotalBytes: len(sql)}

	toks, err := SignificantTokens("sql", sql)
	if err != nil {
		res.Outcome = OutcomeRejected
		res.Err = err
		return res
	}
	if len(toks) == 0 {
		res.Root = &Node{
			env: tree.NewEnvelope("$file", tree.Span{Source: "sql", Start: 0, End: len(sql)}),
		}
		res.Outcome = OutcomeAccepted
		return res
	}
	for _, tok := range toks {
		if string(tok.Kind) == UnknownTokenKind && tok.Text == "\x00" {
			res.Outcome = OutcomeRejected
			res.Err = fmt.Errorf("lexical error at byte %d: %q", tok.Span.Start, tok.Text)
			return res
		}
	}
	for _, tok := range toks {
		if string(tok.Kind) == UnknownTokenKind {
			res.Outcome = OutcomeRejected
			res.Err = fmt.Errorf("lexical error at byte %d: %q", tok.Span.Start, tok.Text)
			return res
		}
	}

	engine, err := proofEngine(limits)
	if err != nil {
		res.Outcome = OutcomeRejected
		res.Err = err
		return res
	}

	lastEnd := toks[len(toks)-1].Span.End
	root, status, runErr := engine.Start(&tokenSource{
		source:  "sql",
		toks:    toks,
		endByte: len(sql),
	}, "").Run()

	var se *syntaxProblemError
	if errors.As(runErr, &se) {
		res.Diagnostics = []p.Problem{se.prob}
		res.RecoveryNodes = 1
	}
	res.Err = runErr

	if errors.Is(runErr, p.ErrLimit) {
		res.Outcome = OutcomeLimit
		return res
	}
	if runErr != nil || status != p.Done || root == nil || len(res.Diagnostics) != 0 || res.RecoveryNodes != 0 {
		res.Outcome = OutcomeRejected
		return res
	}

	stmtSpan := root.Info().Span
	if len(root.children) == 1 {
		stmtSpan = root.children[0].Info().Span
	}
	res.ConsumedBytes = stmtSpan.End
	if stmtSpan.End < lastEnd {
		res.Outcome = OutcomeRejected
		res.Err = fmt.Errorf("incomplete parse: consumed to byte %d, expected %d", stmtSpan.End, lastEnd)
		return res
	}

	res.Root = root
	res.Outcome = OutcomeAccepted
	return res
}
