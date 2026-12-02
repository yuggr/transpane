// Command verify runs Transpane against synthetic transcript fixtures and an
// ephemeral local OpenAI-compatible mock server in an isolated temporary
// directory.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

const childWaitDelay = 3 * time.Second

type transpaneCommand int

const (
	cmdDoctor transpaneCommand = iota
	cmdSessions
	cmdInspectCodex
	cmdInspectClaude
	cmdTUI
)

type smokeStep struct {
	label   string
	command transpaneCommand
}

var smokeSteps = []smokeStep{
	{label: "doctor", command: cmdDoctor},
	{label: "sessions", command: cmdSessions},
	{label: "inspect --session codex:compat-codex", command: cmdInspectCodex},
	{label: "inspect --session claude:11111111-1111-4111-8111-111111111111", command: cmdInspectClaude},
}

type (
	commandRunner func(ctx context.Context, root string, env []string, target transpaneCommand, stdin io.Reader, stdout, stderr io.Writer) (int, error)
	binaryChecker func(root string) error
)

type cliDeps struct {
	repoRoot    func() (string, error)
	checkBinary binaryChecker
	runCommand  commandRunner
	environ     func() []string
}

func defaultDeps() cliDeps {
	return cliDeps{
		repoRoot:    repoRoot,
		checkBinary: defaultCheckBinary,
		runCommand:  defaultRunCommand,
		environ:     os.Environ,
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := runCLI(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr, defaultDeps())
	stop()
	os.Exit(code)
}

func runCLI(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, deps cliDeps) int {
	if len(args) != 1 {
		printUsage(stderr)
		return 2
	}
	switch args[0] {
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	case "smoke":
		return runSmoke(ctx, stdin, stdout, stderr, deps)
	case "tui":
		return runTUI(ctx, stdin, stdout, stderr, deps)
	default:
		_, _ = fmt.Fprintf(stderr, "verify: unknown subcommand %q\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "usage: go run ./scripts/dev/verify <smoke|tui>")
	_, _ = fmt.Fprintln(w, "  smoke  Run doctor, sessions, and inspect against synthetic fixtures and a local mock server.")
	_, _ = fmt.Fprintln(w, "  tui    Launch ./dist/transpane in an isolated temporary environment with a local mock server.")
}

func runSmoke(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, deps cliDeps) int {
	return withVerifyEnv(ctx, deps, stderr, func(root string, env []string) int {
		for _, step := range smokeSteps {
			if ctx.Err() != nil {
				return 1
			}
			_, _ = fmt.Fprintf(stdout, "==> ./dist/transpane %s\n", step.label)
			code, err := deps.runCommand(ctx, root, env, step.command, stdin, stdout, stderr)
			if err != nil {
				_, _ = fmt.Fprintf(stderr, "verify: %s: %v\n", step.label, err)
				return 1
			}
			if code != 0 {
				return code
			}
			if ctx.Err() != nil {
				return 1
			}
		}
		return 0
	})
}

func runTUI(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, deps cliDeps) int {
	return withVerifyEnv(ctx, deps, stderr, func(root string, env []string) int {
		code, err := deps.runCommand(ctx, root, env, cmdTUI, stdin, stdout, stderr)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "verify: tui: %v\n", err)
			return 1
		}
		return code
	})
}

func withVerifyEnv(ctx context.Context, deps cliDeps, stderr io.Writer, fn func(root string, env []string) int) int {
	root, err := deps.repoRoot()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "verify: %v\n", err)
		return 1
	}
	if err := deps.checkBinary(root); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			_, _ = fmt.Fprintln(stderr, "dist/transpane が見つかりません。先に mise run build を実行してください")
			return 1
		}
		_, _ = fmt.Fprintf(stderr, "verify: dist/transpane: %v\n", err)
		return 1
	}

	srv, err := startMockServer(ctx, defaultListenAddr, defaultModel)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "verify: start mock server: %v\n", err)
		return 1
	}
	defer func() {
		if closeErr := srv.Close(ctx); closeErr != nil {
			_, _ = fmt.Fprintf(stderr, "verify: close mock server: %v\n", closeErr)
		}
	}()

	sb, err := prepareSandbox(srv.BaseURL(), defaultModel)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "verify: prepare sandbox: %v\n", err)
		return 1
	}
	defer func() {
		if cleanErr := sb.Cleanup(); cleanErr != nil {
			_, _ = fmt.Fprintf(stderr, "verify: cleanup sandbox: %v\n", cleanErr)
		}
	}()

	return fn(root, sb.Env(deps.environ()))
}

func defaultCheckBinary(root string) error {
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()

	info, err := r.Stat("dist/transpane")
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("dist/transpane is a directory")
	}
	return nil
}

func buildTranspaneCmd(ctx context.Context, target transpaneCommand) (*exec.Cmd, error) {
	switch target {
	case cmdDoctor:
		return exec.CommandContext(ctx, "./dist/transpane", "doctor"), nil
	case cmdSessions:
		return exec.CommandContext(ctx, "./dist/transpane", "sessions"), nil
	case cmdInspectCodex:
		return exec.CommandContext(ctx, "./dist/transpane", "inspect", "--session", "codex:compat-codex"), nil
	case cmdInspectClaude:
		return exec.CommandContext(ctx, "./dist/transpane", "inspect", "--session", "claude:11111111-1111-4111-8111-111111111111"), nil
	case cmdTUI:
		return exec.CommandContext(ctx, "./dist/transpane"), nil
	default:
		return nil, fmt.Errorf("unknown transpane command: %d", target)
	}
}

func configureTranspaneCmd(cmd *exec.Cmd, root string, env []string, stdin io.Reader, stdout, stderr io.Writer) {
	cmd.Dir = root
	cmd.Env = env
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Cancel = func() error {
		return cmd.Process.Signal(syscall.SIGTERM)
	}
	cmd.WaitDelay = childWaitDelay
}

func runPreparedCmd(cmd *exec.Cmd) (int, error) {
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitCodeFromError(exitErr), nil
		}
		if errors.Is(err, context.Canceled) && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 0 {
			return 0, nil
		}
		return 1, err
	}
	return 0, nil
}

func exitCodeFromError(exitErr *exec.ExitError) int {
	if code := exitErr.ExitCode(); code >= 0 {
		return code
	}
	if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return 1
}

func defaultRunCommand(ctx context.Context, root string, env []string, target transpaneCommand, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	cmd, err := buildTranspaneCmd(ctx, target)
	if err != nil {
		return 1, err
	}
	configureTranspaneCmd(cmd, root, env, stdin, stdout, stderr)
	return runPreparedCmd(cmd)
}

func repoRoot() (string, error) {
	if _, file, _, ok := runtime.Caller(0); ok {
		root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			return root, nil
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	cur := wd
	for {
		if _, err := os.Stat(filepath.Join(cur, "go.mod")); err == nil {
			return cur, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("cannot locate repository root from %s", wd)
		}
		cur = parent
	}
}
