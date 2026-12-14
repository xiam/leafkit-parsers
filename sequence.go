package leafkitparsers

import (
	"bytes"
	"errors"
	"io"
	"iter"
)

// ParseText is Parse over a byte slice.
func ParseText(p Parser, src []byte) iter.Seq2[Event, error] {
	return p.Parse(bytes.NewReader(src))
}

// Collect drains a sequence into one Result. It returns the first error
// together with the partial Result built so far. When the error is a
// *NotValidError, the Result keeps its revision.
func Collect(seq iter.Seq2[Event, error]) (Result, error) {
	var result Result
	for event, err := range seq {
		if err != nil {
			var notValid *NotValidError
			if errors.As(err, &notValid) {
				result.Revision = notValid.Revision
			}
			return result, err
		}
		switch event.Kind {
		case TokenEvent:
			result.Tokens = append(result.Tokens, event.Token)
		case DiagnosticEvent:
			result.Diagnostics = append(result.Diagnostics, event.Diagnostic)
		case VerdictEvent:
			result.Verdict = event.Verdict
		case TreeEvent:
			result.Tree = event.Tree
		case EndEvent:
			result.Revision = event.Revision
		}
	}
	return result, nil
}

// NewStrict implements the Strict level on top of a parser at the Grammar
// level. It passes every event and error through unchanged, except the
// EndEvent: when the sequence had diagnostics, a *NotValidError that carries
// the revision replaces the EndEvent. An error from the Grammar sequence,
// such as an engine refusal, takes precedence and is yielded unchanged.
func NewStrict(grammar Parser) Parser { return strict{grammar} }

type strict struct{ grammar Parser }

func (s strict) Parse(r io.Reader) iter.Seq2[Event, error] {
	return func(yield func(Event, error) bool) {
		diagnostics := 0
		for event, err := range s.grammar.Parse(r) {
			if err != nil {
				yield(Event{}, err)
				return
			}
			switch event.Kind {
			case DiagnosticEvent:
				diagnostics++
			case EndEvent:
				if diagnostics > 0 {
					yield(Event{}, &NotValidError{Revision: event.Revision, Diagnostics: diagnostics})
					return
				}
			}
			if !yield(event, nil) {
				return
			}
		}
	}
}
