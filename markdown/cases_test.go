package markdown

// lexCase is one text and what Lex returns for it, as render and
// renderRejected write it.
type lexCase struct {
	name     string
	text     string
	want     []string
	rejected []string
}

var kindCases = []lexCase{
	{
		name: "prose only",
		text: "Just a sentence.\nAnd another.\n",
		want: []string{
			`prose "Just a sentence.\nAnd another.\n"`,
		},
	},
	{
		name: "prose with bytes above ASCII",
		text: "café naïve\n",
		want: []string{
			`prose "café naïve\n"`,
		},
	},
	{
		name: "backtick fence",
		text: "```\ncode\n```\n",
		want: []string{
			"fenced-code \"```\\ncode\\n```\"",
			`prose "\n"`,
		},
	},
	{
		name: "tilde fence",
		text: "~~~\ncode\n~~~\n",
		want: []string{
			`fenced-code "~~~\ncode\n~~~"`,
			`prose "\n"`,
		},
	},
	{
		name: "fence with info string",
		text: "```go title=\"x\"\ncode\n```\n",
		want: []string{
			"fenced-code \"```go title=\\\"x\\\"\\ncode\\n```\" info=\"go title=\\\"x\\\"\"",
			`prose "\n"`,
		},
	},
	{
		name: "tilde fence with backticks in the info string",
		text: "~~~ a`b\ncode\n~~~\n",
		want: []string{
			"fenced-code \"~~~ a`b\\ncode\\n~~~\" info=\"a`b\"",
			`prose "\n"`,
		},
	},
	{
		name: "closing fence longer than the opening fence",
		text: "```\ncode\n`````\n",
		want: []string{
			"fenced-code \"```\\ncode\\n`````\"",
			`prose "\n"`,
		},
	},
	{
		name: "shorter fence inside is code",
		text: "````\n```\ncode\n```\n````\n",
		want: []string{
			"fenced-code \"````\\n```\\ncode\\n```\\n````\"",
			`prose "\n"`,
		},
	},
	{
		name: "tilde fence inside backtick fence is code",
		text: "```\n~~~\ncode\n```\n",
		want: []string{
			"fenced-code \"```\\n~~~\\ncode\\n```\"",
			`prose "\n"`,
		},
	},
	{
		name: "fence indented three spaces",
		text: "   ```\n   code\n   ```\n",
		want: []string{
			"fenced-code \"   ```\\n   code\\n   ```\"",
			`prose "\n"`,
		},
	},
	{
		name: "closing fence with trailing blanks",
		text: "```\ncode\n```  \t\nafter\n",
		want: []string{
			"fenced-code \"```\\ncode\\n```  \\t\"",
			`prose "\nafter\n"`,
		},
	},
	{
		name: "fence ends at the end of the text",
		text: "```\ncode\n```",
		want: []string{
			"fenced-code \"```\\ncode\\n```\"",
		},
	},
	{
		name: "empty fence",
		text: "```\n```\n",
		want: []string{
			"fenced-code \"```\\n```\"",
			`prose "\n"`,
		},
	},
	{
		name: "fence with CRLF line endings",
		text: "```\r\ncode\r\n```\r\nafter\r\n",
		want: []string{
			"fenced-code \"```\\r\\ncode\\r\\n```\"",
			`prose "\r\nafter\r\n"`,
		},
	},
	{
		name: "two fences",
		text: "```\na\n```\ntext\n~~~\nb\n~~~\n",
		want: []string{
			"fenced-code \"```\\na\\n```\"",
			`prose "\ntext\n"`,
			`fenced-code "~~~\nb\n~~~"`,
			`prose "\n"`,
		},
	},
	{
		name: "inline code",
		text: "a `code` b\n",
		want: []string{
			`prose "a "`,
			"inline-code \"`code`\"",
			`prose " b\n"`,
		},
	},
	{
		name: "inline code with two backticks",
		text: "a ``co`de`` b\n",
		want: []string{
			`prose "a "`,
			"inline-code \"``co`de``\"",
			`prose " b\n"`,
		},
	},
	{
		name: "adjacent inline code",
		text: "`a``b` `c`\n",
		want: []string{
			"inline-code \"`a``b`\"",
			`prose " "`,
			"inline-code \"`c`\"",
			`prose "\n"`,
		},
	},
	{
		name: "inline code keeps a backslash",
		text: "`a\\` b\n",
		want: []string{
			"inline-code \"`a\\\\`\"",
			`prose " b\n"`,
		},
	},
	{
		name: "three backticks on one line are inline code",
		text: "```code```\n",
		want: []string{
			"inline-code \"```code```\"",
			`prose "\n"`,
		},
	},
	{
		name: "comment",
		text: "a <!-- undertext fixture marker --> b\n",
		want: []string{
			`prose "a "`,
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose " b\n"`,
		},
	},
	{
		name: "comment over several lines",
		text: "<!--\nundertext fixture marker\n\nmore\n-->\nafter\n",
		want: []string{
			`html-comment "<!--\nundertext fixture marker\n\nmore\n-->"`,
			`prose "\nafter\n"`,
		},
	},
	{
		name: "adjacent comments",
		text: "<!-- a --><!-- b -->\n",
		want: []string{
			`html-comment "<!-- a -->"`,
			`html-comment "<!-- b -->"`,
			`prose "\n"`,
		},
	},
	{
		name: "empty comment",
		text: "<!---->\n",
		want: []string{
			`html-comment "<!---->"`,
			`prose "\n"`,
		},
	},
	{
		name: "processing instruction",
		text: "a <?xml version=\"1.0\"?> b\n",
		want: []string{
			`prose "a "`,
			`html-comment "<?xml version=\"1.0\"?>"`,
			`prose " b\n"`,
		},
	},
	{
		name: "declaration",
		text: "a <!DOCTYPE html> b\n",
		want: []string{
			`prose "a "`,
			`html-comment "<!DOCTYPE html>"`,
			`prose " b\n"`,
		},
	},
	{
		name: "CDATA section",
		text: "a <![CDATA[ undertext fixture marker ]]> b\n",
		want: []string{
			`prose "a "`,
			`html-comment "<![CDATA[ undertext fixture marker ]]>"`,
			`prose " b\n"`,
		},
	},
	{
		name: "opening tag",
		text: "<b>bold</b>\n",
		want: []string{
			`html-tag "<b>" name="b"`,
			`prose "bold"`,
			`html-tag "</b>" name="b"`,
			`prose "\n"`,
		},
	},
	{
		name: "tag with attributes",
		text: "a <a href=\"u\" title='t' id=x hidden> b\n",
		want: []string{
			`prose "a "`,
			`html-tag "<a href=\"u\" title='t' id=x hidden>" name="a" attribute-name="href" attribute-value="u" attribute-name="title" attribute-value="t" attribute-name="id" attribute-value="x" attribute-name="hidden"`,
			`prose " b\n"`,
		},
	},
	{
		name: "self-closing tag",
		text: "<br/> <img src=\"a.png\" />\n",
		want: []string{
			`html-tag "<br/>" name="br"`,
			`prose " "`,
			`html-tag "<img src=\"a.png\" />" name="img" attribute-name="src" attribute-value="a.png"`,
			`prose "\n"`,
		},
	},
	{
		name: "tag over several lines",
		text: "<img\n  src=\"a.png\"\n  alt=\"undertext fixture marker\">\n",
		want: []string{
			`html-tag "<img\n  src=\"a.png\"\n  alt=\"undertext fixture marker\">" name="img" attribute-name="src" attribute-value="a.png" attribute-name="alt" attribute-value="undertext fixture marker"`,
			`prose "\n"`,
		},
	},
	{
		name: "attribute value over two lines",
		text: "<a title=\"undertext\nfixture marker\">\n",
		want: []string{
			`html-tag "<a title=\"undertext\nfixture marker\">" name="a" attribute-name="title" attribute-value="undertext\nfixture marker"`,
			`prose "\n"`,
		},
	},
	{
		name: "closing tag with a blank",
		text: "</a >\n",
		want: []string{
			`html-tag "</a >" name="a"`,
			`prose "\n"`,
		},
	},
	{
		name: "link",
		text: "[text](https://example.com)\n",
		want: []string{
			`link "[text](https://example.com)" text="text" destination="https://example.com"`,
			`  prose "text"`,
			`prose "\n"`,
		},
	},
	{
		name: "link with titles",
		text: "[a](b \"t\") [a](b 't') [a](b (t))\n",
		want: []string{
			`link "[a](b \"t\")" text="a" destination="b" title="t"`,
			`  prose "a"`,
			`prose " "`,
			`link "[a](b 't')" text="a" destination="b" title="t"`,
			`  prose "a"`,
			`prose " "`,
			`link "[a](b (t))" text="a" destination="b" title="t"`,
			`  prose "a"`,
			`prose "\n"`,
		},
	},
	{
		name: "link with angle destination",
		text: "[a](<b c> \"t\")\n",
		want: []string{
			`link "[a](<b c> \"t\")" text="a" destination="b c" title="t"`,
			`  prose "a"`,
			`prose "\n"`,
		},
	},
	{
		name: "link with empty destination",
		text: "[a]()\n",
		want: []string{
			`link "[a]()" text="a" destination=""`,
			`  prose "a"`,
			`prose "\n"`,
		},
	},
	{
		name: "link with empty text",
		text: "[](b)\n",
		want: []string{
			`link "[](b)" text="" destination="b"`,
			`prose "\n"`,
		},
	},
	{
		name: "link with parentheses in the destination",
		text: "[a](b(c)d) [a](b\\)c)\n",
		want: []string{
			`link "[a](b(c)d)" text="a" destination="b(c)d"`,
			`  prose "a"`,
			`prose " "`,
			`link "[a](b\\)c)" text="a" destination="b\\)c"`,
			`  prose "a"`,
			`prose "\n"`,
		},
	},
	{
		name: "link over two lines",
		text: "[a\nb](c\n\"t\")\n",
		want: []string{
			`link "[a\nb](c\n\"t\")" text="a\nb" destination="c" title="t"`,
			`  prose "a\nb"`,
			`prose "\n"`,
		},
	},
	{
		name: "link title over two lines",
		text: "[a](b \"undertext\nfixture marker\")\n",
		want: []string{
			`link "[a](b \"undertext\nfixture marker\")" text="a" destination="b" title="undertext\nfixture marker"`,
			`  prose "a"`,
			`prose "\n"`,
		},
	},
	{
		name: "image",
		text: "![alt text](a.png \"title\")\n",
		want: []string{
			`image "![alt text](a.png \"title\")" text="alt text" destination="a.png" title="title"`,
			`  prose "alt text"`,
			`prose "\n"`,
		},
	},
	{
		name: "image in link",
		text: "[![alt](a.png)](https://example.com)\n",
		want: []string{
			`link "[![alt](a.png)](https://example.com)" text="![alt](a.png)" destination="https://example.com"`,
			`  image "![alt](a.png)" text="alt" destination="a.png"`,
			`    prose "alt"`,
			`prose "\n"`,
		},
	},
	{
		name: "link in image",
		text: "![a [b](c) d](e)\n",
		want: []string{
			`image "![a [b](c) d](e)" text="a [b](c) d" destination="e"`,
			`  prose "a "`,
			`  link "[b](c)" text="b" destination="c"`,
			`    prose "b"`,
			`  prose " d"`,
			`prose "\n"`,
		},
	},
	{
		name: "adjacent links",
		text: "[a](b)[c](d)\n",
		want: []string{
			`link "[a](b)" text="a" destination="b"`,
			`  prose "a"`,
			`link "[c](d)" text="c" destination="d"`,
			`  prose "c"`,
			`prose "\n"`,
		},
	},
	{
		name: "link reference definition",
		text: "[label]: https://example.com\n",
		want: []string{
			`link-reference-definition "[label]: https://example.com" label="label" destination="https://example.com"`,
			`prose "\n"`,
		},
	},
	{
		name: "definition with title",
		text: "[label]: /url \"undertext fixture marker\"\n",
		want: []string{
			`link-reference-definition "[label]: /url \"undertext fixture marker\"" label="label" destination="/url" title="undertext fixture marker"`,
			`prose "\n"`,
		},
	},
	{
		name: "definition with angle destination and parenthesis title",
		text: "[label]: <a b> (t)\n",
		want: []string{
			`link-reference-definition "[label]: <a b> (t)" label="label" destination="a b" title="t"`,
			`prose "\n"`,
		},
	},
	{
		name: "definition over several lines",
		text: "[label]:\n  /url\n  'undertext\n  fixture marker'\n",
		want: []string{
			`link-reference-definition "[label]:\n  /url\n  'undertext\n  fixture marker'" label="label" destination="/url" title="undertext\n  fixture marker"`,
			`prose "\n"`,
		},
	},
	{
		name: "definition used as a comment",
		text: "[//]: # (undertext fixture marker)\n",
		want: []string{
			`link-reference-definition "[//]: # (undertext fixture marker)" label="//" destination="#" title="undertext fixture marker"`,
			`prose "\n"`,
		},
	},
	{
		name: "definition in a block quote and in a list item",
		text: "> [a]: /b\n- [c]: /d\n",
		want: []string{
			`prose "> "`,
			`link-reference-definition "[a]: /b" label="a" destination="/b"`,
			`prose "\n- "`,
			`link-reference-definition "[c]: /d" label="c" destination="/d"`,
			`prose "\n"`,
		},
	},
	{
		name: "definitions on adjacent lines",
		text: "[a]: /b\n[c]: /d\n",
		want: []string{
			`link-reference-definition "[a]: /b" label="a" destination="/b"`,
			`prose "\n"`,
			`link-reference-definition "[c]: /d" label="c" destination="/d"`,
			`prose "\n"`,
		},
	},
	{
		name: "definition whose next line is not a title",
		text: "[a]: /b\n\"t\" more\n",
		want: []string{
			`link-reference-definition "[a]: /b" label="a" destination="/b"`,
			`prose "\n\"t\" more\n"`,
		},
	},
}

var nestingCases = []lexCase{
	{
		name: "a comment inside a fence is code",
		text: "```\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			"fenced-code \"```\\n<!-- undertext fixture marker -->\\n```\"",
			`prose "\n"`,
		},
	},
	{
		name: "a fence inside a comment is a comment",
		text: "<!--\n```\nundertext fixture marker\n```\n-->\n",
		want: []string{
			"html-comment \"<!--\\n```\\nundertext fixture marker\\n```\\n-->\"",
			`prose "\n"`,
		},
	},
	{
		name: "a comment inside inline code is code",
		text: "`<!-- undertext fixture marker -->`\n",
		want: []string{
			"inline-code \"`<!-- undertext fixture marker -->`\"",
			`prose "\n"`,
		},
	},
	{
		name: "inline code inside a comment is a comment",
		text: "<!-- `undertext fixture marker` -->\n",
		want: []string{
			"html-comment \"<!-- `undertext fixture marker` -->\"",
			`prose "\n"`,
		},
	},
	{
		name: "a comment that starts in inline code",
		text: "`a <!-- ` b -->\n",
		want: []string{
			"inline-code \"`a <!-- `\"",
			`prose " b -->\n"`,
		},
	},
	{
		name: "inline code after a comment in the line",
		text: "x <!-- ` --> `a`\n",
		want: []string{
			`prose "x "`,
			"html-comment \"<!-- ` -->\"",
			`prose " "`,
			"inline-code \"`a`\"",
			`prose "\n"`,
		},
	},
	{
		name: "a tag inside a fence is code",
		text: "```\n<a title=\"undertext fixture marker\">\n```\n",
		want: []string{
			"fenced-code \"```\\n<a title=\\\"undertext fixture marker\\\">\\n```\"",
			`prose "\n"`,
		},
	},
	{
		name: "a tag inside inline code is code",
		text: "`<a title=\"x\">`\n",
		want: []string{
			"inline-code \"`<a title=\\\"x\\\">`\"",
			`prose "\n"`,
		},
	},
	{
		name: "a link inside a fence is code",
		text: "~~~\n[a](b \"t\")\n~~~\n",
		want: []string{
			`fenced-code "~~~\n[a](b \"t\")\n~~~"`,
			`prose "\n"`,
		},
	},
	{
		name: "a definition inside a fence is code",
		text: "```\n[a]: /b \"t\"\n```\n",
		want: []string{
			"fenced-code \"```\\n[a]: /b \\\"t\\\"\\n```\"",
			`prose "\n"`,
		},
	},
	{
		name: "a comment inside an attribute value is a comment",
		text: "<a title=\"<!-- undertext fixture marker -->\">\n",
		want: []string{
			`prose "<a title=\""`,
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\">\n"`,
		},
		rejected: []string{
			"html-tag \"<a\" holds-comment",
		},
	},
	{
		name: "a comment inside a link text is a comment",
		text: "[a <!-- undertext fixture marker --> b](c)\n",
		want: []string{
			`link "[a <!-- undertext fixture marker --> b](c)" text="a <!-- undertext fixture marker --> b" destination="c"`,
			`  prose "a "`,
			`  html-comment "<!-- undertext fixture marker -->"`,
			`  prose " b"`,
			`prose "\n"`,
		},
	},
	{
		name: "a comment inside an image description is a comment",
		text: "![a <!-- undertext fixture marker --> b](c)\n",
		want: []string{
			`image "![a <!-- undertext fixture marker --> b](c)" text="a <!-- undertext fixture marker --> b" destination="c"`,
			`  prose "a "`,
			`  html-comment "<!-- undertext fixture marker -->"`,
			`  prose " b"`,
			`prose "\n"`,
		},
	},
	{
		name: "a comment inside a link title is a comment",
		text: "[a](b \"<!-- undertext fixture marker -->\")\n",
		want: []string{
			`prose "[a](b \""`,
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\")\n"`,
		},
		rejected: []string{
			"link \"[\" holds-comment",
		},
	},
	{
		name: "inline code inside a link text",
		text: "[a `]` b](c)\n",
		want: []string{
			"link \"[a `]` b](c)\" text=\"a `]` b\" destination=\"c\"",
			`  prose "a "`,
			"  inline-code \"`]`\"",
			`  prose " b"`,
			`prose "\n"`,
		},
	},
	{
		name: "a tag inside a link text",
		text: "[a <b title=\"]\"> c](d)\n",
		want: []string{
			`link "[a <b title=\"]\"> c](d)" text="a <b title=\"]\"> c" destination="d"`,
			`  prose "a "`,
			`  html-tag "<b title=\"]\">" name="b" attribute-name="title" attribute-value="]"`,
			`  prose " c"`,
			`prose "\n"`,
		},
	},
	{
		name: "a bracket in inline code does not close a link",
		text: "[a `](b)` c\n",
		want: []string{
			`prose "[a "`,
			"inline-code \"`](b)`\"",
			`prose " c\n"`,
		},
		rejected: []string{
			"link \"[\" unclosed",
		},
	},
	{
		name: "a fence after a comment on the line before",
		text: "<!-- a -->\n```\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			`html-comment "<!-- a -->"`,
			`prose "\n"`,
			"fenced-code \"```\\n<!-- undertext fixture marker -->\\n```\"",
			`prose "\n"`,
		},
	},
	{
		name: "a comment after a fence",
		text: "```\ncode\n```\n<!-- undertext fixture marker -->\n",
		want: []string{
			"fenced-code \"```\\ncode\\n```\"",
			`prose "\n"`,
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\n"`,
		},
	},
	{
		name: "a comment between two fences",
		text: "```\na\n```\n<!-- undertext fixture marker -->\n```\nb\n```\n",
		want: []string{
			"fenced-code \"```\\na\\n```\"",
			`prose "\n"`,
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\n"`,
			"fenced-code \"```\\nb\\n```\"",
			`prose "\n"`,
		},
	},
	{
		name: "a fence between two comments",
		text: "<!-- a -->\n```\ncode\n```\n<!-- b -->\n",
		want: []string{
			`html-comment "<!-- a -->"`,
			`prose "\n"`,
			"fenced-code \"```\\ncode\\n```\"",
			`prose "\n"`,
			`html-comment "<!-- b -->"`,
			`prose "\n"`,
		},
	},
	{
		name: "a definition after a fence",
		text: "```\ncode\n```\n[a]: /b\n",
		want: []string{
			"fenced-code \"```\\ncode\\n```\"",
			`prose "\n"`,
			`link-reference-definition "[a]: /b" label="a" destination="/b"`,
			`prose "\n"`,
		},
	},
	{
		name: "a fence in a list item, indented as far as its opening fence",
		text: "1. step\n   ```sh\n   make\n   ```\n2. step\n",
		want: []string{
			`prose "1. step\n"`,
			"fenced-code \"   ```sh\\n   make\\n   ```\" info=\"sh\"",
			`prose "\n2. step\n"`,
		},
	},
	{
		name: "a fence after a details block",
		text: "<details>\n<summary>Log</summary>\n\n```\n<!-- undertext fixture marker -->\n```\n\n</details>\n",
		want: []string{
			`html-tag "<details>" name="details"`,
			`prose "\n"`,
			`html-tag "<summary>" name="summary"`,
			`prose "Log"`,
			`html-tag "</summary>" name="summary"`,
			`prose "\n\n"`,
			"fenced-code \"```\\n<!-- undertext fixture marker -->\\n```\"",
			`prose "\n\n"`,
			`html-tag "</details>" name="details"`,
			`prose "\n"`,
		},
	},
}

var unsureCases = []lexCase{
	{
		name: "indented code block",
		text: "    code\n    <!-- undertext fixture marker -->\n",
		want: []string{
			`prose "    code\n    "`,
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\n"`,
		},
	},
	{
		name: "fence indented four spaces",
		text: "    ```\n    <!-- undertext fixture marker -->\n    ```\n",
		want: []string{
			"prose \"    ```\\n    \"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n    ```\\n\"",
		},
		rejected: []string{
			"inline-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
		},
	},
	{
		name: "fence indented with a tab",
		text: "\t```\n<!-- undertext fixture marker -->\n\t```\n",
		want: []string{
			"prose \"\\t```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n\\t```\\n\"",
		},
		rejected: []string{
			"inline-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
		},
	},
	{
		name: "unclosed fence",
		text: "```\n<!-- undertext fixture marker -->\n",
		want: []string{
			"prose \"```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\n"`,
		},
		rejected: []string{
			"fenced-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
		},
	},
	{
		name: "fence closed by a shorter run",
		text: "````\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			"prose \"````\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
		},
		rejected: []string{
			"fenced-code \"````\" unclosed",
			"inline-code \"````\" unclosed",
			"fenced-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
		},
	},
	{
		name: "fence closed by the other character",
		text: "```\n<!-- undertext fixture marker -->\n~~~\n",
		want: []string{
			"prose \"```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\n~~~\n"`,
		},
		rejected: []string{
			"fenced-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
			"fenced-code \"~~~\" unclosed",
		},
	},
	{
		name: "closing fence with text after it",
		text: "```\n<!-- undertext fixture marker -->\n``` x\n",
		want: []string{
			"prose \"```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n``` x\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
			"fenced-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
		},
	},
	{
		name: "closing fence indented four spaces",
		text: "```\n<!-- undertext fixture marker -->\n    ```\n",
		want: []string{
			"prose \"```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n    ```\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
		},
	},
	{
		name: "backtick fence with a backtick in the info string",
		text: "``` a`b\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			"prose \"``` a`b\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
		},
		rejected: []string{
			"inline-code \"```\" unclosed",
			"inline-code \"`\" unclosed",
			"fenced-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
		},
	},
	{
		name: "two backticks are not a fence",
		text: "``\n<!-- undertext fixture marker -->\n``\n",
		want: []string{
			"prose \"``\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n``\\n\"",
		},
		rejected: []string{
			"inline-code \"``\" unclosed",
			"inline-code \"``\" unclosed",
		},
	},
	{
		name: "fence in a block quote",
		text: "> ```\n> <!-- undertext fixture marker -->\n> ```\n",
		want: []string{
			"prose \"> ```\\n> \"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n> ```\\n\"",
		},
		rejected: []string{
			"inline-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
		},
	},
	{
		name: "fence on the line of a list marker",
		text: "- ```\n  <!-- undertext fixture marker -->\n  ```\n",
		want: []string{
			"prose \"- ```\\n  \"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n  ```\\n\"",
		},
		rejected: []string{
			"inline-code \"```\" unclosed",
			"fenced-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
		},
	},
	{
		name: "fence in a list item with a line indented less",
		text: "- item\n  ```\n<!-- undertext fixture marker -->\n  ```\n",
		want: []string{
			"prose \"- item\\n  ```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n  ```\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
		},
	},
	{
		name: "fence in a list item closed by a fence indented less",
		text: "- item\n  ```\n  code\n```\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			"prose \"- item\\n  ```\\n  code\\n```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
		},
	},
	{
		name: "after an ambiguous fence no fence is code",
		text: "- item\n  ```\ncode\n  ```\n\n```\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			"prose \"- item\\n  ```\\ncode\\n  ```\\n\\n```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
		},
	},
	{
		name: "fence in an HTML block",
		text: "<div>\n```\n<!-- undertext fixture marker -->\n```\n</div>\n",
		want: []string{
			`html-tag "<div>" name="div"`,
			"prose \"\\n```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
			`html-tag "</div>" name="div"`,
			`prose "\n"`,
		},
		rejected: []string{
			"fenced-code \"```\" raw-html",
			"inline-code \"```\" raw-html",
			"fenced-code \"```\" raw-html",
			"inline-code \"```\" raw-html",
		},
	},
	{
		name: "fence in a pre block, after a blank line",
		text: "<pre>\n\n```\n<!-- undertext fixture marker -->\n```\n</pre>\n",
		want: []string{
			`html-tag "<pre>" name="pre"`,
			"prose \"\\n\\n```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
			`html-tag "</pre>" name="pre"`,
			`prose "\n"`,
		},
		rejected: []string{
			"fenced-code \"```\" raw-html",
			"inline-code \"```\" raw-html",
			"fenced-code \"```\" raw-html",
			"inline-code \"```\" raw-html",
		},
	},
	{
		name: "fence after a tag that may start an HTML block",
		text: "text\n<span>\n```\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			`prose "text\n"`,
			`html-tag "<span>" name="span"`,
			"prose \"\\n```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" raw-html",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" raw-html",
		},
	},
	{
		name: "fence inside a comment that is not at the start of a line",
		text: "text <!--\n```\n-->\n```\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			`prose "text "`,
			"html-comment \"<!--\\n```\\n-->\"",
			"prose \"\\n```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
		},
	},
	{
		name: "an attribute value does not hold a fence line",
		text: "<a title=\"\n```\n<!-- undertext fixture marker -->\n\">\n```\n",
		want: []string{
			`prose "<a title=\"\n"`,
			"fenced-code \"```\\n<!-- undertext fixture marker -->\\n\\\">\\n```\"",
			`prose "\n"`,
		},
		rejected: []string{
			"html-tag \"<a\" spans-block-start",
		},
	},
	{
		name: "fence line inside a definition label",
		text: "[a\n```\nb]: /url\n",
		want: []string{
			"prose \"[a\\n```\\nb]: /url\\n\"",
		},
		rejected: []string{
			"link-reference-definition \"[\" spans-block-start",
			"link \"[\" unclosed",
			"fenced-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
		},
	},
	{
		name: "unclosed inline code",
		text: "a `b <!-- undertext fixture marker -->\n",
		want: []string{
			"prose \"a `b \"",
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"`\" unclosed",
		},
	},
	{
		name: "inline code closed by a run of another length",
		text: "a `b`` <!-- undertext fixture marker -->\n",
		want: []string{
			"prose \"a `b`` \"",
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"`\" unclosed",
			"inline-code \"``\" unclosed",
		},
	},
	{
		name: "inline code over two lines",
		text: "`a\n<!-- undertext fixture marker -->\nb`\n",
		want: []string{
			"prose \"`a\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\nb`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" unclosed",
			"inline-code \"`\" unclosed",
		},
	},
	{
		name: "escaped backtick",
		text: "\\`<!-- undertext fixture marker -->`\n",
		want: []string{
			"prose \"\\\\`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" unclosed",
		},
	},
	{
		name: "inline code in an HTML block",
		text: "<div>`<!-- undertext fixture marker -->`</div>\n",
		want: []string{
			`html-tag "<div>" name="div"`,
			"prose \"`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\"",
			`html-tag "</div>" name="div"`,
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "inline code on the last line of a script block",
		text: "<script>\nx\n</script> `<!-- undertext fixture marker -->`\n",
		want: []string{
			`html-tag "<script>" name="script"`,
			`prose "\nx\n"`,
			`html-tag "</script>" name="script"`,
			"prose \" `\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "inline code after a comment that starts the line",
		text: "<!-- a --> `<!-- undertext fixture marker -->`\n",
		want: []string{
			`html-comment "<!-- a -->"`,
			"prose \" `\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "inline code after a tag alone on a line before",
		text: "text\n<span>\n`<!-- undertext fixture marker -->`\n",
		want: []string{
			`prose "text\n"`,
			`html-tag "<span>" name="span"`,
			"prose \"\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "inline code in a block quote after a block tag",
		text: "> <div>\n> `<!-- undertext fixture marker -->`\n",
		want: []string{
			`prose "> "`,
			`html-tag "<div>" name="div"`,
			"prose \"\\n> `\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "escaped comment opener is still a comment",
		text: "\\<!-- undertext fixture marker -->\n",
		want: []string{
			`prose "\\"`,
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\n"`,
		},
	},
	{
		name: "tag with no end",
		text: "<a title=\"undertext fixture marker\"\n",
		want: []string{
			`prose "<a title=\"undertext fixture marker\"\n"`,
		},
		rejected: []string{
			"html-tag \"<a\" unclosed",
		},
	},
	{
		name: "tag with an unclosed attribute value",
		text: "<a title=\"undertext fixture marker>\n",
		want: []string{
			`prose "<a title=\"undertext fixture marker>\n"`,
		},
		rejected: []string{
			"html-tag \"<a\" malformed",
		},
	},
	{
		name: "tag with a bad attribute",
		text: "<a =x> <a b=> <a b='c'd> <a b=\"c\"\"d\">\n",
		want: []string{
			`prose "<a =x> <a b=> <a b='c'd> <a b=\"c\"\"d\">\n"`,
		},
		rejected: []string{
			"html-tag \"<a\" malformed",
			"html-tag \"<a\" malformed",
			"html-tag \"<a\" malformed",
			"html-tag \"<a\" malformed",
		},
	},
	{
		name: "tag name that does not start with a letter",
		text: "<1> <-a> < a> <>\n",
		want: []string{
			`prose "<1> <-a> < a> <>\n"`,
		},
	},
	{
		name: "closing tag with an attribute",
		text: "</a title=\"x\"> </a/>\n",
		want: []string{
			`prose "</a title=\"x\"> </a/>\n"`,
		},
		rejected: []string{
			"html-tag \"</a\" malformed",
			"html-tag \"</a\" malformed",
		},
	},
	{
		name: "tag over a blank line",
		text: "<a\n\ntitle=\"x\">\n",
		want: []string{
			`prose "<a\n\ntitle=\"x\">\n"`,
		},
		rejected: []string{
			"html-tag \"<a\" spans-block-start",
		},
	},
	{
		name: "attribute value over a blank line",
		text: "<a title=\"x\n\ny\">\n",
		want: []string{
			`prose "<a title=\"x\n\ny\">\n"`,
		},
		rejected: []string{
			"html-tag \"<a\" spans-block-start",
		},
	},
	{
		name: "attribute value over a line that starts a block",
		text: "<a title=\"x\n<div>\n\">\n",
		want: []string{
			`prose "<a title=\"x\n"`,
			`html-tag "<div>" name="div"`,
			`prose "\n\">\n"`,
		},
		rejected: []string{
			"html-tag \"<a\" spans-block-start",
		},
	},
	{
		name: "autolink is not a tag",
		text: "<https://example.com> <a@example.com>\n",
		want: []string{
			`prose "<https://example.com> <a@example.com>\n"`,
		},
		rejected: []string{
			"html-tag \"<https\" malformed",
			"html-tag \"<a\" malformed",
		},
	},
	{
		name: "processing instruction with no end, inside a line",
		text: "a <?php echo 1;\n",
		want: []string{
			`prose "a <?php echo 1;\n"`,
		},
		rejected: []string{
			"html-comment \"<?\" unclosed",
		},
	},
	{
		name: "declaration with no end, inside a line",
		text: "a <!x y\n",
		want: []string{
			`prose "a <!x y\n"`,
		},
		rejected: []string{
			"html-comment \"<!x\" unclosed",
		},
	},
	{
		name: "brackets with no destination",
		text: "[a] [a][b] [a]: [x] y\n",
		want: []string{
			`prose "[a] [a][b] [a]: [x] y\n"`,
		},
		rejected: []string{
			"link \"[\" no-destination",
			"link \"[\" no-destination",
			"link \"[\" no-destination",
			"link \"[\" no-destination",
			"link \"[\" no-destination",
		},
	},
	{
		name: "link with no closing parenthesis",
		text: "[a](b \"undertext fixture marker\"\n",
		want: []string{
			`prose "[a](b \"undertext fixture marker\"\n"`,
		},
		rejected: []string{
			"link \"[\" unclosed",
		},
	},
	{
		name: "link with text after the title",
		text: "[a](b \"t\" c)\n",
		want: []string{
			`prose "[a](b \"t\" c)\n"`,
		},
		rejected: []string{
			"link \"[\" malformed",
		},
	},
	{
		name: "link with a title and no blank before it",
		text: "[a](<b>\"t\")\n",
		want: []string{
			`prose "[a]("`,
			`html-tag "<b>" name="b"`,
			`prose "\"t\")\n"`,
		},
		rejected: []string{
			"link \"[\" malformed",
		},
	},
	{
		name: "link with a blank in the destination",
		text: "[a](b c)\n",
		want: []string{
			`prose "[a](b c)\n"`,
		},
		rejected: []string{
			"link \"[\" malformed",
		},
	},
	{
		name: "link with an open parenthesis in the destination",
		text: "[a](b(c d)\n",
		want: []string{
			`prose "[a](b(c d)\n"`,
		},
		rejected: []string{
			"link \"[\" malformed",
		},
	},
	{
		name: "link destination over a blank line",
		text: "[a](\n\nb)\n",
		want: []string{
			`prose "[a](\n\nb)\n"`,
		},
		rejected: []string{
			"link \"[\" spans-block-start",
		},
	},
	{
		name: "link title over a blank line",
		text: "[a](b \"x\n\ny\")\n",
		want: []string{
			`prose "[a](b \"x\n\ny\")\n"`,
		},
		rejected: []string{
			"link \"[\" spans-block-start",
		},
	},
	{
		name: "link text over a blank line",
		text: "[a\n\nb](c)\n",
		want: []string{
			`prose "[a\n\nb](c)\n"`,
		},
		rejected: []string{
			"link \"[\" unclosed",
		},
	},
	{
		name: "link around a link",
		text: "[a [b](c) d](e)\n",
		want: []string{
			`prose "[a "`,
			`link "[b](c)" text="b" destination="c"`,
			`  prose "b"`,
			`prose " d](e)\n"`,
		},
		rejected: []string{
			"link \"[\" nested-link",
		},
	},
	{
		name: "escaped bracket",
		text: "\\[a](b) [a\\](b)\n",
		want: []string{
			`prose "\\[a](b) [a\\](b)\n"`,
		},
		rejected: []string{
			"link \"[\" unclosed",
		},
	},
	{
		name: "closing bracket with no opener",
		text: "a](b) ]\n",
		want: []string{
			`prose "a](b) ]\n"`,
		},
	},
	{
		name: "second destination in the same run is not tried",
		text: "[a](b(c[d](e) f\n",
		want: []string{
			`prose "[a](b(c[d](e) f\n"`,
		},
		rejected: []string{
			"link \"[\" malformed",
			"link \"[\" skipped",
		},
	},
	{
		name: "definition with no destination",
		text: "[a]:\n\n[b]: \n",
		want: []string{
			`prose "[a]:\n\n[b]: \n"`,
		},
		rejected: []string{
			"link-reference-definition \"[\" malformed",
			"link \"[\" no-destination",
			"link-reference-definition \"[\" unclosed",
			"link \"[\" no-destination",
		},
	},
	{
		name: "definition with text after the title",
		text: "[a]: /b \"t\" c\n",
		want: []string{
			`prose "[a]: /b \"t\" c\n"`,
		},
		rejected: []string{
			"link-reference-definition \"[\" malformed",
			"link \"[\" no-destination",
		},
	},
	{
		name: "definition with text after the destination",
		text: "[a]: /b c\n",
		want: []string{
			`prose "[a]: /b c\n"`,
		},
		rejected: []string{
			"link-reference-definition \"[\" malformed",
			"link \"[\" no-destination",
		},
	},
	{
		name: "definition with an empty label",
		text: "[ ]: /b\n",
		want: []string{
			`prose "[ ]: /b\n"`,
		},
		rejected: []string{
			"link-reference-definition \"[\" malformed",
			"link \"[\" no-destination",
		},
	},
	{
		name: "definition that does not start the line",
		text: "text [a]: /b\n",
		want: []string{
			`prose "text [a]: /b\n"`,
		},
		rejected: []string{
			"link \"[\" no-destination",
		},
	},
	{
		name: "definition label over a blank line",
		text: "[a\n\nb]: /c\n",
		want: []string{
			`prose "[a\n\nb]: /c\n"`,
		},
		rejected: []string{
			"link-reference-definition \"[\" spans-block-start",
			"link \"[\" unclosed",
		},
	},
}

var endCases = []lexCase{
	{
		name: "unterminated comment",
		text: "a <!-- undertext fixture marker\nmore\n```\ncode\n```\n",
		want: []string{
			`prose "a "`,
			"html-comment \"<!-- undertext fixture marker\\nmore\\n```\\ncode\\n```\\n\" unterminated",
		},
	},
	{
		name: "unterminated comment at the start",
		text: "<!-- undertext fixture marker",
		want: []string{
			`html-comment "<!-- undertext fixture marker" unterminated`,
		},
	},
	{
		name: "comment opener at the very end",
		text: "text <!--",
		want: []string{
			`prose "text "`,
			`html-comment "<!--" unterminated`,
		},
	},
	{
		name: "comment that ends at the end of the text",
		text: "<!-- a -->",
		want: []string{
			`html-comment "<!-- a -->"`,
		},
	},
	{
		name: "comment closed by a short end is still open",
		text: "<!-- a --!> b -> c --",
		want: []string{
			`html-comment "<!-- a --!> b -> c --" unterminated`,
		},
	},
	{
		name: "comment in an HTML block that runs past the block",
		text: "<div><!--\n\ntext\n-->\nundertext fixture marker\n",
		want: []string{
			`html-tag "<div>" name="div"`,
			`html-comment "<!--\n\ntext\n-->\nundertext fixture marker\n" unterminated`,
		},
	},
	{
		name: "comment in a pre block that runs past a line",
		text: "<pre><!--\n</pre>\n-->\nundertext fixture marker\n",
		want: []string{
			`html-tag "<pre>" name="pre"`,
			`html-comment "<!--\n</pre>\n-->\nundertext fixture marker\n" unterminated`,
		},
	},
	{
		name: "declaration with no end at the start of a line",
		text: "<!x undertext fixture marker\n",
		want: []string{
			`html-comment "<!x undertext fixture marker\n" unterminated`,
		},
	},
	{
		name: "processing instruction with no end at the start of a line",
		text: "<?x\nundertext fixture marker\n",
		want: []string{
			`html-comment "<?x\nundertext fixture marker\n" unterminated`,
		},
	},
	{
		name: "CDATA section with no end at the start of a line",
		text: "<![CDATA[ undertext fixture marker ]]\n",
		want: []string{
			`html-comment "<![CDATA[ undertext fixture marker ]]\n" unterminated`,
		},
	},
	{
		name: "unclosed fence at the end of the text",
		text: "text\n```\ncode",
		want: []string{
			"prose \"text\\n```\\ncode\"",
		},
		rejected: []string{
			"fenced-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
		},
	},
	{
		name: "opening fence as the last line",
		text: "text\n```",
		want: []string{
			"prose \"text\\n```\"",
		},
		rejected: []string{
			"fenced-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
		},
	},
	{
		name: "opening fence as the last line, with a line ending",
		text: "text\n~~~\n",
		want: []string{
			`prose "text\n~~~\n"`,
		},
		rejected: []string{
			"fenced-code \"~~~\" unclosed",
		},
	},
	{
		name: "unclosed fence with info string",
		text: "```go\ncode\n",
		want: []string{
			"prose \"```go\\ncode\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
		},
	},
	{
		name: "closed fence then unclosed fence",
		text: "```\na\n```\n```\nb\n",
		want: []string{
			"fenced-code \"```\\na\\n```\"",
			"prose \"\\n```\\nb\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" unclosed",
			"inline-code \"```\" unclosed",
		},
	},
	{
		name: "unclosed inline code at the end",
		text: "a `b",
		want: []string{
			"prose \"a `b\"",
		},
		rejected: []string{
			"inline-code \"`\" unclosed",
		},
	},
	{
		name: "unclosed tag at the end",
		text: "a <b c",
		want: []string{
			`prose "a <b c"`,
		},
		rejected: []string{
			"html-tag \"<b\" unclosed",
		},
	},
	{
		name: "unclosed link at the end",
		text: "[a](b",
		want: []string{
			`prose "[a](b"`,
		},
		rejected: []string{
			"link \"[\" unclosed",
		},
	},
	{
		name: "unclosed definition at the end",
		text: "[a]:",
		want: []string{
			`prose "[a]:"`,
		},
		rejected: []string{
			"link-reference-definition \"[\" unclosed",
			"link \"[\" no-destination",
		},
	},
	{
		name: "lone carriage returns end lines",
		text: "```\rcode\r```\r<!-- undertext fixture marker -->\r",
		want: []string{
			"fenced-code \"```\\rcode\\r```\"",
			`prose "\r"`,
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\r"`,
		},
	},
}

var contractCases = []lexCase{
	{
		name: "only the full end closes a comment",
		text: "<!-->a --> <!---> b -->\n",
		want: []string{
			`html-comment "<!-->a -->"`,
			`prose " "`,
			`html-comment "<!---> b -->"`,
			`prose "\n"`,
		},
	},
	{
		name: "a tag with a vertical tab and a form feed as blanks",
		text: "<a\vb=c\fd>\n",
		want: []string{
			`html-tag "<a\vb=c\fd>" name="a" attribute-name="b" attribute-value="c" attribute-name="d"`,
			`prose "\n"`,
		},
	},
	{
		name: "a tag over two lines in a pre block makes fences unsure",
		text: "<pre>\n<a\nb>\n</pre>\n\n```\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			`html-tag "<pre>" name="pre"`,
			`prose "\n"`,
			`html-tag "<a\nb>" name="a" attribute-name="b"`,
			`prose "\n"`,
			`html-tag "</pre>" name="pre"`,
			"prose \"\\n\\n```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
		},
	},
	{
		name: "a pre tag in a list item makes fences unsure",
		text: "- a\n  <pre>\n\n```\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			`prose "- a\n  "`,
			`html-tag "<pre>" name="pre"`,
			"prose \"\\n\\n```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
		},
	},
	{
		name: "a block tag closes on a blank line and a fence follows",
		text: "<div>\ntext\n</div>\n\n```\ncode\n```\n",
		want: []string{
			`html-tag "<div>" name="div"`,
			`prose "\ntext\n"`,
			`html-tag "</div>" name="div"`,
			`prose "\n\n"`,
			"fenced-code \"```\\ncode\\n```\"",
			`prose "\n"`,
		},
	},
	{
		name: "a raw text block ends on the line of its closing tag",
		text: "<style>\n\n`a`\n</STYLE> x\n`b`\n",
		want: []string{
			`html-tag "<style>" name="style"`,
			"prose \"\\n\\n`a`\\n\"",
			`html-tag "</STYLE>" name="STYLE"`,
			`prose " x\n"`,
			"inline-code \"`b`\"",
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "a raw text block that ends on its first line",
		text: "<pre>a</pre>\n`b`\n",
		want: []string{
			`html-tag "<pre>" name="pre"`,
			`prose "a"`,
			`html-tag "</pre>" name="pre"`,
			`prose "\n"`,
			"inline-code \"`b`\"",
			`prose "\n"`,
		},
	},
	{
		name: "a block tag name must end",
		text: "<dive>x\n`a`\n",
		want: []string{
			`html-tag "<dive>" name="dive"`,
			`prose "x\n"`,
			"inline-code \"`a`\"",
			`prose "\n"`,
		},
	},
	{
		name: "a tag alone on a line after a blank line starts a block",
		text: "\n<span>\n`a`\n\n`b`\n",
		want: []string{
			`prose "\n"`,
			`html-tag "<span>" name="span"`,
			"prose \"\\n`a`\\n\\n\"",
			"inline-code \"`b`\"",
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "a tag with text after it starts no block",
		text: "\n<span> text\n`a`\n",
		want: []string{
			`prose "\n"`,
			`html-tag "<span>" name="span"`,
			`prose " text\n"`,
			"inline-code \"`a`\"",
			`prose "\n"`,
		},
	},
	{
		name: "a comment that starts a line makes the rest of the line raw",
		text: "<!-- a --> `b`\n`c`\n",
		want: []string{
			`html-comment "<!-- a -->"`,
			"prose \" `b`\\n\"",
			"inline-code \"`c`\"",
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "a list marker inside a title",
		text: "[a](b \"x\n- y\")\n",
		want: []string{
			`prose "[a](b \"x\n- y\")\n"`,
		},
		rejected: []string{
			"link \"[\" spans-block-start",
		},
	},
	{
		name: "a fence in a list item after a top-level fence",
		text: "- a\n\n```\nx\n```\n  ```\n  y\n  ```\n",
		want: []string{
			`prose "- a\n\n"`,
			"fenced-code \"```\\nx\\n```\"",
			`prose "\n"`,
			"fenced-code \"  ```\\n  y\\n  ```\"",
			`prose "\n"`,
		},
	},
	{
		name: "an image opener after an exclamation mark",
		text: "!![a](b)\n",
		want: []string{
			`prose "!"`,
			`image "![a](b)" text="a" destination="b"`,
			`  prose "a"`,
			`prose "\n"`,
		},
	},
	{
		name: "an escaped exclamation mark before a link",
		text: "\\![a](b)\n",
		want: []string{
			`prose "\\!"`,
			`link "[a](b)" text="a" destination="b"`,
			`  prose "a"`,
			`prose "\n"`,
		},
	},
	{
		name: "after a quote marker, a title on the next line is not in the definition",
		text: "> [a]: /b\n> 'c'\n",
		want: []string{
			`prose "> "`,
			`link-reference-definition "[a]: /b" label="a" destination="/b"`,
			`prose "\n> 'c'\n"`,
		},
	},
	{
		name: "a definition label with an escaped bracket",
		text: "[a\\]b]: /c\n",
		want: []string{
			`link-reference-definition "[a\\]b]: /c" label="a\\]b" destination="/c"`,
			`prose "\n"`,
		},
	},
	{
		name: "a long closing fence is found past shorter ones",
		text: "`````\n```\n````\n`````\n",
		want: []string{
			"fenced-code \"`````\\n```\\n````\\n`````\"",
			`prose "\n"`,
		},
	},
}

var doubtCases = []lexCase{
	{
		name: "in a list item, a pre block keeps its doubt after a blank line",
		text: "- item\n  <pre>\n  \n  ``<!-- undertext fixture marker -->``\n  </pre>\n",
		want: []string{
			`prose "- item\n  "`,
			`html-tag "<pre>" name="pre"`,
			"prose \"\\n  \\n  ``\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"``\\n  \"",
			`html-tag "</pre>" name="pre"`,
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"``\" ambiguous-block-structure",
			"inline-code \"``\" ambiguous-block-structure",
		},
	},
	{
		name: "in a list item, a script block keeps its doubt after a blank line",
		text: "- item\n  <script>\n  \n  ``<!-- undertext fixture marker -->``\n  </script>\n",
		want: []string{
			`prose "- item\n  "`,
			`html-tag "<script>" name="script"`,
			"prose \"\\n  \\n  ``\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"``\\n  \"",
			`html-tag "</script>" name="script"`,
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"``\" ambiguous-block-structure",
			"inline-code \"``\" ambiguous-block-structure",
		},
	},
	{
		name: "in a list item, a style block keeps its doubt after a blank line",
		text: "- item\n  <style>\n  \n  ``<!-- undertext fixture marker -->``\n  </style>\n",
		want: []string{
			`prose "- item\n  "`,
			`html-tag "<style>" name="style"`,
			"prose \"\\n  \\n  ``\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"``\\n  \"",
			`html-tag "</style>" name="style"`,
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"``\" ambiguous-block-structure",
			"inline-code \"``\" ambiguous-block-structure",
		},
	},
	{
		name: "in a list item, a textarea block keeps its doubt after a blank line",
		text: "- item\n  <textarea>\n  \n  ``<!-- undertext fixture marker -->``\n  </textarea>\n",
		want: []string{
			`prose "- item\n  "`,
			`html-tag "<textarea>" name="textarea"`,
			"prose \"\\n  \\n  ``\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"``\\n  \"",
			`html-tag "</textarea>" name="textarea"`,
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"``\" ambiguous-block-structure",
			"inline-code \"``\" ambiguous-block-structure",
		},
	},
	{
		name: "the doubt of a pre block in a list item outlives its closing tag",
		text: "- item\n  <pre>\n\n  </pre>\n\n`<!-- undertext fixture marker -->`\n\n```\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			`prose "- item\n  "`,
			`html-tag "<pre>" name="pre"`,
			`prose "\n\n  "`,
			`html-tag "</pre>" name="pre"`,
			"prose \"\\n\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\\n```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" ambiguous-block-structure",
			"inline-code \"`\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
		},
	},
	{
		name: "a pre block after a quote marker",
		text: "> <pre>\n\n`<!-- undertext fixture marker -->`\n",
		want: []string{
			`prose "> "`,
			`html-tag "<pre>" name="pre"`,
			"prose \"\\n\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" ambiguous-block-structure",
			"inline-code \"`\" ambiguous-block-structure",
		},
	},
	{
		name: "a pre block after four spaces",
		text: "    <pre>\n\n`<!-- undertext fixture marker -->`\n",
		want: []string{
			`prose "    "`,
			`html-tag "<pre>" name="pre"`,
			"prose \"\\n\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" ambiguous-block-structure",
			"inline-code \"`\" ambiguous-block-structure",
		},
	},
	{
		name: "a pre block where an HTML block may be",
		text: "text\n<span>\n<pre>\n\n`<!-- undertext fixture marker -->`\n",
		want: []string{
			`prose "text\n"`,
			`html-tag "<span>" name="span"`,
			`prose "\n"`,
			`html-tag "<pre>" name="pre"`,
			"prose \"\\n\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" ambiguous-block-structure",
			"inline-code \"`\" ambiguous-block-structure",
		},
	},
	{
		name: "a textarea block is in doubt at the start of a line too",
		text: "<textarea>\n\n`<!-- undertext fixture marker -->`\n</textarea>\n\n`<!-- undertext fixture marker -->`\n",
		want: []string{
			`html-tag "<textarea>" name="textarea"`,
			"prose \"\\n\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
			`html-tag "</textarea>" name="textarea"`,
			"prose \"\\n\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" ambiguous-block-structure",
			"inline-code \"`\" ambiguous-block-structure",
			"inline-code \"`\" ambiguous-block-structure",
			"inline-code \"`\" ambiguous-block-structure",
		},
	},
	{
		name: "a pre tag with a slash starts no block",
		text: "<pre/>\n`code`\n",
		want: []string{
			`html-tag "<pre/>" name="pre"`,
			`prose "\n"`,
			"inline-code \"`code`\"",
			`prose "\n"`,
		},
	},
	{
		name: "a pre tag before a vertical tab",
		text: "<pre\v>\n\n`<!-- undertext fixture marker -->`\n",
		want: []string{
			`html-tag "<pre\v>" name="pre"`,
			"prose \"\\n\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" ambiguous-block-structure",
			"inline-code \"`\" ambiguous-block-structure",
		},
	},
	{
		name: "a block tag before a form feed",
		text: "<div\f>\n```\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			`html-tag "<div\f>" name="div"`,
			"prose \"\\n```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" raw-html",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" raw-html",
		},
	},
	{
		name: "a search tag may start a block",
		text: "<search>x\n`<!-- undertext fixture marker -->`\n\n`code`\n",
		want: []string{
			`html-tag "<search>" name="search"`,
			"prose \"x\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\\n\"",
			"inline-code \"`code`\"",
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "a source tag may start a block",
		text: "<source src=\"a\">x\n```\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			`html-tag "<source src=\"a\">" name="source" attribute-name="src" attribute-value="a"`,
			"prose \"x\\n```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" raw-html",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" raw-html",
		},
	},
	{
		name: "a pre block that is sure ends at its closing tag",
		text: "<pre>\n\n`<!-- undertext fixture marker -->`\n</pre>\n`code`\n",
		want: []string{
			`html-tag "<pre>" name="pre"`,
			"prose \"\\n\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
			`html-tag "</pre>" name="pre"`,
			`prose "\n"`,
			"inline-code \"`code`\"",
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "after an ambiguous fence no inline code is code",
		text: "- item\n  ```\ncode\n  ```\n\n`<!-- undertext fixture marker -->`\n",
		want: []string{
			"prose \"- item\\n  ```\\ncode\\n  ```\\n\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"inline-code \"`\" ambiguous-block-structure",
			"inline-code \"`\" ambiguous-block-structure",
		},
	},
	{
		name: "after a fence where an HTML block may be no inline code is code",
		text: "text\n<span>\n```\n```\n\n`<!-- undertext fixture marker -->`\n",
		want: []string{
			`prose "text\n"`,
			`html-tag "<span>" name="span"`,
			"prose \"\\n```\\n```\\n\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" raw-html",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" raw-html",
			"inline-code \"`\" ambiguous-block-structure",
			"inline-code \"`\" ambiguous-block-structure",
		},
	},
	{
		name: "a comment that starts inside a line and holds a pre line",
		text: "text <!--\n<pre>\n-->\n`<!-- undertext fixture marker -->`\n",
		want: []string{
			`prose "text "`,
			`html-comment "<!--\n<pre>\n-->"`,
			"prose \"\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "a comment that starts inside a line and holds a quoted pre line",
		text: "text <!--\n> <pre>\n-->\n`<!-- undertext fixture marker -->`\n",
		want: []string{
			`prose "text "`,
			`html-comment "<!--\n> <pre>\n-->"`,
			"prose \"\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "a comment in a list item that holds a block tag line",
		text: "- a\n  <!--\n<div>\n-->\n`<!-- undertext fixture marker -->`\n",
		want: []string{
			`prose "- a\n  "`,
			`html-comment "<!--\n<div>\n-->"`,
			"prose \"\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "a comment a renderer ends on its first line",
		text: "<!-->\n```\n-->\n```\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			"html-comment \"<!-->\\n```\\n-->\"",
			"prose \"\\n```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
		},
	},
	{
		name: "a comment a renderer ends on its first line, with one more dash",
		text: "<!--->\n<pre>\n-->\n`<!-- undertext fixture marker -->`\n",
		want: []string{
			`html-comment "<!--->\n<pre>\n-->"`,
			"prose \"\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "a processing instruction a renderer ends on its first line",
		text: "<?>\n```\n?>\n```\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			"html-comment \"<?>\\n```\\n?>\"",
			"prose \"\\n```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
		},
	},
	{
		name: "a declaration with a small letter over a fence line",
		text: "<!x\n```\n>\n```\n<!-- undertext fixture marker -->\n```\n",
		want: []string{
			"html-comment \"<!x\\n```\\n>\"",
			"prose \"\\n```\\n\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"\\n```\\n\"",
		},
		rejected: []string{
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
		},
	},
	{
		name: "a declaration with a capital letter over a fence line",
		text: "<!X\n```\n>\n```\ncode\n```\n",
		want: []string{
			"html-comment \"<!X\\n```\\n>\"",
			`prose "\n"`,
			"fenced-code \"```\\ncode\\n```\"",
			`prose "\n"`,
		},
	},
	{
		name: "where an HTML block may be, the doubt ends at a blank line",
		text: "text\n<span>\n`a`\n\n`b`\n",
		want: []string{
			`prose "text\n"`,
			`html-tag "<span>" name="span"`,
			"prose \"\\n`a`\\n\\n\"",
			"inline-code \"`b`\"",
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "in an HTML block, the doubt ends at a blank line",
		text: "<div>\n`a`\n\n`b`\n",
		want: []string{
			`html-tag "<div>" name="div"`,
			"prose \"\\n`a`\\n\\n\"",
			"inline-code \"`b`\"",
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "after a comment that starts a line, the doubt ends with the line",
		text: "<!-- a --> `b`\n`c`\n",
		want: []string{
			`html-comment "<!-- a -->"`,
			"prose \" `b`\\n\"",
			"inline-code \"`c`\"",
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "a link destination with a comment in it",
		text: "[a](<!-- undertext fixture marker -->) [a](b<!-- c -->)\n",
		want: []string{
			`prose "[a]("`,
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose ") [a](b"`,
			`html-comment "<!-- c -->"`,
			`prose ")\n"`,
		},
		rejected: []string{
			"link \"[\" holds-comment",
			"link \"[\" holds-comment",
		},
	},
	{
		name: "a link title with a comment in a table row",
		text: "| [a](b \"x | <!-- undertext fixture marker -->\") |\n",
		want: []string{
			`prose "| [a](b \"x | "`,
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\") |\n"`,
		},
		rejected: []string{
			"link \"[\" holds-comment",
		},
	},
	{
		name: "a link title with a declaration or an instruction in it",
		text: "[a](b \"<!x>\") [a](b '<?x?>')\n",
		want: []string{
			`prose "[a](b \""`,
			`html-comment "<!x>"`,
			`prose "\") [a](b '"`,
			`html-comment "<?x?>"`,
			`prose "')\n"`,
		},
		rejected: []string{
			"link \"[\" holds-comment",
			"link \"[\" holds-comment",
		},
	},
	{
		name: "a link after a destination with a comment in it",
		text: "[a](b<!-- c --> [d](e)\n",
		want: []string{
			`prose "[a](b"`,
			`html-comment "<!-- c -->"`,
			`prose " "`,
			`link "[d](e)" text="d" destination="e"`,
			`  prose "d"`,
			`prose "\n"`,
		},
		rejected: []string{
			"link \"[\" holds-comment",
		},
	},
	{
		name: "a link after a destination with a control character in it",
		text: "[a](b\x01 [c](d)\n",
		want: []string{
			`prose "[a](b\x01 "`,
			`link "[c](d)" text="c" destination="d"`,
			`  prose "c"`,
			`prose "\n"`,
		},
		rejected: []string{
			"link \"[\" malformed",
		},
	},
	{
		name: "a link title over a heading line",
		text: "[a](b \"x\n# <!-- undertext fixture marker -->\ny\")\n",
		want: []string{
			`prose "[a](b \"x\n# "`,
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\ny\")\n"`,
		},
		rejected: []string{
			"link \"[\" spans-block-start",
		},
	},
	{
		name: "a link title over a quote line",
		text: "[a](b \"x\n> y\")\n",
		want: []string{
			`prose "[a](b \"x\n> y\")\n"`,
		},
		rejected: []string{
			"link \"[\" spans-block-start",
		},
	},
	{
		name: "a link text over a heading line",
		text: "[a\n# b](c \"<!-- undertext fixture marker -->\")\n",
		want: []string{
			`prose "[a\n# b](c \""`,
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\")\n"`,
		},
		rejected: []string{
			"link \"[\" unclosed",
		},
	},
	{
		name: "a link text over a quote line",
		text: "[a\n> b](c)\n",
		want: []string{
			`prose "[a\n> b](c)\n"`,
		},
		rejected: []string{
			"link \"[\" unclosed",
		},
	},
	{
		name: "a link text over a plain line",
		text: "[a\nb](c)\n",
		want: []string{
			`link "[a\nb](c)" text="a\nb" destination="c"`,
			`  prose "a\nb"`,
			`prose "\n"`,
		},
	},
	{
		name: "a link destination on a line that starts a block",
		text: "[a](\n<b>) [a](b\n- \"c\")\n",
		want: []string{
			`prose "[a](\n"`,
			`html-tag "<b>" name="b"`,
			`prose ") [a](b\n- \"c\")\n"`,
		},
		rejected: []string{
			"link \"[\" spans-block-start",
			"link \"[\" spans-block-start",
		},
	},
	{
		name: "a definition with a comment in its title is a definition",
		text: "[a]: /b \"<!-- undertext fixture marker -->\"\n",
		want: []string{
			`link-reference-definition "[a]: /b \"<!-- undertext fixture marker -->\"" label="a" destination="/b" title="<!-- undertext fixture marker -->"`,
			`prose "\n"`,
		},
	},
	{
		name: "in an HTML block a definition with a comment in it is prose",
		text: "<div>\n[a]: /b \"<!-- undertext fixture marker -->\"\n[c]: <!--d-->\n[e<!--f-->]: /g\n[h]: /i \"j\"\n</div>\n",
		want: []string{
			`html-tag "<div>" name="div"`,
			`prose "\n[a]: /b \""`,
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\"\n[c]: "`,
			`html-comment "<!--d-->"`,
			`prose "\n[e"`,
			`html-comment "<!--f-->"`,
			`prose "]: /g\n"`,
			`link-reference-definition "[h]: /i \"j\"" label="h" destination="/i" title="j"`,
			`prose "\n"`,
			`html-tag "</div>" name="div"`,
			`prose "\n"`,
		},
		rejected: []string{
			"link-reference-definition \"[\" holds-comment",
			"link \"[\" no-destination",
			"link-reference-definition \"[\" holds-comment",
			"link \"[\" no-destination",
			"link-reference-definition \"[\" holds-comment",
			"link \"[\" no-destination",
		},
	},
	{
		name: "after a doubt a definition with a comment in it is prose",
		text: "- item\n  ```\ncode\n  ```\n\n[a]: /b \"<!-- undertext fixture marker -->\"\n[c]: /d \"e\"\n",
		want: []string{
			"prose \"- item\\n  ```\\ncode\\n  ```\\n\\n[a]: /b \\\"\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\"\n"`,
			`link-reference-definition "[c]: /d \"e\"" label="c" destination="/d" title="e"`,
			`prose "\n"`,
		},
		rejected: []string{
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"fenced-code \"```\" ambiguous-block-structure",
			"inline-code \"```\" ambiguous-block-structure",
			"link-reference-definition \"[\" holds-comment",
			"link \"[\" no-destination",
		},
	},
	{
		name: "a definition whose destination line starts a block",
		text: "[a]:\n<div>\n`<!-- undertext fixture marker -->`\n",
		want: []string{
			`prose "[a]:\n"`,
			`html-tag "<div>" name="div"`,
			"prose \"\\n`\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"link-reference-definition \"[\" spans-block-start",
			"link \"[\" no-destination",
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "a definition title on a line that starts a block",
		text: "[a]: /b\n- \"c\"\n",
		want: []string{
			`link-reference-definition "[a]: /b" label="a" destination="/b"`,
			`prose "\n- \"c\"\n"`,
		},
	},
	{
		name: "a tag closed on a line of its own",
		text: "<img\nsrc=\"a\"\n>\n",
		want: []string{
			`prose "<img\nsrc=\"a\"\n>\n"`,
		},
		rejected: []string{
			"html-tag \"<img\" spans-block-start",
		},
	},
	{
		name: "a tag with an attribute on a line that starts a block",
		text: "<a\n- b>\n",
		want: []string{
			`prose "<a\n- b>\n"`,
		},
		rejected: []string{
			"html-tag \"<a\" spans-block-start",
		},
	},
	{
		name: "an attribute value over a quoted pre block",
		text: "<a title=\"\n> <pre>\n> `<!-- undertext fixture marker -->`\n\">\n",
		want: []string{
			`prose "<a title=\"\n> "`,
			`html-tag "<pre>" name="pre"`,
			"prose \"\\n> `\"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\\\">\\n\"",
		},
		rejected: []string{
			"html-tag \"<a\" spans-block-start",
			"inline-code \"`\" raw-html",
			"inline-code \"`\" raw-html",
		},
	},
	{
		name: "a definition with an open parenthesis in its destination",
		text: "[x]: /a(b\n",
		want: []string{
			`link-reference-definition "[x]: /a(b" label="x" destination="/a(b"`,
			`prose "\n"`,
		},
	},
	{
		name: "a definition with a closing parenthesis in its destination",
		text: "[x]: /a)b\n",
		want: []string{
			`link-reference-definition "[x]: /a)b" label="x" destination="/a)b"`,
			`prose "\n"`,
		},
	},
	{
		name: "a comment that runs past a pre block in a list item",
		text: "- item\n  <pre>\n\n  <!--\n  </pre>\n\n  -->\n  undertext fixture marker\n",
		want: []string{
			`prose "- item\n  "`,
			`html-tag "<pre>" name="pre"`,
			`prose "\n\n  "`,
			`html-comment "<!--\n  </pre>\n\n  -->\n  undertext fixture marker\n" unterminated`,
		},
	},
	{
		name: "a comment after a pre block in a list item has closed",
		text: "- item\n  <pre>\n  </pre>\n\n<!--\n\n-->\nafter\n",
		want: []string{
			`prose "- item\n  "`,
			`html-tag "<pre>" name="pre"`,
			`prose "\n  "`,
			`html-tag "</pre>" name="pre"`,
			`prose "\n\n"`,
			`html-comment "<!--\n\n-->"`,
			`prose "\nafter\n"`,
		},
	},
	{
		name: "a comment after a pre block in a list item that closes on its line",
		text: "- item\n  <pre>x</pre>\n\n<!--\n\n-->\nafter\n",
		want: []string{
			`prose "- item\n  "`,
			`html-tag "<pre>" name="pre"`,
			`prose "x"`,
			`html-tag "</pre>" name="pre"`,
			`prose "\n\n"`,
			`html-comment "<!--\n\n-->"`,
			`prose "\nafter\n"`,
		},
	},
	{
		name: "a comment that runs past a pre block that an earlier comment holds",
		text: "text <!--\n<pre>\n-->\n<!--\n</pre>\n-->\nundertext fixture marker\n",
		want: []string{
			`prose "text "`,
			`html-comment "<!--\n<pre>\n-->"`,
			`prose "\n"`,
			`html-comment "<!--\n</pre>\n-->\nundertext fixture marker\n" unterminated`,
		},
	},
	{
		name: "after a comment that holds a tag line an HTML block may be open",
		text: "text <!--\n<div>\n--> x\n<!--\n\n-->\nundertext fixture marker\n",
		want: []string{
			`prose "text "`,
			`html-comment "<!--\n<div>\n-->"`,
			`prose " x\n"`,
			`html-comment "<!--\n\n-->\nundertext fixture marker\n" unterminated`,
		},
	},
	{
		name: "in a table, a code span may end at a cell",
		text: "a | b\n--|--\n`c | <!-- undertext fixture marker -->` | `d`\n",
		want: []string{
			"prose \"a | b\\n--|--\\n`c | \"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"` | \"",
			"inline-code \"`d`\"",
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"`\" table-cell",
			"inline-code \"`\" table-cell",
		},
	},
	{
		name: "in the header row of a table, a code span may end at a cell",
		text: "`a | <!-- undertext fixture marker -->` | b\n--|--\n",
		want: []string{
			"prose \"`a | \"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"` | b\\n--|--\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" table-cell",
			"inline-code \"`\" table-cell",
		},
	},
	{
		name: "a table in a block quote",
		text: "> a | b\n> --|--\n> `c | <!-- undertext fixture marker -->`\n",
		want: []string{
			"prose \"> a | b\\n> --|--\\n> `c | \"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
		},
		rejected: []string{
			"inline-code \"`\" table-cell",
			"inline-code \"`\" unclosed",
		},
	},
	{
		name: "after a blank line the table has ended",
		text: "a | b\n--|--\nc | d\n\n`e | f`\n",
		want: []string{
			`prose "a | b\n--|--\nc | d\n\n"`,
			"inline-code \"`e | f`\"",
			`prose "\n"`,
		},
	},
	{
		name: "a code span with a pipe outside a table",
		text: "`a | b` and `c`\n",
		want: []string{
			"inline-code \"`a | b`\"",
			`prose " and "`,
			"inline-code \"`c`\"",
			`prose "\n"`,
		},
	},
	{
		name: "after a thematic break a pipe is in doubt",
		text: "---\n`a | <!-- undertext fixture marker -->`\n`b`\n",
		want: []string{
			"prose \"---\\n`a | \"",
			`html-comment "<!-- undertext fixture marker -->"`,
			"prose \"`\\n\"",
			"inline-code \"`b`\"",
			`prose "\n"`,
		},
		rejected: []string{
			"inline-code \"`\" table-cell",
			"inline-code \"`\" unclosed",
		},
	},
	{
		name: "in a table, a code span inside one cell is code",
		text: "a | b\n--|--\n`c` | `d`\n",
		want: []string{
			`prose "a | b\n--|--\n"`,
			"inline-code \"`c`\"",
			`prose " | "`,
			"inline-code \"`d`\"",
			`prose "\n"`,
		},
	},
	{
		name: "in a table, an attribute value may end at a cell",
		text: "a | b\n--|--\n<i title=\"c | <!-- undertext fixture marker -->\"> | d\n",
		want: []string{
			`prose "a | b\n--|--\n<i title=\"c | "`,
			`html-comment "<!-- undertext fixture marker -->"`,
			`prose "\"> | d\n"`,
		},
		rejected: []string{
			"html-tag \"<i\" holds-comment",
		},
	},
	{
		name: "an attribute value with a declaration in it",
		text: "<i title='<?x?>'> <i title=\"<!x>\">\n",
		want: []string{
			`prose "<i title='"`,
			`html-comment "<?x?>"`,
			`prose "'> <i title=\""`,
			`html-comment "<!x>"`,
			`prose "\">\n"`,
		},
		rejected: []string{
			"html-tag \"<i\" holds-comment",
			"html-tag \"<i\" holds-comment",
		},
	},
}
