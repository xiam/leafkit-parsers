package goparser_test

import (
	"fmt"
	"strings"

	leafkitparsers "github.com/xiam/leafkit-parsers"
	goparser "github.com/xiam/leafkit-parsers/go"
)

func ExampleNew() {
	parser, err := goparser.New(leafkitparsers.Config{Level: leafkitparsers.Tokens})
	if err != nil {
		panic(err)
	}
	src := strings.NewReader("package main\nfunc main() {}\n")
	for event, err := range parser.Parse(src) {
		if err != nil {
			panic(err)
		}
		if event.Kind == leafkitparsers.TokenEvent && event.Token.Class == leafkitparsers.ClassKeyword {
			fmt.Println(event.Token.Kind, event.Token.Start, event.Token.End)
		}
	}
	// Output:
	// go:package 0 7
	// go:func 13 17
}
