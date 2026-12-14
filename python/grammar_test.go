package python

import (
	"errors"
	"strings"
	"testing"

	parsers "github.com/xiam/leafkit-parsers"
	p "github.com/xiam/leafkit/parser"
)

func TestGrammarAndStrictErrLimitPropagation(t *testing.T) {
	cases := []struct {
		name      string
		source    string
		wantDiags int
	}{
		{
			name:      "clean_input_hits_step_limit",
			source:    "def f(x):\n    return x + 1\n",
			wantDiags: 0,
		},
		{
			name:      "lexical_diagnostic_then_step_limit_precedence",
			source:    "# coding: latin-1\ndef f(x):\n    return x + 1\n",
			wantDiags: 1,
		},
	}

	tight := p.Limits{Steps: 5}
	for _, tc := range cases {
		for _, level := range []parsers.Level{parsers.Grammar, parsers.Strict} {
			t.Run(tc.name+"/"+level.String(), func(t *testing.T) {
				pr, err := newWithLimits(parsers.Config{Level: level}, tight)
				if err != nil {
					t.Fatalf("newWithLimits(%v): %v", level, err)
				}
				var (
					tokens     int
					diags      int
					trees      int
					ends       int
					finalErr   error
					afterError bool
				)
				for ev, err := range pr.Parse(strings.NewReader(tc.source)) {
					if finalErr != nil {
						afterError = true
					}
					if err != nil {
						finalErr = err
						continue
					}
					switch ev.Kind {
					case parsers.TokenEvent:
						tokens++
					case parsers.DiagnosticEvent:
						diags++
					case parsers.TreeEvent:
						trees++
					case parsers.EndEvent:
						ends++
					}
				}
				if afterError {
					t.Fatalf("item yielded after error %v", finalErr)
				}
				if !errors.Is(finalErr, p.ErrLimit) {
					t.Fatalf("final error = %v, want errors.Is(_, p.ErrLimit)", finalErr)
				}
				if errors.Is(finalErr, parsers.ErrNotValid) {
					t.Fatalf("final error %v must not match ErrNotValid when engine hit p.ErrLimit", finalErr)
				}
				if tokens == 0 {
					t.Fatal("expected lossless tokens to stream before grammar step limit")
				}
				if diags != tc.wantDiags {
					t.Fatalf("diagnostics = %d, want %d", diags, tc.wantDiags)
				}
				if trees != 0 || ends != 0 {
					t.Fatalf("got trees=%d ends=%d, want 0/0 on p.ErrLimit", trees, ends)
				}
			})
		}
	}
}
