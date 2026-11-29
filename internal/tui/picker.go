package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/yuggr/transpane/internal/domain"
)

type pickerState struct {
	selected    int
	top         int
	selectedKey domain.SessionKey
	restoreKey  domain.SessionKey
	query       string
	searching   bool
	detail      bool
	detailTop   int
}

const (
	pickerHeading       = "セッションを選択"
	pickerDetailHeading = "セッション詳細"
	pickerUntitled      = "タイトル未取得"
	pickerNoCwd         = "cwd不明"
)

func (a *App) pickerSessions() []domain.SessionInfo {
	if a.picker == nil || strings.TrimSpace(a.picker.query) == "" {
		return a.sessions
	}
	return filterSessions(a.sessions, a.picker.query)
}

func filterSessions(sessions []domain.SessionInfo, query string) []domain.SessionInfo {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return sessions
	}
	filtered := make([]domain.SessionInfo, 0, len(sessions))
	for _, session := range sessions {
		if sessionMatches(session, needle) {
			filtered = append(filtered, session)
		}
	}
	return filtered
}

func sessionMatches(session domain.SessionInfo, needle string) bool {
	fields := []string{
		session.Title,
		session.Provider.Label(),
		session.Provider.ShortLabel(),
		session.ThreadID,
		session.DisplayID(),
		session.ModeLabel(),
		projectBase(session.Cwd),
	}
	if session.Cwd != nil {
		fields = append(fields, *session.Cwd)
	}
	for _, field := range fields {
		if field != "" && strings.Contains(strings.ToLower(field), needle) {
			return true
		}
	}
	return false
}

func (a *App) adjustPicker() {
	if a.picker == nil {
		return
	}
	rows := a.pickerRows()
	visible := rows / 2
	if visible < 1 {
		visible = 1
	}
	sessions := a.pickerSessions()
	if len(sessions) == 0 {
		a.picker.selected = 0
		a.picker.top = 0
		return
	}
	if a.picker.selected >= len(sessions) {
		a.picker.selected = len(sessions) - 1
	}
	if a.picker.selected < 0 {
		a.picker.selected = 0
	}
	if a.picker.selected < a.picker.top {
		a.picker.top = a.picker.selected
	}
	if a.picker.selected >= a.picker.top+visible {
		a.picker.top = a.picker.selected - visible + 1
	}
	maxTop := len(sessions) - visible
	if maxTop < 0 {
		maxTop = 0
	}
	if a.picker.top > maxTop {
		a.picker.top = maxTop
	}
	if a.picker.top < 0 {
		a.picker.top = 0
	}
}

// syncPickerSelection keeps the currently displayed SessionKey across
// refresh, search and resize. The key is the source of truth; the index is
// only a position in the current filtered view.
func (a *App) syncPickerSelection() {
	if a.picker == nil {
		return
	}
	sessions := a.pickerSessions()
	if len(sessions) == 0 {
		a.picker.selected = 0
		a.picker.top = 0
		return
	}
	if a.picker.selectedKey == (domain.SessionKey{}) {
		a.picker.selectedKey = sessions[0].Key()
	}
	for index, session := range sessions {
		if session.Key() == a.picker.selectedKey {
			a.picker.selected = index
			a.adjustPicker()
			return
		}
	}
	if a.picker.selected >= len(sessions) {
		a.picker.selected = len(sessions) - 1
	}
	if a.picker.selected < 0 {
		a.picker.selected = 0
	}
	a.picker.selectedKey = sessions[a.picker.selected].Key()
	a.adjustPicker()
}

// restoreSearchSelection returns to the session that was selected before the
// search began. It only runs when the query becomes empty.
func (a *App) restoreSearchSelection() {
	p := a.picker
	if p == nil {
		return
	}
	if p.restoreKey != (domain.SessionKey{}) {
		for index, session := range a.sessions {
			if session.Key() == p.restoreKey {
				p.selectedKey = p.restoreKey
				p.selected = index
				p.restoreKey = domain.SessionKey{}
				p.top = 0
				a.adjustPicker()
				return
			}
		}
		p.restoreKey = domain.SessionKey{}
	}
	a.syncPickerSelection()
}

func (a *App) setPickerQuery(query string) {
	if a.picker == nil {
		return
	}
	wasEmpty := strings.TrimSpace(a.picker.query) == ""
	if wasEmpty && strings.TrimSpace(query) != "" && a.picker.searching && a.picker.restoreKey == (domain.SessionKey{}) {
		a.picker.restoreKey = a.picker.selectedKey
	}
	a.picker.query = query
	if strings.TrimSpace(query) == "" {
		a.restoreSearchSelection()
		return
	}
	a.syncPickerSelection()
}

func (a *App) startPickerSearch() {
	if a.picker == nil {
		return
	}
	if a.picker.query == "" {
		a.picker.restoreKey = a.picker.selectedKey
	}
	a.picker.searching = true
}

func (a *App) movePicker(delta int) {
	sessions := a.pickerSessions()
	if len(sessions) == 0 {
		return
	}
	next := a.picker.selected + delta
	if next < 0 || next >= len(sessions) {
		return
	}
	a.picker.selected = next
	a.picker.selectedKey = sessions[next].Key()
	a.adjustPicker()
}

func (a *App) moveDetail(delta int) {
	if a.picker == nil {
		return
	}
	rows := a.pickerRows()
	if rows < 1 {
		return
	}
	detail := a.pickerDetailLines(a.contentWidth())
	maxTop := len(detail) - rows
	if maxTop < 0 {
		maxTop = 0
	}
	a.picker.detailTop += delta
	if a.picker.detailTop > maxTop {
		a.picker.detailTop = maxTop
	}
	if a.picker.detailTop < 0 {
		a.picker.detailTop = 0
	}
}

func (a *App) selectedPickerSession() (domain.SessionInfo, bool) {
	if a.picker == nil {
		return domain.SessionInfo{}, false
	}
	sessions := a.pickerSessions()
	if a.picker.selected < 0 || a.picker.selected >= len(sessions) {
		return domain.SessionInfo{}, false
	}
	return sessions[a.picker.selected], true
}

func (a *App) closePicker() {
	a.picker = nil
	a.pickerDismissed = true
}

func (a *App) selectPickerSession() (tea.Model, tea.Cmd) {
	selected, ok := a.selectedPickerSession()
	if !ok {
		return a, nil
	}
	a.closePicker()
	a.autoScroll = true
	if a.monitor != nil {
		return a, func() tea.Msg {
			a.monitor.Switch(selected)
			return nil
		}
	}
	return a, nil
}

func (a *App) handlePickerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	p := a.picker
	if p == nil {
		return a, nil
	}
	key := msg.String()
	if p.searching {
		switch key {
		case "esc":
			a.closePicker()
		case "enter":
			return a.selectPickerSession()
		case "up":
			a.movePicker(-1)
		case "down":
			a.movePicker(1)
		case "/":
			p.searching = false
		case "backspace":
			if p.query != "" {
				a.setPickerQuery(removeLastRune(p.query))
			}
		case "ctrl+u":
			a.setPickerQuery("")
		default:
			if text, ok := printableKeyText(msg); ok {
				a.setPickerQuery(p.query + text)
			}
		}
		a.adjustPicker()
		return a, nil
	}
	if p.detail {
		switch key {
		case "esc":
			a.closePicker()
		case "up", "k":
			a.moveDetail(-1)
		case "down", "j":
			a.moveDetail(1)
		case "d":
			p.detail = false
			p.detailTop = 0
			a.adjustPicker()
		case "enter":
			return a.selectPickerSession()
		case "s":
			return a, a.discoverCmd()
		}
		return a, nil
	}
	switch key {
	case "esc":
		a.closePicker()
	case "s":
		return a, a.discoverCmd()
	case "/":
		a.startPickerSearch()
	case "d":
		p.detail = true
		p.detailTop = 0
		a.adjustPicker()
	case "up", "k":
		a.movePicker(-1)
	case "down", "j":
		a.movePicker(1)
	case "enter":
		return a.selectPickerSession()
	}
	return a, nil
}

func printableKeyText(msg tea.KeyPressMsg) (string, bool) {
	if msg.Mod.Contains(tea.ModCtrl) || msg.Mod.Contains(tea.ModAlt) {
		return "", false
	}
	if msg.Text != "" {
		return msg.Text, true
	}
	if msg.Code >= 32 && msg.Code != 127 {
		return string(msg.Code), true
	}
	return "", false
}

func removeLastRune(text string) string {
	runes := []rune(text)
	if len(runes) == 0 {
		return ""
	}
	return string(runes[:len(runes)-1])
}
