package api

import (
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	clientapi "github.com/ankitpokhrel/jira-cli/api"
	"github.com/ankitpokhrel/jira-cli/internal/cmdutil"
	"github.com/ankitpokhrel/jira-cli/pkg/jira"
)

const examples = `$ jira api /rest/api/3/myself

# Create an issue from a JSON file
$ jira api -X POST /rest/api/3/issue --input issue.json

# Update an issue from standard input
$ echo '{"fields":{"summary":"Updated"}}' | jira api -X PUT /rest/api/3/issue/TEST-1 --input -`

// NewCmdAPI is a command for making a request to a Jira REST endpoint.
func NewCmdAPI() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "api <endpoint>",
		Short:   "Make an authenticated request to a Jira API endpoint",
		Long:    "Make an authenticated request to a full Jira REST path, such as /rest/api/3/myself.",
		Example: examples,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			debug, err := cmd.Flags().GetBool("debug")
			if err != nil {
				return err
			}

			method, err := cmd.Flags().GetString("method")
			if err != nil {
				return err
			}
			method = strings.ToUpper(method)
			switch method {
			case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			default:
				return fmt.Errorf("unsupported HTTP method: %s", method)
			}

			var body []byte
			if cmd.Flags().Changed("input") {
				input, err := cmd.Flags().GetString("input")
				if err != nil {
					return err
				}
				if input == "" {
					return fmt.Errorf("--input requires a file path or '-' for standard input")
				}
				body, err = cmdutil.ReadFile(input)
				if err != nil {
					return err
				}
			}
			return invoke(cmd, clientapi.DefaultClient(debug), method, args[0], body)
		},
	}

	cmd.Flags().StringP("method", "X", http.MethodGet, "HTTP method (GET, POST, PUT, PATCH, DELETE)")
	cmd.Flags().String("input", "", "Read JSON request body from a file or '-' for standard input")

	return cmd
}

func invoke(cmd *cobra.Command, client *jira.Client, method, endpoint string, body []byte) error {
	var headers jira.Header
	if body != nil {
		headers = jira.Header{"Content-Type": "application/json"}
	}
	resp, err := client.RequestRaw(cmd.Context(), method, endpoint, body, headers)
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
