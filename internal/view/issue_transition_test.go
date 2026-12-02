package view

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/spf13/viper"

	"github.com/ankitpokhrel/jira-cli/pkg/jira"
	"github.com/ankitpokhrel/jira-cli/pkg/tui"
)

const readyTransition = `{"id":"11","name":"Ship it","to":{"id":"3","name":"Review"},"fields":{}}`

// resolutionTransition keeps explicit choices separate from Jira's default-value hint.
func resolutionTransition(choices string) string {
	return `{"id":"11","name":"Ship it","fields":{"resolution":{"required":true,"hasDefaultValue":true,"operations":["set"],"allowedValues":` + choices + `}}}`
}

// setTransitionInstallation keeps Viper writes in sequential tests, outside HTTP handlers.
func setTransitionInstallation(t *testing.T, installation string) string {
	t.Helper()
	original := viper.Get("installation")
	viper.Set("installation", installation)
	t.Cleanup(func() { viper.Set("installation", original) })
	if installation == jira.InstallationTypeLocal {
		return "2"
	}
	return "3"
}

// transitionHTTPClient records every request, including rejected writes and transport failures.
func transitionHTTPClient(t *testing.T, installation string, snapshots []string, getStatus, postStatus int) (*jira.Client, <-chan navigationRequest) {
	t.Helper()
	version := setTransitionInstallation(t, installation)
	requests := make(chan navigationRequest, 16)
	var reads atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request := navigationRequest{method: r.Method, path: r.URL.Path}
		if r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read transition request: %v", err)
			}
			request.body = string(body)
		}
		requests <- request
		if r.Method == http.MethodGet {
			if r.URL.Path != "/rest/api/"+version+"/issue/TEST-2/transitions" || r.URL.RawQuery != "expand=transitions.fields" {
				t.Errorf("unexpected transition GET: %s", r.URL)
			}
			w.WriteHeader(getStatus)
			index := min(int(reads.Add(1))-1, len(snapshots)-1)
			if _, err := fmt.Fprintf(w, `{"transitions":[%s],"errorMessages":["rejected"]}`, snapshots[index]); err != nil {
				t.Errorf("write transitions: %v", err)
			}
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/rest/api/2/issue/TEST-2/transitions" || r.URL.RawQuery != "" {
			t.Errorf("unexpected transition write: %s %s", r.Method, r.URL)
		}
		if postStatus == 0 {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Errorf("drop transition response: %v", err)
				return
			}
			if err := conn.Close(); err != nil {
				t.Errorf("close transition connection: %v", err)
			}
			return
		}
		w.WriteHeader(postStatus)
		if postStatus != http.StatusNoContent {
			if _, err := io.WriteString(w, `{"errorMessages":["rejected"]}`); err != nil {
				t.Errorf("write transition error: %v", err)
			}
		}
	}))
	t.Cleanup(server.Close)
	return jira.NewClient(jira.Config{Server: server.URL}), requests
}

// TestIssueTransitionOptions forbids action-name or availability filtering and preserves unsafe actions with reasons.
func TestIssueTransitionOptions(t *testing.T) {
	const choices = `[{"id":"18446744073709551615","name":" Fixed "},{"id":2,"name":" Fixed "}]`
	body := readyTransition + `,
		{"id":"12","name":"Ship it","isAvailable":false,"fields":{}},
		{"id":"13","name":"Escalate"},
		{"id":"14","name":"Archive","fields":null},
		{"id":"15","name":"Audit","fields":{"z":{"required":true,"name":"Zulu"},"a":{"required":true,"name":"Alpha"},"unknown":null}},
		{"id":"16","name":"Custom review","fields":{"custom":{"allowedValues":[{"id":{}},12,false,"text"]}}},` + resolutionTransition(choices) + `,null`
	want := []tui.DetailTransition{
		{ID: "11", Name: "Ship it", Status: "Review"},
		{ID: "12", Name: "Ship it"},
		{ID: "13", Name: "Escalate", Unavailable: "Transition field requirements are unavailable; use the CLI or browser"},
		{ID: "14", Name: "Archive", Unavailable: "Transition field requirements are unavailable; use the CLI or browser"},
		{ID: "15", Name: "Audit", Unavailable: "Required fields need the CLI or browser: Alpha, Zulu, unknown (metadata unavailable)"},
		{ID: "16", Name: "Custom review"},
		{ID: "11", Name: "Ship it", ResolutionRequired: true, Resolutions: []tui.TransitionResolution{{ID: "18446744073709551615", Name: " Fixed "}, {ID: "2", Name: " Fixed "}}},
		{Name: "Invalid transition", Unavailable: "Jira returned an empty transition"},
	}
	for _, installation := range []string{jira.InstallationTypeCloud, jira.InstallationTypeLocal} {
		t.Run(installation, func(t *testing.T) {
			client, requests := transitionHTTPClient(t, installation, []string{body}, http.StatusOK, http.StatusNoContent)
			got, err := issueTransitionOptions(client, "TEST-2")
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("options = %+v, error %v; want %+v", got, err, want)
			}
			select {
			case <-requests:
			default:
				t.Fatal("missing transition GET")
			}
			assertNoNavigationRequests(t, requests)
		})
	}
}

// TestIssueTransitionPreflight rejects stale selections and unsafe metadata instead of inventing field values.
func TestIssueTransitionPreflight(t *testing.T) {
	valid := resolutionTransition(`[{"id":2,"name":"Fixed"}]`)
	type preflightCase struct{ name, initial, snapshot, id, resolution, reason string }
	check := func(tc preflightCase) {
		t.Run(tc.name, func(t *testing.T) {
			initial := tc.initial
			if initial == "" {
				initial = readyTransition
			}
			client, requests := transitionHTTPClient(t, jira.InstallationTypeCloud, []string{initial, tc.snapshot}, http.StatusOK, http.StatusNoContent)
			if _, err := issueTransitionOptions(client, "TEST-2"); err != nil {
				t.Fatal(err)
			}
			id := tc.id
			if id == "" {
				id = "11"
			}
			err := submitIssueTransition(client, "TEST-2", id, tc.resolution)
			if err == nil || !strings.Contains(err.Error(), tc.reason) || !strings.Contains(err.Error(), "no request sent") {
				t.Fatalf("preflight error = %v, want %q and no write", err, tc.reason)
			}
			for range 2 {
				takeNavigationRequest(t, requests, navigationRequest{method: http.MethodGet, path: "/rest/api/3/issue/TEST-2/transitions"})
			}
			assertNoNavigationRequests(t, requests)
		})
	}
	for _, tc := range []preflightCase{
		{name: "absent action", reason: "no longer available"},
		{name: "duplicate ID", snapshot: readyTransition + "," + readyTransition, reason: "ambiguous"},
		{name: "requirements changed", snapshot: valid, reason: "select an allowed Resolution"},
		{name: "wrong resolution", snapshot: valid, resolution: "99", reason: "select an allowed Resolution"},
		{name: "name is not ID", snapshot: valid, resolution: "Fixed", reason: "select an allowed Resolution"},
		{name: "noncanonical selection", snapshot: valid, resolution: "02", reason: "select an allowed Resolution"},
		{name: "unexpected resolution", snapshot: readyTransition, resolution: "2", reason: "not requested"},
		{name: "missing metadata", snapshot: `{"id":"11","name":"Ship it"}`, reason: "requirements are unavailable"},
		{name: "required custom field", snapshot: strings.Replace(readyTransition, `"fields":{}`, `"fields":{"custom":{"required":true}}`, 1), reason: "Required fields"},
		{name: "cannot set", snapshot: strings.Replace(valid, `["set"]`, `["add"]`, 1), reason: "cannot be set"},
		{name: "choices changed", initial: valid, snapshot: resolutionTransition(`[{"id":3,"name":"Fixed"}]`), resolution: "2", reason: "select an allowed Resolution"},
		{name: "no implicit default", initial: valid, snapshot: valid, reason: "select an allowed Resolution"},
		{name: "missing choices", snapshot: strings.Replace(valid, `,"allowedValues":[{"id":2,"name":"Fixed"}]`, "", 1), reason: "no allowed choices"},
	} {
		check(tc)
	}
	for _, choices := range []string{
		`null`, `[]`, `[null]`, `[{}]`, `["text"]`, `[{"id":2}]`, `[{"name":"Fixed"}]`,
		`[{"id":2,"name":" "}]`, `[{"id":2,"name":false}]`, `[{"id":2,"name":"Fixed"},{"id":"2","name":"Other"}]`,
	} {
		check(preflightCase{name: "choices/" + choices, snapshot: resolutionTransition(choices), reason: "choices"})
	}
	for _, id := range []string{`"0"`, `"01"`, `"-1"`, `"+1"`, `"1.0"`, `"1e2"`, `"18446744073709551616"`} {
		reason := "invalid transition ID"
		if id == `"01"` || id == `"+1"` {
			reason = "preflight failed"
		}
		check(preflightCase{name: "action ID/" + id, snapshot: strings.Replace(readyTransition, `"11"`, id, 1), id: strings.Trim(id, `"`), reason: reason})
		check(preflightCase{name: "choice ID/" + id, snapshot: resolutionTransition(`[{"id":` + id + `,"name":"Fixed"}]`), reason: "choices"})
	}
}

// TestIssueTransitionConfirmation requires exactly one explicit v2 write and preserves matchable errors.
func TestIssueTransitionConfirmation(t *testing.T) {
	for _, installation := range []string{jira.InstallationTypeCloud, jira.InstallationTypeLocal} {
		for _, status := range []int{http.StatusNoContent, http.StatusOK, http.StatusBadRequest, http.StatusTooManyRequests, http.StatusInternalServerError, 0} {
			t.Run(fmt.Sprintf("%s/%d", installation, status), func(t *testing.T) {
				client, requests := transitionHTTPClient(t, installation, []string{resolutionTransition(`[{"id":2,"name":"Fixed"}]`)}, http.StatusOK, status)
				err := submitIssueTransition(client, "TEST-2", "11", "2")
				switch status {
				case http.StatusNoContent:
					if err != nil {
						t.Fatal(err)
					}
				case 0:
					var transportErr *url.Error
					if !errors.As(err, &transportErr) || !errors.Is(err, io.EOF) {
						t.Fatalf("error = %v, want wrapped transport EOF", err)
					}
				default:
					var responseErr *jira.ErrUnexpectedResponse
					if !errors.As(err, &responseErr) || responseErr.StatusCode != status || !reflect.DeepEqual(responseErr.Body.ErrorMessages, []string{"rejected"}) {
						t.Fatalf("error = %v, want wrapped Jira status %d and error body", err, status)
					}
				}
				if err != nil && !strings.Contains(err.Error(), "transition 11 on TEST-2 not confirmed") {
					t.Errorf("error lost write context: %v", err)
				}
				version := "3"
				if installation == jira.InstallationTypeLocal {
					version = "2"
				}
				takeNavigationRequest(t, requests, navigationRequest{method: http.MethodGet, path: "/rest/api/" + version + "/issue/TEST-2/transitions"})
				takeNavigationRequest(t, requests, navigationRequest{method: http.MethodPost, path: "/rest/api/2/issue/TEST-2/transitions", body: `{"fields":{"resolution":{"id":"2"}},"transition":{"id":"11","name":"Ship it"}}`})
				assertNoNavigationRequests(t, requests)
			})
		}
	}
	client, requests := transitionHTTPClient(t, jira.InstallationTypeCloud, []string{readyTransition}, http.StatusForbidden, http.StatusNoContent)
	err := submitIssueTransition(client, "TEST-2", "11", "")
	var responseErr *jira.ErrUnexpectedResponse
	if !errors.As(err, &responseErr) || responseErr.StatusCode != http.StatusForbidden || !strings.Contains(err.Error(), "preflight failed; no request sent") {
		t.Fatalf("preflight HTTP error lost wrapping/context: %v", err)
	}
	takeNavigationRequest(t, requests, navigationRequest{method: http.MethodGet, path: "/rest/api/3/issue/TEST-2/transitions"})
	assertNoNavigationRequests(t, requests)
}

// transitionDetailSnapshot requires ticket-bound writes followed by one canonical issue snapshot.
func transitionDetailSnapshot(t *testing.T, detail tui.DetailView, requests <-chan navigationRequest, version string, loads *atomic.Int64) tui.DetailContent {
	t.Helper()
	if detail.Key != detail.Title || detail.OnStatusChange == nil || detail.LoadTransitions == nil || detail.SubmitTransition == nil {
		t.Fatalf("incomplete transition descriptor for %s", detail.Key)
	}
	assertNoNavigationRequests(t, requests)
	options, err := detail.LoadTransitions()
	if err != nil || len(options) != 1 || options[0].Name != "Ship it" {
		t.Fatalf("load bound transitions: %+v, %v", options, err)
	}
	if err := detail.SubmitTransition("11", ""); err != nil {
		t.Fatal(err)
	}
	content, err := detail.Load()
	if err != nil || content.Status != fmt.Sprintf("Canonical %d", loads.Load()) || !strings.Contains(content.Text, content.Status+" snapshot") {
		t.Fatalf("detail status did not share the rendered GET snapshot: %+v, %v", content, err)
	}
	for range 2 {
		takeNavigationRequest(t, requests, navigationRequest{method: http.MethodGet, path: "/rest/api/" + version + "/issue/" + detail.Key + "/transitions"})
	}
	takeNavigationRequest(t, requests, navigationRequest{method: http.MethodPost, path: "/rest/api/2/issue/" + detail.Key + "/transitions", body: `{"transition":{"id":"11","name":"Ship it"}}`})
	takeNavigationRequest(t, requests, navigationRequest{method: http.MethodGet, path: "/rest/api/" + version + "/issue/" + detail.Key})
	assertNoNavigationRequests(t, requests)
	return content
}

// assertTransitionRecords prevents canonical refreshes from changing unrelated list records.
func assertTransitionRecords(t *testing.T, list *IssueList, key, status string, before map[string]string) {
	t.Helper()
	for _, item := range list.Data {
		if item == nil {
			continue
		}
		want := before[item.Key]
		if strings.EqualFold(item.Key, key) {
			want = status
		}
		if item.Fields.Status.Name != want {
			t.Errorf("existing record %s has status %q, want %q", item.Key, item.Fields.Status.Name, want)
		}
	}
}

// TestIssueDetailTransitionCallbacks keeps navigation, writes, and canonical status refresh bound to captured descriptors.
func TestIssueDetailTransitionCallbacks(t *testing.T) {
	t.Setenv("GLAMOUR_STYLE", "notty")
	for _, installation := range []string{jira.InstallationTypeCloud, jira.InstallationTypeLocal} {
		t.Run(installation, func(t *testing.T) {
			version := setTransitionInstallation(t, installation)
			requests := make(chan navigationRequest, 16)
			var loads atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read detail request: %v", err)
				}
				requests <- navigationRequest{method: r.Method, path: r.URL.Path, body: string(body)}
				switch {
				case r.Method == http.MethodPost:
					w.WriteHeader(http.StatusNoContent)
				case strings.HasSuffix(r.URL.Path, "/transitions"):
					if r.URL.RawQuery != "expand=transitions.fields" {
						t.Errorf("missing expanded metadata: %s", r.URL)
					}
					if _, err := fmt.Fprintf(w, `{"transitions":[%s]}`, readyTransition); err != nil {
						t.Errorf("write transitions: %v", err)
					}
				default:
					payload := issueDetailPayload(installation, false)
					payload["key"] = strings.TrimPrefix(r.URL.Path, "/rest/api/"+version+"/issue/")
					fields := payload["fields"].(map[string]any)
					status := fmt.Sprintf("Canonical %d", loads.Add(1))
					fields["status"], fields["summary"] = map[string]any{"name": status}, status+" snapshot"
					if err := json.NewEncoder(w).Encode(payload); err != nil {
						t.Errorf("write detail snapshot: %v", err)
					}
				}
			}))
			defer server.Close()
			list := IssueList{Data: getIssues(), Server: server.URL}
			var changedKey, changedStatus string
			list.onStatusChange = func(key, status string) { changedKey, changedStatus = key, status; list.updateStatus(key, status) }
			original := list.detailView(jira.NewClient(jira.Config{Server: server.URL}), list.Data[1].Key, newMDRendererFactory())
			list.Data[1].Key = "MUTATED-9"
			listed := &jira.Issue{Key: "test-2"}
			list.Data = append(list.Data, nil, listed)
			list.onStatusChange = func(_, _ string) { t.Error("descriptor used replaced mutable callback") }
			for _, detail := range []tui.DetailView{original, openNavigation(t, original, "other-9"), openNavigation(t, original, "test-1")} {
				before := make(map[string]string)
				for _, item := range list.Data {
					if item != nil {
						before[item.Key] = item.Fields.Status.Name
					}
				}
				content := transitionDetailSnapshot(t, detail, requests, version, &loads)
				if changedKey != "" || changedStatus != "" {
					t.Fatal("status inferred before the controller's canonical status callback")
				}
				detail.OnStatusChange(content.Status)
				if changedKey != detail.Key || changedStatus != content.Status || len(list.Data) != 4 || list.Data[1].Fields.Status.Name != "Open" {
					t.Fatalf("status callback lost identity or mutated/inserted other records: %s %s", changedKey, changedStatus)
				}
				assertTransitionRecords(t, &list, detail.Key, content.Status, before)
				changedKey, changedStatus = "", ""
			}
			list.onStatusChange = nil
			fallback := list.detailView(nil, "TEST-2", newMDRendererFactory())
			canonical := listed.Fields.Status.Name
			listed.Fields.Status.Name = "Stale"
			fallback.OnStatusChange(canonical)
			fallback.OnStatusChange("")
			if listed.Fields.Status.Name != "Canonical 1" {
				t.Errorf("fallback callback cleared canonical status: %q", listed.Fields.Status.Name)
			}
		})
	}
}
