// Package prosaproof provides a mechanically generated Python 3.12.3 grammar
// parser driven by unmodified pinned upstream CPython Grammar/python.gram via
// the strictly language-neutral Prosa peg2prosa and generate-go toolchain.
//
// It shares Prosa/ByteScan lexical rules with github.com/xiam/leafkit-parsers/python
// via python/internal/pylex, backs python.New at Grammar and Strict, and retains
// its standalone proof API. No incremental editor recovery credit is claimed.
package prosaproof

//go:generate sh ../../tools/prosa.sh generate-go -in python_proof_entry.prosa -select PythonFile -out python_proof_gen.go -package prosaproof -bindings python_proof.bindings.json -choice-policy first

import (
	"errors"
	"fmt"
	"sync"

	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

const (
	// PinnedCPythonTag is the exact upstream CPython release tag whose
	// unmodified Grammar/python.gram generated this package.
	PinnedCPythonTag = "v3.12.3"
	// PinnedGrammarSHA256 is the SHA-256 hex digest of unmodified CPython
	// v3.12.3 Grammar/python.gram.
	PinnedGrammarSHA256 = "d7aa9691655c941c4db497fe4461fc033b6e958b8aa39644ebdd0e2a214ab883"
)

// CPythonVersion represents Python's sys.version_info[:5] exact release tuple.
type CPythonVersion struct {
	Major        int    `json:"major"`
	Minor        int    `json:"minor"`
	Micro        int    `json:"micro"`
	ReleaseLevel string `json:"releaselevel"`
	Serial       int    `json:"serial"`
}

func (v CPythonVersion) String() string {
	return fmt.Sprintf("%d.%d.%d-%s.%d", v.Major, v.Minor, v.Micro, v.ReleaseLevel, v.Serial)
}

// PinnedCPythonVersion is the exact CPython release tuple matching PinnedCPythonTag.
var PinnedCPythonVersion = CPythonVersion{
	Major:        3,
	Minor:        12,
	Micro:        3,
	ReleaseLevel: "final",
	Serial:       0,
}

// CheckOracleVersion verifies that a candidate CPython oracle interpreter
// matches PinnedCPythonVersion on all five sys.version_info fields
// (major, minor, micro, releaselevel, serial). Any mismatch — including a
// different patch release of the same minor version — fails closed before any
// differential corpus case executes.
func CheckOracleVersion(got CPythonVersion) error {
	if got != PinnedCPythonVersion {
		return fmt.Errorf("oracle CPython version mismatch: got %s, require exact pinned %s (%s)", got, PinnedCPythonVersion, PinnedCPythonTag)
	}
	return nil
}

// Outcome classifies a proof parse or differential comparison into explicit,
// non-overlapping buckets.
type Outcome string

const (
	OutcomeAccepted   Outcome = "accepted"
	OutcomeRejected   Outcome = "rejected"
	OutcomeOutOfSlice Outcome = "out-of-slice"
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

// Result reports the complete outcome of parsing one Python module with the
// mechanically generated CPython v3.12.3 proof parser.
type Result struct {
	Root          *Node
	Outcome       Outcome
	Diagnostics   []p.Problem
	Err           error
	TotalBytes    int
	ConsumedBytes int
	Tokens        int
}

// DefaultLimits returns LeafKit's finite default limits for the proof parser.
// Note: LeafKit's zero Limits uses the engine's finite default budget.
func DefaultLimits() p.Limits {
	return p.Limits{}
}

// tokenSource streams pre-scanned Python tokens (including zero-width virtual
// INDENT, DEDENT, synthetic NEWLINE, and ENDMARKER tokens) to LeafKit while
// satisfying LeafKit's strict (Byte, Virtual) mark-progression contract.
type indexedToken struct {
	tok  p.Token
	next p.Mark
}

type tokenSource struct {
	source  tree.SourceID
	items   []indexedToken
	byMark  map[p.Mark]int
	endByte int
}

func newTokenSource(source tree.SourceID, toks []p.Token, endByte int) *tokenSource {
	items := make([]indexedToken, len(toks))
	byMark := make(map[p.Mark]int, len(toks))
	cur := p.Mark{}
	for i, tok := range toks {
		var next p.Mark
		if tok.Span.End > cur.Byte {
			next = p.Mark{Byte: tok.Span.End, Virtual: 0}
		} else {
			next = p.Mark{Byte: cur.Byte, Virtual: cur.Virtual + 1}
		}
		byMark[cur] = i
		items[i] = indexedToken{tok: tok, next: next}
		cur = next
	}
	return &tokenSource{
		source:  source,
		items:   items,
		byMark:  byMark,
		endByte: endByte,
	}
}

func (s *tokenSource) Begin() (tree.SourceID, p.Mark) { return s.source, p.Mark{} }
func (*tokenSource) DiscardBefore(int)                {}

func (s *tokenSource) Read(m p.Mark, _ p.Request) (p.Read, error) {
	if idx, ok := s.byMark[m]; ok {
		it := s.items[idx]
		return p.Read{
			Status: p.TokenReady,
			Token:  it.tok,
			Next:   it.next,
		}, nil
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

func loadBaseGrammar() (p.Grammar, error) {
	baseGrammarOnce.Do(func() {
		rules := map[string]p.Rule{}
		if err := ProsaRegisterRules(rules); err != nil {
			baseGrammarErr = err
			return
		}
		baseGrammar = p.Grammar{
			Start: "ProsaPythonFile",
			Rules: rules,
		}
	})
	return baseGrammar, baseGrammarErr
}

func loadDefaultEngine() (*p.Engine[*Node], error) {
	defaultEngineOnce.Do(func() {
		g, err := loadBaseGrammar()
		if err != nil {
			defaultEngineErr = err
			return
		}
		defaultEngine, defaultEngineErr = p.Configure(g, proofBuilders(), DefaultLimits())
	})
	return defaultEngine, defaultEngineErr
}

// Parse parses one Python 3.12.3 module using DefaultLimits().
func Parse(src string) Result {
	return ParseWithLimits(src, DefaultLimits())
}

// ParseWithLimits parses one Python 3.12.3 module under explicit LeafKit limits.
func ParseWithLimits(src string, lim p.Limits) Result {
	return ParseSourceWithLimits("python", src, lim)
}

// ParseSourceWithLimits parses one Python 3.12.3 module with an explicit
// LeafKit source ID and limits.
func ParseSourceWithLimits(source tree.SourceID, src string, lim p.Limits) Result {
	res := Result{TotalBytes: len(src)}

	toks, err := SignificantTokens(source, src)
	if err != nil {
		res.Outcome = OutcomeRejected
		res.Err = err
		return res
	}
	res.Tokens = len(toks)
	for _, tk := range toks {
		if string(tk.Kind) == UnknownTokenKind {
			res.Outcome = OutcomeRejected
			res.Diagnostics = append(res.Diagnostics, p.Problem{
				Span:  tk.Span,
				Found: p.Look{Token: tk},
			})
			res.Err = fmt.Errorf("lexical error at byte %d: %q", tk.Span.Start, tk.Text)
			return res
		}
	}

	var eng *p.Engine[*Node]
	if lim == (p.Limits{}) {
		eng, err = loadDefaultEngine()
	} else {
		var g p.Grammar
		g, err = loadBaseGrammar()
		if err == nil {
			eng, err = p.Configure(g, proofBuilders(), lim)
		}
	}
	if err != nil {
		res.Outcome = OutcomeRejected
		res.Err = fmt.Errorf("configure engine: %w", err)
		return res
	}

	ts := newTokenSource(source, toks, len(src))
	root, status, runErr := eng.Start(ts, "").Run()
	if runErr != nil {
		var synErr *syntaxProblemError
		switch {
		case errors.Is(runErr, p.ErrLimit):
			res.Outcome = OutcomeLimit
			res.Err = runErr
		case errors.As(runErr, &synErr):
			res.Outcome = OutcomeRejected
			res.Diagnostics = append(res.Diagnostics, synErr.prob)
			res.Err = runErr
		default:
			res.Outcome = OutcomeRejected
			res.Err = runErr
		}
		return res
	}
	if status != p.Done || root == nil {
		res.Outcome = OutcomeRejected
		res.Err = fmt.Errorf("incomplete parse status=%v", status)
		return res
	}
	res.Root = root
	res.Outcome = OutcomeAccepted
	res.ConsumedBytes = len(src)
	return res
}
