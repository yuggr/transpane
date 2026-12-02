package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type sandbox struct {
	rootDir    string
	configHome string
	cacheHome  string
	codexHome  string
	claudeHome string
}

func prepareSandbox(repoRoot, baseURL, model string) (*sandbox, error) {
	workDir, err := os.MkdirTemp("", "transpane-verify-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(workDir)
		}
	}()

	srcRoot, err := os.OpenRoot(repoRoot)
	if err != nil {
		return nil, fmt.Errorf("open repo root: %w", err)
	}
	defer func() { _ = srcRoot.Close() }()

	dstRoot, err := os.OpenRoot(workDir)
	if err != nil {
		return nil, fmt.Errorf("open sandbox root: %w", err)
	}
	defer func() { _ = dstRoot.Close() }()

	if err := createSandboxDirs(dstRoot); err != nil {
		return nil, err
	}
	configBody := fmt.Sprintf(
		"[translation]\nbase_url = %q\nmodel = %q\ntarget_lang = \"ja\"\nform = \"polite\"\n",
		baseURL,
		model,
	)
	if err := populateSandboxFiles(srcRoot, dstRoot, configBody); err != nil {
		return nil, err
	}

	cleanup = false
	return &sandbox{
		rootDir:    workDir,
		configHome: filepath.Join(workDir, "config"),
		cacheHome:  filepath.Join(workDir, "cache"),
		codexHome:  filepath.Join(workDir, "codex"),
		claudeHome: filepath.Join(workDir, "claude"),
	}, nil
}

func createSandboxDirs(dst *os.Root) error {
	if err := dst.MkdirAll("config/transpane", 0o700); err != nil {
		return fmt.Errorf("mkdir config: %w", err)
	}
	if err := dst.MkdirAll("cache", 0o700); err != nil {
		return fmt.Errorf("mkdir cache: %w", err)
	}
	if err := dst.Chmod("cache", 0o700); err != nil {
		return fmt.Errorf("chmod cache: %w", err)
	}
	if err := dst.MkdirAll("codex/sessions/2026/11/25", 0o700); err != nil {
		return fmt.Errorf("mkdir codex: %w", err)
	}
	if err := dst.MkdirAll("claude/projects/demo", 0o700); err != nil {
		return fmt.Errorf("mkdir claude: %w", err)
	}
	return nil
}

func populateSandboxFiles(src, dst *os.Root, configBody string) error {
	codexData, err := src.ReadFile("testdata/compat/codex_paginated.jsonl")
	if err != nil {
		return fmt.Errorf("read codex fixture: %w", err)
	}
	claudeData, err := src.ReadFile("testdata/compat/11111111-1111-4111-8111-111111111111.jsonl")
	if err != nil {
		return fmt.Errorf("read claude fixture: %w", err)
	}
	if err := dst.WriteFile("config/transpane/config.toml", []byte(configBody), 0o600); err != nil {
		return fmt.Errorf("write config.toml: %w", err)
	}
	if err := dst.WriteFile("codex/sessions/2026/11/25/rollout-2026-11-25-compat.jsonl", codexData, 0o600); err != nil {
		return fmt.Errorf("write codex fixture: %w", err)
	}
	if err := dst.WriteFile("claude/projects/demo/11111111-1111-4111-8111-111111111111.jsonl", claudeData, 0o600); err != nil {
		return fmt.Errorf("write claude fixture: %w", err)
	}
	return nil
}

func (s *sandbox) Env(baseEnv []string) []string {
	env := make([]string, 0, len(baseEnv)+4)
	for _, entry := range baseEnv {
		if isSandboxEnvKey(entry) {
			continue
		}
		env = append(env, entry)
	}
	return append(env,
		"XDG_CONFIG_HOME="+s.configHome,
		"XDG_CACHE_HOME="+s.cacheHome,
		"CODEX_HOME="+s.codexHome,
		"CLAUDE_CONFIG_DIR="+s.claudeHome,
	)
}

func (s *sandbox) Cleanup() error {
	if s == nil || s.rootDir == "" {
		return nil
	}
	return os.RemoveAll(s.rootDir)
}

func isSandboxEnvKey(entry string) bool {
	key, _, ok := strings.Cut(entry, "=")
	if !ok {
		return false
	}
	switch key {
	case "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR":
		return true
	default:
		return false
	}
}
