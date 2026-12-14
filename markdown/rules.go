package markdown

//go:generate sh ../tools/prosa.sh generate-go -lexical-only -in rules.prosa -out rules_gen.go -package markdown

import (
	"github.com/xiam/bytescan"
	"github.com/xiam/bytescan/rules/core"
)

// The token types of every scanner. A type is used by one scanner only,
// except the line ending, the blank run and the fallback.
const (
	tNL    bytescan.TokenType = "NL"
	tSP    bytescan.TokenType = "SP"
	tOther bytescan.TokenType = "OTHER"

	// The inline scanner.
	tTicks   bytescan.TokenType = "TICKS"
	tEscape  bytescan.TokenType = "ESCAPE"
	tComment bytescan.TokenType = "COMMENT"
	tPI      bytescan.TokenType = "PI"
	tCDATA   bytescan.TokenType = "CDATA"
	tDecl    bytescan.TokenType = "DECL"
	tTag     bytescan.TokenType = "TAG"
	tImage   bytescan.TokenType = "IMAGE"
	tLBrack  bytescan.TokenType = "LBRACK"
	tLinkMid bytescan.TokenType = "LINKMID"
	tRBrack  bytescan.TokenType = "RBRACK"
	tText    bytescan.TokenType = "TEXT"

	// The line scanner, which looks at the start of a line.
	tFenceStart bytescan.TokenType = "FENCE"
	tHTMLStart  bytescan.TokenType = "HTML"
	tRefStart   bytescan.TokenType = "REF"

	// The scanner that looks for the end of a pre, script, style or
	// textarea block.
	tRawEnd bytescan.TokenType = "RAWEND"

	// The fence scanner.
	tTildes bytescan.TokenType = "TILDES"

	// The scanners that read to a terminator.
	tEnd bytescan.TokenType = "END"

	// The tag scanner and the attribute value scanner.
	tName    bytescan.TokenType = "NAME"
	tEq      bytescan.TokenType = "EQ"
	tGT      bytescan.TokenType = "GT"
	tSlashGT bytescan.TokenType = "SLASHGT"
	tDQ      bytescan.TokenType = "DQ"
	tSQ      bytescan.TokenType = "SQ"
	tUnq     bytescan.TokenType = "UNQUOTED"

	// The destination scanner and the title scanner.
	tAngle  bytescan.TokenType = "ANGLE"
	tLP     bytescan.TokenType = "LP"
	tRP     bytescan.TokenType = "RP"
	tRaw    bytescan.TokenType = "RAW"
	tPTitle bytescan.TokenType = "PTITLE"
)

// rawTextNames are the tag names whose block ends only at their closing tag.
var rawTextNames = []string{"pre", "script", "style", "textarea"}

// changedBlockNames are tag names that some versions of CommonMark treat as
// the start of an HTML block and others do not: "textarea" and "search" came
// later, "source" was dropped. A line that starts with one of them puts the
// block structure in doubt.
var changedBlockNames = []string{"textarea", "search", "source"}

// linePrefix is the set of bytes that can stand before a block at the start
// of a line: indentation, block quote markers and list markers. It is wider
// than the syntax, on purpose: a wider prefix only makes the lexer more
// careful.
const linePrefix = " \t>-+*0123456789.)"

var (
	ruleNL    = ProsaNL()
	ruleSP    = ProsaSP()
	ruleTagSP = ProsaTagSP()
	ruleOther = ProsaOther()
	ruleTicks = ProsaTicks()
)

type rule struct {
	typ  bytescan.TokenType
	rule bytescan.Rule
}

// The rules of each scanner. A rule value keeps no state between tokens, so
// every Lex call registers the same values on its own scanners.
var (
	inlineRules = []rule{
		{tNL, ruleNL},
		{tSP, ruleSP},
		{tTicks, ruleTicks},
		{tEscape, ProsaInlineEscape()},
		{tComment, ProsaInlineComment()},
		{tPI, ProsaInlinePI()},
		{tCDATA, ProsaInlineCDATA()},
		{tDecl, ProsaInlineDecl()},
		{tTag, ProsaInlineTag()},
		{tImage, ProsaInlineImage()},
		{tLBrack, ProsaInlineLBrack()},
		{tLinkMid, ProsaInlineLinkMid()},
		{tRBrack, ProsaInlineRBrack()},
		{tText, ProsaInlineText()},
		{tOther, ruleOther},
	}

	lineRules = []rule{
		{tFenceStart, ProsaLineFenceStart()},
		{tHTMLStart, ProsaLineHTMLStart()},
		{tRefStart, ProsaLineRefStart()},
		{tOther, ruleOther},
	}

	rawEndRules = []rule{
		{tRawEnd, ProsaRawEnd()},
		{tOther, ruleOther},
	}

	codeRules = []rule{
		{tNL, ruleNL},
		{tTicks, ruleTicks},
		{tText, ProsaCodeText()},
	}

	fenceRules = []rule{
		{tNL, ruleNL},
		{tSP, ruleSP},
		{tTicks, ruleTicks},
		{tTildes, ProsaTildes()},
		{tText, ProsaFenceText()},
	}

	tagRules = []rule{
		{tNL, ruleNL},
		{tSP, ruleTagSP},
		{tName, ProsaTagName()},
		{tEq, ProsaTagEq()},
		{tGT, ProsaTagGT()},
		{tSlashGT, ProsaTagSlashGT()},
		{tOther, ruleOther},
	}

	valueRules = []rule{
		{tNL, ruleNL},
		{tSP, ruleTagSP},
		{tDQ, ProsaValueDQ()},
		{tSQ, ProsaValueSQ()},
		{tUnq, ProsaValueUnquoted()},
		{tOther, ruleOther},
	}

	destRules = []rule{
		{tNL, ruleNL},
		{tSP, ruleSP},
		{tAngle, ProsaDestAngle()},
		{tEscape, ProsaDestEscape()},
		{tLP, ProsaDestLP()},
		{tRP, ProsaDestRP()},
		{tRaw, ProsaDestRaw()},
		{tOther, ruleOther},
	}

	titleRules = []rule{
		{tNL, ruleNL},
		{tSP, ruleSP},
		{tDQ, ProsaTitleDQ()},
		{tSQ, ProsaTitleSQ()},
		{tPTitle, ProsaTitleParen()},
		{tRP, ProsaDestRP()},
		{tOther, ruleOther},
	}
)

// untilRules returns the rules of a scanner that reads to the terminator
// term: the terminator, line endings, and everything else in runs.
func untilRules(term string) []rule {
	return []rule{
		{tEnd, core.Literal(term)},
		{tNL, ruleNL},
		{tText, core.RuneRun(core.RuneSet(term[:1] + "\r\n").Not())},
		{tOther, ruleOther},
	}
}

func newScanner(cur bytescan.Cursor, rules []rule) *bytescan.Scanner {
	sc := bytescan.NewWithCursor(cur)
	for _, r := range rules {
		sc.MustAddRule(r.typ, r.rule)
	}
	return sc
}
