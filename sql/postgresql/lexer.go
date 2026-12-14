package postgresql

import (
	scan "github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	lex "github.com/xiam/bytescan/rules/core"
	"github.com/xiam/leafkit-parsers/sql"
	p "github.com/xiam/leafkit/parser"
)

//go:generate sh ../../tools/prosa.sh generate-go -lexical-only -in lex.prosa -out lex_gen.go -package postgresql

const (
	DollarStringToken p.TokenKind = "postgres:dollar-string"
	QuotedStringToken p.TokenKind = "postgres:quoted-string"
	DollarNameToken   p.TokenKind = "postgres:dollar-name"
	LimitToken        p.TokenKind = "postgres:LIMIT"
)

var (
	pgDollarWord           = ProsaDollarWord()
	pgASCIIIdentifierStart = ProsaASCIIIdentifierStart()
	pgASCIIDigit           = ProsaASCIIDigit()
	pgDollarNameRule       = ProsaDollarName()
	pgLimitKeywordRule     = lex.KeywordsIgnoreCaseWithGuard(pgDollarWord, "LIMIT")
	pgCompoundWhereRules   = sql.CompoundWhereKeywordRules(pgDollarWord)
)

// Scanner adds case-sensitive dollar quoting and PostgreSQL multiline strings.
// Bare names retain the core ASCII mode but permit dollars after their first
// character, so SELECT$tag$ is a name, not SELECT followed by a dollar string.
// Static DollarName and character classes come from lex.prosa; dynamic
// dollar-quoted strings and Unicode-fold keyword guards remain host-owned.
func Scanner(cur *cursor.Reader) *scan.Scanner {
	rules := []sql.LexRule{
		{Kind: scan.TokenType(LimitToken), Rule: pgLimitKeywordRule},
		{Kind: scan.TokenType(DollarStringToken), Rule: dollarString(false)},
		{Kind: scan.TokenType(DollarNameToken), Rule: pgDollarNameRule},
	}
	stringRules := sql.StringRules(QuotedStringToken, true)
	for i, rule := range stringRules {
		if rule.Kind == scan.TokenType(sql.UnterminatedStringToken) {
			stringRules[i].Rule = lex.Choice(rule.Rule, dollarString(true))
		}
	}
	rules = append(rules, pgCompoundWhereRules...)
	return sql.ScannerWithStrings(cur, stringRules, append(rules, sql.ArithmeticOperatorRules()...)...)
}

// Each returned Rule captures only immutable progress. Neither partial input
// nor a failed token mutates a shared closure. Payload text stays in Snapshot.
func dollarString(unfinished bool) scan.Rule {
	// Retain an immutable chain until the opening delimiter is complete,
	// then materialize it once instead of copying each partial tag.
	type tagByte struct {
		value byte
		prev  *tagByte
	}
	var tag func(*tagByte, int) scan.Rule
	var body func(string, int) scan.Rule

	body = func(delimiter string, matched int) scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() || s.Rune() == 0 {
				if unfinished {
					return lex.PushBack(1, scan.StateAccept) // exclude EOF or NUL
				}
				return nil, scan.StateReject
			}

			next := 0
			if s.Rune() == rune(delimiter[matched]) {
				next = matched + 1
			} else if s.Rune() == '$' {
				next = 1
			}

			if next == len(delimiter) {
				if unfinished {
					return nil, scan.StateReject
				}
				return nil, scan.StateAccept
			}
			return body(delimiter, next), scan.StateContinue
		}
	}

	tag = func(last *tagByte, length int) scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() {
				return nil, scan.StateReject
			}
			r := s.Rune()
			if r == '$' {
				delimiter := make([]byte, length+2)
				delimiter[0], delimiter[length+1] = '$', '$'
				for i, part := length, last; part != nil; i, part = i-1, part.prev {
					delimiter[i] = part.value
				}
				return body(string(delimiter), 0), scan.StateContinue
			}

			if pgASCIIIdentifierStart(r) || (length > 0 && pgASCIIDigit(r)) {
				return tag(&tagByte{value: byte(r), prev: last}, length+1), scan.StateContinue
			}
			return nil, scan.StateReject
		}
	}

	return func(s scan.Symbol) (scan.Rule, scan.State) {
		if s.IsEOF() || s.Rune() != '$' {
			return nil, scan.StateReject
		}
		return tag(nil, 0), scan.StateContinue
	}
}
