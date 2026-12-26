package api

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"

	clientapi "github.com/ankitpokhrel/jira-cli/api"
	"github.com/ankitpokhrel/jira-cli/internal/cmdutil"
	"github.com/ankitpokhrel/jira-cli/internal/query"
	"github.com/ankitpokhrel/jira-cli/pkg/jira"
)

const (
	helpText = `Make an authenticated request to a full Jira REST path, such as /rest/api/3/myself.`
	examples = `$ jira api /rest/api/3/myself

# Request selected issue fields
$ jira api 'rest/api/3/issue/ABC-123?fields=summary,status'

# Override a request header
$ jira api -X GET /rest/api/3/myself -H 'Authorization: Bearer YOUR_TOKEN'

# Create an issue using a JSON request body
$ jira api /rest/api/3/issue --input issue.json

# Read a request body from stdin
$ cat issue.json | jira api /rest/api/3/issue --input -`
)

type apiParams struct {
	debug   bool
	method  string
	body    []byte
	headers jira.Header
}

// NewCmdAPI is an API command.
func NewCmdAPI() *cobra.Command {
	cmd := cobra.Command{
		Use:           "api <endpoint>",
		Short:         "Make an authenticated request to a Jira API endpoint",
		Long:          helpText,
		Example:       examples,
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return invoke(cmd, args[0])
		},
	}

	cmd.Flags().SortFlags = false

	cmd.Flags().StringP("method", "X", http.MethodGet, "HTTP method to use (default POST when --input is supplied)")
	cmd.Flags().StringArrayP("header", "H", nil, "Request header in 'Name: value' format")
	cmd.Flags().String("input", "", "Read the request body from a file (use - for stdin)")

	return &cmd
}

func parseFlags(flags query.FlagParser, stdin io.Reader) *apiParams {
	debug, err := flags.GetBool("debug")
	cmdutil.ExitIfError(err)

	method, err := parseRequestMethod(flags)
	cmdutil.ExitIfError(err)

	input, err := flags.GetString("input")
	cmdutil.ExitIfError(err)

	hasInput := flags.Changed("input")

	headerValues, err := flags.GetStringArray("header")
	cmdutil.ExitIfError(err)

	headers, err := parseRequestHeaders(headerValues, hasInput)
	cmdutil.ExitIfError(err)

	var body []byte
	if hasInput {
		body, err = readRequestBody(input, stdin)
		if err != nil {
			cmdutil.ExitIfError(fmt.Errorf("read request body: %w", err))
		}
	}

	return &apiParams{
		debug:   debug,
		method:  method,
		body:    body,
		headers: headers,
	}
}

func parseRequestMethod(flags query.FlagParser) (string, error) {
	method, err := flags.GetString("method")
	if err != nil {
		return "", err
	}
	if flags.Changed("input") && !flags.Changed("method") {
		method = http.MethodPost
	}

	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return method, nil
	default:
		return "", fmt.Errorf("unsupported HTTP method %q; supported methods are GET, HEAD, POST, PUT, PATCH, DELETE", method)
	}
}

func parseRequestHeaders(values []string, hasBody bool) (jira.Header, error) {
	if len(values) == 0 && !hasBody {
		return nil, nil
	}

	headers := make(jira.Header, len(values)+1)
	if hasBody {
		headers[http.CanonicalHeaderKey("Content-Type")] = "application/json"
	}
	for _, raw := range values {
		name, value, ok := strings.Cut(raw, ":")
		name = strings.Trim(name, " \t")
		if !ok || name == "" {
			return nil, fmt.Errorf("invalid header %q: expected 'Name: value'", raw)
		}
		headers[http.CanonicalHeaderKey(name)] = strings.Trim(value, " \t")
	}

	return headers, nil
}

func readRequestBody(input string, stdin io.Reader) ([]byte, error) {
	if input == "-" {
		return io.ReadAll(stdin)
	}
	return os.ReadFile(input)
}

func invoke(cmd *cobra.Command, endpoint string) error {
	opts := parseFlags(cmd.Flags(), cmd.InOrStdin())
	client := clientapi.DefaultClient(opts.debug)

	resp, err := client.RequestRaw(cmd.Context(), opts.method, endpoint, opts.body, opts.headers)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if _, err := io.Copy(cmd.OutOrStdout(), resp.Body); err != nil {
		return err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		if _, err := fmt.Fprintln(cmd.OutOrStdout()); err != nil {
			return err
		}
		return fmt.Errorf("jira API request failed: %s", resp.Status)
	}
	return nil
}
