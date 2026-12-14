package python

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	scan "github.com/xiam/bytescan"
	"github.com/xiam/bytescan/cursor"
	parsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/python/internal/pylex"
)

const (
	tNewline        scan.TokenType = "NEWLINE"
	tSpace          scan.TokenType = "SPACE"
	tComment        scan.TokenType = "COMMENT"
	tContinuation   scan.TokenType = "CONTINUATION"
	tStringSQ       scan.TokenType = "STRING_SQ"
	tStringDQ       scan.TokenType = "STRING_DQ"
	tBytesSQ        scan.TokenType = "BYTES_SQ"
	tBytesDQ        scan.TokenType = "BYTES_DQ"
	tInterpOpener   scan.TokenType = "INTERP_OPENER"
	tUntermStringSQ scan.TokenType = "UNTERM_STRING_SQ"
	tUntermStringDQ scan.TokenType = "UNTERM_STRING_DQ"
	tUntermBytesSQ  scan.TokenType = "UNTERM_BYTES_SQ"
	tUntermBytesDQ  scan.TokenType = "UNTERM_BYTES_DQ"
	tNumber         scan.TokenType = "NUMBER"
	tIdentifier     scan.TokenType = "IDENTIFIER"
	tOpenDelim      scan.TokenType = "OPEN_DELIM"
	tCloseDelim     scan.TokenType = "CLOSE_DELIM"
	tSeparator      scan.TokenType = "SEPARATOR"
	tOperator       scan.TokenType = "OPERATOR"

	tCodingCookie scan.TokenType = "CODING_COOKIE"
	tCodingSkip   scan.TokenType = "CODING_SKIP"

	// opaqueChunkBytes bounds each opaque read chunk so streaming stays in
	// fixed memory while stopping at exact MaxTokenBytes without over-reading.
	opaqueChunkBytes = 4096

	// maxLookaheadBytes gives bytescan bounded read-ahead beyond MaxTokenBytes
	// so a token of exact length MaxTokenBytes followed by a delimiter rune
	// (up to 4 UTF-8 bytes) or multi-byte terminator can settle before the
	// public MaxTokenBytes cap is enforced on the committed span.
	maxLookaheadBytes = 16
)

var (
	ruleNewline        = pylex.ProsaNewline()
	ruleSpace          = pylex.ProsaSpace()
	ruleComment        = pylex.ProsaComment()
	ruleContinuation   = pylex.ContinuationRule()
	ruleStringSQ       = pylex.ProsaStringSQ()
	ruleStringDQ       = pylex.ProsaStringDQ()
	ruleBytesSQ        = pylex.ProsaBytesSQ()
	ruleBytesDQ        = pylex.ProsaBytesDQ()
	ruleInterpOpener   = pylex.ProsaInterpOpener()
	ruleUntermStringSQ = pylex.ProsaUnterminatedStringSQ()
	ruleUntermStringDQ = pylex.ProsaUnterminatedStringDQ()
	ruleUntermBytesSQ  = pylex.ProsaUnterminatedBytesSQ()
	ruleUntermBytesDQ  = pylex.ProsaUnterminatedBytesDQ()
	ruleNumber         = pylex.ProsaNumber()
	ruleIdentifier     = pylex.IdentifierRule()
	ruleOpenDelim      = pylex.ProsaOpenDelim()
	ruleCloseDelim     = pylex.ProsaCloseDelim()
	ruleSeparator      = pylex.ProsaSeparator()
	ruleOperator       = pylex.ProsaOperator()

	ruleCodingCookie = pylex.ProsaCodingCookie()
	ruleCodingSkip   = pylex.ProsaCodingSkip()
)

type lexer struct {
	cur    *cursor.Reader
	in     *hashInput
	normal *scan.Scanner

	opaqueBuf [opaqueChunkBytes]byte

	checkedBOM    bool
	checkEncoding bool
	firstNewline  bool
	utf8BOM       bool
	opaque        bool
}

func newLexer(cur *cursor.Reader, in *hashInput) *lexer {
	return &lexer{
		cur:           cur,
		in:            in,
		checkEncoding: true,
	}
}

func (s *lexer) close() {
	if s.normal != nil {
		s.normal.Release()
		s.normal = nil
	}
}

func (s *lexer) ensureNormal() *scan.Scanner {
	if s.normal != nil {
		return s.normal
	}
	sc := scan.NewWithCursorOptions(s.cur, scan.WithMaxTokenBytes(MaxTokenBytes+maxLookaheadBytes))
	sc.MustAddRule(tNewline, ruleNewline)
	sc.MustAddRule(tSpace, ruleSpace)
	sc.MustAddRule(tComment, ruleComment)
	sc.MustAddRule(tContinuation, ruleContinuation)
	sc.MustAddRule(tStringSQ, ruleStringSQ)
	sc.MustAddRule(tStringDQ, ruleStringDQ)
	sc.MustAddRule(tBytesSQ, ruleBytesSQ)
	sc.MustAddRule(tBytesDQ, ruleBytesDQ)
	sc.MustAddRule(tInterpOpener, ruleInterpOpener)
	sc.MustAddRule(tUntermStringSQ, ruleUntermStringSQ)
	sc.MustAddRule(tUntermStringDQ, ruleUntermStringDQ)
	sc.MustAddRule(tUntermBytesSQ, ruleUntermBytesSQ)
	sc.MustAddRule(tUntermBytesDQ, ruleUntermBytesDQ)
	sc.MustAddRule(tNumber, ruleNumber)
	sc.MustAddRule(tIdentifier, ruleIdentifier)
	sc.MustAddRule(tOpenDelim, ruleOpenDelim)
	sc.MustAddRule(tCloseDelim, ruleCloseDelim)
	sc.MustAddRule(tSeparator, ruleSeparator)
	sc.MustAddRule(tOperator, ruleOperator)
	s.normal = sc
	return sc
}

func (s *lexer) enterOpaque() {
	s.opaque = true
	if s.normal != nil {
		s.normal.Release()
		s.normal = nil
	}
}

func (s *lexer) scanError(err error) error {
	switch {
	case s.in.err != nil && (errors.Is(err, errInputRead) || errors.Is(err, s.in.err)):
		return fmt.Errorf("python: read input: %w", s.in.err)
	case errors.Is(err, scan.ErrTokenTooLarge) || errors.Is(err, cursor.ErrRetentionExceeded):
		return fmt.Errorf("python: %w: token exceeds %d bytes: %w", parsers.ErrTokenTooLarge, MaxTokenBytes, err)
	default:
		return fmt.Errorf("python: scan: %w", err)
	}
}

func diagnostic(code, message string, start, end int64) parsers.Diagnostic {
	return parsers.Diagnostic{
		Code:    "python:" + code,
		Message: message,
		Stage:   parsers.Lexical,
		Start:   start,
		End:     end,
	}
}

func (s *lexer) next() (parsers.Token, parsers.Diagnostic, bool, error) {
	if !s.checkedBOM {
		tok, diag, ok, err := s.checkBOM()
		if err != nil || ok {
			return tok, diag, ok, err
		}
	}
	if s.opaque {
		return s.nextOpaque()
	}

	tok, err := s.ensureNormal().Next()
	if err == io.EOF {
		return parsers.Token{}, parsers.Diagnostic{}, false, nil
	}
	if err != nil {
		return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
	}

	span := tok.Span()
	start := int64(span.Start().ByteOffset())
	end := int64(span.End().ByteOffset())
	if end-start > MaxTokenBytes {
		return parsers.Token{}, parsers.Diagnostic{}, false, fmt.Errorf("python: %w: token at byte %d exceeds %d bytes", parsers.ErrTokenTooLarge, start, MaxTokenBytes)
	}

	switch tok.Type() {
	case tNewline:
		if s.firstNewline {
			s.checkEncoding = false
		}
		s.firstNewline = true
		return parsers.Token{Kind: NewlineKind, Class: parsers.ClassSpace, Start: start, End: end}, parsers.Diagnostic{}, true, nil

	case tSpace:
		return parsers.Token{Kind: SpaceKind, Class: parsers.ClassSpace, Start: start, End: end}, parsers.Diagnostic{}, true, nil

	case tComment:
		raw, err := s.cur.SpanText(span)
		if err != nil {
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		diag := s.checkComment(raw, start)
		return parsers.Token{Kind: CommentKind, Class: parsers.ClassComment, Start: start, End: end}, diag, true, nil
	}

	// A line containing code ends the search for an encoding declaration.
	s.checkEncoding = false

	switch tok.Type() {
	case tContinuation:
		return parsers.Token{Kind: ContinuationKind, Class: parsers.ClassSpace, Start: start, End: end}, parsers.Diagnostic{}, true, nil

	case tStringSQ, tStringDQ:
		raw, err := s.cur.SpanText(span)
		if err != nil {
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		diag := checkBytes(raw, start, false)
		return parsers.Token{Kind: StringKind, Class: parsers.ClassString, Start: start, End: end}, diag, true, nil

	case tUntermStringSQ, tUntermStringDQ:
		raw, err := s.cur.SpanText(span)
		if err != nil {
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		diag := checkBytes(raw, start, false)
		if diag.Code == "" {
			diag = diagnostic("unterminated-literal", "literal did not reach its closing quote", start, end)
		}
		return parsers.Token{Kind: StringKind, Class: parsers.ClassString, Start: start, End: end}, diag, true, nil

	case tBytesSQ, tBytesDQ:
		raw, err := s.cur.SpanText(span)
		if err != nil {
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		diag := checkBytes(raw, start, true)
		return parsers.Token{Kind: BytesKind, Class: parsers.ClassString, Start: start, End: end}, diag, true, nil

	case tUntermBytesSQ, tUntermBytesDQ:
		raw, err := s.cur.SpanText(span)
		if err != nil {
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		diag := checkBytes(raw, start, true)
		if diag.Code == "" {
			diag = diagnostic("unterminated-literal", "literal did not reach its closing quote", start, end)
		}
		return parsers.Token{Kind: BytesKind, Class: parsers.ClassString, Start: start, End: end}, diag, true, nil

	case tInterpOpener:
		s.enterOpaque()
		diag := diagnostic("unsupported-literal", "formatted and template strings are unsupported", start, end)
		return parsers.Token{Kind: OpaqueKind, Class: parsers.ClassOther, Start: start, End: end}, diag, true, nil

	case tNumber:
		diag, err := s.checkNumber(tok.Text(), start, end)
		if err != nil {
			return parsers.Token{}, parsers.Diagnostic{}, false, err
		}
		return parsers.Token{Kind: NumberKind, Class: parsers.ClassNumber, Start: start, End: end}, diag, true, nil

	case tIdentifier:
		if end-start <= 8 {
			if kind, ok := keywords[tok.Text()]; ok {
				return parsers.Token{Kind: kind, Class: parsers.ClassKeyword, Start: start, End: end}, parsers.Diagnostic{}, true, nil
			}
		}
		return parsers.Token{Kind: IdentifierKind, Class: parsers.ClassIdentifier, Start: start, End: end}, parsers.Diagnostic{}, true, nil

	case tOpenDelim, tCloseDelim, tSeparator, tOperator:
		op := operators[tok.Text()]
		return parsers.Token{Kind: op.kind, Class: op.class, Start: start, End: end}, parsers.Diagnostic{}, true, nil

	default:
		// scan.TokenTypeUnknown: single rune or single invalid UTF-8 byte.
		raw, err := s.cur.SpanText(span)
		if err != nil {
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		r, width := utf8.DecodeRuneInString(raw)
		var diag parsers.Diagnostic
		switch {
		case r == utf8.RuneError && width == 1:
			diag = diagnostic("invalid-utf8", "source contains an invalid UTF-8 byte", start, start+1)
		case r == 0:
			diag = diagnostic("nul", "source contains a NUL byte", start, start+1)
		default:
			diag = diagnostic("illegal-character", "character starts no Python token", start, end)
		}
		return parsers.Token{Kind: IllegalKind, Class: parsers.ClassOther, Start: start, End: end}, diag, true, nil
	}
}

func (s *lexer) checkBOM() (parsers.Token, parsers.Diagnostic, bool, error) {
	s.checkedBOM = true
	cp := s.cur.Checkpoint()
	reset := func() (parsers.Token, parsers.Diagnostic, bool, error) {
		if err := cp.Reset(); err != nil {
			cp.Release()
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		cp.Release()
		return parsers.Token{}, parsers.Diagnostic{}, false, nil
	}

	var buf [4]byte
	// Probe byte-by-byte only while the observed prefix can still match a BOM,
	// so non-BOM inputs never read past an already-complete first token.
	n, err := readUpTo(s.cur, buf[:1])
	if err != nil {
		cp.Release()
		return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
	}
	if n == 0 {
		cp.Release()
		return parsers.Token{}, parsers.Diagnostic{}, false, nil
	}
	switch buf[0] {
	case 0xef:
		n, err = readUpTo(s.cur, buf[1:2])
		if err != nil {
			cp.Release()
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		if n == 0 || buf[1] != 0xbb {
			return reset()
		}
		n, err = readUpTo(s.cur, buf[2:3])
		if err != nil {
			cp.Release()
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		if n == 0 || buf[2] != 0xbf {
			return reset()
		}
		if _, _, _, err := reset(); err != nil {
			return parsers.Token{}, parsers.Diagnostic{}, false, err
		}
		if _, _, err := s.cur.ReadRune(); err != nil {
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		s.utf8BOM = true
		return parsers.Token{Kind: BOMKind, Class: parsers.ClassSpace, Start: 0, End: 3}, parsers.Diagnostic{}, true, nil

	case 0xfe:
		n, err = readUpTo(s.cur, buf[1:2])
		if err != nil {
			cp.Release()
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		if n == 0 || buf[1] != 0xff {
			return reset()
		}
		if err := cp.Commit(); err != nil {
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		s.enterOpaque()
		return parsers.Token{Kind: OpaqueKind, Class: parsers.ClassOther, Start: 0, End: 2},
			diagnostic("unsupported-encoding", "source encoding must be UTF-8", 0, 2), true, nil

	case 0xff:
		n, err = readUpTo(s.cur, buf[1:2])
		if err != nil {
			cp.Release()
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		if n == 0 || buf[1] != 0xfe {
			return reset()
		}
		n, err = readUpTo(s.cur, buf[2:3])
		if err != nil {
			cp.Release()
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		if n == 1 && buf[2] == 0x00 {
			n, err = readUpTo(s.cur, buf[3:4])
			if err != nil {
				cp.Release()
				return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
			}
			if n == 1 && buf[3] == 0x00 {
				if err := cp.Commit(); err != nil {
					return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
				}
				s.enterOpaque()
				return parsers.Token{Kind: OpaqueKind, Class: parsers.ClassOther, Start: 0, End: 4},
					diagnostic("unsupported-encoding", "source encoding must be UTF-8", 0, 4), true, nil
			}
		}
		if _, _, _, err := reset(); err != nil {
			return parsers.Token{}, parsers.Diagnostic{}, false, err
		}
		if _, err := readUpTo(s.cur, buf[:2]); err != nil {
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		s.enterOpaque()
		return parsers.Token{Kind: OpaqueKind, Class: parsers.ClassOther, Start: 0, End: 2},
			diagnostic("unsupported-encoding", "source encoding must be UTF-8", 0, 2), true, nil

	case 0x00:
		n, err = readUpTo(s.cur, buf[1:2])
		if err != nil {
			cp.Release()
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		if n == 0 || buf[1] != 0x00 {
			return reset()
		}
		n, err = readUpTo(s.cur, buf[2:3])
		if err != nil {
			cp.Release()
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		if n == 0 || buf[2] != 0xfe {
			return reset()
		}
		n, err = readUpTo(s.cur, buf[3:4])
		if err != nil {
			cp.Release()
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		if n == 0 || buf[3] != 0xff {
			return reset()
		}
		if err := cp.Commit(); err != nil {
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
		s.enterOpaque()
		return parsers.Token{Kind: OpaqueKind, Class: parsers.ClassOther, Start: 0, End: 4},
			diagnostic("unsupported-encoding", "source encoding must be UTF-8", 0, 4), true, nil

	default:
		return reset()
	}
}

func readUpTo(r io.Reader, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := r.Read(buf[total:])
		total += n
		if err == io.EOF {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

func (s *lexer) nextOpaque() (parsers.Token, parsers.Diagnostic, bool, error) {
	start := int64(s.cur.Cursor().ByteOffset())
	var total int64
	for total < MaxTokenBytes {
		want := int(min(MaxTokenBytes-total, opaqueChunkBytes))
		cp := s.cur.Checkpoint()
		n, err := s.cur.Read(s.opaqueBuf[:want])
		if n > 0 {
			nl := -1
			for i := 0; i < n; i++ {
				if s.opaqueBuf[i] == '\r' || s.opaqueBuf[i] == '\n' {
					nl = i
					break
				}
			}
			if nl == 0 && total == 0 {
				first := s.opaqueBuf[0]
				if err := cp.Reset(); err != nil {
					cp.Release()
					return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
				}
				cp.Release()
				// Consume the newline byte (and a following '\n' for CRLF).
				if _, err := readUpTo(s.cur, s.opaqueBuf[:1]); err != nil {
					return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
				}
				width := int64(1)
				if first == '\r' {
					cp2 := s.cur.Checkpoint()
					m, err2 := readUpTo(s.cur, s.opaqueBuf[:1])
					if err2 != nil {
						cp2.Release()
						return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err2)
					}
					if m == 1 && s.opaqueBuf[0] == '\n' {
						if err := cp2.Commit(); err != nil {
							return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
						}
						width = 2
					} else {
						if err := cp2.Reset(); err != nil {
							cp2.Release()
							return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
						}
						cp2.Release()
					}
				}
				return parsers.Token{Kind: NewlineKind, Class: parsers.ClassSpace, Start: start, End: start + width}, parsers.Diagnostic{}, true, nil
			}
			if nl >= 0 {
				if err := cp.Reset(); err != nil {
					cp.Release()
					return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
				}
				cp.Release()
				if nl > 0 {
					if _, err := readUpTo(s.cur, s.opaqueBuf[:nl]); err != nil {
						return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
					}
					total += int64(nl)
				}
				return parsers.Token{Kind: OpaqueKind, Class: parsers.ClassOther, Start: start, End: start + total}, parsers.Diagnostic{}, true, nil
			}
			if err := cp.Commit(); err != nil {
				return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
			}
			total += int64(n)
			if total == MaxTokenBytes {
				return parsers.Token{Kind: OpaqueKind, Class: parsers.ClassOther, Start: start, End: start + total}, parsers.Diagnostic{}, true, nil
			}
		} else {
			cp.Release()
		}
		if err == io.EOF {
			if total > 0 {
				return parsers.Token{Kind: OpaqueKind, Class: parsers.ClassOther, Start: start, End: start + total}, parsers.Diagnostic{}, true, nil
			}
			return parsers.Token{}, parsers.Diagnostic{}, false, nil
		}
		if err != nil {
			return parsers.Token{}, parsers.Diagnostic{}, false, s.scanError(err)
		}
	}
	return parsers.Token{Kind: OpaqueKind, Class: parsers.ClassOther, Start: start, End: start + total}, parsers.Diagnostic{}, true, nil
}

var keywords = func() map[string]string {
	words := strings.Fields("False None True and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield")
	kinds := make(map[string]string, len(words))
	for _, word := range words {
		kinds[word] = "python:" + word
	}
	return kinds
}()

type operator struct {
	kind  string
	class parsers.Class
}

var operators = func() map[string]operator {
	kinds := make(map[string]operator)
	add := func(class parsers.Class, spellings string) {
		for _, spelling := range strings.Fields(spellings) {
			kinds[spelling] = operator{"python:" + spelling, class}
		}
	}
	add(parsers.ClassOpen, "( [ {")
	add(parsers.ClassClose, ") ] }")
	add(parsers.ClassSeparator, ", ; :")
	add(parsers.ClassOperator, "+ - * ** / // % @ << >> & | ^ ~ := < > <= >= == != = += -= *= /= //= %= @= &= |= ^= >>= <<= **= . ... ->")
	return kinds
}()
