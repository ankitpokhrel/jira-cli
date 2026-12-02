package view

import (
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/ankitpokhrel/jira-cli/api"
	"github.com/ankitpokhrel/jira-cli/pkg/jira"
	"github.com/ankitpokhrel/jira-cli/pkg/tui"
)

// DisplayFormat controls issue-list output and the comment/thread data loaded for details.
type DisplayFormat struct {
	Plain        bool
	Delimiter    string
	CSV          bool
	NoHeaders    bool
	NoTruncate   bool
	Columns      []string
	FixedColumns uint
	// Comments controls detail loads, not the number of rows in the issue list.
	Comments uint
	// CommentThreads counts Comments in root threads and enables native reply actions.
	CommentThreads bool
	TableStyle     tui.TableStyle
	Timezone       string
}

// IssueList is a list view for issues.
type IssueList struct {
	Project    string
	Server     string
	Data       []*jira.Issue
	Display    DisplayFormat
	Refresh    tui.RefreshFunc
	FooterText string

	onStatusChange func(key, status string)
}

// Render writes CSV or plain output, or starts the interactive issue table with detail actions.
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

	newRenderer := newMDRendererFactory()
	data := l.data()
	if l.FooterText == "" {
		l.FooterText = fmt.Sprintf("Showing %d results for project %q", len(data)-1, l.Project)
	}

	var view *tui.Table
	l.onStatusChange = func(key, status string) {
		l.updateStatus(key, status)
		keyColumn, statusColumn := data.GetIndex(fieldKey), data.GetIndex(fieldStatus)
		if keyColumn < 0 || statusColumn < 0 {
			return
		}
		for row := 1; row < len(data); row++ {
			if strings.EqualFold(data.Get(row, keyColumn), key) {
				view.UpdateCell(row, statusColumn, prepareTitle(status))
			}
		}
	}
	defer func() { l.onStatusChange = nil }()

	view = tui.NewTable(
		tui.WithTableStyle(l.Display.TableStyle),
		tui.WithTableFooterText(l.FooterText),
		tui.WithTableHelpText(issueTableHelpText),
		tui.WithSelectedFunc(navigate(l.Server)),
		tui.WithDetailViewFunc(func(r, _ int, _ any) tui.DetailView {
			return l.detailView(api.DefaultClient(false), data.Get(r, data.GetIndex(fieldKey)), newRenderer)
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

// detailView captures the list's current display options without retaining mutable list state in workers.
func (l *IssueList) detailView(client *jira.Client, key string, newRenderer mdRendererFactory) tui.DetailView {
	options := IssueOption{NumComments: l.Display.Comments, CommentThreads: l.Display.CommentThreads}
	onStatusChange := l.onStatusChange
	if onStatusChange == nil {
		onStatusChange = l.updateStatus
	}
	return issueDetailView(client, l.Server, key, options, newRenderer, onStatusChange)
}

// updateStatus changes only existing issue records; navigation outside the list
// must not insert rows or mistake a transition action name for its destination.
func (l *IssueList) updateStatus(key, status string) {
	if status == "" {
		return
	}
	for _, item := range l.Data {
		if item != nil && strings.EqualFold(item.Key, key) {
			item.Fields.Status.Name = status
		}
	}
}

// renderPlain renders the issue in plain view.
func (l *IssueList) renderPlain(w io.Writer, delimeter string) error {
	return renderPlain(w, l.data(), delimeter)
}

// renderCSV renders issues in csv format.
func (l *IssueList) renderCSV(w io.Writer) error {
	return renderCSV(w, l.data())
}

// validColumnsMap provides the canonical uppercase names used to discard unknown
// column requests before constructing rows.
func (*IssueList) validColumnsMap() map[string]struct{} {
	columns := ValidIssueColumns()
	out := make(map[string]struct{}, len(columns))

	for _, c := range columns {
		out[c] = struct{}{}
	}

	return out
}

// header preserves requested column order while ensuring KEY remains available
// for row actions; only default truncated plain output uses the short column set.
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
	for _, c := range l.Display.Columns {
		c = strings.ToUpper(c)
		if _, ok := columnsMap[c]; ok {
			headers = append(headers, strings.ToUpper(c))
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

// data always retains the header row for TUI column lookup; header suppression
// applies only to plain-text and CSV output.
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

// assignColumns expects validated column names in display order; summaries are
// escaped for tview and dates use the requested timezone before output rendering.
func (l *IssueList) assignColumns(columns []string, issue *jira.Issue) []string {
	var bucket []string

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
		}
	}

	return bucket
}
