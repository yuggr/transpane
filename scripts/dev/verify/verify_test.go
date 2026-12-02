package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const verifyHelperEnv = "TRANSPANE_VERIFY_TEST_HELPER"

func TestMain(m *testing.M) {
	switch os.Getenv(verifyHelperEnv) {
	case "trap-sigterm":
		runTrapSIGTERMHelper()
	case "ignore-sigterm":
		runIgnoreSIGTERMHelper()
	}
	os.Exit(m.Run())
}

func runTrapSIGTERMHelper() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGTERM)
	_, _ = fmt.Fprintln(os.Stdout, "ready")
	<-ch
	_, _ = fmt.Fprintln(os.Stdout, "caught SIGTERM")
	os.Exit(0)
}

func runIgnoreSIGTERMHelper() {
	signal.Ignore(syscall.SIGTERM)
	_, _ = fmt.Fprintln(os.Stdout, "ready")
	select {}
}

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

	baseURL := "http://127.0.0.1:45678/v1"
	sb, err := prepareSandbox(baseURL, defaultModel)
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

	gotCodex, err := os.ReadFile(filepath.Join(sb.codexHome, "sessions", "2026", "11", "25", "rollout-2026-11-25-compat.jsonl"))
	if err != nil {
		t.Fatalf("read sandbox codex fixture: %v", err)
	}
	if !bytes.Equal(gotCodex, codexFixture) || !strings.Contains(string(gotCodex), `"compat-codex"`) {
		t.Errorf("codex fixture mismatch")
	}

	gotClaude, err := os.ReadFile(filepath.Join(sb.claudeHome, "projects", "demo", "11111111-1111-4111-8111-111111111111.jsonl"))
	if err != nil {
		t.Fatalf("read sandbox claude fixture: %v", err)
	}
	if !bytes.Equal(gotClaude, claudeFixture) || !strings.Contains(string(gotClaude), `"11111111-1111-4111-8111-111111111111"`) {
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

func TestDefaultCheckBinary(t *testing.T) {
	t.Parallel()

	missingRoot := t.TempDir()
	if err := defaultCheckBinary(missingRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing binary err = %v, want os.ErrNotExist", err)
	}

	dirRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dirRoot, "dist", "transpane"), 0o700); err != nil {
		t.Fatalf("mkdir dist/transpane: %v", err)
	}
	if err := defaultCheckBinary(dirRoot); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("directory binary err = %v, want non-NotExist error", err)
	}

	fileRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(fileRoot, "dist"), 0o700); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}
	if err := os.WriteFile(filepath.Join(fileRoot, "dist", "transpane"), []byte("bin"), 0o600); err != nil {
		t.Fatalf("write dist/transpane: %v", err)
	}
	if err := defaultCheckBinary(fileRoot); err != nil {
		t.Fatalf("regular binary err = %v, want nil", err)
	}
}

func symlinkTestHelperBinary(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	fakeRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(fakeRoot, "dist"), 0o700); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}
	if err := os.Symlink(exe, filepath.Join(fakeRoot, "dist", "transpane")); err != nil {
		t.Fatalf("symlink test helper: %v", err)
	}
	return fakeRoot
}

func TestDefaultRunCommandGracefulSIGTERM(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	fakeRoot := symlinkTestHelperBinary(t)
	stdout := newReadyBuffer()
	var stderr bytes.Buffer
	env := append(os.Environ(), verifyHelperEnv+"=trap-sigterm")

	type cmdResult struct {
		code int
		err  error
	}
	done := make(chan cmdResult, 1)
	go func() {
		code, err := defaultRunCommand(ctx, fakeRoot, env, cmdTUI, strings.NewReader(""), stdout, &stderr)
		done <- cmdResult{code: code, err: err}
	}()

	select {
	case <-stdout.ready:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatalf("helper did not become ready (stdout=%q stderr=%q)", stdout.String(), stderr.String())
	}

	cancel()
	res := <-done
	if res.err != nil {
		t.Fatalf("defaultRunCommand err = %v, want nil (stderr=%q)", res.err, stderr.String())
	}
	if res.code != 0 {
		t.Fatalf("exit code = %d, want 0 (stdout=%q stderr=%q)", res.code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "caught SIGTERM") {
		t.Fatalf("stdout = %q, want caught SIGTERM", stdout.String())
	}
}

func TestRunPreparedCmdSignalExitCode(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	fakeRoot := symlinkTestHelperBinary(t)
	stdout := newReadyBuffer()
	var stderr bytes.Buffer
	cmd, err := buildTranspaneCmd(ctx, cmdTUI)
	if err != nil {
		t.Fatalf("buildTranspaneCmd: %v", err)
	}
	env := append(os.Environ(), verifyHelperEnv+"=ignore-sigterm")
	configureTranspaneCmd(cmd, fakeRoot, env, strings.NewReader(""), stdout, &stderr)
	cmd.WaitDelay = 150 * time.Millisecond

	type cmdResult struct {
		code int
		err  error
	}
	done := make(chan cmdResult, 1)
	go func() {
		code, err := runPreparedCmd(cmd)
		done <- cmdResult{code: code, err: err}
	}()

	select {
	case <-stdout.ready:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatalf("helper did not become ready (stdout=%q stderr=%q)", stdout.String(), stderr.String())
	}

	cancel()
	res := <-done
	if res.err != nil {
		t.Fatalf("runPreparedCmd err = %v, want nil (stderr=%q)", res.err, stderr.String())
	}
	wantCode := 128 + int(syscall.SIGKILL)
	if res.code != wantCode {
		t.Fatalf("exit code = %d, want %d", res.code, wantCode)
	}
}

func TestRunCLISmokeIntegration(t *testing.T) {
	t.Parallel()

	repo, err := repoRoot()
	if err != nil {
		t.Fatalf("repoRoot: %v", err)
	}

	fakeRoot := t.TempDir()
	buildCmd := exec.CommandContext(context.Background(), "go", "install", "./cmd/transpane")
	buildCmd.Dir = repo
	buildCmd.Env = append(os.Environ(), "GOBIN="+filepath.Join(fakeRoot, "dist"))
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go install ./cmd/transpane: %v\n%s", err, out)
	}

	deps := cliDeps{
		repoRoot:    func() (string, error) { return fakeRoot, nil },
		checkBinary: defaultCheckBinary,
		runCommand:  defaultRunCommand,
		environ:     os.Environ,
	}

	var stdout, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"smoke"}, strings.NewReader(""), &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("smoke exit code = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}

	got := stdout.String()
	for _, want := range []string{
		"==> ./dist/transpane doctor",
		"[OK] モデル " + defaultModel + " が見つかりました",
		"==> ./dist/transpane sessions",
		"compat-codex",
		"11111111-1111-4111-8111-111111111111",
		"==> ./dist/transpane inspect --session codex:compat-codex",
		"抽出数: 3",
		"==> ./dist/transpane inspect --session claude:11111111-1111-4111-8111-111111111111",
		"抽出数: 2",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("smoke output missing %q:\n%s", want, got)
		}
	}
}

type readyBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	ready chan struct{}
	once  sync.Once
}

func newReadyBuffer() *readyBuffer {
	return &readyBuffer{ready: make(chan struct{})}
}

func (b *readyBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	n, err := b.buf.Write(p)
	if strings.Contains(b.buf.String(), "ready\n") {
		b.once.Do(func() { close(b.ready) })
	}
	b.mu.Unlock()
	return n, err
}

func (b *readyBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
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
