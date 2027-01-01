package jira

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// maxSoftwareIssues is the maximum number of issues the endpoint returns per page.
const maxSoftwareIssues = 5000

// SprintIssuesCloud fetches issues in the given sprint using the token-paginated
// endpoint that replaces SprintIssues on Jira cloud.
func (c *Client) SprintIssuesCloud(sprintID int, jql string, from, limit uint) (*SearchResult, error) {
	return c.softwareIssues(fmt.Sprintf("/sprint/%d/issue", sprintID), jql, from, limit)
}

// EpicIssuesCloud fetches issues in the given epic using the token-paginated
// endpoint that replaces EpicIssues on Jira cloud.
func (c *Client) EpicIssuesCloud(key, jql string, from, limit uint) (*SearchResult, error) {
	return c.softwareIssues(fmt.Sprintf("/epic/%s/issue", key), jql, from, limit)
}

// softwareIssues returns up to limit issues after skipping the first from issues.
//
// The endpoint has no offset and may return fewer issues per page than requested,
// so we follow the page tokens until the requested window is filled.
func (c *Client) softwareIssues(path, jql string, from, limit uint) (*SearchResult, error) {
	var (
		out      = SearchResult{Issues: []*Issue{}}
		want     = from + limit
		pageSize = min(want, maxSoftwareIssues)
		token    string
	)

	for want > 0 {
		page, err := c.softwareIssuesPage(path, jql, token, pageSize)
		if err != nil {
			return nil, err
		}

		// The last page we need can hold more issues than what was asked for.
		got := uint(len(page.Issues))
		take := min(got, want)
		skip := min(take, from)

		out.Issues = append(out.Issues, page.Issues[skip:take]...)
		want -= take
		from -= skip

		if page.NextPageToken == "" || page.NextPageToken == token {
			out.IsLast = take == got
			break
		}
		token = page.NextPageToken
	}

	return &out, nil
}

func (c *Client) softwareIssuesPage(path, jql, token string, limit uint) (*SearchResult, error) {
	qp := url.Values{}
	qp.Set("maxResults", fmt.Sprintf("%d", limit))
	if jql != "" {
		qp.Set("jql", jql)
	}
	if token != "" {
		qp.Set("nextPageToken", token)
	}

	endpoint := c.server + baseURLSoftware + path + "?" + qp.Encode()

	res, err := c.request(context.Background(), http.MethodGet, endpoint, nil, nil)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, ErrEmptyResponse
	}
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusOK {
		return nil, formatUnexpectedResponse(res)
	}

	var out SearchResult
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}
