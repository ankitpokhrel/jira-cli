package download

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/ankitpokhrel/jira-cli/api"
	"github.com/ankitpokhrel/jira-cli/internal/cmdutil"
	"github.com/ankitpokhrel/jira-cli/pkg/jira"
)

const (
	helpText = `Download downloads one or more attachments from an issue.`
	examples = `$ jira issue attachment download ISSUE-1 --all

# Download a single attachment by filename or id
$ jira issue attachment download ISSUE-1 report.pdf

# Download to a custom directory
$ jira issue attachment download ISSUE-1 --all -o ./downloads`
)

// NewCmdDownload is a download command.
func NewCmdDownload() *cobra.Command {
	cmd := cobra.Command{
		Use:     "download ISSUE-KEY [NAME_OR_ID...]",
		Short:   "Download attachments from an issue",
		Long:    helpText,
		Example: examples,
		Aliases: []string{"dl"},
		Args:    cobra.MinimumNArgs(1),
		Run:     download,
	}

	cmd.Flags().Bool("all", false, "Download all attachments")
	cmd.Flags().StringP("output", "o", ".", "Output directory")

	return &cmd
}

func download(cmd *cobra.Command, args []string) {
	debug, err := cmd.Flags().GetBool("debug")
	cmdutil.ExitIfError(err)

	all, err := cmd.Flags().GetBool("all")
	cmdutil.ExitIfError(err)

	outputDir, err := cmd.Flags().GetString("output")
	cmdutil.ExitIfError(err)

	targets := args[1:]
	if !all && len(targets) == 0 {
		cmdutil.Failed("Provide an attachment name/id, or use --all to download every attachment.")
	}

	key := cmdutil.GetJiraIssueKey(viper.GetString("project.key"), args[0])

	client := api.DefaultClient(debug)
	iss, err := func() (*jira.Issue, error) {
		s := cmdutil.Info("Fetching issue attachments...")
		defer s.Stop()

		return api.ProxyGetIssue(client, key)
	}()
	cmdutil.ExitIfError(err)

	if len(iss.Fields.Attachment) == 0 {
		cmdutil.Failed("No attachments found.")
	}

	selected, err := resolveAttachments(iss.Fields.Attachment, targets, all)
	cmdutil.ExitIfError(err)

	var failed strings.Builder
	for _, a := range selected {
		dest := filepath.Join(outputDir, filepath.Base(a.Filename))
		if err := client.DownloadAttachment(a.Content, dest); err != nil {
			fmt.Fprintf(&failed, "\n  - %s: %s", a.Filename, cmdutil.NormalizeJiraError(err.Error()))
			continue
		}
		cmdutil.Success("Downloaded %q", dest)
	}
	if failed.Len() > 0 {
		cmdutil.ExitIfError(&jira.ErrMultipleFailed{Msg: failed.String()})
	}
}

func resolveAttachments(attachments []*jira.Attachment, targets []string, all bool) ([]*jira.Attachment, error) {
	if all {
		return attachments, nil
	}

	selected := make([]*jira.Attachment, 0, len(targets))
	for _, target := range targets {
		var found *jira.Attachment
		for _, a := range attachments {
			if a.ID == target || a.Filename == target {
				found = a
				break
			}
		}
		if found == nil {
			return nil, fmt.Errorf("no attachment found matching %q", target)
		}
		selected = append(selected, found)
	}
	return selected, nil
}
