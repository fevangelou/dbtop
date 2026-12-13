package mssql

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/fevangelou/dbtop/internal/config"
	"github.com/fevangelou/dbtop/internal/discovery"
	"github.com/fevangelou/dbtop/internal/engine"
	_ "github.com/microsoft/go-mssqldb"
)

// Driver implements engine.Engine for Microsoft SQL Server.
type Driver struct {
	db       *sql.DB
	cfg      config.Config
	version  string
	hostname string

	prevTime    time.Time
	prevBatches uint64
	hasPrev     bool
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// connURL builds the go-mssqldb connection URL from cfg, filling in the engine's defaults.
func connURL(cfg config.Config) string {
	user := cfg.User
	if user == "" || user == "root" {
		user = "sa"
	}
	dbName := cfg.Database
	if dbName == "" || dbName == "mysql" {
		dbName = "master"
	}
	port := cfg.Port
	if port == 0 || port == 3306 {
		port = 1433
	}
	host := cfg.Host
	if host == "" {
		host = "127.0.0.1"
	}

	q := url.Values{}
	q.Set("database", dbName)
	// Set these explicitly: without "encrypt", the driver only encrypts the login and trusts any certificate.
	if isLoopback(host) {
		q.Set("trustservercertificate", "true")
	} else {
		q.Set("encrypt", "true")
		q.Set("trustservercertificate", strconv.FormatBool(cfg.TrustCert))
	}
	q.Set("connection timeout", "5")

	u := &url.URL{
		Scheme:   "sqlserver",
		Host:     net.JoinHostPort(host, strconv.Itoa(port)),
		RawQuery: q.Encode(),
	}
	if cfg.HasPassword {
		u.User = url.UserPassword(user, cfg.Password)
	} else {
		u.User = url.User(user)
	}
	return u.String()
}

// Connect opens a SQL Server connection using the pure-Go go-mssqldb driver.
func Connect(ctx context.Context, cfg config.Config) (*Driver, error) {
	db, err := sql.Open("sqlserver", connURL(cfg))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(5 * time.Minute)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		if !cfg.TrustCert && strings.Contains(err.Error(), "x509:") {
			return nil, fmt.Errorf("the server's certificate can't be verified; use --trust-cert if you trust this server (%w)", err)
		}
		return nil, err
	}

	d := &Driver{db: db, cfg: cfg}
	_ = d.db.QueryRowContext(ctx, `SELECT @@SERVERNAME, @@VERSION`).Scan(&d.hostname, &d.version)
	d.version = shortenVersion(d.version)
	return d, nil
}

func shortenVersion(v string) string {
	v = strings.TrimSpace(v)
	if idx := strings.Index(v, "\n"); idx > 0 {
		v = strings.TrimSpace(v[:idx])
	}
	v = strings.TrimPrefix(v, "Microsoft SQL Server ")
	if len(v) > 32 {
		return v[:32]
	}
	if v == "" {
		return "MSSQL"
	}
	return v
}

func (d *Driver) Name() string {
	return "SQL Server"
}

func (d *Driver) ServerPIDs() []int {
	return discovery.FindProcessPIDs([]string{"sqlservr"})
}

func (d *Driver) Close() error {
	if d.db != nil {
		return d.db.Close()
	}
	return nil
}

func (d *Driver) Sample(ctx context.Context) (engine.Snapshot, error) {
	now := time.Now()
	snap := engine.Snapshot{
		Timestamp: now,
		Server: engine.ServerInfo{
			Flavor:   "SQL Server",
			Version:  d.version,
			Hostname: d.hostname,
		},
	}

	if err := d.readServerInfo(ctx, &snap.Server, now); err != nil {
		return snap, err
	}
	threads, lockWaits, users, err := d.readActivity(ctx)
	if err != nil {
		return snap, err
	}
	snap.Threads = threads
	snap.LockWaits = lockWaits
	snap.Users = users
	snap.UserSource = "dm_exec_sessions"

	if slow, err := d.readSlowQueries(ctx); err == nil {
		snap.SlowQueries = slow
	}
	logs, src := d.readErrorLogs(ctx)
	snap.ErrorLogs = logs
	snap.ErrorSource = src
	return snap, nil
}

func (d *Driver) readServerInfo(ctx context.Context, info *engine.ServerInfo, now time.Time) error {
	var uptimeSec int64
	err := d.db.QueryRowContext(ctx, `
		SELECT DATEDIFF(SECOND, sqlserver_start_time, GETDATE())
		FROM sys.dm_os_sys_info`).Scan(&uptimeSec)
	if err != nil {
		return err
	}
	if uptimeSec > 0 {
		info.Uptime = time.Duration(uptimeSec) * time.Second
	}

	var batches uint64
	_ = d.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(CAST(cntr_value AS BIGINT)), 0)
		FROM sys.dm_os_performance_counters
		WHERE counter_name = 'Batch Requests/sec'`).Scan(&batches)
	info.Questions = batches
	if d.hasPrev {
		dt := now.Sub(d.prevTime).Seconds()
		if dt > 0 && batches >= d.prevBatches {
			info.QPS = float64(batches-d.prevBatches) / dt
		}
	}
	if info.Uptime.Seconds() > 0 {
		info.AvgQPS = float64(batches) / info.Uptime.Seconds()
	}
	d.prevBatches = batches
	d.prevTime = now
	d.hasPrev = true

	var hitNum, hitBase float64
	_ = d.db.QueryRowContext(ctx, `
		SELECT
			MAX(CASE WHEN counter_name = 'Buffer cache hit ratio' THEN CAST(cntr_value AS FLOAT) END),
			MAX(CASE WHEN counter_name = 'Buffer cache hit ratio base' THEN CAST(cntr_value AS FLOAT) END)
		FROM sys.dm_os_performance_counters
		WHERE object_name LIKE '%Buffer Manager%'`).Scan(&hitNum, &hitBase)
	if hitBase > 0 {
		info.KeyCacheHitPct = (hitNum / hitBase) * 100.0
	}

	_ = d.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN status = 'running' THEN 1 ELSE 0 END), 0)
		FROM sys.dm_exec_sessions
		WHERE is_user_process = 1`).Scan(&info.ThreadsConnected, &info.ThreadsRunning)

	return nil
}

func (d *Driver) readActivity(ctx context.Context) ([]engine.Thread, []engine.LockWait, []engine.UserStat, error) {
	rows, err := d.db.QueryContext(ctx, `
		SELECT
			s.session_id,
			COALESCE(NULLIF(s.login_name, ''), s.original_login_name, ''),
			COALESCE(c.client_net_address, s.host_name, ''),
			COALESCE(DB_NAME(COALESCE(r.database_id, s.database_id)), ''),
			COALESCE(r.command, s.status, ''),
			COALESCE(r.total_elapsed_time / 1000, DATEDIFF(SECOND, s.last_request_start_time, GETDATE()), 0),
			COALESCE(NULLIF(r.wait_type, ''), r.status, s.status, ''),
			COALESCE(t.text, ''),
			COALESCE(r.blocking_session_id, 0),
			CAST(s.memory_usage AS BIGINT) * 8192,
			CAST(s.cpu_time AS FLOAT) / 1000.0
		FROM sys.dm_exec_sessions s
		LEFT JOIN sys.dm_exec_requests r ON s.session_id = r.session_id
		LEFT JOIN sys.dm_exec_connections c ON s.session_id = c.session_id
		OUTER APPLY sys.dm_exec_sql_text(r.sql_handle) t
		WHERE s.is_user_process = 1`)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()

	var threads []engine.Thread
	byID := make(map[uint64]int)
	blockingMap := make(map[uint64]uint64)
	userAgg := make(map[string]*engine.UserStat)

	for rows.Next() {
		var t engine.Thread
		var blockerID uint64
		var memBytes uint64
		var cpuSec float64
		if err := rows.Scan(
			&t.ID, &t.User, &t.Host, &t.DB, &t.Command,
			&t.TimeSec, &t.State, &t.Query, &blockerID,
			&memBytes, &cpuSec,
		); err != nil {
			continue
		}
		if t.TimeSec < 0 {
			t.TimeSec = 0
		}
		t.Query = strings.Join(strings.Fields(t.Query), " ")
		if blockerID > 0 {
			t.BlockedBy = []uint64{blockerID}
			blockingMap[t.ID] = blockerID
		}
		byID[t.ID] = len(threads)
		threads = append(threads, t)

		uName := t.User
		if uName == "" {
			uName = "(system)"
		}
		ua, ok := userAgg[uName]
		if !ok {
			ua = &engine.UserStat{User: uName, Source: "dm_exec_sessions"}
			userAgg[uName] = ua
		}
		ua.TotalThreads++
		if !strings.EqualFold(t.State, "sleeping") && !strings.EqualFold(t.Command, "sleeping") {
			ua.ActiveThreads++
		}
		ua.MemoryBytes += memBytes
		ua.CPUTimeSec += cpuSec
	}

	var waits []engine.LockWait
	for blockedID, blockerID := range blockingMap {
		bIdx, ok := byID[blockedID]
		if !ok {
			continue
		}
		bt := threads[bIdx]
		lw := engine.LockWait{
			BlockedID:    bt.ID,
			BlockedUser:  bt.User,
			BlockedDB:    bt.DB,
			WaitSec:      bt.TimeSec,
			BlockedQuery: bt.Query,
			BlockerID:    blockerID,
			LockDetail:   bt.State,
		}
		if rIdx, ok := byID[blockerID]; ok {
			threads[rIdx].BlockingCount++
			rt := threads[rIdx]
			lw.BlockerUser = rt.User
			lw.BlockerState = rt.State
			lw.BlockerTime = rt.TimeSec
			lw.BlockerQuery = rt.Query
		}
		waits = append(waits, lw)
	}
	sort.Slice(waits, func(i, j int) bool {
		return waits[i].WaitSec > waits[j].WaitSec
	})

	users := make([]engine.UserStat, 0, len(userAgg))
	for _, u := range userAgg {
		users = append(users, *u)
	}
	sort.Slice(users, func(i, j int) bool {
		if users[i].ActiveThreads != users[j].ActiveThreads {
			return users[i].ActiveThreads > users[j].ActiveThreads
		}
		return users[i].TotalThreads > users[j].TotalThreads
	})

	return threads, waits, users, nil
}

func (d *Driver) readSlowQueries(ctx context.Context) ([]engine.SlowQuery, error) {
	rows, err := d.db.QueryContext(ctx, `
		SELECT TOP 20
			COALESCE(DB_NAME(t.dbid), ''),
			LEFT(REPLACE(REPLACE(t.text, CHAR(10), ' '), CHAR(13), ' '), 200),
			qs.execution_count,
			CASE WHEN qs.execution_count > 0 THEN CAST(qs.total_elapsed_time AS FLOAT) / qs.execution_count / 1000.0 ELSE 0 END,
			CAST(qs.max_elapsed_time AS FLOAT) / 1000.0,
			qs.total_logical_reads
		FROM sys.dm_exec_query_stats qs
		CROSS APPLY sys.dm_exec_sql_text(qs.sql_handle) t
		ORDER BY qs.total_elapsed_time DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []engine.SlowQuery
	for rows.Next() {
		var sq engine.SlowQuery
		if err := rows.Scan(&sq.Schema, &sq.Digest, &sq.Count, &sq.AvgLatencyMs, &sq.MaxLatencyMs, &sq.RowsExamined); err == nil {
			out = append(out, sq)
		}
	}
	return out, nil
}

func (d *Driver) readErrorLogs(ctx context.Context) ([]engine.ErrorLogEntry, string) {
	rows, err := d.db.QueryContext(ctx, `EXEC xp_readerrorlog 0, 1`)
	if err == nil {
		defer rows.Close()
		var all []engine.ErrorLogEntry
		for rows.Next() {
			var logDate, procInfo, text string
			if err := rows.Scan(&logDate, &procInfo, &text); err == nil {
				all = append(all, engine.ErrorLogEntry{
					Timestamp: logDate,
					Subsystem: procInfo,
					Message:   strings.TrimSpace(text),
				})
			}
		}
		if len(all) > 30 {
			all = all[len(all)-30:]
		}
		if len(all) > 0 {
			return all, "xp_readerrorlog"
		}
	}

	// Fallback to local Linux SQL Server errorlog file
	data, err := os.ReadFile("/var/opt/mssql/log/errorlog")
	if err != nil {
		return nil, "unavailable"
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) > 30 {
		lines = lines[len(lines)-30:]
	}
	out := make([]engine.ErrorLogEntry, 0, len(lines))
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln != "" {
			out = append(out, engine.ErrorLogEntry{Message: ln})
		}
	}
	return out, "/var/opt/mssql/log/errorlog"
}

func (d *Driver) Explain(ctx context.Context, threadID uint64) (engine.ExplainResult, error) {
	var query, planXML string
	err := d.db.QueryRowContext(ctx, `
		SELECT
			COALESCE(t.text, ''),
			COALESCE(CAST(qp.query_plan AS NVARCHAR(MAX)), '')
		FROM sys.dm_exec_requests r
		OUTER APPLY sys.dm_exec_sql_text(r.sql_handle) t
		OUTER APPLY sys.dm_exec_query_plan(r.plan_handle) qp
		WHERE r.session_id = @p1`, threadID).Scan(&query, &planXML)
	if err != nil {
		return engine.ExplainResult{}, fmt.Errorf("session %d has no active query plan: %w", threadID, err)
	}
	if planXML == "" {
		planXML = "(no cached execution plan available)"
	}
	if len(planXML) > 4000 {
		planXML = planXML[:4000] + "\n... (truncated)"
	}
	var rows [][]string
	for _, line := range strings.Split(planXML, "\n") {
		if strings.TrimSpace(line) != "" {
			rows = append(rows, []string{line})
		}
	}
	return engine.ExplainResult{
		Query:   query,
		Columns: []string{"Showplan XML"},
		Rows:    rows,
	}, nil
}

func (d *Driver) KillThread(ctx context.Context, threadID uint64) error {
	_, err := d.db.ExecContext(ctx, fmt.Sprintf("KILL %d", threadID))
	return err
}

func (d *Driver) KillUser(ctx context.Context, user string) (int, error) {
	rows, err := d.db.QueryContext(ctx, `
		SELECT session_id FROM sys.dm_exec_sessions
		WHERE is_user_process = 1 AND session_id <> @@SPID AND login_name = @p1`, user)
	if err != nil {
		return 0, err
	}
	var ids []uint64
	for rows.Next() {
		var id uint64
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	killed := 0
	for _, id := range ids {
		if err := d.KillThread(ctx, id); err == nil {
			killed++
		}
	}
	return killed, nil
}

func (d *Driver) InnoDBStatus(ctx context.Context) (string, error) {
	return "", fmt.Errorf("InnoDB status is not applicable for SQL Server")
}

func (d *Driver) Variables(ctx context.Context) ([]engine.KV, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT name, CAST(value_in_use AS NVARCHAR(256)) FROM sys.configurations ORDER BY name`)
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
	return out, nil
}

func (d *Driver) FlushStatus(ctx context.Context) error {
	return fmt.Errorf("FlushStatus is not applicable for SQL Server")
}

func (d *Driver) ForceReplication(ctx context.Context) error {
	return fmt.Errorf("ForceReplication is not applicable for SQL Server")
}
