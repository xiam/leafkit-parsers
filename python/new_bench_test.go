package python_test

import (
	"testing"

	"github.com/xiam/leafkit-parsers/parsertest"
	"github.com/xiam/leafkit-parsers/python"
)

func BenchmarkNewTokens(b *testing.B) {
	inputs := map[string]func(int) []byte{
		"quotes":       func(n int) []byte { return parsertest.Fill(n, "", "'", "") },
		"open-literal": func(n int) []byte { return parsertest.Fill(n, "'''", "\\a\r\n", "") },
		"long-cookie":  func(n int) []byte { return parsertest.Fill(n, "# ", "coding: ; ", "") },
		"invalid-utf8": func(n int) []byte { return parsertest.Fill(n, "", "\xff\xe2\x82", "") },
		"interpolated": func(n int) []byte { return parsertest.Fill(n, "f\"", `"{[x]}"`, "") },
	}
	names := []string{"quotes", "open-literal", "long-cookie", "invalid-utf8", "interpolated"}
	parsertest.BenchmarkTokens(b, python.New, inputs, names)
}
