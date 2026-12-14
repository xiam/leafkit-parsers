package leafkitparsers

import (
	"errors"
	"fmt"
	"io"
	"iter"

	"github.com/xiam/leafkit/tree"
)

// Level selects what a parser does. A language package's New returns
// ErrUnsupportedLevel for a level that the language does not provide.
type Level uint8

const (
	// Tokens yields tokens and lexical diagnostics. It runs no LeafKit code
	// and keeps bounded memory.
	Tokens Level = iota + 1
	// Recognize adds a verdict on how close the input is to the language.
	Recognize
	// Grammar adds a LeafKit tree and syntax diagnostics.
	Grammar
	// Strict yields the same events as Grammar and fails with ErrNotValid
	// when any diagnostic exists. The root package implements it once, with
	// NewStrict.
	Strict
)

// String returns the lower-case name of the level.
func (l Level) String() string {
	switch l {
	case Tokens:
		return "tokens"
	case Recognize:
		return "recognize"
	case Grammar:
		return "grammar"
	case Strict:
		return "strict"
	default:
		return fmt.Sprintf("level(%d)", uint8(l))
	}
}

// Config is given to a language package's New. It is a struct so that fields
// can be added without breaking callers.
type Config struct {
	Level Level
}

// Parser is the common interface of every parser in this module.
type Parser interface {
	// Parse reads r once, from the start, and emits events in order. Reading
	// starts when the caller ranges over the sequence and stops when the
	// caller stops. A sequence that read the whole input without an error
	// ends with exactly one EndEvent. An error is the last item of the
	// sequence. A sequence is ranged at most once; call Parse again for
	// another input.
	Parse(r io.Reader) iter.Seq2[Event, error]
}

// Constructor is the signature of each language package's New function.
type Constructor func(Config) (Parser, error)

var (
	// ErrUnsupportedLevel is returned by New when the parser does not
	// provide the requested level. It never comes from a sequence.
	ErrUnsupportedLevel = errors.New("leafkitparsers: unsupported level")
	// ErrNotValid is the last item of a Strict sequence whose grammar ran
	// to completion with diagnostics. The yielded error is a
	// *NotValidError, which matches ErrNotValid with errors.Is.
	ErrNotValid = errors.New("leafkitparsers: input is not valid")
	// ErrTokenTooLarge is yielded when a token needs more memory than the
	// parser's documented bound. It ends the sequence.
	ErrTokenTooLarge = errors.New("leafkitparsers: token too large")
)

// NotValidError is the error that Strict yields when diagnostics exist. It
// keeps the revision that the replaced EndEvent would have carried.
type NotValidError struct {
	Revision    string // "sha256:<hex>" of every byte read
	Diagnostics int    // number of diagnostic events in the sequence
}

func (e *NotValidError) Error() string {
	return fmt.Sprintf("%v: %d diagnostics", ErrNotValid, e.Diagnostics)
}

// Is makes errors.Is(err, ErrNotValid) hold.
func (e *NotValidError) Is(target error) bool { return target == ErrNotValid }

// EventKind tells which field of an Event is set.
type EventKind uint8

const (
	TokenEvent      EventKind = iota + 1
	DiagnosticEvent           // lexical at every level; syntax from Grammar up
	VerdictEvent              // Recognize only
	TreeEvent                 // Grammar and Strict only
	EndEvent                  // last event of a sequence that read the whole input
)

// String returns the lower-case name of the event kind.
func (k EventKind) String() string {
	switch k {
	case TokenEvent:
		return "token"
	case DiagnosticEvent:
		return "diagnostic"
	case VerdictEvent:
		return "verdict"
	case TreeEvent:
		return "tree"
	case EndEvent:
		return "end"
	default:
		return fmt.Sprintf("event(%d)", uint8(k))
	}
}

// Event is one item of a parser's sequence. Kind tells which field is set.
type Event struct {
	Kind       EventKind
	Token      Token
	Diagnostic Diagnostic
	Verdict    Verdict
	Tree       tree.Node // LeafKit tree
	Revision   string    // EndEvent: "sha256:<hex>" of every byte read
}

// Result is a whole sequence, as Collect builds it.
type Result struct {
	Revision    string
	Tokens      []Token
	Diagnostics []Diagnostic
	Verdict     Verdict
	Tree        tree.Node
}

// Token is one piece of the input. The tokens of a sequence cover every byte
// read, in order, with no gap and no overlap.
type Token struct {
	Kind       string // language kind, with the language as prefix: "sql:name"
	Class      Class  // shared class
	Start, End int64  // zero-based, half-open byte offsets in the input
	Parts      []Part // named sub-ranges, when the kind has them
}

// Part is a named sub-range of a token, such as a link destination.
type Part struct {
	Name       string
	Start, End int64
}

// Class is the shared class of a token. A consumer rule written against
// classes works for every language.
type Class string

const (
	ClassIdentifier Class = "identifier"
	ClassKeyword    Class = "keyword"
	ClassString     Class = "string" // string and character literals
	ClassNumber     Class = "number"
	ClassComment    Class = "comment"
	ClassSpace      Class = "space"
	ClassOpen       Class = "open"
	ClassClose      Class = "close"
	ClassSeparator  Class = "separator"
	ClassOperator   Class = "operator"
	ClassText       Class = "text"  // content that is not code, such as prose
	ClassOther      Class = "other" // bytes the parser does not recognize
)

// Classes lists every shared class.
func Classes() []Class {
	return []Class{
		ClassIdentifier, ClassKeyword, ClassString, ClassNumber,
		ClassComment, ClassSpace, ClassOpen, ClassClose,
		ClassSeparator, ClassOperator, ClassText, ClassOther,
	}
}

// Valid reports whether c is one of the shared classes.
func (c Class) Valid() bool {
	for _, known := range Classes() {
		if c == known {
			return true
		}
	}
	return false
}

// Stage tells which part of a parser found a diagnostic.
type Stage uint8

const (
	// Lexical diagnostics come from token production, at every level.
	Lexical Stage = iota + 1
	// Syntax diagnostics come from the grammar, at Grammar and Strict.
	Syntax
)

// String returns the lower-case name of the stage.
func (s Stage) String() string {
	switch s {
	case Lexical:
		return "lexical"
	case Syntax:
		return "syntax"
	default:
		return fmt.Sprintf("stage(%d)", uint8(s))
	}
}

// Diagnostic reports malformed input. Malformed input is never an error of
// the sequence.
type Diagnostic struct {
	Code       string // language code with the language as prefix: "sql:unterminated-string"
	Stage      Stage
	Start, End int64 // zero-based, half-open byte offsets in the input
	Message    string
}

// Match says how close a chunk is to the language.
type Match uint8

const (
	MatchNo Match = iota + 1
	MatchClose
	MatchYes
)

// Basis says what evidence a verdict rests on.
type Basis uint8

const (
	BasisTokens Basis = iota + 1
	BasisGrammar
)

// Verdict is the result of the Recognize level. Each language's contract
// states its criteria.
type Verdict struct {
	Match Match
	Basis Basis
}
