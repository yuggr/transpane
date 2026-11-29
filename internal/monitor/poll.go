package monitor

import (
	"fmt"

	"github.com/yuggr/transpane/internal/domain"
	"github.com/yuggr/transpane/internal/protection"
	"github.com/yuggr/transpane/internal/transcript"
)

func (m *Monitor) collect() []View {
	views := make([]View, 0, len(m.order))
	for _, key := range m.order {
		if view, ok := m.views[key]; ok {
			views = append(views, *view)
		}
	}
	return views
}

func (m *Monitor) pollTick() {
	if m.state != stateWatching || m.stopped || m.reader == nil || m.readerBusy {
		return
	}
	m.readerBusy = true
	m.sendReader(readerRequest{
		op:         "poll",
		generation: m.generation,
		reader:     m.reader,
	})
}

func (m *Monitor) handlePoll(result transcript.PollResult) {
	if result.Denied {
		m.stop("監視停止（許可範囲外のパスです）", false)
		return
	}
	if result.Missing {
		m.note = "ログ取得停止（ファイルが見つかりません）"
		m.emitStatus()
		return
	}
	if result.Rebuilt {
		m.rebuild(m.generation, "ログが置換/縮小されたため再構築しました")
		return
	}
	if result.ThreadChanged != nil {
		m.stop("ログのセッションIDが変更されました（自動切替しません）", false)
		return
	}
	if result.UnsupportedMode != nil {
		m.stop(fmt.Sprintf("未対応の履歴形式: %s（本文は送信しません）", *result.UnsupportedMode), false)
		return
	}
	if len(result.Messages) > 0 {
		m.note = ""
		m.ingest(result.Messages, result.Entries)
	} else if m.note != "" {
		m.note = ""
	}
	m.emitStatus()
}

func (m *Monitor) ingest(messages []domain.Message, entries []domain.IndexEntry) {
	if m.stopped {
		return
	}
	count := len(messages)
	if len(entries) < count {
		count = len(entries)
	}
	for index := 0; index < count; index++ {
		message := messages[index]
		entry := entries[index]
		key := domain.MessageKey{ThreadID: message.ThreadID, ID: message.ID}
		if view, ok := m.views[key]; ok {
			if view.Message.Revision == message.Revision {
				continue
			}
			m.updateView(view, message, entry)
			continue
		}
		if _, known := m.positions[message.ID]; known {
			m.storeEntry(entry)
			continue
		}
		m.appendView(message, entry)
	}
}

func (m *Monitor) updateView(view *View, message domain.Message, entry domain.IndexEntry) {
	m.cancelRevisionJobs(view.Message.ThreadID, view.Message.ID, view.Message.Revision)
	view.Message = message
	view.Doc = protection.ProtectDocument(message.Original)
	view.Translations = map[int]string{}
	view.Failed = map[int]struct{}{}
	view.Pending = map[int]struct{}{}
	view.ErrorLabels = map[string]struct{}{}
	if message.Kind == domain.MessageKindUser {
		view.State = domain.TranslationStateSkipped
	} else {
		view.State = initialState(view.Doc)
	}
	view.RefreshState()
	m.storeEntry(entry)
	m.updated(view)
	m.schedule(view, 0)
}

func (m *Monitor) appendView(message domain.Message, entry domain.IndexEntry) {
	view := newView(message)
	key := domain.MessageKey{ThreadID: message.ThreadID, ID: message.ID}
	m.views[key] = &view
	m.order = append(m.order, key)
	m.storeEntry(entry)
	m.visible++
	m.updated(&view)
	m.schedule(&view, 0)
}

func (m *Monitor) storeEntry(entry domain.IndexEntry) {
	if position, ok := m.positions[entry.ID]; ok {
		m.entries[position] = entry
		return
	}
	m.positions[entry.ID] = len(m.entries)
	m.entries = append(m.entries, entry)
}

func (m *Monitor) updated(view *View) {
	view.RefreshState()
	m.listener.Updated(cloneView(*view))
	m.publish()
}

func (m *Monitor) clearPending() {
	for _, view := range m.views {
		if len(view.Pending) == 0 {
			continue
		}
		view.Pending = map[int]struct{}{}
		view.RefreshState()
		m.listener.Updated(cloneView(*view))
	}
	m.publish()
}
