package parsertest

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	parsers "github.com/xiam/leafkit-parsers"
)

// The checks in this file apply to a parser that declares a maximum input
// size with Options.MaxInputBytes. Such a parser may read its whole input,
// up to the limit plus one byte, before its first event. After the caller
// stops, it reads nothing more and yields nothing more, as every parser.

// farOverBytes is how far past the limit the input of the read-bound check
// goes.
const farOverBytes = 64 << 10

// checkBoundedOptions fails unless the bounded options are complete and
// every sample is within the limit.
func checkBoundedOptions(tb testing.TB, options Options) {
	tb.Helper()
	if options.MaxInputBytes < 0 {
		tb.Fatalf("parsertest: Options.MaxInputBytes is %d", options.MaxInputBytes)
	}
	if options.ErrInputTooLarge == nil {
		tb.Fatal("parsertest: Options.MaxInputBytes is set and Options.ErrInputTooLarge is nil")
	}
	for i, sample := range options.Samples {
		if len(sample) > options.MaxInputBytes {
			tb.Fatalf("parsertest: sample %d has %d bytes, over Options.MaxInputBytes (%d)", i, len(sample), options.MaxInputBytes)
		}
	}
}

// checkEarlyStopBounded runs the early-stop check on the samples repeated to
// half the limit, at most 4 MiB.
func checkEarlyStopBounded(tb testing.TB, parser parsers.Parser, samples [][]byte, limit int) {
	tb.Helper()
	size := min(4<<20, max(1, limit/2))
	var input []byte
	for len(input) < size {
		for _, sample := range samples {
			input = append(input, sample...)
			input = append(input, '\n')
		}
	}
	if err := earlyStopBounded(parser, input[:size], limit); err != nil {
		tb.Error(err)
	}
}

// earlyStopBounded stops ranging after the first item. It fails when the
// parser read more than limit + 1 bytes, read again after the stop, or
// yielded again after the stop. The counters are taken inside the loop body,
// before the stop, so a read made between the stop and the iterator's return
// counts.
func earlyStopBounded(parser parsers.Parser, input []byte, limit int) (err error) {
	reader := &countingReader{data: input}
	items, served, reads := 0, 0, 0
	defer func() {
		// The range statement panics when the iterator yields after the
		// loop body stopped it.
		if r := recover(); r != nil {
			err = fmt.Errorf("early stop: the parser yielded after the caller stopped: %v", r)
		}
	}()
	for range parser.Parse(reader) {
		items++
		served, reads = reader.served, reader.reads
		break
	}
	switch {
	case items != 1:
		return fmt.Errorf("early stop: got %d items before the stop", items)
	case reader.served != served || reader.reads != reads:
		return fmt.Errorf("early stop: the reader was read %d more times after the caller stopped", reader.reads-reads)
	case served > limit+1:
		return fmt.Errorf("early stop: the parser read %d bytes, more than its limit of %d plus one", served, limit)
	}
	return nil
}

// checkLimit checks the size limit at one level. At the Tokens level an
// input of exactly limit bytes succeeds with one EndEvent; at the other
// levels it does not yield the size-limit error, since a grammar may still
// refuse it. At every level an input one byte over yields an error that
// matches wantErr as its last item, with no EndEvent, and a parser given far
// more reads at most limit + 1 bytes.
func checkLimit(tb testing.TB, level parsers.Level, parser parsers.Parser, unit []byte, limit int, wantErr error) {
	tb.Helper()
	if len(unit) == 0 {
		tb.Fatal("limit: empty unit")
	}
	at := Fill(limit, "", string(unit), "")
	_, err := Check(tb, level, at, parser.Parse(bytes.NewReader(at)))
	switch {
	case level == parsers.Tokens && err != nil:
		tb.Errorf("limit: an input of exactly %d bytes yielded %v at the %v level", limit, err, level)
	case errors.Is(err, wantErr):
		tb.Errorf("limit: an input of exactly %d bytes yielded the size-limit error at the %v level: %v", limit, level, err)
	}

	over := Fill(limit+1, "", string(unit), "")
	if _, err := Check(tb, level, over, parser.Parse(bytes.NewReader(over))); !errors.Is(err, wantErr) {
		tb.Errorf("limit: an input of %d bytes yielded %v at the %v level, want an error that matches %v", limit+1, err, level, wantErr)
	}

	far := Fill(limit+1+farOverBytes, "", string(unit), "")
	reader := &countingReader{data: far}
	if _, err := Check(tb, level, far, parser.Parse(reader)); !errors.Is(err, wantErr) {
		tb.Errorf("limit: an input of %d bytes yielded %v at the %v level, want an error that matches %v", len(far), err, level, wantErr)
	}
	if reader.served > limit+1 {
		tb.Errorf("limit: the parser read %d bytes at the %v level, more than its limit of %d plus one", reader.served, level, limit)
	}
}
