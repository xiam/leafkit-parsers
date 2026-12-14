package prosaproof_test

import (
	"fmt"

	"github.com/xiam/leafkit-parsers/sql/postgresql/prosaproof"
)

func ExampleParse() {
	res := prosaproof.Parse("SELECT 1;")
	fmt.Println(res.Outcome, res.Root.Info().Kind)
	// Output:
	// accepted $file
}
