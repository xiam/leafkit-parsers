package markdown

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"iter"

	parsers "github.com/xiam/leafkit-parsers"
)

const (
	// UnterminatedDiagnostic is the code of the lexical diagnostic that
	// follows the token of an html-comment region with no end.
	UnterminatedDiagnostic = "markdown:unterminated-html-comment"
	// DroppedDiagnostic is the code of the lexical diagnostic that counts
	// the rejected candidates that are not listed, after MaxRejected.
	DroppedDiagnostic = "markdown:rejected-dropped"
)

// New returns a Markdown parser at the configured level. It provides only
// the Tokens level; every other level returns parsers.ErrUnsupportedLevel.
//
// The parser reads its whole input, up to MaxTextBytes plus one byte, before
// its first event, and lexes it with Lex. Each region becomes a token whose
// kind is the region kind with the prefix "markdown:". Input over
// MaxTextBytes yields an error that matches ErrTooLarge. The contract of the
// package lists the classes, the parts and the diagnostics.
func New(config parsers.Config) (parsers.Parser, error) {
	if config.Level != parsers.Tokens {
		return nil, fmt.Errorf("markdown: %w: %v", parsers.ErrUnsupportedLevel, config.Level)
	}
	return tokenParser{}, nil
}

type tokenParser struct{}

func (tokenParser) Parse(r io.Reader) iter.Seq2[parsers.Event, error] {
	return func(yield func(parsers.Event, error) bool) {
		text, err := io.ReadAll(io.LimitReader(r, MaxTextBytes+1))
		if err != nil {
			yield(parsers.Event{}, fmt.Errorf("markdown: read input: %w", err))
			return
		}
		if len(text) > MaxTextBytes {
			yield(parsers.Event{}, fmt.Errorf("markdown: %w: more than %d bytes", ErrTooLarge, MaxTextBytes))
			return
		}
		result, err := Lex(text)
		if err != nil {
			yield(parsers.Event{}, fmt.Errorf("markdown: %w", err))
			return
		}
		for _, region := range result.Regions {
			tok := regionToken(region)
			if !yield(parsers.Event{Kind: parsers.TokenEvent, Token: tok}, nil) {
				return
			}
			if region.Unterminated && !yield(parsers.Event{Kind: parsers.DiagnosticEvent, Diagnostic: unterminatedDiagnostic(region)}, nil) {
				return
			}
		}
		for _, rejected := range result.Rejected {
			if !yield(parsers.Event{Kind: parsers.DiagnosticEvent, Diagnostic: rejectedDiagnostic(rejected)}, nil) {
				return
			}
		}
		if result.RejectedDropped > 0 {
			end := int64(len(text))
			dropped := parsers.Diagnostic{
				Code:    DroppedDiagnostic,
				Stage:   parsers.Lexical,
				Start:   end,
				End:     end,
				Message: fmt.Sprintf("%d more rejected candidates are not listed", result.RejectedDropped),
			}
			if !yield(parsers.Event{Kind: parsers.DiagnosticEvent, Diagnostic: dropped}, nil) {
				return
			}
		}
		sum := sha256.Sum256(text)
		yield(parsers.Event{Kind: parsers.EndEvent, Revision: "sha256:" + hex.EncodeToString(sum[:])}, nil)
	}
}

// TokenKind returns the token kind of a region kind: "markdown:" and the
// region kind.
func TokenKind(kind Kind) string { return "markdown:" + string(kind) }

// RejectedCode returns the code of the lexical diagnostic of a rejected
// candidate: "markdown:", the kind that was tried, ":" and the reason.
func RejectedCode(kind Kind, reason Reason) string {
	return "markdown:" + string(kind) + ":" + string(reason)
}

// regionClasses maps each region kind to its shared class. A kind that is not
// in the map has class other: a tag, a link, an image and a definition.
var regionClasses = map[Kind]parsers.Class{
	Prose:       parsers.ClassText,
	FencedCode:  parsers.ClassString,
	InlineCode:  parsers.ClassString,
	HTMLComment: parsers.ClassComment,
}

func regionClass(kind Kind) parsers.Class {
	if c, ok := regionClasses[kind]; ok {
		return c
	}
	return parsers.ClassOther
}

func regionToken(region Region) parsers.Token {
	return parsers.Token{
		Kind:  TokenKind(region.Kind),
		Class: regionClass(region.Kind),
		Start: int64(region.Offset),
		End:   int64(region.Offset + region.Length),
		Parts: regionParts(region, nil),
	}
}

// regionParts appends the parts of region to out, in text order. Each inner
// region of the text part follows that part, as a part named with its token
// kind, and then come its own parts and inner regions.
func regionParts(region Region, out []parsers.Part) []parsers.Part {
	for _, part := range region.Parts {
		out = append(out, parsers.Part{Name: string(part.Kind), Start: int64(part.Offset), End: int64(part.Offset + part.Length)})
		if part.Kind != PartText {
			continue
		}
		for _, inner := range region.Inner {
			out = append(out, parsers.Part{Name: TokenKind(inner.Kind), Start: int64(inner.Offset), End: int64(inner.Offset + inner.Length)})
			out = regionParts(inner, out)
		}
	}
	return out
}

func unterminatedDiagnostic(region Region) parsers.Diagnostic {
	return parsers.Diagnostic{
		Code:    UnterminatedDiagnostic,
		Stage:   parsers.Lexical,
		Start:   int64(region.Offset),
		End:     int64(region.Offset + region.Length),
		Message: "the HTML comment has no end and runs to the end of the text",
	}
}

func rejectedDiagnostic(r Rejected) parsers.Diagnostic {
	return parsers.Diagnostic{
		Code:    RejectedCode(r.Kind, r.Reason),
		Stage:   parsers.Lexical,
		Start:   int64(r.Offset),
		End:     int64(r.Offset + r.Length),
		Message: fmt.Sprintf("%s candidate rejected: %s", r.Kind, r.Reason),
	}
}
