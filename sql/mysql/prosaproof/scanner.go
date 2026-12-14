package prosaproof

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	scan "github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	lex "github.com/xiam/bytescan/rules/core"
	p "github.com/xiam/leafkit/parser"
	"github.com/xiam/leafkit/tree"
)

// UnknownTokenKind is emitted when the ByteScan scanner encounters an
// unrecognized byte or unterminated literal/comment.
const UnknownTokenKind = "UNKNOWN"

// SQLMode configures MySQL 8.4 lexical mode flags that alter token kinds
// before parsing.
type SQLMode struct {
	// PipesAsConcat switches "||" from OR2_SYM (logical OR) to OR_OR_SYM
	// (string concatenation, matching MySQL PIPES_AS_CONCAT).
	PipesAsConcat bool
	// ANSIQuotes switches double-quoted literals from TEXT_STRING to
	// IDENT_QUOTED (matching MySQL ANSI_QUOTES).
	ANSIQuotes bool
	// IgnoreSpace allows whitespace (but not comments, matching MySQL
	// MY_LEX_SKIP) between an SG_FUNCTIONS word (e.g. COUNT) and "(" to still
	// emit its function token. When false, "(" must immediately follow the word.
	IgnoreSpace bool
}

// DefaultMode returns MySQL 8.4's default lexical SQLMode (PIPES_AS_CONCAT=false,
// ANSI_QUOTES=false, IGNORE_SPACE=false).
func DefaultMode() SQLMode {
	return SQLMode{}
}

type rawToken struct {
	kind   string
	text   string
	start  int
	end    int
	trivia bool
}

func makeByteScanner(sql string, mode SQLMode) *scan.Scanner {
	orTok := scan.TokenType("OR2_SYM")
	if mode.PipesAsConcat {
		orTok = scan.TokenType("OR_OR_SYM")
	}

	s := scan.NewWithCursor(cursor.NewReader(strings.NewReader(sql)))

	// Trivia: whitespace and MySQL comments (-- <hws|LF>, #, /* ... */).
	wsChar := lex.RuneSet(" \t\r\n\f\v")
	hwsChar := lex.RuneSet(" \t\r\f\v")
	s.MustAddRule("WS", lex.RuneRun(wsChar))
	nonNL := lex.RuneSet("\n").Not()
	s.MustAddRule("LINE_COMMENT_DASH", lex.Choice(
		lex.Sequence(lex.Literal("--"), lex.Rune(hwsChar), lex.ZeroOrMore(lex.Rune(nonNL))),
		lex.Literal("--\n"),
	))
	s.MustAddRule("LINE_COMMENT_HASH", lex.Sequence(
		lex.Literal("#"),
		lex.ZeroOrMore(lex.Rune(nonNL)),
	))
	// Block comment: /* ... */ (non-nested).
	notStar := lex.RuneSet("*").Not()
	notStarOrSlash := lex.RuneSet("*/").Not()
	blockCommentBody := lex.ZeroOrMore(lex.Choice(
		lex.Rune(notStar),
		lex.Sequence(lex.OneOrMore(lex.Literal("*")), lex.Rune(notStarOrSlash)),
	))
	s.MustAddRule("BLOCK_COMMENT", lex.Sequence(
		lex.Literal("/*"),
		blockCommentBody,
		lex.OneOrMore(lex.Literal("*")),
		lex.Literal("/"),
	))
	// Unterminated block comment cannot cross a closing "*/", so closed
	// BLOCK_COMMENT always wins by maximal munch while unclosed "/*" is
	// classified as UNKNOWN instead of falling through to '/' '*'.
	s.MustAddRule("UNTERMINATED_COMMENT", lex.Sequence(
		lex.Literal("/*"),
		blockCommentBody,
		lex.ZeroOrMore(lex.Literal("*")),
	))

	// Quoted string and identifier literals.
	hexDigit := lex.RuneRange('0', '9').Or(lex.RuneRange('a', 'f')).Or(lex.RuneRange('A', 'F'))
	binDigit := lex.RuneSet("01")
	nonSQ := lex.RuneSet("'").Not()
	// MySQL requires an even number of hex digits inside x'...' / X'...'.
	// Register INVALID_HEX_LIT / INVALID_BIN_LIT after the valid rules so
	// malformed forms like x'f' or x'gg' become UNKNOWN instead of falling
	// through to IDENT("x") + TEXT_STRING.
	s.MustAddRule("HEX_NUM", lex.Choice(
		lex.Sequence(lex.Literal("0x"), lex.OneOrMore(lex.Rune(hexDigit))),
		lex.Sequence(lex.Rune(lex.RuneSet("xX")), lex.Literal("'"), lex.ZeroOrMore(lex.Sequence(lex.Rune(hexDigit), lex.Rune(hexDigit))), lex.Literal("'")),
	))
	s.MustAddRule("INVALID_HEX_LIT", lex.Sequence(
		lex.Rune(lex.RuneSet("xX")),
		lex.Literal("'"),
		lex.ZeroOrMore(lex.Rune(nonSQ)),
		lex.Literal("'"),
	))
	s.MustAddRule("BIN_NUM", lex.Choice(
		lex.Sequence(lex.Literal("0b"), lex.OneOrMore(lex.Rune(binDigit))),
		lex.Sequence(lex.Rune(lex.RuneSet("bB")), lex.Literal("'"), lex.ZeroOrMore(lex.Rune(binDigit)), lex.Literal("'")),
	))
	s.MustAddRule("INVALID_BIN_LIT", lex.Sequence(
		lex.Rune(lex.RuneSet("bB")),
		lex.Literal("'"),
		lex.ZeroOrMore(lex.Rune(nonSQ)),
		lex.Literal("'"),
	))

	sqBody := lex.ZeroOrMore(lex.Choice(
		lex.Literal("''"),
		lex.Sequence(lex.Literal("\\"), lex.Rune(lex.RuneRange(0, 0x10FFFF))),
		lex.Rune(lex.RuneSet("'\\").Not()),
	))
	s.MustAddRule("NCHAR_STRING", lex.Sequence(
		lex.Rune(lex.RuneSet("nN")),
		lex.Literal("'"),
		sqBody,
		lex.Literal("'"),
	))
	s.MustAddRule("TEXT_STRING", lex.Sequence(
		lex.Literal("'"),
		sqBody,
		lex.Literal("'"),
	))
	s.MustAddRule("UNTERMINATED_SQ", lex.Sequence(
		lex.Literal("'"),
		sqBody,
	))

	var dqBody scan.Rule
	if mode.ANSIQuotes {
		dqBody = lex.ZeroOrMore(lex.Choice(
			lex.Literal(`""`),
			lex.Rune(lex.RuneSet(`"`).Not()),
		))
	} else {
		dqBody = lex.ZeroOrMore(lex.Choice(
			lex.Literal(`""`),
			lex.Sequence(lex.Literal("\\"), lex.Rune(lex.RuneRange(0, 0x10FFFF))),
			lex.Rune(lex.RuneSet(`"\`).Not()),
		))
	}
	s.MustAddRule("DQ_LIT", lex.Sequence(
		lex.Literal(`"`),
		dqBody,
		lex.Literal(`"`),
	))
	s.MustAddRule("UNTERMINATED_DQ", lex.Sequence(
		lex.Literal(`"`),
		dqBody,
	))

	btBody := lex.ZeroOrMore(lex.Choice(
		lex.Literal("``"),
		lex.Rune(lex.RuneSet("`").Not()),
	))
	s.MustAddRule("IDENT_QUOTED", lex.Sequence(
		lex.Literal("`"),
		btBody,
		lex.Literal("`"),
	))
	s.MustAddRule("UNTERMINATED_BT", lex.Sequence(
		lex.Literal("`"),
		btBody,
	))

	// Multi-character operators (longest match).
	s.MustAddRule("EQUAL_SYM", lex.Literal("<=>"))
	s.MustAddRule("JSON_UNQUOTED_SEPARATOR_SYM", lex.Literal("->>"))
	s.MustAddRule("JSON_SEPARATOR_SYM", lex.Literal("->"))
	s.MustAddRule(orTok, lex.Literal("||"))
	s.MustAddRule("AND_AND_SYM", lex.Literal("&&"))
	s.MustAddRule("LE", lex.Literal("<="))
	s.MustAddRule("GE", lex.Literal(">="))
	s.MustAddRule("NE", lex.Choice(lex.Literal("<>"), lex.Literal("!=")))
	s.MustAddRule("SHIFT_LEFT", lex.Literal("<<"))
	s.MustAddRule("SHIFT_RIGHT", lex.Literal(">>"))
	s.MustAddRule("SET_VAR", lex.Literal(":="))

	// Single-character named operators.
	s.MustAddRule("EQ", lex.Literal("="))
	s.MustAddRule("LT", lex.Literal("<"))
	s.MustAddRule("GT_SYM", lex.Literal(">"))
	s.MustAddRule("PARAM_MARKER", lex.Literal("?"))

	// Numeric literals.
	digit := lex.RuneRange('0', '9')
	expPart := lex.Sequence(
		lex.Rune(lex.RuneSet("eE")),
		lex.Optional(lex.Rune(lex.RuneSet("+-"))),
		lex.RuneRun(digit),
	)
	s.MustAddRule("FLOAT_NUM", lex.Choice(
		lex.Sequence(lex.RuneRun(digit), lex.Literal("."), lex.ZeroOrMore(lex.Rune(digit)), expPart),
		lex.Sequence(lex.Literal("."), lex.RuneRun(digit), expPart),
		lex.Sequence(lex.RuneRun(digit), expPart),
	))
	// MySQL 8.4 sql_lex.cc:1772-1788: once a dotted numeric literal enters an
	// exponent marker [eE] (with optional [+-]) without a following digit, MySQL
	// takes the single-character fallback rather than returning DECIMAL_NUM.
	badExpPart := lex.Sequence(
		lex.Rune(lex.RuneSet("eE")),
		lex.Optional(lex.Rune(lex.RuneSet("+-"))),
	)
	s.MustAddRule("INVALID_FLOAT_LIT", lex.Choice(
		lex.Sequence(lex.RuneRun(digit), lex.Literal("."), lex.ZeroOrMore(lex.Rune(digit)), badExpPart),
		lex.Sequence(lex.Literal("."), lex.RuneRun(digit), badExpPart),
	))
	s.MustAddRule("DECIMAL_NUM", lex.Choice(
		lex.Sequence(lex.RuneRun(digit), lex.Literal("."), lex.ZeroOrMore(lex.Rune(digit))),
		lex.Sequence(lex.Literal("."), lex.RuneRun(digit)),
	))
	s.MustAddRule("INT_LIT", lex.RuneRun(digit))

	// Identifiers and keywords (resolved post-scan using lex_gen.go tables).
	// MySQL 8.4 allows unquoted identifiers starting with digits when they
	// contain at least one non-digit identifier character (e.g. 123abc,
	// 0x1g, 0b12, 1efoo), EXCEPT that a complete scientific-notation exponent
	// prefix ([0-9]+[eE][+-]?[0-9]+) returns FLOAT_NUM immediately at the end
	// of the exponent digits so following text lexes normally (e.g. 1e2foo ->
	// FLOAT_NUM("1e2") + IDENT("foo"), 1e2FROM -> FLOAT_NUM("1e2") + FROM).
	// Registered after FLOAT_NUM/HEX_NUM/BIN_NUM so exact numeric/hex/bit
	// literals win ties while longer non-exponent identifier spellings win
	// by maximal munch.
	identStart := lex.RuneRange('a', 'z').Or(lex.RuneRange('A', 'Z')).Or(lex.RuneSet("_$"))
	identStartNoExp := lex.RuneRange('a', 'd').Or(lex.RuneRange('f', 'z')).Or(lex.RuneRange('A', 'D')).Or(lex.RuneRange('F', 'Z')).Or(lex.RuneSet("_$"))
	expChar := lex.RuneSet("eE")
	identCont := identStart.Or(digit)
	s.MustAddRule("WORD", lex.Sequence(lex.Rune(identStart), lex.ZeroOrMore(lex.Rune(identCont))))
	s.MustAddRule("NUM_IDENT", lex.Choice(
		lex.Sequence(lex.RuneRun(digit), lex.Rune(identStartNoExp), lex.ZeroOrMore(lex.Rune(identCont))),
		lex.Sequence(lex.RuneRun(digit), lex.Rune(expChar), lex.Optional(lex.Sequence(lex.Rune(identStart), lex.ZeroOrMore(lex.Rune(identCont))))),
	))

	// Single-character punctuation matched by p.Word(...) in mysql84_proof_gen.go.
	for _, ch := range []string{"!", "%", "&", "(", ")", "*", "+", ",", "-", ".", "/", "@", "^", "{", "|", "}", "~", ";"} {
		s.MustAddRule(scan.TokenType(ch), lex.Literal(ch))
	}

	return s
}

func classifyIntegerToken(text string) string {
	v, err := strconv.ParseUint(text, 10, 64)
	if err != nil {
		return "DECIMAL_NUM"
	}
	if v <= math.MaxInt32 {
		return "NUM"
	}
	if v <= math.MaxInt64 {
		return "LONG_NUM"
	}
	return "ULONGLONG_NUM"
}

// SignificantTokens scans sql with DefaultMode and returns all non-trivia
// tokens with exact UTF-8 byte spans.
func SignificantTokens(source tree.SourceID, sql string) ([]p.Token, error) {
	return SignificantTokensWithMode(source, sql, DefaultMode())
}

func isASCIIIdentCont(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '$'
}

// scanPostDotIdent scans a MySQL post-dot unquoted identifier starting at pos
// in MY_LEX_IDENT_START state (entered after an adjacent unquoted identifier
// followed by '.'). Any non-empty maximal [0-9A-Za-z_$]+ run — including
// all-digit runs such as t.123 — is consumed as one IDENT token.
func scanPostDotIdent(sql string, pos int) (int, bool) {
	end := pos
	for end < len(sql) && isASCIIIdentCont(sql[end]) {
		end++
	}
	return end, end > pos
}

// SignificantTokensWithMode scans sql using ByteScan under the supplied MySQL
// SQLMode and returns all non-trivia tokens with exact UTF-8 byte spans.
func SignificantTokensWithMode(source tree.SourceID, sql string, mode SQLMode) ([]p.Token, error) {
	s := makeByteScanner(sql, mode)
	var raw []rawToken
	offset := 0
	for {
		// When "." is byte-adjacent to a preceding UNQUOTED identifier
		// (MY_LEX_IDENT -> MY_LEX_IDENT_SEP -> MY_LEX_IDENT_START in MySQL
		// sql_lex.cc), consume "." and any maximal [0-9A-Za-z_$]+ run (including
		// all-digit t.123 and exponent-like t.1e2foo) directly as IDENT.
		// Quoted identifiers (`t` / "t" in ANSI_QUOTES) reset to MY_LEX_START
		// in MySQL so `t`.123abc scans .123 as DECIMAL_NUM under normal lexing.
		if offset < len(sql) && sql[offset] == '.' && len(raw) > 0 && !raw[len(raw)-1].trivia {
			prevKind := raw[len(raw)-1].kind
			if prevKind == "WORD" || prevKind == "NUM_IDENT" || prevKind == "IDENT" {
				if identEnd, ok := scanPostDotIdent(sql, offset+1); ok {
					// MySQL 8.4 sql_lex.cc:1572-1582: an adjacent word-dot-ident
					// qualifier bypasses keyword lookup on the left word too.
					raw[len(raw)-1].kind = "IDENT"
					raw = append(raw,
						rawToken{kind: ".", text: ".", start: offset, end: offset + 1},
						rawToken{kind: "IDENT", text: sql[offset+1 : identEnd], start: offset + 1, end: identEnd},
					)
					offset = identEnd
					s = makeByteScanner(sql[offset:], mode)
					continue
				}
			}
		}

		tok, err := s.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("mysql scanner error at byte %d: %w", offset, err)
		}
		text := tok.Text()
		start := offset
		end := start + len(text)
		offset = end

		kind := string(tok.Type())
		switch kind {
		case "WS", "LINE_COMMENT_DASH", "LINE_COMMENT_HASH", "BLOCK_COMMENT":
			raw = append(raw, rawToken{kind: kind, text: text, start: start, end: end, trivia: true})
		case "UNTERMINATED_COMMENT", "UNTERMINATED_SQ", "UNTERMINATED_DQ", "UNTERMINATED_BT", "INVALID_HEX_LIT", "INVALID_BIN_LIT", "INVALID_FLOAT_LIT", UnknownTokenKind:
			raw = append(raw, rawToken{kind: UnknownTokenKind, text: text, start: start, end: end})
		default:
			raw = append(raw, rawToken{kind: kind, text: text, start: start, end: end})
		}

		// Handle post-dot adjacent [xXbBnN]' when "." was preceded by whitespace
		// (e.g. `t .x'a''b'`), emitting IDENT for the letter and re-seating
		// ByteScan at the opening quote.
		if kind == "." && offset+1 < len(sql) && sql[offset+1] == '\'' {
			switch sql[offset] {
			case 'x', 'X', 'b', 'B', 'n', 'N':
				raw = append(raw, rawToken{
					kind:  "IDENT",
					text:  sql[offset : offset+1],
					start: offset,
					end:   offset + 1,
				})
				offset++
				s = makeByteScanner(sql[offset:], mode)
			}
		}
	}

	// Trailing "--" at exact EOF is a valid empty MySQL line comment.
	if len(raw) >= 2 &&
		raw[len(raw)-2].text == "-" && raw[len(raw)-1].text == "-" &&
		raw[len(raw)-2].end == raw[len(raw)-1].start &&
		raw[len(raw)-1].end == len(sql) {
		raw[len(raw)-2] = rawToken{
			kind:   "LINE_COMMENT_DASH",
			text:   "--",
			start:  raw[len(raw)-2].start,
			end:    raw[len(raw)-1].end,
			trivia: true,
		}
		raw = raw[:len(raw)-1]
	}

	out := make([]p.Token, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		rt := raw[i]
		if rt.trivia {
			continue
		}
		adjAfterDot := i > 0 && !raw[i-1].trivia && raw[i-1].kind == "."
		kind := rt.kind
		switch kind {
		case "DQ_LIT":
			if mode.ANSIQuotes {
				kind = "IDENT_QUOTED"
			} else {
				kind = "TEXT_STRING"
			}
		case "INT_LIT":
			kind = classifyIntegerToken(rt.text)
		case "NUM_IDENT":
			kind = "IDENT"
		case "WORD":
			// MySQL's qualified-identifier rule treats an unquoted word
			// immediately following "." (byte-adjacent, no whitespace or
			// comment gap) as IDENT even when it matches a reserved keyword.
			if adjAfterDot {
				kind = "IDENT"
				break
			}
			upper := strings.ToUpper(rt.text)
			// MySQL sql_lex.cc merges WITH followed by ROLLUP into WITH_ROLLUP_SYM.
			if upper == "WITH" {
				nextIdx := -1
				for j := i + 1; j < len(raw); j++ {
					if raw[j].trivia {
						continue
					}
					nextIdx = j
					break
				}
				if nextIdx >= 0 && raw[nextIdx].kind == "WORD" && strings.ToUpper(raw[nextIdx].text) == "ROLLUP" {
					out = append(out, p.Token{
						Kind: p.TokenKind("WITH_ROLLUP_SYM"),
						Text: sql[rt.start:raw[nextIdx].end],
						Span: tree.Span{Source: source, Start: rt.start, End: raw[nextIdx].end},
					})
					i = nextIdx
					continue
				}
			}
			if kwTok, ok := sqlKeywords[upper]; ok {
				kind = kwTok
			} else if fnTok, ok := sqlFunctionKeywords[upper]; ok {
				followedByLParen := false
				if mode.IgnoreSpace {
					// MySQL 8.4 IGNORE_SPACE advances only over whitespace
					// (MY_LEX_SKIP), never across comments.
					for j := i + 1; j < len(raw); j++ {
						if raw[j].kind == "WS" {
							continue
						}
						followedByLParen = !raw[j].trivia && raw[j].text == "("
						break
					}
				} else if i+1 < len(raw) && !raw[i+1].trivia && raw[i+1].text == "(" {
					followedByLParen = true
				}
				if followedByLParen {
					kind = fnTok
				} else {
					kind = "IDENT"
				}
			} else {
				kind = "IDENT"
			}
		}
		out = append(out, p.Token{
			Kind: p.TokenKind(kind),
			Text: rt.text,
			Span: tree.Span{Source: source, Start: rt.start, End: rt.end},
		})
	}
	return out, nil
}
