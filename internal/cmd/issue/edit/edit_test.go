package edit

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"

	"github.com/ankitpokhrel/jira-cli/pkg/jira"
)

func TestHandleUserAssign(t *testing.T) {
	cases := []struct {
		name         string
		installation string
		assignee     string
		expected     []string
	}{
		{
			name:         "default assignee on cloud",
			installation: jira.InstallationTypeCloud,
			assignee:     "default",
			expected:     []string{`PUT /rest/api/3/issue/TEST-1/assignee {"accountId":"-1"}`},
		},
		{
			name:         "default assignee on local installation",
			installation: jira.InstallationTypeLocal,
			assignee:     "Default",
			expected:     []string{`PUT /rest/api/2/issue/TEST-1/assignee {"name":"-1"}`},
		},
		{
			name:         "unassign",
			installation: jira.InstallationTypeCloud,
			assignee:     "x",
			expected:     []string{`PUT /rest/api/3/issue/TEST-1/assignee {"accountId":null}`},
		},
		{
			name:         "user",
			installation: jira.InstallationTypeCloud,
			assignee:     "jane",
			expected: []string{
				`GET /rest/api/3/user/assignable/search `,
				`PUT /rest/api/3/issue/TEST-1/assignee {"accountId":"jane-id"}`,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requests []string

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)

				requests = append(requests, r.Method+" "+r.URL.Path+" "+string(body))

				if r.Method == http.MethodPut {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				_, err = w.Write([]byte(`[{"accountId": "jane-id", "displayName": "Jane", "active": true}]`))
				assert.NoError(t, err)
			}))
			defer server.Close()

			viper.Set("installation", tc.installation)
			defer viper.Set("installation", nil)

			client := jira.NewClient(jira.Config{Server: server.URL})
			handleUserAssign("TEST", "TEST-1", tc.assignee, client)

			assert.Equal(t, tc.expected, requests)
		})
	}
}
