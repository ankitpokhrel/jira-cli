package list

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTextSearchQuery(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		text     string
		rawJQL   string
		expected string
	}{
		{
			name:     "text only",
			text:     "login page",
			expected: `text ~ "login page"`,
		},
		{
			name:     "text with raw jql",
			text:     "login",
			rawJQL:   "priority = High",
			expected: `(priority = High) AND text ~ "login"`,
		},
		{
			name:     "text with raw jql containing OR",
			text:     "login",
			rawJQL:   "labels = a OR labels = b",
			expected: `(labels = a OR labels = b) AND text ~ "login"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.expected, textSearchQuery(tc.text, tc.rawJQL))
		})
	}
}
