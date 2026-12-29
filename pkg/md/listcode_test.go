package md

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestToJiraMDCodeBlockInList(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "steps with commands",
			input:    "1. Install it\n   ```bash\n   npm install my_pkg\n   ```\n2. Start it\n   ```\n   npm start\n   ```\n",
			expected: "# Install it\n{code:language=bash}\nnpm install my_pkg\n{code}\n# Start it\n{code}\nnpm start\n{code}\n\n",
		},
		{
			name:     "blank lines around the code",
			input:    "- Run\n\n  ```sh\n  ls -la\n  ```\n\n- Done\n\nEnd",
			expected: "* Run\n{code:language=sh}\nls -la\n{code}\n* Done\n\nEnd\n\n",
		},
		{
			name:     "nested list",
			input:    "* a\n    * b\n\n        ~~~\n        x_y\n        ~~~\n\n    * c\n",
			expected: "* a\n** b\n{code}\nx_y\n{code}\n** c\n\n",
		},
		{
			name:     "code keeps its own indentation and blank lines",
			input:    "- a\n  ```yaml\n  - b:\n\n      c: 1\n  \td: 2\n  ```\n",
			expected: "* a\n{code:language=yaml}\n- b:\n\n    c: 1\n\td: 2\n{code}\n\n",
		},
		{
			name:     "item that starts with the code",
			input:    "- ```sh\n  ls -la\n  ```\n- b\n",
			expected: "* {code:language=sh}\nls -la\n{code}\n* b\n\n",
		},
		{
			name:     "code without indentation between the items",
			input:    "1. a\n\n```\nx_y\n```\n\n2. b\n",
			expected: "# a\n{code}\nx_y\n{code}\n# b\n\n",
		},
		{
			name:     "code after the list",
			input:    "- a\n\n```\nx_y\n```\n\nEnd",
			expected: "* a\n\n{code}\nx_y\n{code}\n\nEnd\n\n",
		},
		{
			name:     "text right after the code",
			input:    "- a\n  ```\n  x_y\n  ```\n  b\n- c\n  ```\n  z\n  ```\nEnd",
			expected: "* a\n{code}\nx_y\n{code}\nb\n* c\n{code}\nz\n{code}\n\nEnd\n\n",
		},
		{
			name:     "heading right after the code",
			input:    "- a\n  ```\n  x_y\n  ```\n## End",
			expected: "* a\n{code}\nx_y\n{code}\n\nh2. End\n",
		},
		{
			name:     "code that is not closed",
			input:    "- a\n  ```\n  x_y\n",
			expected: "* a\n```\nx\\_y\n\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, ToJiraMD(tt.input))
		})
	}
}

func TestToJiraMDCodeBlockInListWithHTML(t *testing.T) {
	// The renderer drops raw HTML, but the code has to stay.
	assert.Contains(t, ToJiraMD("1. <details>\n\n    ```\n    x_y\n    ```\n"), "{code}\nx_y\n{code}")
}
