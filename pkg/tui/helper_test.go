package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestColumnPadding(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		input    string
		numPad   uint
		expected string
	}{
		{
			name:     "it doesn't add col padding for empty string",
			input:    "",
			numPad:   1,
			expected: "",
		},
		{
			name:     "it adds col padding in a string",
			input:    "Hello, World!",
			numPad:   1,
			expected: " Hello, World! ",
		},
		{
			name:     "it adds multiple col padding in a string",
			input:    "Hello, World!",
			numPad:   3,
			expected: "   Hello, World!   ",
		},
	}

	for _, tc := range cases {
		tc := tc

		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.expected, pad(tc.input, tc.numPad))
		})
	}
}

func TestIsDumbTerminal(t *testing.T) {
	// Store initial values & cleanup
	t.Setenv("TERM", "")
	t.Setenv("WT_SESSION", "")

	empty := ""
	foo := "foo"
	setTermEnv(&empty, nil)
	assert.True(t, IsDumbTerminal())

	setTermEnv(nil, nil)
	assert.True(t, IsDumbTerminal())

	setTermEnv(&foo, nil)
	assert.False(t, IsDumbTerminal())

	setTermEnv(nil, &foo)
	assert.False(t, IsDumbTerminal())
}

func setTermEnv(term *string, wtSession *string) {
	if term != nil {
		_ = os.Setenv("TERM", *term)
	} else {
		_ = os.Unsetenv("TERM")
	}
	if wtSession != nil {
		_ = os.Setenv("WT_SESSION", *wtSession)
	} else {
		_ = os.Unsetenv("WT_SESSION")
	}
}

func TestSplitText(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		input    string
		expected []string
	}{
		{
			name:     "it properly splits one line text",
			input:    "Hello, World!",
			expected: []string{"Hello, World!"},
		},
		{
			name:     `it splits multiline text separated with \n`,
			input:    "Hello, World!\nHow is it going?",
			expected: []string{"Hello, World!", "How is it going?"},
		},
		{
			name:     `it splits multiline text separated with \r\n`,
			input:    "Hello, World!\r\nHow is it going?",
			expected: []string{"Hello, World!", "How is it going?"},
		},
		{
			name: "it splits multiline text separated by backticks",
			input: `Hello, World!
					How is it going?
					Is everything alright!`,
			expected: []string{"Hello, World!", "\t\t\t\t\tHow is it going?", "\t\t\t\t\tIs everything alright!"},
		},
	}

	for _, tc := range cases {
		tc := tc

		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.expected, splitText(tc.input))
		})
	}
}

func TestGetPager(t *testing.T) {
	// TERM is xterm, JIRA_PAGER is not set, PAGER is set.
	{
		t.Setenv("TERM", "xterm")

		t.Setenv("PAGER", "")
		assert.Equal(t, "less", GetPager())

		t.Setenv("PAGER", "more")
		assert.Equal(t, "more", GetPager())

		t.Setenv("PAGER", "")
	}

	// TERM is set, JIRA_PAGER is not set, PAGER is unset.
	{
		t.Setenv("TERM", "dumb")
		assert.Equal(t, "cat", GetPager())

		t.Setenv("TERM", "")
		assert.Equal(t, "cat", GetPager())

		t.Setenv("TERM", "xterm")
		assert.Equal(t, "less", GetPager())
	}

	// TERM is set, JIRA_PAGER is set, PAGER is unset.
	{
		t.Setenv("JIRA_PAGER", "bat")

		t.Setenv("TERM", "dumb")
		assert.Equal(t, "cat", GetPager())

		t.Setenv("TERM", "")
		assert.Equal(t, "cat", GetPager())

		t.Setenv("TERM", "xterm")
		assert.Equal(t, "bat", GetPager())
	}

	// TERM gets precedence if both PAGER and TERM are set.
	{
		t.Setenv("TERM", "")
		t.Setenv("PAGER", "")
		t.Setenv("JIRA_PAGER", "")
		assert.Equal(t, "cat", GetPager())

		t.Setenv("PAGER", "more")
		t.Setenv("TERM", "dumb")
		assert.Equal(t, "cat", GetPager())

		t.Setenv("PAGER", "more")
		t.Setenv("TERM", "xterm")
		assert.Equal(t, "more", GetPager())
	}
}

func TestPagerOutAndWait(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("there is no pager on windows")
	}

	// A fake pager that writes down the arguments it gets.
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	script := "#!/bin/sh\necho \"$*\" > " + argsFile + "\n"
	for _, name := range []string{"less", "bat"} {
		assert.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700))
	}

	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TERM", "xterm")
	t.Setenv("JIRA_PAGER", "")

	cases := []struct {
		name     string
		pager    string
		less     string
		expected string
	}{
		{name: "less without the F option", pager: "less -S", less: "R", expected: "-S"},
		{name: "F option in the LESS variable", pager: "less", less: "FRX", expected: "-+F"},
		{name: "F option in the pager command", pager: "less -FR", less: "", expected: "-FR -+F"},
		{name: "long option", pager: "less --quit-if-one-screen", less: "", expected: "--quit-if-one-screen -+F"},
		{name: "other pager", pager: "bat", less: "FRX", expected: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PAGER", tc.pager)
			t.Setenv("LESS", tc.less)

			assert.NoError(t, PagerOutAndWait("content"))

			args, err := os.ReadFile(argsFile)
			assert.NoError(t, err)
			assert.Equal(t, tc.expected, strings.TrimSpace(string(args)))
		})
	}
}

func TestPagerOutAndWaitWithoutPager(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("there is always a pager on other platforms")
	}

	r, w, err := os.Pipe()
	assert.NoError(t, err)

	stdin := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = stdin })

	done := make(chan error, 1)
	go func() { done <- PagerOutAndWait("content") }()

	select {
	case err := <-done:
		t.Fatalf("returned before ENTER was pressed: %v", err)
	case <-time.After(200 * time.Millisecond):
	}

	_, err = w.WriteString("\n")
	assert.NoError(t, err)
	assert.NoError(t, <-done)
}
