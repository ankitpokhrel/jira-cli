package adf

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ankitpokhrel/jira-cli/pkg/md"
)

func TestADF(t *testing.T) {
	data, err := os.ReadFile("./testdata/md.json")
	assert.NoError(t, err)

	var adf ADF
	err = json.Unmarshal(data, &adf)
	assert.NoError(t, err)

	tr := NewTranslator(&adf, NewMarkdownTranslator())

	expected := "# H1\n## H2\n1. Some text\n\n2. Some more text\n\n\n\n> Blockquote text\n\n\nInline Node 📍 https://antiklabs.atlassian.net/wiki/spaces/ANK/pages/124234/hello-world \n\nImplement epic browser\n\n---\nPanel paragraph\n\n---\n @Person A \n\n---\n **Strong** Paragraph 1\n\nParagraph 2\n\n---\n **Bold Text** \n\n _Italic Text_ \n\nPrefix: Underlined Text\n\n `Prefix: Inline Code Block` \n\n -Prefix: Strikethrough text- \n\n [Link](https://ankit.pl) \n\n- Prefix: Unordered list item 1\n\t- Next\n\t\t- Another\n\t\t\t- New level\n- Unordered list item 2\n- Unordered list item 3\n1. Ordered list item 1\n2. Ordered list item 2\n3. Ordered list item 3\n\t1. nested\n\t\t1. second level\n\t\t\t1. third level\n\t\t\t\t1. fourth level\n\n **Table Header 1**  |  **Table Header 2**  |  **Table Header 3** \n--- | --- | ---\nTable row 1 column 1 | Table row 1 column 2 | Table row 1 column 3\nTable row 2 column 1 | Table row 2 column 2 | Table row 2 column 3\n```go\npackage main\n\nimport (\n\t\"fmt\"\n)\n\nfunc main() {\n\tfmt.Println(\"Hello, World!\")\n}\n```\n\n **Table Header 1**  |  **Table Header 2**  |  **Table Header 3**  |  **Table Header 4**  |  **Table Header 5** \n--- | --- | --- | --- | ---\nTable row 1 column 1 | Table row 2 column 1 | Table row 3 column 1 | Table row 4 column 1 | Table row 5 column 1\nTable row 1 column 2 | Table row 2 column 2 | Table row 3 column 2 | Table row 4 column 2 | Table row 5 column 2\nTable row 1 column 2 | Table row 2 column 3 | Table row 3 column 3 | Table row 4 column 3 | Table row 5 column 3\n"
	assert.Equal(t, expected, tr.Translate())
}

func TestADFReplaceAll(t *testing.T) {
	data, err := os.ReadFile("./testdata/md.json")
	assert.NoError(t, err)

	var adf ADF
	err = json.Unmarshal(data, &adf)
	assert.NoError(t, err)

	adf.ReplaceAll("Prefix:", "Replaced:")

	dump, err := json.Marshal(adf)
	assert.NoError(t, err)

	assert.False(t, strings.Contains(string(dump), "Prefix:"))
	assert.True(t, strings.Contains(string(dump), "Replaced:"))
}

// The description is translated to markdown for the editor and is
// converted to Jira wiki markup when the issue is updated.
func TestJiraMarkdownTranslatorKeepsText(t *testing.T) {
	text := func(s string, marks ...MarkNode) *Node {
		return &Node{NodeType: ChildNodeText, NodeValue: NodeValue{Text: s, Marks: marks}}
	}
	paragraph := func(nodes ...*Node) *Node {
		return &Node{NodeType: NodeParagraph, Content: nodes}
	}
	codeBlock := func(attrs any, s string) *Node {
		return &Node{NodeType: NodeCodeBlock, Attributes: attrs, Content: []*Node{text(s)}}
	}

	cases := []struct {
		name   string
		nodes  []*Node
		editor string
		saved  string
	}{
		{
			name:   "generic type",
			nodes:  []*Node{paragraph(text("Returns List<String> now"))},
			editor: "Returns List\\<String> now",
			saved:  "Returns List<String> now",
		},
		{
			name:   "namespaced type",
			nodes:  []*Node{paragraph(text("Use vector<std::string> here"))},
			editor: "Use vector\\<std::string> here",
			saved:  "Use vector<std::string> here",
		},
		{
			name:   "html tag",
			nodes:  []*Node{paragraph(text("<div>x</div>"))},
			editor: "\\<div>x\\</div>",
			saved:  "<div>x</div>",
		},
		{
			name:   "tag split between nodes",
			nodes:  []*Node{paragraph(text("List<"), text("String", MarkNode{MarkType: "underline"}), text(">"))},
			editor: "List\\<String\\>",
			saved:  "List<String>",
		},
		{
			name:   "placeholder after a backslash",
			nodes:  []*Node{paragraph(text(`C:\Users\<user>`))},
			editor: `C:\Users\\\<user>`,
			saved:  `C:\Users\<user>`,
		},
		{
			name:   "brackets after a backslash",
			nodes:  []*Node{paragraph(text(`grep "\<word\>"`))},
			editor: `grep "\\\<word\\\>"`,
			saved:  `grep "\<word\>"`,
		},
		{
			name:   "comparison",
			nodes:  []*Node{paragraph(text("a < b and c > d"))},
			editor: "a < b and c > d",
			saved:  "a < b and c > d",
		},
		{
			name:   "leading greater than sign",
			nodes:  []*Node{paragraph(text("> 5 users"))},
			editor: "\\> 5 users",
			saved:  "> 5 users",
		},
		{
			name:   "autolink",
			nodes:  []*Node{paragraph(text("See <https://example.com/a> first"))},
			editor: "See <https://example.com/a> first",
			saved:  "See [https://example.com/a|https://example.com/a] first",
		},
		{
			name: "url inside a link",
			nodes: []*Node{paragraph(text("<https://example.com/a>", MarkNode{
				MarkType:   MarkLink,
				Attributes: map[string]any{"href": "https://example.com/a"},
			}))},
			editor: "[\\<https://example.com/a>](https://example.com/a)",
			saved:  "[<https://example.com/a>|https://example.com/a]",
		},
		{
			name:   "inline code",
			nodes:  []*Node{paragraph(text("List<String>", MarkNode{MarkType: MarkCode}), text("or List<T>"))},
			editor: "`List<String>` or List\\<T>",
			saved:  "{{List<String>}} or List<T>",
		},
		{
			name:   "url with a placeholder",
			nodes:  []*Node{paragraph(text("GET https://example.com/users/<id>/posts now"))},
			editor: `GET https\://example.com/users/\<id>/posts now`,
			saved:  "GET https://example.com/users/<id>/posts now",
		},
		{
			name:   "url with a placeholder in the query",
			nodes:  []*Node{paragraph(text("https://example.com/*/find?q=<term>"))},
			editor: `https\://example.com/\*/find?q=\<term>`,
			saved:  `https://example.com/\*/find?q=<term>`,
		},
		{
			name:   "url without a placeholder",
			nodes:  []*Node{paragraph(text("See https://example.com/a_b for List<T>"))},
			editor: `See https://example.com/a_b for List\<T>`,
			saved:  `See [https://example.com/a\_b|https://example.com/a_b] for List<T>`,
		},
		{
			name:   "literal backticks",
			nodes:  []*Node{paragraph(text("Returns `List<String>` or List<T>"))},
			editor: "Returns `List<String>` or List\\<T>",
			saved:  "Returns {{List<String>}} or List<T>",
		},
		{
			name:   "url in literal backticks",
			nodes:  []*Node{paragraph(text("Run `curl https://example.com/<id>` first"))},
			editor: "Run `curl https://example.com/<id>` first",
			saved:  "Run {{curl https://example.com/<id>}} first",
		},
		{
			name:   "unpaired backtick",
			nodes:  []*Node{paragraph(text("a ` b List<T>"), text("Set<T>", MarkNode{MarkType: MarkCode}))},
			editor: "a \\` b List\\<T> `Set<T>`",
			saved:  "a ` b List<T> {{Set<T>}}",
		},
		{
			name:   "inline code with a backtick",
			nodes:  []*Node{paragraph(text("a`b<T>", MarkNode{MarkType: MarkCode}))},
			editor: "`` a`b<T> ``",
			saved:  "{{a`b<T>}}",
		},
		{
			name:   "code block",
			nodes:  []*Node{codeBlock(map[string]any{"language": "java"}, "    List<String> a;\n    b->c();"), paragraph(text("Not List<T>"))},
			editor: "```java\n    List<String> a;\n    b->c();\n```\nNot List\\<T>",
			saved:  "{code:language=java}\n    List<String> a;\n    b->c();\n{code}\n\nNot List<T>",
		},
		{
			name:   "code block without attributes",
			nodes:  []*Node{codeBlock(nil, "\t<a>\n</a>")},
			editor: "```\n\t<a>\n</a>\n```",
			saved:  "{code}\n\t<a>\n</a>\n{code}",
		},
		{
			name:   "code block with a fence in the code",
			nodes:  []*Node{codeBlock(nil, "# doc\n```go\nvar a List<T>\n```\nend <b>")},
			editor: "````\n# doc\n```go\nvar a List<T>\n```\nend <b>\n````",
			saved:  "{code}\n# doc\n```go\nvar a List<T>\n```\nend <b>\n{code}",
		},
		{
			name:   "empty text",
			nodes:  []*Node{paragraph(text(""))},
			editor: "",
			saved:  "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := NewTranslator(&ADF{Content: tc.nodes}, NewJiraMarkdownTranslator()).Translate()

			assert.Equal(t, tc.editor, strings.TrimSpace(body))
			assert.Equal(t, tc.saved, strings.TrimSpace(md.ToJiraMD(body)))
		})
	}
}

func TestMarkdownTranslatorReplacesAngleBrackets(t *testing.T) {
	doc := &ADF{Content: []*Node{
		{NodeType: NodeParagraph, Content: []*Node{
			{NodeType: ChildNodeText, NodeValue: NodeValue{Text: "List<String>"}},
		}},
	}}

	assert.Equal(t, "List❬String❭\n\n", NewTranslator(doc, NewMarkdownTranslator()).Translate())
}
