package goparser

//go:generate sh ../tools/prosa.sh generate-go -lexical-only -in rules.prosa -out rules_gen.go -package goparser

import (
	scan "github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
)

// Token types of the scanner. The parser turns each one into a kind: an
// identifier becomes a keyword or go:identifier, a number becomes go:int,
// go:float or go:imaginary, and an operator gets the kind of its text.
const (
	lexTypeSpace          scan.TokenType = "space"
	lexTypeIdentifier     scan.TokenType = "identifier"
	lexTypeNumber         scan.TokenType = "number"
	lexTypeOperator       scan.TokenType = "operator"
	lexTypeLineComment    scan.TokenType = "line-comment"
	lexTypeGeneralComment scan.TokenType = "general-comment"
	lexTypeString         scan.TokenType = "string"
	lexTypeRawString      scan.TokenType = "raw-string"
	lexTypeRune           scan.TokenType = "rune"
)

// Every rule below that can read a long run accepts each prefix of it, so the
// scanner never reads a long run and then commits a shorter token. Only the
// operator rule and a number's leading "." read ahead without accepting, by
// at most two runes. A token therefore costs time in proportion to its bytes,
// and the scan is linear. A literal or a comment without its end is still a
// token; the parser reports it.
var (
	// spaceRule is [ \t\r\n]+ (generated from go/rules.prosa).
	spaceRule = ProsaSpace()

	// identifierRule is [\p{L}_][\p{L}_\p{Nd}]* (generated from go/rules.prosa). Keywords match it too.
	identifierRule = ProsaIdentifier()

	// operatorRule is the longest operator or punctuation token (generated from go/rules.prosa).
	operatorRule = ProsaOperator()

	// lineCommentRule is //[^\n]* (generated from go/rules.prosa).
	lineCommentRule = ProsaLineComment()

	// generalCommentRule is /*...*/ or unterminated /*... (generated from go/rules.prosa).
	generalCommentRule = ProsaGeneralComment()

	// rawStringRule is `[^`]*`? (generated from go/rules.prosa).
	rawStringRule = ProsaRawString()

	// stringRule is "([^"\\\n]|\\[^\n])*("|\\)? (generated from go/rules.prosa).
	stringRule = ProsaString()

	// runeRule is '([^'\\\n]|\\[^\n])*('|\\)? (generated from go/rules.prosa).
	runeRule = ProsaRune()

	// numberRule reads a number as go/scanner does (generated from go/rules.prosa).
	numberRule = ProsaNumber()
)

// newScanner returns a scanner of Go tokens over cur. A rune that no rule
// matches comes as a scan.TokenTypeUnknown token of one rune, or of one byte
// of invalid UTF-8.
func newScanner(cur *cursor.Reader) *scan.Scanner {
	s := scan.NewWithCursor(cur)
	s.MustAddRule(lexTypeSpace, spaceRule)
	s.MustAddRule(lexTypeIdentifier, identifierRule)
	s.MustAddRule(lexTypeNumber, numberRule)
	s.MustAddRule(lexTypeLineComment, lineCommentRule)
	s.MustAddRule(lexTypeGeneralComment, generalCommentRule)
	s.MustAddRule(lexTypeOperator, operatorRule)
	s.MustAddRule(lexTypeString, stringRule)
	s.MustAddRule(lexTypeRawString, rawStringRule)
	s.MustAddRule(lexTypeRune, runeRule)
	return s
}
