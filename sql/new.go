package sql

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"iter"
	"strings"

	scan "github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	parsers "github.com/xiam/leafkit-parsers"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

const (
	// UnknownToken is the kind of a byte that no scanner rule recognizes.
	// Each such token holds one rune, or one byte of invalid UTF-8.
	UnknownToken p.TokenKind = "sql:unknown"

	// SyntaxDiagnostic is the code of a diagnostic from the grammar.
	SyntaxDiagnostic = "sql:syntax"

	// MaxTokenBytes is the longest token that the Tokens level always
	// accepts.
	MaxTokenBytes = 1 << 20
	// MaxRetainedBytes bounds the input that the Tokens level keeps: the
	// token being read, the three tokens before it, which the scanner keeps
	// for context, and the cursor's read-ahead. Four tokens of MaxTokenBytes
	// fit. A token that would need more yields an error that matches
	// parsers.ErrTokenTooLarge. The Grammar and Strict levels keep the whole
	// input and have no such bound.
	MaxRetainedBytes = 4*MaxTokenBytes + 1<<20
)

// Dialect describes one SQL package to NewDialect.
type Dialect struct {
	// Name prefixes errors, for example "postgresql".
	Name string
	// Scanner builds the package's scanner over a cursor.
	Scanner func(*cursor.Reader) *scan.Scanner
	// Parse is the package's existing Parse function.
	Parse func(*Snapshot) (tree.Node, error)
	// Classes maps the dialect's own token kinds to shared classes. A kind
	// whose name after the prefix is upper case, such as "postgres:LIMIT", is
	// a keyword and needs no entry.
	Classes map[p.TokenKind]parsers.Class
}

// New returns a parser for the shared SQL core at the configured level. It
// provides Tokens, Grammar and Strict; Recognize returns
// parsers.ErrUnsupportedLevel.
func New(config parsers.Config) (parsers.Parser, error) {
	return NewDialect(Dialect{Name: "sql", Scanner: func(cur *cursor.Reader) *scan.Scanner { return Scanner(cur) }, Parse: Parse}, config)
}

// NewDialect returns a parser for a SQL package at the configured level. The
// dialect packages' New functions call it.
func NewDialect(dialect Dialect, config parsers.Config) (parsers.Parser, error) {
	switch config.Level {
	case parsers.Tokens:
		return &sqlParser{dialect: dialect}, nil
	case parsers.Grammar:
		return &sqlParser{dialect: dialect, grammar: true}, nil
	case parsers.Strict:
		return parsers.NewStrict(&sqlParser{dialect: dialect, grammar: true}), nil
	default:
		return nil, fmt.Errorf("%s: %w: %v", dialect.Name, parsers.ErrUnsupportedLevel, config.Level)
	}
}

type sqlParser struct {
	dialect Dialect
	grammar bool
}

// input passes every byte read to the revision hash and, at the grammar
// levels, to a copy of the text. It keeps the reader's error, so that the
// sequence can tell a reader failure from a scanner failure.
type input struct {
	r    io.Reader
	hash hash.Hash
	text *bytes.Buffer
	err  error
}

func (in *input) Read(buf []byte) (int, error) {
	n, err := in.r.Read(buf)
	if n > 0 {
		in.hash.Write(buf[:n])
		if in.text != nil {
			in.text.Write(buf[:n])
		}
	}
	if err != nil && err != io.EOF {
		in.err = err
	}
	return n, err
}

func (in *input) revision() string {
	return "sha256:" + hex.EncodeToString(in.hash.Sum(nil))
}

func (s *sqlParser) Parse(r io.Reader) iter.Seq2[parsers.Event, error] {
	return func(yield func(parsers.Event, error) bool) {
		in := &input{r: r, hash: sha256.New()}
		var cur *cursor.Reader
		if s.grammar {
			in.text = &bytes.Buffer{}
			cur = cursor.NewReader(in)
		} else {
			cur = cursor.NewReader(in, cursor.WithMaxRetained(MaxRetainedBytes))
		}
		scanner := s.dialect.Scanner(cur)
		for {
			tok, err := scanner.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				yield(parsers.Event{}, s.scanError(in, err))
				return
			}
			token, diagnostic := s.token(tok)
			if !yield(parsers.Event{Kind: parsers.TokenEvent, Token: token}, nil) {
				return
			}
			if diagnostic != nil && !yield(parsers.Event{Kind: parsers.DiagnosticEvent, Diagnostic: *diagnostic}, nil) {
				return
			}
		}

		revision := in.revision()
		if s.grammar {
			root, err := s.dialect.Parse(NewSnapshot(tree.SourceID(revision), in.text.String()))
			if err != nil {
				yield(parsers.Event{}, fmt.Errorf("%s: grammar engine: %w", s.dialect.Name, err))
				return
			}
			for _, node := range Diagnostics(root) {
				if !yield(parsers.Event{Kind: parsers.DiagnosticEvent, Diagnostic: syntaxDiagnostic(node)}, nil) {
					return
				}
			}
			if !yield(parsers.Event{Kind: parsers.TreeEvent, Tree: root}, nil) {
				return
			}
		}
		yield(parsers.Event{Kind: parsers.EndEvent, Revision: revision}, nil)
	}
}

func (s *sqlParser) scanError(in *input, err error) error {
	switch {
	case in.err != nil && errors.Is(err, in.err):
		return fmt.Errorf("%s: read input: %w", s.dialect.Name, err)
	case errors.Is(err, cursor.ErrRetentionExceeded):
		return fmt.Errorf("%s: %w: a token needs more than %d retained bytes: %w", s.dialect.Name, parsers.ErrTokenTooLarge, MaxRetainedBytes, err)
	default:
		return fmt.Errorf("%s: scan: %w", s.dialect.Name, err)
	}
}

func (s *sqlParser) token(tok *scan.Token) (parsers.Token, *parsers.Diagnostic) {
	span := tok.Span()
	token := parsers.Token{
		Kind:  string(tok.Type()),
		Start: int64(span.Start().ByteOffset()),
		End:   int64(span.End().ByteOffset()),
	}
	if tok.Type() == scan.TokenTypeUnknown {
		token.Kind = string(UnknownToken)
	}
	token.Class = s.class(p.TokenKind(token.Kind))

	var message string
	switch p.TokenKind(token.Kind) {
	case UnterminatedStringToken:
		message = "string is not terminated"
	case UnterminatedNameToken:
		message = "quoted name is not terminated"
	default:
		return token, nil
	}
	return token, &parsers.Diagnostic{
		Code:    token.Kind,
		Stage:   parsers.Lexical,
		Start:   token.Start,
		End:     token.End,
		Message: message,
	}
}

var coreClasses = map[p.TokenKind]parsers.Class{
	"sql:space":             parsers.ClassSpace,
	"sql:comment":           parsers.ClassComment,
	NameToken:               parsers.ClassIdentifier,
	QuotedNameToken:         parsers.ClassIdentifier,
	UnterminatedNameToken:   parsers.ClassIdentifier,
	StringToken:             parsers.ClassString,
	UnterminatedStringToken: parsers.ClassString,
	NumberToken:             parsers.ClassNumber,
	UnknownToken:            parsers.ClassOther,
	Symbol("("):             parsers.ClassOpen,
	Symbol(")"):             parsers.ClassClose,
	Symbol(","):             parsers.ClassSeparator,
	Symbol(";"):             parsers.ClassSeparator,
	Symbol("."):             parsers.ClassSeparator,
}

// class maps a token kind to its shared class. Symbols that are not
// brackets or separators are operators.
func (s *sqlParser) class(kind p.TokenKind) parsers.Class {
	if class, ok := coreClasses[kind]; ok {
		return class
	}
	if class, ok := s.dialect.Classes[kind]; ok {
		return class
	}
	_, name, _ := strings.Cut(string(kind), ":")
	switch {
	case isKeyword(name):
		return parsers.ClassKeyword
	case isOperator(name):
		return parsers.ClassOperator
	default:
		return parsers.ClassOther
	}
}

func isKeyword(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if (r < 'A' || r > 'Z') && r != '_' {
			return false
		}
	}
	return true
}

func isOperator(name string) bool {
	if name == "" {
		return false
	}
	return strings.Trim(name, "<>=!*+-/%") == ""
}

func syntaxDiagnostic(node *p.ErrorNode) parsers.Diagnostic {
	problem := node.Problem()
	message := "unexpected end of input"
	if !problem.Found.End {
		message = fmt.Sprintf("unexpected %s %q", problem.Found.Token.Kind, problem.Found.Token.Text)
	}
	return parsers.Diagnostic{
		Code:    SyntaxDiagnostic,
		Stage:   parsers.Syntax,
		Start:   int64(problem.Span.Start),
		End:     int64(problem.Span.End),
		Message: message,
	}
}
