package jira

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const tenantInfoRequestTimeout = 10 * time.Second

type tenantInfo struct {
	CloudID string `json:"cloudId"`
}

// CloudID returns the cloud ID for the Jira site configured on the client.
// TODO: configure response timeout in client.
func (c *Client) CloudID() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), tenantInfoRequestTimeout)
	defer cancel()

	res, err := c.requestUnauthenticated(ctx, http.MethodGet, c.server+"/_edge/tenant_info")
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusOK {
		return "", formatUnexpectedResponse(res)
	}

	var info tenantInfo
	if err := json.NewDecoder(res.Body).Decode(&info); err != nil {
		return "", fmt.Errorf("decode tenant info response: %w", err)
	}

	cloudID := strings.TrimSpace(info.CloudID)
	if cloudID == "" {
		return "", fmt.Errorf("tenant info response did not contain a cloudId")
	}
	return cloudID, nil
}
