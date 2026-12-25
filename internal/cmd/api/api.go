package api

import (
	"fmt"
	"io"
	"net/http"

	"github.com/spf13/cobra"

	clientapi "github.com/ankitpokhrel/jira-cli/api"
	"github.com/ankitpokhrel/jira-cli/pkg/jira"
)

// NewCmdAPI is a command for making a GET request to a Jira REST endpoint.
func NewCmdAPI() *cobra.Command {
	return &cobra.Command{
		Use:   "api <endpoint>",
		Short: "Make an authenticated request to a Jira API endpoint",
		Long:  "Make an authenticated request to a full Jira REST path, such as /rest/api/3/myself.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			debug, err := cmd.Flags().GetBool("debug")
			if err != nil {
				return err
			}
			return invoke(cmd, clientapi.DefaultClient(debug), http.MethodGet, args[0], nil)
		},
	}
}

func invoke(cmd *cobra.Command, client *jira.Client, method, endpoint string, body []byte) error {
	resp, err := client.RequestRaw(cmd.Context(), method, endpoint, body, nil)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if _, err := io.Copy(cmd.OutOrStdout(), resp.Body); err != nil {
		return err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("jira API request failed: %s", resp.Status)
	}
	return nil
}
