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

var accountIDRegex = regexp.MustCompile(`^[A-Za-z0-9:_-]+$`)

// JiraMarkdownTranslator is a jira markdown translator.
type JiraMarkdownTranslator struct {
	*MarkdownTranslator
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
	}
}

// Open implements TagOpener interface.
func (tr *JiraMarkdownTranslator) Open(n Connector, d int) string {
	if m := userMention(n); m != "" {
		return " " + m
	}
	return tr.MarkdownTranslator.Open(n, d)
}

// Close implements TagCloser interface.
func (tr *JiraMarkdownTranslator) Close(n Connector) string {
	return tr.MarkdownTranslator.Close(n)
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

// userMention returns a mention in the Jira wiki markup, or an empty string if
// the node doesn't mention a user, eg: @here and @all.
func userMention(n Connector) string {
	if n.GetType() != InlineNodeMention {
		return ""
	}
	attrs, ok := n.GetAttributes().(map[string]any)
	if !ok || attrs["userType"] == "SPECIAL" {
		return ""
	}
	id, _ := attrs["id"].(string)
	if !accountIDRegex.MatchString(id) {
		return ""
	}
	return fmt.Sprintf("[~accountid:%s]", id)
}
