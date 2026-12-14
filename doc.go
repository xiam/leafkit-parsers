// Package leafkitparsers is the root of the LeafKit parser library module.
//
// The module holds packages at two levels. A token-level package, such as
// markdown, says what each stretch of bytes is; it is built on bytescan and
// does not import LeafKit. A grammar-level package, such as sql/postgresql,
// says how the tokens nest and whether that is valid; it is built on LeafKit.
package leafkitparsers
