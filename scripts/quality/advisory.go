package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func cmdAdvisoryLint(args []string, stdout, stderr io.Writer, run cmdRunner) int {
	repo, err := repoRoot()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "advisory lint: %v\n", err)
		return 2
	}
	root := repo
	if len(args) > 0 && args[0] != "" {
		root = args[0]
	}
	configPath := os.Getenv("QUALITY_ADVISORY_CONFIG")
	if configPath == "" {
		configPath = filepath.Join(repo, ".golangci-advisory.yml")
	}

	res, err := run(root, nil, "golangci-lint", "run", "-c", configPath, "./...")
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "advisory lint: golangci-lint failed: %v\n", err)
		return 2
	}
	combined := strings.TrimRight(res.stdout+res.stderr, "\n")

	switch res.exitCode {
	case 0:
		output := "advisory lint: no findings"
		_, _ = fmt.Fprintln(stdout, output)
		if sumErr := appendStepSummary("### Advisory lint (non-blocking)\n\nNo advisory findings.\n\n"); sumErr != nil {
			_, _ = fmt.Fprintf(stderr, "advisory lint: step summary: %v\n", sumErr)
			return 2
		}
		return 0
	case 1:
		// golangci-lint exits 1 when it reports issues; advisory findings are non-blocking.
		_, _ = fmt.Fprintln(stdout, combined)
		summary := fmt.Sprintf("### Advisory lint (non-blocking)\n\n```text\n%s\n```\n\n", combined)
		if sumErr := appendStepSummary(summary); sumErr != nil {
			_, _ = fmt.Fprintf(stderr, "advisory lint: step summary: %v\n", sumErr)
			return 2
		}
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "advisory lint: golangci-lint failed (exit %d)\n%s\n", res.exitCode, combined)
		return res.exitCode
	}
}
