package delete

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSetIssueKeyWithoutTerminal(t *testing.T) {
	f, err := os.Open(os.DevNull)
	assert.NoError(t, err)
	defer func() { _ = f.Close() }()

	old := os.Stdin
	os.Stdin = f
	defer func() { os.Stdin = old }()

	mc := deleteCmd{params: &deleteParams{}}

	err = mc.setIssueKey("")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "non-interactive")
}
