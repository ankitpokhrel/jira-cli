package download

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ankitpokhrel/jira-cli/pkg/jira"
)

func TestResolveAttachments(t *testing.T) {
	attachments := []*jira.Attachment{
		{ID: "10001", Filename: "a.txt"},
		{ID: "10002", Filename: "b.pdf"},
	}

	t.Run("by id", func(t *testing.T) {
		got, err := resolveAttachments(attachments, []string{"10002"}, false)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, "b.pdf", got[0].Filename)
	})

	t.Run("by filename", func(t *testing.T) {
		got, err := resolveAttachments(attachments, []string{"a.txt"}, false)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, "10001", got[0].ID)
	})

	t.Run("all", func(t *testing.T) {
		got, err := resolveAttachments(attachments, nil, true)
		require.NoError(t, err)
		assert.Len(t, got, 2)
	})

	t.Run("not found", func(t *testing.T) {
		_, err := resolveAttachments(attachments, []string{"nope"}, false)
		assert.Error(t, err)
	})
}
