package jira

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// Release fetches response from /project/{projectIdOrKey}/version endpoint.
func (c *Client) Release(project string) ([]*ProjectVersion, error) {
	res, err := c.releaseResponse(project)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()

	var out []*ProjectVersion
	err = json.NewDecoder(res.Body).Decode(&out)

	return out, err
}

// ReleaseRaw returns the unmodified Jira response for project versions.
func (c *Client) ReleaseRaw(project string) ([]byte, error) {
	res, err := c.releaseResponse(project)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()

	return io.ReadAll(res.Body)
}

func (c *Client) releaseResponse(project string) (*http.Response, error) {
	path := fmt.Sprintf("/project/%s/versions", project)
	res, err := c.Get(context.Background(), path, nil)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, ErrEmptyResponse
	}
	if res.StatusCode != http.StatusOK {
		defer func() { _ = res.Body.Close() }()

		return nil, formatUnexpectedResponse(res)
	}

	return res, nil
}
