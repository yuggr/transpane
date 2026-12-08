package tui

import (
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yuggr/transpane/internal/config"
	"github.com/yuggr/transpane/internal/domain"
	"github.com/yuggr/transpane/internal/monitor"
)

func (a *App) relayout() {
	a.applyLayout()
	a.rebuild(true)
	if a.picker != nil {
		a.adjustPicker()
	}
}

func (a *App) contentWidth() int {
	width := a.width
	if width <= 0 {
		width = a.viewport.Width()
	}
	if width <= 0 {
		width = 80
	}
	return width
}

const displayTabWidth = 4

func expandTabsForDisplay(line string) string {
	tab := strings.IndexByte(line, '\t')
	if tab < 0 {
		return line
	}
	var builder strings.Builder
	builder.Grow(len(line) + displayTabWidth)
	column := 0
	for {
		segment := line[:tab]
		builder.WriteString(segment)
		column += ansi.StringWidth(segment)
		spaces := displayTabWidth - column%displayTabWidth
		builder.WriteString(strings.Repeat(" ", spaces))
		column += spaces
		line = line[tab+1:]
		tab = strings.IndexByte(line, '\t')
		if tab < 0 {
			builder.WriteString(line)
			break
		}
	}
	return builder.String()
}

func wrapDisplayLine(line string, width int) []string {
	if width < 1 {
		width = 1
	}
	line = expandTabsForDisplay(line)
	wrapped := ansi.Wrap(line, width, " ")
	if wrapped == "" {
		return []string{""}
	}
	return strings.Split(wrapped, "\n")
}

func (a *App) layoutLines() (status, footer []string) {
	width := a.contentWidth()
	status = a.styles.barLines(a.statusText(), width)
	footer = a.styles.barLines(a.footerView(), width)
	maxAux := a.height - 1
	if maxAux < 0 {
		maxAux = 0
	}
	if len(status)+len(footer) > maxAux {
		if len(status) >= maxAux {
			status = status[:maxAux]
			footer = nil
		} else {
			footer = footer[:maxAux-len(status)]
		}
	}
	return status, footer
}

func (a *App) applyLayout() {
	status, footer := a.layoutLines()
	height := a.height - len(status) - len(footer)
	if height < 1 {
		height = 1
	}
	a.viewport.SetWidth(a.contentWidth())
	a.viewport.SetHeight(height)
}

func (a *App) rebuild(preserve bool) {
	key, inner, anchored := a.topAnchor()
	a.viewport.SetContent(a.buildContent())
	if a.autoScroll {
		a.viewport.GotoBottom()
		return
	}
	if preserve && anchored {
		a.restoreAnchor(key, inner)
	}
}

func (a *App) topAnchor() (domain.MessageKey, int, bool) {
	if len(a.ranges) == 0 {
		return domain.MessageKey{}, 0, false
	}
	offset := a.viewport.YOffset()
	for index := len(a.ranges) - 1; index >= 0; index-- {
		item := a.ranges[index]
		if item.start <= offset {
			return item.key, offset - item.start, true
		}
	}
	return a.ranges[0].key, 0, true
}

func (a *App) restoreAnchor(key domain.MessageKey, inner int) {
	for _, item := range a.ranges {
		if item.key == key {
			offset := item.start + inner
			if offset > item.end {
				offset = item.end
			}
			a.viewport.SetYOffset(offset)
			return
		}
	}
}

func (a *App) buildContent() string {
	width := a.contentWidth()
	margin := displayMargin(width)
	indent := bodyIndent(width)
	headerWidth := max(width-2*margin, 1)
	bodyWidth := max(headerWidth-indent, 1)
	lines := []string{}
	a.ranges = nil
	for index, view := range a.views {
		if index > 0 {
			lines = append(lines, "")
		}
		start := len(lines)
		lines = append(lines, a.styles.headerLines(a.header(view), headerWidth, margin)...)
		body := view.DisplayText()
		if a.originalMode {
			body = view.Message.Original
		}
		body = SanitizeForDisplay(body)
		lines = append(lines, a.styles.bodyLines(body, bodyWidth, margin+indent)...)
		a.ranges = append(a.ranges, messageRange{
			start: start,
			end:   len(lines) - 1,
			key:   domain.MessageKey{ThreadID: view.Message.ThreadID, ID: view.Message.ID},
		})
	}
	return strings.Join(lines, "\n")
}

func (a *App) header(view monitor.View) string {
	parts := []string{domain.FormatTimestamp(view.Message.Timestamp), view.Message.Kind.Label()}
	if a.originalMode {
		parts = append(parts, "[原文]")
	} else {
		if label := view.State.Label(); label != "" {
			parts = append(parts, "["+label+"]")
		}
	}
	if len(view.ErrorLabels) > 0 {
		labels := make([]string, 0, len(view.ErrorLabels))
		for label := range view.ErrorLabels {
			labels = append(labels, label)
		}
		sort.Strings(labels)
		parts = append(parts, "("+strings.Join(labels, "/")+")")
	}
	return strings.Join(parts, "  ")
}

func (a *App) statusText() string {
	text := ""
	if a.status.Session != "" {
		text = a.status.Session + " | "
	}
	text += "PLaMo: " + a.status.Server
	if a.status.Error != "" {
		text += " (" + a.status.Error + ")"
	}
	text += fmt.Sprintf(" | %s→%s | 待ち: %d | 最終更新: %s", config.SourceLang, a.config.TargetLang, a.status.Pending, a.status.LastUpdate)
	if a.status.Note != "" {
		text += " | " + a.status.Note
	}
	if a.status.CacheNote != "" {
		text += " | キャッシュ: " + a.status.CacheNote
	}
	if a.session == nil && a.emptyNote != "" {
		text += " | " + a.emptyNote
	}
	return SanitizeForDisplay(text)
}

func (a *App) View() tea.View {
	var content string
	if a.picker != nil {
		content = a.pickerView()
	} else {
		a.applyLayout()
		status, footer := a.layoutLines()
		parts := []string{}
		if len(status) > 0 {
			parts = append(parts, strings.Join(status, "\n"))
		}
		parts = append(parts, a.viewport.View())
		if len(footer) > 0 {
			parts = append(parts, strings.Join(footer, "\n"))
		}
		content = strings.Join(parts, "\n")
	}
	view := tea.NewView(content)
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion
	return view
}

func (a *App) footerView() string {
	return "s: セッション  o: 原文/翻訳  r: 再試行  h: 履歴追加  End: 最新  q: 終了"
}
