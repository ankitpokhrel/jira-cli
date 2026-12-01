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
		// The renderer forgets that it wrote plain text before the first
		// markup node, so it can omit the separator after a paragraph.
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
