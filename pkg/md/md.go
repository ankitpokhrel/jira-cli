package md

import (
	"strings"

	cf "github.com/kentaro-m/blackfriday-confluence"
	bf "github.com/russross/blackfriday/v2"

	"github.com/ankitpokhrel/jira-cli/pkg/md/jirawiki"
)

// ToJiraMD translates CommonMark to Jira flavored markdown.
func ToJiraMD(md string) string {
	if md == "" {
		return md
	}

	renderer := &cf.Renderer{Flags: cf.IgnoreMacroEscaping}
	r := bf.New(bf.WithRenderer(renderer), bf.WithExtensions(bf.CommonExtensions))

	var rendered strings.Builder
	var paragraphStart int
	r.Parse([]byte(md)).Walk(func(node *bf.Node, entering bool) bf.WalkStatus {
		before := rendered.Len()
		if node.Type == bf.Paragraph && entering {
			paragraphStart = before
		}
		status := renderer.RenderNode(&rendered, node, entering)
		// blackfriday-confluence's cr() only writes a newline after out()
		// has written markup. Plain text through esc() doesn't count, so
		// the first block can run into the paragraph before it. Remove
		// this workaround when the renderer is fixed upstream.
		// See https://github.com/ankitpokhrel/jira-cli/issues/1040.
		if node.Type == bf.Paragraph && !entering && node.Next != nil &&
			node.Parent.Type != bf.Item && before > paragraphStart && rendered.Len() == before {
			rendered.WriteString("\n\n")
		}
		return status
	})
	return rendered.String()
}

// FromJiraMD translates Jira flavored markdown to CommonMark.
func FromJiraMD(jfm string) string {
	return jirawiki.Parse(jfm)
}
