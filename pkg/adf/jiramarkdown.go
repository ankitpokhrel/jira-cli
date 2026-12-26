package adf

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	bgColorInfo    = "#deebff"
	bgColorNote    = "#eae6ff"
	bgColorError   = "#ffebe6"
	bgColorSuccess = "#e3fcef"
	bgColorWarning = "#fffae6"

	panelTypeInfo    = "info"
	panelTypeNote    = "note"
	panelTypeError   = "error"
	panelTypeSuccess = "success"
	panelTypeWarning = "warning"
)

var (
	// Matches what has to be looked at to escape angle brackets, in this order:
	// a URL in angle brackets, a bracket that starts an HTML tag or follows a
	// backslash, an escaped backtick, a URL, and backticks.
	tokenRegex = regexp.MustCompile("(?i)" + strings.Join([]string{
		`<(?:(?:https?|ftp|file)://|mailto:)[^\s<>'"]+>`,
		`\\*<(?:[a-z0-9/!]|$)|\\+[<>]`,
		"\\\\[\\\\`]",
		"(?:https?|ftp|mailto)://[a-z0-9][^\\s<`]*",
		"`+",
	}, "|"))

	quoteRegex = regexp.MustCompile(`(?m)^(\s*)>`)

	urlEscaper = strings.NewReplacer("://", `\://`, "*", `\*`, "_", `\_`, "~", `\~`)
)

// JiraMarkdownTranslator is a jira markdown translator.
type JiraMarkdownTranslator struct {
	*MarkdownTranslator
	open map[NodeType]bool // nodes and marks that are not closed yet
}

// NewJiraMarkdownTranslator constructs jira markdown translator.
func NewJiraMarkdownTranslator() *JiraMarkdownTranslator {
	openHooks := nodeTypeHook{
		NodePanel: nodePanelOpenHook,
	}

	closeHooks := nodeTypeHook{
		NodePanel: nodePanelCloseHook,
	}

	return &JiraMarkdownTranslator{
		MarkdownTranslator: NewMarkdownTranslator(
			WithMarkdownOpenHooks(openHooks),
			WithMarkdownCloseHooks(closeHooks),
		),
		open: make(map[NodeType]bool),
	}
}

// Open implements TagOpener interface.
func (tr *JiraMarkdownTranslator) Open(n Connector, d int) string {
	tr.open[n.GetType()] = true
	return codeBlockFence(n) + tr.MarkdownTranslator.Open(n, d)
}

// Close implements TagCloser interface.
func (tr *JiraMarkdownTranslator) Close(n Connector) string {
	tr.open[n.GetType()] = false
	tag := tr.MarkdownTranslator.Close(n)
	if f := codeBlockFence(n); f != "" {
		return strings.TrimSuffix(tag, "\n") + f + "\n"
	}
	return tag
}

// Text implements TextTranslator interface.
//
// The output is edited by the user and sent back to Jira as the new
// description, so characters can't be replaced for display here.
func (tr *JiraMarkdownTranslator) Text(s string) string {
	if tr.open[NodeCodeBlock] {
		return s
	}
	s = strings.TrimSpace(s)
	if tr.open[MarkCode] {
		return fenceCode(s)
	}
	return escapeAngleBrackets(s, tr.open[MarkLink])
}

// fenceCode adds the backticks that inline code needs, on top of the ones
// written for the mark, when the code has backticks itself.
func fenceCode(s string) string {
	var fence string
	for strings.Contains(s, fence+"`") {
		fence += "`"
	}
	if fence == "" {
		return s
	}
	return fence + " " + s + " " + fence
}

// escapeAngleBrackets escapes angle brackets that markdown reads as an HTML tag,
// which is dropped when converting to Jira markup, or as a blockquote. A URL in
// angle brackets is a valid markdown link unless it is already inside a link.
func escapeAngleBrackets(s string, inLink bool) string {
	var out strings.Builder

	for loc := tokenRegex.FindStringIndex(s); loc != nil; loc = tokenRegex.FindStringIndex(s) {
		out.WriteString(s[:loc[0]])

		token, rest := s[loc[0]:loc[1]], s[loc[1]:]
		slashes := len(token) - len(strings.TrimLeft(token, `\`))
		isBracket := strings.IndexAny(token, "<>") == slashes
		isAutolink := slashes == 0 && isBracket && strings.HasSuffix(token, ">")

		switch {
		case token[0] == '`':
			if code, after, ok := strings.Cut(rest, token); ok {
				// Escapes have no effect in a code span.
				out.WriteString(token + code + token)
				rest = after
			} else {
				// Don't let it start a code span with the text that follows.
				out.WriteString("\\`")
				rest = token[1:] + rest
			}
		case isBracket && (inLink || !isAutolink):
			out.WriteString(strings.Repeat(`\`, 2*slashes+1) + token[slashes:slashes+1])
			rest = token[slashes+1:] + rest
		case isBracket || slashes > 0:
			out.WriteString(token)
		default:
			url := strings.TrimRight(token, `\`)
			if !inLink && (strings.HasPrefix(rest, "<") || strings.HasPrefix(rest, "`")) {
				// Markdown links a bare URL up to the bracket, including the
				// backslash that escapes it.
				out.WriteString(urlEscaper.Replace(url))
			} else {
				out.WriteString(url)
			}
			rest = token[len(url):] + rest
		}
		s = rest
	}
	out.WriteString(s)

	return quoteRegex.ReplaceAllString(out.String(), `$1\>`)
}

func nodePanelOpenHook(n Connector) string {
	attrs := n.GetAttributes()

	var tag strings.Builder

	tag.WriteString("\n{panel")
	if attrs != nil {
		a := attrs.(map[string]any)
		if len(a) > 0 {
			tag.WriteString(":")
		}
		for k, v := range a {
			if k == "panelType" {
				switch v {
				case panelTypeInfo:
					fmt.Fprintf(&tag, "bgColor=%s", bgColorInfo)
				case panelTypeNote:
					fmt.Fprintf(&tag, "bgColor=%s", bgColorNote)
				case panelTypeError:
					fmt.Fprintf(&tag, "bgColor=%s", bgColorError)
				case panelTypeSuccess:
					fmt.Fprintf(&tag, "bgColor=%s", bgColorSuccess)
				case panelTypeWarning:
					fmt.Fprintf(&tag, "bgColor=%s", bgColorWarning)
				}
			} else {
				fmt.Fprintf(&tag, "|%s=%s", k, v)
			}
		}
	}
	tag.WriteString("}\n")

	return tag.String()
}

func nodePanelCloseHook(Connector) string {
	return "{panel}\n"
}

// codeBlockFence returns the backticks to add to the fence of a code block
// so that a fence in the code doesn't close it.
func codeBlockFence(n Connector) string {
	node, ok := n.(*Node)
	if !ok || node.NodeType != NodeCodeBlock {
		return ""
	}
	var code strings.Builder
	for _, c := range node.Content {
		code.WriteString(c.Text)
	}
	var fence string
	for strings.Contains(code.String(), "```"+fence) {
		fence += "`"
	}
	return fence
}
