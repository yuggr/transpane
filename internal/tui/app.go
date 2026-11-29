// Package tui is the Bubble Tea presentation layer.
package tui

import (
	"context"
	"sync/atomic"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"github.com/yuggr/transpane/internal/config"
	"github.com/yuggr/transpane/internal/domain"
	"github.com/yuggr/transpane/internal/monitor"
	"github.com/yuggr/transpane/internal/transcript"
)

type resetMsg struct {
	session *domain.SessionInfo
	views   []monitor.View
}
type (
	addedMsg     struct{ view monitor.View }
	prependedMsg struct{ views []monitor.View }
	updatedMsg   struct{ view monitor.View }
	statusMsg    struct{ status monitor.Status }
	sessionsMsg  struct{ sessions []domain.SessionInfo }
	tickMsg      time.Time
)

type messageRange struct {
	start int
	end   int
	key   domain.MessageKey
}

// App is the viewer model. Monitor events arrive as Bubble Tea messages.
type App struct {
	ctx      context.Context
	config   config.Config
	initial  *domain.SessionInfo
	cwd      string
	source   *domain.Provider
	monitor  *monitor.Monitor
	messages chan tea.Msg

	width           int
	height          int
	viewport        viewport.Model
	styles          displayStyles
	views           []monitor.View
	index           map[domain.MessageKey]int
	ranges          []messageRange
	status          monitor.Status
	session         *domain.SessionInfo
	originalMode    bool
	autoScroll      bool
	picker          *pickerState
	sessions        []domain.SessionInfo
	catalog         *transcript.Catalog
	discovering     atomic.Bool
	emptyNote       string
	pendingPicker   bool
	pickerDismissed bool
}

// New creates a viewer. The monitor is created in Init so tests can drive
// Update without I/O.
func New(ctx context.Context, cfg config.Config, initial *domain.SessionInfo, cwd string, source *domain.Provider) *App {
	vp := viewport.New(viewport.WithWidth(80), viewport.WithHeight(22))
	vp.MouseWheelEnabled = true
	vp.SoftWrap = false
	app := &App{
		ctx:        ctx,
		config:     cfg,
		initial:    initial,
		cwd:        cwd,
		source:     source,
		messages:   make(chan tea.Msg, 256),
		width:      80,
		height:     24,
		viewport:   vp,
		styles:     newDisplayStyles(colorEnabled()),
		index:      map[domain.MessageKey]int{},
		catalog:    transcript.NewCatalog(cfg.SessionsRoot, cfg.ClaudeProjectsRoot, source),
		autoScroll: true,
	}
	return app
}

// Run starts the TUI and restores the terminal when it exits.
func Run(ctx context.Context, cfg config.Config, initial *domain.SessionInfo, cwd string, source *domain.Provider) error {
	viewCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	app := New(viewCtx, cfg, initial, cwd, source)
	program := tea.NewProgram(app, tea.WithContext(viewCtx))
	_, err := program.Run()
	// Stop event delivery before closing the monitor so a blocked listener
	// send can never prevent shutdown.
	cancel()
	if app.monitor != nil {
		_ = app.monitor.Close()
	}
	return err
}

func (a *App) Init() tea.Cmd {
	commands := []tea.Cmd{a.waitForEvent(), a.tickCmd()}
	if a.monitor == nil {
		a.monitor = monitor.New(a.ctx, a.config, a, monitor.Options{})
	}
	if a.initial != nil {
		initial := a.initial
		commands = append(commands, func() tea.Msg {
			a.monitor.Start(initial)
			return nil
		})
	} else {
		commands = append(commands, a.discoverCmd())
	}
	return tea.Batch(commands...)
}

func (a *App) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	if handled, cmd := a.handleMonitorMessage(message); handled {
		return a, cmd
	}
	switch msg := message.(type) {
	case nil:
		return a, nil
	case tea.WindowSizeMsg:
		a.width = msg.Width
		a.height = msg.Height
		a.relayout()
		return a, nil
	case tea.KeyPressMsg:
		return a.handleKey(msg)
	case tea.MouseMsg:
		updated, cmd := a.viewport.Update(msg)
		a.viewport = updated
		a.autoScroll = a.viewport.AtBottom()
		return a, cmd
	}
	return a, nil
}

func (a *App) handleMonitorMessage(message tea.Msg) (bool, tea.Cmd) {
	switch msg := message.(type) {
	case resetMsg:
		a.session = msg.session
		a.setViews(msg.views)
		a.rebuild(true)
		return true, a.waitForEvent()
	case addedMsg:
		a.upsert(msg.view)
		a.rebuild(true)
		return true, a.waitForEvent()
	case prependedMsg:
		a.prepend(msg.views)
		a.rebuild(true)
		return true, a.waitForEvent()
	case updatedMsg:
		a.upsert(msg.view)
		a.rebuild(true)
		return true, a.waitForEvent()
	case statusMsg:
		a.status = msg.status
		a.applyLayout()
		if a.autoScroll {
			a.viewport.GotoBottom()
		}
		return true, a.waitForEvent()
	case sessionsMsg:
		a.applySessions(msg.sessions)
		return true, nil
	case tickMsg:
		commands := []tea.Cmd{a.tickCmd()}
		if a.shouldDiscoverOnTick() {
			commands = append(commands, a.discoverCmd())
		}
		return true, tea.Batch(commands...)
	}
	return false, nil
}

func (a *App) applySessions(sessions []domain.SessionInfo) {
	a.sessions = sessions
	a.emptyNote = ""
	openPicker := a.pendingPicker || (a.picker == nil && a.session == nil && !a.pickerDismissed)
	a.pendingPicker = false
	if a.picker == nil && openPicker {
		if len(a.sessions) == 0 {
			a.emptyNote = "セッションが見つかりません。s で再検索できます。"
			return
		}
		a.picker = &pickerState{}
		a.pickerDismissed = false
		a.syncPickerSelection()
		return
	}
	if a.picker != nil {
		a.syncPickerSelection()
	}
}

func (a *App) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		return a, tea.Quit
	}
	if a.picker != nil {
		if key == "q" && !a.picker.searching {
			return a, tea.Quit
		}
		return a.handlePickerKey(msg)
	}
	if key == "q" {
		return a, tea.Quit
	}
	switch key {
	case "s":
		a.pendingPicker = true
		a.pickerDismissed = false
		return a, a.discoverCmd()
	case "o":
		a.originalMode = !a.originalMode
		a.rebuild(true)
	case "r":
		if a.monitor != nil {
			a.monitor.Retry()
		}
	case "h":
		if a.monitor != nil {
			a.monitor.AddHistory()
		}
	case "end":
		a.autoScroll = true
		a.viewport.GotoBottom()
	default:
		updated, cmd := a.viewport.Update(msg)
		a.viewport = updated
		a.autoScroll = a.viewport.AtBottom()
		return a, cmd
	}
	return a, nil
}

func (a *App) shouldDiscoverOnTick() bool {
	return a.session == nil || a.picker != nil
}

func (a *App) discoverCmd() tea.Cmd {
	cwd := a.cwd
	catalog := a.catalog
	return func() tea.Msg {
		if catalog == nil || !a.discovering.CompareAndSwap(false, true) {
			return nil
		}
		defer a.discovering.Store(false)
		return sessionsMsg{sessions: catalog.Discover(cwd)}
	}
}

func (a *App) tickCmd() tea.Cmd {
	return tea.Tick(2*time.Second, func(now time.Time) tea.Msg { return tickMsg(now) })
}

func (a *App) waitForEvent() tea.Cmd {
	return func() tea.Msg {
		select {
		case msg := <-a.messages:
			return msg
		case <-a.ctx.Done():
			return nil
		}
	}
}

// Monitor listener implementation.

func (a *App) Reset(session *domain.SessionInfo, views []monitor.View) {
	a.send(resetMsg{session: session, views: views})
}
func (a *App) Added(view monitor.View)        { a.send(addedMsg{view: view}) }
func (a *App) Prepended(views []monitor.View) { a.send(prependedMsg{views: views}) }
func (a *App) Updated(view monitor.View)      { a.send(updatedMsg{view: view}) }
func (a *App) Status(status monitor.Status)   { a.send(statusMsg{status: status}) }

func (a *App) send(message tea.Msg) {
	select {
	case a.messages <- message:
	case <-a.ctx.Done():
	}
}

func (a *App) setViews(views []monitor.View) {
	a.views = append([]monitor.View(nil), views...)
	a.reindex()
}

func (a *App) upsert(view monitor.View) {
	key := domain.MessageKey{ThreadID: view.Message.ThreadID, ID: view.Message.ID}
	if index, ok := a.index[key]; ok {
		a.views[index] = view
		return
	}
	a.views = append(a.views, view)
	a.index[key] = len(a.views) - 1
}

func (a *App) prepend(views []monitor.View) {
	existing := map[domain.MessageKey]bool{}
	for _, view := range views {
		existing[domain.MessageKey{ThreadID: view.Message.ThreadID, ID: view.Message.ID}] = true
	}
	kept := make([]monitor.View, 0, len(a.views))
	for _, view := range a.views {
		if existing[domain.MessageKey{ThreadID: view.Message.ThreadID, ID: view.Message.ID}] {
			continue
		}
		kept = append(kept, view)
	}
	a.views = append(append([]monitor.View(nil), views...), kept...)
	a.reindex()
}

func (a *App) reindex() {
	a.index = make(map[domain.MessageKey]int, len(a.views))
	for index, view := range a.views {
		a.index[domain.MessageKey{ThreadID: view.Message.ThreadID, ID: view.Message.ID}] = index
	}
}
