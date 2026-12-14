package mysql_test

import (
	"testing"

	"github.com/xiam/leafkit-parsers/parsertest"
	"github.com/xiam/leafkit-parsers/sql/mysql"
)

var hostile = map[string]func(n int) []byte{
	"long-string":           func(n int) []byte { return parsertest.Fill(n, "'", "a", "'") },
	"unterminated-string":   func(n int) []byte { return parsertest.Fill(n, "'", "a", "") },
	"unterminated-name":     func(n int) []byte { return parsertest.Fill(n, "\"", "a", "") },
	"long-comment":          func(n int) []byte { return parsertest.Fill(n, "/*", "a", "*/") },
	"unterminated-block":    func(n int) []byte { return parsertest.Fill(n, "/*", "a", "") },
	"unmatched":             func(n int) []byte { return parsertest.Fill(n, "", "@", "") },
	"unterminated-backtick": func(n int) []byte { return parsertest.Fill(n, "`", "a", "") },
}

func BenchmarkNewTokens(b *testing.B) {
	parsertest.BenchmarkTokens(b, mysql.New, hostile, []string{
		"long-string", "unterminated-string", "unterminated-name", "long-comment", "unterminated-block", "unmatched",
		"unterminated-backtick",
	})
}
