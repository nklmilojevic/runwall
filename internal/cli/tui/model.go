// Package tui implements the interactive Bubble Tea v2 terminal interface for runwall-cli.
package tui

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/cli/browser"

	"github.com/nklmilojevic/runwall/internal/cli/config"
	"github.com/nklmilojevic/runwall/internal/cli/ghclient"
	"github.com/nklmilojevic/runwall/internal/cli/state"
	"github.com/nklmilojevic/runwall/internal/cli/theme"
	"github.com/nklmilojevic/runwall/internal/joblog"
	"github.com/nklmilojevic/runwall/internal/pulls"
)

// Options configures a TUI session.
type Options struct {
	Config        config.Config
	ConfigPath    string
	ExplicitCfg   bool
	InitialFilter string
	RefreshSecs   int // >0 overrides config.Refresh.IntervalSecs
	Demo          bool
	Provider      ghclient.Provider
	Viewer        ghclient.ViewerInfo
	Cache         *state.DiskCache
	Activity      *state.ActivityFeed
	Log           *state.LogBuffer
}

type tabState struct {
	Filter      config.FilterConfig
	PRs         []ghclient.PR
	Runs        []ghclient.Run
	Cursor      int
	Scroll      int
	SortCol     string
	SortOrder   string
	ShowDrafts  bool
	ReadyOnly   bool
	KritikaOnly bool
	Loading     bool
	Cached      bool
	LoadedOnce  bool
	LastUpdated time.Time
	NextRefresh time.Time
	Backoff     time.Duration
	LastErr     string
	Warning     string
	Selected    map[string]bool // PR keys marked for bulk merge
	NewKeys     map[string]bool // newly arrived PR keys since last refresh
}

type modalKind int

const (
	modalNone modalKind = iota
	modalHelp
	modalPRDetail
	modalDiscussions
	modalRunDetail
	modalJobLog
	modalSort
	modalFilters
	modalSkins
	modalActivity
	modalLogs
	modalMergeConfirm
	modalMergeResults
	modalRunConfirm
)

type runActionKind int

const (
	runActionRerunFailed runActionKind = iota
	runActionRerunAll
	runActionRerunJob
	runActionCancel
)

// Model is the root Bubble Tea v2 model for runwall-cli.
type Model struct {
	opts     Options
	cfg      config.Config
	pal      theme.Palette
	skinName string
	provider ghclient.Provider
	viewer   ghclient.ViewerInfo
	rate     ghclient.RateInfo
	cache    *state.DiskCache
	activity *state.ActivityFeed
	notifier *state.Notifier
	log      *state.LogBuffer

	width  int
	height int

	tabs        []tabState
	activeTab   int
	wide        bool
	focused     bool
	focusKnown  bool
	searchMode  bool
	searchQuery string

	spinnerFrame int
	toastText    string
	toastError   bool
	toastSeq     int

	// Active modal state.
	modal           modalKind
	modalScroll     int
	modalCursor     int
	modalLoading    bool
	modalErr        string
	prDetail        *ghclient.PRDetail
	runDetail       *ghclient.RunDetail
	jobLogTitle     string
	jobLogURL       string
	jobLogView      joblog.View
	jobLogErrLines  []int
	jobLogErrIdx    int
	prevSkinName    string
	mergeTargets    []ghclient.PR
	mergeAuto       bool
	mergeMethods    []string
	mergeMethodIdx  int
	mergeResults    []ghclient.MergeItemResult
	mergeResultAuto bool
	runAction       runActionKind
	runActionOwner  string
	runActionRepo   string
	runActionRunID  int64
	runActionJobID  int64
	runActionLabel  string
	busyAction      string

	now func() time.Time
}

// Bubble Tea messages.
type (
	fetchDoneMsg struct {
		tabIdx int
		res    ghclient.FetchResult
		err    error
		at     time.Time
	}
	tickMsg        struct{ at time.Time }
	spinnerTickMsg struct{}
	prDetailMsg    struct {
		detail ghclient.PRDetail
		err    error
	}
	runDetailMsg struct {
		detail ghclient.RunDetail
		err    error
	}
	jobLogMsg struct {
		title string
		url   string
		raw   string
		err   error
	}
	mergeDoneMsg struct {
		auto    bool
		results []ghclient.MergeItemResult
	}
	runActionDoneMsg struct {
		label string
		err   error
	}
	toastClearMsg     struct{ seq int }
	browserOpenErrMsg struct{ err error }
)

// New constructs the root TUI model, warming tabs from disk cache when available.
func New(opts Options) *Model {
	cfg := opts.Config
	if opts.RefreshSecs > 0 {
		cfg.Refresh.IntervalSecs = opts.RefreshSecs
	}
	pal := theme.Resolve(cfg.Skin.Name, cfg.Skin.Colors)
	m := &Model{
		opts:         opts,
		cfg:          cfg,
		pal:          pal,
		skinName:     pal.Name,
		provider:     opts.Provider,
		viewer:       opts.Viewer,
		rate:         opts.Viewer.RateLimit,
		cache:        opts.Cache,
		activity:     opts.Activity,
		notifier:     state.NewNotifier(),
		log:          opts.Log,
		width:        120,
		height:       34,
		wide:         cfg.UI.Wide,
		focused:      true,
		mergeMethods: []string{"default", pulls.MethodSquash, pulls.MethodMerge, pulls.MethodRebase},
		now:          time.Now,
	}
	if m.activity == nil {
		m.activity = &state.ActivityFeed{Now: time.Now}
	}
	m.initTabs(opts.InitialFilter, !opts.Demo)
	return m
}

func (m *Model) initTabs(initialFilter string, useCache bool) {
	now := m.now()
	m.tabs = make([]tabState, len(m.cfg.Filters))
	for i, f := range m.cfg.Filters {
		col, ord := m.cfg.EffectiveSort(f)
		ts := tabState{
			Filter:      f,
			SortCol:     col,
			SortOrder:   ord,
			ShowDrafts:  m.cfg.EffectiveShowDrafts(f),
			ReadyOnly:   f.ReadyOnly,
			KritikaOnly: f.KritikaPass,
			Selected:    map[string]bool{},
			NewKeys:     map[string]bool{},
			// Stagger initial live refreshes slightly so all tabs don't spike simultaneously.
			NextRefresh: now.Add(time.Duration(i) * 400 * time.Millisecond),
		}
		if useCache && m.cache != nil {
			if entry, ok := m.cache.Load(f.Name, f.Kind); ok {
				ts.PRs = entry.PRs
				ts.Runs = entry.Runs
				ts.Cached = true
				ts.LastUpdated = entry.SavedAt
			}
		}
		m.tabs[i] = ts
	}
	m.activeTab = 0
	if initialFilter != "" {
		for i, t := range m.tabs {
			if strings.EqualFold(t.Filter.Name, initialFilter) {
				m.activeTab = i
				break
			}
		}
	}
}

// Init kicks off staggered initial fetches and the periodic scheduler tick.
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{
		m.scheduleTick(),
		m.scheduleSpinner(),
	}
	// Fetch active tab right away; stagger the rest via the 1-second tick scheduler.
	if len(m.tabs) > 0 {
		cmds = append(cmds, m.startFetch(m.activeTab))
	}
	return tea.Batch(cmds...)
}

func (m *Model) scheduleTick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg {
		return tickMsg{at: t}
	})
}

func (m *Model) scheduleSpinner() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg {
		return spinnerTickMsg{}
	})
}

func (m *Model) nextRefreshDelay(backoff time.Duration) time.Duration {
	base := time.Duration(m.cfg.Refresh.IntervalSecs) * time.Second
	if backoff > 0 && backoff < base {
		base = backoff
	}
	jitter := 0
	if m.cfg.Refresh.JitterSecs > 0 {
		jitter = rand.IntN(m.cfg.Refresh.JitterSecs + 1)
	}
	return base + time.Duration(jitter)*time.Second
}

func (m *Model) knownPRRepos() []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range m.tabs {
		if t.Filter.Kind != config.FilterKindPRs {
			continue
		}
		for _, pr := range t.PRs {
			if pr.Repo != "" && !seen[pr.Repo] {
				seen[pr.Repo] = true
				out = append(out, pr.Repo)
			}
		}
	}
	return out
}

func (m *Model) startFetch(tabIdx int) tea.Cmd {
	if tabIdx < 0 || tabIdx >= len(m.tabs) {
		return nil
	}
	if m.tabs[tabIdx].Loading {
		return nil
	}
	m.tabs[tabIdx].Loading = true
	f := m.tabs[tabIdx].Filter
	openCap, closedCap := m.cfg.EffectiveMaxResults(f)
	extraRepos := m.knownPRRepos()
	timeout := time.Duration(m.cfg.GitHub.TimeoutSecs) * time.Second
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	prov := m.provider
	m.log.Debugf("fetching tab %q (%s)", f.Name, f.Kind)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		var (
			res ghclient.FetchResult
			err error
		)
		if f.Kind == config.FilterKindRuns {
			res, err = prov.FetchRuns(ctx, f, extraRepos)
		} else {
			res, err = prov.FetchPRs(ctx, f, openCap, closedCap)
		}
		return fetchDoneMsg{tabIdx: tabIdx, res: res, err: err, at: time.Now()}
	}
}

func (m *Model) setToast(text string, isErr bool) tea.Cmd {
	m.toastText = text
	m.toastError = isErr
	m.toastSeq++
	seq := m.toastSeq
	return tea.Tick(4*time.Second, func(time.Time) tea.Msg {
		return toastClearMsg{seq: seq}
	})
}

// Update handles every Bubble Tea message, key press, mouse event, and async result.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = max(40, msg.Width)
		m.height = max(12, msg.Height)
		m.clampScroll()
		return m, nil

	case tea.FocusMsg:
		m.focused = true
		m.focusKnown = true
		if m.cfg.Refresh.RefreshOnFocus {
			now := m.now()
			var cmds []tea.Cmd
			for i := range m.tabs {
				if !m.tabs[i].Loading && !m.tabs[i].NextRefresh.IsZero() && !now.Before(m.tabs[i].NextRefresh) {
					cmds = append(cmds, m.startFetch(i))
				}
			}
			return m, tea.Batch(cmds...)
		}
		return m, nil

	case tea.BlurMsg:
		m.focused = false
		m.focusKnown = true
		return m, nil

	case spinnerTickMsg:
		m.spinnerFrame = (m.spinnerFrame + 1) % 8
		return m, m.scheduleSpinner()

	case tickMsg:
		var cmds []tea.Cmd
		cmds = append(cmds, m.scheduleTick())
		paused := m.cfg.Refresh.PauseWhenUnfocused && m.focusKnown && !m.focused
		if !paused {
			now := msg.at
			for i := range m.tabs {
				t := &m.tabs[i]
				if !t.Loading && !t.NextRefresh.IsZero() && !now.Before(t.NextRefresh) {
					cmds = append(cmds, m.startFetch(i))
				}
			}
		}
		return m, tea.Batch(cmds...)

	case toastClearMsg:
		if msg.seq == m.toastSeq {
			m.toastText = ""
			m.toastError = false
		}
		return m, nil

	case browserOpenErrMsg:
		if msg.err != nil {
			m.log.Errorf("open browser: %v", msg.err)
			return m, m.setToast("Open failed: "+msg.err.Error(), true)
		}
		return m, nil

	case fetchDoneMsg:
		return m, m.handleFetchDone(msg)

	case prDetailMsg:
		m.modalLoading = false
		if msg.err != nil {
			m.modalErr = msg.err.Error()
			m.log.Errorf("pr detail: %v", msg.err)
			return m, nil
		}
		d := msg.detail
		m.prDetail = &d
		m.modalErr = ""
		m.modalCursor = 0
		m.modalScroll = 0
		return m, nil

	case runDetailMsg:
		m.modalLoading = false
		if msg.err != nil {
			m.modalErr = msg.err.Error()
			m.log.Errorf("run detail: %v", msg.err)
			return m, nil
		}
		d := msg.detail
		m.runDetail = &d
		m.modalErr = ""
		m.modalCursor = 0
		m.modalScroll = 0
		// Default cursor onto the first failing job when one exists.
		for i, j := range d.Jobs {
			if j.Conclusion == "failure" || j.Conclusion == "timed_out" {
				m.modalCursor = i
				break
			}
		}
		return m, nil

	case jobLogMsg:
		m.modalLoading = false
		if msg.err != nil {
			m.modalErr = msg.err.Error()
			m.log.Errorf("job log: %v", msg.err)
			return m, nil
		}
		m.jobLogTitle = msg.title
		m.jobLogURL = msg.url
		m.jobLogView = joblog.Parse(msg.raw, joblog.Tail)
		m.jobLogErrLines = nil
		for i, l := range m.jobLogView.Lines {
			if l.Kind == "error" {
				m.jobLogErrLines = append(m.jobLogErrLines, i)
			}
		}
		m.jobLogErrIdx = 0
		m.modalErr = ""
		if m.jobLogView.FirstError >= 0 {
			m.modalScroll = max(0, m.jobLogView.FirstError-3)
		} else {
			m.modalScroll = max(0, len(m.jobLogView.Lines)-m.modalBodyHeight())
		}
		return m, nil

	case mergeDoneMsg:
		m.busyAction = ""
		m.mergeResults = msg.results
		m.mergeResultAuto = msg.auto
		m.modal = modalMergeResults
		m.modalScroll = 0
		okCount := 0
		for _, r := range msg.results {
			if r.OK {
				okCount++
			}
		}
		verb := "Merged"
		if msg.auto {
			verb = "Enabled auto-merge on"
		}
		m.log.Infof("%s %d/%d pull requests", verb, okCount, len(msg.results))
		if len(m.tabs) > 0 {
			clear(m.tabs[m.activeTab].Selected)
		}
		return m, tea.Batch(
			m.setToast(fmt.Sprintf("%s %d/%d PR(s)", verb, okCount, len(msg.results)), okCount < len(msg.results)),
			m.startFetch(m.activeTab),
		)

	case runActionDoneMsg:
		m.busyAction = ""
		if msg.err != nil {
			m.log.Errorf("%s: %v", msg.label, msg.err)
			return m, m.setToast(msg.label+" failed: "+msg.err.Error(), true)
		}
		m.log.Infof("%s succeeded", msg.label)
		return m, tea.Batch(
			m.setToast(msg.label+" requested", false),
			m.startFetch(m.activeTab),
		)

	case tea.MouseWheelMsg:
		mouse := msg.Mouse()
		if m.modal != modalNone {
			switch mouse.Button {
			case tea.MouseWheelUp:
				m.modalScroll = max(0, m.modalScroll-3)
			case tea.MouseWheelDown:
				m.modalScroll += 3
			}
			return m, nil
		}
		switch mouse.Button {
		case tea.MouseWheelUp:
			m.moveCursor(-1)
		case tea.MouseWheelDown:
			m.moveCursor(1)
		}
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m *Model) handleFetchDone(msg fetchDoneMsg) tea.Cmd {
	if msg.tabIdx < 0 || msg.tabIdx >= len(m.tabs) {
		return nil
	}
	t := &m.tabs[msg.tabIdx]
	t.Loading = false
	if msg.res.RateLimit.Limit > 0 {
		m.rate = msg.res.RateLimit
	}
	if msg.err != nil {
		t.LastErr = msg.err.Error()
		if t.Backoff == 0 {
			t.Backoff = 15 * time.Second
		} else {
			t.Backoff = min(t.Backoff*2, time.Duration(m.cfg.Refresh.IntervalSecs)*time.Second)
		}
		t.NextRefresh = msg.at.Add(m.nextRefreshDelay(t.Backoff))
		m.log.Errorf("tab %q refresh error: %v", t.Filter.Name, msg.err)
		return nil
	}

	t.LastErr = ""
	t.Warning = msg.res.Warning
	t.Backoff = 0
	t.Cached = false
	t.LastUpdated = msg.at
	t.NextRefresh = msg.at.Add(m.nextRefreshDelay(0))

	var events []state.ActivityEvent
	if t.LoadedOnce {
		if t.Filter.Kind == config.FilterKindRuns {
			events = state.DiffRuns(t.Filter.Name, t.Runs, msg.res.Runs, msg.at)
		} else {
			events = state.DiffPRs(t.Filter.Name, t.PRs, msg.res.PRs, msg.res.Partial, msg.res.HitCap, msg.at)
			for _, ev := range events {
				if ev.Kind == state.EventNewPR {
					t.NewKeys[ev.ItemKey] = true
				}
			}
		}
	}
	t.LoadedOnce = true
	t.PRs = msg.res.PRs
	t.Runs = msg.res.Runs

	// Drop selections that are no longer present in the tab.
	if len(t.Selected) > 0 {
		present := make(map[string]bool, len(t.PRs))
		for _, p := range t.PRs {
			present[p.Key()] = true
		}
		for k := range t.Selected {
			if !present[k] {
				delete(t.Selected, k)
			}
		}
	}

	if !m.opts.Demo && m.cache != nil {
		_ = m.cache.Save(state.CacheEntry{
			SavedAt:    msg.at,
			FilterName: t.Filter.Name,
			Kind:       t.Filter.Kind,
			PRs:        t.PRs,
			Runs:       t.Runs,
		})
	}
	if msg.tabIdx == m.activeTab {
		m.clampScroll()
	}

	if len(events) == 0 {
		return nil
	}
	added := m.activity.Record(events)
	payloads := m.notifier.Prepare(
		m.cfg.Notifications,
		m.cfg.EffectiveNotify(t.Filter),
		m.focused,
		m.focusKnown,
		added,
		msg.at,
	)
	if len(payloads) == 0 {
		return nil
	}
	var cmds []tea.Cmd
	if m.cfg.Notifications.Backend == "command" {
		tmpl := m.cfg.Notifications.Command
		cmds = append(cmds, func() tea.Msg {
			_ = state.RunCommand(context.Background(), tmpl, payloads)
			return nil
		})
		if m.cfg.Notifications.Bell {
			cmds = append(cmds, tea.Raw("\a"))
		}
	} else if seq := state.TerminalSequence(m.cfg.Notifications.Backend, m.cfg.Notifications.Bell, payloads); seq != "" {
		cmds = append(cmds, tea.Raw(seq))
	}
	return tea.Batch(cmds...)
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	// Always allow Ctrl-C to quit immediately.
	if key == "ctrl+c" {
		return m, tea.Quit
	}

	if m.modal != modalNone {
		return m.handleModalKey(msg)
	}
	if m.searchMode {
		return m.handleSearchKey(msg)
	}

	// Numeric tab shortcuts 1..9 (matching mrq).
	if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
		idx := int(key[0] - '1')
		if idx < len(m.tabs) {
			m.switchTab(idx)
			if !m.tabs[idx].LoadedOnce && !m.tabs[idx].Loading {
				return m, m.startFetch(idx)
			}
		}
		return m, nil
	}

	action, ok := m.cfg.KeyMap.Lookup(key)
	if !ok {
		return m, nil
	}
	return m.dispatchAction(action)
}

func (m *Model) handleSearchKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.searchMode = false
		m.searchQuery = ""
		m.clampScroll()
	case "enter":
		m.searchMode = false
		m.clampScroll()
	case "backspace":
		if len(m.searchQuery) > 0 {
			r := []rune(m.searchQuery)
			m.searchQuery = string(r[:len(r)-1])
			m.clampScroll()
		}
	case "ctrl+u":
		m.searchQuery = ""
		m.clampScroll()
	default:
		if txt := msg.Key().Text; txt != "" {
			m.searchQuery += txt
			m.clampScroll()
		}
	}
	return m, nil
}

func (m *Model) dispatchAction(action config.Action) (tea.Model, tea.Cmd) {
	t := m.curTab()
	switch action {
	case config.ActionQuit:
		return m, tea.Quit

	case config.ActionDown:
		m.moveCursor(1)
	case config.ActionUp:
		m.moveCursor(-1)
	case config.ActionPageDown:
		m.moveCursor(max(1, m.tableBodyHeight()/2))
	case config.ActionPageUp:
		m.moveCursor(-max(1, m.tableBodyHeight()/2))
	case config.ActionFullPageDown:
		m.moveCursor(max(1, m.tableBodyHeight()-1))
	case config.ActionFullPageUp:
		m.moveCursor(-max(1, m.tableBodyHeight()-1))
	case config.ActionTop:
		if t != nil {
			t.Cursor, t.Scroll = 0, 0
		}
	case config.ActionBottom:
		if n := m.currentRowCount(); n > 0 && t != nil {
			t.Cursor = n - 1
			m.clampScroll()
		}

	case config.ActionNextFilter:
		if len(m.tabs) > 1 {
			m.switchTab((m.activeTab + 1) % len(m.tabs))
			if !m.tabs[m.activeTab].LoadedOnce && !m.tabs[m.activeTab].Loading {
				return m, m.startFetch(m.activeTab)
			}
		}
	case config.ActionPrevFilter:
		if len(m.tabs) > 1 {
			m.switchTab((m.activeTab - 1 + len(m.tabs)) % len(m.tabs))
			if !m.tabs[m.activeTab].LoadedOnce && !m.tabs[m.activeTab].Loading {
				return m, m.startFetch(m.activeTab)
			}
		}
	case config.ActionFilterMenu:
		m.modal = modalFilters
		m.modalCursor = m.activeTab
		m.modalScroll = 0

	case config.ActionSearch:
		m.searchMode = true
	case config.ActionClearSearch:
		if m.searchQuery != "" {
			m.searchQuery = ""
			m.clampScroll()
		} else if t != nil && len(t.Selected) > 0 {
			clear(t.Selected)
		}

	case config.ActionToggleDrafts:
		if t != nil && t.Filter.Kind == config.FilterKindPRs {
			t.ShowDrafts = !t.ShowDrafts
			m.clampScroll()
			stateStr := "hidden"
			if t.ShowDrafts {
				stateStr = "shown"
			}
			return m, m.setToast("Drafts "+stateStr, false)
		}
	case config.ActionToggleReady:
		if t != nil && t.Filter.Kind == config.FilterKindPRs {
			t.ReadyOnly = !t.ReadyOnly
			m.clampScroll()
			stateStr := "off"
			if t.ReadyOnly {
				stateStr = "on"
			}
			return m, m.setToast("Ready-to-merge filter: "+stateStr, false)
		}
	case config.ActionToggleKritika:
		if t != nil && t.Filter.Kind == config.FilterKindPRs {
			t.KritikaOnly = !t.KritikaOnly
			m.clampScroll()
			stateStr := "off"
			if t.KritikaOnly {
				stateStr = "on"
			}
			return m, m.setToast("Kritika 5/5 filter: "+stateStr, false)
		}
	case config.ActionToggleWide:
		m.wide = !m.wide
		mode := "compact"
		if m.wide {
			mode = "wide"
		}
		return m, m.setToast("Columns: "+mode, false)

	case config.ActionSortMenu:
		m.modal = modalSort
		m.modalCursor = 0
		m.modalScroll = 0
		cols := m.sortableColumns()
		if t != nil {
			if idx := slices.Index(cols, t.SortCol); idx >= 0 {
				m.modalCursor = idx
			}
		}
	case config.ActionInvertSort:
		if t != nil {
			if t.SortOrder == "desc" {
				t.SortOrder = "asc"
			} else {
				t.SortOrder = "desc"
			}
			m.clampScroll()
		}

	case config.ActionSkinMenu:
		m.prevSkinName = m.skinName
		m.modal = modalSkins
		m.modalCursor = max(0, slices.Index(theme.Names(), m.skinName))
		m.modalScroll = 0

	case config.ActionRefreshVisible:
		return m, m.startFetch(m.activeTab)
	case config.ActionRefresh:
		var cmds []tea.Cmd
		for i := range m.tabs {
			cmds = append(cmds, m.startFetch(i))
		}
		return m, tea.Batch(cmds...)
	case config.ActionReloadConfig:
		return m, m.reloadConfig()

	case config.ActionHelp:
		m.modal = modalHelp
		m.modalScroll = 0
	case config.ActionLogMenu:
		m.modal = modalLogs
		m.modalScroll = max(0, len(m.log.Entries())-m.modalBodyHeight())
	case config.ActionActivityMenu:
		m.activity.MarkRead()
		m.modal = modalActivity
		m.modalCursor = 0
		m.modalScroll = 0

	case config.ActionOpenItem:
		if u := m.currentItemURL(); u != "" {
			return m, m.openURLCmd(u)
		}
	case config.ActionOpenCI:
		if pr, ok := m.currentPR(); ok {
			return m, m.openURLCmd(pr.URL + "/checks")
		}
		if run, ok := m.currentRun(); ok {
			return m, m.openURLCmd(run.HTMLURL)
		}
	case config.ActionOpenRepo:
		if pr, ok := m.currentPR(); ok && pr.RepoURL != "" {
			return m, m.openURLCmd(pr.RepoURL)
		}
		if run, ok := m.currentRun(); ok && run.RepoURL != "" {
			return m, m.openURLCmd(run.RepoURL)
		}
	case config.ActionOpenDiffs:
		if pr, ok := m.currentPR(); ok {
			return m, m.openURLCmd(pr.URL + "/files")
		}
	case config.ActionCopyURL:
		if u := m.currentItemURL(); u != "" {
			return m, m.copyToClipboard(u, "Copied URL")
		}
	case config.ActionCopyBranch:
		if b := m.currentBranch(); b != "" {
			return m, m.copyToClipboard(b, "Copied branch "+b)
		}

	case config.ActionShowDetails:
		if pr, ok := m.currentPR(); ok {
			delete(t.NewKeys, pr.Key())
			m.modal = modalPRDetail
			m.modalLoading = true
			m.modalErr = ""
			m.prDetail = nil
			return m, m.loadPRDetail(pr)
		}
		if run, ok := m.currentRun(); ok {
			m.modal = modalRunDetail
			m.modalLoading = true
			m.modalErr = ""
			m.runDetail = nil
			return m, m.loadRunDetail(run)
		}

	case config.ActionShowDiscussions:
		if pr, ok := m.currentPR(); ok {
			delete(t.NewKeys, pr.Key())
			m.modal = modalDiscussions
			m.modalLoading = true
			m.modalErr = ""
			m.prDetail = nil
			m.modalScroll = 0
			return m, m.loadPRDetail(pr)
		}

	case config.ActionShowLogs:
		if run, ok := m.currentRun(); ok {
			return m, m.openLatestFailedJobLog(run.Owner, run.RepoName, run.ID, fmt.Sprintf("%s #%d", run.WorkflowName, run.RunNumber), run.HTMLURL)
		}
		if pr, ok := m.currentPR(); ok {
			return m, m.openPRFailedJobLog(pr)
		}

	case config.ActionToggleSelect:
		if pr, ok := m.currentPR(); ok && t != nil {
			if !pr.Selectable() {
				return m, m.setToast("PR cannot be selected ("+pr.StatusLabel()+")", true)
			}
			if t.Selected[pr.Key()] {
				delete(t.Selected, pr.Key())
			} else {
				t.Selected[pr.Key()] = true
			}
			m.moveCursor(1)
		}
	case config.ActionSelectReady:
		if t != nil && t.Filter.Kind == config.FilterKindPRs {
			n := 0
			for _, pr := range m.currentPRs() {
				if pr.Ready() && pr.Selectable() {
					t.Selected[pr.Key()] = true
					n++
				}
			}
			return m, m.setToast(fmt.Sprintf("Selected %d ready PR(s)", n), false)
		}
	case config.ActionClearSelect:
		if t != nil && len(t.Selected) > 0 {
			clear(t.Selected)
			return m, m.setToast("Selection cleared", false)
		}

	case config.ActionMergePR:
		return m, m.openMergeModal(false)
	case config.ActionAutoMergePR:
		return m, m.openMergeModal(true)

	case config.ActionRerunFailed:
		if run, ok := m.currentRun(); ok {
			m.openRunActionConfirm(runActionRerunFailed, run.Owner, run.RepoName, run.ID, 0,
				fmt.Sprintf("Re-run failed jobs on %s · %s #%d", run.Repo, run.WorkflowName, run.RunNumber))
		}
	case config.ActionRerunAll:
		if run, ok := m.currentRun(); ok {
			m.openRunActionConfirm(runActionRerunAll, run.Owner, run.RepoName, run.ID, 0,
				fmt.Sprintf("Re-run ALL jobs on %s · %s #%d", run.Repo, run.WorkflowName, run.RunNumber))
		}
	case config.ActionCancelRun:
		if run, ok := m.currentRun(); ok {
			if !run.IsActive() {
				return m, m.setToast("Run already completed", true)
			}
			m.openRunActionConfirm(runActionCancel, run.Owner, run.RepoName, run.ID, 0,
				fmt.Sprintf("Cancel %s · %s #%d", run.Repo, run.WorkflowName, run.RunNumber))
		}
	}
	return m, nil
}

func (m *Model) openMergeModal(auto bool) tea.Cmd {
	t := m.curTab()
	if t == nil || t.Filter.Kind != config.FilterKindPRs {
		return nil
	}
	var targets []ghclient.PR
	if len(t.Selected) > 0 {
		for _, pr := range m.currentPRs() {
			if t.Selected[pr.Key()] {
				targets = append(targets, pr)
			}
		}
	} else if pr, ok := m.currentPR(); ok {
		if !pr.IsOpen() {
			return m.setToast("Pull request is not open", true)
		}
		if !pr.CanWrite {
			return m.setToast("You need write access to "+pr.Repo, true)
		}
		if pr.Draft {
			return m.setToast("Cannot merge a draft pull request", true)
		}
		targets = []ghclient.PR{pr}
	}
	if len(targets) == 0 {
		return m.setToast("No pull request selected", true)
	}
	m.mergeTargets = targets
	m.mergeAuto = auto
	m.mergeMethodIdx = 0
	m.modal = modalMergeConfirm
	m.modalScroll = 0
	return nil
}

func (m *Model) openRunActionConfirm(kind runActionKind, owner, repo string, runID, jobID int64, label string) {
	m.runAction = kind
	m.runActionOwner = owner
	m.runActionRepo = repo
	m.runActionRunID = runID
	m.runActionJobID = jobID
	m.runActionLabel = label
	m.modal = modalRunConfirm
	m.modalScroll = 0
}

func (m *Model) loadPRDetail(pr ghclient.PR) tea.Cmd {
	prov := m.provider
	timeout := time.Duration(m.cfg.GitHub.TimeoutSecs) * time.Second
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), max(timeout, 20*time.Second))
		defer cancel()
		d, err := prov.FetchPRDetail(ctx, pr.Owner, pr.RepoName, pr.Number)
		return prDetailMsg{detail: d, err: err}
	}
}

func (m *Model) loadRunDetail(run ghclient.Run) tea.Cmd {
	prov := m.provider
	timeout := time.Duration(m.cfg.GitHub.TimeoutSecs) * time.Second
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), max(timeout, 20*time.Second))
		defer cancel()
		d, err := prov.FetchRunDetail(ctx, run.Owner, run.RepoName, run.ID)
		return runDetailMsg{detail: d, err: err}
	}
}

func (m *Model) loadJobLog(owner, repo string, jobID int64, title, url string) tea.Cmd {
	m.modal = modalJobLog
	m.modalLoading = true
	m.modalErr = ""
	m.jobLogTitle = title
	m.jobLogURL = url
	prov := m.provider
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		raw, err := prov.FetchJobLog(ctx, owner, repo, jobID)
		return jobLogMsg{title: title, url: url, raw: raw, err: err}
	}
}

func (m *Model) openLatestFailedJobLog(owner, repo string, runID int64, label, fallbackURL string) tea.Cmd {
	m.modal = modalJobLog
	m.modalLoading = true
	m.modalErr = ""
	m.jobLogTitle = label
	m.jobLogURL = fallbackURL
	prov := m.provider
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		det, err := prov.FetchRunDetail(ctx, owner, repo, runID)
		if err != nil {
			return jobLogMsg{title: label, url: fallbackURL, err: err}
		}
		if len(det.Jobs) == 0 {
			return jobLogMsg{title: label, url: fallbackURL, err: fmt.Errorf("no jobs found for %s", label)}
		}
		target := det.Jobs[0]
		for _, j := range det.Jobs {
			if j.Conclusion == "failure" || j.Conclusion == "timed_out" {
				target = j
				break
			}
		}
		title := fmt.Sprintf("%s · %s", label, target.Name)
		url := cmp.Or(target.HTMLURL, fallbackURL)
		raw, err := prov.FetchJobLog(ctx, owner, repo, target.ID)
		return jobLogMsg{title: title, url: url, raw: raw, err: err}
	}
}

func (m *Model) openPRFailedJobLog(pr ghclient.PR) tea.Cmd {
	m.modal = modalJobLog
	m.modalLoading = true
	m.modalErr = ""
	m.jobLogTitle = pr.Key()
	m.jobLogURL = pr.URL + "/checks"
	prov := m.provider
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		det, err := prov.FetchPRDetail(ctx, pr.Owner, pr.RepoName, pr.Number)
		if err != nil {
			return jobLogMsg{title: pr.Key(), url: pr.URL + "/checks", err: err}
		}
		var runID int64
		var checkName string
		for _, ch := range det.Checks {
			if ch.RunID != 0 && (ch.Conclusion == "failure" || ch.Conclusion == "timed_out") {
				runID, checkName = ch.RunID, ch.Name
				break
			}
		}
		if runID == 0 {
			for _, ch := range det.Checks {
				if ch.RunID != 0 {
					runID, checkName = ch.RunID, ch.Name
					break
				}
			}
		}
		if runID == 0 {
			return jobLogMsg{title: pr.Key(), url: pr.URL + "/checks", err: fmt.Errorf("no GitHub Actions workflow run linked to checks on %s", pr.Key())}
		}
		rdet, err := prov.FetchRunDetail(ctx, pr.Owner, pr.RepoName, runID)
		if err != nil {
			return jobLogMsg{title: pr.Key(), url: pr.URL + "/checks", err: err}
		}
		if len(rdet.Jobs) == 0 {
			return jobLogMsg{title: pr.Key(), url: rdet.HTMLURL, err: fmt.Errorf("no jobs found for run %d", runID)}
		}
		target := rdet.Jobs[0]
		for _, j := range rdet.Jobs {
			if j.Conclusion == "failure" || j.Conclusion == "timed_out" || strings.EqualFold(j.Name, checkName) {
				target = j
				if j.Conclusion == "failure" || j.Conclusion == "timed_out" {
					break
				}
			}
		}
		title := fmt.Sprintf("%s · %s", pr.Key(), target.Name)
		url := cmp.Or(target.HTMLURL, rdet.HTMLURL)
		raw, err := prov.FetchJobLog(ctx, pr.Owner, pr.RepoName, target.ID)
		return jobLogMsg{title: title, url: url, raw: raw, err: err}
	}
}

func (m *Model) reloadConfig() tea.Cmd {
	cfg, err := config.Load(m.opts.ConfigPath, m.opts.ExplicitCfg)
	if err != nil {
		m.log.Errorf("reload config: %v", err)
		return m.setToast("Config reload failed: "+err.Error(), true)
	}
	if m.opts.RefreshSecs > 0 {
		cfg.Refresh.IntervalSecs = m.opts.RefreshSecs
	}
	curName := ""
	if t := m.curTab(); t != nil {
		curName = t.Filter.Name
	}
	m.cfg = cfg
	if setter, ok := m.provider.(interface{ SetAccounts([]string) }); ok {
		setter.SetAccounts(cfg.GitHub.Accounts)
	}
	m.pal = theme.Resolve(cfg.Skin.Name, cfg.Skin.Colors)
	m.skinName = m.pal.Name
	m.wide = cfg.UI.Wide
	m.initTabs(curName, !m.opts.Demo)
	m.log.Infof("reloaded config (%d tabs)", len(m.tabs))
	return tea.Batch(
		m.setToast("Config reloaded", false),
		m.startFetch(m.activeTab),
	)
}

func (m *Model) openURLCmd(u string) tea.Cmd {
	custom := strings.TrimSpace(m.cfg.Browser.Command)
	return func() tea.Msg {
		if custom != "" {
			err := exec.Command(custom, u).Start()
			return browserOpenErrMsg{err: err}
		}
		if err := browser.OpenURL(u); err != nil {
			return browserOpenErrMsg{err: err}
		}
		return nil
	}
}

func (m *Model) copyToClipboard(text, toast string) tea.Cmd {
	// Combine OSC52 (Bubble Tea v2 native) with native OS clipboard fallback.
	fallback := func() tea.Msg {
		var cmd *exec.Cmd
		switch runtime.GOOS {
		case "darwin":
			cmd = exec.Command("pbcopy")
		case "linux":
			if _, err := exec.LookPath("wl-copy"); err == nil {
				cmd = exec.Command("wl-copy")
			} else if _, err := exec.LookPath("xclip"); err == nil {
				cmd = exec.Command("xclip", "-selection", "clipboard")
			}
		}
		if cmd != nil {
			cmd.Stdin = strings.NewReader(text)
			_ = cmd.Run()
		}
		return nil
	}
	return tea.Batch(tea.SetClipboard(text), fallback, m.setToast(toast, false))
}

// Navigation helpers.

func (m *Model) curTab() *tabState {
	if m.activeTab < 0 || m.activeTab >= len(m.tabs) {
		return nil
	}
	return &m.tabs[m.activeTab]
}

func (m *Model) switchTab(idx int) {
	if idx < 0 || idx >= len(m.tabs) {
		return
	}
	m.activeTab = idx
	m.clampScroll()
}

func (m *Model) currentPRs() []ghclient.PR {
	t := m.curTab()
	if t == nil || t.Filter.Kind != config.FilterKindPRs {
		return nil
	}
	return visiblePRs(t.PRs, t.ShowDrafts, t.ReadyOnly, t.KritikaOnly, m.cfg.Sort.DraftsLast, m.searchQuery, t.SortCol, t.SortOrder)
}

func (m *Model) currentRuns() []ghclient.Run {
	t := m.curTab()
	if t == nil || t.Filter.Kind != config.FilterKindRuns {
		return nil
	}
	return visibleRuns(t.Runs, m.searchQuery, t.SortCol, t.SortOrder)
}

func (m *Model) currentRowCount() int {
	t := m.curTab()
	if t == nil {
		return 0
	}
	if t.Filter.Kind == config.FilterKindRuns {
		return len(m.currentRuns())
	}
	return len(m.currentPRs())
}

func (m *Model) currentPR() (ghclient.PR, bool) {
	prs := m.currentPRs()
	t := m.curTab()
	if t == nil || len(prs) == 0 || t.Cursor < 0 || t.Cursor >= len(prs) {
		return ghclient.PR{}, false
	}
	return prs[t.Cursor], true
}

func (m *Model) currentRun() (ghclient.Run, bool) {
	runs := m.currentRuns()
	t := m.curTab()
	if t == nil || len(runs) == 0 || t.Cursor < 0 || t.Cursor >= len(runs) {
		return ghclient.Run{}, false
	}
	return runs[t.Cursor], true
}

func (m *Model) currentItemURL() string {
	if pr, ok := m.currentPR(); ok {
		return pr.URL
	}
	if run, ok := m.currentRun(); ok {
		return run.HTMLURL
	}
	return ""
}

func (m *Model) currentBranch() string {
	if pr, ok := m.currentPR(); ok {
		return pr.HeadRef
	}
	if run, ok := m.currentRun(); ok {
		return run.HeadBranch
	}
	return ""
}

func (m *Model) tableBodyHeight() int {
	// Top tabs (1) + subheader (1) + separator (1) + table header (1) + footer separator (1) + status bar (1) = 6 lines.
	return max(3, m.height-6)
}

func (m *Model) modalBodyHeight() int {
	return max(6, m.height-10)
}

func (m *Model) moveCursor(delta int) {
	t := m.curTab()
	if t == nil {
		return
	}
	n := m.currentRowCount()
	if n == 0 {
		t.Cursor, t.Scroll = 0, 0
		return
	}
	t.Cursor = max(0, min(n-1, t.Cursor+delta))
	m.clampScroll()
}

func (m *Model) clampScroll() {
	t := m.curTab()
	if t == nil {
		return
	}
	n := m.currentRowCount()
	if n == 0 {
		t.Cursor, t.Scroll = 0, 0
		return
	}
	if t.Cursor >= n {
		t.Cursor = n - 1
	}
	if t.Cursor < 0 {
		t.Cursor = 0
	}
	vis := m.tableBodyHeight()
	if t.Cursor < t.Scroll {
		t.Scroll = t.Cursor
	}
	if t.Cursor >= t.Scroll+vis {
		t.Scroll = t.Cursor - vis + 1
	}
	maxScroll := max(0, n-vis)
	if t.Scroll > maxScroll {
		t.Scroll = maxScroll
	}
	if t.Scroll < 0 {
		t.Scroll = 0
	}
}

func (m *Model) sortableColumns() []string {
	t := m.curTab()
	if t == nil {
		return nil
	}
	specs := m.cfg.EffectiveColumns(t.Filter)
	cols := make([]string, 0, len(specs))
	for _, s := range specs {
		cols = append(cols, s.Name)
	}
	return cols
}

func (m *Model) jumpToActivity(ev state.ActivityEvent) {
	for i := range m.tabs {
		if !strings.EqualFold(m.tabs[i].Filter.Name, ev.FilterName) {
			continue
		}
		m.activeTab = i
		m.searchQuery = ""
		if m.tabs[i].Filter.Kind == config.FilterKindRuns {
			for idx, r := range m.currentRuns() {
				if r.Key() == ev.ItemKey {
					m.tabs[i].Cursor = idx
					break
				}
			}
		} else {
			for idx, pr := range m.currentPRs() {
				if pr.Key() == ev.ItemKey {
					m.tabs[i].Cursor = idx
					break
				}
			}
		}
		m.clampScroll()
		return
	}
}

// View renders the full Bubble Tea v2 screen, optionally compositing an active modal on top.
func (m *Model) View() tea.View {
	base := m.renderMain()
	content := base
	if m.modal != modalNone {
		modalBox := m.renderModal()
		mw := lipgloss.Width(modalBox)
		mh := lipgloss.Height(modalBox)
		mx := max(0, (m.width-mw)/2)
		my := max(0, (m.height-mh)/2)
		comp := lipgloss.NewCompositor(
			lipgloss.NewLayer(base).X(0).Y(0).Z(0),
			lipgloss.NewLayer(modalBox).X(mx).Y(my).Z(1),
		)
		content = comp.Render()
	}

	v := tea.NewView(content)
	v.AltScreen = true
	v.ReportFocus = true
	v.BackgroundColor = lipgloss.Color(m.pal.Base)
	v.ForegroundColor = lipgloss.Color(m.pal.Text)
	if m.cfg.UI.Mouse || m.modal == modalPRDetail || m.modal == modalDiscussions || m.modal == modalRunDetail || m.modal == modalJobLog {
		v.MouseMode = tea.MouseModeCellMotion
	}
	if m.cfg.UI.SetTerminalTitle {
		if t := m.curTab(); t != nil {
			prefix := "runwall"
			if m.opts.Demo {
				prefix = "runwall [demo]"
			}
			v.WindowTitle = fmt.Sprintf("%s — %s (%d)", prefix, t.Filter.Name, m.currentRowCount())
		}
	}
	return v
}

func formatRelativeTime(at, now time.Time, relative bool) string {
	if at.IsZero() {
		return "—"
	}
	if !relative {
		return at.Local().Format("01-02 15:04")
	}
	d := now.Sub(at)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return strconv.Itoa(max(1, int(d.Seconds()))) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h"
	case d < 60*24*time.Hour:
		return strconv.Itoa(int(d.Hours()/24)) + "d"
	default:
		return strconv.Itoa(int(d.Hours()/(24*30))) + "mo"
	}
}

func formatDurationSecs(sec int) string {
	if sec <= 0 {
		return "—"
	}
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	m, s := sec/60, sec%60
	if m < 60 {
		return fmt.Sprintf("%dm%02ds", m, s)
	}
	h, rm := m/60, m%60
	return fmt.Sprintf("%dh%02dm", h, rm)
}
