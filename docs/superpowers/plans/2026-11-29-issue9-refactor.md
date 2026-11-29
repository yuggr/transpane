# Issue #9 Refactor Implementation Plan

> **For agentic workers:** This plan is executed inline on the current branch. Steps use checkbox syntax for tracking.

**Goal:** Reduce responsibility concentration and cognitive complexity without changing observable behavior.

**Architecture:** Same packages, same state owners, same goroutines. Split files by responsibility within `internal/monitor` and `internal/tui`, and extract cohesive helpers in the measured hotspots. No new interfaces or dependencies.

**Tech Stack:** Go 1.27.4, Omen 5.1.0 (cognitive/cyclomatic), golangci-lint 2.15.0, mise tasks.

**Spec:** `docs/superpowers/specs/transpane-go-migration-design-v1.0.md`, Issue #9.

## Global Constraints

- Production Go scope: `cmd/**/*.go` plus `internal/**/*.go`, excluding `*_test.go` and generated files.
- Measurement: `omen complexity -p . -f json`, then filter Go production files; p95 is nearest-rank `ceil(0.95*n)`.
- Preserve monitor single event loop, generation/revision/cancel, worker join, pause/reconnect/history behavior, queue limits, HTTP concurrency.
- Preserve translation allowlist/markers/secret redaction, loopback HTTP restriction, SQLite schema/key/permissions, read-only transcripts.
- Preserve TUI widths/wrapping/anchors/CJK/emoji/ANSI/NO_COLOR/keys.
- No behavior fixes, no new features, no lint suppressions or exclusions.

## Baseline (main `1d4c93e`)

- 29 production Go files, 377 functions.
- Cognitive: max 56, p95 17, p90 12, sum 1686.
- Cyclomatic: max 39, p95 14, sum 1745.
- Functions >15: 20. >10: 43.
- Tests: `go test ./...` 290 passed.

## Tasks

### Task 1: Split monitor by responsibility

**Files:** `internal/monitor/{monitor,loop,session,history,poll,translation,worker}.go`

- [ ] Move types/init/public API to `monitor.go`.
- [ ] Move loop/shutdown/response routing to `loop.go`.
- [ ] Move switch/generation/scan/read/rebuild/stop to `session.go`.
- [ ] Move history request/readback to `history.go`.
- [ ] Move poll/ingest/view application to `poll.go`.
- [ ] Move scheduling/dispatch/result handling/reconnect/retry to `translation.go`.
- [ ] Move reader/translation workers to `worker.go`.
- [ ] Extract helpers in `handleRead` and `handleTranslationResponse`; keep branch order and side-effect order.
- [ ] `go test ./internal/monitor ./internal/tui ./internal/compat`

### Task 2: Split TUI picker and viewer rendering

**Files:** `internal/tui/{picker,picker_view,picker_labels,app,view,markup}.go`

- [ ] Split picker interaction/state from row rendering/labels.
- [ ] Extract `pathDiscriminators`, `projectLabels`, `pickerView`, `fitSecondLine` helpers without changing collision rules.
- [ ] Split app model/update/keys from layout/content/anchor rendering.
- [ ] Extract `Update` message handling and `highlightInlineCode` scan helpers.
- [ ] `go test ./internal/tui ./internal/compat`

### Task 3: Split CLI and config hotspots

**Files:** `internal/cli/args.go`, `internal/config/config.go`

- [ ] Split global/subcommand argument parsing; preserve errors and order.
- [ ] Split config file loading/validation/resolution; preserve validation order.
- [ ] Split base URL validation stages; preserve normalization and errors.
- [ ] `go test ./internal/cli ./internal/config`

### Task 4: Split transcript hotspots

**Files:** `internal/transcript/{discover,reader,catalog,extract}.go`

- [ ] Extract `ReadCodexMeta` line/drain helpers; preserve 256 KiB and 1 MiB boundaries.
- [ ] Extract `iterClaudeFiles` project/child iteration.
- [ ] Extract `scanFile`/`Poll` chunk processing; preserve byte offsets and Claude dedup.
- [ ] Extract Codex/Claude title scan loops; preserve halt/session-mismatch behavior.
- [ ] Extract `claudeContentText` block collection and tag validation.
- [ ] `go test ./internal/transcript ./internal/compat`

### Task 5: Small measured hotspots

**Files:** `internal/protection/spans.go`, `internal/cache/cache.go`

- [ ] Extract `textPattern.find` candidate validation/advance helpers.
- [ ] Split `Cache.initialize` directory/DB/open stages; preserve disable messages.
- [ ] `go test ./internal/protection ./internal/cache`

### Task 6: Verification and report

- [ ] `mise run check`, `mise run race`, `mise run fuzz`, `mise run vuln`, `mise run build`
- [ ] `go mod verify`, `golangci-lint fmt --diff`, `git diff --check`
- [ ] Re-run Omen with identical scope and compute Before/After.
- [ ] PTY/real-terminal TUI smoke test; record NOT RUN for real terminal if unavailable.
- [ ] Write `docs/superpowers/plans/2026-11-29-issue9-report.md`.
- [ ] Commit, push, open PR with `Closes #9`.

## Review Focus

- Monitor generation switching during in-flight scan/read/poll/reconnect: old results must remain discarded.
- Translation result accounting: cache status updates even for cancelled jobs; cancelled jobs cannot mutate views/pause/connection.
- History read failures: denied/halted keeps display; missing/read updates note.
- TUI collision labels: duplicate IDs across providers/paths must remain distinguishable at 40 cells.
- Transcript boundaries: oversized lines at 256 KiB/1 MiB and unterminated EOF lines must not be parsed from their tail.
