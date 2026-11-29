package monitor

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/yuggr/transpane/internal/config"
	"github.com/yuggr/transpane/internal/domain"
	"github.com/yuggr/transpane/internal/transcript"
)

func (m *Monitor) handleSwitch(request switchRequest) {
	m.finishPendingSwitch()
	oldGeneration := m.generation
	m.generation++
	m.currentGeneration.Store(m.generation)
	m.scheduler.CancelGeneration(oldGeneration)
	m.genCancel()
	m.genCtx, m.genCancel = context.WithCancel(m.ctx)
	if request.session == nil {
		close(request.done)
		return
	}
	m.session = request.session
	m.entries = nil
	m.positions = map[string]int{}
	m.views = map[domain.MessageKey]*View{}
	m.order = nil
	m.visible = 0
	m.stopped = false
	m.note = ""
	m.state = stateLoading
	m.historyPending = 0
	m.resetGenerationTransient()
	m.lastUpdate = time.Now().Format("15:04:05")
	if m.readerFactory != nil {
		m.reader = m.readerFactory(*request.session)
	} else {
		m.reader = transcript.ReaderForSession(*request.session, m.config.SessionsRoot, m.config.ClaudeProjectsRoot)
	}
	m.pendingSwitch = request.done
	m.readerBusy = true
	m.sendReader(readerRequest{
		op:         "scan",
		generation: m.generation,
		reader:     m.reader,
		purpose:    "initial",
	})
	m.emitStatus()
}

// resetGenerationTransient clears reconnect state that belongs to the old
// generation. The paused state is intentionally kept: a new generation still
// needs a successful GET before translation resumes.
func (m *Monitor) resetGenerationTransient() {
	m.reconnecting = false
	m.retryAfterReconnect = false
}

func (m *Monitor) finishPendingSwitch() {
	if m.pendingSwitch != nil {
		close(m.pendingSwitch)
		m.pendingSwitch = nil
	}
}

func (m *Monitor) handleScan(response readerResponse) {
	if response.err != nil {
		m.stop("ログを読み取れません（許可範囲外の可能性）", true)
		return
	}
	scan := response.scan
	if scan.UnsupportedMode != nil {
		m.stop(fmt.Sprintf("未対応の履歴形式: %s（本文は送信しません）", *scan.UnsupportedMode), true)
		return
	}
	if scan.ThreadChanged != nil {
		m.stop("ログのセッションIDが変更されました（自動切替しません）", true)
		return
	}
	if response.purpose == "initial" {
		if scan.Stats.Extracted == 0 {
			m.note = "対象イベント未検出（ログ形式または内部イベントのみ）"
		}
	} else if scan.Stats.Extracted == 0 {
		m.note += " / 対象イベント未検出"
	}
	selected := m.setScanEntries(scan)
	m.readerBusy = true
	m.sendReader(readerRequest{
		op:         "read",
		generation: m.generation,
		reader:     m.reader,
		entries:    selected,
		purpose:    response.purpose,
		count:      len(selected),
	})
}

func (m *Monitor) setScanEntries(scan transcript.ScanResult) []domain.IndexEntry {
	m.entries = append([]domain.IndexEntry(nil), scan.Entries...)
	m.positions = make(map[string]int, len(m.entries))
	for index, entry := range m.entries {
		m.positions[entry.ID] = index
	}
	m.visible = config.InitialMessageCount
	if m.visible > len(m.entries) {
		m.visible = len(m.entries)
	}
	return m.entries[len(m.entries)-m.visible:]
}

func (m *Monitor) handleRead(response readerResponse) {
	if response.err != nil {
		m.handleReadError(response)
		return
	}
	m.applyReadMessages(response)
}

func (m *Monitor) handleReadError(response readerResponse) {
	var readErr *transcript.ReadError
	if !errors.As(response.err, &readErr) {
		m.stop("ログを読み取れません", true)
		return
	}
	if readErr.Reason == "index_mismatch" {
		if response.purpose == "rebuild" {
			m.stop("索引とログの内容が一致しません（監視停止）", true)
			return
		}
		m.rebuild(m.generation, "索引不一致のため再構築しました")
		return
	}
	if response.purpose == "history" {
		m.handleHistoryReadError(readErr)
		return
	}
	m.stop(m.readErrorNote(readErr), true)
}

// handleHistoryReadError keeps the current display for a denied/halted/
// unsupported history read; only an explicit switch may recover.
func (m *Monitor) handleHistoryReadError(readErr *transcript.ReadError) {
	if readErr.Reason == "missing" {
		m.historyPending = 0
		m.note = "ログ取得停止（ファイルが見つかりません）"
		m.emitStatus()
		return
	}
	if readErr.Reason == "read" {
		m.historyPending = 0
		m.note = "ログを読み取れません"
		m.emitStatus()
		return
	}
	m.stop(m.readErrorNote(readErr), false)
}

func (m *Monitor) applyReadMessages(response readerResponse) {
	switch response.purpose {
	case "initial", "rebuild":
		m.state = stateWatching
		m.stopped = false
		m.replaceViews(response.messages)
		m.finishPendingSwitch()
		m.emitStatus()
	case "history":
		m.visible += response.count
		m.prependViews(response.messages)
		m.emitStatus()
	}
}

func (m *Monitor) replaceViews(messages []domain.Message) {
	m.views = map[domain.MessageKey]*View{}
	m.order = nil
	ordered := make([]*View, 0, len(messages))
	for _, message := range messages {
		view := newView(message)
		key := domain.MessageKey{ThreadID: message.ThreadID, ID: message.ID}
		m.views[key] = &view
		m.order = append(m.order, key)
		ordered = append(ordered, &view)
	}
	m.listener.Reset(m.session, cloneViews(m.collect()))
	for index := len(ordered) - 1; index >= 0; index-- {
		m.schedule(ordered[index], 1)
	}
}

func (m *Monitor) rebuild(generation uint64, note string) {
	if generation != m.generation || m.session == nil || m.reader == nil {
		return
	}
	oldGeneration := m.generation
	m.generation++
	m.currentGeneration.Store(m.generation)
	m.scheduler.CancelGeneration(oldGeneration)
	m.genCancel()
	m.genCtx, m.genCancel = context.WithCancel(m.ctx)
	m.resetGenerationTransient()
	m.historyPending = 0
	m.clearPending()
	m.stopped = true
	m.state = stateRebuilding
	m.note = note
	m.readerBusy = true
	m.emitStatus()
	m.sendReader(readerRequest{
		op:         "scan",
		generation: m.generation,
		reader:     m.reader,
		purpose:    "rebuild",
	})
}

func (m *Monitor) stop(note string, reset bool) {
	oldGeneration := m.generation
	m.generation++
	m.currentGeneration.Store(m.generation)
	m.scheduler.CancelGeneration(oldGeneration)
	m.genCancel()
	m.genCtx, m.genCancel = context.WithCancel(m.ctx)
	m.resetGenerationTransient()
	m.historyPending = 0
	m.clearPending()
	m.stopped = true
	m.state = stateStopped
	m.note = note
	if reset {
		m.views = map[domain.MessageKey]*View{}
		m.order = nil
		m.entries = nil
		m.positions = map[string]int{}
		m.visible = 0
		m.listener.Reset(m.session, []View{})
	}
	m.finishPendingSwitch()
	m.emitStatus()
}

func (m *Monitor) readErrorNote(err *transcript.ReadError) string {
	switch err.Reason {
	case "denied":
		return "監視停止（許可範囲外のパスです）"
	case "halted":
		return "ログのセッションIDが変更されました（自動切替しません）"
	case "missing":
		return "ログを読み取れません（ファイルが見つかりません）"
	default:
		return "ログを読み取れません"
	}
}
