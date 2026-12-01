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

func TestToJiraMDSeparatesParagraphFromFollowingBlock(t *testing.T) {
	tests := []struct {
		name     string
		markdown string
		prefix   string
	}{
		{"list", "Intro.\n\n- a\n- b", "Intro.\n\n* a\n* b"},
		{"heading", "Intro.\n\n## H\n\ntext", "Intro.\n\nh2. H\ntext"},
		{"horizontal rule", "Intro.\n\n***", "Intro.\n\n----"},
		{"second paragraph", "P1\n\nP2\n\n- a", "P1\n\nP2\n\n* a"},
		{"quote", "Intro.\n\n> quote", "Intro.\n\n{quote}\nquote"},
		{"code", "Intro.\n\n```go\nx\n```", "Intro.\n\n{code:language=go}"},
		{"table", "Intro.\n\n| a | b |\n|---|---|\n| 1 | 2 |", "Intro.\n\n||a||b||"},
		{"existing inline formatting", "Intro **bold**\n\n- a", "Intro *bold*\n\n* a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ToJiraMD(tt.markdown)
			assert.True(t, strings.HasPrefix(got, tt.prefix), "%q", got)
		})
	}
}
