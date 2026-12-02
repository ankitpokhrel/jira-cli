package jira

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

const defaultTransitionTimeout = 30 * time.Second

// TransitionRequest struct holds request data for issue transition request.
type TransitionRequest struct {
	Update     *TransitionRequestUpdate `json:"update,omitempty"`
	Fields     *TransitionRequestFields `json:"fields,omitempty"`
	Transition *TransitionRequestData   `json:"transition"`
}

// TransitionRequestUpdate struct holds a list of operations to perform on the issue screen field.
type TransitionRequestUpdate struct {
	Comment []struct {
		Add struct {
			Body string `json:"body"`
		} `json:"add"`
	} `json:"comment,omitempty"`
}

// TransitionRequestFields struct holds a list of issue screen fields to update along with sub-fields.
type TransitionRequestFields struct {
	Assignee *struct {
		Name string `json:"name"`
	} `json:"assignee,omitempty"`
	Resolution *TransitionResolution `json:"resolution,omitempty"`
}

// TransitionResolution accepts an explicit Jira ID or a legacy name without a lookup.
type TransitionResolution struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// TransitionRequestData is a transition request data.
type TransitionRequestData struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type transitionResponse struct {
	Expand      string        `json:"expand"`
	Transitions []*Transition `json:"transitions"`
}

// Transitions fetches valid transitions for an issue using v3 version of the GET /issue/{key}/transitions endpoint.
func (c *Client) Transitions(key string) ([]*Transition, error) {
	return c.transitions(key, apiVersion3)
}

// TransitionsV2 fetches valid transitions for an issue using v2 version of the GET /issue/{key}/transitions endpoint.
func (c *Client) TransitionsV2(key string) ([]*Transition, error) {
	return c.transitions(key, apiVersion2)
}

func (c *Client) transitions(key, ver string) ([]*Transition, error) {
	ctx, cancel := c.transitionContext()
	defer cancel()

	path := fmt.Sprintf("/issue/%s/transitions?expand=transitions.fields", key)

	var (
		res *http.Response
		err error
	)

	switch ver {
	case apiVersion2:
		res, err = c.GetV2(ctx, path, nil)
	default:
		res, err = c.Get(ctx, path, nil)
	}

	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, ErrEmptyResponse
	}
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusOK {
		return nil, unexpectedTransitionResponse(ctx, res)
	}

	var out transitionResponse

	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode transitions for issue %s: %w", key, err)
	}

	return out.Transitions, nil
}

// Transition moves issue from one state to another using POST /issue/{key}/transitions endpoint.
func (c *Client) Transition(key string, data *TransitionRequest) (int, error) {
	ctx, cancel := c.transitionContext()
	defer cancel()

	body, err := json.Marshal(&data)
	if err != nil {
		return 0, err
	}

	path := fmt.Sprintf("/issue/%s/transitions", key)

	res, err := c.requestWithPolicy(ctx, http.MethodPost, c.server+baseURLv2+path, body, Header{
		"Accept":       "application/json",
		"Content-Type": "application/json",
	}, true)
	if err != nil {
		return 0, err
	}
	if res == nil {
		return 0, ErrEmptyResponse
	}
	defer func() { _ = res.Body.Close() }()

	if res.StatusCode != http.StatusNoContent {
		return res.StatusCode, unexpectedTransitionResponse(ctx, res)
	}
	return res.StatusCode, nil
}

// transitionContext bounds the whole operation, including reading response bodies,
// even when WithTimeout only configured a dial timeout on the shared transport.
func (c *Client) transitionContext() (context.Context, context.CancelFunc) {
	timeout := defaultTransitionTimeout
	if c.timeout > 0 {
		timeout = min(timeout, c.timeout)
	}
	return context.WithTimeout(context.Background(), timeout)
}

// unexpectedTransitionResponse retains both the HTTP status and a deadline that
// interrupted error-body decoding, which the legacy formatter otherwise discards.
func unexpectedTransitionResponse(ctx context.Context, res *http.Response) error {
	responseErr := formatUnexpectedResponse(res)
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("read transition response: %w", errors.Join(responseErr, err))
	}
	return responseErr
}
