package parsertest

import (
	"bytes"
	"io"
	"iter"
	"strings"
	"testing"

	parsers "github.com/xiam/leafkit-parsers"
)

// chunkParser yields one token per read. When readAfterStop is set, it reads
// once more after the caller stops, which the contract forbids.
type chunkParser struct{ readAfterStop bool }

func (c chunkParser) Parse(r io.Reader) iter.Seq2[parsers.Event, error] {
	return func(yield func(parsers.Event, error) bool) {
		buf := make([]byte, 64)
		var offset int64
		for {
			n, err := r.Read(buf)
			if n > 0 {
				token := parsers.Token{Kind: "test:chunk", Class: parsers.ClassText, Start: offset, End: offset + int64(n)}
				offset += int64(n)
				if !yield(parsers.Event{Kind: parsers.TokenEvent, Token: token}, nil) {
					if c.readAfterStop {
						r.Read(make([]byte, 1))
					}
					return
				}
			}
			if err == io.EOF {
				yield(parsers.Event{Kind: parsers.EndEvent}, nil)
				return
			}
			if err != nil {
				yield(parsers.Event{}, err)
				return
			}
		}
	}
}

func TestEarlyStop(t *testing.T) {
	input := bytes.Repeat([]byte("x"), 1<<16)
	if err := earlyStop(chunkParser{}, input); err != nil {
		t.Fatalf("a parser that stops at once failed: %v", err)
	}
	err := earlyStop(chunkParser{readAfterStop: true}, input)
	if err == nil || !strings.Contains(err.Error(), "after the caller stopped") {
		t.Fatalf("a parser that reads after the stop passed: %v", err)
	}
}
