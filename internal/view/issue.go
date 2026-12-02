package view

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/glamour"
	"github.com/fatih/color"

	"github.com/ankitpokhrel/jira-cli/api"
	"github.com/ankitpokhrel/jira-cli/internal/cmdutil"
	"github.com/ankitpokhrel/jira-cli/pkg/adf"
	"github.com/ankitpokhrel/jira-cli/pkg/jira"
	"github.com/ankitpokhrel/jira-cli/pkg/jira/filter/issue"
	"github.com/ankitpokhrel/jira-cli/pkg/md"
	"github.com/ankitpokhrel/jira-cli/pkg/tui"
)

const defaultSummaryLength = 73 // +1 to take ellipsis '…' into account.

// fragment defers reply indentation until after Markdown rendering so nested
// prose is not reinterpreted as a code block.
type fragment struct {
	Body   string
	Parse  bool
	Indent int
}

// newBlankFragment keeps separator newlines outside Markdown parsing, which could
// otherwise collapse the spacing between rendered issue sections.
func newBlankFragment(n int) fragment {
	var buf strings.Builder
	for range n {
		buf.WriteRune('\n')
	}
	return fragment{
		Body:  buf.String(),
		Parse: false,
	}
}

// issueComment keeps metadata and Markdown separate while sharing their reply depth.
type issueComment struct {
	meta  string
	body  string
	depth int
}

// IssueOption controls how an issue's comments and verified thread relationships are rendered.
type IssueOption struct {
	// NumComments limits flat comments or complete root threads; zero hides both.
	NumComments uint
	// CommentThreads requires verified native parentage in the loaded comments.
	CommentThreads bool
}

// Issue describes the data and options used to render one Jira issue.
type Issue struct {
	Server  string
	Data    *jira.Issue
	Display DisplayFormat
	Options IssueOption
}

// RunIssueDetail opens a standalone issue screen with the same actions as list details.
// Resolve the terminal theme before tcell starts consuming terminal input.
func RunIssueDetail(client *jira.Client, server, key string, options IssueOption) error {
	return tui.RunDetail(issueDetailView(client, server, key, options, newMDRendererFactory(), nil))
}

// issueDetailView captures a ticket and its display policy for every load and write,
// including navigation beyond the list or project that originally opened it.
func issueDetailView(client *jira.Client, server, key string, options IssueOption, newRenderer mdRendererFactory, onStatusChange func(key, status string)) tui.DetailView {
	detail := tui.DetailView{
		Key:   strings.ToUpper(key),
		Title: key,
		LoadTransitions: func() ([]tui.DetailTransition, error) {
			return issueTransitionOptions(client, key)
		},
		SubmitTransition: func(transitionID, resolutionID string) error {
			return submitIssueTransition(client, key, transitionID, resolutionID)
		},
		OpenTicket: func(input string) (tui.DetailView, error) {
			nextKey, err := normalizeNavigationKey(input, key)
			if err != nil {
				return tui.DetailView{}, err
			}
			return issueDetailView(client, server, nextKey, options, newRenderer, onStatusChange), nil
		},
		Load: func() (tui.DetailContent, error) {
			// Reloads can overlap; each worker needs its own stateful renderer.
			renderer, err := newRenderer()
			if err != nil {
				return tui.DetailContent{}, fmt.Errorf("initialize issue renderer: %w", err)
			}
			getIssue := api.ProxyGetIssue
			if options.CommentThreads {
				getIssue = api.ProxyGetIssueWithCommentThreads
			}
			iss, err := getIssue(client, key, issue.NewNumCommentsFilter(options.NumComments))
			if err != nil {
				return tui.DetailContent{}, fmt.Errorf("load issue %s: %w", key, err)
			}
			detail := Issue{Server: server, Data: iss, Options: options}
			out, err := detail.RenderedOut(renderer)
			if err != nil {
				return tui.DetailContent{}, fmt.Errorf("render issue %s: %w", key, err)
			}
			targets, unavailable := detail.replyTargets()
			return tui.DetailContent{Text: out, Status: iss.Fields.Status.Name, ReplyTargets: targets, ReplyUnavailable: unavailable}, nil
		},
		SubmitComment: func(body string) error {
			if err := client.AddIssueComment(key, body, false); err != nil {
				return fmt.Errorf("add comment to %s: %w", key, err)
			}
			return nil
		},
	}
	if onStatusChange != nil {
		detail.OnStatusChange = func(status string) { onStatusChange(key, status) }
	}
	if options.CommentThreads && options.NumComments > 0 {
		detail.SubmitReply = func(rootID, body string) error {
			if err := client.ReplyToIssueThread(context.Background(), key, rootID, body); err != nil {
				return fmt.Errorf("reply to native thread on %s: %w", key, err)
			}
			return nil
		}
	}
	return detail
}

// issueTransitionOptions preserves Jira's complete response, annotating actions
// this picker cannot safely submit instead of silently filtering them out.
func issueTransitionOptions(client *jira.Client, key string) ([]tui.DetailTransition, error) {
	transitions, err := api.ProxyTransitions(client, key)
	if err != nil {
		return nil, fmt.Errorf("load transitions for %s: %w", key, err)
	}
	options := make([]tui.DetailTransition, len(transitions))
	for index, transition := range transitions {
		if transition == nil {
			options[index] = tui.DetailTransition{Name: "Invalid transition", Unavailable: "Jira returned an empty transition"}
			continue
		}
		option := tui.DetailTransition{ID: transition.ID.String(), Name: transition.Name}
		if transition.To != nil {
			option.Status = transition.To.Name
		}
		option.ResolutionRequired, option.Resolutions, option.Unavailable = transitionRequirements(transition.Fields)
		if !validTransitionID(option.ID) {
			option.Unavailable = "Jira returned an invalid transition ID"
		}
		options[index] = option
	}
	return options, nil
}

// transitionRequirements never invents required values or treats absent field
// metadata as proof that no transition screen fields are required.
func transitionRequirements(fields map[string]*jira.TransitionField) (bool, []tui.TransitionResolution, string) {
	if fields == nil {
		return false, nil, "Transition field requirements are unavailable; use the CLI or browser"
	}
	var unsupported []string
	var resolution *jira.TransitionField
	for id, field := range fields {
		if field == nil {
			unsupported = append(unsupported, id+" (metadata unavailable)")
			continue
		}
		if !field.Required {
			continue
		}
		if id == "resolution" {
			resolution = field
			continue
		}
		label := field.Name
		if label == "" {
			label = id
		}
		unsupported = append(unsupported, label)
	}
	if len(unsupported) > 0 {
		sort.Strings(unsupported)
		return resolution != nil, nil, "Required fields need the CLI or browser: " + strings.Join(unsupported, ", ")
	}
	if resolution == nil {
		return false, nil, ""
	}
	if len(resolution.Operations) > 0 && !slices.Contains(resolution.Operations, "set") {
		return true, nil, "Resolution cannot be set by this transition"
	}
	choices := make([]tui.TransitionResolution, 0, len(resolution.AllowedValues))
	seen := make(map[string]bool, len(resolution.AllowedValues))
	for _, raw := range resolution.AllowedValues {
		var value struct {
			ID   json.Number `json:"id"`
			Name string      `json:"name"`
		}
		if err := json.Unmarshal(raw, &value); err != nil || !validTransitionID(value.ID.String()) || strings.TrimSpace(value.Name) == "" || seen[value.ID.String()] {
			return true, nil, "Jira returned invalid or ambiguous Resolution choices; no request will be sent"
		}
		seen[value.ID.String()] = true
		choices = append(choices, tui.TransitionResolution{ID: value.ID.String(), Name: value.Name})
	}
	if len(choices) == 0 {
		return true, nil, "Resolution is required but Jira returned no allowed choices"
	}
	return true, choices, ""
}

// validTransitionID accepts only canonical positive decimal Jira identifiers.
func validTransitionID(id string) bool {
	number, err := strconv.ParseUint(id, 10, 64)
	return err == nil && number > 0 && strconv.FormatUint(number, 10) == id
}

// submitIssueTransition rechecks the exact selected action and resolution against
// fresh metadata before issuing one POST. Transport errors are never retried.
func submitIssueTransition(client *jira.Client, key, transitionID, resolutionID string) error {
	options, err := issueTransitionOptions(client, key)
	if err != nil {
		return fmt.Errorf("transition preflight failed; no request sent: %w", err)
	}
	var selected *tui.DetailTransition
	for index := range options {
		if options[index].ID != transitionID {
			continue
		}
		if selected != nil {
			return fmt.Errorf("transition %s is ambiguous; no request sent", transitionID)
		}
		selected = &options[index]
	}
	if selected == nil {
		return fmt.Errorf("transition %q is no longer available for %s; no request sent", transitionID, key)
	}
	if selected.Unavailable != "" {
		return fmt.Errorf("cannot transition %s; no request sent: %s", key, selected.Unavailable)
	}
	request := &jira.TransitionRequest{Transition: &jira.TransitionRequestData{ID: selected.ID, Name: selected.Name}}
	if selected.ResolutionRequired {
		if !slices.ContainsFunc(selected.Resolutions, func(choice tui.TransitionResolution) bool { return choice.ID == resolutionID }) {
			return fmt.Errorf("select an allowed Resolution for %s; no request sent", key)
		}
		request.Fields = &jira.TransitionRequestFields{Resolution: &jira.TransitionResolution{ID: resolutionID}}
	} else if resolutionID != "" {
		return fmt.Errorf("resolution was not requested by this transition; no request sent")
	}
	if _, err := client.Transition(key, request); err != nil {
		return fmt.Errorf("transition %s on %s not confirmed; check issue status before retrying: %w", selected.ID, key, err)
	}
	return nil
}

// Render renders the view.
func (i Issue) Render() error {
	if i.Display.Plain || tui.IsDumbTerminal() || tui.IsNotTTY() {
		return i.renderPlain(os.Stdout)
	}
	r, err := MDRenderer()
	if err != nil {
		return err
	}
	out, err := i.RenderedOut(r)
	if err != nil {
		return err
	}
	return tui.PagerOut(out)
}

// RenderedOut renders each fragment as Markdown before indenting replies, preserving nested block formatting.
func (i Issue) RenderedOut(renderer *glamour.TermRenderer) (string, error) {
	var res strings.Builder

	for _, p := range i.fragments() {
		out := p.Body
		if p.Parse {
			var err error
			out, err = renderer.Render(p.Body)
			if err != nil {
				return "", err
			}
		}
		// Indenting Markdown before rendering turns nested reply paragraphs into code blocks.
		res.WriteString(indentComment(out, p.Indent))
	}

	return res.String(), nil
}

// String assembles unrendered issue Markdown; threaded bodies need RenderedOut
// when rendered so their indentation cannot change Markdown block semantics.
func (i Issue) String() string {
	var s strings.Builder

	s.WriteString(i.header())

	desc := i.description()
	if desc != "" {
		fmt.Fprintf(&s, "\n\n%s\n\n%s", i.separator("Description"), desc)
	}
	if len(i.Data.Fields.Subtasks) > 0 {
		fmt.Fprintf(
			&s,
			"\n\n%s\n\n%s\n",
			i.separator(fmt.Sprintf("%d Subtasks", len(i.Data.Fields.Subtasks))),
			i.subtasks(),
		)
	}
	if len(i.Data.Fields.IssueLinks) > 0 {
		fmt.Fprintf(&s, "\n\n%s\n\n%s\n", i.separator("Linked Issues"), i.linkedIssues())
	}
	total := i.Data.Fields.Comment.Total
	if (total > 0 || (i.Options.CommentThreads && len(i.Data.Fields.Comment.Comments) > 0)) && i.Options.NumComments > 0 {
		sep := fmt.Sprintf("%d Comments", total)
		fmt.Fprintf(&s, "\n\n%s", i.separator(sep))
		for _, comment := range i.comments() {
			fmt.Fprintf(&s, "\n\n%s\n\n%s\n", indentComment(comment.meta, comment.depth), indentComment(comment.body, comment.depth))
		}
	}
	s.WriteString(i.footer())

	return s.String()
}

// fragments separates Markdown from preformatted metadata, carrying reply depth
// alongside each piece for indentation after rendering.
func (i Issue) fragments() []fragment {
	scraps := []fragment{
		{Body: i.header(), Parse: true},
	}

	desc := i.description()
	if desc != "" {
		scraps = append(
			scraps,
			newBlankFragment(1),
			fragment{Body: i.separator("Description")},
			newBlankFragment(2),
			fragment{Body: desc, Parse: true},
		)
	}

	if len(i.Data.Fields.Subtasks) > 0 {
		scraps = append(
			scraps,
			newBlankFragment(1),
			fragment{Body: i.separator(fmt.Sprintf("%d Subtasks", len(i.Data.Fields.Subtasks)))},
			newBlankFragment(2),
			fragment{Body: i.subtasks()},
			newBlankFragment(1),
		)
	}

	if len(i.Data.Fields.IssueLinks) > 0 {
		scraps = append(
			scraps,
			newBlankFragment(1),
			fragment{Body: i.separator("Linked Issues")},
			newBlankFragment(2),
			fragment{Body: i.linkedIssues()},
			newBlankFragment(1),
		)
	}

	if (i.Data.Fields.Comment.Total > 0 || (i.Options.CommentThreads && len(i.Data.Fields.Comment.Comments) > 0)) && i.Options.NumComments > 0 {
		scraps = append(
			scraps,
			newBlankFragment(1),
			fragment{Body: i.separator(fmt.Sprintf("%d Comments", i.Data.Fields.Comment.Total))},
			newBlankFragment(2),
		)
		for _, comment := range i.comments() {
			scraps = append(
				scraps,
				fragment{Body: comment.meta, Indent: comment.depth},
				newBlankFragment(1),
				fragment{Body: comment.body, Parse: true, Indent: comment.depth},
			)
		}
	}

	return append(scraps, newBlankFragment(1), fragment{Body: i.footer()}, newBlankFragment(2))
}

// separator uses ASCII in plain mode and styled Unicode in terminal output;
// an empty label produces a continuous rule without padding.
func (i Issue) separator(msg string) string {
	pad := func(m string) string {
		if m != "" {
			return fmt.Sprintf(" %s ", m)
		}
		return m
	}

	if i.Display.Plain {
		sep := "------------------------"
		return fmt.Sprintf("%s%s%s", sep, pad(msg), sep)
	}
	sep := "————————————————————————"
	if msg == "" {
		return gray(fmt.Sprintf("%s%s", sep, sep))
	}
	return gray(fmt.Sprintf("%s%s%s", sep, pad(msg), sep))
}

// header builds the Markdown summary with explicit fallbacks for absent metadata
// and distinguishes the current watcher from the remaining watch count.
func (i Issue) header() string {
	as := i.Data.Fields.Assignee.Name
	if as == "" {
		as = "Unassigned"
	}
	st, sti := i.Data.Fields.Status.Name, "🚧"
	if st == "Done" {
		sti = "✅"
	}
	lbl := "None"
	if len(i.Data.Fields.Labels) > 0 {
		lbl = strings.Join(i.Data.Fields.Labels, ", ")
	}
	components := make([]string, 0, len(i.Data.Fields.Components))
	for _, c := range i.Data.Fields.Components {
		components = append(components, c.Name)
	}
	cmpt := "None"
	if len(components) > 0 {
		cmpt = strings.Join(components, ", ")
	}
	it, iti := i.Data.Fields.IssueType.Name, "⭐"
	if it == "Bug" {
		iti = "🐞"
	}
	wch := fmt.Sprintf("%d watchers", i.Data.Fields.Watches.WatchCount)
	if i.Data.Fields.Watches.WatchCount == 1 && i.Data.Fields.Watches.IsWatching {
		wch = "You are watching"
	} else if i.Data.Fields.Watches.IsWatching {
		wch = fmt.Sprintf("You + %d watchers", i.Data.Fields.Watches.WatchCount-1)
	}
	return fmt.Sprintf(
		"%s %s  %s %s  ⌛ %s  👷 %s  🔑️ %s  💭 %d comments  \U0001F9F5 %d linked\n# %s\n⏱️  %s  🔎 %s  🚀 %s  📦 %s  🏷️  %s  👀 %s",
		iti, it, sti, st, cmdutil.FormatDateTimeHuman(i.Data.Fields.Updated, jira.RFC3339), as, i.Data.Key,
		i.Data.Fields.Comment.Total, len(i.Data.Fields.IssueLinks),
		i.Data.Fields.Summary,
		cmdutil.FormatDateTimeHuman(i.Data.Fields.Created, jira.RFC3339), i.Data.Fields.Reporter.Name,
		i.Data.Fields.Priority.Name, cmpt, lbl, wch,
	)
}

// description normalizes the reader's ADF or legacy string representation to
// Markdown; a missing description contributes no section to the issue view.
func (i Issue) description() string {
	if i.Data.Fields.Description == nil {
		return ""
	}

	var desc string

	if adfNode, ok := i.Data.Fields.Description.(*adf.ADF); ok {
		desc = adf.NewTranslator(adfNode, adf.NewMarkdownTranslator()).Translate()
	} else {
		desc = i.Data.Fields.Description.(string)
		desc = md.FromJiraMD(desc)
	}

	return desc
}

// subtasks aligns preformatted rows using the loaded collection's widest fields,
// capping only summaries so issue keys and status labels remain intact.
func (i Issue) subtasks() string {
	if len(i.Data.Fields.Subtasks) == 0 {
		return ""
	}

	var (
		subtasks       strings.Builder
		summaryLen     = defaultSummaryLength
		maxKeyLen      int
		maxSummaryLen  int
		maxStatusLen   int
		maxPriorityLen int
	)

	for idx := range i.Data.Fields.Subtasks {
		task := i.Data.Fields.Subtasks[idx]

		maxKeyLen = max(len(task.Key), maxKeyLen)
		maxSummaryLen = max(len(task.Fields.Summary), maxSummaryLen)
		maxStatusLen = max(len(task.Fields.Status.Name), maxStatusLen)
		maxPriorityLen = max(len(task.Fields.Priority.Name), maxPriorityLen)
	}

	if maxSummaryLen < summaryLen {
		summaryLen = maxSummaryLen
	}

	fmt.Fprintf(&subtasks, "\n %s\n\n", coloredOut("SUBTASKS", color.FgWhite, color.Bold))
	for idx := range i.Data.Fields.Subtasks {
		task := i.Data.Fields.Subtasks[idx]
		fmt.Fprintf(
			&subtasks,
			"  %s %s • %s • %s\n",
			coloredOut(pad(task.Key, maxKeyLen), color.FgGreen, color.Bold),
			shortenAndPad(task.Fields.Summary, summaryLen),
			pad(task.Fields.Priority.Name, maxPriorityLen),
			pad(task.Fields.Status.Name, maxStatusLen),
		)
	}

	return subtasks.String()
}

// linkedIssues groups rows by directional relationship, sorting group labels to
// match Jira's UI and skipping links that contain neither endpoint.
func (i Issue) linkedIssues() string {
	if len(i.Data.Fields.IssueLinks) == 0 {
		return ""
	}

	var (
		linked         strings.Builder
		keys           = make([]string, 0)
		linkMap        = make(map[string][]*jira.Issue, len(i.Data.Fields.IssueLinks))
		summaryLen     = defaultSummaryLength
		maxKeyLen      int
		maxSummaryLen  int
		maxTypeLen     int
		maxStatusLen   int
		maxPriorityLen int
	)

	for _, link := range i.Data.Fields.IssueLinks {
		var (
			linkType    string
			linkedIssue *jira.Issue
		)

		if link.InwardIssue != nil {
			linkType = link.LinkType.Inward
			linkedIssue = link.InwardIssue
		} else if link.OutwardIssue != nil {
			linkType = link.LinkType.Outward
			linkedIssue = link.OutwardIssue
		}

		if linkedIssue == nil {
			continue
		}

		if _, ok := linkMap[linkType]; !ok {
			keys = append(keys, linkType)
		}
		linkMap[linkType] = append(linkMap[linkType], linkedIssue)

		maxKeyLen = max(len(linkedIssue.Key), maxKeyLen)
		maxSummaryLen = max(len(linkedIssue.Fields.Summary), maxSummaryLen)
		maxTypeLen = max(len(linkedIssue.Fields.IssueType.Name), maxTypeLen)
		maxStatusLen = max(len(linkedIssue.Fields.Status.Name), maxStatusLen)
		maxPriorityLen = max(len(linkedIssue.Fields.Priority.Name), maxPriorityLen)
	}

	if maxSummaryLen < summaryLen {
		summaryLen = maxSummaryLen
	}

	// We are sorting keys to respect the order we see in the UI.
	sort.Strings(keys)

	for _, k := range keys {
		fmt.Fprintf(&linked, "\n %s\n\n", coloredOut(strings.ToUpper(k), color.FgWhite, color.Bold))
		for _, iss := range linkMap[k] {
			fmt.Fprintf(
				&linked,
				"  %s %s • %s • %s • %s\n",
				coloredOut(pad(iss.Key, maxKeyLen), color.FgGreen, color.Bold),
				shortenAndPad(iss.Fields.Summary, summaryLen),
				pad(iss.Fields.IssueType.Name, maxTypeLen),
				pad(iss.Fields.Priority.Name, maxPriorityLen),
				pad(iss.Fields.Status.Name, maxStatusLen),
			)
		}
	}

	return linked.String()
}

// comments preserves flat-mode limits against the loaded slice, reserving the
// latest marker for complete collections; thread mode selects whole root threads.
func (i Issue) comments() []issueComment {
	if i.Options.CommentThreads {
		return i.threadedComments()
	}
	total := min(max(i.Data.Fields.Comment.Total, 0), len(i.Data.Fields.Comment.Comments))
	comments := make([]issueComment, 0, total)

	if total == 0 {
		return comments
	}

	limit := int(min(i.Options.NumComments, uint(total)))

	for idx := total - 1; idx >= total-limit; idx-- {
		c := i.Data.Fields.Comment.Comments[idx]
		var body string
		if adfNode, ok := c.Body.(*adf.ADF); ok {
			body = adf.NewTranslator(adfNode, adf.NewMarkdownTranslator()).Translate()
		} else {
			body = c.Body.(string)
			body = md.FromJiraMD(body)
		}
		authorName := func() string {
			if c.Author.DisplayName != "" {
				return c.Author.DisplayName
			}
			return c.Author.Name
		}
		meta := fmt.Sprintf(
			"\n %s • %s",
			coloredOut(authorName(), color.FgWhite, color.Bold),
			coloredOut(cmdutil.FormatDateTimeHuman(c.Created, jira.RFC3339), color.FgWhite, color.Bold),
		)
		if idx == total-1 && total == i.Data.Fields.Comment.Total {
			meta += fmt.Sprintf(" • %s", coloredOut("Latest comment", color.FgCyan, color.Bold))
		}
		comments = append(comments, issueComment{
			meta: meta,
			body: body,
		})
	}

	return comments
}

// footer distinguishes root-thread totals from flat comment counts and avoids
// claiming a thread total when comment loading was explicitly disabled.
func (i Issue) footer() string {
	var out strings.Builder

	if i.Options.CommentThreads {
		if i.Display.Plain {
			out.WriteString("\n")
		}
		if i.Options.NumComments == 0 {
			// The API may skip loading the thread map when comments are disabled.
			fmt.Fprintf(&out, "%s\n", gray("Showing 0 threads (--comments 0; thread total not loaded)"))
		} else {
			threads := selectCommentThreads(i.Data.Fields.Comment.Comments, i.Options.NumComments)
			fmt.Fprintf(&out, "%s\n", gray(fmt.Sprintf("Showing %d of %d threads", threads.shown, threads.total)))
			if threads.invalid > 0 {
				fmt.Fprintf(&out, "%s\n", gray(fmt.Sprintf("%d unthreaded comments with invalid thread data", threads.invalid)))
			}
			if threads.shown < threads.total {
				fmt.Fprintf(&out, "%s\n", gray("Use --comments <limit> with `jira issue view` to load more threads"))
			}
		}
	}
	nc := i.Options.NumComments
	if !i.Options.CommentThreads && i.Data.Fields.Comment.Total > 0 && nc > 0 && nc < uint(i.Data.Fields.Comment.Total) {
		if i.Display.Plain {
			out.WriteString("\n")
		}
		fmt.Fprintf(&out, "%s\n", gray("Use --comments <limit> with `jira issue view` to load more comments"))
	}
	if i.Display.Plain {
		out.WriteString("\n")
	}
	out.WriteString(gray(fmt.Sprintf("View this issue on Jira: %s", cmdutil.GenerateServerBrowseURL(i.Server, i.Data.Key))))

	return out.String()
}

// renderPlain renders the issue in plain view.
func (i Issue) renderPlain(w io.Writer) error {
	r, err := glamour.NewTermRenderer(
		glamour.WithStandardStyle("notty"),
		glamour.WithWordWrap(wordWrap),
	)
	if err != nil {
		return err
	}
	var out string
	if i.Options.CommentThreads {
		out, err = i.RenderedOut(r)
	} else {
		out, err = r.Render(i.String())
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprint(w, out)
	return err
}
