package monitor

import (
	"context"
	"time"

	"github.com/yuggr/transpane/internal/domain"
	"github.com/yuggr/transpane/internal/protection"
	"github.com/yuggr/transpane/internal/translate"
)

func (m *Monitor) schedule(view *View, priority int) {
	if m.stopped || view.Message.Kind == domain.MessageKindUser {
		return
	}
	units := view.Doc.TranslatableUnits()
	if len(units) == 0 {
		return
	}
	view.State = domain.TranslationStateQueued
	for _, unit := range units {
		view.Pending[unit.ID] = struct{}{}
		ctx, cancel := context.WithCancel(m.genCtx)
		job := &Job{
			Ref: domain.TaskRef{
				Session:    m.session.Key(),
				Generation: m.generation,
				Message:    domain.MessageKey{ThreadID: view.Message.ThreadID, ID: view.Message.ID},
				Revision:   view.Message.Revision,
				UnitID:     unit.ID,
			},
			Segments: unit.Segments,
			Priority: priority,
			Ctx:      ctx,
			Cancel:   cancel,
		}
		m.scheduler.Submit(job)
	}
	m.updated(view)
	m.dispatch()
}

func (m *Monitor) dispatch() {
	for {
		if m.paused || m.reconnecting || m.scheduler.Inflight() != nil {
			return
		}
		job := m.scheduler.Next()
		if job == nil {
			return
		}
		if job.cancelled() || !m.refCurrent(job.Ref) {
			job.cancel()
			m.scheduler.Complete(job, false)
			continue
		}
		select {
		case m.translationTasks <- translationTask{job: job}:
			return
		case <-m.ctx.Done():
			job.cancel()
			m.scheduler.Complete(job, false)
			return
		}
	}
}

func (m *Monitor) handlePermission(request permissionRequest) {
	allowed := !m.paused && !m.reconnecting && !request.job.cancelled() && request.job == m.scheduler.Inflight() && m.refCurrent(request.job.Ref)
	select {
	case request.reply <- allowed:
	case <-m.ctx.Done():
	}
}

func (m *Monitor) requestPermission(ctx context.Context, job *Job) bool {
	reply := make(chan bool, 1)
	select {
	case m.events <- permissionRequest{job: job, reply: reply}:
	case <-ctx.Done():
		return false
	}
	select {
	case allowed := <-reply:
		return allowed
	case <-ctx.Done():
		return false
	}
}

func (m *Monitor) handleTranslationResponse(response translationResponse) {
	if response.reconnect {
		m.handleReconnect(response)
		return
	}
	job := response.job
	if job == nil || job != m.scheduler.Inflight() {
		return
	}
	// Cache health is session-independent shared state. Update it even when
	// the job is cancelled, but keep the cancelled job's translation/UI,
	// pause and connection effects out of the new generation.
	if response.cacheStatus != nil {
		if m.cacheStatus != *response.cacheStatus {
			m.cacheStatus = *response.cacheStatus
			defer m.emitStatus()
		}
	}
	if job.cancelled() {
		// A cancelled job from an older revision may still match the current
		// revision string after A→B→A. Only release its accounting.
		m.scheduler.Complete(job, false)
		m.dispatch()
		m.emitStatus()
		return
	}
	if !m.refCurrent(job.Ref) {
		m.scheduler.Complete(job, false)
		job.cancel()
		m.dispatch()
		m.emitStatus()
		return
	}
	if !response.ok {
		m.applyTranslationFailure(job, response)
		return
	}
	m.applyTranslationSegment(job, response)
}

func (m *Monitor) applyTranslationFailure(job *Job, response translationResponse) {
	m.scheduler.Complete(job, false)
	job.cancel()
	view := m.resultView(job.Ref)
	if view != nil {
		delete(view.Pending, job.Ref.UnitID)
		view.Failed[job.Ref.UnitID] = struct{}{}
		if label := failureLabel(response); label != "" {
			view.ErrorLabels[label] = struct{}{}
		}
		view.RefreshState()
		m.updated(view)
	}
	if response.errKind != "cancelled" {
		m.applyFailure(response.errKind, response.status)
	}
	m.lastUpdate = time.Now().Format("15:04:05")
	m.emitStatus()
	m.dispatch()
}

// failureLabel names the observed failure. Validation violations are owned by
// the protection layer; the other kinds are transport or API failures.
func failureLabel(response translationResponse) string {
	if response.violation != protection.ViolationNone {
		return response.violation.Label()
	}
	if response.errKind == "" || response.errKind == "cancelled" {
		return ""
	}
	return translate.ErrorKind(response.errKind).Label()
}

func (m *Monitor) applyTranslationSegment(job *Job, response translationResponse) {
	job.Results = append(job.Results, SegmentResult{OK: true, Text: response.translated})
	job.NextIndex++
	if !m.refCurrent(job.Ref) {
		m.scheduler.Complete(job, false)
		job.cancel()
		m.emitStatus()
		m.dispatch()
		return
	}
	if job.NextIndex < len(job.Segments) {
		m.scheduler.Complete(job, true)
		m.emitStatus()
		m.dispatch()
		return
	}
	m.finishTranslation(job)
}

func (m *Monitor) finishTranslation(job *Job) {
	m.scheduler.Complete(job, false)
	job.cancel()
	combined := ""
	for index, result := range job.Results {
		combined += result.Text + job.Segments[index].Trailing
	}
	if view := m.resultView(job.Ref); view != nil {
		delete(view.Pending, job.Ref.UnitID)
		view.Translations[job.Ref.UnitID] = combined
		view.RefreshState()
		m.updated(view)
	}
	m.connection = ConnectionConnected
	m.connectionError = ""
	m.lastUpdate = time.Now().Format("15:04:05")
	m.emitStatus()
	m.dispatch()
}

func (m *Monitor) applyFailure(kind string, status int) {
	errorKind := translate.ErrorKind(kind)
	unavailable := errorKind == translate.ErrorKindConnect || errorKind == translate.ErrorKindTimeout ||
		(errorKind == translate.ErrorKindHTTP && status >= 500)
	if unavailable {
		m.paused = true
		m.connection = ConnectionFailed
		m.connectionError = errorKind.Label()
		return
	}
	m.connection = ConnectionConnected
}

func (m *Monitor) refCurrent(ref domain.TaskRef) bool {
	if m.stopped || m.session == nil || ref.Generation != m.generation || ref.Session != m.session.Key() {
		return false
	}
	view, ok := m.views[ref.Message]
	if !ok || view.Message.Revision != ref.Revision {
		return false
	}
	for _, unit := range view.Doc.TranslatableUnits() {
		if unit.ID == ref.UnitID {
			return true
		}
	}
	return false
}

func (m *Monitor) resultView(ref domain.TaskRef) *View {
	if !m.refCurrent(ref) {
		return nil
	}
	return m.views[ref.Message]
}

func (m *Monitor) cancelRevisionJobs(threadID, messageID, revision string) {
	match := func(job *Job) bool {
		return job.Ref.Message.ThreadID == threadID && job.Ref.Message.ID == messageID && job.Ref.Revision == revision
	}
	if inflight := m.scheduler.Inflight(); inflight != nil && match(inflight) {
		inflight.cancel()
	}
	m.scheduler.DropWhere(match)
}

func (m *Monitor) handleReconnect(response translationResponse) {
	if response.generation != m.generation {
		return
	}
	m.reconnecting = false
	if response.reconnectOK {
		m.paused = false
		m.connection = ConnectionConnected
		m.connectionError = ""
		m.note = ""
		if m.retryAfterReconnect {
			m.requeueFailed()
		}
	} else {
		m.note = "翻訳サーバーへの再接続に失敗しました"
		if response.serverUnavailable {
			m.connection = ConnectionFailed
		} else {
			m.connection = ConnectionConnected
		}
		m.connectionError = translate.ErrorKind(response.errKind).Label()
	}
	m.retryAfterReconnect = false
	m.emitStatus()
	m.dispatch()
}

func (m *Monitor) requeueFailed() {
	for _, key := range m.order {
		view, ok := m.views[key]
		if !ok || view.Message.Kind == domain.MessageKindUser {
			continue
		}
		failedUnits := []protection.Unit{}
		for _, unit := range view.Doc.TranslatableUnits() {
			if _, failed := view.Failed[unit.ID]; failed {
				failedUnits = append(failedUnits, unit)
			}
		}
		if len(failedUnits) == 0 {
			continue
		}
		for _, unit := range failedUnits {
			delete(view.Failed, unit.ID)
			view.Pending[unit.ID] = struct{}{}
			ctx, cancel := context.WithCancel(m.genCtx)
			job := &Job{
				Ref: domain.TaskRef{
					Session:    m.session.Key(),
					Generation: m.generation,
					Message:    domain.MessageKey{ThreadID: view.Message.ThreadID, ID: view.Message.ID},
					Revision:   view.Message.Revision,
					UnitID:     unit.ID,
				},
				Segments: unit.Segments,
				Priority: 0,
				Ctx:      ctx,
				Cancel:   cancel,
			}
			m.scheduler.Submit(job)
		}
		view.ErrorLabels = map[string]struct{}{}
		view.RefreshState()
		m.updated(view)
	}
	m.dispatch()
}

func (m *Monitor) handleRetry() {
	if m.stopped || m.state != stateWatching {
		return
	}
	if m.paused {
		if m.reconnecting {
			return
		}
		m.reconnecting = true
		m.retryAfterReconnect = true
		select {
		case m.translationTasks <- translationTask{reconnect: true, generation: m.generation}:
		case <-m.ctx.Done():
		}
		return
	}
	m.requeueFailed()
	m.emitStatus()
}
