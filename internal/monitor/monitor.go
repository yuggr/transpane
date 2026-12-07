// Package monitor owns session state, polling and translation scheduling.
package monitor

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yuggr/transpane/internal/cache"
	"github.com/yuggr/transpane/internal/config"
	"github.com/yuggr/transpane/internal/domain"
	"github.com/yuggr/transpane/internal/protection"
	"github.com/yuggr/transpane/internal/transcript"
	"github.com/yuggr/transpane/internal/translate"
)

type state string

const (
	stateIdle       state = "idle"
	stateLoading    state = "loading"
	stateWatching   state = "watching"
	stateRebuilding state = "rebuilding"
	stateStopped    state = "stopped"
)

// Listener receives immutable snapshots from the monitor goroutine.
type Listener interface {
	Reset(*domain.SessionInfo, []View)
	Added(View)
	Prepended([]View)
	Updated(View)
	Status(Status)
}

// Options injects test doubles and tuning values.
type Options struct {
	Client        *translate.Client
	Cache         segmentCache
	SchedulerMax  int
	PollInterval  time.Duration
	ReaderFactory func(domain.SessionInfo) reader
}

// segmentCache is the subset of the SQLite cache used by the worker.
type segmentCache interface {
	Get(string) (string, bool)
	Put(string, string, string)
	Status() cache.Status
	Close() error
}

// reader is the bounded transcript reader used by the monitor. The concrete
// implementation is *transcript.Reader; tests may substitute a scripted one.
type reader interface {
	ScanAll() (transcript.ScanResult, error)
	Poll() transcript.PollResult
	ReadMessages([]domain.IndexEntry) ([]domain.Message, error)
}

type switchRequest struct {
	session *domain.SessionInfo
	done    chan struct{}
}

type retryRequest struct{}

type historyRequest struct{ done chan struct{} }

type permissionRequest struct {
	job   *Job
	reply chan bool
}

type closeRequest struct{}

type readerRequest struct {
	op         string
	generation uint64
	reader     reader
	entries    []domain.IndexEntry
	purpose    string
	count      int
}

type readerResponse struct {
	op         string
	generation uint64
	purpose    string
	scan       transcript.ScanResult
	messages   []domain.Message
	poll       transcript.PollResult
	err        error
	count      int
}

type translationTask struct {
	job        *Job
	reconnect  bool
	generation uint64
}

type translationResponse struct {
	job               *Job
	generation        uint64
	cacheStatus       *cache.Status
	ok                bool
	translated        string
	errKind           string
	violation         protection.Violation
	status            int
	reconnect         bool
	reconnectOK       bool
	serverUnavailable bool
}

// Monitor owns all mutable session and queue state.
type Monitor struct {
	ctx      context.Context
	cancel   context.CancelFunc
	config   config.Config
	listener Listener

	events               chan any
	readerRequests       chan readerRequest
	readerResponses      chan readerResponse
	translationTasks     chan translationTask
	translationResponses chan translationResponse
	done                 chan struct{}
	workers              sync.WaitGroup

	client        *translate.Client
	cache         segmentCache
	readerFactory func(domain.SessionInfo) reader

	currentGeneration atomic.Uint64
	snapshotMu        sync.RWMutex
	snapshot          []View
	snapshotSession   *domain.SessionInfo

	// Owned by the event loop.
	generation          uint64
	state               state
	session             *domain.SessionInfo
	reader              reader
	entries             []domain.IndexEntry
	positions           map[string]int
	visible             int
	views               map[domain.MessageKey]*View
	order               []domain.MessageKey
	stopped             bool
	note                string
	lastUpdate          string
	scheduler           *Scheduler
	paused              bool
	connection          ConnectionState
	connectionError     string
	cacheStatus         cache.Status
	readerBusy          bool
	reconnecting        bool
	retryAfterReconnect bool
	pendingSwitch       chan struct{}
	genCtx              context.Context
	genCancel           context.CancelFunc
	pollInterval        time.Duration
	historyPending      int
}

// New starts the monitor event loop and its single reader and translation
// workers.
func New(ctx context.Context, cfg config.Config, listener Listener, options Options) *Monitor {
	child, cancel := context.WithCancel(ctx)
	client := options.Client
	if client == nil {
		client = translate.NewClient(cfg.BaseURL, cfg.Model, cfg.TargetLang, cfg.Form)
	}
	cacheInstance := options.Cache
	if cacheInstance == nil {
		cacheInstance = cache.Open(cfg.CachePath)
	}
	maxJobs := options.SchedulerMax
	if maxJobs <= 0 {
		maxJobs = config.MaxPendingJobs
	}
	interval := options.PollInterval
	if interval <= 0 {
		interval = time.Duration(config.PollIntervalSeconds * float64(time.Second))
	}
	monitor := &Monitor{
		ctx:                  child,
		cancel:               cancel,
		config:               cfg,
		listener:             listener,
		events:               make(chan any, 64),
		readerRequests:       make(chan readerRequest, 16),
		readerResponses:      make(chan readerResponse, 16),
		translationTasks:     make(chan translationTask, 2),
		translationResponses: make(chan translationResponse, 16),
		done:                 make(chan struct{}),
		client:               client,
		cache:                cacheInstance,
		state:                stateIdle,
		positions:            map[string]int{},
		views:                map[domain.MessageKey]*View{},
		scheduler:            NewScheduler(maxJobs),
		connection:           ConnectionUnknown,
		cacheStatus:          cacheInstance.Status(),
		pollInterval:         interval,
		readerFactory:        options.ReaderFactory,
	}
	monitor.genCtx, monitor.genCancel = context.WithCancel(child)
	monitor.lastUpdate = time.Now().Format("15:04:05")
	monitor.workers.Add(2)
	go monitor.readerLoop()
	go monitor.translationLoop() //nolint:contextcheck // worker derives from monitor context
	go monitor.loop()
	return monitor
}

// Start selects a session and waits for its initial window to load.
func (m *Monitor) Start(session *domain.SessionInfo) {
	if session != nil {
		m.Switch(*session)
	}
}

// Switch selects a new session and waits until the initial load settles.
func (m *Monitor) Switch(session domain.SessionInfo) {
	done := make(chan struct{})
	request := switchRequest{session: &session, done: done}
	select {
	case m.events <- request:
	case <-m.done:
		return
	case <-m.ctx.Done():
		return
	}
	select {
	case <-done:
	case <-m.done:
	case <-m.ctx.Done():
	}
}

// Retry reconnects when paused and resends only failed units.
// It returns without queuing a request when the event queue is full.
func (m *Monitor) Retry() {
	select {
	case m.events <- retryRequest{}:
	case <-m.done:
	case <-m.ctx.Done():
	default:
	}
}

// AddHistory adds the previous 50 messages.
// It returns without queuing a request when the event queue is full.
func (m *Monitor) AddHistory() {
	select {
	case m.events <- historyRequest{}:
	case <-m.done:
	case <-m.ctx.Done():
	default:
	}
}

// addHistorySync is used by deterministic tests to wait until the request has
// been accepted (queued during a poll or started). The public TUI method stays
// non-blocking so listener backpressure cannot deadlock Update.
func (m *Monitor) addHistorySync() {
	done := make(chan struct{})
	select {
	case m.events <- historyRequest{done: done}:
	case <-m.done:
		return
	case <-m.ctx.Done():
		return
	}
	select {
	case <-done:
	case <-m.done:
	case <-m.ctx.Done():
	}
}

// Views returns a deep copy of the published snapshot.
func (m *Monitor) Views() []View {
	m.snapshotMu.RLock()
	defer m.snapshotMu.RUnlock()
	return cloneViews(m.snapshot)
}

// Session returns a copy of the current session.
func (m *Monitor) Session() *domain.SessionInfo {
	m.snapshotMu.RLock()
	defer m.snapshotMu.RUnlock()
	if m.snapshotSession == nil {
		return nil
	}
	copy := *m.snapshotSession
	return &copy
}

// Close stops workers and releases the cache.
func (m *Monitor) Close() error {
	select {
	case m.events <- closeRequest{}:
	case <-m.ctx.Done():
	case <-m.done:
	}
	// m.done closes only after workers have joined and the client/cache have
	// been closed by shutdown. Do not treat request receipt as completion.
	<-m.done
	return nil
}
