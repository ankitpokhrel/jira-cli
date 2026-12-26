package api

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ankitpokhrel/jira-cli/pkg/jira"
)

func TestParseRequestMethod(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    string
		wantErr string
	}{
		{
			name: "defaults to GET",
			want: http.MethodGet,
		},
		{
			name: "input defaults to POST",
			args: []string{"--input", "-"},
			want: http.MethodPost,
		},
		{
			name: "explicit method overrides input default",
			args: []string{"--input", "-", "-X", "PUT"},
			want: http.MethodPut,
		},
		{
			name: "accepts HEAD",
			args: []string{"-X", "HEAD"},
			want: http.MethodHead,
		},
		{
			name:    "rejects unsupported method",
			args:    []string{"-X", "OPTIONS"},
			wantErr: "unsupported HTTP method",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := NewCmdAPI()
			require.NoError(t, cmd.Flags().Parse(tt.args))

			got, err := parseRequestMethod(cmd.Flags())
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestParseRequestHeaders(t *testing.T) {
	tests := []struct {
		name    string
		values  []string
		hasBody bool
		want    jira.Header
		wantErr string
	}{
		{
			name: "no headers and no body",
		},
		{
			name:   "trims whitespace and preserves colons in value",
			values: []string{"  X-URL \t: \t https://example.test:8080  "},
			want:   jira.Header{"X-Url": "https://example.test:8080"},
		},
		{
			name: "last repeated header wins",
			values: []string{
				"X-Trace: first",
				"x-trace: second",
			},
			want: jira.Header{"X-Trace": "second"},
		},
		{
			name:    "body defaults content type to JSON",
			hasBody: true,
			want:    jira.Header{"Content-Type": "application/json"},
		},
		{
			name:    "explicit content type overrides body default",
			values:  []string{"content-type: text/plain"},
			hasBody: true,
			want:    jira.Header{"Content-Type": "text/plain"},
		},
		{
			name:    "requires a colon",
			values:  []string{"Accept"},
			wantErr: "invalid header",
		},
		{
			name:    "requires a header name",
			values:  []string{": value"},
			wantErr: "invalid header",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseRequestHeaders(tt.values, tt.hasBody)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestReadRequestBody(t *testing.T) {
	tests := []struct {
		name  string
		input string
		stdin string
		file  bool
		want  string
	}{
		{
			name:  "reads stdin",
			input: "-",
			stdin: `{"summary":"from stdin"}`,
			want:  `{"summary":"from stdin"}`,
		},
		{
			name: "reads file",
			file: true,
			want: `{"summary":"from file"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := tt.input
			if tt.file {
				input = t.TempDir() + "/request.json"
				require.NoError(t, os.WriteFile(input, []byte(tt.want), 0o600))
			}

			got, err := readRequestBody(input, strings.NewReader(tt.stdin))
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(got))
		})
	}
}

func TestWriteResponse(t *testing.T) {
	tests := []struct {
		name    string
		include bool
		silent  bool
		body    string
		want    string
	}{
		{
			name: "body by default",
			body: `{"ok":true}`,
			want: `{"ok":true}`,
		},
		{
			name:    "includes status and headers",
			include: true,
			body:    `{"ok":true}`,
			want:    "HTTP/1.1 200 OK\r\nContent-Length: 11\r\nContent-Type: application/json\r\n\r\n{\"ok\":true}",
		},
		{
			name:   "silent suppresses body",
			silent: true,
			body:   `{"ok":true}`,
		},
		{
			name:    "include and silent prints only status and headers",
			include: true,
			silent:  true,
			body:    `{"ok":true}`,
			want:    "HTTP/1.1 200 OK\r\nContent-Length: 11\r\nContent-Type: application/json\r\n\r\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Proto:      "HTTP/1.1",
				Header: http.Header{
					"Content-Length": {"11"},
					"Content-Type":   {"application/json"},
				},
				Body: io.NopCloser(strings.NewReader(tt.body)),
			}

			var out bytes.Buffer
			require.NoError(t, writeResponse(&out, resp, tt.include, tt.silent))
			assert.Equal(t, tt.want, out.String())
		})
	}
}
