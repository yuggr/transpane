package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
)

const omenVersionPin = "5.1.0"

type measurementError struct {
	msg string
}

func (e *measurementError) Error() string { return e.msg }

type funcKey struct {
	path string
	name string
}

type complexityResult struct {
	functions int
	maximum   int
	p95       int
	total     int
	over15    int
	entries   map[funcKey]int
}

type clonesResult struct {
	groups          int
	duplicatedLines int
	longest         int
}

type omenReportOptions struct {
	base    string
	head    string
	repo    string
	baseSHA string
	headSHA string
}

func cmdOmenReport(args []string, stdout, stderr io.Writer, run cmdRunner) int {
	fs := flag.NewFlagSet("omen-report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var opts omenReportOptions
	fs.StringVar(&opts.base, "base", "", "base source tree")
	fs.StringVar(&opts.head, "head", "", "head source tree")
	fs.StringVar(&opts.repo, "repo", ".", "git checkout for omen diff")
	fs.StringVar(&opts.baseSHA, "base-sha", "", "base commit")
	fs.StringVar(&opts.headSHA, "head-sha", "", "head commit")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if opts.base == "" || opts.head == "" {
		_, _ = fmt.Fprintln(stderr, "omen-report: --base and --head are required")
		return 2
	}
	return runOmenReport(opts, stdout, run)
}

func runOmenExec(run cmdRunner, dir string, args ...string) (string, error) {
	res, err := run(dir, nil, "omen", args...)
	if err != nil {
		return "", &measurementError{msg: fmt.Sprintf("omen %s could not run: %v", strings.Join(args, " "), err)}
	}
	if res.exitCode != 0 {
		detail := strings.TrimSpace(res.stderr)
		if detail == "" {
			detail = strings.TrimSpace(res.stdout)
		}
		if len(detail) > 500 {
			detail = detail[:500]
		}
		return "", &measurementError{msg: fmt.Sprintf("omen %s failed (exit %d): %s", strings.Join(args, " "), res.exitCode, detail)}
	}
	return res.stdout, nil
}

func checkOmenVersion(run cmdRunner) error {
	out, err := runOmenExec(run, ".", "--version")
	if err != nil {
		return err
	}
	fields := strings.Fields(out)
	version := ""
	if len(fields) > 0 {
		version = fields[len(fields)-1]
	}
	if version != omenVersionPin {
		return &measurementError{msg: fmt.Sprintf("omen version %s does not match the pinned %s", version, omenVersionPin)}
	}
	return nil
}

func decodeJSONObject(raw, label string) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.UseNumber()
	var payload any
	if err := dec.Decode(&payload); err != nil {
		return nil, &measurementError{msg: fmt.Sprintf("%s returned invalid JSON: %v", label, err)}
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, &measurementError{msg: fmt.Sprintf("%s returned trailing data after JSON", label)}
	}
	obj, ok := payload.(map[string]any)
	if !ok {
		return nil, &measurementError{msg: fmt.Sprintf("%s returned an unexpected payload", label)}
	}
	return obj, nil
}

func reportItems(run cmdRunner, command, root, key string) ([]map[string]any, error) {
	raw, err := runOmenExec(run, root, command, "-p", ".", "-f", "json")
	if err != nil {
		return nil, err
	}
	obj, err := decodeJSONObject(raw, "omen "+command)
	if err != nil {
		return nil, err
	}
	rawItems, ok := obj[key].([]any)
	if !ok {
		return nil, &measurementError{msg: fmt.Sprintf("omen %s is missing the %s array", command, key)}
	}
	items := make([]map[string]any, 0, len(rawItems))
	for _, entry := range rawItems {
		item, ok := entry.(map[string]any)
		if !ok {
			return nil, &measurementError{msg: fmt.Sprintf("omen %s returned invalid %s entries", command, key)}
		}
		items = append(items, item)
	}
	return items, nil
}

func parseNonNegInt(v any) (int, bool) {
	num, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	text := num.String()
	if strings.ContainsAny(text, ".eE") {
		return 0, false
	}
	val, err := strconv.Atoi(text)
	if err != nil || val < 0 {
		return 0, false
	}
	return val, true
}

func nearestRank(values []int, percentile int) int {
	if len(values) == 0 {
		return 0
	}
	ordered := append([]int(nil), values...)
	sort.Ints(ordered)
	rank := max(1, int(math.Ceil(float64(percentile)/100.0*float64(len(ordered)))))
	return ordered[rank-1]
}

func measureComplexity(run cmdRunner, root string) (complexityResult, error) {
	files, err := reportItems(run, "complexity", root, "files")
	if err != nil {
		return complexityResult{}, err
	}
	result := complexityResult{entries: map[funcKey]int{}}
	scores := []int{}
	for _, fileEntry := range files {
		fileScores, err := extractFileComplexity(fileEntry, result.entries)
		if err != nil {
			return complexityResult{}, err
		}
		scores = append(scores, fileScores...)
	}
	if len(scores) == 0 {
		return complexityResult{}, &measurementError{msg: "omen complexity found no production Go functions"}
	}
	summarizeComplexity(&result, scores)
	return result, nil
}

func extractFileComplexity(fileEntry map[string]any, entries map[funcKey]int) ([]int, error) {
	path, ok := fileEntry["file"].(string)
	if !ok {
		return nil, &measurementError{msg: "omen complexity returned invalid file path"}
	}
	if lang, _ := fileEntry["language"].(string); lang != "Go" || !isProductionGo(path) {
		return nil, nil
	}
	rawFuncs, ok := fileEntry["functions"].([]any)
	if !ok {
		return nil, &measurementError{msg: fmt.Sprintf("omen complexity is missing functions for %s", path)}
	}
	scores := make([]int, 0, len(rawFuncs))
	for _, entry := range rawFuncs {
		name, score, err := parseComplexityFunction(path, entry)
		if err != nil {
			return nil, err
		}
		scores = append(scores, score)
		entries[funcKey{path: path, name: name}] = score
	}
	return scores, nil
}

func parseComplexityFunction(path string, entry any) (string, int, error) {
	fn, ok := entry.(map[string]any)
	if !ok {
		return "", 0, &measurementError{msg: fmt.Sprintf("omen complexity returned invalid function for %s", path)}
	}
	metrics, ok := fn["metrics"].(map[string]any)
	if !ok {
		return "", 0, &measurementError{msg: fmt.Sprintf("omen complexity returned invalid function for %s", path)}
	}
	name, nameOK := fn["name"].(string)
	score, scoreOK := parseNonNegInt(metrics["cognitive"])
	if !nameOK || name == "" || !scoreOK {
		return "", 0, &measurementError{msg: fmt.Sprintf("omen complexity returned invalid cognitive/name for %s", path)}
	}
	return name, score, nil
}

func summarizeComplexity(result *complexityResult, scores []int) {
	result.functions = len(scores)
	result.p95 = nearestRank(scores, 95)
	for _, s := range scores {
		if s > result.maximum {
			result.maximum = s
		}
		result.total += s
		if s > 15 {
			result.over15++
		}
	}
}

func measureClones(run cmdRunner, root string) (clonesResult, error) {
	groups, err := reportItems(run, "clones", root, "groups")
	if err != nil {
		return clonesResult{}, err
	}
	var result clonesResult
	for _, group := range groups {
		groupLines, err := extractCloneGroupLines(group)
		if err != nil {
			return clonesResult{}, err
		}
		if len(groupLines) < 2 {
			continue
		}
		sum, maxLines := sumAndMax(groupLines)
		result.groups++
		result.duplicatedLines += sum - maxLines
		if maxLines > result.longest {
			result.longest = maxLines
		}
	}
	return result, nil
}

func extractCloneGroupLines(group map[string]any) ([]int, error) {
	rawInstances, ok := group["instances"].([]any)
	if !ok {
		return nil, &measurementError{msg: "omen clones returned invalid instances"}
	}
	groupLines := []int{}
	for _, raw := range rawInstances {
		inst, ok := raw.(map[string]any)
		if !ok {
			return nil, &measurementError{msg: "omen clones returned invalid instances"}
		}
		path, pathOK := inst["file"].(string)
		lines, linesOK := parseNonNegInt(inst["lines"])
		if !pathOK || !linesOK {
			return nil, &measurementError{msg: "omen clones returned invalid file/lines"}
		}
		if isProductionGo(path) {
			groupLines = append(groupLines, lines)
		}
	}
	return groupLines, nil
}

func sumAndMax(values []int) (sum, maxVal int) {
	for _, v := range values {
		sum += v
		if v > maxVal {
			maxVal = v
		}
	}
	return sum, maxVal
}

func measureChangeRisk(run cmdRunner, repo, baseSHA string) (map[string]any, error) {
	raw, err := runOmenExec(run, repo, "diff", "-p", ".", "-t", baseSHA, "-f", "json")
	if err != nil {
		return nil, err
	}
	return decodeJSONObject(raw, "omen diff")
}

func signedDelta(base, head int) string {
	d := head - base
	if d == 0 {
		return "0"
	}
	return fmt.Sprintf("%+d", d)
}

func formatChangeRisk(risk map[string]any, riskErr string) string {
	if riskErr != "" {
		return fmt.Sprintf("NOT MEASURED (%s)", riskErr)
	}
	if len(risk) == 0 {
		return "NOT MEASURED"
	}
	level := "unknown"
	if v, ok := risk["level"]; ok && v != nil {
		level = fmt.Sprint(v)
	}
	if num, ok := risk["score"].(json.Number); ok {
		if score, err := num.Float64(); err == nil {
			return fmt.Sprintf("%s (%.2f)", level, score)
		}
	}
	return level
}

type scoredFunc struct {
	key   funcKey
	score int
}

func topFunctionsRows(head, base complexityResult, limit int) []string {
	items := make([]scoredFunc, 0, len(head.entries))
	for k, s := range head.entries {
		items = append(items, scoredFunc{key: k, score: s})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].score != items[j].score {
			return items[i].score > items[j].score
		}
		if items[i].key.path != items[j].key.path {
			return items[i].key.path < items[j].key.path
		}
		return items[i].key.name < items[j].key.name
	})
	if len(items) > limit {
		items = items[:limit]
	}
	rows := make([]string, 0, len(items))
	for _, item := range items {
		prev, ok := base.entries[item.key]
		prevText := "—"
		change := "new"
		if ok {
			prevText = strconv.Itoa(prev)
			change = signedDelta(prev, item.score)
		}
		rows = append(rows, fmt.Sprintf("| `%s` | `%s` | %d | %s | %s |", item.key.path, item.key.name, item.score, prevText, change))
	}
	return rows
}

type diagnosticBundle struct {
	baseComplexity complexityResult
	headComplexity complexityResult
	baseClones     clonesResult
	headClones     clonesResult
	baseLines      fileLinesResult
	headLines      fileLinesResult
}

func collectDiagnostics(opts omenReportOptions, run cmdRunner) (diagnosticBundle, error) {
	var b diagnosticBundle
	if err := checkOmenVersion(run); err != nil {
		return b, err
	}
	var err error
	if b.baseComplexity, err = measureComplexity(run, opts.base); err != nil {
		return b, err
	}
	if b.headComplexity, err = measureComplexity(run, opts.head); err != nil {
		return b, err
	}
	if b.baseClones, err = measureClones(run, opts.base); err != nil {
		return b, err
	}
	if b.headClones, err = measureClones(run, opts.head); err != nil {
		return b, err
	}
	if b.baseLines, err = measureFileLines(opts.base); err != nil {
		return b, err
	}
	if b.headLines, err = measureFileLines(opts.head); err != nil {
		return b, err
	}
	return b, nil
}

func runOmenReport(opts omenReportOptions, stdout io.Writer, run cmdRunner) int {
	lines := omenHeaderLines(opts)
	bundle, err := collectDiagnostics(opts, run)
	if err != nil {
		lines = append(lines,
			fmt.Sprintf("**Status: FAILED** — %v", err),
			"",
			"No diagnostic value is reported for a failed measurement.",
		)
		_, _ = fmt.Fprintln(stdout, strings.Join(lines, "\n"))
		return 2
	}

	var risk map[string]any
	riskErr := ""
	if opts.baseSHA != "" {
		r, rErr := measureChangeRisk(run, opts.repo, opts.baseSHA)
		if rErr != nil {
			riskErr = strings.ReplaceAll(rErr.Error(), "|", `\|`)
		} else {
			risk = r
		}
	}

	lines = append(lines, formatMetricsReport(bundle, risk, riskErr)...)
	_, _ = fmt.Fprintln(stdout, strings.Join(lines, "\n"))
	return 0
}

func omenHeaderLines(opts omenReportOptions) []string {
	lines := []string{
		"## Maintainability diagnostics (Omen)",
		"",
		"Scope: production Go in `cmd/` and `internal/`; `_test.go`, Python, testdata and generated code are excluded. Change risk covers the whole repository (Omen diff has no file filter). Diagnostics do not block merges.",
		"",
	}
	if opts.baseSHA != "" || opts.headSHA != "" {
		baseLabel := opts.baseSHA
		if baseLabel == "" {
			baseLabel = "unknown"
		}
		headLabel := opts.headSHA
		if headLabel == "" {
			headLabel = "unknown"
		}
		lines = append(lines, fmt.Sprintf("Base: `%s`  Head: `%s`", baseLabel, headLabel), "")
	}
	return lines
}

func formatMetricsReport(b diagnosticBundle, risk map[string]any, riskErr string) []string {
	baseOver400 := len(b.baseLines.Over400) + len(b.baseLines.Over600)
	headOver400 := len(b.headLines.Over400) + len(b.headLines.Over600)
	lines := []string{
		"**Status: OK**",
		"",
		"| Metric | Base | Head | Delta |",
		"|---|---:|---:|---:|",
		metricRow("Cognitive max", b.baseComplexity.maximum, b.headComplexity.maximum),
		metricRow("Cognitive p95", b.baseComplexity.p95, b.headComplexity.p95),
		metricRow("Cognitive total", b.baseComplexity.total, b.headComplexity.total),
		metricRow("Functions", b.baseComplexity.functions, b.headComplexity.functions),
		metricRow("Functions >15", b.baseComplexity.over15, b.headComplexity.over15),
		metricRow("Max file lines", b.baseLines.Maximum, b.headLines.Maximum),
		metricRow("Files >400 lines", baseOver400, headOver400),
		metricRow("Files >600 lines", len(b.baseLines.Over600), len(b.headLines.Over600)),
		metricRow("Clone groups", b.baseClones.groups, b.headClones.groups),
		metricRow("Duplicated lines", b.baseClones.duplicatedLines, b.headClones.duplicatedLines),
		fmt.Sprintf("| Change risk | — | %s | — |", formatChangeRisk(risk, riskErr)),
		"",
		"Not measured: TDG score and historical churn are not used by this gate.",
		"",
		"### Top cognitive functions (head, Omen)",
		"",
		"| File | Function | Head | Base | Delta |",
		"|---|---|---:|---:|---:|",
	}
	lines = append(lines, topFunctionsRows(b.headComplexity, b.baseComplexity, 10)...)
	lines = append(lines, "")
	if len(b.headLines.Over600) > 0 {
		lines = append(lines, "Design review required (>600 lines):", "")
		for _, item := range b.headLines.Over600 {
			lines = append(lines, fmt.Sprintf("- `%s` (%d lines)", item.Path, item.Lines))
		}
		lines = append(lines, "")
	}
	return lines
}

func metricRow(name string, base, head int) string {
	return fmt.Sprintf("| %s | %d | %d | %s |", name, base, head, signedDelta(base, head))
}
