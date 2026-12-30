package view

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/ankitpokhrel/jira-cli/api"
	"github.com/ankitpokhrel/jira-cli/pkg/jira"
	"github.com/ankitpokhrel/jira-cli/pkg/jira/filter/issue"
	"github.com/ankitpokhrel/jira-cli/pkg/tui"
)

// DisplayFormat is a issue display type.
type DisplayFormat struct {
	Plain        bool
	Delimiter    string
	CSV          bool
	NoHeaders    bool
	NoTruncate   bool
	Columns      []string
	CustomFields []jira.IssueTypeField // Configured custom fields that can be used as columns.
	FixedColumns uint
	Comments     uint
	TableStyle   tui.TableStyle
	Timezone     string
}

// IssueList is a list view for issues.
type IssueList struct {
	Project    string
	Server     string
	Data       []*jira.Issue
	Display    DisplayFormat
	Refresh    tui.RefreshFunc
	FooterText string
}

// Render renders the view.
func (l *IssueList) Render() error {
	// Prioritize CSV format when explicitly requested
	if l.Display.CSV {
		w := os.Stdout
		return l.renderCSV(w)
	}

	if l.Display.Plain || tui.IsDumbTerminal() || tui.IsNotTTY() {
		// custom delimiter is used only in plain mode, otherwise \t is used
		delimeter := "\t"
		if l.Display.Plain {
			delimeter = l.Display.Delimiter
		}
		w := tabwriter.NewWriter(os.Stdout, 0, tabWidth, 1, '\t', 0)
		return l.renderPlain(w, delimeter)
	}

	renderer, err := MDRenderer()
	if err != nil {
		return err
	}

	data := l.data()
	if l.FooterText == "" {
		l.FooterText = fmt.Sprintf("Showing %d results for project %q", len(data)-1, l.Project)
	}

	view := tui.NewTable(
		tui.WithTableStyle(l.Display.TableStyle),
		tui.WithTableFooterText(l.FooterText),
		tui.WithTableHelpText(tableHelpText),
		tui.WithSelectedFunc(navigate(l.Server)),
		tui.WithViewModeFunc(func(r, c int, _ any) (func() any, func(any) (string, error)) {
			dataFn := func() any {
				ci := data.GetIndex(fieldKey)
				iss, _ := api.ProxyGetIssue(api.DefaultClient(false), data.Get(r, ci), issue.NewNumCommentsFilter(l.Display.Comments))
				return iss
			}
			renderFn := func(i any) (string, error) {
				iss := Issue{
					Server:  l.Server,
					Data:    i.(*jira.Issue),
					Options: IssueOption{NumComments: l.Display.Comments},
				}
				return iss.RenderedOut(renderer)
			}
			return dataFn, renderFn
		}),
		tui.WithCopyFunc(copyURL(l.Server)),
		tui.WithCopyKeyFunc(copyKey()),
		tui.WithMoveFunc(func(r, c int) func() (string, []string, tui.MoveHandlerFunc, string, tui.RefreshTableStateFunc) {
			dataFn := func() (string, []string, tui.MoveHandlerFunc, string, tui.RefreshTableStateFunc) {
				key := data[r][data.GetIndex(fieldKey)]
				client := api.DefaultClient(false)
				transitions, _ := api.ProxyTransitions(client, key)

				actions := make([]string, 0, len(transitions))
				for _, t := range transitions {
					actions = append(actions, t.Name)
				}

				actionHandler := func(state string) error {
					var tr *jira.Transition
					for _, t := range transitions {
						if strings.EqualFold(t.Name, state) {
							tr = t
							break
						}
					}
					if tr == nil {
						return fmt.Errorf("transition '%s' not found", state)
					}
					_, err := client.Transition(key, &jira.TransitionRequest{
						Transition: &jira.TransitionRequestData{
							ID:   tr.ID.String(),
							Name: tr.Name,
						},
					})
					return err
				}

				statusFieldIdx := data.GetIndex(fieldStatus)
				currentStatus := data.Get(r, statusFieldIdx)

				return key, actions, actionHandler, currentStatus, func(r, c int, val string) {
					data.Update(r, statusFieldIdx, val)
				}
			}
			return dataFn
		}),
		tui.WithRefreshFunc(l.Refresh),
		tui.WithFixedColumns(l.Display.FixedColumns),
	)

	return view.Paint(data)
}

// renderPlain renders the issue in plain view.
func (l *IssueList) renderPlain(w io.Writer, delimeter string) error {
	return renderPlain(w, l.data(), delimeter)
}

// renderCSV renders issues in csv format.
func (l *IssueList) renderCSV(w io.Writer) error {
	return renderCSV(w, l.data())
}

func (*IssueList) validColumnsMap() map[string]struct{} {
	columns := ValidIssueColumns()
	out := make(map[string]struct{}, len(columns))

	for _, c := range columns {
		out[c] = struct{}{}
	}

	return out
}

// customColumnsMap maps the upper-cased custom field identifiers to the field.
// A field can be referred by its ID (customfield_10001), its name (Story Points)
// or its hyphenated name (story-points). Built-in columns take precedence.
func (l *IssueList) customColumnsMap() map[string]jira.IssueTypeField {
	out := make(map[string]jira.IssueTypeField, len(l.Display.CustomFields)*3)

	for _, cf := range l.Display.CustomFields {
		name := strings.ToUpper(strings.TrimSpace(cf.Name))
		for _, id := range []string{
			strings.ToUpper(cf.Key),
			name,
			strings.ReplaceAll(name, " ", "-"),
		} {
			if id == "" {
				continue
			}
			if _, ok := out[id]; !ok {
				out[id] = cf
			}
		}
	}

	return out
}

func (l *IssueList) header() []string {
	if len(l.Display.Columns) == 0 {
		validColumns := ValidIssueColumns()
		if l.Display.NoTruncate || !l.Display.Plain {
			return validColumns
		}
		return validColumns[0:4]
	}

	var (
		headers   []string
		hasKeyCol bool
	)

	columnsMap := l.validColumnsMap()
	customMap := l.customColumnsMap()
	for _, c := range l.Display.Columns {
		c = strings.ToUpper(strings.TrimSpace(c))
		if _, ok := columnsMap[c]; ok {
			headers = append(headers, c)
		} else if cf, ok := customMap[c]; ok {
			headers = append(headers, strings.ToUpper(cf.Name))
		}
		if c == fieldKey {
			hasKeyCol = true
		}
	}

	// Key field is required in TUI to fetch relevant data later.
	// So, we will prepend the field if it is not available.
	if !hasKeyCol {
		headers = append([]string{fieldKey}, headers...)
	}

	return headers
}

func (l *IssueList) data() tui.TableData {
	var data tui.TableData

	headers := l.header()
	if (!l.Display.Plain && !l.Display.CSV) || !l.Display.NoHeaders {
		data = append(data, headers)
	}
	for _, iss := range l.Data {
		data = append(data, l.assignColumns(headers, iss))
	}

	return data
}

func (l *IssueList) assignColumns(columns []string, issue *jira.Issue) []string {
	var bucket []string

	customByName := make(map[string]jira.IssueTypeField, len(l.Display.CustomFields))
	for _, cf := range l.Display.CustomFields {
		name := strings.ToUpper(strings.TrimSpace(cf.Name))
		if _, ok := customByName[name]; !ok {
			customByName[name] = cf
		}
	}

	for _, column := range columns {
		switch column {
		case fieldType:
			bucket = append(bucket, issue.Fields.IssueType.Name)
		case fieldKey:
			bucket = append(bucket, issue.Key)
		case fieldSummary:
			bucket = append(bucket, prepareTitle(issue.Fields.Summary))
		case fieldStatus:
			bucket = append(bucket, issue.Fields.Status.Name)
		case fieldAssignee:
			bucket = append(bucket, issue.Fields.Assignee.Name)
		case fieldReporter:
			bucket = append(bucket, issue.Fields.Reporter.Name)
		case fieldPriority:
			bucket = append(bucket, issue.Fields.Priority.Name)
		case fieldResolution:
			bucket = append(bucket, issue.Fields.Resolution.Name)
		case fieldCreated:
			bucket = append(bucket, formatDateTime(issue.Fields.Created, jira.RFC3339, l.Display.Timezone))
		case fieldUpdated:
			bucket = append(bucket, formatDateTime(issue.Fields.Updated, jira.RFC3339, l.Display.Timezone))
		case fieldLabels:
			bucket = append(bucket, strings.Join(issue.Fields.Labels, ","))
		default:
			val := ""
			if cf, ok := customByName[column]; ok {
				val = formatCustomFieldValue(issue.Fields.Custom[cf.Key])
			}
			bucket = append(bucket, val)
		}
	}

	return bucket
}

// formatCustomFieldValue converts a raw custom field value to a single-line string.
func formatCustomFieldValue(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}

	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return ""
	}

	return strings.TrimSpace(strings.Join(strings.Fields(flattenCustomValue(v)), " "))
}

func flattenCustomValue(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case []any:
		parts := make([]string, 0, len(t))
		for _, e := range t {
			if s := flattenCustomValue(e); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ",")
	case map[string]any:
		// Atlassian document format.
		if c, ok := t["content"]; ok {
			return flattenADF(c)
		}
		// Select, user, version, and similar object fields.
		for _, k := range []string{"value", "displayName", "name", "key"} {
			if s, ok := t[k].(string); ok && s != "" {
				return s
			}
		}
	}

	return ""
}

func flattenADF(v any) string {
	switch t := v.(type) {
	case []any:
		var sb strings.Builder
		for _, e := range t {
			sb.WriteString(flattenADF(e))
		}
		return sb.String()
	case map[string]any:
		if s, ok := t["text"].(string); ok {
			return s
		}
		if c, ok := t["content"]; ok {
			return flattenADF(c) + " "
		}
	}

	return ""
}
