package python_test

import (
	"fmt"
	"strings"

	leafkitparsers "github.com/xiam/leafkit-parsers"
	"github.com/xiam/leafkit-parsers/python"
)

func ExampleNew() {
	parser, err := python.New(leafkitparsers.Config{Level: leafkitparsers.Grammar})
	if err != nil {
		panic(err)
	}
	src := strings.NewReader("def greet(name):\n    return name\n")
	for event, err := range parser.Parse(src) {
		if err != nil {
			panic(err)
		}
		switch event.Kind {
		case leafkitparsers.TreeEvent:
			fmt.Println("root:", event.Tree.Info().Kind)
		case leafkitparsers.DiagnosticEvent:
			fmt.Println("diagnostic:", event.Diagnostic.Code)
		}
	}
	// Output:
	// root: $file
}
