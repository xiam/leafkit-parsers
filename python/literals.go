package python

import (
	"io"
	"strings"
	"unicode/utf8"

	scan "github.com/xiam/bytescan"
	"github.com/xiam/bytescan/bytesource"
	parsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/python/internal/pylex"
)

// checkBytes inspects raw source bytes of a comment, string, or bytes literal
// for invalid UTF-8, NUL bytes, and (when isBytes is true) non-ASCII bytes.
// It returns the first lexical diagnostic in byte order, or the zero value.
func checkBytes(raw string, start int64, isBytes bool) parsers.Diagnostic {
	for i := 0; i < len(raw); {
		b := raw[i]
		if b > 0 && b < utf8.RuneSelf {
			i++
			continue
		}
		if b == 0 {
			return diagnostic("nul", "source contains a NUL byte", start+int64(i), start+int64(i)+1)
		}
		r, width := utf8.DecodeRuneInString(raw[i:])
		if r == utf8.RuneError && width == 1 {
			return diagnostic("invalid-utf8", "source contains an invalid UTF-8 byte", start+int64(i), start+int64(i)+1)
		}
		if isBytes {
			return diagnostic("non-ascii-bytes", "bytes literals require ASCII source characters", start+int64(i), start+int64(i)+int64(width))
		}
		i += width
	}
	return parsers.Diagnostic{}
}

// findCodingCookie scans an eligible comment line using the Prosa-generated
// PEP 263 coding-cookie rule and returns the byte span of the declared
// encoding name relative to raw.
func findCodingCookie(raw string) (start, end int, ok bool) {
	sc := scan.NewWithCursor(bytesource.NewCursor(strings.NewReader(raw)))
	defer sc.Release()
	sc.MustAddRule(tCodingCookie, ruleCodingCookie)
	sc.MustAddRule(tCodingSkip, ruleCodingSkip)
	for {
		tok, err := sc.Next()
		if err != nil {
			return 0, 0, false
		}
		if tok.Type() != tCodingCookie {
			continue
		}
		text := tok.Text()
		// text matches `coding[=:][ \t]*[-A-Za-z0-9_.]+`.
		nameOffset := len("coding:")
		for nameOffset < len(text) && (text[nameOffset] == ' ' || text[nameOffset] == '\t') {
			nameOffset++
		}
		tokStart := tok.ByteOffset()
		return tokStart + nameOffset, tokStart + tok.Len(), true
	}
}

func (s *lexer) checkComment(raw string, start int64) parsers.Diagnostic {
	diag := checkBytes(raw, start, false)
	if !s.checkEncoding {
		return diag
	}
	cs, ce, ok := findCodingCookie(raw)
	if !ok {
		return diag
	}
	s.checkEncoding = false
	encoding := strings.ReplaceAll(strings.ToLower(raw[cs:ce]), "_", "-")
	if encoding == "utf-8" || strings.HasPrefix(encoding, "utf-8-") ||
		(encoding == "utf8" || encoding == "utf" || encoding == "u8" || encoding == "cp65001") && !s.utf8BOM {
		return diag
	}
	// A declared encoding takes precedence over incidental invalid UTF-8
	// detected while reading the declaration itself.
	s.enterOpaque()
	return diagnostic("unsupported-encoding", "source encoding must be UTF-8", start+int64(cs), start+int64(ce))
}

func (s *lexer) checkNumber(raw string, start, end int64) (parsers.Diagnostic, error) {
	var diag parsers.Diagnostic
	if msg, relStart, relEnd, ok := pylex.ValidateNumber(raw); !ok {
		diag = diagnostic("invalid-number", msg, start+int64(relStart), start+int64(relEnd))
	}
	return s.checkNumberSuffix(diag, start, end)
}

func (s *lexer) checkNumberSuffix(diag parsers.Diagnostic, start, end int64) (parsers.Diagnostic, error) {
	if diag.Code != "" {
		return diag, nil
	}
	lr, err := s.cur.PeekRune()
	if err == io.EOF {
		return diag, nil
	}
	if err != nil {
		return parsers.Diagnostic{}, s.scanError(err)
	}
	if pylex.IdentContinueClass(lr.Rune()) {
		return diagnostic("invalid-number", "unexpected character after number", start, end), nil
	}
	return diag, nil
}
