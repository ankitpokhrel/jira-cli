package remove

import (
	"fmt"
	"strings"

	"github.com/AlecAivazis/survey/v2"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/ankitpokhrel/jira-cli/api"
	"github.com/ankitpokhrel/jira-cli/internal/cmdutil"
	"github.com/ankitpokhrel/jira-cli/pkg/jira"
)

const (
	helpText = `Remove removes one or more attachments from an issue.`
	examples = `$ jira issue attachment remove ISSUE-1 10001

# Remove multiple attachments at once
$ jira issue attachment remove ISSUE-1 10001 10002`
)

// NewCmdRemove is a remove command.
func NewCmdRemove() *cobra.Command {
	cmd := cobra.Command{
		Use:     "remove ISSUE-KEY ATTACHMENT_ID...",
		Short:   "Remove attachments from an issue",
		Long:    helpText,
		Example: examples,
		Aliases: []string{"rm", "delete", "del"},
		Args:    cobra.MinimumNArgs(2),
		Run:     remove,
	}

	cmd.Flags().Bool("no-input", false, "Skip confirmation prompt")

	return &cmd
}

func remove(cmd *cobra.Command, args []string) {
	debug, err := cmd.Flags().GetBool("debug")
	cmdutil.ExitIfError(err)

	noInput, err := cmd.Flags().GetBool("no-input")
	cmdutil.ExitIfError(err)

	key := cmdutil.GetJiraIssueKey(viper.GetString("project.key"), args[0])
	ids := args[1:]

	if !noInput && cmdutil.StdinIsTerminal() {
		var confirm bool
		if err := survey.AskOne(&survey.Confirm{
			Message: fmt.Sprintf("Remove %d attachment(s) from %q?", len(ids), key),
			Default: false,
		}, &confirm); err != nil {
			cmdutil.ExitIfError(err)
		}
		if !confirm {
			cmdutil.Failed("Action aborted")
		}
	}

	client := api.DefaultClient(debug)

	var failed strings.Builder
	err = func() error {
		s := cmdutil.Info("Removing attachment(s)...")
		defer s.Stop()

		for _, id := range ids {
			if err := api.ProxyDeleteAttachment(client, id); err != nil {
				fmt.Fprintf(&failed, "\n  - %s: %s", id, cmdutil.NormalizeJiraError(err.Error()))
				continue
			}
			cmdutil.Success("Removed attachment %q", id)
		}

		if failed.Len() > 0 {
			return &jira.ErrMultipleFailed{Msg: failed.String()}
		}
		return nil
	}()
	cmdutil.ExitIfError(err)
}
