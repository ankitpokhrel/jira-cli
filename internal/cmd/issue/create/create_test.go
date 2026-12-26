package create

import (
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ankitpokhrel/jira-cli/internal/cmdcommon"
)

func TestAskQuestionsRejectsParentFromDifferentProject(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("project.key", "FOO")

	cc := createCmd{
		params: &cmdcommon.CreateParams{
			IssueType:      "Task",
			Summary:        "Test",
			Body:           "Body",
			ParentIssueKey: "BAR-2",
			NoInput:        true,
		},
	}

	err := cc.askQuestions()
	require.Error(t, err)
	assert.Equal(t, "parent epic BAR-2 belongs to project BAR, but issue is being created in FOO", err.Error())
}

func TestAskQuestionsAcceptsParentFromSameProject(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("project.key", "FOO")

	cc := createCmd{
		params: &cmdcommon.CreateParams{
			IssueType:      "Task",
			Summary:        "Test",
			Body:           "Body",
			ParentIssueKey: "FOO-2",
			NoInput:        true,
		},
	}

	err := cc.askQuestions()
	require.NoError(t, err)
	assert.Equal(t, "FOO-2", cc.params.ParentIssueKey)
}

func TestResolveParentIssueKey(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		project   string
		parent    string
		want      string
		wantError string
	}{
		{
			name:    "empty parent",
			project: "FOO",
			parent:  "",
			want:    "",
		},
		{
			name:    "numeric parent uses current project",
			project: "FOO",
			parent:  "2",
			want:    "FOO-2",
		},
		{
			name:    "same project parent",
			project: "FOO",
			parent:  "FOO-2",
			want:    "FOO-2",
		},
		{
			name:    "same project parent is case insensitive",
			project: "foo",
			parent:  "FOO-2",
			want:    "FOO-2",
		},
		{
			name:      "parent from another project",
			project:   "FOO",
			parent:    "BAR-2",
			wantError: "parent epic BAR-2 belongs to project BAR, but issue is being created in FOO",
		},
		{
			name:      "lowercase parent from another project",
			project:   "FOO",
			parent:    "bar-2",
			wantError: "parent epic BAR-2 belongs to project BAR, but issue is being created in FOO",
		},
	}

	for _, tc := range cases {
		tc := tc

		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := resolveParentIssueKey(tc.project, tc.parent)
			if tc.wantError != "" {
				require.EqualError(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
