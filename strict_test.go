package leafkitparsers_test

import (
	"errors"
	"fmt"
	"io"
	"iter"
	"testing"

	parsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit/tree"
)

// fakeGrammar is a Grammar-level parser that yields fixed events and an
// optional final error instead of an EndEvent.
type fakeGrammar struct {
	events []parsers.Event
	err    error
}

func (f fakeGrammar) Parse(io.Reader) iter.Seq2[parsers.Event, error] {
	return func(yield func(parsers.Event, error) bool) {
		for _, event := range f.events {
			if !yield(event, nil) {
				return
			}
		}
		if f.err != nil {
			yield(parsers.Event{}, f.err)
			return
		}
		yield(parsers.Event{Kind: parsers.EndEvent, Revision: "sha256:fake"}, nil)
	}
}

type fakeNode struct{}

func (fakeNode) Info() tree.Envelope         { return tree.Envelope{Kind: "fake:file"} }
func (fakeNode) Child(int) (tree.Node, bool) { return nil, false }

var errEngine = fmt.Errorf("fake engine: %w", errors.New("limit"))

func token(start, end int64) parsers.Event {
	tok := parsers.Token{Kind: "fake:word", Class: parsers.ClassIdentifier, Start: start, End: end}
	return parsers.Event{Kind: parsers.TokenEvent, Token: tok}
}

func diagnostic(stage parsers.Stage) parsers.Event {
	return parsers.Event{Kind: parsers.DiagnosticEvent, Diagnostic: parsers.Diagnostic{Code: "fake:problem", Stage: stage, Start: 0, End: 1}}
}

var treeEvent = parsers.Event{Kind: parsers.TreeEvent, Tree: fakeNode{}}

type item struct {
	event parsers.Event
	err   error
}

func drain(seq iter.Seq2[parsers.Event, error]) []item {
	var items []item
	for event, err := range seq {
		items = append(items, item{event, err})
	}
	return items
}

func TestStrict(t *testing.T) {
	end := parsers.Event{Kind: parsers.EndEvent, Revision: "sha256:fake"}
	tests := []struct {
		name    string
		grammar fakeGrammar
		events  []parsers.Event
		check   func(error) bool
	}{
		{
			name:    "clean success",
			grammar: fakeGrammar{events: []parsers.Event{token(0, 1), token(1, 2), treeEvent}},
			events:  []parsers.Event{token(0, 1), token(1, 2), treeEvent, end},
			check:   func(err error) bool { return err == nil },
		},
		{
			name:    "diagnostics only",
			grammar: fakeGrammar{events: []parsers.Event{token(0, 1), diagnostic(parsers.Lexical), token(1, 2), diagnostic(parsers.Syntax), treeEvent}},
			events:  []parsers.Event{token(0, 1), diagnostic(parsers.Lexical), token(1, 2), diagnostic(parsers.Syntax), treeEvent},
			check: func(err error) bool {
				var notValid *parsers.NotValidError
				return errors.Is(err, parsers.ErrNotValid) && errors.As(err, &notValid) &&
					*notValid == parsers.NotValidError{Revision: "sha256:fake", Diagnostics: 2}
			},
		},
		{
			name:    "engine error only",
			grammar: fakeGrammar{events: []parsers.Event{token(0, 1), token(1, 2)}, err: errEngine},
			events:  []parsers.Event{token(0, 1), token(1, 2)},
			check:   func(err error) bool { return err == errEngine },
		},
		{
			name:    "diagnostics with an engine error",
			grammar: fakeGrammar{events: []parsers.Event{token(0, 1), diagnostic(parsers.Lexical), token(1, 2)}, err: errEngine},
			events:  []parsers.Event{token(0, 1), diagnostic(parsers.Lexical), token(1, 2)},
			check:   func(err error) bool { return err == errEngine && !errors.Is(err, parsers.ErrNotValid) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items := drain(parsers.NewStrict(tt.grammar).Parse(nil))
			var events []parsers.Event
			var final error
			for i, it := range items {
				if it.err != nil {
					if i != len(items)-1 {
						t.Fatalf("error %v at item %d of %d", it.err, i, len(items))
					}
					final = it.err
					continue
				}
				events = append(events, it.event)
			}
			if fmt.Sprint(events) != fmt.Sprint(tt.events) {
				t.Errorf("events\n got: %v\nwant: %v", events, tt.events)
			}
			if !tt.check(final) {
				t.Errorf("final error %v", final)
			}
		})
	}
}

func TestStrictStopsEarly(t *testing.T) {
	grammar := fakeGrammar{events: []parsers.Event{token(0, 1), diagnostic(parsers.Syntax), treeEvent}}
	for range parsers.NewStrict(grammar).Parse(nil) {
		break // a second yield after false would panic
	}
}

func TestCollect(t *testing.T) {
	grammar := fakeGrammar{events: []parsers.Event{token(0, 1), diagnostic(parsers.Syntax), treeEvent}}
	result, err := parsers.Collect(grammar.Parse(nil))
	if err != nil || len(result.Tokens) != 1 || len(result.Diagnostics) != 1 || result.Tree == nil || result.Revision != "sha256:fake" {
		t.Fatalf("Collect = %+v, %v", result, err)
	}

	result, err = parsers.Collect(parsers.NewStrict(grammar).Parse(nil))
	if !errors.Is(err, parsers.ErrNotValid) || result.Revision != "sha256:fake" || result.Tree == nil {
		t.Fatalf("Collect(Strict) = %+v, %v", result, err)
	}

	result, err = parsers.Collect(fakeGrammar{events: []parsers.Event{token(0, 1)}, err: errEngine}.Parse(nil))
	if err != errEngine || len(result.Tokens) != 1 || result.Revision != "" {
		t.Fatalf("Collect(error) = %+v, %v", result, err)
	}
}

func TestClassValid(t *testing.T) {
	for _, class := range parsers.Classes() {
		if !class.Valid() {
			t.Errorf("%q is not valid", class)
		}
	}
	if parsers.Class("").Valid() || parsers.Class("word").Valid() {
		t.Error("an unknown class is valid")
	}
}
