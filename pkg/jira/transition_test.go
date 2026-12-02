package jira

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestTransitions(t *testing.T) {
	var (
		apiVersion2          bool
		unexpectedStatusCode bool
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if apiVersion2 {
			assert.Equal(t, "/rest/api/2/issue/TEST/transitions", r.URL.Path)
		} else {
			assert.Equal(t, "/rest/api/3/issue/TEST/transitions", r.URL.Path)
		}

		assert.Equal(t, "GET", r.Method)

		if unexpectedStatusCode {
			w.WriteHeader(400)
		} else {
			resp, err := os.ReadFile("./testdata/transitions.json")
			assert.NoError(t, err)

			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(200)
			_, _ = w.Write(resp)
		}
	}))
	defer server.Close()

	client := NewClient(Config{Server: server.URL}, WithTimeout(3*time.Second))

	actual, err := client.Transitions("TEST")
	assert.NoError(t, err)

	expected := []*Transition{
		{
			ID:          "11",
			Name:        "To Do",
			IsAvailable: true,
		},
		{
			ID:          "21",
			Name:        "In Progress",
			IsAvailable: true,
		},
		{
			ID:          "31",
			Name:        "Done",
			IsAvailable: false,
		},
	}
	assert.Equal(t, expected, actual)

	apiVersion2 = true
	unexpectedStatusCode = true

	_, err = client.TransitionsV2("TEST")
	assert.Error(t, &ErrUnexpectedResponse{}, err)
}

func TestTransition(t *testing.T) {
	var unexpectedStatusCode bool

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/rest/api/2/issue/TEST/transitions", r.URL.Path)
		assert.Equal(t, "POST", r.Method)
		assert.Equal(t, "application/json", r.Header.Get("Accept"))
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))

		actualBody := new(strings.Builder)
		_, _ = io.Copy(actualBody, r.Body)

		expectedBody := `{"transition":{"id":"31","name":"Done"}}`
		assert.Equal(t, expectedBody, actualBody.String())

		if unexpectedStatusCode {
			w.WriteHeader(400)
		} else {
			w.WriteHeader(204)
		}
	}))
	defer server.Close()

	client := NewClient(Config{Server: server.URL}, WithTimeout(3*time.Second))

	requestData := TransitionRequest{Transition: &TransitionRequestData{
		ID:   "31",
		Name: "Done",
	}}
	code, err := client.Transition("TEST", &requestData)
	assert.NoError(t, err)
	assert.Equal(t, code, 204)
}

func TestTransitionsMetadata(t *testing.T) {
	const body = `{"transitions":[
		{"id":"41","name":"Ready for review","to":{"id":10001,"name":"Review"},"fields":{
			"resolution":{"required":true,"name":"Resolution","allowedValues":[{"id":"10000","name":"Fixed"},{"id":10002,"name":"Won't Do"}],"operations":["set"],"hasDefaultValue":false},
			"customfield_10000":{"required":true,"name":"Custom","allowedValues":[{"id":{"opaque":1}},"text",42,null,["nested"],true,{"id":false}],"operations":["add","set"],"hasDefaultValue":true}
		}},
		{"id":42,"name":"Ready for review","to":{"id":"10003","name":"QA"},"fields":{}},
		{"id":"43","name":"Escalate"},
		{"id":"44","name":"Archive","isAvailable":false,"fields":null},
		{"id":"45","name":"Release","isAvailable":true,"fields":{"resolution":null}},
		{"id":"46","name":"Defer","fields":{"resolution":{}}}
	]}`
	want := []*Transition{
		{
			ID: "41", Name: "Ready for review", To: &TransitionStatus{ID: "10001", Name: "Review"},
			Fields: map[string]*TransitionField{
				"resolution": {
					Required: true, Name: "Resolution",
					AllowedValues: []json.RawMessage{json.RawMessage(`{"id":"10000","name":"Fixed"}`), json.RawMessage(`{"id":10002,"name":"Won't Do"}`)},
					Operations:    []string{"set"},
				},
				"customfield_10000": {
					Required: true, Name: "Custom",
					AllowedValues: []json.RawMessage{
						json.RawMessage(`{"id":{"opaque":1}}`), json.RawMessage(`"text"`), json.RawMessage(`42`),
						json.RawMessage(`null`), json.RawMessage(`["nested"]`), json.RawMessage(`true`), json.RawMessage(`{"id":false}`),
					},
					Operations: []string{"add", "set"}, HasDefaultValue: true,
				},
			},
		},
		{ID: "42", Name: "Ready for review", To: &TransitionStatus{ID: "10003", Name: "QA"}, Fields: map[string]*TransitionField{}},
		{ID: "43", Name: "Escalate"},
		{ID: "44", Name: "Archive"},
		{ID: "45", Name: "Release", IsAvailable: true, Fields: map[string]*TransitionField{"resolution": nil}},
		{ID: "46", Name: "Defer", Fields: map[string]*TransitionField{"resolution": {}}},
	}

	for _, version := range []string{apiVersion3, apiVersion2} {
		t.Run(version, func(t *testing.T) {
			client := NewClient(Config{Server: "https://jira.invalid"})
			calls := 0
			client.transport = mockRoundTripperFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				wantURL := "https://jira.invalid/rest/api/" + strings.TrimPrefix(version, "v") + "/issue/TEST-1/transitions?expand=transitions.fields"
				if r.Method != http.MethodGet || r.URL.String() != wantURL {
					t.Errorf("request = %s %s, want GET %s", r.Method, r.URL, wantURL)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			var got []*Transition
			var err error
			if version == apiVersion2 {
				got, err = client.TransitionsV2("TEST-1")
			} else {
				got, err = client.Transitions("TEST-1")
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("transitions = %#v, want %#v", got, want)
			}
			if calls != 1 {
				t.Errorf("GET count = %d, want 1", calls)
			}
		})
	}
}

func TestTransitionMetadataJSON(t *testing.T) {
	for _, tt := range []struct {
		name   string
		fields map[string]*TransitionField
		want   string
	}{
		{name: "legacy", want: `{"id":31,"name":"Done","isAvailable":false}`},
		{name: "empty metadata", fields: map[string]*TransitionField{}, want: `{"id":31,"name":"Done","isAvailable":false,"fields":{}}`},
		{name: "null field", fields: map[string]*TransitionField{"resolution": nil}, want: `{"id":31,"name":"Done","isAvailable":false,"fields":{"resolution":null}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(Transition{ID: "31", Name: "Done", Fields: tt.fields})
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("JSON = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestTransitionResolutionPayload(t *testing.T) {
	for _, tt := range []struct {
		name       string
		resolution *TransitionResolution
		want       string
	}{
		{name: "no fields", want: `{"transition":{"id":"31","name":"Done"}}`},
		{name: "ID only", resolution: &TransitionResolution{ID: "10000"}, want: `{"fields":{"resolution":{"id":"10000"}},"transition":{"id":"31","name":"Done"}}`},
		{name: "legacy name", resolution: &TransitionResolution{Name: "Fixed"}, want: `{"fields":{"resolution":{"name":"Fixed"}},"transition":{"id":"31","name":"Done"}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, status := range []int{http.StatusNoContent, http.StatusBadRequest, http.StatusOK, http.StatusTooManyRequests, http.StatusInternalServerError} {
				t.Run(http.StatusText(status), func(t *testing.T) {
					client := NewClient(Config{Server: "https://jira.invalid"})
					calls := 0
					client.transport = mockRoundTripperFunc(func(r *http.Request) (*http.Response, error) {
						calls++
						if r.Method != http.MethodPost || r.URL.String() != "https://jira.invalid/rest/api/2/issue/TEST-1/transitions" {
							t.Errorf("unexpected request: %s %s", r.Method, r.URL)
						}
						if r.Header.Get("Accept") != "application/json" || r.Header.Get("Content-Type") != "application/json" {
							t.Errorf("unexpected headers: %v", r.Header)
						}
						body, err := io.ReadAll(r.Body)
						if err != nil {
							t.Errorf("read request: %v", err)
						}
						if string(body) != tt.want {
							t.Errorf("body = %s, want %s", body, tt.want)
						}
						return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"errorMessages":["rejected"]}`))}, nil
					})
					request := &TransitionRequest{Transition: &TransitionRequestData{ID: "31", Name: "Done"}}
					if tt.resolution != nil {
						request.Fields = &TransitionRequestFields{Resolution: tt.resolution}
					}
					code, err := client.Transition("TEST-1", request)
					if status == http.StatusNoContent {
						if err != nil {
							t.Fatal(err)
						}
					} else {
						var unexpected *ErrUnexpectedResponse
						if !errors.As(err, &unexpected) || unexpected.StatusCode != status || !reflect.DeepEqual(unexpected.Body.ErrorMessages, []string{"rejected"}) {
							t.Errorf("error = %v, want unexpected status %d with Jira error", err, status)
						}
					}
					if code != status || calls != 1 {
						t.Errorf("status = %d, POST count = %d; want %d, 1", code, calls, status)
					}
				})
			}
		})
	}
}

func TestTransitionsErrors(t *testing.T) {
	for _, version := range []string{apiVersion3, apiVersion2} {
		for _, tt := range []struct {
			name   string
			status int
			body   string
		}{
			{name: "unexpected status", status: http.StatusBadRequest, body: `{"errorMessages":["rejected"]}`},
			{name: "server error", status: http.StatusInternalServerError, body: `{"errorMessages":["rejected"]}`},
			{name: "malformed metadata", status: http.StatusOK, body: `{"transitions":[{"fields":{"resolution":{"required":"invalid"}}}]}`},
			{name: "empty body", status: http.StatusOK},
		} {
			t.Run(version+"/"+tt.name, func(t *testing.T) {
				client := NewClient(Config{Server: "https://jira.invalid"})
				calls := 0
				client.transport = mockRoundTripperFunc(func(_ *http.Request) (*http.Response, error) {
					calls++
					return &http.Response{StatusCode: tt.status, Body: io.NopCloser(strings.NewReader(tt.body))}, nil
				})
				var err error
				if version == apiVersion2 {
					_, err = client.TransitionsV2("TEST-1")
				} else {
					_, err = client.Transitions("TEST-1")
				}
				if err == nil {
					t.Fatal("expected error")
				}
				switch {
				case tt.status != http.StatusOK:
					var unexpected *ErrUnexpectedResponse
					if !errors.As(err, &unexpected) || unexpected.StatusCode != tt.status || !reflect.DeepEqual(unexpected.Body.ErrorMessages, []string{"rejected"}) {
						t.Errorf("error = %v, want unexpected status %d with Jira error", err, tt.status)
					}
				case tt.body == "":
					if !errors.Is(err, io.EOF) {
						t.Errorf("error = %v, want wrapped EOF", err)
					}
				default:
					var decodeError *json.UnmarshalTypeError
					if !errors.As(err, &decodeError) {
						t.Errorf("error = %v, want wrapped JSON type error", err)
					}
				}
				if calls != 1 {
					t.Errorf("GET count = %d, want 1", calls)
				}
			})
		}
	}
}

// callTransitionForTest exercises the public operations with the same explicit mutation payload.
func callTransitionForTest(client *Client, operation string) (int, error) {
	switch operation {
	case "GET v3":
		_, err := client.Transitions("TEST-1")
		return 0, err
	case "GET v2":
		_, err := client.TransitionsV2("TEST-1")
		return 0, err
	case "POST":
		return client.Transition("TEST-1", &TransitionRequest{
			Fields:     &TransitionRequestFields{Resolution: &TransitionResolution{ID: "10000"}},
			Transition: &TransitionRequestData{ID: "31", Name: "Done"},
		})
	default:
		return 0, errors.New("unknown transition test operation")
	}
}

// TestTransitionDeadlines bounds accepted connections, metadata decoding, and error-body decoding.
func TestTransitionDeadlines(t *testing.T) {
	const timeout = 75 * time.Millisecond
	for _, operation := range []string{"GET v3", "GET v2", "POST"} {
		for _, phase := range []struct {
			name    string
			status  int
			partial string
		}{
			{name: "headers"},
			{name: "metadata body", status: http.StatusOK, partial: `{"transitions":[`},
			{name: "error body", status: http.StatusBadRequest, partial: `{"errorMessages":[`},
		} {
			if operation == "POST" && phase.status == http.StatusOK {
				continue
			}
			t.Run(operation+"/"+phase.name, func(t *testing.T) {
				var calls atomic.Int64
				release := make(chan struct{})
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					if _, err := io.Copy(io.Discard, r.Body); err != nil {
						t.Errorf("read synthetic request: %v", err)
					}
					if phase.status != 0 {
						w.WriteHeader(phase.status)
						if _, err := io.WriteString(w, phase.partial); err != nil {
							t.Errorf("write partial response: %v", err)
						}
						w.(http.Flusher).Flush()
					}
					select {
					case <-r.Context().Done():
					case <-release:
					}
				}))
				defer server.Close()
				defer close(release)
				client := NewClient(Config{Server: server.URL}, WithTimeout(timeout))
				type result struct {
					code int
					err  error
				}
				finished := make(chan result, 1)
				go func() {
					code, err := callTransitionForTest(client, operation)
					finished <- result{code: code, err: err}
				}()
				select {
				case got := <-finished:
					if !errors.Is(got.err, context.DeadlineExceeded) {
						t.Fatalf("error = %v, want deadline exceeded", got.err)
					}
					if phase.status == http.StatusBadRequest {
						var responseErr *ErrUnexpectedResponse
						if !errors.As(got.err, &responseErr) || responseErr.StatusCode != phase.status {
							t.Errorf("deadline lost HTTP response status: %v", got.err)
						}
					}
					if operation == "POST" && got.code != phase.status {
						t.Errorf("unconfirmed POST status = %d, want %d", got.code, phase.status)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("transition did not honor the short end-to-end timeout")
				}
				if calls.Load() != 1 {
					t.Errorf("accepted requests = %d, want exactly 1", calls.Load())
				}
			})
		}
	}
}

// TestTransitionDeadlinePolicy inspects real request contexts without waiting for the default budget.
func TestTransitionDeadlinePolicy(t *testing.T) {
	for _, tc := range []struct {
		name          string
		timeout, want time.Duration
	}{
		{name: "zero", want: 30 * time.Second},
		{name: "negative", timeout: -time.Second, want: 30 * time.Second},
		{name: "shorter", timeout: time.Second, want: time.Second},
		{name: "longer", timeout: time.Minute, want: 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := NewClient(Config{Server: "https://jira.invalid"}, WithTimeout(tc.timeout))
			var requestContext context.Context
			client.transport = mockRoundTripperFunc(func(r *http.Request) (*http.Response, error) {
				requestContext = r.Context()
				deadline, ok := requestContext.Deadline()
				remaining := time.Until(deadline)
				if !ok || remaining <= 0 || remaining > tc.want || remaining < tc.want-time.Second {
					t.Errorf("remaining deadline = %s (set %v), want approximately %s", remaining, ok, tc.want)
				}
				if r.Method == http.MethodPost {
					if r.GetBody != nil {
						t.Error("transition POST body must not be replayable")
					}
					return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"transitions":[]}`))}, nil
			})
			for _, operation := range []string{"GET v3", "GET v2", "POST"} {
				if _, err := callTransitionForTest(client, operation); err != nil {
					t.Fatal(err)
				}
				if requestContext == nil || !errors.Is(requestContext.Err(), context.Canceled) {
					t.Error("completed operation did not release its deadline context")
				}
			}
			if client.timeout != tc.timeout || client.authType != nil {
				t.Error("request mutated shared client configuration")
			}
		})
	}
}

// TestTransitionRejectsRedirects prevents real 307/308 mutation replays without changing legacy endpoint policy.
func TestTransitionRejectsRedirects(t *testing.T) {
	const payload = `{"fields":{"resolution":{"id":"10000"}},"transition":{"id":"31","name":"Done"}}`
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var sourceCalls, targetCalls atomic.Int64
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				targetCalls.Add(1)
				body, err := io.ReadAll(r.Body)
				if err != nil || r.Method != http.MethodPost || string(body) != payload {
					t.Errorf("legacy redirect request = %s %s, error %v", r.Method, body, err)
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer target.Close()
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sourceCalls.Add(1)
				body, err := io.ReadAll(r.Body)
				if err != nil || r.Method != http.MethodPost || r.URL.Path != "/rest/api/2/issue/TEST-1/transitions" || string(body) != payload {
					t.Errorf("source request = %s %s %s, error %v", r.Method, r.URL.Path, body, err)
				}
				w.Header().Set("Location", target.URL)
				w.WriteHeader(status)
				if _, err := io.WriteString(w, `{"errorMessages":["redirect refused"]}`); err != nil {
					t.Errorf("write redirect: %v", err)
				}
			}))
			defer source.Close()
			client := NewClient(Config{Server: source.URL}, WithTimeout(time.Second))
			code, err := callTransitionForTest(client, "POST")
			var responseErr *ErrUnexpectedResponse
			if code != status || !errors.As(err, &responseErr) || responseErr.StatusCode != status || !reflect.DeepEqual(responseErr.Body.ErrorMessages, []string{"redirect refused"}) {
				t.Fatalf("redirect status = %d, error %v; want unconfirmed HTTP %d", code, err, status)
			}
			if sourceCalls.Load() != 1 || targetCalls.Load() != 0 {
				t.Fatalf("transition requests: source %d, redirect target %d; want 1, 0", sourceCalls.Load(), targetCalls.Load())
			}
			res, err := client.PostV2(context.Background(), "/issue/TEST-1/transitions", []byte(payload), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode != http.StatusNoContent || sourceCalls.Load() != 2 || targetCalls.Load() != 1 {
				t.Error("transition policy changed the generic PostV2 redirect behavior")
			}
		})
	}
}

// TestTransitionAuthentication reuses configured authentication and transports without bootstrapping live credentials.
func TestTransitionAuthentication(t *testing.T) {
	basic, empty, bearer, mtls, cf := AuthTypeBasic, AuthType(""), AuthTypeBearer, AuthTypeMTLS, AuthTypeCFAccess
	for _, tc := range []struct {
		name       string
		auth       *AuthType
		token      string
		wantHeader string
	}{
		{name: "implicit Basic", token: "fixture"},
		{name: "Basic", auth: &basic, token: "fixture"},
		{name: "empty Basic", auth: &empty, token: "fixture"},
		{name: "Bearer", auth: &bearer, token: "fixture", wantHeader: "Bearer fixture"},
		{name: "mTLS token", auth: &mtls, token: "fixture", wantHeader: "Bearer fixture"},
		{name: "mTLS certificate only", auth: &mtls},
		{name: "CF Access", auth: &cf},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := NewClient(Config{Server: "https://jira.invalid", Login: "synthetic", APIToken: tc.token})
			client.authType = tc.auth
			calls := 0
			client.transport = mockRoundTripperFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if tc.auth == nil || tc.auth.String() == string(AuthTypeBasic) {
					login, token, ok := r.BasicAuth()
					if !ok || login != "synthetic" || token != tc.token {
						t.Error("Basic authentication was not preserved")
					}
				} else if r.Header.Get("Authorization") != tc.wantHeader {
					t.Error("configured Authorization header was not preserved")
				}
				if tc.auth == &cf && r.Header.Get(cfAccessHeader) != "fixture-cf" {
					t.Error("configured CF Access transport was bypassed")
				}
				return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
			})
			if tc.auth == &cf {
				client.transport = NewCFAccessRoundTripper("fixture-cf", client.transport)
			}
			if _, err := callTransitionForTest(client, "POST"); err != nil {
				t.Fatal(err)
			}
			if calls != 1 || client.authType != tc.auth {
				t.Error("request bypassed configured transport or mutated authentication")
			}
		})
	}
}

// TestTransitionConcurrentRequests protects immutable request configuration across UI workers.
func TestTransitionConcurrentRequests(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if _, err := io.WriteString(w, `{"transitions":[]}`); err != nil {
			t.Errorf("write transitions: %v", err)
		}
	}))
	defer server.Close()
	client := NewClient(Config{Server: server.URL})
	start := make(chan struct{})
	finished := make(chan error, 3)
	for _, operation := range []string{"GET v3", "GET v2", "POST"} {
		go func() {
			<-start
			_, err := callTransitionForTest(client, operation)
			finished <- err
		}()
	}
	close(start)
	for range 3 {
		if err := <-finished; err != nil {
			t.Fatal(err)
		}
	}
	if client.authType != nil {
		t.Error("concurrent requests changed the shared authentication configuration")
	}
}

func TestTransitionTransportErrors(t *testing.T) {
	transportError := errors.New("connection lost")
	for _, operation := range []string{"GET v3", "GET v2", "POST"} {
		t.Run(operation, func(t *testing.T) {
			client := NewClient(Config{Server: "https://jira.invalid"})
			calls := 0
			client.transport = mockRoundTripperFunc(func(_ *http.Request) (*http.Response, error) {
				calls++
				return nil, transportError
			})
			var err error
			switch operation {
			case "GET v3":
				_, err = client.Transitions("TEST-1")
			case "GET v2":
				_, err = client.TransitionsV2("TEST-1")
			case "POST":
				code, postError := client.Transition("TEST-1", &TransitionRequest{Transition: &TransitionRequestData{ID: "31", Name: "Done"}})
				if code != 0 {
					t.Errorf("status = %d, want 0 for unconfirmed POST", code)
				}
				err = postError
			}
			if !errors.Is(err, transportError) {
				t.Errorf("error = %v, want transport error", err)
			}
			if calls != 1 {
				t.Errorf("request count = %d, want 1 (no retry)", calls)
			}
		})
	}
}
