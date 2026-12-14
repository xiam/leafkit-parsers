package sql_test

import (
	"testing"

	"github.com/xiam/leafkit-parsers/parsertest"
	"github.com/xiam/leafkit-parsers/sql"
)

// hostileSQL generates the hostile inputs of the token scaling benchmarks.
var hostileSQL = map[string]func(n int) []byte{
	"long-string":         func(n int) []byte { return parsertest.Fill(n, "'", "a", "'") },
	"unterminated-string": func(n int) []byte { return parsertest.Fill(n, "'", "a", "") },
	"unterminated-name":   func(n int) []byte { return parsertest.Fill(n, "\"", "a", "") },
	"long-comment":        func(n int) []byte { return parsertest.Fill(n, "/*", "a", "*/") },
	"unterminated-block":  func(n int) []byte { return parsertest.Fill(n, "/*", "a", "") },
	"unmatched":           func(n int) []byte { return parsertest.Fill(n, "", "@", "") },
}

var hostileSQLNames = []string{"long-string", "unterminated-string", "unterminated-name", "long-comment", "unterminated-block", "unmatched"}

func BenchmarkNewTokens(b *testing.B) {
	parsertest.BenchmarkTokens(b, sql.New, hostileSQL, hostileSQLNames)
}
