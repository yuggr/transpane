package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMockHandlerModels(t *testing.T) {
	t.Parallel()

	ts := httptest.NewServer(newMockHandler(defaultModel))
	defer ts.Close()

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, ts.URL+"/v1/models", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("GET /v1/models: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}

	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Data) != 1 || body.Data[0].ID != defaultModel {
		t.Fatalf("data = %+v, want single model %q", body.Data, defaultModel)
	}
}

func TestMockHandlerChatCompletions(t *testing.T) {
	t.Parallel()

	ts := httptest.NewServer(newMockHandler(defaultModel))
	defer ts.Close()

	tests := []struct {
		name        string
		payload     string
		wantStatus  int
		wantContent string
	}{
		{
			name:        "single message",
			payload:     `{"messages":[{"role":"user","content":"Hello world"}]}`,
			wantStatus:  http.StatusOK,
			wantContent: "[mock-ja] Hello world",
		},
		{
			name:        "multiple messages uses last",
			payload:     `{"messages":[{"role":"system","content":"translate"},{"role":"user","content":"Check tests"}]}`,
			wantStatus:  http.StatusOK,
			wantContent: "[mock-ja] Check tests",
		},
		{
			name:       "invalid json",
			payload:    `{"messages":`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "empty messages",
			payload:    `{"messages":[]}`,
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(
				context.Background(),
				http.MethodPost,
				ts.URL+"/v1/chat/completions",
				strings.NewReader(tc.payload),
			)
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			resp, err := ts.Client().Do(req)
			if err != nil {
				t.Fatalf("POST /v1/chat/completions: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()

			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.wantStatus)
			}
			if tc.wantStatus != http.StatusOK {
				return
			}

			var body struct {
				Choices []struct {
					FinishReason string `json:"finish_reason"`
					Message      struct {
						Content string `json:"content"`
					} `json:"message"`
				} `json:"choices"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if len(body.Choices) != 1 {
				t.Fatalf("choices len = %d, want 1", len(body.Choices))
			}
			if body.Choices[0].FinishReason != "stop" {
				t.Fatalf("finish_reason = %q, want stop", body.Choices[0].FinishReason)
			}
			if body.Choices[0].Message.Content != tc.wantContent {
				t.Fatalf("content = %q, want %q", body.Choices[0].Message.Content, tc.wantContent)
			}
		})
	}
}

func TestPrepareSandboxAndEnv(t *testing.T) {
	t.Parallel()

	root, err := repoRoot()
	if err != nil {
		t.Fatalf("repoRoot: %v", err)
	}
	baseURL := "http://127.0.0.1:45678/v1"
	sb, err := prepareSandbox(root, baseURL, defaultModel)
	if err != nil {
		t.Fatalf("prepareSandbox: %v", err)
	}
	defer func() { _ = sb.Cleanup() }()

	cfgBytes, err := os.ReadFile(filepath.Join(sb.configHome, "transpane", "config.toml"))
	if err != nil {
		t.Fatalf("read config.toml: %v", err)
	}
	cfg := string(cfgBytes)
	for _, want := range []string{
		"[translation]",
		`base_url = "` + baseURL + `"`,
		`model = "` + defaultModel + `"`,
		`target_lang = "ja"`,
		`form = "polite"`,
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("config.toml missing %q:\n%s", want, cfg)
		}
	}

	cacheInfo, err := os.Stat(sb.cacheHome)
	if err != nil {
		t.Fatalf("stat cache: %v", err)
	}
	if perm := cacheInfo.Mode().Perm(); perm != 0o700 {
		t.Errorf("cache perm = %#o, want 0700", perm)
	}

	srcRoot, err := os.OpenRoot(root)
	if err != nil {
		t.Fatalf("open repo root: %v", err)
	}
	defer func() { _ = srcRoot.Close() }()

	wantCodex, err := srcRoot.ReadFile("testdata/compat/codex_paginated.jsonl")
	if err != nil {
		t.Fatalf("read source codex fixture: %v", err)
	}
	gotCodex, err := os.ReadFile(filepath.Join(sb.codexHome, "sessions", "2026", "11", "25", "rollout-2026-11-25-compat.jsonl"))
	if err != nil {
		t.Fatalf("read sandbox codex fixture: %v", err)
	}
	if !bytes.Equal(gotCodex, wantCodex) {
		t.Errorf("codex fixture mismatch")
	}

	wantClaude, err := srcRoot.ReadFile("testdata/compat/11111111-1111-4111-8111-111111111111.jsonl")
	if err != nil {
		t.Fatalf("read source claude fixture: %v", err)
	}
	gotClaude, err := os.ReadFile(filepath.Join(sb.claudeHome, "projects", "demo", "11111111-1111-4111-8111-111111111111.jsonl"))
	if err != nil {
		t.Fatalf("read sandbox claude fixture: %v", err)
	}
	if !bytes.Equal(gotClaude, wantClaude) {
		t.Errorf("claude fixture mismatch")
	}

	env := sb.Env([]string{
		"PATH=/usr/bin",
		"TERM=xterm-256color",
		"XDG_CONFIG_HOME=/home/user/.config",
		"XDG_CACHE_HOME=/home/user/.cache",
		"CODEX_HOME=/home/user/.codex",
		"CLAUDE_CONFIG_DIR=/home/user/.claude",
	})
	envMap := envSliceToMap(env)
	if envMap["PATH"] != "/usr/bin" || envMap["TERM"] != "xterm-256color" {
		t.Errorf("non-sandbox vars lost: %v", envMap)
	}
	if envMap["XDG_CONFIG_HOME"] != sb.configHome ||
		envMap["XDG_CACHE_HOME"] != sb.cacheHome ||
		envMap["CODEX_HOME"] != sb.codexHome ||
		envMap["CLAUDE_CONFIG_DIR"] != sb.claudeHome {
		t.Errorf("sandbox env mismatch: %v", envMap)
	}
	if countEnvKey(env, "XDG_CONFIG_HOME") != 1 || countEnvKey(env, "CODEX_HOME") != 1 {
		t.Errorf("duplicate sandbox env keys in %v", env)
	}

	rootDir := sb.rootDir
	if err := sb.Cleanup(); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if _, err := os.Stat(rootDir); !os.IsNotExist(err) {
		t.Fatalf("sandbox dir %s still exists after Cleanup (err=%v)", rootDir, err)
	}
}

func TestRunCLISmoke(t *testing.T) {
	t.Parallel()

	root, err := repoRoot()
	if err != nil {
		t.Fatalf("repoRoot: %v", err)
	}

	var calls []transpaneCommand
	var sandboxDir string
	deps := cliDeps{
		repoRoot:    func() (string, error) { return root, nil },
		checkBinary: func(string) error { return nil },
		environ:     func() []string { return []string{"PATH=/usr/bin", "XDG_CONFIG_HOME=/personal"} },
		runCommand: func(ctx context.Context, gotRoot string, env []string, target transpaneCommand, _ io.Reader, _, _ io.Writer) (int, error) {
			if gotRoot != root {
				t.Errorf("root = %q, want %q", gotRoot, root)
			}
			calls = append(calls, target)
			envMap := envSliceToMap(env)
			sandboxDir = filepath.Dir(envMap["XDG_CONFIG_HOME"])

			if target == cmdDoctor {
				cfgBytes, readErr := os.ReadFile(filepath.Join(envMap["XDG_CONFIG_HOME"], "transpane", "config.toml"))
				if readErr != nil {
					t.Fatalf("read sandbox config: %v", readErr)
				}
				baseURL := extractConfigBaseURL(t, string(cfgBytes))
				req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/models", nil)
				if reqErr != nil {
					t.Fatalf("new request: %v", reqErr)
				}
				resp, doErr := http.DefaultClient.Do(req)
				if doErr != nil {
					t.Fatalf("mock server unreachable at %s: %v", baseURL, doErr)
				}
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("mock /models status = %d, want 200", resp.StatusCode)
				}
			}
			return 0, nil
		},
	}

	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"smoke"}, strings.NewReader(""), &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr.String())
	}

	wantCalls := []transpaneCommand{cmdDoctor, cmdSessions, cmdInspectCodex, cmdInspectClaude}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("calls = %v, want %v", calls, wantCalls)
	}
	if sandboxDir == "" {
		t.Fatal("sandbox dir was not recorded")
	}
	if _, err := os.Stat(sandboxDir); !os.IsNotExist(err) {
		t.Fatalf("sandbox dir %s was not cleaned up", sandboxDir)
	}
}

func TestRunCLISmokeStopsOnFailureAndCleansUp(t *testing.T) {
	t.Parallel()

	root, err := repoRoot()
	if err != nil {
		t.Fatalf("repoRoot: %v", err)
	}

	var calls []transpaneCommand
	var sandboxDir string
	deps := cliDeps{
		repoRoot:    func() (string, error) { return root, nil },
		checkBinary: func(string) error { return nil },
		environ:     func() []string { return nil },
		runCommand: func(_ context.Context, _ string, env []string, target transpaneCommand, _ io.Reader, _, _ io.Writer) (int, error) {
			calls = append(calls, target)
			sandboxDir = filepath.Dir(envSliceToMap(env)["XDG_CONFIG_HOME"])
			if target == cmdSessions {
				return 3, nil
			}
			return 0, nil
		},
	}

	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"smoke"}, strings.NewReader(""), &stdout, &stderr, deps)
	if code != 3 {
		t.Fatalf("exit code = %d, want 3", code)
	}
	wantCalls := []transpaneCommand{cmdDoctor, cmdSessions}
	if !reflect.DeepEqual(calls, wantCalls) {
		t.Fatalf("calls = %v, want %v", calls, wantCalls)
	}
	if _, err := os.Stat(sandboxDir); !os.IsNotExist(err) {
		t.Fatalf("sandbox dir %s was not cleaned up after failure", sandboxDir)
	}
}

func TestRunCLITUI(t *testing.T) {
	t.Parallel()

	root, err := repoRoot()
	if err != nil {
		t.Fatalf("repoRoot: %v", err)
	}

	var calls []transpaneCommand
	var sandboxDir string
	deps := cliDeps{
		repoRoot:    func() (string, error) { return root, nil },
		checkBinary: func(string) error { return nil },
		environ:     func() []string { return []string{"TERM=xterm-256color"} },
		runCommand: func(_ context.Context, _ string, env []string, target transpaneCommand, _ io.Reader, _, _ io.Writer) (int, error) {
			calls = append(calls, target)
			envMap := envSliceToMap(env)
			sandboxDir = filepath.Dir(envMap["XDG_CONFIG_HOME"])
			if envMap["TERM"] != "xterm-256color" {
				t.Errorf("TERM = %q, want xterm-256color", envMap["TERM"])
			}
			return 0, nil
		},
	}

	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"tui"}, strings.NewReader(""), &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr.String())
	}
	if !reflect.DeepEqual(calls, []transpaneCommand{cmdTUI}) {
		t.Fatalf("calls = %v, want [%v]", calls, cmdTUI)
	}
	if _, err := os.Stat(sandboxDir); !os.IsNotExist(err) {
		t.Fatalf("sandbox dir %s was not cleaned up", sandboxDir)
	}
}

func TestRunCLIMissingBinaryAndUsage(t *testing.T) {
	t.Parallel()

	root, err := repoRoot()
	if err != nil {
		t.Fatalf("repoRoot: %v", err)
	}

	t.Run("missing binary", func(t *testing.T) {
		deps := cliDeps{
			repoRoot:    func() (string, error) { return root, nil },
			checkBinary: func(string) error { return os.ErrNotExist },
			environ:     func() []string { return nil },
			runCommand: func(_ context.Context, _ string, _ []string, _ transpaneCommand, _ io.Reader, _, _ io.Writer) (int, error) {
				t.Fatal("runCommand should not be called when binary is missing")
				return 0, nil
			},
		}
		var stdout, stderr bytes.Buffer
		code := runCLI(context.Background(), []string{"smoke"}, strings.NewReader(""), &stdout, &stderr, deps)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), "mise run build") {
			t.Fatalf("stderr = %q, want hint mentioning mise run build", stderr.String())
		}
	})

	t.Run("help returns 0", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := runCLI(context.Background(), []string{"--help"}, strings.NewReader(""), &stdout, &stderr, defaultDeps())
		if code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
		if !strings.Contains(stdout.String(), "smoke") || !strings.Contains(stdout.String(), "tui") {
			t.Fatalf("stdout = %q, want usage with smoke and tui", stdout.String())
		}
	})

	for _, args := range [][]string{nil, {"unknown"}, {"smoke", "extra"}} {
		var stdout, stderr bytes.Buffer
		code := runCLI(context.Background(), args, strings.NewReader(""), &stdout, &stderr, defaultDeps())
		if code != 2 {
			t.Fatalf("args=%v: exit code = %d, want 2", args, code)
		}
		if stderr.Len() == 0 {
			t.Fatalf("args=%v: expected usage on stderr", args)
		}
	}
}

func envSliceToMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, entry := range env {
		k, v, ok := strings.Cut(entry, "=")
		if ok {
			m[k] = v
		}
	}
	return m
}

func countEnvKey(env []string, target string) int {
	n := 0
	for _, entry := range env {
		if k, _, ok := strings.Cut(entry, "="); ok && k == target {
			n++
		}
	}
	return n
}

func extractConfigBaseURL(t *testing.T, cfg string) string {
	t.Helper()
	for _, line := range strings.Split(cfg, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "base_url = "); ok {
			return strings.Trim(rest, `"`)
		}
	}
	t.Fatalf("base_url not found in config:\n%s", cfg)
	return ""
}
