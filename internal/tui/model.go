package tui

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/fevangelou/dbtop/internal/config"
	"github.com/fevangelou/dbtop/internal/engine"
	"github.com/fevangelou/dbtop/internal/sysmon"
	"github.com/fevangelou/dbtop/internal/updater"
)

const maxHistory = 180

type tickMsg time.Time

type updateCheckDelayMsg struct{}

type updateCheckResultMsg struct {
	manifest  *updater.Manifest
	hasUpdate bool
}

type selfUpdateResultMsg struct {
	version string
	err     error
}

type sampleMsg struct {
	tabIdx  int
	dbSnap  engine.Snapshot
	sysSnap sysmon.Snapshot
	err     error
}

type actionResultMsg struct {
	title   string
	content string
	status  string
	err     error
}

type panelID int

const (
	panelThreads panelID = iota
	panelSysDB
	panelGraph
	panelAbout
	panelUsers
	panelSlow
	panelLogs
)

type inputMode int

const (
	inputNone inputMode = iota
	inputFilterUser
	inputFilterDB
	inputFilterHost
	inputSetDelay
	inputConfirmKill
	inputConfirmUpdate
)

type modalKind int

const (
	modalNone modalKind = iota
	modalHelp
	modalText
)

type dragTarget int

const (
	dragNone dragTarget = iota
	dragTopBorder
	dragBotBorder
)

// Model is the main Bubble Tea TUI state for dbtop.
type Model struct {
	tabs      []engineTab
	activeTab int

	eng       engine.Engine
	cfg       config.Config
	collector *sysmon.Collector

	width  int
	height int

	dbSnap   engine.Snapshot
	sysSnap  sysmon.Snapshot
	lastErr  string
	status   string
	paused   bool
	sampling bool

	qpsHist    []float64
	sysCPUHist []float64
	dbCPUHist  []float64

	// Navigation & layout
	activePanel  panelID
	zoomed       bool
	mouseEnabled bool
	medTab       panelID // bottom tab in medium mode (Users/Slow/Logs)
	selectedRow int
	usersScroll int
	slowScroll  int
	logsScroll  int
	topH        int
	botH        int
	dragging    dragTarget

	// Filtering & sorting
	userFilter string
	dbFilter   string
	hostFilter string
	hideIdle   bool
	sortBy     string
	reverse    bool

	// Interactive prompt & modal
	inMode      inputMode
	inBuf       string
	killTarget  uint64
	availUpdate *updater.Manifest
	updateExe   string
	modal       modalKind
	modalTitle string
	modalLines []string
	modalScroll int
}

// NewModel creates the main TUI model for a single pre-connected engine.
func NewModel(eng engine.Engine, cfg config.Config) Model {
	m := newBaseModel(cfg)
	m.eng = eng
	if eng != nil {
		m.tabs = []engineTab{{
			eng:       eng,
			cfg:       cfg,
			collector: m.collector,
		}}
	}
	return m
}

func newBaseModel(cfg config.Config) Model {
	return Model{
		cfg:          cfg,
		collector:    sysmon.NewCollector(),
		width:        120,
		height:       36,
		activePanel:  panelThreads,
		mouseEnabled: true,
		medTab:       panelUsers,
		topH:         10,
		botH:         9,
		hideIdle:     cfg.HideIdle,
		sortBy:       cfg.SortBy,
		reverse:      cfg.Reverse,
	}
}

// SetSnapshot populates snapshot and history data (useful for previews and tests).
func (m *Model) SetSnapshot(db engine.Snapshot, sys sysmon.Snapshot, qps []float64) {
	m.dbSnap = db
	m.sysSnap = sys
	m.qpsHist = qps
}

// SetSize updates the TUI viewport dimensions.
func (m *Model) SetSize(w, h int) {
	m.width = w
	m.height = h
}

func (m Model) Init() tea.Cmd {
	var cmds []tea.Cmd
	if len(m.tabs) > 0 && m.tabs[m.activeTab].eng == nil {
		cmds = append(cmds, m.connectTabCmd(m.activeTab))
	} else if m.eng != nil {
		cmds = append(cmds, m.doSampleCmd())
	}
	cmds = append(cmds, tickAfter(m.cfg.Delay))
	if !m.cfg.NoUpdateCheck {
		cmds = append(cmds, tea.Tick(5*time.Second, func(time.Time) tea.Msg {
			return updateCheckDelayMsg{}
		}))
	}
	return tea.Batch(cmds...)
}

func tickAfter(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func (m Model) doSampleCmd() tea.Cmd {
	eng := m.eng
	col := m.collector
	tabIdx := m.activeTab
	if len(m.tabs) > 0 && tabIdx < len(m.tabs) {
		eng = m.tabs[tabIdx].eng
		col = m.tabs[tabIdx].collector
	}
	if eng == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		dbSnap, err := eng.Sample(ctx)
		sysSnap := col.SamplePIDs(eng.ServerPIDs())
		return sampleMsg{tabIdx: tabIdx, dbSnap: dbSnap, sysSnap: sysSnap, err: err}
	}
}

func (m *Model) saveActiveTabState() {
	if m.activeTab < 0 || m.activeTab >= len(m.tabs) {
		return
	}
	t := &m.tabs[m.activeTab]
	t.dbSnap = m.dbSnap
	t.sysSnap = m.sysSnap
	t.qpsHist = m.qpsHist
	t.lastErr = m.lastErr
	t.selectedRow = m.selectedRow
	t.usersScroll = m.usersScroll
	t.slowScroll = m.slowScroll
	t.logsScroll = m.logsScroll
}

func (m *Model) loadActiveTabState() {
	if m.activeTab < 0 || m.activeTab >= len(m.tabs) {
		return
	}
	t := &m.tabs[m.activeTab]
	m.eng = t.eng
	m.collector = t.collector
	m.dbSnap = t.dbSnap
	m.sysSnap = t.sysSnap
	m.qpsHist = t.qpsHist
	m.lastErr = t.lastErr
	m.selectedRow = t.selectedRow
	m.usersScroll = t.usersScroll
	m.slowScroll = t.slowScroll
	m.logsScroll = t.logsScroll
}

func (m Model) switchTab(idx int) (tea.Model, tea.Cmd) {
	if len(m.tabs) <= 1 || idx == m.activeTab || idx < 0 || idx >= len(m.tabs) {
		return m, nil
	}
	m.saveActiveTabState()
	m.activeTab = idx
	m.loadActiveTabState()
	m.sampling = false
	m.status = ""

	t := &m.tabs[m.activeTab]
	if t.eng == nil && !t.connecting {
		t.connecting = true
		m.status = "Connecting to " + t.detected.DisplayName + "..."
		return m, m.connectTabCmd(m.activeTab)
	}
	if t.eng != nil {
		m.sampling = true
		return m, m.doSampleCmd()
	}
	return m, nil
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tickMsg:
		if !m.paused && !m.sampling && m.eng != nil {
			m.sampling = true
			return m, tea.Batch(m.doSampleCmd(), tickAfter(m.cfg.Delay))
		}
		return m, tickAfter(m.cfg.Delay)

	case updateCheckDelayMsg:
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			man, hasUpd, err := updater.Check(ctx, config.AppUpdateURL, config.AppVersion)
			if err != nil {
				return updateCheckResultMsg{}
			}
			return updateCheckResultMsg{manifest: man, hasUpdate: hasUpd}
		}

	case updateCheckResultMsg:
		if msg.hasUpdate && msg.manifest != nil {
			m.availUpdate = msg.manifest
		}
		return m, nil

	case selfUpdateResultMsg:
		if msg.err != nil {
			m.status = "Update failed: " + msg.err.Error()
			return m, nil
		}
		m.availUpdate = nil
		m.status = fmt.Sprintf("Updated to v%s — restart dbtop!", msg.version)
		return m, nil

	case connectResultMsg:
		if msg.tabIdx < 0 || msg.tabIdx >= len(m.tabs) {
			return m, nil
		}
		m.tabs[msg.tabIdx].connecting = false
		if msg.err != nil {
			m.tabs[msg.tabIdx].lastErr = msg.err.Error()
			if msg.tabIdx == m.activeTab {
				m.lastErr = msg.err.Error()
				m.status = ""
			}
			return m, nil
		}
		m.tabs[msg.tabIdx].eng = msg.eng
		m.tabs[msg.tabIdx].lastErr = ""
		if msg.tabIdx == m.activeTab {
			m.eng = msg.eng
			m.lastErr = ""
			m.status = ""
			m.sampling = true
			return m, m.doSampleCmd()
		}
		return m, nil

	case sampleMsg:
		if msg.tabIdx != m.activeTab {
			if msg.tabIdx >= 0 && msg.tabIdx < len(m.tabs) && msg.err == nil {
				m.tabs[msg.tabIdx].dbSnap = msg.dbSnap
				m.tabs[msg.tabIdx].sysSnap = msg.sysSnap
				m.tabs[msg.tabIdx].qpsHist = appendHist(m.tabs[msg.tabIdx].qpsHist, msg.dbSnap.Server.QPS)
			}
			return m, nil
		}
		m.sampling = false
		if msg.err != nil {
			m.lastErr = msg.err.Error()
		} else {
			m.lastErr = ""
			m.dbSnap = msg.dbSnap
			m.sysSnap = msg.sysSnap
			m.qpsHist = appendHist(m.qpsHist, msg.dbSnap.Server.QPS)
			m.sysCPUHist = appendHist(m.sysCPUHist, msg.sysSnap.System.CPUPercent)
			m.dbCPUHist = appendHist(m.dbCPUHist, msg.sysSnap.Process.CPUPercent)
		}
		return m, nil

	case actionResultMsg:
		if msg.err != nil {
			m.status = "Error: " + msg.err.Error()
			return m, nil
		}
		if msg.status != "" {
			m.status = msg.status
		}
		if msg.content != "" {
			m.modal = modalText
			m.modalTitle = msg.title
			m.modalLines = strings.Split(msg.content, "\n")
			m.modalScroll = 0
		}
		return m, nil

	case tea.KeyMsg:
		if m.modal != modalNone {
			return m.handleModalKey(msg)
		}
		if m.inMode != inputNone {
			return m.handleInputKey(msg)
		}
		return m.handleNormalKey(msg)

	case tea.MouseMsg:
		return m.handleMouse(msg)
	}
	return m, nil
}

func (m Model) handleModalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q", "enter", " ":
		m.modal = modalNone
	case "ctrl+c":
		return m, tea.Quit
	case "up", "k":
		if m.modalScroll > 0 {
			m.modalScroll--
		}
	case "down", "j":
		if m.modalScroll < len(m.modalLines)-1 {
			m.modalScroll++
		}
	case "pgup":
		m.modalScroll -= 10
		if m.modalScroll < 0 {
			m.modalScroll = 0
		}
	case "pgdown":
		m.modalScroll += 10
		if m.modalScroll >= len(m.modalLines) {
			m.modalScroll = max(0, len(m.modalLines)-1)
		}
	case "m":
		return m.toggleMouse()
	case "U":
		return m.triggerUpdate()
	}
	return m, nil
}

func (m Model) handleInputKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.inMode = inputNone
		m.inBuf = ""
		m.status = ""
		return m, nil
	case "enter":
		val := strings.TrimSpace(m.inBuf)
		mode := m.inMode
		m.inMode = inputNone
		m.inBuf = ""
		switch mode {
		case inputFilterUser:
			m.userFilter = val
			m.selectedRow = 0
		case inputFilterDB:
			m.dbFilter = val
			m.selectedRow = 0
		case inputFilterHost:
			m.hostFilter = val
			m.selectedRow = 0
		case inputSetDelay:
			if sec, err := strconv.ParseFloat(val, 64); err == nil && sec >= 0.2 {
				m.cfg.Delay = time.Duration(sec * float64(time.Second))
				m.status = fmt.Sprintf("Refresh delay set to %.1fs", sec)
			} else {
				m.status = "Invalid delay (min 0.2s)"
			}
		case inputConfirmKill:
			if strings.EqualFold(val, "y") || strings.EqualFold(val, "yes") {
				id := m.killTarget
				return m, func() tea.Msg {
					ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
					defer cancel()
					err := m.eng.KillThread(ctx, id)
					return actionResultMsg{status: fmt.Sprintf("Killed thread %d", id), err: err}
				}
			}
			m.status = "Kill cancelled"
		case inputConfirmUpdate:
			if strings.EqualFold(val, "y") || strings.EqualFold(val, "yes") {
				man := m.availUpdate
				exe := m.updateExe
				m.status = fmt.Sprintf("Downloading dbtop v%s...", man.Version)
				return m, func() tea.Msg {
					ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
					defer cancel()
					err := updater.Apply(ctx, man, exe)
					return selfUpdateResultMsg{version: man.Version, err: err}
				}
			}
			m.status = "Update cancelled"
		}
		return m, nil
	case "backspace":
		if len(m.inBuf) > 0 {
			m.inBuf = m.inBuf[:len(m.inBuf)-1]
		}
	default:
		if len(msg.Runes) > 0 {
			m.inBuf += string(msg.Runes)
		}
	}
	return m, nil
}

func (m Model) handleNormalKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	threads := m.filteredThreads()
	if m.selectedRow >= len(threads) && len(threads) > 0 {
		m.selectedRow = len(threads) - 1
	}

	switch msg.String() {
	case "ctrl+c", "q":
		return m, tea.Quit
	case "?":
		m.modal = modalHelp
		m.modalTitle = "dbtop Help"
		m.modalScroll = 0
	case "p":
		m.paused = !m.paused
		if m.paused {
			m.status = "Paused"
		} else {
			m.status = "Resumed"
		}
	case "z":
		m.zoomed = !m.zoomed
	case "m":
		return m.toggleMouse()
	case "U":
		return m.triggerUpdate()
	case "y":
		if len(threads) > 0 && m.selectedRow < len(threads) {
			q := threads[m.selectedRow].Query
			if q == "" {
				m.status = "Selected thread has no query text"
				return m, nil
			}
			copyOSC52(q)
			m.status = fmt.Sprintf("Copied query from thread %d to clipboard", threads[m.selectedRow].ID)
		}
	case "=":
		m.topH = 10
		m.botH = 9
		m.status = "Layout reset"
	case "tab":
		m.activePanel = (m.activePanel + 1) % 7
	case "[", "left":
		if len(m.tabs) > 1 {
			prev := (m.activeTab - 1 + len(m.tabs)) % len(m.tabs)
			return m.switchTab(prev)
		}
	case "]", "right":
		if len(m.tabs) > 1 {
			next := (m.activeTab + 1) % len(m.tabs)
			return m.switchTab(next)
		}
	case "1":
		m.activePanel = panelThreads
	case "2":
		m.activePanel = panelSysDB
	case "3":
		m.activePanel = panelGraph
	case "4":
		m.activePanel = panelUsers
		m.medTab = panelUsers
	case "5":
		m.activePanel = panelSlow
		m.medTab = panelSlow
	case "6":
		m.activePanel = panelLogs
		m.medTab = panelLogs
	case "up", "k":
		m.scrollPanel(m.activePanel, -1)
	case "down", "j":
		m.scrollPanel(m.activePanel, 1)
	case "pgup":
		m.scrollPanel(m.activePanel, -5)
	case "pgdown":
		m.scrollPanel(m.activePanel, 5)
	case "i":
		m.hideIdle = !m.hideIdle
		m.selectedRow = 0
		m.status = fmt.Sprintf("Hide idle: %v", m.hideIdle)
	case "o":
		orders := []string{"time", "user", "db", "host", "id", "state", "cmd"}
		idx := 0
		for i, o := range orders {
			if o == m.sortBy {
				idx = (i + 1) % len(orders)
				break
			}
		}
		m.sortBy = orders[idx]
		m.status = "Sort by: " + m.sortBy
	case "O":
		m.reverse = !m.reverse
	case "u":
		m.inMode = inputFilterUser
		m.inBuf = m.userFilter
	case "d":
		m.inMode = inputFilterDB
		m.inBuf = m.dbFilter
	case "h":
		m.inMode = inputFilterHost
		m.inBuf = m.hostFilter
	case "F":
		m.userFilter, m.dbFilter, m.hostFilter = "", "", ""
		m.status = "Filters cleared"
	case "s":
		m.inMode = inputSetDelay
		m.inBuf = ""
	case "r":
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			err := m.eng.FlushStatus(ctx)
			return actionResultMsg{status: "FLUSH STATUS executed", err: err}
		}
	case "f":
		if len(threads) > 0 && m.selectedRow < len(threads) {
			t := threads[m.selectedRow]
			content := fmt.Sprintf("Thread ID: %d\nUser:      %s@%s\nDatabase:  %s\nCommand:   %s\nTime:      %ds\nState:     %s\n\nQuery:\n%s",
				t.ID, t.User, t.Host, t.DB, t.Command, t.TimeSec, t.State, t.Query)
			m.modal = modalText
			m.modalTitle = fmt.Sprintf("Full Query — Thread %d", t.ID)
			m.modalLines = strings.Split(content, "\n")
			m.modalScroll = 0
		}
	case "e":
		if len(threads) > 0 && m.selectedRow < len(threads) {
			id := threads[m.selectedRow].ID
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
				defer cancel()
				res, err := m.eng.Explain(ctx, id)
				if err != nil {
					return actionResultMsg{err: err}
				}
				return actionResultMsg{
					title:   fmt.Sprintf("EXPLAIN — Thread %d", id),
					content: formatExplain(res, max(40, m.width-8)),
				}
			}
		}
	case "K", "x":
		if len(threads) > 0 && m.selectedRow < len(threads) {
			t := threads[m.selectedRow]
			m.killTarget = t.ID
			m.inMode = inputConfirmKill
			m.inBuf = ""
		}
	case "I":
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			txt, err := m.eng.InnoDBStatus(ctx)
			return actionResultMsg{title: "SHOW ENGINE INNODB STATUS", content: txt, err: err}
		}
	case "V":
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			vars, err := m.eng.Variables(ctx)
			if err != nil {
				return actionResultMsg{err: err}
			}
			var sb strings.Builder
			for _, kv := range vars {
				sb.WriteString(fmt.Sprintf("%-42s = %s\n", kv.Key, kv.Value))
			}
			return actionResultMsg{title: "SHOW GLOBAL VARIABLES", content: sb.String()}
		}
	case "c":
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("%-28s %12s %10s %8s\n", "Command", "Total", "Per/s", "Pct"))
		sb.WriteString(strings.Repeat("─", 62) + "\n")
		for i, c := range m.dbSnap.Commands {
			if i >= 40 {
				break
			}
			sb.WriteString(fmt.Sprintf("%-28s %12s %10.1f %7.1f%%\n", c.Name, FormatShort(c.Count), c.PerSec, c.Pct))
		}
		m.modal = modalText
		m.modalTitle = "Command Summary (Com_*)"
		m.modalLines = strings.Split(sb.String(), "\n")
		m.modalScroll = 0
	case "L":
		m.modal = modalText
		m.modalTitle = "Blocked Sessions & Lock Tree"
		m.modalLines = strings.Split(formatLockTree(m.dbSnap), "\n")
		m.modalScroll = 0
	}
	return m, nil
}

func (m Model) tabBarHeight() int {
	if len(m.tabs) > 1 && m.width >= 80 && !m.zoomed {
		return 1
	}
	return 0
}

func (m Model) effectiveHeights() (topH, midH, botH int) {
	avail := max(15, m.height-2-m.tabBarHeight()) // leave 1-2 lines for footer + optional DB tab bar
	topH = m.topH
	if topH < 5 {
		topH = 5
	}
	botH = m.botH
	if botH < 5 {
		botH = 5
	}
	const minMid = 5
	if topH+botH+minMid > avail {
		excess := (topH + botH + minMid) - avail
		trimBot := min(excess, max(0, botH-5))
		botH -= trimBot
		excess -= trimBot
		trimTop := min(excess, max(0, topH-5))
		topH -= trimTop
	}
	midH = max(minMid, avail-topH-botH)
	return topH, midH, botH
}

func (m *Model) scrollPanel(p panelID, delta int) {
	switch p {
	case panelThreads:
		threads := m.filteredThreads()
		if len(threads) == 0 {
			m.selectedRow = 0
			return
		}
		m.selectedRow = max(0, min(len(threads)-1, m.selectedRow+delta))
	case panelUsers:
		n := len(m.dbSnap.Users)
		if n == 0 {
			m.usersScroll = 0
			return
		}
		m.usersScroll = max(0, min(n-1, m.usersScroll+delta))
	case panelSlow:
		n := len(m.dbSnap.SlowQueries)
		if n == 0 {
			m.slowScroll = 0
			return
		}
		m.slowScroll = max(0, min(n-1, m.slowScroll+delta))
	case panelLogs:
		n := len(m.dbSnap.ErrorLogs)
		if n == 0 {
			m.logsScroll = 0
			return
		}
		// logsScroll is offset from the bottom (0 = newest, >0 = older)
		m.logsScroll = max(0, min(n-1, m.logsScroll-delta))
	}
}

func (m Model) panelAt(x, y int) panelID {
	if m.zoomed || m.width < 80 {
		return m.activePanel
	}
	y -= m.tabBarHeight()
	if y < 0 {
		return m.activePanel
	}
	topH, midH, _ := m.effectiveHeights()
	botStart := topH + midH
	if y < topH {
		if m.width >= 115 {
			aboutW := max(20, m.width*2/12)
			rem := m.width - aboutW
			sysW := rem / 2
			if x < sysW {
				return panelSysDB
			}
			if x < sysW+aboutW {
				return panelAbout
			}
			return panelGraph
		}
		if x < m.width/2 {
			return panelSysDB
		}
		return panelGraph
	}
	if y < botStart {
		return panelThreads
	}
	if m.width >= 115 {
		uW := m.width / 3
		if x < uW {
			return panelUsers
		}
		if x < 2*uW {
			return panelSlow
		}
		return panelLogs
	}
	return m.medTab
}

func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	// Mouse wheel scrolling works anywhere (scrolls hovered panel, or modal)
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		if m.modal != modalNone {
			if m.modalScroll > 0 {
				m.modalScroll--
			}
			return m, nil
		}
		m.scrollPanel(m.panelAt(msg.X, msg.Y), -1)
		return m, nil
	case tea.MouseButtonWheelDown:
		if m.modal != modalNone {
			if m.modalScroll < len(m.modalLines)-1 {
				m.modalScroll++
			}
			return m, nil
		}
		m.scrollPanel(m.panelAt(msg.X, msg.Y), 1)
		return m, nil
	}

	if m.modal != modalNone || m.inMode != inputNone || m.zoomed {
		return m, nil
	}

	if m.width < 80 {
		if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
			if msg.Y == 0 && len(m.tabs) > 1 {
				next := (m.activeTab + 1) % len(m.tabs)
				return m.switchTab(next)
			}
			if msg.Y == 1 {
				tabOrder := []panelID{panelThreads, panelSysDB, panelGraph, panelUsers, panelSlow, panelLogs}
				idx := msg.X / 6
				if idx >= 0 && idx < len(tabOrder) {
					m.activePanel = tabOrder[idx]
				}
			}
		}
		return m, nil
	}

	topOffset := m.tabBarHeight()
	topH, midH, _ := m.effectiveHeights()
	avail := max(15, m.height-2-topOffset)
	relY := msg.Y - topOffset

	switch msg.Action {
	case tea.MouseActionRelease:
		if m.dragging != dragNone {
			m.dragging = dragNone
			m.status = ""
		}
		return m, nil

	case tea.MouseActionMotion:
		if m.dragging == dragTopBorder {
			newTop := max(5, min(relY+1, avail-m.botH-5))
			m.topH = newTop
			m.status = fmt.Sprintf("Top height: %d (press '=' to reset)", m.topH)
		} else if m.dragging == dragBotBorder {
			newBot := max(5, min(avail-relY, avail-m.topH-5))
			m.botH = newBot
			m.status = fmt.Sprintf("Bottom height: %d (press '=' to reset)", m.botH)
		}
		return m, nil

	case tea.MouseActionPress:
		if msg.Button != tea.MouseButtonLeft {
			return m, nil
		}
		if topOffset == 1 && msg.Y == 0 {
			if idx := m.tabAtX(msg.X); idx >= 0 {
				return m.switchTab(idx)
			}
			return m, nil
		}
		// Check if press is on the border between Top and Threads
		if relY == topH-1 || relY == topH {
			m.dragging = dragTopBorder
			m.status = "Dragging top border..."
			return m, nil
		}
		// Check if press is on the border between Threads and Bottom
		botStart := topH + midH
		if relY == botStart-1 || relY == botStart {
			m.dragging = dragBotBorder
			m.status = "Dragging bottom border..."
			return m, nil
		}

		m.activePanel = m.panelAt(msg.X, msg.Y)
	}
	return m, nil
}

func (m Model) View() string {
	if m.width < 20 || m.height < 10 {
		return "Terminal too small"
	}

	if m.modal != modalNone {
		return m.renderModal()
	}

	var body string
	switch {
	case m.zoomed:
		body = m.renderZoomed()
	case m.width < 80:
		body = m.renderMobile()
	case m.width < 115:
		body = m.renderMedium()
	default:
		body = m.renderWide()
	}

	footer := m.renderFooter()
	return body + "\n" + footer
}

// --- Layouts ---

func (m Model) renderWide() string {
	topH, midH, botH := m.effectiveHeights()

	// Top row: System vs. DB (5/12) + dbtop About (2/12) + Throughput & History (5/12)
	aboutW := max(20, m.width*2/12)
	rem := m.width - aboutW
	sysW := rem / 2
	graphW := rem - sysW

	// Subtract border(2) + hdr(1) + topInfo(1) + topMargin(1) + botMargin(1) + botInfo(1) = 7
	graphH := max(2, topH-7)

	sysBox := m.box("System vs. DB", panelSysDB, sysW, topH, m.renderSysDBContent(sysW-4))
	aboutBox := m.box("dbtop", panelAbout, aboutW, topH, m.renderAboutContent(aboutW-4))
	graphBox := m.box("Throughput & History", panelGraph, graphW, topH, m.renderGraphContent(graphW-4, graphH))
	topRow := lipgloss.JoinHorizontal(lipgloss.Top, sysBox, aboutBox, graphBox)

	// Bottom row: Users | Slow Queries | Error Log
	uW := m.width / 3
	sW := m.width / 3
	lW := m.width - uW - sW

	usersBox := m.box("DB Users", panelUsers, uW, botH, m.renderUsersContent(uW-4, botH-3))
	slowBox := m.box("Slow / Heavy Queries", panelSlow, sW, botH, m.renderSlowContent(sW-4, botH-3))
	logBox := m.box("Error Log", panelLogs, lW, botH, m.renderLogsContent(lW-4, botH-3))
	botRow := lipgloss.JoinHorizontal(lipgloss.Top, usersBox, slowBox, logBox)

	// Middle: Active Threads gets remaining height
	threadsBox := m.box(m.threadsTitle(), panelThreads, m.width, midH, m.renderThreadsTable(m.width-4, midH-3))

	if len(m.tabs) > 1 {
		return lipgloss.JoinVertical(lipgloss.Left, m.renderTabBar(), topRow, threadsBox, botRow)
	}
	return lipgloss.JoinVertical(lipgloss.Left, topRow, threadsBox, botRow)
}

func (m Model) renderMedium() string {
	topH, midH, botH := m.effectiveHeights()
	leftW := m.width / 2
	rightW := m.width - leftW

	sysBox := m.box("System vs. DB", panelSysDB, leftW, topH, m.renderSysDBContent(leftW-4))
	graphBox := m.box("QPS & History", panelGraph, rightW, topH, m.renderGraphContent(rightW-4, max(2, topH-7)))
	topRow := lipgloss.JoinHorizontal(lipgloss.Top, sysBox, graphBox)

	var botContent, botTitle string
	switch m.medTab {
	case panelSlow:
		botTitle = "Slow Queries [4:Users 5:Slow 6:Log]"
		botContent = m.renderSlowContent(m.width-4, botH-3)
	case panelLogs:
		botTitle = "Error Log [4:Users 5:Slow 6:Log]"
		botContent = m.renderLogsContent(m.width-4, botH-3)
	default:
		botTitle = "DB Users [4:Users 5:Slow 6:Log]"
		botContent = m.renderUsersContent(m.width-4, botH-3)
	}
	botBox := m.box(botTitle, m.medTab, m.width, botH, botContent)

	threadsBox := m.box(m.threadsTitle(), panelThreads, m.width, midH, m.renderThreadsTable(m.width-4, midH-3))

	if len(m.tabs) > 1 {
		return lipgloss.JoinVertical(lipgloss.Left, m.renderTabBar(), topRow, threadsBox, botBox)
	}
	return lipgloss.JoinVertical(lipgloss.Left, topRow, threadsBox, botBox)
}

func (m Model) renderTabBar() string {
	var parts []string
	for i, t := range m.tabs {
		label := fmt.Sprintf(" %s ", t.detected.DisplayName)
		if i == m.activeTab {
			st := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("229")).Background(lipgloss.Color("57"))
			parts = append(parts, st.Render(label))
		} else {
			st := lipgloss.NewStyle().Foreground(lipgloss.Color("248")).Background(lipgloss.Color("235"))
			parts = append(parts, st.Render(label))
		}
	}
	left := strings.Join(parts, " ")
	right := lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render("[ / ] or ←/→: Switch DB")
	leftW := lipgloss.Width(left)
	rightW := lipgloss.Width(right)
	if leftW+rightW+2 <= m.width {
		return left + strings.Repeat(" ", m.width-leftW-rightW) + right
	}
	return ansi.Truncate(left, m.width, "…")
}

func (m Model) tabAtX(x int) int {
	pos := 0
	for i, t := range m.tabs {
		w := len([]rune(t.detected.DisplayName)) + 2
		if x >= pos && x < pos+w {
			return i
		}
		pos += w + 1
	}
	return -1
}

func (m Model) renderMobile() string {
	srv := m.dbSnap.Server
	hdrStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86"))
	subStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("245"))

	flavorName := srv.Flavor
	if flavorName == "" && m.activeTab < len(m.tabs) {
		flavorName = m.tabs[m.activeTab].detected.DisplayName
	}
	dbSwitch := ""
	if len(m.tabs) > 1 {
		dbSwitch = fmt.Sprintf("[%d/%d] ", m.activeTab+1, len(m.tabs))
	}
	header := hdrStyle.Render(fmt.Sprintf("%s%s %s", dbSwitch, flavorName, srv.Version)) +
		subStyle.Render(fmt.Sprintf(" • %.0f QPS • DB %.0f%% CPU %s",
			srv.QPS, m.sysSnap.Process.CPUPercent, FormatBytes(m.sysSnap.Process.RSSBytes)))

	tabs := []struct {
		id    panelID
		label string
	}{
		{panelThreads, "1:Thr"},
		{panelSysDB, "2:Sys"},
		{panelGraph, "3:QPS"},
		{panelUsers, "4:Usr"},
		{panelSlow, "5:Slw"},
		{panelLogs, "6:Log"},
	}
	var tabParts []string
	for _, t := range tabs {
		st := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
		if t.id == m.activePanel {
			st = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("229")).Background(lipgloss.Color("57"))
		}
		tabParts = append(tabParts, st.Render(t.label))
	}
	tabBar := strings.Join(tabParts, " ")

	paneH := max(8, m.height-4)
	var content string
	var title string
	switch m.activePanel {
	case panelSysDB:
		title = "System vs. DB"
		content = m.renderSysDBContent(m.width - 4)
	case panelGraph:
		title = "QPS & History"
		content = m.renderGraphContent(m.width-4, max(4, paneH-7))
	case panelUsers:
		title = "DB Users"
		content = m.renderUsersContent(m.width-4, paneH-3)
	case panelSlow:
		title = "Slow Queries"
		content = m.renderSlowContent(m.width-4, paneH-3)
	case panelLogs:
		title = "Error Log"
		content = m.renderLogsContent(m.width-4, paneH-3)
	default:
		title = m.threadsTitle()
		content = m.renderThreadsMobile(m.width-4, paneH-3)
	}

	box := m.box(title, m.activePanel, m.width, paneH, content)
	return lipgloss.JoinVertical(lipgloss.Left, ansi.Truncate(header, m.width, "…"), ansi.Truncate(tabBar, m.width, "…"), box)
}

func (m Model) renderZoomed() string {
	h := max(8, m.height-2)
	var content, title string
	switch m.activePanel {
	case panelSysDB:
		title = "System vs. DB (Zoomed — z to unzoom)"
		content = m.renderSysDBContent(m.width - 4)
	case panelGraph:
		title = "Throughput & History (Zoomed)"
		content = m.renderGraphContent(m.width-4, max(5, h-8))
	case panelUsers:
		title = "DB Users (Zoomed)"
		content = m.renderUsersContent(m.width-4, h-3)
	case panelSlow:
		title = "Slow Queries (Zoomed)"
		content = m.renderSlowContent(m.width-4, h-3)
	case panelLogs:
		title = "Error Log (Zoomed)"
		content = m.renderLogsContent(m.width-4, h-3)
	default:
		title = m.threadsTitle() + " (Zoomed)"
		if m.width < 80 {
			content = m.renderThreadsMobile(m.width-4, h-3)
		} else {
			content = m.renderThreadsTable(m.width-4, h-3)
		}
	}
	return m.box(title, m.activePanel, m.width, h, content)
}

// --- Panel Renderers ---

func (m Model) renderSysDBContent(w int) string {
	sys := m.sysSnap.System
	proc := m.sysSnap.Process
	barW := max(6, min(14, w-38))

	lines := []string{
		fmt.Sprintf("Sys CPU %s %5.1f%%  Load %.2f %.2f %.2f",
			RenderBar(sys.CPUPercent, barW, "39"), sys.CPUPercent, sys.Load1, sys.Load5, sys.Load15),
		fmt.Sprintf("Sys RAM %s %5.1f%%  %s/%s",
			RenderBar(sys.MemPercent, barW, "42"), sys.MemPercent, FormatBytes(sys.MemUsed), FormatBytes(sys.MemTotal)),
	}
	if sys.SwapTotal > 0 {
		lines = append(lines, fmt.Sprintf("Swap    %s %5.1f%%  %s/%s",
			RenderBar(sys.SwapPercent, barW, "214"), sys.SwapPercent, FormatBytes(sys.SwapUsed), FormatBytes(sys.SwapTotal)))
	}

	if proc.Available {
		lines = append(lines,
			fmt.Sprintf("DB  CPU %s %5.1f%%  PID %d (%d thr)",
				RenderBar(proc.CPUPercent, barW, "205"), proc.CPUPercent, proc.PID, proc.Threads),
			fmt.Sprintf("DB  RAM %s %5.1f%%  RSS %s",
				RenderBar(proc.MemPercent, barW, "141"), proc.MemPercent, FormatBytes(proc.RSSBytes)),
		)
		if proc.HasIO {
			lines = append(lines, fmt.Sprintf("DB Disk I/O: R %s  W %s",
				FormatRate(proc.ReadBytesPS), FormatRate(proc.WriteBytesPS)))
		}
	} else {
		lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render("DB Process: remote host (no local /proc PID)"))
	}

	lines = append(lines, fmt.Sprintf("Up: Sys %s | DB %s", FormatDuration(sys.Uptime), FormatDuration(m.dbSnap.Server.Uptime)))
	return strings.Join(lines, "\n")
}

func (m Model) renderGraphContent(w, sparkH int) string {
	srv := m.dbSnap.Server
	sparkW := max(10, w-4)
	rows := RenderBrailleLineGraph(m.qpsHist, sparkW, sparkH, "86")

	roStr := ""
	if srv.ReadOnly {
		roStr = " [RO]"
	}
	repStr := ""
	if srv.HasReplication {
		if srv.ReplicaLagSec != nil {
			repStr = fmt.Sprintf(" | Rep:%ds", *srv.ReplicaLagSec)
		} else if !srv.ReplicaRunning {
			repStr = " | Rep:STOPPED"
		}
	}

	hdr := fmt.Sprintf("%s %s (%s)%s | QPS: %.1f (avg %.1f) | Thr: %d/%d%s",
		srv.Flavor, srv.Version, Truncate(srv.Hostname, 18), roStr,
		srv.QPS, srv.AvgQPS, srv.ThreadsRunning, srv.ThreadsConnected, repStr)
	netLine := fmt.Sprintf("Net: In %s Out %s | KeyHit: %.1f%% | Slow: %s",
		FormatRate(srv.BytesInPS), FormatRate(srv.BytesOutPS), srv.KeyCacheHitPct, FormatShort(srv.SlowQueriesTotal))

	out := []string{Truncate(hdr, w), ""}
	out = append(out, rows...)
	out = append(out, "", Truncate(netLine, w))
	return strings.Join(out, "\n")
}

func (m Model) triggerUpdate() (tea.Model, tea.Cmd) {
	if m.availUpdate == nil {
		m.status = fmt.Sprintf("dbtop v%s is up to date", config.AppVersion)
		return m, nil
	}
	exe, canSelf := updater.CanSelfUpdate()
	if !canSelf {
		m.status = fmt.Sprintf("v%s available! Upgrade via apt/dnf/curl (or run with sudo)", m.availUpdate.Version)
		return m, nil
	}
	m.updateExe = exe
	m.inMode = inputConfirmUpdate
	m.inBuf = ""
	return m, nil
}

// SetUpdateForPreview populates a mock available update (for preview screenshots).
func (m *Model) SetUpdateForPreview(ver string) {
	m.availUpdate = &updater.Manifest{Version: ver}
}

func (m Model) renderAboutContent(w int) string {
	nameStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86"))
	dimStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	stateStr := lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Render("LIVE")
	if m.paused {
		stateStr = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Render("PAUSED")
	}

	updLine := fmt.Sprintf("%s (%.1fs)", stateStr, m.cfg.Delay.Seconds())
	if m.availUpdate != nil {
		updStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("220"))
		updLine = updStyle.Render(Truncate(fmt.Sprintf("Update: v%s [U]", m.availUpdate.Version), w))
	}

	lines := []string{
		nameStyle.Render(config.AppName) + " " + dimStyle.Render("v"+config.AppVersion),
		dimStyle.Render("Rel: " + config.AppReleaseDate),
		"",
		Truncate(strings.TrimPrefix(config.AppRepo, "https://"), w),
		"",
		updLine,
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderThreadsTable(w, maxRows int) string {
	threads := m.filteredThreads()
	// Columns: ID(8) User(12) Host(15) DB(12) Cmd(8) Time(6) State(14) Query(rest)
	fixed := 8 + 12 + 15 + 12 + 8 + 6 + 14 + 7
	qW := max(12, w-fixed)

	hdrStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("111"))
	hdr := fmt.Sprintf("%-8s %-12s %-15s %-12s %-8s %6s %-14s %-*s",
		"Id", "User", "Host", "DB", "Cmd", "Time", "State", qW, "Query")

	lines := []string{hdrStyle.Render(Truncate(hdr, w))}
	if len(threads) == 0 {
		lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render("No matching threads."))
		return strings.Join(lines, "\n")
	}

	// Reserve last line for action hint when threads are present
	tableMax := maxRows
	showHint := len(threads) > 0 && maxRows >= 3
	if showHint {
		tableMax = maxRows - 1
	}

	start := 0
	visible := max(1, tableMax-1)
	if m.selectedRow >= visible {
		start = m.selectedRow - visible + 1
	}

	for i := start; i < len(threads) && len(lines) < tableMax; i++ {
		t := threads[i]
		stateStr := t.State
		if len(t.BlockedBy) > 0 {
			stateStr = fmt.Sprintf("WAIT:%d", t.BlockedBy[0])
		} else if t.BlockingCount > 0 {
			stateStr = fmt.Sprintf("BLOCKER(%d)", t.BlockingCount)
		}
		row := fmt.Sprintf("%-8d %-12s %-15s %-12s %-8s %5ds %-14s %-*s",
			t.ID,
			Truncate(t.User, 12),
			Truncate(t.Host, 15),
			Truncate(t.DB, 12),
			Truncate(t.Command, 8),
			t.TimeSec,
			Truncate(stateStr, 14),
			qW, Truncate(t.Query, qW))

		st := lipgloss.NewStyle()
		if i == m.selectedRow {
			st = st.Background(lipgloss.Color("237")).Bold(true)
		} else if len(t.BlockedBy) > 0 {
			st = st.Foreground(lipgloss.Color("196"))
		} else if t.BlockingCount > 0 {
			st = st.Foreground(lipgloss.Color("208")).Bold(true)
		} else if t.TimeSec >= int64(m.cfg.LongThresh) {
			st = st.Foreground(lipgloss.Color("201"))
		} else if t.TimeSec >= int64(m.cfg.SlowThresh) {
			st = st.Foreground(lipgloss.Color("214"))
		} else if strings.EqualFold(t.Command, "Sleep") {
			st = st.Foreground(lipgloss.Color("244"))
		}
		lines = append(lines, st.Render(Truncate(row, w)))
	}
	if showHint {
		for len(lines) < tableMax {
			lines = append(lines, "")
		}
		hint := "f:Full query  e:Explain  L:Locks  y:Copy  K:Kill"
		if len([]rune(hint)) <= w {
			hint = strings.Repeat(" ", w-len([]rune(hint))) + hint
		} else {
			hint = Truncate(hint, w)
		}
		lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render(hint))
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderThreadsMobile(w, maxRows int) string {
	threads := m.filteredThreads()
	if len(threads) == 0 {
		return lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render("No matching threads.")
	}

	// Each thread is rendered as a 2-line card so portrait phones don't truncate everything.
	cardsPerScreen := max(1, maxRows/2)
	start := 0
	if m.selectedRow >= cardsPerScreen {
		start = m.selectedRow - cardsPerScreen + 1
	}

	var lines []string
	for i := start; i < len(threads) && len(lines)+2 <= maxRows; i++ {
		t := threads[i]
		meta := fmt.Sprintf("#%d %s@%s (%s) %ds [%s]",
			t.ID, t.User, Truncate(t.Host, 12), t.DB, t.TimeSec, t.Command)
		q := t.Query
		if q == "" {
			q = t.State
		}
		st1 := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("117"))
		st2 := lipgloss.NewStyle().Foreground(lipgloss.Color("252"))
		if i == m.selectedRow {
			st1 = st1.Background(lipgloss.Color("237"))
			st2 = st2.Background(lipgloss.Color("237"))
		} else if t.TimeSec >= int64(m.cfg.SlowThresh) {
			st1 = st1.Foreground(lipgloss.Color("214"))
		}
		lines = append(lines, st1.Render(Truncate(meta, w)))
		lines = append(lines, st2.Render("  "+Truncate(q, max(4, w-2))))
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderUsersContent(w, maxRows int) string {
	users := m.dbSnap.Users
	if len(users) == 0 {
		return lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render("No user stats available.")
	}
	hdrStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("111"))
	hdr := fmt.Sprintf("%-12s %5s %6s %8s", "User", "Act/T", "QPS", "RAM/CPU")
	lines := []string{hdrStyle.Render(Truncate(hdr, w))}

	start := min(m.usersScroll, max(0, len(users)-1))
	for i := start; i < len(users) && len(lines) < maxRows; i++ {
		u := users[i]
		extra := "-"
		if u.MemoryBytes > 0 {
			extra = FormatBytes(u.MemoryBytes)
		} else if u.CPUTimeSec > 0 {
			extra = fmt.Sprintf("%.1fs", u.CPUTimeSec)
		}
		row := fmt.Sprintf("%-12s %2d/%-2d %6.1f %8s",
			Truncate(u.User, 12), u.ActiveThreads, u.TotalThreads, u.QPS, extra)
		lines = append(lines, Truncate(row, w))
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderSlowContent(w, maxRows int) string {
	slow := m.dbSnap.SlowQueries
	if len(slow) == 0 {
		return lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render("No slow queries recorded.")
	}
	hdrStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("111"))
	qW := max(8, w-22)
	hdr := fmt.Sprintf("%6s %7s %-*s", "Count", "AvgMs", qW, "Digest")
	lines := []string{hdrStyle.Render(Truncate(hdr, w))}

	start := min(m.slowScroll, max(0, len(slow)-1))
	for i := start; i < len(slow) && len(lines) < maxRows; i++ {
		sq := slow[i]
		row := fmt.Sprintf("%6s %7.1f %-*s", FormatShort(sq.Count), sq.AvgLatencyMs, qW, Truncate(sq.Digest, qW))
		lines = append(lines, Truncate(row, w))
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderLogsContent(w, maxRows int) string {
	logs := m.dbSnap.ErrorLogs
	if len(logs) == 0 {
		msg := "Log unavailable (check file permissions or logging config)"
		if m.dbSnap.ErrorSource != "" && m.dbSnap.ErrorSource != "unavailable" {
			msg = m.dbSnap.ErrorSource
		} else if m.dbSnap.Server.Flavor == "MySQL" || m.dbSnap.Server.Flavor == "MariaDB" || m.dbSnap.Server.Flavor == "Percona" {
			msg = "Error log unavailable (check permissions or performance_schema.error_log)"
		} else if m.dbSnap.Server.Flavor == "SQLite" {
			msg = "SQLite has no server error log"
		}
		return lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render(Truncate(msg, w))
	}
	end := max(1, len(logs)-min(m.logsScroll, max(0, len(logs)-1)))
	start := max(0, end-maxRows)
	var lines []string
	for i := start; i < end; i++ {
		e := logs[i]
		line := e.Message
		if e.Timestamp != "" {
			line = e.Timestamp[11:] + " " + e.Message
		}
		st := lipgloss.NewStyle()
		if strings.EqualFold(e.Priority, "Error") {
			st = st.Foreground(lipgloss.Color("203"))
		} else if strings.EqualFold(e.Priority, "Warning") {
			st = st.Foreground(lipgloss.Color("214"))
		}
		lines = append(lines, st.Render(Truncate(line, w)))
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderFooter() string {
	if m.inMode != inputNone {
		prompt := ""
		switch m.inMode {
		case inputFilterUser:
			prompt = "Filter user: "
		case inputFilterDB:
			prompt = "Filter db: "
		case inputFilterHost:
			prompt = "Filter host: "
		case inputSetDelay:
			prompt = "Delay (sec): "
		case inputConfirmKill:
			prompt = fmt.Sprintf("Kill thread %d? (y/N): ", m.killTarget)
		case inputConfirmUpdate:
			prompt = fmt.Sprintf("Update dbtop to v%s? (y/N): ", m.availUpdate.Version)
		}
		return lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("229")).Render(prompt + m.inBuf + "█")
	}

	right := "?:Help  m:Mouse  p:Pause  z:Zoom  q:Quit"
	if m.width < 80 {
		right = "?:Help  p:Pause  q:Quit"
	}

	left := "Tip: Drag horizontal borders to resize • '=' reset"
	leftStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	if m.width < 80 {
		left = "Tab or 2x-tap: Switch Window"
		leftStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("248"))
	}
	if m.lastErr != "" {
		left = "DB Error: " + m.lastErr
		leftStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	} else if m.status != "" {
		left = m.status
		leftStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("86"))
	}

	rightLen := len([]rune(right))
	maxLeft := m.width - rightLen - 2
	if maxLeft < 4 {
		return lipgloss.NewStyle().Foreground(lipgloss.Color("250")).Render(Truncate(right, m.width))
	}
	left = Truncate(left, maxLeft)
	gap := m.width - len([]rune(left)) - rightLen
	rightStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("250"))
	return leftStyle.Render(left) + strings.Repeat(" ", gap) + rightStyle.Render(right)
}

func (m Model) renderModal() string {
	boxW := max(30, m.width-4)
	boxH := max(10, m.height-3)
	contentH := boxH - 4

	var lines []string
	if m.modal == modalHelp {
		lines = []string{
			fmt.Sprintf("%s v%s (released %s)", config.AppName, config.AppVersion, config.AppReleaseDate),
			config.AppRepo,
			"A modern, responsive multi-database monitoring TUI for Linux.",
			"",
			"Layout, Mouse & Navigation",
			"  Click / Tab / 1-6   Focus a window (or switch tabs on mobile)",
			"  [ / ] or ← / →      Switch database engine tab (when multiple running)",
			"  Drag Borders        Drag top/bottom borders up or down to resize windows",
			"  Mouse Wheel         Scroll inside whichever window you hover over",
			"  ↑/↓ or j/k, PgUp/Dn Scroll inside the currently focused window",
			"  z / =               Zoom focused window full-screen / Reset layout sizes",
			"  m                   Toggle mouse capture (for free text selection, or hold Shift+Drag)",
			"  y                   Copy selected thread's SQL query to clipboard (OSC 52)",
			"",
			"Inspecting & Managing Queries",
			"  f                   View full SQL query and details for selected thread",
			"  e                   Run EXPLAIN on the selected thread's query",
			"  L                   Show blocked sessions & lock tree",
			"  K / x               Kill the selected thread (asks for confirmation)",
			"  I                   Show InnoDB engine status (SHOW ENGINE INNODB STATUS)",
			"  V                   Browse server variables (SHOW GLOBAL VARIABLES)",
			"  c                   View command summary counters (Com_*)",
			"  r                   Reset status counters (FLUSH STATUS)",
			"",
			"Filtering, Sorting & Refresh",
			"  u / d / h           Filter threads by user, database, or host",
			"  F                   Clear all active thread filters",
			"  i                   Toggle hiding idle (Sleep) threads",
			"  o / O               Cycle sort column / Reverse sort order",
			"  s / p               Change refresh interval / Pause live updates",
			"  U                   Self-update dbtop when a new release is available",
			"  q / Ctrl+C          Quit dbtop",
		}
	} else {
		lines = m.modalLines
	}

	wrapped := wrapLines(lines, max(10, boxW-4))
	start := min(m.modalScroll, max(0, len(wrapped)-1))
	end := min(len(wrapped), start+contentH)
	body := wrapped[start:end]

	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("86")).
		Width(boxW - 2).
		Height(boxH - 2).
		Padding(0, 1).
		Render(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86")).Render(m.modalTitle) + "\n\n" + strings.Join(body, "\n"))

	hint := lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render("Esc/q: close • ↑/↓/PgUp/PgDn: scroll • m: toggle mouse (select text)")
	return box + "\n" + hint
}

// --- Helpers ---

func (m Model) box(title string, id panelID, w, h int, content string) string {
	borderColor := lipgloss.Color("240")
	titleColor := lipgloss.Color("248")
	if m.activePanel == id {
		borderColor = lipgloss.Color("86")
		titleColor = lipgloss.Color("86")
	}

	innerW := max(4, w-2)
	innerH := max(2, h-2)
	bodyH := max(1, innerH-1)

	// Normalize content to exact bodyH lines so horizontal neighbor boxes always align
	rawLines := strings.Split(content, "\n")
	if len(rawLines) > bodyH {
		rawLines = rawLines[:bodyH]
	}
	for len(rawLines) < bodyH {
		rawLines = append(rawLines, "")
	}

	hdr := lipgloss.NewStyle().Bold(true).Foreground(titleColor).Render("# " + Truncate(title, innerW-3) + " ")
	style := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		Width(innerW).
		Height(innerH).
		MaxHeight(h).
		Padding(0, 1)

	return style.Render(hdr + "\n" + strings.Join(rawLines, "\n"))
}

func (m Model) threadsTitle() string {
	var filters []string
	if m.userFilter != "" {
		filters = append(filters, "u="+m.userFilter)
	}
	if m.dbFilter != "" {
		filters = append(filters, "d="+m.dbFilter)
	}
	if m.hostFilter != "" {
		filters = append(filters, "h="+m.hostFilter)
	}
	if m.hideIdle {
		filters = append(filters, "no-idle")
	}
	fStr := ""
	if len(filters) > 0 {
		fStr = " [" + strings.Join(filters, ",") + "]"
	}
	lockStr := ""
	if len(m.dbSnap.LockWaits) > 0 {
		lockStr = fmt.Sprintf(" [%d LOCKED - L:Locks]", len(m.dbSnap.LockWaits))
	}
	return fmt.Sprintf("Active Threads (%d) sort:%s%s%s", len(m.filteredThreads()), m.sortBy, fStr, lockStr)
}

func (m Model) filteredThreads() []engine.Thread {
	out := make([]engine.Thread, 0, len(m.dbSnap.Threads))
	for _, t := range m.dbSnap.Threads {
		if m.hideIdle && (strings.EqualFold(t.Command, "Sleep") || strings.EqualFold(t.Command, "Daemon")) {
			continue
		}
		if m.userFilter != "" && !strings.Contains(strings.ToLower(t.User), strings.ToLower(m.userFilter)) {
			continue
		}
		if m.dbFilter != "" && !strings.Contains(strings.ToLower(t.DB), strings.ToLower(m.dbFilter)) {
			continue
		}
		if m.hostFilter != "" && !strings.Contains(strings.ToLower(t.Host), strings.ToLower(m.hostFilter)) {
			continue
		}
		out = append(out, t)
	}

	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		var less bool
		switch m.sortBy {
		case "user":
			less = a.User < b.User
		case "db":
			less = a.DB < b.DB
		case "host":
			less = a.Host < b.Host
		case "id":
			less = a.ID < b.ID
		case "state":
			less = a.State < b.State
		case "cmd":
			less = a.Command < b.Command
		default: // time
			less = a.TimeSec < b.TimeSec
		}
		if m.reverse {
			return !less
		}
		return less
	})
	return out
}

func (m Model) toggleMouse() (tea.Model, tea.Cmd) {
	m.mouseEnabled = !m.mouseEnabled
	if m.mouseEnabled {
		m.status = "Mouse capture ON (border drag & wheel scroll)"
		return m, tea.EnableMouseCellMotion
	}
	m.status = "Mouse capture OFF (drag to select text; press 'm' to re-enable)"
	return m, tea.DisableMouse
}

func copyOSC52(text string) {
	b64 := base64.StdEncoding.EncodeToString([]byte(text))
	fmt.Fprintf(os.Stdout, "\x1b]52;c;%s\x07", b64)
}

func wrapLines(lines []string, width int) []string {
	if width <= 0 {
		return lines
	}
	var out []string
	for _, ln := range lines {
		runes := []rune(ln)
		if len(runes) <= width {
			out = append(out, ln)
			continue
		}
		for len(runes) > width {
			// Try breaking at last space or comma within width
			cut := width
			for i := width; i > width/2; i-- {
				if runes[i-1] == ' ' || runes[i-1] == ',' {
					cut = i
					break
				}
			}
			out = append(out, strings.TrimRight(string(runes[:cut]), " "))
			runes = runes[cut:]
			for len(runes) > 0 && runes[0] == ' ' {
				runes = runes[1:]
			}
		}
		if len(runes) > 0 {
			out = append(out, string(runes))
		}
	}
	return out
}

func formatLockTree(snap engine.Snapshot) string {
	if len(snap.LockWaits) == 0 {
		return "No blocked sessions detected.\n\n(Supported on PostgreSQL via pg_blocking_pids(), and MySQL/MariaDB/Percona via data_lock_waits / INNODB_LOCK_WAITS.)"
	}

	type blockerGroup struct {
		id    uint64
		user  string
		state string
		time  int64
		query string
		waits []engine.LockWait
	}
	groups := make(map[uint64]*blockerGroup)
	var order []uint64
	for _, lw := range snap.LockWaits {
		g, ok := groups[lw.BlockerID]
		if !ok {
			g = &blockerGroup{
				id:    lw.BlockerID,
				user:  lw.BlockerUser,
				state: lw.BlockerState,
				time:  lw.BlockerTime,
				query: lw.BlockerQuery,
			}
			groups[lw.BlockerID] = g
			order = append(order, lw.BlockerID)
		}
		g.waits = append(g.waits, lw)
	}
	sort.Slice(order, func(i, j int) bool {
		return len(groups[order[i]].waits) > len(groups[order[j]].waits)
	})

	var sb strings.Builder
	for _, bid := range order {
		g := groups[bid]
		q := g.query
		if q == "" {
			q = "(no active query / idle in transaction)"
		}
		sb.WriteString(fmt.Sprintf("BLOCKER #%d  user=%s  state=%s  time=%ds  (blocking %d)\n",
			g.id, g.user, g.state, g.time, len(g.waits)))
		sb.WriteString(fmt.Sprintf("  Query: %s\n", q))
		for _, w := range g.waits {
			detail := ""
			if w.LockDetail != "" {
				detail = " [" + w.LockDetail + "]"
			}
			sb.WriteString(fmt.Sprintf("  └─ BLOCKED #%d  user=%s  db=%s  wait=%ds%s\n",
				w.BlockedID, w.BlockedUser, w.BlockedDB, w.WaitSec, detail))
			if w.BlockedQuery != "" {
				sb.WriteString(fmt.Sprintf("     Query: %s\n", w.BlockedQuery))
			}
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

func appendHist(hist []float64, v float64) []float64 {
	hist = append(hist, v)
	if len(hist) > maxHistory {
		hist = hist[len(hist)-maxHistory:]
	}
	return hist
}

func formatExplain(res engine.ExplainResult, maxWidth int) string {
	var sb strings.Builder
	sb.WriteString("Query: " + res.Query + "\n\n")
	if len(res.Columns) == 0 {
		return sb.String() + "(no rows)"
	}

	widths := make([]int, len(res.Columns))
	for i, c := range res.Columns {
		widths[i] = len([]rune(c))
	}
	for _, row := range res.Rows {
		for i, v := range row {
			if l := len([]rune(v)); l > widths[i] {
				widths[i] = l
			}
		}
	}

	totalW := 0
	for _, w := range widths {
		totalW += w + 2
	}

	if totalW <= maxWidth {
		for i, c := range res.Columns {
			sb.WriteString(PadRight(c, widths[i]) + "  ")
		}
		sb.WriteString("\n" + strings.Repeat("─", min(maxWidth, totalW)) + "\n")
		for _, row := range res.Rows {
			for i, v := range row {
				sb.WriteString(PadRight(v, widths[i]) + "  ")
			}
			sb.WriteString("\n")
		}
		return sb.String()
	}

	// Vertical \G format when horizontal columns exceed terminal width (prevents any clamping)
	colW := 0
	for _, c := range res.Columns {
		if l := len([]rune(c)); l > colW {
			colW = l
		}
	}
	for rIdx, row := range res.Rows {
		sb.WriteString(fmt.Sprintf("── Row %d ──────────────────────────────────────────\n", rIdx+1))
		for i, c := range res.Columns {
			val := ""
			if i < len(row) {
				val = row[i]
			}
			sb.WriteString(fmt.Sprintf("%*s: %s\n", colW, c, val))
		}
		if rIdx < len(res.Rows)-1 {
			sb.WriteString("\n")
		}
	}
	return sb.String()
}
