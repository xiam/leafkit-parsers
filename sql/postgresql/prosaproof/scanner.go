// Package prosaproof is an additive PostgreSQL 18 mechanical parser proof
// generated from pinned REL_18_0 gram.y + kwlist.h via yacc2prosa and prosa
// generate-go -choice-policy longest on ByteScan and LeafKit.
//
// It does not modify the existing sql/postgresql scanner, parser, or editor
// recovery APIs.
package prosaproof

import (
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	scan "github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	lex "github.com/xiam/bytescan/rules/core"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

const (
	// Trivia token kinds emitted by Scanner and skipped before parser input.
	TriviaWhitespaceKind = "TRIVIA_WS"
	TriviaCommentKind    = "TRIVIA_COMMENT"

	// UnknownTokenKind marks malformed or unrecognized lexemes (such as
	// unterminated strings or comments) so they produce clean syntax rejections.
	UnknownTokenKind = "UNKNOWN_TOKEN"
)

// StreamToken is one ByteScan-classified token in the proof token stream with
// exact [Start, End) UTF-8 byte offsets and trivia flag.
type StreamToken struct {
	Kind   string
	Text   string
	Start  int
	End    int
	Trivia bool
}

// PG18LookaheadTokens returns PostgreSQL 18's 5 synthetic scanner-lookahead
// terminals defined in src/backend/parser/gram.y and src/backend/parser/parser.c:194-250.
func PG18LookaheadTokens() []string {
	return []string{
		"FORMAT_LA",
		"NOT_LA",
		"NULLS_LA",
		"WITHOUT_LA",
		"WITH_LA",
	}
}

// LookaheadKind applies PostgreSQL REL_18_0 src/backend/parser/parser.c:194-250
// single-significant-token lookahead rewrites to curKind given the next
// non-trivia significant token kind (or empty string at EOF).
func LookaheadKind(curKind, nextSignificantKind string) string {
	switch curKind {
	case "FORMAT":
		if nextSignificantKind == "JSON" {
			return "FORMAT_LA"
		}
	case "NOT":
		switch nextSignificantKind {
		case "BETWEEN", "IN_P", "LIKE", "ILIKE", "SIMILAR":
			return "NOT_LA"
		}
	case "NULLS_P":
		switch nextSignificantKind {
		case "FIRST_P", "LAST_P":
			return "NULLS_LA"
		}
	case "WITH":
		switch nextSignificantKind {
		case "TIME", "ORDINALITY":
			return "WITH_LA"
		}
	case "WITHOUT":
		if nextSignificantKind == "TIME" {
			return "WITHOUT_LA"
		}
	}
	return curKind
}

// FilterLookahead returns a copy of tokens with PostgreSQL 18's 5 synthetic
// *_LA rewrites applied across intervening trivia tokens (whitespace/comments).
// Trivia tokens are preserved untouched in the output slice.
func FilterLookahead(tokens []StreamToken) []StreamToken {
	out := make([]StreamToken, len(tokens))
	copy(out, tokens)
	for i := range out {
		if out[i].Trivia {
			continue
		}
		nextSig := ""
		for j := i + 1; j < len(out); j++ {
			if !out[j].Trivia {
				nextSig = out[j].Kind
				break
			}
		}
		out[i].Kind = LookaheadKind(out[i].Kind, nextSig)
	}
	return out
}

// Scanner constructs the proof-local ByteScan scanner for PostgreSQL 18 SQL.
// It is independent of sql/postgresql.Scanner and leaves existing dialect
// scanners untouched.
func Scanner(cur *cursor.Reader) *scan.Scanner {
	s := scan.NewWithCursor(cur)

	// Trivia: whitespace, -- line comments (stopping before NUL), and
	// PostgreSQL nested /* ... */ comments (rejecting embedded NUL).
	s.MustAddRule(scan.TokenType(TriviaWhitespaceKind), lex.RuneRun(lex.RuneSet(" \t\r\n\f\v")))
	s.MustAddRule(scan.TokenType(TriviaCommentKind), lex.Choice(
		lineCommentRule(),
		nestedBlockComment(false),
	))

	// Bit-string (B'...' / b'...'), hex-string (X'...' / x'...'), escape-string
	// (E'...' / e'...'), Unicode-prefixed string/ident (U&'...' / U&"..."),
	// dollar-quoted strings ($$...$$ / $tag$...$tag$), single-quoted strings
	// ('...' with '' escapes and ANSI newline continuation), and quoted
	// identifiers ("...").
	s.MustAddRule("BCONST", prefixedQuotedLiteral('b', 'B', false))
	s.MustAddRule("XCONST", prefixedQuotedLiteral('x', 'X', false))
	s.MustAddRule("ESCONST", escapeQuotedLiteral(false))
	s.MustAddRule("USCONST", unicodePrefixedQuotedLiteral('\'', false))
	s.MustAddRule("UIDENT", unicodePrefixedQuotedLiteral('"', false))
	s.MustAddRule("DOLQ", dollarQuotedLiteral(false))
	s.MustAddRule("SCONST", quotedLiteral('\'', false))
	s.MustAddRule("IDENT", quotedLiteral('"', false))

	// Positional parameters ($1, $2, ...) enforcing PostgreSQL token boundaries
	// (adjacent identifier junk such as $1abc becomes UNKNOWN_TOKEN).
	s.MustAddRule("PG_PARAM", pgParamRule())

	// PostgreSQL 18 numeric literals (decimal, 0x hex, 0o octal, 0b binary,
	// underscore separators, floats) enforcing PostgreSQL token boundaries
	// (adjacent junk such as 1abc, 1_, 1__0 becomes UNKNOWN_TOKEN).
	s.MustAddRule("PG_NUM", pgNumberRule())

	// Bare words (ASCII + valid high-byte UTF-8 including 3-byte U+FFFD / '_'
	// start, plus digits and '$' continuation; ill-formed 1-byte UTF-8 stays
	// rejected as UNKNOWN_TOKEN). Classified to exact PostgreSQL 18 keyword
	// tokens via pg18KeywordTokens in Tokenize.
	s.MustAddRule("WORD", pgIdentifierRule())

	// Multi-character punctuation tokens that do not use PostgreSQL op_chars.
	s.MustAddRule("TYPECAST", lex.Literal("::"))
	s.MustAddRule("DOT_DOT", lex.Literal(".."))
	s.MustAddRule("COLON_EQUALS", lex.Literal(":="))

	// Single-character punctuation that is not part of PostgreSQL op_chars.
	for _, sym := range []string{"(", ")", "[", "]", ",", ";", ".", ":"} {
		s.MustAddRule(scan.TokenType(sym), lex.Literal(sym))
	}

	// PostgreSQL scan.l operator runs (covers single-char +-*/%^<>=, special
	// <=/>=/<>/!=/=> tokens, and custom multi-char Op tokens such as @>, ->, ||,
	// while stopping before -- / /* comments and trimming trailing +- on
	// SQL-standard operator runs). Classified to exact grammar terminals in Tokenize.
	s.MustAddRule("PG_OP", pgOperatorRule())

	// Fallback: unterminated comments/dollar-quoted/bit-hex-escape-unicode-strings/
	// quoted-idents or any unrecognized rune (including NUL and ill-formed UTF-8)
	// produce UNKNOWN_TOKEN rather than falling through to ByteScan's built-in
	// UNKNOWN token type.
	s.MustAddRule(scan.TokenType(UnknownTokenKind), lex.Choice(
		nestedBlockComment(true),
		prefixedQuotedLiteral('b', 'B', true),
		prefixedQuotedLiteral('x', 'X', true),
		escapeQuotedLiteral(true),
		unicodePrefixedQuotedLiteral('\'', true),
		unicodePrefixedQuotedLiteral('"', true),
		dollarQuotedLiteral(true),
		quotedLiteral('\'', true),
		quotedLiteral('"', true),
		lex.Rune(func(rune) bool { return true }),
	))

	return s
}

// Tokenize scans input using ByteScan, maps bare words through the pinned
// PostgreSQL 18 keyword table, and applies the 5-token *_LA lookahead filter
// across intervening trivia while preserving exact [Start, End) UTF-8 byte spans.
func Tokenize(input string) ([]StreamToken, error) {
	cur := cursor.NewReader(strings.NewReader(input))
	sc := Scanner(cur)
	defer sc.Release()

	var raw []StreamToken
	for {
		tok, err := sc.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		kind := string(tok.Type())
		text := tok.Text()
		// Normalize ByteScan's built-in fallback token (whose string name "UNKNOWN"
		// otherwise collides with PostgreSQL's UNKNOWN keyword token) before
		// mapping WORD lexemes through the keyword table.
		if tok.Type() == scan.TokenTypeUnknown {
			kind = UnknownTokenKind
		}
		trivia := kind == TriviaWhitespaceKind || kind == TriviaCommentKind
		switch kind {
		case "WORD":
			if kwTok, ok := pg18KeywordTokens[asciiLower(text)]; ok {
				kind = kwTok
			} else {
				kind = "IDENT"
			}
		case "IDENT":
			// PostgreSQL rejects zero-length delimited identifiers ("").
			if text == `""` {
				kind = UnknownTokenKind
			}
		case "UIDENT":
			// PostgreSQL rejects zero-length Unicode delimited identifiers (U&"").
			if len(text) <= 4 {
				kind = UnknownTokenKind
			}
		case "DOLQ":
			kind = "SCONST"
		case "ESCONST":
			if isValidPGEscapeString(text) {
				kind = "SCONST"
			} else {
				kind = UnknownTokenKind
			}
		case "PG_OP":
			kind = classifyPGOperator(text)
		case "PG_NUM":
			kind = classifyPGNumber(text)
		case "PG_PARAM":
			kind = classifyPGParam(text)
		}
		sp := tok.Span()
		raw = append(raw, StreamToken{
			Kind:   kind,
			Text:   text,
			Start:  sp.Start().ByteOffset(),
			End:    sp.End().ByteOffset(),
			Trivia: trivia,
		})
	}
	return FilterLookahead(foldUnicodeEscapes(raw)), nil
}

// foldUnicodeEscapes mirrors PostgreSQL parser.c base_yylex handling of
// USCONST / UIDENT tokens with an optional trailing "UESCAPE '<char>'" clause,
// lowering them to SCONST / IDENT while preserving exact outer byte spans and
// validating the UESCAPE delimiter character.
func foldUnicodeEscapes(tokens []StreamToken) []StreamToken {
	out := make([]StreamToken, 0, len(tokens))
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok.Kind != "USCONST" && tok.Kind != "UIDENT" {
			out = append(out, tok)
			continue
		}
		targetKind := "SCONST"
		if tok.Kind == "UIDENT" {
			targetKind = "IDENT"
		}
		// Look ahead across trivia for an optional UESCAPE '<char>'.
		j := i + 1
		for j < len(tokens) && tokens[j].Trivia {
			j++
		}
		if j < len(tokens) && tokens[j].Kind == "UESCAPE" {
			k := j + 1
			for k < len(tokens) && tokens[k].Trivia {
				k++
			}
			if k < len(tokens) && tokens[k].Kind == "SCONST" {
				if esc, ok := parsePGUEscape(tokens[k].Text); ok && isValidPGUnicodeQuoted(tok.Text, esc) {
					tok.Kind = targetKind
					tok.End = tokens[k].End
					var sb strings.Builder
					for m := i; m <= k; m++ {
						sb.WriteString(tokens[m].Text)
					}
					tok.Text = sb.String()
					out = append(out, tok)
					i = k
					continue
				}
			}
			tok.Kind = UnknownTokenKind
			out = append(out, tok)
			continue
		}
		if !isValidPGUnicodeQuoted(tok.Text, '\\') {
			tok.Kind = UnknownTokenKind
			out = append(out, tok)
			continue
		}
		tok.Kind = targetKind
		out = append(out, tok)
	}
	return out
}

func asciiLower(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			if b.Len() == 0 {
				b.Grow(len(s))
				b.WriteString(s[:i])
			}
			b.WriteByte(c + ('a' - 'A'))
		} else if b.Len() > 0 {
			b.WriteByte(c)
		}
	}
	if b.Len() == 0 {
		return s
	}
	return b.String()
}

// splitSQLQuotedSegments extracts the raw interior of each single-quoted
// segment in a PostgreSQL single-quoted literal that may contain ANSI newline
// continuations (e.g. 'a'\n'b', E'a'\n'b\'c', U&'\0061'\n'b').
func splitSQLQuotedSegments(tok string, prefixLen int, isEscape bool) ([]string, bool) {
	if len(tok) < prefixLen+2 || tok[prefixLen] != '\'' {
		return nil, false
	}
	var segs []string
	i := prefixLen
	for {
		if i >= len(tok) || tok[i] != '\'' {
			return nil, false
		}
		i++ // consume opening '
		segStart := i
		closed := false
		for i < len(tok) {
			if isEscape && tok[i] == '\\' {
				if i+1 >= len(tok) {
					return nil, false
				}
				i += 2
				continue
			}
			if tok[i] == '\'' {
				if i+1 < len(tok) && tok[i+1] == '\'' {
					i += 2
					continue
				}
				segs = append(segs, tok[segStart:i])
				i++ // consume closing '
				closed = true
				break
			}
			i++
		}
		if !closed {
			return nil, false
		}
		if i == len(tok) {
			return segs, true
		}
		// Consume ANSI newline continuation separator (whitespace + -- line
		// comments containing at least one \n or \r) up to the next segment's '.
		hasNewline := false
		for i < len(tok) {
			switch tok[i] {
			case ' ', '\t', '\f', '\v':
				i++
			case '\n', '\r':
				hasNewline = true
				i++
			case '-':
				if i+1 >= len(tok) || tok[i+1] != '-' {
					return nil, false
				}
				i += 2
				for i < len(tok) && tok[i] != '\n' && tok[i] != '\r' {
					i++
				}
			case '\'':
				if !hasNewline {
					return nil, false
				}
				goto nextSeg
			default:
				return nil, false
			}
		}
		return nil, false
	nextSeg:
	}
}

func decodePGDollarQuoted(sconst string) (string, bool) {
	if len(sconst) < 4 || sconst[0] != '$' {
		return "", false
	}
	closeIdx := strings.IndexByte(sconst[1:], '$')
	if closeIdx < 0 {
		return "", false
	}
	tagLen := closeIdx + 2
	tag := sconst[:tagLen]
	if len(sconst) < 2*tagLen || !strings.HasSuffix(sconst, tag) {
		return "", false
	}
	return sconst[tagLen : len(sconst)-tagLen], true
}

func parsePGUEscape(sconst string) (byte, bool) {
	var inner string
	switch {
	case len(sconst) >= 3 && (sconst[0] == 'E' || sconst[0] == 'e') && sconst[1] == '\'' && sconst[len(sconst)-1] == '\'':
		dec, ok := decodePGEscapeString(sconst)
		if !ok {
			return 0, false
		}
		inner = dec
	case len(sconst) >= 4 && sconst[0] == '$':
		dec, ok := decodePGDollarQuoted(sconst)
		if !ok {
			return 0, false
		}
		inner = dec
	default:
		segs, ok := splitSQLQuotedSegments(sconst, 0, false)
		if !ok {
			return 0, false
		}
		var sb strings.Builder
		for _, seg := range segs {
			sb.WriteString(strings.ReplaceAll(seg, "''", "'"))
		}
		inner = sb.String()
	}
	// PostgreSQL requires a single-byte ASCII escape delimiter (parser.c:277).
	if len(inner) != 1 || inner[0] >= 0x80 {
		return 0, false
	}
	c := inner[0]
	if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
		return 0, false
	}
	if c == '+' || c == '\'' || c == '"' || c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == '\v' {
		return 0, false
	}
	return c, true
}

func parseHexDigits(s string) (uint32, bool) {
	var v uint32
	for i := 0; i < len(s); i++ {
		c := s[i]
		var d uint32
		switch {
		case c >= '0' && c <= '9':
			d = uint32(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint32(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = uint32(c-'A') + 10
		default:
			return 0, false
		}
		v = (v << 4) | d
	}
	return v, true
}

// isValidPGUnicodeQuoted validates Unicode escape sequences inside U&'...'
// (including ANSI newline-continued segments) or U&"..." using the active
// single-byte ASCII escape delimiter (default '\').
func isValidPGUnicodeQuoted(tok string, esc byte) bool {
	if len(tok) < 4 {
		return false
	}
	quote := tok[2]
	if tok[len(tok)-1] != quote {
		return false
	}
	var body string
	if quote == '\'' {
		segs, ok := splitSQLQuotedSegments(tok, 2, false)
		if !ok {
			return false
		}
		var sb strings.Builder
		for _, seg := range segs {
			sb.WriteString(strings.ReplaceAll(seg, "''", "'"))
		}
		body = sb.String()
	} else {
		raw := tok[3 : len(tok)-1]
		body = strings.ReplaceAll(raw, `""`, `"`)
	}
	var pendingHighSurrogate bool
	for i := 0; i < len(body); {
		if body[i] != esc {
			if pendingHighSurrogate {
				return false
			}
			i++
			continue
		}
		if i+1 >= len(body) {
			return false
		}
		if body[i+1] == esc {
			if pendingHighSurrogate {
				return false
			}
			i += 2
			continue
		}
		var cp uint32
		var ok bool
		if body[i+1] == '+' {
			if i+8 > len(body) {
				return false
			}
			cp, ok = parseHexDigits(body[i+2 : i+8])
			if !ok {
				return false
			}
			i += 8
		} else {
			if i+5 > len(body) {
				return false
			}
			cp, ok = parseHexDigits(body[i+1 : i+5])
			if !ok {
				return false
			}
			i += 5
		}
		if cp == 0 || cp > 0x10FFFF {
			return false
		}
		if cp >= 0xD800 && cp <= 0xDBFF {
			if pendingHighSurrogate {
				return false
			}
			pendingHighSurrogate = true
		} else if cp >= 0xDC00 && cp <= 0xDFFF {
			if !pendingHighSurrogate {
				return false
			}
			pendingHighSurrogate = false
		} else if pendingHighSurrogate {
			return false
		}
	}
	return !pendingHighSurrogate
}

// isValidPGEscapeString validates backslash escape sequences and decoded UTF-8
// bytes inside PostgreSQL E'...' / e'...' string literals.
func isValidPGEscapeString(tok string) bool {
	_, ok := decodePGEscapeString(tok)
	return ok
}

// decodePGEscapeString decodes PostgreSQL E'...' / e'...' string literals
// (including ANSI newline-continued segments) following REL_18_0 scan.l
// byte/octal/hex/Unicode escape rules and validates that each segment closes
// any surrogate pair and that the decoded byte sequence contains no NUL bytes
// and is valid UTF-8.
func decodePGEscapeString(tok string) (string, bool) {
	if len(tok) < 3 || (tok[0] != 'E' && tok[0] != 'e') || tok[1] != '\'' || tok[len(tok)-1] != '\'' {
		return "", false
	}
	segs, ok := splitSQLQuotedSegments(tok, 1, true)
	if !ok {
		return "", false
	}
	out := make([]byte, 0, len(tok))
	for _, body := range segs {
		var highSurrogate uint32
		for i := 0; i < len(body); {
			if body[i] != '\\' {
				if highSurrogate != 0 {
					return "", false
				}
				if body[i] == '\'' && i+1 < len(body) && body[i+1] == '\'' {
					out = append(out, '\'')
					i += 2
					continue
				}
				out = append(out, body[i])
				i++
				continue
			}
			if i+1 >= len(body) {
				return "", false
			}
			next := body[i+1]
			switch next {
			case 'u':
				if i+6 > len(body) {
					return "", false
				}
				cp, ok := parseHexDigits(body[i+2 : i+6])
				if !ok || cp == 0 {
					return "", false
				}
				if cp >= 0xD800 && cp <= 0xDBFF {
					if highSurrogate != 0 {
						return "", false
					}
					highSurrogate = cp
				} else if cp >= 0xDC00 && cp <= 0xDFFF {
					if highSurrogate == 0 {
						return "", false
					}
					combined := 0x10000 + ((highSurrogate - 0xD800) << 10) + (cp - 0xDC00)
					out = utf8.AppendRune(out, rune(combined))
					highSurrogate = 0
				} else {
					if highSurrogate != 0 {
						return "", false
					}
					out = utf8.AppendRune(out, rune(cp))
				}
				i += 6
			case 'U':
				if i+10 > len(body) {
					return "", false
				}
				cp, ok := parseHexDigits(body[i+2 : i+10])
				if !ok || cp == 0 || cp > 0x10FFFF {
					return "", false
				}
				if cp >= 0xD800 && cp <= 0xDBFF {
					if highSurrogate != 0 {
						return "", false
					}
					highSurrogate = cp
				} else if cp >= 0xDC00 && cp <= 0xDFFF {
					if highSurrogate == 0 {
						return "", false
					}
					combined := 0x10000 + ((highSurrogate - 0xD800) << 10) + (cp - 0xDC00)
					out = utf8.AppendRune(out, rune(combined))
					highSurrogate = 0
				} else {
					if highSurrogate != 0 {
						return "", false
					}
					out = utf8.AppendRune(out, rune(cp))
				}
				i += 10
			case 'x':
				if highSurrogate != 0 {
					return "", false
				}
				// PostgreSQL scan.l: \x followed by 1-2 hex digits emits that byte;
				// \x not followed by a hex digit falls through to literal 'x'.
				if i+2 < len(body) {
					if _, ok := parseHexDigits(body[i+2 : i+3]); ok {
						end := i + 3
						if end < len(body) {
							if _, ok2 := parseHexDigits(body[i+2 : end+1]); ok2 {
								end++
							}
						}
						val, _ := parseHexDigits(body[i+2 : end])
						if byte(val) == 0 {
							return "", false
						}
						out = append(out, byte(val))
						i = end
						continue
					}
				}
				out = append(out, 'x')
				i += 2
			case '0', '1', '2', '3', '4', '5', '6', '7':
				if highSurrogate != 0 {
					return "", false
				}
				val := uint32(0)
				j := i + 1
				for j < len(body) && j < i+4 && body[j] >= '0' && body[j] <= '7' {
					val = (val << 3) | uint32(body[j]-'0')
					j++
				}
				// PostgreSQL truncates octal escapes to 8 bits (scan.l); \400 wraps to 0x00.
				b := byte(val & 0xFF)
				if b == 0 {
					return "", false
				}
				out = append(out, b)
				i = j
			case 'b':
				if highSurrogate != 0 {
					return "", false
				}
				out = append(out, '\b')
				i += 2
			case 'f':
				if highSurrogate != 0 {
					return "", false
				}
				out = append(out, '\f')
				i += 2
			case 'n':
				if highSurrogate != 0 {
					return "", false
				}
				out = append(out, '\n')
				i += 2
			case 'r':
				if highSurrogate != 0 {
					return "", false
				}
				out = append(out, '\r')
				i += 2
			case 't':
				if highSurrogate != 0 {
					return "", false
				}
				out = append(out, '\t')
				i += 2
			case 'v':
				if highSurrogate != 0 {
					return "", false
				}
				out = append(out, '\v')
				i += 2
			default:
				if highSurrogate != 0 {
					return "", false
				}
				out = append(out, next)
				i += 2
			}
		}
		if highSurrogate != 0 {
			return "", false
		}
	}
	if !utf8.Valid(out) {
		return "", false
	}
	return string(out), true
}

// SignificantTokens returns the non-trivia LeafKit parser tokens for input
// after applying ByteScan tokenization and the 5-token *_LA lookahead filter.
func SignificantTokens(source tree.SourceID, input string) ([]p.Token, error) {
	stream, err := Tokenize(input)
	if err != nil {
		return nil, err
	}
	out := make([]p.Token, 0, len(stream))
	for _, st := range stream {
		if st.Trivia {
			continue
		}
		out = append(out, p.Token{
			Kind: p.TokenKind(st.Kind),
			Text: st.Text,
			Span: tree.Span{
				Source: source,
				Start:  st.Start,
				End:    st.End,
			},
		})
	}
	return out, nil
}

func isValidPGHighRune(s scan.Symbol) bool {
	// Valid multi-byte UTF-8 rune >= 0x80, including genuine 3-byte U+FFFD
	// (\xef\xbf\xbd, where Size() == 3), while rejecting ill-formed 1-byte
	// UTF-8 bytes (where utf8.DecodeRune yields RuneError with Size() == 1).
	r := s.Rune()
	return r >= 0x80 && (r != utf8.RuneError || s.Size() == 3)
}

func isPGIdentStartSym(s scan.Symbol) bool {
	// PostgreSQL scan.l:332-335: ident_start = [A-Za-z\200-\377_] (any valid
	// UTF-8 high-byte rune is admitted in unquoted identifiers; ill-formed
	// UTF-8 bytes are rejected at the proof scanner layer).
	r := s.Rune()
	return r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || isValidPGHighRune(s)
}

func isPGIdentContSym(s scan.Symbol) bool {
	r := s.Rune()
	return isPGIdentStartSym(s) || (r >= '0' && r <= '9') || r == '$'
}

func isPGDolQStartSym(s scan.Symbol) bool {
	// PostgreSQL scan.l:232: dolq_start = [A-Za-z\200-\377_]
	return isPGIdentStartSym(s)
}

func isPGDolQContSym(s scan.Symbol) bool {
	// PostgreSQL scan.l:233: dolq_cont = [A-Za-z\200-\377_0-9]
	r := s.Rune()
	return isPGDolQStartSym(s) || (r >= '0' && r <= '9')
}

// pgIdentifierRule matches PostgreSQL unquoted identifiers (including valid
// 3-byte U+FFFD while leaving ill-formed 1-byte UTF-8 bytes to UnknownTokenKind).
func pgIdentifierRule() scan.Rule {
	var cont func() scan.Rule
	cont = func() scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() || !isPGIdentContSym(s) {
				return lex.PushBack(1, scan.StateAccept)
			}
			return cont(), scan.StateContinue
		}
	}
	return func(s scan.Symbol) (scan.Rule, scan.State) {
		if s.IsEOF() || !isPGIdentStartSym(s) {
			return nil, scan.StateReject
		}
		return cont(), scan.StateContinue
	}
}

func isPGNonSQLOpChar(r rune) bool {
	switch r {
	case '~', '!', '@', '#', '^', '&', '|', '`', '?', '%':
		return true
	default:
		return false
	}
}

func isPGAnyOpChar(r rune) bool {
	if isPGNonSQLOpChar(r) {
		return true
	}
	switch r {
	case '+', '-', '*', '/', '<', '>', '=':
		return true
	default:
		return false
	}
}

func hasNonSQLOpChar(runes []rune) bool {
	for _, r := range runes {
		if isPGNonSQLOpChar(r) {
			return true
		}
	}
	return false
}

func classifyPGOperator(op string) string {
	// PostgreSQL NAMEDATALEN - 1 = 63 bytes maximum operator length.
	if len(op) > 63 {
		return UnknownTokenKind
	}
	switch op {
	case "<=":
		return "LESS_EQUALS"
	case ">=":
		return "GREATER_EQUALS"
	case "<>", "!=":
		return "NOT_EQUALS"
	case "=>":
		return "EQUALS_GREATER"
	case "+", "-", "*", "/", "%", "^", "<", ">", "=":
		return op
	default:
		return "Op"
	}
}

// pgOperatorRule matches PostgreSQL REL_18_0 scan.l operator runs: maximal
// sequences of op_chars stopping before -- or /* comments, and stripping
// trailing + or - from multi-character runs that contain no non-SQL op_char.
func pgOperatorRule() scan.Rule {
	var step func(buf []rune) scan.Rule
	step = func(buf []rune) scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			prev := buf[len(buf)-1]
			if !s.IsEOF() && ((prev == '-' && s.Rune() == '-') || (prev == '/' && s.Rune() == '*')) {
				if len(buf) == 1 {
					return nil, scan.StateReject
				}
				cut := len(buf) - 1
				for cut > 1 && !hasNonSQLOpChar(buf[:cut]) && (buf[cut-1] == '+' || buf[cut-1] == '-') {
					cut--
				}
				return lex.PushBack(1+(len(buf)-cut), scan.StateAccept)
			}
			if s.IsEOF() || !isPGAnyOpChar(s.Rune()) {
				cut := len(buf)
				for cut > 1 && !hasNonSQLOpChar(buf[:cut]) && (buf[cut-1] == '+' || buf[cut-1] == '-') {
					cut--
				}
				return lex.PushBack(1+(len(buf)-cut), scan.StateAccept)
			}
			next := make([]rune, len(buf)+1)
			copy(next, buf)
			next[len(buf)] = s.Rune()
			return step(next), scan.StateContinue
		}
	}

	return func(s scan.Symbol) (scan.Rule, scan.State) {
		if s.IsEOF() || !isPGAnyOpChar(s.Rune()) {
			return nil, scan.StateReject
		}
		return step([]rune{s.Rune()}), scan.StateContinue
	}
}

// prefixedQuotedLiteral matches a single-letter prefixed SQL literal such as
// B'101' (BCONST) or X'ff' (XCONST) with doubled single-quote escapes.
func prefixedQuotedLiteral(lo, hi rune, unfinished bool) scan.Rule {
	q := quotedLiteral('\'', unfinished)
	return func(s scan.Symbol) (scan.Rule, scan.State) {
		if s.IsEOF() || (s.Rune() != lo && s.Rune() != hi) {
			return nil, scan.StateReject
		}
		return q, scan.StateContinue
	}
}

// unicodePrefixedQuotedLiteral matches PostgreSQL U&'...' / u&'...' or
// U&"..." / u&"..." lexemes with no intervening whitespace.
func unicodePrefixedQuotedLiteral(quote rune, unfinished bool) scan.Rule {
	q := quotedLiteral(quote, unfinished)
	return func(s scan.Symbol) (scan.Rule, scan.State) {
		if s.IsEOF() || (s.Rune() != 'u' && s.Rune() != 'U') {
			return nil, scan.StateReject
		}
		return func(s2 scan.Symbol) (scan.Rule, scan.State) {
			if s2.IsEOF() || s2.Rune() != '&' {
				return nil, scan.StateReject
			}
			return q, scan.StateContinue
		}, scan.StateContinue
	}
}

// sqlQuoteContinue implements PostgreSQL REL_18_0 scan.l:206-214 ANSI
// newline-continued string literals after a closing single quote:
//
//	horiz_space = [ \t\f\v], newline = [\n\r], comment = "--"[^\n\r]*
//
// Block comments /* ... */ are NOT permitted in continuation separators.
// If a continuation quote after at least one \n or \r is found, transitions
// back into body(); otherwise pushes back the lookahead and accepts (or
// rejects when unfinished is true).
func sqlQuoteContinue(body func() scan.Rule, unfinished bool) scan.Rule {
	finishNoCont := func(pushBack int) (scan.Rule, scan.State) {
		if unfinished {
			return nil, scan.StateReject
		}
		return lex.PushBack(pushBack, scan.StateAccept)
	}

	var scanCont func(consumed int, hasNewline bool) scan.Rule
	var inLineComment func(consumed int, hasNewline bool) scan.Rule

	inLineComment = func(consumed int, hasNewline bool) scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() || s.Rune() == 0 {
				return finishNoCont(consumed + 1)
			}
			if s.Rune() == '\n' || s.Rune() == '\r' {
				return scanCont(consumed+1, true), scan.StateContinue
			}
			return inLineComment(consumed+1, hasNewline), scan.StateContinue
		}
	}

	scanCont = func(consumed int, hasNewline bool) scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() || s.Rune() == 0 {
				return finishNoCont(consumed + 1)
			}
			switch s.Rune() {
			case ' ', '\t', '\f', '\v':
				return scanCont(consumed+1, hasNewline), scan.StateContinue
			case '\n', '\r':
				return scanCont(consumed+1, true), scan.StateContinue
			case '-':
				return func(s2 scan.Symbol) (scan.Rule, scan.State) {
					if !s2.IsEOF() && s2.Rune() == '-' {
						return inLineComment(consumed+2, hasNewline), scan.StateContinue
					}
					return finishNoCont(consumed + 2)
				}, scan.StateContinue
			case '\'':
				if hasNewline {
					return body(), scan.StateContinue
				}
				return finishNoCont(consumed + 1)
			default:
				return finishNoCont(consumed + 1)
			}
		}
	}

	return scanCont(0, false)
}

// dollarQuotedLiteral matches PostgreSQL REL_18_0 scan.l:232-235 dollar-quoted
// string literals ($$...$$ and $tag$...$tag$). Bodies are scanned verbatim with
// no backslash or ” escaping; embedded NUL bytes stop before NUL so NUL itself
// surfaces as UnknownTokenKind at its exact byte offset. When unfinished is
// true, matches only an unterminated dollar-quoted string up to EOF or NUL.
func dollarQuotedLiteral(unfinished bool) scan.Rule {
	var body func(tag []rune, matchIdx int) scan.Rule
	body = func(tag []rune, matchIdx int) scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() || s.Rune() == 0 {
				if unfinished {
					return lex.PushBack(1, scan.StateAccept)
				}
				return nil, scan.StateReject
			}
			r := s.Rune()
			if r == tag[matchIdx] && (r != utf8.RuneError || s.Size() == 3) {
				next := matchIdx + 1
				if next == len(tag) {
					if unfinished {
						return nil, scan.StateReject
					}
					return nil, scan.StateAccept
				}
				return body(tag, next), scan.StateContinue
			}
			if r == '$' {
				return body(tag, 1), scan.StateContinue
			}
			return body(tag, 0), scan.StateContinue
		}
	}

	var scanTag func(tag []rune) scan.Rule
	scanTag = func(tag []rune) scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() {
				return nil, scan.StateReject
			}
			if s.Rune() == '$' {
				full := make([]rune, len(tag)+1)
				copy(full, tag)
				full[len(tag)] = '$'
				return body(full, 0), scan.StateContinue
			}
			if isPGDolQContSym(s) {
				next := make([]rune, len(tag)+1)
				copy(next, tag)
				next[len(tag)] = s.Rune()
				return scanTag(next), scan.StateContinue
			}
			return nil, scan.StateReject
		}
	}

	return func(s scan.Symbol) (scan.Rule, scan.State) {
		if s.IsEOF() || s.Rune() != '$' {
			return nil, scan.StateReject
		}
		return func(s2 scan.Symbol) (scan.Rule, scan.State) {
			if s2.IsEOF() {
				return nil, scan.StateReject
			}
			if s2.Rune() == '$' {
				return body([]rune{'$', '$'}, 0), scan.StateContinue
			}
			if isPGDolQStartSym(s2) {
				return scanTag([]rune{'$', s2.Rune()}), scan.StateContinue
			}
			return nil, scan.StateReject
		}, scan.StateContinue
	}
}

// escapeQuotedLiteral matches PostgreSQL E'...' / e'...' escape string literals
// supporting backslash escapes (\', \\, etc.), doubled ” escapes, and ANSI
// newline-continued segments while rejecting embedded NUL bytes.
func escapeQuotedLiteral(unfinished bool) scan.Rule {
	var body func() scan.Rule
	var afterQuote func() scan.Rule
	var afterBackslash func() scan.Rule

	afterBackslash = func() scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() || s.Rune() == 0 {
				if unfinished {
					return lex.PushBack(1, scan.StateAccept)
				}
				return nil, scan.StateReject
			}
			return body(), scan.StateContinue
		}
	}

	afterQuote = func() scan.Rule {
		cont := sqlQuoteContinue(body, unfinished)
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if !s.IsEOF() && s.Rune() == '\'' {
				return body(), scan.StateContinue
			}
			return cont(s)
		}
	}

	body = func() scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() || s.Rune() == 0 {
				if unfinished {
					return lex.PushBack(1, scan.StateAccept)
				}
				return nil, scan.StateReject
			}
			switch s.Rune() {
			case '\\':
				return afterBackslash(), scan.StateContinue
			case '\'':
				return afterQuote(), scan.StateContinue
			default:
				return body(), scan.StateContinue
			}
		}
	}

	return func(s scan.Symbol) (scan.Rule, scan.State) {
		if s.IsEOF() || (s.Rune() != 'e' && s.Rune() != 'E') {
			return nil, scan.StateReject
		}
		return func(s2 scan.Symbol) (scan.Rule, scan.State) {
			if s2.IsEOF() || s2.Rune() != '\'' {
				return nil, scan.StateReject
			}
			return body(), scan.StateContinue
		}, scan.StateContinue
	}
}

var (
	rulePGHexInt      = ProsaPGHexInt()
	rulePGOctInt      = ProsaPGOctInt()
	rulePGBinInt      = ProsaPGBinInt()
	rulePGDecInt      = ProsaPGDecInt()
	rulePGDecMantissa = ProsaPGDecMantissa()
	rulePGDecFloat    = ProsaPGDecFloat()
)

// matchFullRule runs a Prosa-generated ByteScan rule directly over text without
// allocating a cursor buffer or scanner, returning true iff the rule matches
// the entire string.
func matchFullRule(rule scan.Rule, text string) bool {
	if text == "" {
		return false
	}
	var (
		consumed    int
		lastAccept  int
		hasAccepted bool
	)
	cur := rule
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		var flags uint
		if i == 0 {
			flags |= scan.FlagBOF | scan.FlagBOL
		}
		i += size
		consumed++
		if i == len(text) {
			flags |= scan.FlagEOL
		}
		next, state := cur(scan.NewSymbol(r, flags))
		switch state {
		case scan.StateContinue:
			if next == nil {
				return false
			}
			cur = next
		case scan.StateAccept:
			lastAccept = consumed
			hasAccepted = true
			if next == nil {
				return i == len(text)
			}
			cur = next
		default: // StateReject or StatePushBack (excludes >=1 input rune)
			return false
		}
	}
	if hasAccepted && lastAccept == consumed {
		return true
	}
	// Settle delayed acceptance at synthetic EOF. Core rules push back the
	// synthetic EOF symbol (pushed == 1) and then accept; pushing back more
	// than one symbol means trailing input runes were excluded.
	eofSym := scan.NewSymbol(scan.RuneEOF, scan.FlagEOF)
	pushed := 0
	for {
		next, state := cur(eofSym)
		switch state {
		case scan.StatePushBack:
			pushed++
			if next == nil {
				return false
			}
			cur = next
		case scan.StateAccept:
			return pushed == 1
		default:
			return false
		}
	}
}

func fitsPGInt32(digits string, base int) bool {
	cleaned := strings.ReplaceAll(digits, "_", "")
	n, err := strconv.ParseUint(cleaned, base, 64)
	return err == nil && n <= math.MaxInt32
}

func classifyPGNumber(text string) string {
	switch {
	case matchFullRule(rulePGDecInt, text):
		if fitsPGInt32(text, 10) {
			return "ICONST"
		}
		return "FCONST"
	case matchFullRule(rulePGHexInt, text):
		if fitsPGInt32(text[2:], 16) {
			return "ICONST"
		}
		return "FCONST"
	case matchFullRule(rulePGOctInt, text):
		if fitsPGInt32(text[2:], 8) {
			return "ICONST"
		}
		return "FCONST"
	case matchFullRule(rulePGBinInt, text):
		if fitsPGInt32(text[2:], 2) {
			return "ICONST"
		}
		return "FCONST"
	case matchFullRule(rulePGDecFloat, text):
		return "FCONST"
	default:
		return UnknownTokenKind
	}
}

func classifyPGParam(text string) string {
	if len(text) < 2 || text[0] != '$' {
		return UnknownTokenKind
	}
	for i := 1; i < len(text); i++ {
		if text[i] < '0' || text[i] > '9' {
			return UnknownTokenKind
		}
	}
	n, err := strconv.ParseUint(text[1:], 10, 64)
	if err != nil || n > math.MaxInt32 {
		return UnknownTokenKind
	}
	return "PARAM"
}

func isASCIIDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

func isRadixPrefix(buf []rune) bool {
	if len(buf) < 2 || buf[0] != '0' {
		return false
	}
	switch buf[1] {
	case 'x', 'X', 'o', 'O', 'b', 'B':
		return true
	default:
		return false
	}
}

func allDecDigitsOrUnderscore(buf []rune) bool {
	for _, r := range buf {
		if !isASCIIDigit(r) && r != '_' {
			return false
		}
	}
	return len(buf) > 0
}

func isValidDecMantissa(buf []rune) bool {
	return matchFullRule(rulePGDecMantissa, string(buf))
}

// pgParamRule matches $[0-9]+ and consumes any immediately adjacent identifier
// continuation characters so forms like $1abc classify as UnknownTokenKind
// instead of splitting into PARAM + IDENT.
func pgParamRule() scan.Rule {
	var tail func() scan.Rule
	tail = func() scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() || !isPGIdentContSym(s) {
				return lex.PushBack(1, scan.StateAccept)
			}
			return tail(), scan.StateContinue
		}
	}
	return func(s scan.Symbol) (scan.Rule, scan.State) {
		if s.IsEOF() || s.Rune() != '$' {
			return nil, scan.StateReject
		}
		return func(s2 scan.Symbol) (scan.Rule, scan.State) {
			if s2.IsEOF() || !isASCIIDigit(s2.Rune()) {
				return nil, scan.StateReject
			}
			return tail(), scan.StateContinue
		}, scan.StateContinue
	}
}

// pgNumberRule matches PostgreSQL 18 numeric literals and any immediately
// adjacent identifier continuation junk so invalid forms like 1abc, 1_, 1__0
// classify as UnknownTokenKind while 1..2 preserves DOT_DOT and 0x1e+2 stops
// before +.
func pgNumberRule() scan.Rule {
	var step func(buf []rune, hasDot bool) scan.Rule
	step = func(buf []rune, hasDot bool) scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() {
				return lex.PushBack(1, scan.StateAccept)
			}
			r := s.Rune()
			if isRadixPrefix(buf) {
				if isPGIdentContSym(s) {
					next := append(append([]rune(nil), buf...), r)
					return step(next, hasDot), scan.StateContinue
				}
				return lex.PushBack(1, scan.StateAccept)
			}
			if r == '.' && !hasDot && allDecDigitsOrUnderscore(buf) {
				return func(s2 scan.Symbol) (scan.Rule, scan.State) {
					if s2.IsEOF() {
						return lex.PushBack(1, scan.StateAccept)
					}
					if s2.Rune() == '.' {
						// Preserve ".." (DOT_DOT) in ranges such as 1..2.
						return lex.PushBack(2, scan.StateAccept)
					}
					if isPGIdentContSym(s2) {
						next := append(append([]rune(nil), buf...), '.', s2.Rune())
						return step(next, true), scan.StateContinue
					}
					return lex.PushBack(1, scan.StateAccept)
				}, scan.StateContinue
			}
			if (r == '+' || r == '-') && len(buf) >= 2 && (buf[len(buf)-1] == 'e' || buf[len(buf)-1] == 'E') && isValidDecMantissa(buf[:len(buf)-1]) {
				sign := r
				return func(s2 scan.Symbol) (scan.Rule, scan.State) {
					if !s2.IsEOF() && isASCIIDigit(s2.Rune()) {
						next := append(append([]rune(nil), buf...), sign, s2.Rune())
						return step(next, true), scan.StateContinue
					}
					return lex.PushBack(2, scan.StateAccept)
				}, scan.StateContinue
			}
			if isPGIdentContSym(s) {
				next := append(append([]rune(nil), buf...), r)
				return step(next, hasDot), scan.StateContinue
			}
			return lex.PushBack(1, scan.StateAccept)
		}
	}

	return func(s scan.Symbol) (scan.Rule, scan.State) {
		if s.IsEOF() {
			return nil, scan.StateReject
		}
		r := s.Rune()
		if isASCIIDigit(r) {
			return step([]rune{r}, false), scan.StateContinue
		}
		if r == '.' {
			return func(s2 scan.Symbol) (scan.Rule, scan.State) {
				if s2.IsEOF() || !isASCIIDigit(s2.Rune()) {
					return nil, scan.StateReject
				}
				return step([]rune{'.', s2.Rune()}, true), scan.StateContinue
			}, scan.StateContinue
		}
		return nil, scan.StateReject
	}
}

// lineCommentRule matches SQL "-- ..." line comments up to newline, EOF, or an
// embedded NUL byte (leaving the NUL byte for UnknownTokenKind at its exact offset).
func lineCommentRule() scan.Rule {
	var body func() scan.Rule
	body = func() scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() || s.Rune() == '\n' || s.Rune() == '\r' || s.Rune() == 0 {
				return lex.PushBack(1, scan.StateAccept)
			}
			return body(), scan.StateContinue
		}
	}
	return func(s scan.Symbol) (scan.Rule, scan.State) {
		if s.IsEOF() || s.Rune() != '-' {
			return nil, scan.StateReject
		}
		return func(s2 scan.Symbol) (scan.Rule, scan.State) {
			if s2.IsEOF() || s2.Rune() != '-' {
				return nil, scan.StateReject
			}
			return body(), scan.StateContinue
		}, scan.StateContinue
	}
}

// quotedLiteral matches a SQL single- or double-quoted literal with doubled
// quote escapes. Embedded NUL bytes are rejected so they surface as
// UnknownTokenKind at their actual byte offset. When unfinished is true,
// matches only an unterminated literal up to EOF or before NUL.
func quotedLiteral(quote rune, unfinished bool) scan.Rule {
	var body func() scan.Rule
	var afterQuote func() scan.Rule

	afterQuote = func() scan.Rule {
		var cont scan.Rule
		if quote == '\'' {
			cont = sqlQuoteContinue(body, unfinished)
		}
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if !s.IsEOF() && s.Rune() == quote {
				return body(), scan.StateContinue
			}
			if cont != nil {
				return cont(s)
			}
			if unfinished {
				return nil, scan.StateReject
			}
			return lex.PushBack(1, scan.StateAccept)
		}
	}

	body = func() scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() || s.Rune() == 0 {
				if unfinished {
					return lex.PushBack(1, scan.StateAccept)
				}
				return nil, scan.StateReject
			}
			if s.Rune() == quote {
				return afterQuote(), scan.StateContinue
			}
			return body(), scan.StateContinue
		}
	}

	return func(s scan.Symbol) (scan.Rule, scan.State) {
		if s.IsEOF() || s.Rune() != quote {
			return nil, scan.StateReject
		}
		return body(), scan.StateContinue
	}
}

// nestedBlockComment matches PostgreSQL's nestable /* ... */ block comments.
// Embedded NUL bytes are rejected so they surface as UnknownTokenKind at their
// actual byte offset. When unfinished is true, matches only an unterminated /*
// comment up to EOF or before NUL.
func nestedBlockComment(unfinished bool) scan.Rule {
	var inComment func(depth int) scan.Rule
	var afterSlash func(depth int) scan.Rule
	var afterStar func(depth int) scan.Rule

	afterSlash = func(depth int) scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() || s.Rune() == 0 {
				if unfinished {
					return lex.PushBack(1, scan.StateAccept)
				}
				return nil, scan.StateReject
			}
			if s.Rune() == '*' {
				return inComment(depth + 1), scan.StateContinue
			}
			if s.Rune() == '/' {
				return afterSlash(depth), scan.StateContinue
			}
			return inComment(depth), scan.StateContinue
		}
	}

	afterStar = func(depth int) scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() || s.Rune() == 0 {
				if unfinished {
					return lex.PushBack(1, scan.StateAccept)
				}
				return nil, scan.StateReject
			}
			if s.Rune() == '/' {
				if depth == 1 {
					if unfinished {
						return nil, scan.StateReject
					}
					return nil, scan.StateAccept
				}
				return inComment(depth - 1), scan.StateContinue
			}
			if s.Rune() == '*' {
				return afterStar(depth), scan.StateContinue
			}
			return inComment(depth), scan.StateContinue
		}
	}

	inComment = func(depth int) scan.Rule {
		return func(s scan.Symbol) (scan.Rule, scan.State) {
			if s.IsEOF() || s.Rune() == 0 {
				if unfinished {
					return lex.PushBack(1, scan.StateAccept)
				}
				return nil, scan.StateReject
			}
			switch s.Rune() {
			case '/':
				return afterSlash(depth), scan.StateContinue
			case '*':
				return afterStar(depth), scan.StateContinue
			default:
				return inComment(depth), scan.StateContinue
			}
		}
	}

	return func(s scan.Symbol) (scan.Rule, scan.State) {
		if s.IsEOF() || s.Rune() != '/' {
			return nil, scan.StateReject
		}
		return func(s2 scan.Symbol) (scan.Rule, scan.State) {
			if s2.IsEOF() || s2.Rune() != '*' {
				return nil, scan.StateReject
			}
			return inComment(1), scan.StateContinue
		}, scan.StateContinue
	}
}
