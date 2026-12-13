package tui

import (
	"context"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/fevangelou/dbtop/internal/config"
	"github.com/fevangelou/dbtop/internal/discovery"
	"github.com/fevangelou/dbtop/internal/engine"
	"github.com/fevangelou/dbtop/internal/engine/clickhouse"
	"github.com/fevangelou/dbtop/internal/engine/mssql"
	"github.com/fevangelou/dbtop/internal/engine/mysql"
	"github.com/fevangelou/dbtop/internal/engine/oracle"
	"github.com/fevangelou/dbtop/internal/engine/postgres"
	"github.com/fevangelou/dbtop/internal/engine/redis"
	"github.com/fevangelou/dbtop/internal/engine/sqlite"
	"github.com/fevangelou/dbtop/internal/sysmon"
)

type connectResultMsg struct {
	tabIdx int
	eng    engine.Engine
	err    error
}

// engineTab holds per-database state for lazy-connect and active-tab polling.
type engineTab struct {
	detected   discovery.DetectedEngine
	cfg        config.Config
	eng        engine.Engine
	collector  *sysmon.Collector
	dbSnap     engine.Snapshot
	sysSnap    sysmon.Snapshot
	qpsHist    []float64
	connecting bool
	lastErr    string

	selectedRow int
	usersScroll int
	slowScroll  int
	logsScroll  int
}

// NewTabbedModel creates a multi-engine TUI model that lazy-connects and polls only the active tab.
func NewTabbedModel(detected []discovery.DetectedEngine, baseCfg config.Config) Model {
	if len(detected) == 0 {
		detected = []discovery.DetectedEngine{{
			Kind:        config.EngineMySQL,
			DisplayName: "MySQL",
			Host:        baseCfg.Host,
			Port:        baseCfg.Port,
			Socket:      baseCfg.Socket,
			Supported:   true,
		}}
	}

	tabs := make([]engineTab, 0, len(detected))
	for _, d := range detected {
		if !d.Supported {
			continue
		}
		tabCfg := baseCfg
		tabCfg.SelectDetected(d.Kind, d.Socket, d.Host, d.Port)
		if d.Kind == config.EngineSQLite && d.Socket != "" {
			tabCfg.Database = d.Socket
		}
		tabs = append(tabs, engineTab{
			detected:  d,
			cfg:       tabCfg,
			collector: sysmon.NewCollector(),
		})
	}
	if len(tabs) == 0 {
		tabs = append(tabs, engineTab{
			detected:  discovery.DetectedEngine{Kind: config.EngineMySQL, DisplayName: "MySQL", Supported: true},
			cfg:       baseCfg,
			collector: sysmon.NewCollector(),
		})
	}

	m := newBaseModel(baseCfg)
	m.tabs = tabs
	m.activeTab = 0
	return m
}

// SetActiveTabForPreview sets activeTab directly (for static preview rendering).
func (m *Model) SetActiveTabForPreview(idx int) {
	if idx >= 0 && idx < len(m.tabs) {
		m.activeTab = idx
	}
}

// CloseAll closes all connected database engines cleanly.
func (m Model) CloseAll() {
	for i := range m.tabs {
		if m.tabs[i].eng != nil {
			_ = m.tabs[i].eng.Close()
		}
	}
	if m.eng != nil && len(m.tabs) == 0 {
		_ = m.eng.Close()
	}
}

func connectEngine(ctx context.Context, cfg config.Config) (engine.Engine, error) {
	switch cfg.Engine {
	case config.EngineMySQL:
		return mysql.Connect(ctx, cfg)
	case config.EnginePostgres:
		return postgres.Connect(ctx, cfg)
	case config.EngineRedis:
		return redis.Connect(ctx, cfg)
	case config.EngineSQLite:
		return sqlite.Open(ctx, cfg.Database)
	case config.EngineMSSQL:
		return mssql.Connect(ctx, cfg)
	case config.EngineOracle:
		return oracle.Connect(ctx, cfg)
	case config.EngineClickHouse:
		return clickhouse.Connect(ctx, cfg)
	default:
		return nil, fmt.Errorf("unknown engine %q", cfg.Engine)
	}
}

func (m Model) connectTabCmd(tabIdx int) tea.Cmd {
	if tabIdx < 0 || tabIdx >= len(m.tabs) {
		return nil
	}
	cfg := m.tabs[tabIdx].cfg
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		eng, err := connectEngine(ctx, cfg)
		return connectResultMsg{tabIdx: tabIdx, eng: eng, err: err}
	}
}
