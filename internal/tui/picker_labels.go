package tui

import (
	"path/filepath"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/yuggr/transpane/internal/domain"
)

// projectLabels builds labels per unique cwd, not per session. Sessions that
// share a cwd always share a label; only distinct cwds with the same basename
// grow their parent suffix.
func projectLabels(sessions []domain.SessionInfo) []string {
	byCwd, order := uniqueCwdLabels(sessions)
	disambiguateProjectLabels(byCwd, order)
	return sessionProjectLabels(sessions, byCwd)
}

type cwdLabel struct {
	cwd   string
	label string
}

func uniqueCwdLabels(sessions []domain.SessionInfo) (map[string]*cwdLabel, []string) {
	byCwd := map[string]*cwdLabel{}
	order := []string{}
	for _, session := range sessions {
		if session.Cwd == nil || strings.TrimSpace(*session.Cwd) == "" {
			continue
		}
		key := filepath.Clean(*session.Cwd)
		if _, found := byCwd[key]; found {
			continue
		}
		byCwd[key] = &cwdLabel{cwd: key, label: projectBase(&key)}
		order = append(order, key)
	}
	return byCwd, order
}

func disambiguateProjectLabels(byCwd map[string]*cwdLabel, order []string) {
	maxDepth := 0
	for _, key := range order {
		if depth := len(pathComponents(byCwd[key].cwd)); depth > maxDepth {
			maxDepth = depth
		}
	}
	for depth := 2; depth <= maxDepth; depth++ {
		if !expandProjectLabels(byCwd, order, depth) {
			break
		}
	}
}

func expandProjectLabels(byCwd map[string]*cwdLabel, order []string, depth int) bool {
	counts := map[string]int{}
	for _, key := range order {
		counts[byCwd[key].label]++
	}
	changed := false
	for _, key := range order {
		item := byCwd[key]
		if counts[item.label] <= 1 {
			continue
		}
		if candidate := projectSuffix(&item.cwd, depth); candidate != item.label {
			item.label = candidate
			changed = true
		}
	}
	return changed
}

func sessionProjectLabels(sessions []domain.SessionInfo, byCwd map[string]*cwdLabel) []string {
	labels := make([]string, len(sessions))
	for index, session := range sessions {
		if session.Cwd == nil || strings.TrimSpace(*session.Cwd) == "" {
			labels[index] = pickerNoCwd
			continue
		}
		labels[index] = byCwd[filepath.Clean(*session.Cwd)].label
	}
	return labels
}

// pathDiscriminators returns a compact path label only for sessions whose
// provider and raw ID collide. The DisplayID is identical for those rows, so
// the path label is what lets the user tell them apart.
func pathDiscriminators(sessions []domain.SessionInfo) []string {
	labels := make([]string, len(sessions))
	for _, indices := range collidingSessionGroups(sessions) {
		if len(indices) <= 1 {
			continue
		}
		maxDepth := initializePathLabels(labels, sessions, indices)
		expandPathLabels(labels, sessions, indices, maxDepth)
		replaceCollidingPathLabels(labels, sessions, indices)
		uniqueDiscriminators(labels, sessions, indices)
	}
	return labels
}

func collidingSessionGroups(sessions []domain.SessionInfo) map[string][]int {
	groups := map[string][]int{}
	for index, session := range sessions {
		key := string(session.Provider) + "|" + session.ThreadID
		groups[key] = append(groups[key], index)
	}
	return groups
}

func initializePathLabels(labels []string, sessions []domain.SessionInfo, indices []int) int {
	maxDepth := 0
	for _, index := range indices {
		directories := pathDirectories(sessions[index].Path)
		if len(directories) > maxDepth {
			maxDepth = len(directories)
		}
		labels[index] = directorySuffix(directories, 1)
	}
	return maxDepth
}

func expandPathLabels(labels []string, sessions []domain.SessionInfo, indices []int, maxDepth int) {
	for depth := 2; depth <= maxDepth; depth++ {
		if !expandPathLabelsAtDepth(labels, sessions, indices, depth) {
			return
		}
	}
}

func expandPathLabelsAtDepth(labels []string, sessions []domain.SessionInfo, indices []int, depth int) bool {
	counts := map[string]int{}
	for _, index := range indices {
		counts[labels[index]]++
	}
	changed := false
	for _, index := range indices {
		if counts[labels[index]] <= 1 {
			continue
		}
		directories := pathDirectories(sessions[index].Path)
		if candidate := directorySuffix(directories, depth); candidate != labels[index] {
			labels[index] = candidate
			changed = true
		}
	}
	return changed
}

func replaceCollidingPathLabels(labels []string, sessions []domain.SessionInfo, indices []int) {
	counts := map[string]int{}
	for _, index := range indices {
		counts[labels[index]]++
	}
	for _, index := range indices {
		if labels[index] == "" || counts[labels[index]] > 1 {
			labels[index] = shortPathBase(sessions[index].Path)
		}
	}
}

// maxDiscriminatorCells keeps a path label short enough to survive the
// 40-cell renderer without being truncated into an identical string. Labels
// longer than this use a SessionKey fingerprint instead.
const maxDiscriminatorCells = 20

// uniqueDiscriminators checks the shortened labels themselves. If a path
// basename truncation still collides, or a label is too wide to survive the
// picker layout, replace it with a deterministic SessionKey fingerprint and
// grow the fingerprint until unique.
func uniqueDiscriminators(labels []string, sessions []domain.SessionInfo, indices []int) {
	for length := 8; length <= 64; length += 4 {
		counts := map[string]int{}
		for _, index := range indices {
			counts[labels[index]]++
		}
		changed := false
		for _, index := range indices {
			if counts[labels[index]] <= 1 && ansi.StringWidth(labels[index]) <= maxDiscriminatorCells {
				continue
			}
			changed = true
			labels[index] = "#" + sessionFingerprint(sessions[index], length)
		}
		if !changed {
			return
		}
	}
}

func sessionFingerprint(session domain.SessionInfo, length int) string {
	key := string(session.Provider) + "\x00" + session.ThreadID + "\x00" + session.Path
	revision := domain.MakeRevision(key)
	if length > len(revision) {
		length = len(revision)
	}
	return revision[:length]
}

func pathDirectories(path string) []string {
	parts := pathComponents(path)
	if len(parts) <= 1 {
		return nil
	}
	return parts[:len(parts)-1]
}

func directorySuffix(directories []string, depth int) string {
	if len(directories) == 0 {
		return ""
	}
	if depth >= len(directories) {
		return strings.Join(directories, "/")
	}
	suffix := strings.Join(directories[len(directories)-depth:], "/")
	if depth == 1 {
		return suffix
	}
	return "…/" + suffix
}

func projectBase(cwd *string) string {
	if cwd == nil || strings.TrimSpace(*cwd) == "" {
		return pickerNoCwd
	}
	parts := pathComponents(*cwd)
	if len(parts) == 0 {
		return pickerNoCwd
	}
	return parts[len(parts)-1]
}

func projectSuffix(cwd *string, depth int) string {
	if cwd == nil || strings.TrimSpace(*cwd) == "" {
		return pickerNoCwd
	}
	parts := pathComponents(*cwd)
	if len(parts) == 0 {
		return pickerNoCwd
	}
	if depth >= len(parts) {
		return *cwd
	}
	return "…/" + strings.Join(parts[len(parts)-depth:], "/")
}

func pathComponents(path string) []string {
	return strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' })
}

func idLabels(sessions []domain.SessionInfo) []string {
	labels := make([]string, len(sessions))
	counts := map[string]int{}
	for index, session := range sessions {
		labels[index] = session.DisplayID()
		counts[labels[index]]++
	}
	for index, session := range sessions {
		if counts[labels[index]] > 1 {
			labels[index] = uniqueIDPrefix(session.ThreadID, sessions)
		}
	}
	return labels
}

func uniqueIDPrefix(id string, sessions []domain.SessionInfo) string {
	runes := []rune(id)
	if len(runes) <= 8 {
		return id
	}
	for length := 8; length < len(runes); length++ {
		prefix := string(runes[:length])
		unique := true
		for _, other := range sessions {
			if other.ThreadID == id {
				continue
			}
			if strings.HasPrefix(other.ThreadID, prefix) {
				unique = false
				break
			}
		}
		if unique {
			return prefix + "…"
		}
	}
	return id
}

func shortPathBase(path string) string {
	parts := pathComponents(path)
	if len(parts) == 0 {
		return ""
	}
	return truncateRunes(parts[len(parts)-1], 18)
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if limit < 1 || len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}
