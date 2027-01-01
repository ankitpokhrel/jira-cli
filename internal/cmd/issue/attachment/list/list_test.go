package list

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ankitpokhrel/jira-cli/pkg/jira"
)

func TestHumanSize(t *testing.T) {
	cases := []struct {
		size int64
		want string
	}{
		{0, "0 B"},
		{5, "5 B"},
		{1024, "1.0 KB"},
		{1536, "1.5 KB"},
		{1048576, "1.0 MB"},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, humanSize(c.size), "size %d", c.size)
	}
}

func TestAttachmentAuthor(t *testing.T) {
	assert.Equal(t, "Person A", attachmentAuthor(&jira.Attachment{Author: jira.User{DisplayName: "Person A", Name: "pa"}}))
	assert.Equal(t, "pa", attachmentAuthor(&jira.Attachment{Author: jira.User{Name: "pa"}}))
}
