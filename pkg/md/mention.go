package md

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	bf "github.com/russross/blackfriday/v2"
)

var (
	// Matches a user mention in Jira wiki markup, eg: [~username] or [~accountid:5b10ac8d],
	// along with the characters around it that decide if it really is one. Inline code in
	// Jira wiki markup, eg: {{code}}, is matched as a whole so that it can be skipped.
	mentionRegex = regexp.MustCompile(
		`\{\{.*?\}\}|([A-Za-z0-9\\]?)(\[~[\p{L}\p{N}_][\p{L}\p{M}\p{N}_.@+:'$&-]*\])(\(?)`,
	)

	// Tokens start and end with a punctuation, as mentions do, since markdown looks at
	// the characters next to an emphasis.
	mentionTokenRegex = regexp.MustCompile(`%\x{E000}(\d+)\x{E001}%`)
)

// mentions holds user mentions that are swapped with tokens during the conversion.
//
// Markdown has no syntax for mentions, so they would be escaped or read as a link otherwise.
type mentions []string

// hide replaces mentions with tokens that have no meaning in markdown.
func (m *mentions) hide(s string) string {
	return mentionRegex.ReplaceAllStringFunc(s, func(match string) string {
		g := mentionRegex.FindStringSubmatch(match)
		before, mention, paren := g[1], g[2], g[3]

		// Skip escaped brackets, brackets that follow a word, eg: df[~mask], and the text of a link.
		if mention == "" || before != "" || paren != "" {
			return match
		}
		*m = append(*m, mention)

		return fmt.Sprintf("%%\uE000%d\uE001%%", len(*m)-1)
	})
}

// restore puts mentions back in place of the tokens.
func (m *mentions) restore(s string) string {
	return mentionTokenRegex.ReplaceAllStringFunc(s, func(token string) string {
		i, err := strconv.Atoi(strings.Trim(token, "%\uE000\uE001"))
		if err != nil || i >= len(*m) {
			return token
		}
		return (*m)[i]
	})
}

// restoreLiterals puts the original text back in code and links, where it is not a mention.
func (m *mentions) restoreLiterals(doc *bf.Node) {
	if len(*m) == 0 {
		return
	}

	var links int

	doc.Walk(func(n *bf.Node, entering bool) bf.WalkStatus {
		if n.Type == bf.Link || n.Type == bf.Image {
			if entering {
				links++
				n.Destination = []byte(m.restore(string(n.Destination)))
			} else {
				links--
			}
		}
		if n.Type == bf.Code || n.Type == bf.CodeBlock || links > 0 {
			n.Literal = []byte(m.restore(string(n.Literal)))
			n.Info = []byte(m.restore(string(n.Info)))
		}
		return bf.GoToNext
	})
}
