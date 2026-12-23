package list

import (
	"bytes"
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/ankitpokhrel/jira-cli/api"
	"github.com/ankitpokhrel/jira-cli/internal/cmdutil"
	"github.com/ankitpokhrel/jira-cli/pkg/jira"
	"github.com/ankitpokhrel/jira-cli/pkg/tui"
)

const (
	helpText = `List lists all attachments for an issue.`

	tabWidth = 8
)

// NewCmdList is a list command.
func NewCmdList() *cobra.Command {
	cmd := cobra.Command{
		Use:     "list ISSUE-KEY",
		Short:   "List attachments for an issue",
		Long:    helpText,
		Aliases: []string{"ls"},
		Args:    cobra.ExactArgs(1),
		Run:     list,
	}

	cmd.Flags().Bool("plain", false, "Display output in plain mode")

	return &cmd
}

func list(cmd *cobra.Command, args []string) {
	debug, err := cmd.Flags().GetBool("debug")
	cmdutil.ExitIfError(err)

	plain, err := cmd.Flags().GetBool("plain")
	cmdutil.ExitIfError(err)

	key := cmdutil.GetJiraIssueKey(viper.GetString("project.key"), args[0])

	iss, err := func() (*jira.Issue, error) {
		s := cmdutil.Info("Fetching issue attachments...")
		defer s.Stop()

		return api.ProxyGetIssue(api.DefaultClient(debug), key)
	}()
	cmdutil.ExitIfError(err)

	if len(iss.Fields.Attachment) == 0 {
		cmdutil.Failed("No attachments found.")
	}

	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, tabWidth, 1, '\t', 0)
	_, _ = fmt.Fprintln(tw, "ID\tFILENAME\tSIZE\tAUTHOR\tCREATED")
	for _, a := range iss.Fields.Attachment {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
			a.ID, a.Filename, humanSize(a.Size), attachmentAuthor(a), cmdutil.FormatDateTimeHuman(a.Created, jira.RFC3339))
	}
	_ = tw.Flush()

	if plain {
		_, _ = fmt.Print(buf.String())
		return
	}
	cmdutil.ExitIfError(tui.PagerOut(buf.String()))
}

func attachmentAuthor(a *jira.Attachment) string {
	if a.Author.DisplayName != "" {
		return a.Author.DisplayName
	}
	return a.Author.Name
}

func humanSize(size int64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	div, exp := int64(unit), 0
	for n := size / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(size)/float64(div), "KMGTPE"[exp])
}
