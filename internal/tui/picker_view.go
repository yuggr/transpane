package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/yuggr/transpane/internal/domain"
)

func (a *App) pickerTitleText() string {
	if a.picker == nil {
		return pickerHeading
	}
	if a.picker.detail {
		return pickerDetailHeading
	}
	query := SanitizeForDisplay(strings.TrimSpace(a.picker.query))
	if query == "" && !a.picker.searching {
		return pickerHeading
	}
	if query == "" {
		return "検索: "
	}
	return fmt.Sprintf("検索: %s（%d件）", query, len(a.pickerSessions()))
}

func (a *App) pickerFooterText() string {
	if a.picker == nil {
		return ""
	}
	if a.picker.detail {
		return "↑↓:スクロール  d:一覧  Enter:決定  Esc:閉じる"
	}
	if a.picker.searching {
		return "文字:検索  Backspace:削除  ↑↓:選択  Enter:決定  Esc:閉じる"
	}
	return "↑↓:選択  Enter:決定  /:検索  d:詳細  Esc:閉じる  s:再検索"
}

// pickerLayout budgets the screen for the footer first, then the title and
// status, always leaving room for one two-line session row when possible.
func (a *App) pickerLayout() (title, status, footer []string, listLines int, separator bool) {
	width := a.contentWidth()
	title = wrapDisplayLine(a.pickerTitleText(), width)
	if a.picker == nil || !a.picker.detail {
		status = wrapDisplayLine(a.statusText(), width)
	}
	footer = wrapDisplayLine(a.pickerFooterText(), width)
	height := a.height
	if height < 1 {
		height = 1
	}
	if len(footer) > height {
		footer = footer[:height]
	}
	remaining := height - len(footer)
	if remaining > 0 && (len(title) > 0 || len(status) > 0) {
		separator = true
		remaining--
	}
	leave := 2
	if height < 2 {
		leave = 1
	}
	aux := remaining - leave
	if aux < 0 {
		aux = 0
	}
	if len(title) > aux {
		title = title[:aux]
	}
	aux -= len(title)
	if len(status) > aux {
		status = status[:aux]
	}
	if separator && len(title) == 0 && len(status) == 0 {
		separator = false
		remaining++
	}
	listLines = remaining - len(title) - len(status)
	if listLines < 0 {
		listLines = 0
	}
	return title, status, footer, listLines, separator
}

func (a *App) pickerRows() int {
	_, _, _, rows, _ := a.pickerLayout()
	return rows
}

func (a *App) pickerView() string {
	a.adjustPicker()
	width := a.contentWidth()
	title, status, footer, rows, separator := a.pickerLayout()
	lines := append(append([]string{}, title...), status...)
	if separator {
		lines = append(lines, "")
	}
	if a.picker.detail {
		lines = a.pickerDetailView(lines, width, rows)
	} else {
		lines = a.pickerListView(lines, width, rows)
	}
	lines = append(lines, footer...)
	if a.height > 0 && len(lines) > a.height {
		lines = lines[:a.height]
	}
	return strings.Join(lines, "\n")
}

func (a *App) pickerDetailView(lines []string, width, rows int) []string {
	detail := a.pickerDetailLines(width)
	maxTop := max(len(detail)-rows, 0)
	if a.picker.detailTop > maxTop {
		a.picker.detailTop = maxTop
	}
	if a.picker.detailTop < 0 {
		a.picker.detailTop = 0
	}
	end := min(a.picker.detailTop+rows, len(detail))
	return append(lines, detail[a.picker.detailTop:end]...)
}

func (a *App) pickerListView(lines []string, width, rows int) []string {
	sessions := a.pickerSessions()
	if len(sessions) == 0 {
		message := "セッションが見つかりません。s で再検索できます。"
		if strings.TrimSpace(a.picker.query) != "" {
			message = "該当するセッションがありません。"
		}
		return append(lines, wrapDisplayLine(message, width)...)
	}
	rowData := buildPickerRows(sessions, time.Now())
	count := max(rows/2, 1)
	start := min(a.picker.top, len(rowData))
	end := min(start+count, len(rowData))
	lineBudget := rows
	for index := start; index < end && lineBudget > 0; index++ {
		rowLines := renderPickerRow(rowData[index], index == a.picker.selected, width, lineBudget)
		lines = append(lines, rowLines...)
		lineBudget -= len(rowLines)
	}
	return lines
}

type pickerRow struct {
	session domain.SessionInfo
	title   string
	project string
	updated string
	id      string
	extra   string
}

func buildPickerRows(sessions []domain.SessionInfo, now time.Time) []pickerRow {
	projects := projectLabels(sessions)
	ids := idLabels(sessions)
	paths := pathDiscriminators(sessions)
	rows := make([]pickerRow, len(sessions))
	for index, session := range sessions {
		rows[index] = pickerRow{
			session: session,
			title:   strings.TrimSpace(session.Title),
			project: projects[index],
			updated: formatRelativeTime(session.UpdatedAt, now),
			id:      ids[index],
			extra:   paths[index],
		}
	}
	return rows
}

func renderPickerRow(row pickerRow, selected bool, width, lineBudget int) []string {
	marker := "  "
	if selected {
		marker = "> "
	}
	title := row.title
	if title == "" {
		title = pickerUntitled
	}
	title = strings.ReplaceAll(strings.ReplaceAll(title, "\r", " "), "\n", " ")
	line1 := marker + "[" + row.session.Provider.ShortLabel() + "] " + title
	line1 = ansi.Truncate(SanitizeForDisplay(line1), width, "…")
	if lineBudget < 2 {
		return []string{line1}
	}
	line2 := "  " + fitSecondLine(row.project, row.updated, row.id, row.extra, maxInt(width-2, 1))
	line2 = ansi.Truncate(SanitizeForDisplay(line2), width, "…")
	return []string{line1, line2}
}

// fitSecondLine keeps the update time whenever it can, then the project, then
// the ID. A path discriminator for a duplicated raw ID is promoted so a narrow
// view can still show why two otherwise identical rows differ.
func fitSecondLine(project, updated, id, extra string, width int) string {
	combined := id
	if extra != "" {
		if combined == "" {
			combined = extra
		} else {
			combined += "·" + extra
		}
	}
	for _, parts := range secondLineCandidates(project, updated, id, extra, combined) {
		if joined, ok := joinFitting(parts, width); ok {
			return joined
		}
	}
	if extra != "" {
		// The path label is the only field that can tell duplicated raw IDs
		// apart, so never drop it for an unrelated field.
		return ansi.Truncate(extra, width, "…")
	}
	return firstTruncated([]string{combined, updated, project, id}, width)
}

func secondLineCandidates(project, updated, id, extra, combined string) [][]string {
	if extra != "" {
		return [][]string{
			{project, updated, id, extra},
			{project, updated, combined},
			{updated, id, extra},
			{updated, combined},
			{project, updated, extra},
			{updated, extra},
			{combined},
			{id, extra},
			{extra},
		}
	}
	return [][]string{
		{project, updated, id},
		{project, updated},
		{updated, id},
		{updated},
	}
}

func joinFitting(parts []string, width int) (string, bool) {
	cleaned := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			cleaned = append(cleaned, part)
		}
	}
	if len(cleaned) == 0 {
		return "", false
	}
	joined := strings.Join(cleaned, " | ")
	if ansi.StringWidth(joined) <= width {
		return joined, true
	}
	return "", false
}

func firstTruncated(parts []string, width int) string {
	for _, part := range parts {
		if part != "" {
			return ansi.Truncate(part, width, "…")
		}
	}
	return ""
}

func (a *App) pickerDetailLines(width int) []string {
	session, ok := a.selectedPickerSession()
	if !ok {
		return wrapDisplayLine("セッションがありません", width)
	}
	title := strings.TrimSpace(session.Title)
	if title == "" {
		title = pickerUntitled
	}
	cwd := "不明"
	if session.Cwd != nil {
		cwd = *session.Cwd
	}
	fields := []string{
		"タイトル: " + title,
		"取得元: " + session.Provider.Label(),
		"ID: " + session.ThreadID,
		"cwd: " + cwd,
		"ログ: " + session.Path,
		"形式: " + session.ModeLabel(),
		"最終更新: " + formatAbsoluteTime(session.UpdatedAt) + " (" + formatRelativeTime(session.UpdatedAt, time.Now()) + ")",
	}
	if origin := session.OriginLabel(); origin != "" {
		fields = append(fields, "区分: "+origin)
	}
	lines := []string{}
	for _, field := range fields {
		lines = append(lines, wrapDisplayLine(SanitizeForDisplay(field), width)...)
	}
	return lines
}

func formatRelativeTime(updated float64, now time.Time) string {
	if updated <= 0 {
		return "更新不明"
	}
	then := time.Unix(0, int64(updated*1e9)).Local()
	if now.IsZero() {
		now = time.Now()
	}
	if then.After(now) {
		return "たった今"
	}
	delta := now.Sub(then)
	if delta < time.Minute {
		return "たった今"
	}
	if delta < time.Hour {
		return fmt.Sprintf("%d分前", int(delta/time.Minute))
	}
	nowDate := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	thenDate := time.Date(then.Year(), then.Month(), then.Day(), 0, 0, 0, 0, then.Location())
	days := int(nowDate.Sub(thenDate) / (24 * time.Hour))
	switch {
	case days <= 0:
		return fmt.Sprintf("%d時間前", int(delta/time.Hour))
	case days == 1:
		return "昨日"
	case days < 7:
		return fmt.Sprintf("%d日前", days)
	case days < 30:
		return fmt.Sprintf("%d週間前", days/7)
	case days < 365:
		return fmt.Sprintf("%dか月前", days/30)
	default:
		return fmt.Sprintf("%d年前", days/365)
	}
}

func formatAbsoluteTime(updated float64) string {
	if updated <= 0 {
		return "不明"
	}
	return time.Unix(0, int64(updated*1e9)).Local().Format("2006-01-02 15:04:05")
}

func maxInt(left, right int) int {
	if left > right {
		return left
	}
	return right
}
