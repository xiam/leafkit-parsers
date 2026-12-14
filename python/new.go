// Package python streams lossless lexical events and LeafKit grammar trees
// for UTF-8 Python source.
package python

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"iter"

	"github.com/xiam/bytescan/cursor"
	parsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/python/prosaproof"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

const (
	// MaxTokenBytes is the maximum size of a single token.
	MaxTokenBytes = 1 << 20

	// maxRetainedBytes bounds the cursor retention window: the scanner keeps up
	// to three previous context tokens plus the in-flight token.
	maxRetainedBytes = 4*MaxTokenBytes + 1<<20

	// SyntaxDiagnostic is the code of a diagnostic emitted by the grammar.
	SyntaxDiagnostic = "python:syntax"

	IdentifierKind   = "python:identifier"
	NumberKind       = "python:number"
	StringKind       = "python:string"
	BytesKind        = "python:bytes"
	CommentKind      = "python:comment"
	SpaceKind        = "python:space"
	NewlineKind      = "python:newline"
	ContinuationKind = "python:continuation"
	BOMKind          = "python:bom"
	IllegalKind      = "python:illegal"
	OpaqueKind       = "python:opaque"
)

// New returns a Python parser at the configured level. It provides Tokens,
// Grammar, and Strict; Recognize and unknown levels return an error matching
// parsers.ErrUnsupportedLevel.
func New(config parsers.Config) (parsers.Parser, error) {
	return newWithLimits(config, prosaproof.DefaultLimits())
}

func newWithLimits(config parsers.Config, lim p.Limits) (parsers.Parser, error) {
	switch config.Level {
	case parsers.Tokens:
		return parser{}, nil
	case parsers.Grammar:
		return parser{grammar: true, limits: lim}, nil
	case parsers.Strict:
		return parsers.NewStrict(parser{grammar: true, limits: lim}), nil
	default:
		return nil, fmt.Errorf("python: %w: %v", parsers.ErrUnsupportedLevel, config.Level)
	}
}

type parser struct {
	grammar bool
	limits  p.Limits
}

// errInputRead is returned to cursor.Reader instead of the raw underlying error
// so errors wrapping io.EOF are never normalized to a clean lexical EOF.
var errInputRead = errors.New("python: input read error")

// hashInput passes every byte read to the revision hash and, at grammar levels,
// buffers raw source bytes in parallel. It records any underlying reader error
// so scanner errors can be distinguished from I/O failures.
type hashInput struct {
	r    io.Reader
	hash hash.Hash
	text *bytes.Buffer
	err  error
}

func (in *hashInput) Read(buf []byte) (int, error) {
	if in.err != nil {
		return 0, errInputRead
	}
	n, err := in.r.Read(buf)
	if n > 0 {
		in.hash.Write(buf[:n])
		if in.text != nil {
			in.text.Write(buf[:n])
		}
	}
	if err != nil && err != io.EOF {
		in.err = err
		return n, errInputRead
	}
	return n, err
}

func (in *hashInput) revision() string {
	return "sha256:" + hex.EncodeToString(in.hash.Sum(nil))
}

func (pr parser) Parse(r io.Reader) iter.Seq2[parsers.Event, error] {
	return func(yield func(parsers.Event, error) bool) {
		in := &hashInput{r: r, hash: sha256.New()}
		if pr.grammar {
			in.text = &bytes.Buffer{}
		}
		cur := cursor.NewReader(in, cursor.WithMaxRetained(maxRetainedBytes))
		s := newLexer(cur, in)
		defer s.close()
		for {
			token, diag, ok, err := s.next()
			if err != nil {
				yield(parsers.Event{}, err)
				return
			}
			if !ok {
				break
			}
			if !yield(parsers.Event{Kind: parsers.TokenEvent, Token: token}, nil) {
				return
			}
			if diag.Code != "" && !yield(parsers.Event{
				Kind: parsers.DiagnosticEvent, Diagnostic: diag,
			}, nil) {
				return
			}
		}
		if in.err != nil {
			yield(parsers.Event{}, fmt.Errorf("python: read input: %w", in.err))
			return
		}
		revision := in.revision()
		if pr.grammar {
			src := in.text.String()
			res := prosaproof.ParseSourceWithLimits(tree.SourceID(revision), src, pr.limits)
			switch res.Outcome {
			case prosaproof.OutcomeAccepted:
				if !yield(parsers.Event{Kind: parsers.TreeEvent, Tree: res.Root}, nil) {
					return
				}
			case prosaproof.OutcomeLimit:
				yield(parsers.Event{}, fmt.Errorf("python: grammar engine: %w", res.Err))
				return
			default:
				diag := syntaxDiagnostic(res, int64(len(src)))
				if !yield(parsers.Event{Kind: parsers.DiagnosticEvent, Diagnostic: diag}, nil) {
					return
				}
			}
		}
		yield(parsers.Event{
			Kind: parsers.EndEvent, Revision: revision,
		}, nil)
	}
}

func syntaxDiagnostic(res prosaproof.Result, inputLen int64) parsers.Diagnostic {
	start := inputLen
	end := inputLen
	message := "syntax error"
	if len(res.Diagnostics) > 0 {
		prob := res.Diagnostics[0]
		start = clampOffset(int64(prob.Span.Start), 0, inputLen)
		end = clampOffset(int64(prob.Span.End), start, inputLen)
		switch {
		case prob.Found.End:
			message = "unexpected end of input"
		case string(prob.Found.Token.Kind) == prosaproof.UnknownTokenKind && res.Err != nil:
			message = res.Err.Error()
		default:
			message = fmt.Sprintf("unexpected %s %q", prob.Found.Token.Kind, prob.Found.Token.Text)
		}
	} else if res.Err != nil {
		message = res.Err.Error()
	}
	return parsers.Diagnostic{
		Code:    SyntaxDiagnostic,
		Stage:   parsers.Syntax,
		Start:   start,
		End:     end,
		Message: message,
	}
}

func clampOffset(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
