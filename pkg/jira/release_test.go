package jira

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestReleases(t *testing.T) {
	var unexpectedStatusCode bool

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/rest/api/3/project/1000/versions", r.URL.Path)

		if unexpectedStatusCode {
			w.WriteHeader(400)
		} else {

			resp, err := os.ReadFile("./testdata/releases.json")
			assert.NoError(t, err)

			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(200)
			_, _ = w.Write(resp)
		}
	}))
	defer server.Close()

	client := NewClient(Config{Server: server.URL}, WithTimeout(3*time.Second))

	actual, err := client.Release("1000")
	assert.NoError(t, err)

	expected := []*ProjectVersion{
		{
			ID:          "1000",
			Description: "Release A",
			Name:        "First",
			Archived:    false,
			Released:    true,
			ProjectID:   1000,
		},
		{
			ID:          "1001",
			Description: "Release B",
			Name:        "Second",
			Archived:    false,
			Released:    false,
			ProjectID:   1000,
		},
		{
			ID:          "1002",
			Description: "Release C",
			Name:        "Third",
			Archived:    true,
			Released:    false,
			ProjectID:   1000,
		},
	}
	assert.Equal(t, expected, actual)

	unexpectedStatusCode = true

	_, err = client.Release("1000")
	assert.Error(t, &ErrUnexpectedResponse{}, err)
}

func TestReleaseRaw(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"release with date", http.StatusOK, `[{"id":"1000","name":"2.3.0","releaseDate":"2026-12-15"}]`},
		{"no releases", http.StatusOK, `[]`},
		{"forbidden", http.StatusForbidden, `{"errorMessages":["Forbidden"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/rest/api/3/project/DEMO/versions", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			client := NewClient(Config{Server: server.URL}, WithTimeout(3*time.Second))
			got, err := client.ReleaseRaw("DEMO")
			if tc.status != http.StatusOK {
				assert.Error(t, err)
				assert.Empty(t, got)

				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tc.body, string(got))
		})
	}
}
