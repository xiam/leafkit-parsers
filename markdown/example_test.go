package markdown

import (
	"fmt"
)

func ExampleLex() {
	result, err := Lex([]byte("Run `make` first. <!-- note -->\n"))
	if err != nil {
		// The text is over MaxTextBytes. There is no other error.
		fmt.Println(err)
		return
	}
	for _, region := range result.Regions {
		fmt.Println(region.Kind, region.Offset, region.Length)
	}

	// Output:
	// prose 0 4
	// inline-code 4 6
	// prose 10 8
	// html-comment 18 13
	// prose 31 1
}
