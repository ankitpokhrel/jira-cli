package jira

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCloudID(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		statusCode int
		body       string
		cloudID    string
		wantErr    bool
	}{
		{
			name:       "returns cloud ID",
			statusCode: http.StatusOK,
			body:       `{"cloudId":"cloud-id"}`,
			cloudID:    "cloud-id",
		},
		{
			name:       "returns an error for non-success status",
			statusCode: http.StatusUnauthorized,
			body:       `{}`,
			wantErr:    true,
		},
		{
			name:       "returns an error for invalid JSON",
			statusCode: http.StatusOK,
			body:       `{`,
			wantErr:    true,
		},
		{
			name:       "returns an error when cloud ID is missing",
			statusCode: http.StatusOK,
			body:       `{"cloudId":" "}`,
			wantErr:    true,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/_edge/tenant_info", r.URL.Path)
				assert.Empty(t, r.Header.Get("Authorization"))
				w.WriteHeader(tc.statusCode)
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer server.Close()

			client := NewClient(Config{
				Server:   server.URL,
				Login:    "user@example.com",
				APIToken: "token",
			}, WithTimeout(3*time.Second))

			cloudID, err := client.CloudID()
			if tc.wantErr {
				require.Error(t, err)
				assert.Empty(t, cloudID)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.cloudID, cloudID)
		})
	}
}
