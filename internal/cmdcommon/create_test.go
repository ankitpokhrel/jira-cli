package cmdcommon

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/ankitpokhrel/jira-cli/pkg/jira"
)

const instanceFields = `[
	{"id": "summary", "name": "Summary", "custom": false, "schema": {"type": "string"}},
	{"id": "customfield_10011", "name": "Epic Name", "custom": true, "schema": {"type": "string"}},
	{"id": "customfield_10014", "name": "Epic Link", "custom": true, "schema": {"type": "any"}},
	{"id": "customfield_10001", "name": "Story Points", "custom": true, "schema": {"type": "number"}},
	{"id": "customfield_10002", "name": "Platforms", "custom": true, "schema": {"type": "array", "items": "option"}}
]`

func newFieldClient(t *testing.T, code int, calls *atomic.Int32) *jira.Client {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "/rest/api/2/field", r.URL.Path)

		w.WriteHeader(code)
		if code == http.StatusOK {
			_, _ = w.Write([]byte(instanceFields))
		}
	}))
	t.Cleanup(server.Close)

	return jira.NewClient(jira.Config{Server: server.URL}, jira.WithTimeout(3*time.Second))
}

func TestGetCustomFieldsWithoutRequestedFields(t *testing.T) {
	var calls atomic.Int32
	client := newFieldClient(t, http.StatusOK, &calls)

	fields, err := GetCustomFields(client, nil)

	assert.NoError(t, err)
	assert.Nil(t, fields)
	assert.Equal(t, int32(0), calls.Load())
}

func TestGetCustomFields(t *testing.T) {
	var calls atomic.Int32
	client := newFieldClient(t, http.StatusOK, &calls)

	fields, err := GetCustomFields(client, map[string]string{"story-points": "5"})

	assert.NoError(t, err)
	assert.Equal(t, int32(1), calls.Load())
	assert.Len(t, fields, 2)
	assert.Equal(t, "Story Points", fields[0].Name)
	assert.Equal(t, "customfield_10001", fields[0].Key)
	assert.Equal(t, "number", fields[0].Schema.DataType)
	assert.Equal(t, "Platforms", fields[1].Name)
	assert.Equal(t, "array", fields[1].Schema.DataType)
	assert.Equal(t, "option", fields[1].Schema.Items)
}

func TestGetCustomFieldsFetchError(t *testing.T) {
	var calls atomic.Int32
	client := newFieldClient(t, http.StatusInternalServerError, &calls)

	fields, err := GetCustomFields(client, map[string]string{"story-points": "5"})

	assert.Error(t, err)
	assert.Nil(t, fields)
	assert.Equal(t, int32(1), calls.Load())
}

func TestValidateCustomFields(t *testing.T) {
	fields := []jira.IssueTypeField{
		{Name: "Change Type", Key: "customfield_11020"},
		{Name: "Change type", Key: "customfield_10005"},
		{Name: "Story Points", Key: "customfield_10001"},
	}

	assert.NoError(t, ValidateCustomFields(map[string]string{"story-points": "5", "customfield_10005": "Bug"}, fields))
	assert.NoError(t, ValidateCustomFields(map[string]string{"unknown": "x"}, fields))

	err := ValidateCustomFields(map[string]string{"change-type": "Bug"}, fields)
	assert.EqualError(t, err, "some custom fields match more than one field, pass the field ID instead:\n"+
		"change-type: customfield_11020 (Change Type), customfield_10005 (Change type)")
}
