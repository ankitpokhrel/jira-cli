package view

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/viper"

	"github.com/ankitpokhrel/jira-cli/api"
	"github.com/ankitpokhrel/jira-cli/pkg/jira"
	"github.com/ankitpokhrel/jira-cli/pkg/tui"
)

// TestIssueListRenderPTY guards theme detection and cached Esc history without losing the original list.
func TestIssueListRenderPTY(t *testing.T) {
	runIssueRenderPTY(t, "list", "", "q")
}

// TestIssueViewRenderPTY exercises cached Esc history, direct quit, and safe output without user configuration.
func TestIssueViewRenderPTY(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("PTY harness requires Darwin or Linux controlling-terminal ioctls")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable: PTY driver uses only Python's standard library")
	}
	cli := filepath.Join(t.TempDir(), "jira")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-o", cli, "./cmd/jira")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build standalone CLI: %v\n%s", err, out)
	}
	for _, scenario := range []struct {
		name, mode, exitKey string
	}{
		{"quit", "view", "q"},
		{"escape", "view", "esc"},
		{"debug", "debug", "q"},
		{"plain", "plain", "q"},
		{"raw", "raw", "q"},
		{"pipe", "pipe", "q"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			runIssueRenderPTY(t, scenario.mode, cli, scenario.exitKey)
		})
	}
}

// TestIssuePasteRenderPTY sends raw bracketed paste through the shared screen for both composer modes.
func TestIssuePasteRenderPTY(t *testing.T) {
	for _, ending := range []string{"lf", "crlf", "cr"} {
		t.Run(ending, func(t *testing.T) {
			runIssueRenderPTY(t, "paste-"+ending, "", "q")
		})
	}
}

func runIssueRenderPTY(t *testing.T, mode, cli, exitKey string) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("PTY harness requires Darwin or Linux controlling-terminal ioctls")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable: PTY driver uses only Python's standard library")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("could not locate the PTY driver")
	}
	driver := filepath.Join(filepath.Dir(sourceFile), "issues_pty_driver.py")
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, driver, "--mode", mode, "--exit-key", exitKey,
		"--jira-binary", cli, "--", binary,
		"-test.run=^TestIssueListRenderPTYHelper$", "-test.count=1", "-test.timeout=30s")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("PTY regression: %v\n%s", err, out)
	}
	t.Log(strings.TrimSpace(string(out)))
}

// TestIssueListRenderPTYHelper runs only as the driver child. Standalone commands
// use an isolated synthetic config; no user credentials or external Jira are involved.
func TestIssueListRenderPTYHelper(t *testing.T) {
	if os.Getenv("JIRA_CLI_RENDER_PTY_HELPER") != "1" {
		t.Skip("child fixture; run TestIssueListRenderPTY or issues_pty_driver.py -- <test binary> -test.run=^TestIssueListRenderPTYHelper$")
	}
	if _, present := os.LookupEnv("GLAMOUR_STYLE"); present {
		t.Fatal("fixture requires unset GLAMOUR_STYLE, not a forced dark style")
	}
	if tui.IsNotTTY() || tui.IsDumbTerminal() {
		t.Fatal("fixture requires raw stdout attached to a real terminal")
	}
	mode := os.Getenv("JIRA_CLI_RENDER_PTY_MODE")
	switch mode {
	case "paste-lf", "paste-crlf", "paste-cr":
		runIssuePastePTY(t)
		return
	case "list", "view", "debug", "plain", "raw", "pipe":
	default:
		t.Fatalf("unknown PTY fixture mode %q", mode)
	}
	viper.Reset()
	defer viper.Reset()
	var mu sync.Mutex
	counts := make(map[string]int)
	server := httptest.NewServer(issueRenderPTYHandler(t, mode, &mu, counts))
	defer server.Close()
	if mode == "list" {
		viper.Set("installation", jira.InstallationTypeCloud)
		viper.Set("server", server.URL)
		viper.Set("login", "fixture@example.invalid")
		viper.Set("api_token", "synthetic-not-a-credential")
		viper.Set("auth_type", string(jira.AuthTypeBasic))
		api.Client(jira.Config{Server: server.URL, Login: "fixture@example.invalid", APIToken: "synthetic-not-a-credential"})
		list := IssueList{
			Project: "FIRST", Server: server.URL,
			Data:       []*jira.Issue{{Key: "FIRST-1", Fields: jira.IssueFields{Summary: "ROOTLISTREADY"}}},
			Display:    DisplayFormat{Columns: []string{"key", "summary"}},
			FooterText: "ROOTLISTSTATE",
		}
		if err := list.Render(); err != nil {
			t.Fatal(err)
		}
	} else {
		runIssueViewPTYCommand(t, mode, server.URL)
	}
	mu.Lock()
	defer mu.Unlock()
	checkIssueRenderPTYRequests(t, mode, counts)
}

func runIssuePastePTY(t *testing.T) {
	t.Helper()
	const draft = "PASTELOG /c/r/q\nhost=worker.example.invalid\n  status: SENTINEL\n\tindented /c/r/q\n\n\n```text\n  line-one / c r q\n\tline-two\n```\nPASTEEND"
	var mu sync.Mutex
	counts := map[string]int{"comment": 0, "reply": 0}
	submit := func(kind, body string) error {
		mu.Lock()
		defer mu.Unlock()
		counts[kind]++
		if counts[kind] != 1 {
			return fmt.Errorf("duplicate synthetic %s submission", kind)
		}
		if body != draft {
			return fmt.Errorf("synthetic %s draft = %q, want %q", kind, body, draft)
		}
		permission, err := os.ReadFile(os.Getenv("JIRA_CLI_RENDER_PTY_SUBMIT_FILE"))
		if err != nil {
			return fmt.Errorf("synthetic %s callback before explicit CtrlS: %w", kind, err)
		}
		if string(permission) != kind {
			return fmt.Errorf("synthetic %s callback without explicit CtrlS", kind)
		}
		return nil
	}
	view := tui.DetailView{
		Title: "PASTE-1",
		Load: func() (tui.DetailContent, error) {
			mu.Lock()
			defer mu.Unlock()
			return tui.DetailContent{
				Text: fmt.Sprintf("PASTEREADY comment=%d reply=%d", counts["comment"], counts["reply"]),
				ReplyTargets: []tui.ReplyTarget{{
					ID: "PASTEROOT", Author: "Synthetic", Preview: "PASTETHREAD",
				}},
			}, nil
		},
		SubmitComment: func(body string) error { return submit("comment", body) },
		SubmitReply: func(rootID, body string) error {
			if rootID != "PASTEROOT" {
				return fmt.Errorf("synthetic reply root = %q, want PASTEROOT", rootID)
			}
			return submit("reply", body)
		},
	}
	if err := tui.RunDetail(view); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if counts["comment"] != 1 || counts["reply"] != 1 {
		t.Fatalf("synthetic submission counts = %v, want comment:1 reply:1", counts)
	}
}

func issueRenderPTYHandler(t *testing.T, mode string, mu *sync.Mutex, counts map[string]int) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if mode == "debug" && r.Method == http.MethodPost && r.URL.Path == "/rest/api/2/issue/SECOND-3/comment" {
			var comment struct {
				Body string `json:"body"`
			}
			if err := json.NewDecoder(r.Body).Decode(&comment); err != nil {
				t.Errorf("decode synthetic comment: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if comment.Body != "PTYDEBUGDRAFTNOTREAL" {
				t.Error("comment body differs from the explicit synthetic draft")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			login, token, ok := r.BasicAuth()
			if !ok || login != "fixture@example.invalid" || token != "synthetic-not-a-credential" {
				t.Error("comment did not use isolated synthetic credentials")
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			mu.Lock()
			counts["POST SECOND-3/comment"]++
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			return
		}
		if r.Method != http.MethodGet {
			t.Errorf("fixture forbids %s requests", r.Method)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		key := strings.TrimPrefix(r.URL.Path, "/rest/api/3/issue/")
		if r.URL.Path != "/rest/api/3/issue/"+key || (key != "FIRST-1" && key != "SECOND-2" && key != "SECOND-3") {
			t.Error("request outside synthetic issue endpoints")
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		counts[key]++
		count := counts[key]
		mu.Unlock()
		summary, body := "SELECTEDTITLE", "SELECTEDBODY"
		if key == "SECOND-2" {
			summary, body = "NAVIGATEDTITLE", "NAVIGATEDBODY"
			if count > 1 {
				summary, body = "REFRESHEDTITLE", "REFRESHEDBODY"
			}
		}
		if key == "SECOND-3" {
			summary, body = "NUMERICTITLE", "NUMERICBODY"
			if count > 1 {
				summary, body = "NUMERICREFRESHEDTITLE", "NUMERICREFRESHEDBODY"
			}
			if count > 2 {
				summary, body = "POSTEDTITLE", "POSTEDBODY"
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"key": key,
			"fields": map[string]any{
				"summary": summary,
				"description": map[string]any{
					"version": 1, "type": "doc",
					"content": []any{map[string]any{
						"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": body}},
					}},
				},
				"comment": map[string]any{"total": 0, "comments": []any{}},
			},
		}); err != nil {
			t.Errorf("encode synthetic issue: %v", err)
		}
	}
}

func checkIssueRenderPTYRequests(t *testing.T, mode string, counts map[string]int) {
	t.Helper()
	// Esc restores snapshots without adding reads to forward navigation and explicit reloads.
	want := map[string]int{"FIRST-1": 1}
	if mode == "list" || mode == "view" || mode == "debug" {
		want["SECOND-2"] = 2
	}
	if mode == "view" || mode == "debug" {
		want["SECOND-3"] = 2
	}
	if mode == "debug" {
		want["SECOND-3"]++
		want["POST SECOND-3/comment"] = 1
	}
	if len(counts) != len(want) {
		t.Errorf("request counts = %v, want %v", counts, want)
	}
	for key, count := range want {
		if counts[key] != count {
			t.Errorf("%s count = %d, want %d; all counts = %v", key, counts[key], count, counts)
		}
	}
}

func runIssueViewPTYCommand(t *testing.T, mode, server string) {
	t.Helper()
	cli := os.Getenv("JIRA_CLI_RENDER_PTY_CLI")
	if cli == "" {
		t.Fatal("standalone fixture requires an explicit CLI binary")
	}
	config, err := json.Marshal(map[string]any{
		"installation": jira.InstallationTypeCloud, "server": server,
		"login": "fixture@example.invalid", "auth_type": string(jira.AuthTypeBasic),
		"project": map[string]string{"key": "FIRST"},
	})
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(configPath, config, 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--config", configPath, "issue", "view", "FIRST-1"}
	if mode == "plain" || mode == "raw" {
		args = append(args, "--"+mode)
	}
	if mode == "debug" {
		args = append(args, "--debug")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cli, args...)
	cmd.Env = append(os.Environ(), "JIRA_API_TOKEN=synthetic-not-a-credential")
	cmd.Stdin, cmd.Stderr = os.Stdin, os.Stderr
	if mode != "pipe" {
		cmd.Stdout = os.Stdout
		if err := cmd.Run(); err != nil {
			t.Fatalf("standalone %s: %v", mode, err)
		}
		return
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("redirected standalone output: %v", err)
	}
	if !strings.Contains(string(out), "SELECTEDTITLE") || !strings.Contains(string(out), "SELECTEDBODY") {
		t.Fatalf("redirected output missing synthetic issue: %q", out)
	}
	if _, err := os.Stdout.Write(out); err != nil {
		t.Fatal(err)
	}
}
