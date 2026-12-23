package upload

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/ankitpokhrel/jira-cli/api"
	"github.com/ankitpokhrel/jira-cli/internal/cmdutil"
	"github.com/ankitpokhrel/jira-cli/pkg/jira"
)

const (
	helpText = `Upload uploads one or more files as attachments to an issue.`
	examples = `$ jira issue attachment upload ISSUE-1 file.pdf

# Upload multiple files at once
$ jira issue attachment upload ISSUE-1 file1.pdf file2.png`
)

// NewCmdUpload is an upload command.
func NewCmdUpload() *cobra.Command {
	cmd := cobra.Command{
		Use:     "upload ISSUE-KEY FILE...",
		Short:   "Upload files as attachments to an issue",
		Long:    helpText,
		Example: examples,
		Aliases: []string{"add", "up"},
		Args:    cobra.MinimumNArgs(2),
		Run:     upload,
	}

	return &cmd
}

func upload(cmd *cobra.Command, args []string) {
	debug, err := cmd.Flags().GetBool("debug")
	cmdutil.ExitIfError(err)

	key := cmdutil.GetJiraIssueKey(viper.GetString("project.key"), args[0])
	files := args[1:]

	client := api.DefaultClient(debug)

	var failed strings.Builder
	err = func() error {
		s := cmdutil.Info("Uploading attachment(s)...")
		defer s.Stop()

		for _, f := range files {
			if _, err := api.ProxyUploadAttachment(client, key, f); err != nil {
				fmt.Fprintf(&failed, "\n  - %s: %s", f, cmdutil.NormalizeJiraError(err.Error()))
				continue
			}
			cmdutil.Success("Uploaded %q", f)
		}

		if failed.Len() > 0 {
			return &jira.ErrMultipleFailed{Msg: failed.String()}
		}
		return nil
	}()
	cmdutil.ExitIfError(err)
}
