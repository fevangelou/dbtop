package postgres

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/fevangelou/dbtop/internal/config"
	"github.com/fevangelou/dbtop/internal/discovery"
	"github.com/fevangelou/dbtop/internal/engine"
	_ "github.com/jackc/pgx/v5/stdlib"
	"golang.org/x/sys/unix"
	"os/user"
)

// Driver implements engine.Engine for PostgreSQL.
type Driver struct {
	db              *sql.DB
	cfg             config.Config
	version         string
	hostname        string
	hasPgStatStmts  bool
	prevTime        time.Time
	prevTxTotal     uint64
	hasPrev         bool
}

// Connect opens a PostgreSQL connection using pgx/stdlib.
func Connect(ctx context.Context, cfg config.Config) (*Driver, error) {
	pgUser := cfg.User
	if pgUser == "root" || pgUser == "" {
		pgUser = "postgres"
	}
	dbName := cfg.Database
	if dbName == "mysql" || dbName == "" {
		dbName = "postgres"
	}
	port := cfg.Port
	if port == 0 || port == 3306 {
		port = 5432
	}

	host := cfg.Host
	if cfg.Socket != "" {
		host = filepath.Dir(cfg.Socket)
	} else if host == "" || host == "localhost" {
		if _, err := os.Stat("/var/run/postgresql/.s.PGSQL.5432"); err == nil {
			host = "/var/run/postgresql"
		} else {
			host = "127.0.0.1"
		}
	}

	u := &url.URL{
		Scheme: "postgres",
		Host:   fmt.Sprintf("%s:%d", host, port),
		Path:   "/" + dbName,
	}
	if strings.HasPrefix(host, "/") {
		q := url.Values{}
		q.Set("host", host)
		u.Host = ""
		u.RawQuery = q.Encode()
	}
	if cfg.HasPassword {
		u.User = url.UserPassword(pgUser, cfg.Password)
	} else {
		u.User = url.User(pgUser)
	}

	db, err := sql.Open("pgx", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(2)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()

		// If running as root over Unix socket and peer auth failed, temporarily switch euid
		// to the target OS user (e.g. "postgres") to establish the socket connection, then restore root.
		if strings.Contains(err.Error(), "Peer authentication failed") && os.Geteuid() == 0 && strings.HasPrefix(host, "/") {
			if targetOSUser, uErr := user.Lookup(pgUser); uErr == nil {
				if uid, pErr := strconv.Atoi(targetOSUser.Uid); pErr == nil && uid > 0 {
					if rErr := unix.Setresuid(-1, uid, 0); rErr == nil {
						db2, oErr := sql.Open("pgx", u.String())
						if oErr == nil {
							db2.SetMaxOpenConns(1)
							db2.SetMaxIdleConns(1)
							db2.SetConnMaxLifetime(0)
							pingErr := db2.PingContext(ctx)
							_ = unix.Setresuid(-1, 0, 0)
							if pingErr == nil {
								d := &Driver{db: db2, cfg: cfg}
								d.detectCapabilities(ctx)
								return d, nil
							}
							_ = db2.Close()
						} else {
							_ = unix.Setresuid(-1, 0, 0)
						}
					}
				}
			}
		}

		// Fallback to TCP 127.0.0.1 if Unix socket failed and user didn't force -S
		if strings.HasPrefix(host, "/") && cfg.Socket == "" {
			tcpURL := &url.URL{
				Scheme: "postgres",
				Host:   fmt.Sprintf("127.0.0.1:%d", port),
				Path:   "/" + dbName,
				User:   u.User,
			}
			if db3, oErr := sql.Open("pgx", tcpURL.String()); oErr == nil {
				db3.SetMaxOpenConns(2)
				db3.SetMaxIdleConns(2)
				if pErr := db3.PingContext(ctx); pErr == nil {
					d := &Driver{db: db3, cfg: cfg}
					d.detectCapabilities(ctx)
					return d, nil
				}
				_ = db3.Close()
			}
		}

		return nil, err
	}

	d := &Driver{db: db, cfg: cfg}
	d.detectCapabilities(ctx)
	return d, nil
}

func (d *Driver) detectCapabilities(ctx context.Context) {
	_ = d.db.QueryRowContext(ctx, "SHOW server_version").Scan(&d.version)
	d.version = strings.Fields(d.version)[0]
	if h, err := os.Hostname(); err == nil {
		d.hostname = h
	}
	var exists bool
	_ = d.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_stat_statements')").Scan(&exists)
	d.hasPgStatStmts = exists
}

func (d *Driver) Name() string { return "PostgreSQL" }

func (d *Driver) ServerPIDs() []int {
	return discovery.FindProcessPIDs([]string{"postgres", "postmaster"})
}

func (d *Driver) Close() error { return d.db.Close() }

func (d *Driver) Sample(ctx context.Context) (engine.Snapshot, error) {
	now := time.Now()
	snap := engine.Snapshot{
		Timestamp: now,
		Server: engine.ServerInfo{
			Flavor:   "PostgreSQL",
			Version:  d.version,
			Hostname: d.hostname,
		},
	}

	var uptimeSec int64
	_ = d.db.QueryRowContext(ctx, "SELECT COALESCE(EXTRACT(EPOCH FROM (now() - pg_postmaster_start_time()))::bigint, 0)").Scan(&uptimeSec)
	snap.Server.Uptime = time.Duration(uptimeSec) * time.Second

	var txTotal, blksHit, blksRead uint64
	var backends int
	_ = d.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(xact_commit + xact_rollback), 0),
		       COALESCE(SUM(blks_hit), 0),
		       COALESCE(SUM(blks_read), 0),
		       COALESCE(SUM(numbackends), 0)
		FROM pg_stat_database`).Scan(&txTotal, &blksHit, &blksRead, &backends)

	snap.Server.Questions = txTotal
	snap.Server.ThreadsConnected = backends
	if uptimeSec > 0 {
		snap.Server.AvgQPS = float64(txTotal) / float64(uptimeSec)
	}
	if blksHit+blksRead > 0 {
		snap.Server.KeyCacheHitPct = (float64(blksHit) / float64(blksHit+blksRead)) * 100.0
	}
	if d.hasPrev {
		dt := now.Sub(d.prevTime).Seconds()
		if dt > 0 && txTotal >= d.prevTxTotal {
			snap.Server.QPS = float64(txTotal-d.prevTxTotal) / dt
		}
	}

	var inRecovery bool
	_ = d.db.QueryRowContext(ctx, "SELECT pg_is_in_recovery()").Scan(&inRecovery)
	snap.Server.ReadOnly = inRecovery
	if inRecovery {
		snap.Server.HasReplication = true
		snap.Server.ReplicaRunning = true
		var lag sql.NullInt64
		_ = d.db.QueryRowContext(ctx, "SELECT EXTRACT(EPOCH FROM (now() - pg_last_xact_replay_timestamp()))::bigint").Scan(&lag)
		if lag.Valid {
			v := lag.Int64
			snap.Server.ReplicaLagSec = &v
		}
	}

	threads, waitDetails, err := d.readActivity(ctx, &snap.Server)
	if err != nil {
		return snap, err
	}
	snap.Threads = threads
	snap.LockWaits = buildLockWaits(threads, waitDetails)
	snap.Users, snap.UserSource = aggregateUsers(threads), "pg_stat_activity"
	snap.SlowQueries = d.readSlowQueries(ctx, threads)
	snap.ErrorLogs, snap.ErrorSource = d.readErrorLogs(ctx)
	snap.Commands = buildStateSummary(threads)

	d.prevTime = now
	d.prevTxTotal = txTotal
	d.hasPrev = true
	return snap, nil
}

func (d *Driver) readActivity(ctx context.Context, srv *engine.ServerInfo) ([]engine.Thread, map[uint64]string, error) {
	rows, err := d.db.QueryContext(ctx, `
		SELECT pid,
		       COALESCE(usename, ''),
		       COALESCE(client_addr::text, 'local'),
		       COALESCE(datname, ''),
		       COALESCE(backend_type, ''),
		       COALESCE(EXTRACT(EPOCH FROM (now() - COALESCE(query_start, state_change)))::bigint, 0),
		       COALESCE(state, ''),
		       COALESCE(query, ''),
		       COALESCE(wait_event_type, ''),
		       COALESCE(wait_event, ''),
		       COALESCE(array_to_string(pg_blocking_pids(pid), ','), '')
		FROM pg_stat_activity
		WHERE pid <> pg_backend_pid()
		ORDER BY query_start ASC NULLS LAST`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var out []engine.Thread
	waitDetails := make(map[uint64]string)
	active := 0
	for rows.Next() {
		var t engine.Thread
		var backendType, waitType, waitEvent, blockingCSV string
		if err := rows.Scan(&t.ID, &t.User, &t.Host, &t.DB, &backendType, &t.TimeSec, &t.State, &t.Query, &waitType, &waitEvent, &blockingCSV); err != nil {
			continue
		}
		if t.TimeSec < 0 {
			t.TimeSec = 0
		}
		if t.State == "idle" {
			t.Command = "Sleep"
		} else if t.State == "active" {
			t.Command = "Query"
			active++
		} else if backendType != "" && backendType != "client backend" {
			t.Command = "Daemon"
		} else {
			t.Command = t.State
		}
		t.Query = sanitizeQuery(t.Query)
		if blockingCSV != "" {
			for _, part := range strings.Split(blockingCSV, ",") {
				if pid, err := strconv.ParseUint(strings.TrimSpace(part), 10, 64); err == nil && pid > 0 {
					t.BlockedBy = append(t.BlockedBy, pid)
				}
			}
			if waitType != "" || waitEvent != "" {
				waitDetails[t.ID] = strings.Trim(waitType+":"+waitEvent, ":")
			}
		}
		out = append(out, t)
	}
	srv.ThreadsRunning = active
	return out, waitDetails, rows.Err()
}

func buildLockWaits(threads []engine.Thread, waitDetails map[uint64]string) []engine.LockWait {
	byID := make(map[uint64]*engine.Thread, len(threads))
	for i := range threads {
		byID[threads[i].ID] = &threads[i]
	}

	var waits []engine.LockWait
	for i := range threads {
		blocked := &threads[i]
		for _, blockerID := range blocked.BlockedBy {
			lw := engine.LockWait{
				BlockedID:    blocked.ID,
				BlockedUser:  blocked.User,
				BlockedDB:    blocked.DB,
				WaitSec:      blocked.TimeSec,
				BlockedQuery: blocked.Query,
				BlockerID:    blockerID,
				LockDetail:   waitDetails[blocked.ID],
			}
			if blocker, ok := byID[blockerID]; ok {
				blocker.BlockingCount++
				lw.BlockerUser = blocker.User
				lw.BlockerState = blocker.State
				lw.BlockerTime = blocker.TimeSec
				lw.BlockerQuery = blocker.Query
			}
			waits = append(waits, lw)
		}
	}
	return waits
}

func aggregateUsers(threads []engine.Thread) []engine.UserStat {
	byUser := make(map[string]*engine.UserStat)
	for _, t := range threads {
		name := t.User
		if name == "" {
			name = "system"
		}
		u, ok := byUser[name]
		if !ok {
			u = &engine.UserStat{User: name, Source: "pg_stat_activity"}
			byUser[name] = u
		}
		u.TotalThreads++
		if t.Command == "Query" {
			u.ActiveThreads++
		}
	}
	out := make([]engine.UserStat, 0, len(byUser))
	for _, u := range byUser {
		out = append(out, *u)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ActiveThreads != out[j].ActiveThreads {
			return out[i].ActiveThreads > out[j].ActiveThreads
		}
		return out[i].TotalThreads > out[j].TotalThreads
	})
	return out
}

func (d *Driver) readSlowQueries(ctx context.Context, threads []engine.Thread) []engine.SlowQuery {
	if d.hasPgStatStmts {
		rows, err := d.db.QueryContext(ctx, `
			SELECT '', query, calls, mean_exec_time, max_exec_time, rows, 0
			FROM pg_stat_statements
			ORDER BY total_exec_time DESC
			LIMIT 25`)
		if err == nil {
			defer rows.Close()
			var out []engine.SlowQuery
			for rows.Next() {
				var sq engine.SlowQuery
				if err := rows.Scan(&sq.Schema, &sq.Digest, &sq.Count, &sq.AvgLatencyMs, &sq.MaxLatencyMs, &sq.RowsExamined, &sq.FullScans); err == nil {
					sq.Digest = sanitizeQuery(sq.Digest)
					out = append(out, sq)
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}

	var out []engine.SlowQuery
	for _, t := range threads {
		if t.Command == "Query" && t.Query != "" && t.TimeSec >= 1 {
			out = append(out, engine.SlowQuery{
				Schema:       t.DB,
				Digest:       t.Query,
				Count:        1,
				AvgLatencyMs: float64(t.TimeSec) * 1000.0,
				MaxLatencyMs: float64(t.TimeSec) * 1000.0,
			})
		}
	}
	return out
}

func (d *Driver) readErrorLogs(ctx context.Context) ([]engine.ErrorLogEntry, string) {
	var logFile string
	_ = d.db.QueryRowContext(ctx, "SELECT COALESCE(pg_current_logfile(), '')").Scan(&logFile)
	if logFile != "" && !filepath.IsAbs(logFile) {
		var dataDir string
		_ = d.db.QueryRowContext(ctx, "SHOW data_directory").Scan(&dataDir)
		if dataDir != "" {
			logFile = filepath.Join(dataDir, logFile)
		}
	}

	// Fallback when logging_collector = off (default on Debian/Ubuntu, which logs to /var/log/postgresql/)
	if logFile == "" {
		var logDir string
		_ = d.db.QueryRowContext(ctx, "SHOW log_directory").Scan(&logDir)
		if logDir != "" && !filepath.IsAbs(logDir) {
			var dataDir string
			_ = d.db.QueryRowContext(ctx, "SHOW data_directory").Scan(&dataDir)
			if dataDir != "" {
				logDir = filepath.Join(dataDir, logDir)
			}
		}
		candidates := []string{logDir, "/var/log/postgresql", "/var/log/pgsql"}
		logFile = newestLogFile(candidates)
	}

	if logFile == "" {
		return nil, "unavailable"
	}
	f, err := os.Open(logFile)
	if err != nil {
		return nil, "unavailable"
	}
	defer f.Close()

	if info, err := f.Stat(); err == nil && info.Size() > 32*1024 {
		_, _ = f.Seek(info.Size()-32*1024, 0)
	}
	scanner := bufio.NewScanner(f)
	var lines []engine.ErrorLogEntry
	for scanner.Scan() {
		lines = append(lines, engine.ErrorLogEntry{Message: sanitizeQuery(scanner.Text())})
	}
	if len(lines) > 30 {
		lines = lines[len(lines)-30:]
	}
	return lines, logFile
}

func newestLogFile(dirs []string) string {
	var newest string
	var newestMod time.Time
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			if newest == "" || info.ModTime().After(newestMod) {
				newest = filepath.Join(dir, e.Name())
				newestMod = info.ModTime()
			}
		}
	}
	return newest
}

func buildStateSummary(threads []engine.Thread) []engine.CommandStat {
	counts := make(map[string]uint64)
	for _, t := range threads {
		st := t.State
		if st == "" {
			st = t.Command
		}
		counts[st]++
	}
	var out []engine.CommandStat
	for k, v := range counts {
		pct := 0.0
		if len(threads) > 0 {
			pct = float64(v) / float64(len(threads)) * 100.0
		}
		out = append(out, engine.CommandStat{Name: k, Count: v, Pct: pct})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	return out
}

func (d *Driver) Explain(ctx context.Context, threadID uint64) (engine.ExplainResult, error) {
	var res engine.ExplainResult
	var query string
	err := d.db.QueryRowContext(ctx, "SELECT COALESCE(query, '') FROM pg_stat_activity WHERE pid = $1", threadID).Scan(&query)
	if err != nil || query == "" {
		return res, fmt.Errorf("backend %d has no active query", threadID)
	}
	res.Query = sanitizeQuery(query)
	rows, err := d.db.QueryContext(ctx, "EXPLAIN "+query)
	if err != nil {
		return res, fmt.Errorf("EXPLAIN failed: %w", err)
	}
	defer rows.Close()
	res.Columns = []string{"QUERY PLAN"}
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err == nil {
			res.Rows = append(res.Rows, []string{line})
		}
	}
	return res, rows.Err()
}

func (d *Driver) KillThread(ctx context.Context, threadID uint64) error {
	_, err := d.db.ExecContext(ctx, "SELECT pg_terminate_backend($1)", threadID)
	return err
}

func (d *Driver) KillUser(ctx context.Context, user string) (int, error) {
	var cnt int
	err := d.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM (SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = $1 AND pid <> pg_backend_pid()) s", user).Scan(&cnt)
	return cnt, err
}

func (d *Driver) InnoDBStatus(ctx context.Context) (string, error) {
	return "PostgreSQL does not have InnoDB status.\nUse 'V' for pg_settings or 'c' for backend state summary.", nil
}

func (d *Driver) Variables(ctx context.Context) ([]engine.KV, error) {
	rows, err := d.db.QueryContext(ctx, "SELECT name, setting FROM pg_settings ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.KV
	for rows.Next() {
		var kv engine.KV
		if err := rows.Scan(&kv.Key, &kv.Value); err == nil {
			out = append(out, kv)
		}
	}
	return out, rows.Err()
}

func (d *Driver) FlushStatus(ctx context.Context) error {
	_, err := d.db.ExecContext(ctx, "SELECT pg_stat_reset()")
	return err
}

func (d *Driver) ForceReplication(ctx context.Context) error {
	return fmt.Errorf("not applicable on PostgreSQL")
}

func sanitizeQuery(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := false
	for _, r := range s {
		if unicode.IsControl(r) {
			if r == '\n' || r == '\r' || r == '\t' {
				if !prevSpace {
					b.WriteByte(' ')
					prevSpace = true
				}
			}
			continue
		}
		if r == ' ' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

var _ = strconv.Itoa
