package monitor

import (
	"github.com/yuggr/transpane/internal/config"
	"github.com/yuggr/transpane/internal/domain"
)

func (m *Monitor) handleHistory(done chan struct{}) {
	if done != nil {
		defer close(done)
	}
	if m.stopped || m.state != stateWatching || m.reader == nil {
		return
	}
	if m.visible >= len(m.entries) {
		m.historyPending = 0
		return
	}
	if m.readerBusy {
		m.historyPending++
		return
	}
	m.startHistory()
}

func (m *Monitor) startHistory() {
	if m.stopped || m.state != stateWatching || m.reader == nil || m.readerBusy {
		return
	}
	if m.visible >= len(m.entries) {
		m.historyPending = 0
		return
	}
	end := len(m.entries) - m.visible
	start := end - config.HistoryPageSize
	if start < 0 {
		start = 0
	}
	selected := m.entries[start:end]
	if len(selected) == 0 {
		return
	}
	m.readerBusy = true
	m.sendReader(readerRequest{
		op:         "read",
		generation: m.generation,
		reader:     m.reader,
		entries:    selected,
		purpose:    "history",
		count:      len(selected),
	})
}

func (m *Monitor) maybeStartHistory() {
	if m.historyPending <= 0 || m.stopped || m.state != stateWatching || m.readerBusy {
		return
	}
	if m.visible >= len(m.entries) {
		m.historyPending = 0
		return
	}
	m.historyPending--
	m.startHistory()
}

func (m *Monitor) prependViews(messages []domain.Message) {
	added := []*View{}
	for _, message := range messages {
		key := domain.MessageKey{ThreadID: message.ThreadID, ID: message.ID}
		if _, ok := m.views[key]; ok {
			continue
		}
		view := newView(message)
		m.views[key] = &view
		added = append(added, &view)
	}
	if len(added) == 0 {
		return
	}
	newOrder := make([]domain.MessageKey, 0, len(added)+len(m.order))
	views := make([]View, 0, len(added))
	for _, view := range added {
		newOrder = append(newOrder, domain.MessageKey{ThreadID: view.Message.ThreadID, ID: view.Message.ID})
		views = append(views, *view)
	}
	m.order = append(newOrder, m.order...)
	m.listener.Prepended(cloneViews(views))
	m.publish()
	for _, view := range added {
		m.schedule(view, 2)
	}
}
