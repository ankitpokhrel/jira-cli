package list

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"

	"github.com/ankitpokhrel/jira-cli/internal/query"
	"github.com/ankitpokhrel/jira-cli/pkg/jira"
)

const (
	testBoardID  = 1
	testSprintID = 42
)

const sprintsResponse = `{
  "maxResults": 50,
  "startAt": 0,
  "isLast": true,
  "values": [
    {"id": 42, "name": "Sprint 42", "state": "active", "startDate": "2020-11-15T05:39:24.463Z", "endDate": "2020-11-29T05:39:24.463Z"},
    {"id": 41, "name": "Sprint 41", "state": "closed", "startDate": "2020-11-01T05:39:24.463Z", "endDate": "2020-11-14T05:39:24.463Z"}
  ]
}`

const sprintIssuesResponse = `{
  "isLast": true,
  "issues": [
    {"key": "TEST-1", "fields": {"summary": "First issue"}},
    {"key": "TEST-2", "fields": {"summary": "Second issue"}}
  ]
}`

func testServer(t *testing.T) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch {
		case strings.HasSuffix(r.URL.Path, "/board/1/sprint"):
			_, _ = w.Write([]byte(sprintsResponse))
		case strings.Contains(r.URL.Path, "/sprint/") && strings.HasSuffix(r.URL.Path, "/issue"):
			_, _ = w.Write([]byte(sprintIssuesResponse))
		default:
			t.Errorf("unexpected request to %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func testFlags(t *testing.T, args ...string) query.FlagParser {
	t.Helper()

	cmd := &cobra.Command{Use: "list", Run: func(*cobra.Command, []string) {}}
	SetFlags(cmd)
	cmd.Flags().Bool("debug", false, "")

	assert.NoError(t, cmd.ParseFlags(args))

	return cmd.Flags()
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()

	orig := os.Stdout

	r, w, err := os.Pipe()
	assert.NoError(t, err)

	os.Stdout = w
	defer func() { os.Stdout = orig }()

	fn()

	assert.NoError(t, w.Close())

	out, err := io.ReadAll(r)
	assert.NoError(t, err)

	return string(out)
}

func TestSprintExplorerViewRawOutputsSprintsAsJSON(t *testing.T) {
	server := testServer(t)
	defer server.Close()

	client := jira.NewClient(jira.Config{Server: server.URL}, jira.WithTimeout(3*time.Second))

	flags := testFlags(t, "--raw")
	sprintQuery, err := query.NewSprint(flags)
	assert.NoError(t, err)

	out := captureStdout(t, func() {
		sprintExplorerView(sprintQuery, flags, testBoardID, "TEST", server.URL, client)
	})

	var got []*jira.Sprint
	assert.NoError(t, json.Unmarshal([]byte(out), &got), "output is not valid JSON: %s", out)

	assert.Len(t, got, 2)
	assert.Equal(t, "Sprint 41", got[0].Name)
	assert.Equal(t, "closed", got[0].Status)
	assert.Equal(t, 42, got[1].ID)
}

func TestSingleSprintViewRawOutputsIssuesAsJSON(t *testing.T) {
	server := testServer(t)
	defer server.Close()

	client := jira.NewClient(jira.Config{Server: server.URL}, jira.WithTimeout(3*time.Second))

	flags := testFlags(t, "--raw")
	sprintQuery, err := query.NewSprint(flags)
	assert.NoError(t, err)

	out := captureStdout(t, func() {
		singleSprintView(sprintQuery, flags, testBoardID, testSprintID, "TEST", server.URL, client, nil)
	})

	var got []*jira.Issue
	assert.NoError(t, json.Unmarshal([]byte(out), &got), "output is not valid JSON: %s", out)

	assert.Len(t, got, 2)
	assert.Equal(t, "TEST-1", got[0].Key)
	assert.Equal(t, "First issue", got[0].Fields.Summary)
}

func TestSprintExplorerViewRawWithCurrentOutputsIssuesAsJSON(t *testing.T) {
	server := testServer(t)
	defer server.Close()

	client := jira.NewClient(jira.Config{Server: server.URL}, jira.WithTimeout(3*time.Second))

	flags := testFlags(t, "--raw", "--current")
	sprintQuery, err := query.NewSprint(flags)
	assert.NoError(t, err)

	out := captureStdout(t, func() {
		sprintExplorerView(sprintQuery, flags, testBoardID, "TEST", server.URL, client)
	})

	var got []*jira.Issue
	assert.NoError(t, json.Unmarshal([]byte(out), &got), "output is not valid JSON: %s", out)

	assert.Len(t, got, 2)
	assert.Equal(t, "TEST-1", got[0].Key)
}

func TestSprintViewsWithoutRawRenderTable(t *testing.T) {
	server := testServer(t)
	defer server.Close()

	client := jira.NewClient(jira.Config{Server: server.URL}, jira.WithTimeout(3*time.Second))

	t.Run("explorer view", func(t *testing.T) {
		flags := testFlags(t, "--table", "--plain", "--no-headers")
		sprintQuery, err := query.NewSprint(flags)
		assert.NoError(t, err)

		out := captureStdout(t, func() {
			sprintExplorerView(sprintQuery, flags, testBoardID, "TEST", server.URL, client)
		})

		assert.False(t, json.Valid([]byte(out)), "expected table output, got JSON: %s", out)
		assert.Contains(t, out, "Sprint 42")
	})

	t.Run("single sprint view", func(t *testing.T) {
		flags := testFlags(t, "--plain", "--no-headers")
		sprintQuery, err := query.NewSprint(flags)
		assert.NoError(t, err)

		out := captureStdout(t, func() {
			singleSprintView(sprintQuery, flags, testBoardID, testSprintID, "TEST", server.URL, client, nil)
		})

		assert.False(t, json.Valid([]byte(out)), "expected table output, got JSON: %s", out)
		assert.Contains(t, out, "TEST-1")
	})
}
