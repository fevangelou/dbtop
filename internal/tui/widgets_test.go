package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/fevangelou/dbtop/internal/config"
	"github.com/fevangelou/dbtop/internal/discovery"
	"github.com/fevangelou/dbtop/internal/engine"
	"github.com/fevangelou/dbtop/internal/sysmon"
)

func TestBrailleLineGraphAndFormatters(t *testing.T) {
	rows := RenderBrailleLineGraph([]float64{1, 5, 10, 2, 8}, 5, 3, "86")
	if len(rows) != 3 {
		t.Fatalf("expected 3 braille graph rows, got %d", len(rows))
	}
	if got := FormatBytes(1536 * 1024); got != "1.5M" {
		t.Errorf("FormatBytes = %q, want 1.5M", got)
	}
	if got := FormatShort(12500); got != "12.5k" {
		t.Errorf("FormatShort = %q, want 12.5k", got)
	}
	if got := FormatDuration(26*time.Hour + 5*time.Minute); got != "1d 02:05" {
		t.Errorf("FormatDuration = %q, want 1d 02:05", got)
	}
}

func TestSysmonSample(t *testing.T) {
	col := sysmon.NewCollector()
	snap := col.Sample(0)
	if snap.System.MemTotal == 0 {
		t.Errorf("expected non-zero MemTotal on Linux")
	}
	if snap.System.NumCPU <= 0 {
		t.Errorf("expected NumCPU > 0")
	}
}

func TestMouseBorderResize(t *testing.T) {
	m := NewModel(nil, config.DefaultConfig())
	m.width = 140
	m.height = 40 // avail = 38; topH=10, botH=9 => midH=19 => botStart=29

	// Press on bottom border of query list (Y = 29)
	next, _ := m.handleMouse(tea.MouseMsg{X: 20, Y: 29, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	m = next.(Model)
	if m.dragging != dragBotBorder {
		t.Fatalf("expected dragBotBorder, got %v", m.dragging)
	}

	// Drag up to Y = 22 => botH should grow to 38 - 22 = 16
	next, _ = m.handleMouse(tea.MouseMsg{X: 20, Y: 22, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft})
	m = next.(Model)
	if m.botH != 16 {
		t.Fatalf("expected botH=16 after dragging up, got %d", m.botH)
	}

	// Release
	next, _ = m.handleMouse(tea.MouseMsg{X: 20, Y: 22, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft})
	m = next.(Model)
	if m.dragging != dragNone {
		t.Fatalf("expected dragNone after release, got %v", m.dragging)
	}
}

func TestPerPanelScrolling(t *testing.T) {
	m := NewModel(nil, config.DefaultConfig())
	m.width = 140
	m.height = 40
	m.dbSnap = engine.Snapshot{
		Users:       make([]engine.UserStat, 10),
		SlowQueries: make([]engine.SlowQuery, 10),
		ErrorLogs:   make([]engine.ErrorLogEntry, 10),
	}

	// Wheel down over DB Users (bottom-left: X=10, Y=32) should scroll usersScroll, NOT selectedRow
	next, _ := m.handleMouse(tea.MouseMsg{X: 10, Y: 32, Button: tea.MouseButtonWheelDown})
	m = next.(Model)
	if m.usersScroll != 1 || m.selectedRow != 0 {
		t.Fatalf("expected usersScroll=1 selectedRow=0, got usersScroll=%d selectedRow=%d", m.usersScroll, m.selectedRow)
	}

	// Focus Slow Queries and press 'j' -> should scroll slowScroll
	m.activePanel = panelSlow
	next, _ = m.handleNormalKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	m = next.(Model)
	if m.slowScroll != 1 || m.selectedRow != 0 {
		t.Fatalf("expected slowScroll=1 selectedRow=0, got slowScroll=%d selectedRow=%d", m.slowScroll, m.selectedRow)
	}

	// Focus Error Log and press 'k' (scroll up into older logs) -> should increment logsScroll
	m.activePanel = panelLogs
	next, _ = m.handleNormalKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	m = next.(Model)
	if m.logsScroll != 1 {
		t.Fatalf("expected logsScroll=1, got %d", m.logsScroll)
	}
}

func TestWrapLines(t *testing.T) {
	wrapped := wrapLines([]string{"SELECT a, b, c, d FROM my_table WHERE x = 1"}, 15)
	if len(wrapped) < 3 {
		t.Fatalf("expected wrapped query to span >=3 lines, got %v", wrapped)
	}
}

func TestMultiTabSwitching(t *testing.T) {
	m := NewTabbedModel([]discovery.DetectedEngine{
		{Kind: config.EngineMySQL, DisplayName: "MySQL", Supported: true},
		{Kind: config.EnginePostgres, DisplayName: "PostgreSQL", Supported: true},
		{Kind: config.EngineRedis, DisplayName: "Redis", Supported: true},
	}, config.DefaultConfig())
	m.SetSize(140, 40)
	if len(m.tabs) != 3 || m.tabBarHeight() != 1 {
		t.Fatalf("expected 3 tabs and tabBarHeight=1, got %d / %d", len(m.tabs), m.tabBarHeight())
	}

	// Switch forward with ']'
	next, _ := m.handleNormalKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{']'}})
	m = next.(Model)
	if m.activeTab != 1 {
		t.Fatalf("expected activeTab=1 after ']', got %d", m.activeTab)
	}

	// Switch backward with '['
	next, _ = m.handleNormalKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'['}})
	m = next.(Model)
	if m.activeTab != 0 {
		t.Fatalf("expected activeTab=0 after '[', got %d", m.activeTab)
	}
}

func TestLockTreeFormatting(t *testing.T) {
	m := NewModel(nil, config.DefaultConfig())
	m.SetSnapshot(engine.Snapshot{
		LockWaits: []engine.LockWait{
			{
				BlockedID: 201, BlockedUser: "app", BlockedDB: "prod", WaitSec: 12,
				BlockedQuery: "UPDATE orders SET status='paid' WHERE id=42",
				BlockerID:    100, BlockerUser: "migration", BlockerState: "idle in transaction", BlockerTime: 95,
				BlockerQuery: "BEGIN",
				LockDetail:   "Lock:relation",
			},
		},
	}, sysmon.Snapshot{}, nil)

	if !strings.Contains(m.threadsTitle(), "1 LOCKED - L:Locks") {
		t.Fatalf("expected lock badge in threadsTitle, got %q", m.threadsTitle())
	}

	next, _ := m.handleNormalKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'L'}})
	m = next.(Model)
	if m.modal != modalText || !strings.Contains(strings.Join(m.modalLines, "\n"), "BLOCKER #100") {
		t.Fatalf("expected Lock Tree modal with BLOCKER #100")
	}
}
