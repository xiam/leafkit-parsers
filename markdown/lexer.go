package markdown

import (
	"bytes"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/bytesource"
	"github.com/xiam/bytescan/cursor"
	"github.com/xiam/bytescan/modes"
)

// asciiEqualFold compares a and b under ASCII-only case folding ('A'..'Z' == 'a'..'z'),
// avoiding Go toolchain Unicode fold tables so results never vary across Go versions.
func asciiEqualFold(a []byte, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x >= 'A' && x <= 'Z' {
			x += 'a' - 'A'
		}
		if y >= 'A' && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// isExplicitBlankRune reports whether r is in the explicit fixed set of blank
// code points (ASCII white space plus the pinned Unicode space separators),
// without reading Go toolchain Unicode tables.
func isExplicitBlankRune(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ',
		0x0085, 0x00A0, 0x1680,
		0x2000, 0x2001, 0x2002, 0x2003, 0x2004,
		0x2005, 0x2006, 0x2007, 0x2008, 0x2009, 0x200A,
		0x2028, 0x2029, 0x202F, 0x205F, 0x3000:
		return true
	default:
		return false
	}
}

// isBlankLabel reports whether b contains only explicit blank code points.
func isBlankLabel(b []byte) bool {
	for len(b) > 0 {
		if b[0] < utf8.RuneSelf {
			if !isExplicitBlankRune(rune(b[0])) {
				return false
			}
			b = b[1:]
			continue
		}
		r, size := utf8.DecodeRune(b)
		if !isExplicitBlankRune(r) {
			return false
		}
		b = b[size:]
	}
	return true
}

// Lex labels each stretch of a Markdown text with its kind. The regions of
// the result cover the text exactly.
//
// Lex accepts any bytes, valid UTF-8 or not, up to MaxTextBytes, and always
// returns a result for them. The only error is ErrTooLarge.
//
// Lex is safe for concurrent use.
func Lex(text []byte) (Result, error) {
	if len(text) > MaxTextBytes {
		return Result{}, fmt.Errorf("%w: %d bytes, limit %d", ErrTooLarge, len(text), MaxTextBytes)
	}
	if len(text) == 0 {
		return Result{Regions: []Region{}}, nil
	}
	return lex(text), nil
}

// lex runs the lexer. If the lexer fails, the result is the strictest one:
// the whole text is prose, and one rejected candidate says so.
func lex(text []byte) (res Result) {
	defer func() {
		if recover() != nil {
			res = failed(text)
		}
	}()
	l := newLexer(text)
	l.run()
	regions, ok := fill(l.out, 0, len(text))
	if !ok {
		return failed(text)
	}
	l.res.Regions = regions
	return l.res
}

func failed(text []byte) Result {
	return Result{
		Regions:  []Region{{Kind: Prose, Offset: 0, Length: len(text)}},
		Rejected: []Rejected{{Kind: Prose, Offset: 0, Length: len(text), Reason: ReasonLexerFailure}},
	}
}

// fill returns regs with a prose region in every gap between from and to. It
// reports false if regs are not in order inside that range.
func fill(regs []Region, from, to int) ([]Region, bool) {
	out := make([]Region, 0, 2*len(regs)+1)
	at := from
	for _, r := range regs {
		if r.Offset < at || r.Length < 1 || r.Offset+r.Length > to {
			return nil, false
		}
		if r.Offset > at {
			out = append(out, Region{Kind: Prose, Offset: at, Length: r.Offset - at})
		}
		out = append(out, r)
		at = r.Offset + r.Length
	}
	if at < to {
		out = append(out, Region{Kind: Prose, Offset: at, Length: to - at})
	}
	return out, true
}

// zone says whether the current lines are raw HTML, where a renderer reads no
// Markdown.
type zone int

const (
	// zoneNone: the lines are Markdown.
	zoneNone zone = iota
	// zoneBlock: an HTML block that ends at the next blank line.
	zoneBlock
	// zoneRawText: a pre, script, style or textarea block. It ends at the
	// line that holds a closing tag of one of them.
	zoneRawText
	// zoneMaybe: the lines may be an HTML block that ends at the next
	// blank line. The lexer cannot tell.
	zoneMaybe
)

// token is one token of the active scanner, as a byte range of the text.
type token struct {
	typ      bytescan.TokenType
	off, end int
}

// opener is an open bracket that may become a link or an image.
type opener struct {
	off       int // the offset of "[" or "!["
	textStart int // the offset after the bracket
	image     bool
	outIndex  int // the number of regions emitted before the bracket
}

// fenceLine is a line that can close a fence: at most three spaces, a run of
// at least three backticks or tildes, and nothing else.
type fenceLine struct {
	off, end int // the line, without its line ending
	n        int // the length of the run
	indent   int
	// next is the index of the next line of the same character with a
	// longer run, or the number of lines.
	next int
}

// tickMemo remembers, for the current line, where the backtick runs are.
// After one failed search for a closing run, every later code span candidate
// on the line is decided without reading the line again.
type tickMemo struct {
	valid  bool
	from   int         // the search covered the line from this offset
	until  int         // to this offset: the end of the line, or a "|" of a table row
	last   map[int]int // the offset of the last run of each length
	reason Reason      // why a code span that does not close before until is rejected
}

// pipeMemo remembers, for the current line, where it ends, whether it may be
// a row of a table, and where its next "|" is.
type pipeMemo struct {
	valid   bool
	table   bool // the line may be a row of a table
	lineEnd int  // the offset of the line ending, or of the end of the text
	from    int  // the line has no "|" between its start and this offset, except next
	next    int  // the offset of the first "|" at or after from, or -1
}

type lexer struct {
	text []byte
	cur  *cursor.Reader
	d    *modes.Driver

	inline, line, rawEnd, code, fence, tag, value, dest, title *bytescan.Scanner
	until                                                      *modes.Cache[string]

	out []Region
	res Result

	stack         []opener
	inactiveBelow int // link openers below this stack index cannot be links

	bol  bool // the next token starts a line
	done bool

	// The state of the current line.
	lineStart     int
	indent        int  // leading spaces; a tab counts as four
	broken        bool // something other than a line prefix was read
	plain         bool // so far the line is at most three spaces
	lineBlank     bool
	lineNoCode    bool // the rest of the line is raw HTML
	lineEndsBlock bool // no paragraph is open after this line
	zoneEndsAtEOL bool
	ticks         tickMemo
	pipes         pipeMemo

	// The state of the blocks.
	noPara   bool // no paragraph is open at the start of the line
	listOpen bool // a list item may be open
	unsure   bool // what a renderer reads as Markdown is unknown from here on
	// tableMaybe: the lines may be rows of a table, where a "|" ends a
	// cell even inside backticks.
	tableMaybe bool
	// maybeRaw: a pre, script, style or textarea block may be open. It is
	// set only together with unsure, and it ends at a line that holds a
	// closing tag of one of them.
	maybeRaw bool
	zone     zone

	fences    [2][]fenceLine // backticks, tildes
	fencesSet bool
	noMore    map[string]bool // terminators that do not occur again
	deadUntil int             // link destinations before this offset are not tried

	// steps and work measure what the lexer did, for the test of linear
	// work. steps is the number of tokens read. work is the number of
	// bytes read: the bytes of each token, the bytes after it that the
	// rules were shown before they decided it, and the bytes the lexer
	// looked at itself.
	steps, work int
}

func newLexer(text []byte) *lexer {
	l := &lexer{text: text, bol: true, noPara: true, noMore: map[string]bool{}}
	l.cur = bytesource.NewCursor(bytes.NewReader(text))
	l.inline = newScanner(l.cur, inlineRules)
	l.line = newScanner(l.cur, lineRules)
	l.rawEnd = newScanner(l.cur, rawEndRules)
	l.code = newScanner(l.cur, codeRules)
	l.fence = newScanner(l.cur, fenceRules)
	l.tag = newScanner(l.cur, tagRules)
	l.value = newScanner(l.cur, valueRules)
	l.dest = newScanner(l.cur, destRules)
	l.title = newScanner(l.cur, titleRules)
	l.until = modes.NewCache(l.cur, func(cur bytescan.Cursor, term string) *bytescan.Scanner {
		return newScanner(cur, untilRules(term))
	})
	l.d = modes.New(l.cur, l.inline)
	return l
}

// next returns the next token of the active scanner. It reports false at the
// end of the text.
func (l *lexer) next() (token, bool) {
	l.steps++
	t, ahead, err := l.d.Active().NextLookahead()
	if err == io.EOF {
		l.work++
		return token{off: len(l.text), end: len(l.text)}, false
	}
	if err != nil {
		panic(err)
	}
	off := t.ByteOffset()
	l.work += t.Len() + ahead.After
	return token{typ: t.Type(), off: off, end: off + t.Len()}, true
}

func (l *lexer) pos() int { return l.cur.Cursor().ByteOffset() }

func (l *lexer) mark() *cursor.Checkpoint { return l.cur.Checkpoint() }

// rewind makes sc the active scanner and moves the cursor back to cp.
func (l *lexer) rewind(cp *cursor.Checkpoint, sc *bytescan.Scanner) {
	l.d.Use(sc)
	sc.Release()
	if err := cp.Reset(); err != nil {
		panic(err)
	}
}

// seek makes sc the active scanner and moves the cursor to off, which is
// after an open checkpoint.
func (l *lexer) seek(off int, sc *bytescan.Scanner) {
	l.d.Use(sc)
	sc.Release()
	if _, err := l.cur.Seek(int64(off), io.SeekStart); err != nil {
		panic(err)
	}
}

// emit adds a region. Code in a place of doubt is a failure of the lexer, not
// a result: the caller of lex then gets the whole text as prose.
func (l *lexer) emit(r Region) {
	if (r.Kind == FencedCode || r.Kind == InlineCode) && l.doubt() {
		panic("markdown: code where the lexer is in doubt")
	}
	l.out = append(l.out, r)
}

func (l *lexer) reject(kind Kind, off, end int, reason Reason) {
	if len(l.res.Rejected) >= MaxRejected {
		l.res.RejectedDropped++
		return
	}
	l.res.Rejected = append(l.res.Rejected, Rejected{Kind: kind, Offset: off, Length: end - off, Reason: reason})
}

func (o opener) kind() Kind {
	if o.image {
		return Image
	}
	return Link
}

// clearStack drops every open bracket: none of them found a partner.
func (l *lexer) clearStack() {
	for i, o := range l.stack {
		if len(l.res.Rejected) >= MaxRejected {
			l.res.RejectedDropped += len(l.stack) - i
			break
		}
		l.reject(o.kind(), o.off, o.textStart, ReasonUnclosed)
	}
	l.stack = l.stack[:0]
	l.inactiveBelow = 0
}

func (l *lexer) run() {
	for !l.done {
		if l.bol {
			l.startLine()
			continue
		}
		t, ok := l.next()
		if !ok {
			break
		}
		l.inlineToken(t)
	}
	l.clearStack()
}

// rawIndent returns the indentation of the line at p, where a tab counts as
// four, and the offset of the first byte that is not a space or a tab.
func (l *lexer) rawIndent(p int) (indent, at int) {
	defer func() { l.work += at - p + 1 }()
	for at = p; at < len(l.text); at++ {
		switch l.text[at] {
		case ' ':
			indent++
		case '\t':
			indent += 4
		default:
			return indent, at
		}
	}
	return indent, at
}

func isLineEnd(b byte) bool { return b == '\n' || b == '\r' }

// blankAt reports whether the line at p is blank.
func (l *lexer) blankAt(p int) bool {
	_, at := l.rawIndent(p)
	return at >= len(l.text) || isLineEnd(l.text[at])
}

// markerAt reports whether the line at p starts with a list marker, after
// indentation and block quote markers.
func (l *lexer) markerAt(p int) bool {
	at := p
	defer func() { l.work += at - p + 1 }()
	for at < len(l.text) && (l.text[at] == ' ' || l.text[at] == '\t' || l.text[at] == '>') {
		at++
	}
	if at >= len(l.text) {
		return false
	}
	switch b := l.text[at]; {
	case b == '-' || b == '+' || b == '*':
		at++
	case b >= '0' && b <= '9':
		digits := 0
		for at < len(l.text) && l.text[at] >= '0' && l.text[at] <= '9' {
			at++
			digits++
		}
		if digits > 9 || at >= len(l.text) || (l.text[at] != '.' && l.text[at] != ')') {
			return false
		}
		at++
	default:
		return false
	}
	return at >= len(l.text) || l.text[at] == ' ' || l.text[at] == '\t' || isLineEnd(l.text[at])
}

// fenceAt reports whether the line at p can open a fence: at most three
// spaces, three backticks or tildes, and for backticks no backtick in the
// rest of the line.
func (l *lexer) fenceAt(p int) bool {
	at := p
	defer func() { l.work += at - p + 1 }()
	for at < len(l.text) && at-p < 3 && l.text[at] == ' ' {
		at++
	}
	if at+3 > len(l.text) {
		return false
	}
	c := l.text[at]
	if (c != '`' && c != '~') || l.text[at+1] != c || l.text[at+2] != c {
		return false
	}
	if c == '~' {
		return true
	}
	for at < len(l.text) && l.text[at] == '`' {
		at++
	}
	for ; at < len(l.text) && !isLineEnd(l.text[at]); at++ {
		if l.text[at] == '`' {
			return false
		}
	}
	return true
}

// blockStarts are the bytes that can start a block when they are the first
// byte of a line after blanks: a heading, a block quote, a fence, a list
// item, a thematic break, a heading underline, an HTML block or a table row.
// A renderer ends the paragraph at such a line, and with it every inline
// construct that is still open. The set is wider than the syntax, on
// purpose: the lexer does not check the rest of the line.
const blockStarts = "#>`~-+*_=<|:"

// blockStartAt reports whether the line at p may start a block.
func (l *lexer) blockStartAt(p int) bool {
	_, first := l.rawIndent(p)
	if first >= len(l.text) {
		return false
	}
	return bytes.IndexByte([]byte(blockStarts), l.text[first]) >= 0 || l.markerAt(p)
}

// htmlLineAt reports whether the line at p starts with "<", after
// indentation, block quote markers and list markers.
func (l *lexer) htmlLineAt(p int) bool {
	at := p
	for at < len(l.text) && bytes.IndexByte([]byte(linePrefix), l.text[at]) >= 0 {
		at++
	}
	l.work += at - p + 1
	return at < len(l.text) && l.text[at] == '<'
}

// spansBlockStart reports whether the bytes from from to to hold a blank
// line, or a line that may start a block. A renderer reads that block before
// it reads the construct around it.
func (l *lexer) spansBlockStart(from, to int) bool {
	l.work += to - from
	for at := from; at < to; at++ {
		b := l.text[at]
		if !isLineEnd(b) {
			continue
		}
		if b == '\r' && at+1 < len(l.text) && l.text[at+1] == '\n' {
			at++
		}
		p := at + 1
		if p >= to {
			return false
		}
		if l.blankAt(p) || l.blockStartAt(p) {
			return true
		}
	}
	return false
}

// delimiterAt reports whether the line at p may be the delimiter row of a
// table: it has a "-" and nothing but "-", ":", "|", blanks and block quote
// markers. A thematic break and a heading underline look the same, and the
// lexer does not tell them apart.
func (l *lexer) delimiterAt(p int) bool {
	at, dash := p, false
	defer func() { l.work += at - p + 1 }()
	for ; at < len(l.text) && !isLineEnd(l.text[at]); at++ {
		switch l.text[at] {
		case '-':
			dash = true
		case ':', '|', ' ', '\t', '>':
		default:
			return false
		}
	}
	return dash
}

// pipeLimit returns the offset of the first "|" at or after the offset at
// on the current line, if the line may be a row of a table: the table has
// started, or the next line may be its delimiter row. A renderer ends a table
// cell at that "|", also inside a code span. It returns -1 when there is no
// such limit. Each call must give an offset that is not before the last one
// on the line, so the line is read once.
func (l *lexer) pipeLimit(at int) int {
	m := &l.pipes
	if !m.valid {
		*m = pipeMemo{valid: true, lineEnd: len(l.text), next: -1, from: l.lineStart}
		for i := l.lineStart; i < len(l.text); i++ {
			if isLineEnd(l.text[i]) {
				m.lineEnd = i
				break
			}
		}
		l.work += m.lineEnd - l.lineStart + 1
		m.table = l.tableMaybe
		if !m.table {
			next := m.lineEnd + 1
			if next < len(l.text) && l.text[next-1] == '\r' && l.text[next] == '\n' {
				next++
			}
			m.table = next < len(l.text) && l.delimiterAt(next)
		}
	}
	if !m.table {
		return -1
	}
	if m.next >= at {
		return m.next
	}
	if at < m.from {
		at = m.from
	}
	m.next = -1
	for i := at; i < m.lineEnd; i++ {
		if l.text[i] == '|' {
			m.next = i
			break
		}
	}
	if m.next < 0 {
		l.work += m.lineEnd - at
		m.from = m.lineEnd
		return -1
	}
	l.work += m.next - at + 1
	m.from = m.next
	return m.next
}

// holdsComment returns the offset of the first "<!" or "<?" between from and
// to, or -1. These open a comment, a declaration, a CDATA section or a
// processing instruction.
func (l *lexer) holdsComment(from, to int) int {
	l.work += to - from
	for at := from; at+1 < to; at++ {
		if l.text[at] == '<' && (l.text[at+1] == '!' || l.text[at+1] == '?') {
			return at
		}
	}
	return -1
}

// doubt reports whether the lexer is unsure that a renderer reads Markdown
// here: the lines are or may be raw HTML, or the block structure is unknown.
func (l *lexer) doubt() bool {
	return l.zone != zoneNone || l.lineNoCode || l.unsure
}

// multiline notes that a construct ended on the line at lineStart, which may
// be a later line than the one it started on.
func (l *lexer) multiline(lineStart int) {
	l.broken = true
	l.plain = false
	l.lineBlank = false
	if lineStart == l.lineStart {
		return
	}
	l.lineStart = lineStart
	l.ticks = tickMemo{}
	l.pipes = pipeMemo{}
	if l.zone == zoneRawText {
		// The lines the construct covers were not searched for the end
		// of the raw text block.
		l.unsure = true
	}
}

func (l *lexer) newline() {
	if l.lineBlank {
		l.clearStack()
		l.noPara = true
		l.tableMaybe = false
		if l.zone == zoneBlock || l.zone == zoneMaybe {
			l.zone = zoneNone
		}
	} else {
		l.noPara = l.lineEndsBlock
	}
	if l.zoneEndsAtEOL {
		if l.zone == zoneRawText {
			l.zone = zoneNone
			l.noPara = true
		}
		l.maybeRaw = false
	}
	l.bol = true
}

// startLine looks at the start of a line before the inline scanner reads it.
// It may read a whole fenced code block or a link reference definition.
func (l *lexer) startLine() {
	p := l.pos()
	l.bol = false
	l.lineStart = p
	l.broken = false
	l.plain = true
	l.lineBlank = true
	l.lineNoCode = false
	l.lineEndsBlock = false
	l.zoneEndsAtEOL = false
	l.ticks = tickMemo{}
	l.pipes = pipeMemo{}
	if p >= len(l.text) {
		return
	}
	indent, first := l.rawIndent(p)
	l.indent = indent
	if first >= len(l.text) || isLineEnd(l.text[first]) {
		return
	}
	if l.markerAt(p) {
		l.listOpen = true
	} else if indent <= 1 && l.noPara {
		l.listOpen = false
	}
	if !l.tableMaybe && l.delimiterAt(p) {
		l.tableMaybe = true
	}
	if len(l.stack) > 0 && l.blockStartAt(p) {
		// A renderer ends the paragraph here, and with it a link text
		// that is still open.
		l.clearStack()
	}

	raw := l.zone == zoneRawText || l.maybeRaw
	if !raw && bytes.IndexByte([]byte("`~<[>-+*0123456789"), l.text[first]) < 0 {
		return
	}
	cp := l.mark()
	defer cp.Release()
	if raw {
		l.findRawEnd(cp)
	}
	l.d.Use(l.line)
	consumed := false
	if t, ok := l.next(); ok {
		switch t.typ {
		case tFenceStart:
			consumed = l.fencedCode(t)
		case tHTMLStart:
			l.rewind(cp, l.inline)
			l.htmlStart(t, cp)
		case tRefStart:
			consumed = l.refDef(t)
		}
	}
	if !consumed {
		l.rewind(cp, l.inline)
	}
}

// findRawEnd looks for the closing tag that ends a raw text block on the
// line at cp, and leaves the cursor at cp.
func (l *lexer) findRawEnd(cp *cursor.Checkpoint) {
	l.d.Use(l.rawEnd)
	if t, ok := l.next(); ok && t.typ == tRawEnd {
		l.zoneEndsAtEOL = true
	}
	l.rewind(cp, l.inline)
}

// htmlStart handles a line that starts with a tag name of an HTML block.
func (l *lexer) htmlStart(t token, cp *cursor.Checkpoint) {
	lt := t.off + bytes.IndexByte(l.text[t.off:t.end], '<')
	nameAt := lt + 1
	closing := l.text[nameAt] == '/'
	if closing {
		nameAt++
	}
	name := l.text[nameAt:t.end]
	rawText := false
	for _, raw := range rawTextNames {
		rawText = rawText || asciiEqualFold(name, raw)
	}
	if rawText && closing {
		return
	}
	// The name ends the token. What follows must end the name. Renderers
	// do not agree on a vertical tab and a form feed, so after one of
	// them the block is in doubt.
	doubt := false
	if t.end < len(l.text) {
		switch b := l.text[t.end]; {
		case b == ' ' || b == '\t' || isLineEnd(b) || b == '>':
		case b == '\v' || b == '\f':
			doubt = true
		case b == '/' && !rawText && t.end+1 < len(l.text) && l.text[t.end+1] == '>':
		default:
			return
		}
	}
	// Versions of CommonMark do not agree on these names.
	for _, changed := range changedBlockNames {
		doubt = doubt || asciiEqualFold(name, changed)
	}
	sure := !doubt && lt-t.off <= 3 && l.indent == lt-t.off && !(l.indent >= 2 && l.listOpen)
	switch {
	case l.zone == zoneRawText || l.zone == zoneBlock:
		// Already raw HTML.
	case rawText && sure && l.zone == zoneNone:
		l.zone = zoneRawText
		l.clearStack()
		l.findRawEnd(cp)
	case rawText:
		// The block may run past blank lines, or may not exist. From here
		// the lexer does not know what a renderer reads as Markdown.
		l.unsure = true
		l.zone = zoneMaybe
		l.maybeRaw = true
		l.findRawEnd(cp)
	case sure:
		l.zone = zoneBlock
		l.clearStack()
	default:
		l.zone = zoneMaybe
	}
}

// buildFences lists every line that can close a fence, from the cursor to
// the end of the text, and leaves the cursor where it was. It runs once.
func (l *lexer) buildFences() {
	l.fencesSet = true
	cp := l.mark()
	defer cp.Release()
	l.d.Use(l.fence)

	const (
		start = iota
		indented
		run
		trailing
		other
	)
	state, lineStart := start, l.pos()
	var cand fenceLine
	var char int
	flush := func(end int) {
		if state == run || state == trailing {
			cand.off, cand.end = lineStart, end
			l.fences[char] = append(l.fences[char], cand)
		}
	}
	for {
		t, ok := l.next()
		if !ok {
			flush(t.off)
			break
		}
		switch {
		case t.typ == tNL:
			flush(t.off)
			state, lineStart = start, t.end
		case t.typ == tSP && state == start && t.end-t.off <= 3 && bytes.IndexByte(l.text[t.off:t.end], '\t') < 0:
			state = indented
			cand = fenceLine{indent: t.end - t.off}
		case t.typ == tSP && state == run:
			state = trailing
		case (t.typ == tTicks || t.typ == tTildes) && (state == start || state == indented) && t.end-t.off >= 3:
			if state == start {
				cand = fenceLine{}
			}
			cand.n = t.end - t.off
			char = 0
			if t.typ == tTildes {
				char = 1
			}
			state = run
		default:
			state = other
		}
	}
	for c := range l.fences {
		lines := l.fences[c]
		var pending []int // lines that wait for a longer run
		for i := range lines {
			for len(pending) > 0 && lines[pending[len(pending)-1]].n < lines[i].n {
				lines[pending[len(pending)-1]].next = i
				pending = pending[:len(pending)-1]
			}
			pending = append(pending, i)
		}
		for _, i := range pending {
			lines[i].next = len(lines)
		}
	}
	l.rewind(cp, l.fence)
}

// closingFence returns the first line after the offset after that closes a
// fence of n characters. Each step goes to a strictly longer run that is
// still shorter than n, so the steps of one search are fewer than n: a
// search costs no more than the opening fence is long.
func (l *lexer) closingFence(char, n, after int) (fenceLine, bool) {
	lines := l.fences[char]
	lo, hi := 0, len(lines)
	for lo < hi {
		mid := (lo + hi) / 2
		if lines[mid].off > after {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	for lo < len(lines) && lines[lo].n < n {
		lo = lines[lo].next
	}
	if lo >= len(lines) {
		return fenceLine{}, false
	}
	return lines[lo], true
}

// fencedCode reads a fenced code block whose opening run is t. It reports
// false, with nothing emitted, when the lexer is not sure that the block is
// code.
func (l *lexer) fencedCode(t token) bool {
	runAt := t.off
	for l.text[runAt] == ' ' {
		runAt++
	}
	n := t.end - runAt
	if n < 3 {
		return false
	}
	indent := runAt - t.off
	char := 0
	if l.text[runAt] == '~' {
		char = 1
	}

	// The rest of the opening line is the info string.
	l.d.Use(l.fence)
	infoStart, infoEnd := -1, -1
	atEOF := true
	for {
		u, ok := l.next()
		if !ok {
			break
		}
		if u.typ == tNL {
			atEOF = false
			break
		}
		if u.typ == tTicks && char == 0 {
			// A backtick after the run: this is a code span at most.
			return false
		}
		if u.typ != tSP {
			if infoStart < 0 {
				infoStart = u.off
			}
			infoEnd = u.end
		}
	}

	switch {
	case l.zone == zoneBlock || l.zone == zoneRawText:
		l.reject(FencedCode, runAt, t.end, ReasonRawHTML)
		return false
	case l.unsure:
		l.reject(FencedCode, runAt, t.end, ReasonAmbiguousBlock)
		return false
	case l.zone == zoneMaybe:
		l.unsure = true
		l.reject(FencedCode, runAt, t.end, ReasonAmbiguousBlock)
		return false
	case atEOF:
		l.reject(FencedCode, runAt, t.end, ReasonUnclosed)
		return false
	}

	bodyStart := l.pos()
	if !l.fencesSet {
		l.buildFences()
	}
	closer, ok := l.closingFence(char, n, bodyStart-1)
	if !ok {
		l.reject(FencedCode, runAt, t.end, ReasonUnclosed)
		return false
	}

	// A fence with two or three spaces before it, after a list marker, may
	// be inside the list item or not. It is code in both readings only if
	// every line of it is indented as far as the opening fence.
	contained := indent >= 2 && l.listOpen
	if contained && closer.indent < indent {
		l.unsure = true
		l.reject(FencedCode, runAt, t.end, ReasonAmbiguousBlock)
		return false
	}
	for lineAt := bodyStart; ; {
		if contained && lineAt < closer.off && !l.blankAt(lineAt) {
			if lineIndent, _ := l.rawIndent(lineAt); lineIndent < indent {
				l.unsure = true
				l.reject(FencedCode, runAt, t.end, ReasonAmbiguousBlock)
				return false
			}
		}
		if lineAt >= closer.off {
			break
		}
		for {
			u, ok := l.next()
			if !ok || u.typ == tNL {
				lineAt = u.end
				break
			}
		}
	}
	for l.pos() < closer.end {
		if _, ok := l.next(); !ok {
			break
		}
	}

	r := Region{Kind: FencedCode, Offset: t.off, Length: closer.end - t.off}
	if infoStart >= 0 {
		r.Parts = []Part{{Kind: PartInfo, Offset: infoStart, Length: infoEnd - infoStart}}
	}
	l.clearStack()
	l.emit(r)
	l.d.Use(l.inline)
	l.multiline(closer.off)
	l.lineEndsBlock = true
	if indent <= 1 {
		l.listOpen = false
	}
	return true
}

// refDef reads a link reference definition whose label is in t. It reports
// false, with nothing emitted, when the line is not a definition.
func (l *lexer) refDef(t token) bool {
	open := t.off + bytes.IndexByte(l.text[t.off:t.end], '[')
	label := Part{Kind: PartLabel, Offset: open + 1, Length: t.end - 2 - (open + 1)}
	if isBlankLabel(l.text[label.Offset : label.Offset+label.Length]) {
		l.reject(LinkReferenceDefinition, open, open+1, ReasonMalformed)
		return false
	}
	if l.spansBlockStart(label.Offset, label.Offset+label.Length) {
		l.reject(LinkReferenceDefinition, open, open+1, ReasonSpansBlockStart)
		return false
	}
	// Where a renderer may read raw HTML, a definition is ordinary text
	// and a comment inside it is a comment. So there a definition does not
	// hold the start of a comment.
	doubt := l.doubt()
	holds := func(from, to int) bool {
		if doubt && l.holdsComment(from, to) >= 0 {
			l.reject(LinkReferenceDefinition, open, open+1, ReasonHoldsComment)
			return true
		}
		return false
	}
	if holds(label.Offset, label.Offset+label.Length) {
		return false
	}

	// The destination, after blanks and at most one line ending.
	l.d.Use(l.dest)
	var u token
	var ok bool
	for lines := 0; ; {
		u, ok = l.next()
		if !ok {
			l.reject(LinkReferenceDefinition, open, open+1, ReasonUnclosed)
			return false
		}
		if u.typ == tNL {
			if lines++; lines > 1 {
				l.reject(LinkReferenceDefinition, open, open+1, ReasonMalformed)
				return false
			}
			if l.blockStartAt(u.end) {
				l.reject(LinkReferenceDefinition, open, open+1, ReasonSpansBlockStart)
				return false
			}
			continue
		}
		if u.typ != tSP {
			break
		}
	}
	var destination Part
	if u.typ == tAngle {
		destination = Part{Kind: PartDestination, Offset: u.off + 1, Length: u.end - u.off - 2}
	} else {
		if l.text[u.off] == '<' {
			l.reject(LinkReferenceDefinition, open, open+1, ReasonMalformed)
			return false
		}
		start := u.off
		for ok && u.typ != tSP && u.typ != tNL {
			if u.typ == tOther && l.text[u.off] != '\\' {
				l.reject(LinkReferenceDefinition, open, open+1, ReasonMalformed)
				return false
			}
			u, ok = l.next()
		}
		destination = Part{Kind: PartDestination, Offset: start, Length: u.off - start}
	}
	destEnd := destination.Offset + destination.Length
	if u.typ == tAngle {
		destEnd = u.end
		if holds(u.off, u.end) {
			return false
		}
	} else if holds(destination.Offset, destEnd) {
		return false
	}

	// The title: on the line of the destination, or on the next line. A
	// title on the next line that is not followed by the end of the line
	// is not a title, and the definition ends after the destination.
	l.seek(destEnd, l.title)
	end := destEnd
	parts := []Part{label, destination}
	blanks, lines := false, 0
	withoutTitle := func() bool {
		if lines == 0 {
			l.reject(LinkReferenceDefinition, open, open+1, ReasonMalformed)
			return false
		}
		return true
	}
scan:
	for {
		u, ok = l.next()
		switch {
		case !ok:
			break scan
		case u.typ == tSP:
			blanks = true
		case u.typ == tNL:
			if lines++; lines == 2 {
				break scan
			}
		case u.typ == tDQ || u.typ == tSQ || u.typ == tPTitle:
			if holds(u.off, u.end) {
				return false
			}
			if (!blanks && lines == 0) || l.spansBlockStart(u.off, u.end) {
				if !withoutTitle() {
					return false
				}
				break scan
			}
			v, more := l.next()
			for more && v.typ == tSP {
				v, more = l.next()
			}
			if more && v.typ != tNL {
				if !withoutTitle() {
					return false
				}
				break scan
			}
			parts = append(parts, Part{Kind: PartTitle, Offset: u.off + 1, Length: u.end - u.off - 2})
			end = u.end
			break scan
		default:
			if !withoutTitle() {
				return false
			}
			break scan
		}
	}

	l.seek(end, l.inline)
	l.clearStack()
	l.emit(Region{Kind: LinkReferenceDefinition, Offset: open, Length: end - open, Parts: parts})
	l.multiline(l.lineStartOf(end))
	return true
}

// lineStartOf returns the start of the line that holds the offset at.
func (l *lexer) lineStartOf(at int) int {
	from := at
	for at > l.lineStart && !isLineEnd(l.text[at-1]) {
		at--
	}
	l.work += from - at
	return at
}

func isPrefix(b []byte) bool {
	for _, c := range b {
		if bytes.IndexByte([]byte(linePrefix), c) < 0 {
			return false
		}
	}
	return true
}

// inlineToken handles one token of the inline scanner.
func (l *lexer) inlineToken(t token) {
	atStart, plain := !l.broken, l.plain
	switch t.typ {
	case tNL:
		l.newline()
		return
	case tSP:
		if l.plain && (t.end-l.lineStart > 3 || bytes.IndexByte(l.text[t.off:t.end], '\t') >= 0) {
			l.plain = false
		}
		return
	case tText:
		l.lineBlank = false
		if !l.broken && isPrefix(l.text[t.off:t.end]) {
			l.plain = false
			return
		}
	}
	l.lineBlank = false
	l.broken = true
	l.plain = false

	switch t.typ {
	case tTicks:
		l.codeSpan(t)
	case tComment:
		l.comment(t, "-->", atStart, plain)
	case tPI:
		l.comment(t, "?>", atStart, plain)
	case tCDATA:
		l.comment(t, "]]>", atStart, plain)
	case tDecl:
		l.comment(t, ">", atStart, plain)
	case tTag:
		l.htmlTag(t, atStart, plain)
	case tLBrack, tImage:
		l.stack = append(l.stack, opener{off: t.off, textStart: t.end, image: t.typ == tImage, outIndex: len(l.out)})
	case tRBrack:
		if o, _, ok := l.pop(); ok {
			l.reject(o.kind(), o.off, o.textStart, ReasonNoDestination)
		}
	case tLinkMid:
		l.linkTail(t)
	}
}

// pop removes the innermost open bracket. It also reports whether that
// bracket can still be a link.
func (l *lexer) pop() (o opener, active, ok bool) {
	if len(l.stack) == 0 {
		return opener{}, false, false
	}
	i := len(l.stack) - 1
	o = l.stack[i]
	active = o.image || i >= l.inactiveBelow
	l.stack = l.stack[:i]
	if l.inactiveBelow > i {
		l.inactiveBelow = i
	}
	return o, active, true
}

// codeSpan reads a code span that opens with the backtick run t. A code span
// is on one line: a renderer ends a paragraph at some line starts, and the
// lexer does not know all of them.
func (l *lexer) codeSpan(t token) {
	n := t.end - t.off
	if l.zone != zoneNone || l.lineNoCode {
		l.reject(InlineCode, t.off, t.end, ReasonRawHTML)
		return
	}
	if l.unsure {
		// The lexer no longer knows what a renderer reads as Markdown.
		l.reject(InlineCode, t.off, t.end, ReasonAmbiguousBlock)
		return
	}
	if l.ticks.valid && t.off >= l.ticks.from && t.off < l.ticks.until && l.ticks.last[n] <= t.off {
		l.reject(InlineCode, t.off, t.end, l.ticks.reason)
		return
	}
	// In a row of a table a code span cannot run over a "|": a renderer
	// ends the cell there, and what follows is then not code.
	limit := l.pipeLimit(t.end)
	cp := l.mark()
	defer cp.Release()
	l.d.Use(l.code)
	var seen map[int]int
	memo := tickMemo{valid: true, from: t.end, until: len(l.text), reason: ReasonUnclosed}
	for {
		u, ok := l.next()
		if !ok || u.typ == tNL {
			memo.until = u.off
			break
		}
		if limit >= 0 && u.end > limit {
			memo.until, memo.reason = limit, ReasonTableCell
			break
		}
		if u.typ != tTicks {
			continue
		}
		if u.end-u.off == n {
			l.emit(Region{Kind: InlineCode, Offset: t.off, Length: u.end - t.off})
			l.d.Use(l.inline)
			return
		}
		if seen == nil {
			seen = map[int]int{}
		}
		seen[u.end-u.off] = u.off
	}
	memo.last = seen
	l.ticks = memo
	l.rewind(cp, l.inline)
	l.reject(InlineCode, t.off, t.end, memo.reason)
}

// comment reads a comment that opens with t and ends with term. An HTML
// comment with no end runs to the end of the text. A processing instruction,
// a declaration or a CDATA section with no end does so only at the start of a
// line, where a renderer starts an HTML block; elsewhere it is prose.
func (l *lexer) comment(t token, term string, atStart, plain bool) {
	// A sure comment is an HTML block of its own: a renderer reads no
	// Markdown in it, whatever its lines look like.
	sure := atStart && plain && l.zone == zoneNone && !l.unsure && !(l.indent >= 2 && l.listOpen)
	isComment := term == "-->"
	// A renderer ends the block at the first line that holds the end, and
	// for "<!-->", "<!--->" and "<?>" that is an end the lexer does not
	// take. Renderers also do not agree on a declaration that starts with a
	// small letter.
	switch after := l.text[t.end:]; {
	case isComment && (bytes.HasPrefix(after, []byte(">")) || bytes.HasPrefix(after, []byte("->"))):
		sure = false
	case term == "?>" && bytes.HasPrefix(after, []byte(">")):
		sure = false
	case term == ">" && l.text[t.end-1] >= 'a':
		sure = false
	}
	if !isComment && l.noMore[term] {
		if !atStart {
			l.reject(HTMLComment, t.off, t.end, ReasonUnclosed)
			return
		}
		l.emit(Region{Kind: HTMLComment, Offset: t.off, Length: len(l.text) - t.off, Unterminated: true})
		l.done = true
		return
	}
	cp := l.mark()
	defer cp.Release()
	until := l.until.Get(term)
	l.d.Use(until)

	end, lastLine := -1, -1
	sawBlock, sawHTML, toEOF := false, false, false
	for {
		u, ok := l.next()
		if !ok {
			break
		}
		if u.typ == tEnd && !toEOF {
			end = u.end
			break
		}
		if u.typ != tNL {
			continue
		}
		lastLine = u.end
		if sure || toEOF {
			continue
		}
		// The comment may not be what a renderer sees. Look at each line
		// of it as a renderer that sees no comment would.
		switch {
		case l.zone == zoneRawText || l.maybeRaw:
			// The raw text block may end inside the comment. A browser
			// then hides what follows, up to an end the lexer cannot
			// find.
			toEOF = true
		case l.blankAt(u.end):
			if l.zone != zoneNone {
				// The HTML block ends here and the comment does not.
				toEOF = true
			}
		case l.htmlLineAt(u.end):
			// A renderer that sees no comment here may see an HTML
			// block, and the lexer then does not know its state.
			sawBlock, sawHTML = true, true
		case l.fenceAt(u.end):
			sawBlock = true
		case l.markerAt(u.end):
			l.listOpen = true
		}
	}

	if end < 0 {
		if !isComment && !atStart && !toEOF {
			l.noMore[term] = true
			l.rewind(cp, l.inline)
			l.reject(HTMLComment, t.off, t.end, ReasonUnclosed)
			return
		}
		l.emit(Region{Kind: HTMLComment, Offset: t.off, Length: len(l.text) - t.off, Unterminated: true})
		l.done = true
		return
	}

	l.emit(Region{Kind: HTMLComment, Offset: t.off, Length: end - t.off})
	l.d.Use(l.inline)
	if sawBlock {
		l.unsure = true
	}
	if sawHTML {
		// The HTML block that started inside the comment may still be
		// open: to the next blank line, or to a closing tag.
		l.maybeRaw = true
		if l.zone == zoneNone {
			l.zone = zoneMaybe
		}
	}
	if lastLine >= 0 {
		l.clearStack()
		l.multiline(lastLine)
	}
	if atStart || lastLine >= 0 {
		// A renderer may read the rest of the line as raw HTML.
		l.lineNoCode = true
	}
	if sure {
		l.lineEndsBlock = true
	}
}

// htmlTag reads an HTML tag whose "<" and name are in t.
func (l *lexer) htmlTag(t token, atStart, plain bool) {
	nameAt := t.off + 1
	closing := l.text[nameAt] == '/'
	if closing {
		nameAt++
	}
	cp := l.mark()
	defer cp.Release()
	l.d.Use(l.tag)

	fail := func(reason Reason) {
		l.rewind(cp, l.inline)
		l.reject(HTMLTag, t.off, t.end, reason)
	}
	parts := []Part{{Kind: PartName, Offset: nameAt, Length: t.end - nameAt}}
	var (
		end       = -1
		blanks    = false // a blank or a line ending since the last name or value
		named     = false // the last part is an attribute name
		lines     = 0     // line endings since the last token that is not blank
		lastLine  = -1
		selfClose = false
	)
	lineEnding := func(u token) bool {
		blanks = true
		lastLine = u.end
		lines++
		return lines < 2 && !l.blockStartAt(u.end)
	}
	for end < 0 {
		u, ok := l.next()
		if !ok {
			fail(ReasonUnclosed)
			return
		}
		switch u.typ {
		case tSP:
			blanks = true
			continue
		case tNL:
			if !lineEnding(u) {
				fail(ReasonSpansBlockStart)
				return
			}
			continue
		case tGT:
			end = u.end
		case tSlashGT:
			end, selfClose = u.end, true
		case tName:
			if closing || !blanks {
				fail(ReasonMalformed)
				return
			}
			parts = append(parts, Part{Kind: PartAttributeName, Offset: u.off, Length: u.end - u.off})
			named, blanks = true, false
		case tEq:
			if !named {
				fail(ReasonMalformed)
				return
			}
			l.d.Use(l.value)
			lines = 0
			v, more := l.next()
			for more && (v.typ == tSP || v.typ == tNL) {
				if v.typ == tNL && !lineEnding(v) {
					fail(ReasonSpansBlockStart)
					return
				}
				v, more = l.next()
			}
			switch {
			case !more:
				fail(ReasonUnclosed)
				return
			case v.typ == tUnq:
				parts = append(parts, Part{Kind: PartAttributeValue, Offset: v.off, Length: v.end - v.off})
			case v.typ == tDQ || v.typ == tSQ:
				if l.spansBlockStart(v.off, v.end) {
					fail(ReasonSpansBlockStart)
					return
				}
				if l.holdsComment(v.off, v.end) >= 0 {
					// Where a renderer reads no tag, as in a table cell
					// that ends inside the value, it reads the comment.
					fail(ReasonHoldsComment)
					return
				}
				if nl := bytes.LastIndexAny(l.text[v.off:v.end], "\r\n"); nl >= 0 {
					lastLine = v.off + nl + 1
				}
				parts = append(parts, Part{Kind: PartAttributeValue, Offset: v.off + 1, Length: v.end - v.off - 2})
			default:
				fail(ReasonMalformed)
				return
			}
			l.d.Use(l.tag)
			named, blanks = false, false
		default:
			fail(ReasonMalformed)
			return
		}
		lines = 0
	}
	if closing && selfClose {
		fail(ReasonMalformed)
		return
	}

	l.emit(Region{Kind: HTMLTag, Offset: t.off, Length: end - t.off, Parts: parts})
	l.d.Use(l.inline)
	if lastLine >= 0 {
		l.multiline(lastLine)
		return
	}
	// A tag alone on its line starts an HTML block, unless it continues a
	// paragraph. The lexer knows that no paragraph is open only after a
	// blank line or a block it read itself.
	if !atStart || l.zone != zoneNone || !l.blankAt(end) {
		return
	}
	for _, name := range rawTextNames {
		if asciiEqualFold(l.text[nameAt:t.end], name) {
			return
		}
	}
	if plain && l.noPara && !(l.indent >= 2 && l.listOpen) {
		l.zone = zoneBlock
		l.clearStack()
	} else {
		l.zone = zoneMaybe
	}
}

// linkTail reads the destination and the title after "](" and, if they are
// complete, makes a link or an image of the innermost open bracket.
func (l *lexer) linkTail(t token) {
	o, active, ok := l.pop()
	if !ok {
		return
	}
	if !active {
		l.reject(Link, o.off, o.textStart, ReasonNestedLink)
		return
	}
	if t.off < l.deadUntil {
		l.reject(o.kind(), o.off, o.textStart, ReasonSkipped)
		return
	}
	cp := l.mark()
	defer cp.Release()

	parts, end, lastLine, reason := l.tail()
	if reason != "" {
		l.rewind(cp, l.inline)
		l.reject(o.kind(), o.off, o.textStart, reason)
		return
	}
	l.d.Use(l.inline)

	r := Region{Kind: o.kind(), Offset: o.off, Length: end - o.off}
	r.Parts = append([]Part{{Kind: PartText, Offset: o.textStart, Length: t.off - o.textStart}}, parts...)
	if t.off > o.textStart {
		inner, ok := fill(l.out[o.outIndex:], o.textStart, t.off)
		if !ok {
			panic("markdown: regions inside a link are out of order")
		}
		r.Inner = inner
	}
	l.out = append(l.out[:o.outIndex], r)
	if !o.image {
		// A link cannot hold a link: the openers around it are dead.
		l.inactiveBelow = len(l.stack)
	}
	if lastLine >= 0 {
		l.multiline(lastLine)
	}
}

// tail reads a link destination, an optional title and the closing
// parenthesis. A non-empty reason says why they are not complete.
func (l *lexer) tail() (parts []Part, end, lastLine int, reason Reason) {
	lastLine = -1
	l.d.Use(l.dest)
	var u token
	var ok bool
	lines := 0
	for {
		u, ok = l.next()
		if !ok {
			return nil, 0, 0, ReasonUnclosed
		}
		if u.typ == tNL {
			lastLine = u.end
			if lines++; lines > 1 || l.blockStartAt(u.end) {
				return nil, 0, 0, ReasonSpansBlockStart
			}
			continue
		}
		if u.typ != tSP {
			break
		}
	}

	blanks := false
	rawEnd := -1
	// A destination never holds the start of a comment: where a renderer
	// reads no link, it would read the comment and hide it.
	if at := l.holdsComment(u.off, u.end); at >= 0 && u.typ != tRP {
		l.deadUntil = at
		return nil, 0, 0, ReasonHoldsComment
	}
	switch {
	case u.typ == tRP:
		return []Part{{Kind: PartDestination, Offset: u.off}}, u.end, lastLine, ""
	case u.typ == tAngle:
		parts = []Part{{Kind: PartDestination, Offset: u.off + 1, Length: u.end - u.off - 2}}
		lines = 0
	case l.text[u.off] == '<':
		return nil, 0, 0, ReasonMalformed
	default:
		start, depth := u.off, 0
	raw:
		for {
			switch {
			case !ok:
				l.deadUntil = len(l.text)
				return nil, 0, 0, ReasonUnclosed
			case u.typ == tLP:
				depth++
			case u.typ == tRP:
				if depth == 0 {
					return []Part{{Kind: PartDestination, Offset: start, Length: u.off - start}}, u.end, lastLine, ""
				}
				depth--
			case u.typ == tSP || u.typ == tNL:
				if depth > 0 {
					l.deadUntil = u.off
					return nil, 0, 0, ReasonMalformed
				}
				if u.typ == tNL && l.blockStartAt(u.end) {
					l.deadUntil = u.off
					return nil, 0, 0, ReasonSpansBlockStart
				}
				rawEnd = u.off
				blanks = true
				lines = 0
				if u.typ == tNL {
					lines, lastLine = 1, u.end
				}
				break raw
			case u.typ == tOther && l.text[u.off] != '\\':
				// A control character. Every destination that starts
				// before it and does not end before it fails here too.
				l.deadUntil = u.off
				return nil, 0, 0, ReasonMalformed
			}
			u, ok = l.next()
			if at := l.holdsComment(u.off, u.end); ok && at >= 0 {
				// Every destination that starts before the comment
				// and does not end before it fails here too.
				l.deadUntil = at
				return nil, 0, 0, ReasonHoldsComment
			}
		}
		parts = []Part{{Kind: PartDestination, Offset: start, Length: rawEnd - start}}
	}

	// From here a failure is a failure for every destination that would
	// reach the same blank: none of them is tried again.
	fail := func(reason Reason) ([]Part, int, int, Reason) {
		if rawEnd >= 0 {
			l.deadUntil = rawEnd
		}
		return nil, 0, 0, reason
	}
	l.d.Use(l.title)
	titled := false
	for {
		u, ok = l.next()
		switch {
		case !ok:
			return fail(ReasonUnclosed)
		case u.typ == tSP:
			blanks = true
		case u.typ == tNL:
			blanks = true
			lastLine = u.end
			if lines++; lines > 1 || l.blockStartAt(u.end) {
				return fail(ReasonSpansBlockStart)
			}
		case u.typ == tRP:
			return parts, u.end, lastLine, ""
		case (u.typ == tDQ || u.typ == tSQ || u.typ == tPTitle) && blanks && !titled:
			if l.spansBlockStart(u.off, u.end) {
				return fail(ReasonSpansBlockStart)
			}
			if l.holdsComment(u.off, u.end) >= 0 {
				return fail(ReasonHoldsComment)
			}
			if nl := bytes.LastIndexAny(l.text[u.off:u.end], "\r\n"); nl >= 0 {
				lastLine = u.off + nl + 1
			}
			parts = append(parts, Part{Kind: PartTitle, Offset: u.off + 1, Length: u.end - u.off - 2})
			titled, blanks, lines = true, false, 0
		default:
			return fail(ReasonMalformed)
		}
	}
}
