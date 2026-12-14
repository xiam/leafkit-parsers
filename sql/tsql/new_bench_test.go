package tsql_test

import (
	"testing"

	"github.com/xiam/leafkit-parsers/parsertest"
	"github.com/xiam/leafkit-parsers/sql/tsql"
)

var hostile = map[string]func(n int) []byte{
	"long-string":          func(n int) []byte { return parsertest.Fill(n, "'", "a", "'") },
	"unterminated-string":  func(n int) []byte { return parsertest.Fill(n, "'", "a", "") },
	"unterminated-name":    func(n int) []byte { return parsertest.Fill(n, "\"", "a", "") },
	"long-comment":         func(n int) []byte { return parsertest.Fill(n, "/*", "a", "*/") },
	"unterminated-block":   func(n int) []byte { return parsertest.Fill(n, "/*", "a", "") },
	"unmatched":            func(n int) []byte { return parsertest.Fill(n, "", "@", "") },
	"unterminated-bracket": func(n int) []byte { return parsertest.Fill(n, "[", "a", "") },
}

func BenchmarkNewTokens(b *testing.B) {
	parsertest.BenchmarkTokens(b, tsql.New, hostile, []string{
		"long-string", "unterminated-string", "unterminated-name", "long-comment", "unterminated-block", "unmatched",
		"unterminated-bracket",
	})
}
