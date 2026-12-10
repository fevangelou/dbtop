package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fevangelou/dbtop/internal/engine"
	_ "modernc.org/sqlite"
)

// Driver implements engine.Engine as a read-only SQLite file & /proc lock inspector.
type Driver struct {
	db       *sql.DB
	path     string
	version  string
	hostname string
	prevSize int64
	prevTime time.Time
	hasPrev  bool
}

// Open opens an SQLite database file in read-only mode.
func Open(ctx context.Context, dbPath string) (*Driver, error) {
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(absPath); err != nil {
		return nil, fmt.Errorf("cannot access SQLite file %s: %w", absPath, err)
	}

	dsn := fmt.Sprintf("file:%s?mode=ro&_pragma=busy_timeout(1000)", absPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)

	var ver string
	if err := db.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&ver); err != nil {
		_ = db.Close()
		return nil, err
	}

	h, _ := os.Hostname()
	return &Driver{
		db:       db,
		path:     absPath,
		version:  ver,
		hostname: h,
	}, nil
}

func (d *Driver) Name() string { return "SQLite" }

func (d *Driver) ServerPIDs() []int {
	holders := findOpenHolders(d.path)
	seen := make(map[int]bool)
	var pids []int
	for _, h := range holders {
		if !seen[h.PID] {
			seen[h.PID] = true
			pids = append(pids, h.PID)
		}
	}
	return pids
}

func (d *Driver) Close() error { return d.db.Close() }

func (d *Driver) Sample(ctx context.Context) (engine.Snapshot, error) {
	now := time.Now()
	snap := engine.Snapshot{
		Timestamp: now,
		Server: engine.ServerInfo{
			Flavor:   "SQLite",
			Version:  d.version,
			Hostname: filepath.Base(d.path),
			ReadOnly: true,
		},
	}

	var dbSize, walSize int64
	if info, err := os.Stat(d.path); err == nil {
		dbSize = info.Size()
		snap.Server.Uptime = time.Since(info.ModTime())
	}
	if info, err := os.Stat(d.path + "-wal"); err == nil {
		walSize = info.Size()
	}
	totalSize := dbSize + walSize
	if d.hasPrev {
		dt := now.Sub(d.prevTime).Seconds()
		if dt > 0 && totalSize != d.prevSize {
			diff := float64(totalSize - d.prevSize)
			if diff > 0 {
				snap.Server.BytesOutPS = diff / dt
			} else {
				snap.Server.BytesInPS = (-diff) / dt
			}
		}
	}
	d.prevSize = totalSize
	d.prevTime = now
	d.hasPrev = true

	// Holders from /proc/*/fd
	holders := findOpenHolders(d.path)
	snap.Server.ThreadsConnected = len(holders)
	snap.Server.ThreadsRunning = len(holders)
	for _, h := range holders {
		snap.Threads = append(snap.Threads, engine.Thread{
			ID:      uint64(h.PID),
			User:    h.User,
			Host:    "local",
			DB:      filepath.Base(h.File),
			Command: h.Comm,
			State:   "OPEN",
			Query:   h.Cmdline,
		})
	}

	// Users panel: summarize file sizes & PRAGMAs
	var journalMode string
	var pageCount, pageSize, freePages uint64
	_ = d.db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journalMode)
	_ = d.db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pageCount)
	_ = d.db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize)
	_ = d.db.QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&freePages)

	snap.Users = []engine.UserStat{
		{User: "db_file", ActiveThreads: len(holders), TotalThreads: 1, MemoryBytes: uint64(dbSize), Source: "stat"},
		{User: "wal_file", TotalThreads: 1, MemoryBytes: uint64(walSize), Source: "stat"},
		{User: journalMode, TotalThreads: int(freePages), MemoryBytes: pageCount * pageSize, Source: "pragma"},
	}

	// Tables overview in Slow / Heavy Queries panel
	rows, err := d.db.QueryContext(ctx, "SELECT type, name FROM sqlite_master WHERE type IN ('table','index') ORDER BY type DESC, name LIMIT 30")
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var typ, name string
			if err := rows.Scan(&typ, &name); err == nil {
				var rowCnt uint64
				if typ == "table" && !strings.HasPrefix(name, "sqlite_") {
					_ = d.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM "`+strings.ReplaceAll(name, `"`, `""`)+`"`).Scan(&rowCnt)
				}
				snap.SlowQueries = append(snap.SlowQueries, engine.SlowQuery{
					Schema: typ,
					Digest: fmt.Sprintf("[%s] %s", typ, name),
					Count:  rowCnt,
				})
				snap.Commands = append(snap.Commands, engine.CommandStat{
					Name:  typ + ":" + name,
					Count: rowCnt,
				})
			}
		}
	}

	snap.ErrorSource = "unavailable"
	return snap, nil
}

func (d *Driver) Explain(ctx context.Context, threadID uint64) (engine.ExplainResult, error) {
	return engine.ExplainResult{}, fmt.Errorf("EXPLAIN by PID is not applicable to SQLite")
}

func (d *Driver) KillThread(ctx context.Context, threadID uint64) error {
	return fmt.Errorf("cannot kill OS PID %d from SQLite read-only inspector", threadID)
}

func (d *Driver) KillUser(ctx context.Context, user string) (int, error) {
	return 0, fmt.Errorf("not applicable to SQLite")
}

func (d *Driver) InnoDBStatus(ctx context.Context) (string, error) {
	pragmas := []string{"journal_mode", "synchronous", "cache_size", "page_size", "page_count", "freelist_count", "wal_autocheckpoint", "locking_mode"}
	var sb strings.Builder
	sb.WriteString("SQLite File: " + d.path + "\n\n")
	for _, p := range pragmas {
		var val string
		if err := d.db.QueryRowContext(ctx, "PRAGMA "+p).Scan(&val); err == nil {
			sb.WriteString(fmt.Sprintf("%-22s = %s\n", p, val))
		}
	}
	return sb.String(), nil
}

func (d *Driver) Variables(ctx context.Context) ([]engine.KV, error) {
	rows, err := d.db.QueryContext(ctx, "PRAGMA pragma_list")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err == nil {
			names = append(names, name)
		}
	}
	var out []engine.KV
	for _, name := range names {
		var val string
		if err := d.db.QueryRowContext(ctx, "PRAGMA "+name).Scan(&val); err == nil {
			out = append(out, engine.KV{Key: name, Value: val})
		}
	}
	return out, nil
}

func (d *Driver) FlushStatus(ctx context.Context) error {
	return fmt.Errorf("not applicable to SQLite")
}

func (d *Driver) ForceReplication(ctx context.Context) error {
	return fmt.Errorf("not applicable to SQLite")
}

type procHolder struct {
	PID     int
	Comm    string
	User    string
	File    string
	Cmdline string
}

func findOpenHolders(dbPath string) []procHolder {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	targets := map[string]bool{
		dbPath:          true,
		dbPath + "-wal": true,
		dbPath + "-shm": true,
	}

	var out []procHolder
	selfPID := os.Getpid()
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 || pid == selfPID {
			continue
		}
		fdDir := filepath.Join("/proc", e.Name(), "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			link, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err != nil {
				continue
			}
			if targets[link] {
				commB, _ := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
				cmdB, _ := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
				cmdline := strings.TrimSpace(strings.ReplaceAll(string(cmdB), "\x00", " "))
				out = append(out, procHolder{
					PID:     pid,
					Comm:    strings.TrimSpace(string(commB)),
					User:    procOwner(filepath.Join("/proc", e.Name())),
					File:    link,
					Cmdline: cmdline,
				})
				break
			}
		}
	}
	return out
}

func procOwner(procPath string) string {
	info, err := os.Stat(procPath)
	if err != nil {
		return ""
	}
	type sysStat interface{ Uid() uint32 }
	// Fallback using os/user if available via /proc/<pid>/status Uid
	b, err := os.ReadFile(filepath.Join(procPath, "status"))
	if err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "Uid:") {
				fields := strings.Fields(line)
				if len(fields) >= 2 {
					if u, err := user.LookupId(fields[1]); err == nil {
						return u.Username
					}
					return fields[1]
				}
			}
		}
	}
	_ = info
	return ""
}
