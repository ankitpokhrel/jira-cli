package adf

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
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

func TestJiraMarkdownMention(t *testing.T) {
	cases := []struct {
		name     string
		attrs    string
		expected string
	}{
		{"user", `{"id": "557058:f58131cb-b67d", "text": "@Person A"}`, "Ask [~accountid:557058:f58131cb-b67d] first\n\n"},
		{"app", `{"id": "5b10ac8d", "text": "@Bot", "userType": "APP"}`, "Ask [~accountid:5b10ac8d] first\n\n"},
		{"everyone", `{"id": "all", "text": "@all", "userType": "SPECIAL"}`, "Ask @@all first\n\n"},
		{"not an account id", `{"id": "ari:cloud:identity::team/1", "text": "@Team"}`, "Ask @@Team first\n\n"},
		{"no id", `{"text": "@Person A"}`, "Ask @@Person A first\n\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var doc ADF

			err := json.Unmarshal([]byte(`{"version": 1, "type": "doc", "content": [{"type": "paragraph", "content": [
				{"type": "text", "text": "Ask "},
				{"type": "mention", "attrs": `+tc.attrs+`},
				{"type": "text", "text": " first"}
			]}]}`), &doc)
			assert.NoError(t, err)

			assert.Equal(t, tc.expected, NewTranslator(&doc, NewJiraMarkdownTranslator()).Translate())
		})
	}
}
