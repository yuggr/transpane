package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type fileLineCount struct {
	Lines int
	Path  string
}

type fileLinesResult struct {
	Maximum int
	Over400 []fileLineCount
	Over600 []fileLineCount
}

func isProductionGo(relPath string) bool {
	cleaned := filepath.ToSlash(relPath)
	if !strings.HasSuffix(cleaned, ".go") || strings.HasSuffix(cleaned, "_test.go") {
		return false
	}
	if !strings.HasPrefix(cleaned, "cmd/") && !strings.HasPrefix(cleaned, "internal/") {
		return false
	}
	for _, part := range strings.Split(cleaned, "/") {
		if part == "vendor" || part == "testdata" {
			return false
		}
	}
	return true
}

func countLinesText(text string) int {
	if text == "" {
		return 0
	}
	lines := strings.Split(text, "\n")
	if strings.HasSuffix(text, "\n") {
		lines = lines[:len(lines)-1]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return len(lines)
}

func measureFileLines(root string) (fileLinesResult, error) {
	var result fileLinesResult
	r, err := os.OpenRoot(root)
	if err != nil {
		return result, &measurementError{msg: fmt.Sprintf("open root %s: %v", root, err)}
	}
	defer func() { _ = r.Close() }()

	for _, dir := range []string{"cmd", "internal"} {
		info, statErr := r.Stat(dir)
		if statErr != nil || !info.IsDir() {
			return result, &measurementError{msg: fmt.Sprintf("%s/ is missing under %s", dir, root)}
		}
		if err := walkProductionDir(r, dir, &result); err != nil {
			return result, err
		}
	}
	sortFileLineCounts(result.Over400)
	sortFileLineCounts(result.Over600)
	return result, nil
}

func walkProductionDir(r *os.Root, dir string, result *fileLinesResult) error {
	return fs.WalkDir(r.FS(), dir, func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return &measurementError{msg: fmt.Sprintf("walk %s: %v", rel, walkErr)}
		}
		if d.IsDir() {
			name := d.Name()
			if name == "vendor" || name == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !isProductionGo(rel) {
			return nil
		}
		raw, err := r.ReadFile(rel)
		if err != nil {
			return &measurementError{msg: fmt.Sprintf("read %s: %v", rel, err)}
		}
		recordFileLineCount(result, rel, countLinesText(string(raw)))
		return nil
	})
}

func recordFileLineCount(result *fileLinesResult, rel string, count int) {
	if count > result.Maximum {
		result.Maximum = count
	}
	if count > 600 {
		result.Over600 = append(result.Over600, fileLineCount{Lines: count, Path: rel})
	} else if count > 400 {
		result.Over400 = append(result.Over400, fileLineCount{Lines: count, Path: rel})
	}
}

func sortFileLineCounts(items []fileLineCount) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Lines != items[j].Lines {
			return items[i].Lines > items[j].Lines
		}
		return items[i].Path < items[j].Path
	})
}

func cmdFileLines(args []string, stdout, stderr io.Writer) int {
	root, err := repoRoot()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "file-length check: %v\n", err)
		return 2
	}
	if len(args) > 0 && args[0] != "" {
		root = args[0]
	}

	result, err := measureFileLines(root)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "file-length check: %v\n", err)
		return 2
	}

	report := fmt.Sprintf(
		"file length (production Go, trailing blank lines excluded): %d file(s) >400, %d file(s) >600",
		len(result.Over400),
		len(result.Over600),
	)
	_, _ = fmt.Fprintln(stdout, report)
	printFileLineSection(stdout, "WARN: >400 lines", result.Over400)
	printFileLineSection(stdout, "DESIGN REVIEW: >600 lines", result.Over600)

	if sumErr := appendStepSummary(formatFileLinesSummary(report, result)); sumErr != nil {
		_, _ = fmt.Fprintf(stderr, "file-length check: step summary: %v\n", sumErr)
		return 2
	}
	return 0
}

func printFileLineSection(w io.Writer, heading string, items []fileLineCount) {
	if len(items) == 0 {
		return
	}
	_, _ = fmt.Fprintln(w, heading)
	for _, item := range items {
		_, _ = fmt.Fprintf(w, "%d\t%s\n", item.Lines, item.Path)
	}
}

func formatFileLinesSummary(report string, result fileLinesResult) string {
	var b strings.Builder
	b.WriteString("### File length (non-blocking)\n\n")
	b.WriteString(report)
	b.WriteString("\n\n")
	appendFileLineTable(&b, "", result.Over400)
	appendFileLineTable(&b, "**Design review required (>600 lines):**\n\n", result.Over600)
	return b.String()
}

func appendFileLineTable(b *strings.Builder, prefix string, items []fileLineCount) {
	if len(items) == 0 {
		return
	}
	b.WriteString(prefix)
	b.WriteString("| lines | file |\n|---:|---|\n")
	for _, item := range items {
		_, _ = fmt.Fprintf(b, "| %d | `%s` |\n", item.Lines, item.Path)
	}
	b.WriteString("\n")
}
