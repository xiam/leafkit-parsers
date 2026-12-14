// Package sql parses a shared SQL SELECT subset using public LeafKit APIs.
package sql

import (
	"slices"

	scan "github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	lex "github.com/xiam/bytescan/rules/core"
	adapter "github.com/xiam/leafkit/adapter/bytescan"
	p "github.com/xiam/leafkit/parser"
)

//go:generate sh ../tools/prosa.sh generate-go -lexical-only -in lex.prosa -out lex_gen.go -package sql

const (
	NameToken       p.TokenKind = "sql:name"
	QuotedNameToken p.TokenKind = "sql:quoted-name"
	StringToken     p.TokenKind = "sql:string"
	NumberToken     p.TokenKind = "sql:number"

	UnterminatedStringToken p.TokenKind = "sql:unterminated-string"
	UnterminatedNameToken   p.TokenKind = "sql:unterminated-name"
)

// Keyword and Symbol produce the shared token namespace. Dialect-only kinds
// must instead use their own prefix (for example "postgres:ilike").
func Keyword(upper string) p.TokenKind { return p.TokenKind("sql:" + upper) }
func Symbol(text string) p.TokenKind   { return p.TokenKind("sql:" + text) }

// LexRule prepends a dialect rule. Bytescan resolves equal-length matches in
// registration order; a dialect keyword can therefore precede the core name.
type LexRule struct {
	Kind scan.TokenType
	Rule scan.Rule
}

var (
	prosaASCIIWord  = ProsaASCIIWord()
	coreSpaceRule   = ProsaSpace()
	coreCommentRule = ProsaComment()
	coreNameRule    = ProsaName()
	coreNumberRule  = ProsaNumber()

	arithmeticPlusRule  = ProsaPlus()
	arithmeticMinusRule = ProsaMinus()

	// Host-owned Unicode-fold keyword-continuation guards (see sql/lex.prosa).
	coreKeywordRules = func() []LexRule {
		words := []string{"SELECT", "DISTINCT", "FROM", "AS", "INNER", "JOIN", "ON", "WHERE", "ORDER", "BY", "ASC", "DESC"}
		rules := make([]LexRule, len(words))
		for i, kw := range words {
			rules[i] = LexRule{
				Kind: scan.TokenType(Keyword(kw)),
				Rule: lex.KeywordsIgnoreCaseWithGuard(prosaASCIIWord, kw),
			}
		}
		return rules
	}()

	coreSymbolRules = []LexRule{
		{Kind: scan.TokenType(Symbol("<=")), Rule: ProsaLessEqual()},
		{Kind: scan.TokenType(Symbol(">=")), Rule: ProsaGreaterEqual()},
		{Kind: scan.TokenType(Symbol("<>")), Rule: ProsaNotEqualAngle()},
		{Kind: scan.TokenType(Symbol("!=")), Rule: ProsaNotEqualBang()},
		{Kind: scan.TokenType(Symbol("=")), Rule: ProsaEqual()},
		{Kind: scan.TokenType(Symbol("<")), Rule: ProsaLess()},
		{Kind: scan.TokenType(Symbol(">")), Rule: ProsaGreater()},
		{Kind: scan.TokenType(Symbol(".")), Rule: ProsaDot()},
		{Kind: scan.TokenType(Symbol(",")), Rule: ProsaComma()},
		{Kind: scan.TokenType(Symbol("*")), Rule: ProsaStar()},
		{Kind: scan.TokenType(Symbol(";")), Rule: ProsaSemicolon()},
		{Kind: scan.TokenType(Symbol("(")), Rule: ProsaLeftParen()},
		{Kind: scan.TokenType(Symbol(")")), Rule: ProsaRightParen()},
	}
)

// ArithmeticOperatorRules supplies the extra tokens for select arithmetic.
// Multiplication already uses the core star token.
func ArithmeticOperatorRules() []LexRule {
	return []LexRule{
		{Kind: scan.TokenType(Symbol("+")), Rule: arithmeticPlusRule},
		{Kind: scan.TokenType(Symbol("-")), Rule: arithmeticMinusRule},
	}
}

// CompoundWhereKeywordRules reserves AND and OR for opt-in scanners.
func CompoundWhereKeywordRules(word func(rune) bool) []LexRule {
	return []LexRule{
		{Kind: scan.TokenType(Keyword("AND")), Rule: lex.KeywordsIgnoreCaseWithGuard(word, "AND")},
		{Kind: scan.TokenType(Keyword("OR")), Rule: lex.KeywordsIgnoreCaseWithGuard(word, "OR")},
	}
}

// Scanner fixes ANSI-style quotes, doubled-quote escapes and ASCII bare names.
// Extra rules are registered first. Each parse needs its own scanner/cursor.
func Scanner(cur *cursor.Reader, extra ...LexRule) *scan.Scanner {
	return ScannerWithStrings(cur, StringRules(StringToken, false), extra...)
}

// ScannerWithStrings replaces the single-quoted string rules for a dialect
// that needs different boundaries. The remaining core rules are shared.
func ScannerWithStrings(cur *cursor.Reader, stringRules []LexRule, extra ...LexRule) *scan.Scanner {
	s := scan.NewWithCursor(cur)
	for _, r := range composeQuotedNameRules(extra) {
		s.MustAddRule(r.Kind, r.Rule)
	}
	s.MustAddRule("sql:space", coreSpaceRule)
	s.MustAddRule("sql:comment", coreCommentRule)
	for _, r := range coreKeywordRules {
		s.MustAddRule(r.Kind, r.Rule)
	}
	s.MustAddRule(scan.TokenType(NameToken), coreNameRule)
	for _, rule := range stringRules {
		s.MustAddRule(rule.Kind, rule.Rule)
	}
	s.MustAddRule(scan.TokenType(NumberToken), coreNumberRule)
	for _, sym := range coreSymbolRules {
		s.MustAddRule(sym.Kind, sym.Rule)
	}
	return s
}

// composeQuotedNameRules keeps closed token kinds distinct and registers only one
// unfinished-name rule, at the position of its first alternative.
func composeQuotedNameRules(extra []LexRule) []LexRule {
	rules := slices.Clone(extra)
	rules = append(rules, QuotedNameRules(QuotedNameToken, '"', '"')...)

	kind := scan.TokenType(UnterminatedNameToken)
	first := -1
	var alternatives []scan.Rule
	for i, rule := range rules {
		if rule.Kind == kind {
			if first == -1 {
				first = i
			}
			alternatives = append(alternatives, rule.Rule)
		}
	}

	if len(alternatives) == 1 {
		return rules
	}

	rules[first].Rule = lex.Choice(alternatives...)
	remaining := slices.DeleteFunc(rules[first+1:], func(rule LexRule) bool {
		return rule.Kind == kind
	})
	return rules[:first+1+len(remaining)]
}

// Trivia returns fresh adapter options, so callers cannot mutate shared state.
func Trivia() adapter.Options {
	return adapter.Options{Trivia: []scan.TokenType{"sql:space", "sql:comment"}}
}
