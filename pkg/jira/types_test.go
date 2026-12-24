package jira

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIssueTypeFieldMatches(t *testing.T) {
	field := IssueTypeField{Name: " Change Type ", Key: "customfield_11020"}

	assert.True(t, field.Matches("change-type"))
	assert.True(t, field.Matches("Change-Type"))
	assert.True(t, field.Matches("customfield_11020"))
	assert.True(t, field.Matches("CUSTOMFIELD_11020"))
	assert.False(t, field.Matches("change type"))
	assert.False(t, field.Matches("customfield_10005"))
}

func TestConstructCustomFieldsByID(t *testing.T) {
	fields := []IssueTypeField{
		{Name: "Change Type", Key: "customfield_11020"},
		{Name: "Change type", Key: "customfield_10005"},
	}
	fields[0].Schema.DataType, fields[0].Schema.Items = "array", "option"
	fields[1].Schema.DataType = "option"

	var create createRequest
	constructCustomFields(map[string]string{"customfield_10005": "Bug"}, fields, &create)
	assert.Equal(t, customField{"customfield_10005": customFieldTypeOption{Value: "Bug"}}, create.Fields.M.customFields)

	var edit editRequest
	constructCustomFieldsForEdit(map[string]string{"customfield_10005": "Bug"}, fields, &edit)
	assert.Len(t, edit.Update.M.customFields, 1)
	assert.Contains(t, edit.Update.M.customFields, "customfield_10005")
}
