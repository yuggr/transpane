package tui

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/yuggr/transpane/internal/monitor"
)

type statusBarrier struct {
	*App
	entered chan struct{}
	once    sync.Once
}

func (l *statusBarrier) Status(status monitor.Status) {
	l.once.Do(func() { close(l.entered) })
	l.App.Status(status)
}

func TestInputWithFullMonitorAndNotificationQueues(t *testing.T) {
	for _, key := range []string{"h", "r"} {
		t.Run(key, func(t *testing.T) {
			app := newTestApp()
			ctx, cancel := context.WithCancel(t.Context())
			app.ctx = ctx
			app.config.CachePath = filepath.Join(t.TempDir(), "cache.sqlite3")
			for range cap(app.messages) {
				app.messages <- statusMsg{status: monitor.Status{Note: "queued notification"}}
			}
			listener := &statusBarrier{App: app, entered: make(chan struct{})}
			app.monitor = monitor.New(ctx, app.config, listener, monitor.Options{PollInterval: time.Hour})
			t.Cleanup(func() {
				cancel()
				_ = app.monitor.Close()
			})
			select {
			case <-listener.entered:
			case <-time.After(3 * time.Second):
				t.Fatal("monitor did not reach the full notification queue")
			}

			// Monitor.events has 64 slots. Its loop cannot consume requests
			// until the initial status can enter the full notification queue.
			for range 64 {
				app.Update(tea.KeyPressMsg{Code: rune(key[0]), Text: key})
			}
			returned := make(chan struct{})
			go func() {
				app.Update(tea.KeyPressMsg{Code: rune(key[0]), Text: key})
				close(returned)
			}()
			select {
			case <-returned:
			case <-time.After(3 * time.Second):
				cancel()
				<-returned
				t.Fatal("key Update waited for monitor input space while notifications were full")
			}

			_, quit := app.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
			if quit == nil {
				t.Fatal("quit key did not produce a command under backpressure")
			}
			if _, ok := quit().(tea.QuitMsg); !ok {
				t.Fatal("quit key did not request program exit")
			}
			_, next := app.Update(app.waitForEvent()())
			if app.status.Note != "queued notification" || next == nil {
				t.Fatal("Update did not process the notification and resume receiving")
			}
			// Drain the queued notifications and the monitor's initial status.
			for range cap(app.messages) {
				_, next = app.Update(next())
			}
			app.Update(tea.KeyPressMsg{Code: rune(key[0]), Text: key})
		})
	}
}
