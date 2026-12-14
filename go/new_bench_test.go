package goparser_test

import (
	"testing"

	goparser "github.com/xiam/leafkit-parsers/go"
	"github.com/xiam/leafkit-parsers/parsertest"
)

// hostileGo generates the hostile inputs of the token scaling benchmarks.
var hostileGo = map[string]func(n int) []byte{
	"only-double-quotes":   func(n int) []byte { return parsertest.Fill(n, "", `"`, "") },
	"only-single-quotes":   func(n int) []byte { return parsertest.Fill(n, "", "'", "") },
	"only-backticks":       func(n int) []byte { return parsertest.Fill(n, "", "`", "") },
	"only-comment-opens":   func(n int) []byte { return parsertest.Fill(n, "", "/*", "") },
	"unterminated-raw":     func(n int) []byte { return parsertest.Fill(n, "`", "a\n", "") },
	"unterminated-strings": func(n int) []byte { return parsertest.Fill(n, "", "\"a\\\n", "") },
	"long-comment":         func(n int) []byte { return parsertest.Fill(n, "/*", "*a", "*/") },
	"illegal-bytes":        func(n int) []byte { return parsertest.Fill(n, "", "\xff@\x00", "") },
	"numbers":              func(n int) []byte { return parsertest.Fill(n, "", "0x_1.8p+1i 1__0e ", "") },
}

var hostileGoNames = []string{
	"only-double-quotes", "only-single-quotes", "only-backticks", "only-comment-opens", "unterminated-raw",
	"unterminated-strings", "long-comment", "illegal-bytes", "numbers",
}

func BenchmarkNewTokens(b *testing.B) {
	parsertest.BenchmarkTokens(b, goparser.New, hostileGo, hostileGoNames)
}
