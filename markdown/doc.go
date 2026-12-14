// Package markdown labels each stretch of a Markdown text with its kind:
// prose, fenced code, inline code, HTML comment, HTML tag, link, image or
// link reference definition.
//
// It is a lexer of regions, not a Markdown parser. It is written for a
// reader that must not mistake hidden text for code: a renderer shows what
// is in a code block and hides what is in an HTML comment, and the two can
// look alike in the source. So the lexer calls a stretch code only when it
// is sure that a renderer shows it. Whatever it is not sure about is prose.
//
// Lex reads bytes, so every offset is a byte offset in the text, for valid
// UTF-8 and for any other bytes.
//
// It is a token-level package of this module: it is built on bytescan, it
// does not import LeafKit, and it has no syntax tree.
//
// The files README.md and contract.md of this package say what each kind is
// and list every case that is prose because the lexer is not sure.
package markdown
