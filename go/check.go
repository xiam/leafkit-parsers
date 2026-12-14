package goparser

import (
	"unicode/utf8"

	parsers "github.com/xiam/leafkit-parsers"
)

// Lexical diagnostic codes. Each malformed-input case of the contract has
// one code, and each code one message per case.
const (
	UnterminatedStringCode    = "go:unterminated-string"
	UnterminatedRuneCode      = "go:unterminated-rune"
	UnterminatedRawStringCode = "go:unterminated-raw-string"
	UnterminatedCommentCode   = "go:unterminated-comment"
	InvalidEscapeCode         = "go:invalid-escape"
	InvalidRuneLiteralCode    = "go:invalid-rune-literal"
	InvalidDigitCode          = "go:invalid-digit"
	InvalidSeparatorCode      = "go:invalid-separator"
	MissingDigitsCode         = "go:missing-digits"
	InvalidExponentCode       = "go:invalid-exponent"
	InvalidRadixPointCode     = "go:invalid-radix-point"
	NULCode                   = "go:nul"
	InvalidUTF8Code           = "go:invalid-utf8"
	MisplacedBOMCode          = "go:misplaced-bom"
	IllegalCharacterCode      = "go:illegal-character"
)

// DiagnosticCodes returns every lexical diagnostic code, in the order of the
// contract.
func DiagnosticCodes() []string {
	return []string{
		UnterminatedStringCode, UnterminatedRuneCode, UnterminatedRawStringCode, UnterminatedCommentCode,
		InvalidEscapeCode, InvalidRuneLiteralCode,
		InvalidDigitCode, InvalidSeparatorCode, MissingDigitsCode, InvalidExponentCode, InvalidRadixPointCode,
		NULCode, InvalidUTF8Code, MisplacedBOMCode, IllegalCharacterCode,
	}
}

const bom = "\uFEFF"

// diagnostics collects the lexical diagnostics of one token.
type diagnostics struct {
	start int64 // offset of the token in the input
	list  []parsers.Diagnostic
}

// add records a diagnostic over the token bytes [from, to).
func (d *diagnostics) add(code string, from, to int, message string) {
	d.list = append(d.list, parsers.Diagnostic{
		Code:    code,
		Stage:   parsers.Lexical,
		Start:   d.start + int64(from),
		End:     d.start + int64(to),
		Message: message,
	})
}

// checkBytes reports each NUL byte, each byte of invalid UTF-8 and each byte
// order mark inside a literal or a comment. They stay part of the token.
func (d *diagnostics) checkBytes(text string) {
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		switch {
		case r == 0:
			d.add(NULCode, i, i+1, "NUL byte")
		case r == utf8.RuneError && size == 1:
			d.add(InvalidUTF8Code, i, i+1, "invalid UTF-8")
		case r == '\uFEFF':
			d.add(MisplacedBOMCode, i, i+size, "byte order mark after the first byte")
		}
		i += size
	}
}

// checkIllegal reports a rune that no rule matched. The token is one rune or
// one byte of invalid UTF-8.
func (d *diagnostics) checkIllegal(text string) {
	r, size := utf8.DecodeRuneInString(text)
	switch {
	case r == 0:
		d.add(NULCode, 0, len(text), "NUL byte")
	case r == utf8.RuneError && size == 1:
		d.add(InvalidUTF8Code, 0, len(text), "invalid UTF-8")
	case r == '\uFEFF':
		d.add(MisplacedBOMCode, 0, len(text), "byte order mark after the first byte")
	default:
		d.add(IllegalCharacterCode, 0, len(text), "character that is not part of any Go token")
	}
}

// checkQuoted checks an interpreted string or a rune literal: its end, its
// escapes and, for a rune literal, that it holds one character.
func (d *diagnostics) checkQuoted(text string, quote byte) {
	closed := false
	characters := 0
	escapes := len(d.list)
	for i := 1; i < len(text); {
		switch text[i] {
		case quote:
			closed = true
			i = len(text)
		case '\\':
			i = d.checkEscape(text, i, quote)
			characters++
		default:
			_, size := utf8.DecodeRuneInString(text[i:])
			i += size
			characters++
		}
	}
	switch {
	case !closed && quote == '"':
		d.add(UnterminatedStringCode, 0, len(text), "string literal not terminated")
	case !closed:
		d.add(UnterminatedRuneCode, 0, len(text), "rune literal not terminated")
	case quote == '\'' && characters != 1 && len(d.list) == escapes:
		// As in go/scanner, an invalid escape already marks the literal.
		d.add(InvalidRuneLiteralCode, 0, len(text), "rune literal must hold exactly one character")
	}
}

// checkEscape checks the escape that starts with the backslash at text[i]
// and returns the offset after it. An escape that is not valid ends where
// go/scanner ends it: before the rune that broke it.
func (d *diagnostics) checkEscape(text string, i int, quote byte) int {
	if i+1 >= len(text) {
		d.add(InvalidEscapeCode, i, i+1, "escape sequence not terminated")
		return i + 1
	}
	var digits, base int
	var max uint32 // the largest valid value; eight hex digits need all 32 bits
	next := i + 1
	switch c := text[i+1]; c {
	case 'a', 'b', 'f', 'n', 'r', 't', 'v', '\\', quote:
		return i + 2
	case '0', '1', '2', '3', '4', '5', '6', '7':
		digits, base, max = 3, 8, 255
	case 'x':
		digits, base, max, next = 2, 16, 255, i+2
	case 'u':
		digits, base, max, next = 4, 16, utf8.MaxRune, i+2
	case 'U':
		digits, base, max, next = 8, 16, utf8.MaxRune, i+2
	default:
		d.add(InvalidEscapeCode, i, i+1, "unknown escape sequence")
		return i + 1
	}
	var value uint32
	for ; digits > 0; digits-- {
		if next >= len(text) || digitValue(text[next]) >= base {
			d.add(InvalidEscapeCode, i, next, "escape sequence has too few or invalid digits")
			return next
		}
		value = value*uint32(base) + uint32(digitValue(text[next]))
		next++
	}
	if value > max || 0xD800 <= value && value < 0xE000 {
		d.add(InvalidEscapeCode, i, next, "escape sequence is an invalid Unicode code point")
	}
	return next
}

// digitValue returns the value of a hexadecimal digit, or 16.
func digitValue(c byte) int {
	switch {
	case '0' <= c && c <= '9':
		return int(c - '0')
	case 'a' <= c && c <= 'f':
		return int(c - 'a' + 10)
	case 'A' <= c && c <= 'F':
		return int(c - 'A' + 10)
	}
	return 16
}

// checkNumber returns the kind of a number token and checks it against the
// specification. The checks follow go/scanner's scanNumber, and they also
// report an invalid digit in a binary or octal imaginary literal.
func (d *diagnostics) checkNumber(text string) string {
	kind := IntKind
	prefix := byte(0) // 0 decimal, '0' legacy octal, 'x', 'o' or 'b'
	base := 10
	i := 0
	if text[0] == '0' && len(text) > 1 {
		switch lower(text[1]) {
		case 'x':
			prefix, base, i = 'x', 16, 2
		case 'o':
			prefix, base, i = 'o', 8, 2
		case 'b':
			prefix, base, i = 'b', 2, 2
		default:
			prefix, base = '0', 8
		}
	}

	hasDigits := false
	invalid := -1
	mantissa := func() {
		for ; i < len(text); i++ {
			c := text[i]
			switch {
			case c == '_':
			case base == 16 && digitValue(c) < 16, base != 16 && '0' <= c && c <= '9':
				hasDigits = true
				if digitValue(c) >= base && invalid < 0 {
					invalid = i
				}
			default:
				return
			}
		}
	}
	mantissa()
	if i < len(text) && text[i] == '.' {
		kind = FloatKind
		if prefix == 'o' || prefix == 'b' {
			d.add(InvalidRadixPointCode, i, i+1, "radix point in a binary or octal literal")
		}
		i++
		mantissa()
	}
	if !hasDigits {
		d.add(MissingDigitsCode, 0, len(text), "literal has no digits")
	}

	if i < len(text) && (lower(text[i]) == 'e' || lower(text[i]) == 'p') {
		e := lower(text[i])
		switch {
		case e == 'e' && prefix != 0 && prefix != '0':
			d.add(InvalidExponentCode, i, i+1, "'e' exponent requires a decimal mantissa")
		case e == 'p' && prefix != 'x':
			d.add(InvalidExponentCode, i, i+1, "'p' exponent requires a hexadecimal mantissa")
		}
		kind = FloatKind
		i++
		if i < len(text) && (text[i] == '+' || text[i] == '-') {
			i++
		}
		expDigits := false
		for ; i < len(text) && (text[i] == '_' || '0' <= text[i] && text[i] <= '9'); i++ {
			expDigits = expDigits || text[i] != '_'
		}
		if !expDigits {
			d.add(MissingDigitsCode, 0, len(text), "exponent has no digits")
		}
	} else if prefix == 'x' && kind == FloatKind {
		d.add(InvalidExponentCode, 0, len(text), "hexadecimal mantissa requires a 'p' exponent")
	}

	if i < len(text) && text[i] == 'i' {
		kind = ImaginaryKind
	}
	if invalid >= 0 && (prefix == 'b' || prefix == 'o' || kind == IntKind) {
		d.add(InvalidDigitCode, invalid, invalid+1, "digit outside the base of the literal")
	}
	if j := invalidSeparator(text); j >= 0 {
		d.add(InvalidSeparatorCode, j, j+1, "'_' must separate successive digits")
	}
	return kind
}

// invalidSeparator returns the offset of the first '_' in a number that does
// not separate two digits, or a base prefix and a digit, or -1.
func invalidSeparator(text string) int {
	hex := false
	previous := byte('.') // '0' after a digit, '_' after a separator, '.' otherwise
	i := 0
	if len(text) >= 2 && text[0] == '0' {
		switch lower(text[1]) {
		case 'x':
			hex, previous, i = true, '0', 2
		case 'o', 'b':
			previous, i = '0', 2
		}
	}
	for ; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '_':
			if previous != '0' {
				return i
			}
			previous = '_'
		case '0' <= c && c <= '9' || hex && digitValue(c) < 16:
			previous = '0'
		default:
			if previous == '_' {
				return i - 1
			}
			previous = '.'
		}
	}
	if previous == '_' {
		return len(text) - 1
	}
	return -1
}

func lower(c byte) byte { return c | 0x20 }
