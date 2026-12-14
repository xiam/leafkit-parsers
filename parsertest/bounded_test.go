package parsertest

import (
	"errors"
	"fmt"
	"io"
	"iter"
	"strings"
	"testing"

	parsers "github.com/xiam/leafkit-parsers"
)

const fakeLimit = 64

var errFakeTooLarge = errors.New("fake: input is over the limit")

// boundedParser reads its whole input, up to fakeLimit + 1 bytes, and then
// yields one token per 8 bytes. Each flag breaks one rule of the contract
// for a parser with a size limit.
type boundedParser struct {
	readAll        bool // read the whole input, ignoring the limit
	acceptOver     bool // accept input over the limit
	endAfterError  bool // yield an EndEvent after the size-limit error
	readAfterStop  bool // read once more after the caller stops
	yieldAfterStop bool // yield once more after the caller stops
}

func (b boundedParser) Parse(r io.Reader) iter.Seq2[parsers.Event, error] {
	return func(yield func(parsers.Event, error) bool) {
		source := r
		if !b.readAll {
			source = io.LimitReader(r, fakeLimit+1)
		}
		input, err := io.ReadAll(source)
		if err != nil {
			yield(parsers.Event{}, fmt.Errorf("fake: read input: %w", err))
			return
		}
		if len(input) > fakeLimit && !b.acceptOver {
			if !yield(parsers.Event{}, fmt.Errorf("fake: %w", errFakeTooLarge)) {
				return
			}
			if b.endAfterError {
				yield(parsers.Event{Kind: parsers.EndEvent, Revision: Revision(input)}, nil)
			}
			return
		}
		for start := 0; start < len(input); start += 8 {
			token := parsers.Token{Kind: "fake:chunk", Class: parsers.ClassText, Start: int64(start), End: int64(min(start+8, len(input)))}
			if !yield(parsers.Event{Kind: parsers.TokenEvent, Token: token}, nil) {
				if b.readAfterStop {
					r.Read(make([]byte, 1))
				}
				if b.yieldAfterStop {
					yield(parsers.Event{Kind: parsers.TokenEvent, Token: token}, nil)
				}
				return
			}
		}
		yield(parsers.Event{Kind: parsers.EndEvent, Revision: Revision(input)}, nil)
	}
}

func newBounded(b boundedParser) parsers.Constructor {
	return func(config parsers.Config) (parsers.Parser, error) {
		if config.Level != parsers.Tokens {
			return nil, fmt.Errorf("fake: %w: %v", parsers.ErrUnsupportedLevel, config.Level)
		}
		return b, nil
	}
}

var boundedSamples = [][]byte{
	[]byte(""),
	[]byte("a short sample"),
	[]byte("a sample of exactly sixty-four bytes, which is the fake's limit."),
	{0, 0xff, 0xfe, '\n'},
}

func boundedOptions() Options {
	return Options{Samples: boundedSamples, MaxInputBytes: fakeLimit, ErrInputTooLarge: errFakeTooLarge}
}

func TestRunWithALimit(t *testing.T) {
	if n := len(boundedSamples[2]); n != fakeLimit {
		t.Fatalf("the limit sample has %d bytes, want %d", n, fakeLimit)
	}
	Run(t, newBounded(boundedParser{}), boundedOptions())
}

// recorder is a testing.TB that keeps failures instead of failing the test.
// Fatal stops the check with a panic that record recovers.
type recorder struct {
	testing.TB
	failures []string
}

type fatal struct{}

func (r *recorder) Helper() {}

func (r *recorder) Error(args ...any) { r.failures = append(r.failures, fmt.Sprint(args...)) }

func (r *recorder) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

func (r *recorder) Fatal(args ...any) {
	r.Error(args...)
	panic(fatal{})
}

func (r *recorder) Fatalf(format string, args ...any) {
	r.Errorf(format, args...)
	panic(fatal{})
}

// record runs check with a recorder and returns its failures, joined.
func record(tb testing.TB, check func(testing.TB)) (failures string) {
	r := &recorder{TB: tb}
	defer func() {
		if v := recover(); v != nil {
			if _, ok := v.(fatal); !ok {
				panic(v)
			}
		}
		failures = strings.Join(r.failures, "\n")
	}()
	check(r)
	return ""
}

func TestLimitChecks(t *testing.T) {
	unit := []byte("unit\n")
	tests := []struct {
		name   string
		parser boundedParser
		want   string // a substring of the failures; empty means none
	}{
		{"a correct parser", boundedParser{}, ""},
		{"input over the limit accepted", boundedParser{acceptOver: true}, "want an error that matches"},
		{"an EndEvent after the error", boundedParser{endAfterError: true}, "an item followed the error"},
		{"the whole input read", boundedParser{readAll: true}, "more than its limit of 64 plus one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := record(t, func(tb testing.TB) {
				checkLimit(tb, parsers.Tokens, tt.parser, unit, fakeLimit, errFakeTooLarge)
			})
			switch {
			case tt.want == "" && got != "":
				t.Fatalf("a correct parser failed:\n%s", got)
			case !strings.Contains(got, tt.want):
				t.Fatalf("failures %q, want one that contains %q", got, tt.want)
			}
		})
	}
}

func TestLimitAtExactlyTheLimit(t *testing.T) {
	// A parser whose real limit is one byte lower fails the check at the
	// limit.
	tight := newBounded(boundedParser{})
	got := record(t, func(tb testing.TB) {
		parser, _ := tight(parsers.Config{Level: parsers.Tokens})
		checkLimit(tb, parsers.Tokens, parser, []byte("x"), fakeLimit+1, errFakeTooLarge)
	})
	if !strings.Contains(got, "an input of exactly 65 bytes yielded") {
		t.Fatalf("failures %q, want the input at the limit to fail", got)
	}
}

func TestEarlyStopWithALimit(t *testing.T) {
	input := []byte(strings.Repeat("x", fakeLimit/2))
	tests := []struct {
		name   string
		parser boundedParser
		want   string
	}{
		{"a correct parser", boundedParser{}, ""},
		{"a read after the stop", boundedParser{readAfterStop: true}, "after the caller stopped"},
		{"an item after the stop", boundedParser{yieldAfterStop: true}, "yielded after the caller stopped"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := earlyStopBounded(tt.parser, input, fakeLimit)
			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("a correct parser failed: %v", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Fatalf("got %v, want an error that contains %q", err, tt.want)
			}
		})
	}
	// The check without a limit rejects the same correct parser: it read
	// the whole input before its first event.
	if err := earlyStop(boundedParser{}, input); err == nil || !strings.Contains(err.Error(), "before its first event") {
		t.Fatalf("the check without a limit accepted a parser that buffers: %v", err)
	}
	// A parser that reads more than the limit plus one before its first
	// event fails.
	far := []byte(strings.Repeat("x", 4*fakeLimit))
	if err := earlyStopBounded(boundedParser{readAll: true, acceptOver: true}, far, fakeLimit); err == nil || !strings.Contains(err.Error(), "plus one") {
		t.Fatalf("a parser that read past its limit passed: %v", err)
	}
}

func TestBoundedOptionsAreChecked(t *testing.T) {
	tests := []struct {
		name    string
		options Options
		want    string
	}{
		{"complete", boundedOptions(), ""},
		{"no error", Options{Samples: boundedSamples, MaxInputBytes: fakeLimit}, "ErrInputTooLarge is nil"},
		{"negative limit", Options{Samples: boundedSamples, MaxInputBytes: -1, ErrInputTooLarge: errFakeTooLarge}, "MaxInputBytes is -1"},
		{"a sample over the limit", Options{Samples: [][]byte{make([]byte, fakeLimit+1)}, MaxInputBytes: fakeLimit, ErrInputTooLarge: errFakeTooLarge}, "sample 0 has 65 bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := record(t, func(tb testing.TB) { checkBoundedOptions(tb, tt.options) })
			switch {
			case tt.want == "" && got != "":
				t.Fatalf("complete options failed: %s", got)
			case !strings.Contains(got, tt.want):
				t.Fatalf("failures %q, want one that contains %q", got, tt.want)
			}
		})
	}
}

// FuzzWithinALimit checks that FuzzWithin cuts inputs to the limit: the seed
// is over the limit, and the fake parser fails on it.
func FuzzWithinALimit(f *testing.F) {
	FuzzWithin(f, newBounded(boundedParser{}), [][]byte{[]byte(strings.Repeat("seed ", fakeLimit))}, fakeLimit)
}
