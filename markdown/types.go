package markdown

import "errors"

// MaxTextBytes is the largest text Lex accepts: 1 MiB.
const MaxTextBytes = 1 << 20

// MaxRejected is the largest number of rejected candidates a Result lists.
// The candidates after that are only counted, in Result.RejectedDropped, so a
// hostile text cannot make the result grow without bound.
const MaxRejected = 1024

// ErrTooLarge is returned for a text over MaxTextBytes. It is the only error
// Lex returns.
var ErrTooLarge = errors.New("markdown: text is over the size limit")

// Kind says what a region is.
type Kind string

const (
	// Prose is every byte that is not in a region of another kind. A byte
	// the lexer is not sure about is prose.
	Prose Kind = "prose"
	// FencedCode is a fenced code block, from its opening fence to the end
	// of its closing fence.
	FencedCode Kind = "fenced-code"
	// InlineCode is a code span on one line, with its backticks.
	InlineCode Kind = "inline-code"
	// HTMLComment is an HTML comment, with its delimiters. A processing
	// instruction, a declaration and a CDATA section are comments too: a
	// browser shows none of them.
	HTMLComment Kind = "html-comment"
	// HTMLTag is one opening or closing HTML tag.
	HTMLTag Kind = "html-tag"
	// Link is an inline link, from its opening bracket to its closing
	// parenthesis.
	Link Kind = "link"
	// Image is an inline image, from its exclamation mark to its closing
	// parenthesis.
	Image Kind = "image"
	// LinkReferenceDefinition is a link reference definition, from the
	// opening bracket of its label to the end of its destination or title.
	LinkReferenceDefinition Kind = "link-reference-definition"
)

// PartKind names a part of a region.
type PartKind string

const (
	// PartInfo is the info string of a fenced code block, without the
	// spaces around it.
	PartInfo PartKind = "info"
	// PartName is the name of an HTML tag.
	PartName PartKind = "name"
	// PartAttributeName is the name of one attribute of an HTML tag.
	PartAttributeName PartKind = "attribute-name"
	// PartAttributeValue is the value of the attribute name before it,
	// without its quotes.
	PartAttributeValue PartKind = "attribute-value"
	// PartText is the text of a link or the description of an image,
	// between the brackets.
	PartText PartKind = "text"
	// PartLabel is the label of a link reference definition, between the
	// brackets.
	PartLabel PartKind = "label"
	// PartDestination is a link destination, without angle brackets.
	PartDestination PartKind = "destination"
	// PartTitle is a link title, without its quotes or parentheses.
	PartTitle PartKind = "title"
)

// Part is a named byte range inside a region.
type Part struct {
	// Kind names the part.
	Kind PartKind `json:"kind"`
	// Offset is the byte offset of the part in the text.
	Offset int `json:"offset"`
	// Length is the length of the part in bytes. It can be 0.
	Length int `json:"length"`
}

// Region is one stretch of the text and its kind.
type Region struct {
	// Kind says what the region is.
	Kind Kind `json:"kind"`
	// Offset is the byte offset of the region in the text.
	Offset int `json:"offset"`
	// Length is the length of the region in bytes. It is at least 1.
	Length int `json:"length"`
	// Unterminated is set on an HTML comment that has no end and runs to
	// the end of the text.
	Unterminated bool `json:"unterminated,omitempty"`
	// Parts are the named ranges of the region, in text order.
	Parts []Part `json:"parts,omitempty"`
	// Inner are the regions inside the text of a link or the description
	// of an image. They cover that part exactly, as the regions of a
	// Result cover the text. Inner is nil when the part is empty.
	Inner []Region `json:"inner,omitempty"`
}

// Reason says why a candidate was rejected.
type Reason string

const (
	// ReasonUnclosed: the construct has no end. A fence has no closing
	// fence, a code span has no closing backticks on its line, a bracket
	// has no partner, or the text ends inside the construct.
	ReasonUnclosed Reason = "unclosed"
	// ReasonMalformed: the construct started and its syntax is wrong.
	ReasonMalformed Reason = "malformed"
	// ReasonNoDestination: a bracket pair has no destination in
	// parentheses after it, so it is not an inline link.
	ReasonNoDestination Reason = "no-destination"
	// ReasonNestedLink: a link opener has a complete link inside it.
	ReasonNestedLink Reason = "nested-link"
	// ReasonSpansBlockStart: a construct that runs over several lines
	// holds a blank line, or a line that starts a block: a fence, an HTML
	// block or a list item.
	ReasonSpansBlockStart Reason = "spans-block-start"
	// ReasonHoldsComment: an attribute value, a link destination or a link
	// title holds "<!" or "<?", or a link reference definition does in a
	// place of doubt. The lexer reads the comment that starts there, and
	// not the construct around it.
	ReasonHoldsComment Reason = "holds-comment"
	// ReasonTableCell: a "|" follows the backticks on a line that may be a
	// row of a table. A renderer ends a table cell at the "|", and then
	// the backticks do not make a code span.
	ReasonTableCell Reason = "table-cell"
	// ReasonRawHTML: a code construct is in a stretch that is, or may be,
	// raw HTML, where a renderer reads no Markdown.
	ReasonRawHTML Reason = "raw-html"
	// ReasonAmbiguousBlock: the lexer cannot tell whether a renderer would
	// see a fence here. From the first such place to the end of the text
	// no fenced code is recognized.
	ReasonAmbiguousBlock Reason = "ambiguous-block-structure"
	// ReasonSkipped: the candidate was not tried, because an earlier
	// candidate already failed over the same bytes and trying again would
	// read them again.
	ReasonSkipped Reason = "skipped"
	// ReasonLexerFailure: the lexer itself failed. The whole text is one
	// prose region, and this is the only rejected candidate.
	ReasonLexerFailure Reason = "lexer-failure"
)

// Rejected is a construct that started and was not completed. Its bytes are
// prose, or part of another region.
type Rejected struct {
	// Kind is the kind that was tried.
	Kind Kind `json:"kind"`
	// Offset is the byte offset of the bytes that opened the candidate.
	Offset int `json:"offset"`
	// Length is the length of those bytes. It is at least 1.
	Length int `json:"length"`
	// Reason says why the candidate was rejected.
	Reason Reason `json:"reason"`
}

// Result is what Lex returns for one text.
type Result struct {
	// Regions cover the text exactly, in order: every byte is in one
	// region. It is empty for an empty text.
	Regions []Region `json:"regions"`
	// Rejected lists the constructs that started and were not completed,
	// in the order the lexer rejected them. It holds at most MaxRejected
	// entries.
	Rejected []Rejected `json:"rejected,omitempty"`
	// RejectedDropped is the number of rejected candidates that are not
	// in Rejected because it was full.
	RejectedDropped int `json:"rejected_dropped,omitempty"`
}
