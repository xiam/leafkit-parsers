// Package pylex provides the shared, cycle-free Prosa/ByteScan lexical rules
// and Unicode identifier helpers used by both package python and package
// python/prosaproof.
package pylex

//go:generate sh ../../../tools/prosa.sh generate-go -lexical-only -in rules.prosa -out rules_gen.go -package pylex

import (
	scan "github.com/xiam/bytescan"
	"github.com/xiam/bytescan/rules/core"
)

var (
	// IdentStartClass and IdentContinueClass expose the Prosa-generated
	// Python Unicode identifier classes for callers such as python/literals.go
	// and python/prosaproof/scanner.go.
	IdentStartClass    = ProsaIdentStart()
	IdentContinueClass = ProsaIdentContinue()

	ruleIdentifier       = ProsaIdentifier()
	ruleContinuation     = core.FollowedBy(ProsaBackslash(), core.Rune(ProsaLineEnd()))
	ruleLineContinuation = core.Sequence(ProsaBackslash(), ProsaNewline())
)

// IdentifierRule returns the ByteScan matcher for Python Unicode identifiers.
func IdentifierRule() scan.Rule { return ruleIdentifier }

// ContinuationRule matches a backslash immediately before a physical line
// ending without consuming the line ending (used by the lossless tokenizer).
func ContinuationRule() scan.Rule { return ruleContinuation }

// LineContinuationRule matches a backslash together with its following
// physical line ending as a single explicit line-joining trivia span.
func LineContinuationRule() scan.Rule { return ruleLineContinuation }
