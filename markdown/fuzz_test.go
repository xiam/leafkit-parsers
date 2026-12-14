package markdown

import (
	"bytes"
	"reflect"
	"testing"
)

// FuzzLex checks what must hold for any bytes: Lex does not panic, does not
// fail, returns an exact partition of the text, keeps every rejected
// candidate inside the text, and returns the same result when asked again.
func FuzzLex(f *testing.F) {
	for _, cases := range allCases {
		for _, tc := range cases {
			f.Add([]byte(tc.text))
		}
	}
	for _, tc := range corpus(f) {
		f.Add([]byte(tc.Markdown))
	}
	for _, text := range hostile(256) {
		f.Add(text)
	}
	f.Add([]byte("\xff\xfe`\x80<!--\xc3[\xed\xa0\x80](\xf4\x90)"))

	f.Fuzz(func(t *testing.T, text []byte) {
		if len(text) > MaxTextBytes {
			t.Skip()
		}
		result, err := Lex(text)
		if err != nil {
			t.Fatalf("Lex(%q): %v", text, err)
		}
		if err := checkPartition(result.Regions, 0, len(text)); err != nil {
			t.Fatalf("Lex(%q): %v", text, err)
		}
		if len(result.Rejected) > MaxRejected {
			t.Fatalf("Lex(%q): %d rejected candidates", text, len(result.Rejected))
		}
		for _, r := range result.Rejected {
			if r.Reason == ReasonLexerFailure {
				t.Fatalf("Lex(%q): the lexer failed", text)
			}
			if r.Length < 1 || r.Offset < 0 || r.Offset+r.Length > len(text) {
				t.Fatalf("Lex(%q): rejected range %d+%d", text, r.Offset, r.Length)
			}
		}
		again, _ := Lex(text)
		if !reflect.DeepEqual(result, again) {
			t.Fatalf("Lex(%q): two calls gave two results", text)
		}

		// Where CommonMark leaves no doubt that a text is raw HTML, or that
		// the lexer must be in doubt, nothing in it is code, whatever the
		// text is.
		for _, wrapped := range rawWrappings(text) {
			if len(wrapped) > MaxTextBytes {
				continue
			}
			result, _ := Lex(wrapped)
			if err := checkPartition(result.Regions, 0, len(wrapped)); err != nil {
				t.Fatalf("Lex(%q): %v", wrapped, err)
			}
			if kind, found := codeIn(result.Regions); found {
				t.Fatalf("Lex(%q): a %s region in raw HTML", wrapped, kind)
			}
		}
		// In the rows of a table no code span runs over a "|".
		if row, ok := tableWrapping(text); ok {
			result, _ := Lex(row)
			if at, found := pipeInCode(row, result.Regions); found {
				t.Fatalf("Lex(%q): the code span at %d runs over the end of a table cell", row, at)
			}
		}
	})
}

// rawWrappings returns texts that hold text in raw HTML, for the wrappings
// that text cannot leave.
//
// A pre, script or style block at the start of a text ends only at a line
// with a closing tag of one of them, so a text with no such tag stays in it.
// The same block in a list item may also end with the item: the lexer is in
// doubt there, and must stay in doubt. A div block ends at a blank line, so a
// text with no blank line stays in it.
func rawWrappings(text []byte) [][]byte {
	var wrapped [][]byte
	lower := bytes.ToLower(text)
	closes := false
	for _, tag := range []string{"</pre>", "</script>", "</style>", "</textarea>"} {
		closes = closes || bytes.Contains(lower, []byte(tag))
	}
	if !closes {
		for _, open := range []string{"<pre>\n", "<script>\n", "<STYLE>\n", "- item\n  <pre>\n", "> <script>\n", "<textarea>\n"} {
			wrapped = append(wrapped, append([]byte(open), text...))
		}
	}
	if !hasBlankLine(text) {
		wrapped = append(wrapped, append([]byte("<div>\n"), text...))
	}
	return wrapped
}

// hasBlankLine reports whether a line of text is empty or holds only blanks.
// The end of the text after a line ending is not a line.
func hasBlankLine(text []byte) bool {
	blank := true
	for i, b := range text {
		switch {
		case b == '\n' && i > 0 && text[i-1] == '\r':
			// The second byte of a line ending.
		case b == '\n' || b == '\r':
			if blank {
				return true
			}
			blank = true
		case b != ' ' && b != '\t':
			blank = false
		}
	}
	return false
}

// tableWrapping returns text as the rows of a table: after a header row and
// a delimiter row. A table ends at a blank line, so a text with a blank line
// has no wrapping.
func tableWrapping(text []byte) ([]byte, bool) {
	if hasBlankLine(text) {
		return nil, false
	}
	row := append([]byte("a | b\n--|--\n"), text...)
	return row, len(row) <= MaxTextBytes
}

// pipeInCode returns the offset of an inline code region, or of one inside a
// region, that holds a "|".
func pipeInCode(text []byte, regions []Region) (int, bool) {
	for _, r := range regions {
		if r.Kind == InlineCode && bytes.IndexByte(text[r.Offset:r.Offset+r.Length], '|') >= 0 {
			return r.Offset, true
		}
		if at, found := pipeInCode(text, r.Inner); found {
			return at, true
		}
	}
	return 0, false
}

// codeIn reports whether regions, or the regions inside them, hold code.
func codeIn(regions []Region) (Kind, bool) {
	for _, r := range regions {
		if r.Kind == FencedCode || r.Kind == InlineCode {
			return r.Kind, true
		}
		if kind, found := codeIn(r.Inner); found {
			return kind, true
		}
	}
	return "", false
}
