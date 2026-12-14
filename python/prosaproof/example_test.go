package prosaproof_test

import (
	"fmt"

	"github.com/xiam/leafkit-parsers/python/prosaproof"
)

func ExampleParse() {
	res := prosaproof.Parse("x = 1 + 2\n")
	fmt.Println(res.Outcome, res.Root.Info().Kind)
	// Output:
	// accepted $file
}
