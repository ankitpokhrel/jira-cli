package md

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestToJiraMD(t *testing.T) {
	jfm := `# H1
Some _Markdown_ text.

## H2
Foobar.

### H3
Fuga

> quote

- - - -

**strong text**
~~strikethrough text~~
[Example Domain](http://www.example.com/)
![](https://path.to/image.jpg)

* list1
* list2
* list3

Paragraph

1. number1
2. number2
3. number3

|a  |b  |c  |
|---|---|---|
|1  |2  |3  |
|4  |5  |6  |

{panel:title=My Title}
**Subtitle**

Some text with a title
{panel}

` + "```go" + `
package main

import "fmt"

func main() {
    fmt.Println("hello world")
}` + "```"

	expected := `h1. H1
Some _Markdown_ text.

h2. H2
Foobar.

h3. H3
Fuga

{quote}
quote

{quote}


----
*strong text*
-strikethrough text-
[Example Domain|http://www.example.com/]
!https://path.to/image.jpg!

* list1
* list2
* list3

Paragraph

# number1
# number2
# number3

||a||b||c||
|1|2|3|
|4|5|6|

{panel:title=My Title}
*Subtitle*

Some text with a title
{panel}

` + "```go" + `
package main

import "fmt"

func main\(\) {
    fmt.Println\("hello world"\)
}` + "```\n\n"

	assert.Equal(t, expected, ToJiraMD(jfm))
}

func TestToJiraMDMentions(t *testing.T) {
	const accountID = "[~accountid:557058:f58131cb-b67d-43c7-b30d-6b58d40bd077]"

	cases := []struct {
		name     string
		input    string
		expected string
	}{
		{"username", "Ping [~ankit] for this", "Ping [~ankit] for this"},
		{"username with special characters", "[~john_doe.x-y@example.com]", "[~john_doe.x-y@example.com]"},
		{"non-ascii username", "[~jörg]", "[~jörg]"},
		{"username with a combining mark", "[~jo\u0308rg]", "[~jo\u0308rg]"},
		{"username with an apostrophe", "[~o'brien]", "[~o'brien]"},
		{"text without spaces", "请[~ankit]看一下", "请[~ankit]看一下"},
		{"account id", "Ping " + accountID, "Ping " + accountID},
		{"text around is still escaped", "a_b [~john_doe] c-d", "a\\_b [~john_doe] c\\-d"},
		{"next to each other", "[~ankit][~john]", "[~ankit][~john]"},
		{"more than ten", strings.Repeat("[~a] ", 11) + "[~b]", strings.Repeat("[~a] ", 11) + "[~b]"},
		{"strong", "**[~ankit]**", "*[~ankit]*\n\n"},
		{"after emphasis", "*FYI*[~ankit]", "_FYI_[~ankit]\n\n"},
		{"before emphasis", "[~ankit]*FYI*", "[~ankit]_FYI_\n\n"},
		{"in emphasis", "_[~ankit]_", "_[~ankit]_\n\n"},
		{"after an exclamation mark", "Thanks![~ankit]", "Thanks\\![~ankit]"},
		{"followed by a colon", "[~ankit]: done", "[~ankit]: done"},
		{"followed by parentheses", "[~ankit] (on leave)", "[~ankit] \\(on leave\\)"},
		{"heading", "# [~ankit]", "h1. [~ankit]\n"},
		{"list", "* [~ankit]\n* [~john]", "* [~ankit]\n* [~john]\n\n"},
		{"table", "|a|b|\n|---|---|\n|[~ankit]|x|", "||a||b||\n|[~ankit]|x|\n\n"},

		{"escaped", `\[~ankit]`, `\[\~ankit\]`},
		{"after an escaped backslash", `\\[~ankit]`, `\\[\~ankit\]`},
		{"inline code", "`[~ankit]`", "{{\\[\\~ankit\\]}}\n\n"},
		{"inline code in jira markup", "{{[~ankit]}} [~john]", "{{\\[\\~ankit\\]}} [~john]"},
		{"code block", "```\n[~ankit]\n```", "{code}\n[~ankit]\n{code}\n\n"},
		{"link text", "[~ankit](https://example.com)", "[\\~ankit|https://example.com]\n\n"},
		{"inside a link", "[see [~ankit]](https://example.com)", "[see \\[\\~ankit\\]|https://example.com]\n\n"},
		{"link destination", "[a](https://example.com/[~ankit])", "[a|https://example.com/[~ankit]]\n\n"},
		{"after a word", "df[~mask]", "df\\[\\~mask\\]"},
		{"in a url", "https://example.com/[~ankit]", "[https://example.com/\\[\\~ankit\\]|https://example.com/[~ankit]]\n\n"},
		{"with a space", "[~John Doe]", "\\[\\~John Doe\\]"},
		{"no username", "[~]", "\\[\\~\\]"},
		{"other text in brackets", "[TICKET] [^file.txt]", "\\[TICKET\\] \\[\\^file.txt\\]"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, ToJiraMD(tc.input))
		})
	}
}
