package parsertest

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"

	parsers "github.com/xiam/leafkit-parsers"
)

// Corpus reads the string field named field from each object of the JSON
// arrays in paths.
func Corpus(tb testing.TB, field string, paths ...string) [][]byte {
	tb.Helper()
	var inputs [][]byte
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			tb.Fatalf("corpus: %v", err)
		}
		var cases []map[string]any
		if err := json.Unmarshal(data, &cases); err != nil {
			tb.Fatalf("corpus %s: %v", path, err)
		}
		for i, c := range cases {
			text, ok := c[field].(string)
			if !ok {
				tb.Fatalf("corpus %s: case %d has no string field %q", path, i, field)
			}
			inputs = append(inputs, []byte(text))
		}
	}
	return inputs
}

// ScalingSizes are the input sizes of BenchmarkTokens.
var ScalingSizes = []int{16 << 10, 64 << 10, 256 << 10, 1 << 20}

// BenchmarkTokens measures token production at the Tokens level for each
// named input generator at each of ScalingSizes. A generator returns an input
// of exactly n bytes. Linear scaling shows as a constant time per byte.
func BenchmarkTokens(b *testing.B, newParser parsers.Constructor, inputs map[string]func(n int) []byte, names []string) {
	parser := mustNew(b, newParser, parsers.Tokens)
	for _, name := range names {
		generate := inputs[name]
		for _, size := range ScalingSizes {
			input := generate(size)
			if len(input) != size {
				b.Fatalf("%s: generated %d bytes, want %d", name, len(input), size)
			}
			b.Run(name+"/"+sizeName(size), func(b *testing.B) {
				b.SetBytes(int64(size))
				b.ReportAllocs()
				for range b.N {
					for _, err := range parsers.ParseText(parser, input) {
						if err != nil {
							b.Fatal(err)
						}
					}
				}
			})
		}
	}
}

func sizeName(n int) string {
	if n >= 1<<20 {
		return strconv.Itoa(n>>20) + "MiB"
	}
	return strconv.Itoa(n>>10) + "KiB"
}

// Fill returns prefix, then fill repeated, then suffix, cut to n bytes in
// total. The suffix is kept whole when it fits.
func Fill(n int, prefix, fill, suffix string) []byte {
	out := make([]byte, 0, n)
	out = append(out, prefix...)
	for len(out) < n-len(suffix) {
		out = append(out, fill...)
	}
	out = out[:max(0, n-len(suffix))]
	return append(out, suffix...)[:n]
}
