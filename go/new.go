// Package goparser provides Go tokens: a parser that classifies every byte of
// a Go source file and has no grammar.
package goparser

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"iter"
	"sort"

	scan "github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	parsers "github.com/xiam/leafkit-parsers"
)

const (
	// MaxTokenBytes is the longest token that the parser always accepts.
	MaxTokenBytes = 1 << 20
	// MaxRetainedBytes bounds the input that the parser keeps: the token
	// being read, the three tokens before it, which the scanner keeps for
	// context, and the cursor's read-ahead. Four tokens of MaxTokenBytes fit.
	// A token that would need more yields an error that matches
	// parsers.ErrTokenTooLarge.
	MaxRetainedBytes = 4*MaxTokenBytes + 1<<20
)

// New returns a Go parser at the configured level. It provides Tokens only;
// every other level returns parsers.ErrUnsupportedLevel.
func New(config parsers.Config) (parsers.Parser, error) {
	if config.Level != parsers.Tokens {
		return nil, fmt.Errorf("go: %w: %v", parsers.ErrUnsupportedLevel, config.Level)
	}
	return goParser{}, nil
}

type goParser struct{}

// input passes every byte read to the revision hash. It keeps the reader's
// error, so that the sequence can tell a reader failure from a scanner
// failure.
type input struct {
	r    io.Reader
	hash hash.Hash
	err  error
}

func (in *input) Read(buf []byte) (int, error) {
	n, err := in.r.Read(buf)
	if n > 0 {
		in.hash.Write(buf[:n])
	}
	if err != nil && err != io.EOF {
		in.err = err
	}
	return n, err
}

// Parse yields the tokens of r and their lexical diagnostics. It inserts no
// semicolon.
func (goParser) Parse(r io.Reader) iter.Seq2[parsers.Event, error] {
	return func(yield func(parsers.Event, error) bool) {
		in := &input{r: r, hash: sha256.New()}
		cur := cursor.NewReader(in, cursor.WithMaxRetained(MaxRetainedBytes))
		scanner := newScanner(cur)
		for {
			tok, err := scanner.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				yield(parsers.Event{}, scanError(in, err))
				return
			}
			token, diags, err := classify(cur, tok)
			if err != nil {
				yield(parsers.Event{}, fmt.Errorf("go: token text: %w", err))
				return
			}
			if !yield(parsers.Event{Kind: parsers.TokenEvent, Token: token}, nil) {
				return
			}
			for _, d := range diags {
				if !yield(parsers.Event{Kind: parsers.DiagnosticEvent, Diagnostic: d}, nil) {
					return
				}
			}
		}
		yield(parsers.Event{Kind: parsers.EndEvent, Revision: "sha256:" + hex.EncodeToString(in.hash.Sum(nil))}, nil)
	}
}

func scanError(in *input, err error) error {
	switch {
	case in.err != nil && errors.Is(err, in.err):
		return fmt.Errorf("go: read input: %w", err)
	case errors.Is(err, cursor.ErrRetentionExceeded):
		return fmt.Errorf("go: %w: a token needs more than %d retained bytes: %w", parsers.ErrTokenTooLarge, MaxRetainedBytes, err)
	default:
		return fmt.Errorf("go: scan: %w", err)
	}
}

// classify turns a scanner token into a parser token and its diagnostics.
func classify(cur *cursor.Reader, tok *scan.Token) (parsers.Token, []parsers.Diagnostic, error) {
	span := tok.Span()
	token := parsers.Token{
		Start: int64(span.Start().ByteOffset()),
		End:   int64(span.End().ByteOffset()),
	}
	d := diagnostics{start: token.Start}

	switch tok.Type() {
	case lexTypeSpace:
		token.Kind = SpaceKind
	case lexTypeIdentifier:
		token.Kind = IdentifierKind
		if kind, ok := keywordKinds[tok.Text()]; ok {
			token.Kind = kind
		}
	case lexTypeOperator:
		token.Kind = operatorKinds[tok.Text()]
	case lexTypeNumber:
		token.Kind = d.checkNumber(tok.Text())
	default:
		// Literals, comments and unmatched runes need the exact bytes: the
		// token's text holds U+FFFD in place of invalid UTF-8.
		text, err := cur.SpanText(span)
		if err != nil {
			return token, nil, err
		}
		switch tok.Type() {
		case lexTypeString:
			token.Kind = StringKind
			d.checkQuoted(text, '"')
			d.checkBytes(text)
		case lexTypeRune:
			token.Kind = RuneKind
			d.checkQuoted(text, '\'')
			d.checkBytes(text)
		case lexTypeRawString:
			token.Kind = RawStringKind
			if len(text) < 2 || text[len(text)-1] != '`' {
				d.add(UnterminatedRawStringCode, 0, len(text), "raw string literal not terminated")
			}
			d.checkBytes(text)
		case lexTypeLineComment:
			token.Kind = LineCommentKind
			d.checkBytes(text)
		case lexTypeGeneralComment:
			token.Kind = GeneralCommentKind
			if len(text) < 4 || text[len(text)-2:] != "*/" {
				d.add(UnterminatedCommentCode, 0, len(text), "comment not terminated")
			}
			d.checkBytes(text)
		default:
			if token.Start == 0 && text == bom {
				token.Kind = BOMKind
				break
			}
			token.Kind = IllegalKind
			d.checkIllegal(text)
		}
	}
	token.Class = classes[token.Kind]
	if len(d.list) > 1 {
		sort.SliceStable(d.list, func(i, j int) bool { return d.list[i].Start < d.list[j].Start })
	}
	return token, d.list, nil
}
