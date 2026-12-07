package monitor

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/yuggr/transpane/internal/domain"
	"github.com/yuggr/transpane/internal/translate"
)

type inputBarrierListener struct {
	testListener
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (l *inputBarrierListener) Status(status Status) {
	l.testListener.Status(status)
	l.once.Do(func() {
		close(l.entered)
		<-l.release
	})
}

func TestInputReturnsWhileEventQueueIsFull(t *testing.T) {
	for _, action := range []struct {
		name    string
		request func(*Monitor)
	}{
		{name: "retry", request: (*Monitor).Retry},
		{name: "history", request: (*Monitor).AddHistory},
	} {
		t.Run(action.name, func(t *testing.T) {
			cfg := testConfig(t)
			listener := &inputBarrierListener{entered: make(chan struct{}), release: make(chan struct{})}
			monitor := New(context.Background(), cfg, listener, Options{
				Client:        translate.NewClient(cfg.BaseURL, cfg.Model, cfg.TargetLang, cfg.Form, translate.WithTransport(&fakeTransport{})),
				PollInterval:  time.Hour,
				ReaderFactory: func(domain.SessionInfo) reader { return &scriptedReader{} },
			})
			var release sync.Once
			t.Cleanup(func() {
				release.Do(func() { close(listener.release) })
				monitor.cancel()
				_ = monitor.Close()
			})
			select {
			case <-listener.entered:
			case <-time.After(2 * time.Second):
				t.Fatal("monitor did not enter notification barrier")
			}
			for range cap(monitor.events) {
				monitor.events <- historyRequest{}
			}
			returned := make(chan struct{})
			go func() {
				action.request(monitor)
				close(returned)
			}()
			select {
			case <-returned:
			case <-time.After(2 * time.Second):
				t.Error("input blocked on full event queue before notification consumer resumed")
			}
			release.Do(func() { close(listener.release) })
			select {
			case <-returned:
			case <-time.After(2 * time.Second):
				t.Fatal("input did not finish after notification consumer resumed")
			}
			settled := make(chan struct{})
			go func() {
				monitor.Switch(domain.SessionInfo{ThreadID: "t", Provider: domain.ProviderCodex})
				close(settled)
			}()
			select {
			case <-settled:
			case <-time.After(2 * time.Second):
				t.Fatal("monitor did not resume processing requests")
			}
		})
	}
}
