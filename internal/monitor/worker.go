package monitor

import (
	"context"
	"errors"
	"time"

	"github.com/yuggr/transpane/internal/cache"
	"github.com/yuggr/transpane/internal/config"
	"github.com/yuggr/transpane/internal/protection"
	"github.com/yuggr/transpane/internal/translate"
)

func (m *Monitor) sendReader(request readerRequest) {
	select {
	case m.readerRequests <- request:
	case <-m.ctx.Done():
	}
}

func (m *Monitor) readerLoop() {
	defer m.workers.Done()
	for {
		select {
		case <-m.ctx.Done():
			return
		case request := <-m.readerRequests:
			if request.generation != m.currentGeneration.Load() {
				m.respondReader(readerResponse{op: request.op, generation: request.generation, purpose: request.purpose, count: request.count})
				continue
			}
			response := readerResponse{op: request.op, generation: request.generation, purpose: request.purpose, count: request.count}
			switch request.op {
			case "scan":
				scan, err := request.reader.ScanAll()
				response.scan = scan
				response.err = err
			case "read":
				messages, err := request.reader.ReadMessages(request.entries)
				response.messages = messages
				response.err = err
			case "poll":
				response.poll = request.reader.Poll()
			}
			m.respondReader(response)
		}
	}
}

func (m *Monitor) respondReader(response readerResponse) {
	select {
	case m.readerResponses <- response:
	case <-m.ctx.Done():
	}
}

func (m *Monitor) translationLoop() {
	defer m.workers.Done()
	memo := map[string]string{}
	for {
		select {
		case <-m.ctx.Done():
			return
		case task := <-m.translationTasks:
			if task.reconnect {
				ctx, cancel := context.WithTimeout(m.ctx, time.Duration(config.TotalTimeoutSeconds*float64(time.Second)))
				_, err := m.client.ListModels(ctx)
				cancel()
				response := translationResponse{reconnect: true, generation: task.generation, reconnectOK: err == nil}
				if err != nil {
					var failure *translate.Failure
					if errors.As(err, &failure) {
						response.errKind = string(failure.Kind)
						response.status = failure.Status
						response.serverUnavailable = failure.ServerUnavailable()
					} else {
						response.errKind = string(translate.ErrorKindConnect)
						response.serverUnavailable = true
					}
				}
				m.respondTranslation(response)
				continue
			}
			response := m.translateSegment(m.ctx, task.job, memo)
			m.respondTranslation(response)
		}
	}
}

func (m *Monitor) translateSegment(fallback context.Context, job *Job, memo map[string]string) (response translationResponse) {
	response = translationResponse{job: job}
	defer func() {
		status := m.cache.Status()
		response.cacheStatus = &status
	}()
	if job.NextIndex >= len(job.Segments) {
		response.errKind = string(translate.ErrorKindCancelled)
		return response
	}
	segment := job.Segments[job.NextIndex]
	key := cache.Key(m.config.BaseURL, m.config.Model, m.config.TargetLang, m.config.Form, segment.Text)
	ctx := job.Ctx //nolint:contextcheck // per-generation context from schedule()
	if ctx == nil {
		ctx = fallback
	}
	if err := ctx.Err(); err != nil {
		response.errKind = string(translate.ErrorKindCancelled)
		return response
	}
	if translated, ok := memo[key]; ok && protection.ValidateSegmentTranslation(translated, segment.Markers) == protection.ViolationNone {
		response.ok = true
		response.translated = translated
		return response
	}
	if cached, ok := m.cache.Get(key); ok && protection.ValidateSegmentTranslation(cached, segment.Markers) == protection.ViolationNone {
		memo[key] = cached
		response.ok = true
		response.translated = cached
		return response
	}
	if err := ctx.Err(); err != nil {
		response.errKind = string(translate.ErrorKindCancelled)
		return response
	}
	if !m.requestPermission(ctx, job) {
		response.errKind = string(translate.ErrorKindCancelled)
		return response
	}
	if err := ctx.Err(); err != nil {
		response.errKind = string(translate.ErrorKindCancelled)
		return response
	}
	translated, err := m.client.Translate(ctx, segment.Text)
	if err != nil {
		var failure *translate.Failure
		if errors.As(err, &failure) {
			response.errKind = string(failure.Kind)
			response.status = failure.Status
		} else {
			response.errKind = string(translate.ErrorKindConnect)
		}
		return response
	}
	if violation := protection.ValidateSegmentTranslation(translated, segment.Markers); violation != protection.ViolationNone {
		response.violation = violation
		return response
	}
	memo[key] = translated
	if ctx.Err() == nil {
		m.cache.Put(key, translated, timestampNow())
	}
	response.ok = true
	response.translated = translated
	return response
}

// timestampNow matches Python datetime.now(UTC).isoformat(): six fractional
// digits when microseconds are non-zero, otherwise no fraction.
func timestampNow() string {
	now := time.Now().UTC()
	if now.Nanosecond()/1000 == 0 {
		return now.Format("2006-01-02T15:04:05-07:00")
	}
	return now.Format("2006-01-02T15:04:05.000000-07:00")
}

func (m *Monitor) respondTranslation(response translationResponse) {
	select {
	case m.translationResponses <- response:
	case <-m.ctx.Done():
	}
}
