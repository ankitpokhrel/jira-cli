package jira

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// newSoftwareServer serves total issues from the given path, at most pageCap per page.
func newSoftwareServer(t *testing.T, path string, total, pageCap int, requests *[]url.Values) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, path, r.URL.Path)

		qs := r.URL.Query()
		*requests = append(*requests, qs)

		start := 0
		if tok := qs.Get("nextPageToken"); tok != "" {
			start, _ = strconv.Atoi(strings.TrimPrefix(tok, "tok-"))
		}
		size, err := strconv.Atoi(qs.Get("maxResults"))
		assert.NoError(t, err)

		end := min(start+min(size, pageCap), total)

		issues := make([]string, 0, end-start)
		for i := start; i < end; i++ {
			issues = append(issues, fmt.Sprintf(`{"key":"TEST-%d"}`, i+1))
		}
		next := ""
		if end < total {
			next = fmt.Sprintf(`,"nextPageToken":"tok-%d"`, end)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"isLast":%t,"issues":[%s]%s}`, end == total, strings.Join(issues, ","), next)
	}))
}

func TestSoftwareIssuesPagination(t *testing.T) {
	cases := []struct {
		name        string
		total       int
		pageCap     int
		from, limit uint
		first, last string
		count       int
		isLast      bool
		requests    int
	}{
		{"single page", 3, 100, 0, 100, "TEST-1", "TEST-3", 3, true, 1},
		{"limit within a page", 30, 100, 0, 10, "TEST-1", "TEST-10", 10, false, 1},
		{"server returns smaller pages", 250, 40, 0, 100, "TEST-1", "TEST-100", 100, false, 3},
		{"offset within a page", 30, 100, 10, 5, "TEST-11", "TEST-15", 5, false, 1},
		{"offset across pages", 250, 50, 120, 50, "TEST-121", "TEST-170", 50, false, 4},
		{"offset reaching the end", 130, 50, 120, 50, "TEST-121", "TEST-130", 10, true, 3},
		{"offset past the end", 5, 50, 10, 50, "", "", 0, true, 1},
		{"last page holds more than asked", 70, 50, 0, 60, "TEST-1", "TEST-60", 60, false, 2},
		{"no issues", 0, 50, 0, 50, "", "", 0, true, 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requests []url.Values

			server := newSoftwareServer(t, "/rest/software/1.0/sprint/2/issue", tc.total, tc.pageCap, &requests)
			defer server.Close()

			client := NewClient(Config{Server: server.URL}, WithTimeout(3*time.Second))

			actual, err := client.SprintIssuesCloud(2, "", tc.from, tc.limit)
			assert.NoError(t, err)
			assert.Len(t, actual.Issues, tc.count)
			assert.Equal(t, tc.isLast, actual.IsLast)
			assert.Len(t, requests, tc.requests)
			if tc.count > 0 {
				assert.Equal(t, tc.first, actual.Issues[0].Key)
				assert.Equal(t, tc.last, actual.Issues[tc.count-1].Key)
			}
		})
	}
}

func TestEpicIssuesCloud(t *testing.T) {
	var requests []url.Values

	server := newSoftwareServer(t, "/rest/software/1.0/epic/TEST-0/issue", 3, 2, &requests)
	defer server.Close()

	client := NewClient(Config{Server: server.URL}, WithTimeout(3*time.Second))

	jql := "project=TEST AND status=Done ORDER BY created DESC"

	actual, err := client.EpicIssuesCloud("TEST-0", jql, 0, 100)
	assert.NoError(t, err)
	assert.Len(t, actual.Issues, 3)
	assert.Equal(t, []url.Values{
		{"jql": []string{jql}, "maxResults": []string{"100"}},
		{"jql": []string{jql}, "maxResults": []string{"100"}, "nextPageToken": []string{"tok-2"}},
	}, requests)
}

func TestSoftwareIssuesError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	client := NewClient(Config{Server: server.URL}, WithTimeout(3*time.Second))

	var unexpected *ErrUnexpectedResponse

	_, err := client.SprintIssuesCloud(2, "", 0, 100)
	assert.ErrorAs(t, err, &unexpected)

	_, err = client.EpicIssuesCloud("TEST-0", "", 0, 100)
	assert.ErrorAs(t, err, &unexpected)
}
