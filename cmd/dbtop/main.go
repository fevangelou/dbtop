package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/term"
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
	"github.com/fevangelou/dbtop/internal/tui"
)

func main() {
	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		os.Exit(2)
	}

	if cfg.ShowVersion {
		fmt.Printf("%s v%s (%s)\n%s\n", config.AppName, config.AppVersion, config.AppReleaseDate, config.AppRepo)
		return
	}

	if cfg.PromptPass {
		fmt.Fprint(os.Stderr, "Password: ")
		pwBytes, err := term.ReadPassword(os.Stdin.Fd())
		fmt.Fprintln(os.Stderr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to read password: %v\n", err)
			os.Exit(1)
		}
		cfg.Password = string(pwBytes)
		cfg.HasPassword = true
	}

	// Build engine list: auto-discover local DBs, or use explicit engine flag
	var detected []discovery.DetectedEngine
	if cfg.Engine == config.EngineAuto {
		detected = discovery.DetectLocalEngines()
		if len(detected) == 0 {
			detected = []discovery.DetectedEngine{{
				Kind:        config.EngineMySQL,
				DisplayName: "MySQL",
				Host:        cfg.Host,
				Port:        cfg.Port,
				Socket:      cfg.Socket,
				Supported:   true,
			}}
		}
	} else {
		name := strings.ToUpper(string(cfg.Engine))
		switch cfg.Engine {
		case config.EngineMySQL:
			name = "MySQL"
		case config.EnginePostgres:
			name = "PostgreSQL"
		case config.EngineRedis:
			name = "Redis"
		case config.EngineSQLite:
			name = "SQLite"
		case config.EngineMSSQL:
			name = "SQL Server"
		case config.EngineOracle:
			name = "Oracle DB"
		case config.EngineClickHouse:
			name = "ClickHouse"
		}
		detected = []discovery.DetectedEngine{{
			Kind:        cfg.Engine,
			DisplayName: name,
			Host:        cfg.Host,
			Port:        cfg.Port,
			Socket:      cfg.Socket,
			Supported:   true,
		}}
	}

	if cfg.BatchMode {
		for _, d := range detected {
			if d.Supported {
				cfg.SelectDetected(d.Kind, d.Socket, d.Host, d.Port)
				if d.Kind == config.EngineSQLite && d.Socket != "" {
					cfg.Database = d.Socket
				}
				break
			}
		}
		runBatchMode(cfg)
		return
	}

	m := tui.NewTabbedModel(detected, cfg)
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	finalModel, err := p.Run()
	if fm, ok := finalModel.(tui.Model); ok {
		fm.CloseAll()
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "TUI error: %v\n", err)
		os.Exit(1)
	}
}

func runBatchMode(cfg config.Config) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	var eng engine.Engine
	var err error
	switch cfg.Engine {
	case config.EngineMySQL:
		eng, err = mysql.Connect(ctx, cfg)
	case config.EnginePostgres:
		eng, err = postgres.Connect(ctx, cfg)
	case config.EngineRedis:
		eng, err = redis.Connect(ctx, cfg)
	case config.EngineSQLite:
		eng, err = sqlite.Open(ctx, cfg.Database)
	case config.EngineMSSQL:
		eng, err = mssql.Connect(ctx, cfg)
	case config.EngineOracle:
		eng, err = oracle.Connect(ctx, cfg)
	case config.EngineClickHouse:
		eng, err = clickhouse.Connect(ctx, cfg)
	default:
		cancel()
		fmt.Fprintf(os.Stderr, "Unknown engine %q (supported: mysql, postgres, redis, sqlite, mssql, oracle, clickhouse).\n", cfg.Engine)
		os.Exit(1)
	}
	cancel()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Connection error: %v\n", err)
		os.Exit(1)
	}
	defer eng.Close()

	runBatch(eng, cfg)
}

func runBatch(eng engine.Engine, cfg config.Config) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	col := sysmon.NewCollector()
	_ = col.SamplePIDs(eng.ServerPIDs())
	snap, err := eng.Sample(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Sample error: %v\n", err)
		os.Exit(1)
	}
	sysSnap := col.SamplePIDs(eng.ServerPIDs())

	srv := snap.Server
	fmt.Printf("%s %s (%s) | Up: %s | AvgQPS: %.1f | Thr: %d/%d | SysLoad: %.2f %.2f %.2f\n",
		srv.Flavor, srv.Version, srv.Hostname, tui.FormatDuration(srv.Uptime),
		srv.AvgQPS, srv.ThreadsRunning, srv.ThreadsConnected,
		sysSnap.System.Load1, sysSnap.System.Load5, sysSnap.System.Load15)
	if sysSnap.Process.Available {
		fmt.Printf("DB PID %d: RSS %s (%.1f%% of %s) | Threads: %d\n",
			sysSnap.Process.PID, tui.FormatBytes(sysSnap.Process.RSSBytes),
			sysSnap.Process.MemPercent, tui.FormatBytes(sysSnap.System.MemTotal),
			sysSnap.Process.Threads)
	}
	fmt.Println(strings.Repeat("-", 80))
	fmt.Printf("%-8s %-12s %-15s %-12s %-8s %6s %-14s %s\n",
		"Id", "User", "Host", "DB", "Cmd", "Time", "State", "Query")
	for _, t := range snap.Threads {
		if cfg.HideIdle && (strings.EqualFold(t.Command, "Sleep") || strings.EqualFold(t.Command, "Daemon")) {
			continue
		}
		fmt.Printf("%-8d %-12s %-15s %-12s %-8s %5ds %-14s %s\n",
			t.ID, tui.Truncate(t.User, 12), tui.Truncate(t.Host, 15),
			tui.Truncate(t.DB, 12), tui.Truncate(t.Command, 8), t.TimeSec,
			tui.Truncate(t.State, 14), tui.Truncate(t.Query, 60))
	}

	if len(snap.LockWaits) > 0 {
		fmt.Println("\nBlocked Sessions / Lock Waits:")
		fmt.Println(strings.Repeat("-", 80))
		for _, lw := range snap.LockWaits {
			fmt.Printf("Blocked #%d (%s, %ds) <- Blocker #%d (%s, %s, %ds): %s\n",
				lw.BlockedID, lw.BlockedUser, lw.WaitSec,
				lw.BlockerID, lw.BlockerUser, lw.BlockerState, lw.BlockerTime, lw.BlockerQuery)
		}
	}

	if len(snap.SlowQueries) > 0 {
		fmt.Println("\nSlow / Heavy Queries:")
		fmt.Println(strings.Repeat("-", 80))
		fmt.Printf("%-8s %9s %9s %10s  %s\n", "Count", "AvgMs", "MaxMs", "RowsExam", "Digest")
		for _, sq := range snap.SlowQueries {
			fmt.Printf("%-8s %9.1f %9.1f %10s  %s\n",
				tui.FormatShort(sq.Count), sq.AvgLatencyMs, sq.MaxLatencyMs,
				tui.FormatShort(sq.RowsExamined), sq.Digest)
		}
	}
}
