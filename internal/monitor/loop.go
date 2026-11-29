package monitor

import "time"

func (m *Monitor) publish() {
	views := make([]View, 0, len(m.order))
	for _, key := range m.order {
		if view, ok := m.views[key]; ok {
			views = append(views, cloneView(*view))
		}
	}
	m.snapshotMu.Lock()
	m.snapshot = views
	if m.session != nil {
		copy := *m.session
		m.snapshotSession = &copy
	} else {
		m.snapshotSession = nil
	}
	m.snapshotMu.Unlock()
}

func (m *Monitor) emitStatus() {
	m.publish()
	status := Status{
		Server:     m.connection.Label(),
		Pending:    m.scheduler.Pending(),
		LastUpdate: m.lastUpdate,
		Note:       m.note,
		Error:      m.connectionError,
		CacheNote:  "",
		Session:    "",
	}
	if !m.cacheStatus.Available {
		status.CacheNote = m.cacheStatus.Message + "（再起動後は再翻訳が必要です）"
	}
	if m.session != nil {
		status.Session = m.session.Provider.Label() + " / " + m.session.DisplayID()
	}
	m.listener.Status(status)
}

func (m *Monitor) loop() {
	defer close(m.done)
	defer m.shutdown()
	ticker := time.NewTicker(m.pollInterval)
	defer ticker.Stop()
	m.emitStatus()
	for {
		select {
		case <-m.ctx.Done():
			return
		case event := <-m.events:
			switch request := event.(type) {
			case switchRequest:
				m.handleSwitch(request)
			case retryRequest:
				m.handleRetry()
			case historyRequest:
				m.handleHistory(request.done)
			case permissionRequest:
				m.handlePermission(request)
			case closeRequest:
				return
			}
		case response := <-m.readerResponses:
			m.handleReaderResponse(response)
		case response := <-m.translationResponses:
			m.handleTranslationResponse(response)
		case <-ticker.C:
			m.pollTick()
		}
	}
}

func (m *Monitor) shutdown() {
	m.genCancel()
	m.cancel()
	if m.pendingSwitch != nil {
		close(m.pendingSwitch)
		m.pendingSwitch = nil
	}
	m.workers.Wait()
	_ = m.client.Close()
	_ = m.cache.Close()
}

func (m *Monitor) handleReaderResponse(response readerResponse) {
	if response.generation != m.generation {
		return
	}
	m.readerBusy = false
	switch response.op {
	case "scan":
		m.handleScan(response)
	case "read":
		m.handleRead(response)
	case "poll":
		m.handlePoll(response.poll)
	}
	m.maybeStartHistory()
}
