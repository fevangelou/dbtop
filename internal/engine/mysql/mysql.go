package mysql

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/fevangelou/dbtop/internal/config"
	"github.com/fevangelou/dbtop/internal/discovery"
	"github.com/fevangelou/dbtop/internal/engine"
	mysqldrv "github.com/go-sql-driver/mysql"
)

// Driver implements engine.Engine for MySQL 5.x/8.x/9.x and MariaDB 10.3+/11.x.
type Driver struct {
	db             *sql.DB
	cfg            config.Config
	flavor         string
	version        string
	hostname       string
	hasPerfSchema  bool
	hasUserStat    bool
	hasPerfErrLog  bool
	logErrorPath   string
	pidFile        string
	cachedPID      int
	isMariaDB      bool
	isMySQL8Plus   bool

	prevTime       time.Time
	prevQuestions  uint64
	prevBytesIn    uint64
	prevBytesOut   uint64
	prevUserStmts  map[string]uint64
	prevCmdCounts  map[string]uint64
	hasPrev        bool
}

// Connect opens a MySQL/MariaDB connection using config and verifies it with Ping.
func Connect(ctx context.Context, cfg config.Config) (*Driver, error) {
	mc := mysqldrv.NewConfig()
	mc.User = cfg.User
	if cfg.HasPassword {
		mc.Passwd = cfg.Password
	}
	mc.DBName = cfg.Database
	mc.Timeout = 5 * time.Second
	mc.ReadTimeout = 5 * time.Second
	mc.WriteTimeout = 5 * time.Second
	mc.AllowNativePasswords = true

	if cfg.Socket != "" {
		mc.Net = "unix"
		mc.Addr = cfg.Socket
	} else if cfg.Host == "localhost" || cfg.Host == "" {
		// Mirror mytop v2.1: if localhost and a standard socket exists, prefer unix socket
		sock := findDefaultSocket()
		if sock != "" {
			mc.Net = "unix"
			mc.Addr = sock
		} else {
			mc.Net = "tcp"
			mc.Addr = fmt.Sprintf("127.0.0.1:%d", cfg.Port)
		}
	} else {
		mc.Net = "tcp"
		port := cfg.Port
		if port == 0 {
			port = 3306
		}
		mc.Addr = fmt.Sprintf("%s:%d", cfg.Host, port)
	}

	db, err := sql.Open("mysql", mc.FormatDSN())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(2)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}

	d := &Driver{
		db:            db,
		cfg:           cfg,
		prevUserStmts: make(map[string]uint64),
		prevCmdCounts: make(map[string]uint64),
	}
	d.detectCapabilities(ctx)
	return d, nil
}

func findDefaultSocket() string {
	candidates := []string{
		"/var/run/mysqld/mysqld.sock",
		"/run/mysqld/mysqld.sock",
		"/var/lib/mysql/mysql.sock",
		"/tmp/mysql.sock",
		"/run/mariadb/mariadb.sock",
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && (info.Mode()&os.ModeSocket != 0) {
			return c
		}
	}
	return ""
}

func (d *Driver) detectCapabilities(ctx context.Context) {
	var ver, verComment, host string
	_ = d.db.QueryRowContext(ctx, "SELECT VERSION(), @@version_comment, @@hostname").Scan(&ver, &verComment, &host)
	d.hostname = host
	lowerVer := strings.ToLower(ver)
	lowerComment := strings.ToLower(verComment)
	if strings.Contains(lowerVer, "mariadb") {
		d.isMariaDB = true
		d.flavor = "MariaDB"
		// Strip redundant -MariaDB suffix like mytop v2.1
		d.version = strings.Split(ver, "-")[0]
	} else if strings.Contains(lowerVer, "percona") || strings.Contains(lowerComment, "percona") {
		d.flavor = "Percona"
		d.version = strings.Split(ver, "-")[0]
		if strings.HasPrefix(d.version, "8.") || strings.HasPrefix(d.version, "9.") {
			d.isMySQL8Plus = true
		}
	} else {
		d.flavor = "MySQL"
		d.version = strings.Split(ver, "-")[0]
		if strings.HasPrefix(d.version, "8.") || strings.HasPrefix(d.version, "9.") {
			d.isMySQL8Plus = true
		}
	}

	var perfSchema, userStat, logErr, pidFile string
	_ = d.db.QueryRowContext(ctx, "SELECT @@performance_schema").Scan(&perfSchema)
	d.hasPerfSchema = perfSchema == "1" || strings.EqualFold(perfSchema, "ON")

	_ = d.db.QueryRowContext(ctx, "SELECT @@userstat").Scan(&userStat)
	d.hasUserStat = userStat == "1" || strings.EqualFold(userStat, "ON")

	_ = d.db.QueryRowContext(ctx, "SELECT @@log_error").Scan(&logErr)
	d.logErrorPath = logErr

	_ = d.db.QueryRowContext(ctx, "SELECT @@pid_file").Scan(&pidFile)
	d.pidFile = pidFile

	if d.hasPerfSchema {
		var cnt int
		err := d.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='performance_schema' AND table_name='error_log'").Scan(&cnt)
		if err == nil && cnt > 0 {
			d.hasPerfErrLog = true
		}
	}
}

func (d *Driver) Name() string {
	if d.flavor != "" {
		return d.flavor
	}
	return "MySQL"
}

func (d *Driver) ServerPIDs() []int {
	if pid := d.serverPID(); pid > 0 {
		return []int{pid}
	}
	return nil
}

func (d *Driver) serverPID() int {
	if d.cachedPID > 0 {
		if _, err := os.Stat(fmt.Sprintf("/proc/%d", d.cachedPID)); err == nil {
			return d.cachedPID
		}
		d.cachedPID = 0
	}
	if d.pidFile != "" {
		if b, err := os.ReadFile(d.pidFile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid > 0 {
				d.cachedPID = pid
				return pid
			}
		}
	}
	d.cachedPID = discovery.FindMySQLPID()
	return d.cachedPID
}

func (d *Driver) Close() error {
	return d.db.Close()
}

func (d *Driver) Sample(ctx context.Context) (engine.Snapshot, error) {
	now := time.Now()
	snap := engine.Snapshot{
		Timestamp: now,
		Server: engine.ServerInfo{
			Flavor:   d.flavor,
			Version:  d.version,
			Hostname: d.hostname,
		},
	}

	status, err := d.readGlobalStatus(ctx)
	if err != nil {
		return snap, err
	}

	uptimeSec := parseUint(status["Uptime"])
	snap.Server.Uptime = time.Duration(uptimeSec) * time.Second
	questions := parseUint(status["Questions"])
	snap.Server.Questions = questions
	snap.Server.SlowQueriesTotal = parseUint(status["Slow_queries"])
	snap.Server.ThreadsConnected = int(parseUint(status["Threads_connected"]))
	snap.Server.ThreadsRunning = int(parseUint(status["Threads_running"]))

	if uptimeSec > 0 {
		snap.Server.AvgQPS = float64(questions) / float64(uptimeSec)
	}

	bytesIn := parseUint(status["Bytes_received"])
	bytesOut := parseUint(status["Bytes_sent"])

	dt := 0.0
	if d.hasPrev {
		dt = now.Sub(d.prevTime).Seconds()
		if dt > 0 {
			if questions >= d.prevQuestions {
				snap.Server.QPS = float64(questions-d.prevQuestions) / dt
			}
			if bytesIn >= d.prevBytesIn {
				snap.Server.BytesInPS = float64(bytesIn-d.prevBytesIn) / dt
			}
			if bytesOut >= d.prevBytesOut {
				snap.Server.BytesOutPS = float64(bytesOut-d.prevBytesOut) / dt
			}
		}
	}

	// Key cache hit ratio
	keyReads := parseUint(status["Key_reads"])
	keyReadReqs := parseUint(status["Key_read_requests"])
	if keyReadReqs > 0 {
		snap.Server.KeyCacheHitPct = (1.0 - float64(keyReads)/float64(keyReadReqs)) * 100.0
	}

	// Query cache (safe for MySQL 8+ where Qcache_* is absent)
	if qcHitsStr, ok := status["Qcache_hits"]; ok {
		snap.Server.HasQueryCache = true
		qcHits := parseUint(qcHitsStr)
		comSelect := parseUint(status["Com_select"])
		if qcHits+comSelect > 0 {
			snap.Server.QCacheHitPct = (float64(qcHits) / float64(qcHits+comSelect)) * 100.0
		}
	}

	// ReadOnly
	var ro string
	_ = d.db.QueryRowContext(ctx, "SELECT @@read_only").Scan(&ro)
	snap.Server.ReadOnly = ro == "1" || strings.EqualFold(ro, "ON")

	// Replication status (best-effort; ignore permission errors)
	d.readReplicaStatus(ctx, &snap.Server)

	// Command summary
	snap.Commands = d.buildCommands(status, dt, questions)

	// Processlist
	threads, err := d.readProcessList(ctx)
	if err != nil {
		return snap, err
	}
	snap.Threads = threads
	snap.LockWaits = d.readLockWaits(ctx, threads)

	// Users (prefer userstat -> performance_schema -> processlist fallback)
	snap.Users, snap.UserSource = d.readUsers(ctx, threads, dt)

	// Slow / heavy queries
	snap.SlowQueries = d.readSlowQueries(ctx, threads)

	// Error log glimpse
	snap.ErrorLogs, snap.ErrorSource = d.readErrorLogs(ctx)

	d.prevTime = now
	d.prevQuestions = questions
	d.prevBytesIn = bytesIn
	d.prevBytesOut = bytesOut
	d.hasPrev = true

	return snap, nil
}

func (d *Driver) readGlobalStatus(ctx context.Context) (map[string]string, error) {
	rows, err := d.db.QueryContext(ctx, "SHOW GLOBAL STATUS")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := make(map[string]string, 256)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err == nil {
			res[k] = v
		}
	}
	return res, rows.Err()
}

func (d *Driver) readProcessList(ctx context.Context) ([]engine.Thread, error) {
	rows, err := d.db.QueryContext(ctx, "SHOW FULL PROCESSLIST")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	var threads []engine.Thread
	raw := make([]sql.NullString, len(cols))
	dest := make([]any, len(cols))
	for i := range raw {
		dest[i] = &raw[i]
	}

	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			continue
		}
		var t engine.Thread
		for i, col := range cols {
			val := raw[i].String
			switch strings.ToLower(col) {
			case "id":
				t.ID, _ = strconv.ParseUint(val, 10, 64)
			case "user":
				t.User = val
			case "host":
				// Strip port suffix for cleaner display
				if idx := strings.LastIndexByte(val, ':'); idx > 0 {
					t.Host = val[:idx]
				} else {
					t.Host = val
				}
			case "db":
				t.DB = val
			case "command":
				t.Command = val
			case "time":
				t.TimeSec, _ = strconv.ParseInt(val, 10, 64)
			case "state":
				t.State = val
			case "info":
				t.Query = sanitizeQuery(val)
			}
		}
		threads = append(threads, t)
	}
	return threads, rows.Err()
}

func (d *Driver) readUsers(ctx context.Context, threads []engine.Thread, dt float64) ([]engine.UserStat, string) {
	// 1. Try MariaDB/Percona USER_STATISTICS if enabled
	if d.hasUserStat {
		rows, err := d.db.QueryContext(ctx, `
			SELECT USER, CONCURRENT_CONNECTIONS, TOTAL_CONNECTIONS,
			       (SELECT_COMMANDS + UPDATE_COMMANDS + OTHER_COMMANDS) AS stmts,
			       CPU_TIME
			FROM information_schema.USER_STATISTICS`)
		if err == nil {
			defer rows.Close()
			var out []engine.UserStat
			for rows.Next() {
				var u engine.UserStat
				var totalConn int
				if err := rows.Scan(&u.User, &u.ActiveThreads, &totalConn, &u.Statements, &u.CPUTimeSec); err == nil {
					u.TotalThreads = totalConn
					u.Source = "userstat"
					if d.hasPrev && dt > 0 {
						if prev, ok := d.prevUserStmts[u.User]; ok && u.Statements >= prev {
							u.QPS = float64(u.Statements-prev) / dt
						}
					}
					d.prevUserStmts[u.User] = u.Statements
					out = append(out, u)
				}
			}
			if len(out) > 0 {
				mergeThreadCounts(out, threads)
				return out, "userstat"
			}
		}
	}

	// 2. Try performance_schema per-user statement + memory summary
	if d.hasPerfSchema {
		rows, err := d.db.QueryContext(ctx, `
			SELECT s.USER,
			       SUM(s.COUNT_STAR) AS stmts,
			       COALESCE(SUM(s.SUM_TIMER_WAIT) / NULLIF(SUM(s.COUNT_STAR), 0) / 1000000000, 0) AS avg_ms,
			       COALESCE((SELECT SUM(m.CURRENT_NUMBER_OF_BYTES_USED)
			                 FROM performance_schema.memory_summary_by_user_by_event_name m
			                 WHERE m.USER = s.USER), 0) AS mem_bytes
			FROM performance_schema.events_statements_summary_by_user_by_event_name s
			WHERE s.USER IS NOT NULL
			GROUP BY s.USER
			ORDER BY stmts DESC
			LIMIT 30`)
		if err == nil {
			defer rows.Close()
			var out []engine.UserStat
			for rows.Next() {
				var u engine.UserStat
				if err := rows.Scan(&u.User, &u.Statements, &u.AvgLatencyMs, &u.MemoryBytes); err == nil {
					u.Source = "perf_schema"
					if d.hasPrev && dt > 0 {
						if prev, ok := d.prevUserStmts[u.User]; ok && u.Statements >= prev {
							u.QPS = float64(u.Statements-prev) / dt
						}
					}
					d.prevUserStmts[u.User] = u.Statements
					out = append(out, u)
				}
			}
			if len(out) > 0 {
				mergeThreadCounts(out, threads)
				return out, "perf_schema"
			}
		}
	}

	// 3. Fallback: aggregate directly from PROCESSLIST
	byUser := make(map[string]*engine.UserStat)
	for _, t := range threads {
		name := t.User
		if name == "" {
			name = "system"
		}
		u, ok := byUser[name]
		if !ok {
			u = &engine.UserStat{User: name, Source: "processlist"}
			byUser[name] = u
		}
		u.TotalThreads++
		if !strings.EqualFold(t.Command, "Sleep") && !strings.EqualFold(t.Command, "Daemon") {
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
	return out, "processlist"
}

func mergeThreadCounts(users []engine.UserStat, threads []engine.Thread) {
	active := make(map[string]int)
	total := make(map[string]int)
	for _, t := range threads {
		total[t.User]++
		if !strings.EqualFold(t.Command, "Sleep") && !strings.EqualFold(t.Command, "Daemon") {
			active[t.User]++
		}
	}
	for i := range users {
		users[i].ActiveThreads = active[users[i].User]
		if users[i].TotalThreads == 0 {
			users[i].TotalThreads = total[users[i].User]
		}
	}
}

func (d *Driver) readSlowQueries(ctx context.Context, threads []engine.Thread) []engine.SlowQuery {
	if d.hasPerfSchema {
		rows, err := d.db.QueryContext(ctx, `
			SELECT COALESCE(SCHEMA_NAME, ''),
			       COALESCE(DIGEST_TEXT, ''),
			       COUNT_STAR,
			       AVG_TIMER_WAIT / 1000000000.0 AS avg_ms,
			       MAX_TIMER_WAIT / 1000000000.0 AS max_ms,
			       SUM_ROWS_EXAMINED,
			       SUM_NO_INDEX_USED
			FROM performance_schema.events_statements_summary_by_digest
			WHERE DIGEST_TEXT IS NOT NULL
			ORDER BY SUM_TIMER_WAIT DESC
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

	// Fallback: live active queries exceeding slow threshold (or >= 1s)
	var out []engine.SlowQuery
	for _, t := range threads {
		if t.Query == "" || strings.EqualFold(t.Command, "Sleep") {
			continue
		}
		if t.TimeSec >= int64(d.cfg.SlowThresh) || t.TimeSec >= 1 {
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
	// 1. MySQL 8.0.22+ performance_schema.error_log (works remotely too)
	if d.hasPerfErrLog {
		rows, err := d.db.QueryContext(ctx, `
			SELECT DATE_FORMAT(LOGGED, '%Y-%m-%d %H:%i:%s'),
			       COALESCE(PRIO, ''),
			       COALESCE(SUBSYSTEM, ''),
			       COALESCE(DATA, '')
			FROM performance_schema.error_log
			ORDER BY LOGGED DESC
			LIMIT 30`)
		if err == nil {
			defer rows.Close()
			var out []engine.ErrorLogEntry
			for rows.Next() {
				var e engine.ErrorLogEntry
				if err := rows.Scan(&e.Timestamp, &e.Priority, &e.Subsystem, &e.Message); err == nil {
					e.Message = sanitizeQuery(e.Message)
					out = append(out, e)
				}
			}
			// Reverse so newest is at bottom
			for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
				out[i], out[j] = out[j], out[i]
			}
			return out, "perf_schema"
		}
	}

	// 2. Local file tail if log_error is set and readable
	if d.logErrorPath != "" && d.logErrorPath != "stderr" {
		lines, err := tailFile(d.logErrorPath, 30)
		if err == nil {
			out := make([]engine.ErrorLogEntry, 0, len(lines))
			for _, ln := range lines {
				out = append(out, engine.ErrorLogEntry{
					Message: sanitizeQuery(ln),
				})
			}
			return out, d.logErrorPath
		}
	}

	return nil, "unavailable"
}

func (d *Driver) readLockWaits(ctx context.Context, threads []engine.Thread) []engine.LockWait {
	type pair struct {
		reqID  uint64
		blkID  uint64
		detail string
	}
	var pairs []pair

	if d.hasPerfSchema && !d.isMariaDB {
		rows, err := d.db.QueryContext(ctx, `
			SELECT r.PROCESSLIST_ID,
			       b.PROCESSLIST_ID,
			       COALESCE(CONCAT(COALESCE(dl.OBJECT_SCHEMA, ''), '.', COALESCE(dl.OBJECT_NAME, ''), ' ', COALESCE(dl.LOCK_MODE, '')), '')
			FROM performance_schema.data_lock_waits w
			JOIN performance_schema.threads r ON r.THREAD_ID = w.REQUESTING_THREAD_ID
			JOIN performance_schema.threads b ON b.THREAD_ID = w.BLOCKING_THREAD_ID
			LEFT JOIN performance_schema.data_locks dl ON dl.ENGINE_LOCK_ID = w.REQUESTING_ENGINE_LOCK_ID
			WHERE r.PROCESSLIST_ID IS NOT NULL AND b.PROCESSLIST_ID IS NOT NULL
			LIMIT 100`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var p pair
				if err := rows.Scan(&p.reqID, &p.blkID, &p.detail); err == nil {
					p.detail = strings.TrimSpace(strings.TrimPrefix(p.detail, "."))
					pairs = append(pairs, p)
				}
			}
		}
	}

	if len(pairs) == 0 {
		rows, err := d.db.QueryContext(ctx, `
			SELECT r.trx_mysql_thread_id,
			       b.trx_mysql_thread_id,
			       'InnoDB lock'
			FROM information_schema.INNODB_LOCK_WAITS w
			JOIN information_schema.INNODB_TRX r ON r.trx_id = w.requesting_trx_id
			JOIN information_schema.INNODB_TRX b ON b.trx_id = w.blocking_trx_id
			LIMIT 100`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var p pair
				if err := rows.Scan(&p.reqID, &p.blkID, &p.detail); err == nil {
					pairs = append(pairs, p)
				}
			}
		}
	}

	if len(pairs) == 0 {
		return nil
	}

	byID := make(map[uint64]*engine.Thread, len(threads))
	for i := range threads {
		byID[threads[i].ID] = &threads[i]
	}

	seenEdge := make(map[string]bool)
	var waits []engine.LockWait
	for _, p := range pairs {
		key := fmt.Sprintf("%d->%d", p.reqID, p.blkID)
		if seenEdge[key] {
			continue
		}
		seenEdge[key] = true

		lw := engine.LockWait{
			BlockedID:  p.reqID,
			BlockerID:  p.blkID,
			LockDetail: p.detail,
		}
		if req, ok := byID[p.reqID]; ok {
			req.BlockedBy = append(req.BlockedBy, p.blkID)
			lw.BlockedUser = req.User
			lw.BlockedDB = req.DB
			lw.WaitSec = req.TimeSec
			lw.BlockedQuery = req.Query
		}
		if blk, ok := byID[p.blkID]; ok {
			blk.BlockingCount++
			lw.BlockerUser = blk.User
			lw.BlockerState = blk.State
			lw.BlockerTime = blk.TimeSec
			lw.BlockerQuery = blk.Query
		}
		waits = append(waits, lw)
	}
	return waits
}

func (d *Driver) readReplicaStatus(ctx context.Context, srv *engine.ServerInfo) {
	query := "SHOW SLAVE STATUS"
	if d.isMySQL8Plus {
		query = "SHOW REPLICA STATUS"
	}
	rows, err := d.db.QueryContext(ctx, query)
	if err != nil && d.isMySQL8Plus {
		// Fallback for older 8.0.x
		rows, err = d.db.QueryContext(ctx, "SHOW SLAVE STATUS")
	}
	if err != nil {
		return
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil || !rows.Next() {
		return
	}
	raw := make([]sql.NullString, len(cols))
	dest := make([]any, len(cols))
	for i := range raw {
		dest[i] = &raw[i]
	}
	if err := rows.Scan(dest...); err != nil {
		return
	}

	srv.HasReplication = true
	var ioRun, sqlRun string
	for i, col := range cols {
		val := raw[i].String
		switch strings.ToLower(col) {
		case "seconds_behind_master", "seconds_behind_source":
			if raw[i].Valid {
				if v, err := strconv.ParseInt(val, 10, 64); err == nil {
					srv.ReplicaLagSec = &v
				}
			}
		case "slave_io_running", "replica_io_running":
			ioRun = val
		case "slave_sql_running", "replica_sql_running":
			sqlRun = val
		case "last_error", "last_sql_error":
			if val != "" && srv.ReplicaError == "" {
				srv.ReplicaError = val
			}
		}
	}
	srv.ReplicaRunning = strings.EqualFold(ioRun, "Yes") && strings.EqualFold(sqlRun, "Yes")
}

func (d *Driver) buildCommands(status map[string]string, dt float64, totalQuestions uint64) []engine.CommandStat {
	var out []engine.CommandStat
	for k, v := range status {
		if !strings.HasPrefix(k, "Com_") {
			continue
		}
		cnt := parseUint(v)
		if cnt == 0 {
			continue
		}
		name := strings.TrimPrefix(k, "Com_")
		var perSec float64
		if d.hasPrev && dt > 0 {
			if prev, ok := d.prevCmdCounts[name]; ok && cnt >= prev {
				perSec = float64(cnt-prev) / dt
			}
		}
		d.prevCmdCounts[name] = cnt
		pct := 0.0
		if totalQuestions > 0 {
			pct = (float64(cnt) / float64(totalQuestions)) * 100.0
		}
		out = append(out, engine.CommandStat{
			Name:   name,
			Count:  cnt,
			PerSec: perSec,
			Pct:    pct,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Count > out[j].Count
	})
	return out
}

func (d *Driver) Explain(ctx context.Context, threadID uint64) (engine.ExplainResult, error) {
	var res engine.ExplainResult
	threads, err := d.readProcessList(ctx)
	if err != nil {
		return res, err
	}
	var target *engine.Thread
	for i := range threads {
		if threads[i].ID == threadID {
			target = &threads[i]
			break
		}
	}
	if target == nil || target.Query == "" {
		return res, fmt.Errorf("thread %d has no active query", threadID)
	}
	res.Query = target.Query
	if target.DB != "" {
		_, _ = d.db.ExecContext(ctx, "USE `"+strings.ReplaceAll(target.DB, "`", "``")+"`")
	}
	rows, err := d.db.QueryContext(ctx, "EXPLAIN "+target.Query)
	if err != nil {
		return res, fmt.Errorf("EXPLAIN failed: %w", err)
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return res, err
	}
	res.Columns = cols
	raw := make([]sql.NullString, len(cols))
	dest := make([]any, len(cols))
	for i := range raw {
		dest[i] = &raw[i]
	}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			continue
		}
		row := make([]string, len(cols))
		for i := range raw {
			if raw[i].Valid {
				row[i] = raw[i].String
			} else {
				row[i] = "NULL"
			}
		}
		res.Rows = append(res.Rows, row)
	}
	return res, rows.Err()
}

func (d *Driver) KillThread(ctx context.Context, threadID uint64) error {
	_, err := d.db.ExecContext(ctx, fmt.Sprintf("KILL %d", threadID))
	return err
}

func (d *Driver) KillUser(ctx context.Context, user string) (int, error) {
	threads, err := d.readProcessList(ctx)
	if err != nil {
		return 0, err
	}
	killed := 0
	for _, t := range threads {
		if t.User == user {
			if err := d.KillThread(ctx, t.ID); err == nil {
				killed++
			}
		}
	}
	return killed, nil
}

func (d *Driver) InnoDBStatus(ctx context.Context) (string, error) {
	rows, err := d.db.QueryContext(ctx, "SHOW ENGINE INNODB STATUS")
	if err != nil {
		return "", err
	}
	defer rows.Close()
	if rows.Next() {
		var typ, name, status string
		if err := rows.Scan(&typ, &name, &status); err != nil {
			return "", err
		}
		return status, nil
	}
	return "", fmt.Errorf("no InnoDB status returned")
}

func (d *Driver) Variables(ctx context.Context) ([]engine.KV, error) {
	rows, err := d.db.QueryContext(ctx, "SHOW GLOBAL VARIABLES")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.KV
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err == nil {
			out = append(out, engine.KV{Key: k, Value: v})
		}
	}
	return out, rows.Err()
}

func (d *Driver) FlushStatus(ctx context.Context) error {
	_, err := d.db.ExecContext(ctx, "FLUSH STATUS")
	return err
}

func (d *Driver) ForceReplication(ctx context.Context) error {
	if d.isMySQL8Plus {
		_, _ = d.db.ExecContext(ctx, "STOP REPLICA")
		_, _ = d.db.ExecContext(ctx, "SET GLOBAL sql_replica_skip_counter = 1")
		_, err := d.db.ExecContext(ctx, "START REPLICA")
		return err
	}
	_, _ = d.db.ExecContext(ctx, "STOP SLAVE")
	_, _ = d.db.ExecContext(ctx, "SET GLOBAL sql_slave_skip_counter = 1")
	_, err := d.db.ExecContext(ctx, "START SLAVE")
	return err
}

func parseUint(s string) uint64 {
	v, _ := strconv.ParseUint(s, 10, 64)
	return v
}

// sanitizeQuery strips non-printing control bytes (like mytop v2.1's s/[[:cntrl:]]//g)
// and collapses whitespace so terminal escape sequences cannot hijack the TUI.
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

func tailFile(path string, maxLines int) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	// Read last 32KB for fast tailing without scanning huge logs
	info, err := f.Stat()
	if err == nil && info.Size() > 32*1024 {
		_, _ = f.Seek(info.Size()-32*1024, 0)
	}
	scanner := bufio.NewScanner(f)
	var lines []string
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines, scanner.Err()
}
