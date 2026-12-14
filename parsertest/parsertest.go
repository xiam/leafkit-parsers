// Package parsertest checks that a language package satisfies the common
// parser contract. A language package's tests call Run with its New
// function, and a fuzz target calls Fuzz.
package parsertest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"iter"
	"runtime"
	"strings"
	"testing"

	parsers "github.com/xiam/leafkit-parsers"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

const (
	// LargeInputBytes is the size of the generated input of the memory
	// check.
	LargeInputBytes = 64 << 20
	// MaxPeakHeapBytes is the peak heap allowed while the Tokens level
	// scans the generated input.
	MaxPeakHeapBytes = 16 << 20
)

// Options configure Run.
type Options struct {
	// Samples are inputs in the language, well formed and malformed. Every
	// check runs on each of them. At least one is required.
	Samples [][]byte
	// Large is repeated to generate the input of the memory check, or of the
	// limit checks when MaxInputBytes is set. It must not open a token that
	// runs to the end of the input. The default is the first sample followed
	// by a line break.
	Large []byte
	// OtherKinds lists the token kinds that may have class other. When it
	// is set, a token of another kind with class other fails the check, so a
	// kind that the parser forgot to classify does not pass unnoticed.
	OtherKinds []string
	// MaxInputBytes declares that the parser accepts at most this many
	// bytes of input. Zero means no limit. When it is set, every sample must
	// be within the limit, the early-stop check allows the parser to read its
	// whole input before its first event, and the memory check is replaced by
	// the limit checks: an input of exactly MaxInputBytes succeeds, and an
	// input one byte over yields ErrInputTooLarge as its last item.
	MaxInputBytes int
	// ErrInputTooLarge is the error that the parser yields, wrapped, for
	// input over MaxInputBytes. It is required when MaxInputBytes is set.
	ErrInputTooLarge error
}

// Run checks the contract for every level that newParser provides. Its
// memory subtest scans LargeInputBytes at the Tokens level and is skipped
// when the race detector is on; run it in a pass without -race. For a parser
// with Options.MaxInputBytes, a limit subtest replaces the memory subtest.
func Run(t *testing.T, newParser parsers.Constructor, options Options) {
	t.Helper()
	if len(options.Samples) == 0 {
		t.Fatal("parsertest: Options.Samples is empty")
	}
	bounded := options.MaxInputBytes != 0
	if bounded {
		checkBoundedOptions(t, options)
	}
	levels := supportedLevels(t, newParser)

	for _, level := range levels {
		t.Run(level.String(), func(t *testing.T) {
			parser := mustNew(t, newParser, level)
			for i, sample := range options.Samples {
				events, err := Check(t, level, sample, parser.Parse(bytes.NewReader(sample)))
				checkOtherKinds(t, i, events, options.OtherKinds)
				if level == parsers.Tokens && err != nil {
					t.Errorf("sample %d: the Tokens level yielded an error: %v", i, err)
				}
				text, textErr := collectEvents(parsers.ParseText(parser, sample))
				if !sameEvents(events, err, text, textErr) {
					t.Errorf("sample %d: ParseText and Parse over a bytes.Reader differ", i)
				}
			}
			if bounded {
				checkEarlyStopBounded(t, parser, options.Samples, options.MaxInputBytes)
			} else {
				checkEarlyStop(t, parser, options.Samples)
			}
			checkReaderError(t, level, parser, options.Samples[0])
		})
	}

	if contains(levels, parsers.Grammar) {
		t.Run("strict-matches-grammar", func(t *testing.T) {
			checkStrict(t, newParser, options.Samples)
		})
	}

	if bounded {
		t.Run("limit", func(t *testing.T) {
			unit := options.Large
			if unit == nil {
				unit = append(bytes.Clone(options.Samples[0]), '\n')
			}
			for _, level := range levels {
				checkLimit(t, level, mustNew(t, newParser, level), unit, options.MaxInputBytes, options.ErrInputTooLarge)
			}
		})
		return
	}

	t.Run("memory", func(t *testing.T) {
		if raceEnabled {
			t.Skip("the memory check runs without the race detector: make check runs it in a separate pass")
		}
		large := options.Large
		if large == nil {
			large = append(bytes.Clone(options.Samples[0]), '\n')
		}
		checkMemory(t, mustNew(t, newParser, parsers.Tokens), large)
	})
}

// Fuzz checks that the Tokens level accepts arbitrary bytes: every input
// yields an exact partition and an EndEvent with the correct revision.
func Fuzz(f *testing.F, newParser parsers.Constructor, seeds [][]byte) {
	f.Helper()
	FuzzWithin(f, newParser, seeds, 0)
}

// FuzzWithin is Fuzz for a parser that accepts at most maxInputBytes of
// input: each input is cut to maxInputBytes before it is parsed. Zero means
// no limit, as in Fuzz.
func FuzzWithin(f *testing.F, newParser parsers.Constructor, seeds [][]byte, maxInputBytes int) {
	f.Helper()
	if maxInputBytes < 0 {
		f.Fatalf("parsertest: maxInputBytes is %d", maxInputBytes)
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Add([]byte{0, 0xff, 0xfe, '\n', 0xe2, 0x82})
	parser := mustNew(f, newParser, parsers.Tokens)
	f.Fuzz(func(t *testing.T, input []byte) {
		if maxInputBytes > 0 && len(input) > maxInputBytes {
			input = input[:maxInputBytes]
		}
		if _, err := Check(t, parsers.Tokens, input, parsers.ParseText(parser, input)); err != nil {
			t.Fatalf("the Tokens level yielded an error: %v", err)
		}
	})
}

// Check ranges over seq once and checks it against the contract for level
// and the input it reads. It returns the events and the final error.
func Check(tb testing.TB, level parsers.Level, input []byte, seq iter.Seq2[parsers.Event, error]) ([]parsers.Event, error) {
	tb.Helper()
	var (
		events  []parsers.Event
		final   error
		afterEr bool
	)
	for event, err := range seq {
		if final != nil {
			afterEr = true
		}
		if err != nil {
			final = err
			continue
		}
		events = append(events, event)
	}
	if afterEr {
		tb.Errorf("an item followed the error %v", final)
	}

	var (
		next         int64
		ends         int
		lastToken    = -1
		afterContent = -1
	)
	for i, event := range events {
		switch event.Kind {
		case parsers.TokenEvent:
			token := event.Token
			if token.Start != next || token.End <= token.Start || token.End > int64(len(input)) {
				tb.Fatalf("token %d %q covers [%d,%d); want it to start at %d and stay within %d bytes", i, token.Kind, token.Start, token.End, next, len(input))
			}
			next = token.End
			if !token.Class.Valid() {
				tb.Errorf("token %d %q has class %q, which is not a shared class", i, token.Kind, token.Class)
			}
			if prefix, name, ok := strings.Cut(token.Kind, ":"); !ok || prefix == "" || name == "" {
				tb.Errorf("token %d kind %q has no language prefix", i, token.Kind)
			}
			for _, part := range token.Parts {
				if part.Name == "" || part.Start < token.Start || part.End < part.Start || part.End > token.End {
					tb.Errorf("token %d has an invalid part %+v", i, part)
				}
			}
			lastToken = i
		case parsers.DiagnosticEvent:
			d := event.Diagnostic
			if d.Start < 0 || d.End < d.Start || d.End > int64(len(input)) {
				tb.Errorf("diagnostic %d %q covers [%d,%d) outside the input", i, d.Code, d.Start, d.End)
			}
			if d.Stage != parsers.Lexical && d.Stage != parsers.Syntax {
				tb.Errorf("diagnostic %d %q has stage %v", i, d.Code, d.Stage)
			}
			if d.Stage == parsers.Syntax && level != parsers.Grammar && level != parsers.Strict {
				tb.Errorf("diagnostic %d %q is a syntax diagnostic at the %v level", i, d.Code, level)
			}
		case parsers.VerdictEvent:
			if level != parsers.Recognize {
				tb.Errorf("event %d is a verdict at the %v level", i, level)
			}
			afterContent = i
		case parsers.TreeEvent:
			if level != parsers.Grammar && level != parsers.Strict {
				tb.Errorf("event %d is a tree at the %v level", i, level)
			}
			if event.Tree == nil {
				tb.Errorf("event %d is a nil tree", i)
			}
			afterContent = i
		case parsers.EndEvent:
			ends++
			if i != len(events)-1 {
				tb.Errorf("EndEvent %d is not the last event of %d", i, len(events))
			}
		default:
			tb.Errorf("event %d has kind %v", i, event.Kind)
		}
	}
	if afterContent >= 0 && afterContent < lastToken {
		tb.Errorf("a verdict or tree came before the last token")
	}

	if final != nil {
		if ends != 0 {
			tb.Errorf("a sequence that ended with an error also yielded an EndEvent")
		}
		return events, final
	}
	if ends != 1 {
		tb.Fatalf("a successful sequence yielded %d EndEvents, want 1", ends)
	}
	if next != int64(len(input)) {
		tb.Fatalf("tokens cover %d of %d bytes", next, len(input))
	}
	if got, want := events[len(events)-1].Revision, Revision(input); got != want {
		tb.Errorf("revision %q, want %q", got, want)
	}
	return events, nil
}

// CheckGrammar fails unless the Grammar level, collected with Collect, gives
// the same tree as reference for each input, and one syntax diagnostic for
// each of its diagnostic leaves. Reference parses the text with the source ID
// it is given, which is the input's revision. When reference fails, the
// sequence must fail with an error whose text contains reference's error.
func CheckGrammar(t *testing.T, newParser parsers.Constructor, inputs [][]byte, reference func(tree.SourceID, string) (tree.Node, error)) {
	t.Helper()
	parser := mustNew(t, newParser, parsers.Grammar)
	for i, input := range inputs {
		result, err := parsers.Collect(parsers.ParseText(parser, input))
		want, wantErr := reference(tree.SourceID(Revision(input)), string(input))
		if wantErr != nil {
			if err == nil || !strings.Contains(err.Error(), wantErr.Error()) {
				t.Errorf("input %d %q: reference failed with %v; Grammar yielded %v", i, input, wantErr, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("input %d %q: Grammar yielded %v", i, input, err)
			continue
		}
		if g, w := Shape(result.Tree), Shape(want); g != w {
			t.Errorf("input %d %q: trees differ\n got: %s\nwant: %s", i, input, g, w)
		}
		var syntax []parsers.Diagnostic
		for _, d := range result.Diagnostics {
			if d.Stage == parsers.Syntax {
				syntax = append(syntax, d)
			}
		}
		var leaves []*p.ErrorNode
		for node := range tree.Walk(want) {
			if e, ok := node.(*p.ErrorNode); ok {
				leaves = append(leaves, e)
			}
		}
		if len(syntax) != len(leaves) {
			t.Errorf("input %d %q: %d syntax diagnostics, want %d", i, input, len(syntax), len(leaves))
			continue
		}
		for j, leaf := range leaves {
			span := leaf.Problem().Span
			if syntax[j].Start != int64(span.Start) || syntax[j].End != int64(span.End) {
				t.Errorf("input %d %q: syntax diagnostic %d covers [%d,%d), want [%d,%d)", i, input, j, syntax[j].Start, syntax[j].End, span.Start, span.End)
			}
		}
	}
}

func checkOtherKinds(t *testing.T, sample int, events []parsers.Event, kinds []string) {
	t.Helper()
	if kinds == nil {
		return
	}
	for _, event := range events {
		if event.Kind != parsers.TokenEvent || event.Token.Class != parsers.ClassOther {
			continue
		}
		allowed := false
		for _, kind := range kinds {
			allowed = allowed || kind == event.Token.Kind
		}
		if !allowed {
			t.Errorf("sample %d: token kind %q has class other", sample, event.Token.Kind)
		}
	}
}

// Revision returns the revision of input: "sha256:<hex>".
func Revision(input []byte) string {
	sum := sha256.Sum256(input)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// SameTree fails unless got and want have the same nodes, kinds, spans and
// diagnostic problems, in traversal order.
func SameTree(tb testing.TB, got, want tree.Node) {
	tb.Helper()
	if g, w := Shape(got), Shape(want); g != w {
		tb.Fatalf("trees differ\n got: %s\nwant: %s", g, w)
	}
}

// Shape is a printable form of a tree: each node's kind and span, in
// traversal order, and the problem of each diagnostic leaf.
func Shape(root tree.Node) string {
	if root == nil {
		return "<nil>"
	}
	var b strings.Builder
	for node := range tree.Walk(root) {
		info := node.Info()
		fmt.Fprintf(&b, "(%s %s %d %d", info.Kind, info.Span.Source, info.Span.Start, info.Span.End)
		if e, ok := node.(*p.ErrorNode); ok {
			problem := e.Problem()
			fmt.Fprintf(&b, " problem=%d:%d found=%q/%q end=%v skipped=%d",
				problem.Span.Start, problem.Span.End, problem.Found.Token.Kind, problem.Found.Token.Text, problem.Found.End, len(problem.Skipped))
		}
		b.WriteString(")")
	}
	return b.String()
}

func supportedLevels(t *testing.T, newParser parsers.Constructor) []parsers.Level {
	t.Helper()
	var levels []parsers.Level
	for _, level := range []parsers.Level{0, parsers.Tokens, parsers.Recognize, parsers.Grammar, parsers.Strict, parsers.Strict + 1} {
		parser, err := newParser(parsers.Config{Level: level})
		switch {
		case err == nil && parser == nil:
			t.Fatalf("New(%v) returned a nil parser and no error", level)
		case err == nil && (level == 0 || level > parsers.Strict):
			t.Errorf("New(%v) accepted a level that does not exist", level)
		case err == nil:
			levels = append(levels, level)
		case !errors.Is(err, parsers.ErrUnsupportedLevel):
			t.Errorf("New(%v) returned %v, want an error that matches ErrUnsupportedLevel", level, err)
		case parser != nil:
			t.Errorf("New(%v) returned a parser with its error", level)
		}
	}
	if !contains(levels, parsers.Tokens) {
		t.Fatalf("the parser does not provide the Tokens level")
	}
	if contains(levels, parsers.Grammar) != contains(levels, parsers.Strict) {
		t.Errorf("Strict is provided exactly when Grammar is: levels %v", levels)
	}
	return levels
}

func mustNew(tb testing.TB, newParser parsers.Constructor, level parsers.Level) parsers.Parser {
	tb.Helper()
	parser, err := newParser(parsers.Config{Level: level})
	if err != nil {
		tb.Fatalf("New(%v): %v", level, err)
	}
	return parser
}

func contains(levels []parsers.Level, level parsers.Level) bool {
	for _, l := range levels {
		if l == level {
			return true
		}
	}
	return false
}

// countingReader serves data in small reads. It counts every call and the
// bytes it served.
type countingReader struct {
	data   []byte
	served int
	reads  int
}

func (r *countingReader) Read(buf []byte) (int, error) {
	r.reads++
	if r.served == len(r.data) {
		return 0, io.EOF
	}
	n := copy(buf[:min(len(buf), 4096)], r.data[r.served:])
	r.served += n
	return n, nil
}

func checkEarlyStop(t *testing.T, parser parsers.Parser, samples [][]byte) {
	t.Helper()
	var input []byte
	for len(input) < 4<<20 {
		for _, sample := range samples {
			input = append(input, sample...)
			input = append(input, '\n')
		}
	}
	if err := earlyStop(parser, input); err != nil {
		t.Error(err)
	}
}

// earlyStop stops ranging after the first item. It fails when the parser
// read the whole input before that item, or read again after the stop. The
// counters are taken inside the loop body, before the stop, so a read made
// between the stop and the iterator's return counts.
func earlyStop(parser parsers.Parser, input []byte) error {
	reader := &countingReader{data: input}
	items, served, reads := 0, 0, 0
	for range parser.Parse(reader) {
		items++
		served, reads = reader.served, reader.reads
		break
	}
	switch {
	case items != 1:
		return fmt.Errorf("early stop: got %d items before the stop", items)
	case served >= len(input):
		return fmt.Errorf("early stop: the parser read all %d bytes before its first event", len(input))
	case reader.served != served || reader.reads != reads:
		return fmt.Errorf("early stop: the reader was read %d more times after the caller stopped", reader.reads-reads)
	}
	return nil
}

var errReader = errors.New("parsertest: reader failure")

// failingReader serves data and then fails.
type failingReader struct {
	data []byte
}

func (r *failingReader) Read(buf []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, errReader
	}
	n := copy(buf, r.data)
	r.data = r.data[n:]
	return n, nil
}

func checkReaderError(t *testing.T, level parsers.Level, parser parsers.Parser, sample []byte) {
	t.Helper()
	_, err := Check(t, level, sample, parser.Parse(&failingReader{data: sample}))
	if !errors.Is(err, errReader) {
		t.Errorf("reader error: got %v, want an error that wraps the reader's error", err)
	}
}

func checkStrict(t *testing.T, newParser parsers.Constructor, samples [][]byte) {
	grammar := mustNew(t, newParser, parsers.Grammar)
	strict := mustNew(t, newParser, parsers.Strict)
	for i, sample := range samples {
		gEvents, gErr := Check(t, parsers.Grammar, sample, parsers.ParseText(grammar, sample))
		sEvents, sErr := Check(t, parsers.Strict, sample, parsers.ParseText(strict, sample))
		diagnostics := 0
		for _, event := range gEvents {
			if event.Kind == parsers.DiagnosticEvent {
				diagnostics++
			}
		}
		switch {
		case gErr != nil:
			if sErr == nil || sErr.Error() != gErr.Error() || errors.Is(sErr, parsers.ErrNotValid) {
				t.Errorf("sample %d: Grammar failed with %v; Strict yielded %v, want the same error", i, gErr, sErr)
			}
			if !sameEvents(gEvents, nil, sEvents, nil) {
				t.Errorf("sample %d: Strict events differ from Grammar events", i)
			}
		case diagnostics > 0:
			var notValid *parsers.NotValidError
			if !errors.As(sErr, &notValid) || !errors.Is(sErr, parsers.ErrNotValid) {
				t.Errorf("sample %d: %d diagnostics; Strict yielded %v, want ErrNotValid", i, diagnostics, sErr)
				continue
			}
			if notValid.Revision != Revision(sample) || notValid.Diagnostics != diagnostics {
				t.Errorf("sample %d: NotValidError %+v, want revision %s and %d diagnostics", i, notValid, Revision(sample), diagnostics)
			}
			if !sameEvents(gEvents[:len(gEvents)-1], nil, sEvents, nil) {
				t.Errorf("sample %d: Strict events differ from Grammar events before the EndEvent", i)
			}
		default:
			if sErr != nil || !sameEvents(gEvents, nil, sEvents, nil) {
				t.Errorf("sample %d: no diagnostics; Strict yielded %v and different events", i, sErr)
			}
		}
	}
}

// generatedReader repeats unit up to size bytes without holding the input.
type generatedReader struct {
	unit         []byte
	size, served int
	hash         interface {
		io.Writer
		Sum([]byte) []byte
	}
	peak     uint64
	nextPeek int
}

func (r *generatedReader) Read(buf []byte) (int, error) {
	if r.served >= r.nextPeek {
		r.sample()
		r.nextPeek += 1 << 20
	}
	if r.served == r.size {
		return 0, io.EOF
	}
	buf = buf[:min(len(buf), r.size-r.served)]
	for i := range buf {
		buf[i] = r.unit[(r.served+i)%len(r.unit)]
	}
	r.hash.Write(buf)
	r.served += len(buf)
	return len(buf), nil
}

func (r *generatedReader) sample() {
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	r.peak = max(r.peak, stats.HeapAlloc)
}

func checkMemory(t *testing.T, parser parsers.Parser, unit []byte) {
	if len(unit) == 0 {
		t.Fatal("memory: empty unit")
	}
	runtime.GC()
	reader := &generatedReader{unit: unit, size: LargeInputBytes, hash: sha256.New()}
	var (
		next     int64
		revision string
	)
	for event, err := range parser.Parse(reader) {
		if err != nil {
			t.Fatalf("memory: %v", err)
		}
		switch event.Kind {
		case parsers.TokenEvent:
			if event.Token.Start != next {
				t.Fatalf("memory: token at %d, want %d", event.Token.Start, next)
			}
			next = event.Token.End
		case parsers.EndEvent:
			revision = event.Revision
		}
	}
	reader.sample()
	if next != LargeInputBytes {
		t.Fatalf("memory: tokens cover %d of %d bytes", next, LargeInputBytes)
	}
	if want := "sha256:" + hex.EncodeToString(reader.hash.Sum(nil)); revision != want {
		t.Errorf("memory: revision %q, want %q", revision, want)
	}
	t.Logf("memory: %d MiB scanned, peak heap %.2f MiB", LargeInputBytes>>20, float64(reader.peak)/(1<<20))
	if reader.peak >= MaxPeakHeapBytes {
		t.Errorf("memory: peak heap %d bytes, want below %d", reader.peak, MaxPeakHeapBytes)
	}
}

// eventKey is an event in a comparable form; a tree is replaced by its shape.
type eventKey struct {
	Kind       parsers.EventKind
	Token      string
	Diagnostic parsers.Diagnostic
	Verdict    parsers.Verdict
	Tree       string
	Revision   string
}

func keys(events []parsers.Event) []eventKey {
	result := make([]eventKey, len(events))
	for i, event := range events {
		tok := fmt.Sprintf("%+v", event.Token)
		result[i] = eventKey{
			Kind:       event.Kind,
			Token:      tok,
			Diagnostic: event.Diagnostic,
			Verdict:    event.Verdict,
			Revision:   event.Revision,
		}
		if event.Kind == parsers.TreeEvent {
			result[i].Tree = Shape(event.Tree)
		}
	}
	return result
}

func sameEvents(a []parsers.Event, aErr error, b []parsers.Event, bErr error) bool {
	if (aErr == nil) != (bErr == nil) || aErr != nil && aErr.Error() != bErr.Error() {
		return false
	}
	ka, kb := keys(a), keys(b)
	if len(ka) != len(kb) {
		return false
	}
	for i := range ka {
		if ka[i] != kb[i] {
			return false
		}
	}
	return true
}

func collectEvents(seq iter.Seq2[parsers.Event, error]) ([]parsers.Event, error) {
	var events []parsers.Event
	for event, err := range seq {
		if err != nil {
			return events, err
		}
		events = append(events, event)
	}
	return events, nil
}
