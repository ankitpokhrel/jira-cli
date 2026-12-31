package api

import (
	"time"

	"github.com/spf13/viper"
	"github.com/zalando/go-keyring"

	"github.com/ankitpokhrel/jira-cli/pkg/jira"
	"github.com/ankitpokhrel/jira-cli/pkg/jira/filter"
	"github.com/ankitpokhrel/jira-cli/pkg/netrc"
)

const (
	connectTimeout  = 15 * time.Second
	requestTimeout  = 2 * time.Minute
	responseTimeout = 30 * time.Second
)

var jiraClient *jira.Client

// Client initializes and returns jira client.
func Client(config jira.Config) *jira.Client {
	if jiraClient != nil {
		return jiraClient
	}

	if config.Server == "" {
		config.Server = viper.GetString("server")
	}
	if config.Login == "" {
		config.Login = viper.GetString("login")
	}
	config.APIToken = GetAPIToken(config)
	if config.AuthType == nil {
		authType := jira.AuthType(viper.GetString("auth_type"))
		config.AuthType = &authType
	}
	if config.Insecure == nil {
		insecure := viper.GetBool("insecure")
		config.Insecure = &insecure
	}

	// MTLS

	if config.MTLSConfig.CaCert == "" {
		config.MTLSConfig.CaCert = viper.GetString("mtls.ca_cert")
	}
	if config.MTLSConfig.ClientCert == "" {
		config.MTLSConfig.ClientCert = viper.GetString("mtls.client_cert")
	}
	if config.MTLSConfig.ClientKey == "" {
		config.MTLSConfig.ClientKey = viper.GetString("mtls.client_key")
	}

	jiraClient = jira.NewClient(
		config,
		jira.WithConnectTimeout(connectTimeout),
		jira.WithTimeout(requestTimeout),
		jira.WithResponseTimeout(responseTimeout),
		jira.WithInsecureTLS(*config.Insecure),
	)

	return jiraClient
}

func GetAPIToken(config jira.Config) string {
	if config.APIToken != "" {
		return config.APIToken
	}
	if apiToken := viper.GetString("api_token"); apiToken != "" {
		return apiToken
	}

	servers := []string{config.Server}
	if browseServer := viper.GetString("browse_server"); browseServer != "" && browseServer != config.Server {
		servers = []string{browseServer, config.Server}
	}
	for _, server := range servers {
		if netrcConfig, _ := netrc.Read(server, config.Login); netrcConfig != nil && netrcConfig.Password != "" {
			return netrcConfig.Password
		}
	}

	if secret, _ := keyring.Get("jira-cli", config.Login); secret != "" {
		return secret
	}

	return ""
}

// DefaultClient returns default jira client.
func DefaultClient(debug bool) *jira.Client {
	return Client(jira.Config{Debug: debug})
}

// ProxyCreate uses either a v2 or v3 version of the Jira POST /issue
// endpoint to create an issue based on configured installation type.
// Defaults to v3 if installation type is not defined in the config.
func ProxyCreate(c *jira.Client, cr *jira.CreateRequest) (*jira.CreateResponse, error) {
	var (
		resp *jira.CreateResponse
		err  error
	)

	it := viper.GetString("installation")

	if it == jira.InstallationTypeLocal {
		resp, err = c.CreateV2(cr)
	} else {
		resp, err = c.Create(cr)
	}

	return resp, err
}

// ProxyGetIssueRaw executes the same request as ProxyGetIssue but returns raw API response body string.
func ProxyGetIssueRaw(c *jira.Client, key string) (string, error) {
	it := viper.GetString("installation")
	if it == jira.InstallationTypeLocal {
		return c.GetIssueV2Raw(key)
	}
	return c.GetIssueRaw(key)
}

// ProxyGetIssue uses either a v2 or v3 version of the Jira GET /issue/{key}
// endpoint to fetch the issue details based on configured installation type.
// Defaults to v3 if installation type is not defined in the config.
func ProxyGetIssue(c *jira.Client, key string, opts ...filter.Filter) (*jira.Issue, error) {
	var (
		iss *jira.Issue
		err error
	)

	it := viper.GetString("installation")

	if it == jira.InstallationTypeLocal {
		iss, err = c.GetIssueV2(key, opts...)
	} else {
		iss, err = c.GetIssue(key, opts...)
	}

	return iss, err
}

type ProxySearchOptions struct {
	From       uint
	Limit      uint
	MaxResults *uint
}

type ProxySearchOption func(*ProxySearchOptions)

func ProxySearchWithOptions(c *jira.Client, jql string, options ...ProxySearchOption) (*jira.SearchResult, error) {
	opts := &ProxySearchOptions{
		From:  0,
		Limit: jira.SearchLimitDefault,
	}

	for _, option := range options {
		option(opts)
	}

	limit := opts.Limit

	if opts.MaxResults != nil && *opts.MaxResults > opts.Limit {
		limit = *opts.MaxResults
	}

	it := viper.GetString("installation")

	searchResults := &jira.SearchResult{}
	var err error
	var nextPageToken string
	var done bool

	for uint(len(searchResults.Issues)) < limit && err == nil && !done {
		var result *jira.SearchResult

		sOpts := []jira.SearchOption{
			func(options *jira.SearchOptions) {
				options.NextPageToken = nextPageToken
				options.From = &opts.From
			},
		}
		if it == jira.InstallationTypeLocal {
			sOpts = append(sOpts, jira.WithAPIVersion2())
		}

		result, err = c.SearchWith(jql, sOpts...)

		if result != nil {
			nextPageToken = result.NextPageToken
		}

		if nextPageToken == "" {
			done = true
		}

		searchResults = jira.MergeSearchResults(searchResults, result)
	}

	return searchResults, err
}

// ProxySearch uses either a v2 or v3 version of the Jira GET /search endpoint
// to search for the relevant issues based on configured installation type.
// Defaults to v3 if installation type is not defined in the config.
func ProxySearch(c *jira.Client, jql string, from, limit uint) (*jira.SearchResult, error) {
	return ProxySearchWithOptions(c, jql, func(options *ProxySearchOptions) {
		options.Limit = limit
		options.From = from
	})
}

// ProxyAssignIssue uses either a v2 or v3 version of the PUT /issue/{key}/assignee
// endpoint to assign an issue to the user.
// Defaults to v3 if installation type is not defined in the config.
func ProxyAssignIssue(c *jira.Client, key string, user *jira.User, def string) error {
	it := viper.GetString("installation")
	assignee := def

	if user != nil {
		switch it {
		case jira.InstallationTypeLocal:
			assignee = user.Name
		default:
			assignee = user.AccountID
		}
	}

	if it == jira.InstallationTypeLocal {
		return c.AssignIssueV2(key, assignee)
	}
	return c.AssignIssue(key, assignee)
}

// ProxyUserSearch uses either v2 or v3 version of the GET /user/assignable/search
// endpoint to search for the users assignable to the given issue.
// Defaults to v3 if installation type is not defined in the config.
func ProxyUserSearch(c *jira.Client, opts *jira.UserSearchOptions) ([]*jira.User, error) {
	var (
		users []*jira.User
		err   error
	)

	it := viper.GetString("installation")

	if it == jira.InstallationTypeLocal {
		users, err = c.UserSearchV2(opts)
	} else {
		users, err = c.UserSearch(opts)
	}

	return users, err
}

// ProxyTransitions uses either v2 or v3 version of the GET /issue/{key}/transitions
// endpoint to fetch valid transitions for an issue.
// Defaults to v3 if installation type is not defined in the config.
func ProxyTransitions(c *jira.Client, key string) ([]*jira.Transition, error) {
	var (
		transitions []*jira.Transition
		err         error
	)

	it := viper.GetString("installation")

	if it == jira.InstallationTypeLocal {
		transitions, err = c.TransitionsV2(key)
	} else {
		transitions, err = c.Transitions(key)
	}

	return transitions, err
}

// ProxyWatchIssue uses either a v2 or v3 version of the PUT /issue/{key}/watchers
// endpoint to assign an issue to the user. Defaults to v3 if installation type is
// not defined in the config.
func ProxyWatchIssue(c *jira.Client, key string, user *jira.User) error {
	it := viper.GetString("installation")

	var assignee string

	if user != nil {
		switch it {
		case jira.InstallationTypeLocal:
			assignee = user.Name
		default:
			assignee = user.AccountID
		}
	}

	if it == jira.InstallationTypeLocal {
		return c.WatchIssueV2(key, assignee)
	}
	return c.WatchIssue(key, assignee)
}
