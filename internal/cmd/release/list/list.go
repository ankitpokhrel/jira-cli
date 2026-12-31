package list

import (
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/ankitpokhrel/jira-cli/api"
	"github.com/ankitpokhrel/jira-cli/internal/cmdutil"
	"github.com/ankitpokhrel/jira-cli/internal/view"
	"github.com/ankitpokhrel/jira-cli/pkg/jira"
)

// NewCmdList is a list command.
func NewCmdList() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List Jira project versions",
		Long:    "List Jira project versions that a user has access to.",
		Aliases: []string{"lists", "ls"},
		Run:     List,
	}
	cmd.Flags().Bool("raw", false, "Print raw Jira API response")

	return cmd
}

// List displays a list view.
func List(cmd *cobra.Command, _ []string) {
	project := viper.GetString("project.key")
	debug, err := cmd.Flags().GetBool("debug")
	cmdutil.ExitIfError(err)

	raw, err := cmd.Flags().GetBool("raw")
	cmdutil.ExitIfError(err)

	if raw {
		data, err := api.DefaultClient(debug).ReleaseRaw(project)
		cmdutil.ExitIfError(err)
		_, err = cmd.OutOrStdout().Write(data)
		cmdutil.ExitIfError(err)

		return
	}

	releases, total, err := func() ([]*jira.ProjectVersion, int, error) {
		s := cmdutil.Info("Fetching project versions...")
		defer s.Stop()

		releases, err := api.DefaultClient(debug).Release(project)
		if err != nil {
			return nil, 0, err
		}
		return releases, len(releases), nil
	}()
	cmdutil.ExitIfError(err)

	if total == 0 {
		cmdutil.Failed("No releases found.")
		return
	}

	v := view.NewRelease(releases)

	cmdutil.ExitIfError(v.Render())
}
