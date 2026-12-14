package postgresql_test

import (
	"testing"

	"github.com/xiam/leafkit-parsers/parsertest"
	"github.com/xiam/leafkit-parsers/sql/postgresql"
)

var hostile = map[string]func(n int) []byte{
	"long-string":         func(n int) []byte { return parsertest.Fill(n, "'", "a", "'") },
	"unterminated-string": func(n int) []byte { return parsertest.Fill(n, "'", "a", "") },
	"unterminated-name":   func(n int) []byte { return parsertest.Fill(n, "\"", "a", "") },
	"long-comment":        func(n int) []byte { return parsertest.Fill(n, "/*", "a", "*/") },
	"unterminated-block":  func(n int) []byte { return parsertest.Fill(n, "/*", "a", "") },
	"unmatched":           func(n int) []byte { return parsertest.Fill(n, "", "@", "") },
	"unterminated-dollar": func(n int) []byte { return parsertest.Fill(n, "$a$", "b", "") },
	"dollars":             func(n int) []byte { return parsertest.Fill(n, "", "$", "") },
	"dollar-openers":      func(n int) []byte { return parsertest.Fill(n, "", "$a", "") },
	"dollar-tag-openers":  func(n int) []byte { return parsertest.Fill(n, "", "$ab$", "") },
}

func BenchmarkNewTokens(b *testing.B) {
	parsertest.BenchmarkTokens(b, postgresql.New, hostile, []string{
		"long-string", "unterminated-string", "unterminated-name", "long-comment", "unterminated-block", "unmatched",
		"unterminated-dollar", "dollars", "dollar-openers", "dollar-tag-openers",
	})
}
