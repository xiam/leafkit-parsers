# LeafKit Parsers

> **Experimental:** This project is under active development. APIs, supported
> language subsets, and generated grammars may change without notice.

LeafKit Parsers is a Go library of lossless lexers and parsers behind a single
reader-and-iterator interface. It is built on
[ByteScan](https://github.com/xiam/bytescan) and
[LeafKit](https://github.com/xiam/leafkit), with static lexical rules and
grammars compiled offline via Prosa into checked-in Go code — consumers import
plain Go packages without installing or running Prosa.

## Why LeafKit Parsers

- **One interface for every language.** Each language package exposes `New(Config)`
  and `Parse(io.Reader)`, yielding typed events (`Token`, `Tree`, `Diagnostic`,
  `End`) over a Go iterator (`iter.Seq2`). Streaming parsers emit events
  incrementally without buffering whole files at `Tokens` level, while parsers
  with a documented input size limit may buffer up to that limit (see each
  package's contract).
- **Pay only for the depth you need.** Choose `Tokens` for a lossless byte-for-byte
  lexical stream, `Grammar` to also build a syntax tree with diagnostics, or
  `Strict` to reject input with any diagnostic.
- **Shared token classes.** Every lexer classifies tokens into common categories
  (`keyword`, `string`, `comment`, and more), so one highlighter, analyzer, or
  indexer works across languages.
- **Built for real inputs.** Every parser ships with a written contract, a
  conformance suite, fuzz targets, and hostile-input benchmarks. Languages with
  editable grammars also expose snapshot `Parse` and LeafKit `EditBinding` APIs.

## Quick start

Requires Go 1.23 or later:

```sh
go get github.com/xiam/leafkit-parsers@latest
```

Import any language package, configure the depth you need, and iterate events
from an `io.Reader`:

```go
file, err := os.Open("query.sql")
if err != nil {
	return err
}
defer file.Close()

parser, err := postgresql.New(leafkitparsers.Config{Level: leafkitparsers.Tokens})
if err != nil {
	return err
}

for event, err := range parser.Parse(file) {
	if err != nil {
		return err
	}
	if event.Kind == leafkitparsers.TokenEvent && event.Token.Class == leafkitparsers.ClassKeyword {
		keywords++
	}
}
```

For an end-to-end incremental editing walkthrough, run the bundled example from
the repository root:

```sh
go run ./examples/sql-edit
```

## Available parsers

Each package README includes a complete file-parsing example and links to its
language contract:

| Language | Package | Levels |
| --- | --- | --- |
| Go | [`go`](go/README.md) | `Tokens` |
| Markdown | [`markdown`](markdown/README.md) | `Tokens` |
| Python | [`python`](python/README.md) | `Tokens`, `Grammar`, `Strict` |
| SQL (shared core) | [`sql`](sql/README.md) | `Tokens`, `Grammar`, `Strict` |
| PostgreSQL | [`sql/postgresql`](sql/postgresql/README.md) | `Tokens`, `Grammar`, `Strict` |
| MySQL | [`sql/mysql`](sql/mysql/README.md) | `Tokens`, `Grammar`, `Strict` |
| SQL Server (T-SQL) | [`sql/tsql`](sql/tsql/README.md) | `Tokens`, `Grammar`, `Strict` |

Experimental upstream grammar proof packages (`prosaproof`) and Prosa
generation details are documented in the
[Prosa consumer contract](prosa-contract.md).

## Documentation & development

- [Parser contract](contract.md) — levels, event ordering, token guarantees, and
  what every language package provides.
- [Prosa consumer contract](prosa-contract.md) — offline Prosa generation,
  host-owned boundaries, engine import guards, and drift checks.
- [Building language parsers](docs/building-language-parsers.md) — guide for
  adapting a language grammar to LeafKit.
- Run `make check` from the repository root to verify formatting, module
  metadata, `go vet`, and the full race-enabled test suite.

## License and SQL provenance

This module uses the [MIT license](LICENSE.md).

The SQL code and fixtures adapt the SQL reference tests of
[LeafKit](https://github.com/xiam/leafkit). LeafKit's MIT license permits
modification and redistribution. Include the upstream copyright and permission
notice with copies or substantial portions, including adapted code and
fixtures.
