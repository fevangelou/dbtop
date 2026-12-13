package oracle

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/fevangelou/dbtop/internal/config"
	"github.com/fevangelou/dbtop/internal/discovery"
	"github.com/fevangelou/dbtop/internal/engine"
	go_ora "github.com/sijms/go-ora/v2"
)

// Driver implements engine.Engine for Oracle Database.
type Driver struct {
	db       *sql.DB
	cfg      config.Config
	version  string
	hostname string

	prevTime  time.Time
	prevCalls uint64
	hasPrev   bool
}

// Connect opens an Oracle Database connection using pure-Go go-ora/v2.
func Connect(ctx context.Context, cfg config.Config) (*Driver, error) {
	user := cfg.User
	if user == "" || user == "root" {
		user = "system"
	}
	service := cfg.Database
	if service == "" || service == "mysql" {
		service = "ORCL"
	}
	port := cfg.Port
	if port == 0 || port == 3306 {
		port = 1521
	}
	host := cfg.Host
	if host == "" {
		host = "127.0.0.1"
	}

	dsn := go_ora.BuildUrl(host, port, service, user, cfg.Password, map[string]string{
		"CONNECTION TIMEOUT": "5",
	})
	db, err := sql.Open("oracle", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(5 * time.Minute)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}

	d := &Driver{db: db, cfg: cfg}
	_ = d.db.QueryRowContext(ctx, `SELECT host_name, version FROM v$instance`).Scan(&d.hostname, &d.version)
	if d.version == "" {
		d.version = "Oracle"
	}
	return d, nil
}

func (d *Driver) Name() string {
	return "Oracle DB"
}

func (d *Driver) ServerPIDs() []int {
	return discovery.FindProcessPIDs([]string{"ora_pmon_*", "tnslsnr", "oracle*"})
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
			Flavor:   "Oracle",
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
	snap.UserSource = "v$session"

	if slow, err := d.readSlowQueries(ctx); err == nil {
		snap.SlowQueries = slow
	}
	logs, src := d.readErrorLogs(ctx)
	snap.ErrorLogs = logs
	snap.ErrorSource = src
	return snap, nil
}

func (d *Driver) readServerInfo(ctx context.Context, info *engine.ServerInfo, now time.Time) error {
	var uptimeSec float64
	err := d.db.QueryRowContext(ctx, `SELECT ROUND((SYSDATE - startup_time) * 86400) FROM v$instance`).Scan(&uptimeSec)
	if err != nil {
		return err
	}
	if uptimeSec > 0 {
		info.Uptime = time.Duration(int64(uptimeSec)) * time.Second
	}

	var calls uint64
	_ = d.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(value), 0) FROM v$sysstat WHERE name = 'execute count'`).Scan(&calls)
	info.Questions = calls
	if d.hasPrev {
		dt := now.Sub(d.prevTime).Seconds()
		if dt > 0 && calls >= d.prevCalls {
			info.QPS = float64(calls-d.prevCalls) / dt
		}
	}
	if info.Uptime.Seconds() > 0 {
		info.AvgQPS = float64(calls) / info.Uptime.Seconds()
	}
	d.prevCalls = calls
	d.prevTime = now
	d.hasPrev = true

	var hitPct float64
	_ = d.db.QueryRowContext(ctx, `
		SELECT COALESCE(
			(1 - (
				SUM(CASE WHEN name = 'physical reads' THEN value ELSE 0 END) /
				NULLIF(SUM(CASE WHEN name IN ('db block gets', 'consistent gets') THEN value ELSE 0 END), 0)
			)) * 100, 0)
		FROM v$sysstat`).Scan(&hitPct)
	if hitPct >= 0 && hitPct <= 100 {
		info.KeyCacheHitPct = hitPct
	}

	_ = d.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN status = 'ACTIVE' THEN 1 ELSE 0 END), 0)
		FROM v$session
		WHERE type = 'USER'`).Scan(&info.ThreadsConnected, &info.ThreadsRunning)

	return nil
}

func (d *Driver) readActivity(ctx context.Context) ([]engine.Thread, []engine.LockWait, []engine.UserStat, error) {
	rows, err := d.db.QueryContext(ctx, `
		SELECT
			s.sid,
			COALESCE(s.username, ''),
			COALESCE(s.machine, ''),
			COALESCE(SYS_CONTEXT('USERENV', 'CON_NAME'), ''),
			COALESCE(s.status, ''),
			COALESCE(s.last_call_et, 0),
			COALESCE(s.event, s.state, s.status, ''),
			COALESCE(SUBSTR(q.sql_text, 1, 500), ''),
			COALESCE(s.blocking_session, 0)
		FROM v$session s
		LEFT JOIN v$sql q ON s.sql_id = q.sql_id AND s.sql_child_number = q.child_number
		WHERE s.type = 'USER'`)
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
		if err := rows.Scan(
			&t.ID, &t.User, &t.Host, &t.DB, &t.Command,
			&t.TimeSec, &t.State, &t.Query, &blockerID,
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
			ua = &engine.UserStat{User: uName, Source: "v$session"}
			userAgg[uName] = ua
		}
		ua.TotalThreads++
		if strings.EqualFold(t.Command, "ACTIVE") {
			ua.ActiveThreads++
		}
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
		SELECT * FROM (
			SELECT
				COALESCE(parsing_schema_name, ''),
				SUBSTR(sql_text, 1, 200),
				executions,
				CASE WHEN executions > 0 THEN elapsed_time / executions / 1000 ELSE 0 END,
				elapsed_time / 1000,
				buffer_gets
			FROM v$sql
			WHERE executions > 0
			ORDER BY elapsed_time DESC
		) WHERE ROWNUM <= 20`)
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
	rows, err := d.db.QueryContext(ctx, `
		SELECT * FROM (
			SELECT
				TO_CHAR(originating_timestamp, 'YYYY-MM-DD HH24:MI:SS'),
				SUBSTR(message_text, 1, 200)
			FROM v$diag_alert_ext
			ORDER BY originating_timestamp DESC
		) WHERE ROWNUM <= 30`)
	if err != nil {
		return nil, "unavailable"
	}
	defer rows.Close()

	var out []engine.ErrorLogEntry
	for rows.Next() {
		var ts, msg string
		if err := rows.Scan(&ts, &msg); err == nil {
			out = append(out, engine.ErrorLogEntry{
				Timestamp: ts,
				Message:   strings.TrimSpace(msg),
			})
		}
	}
	// Reverse to chronological order
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, "v$diag_alert_ext"
}

func (d *Driver) Explain(ctx context.Context, threadID uint64) (engine.ExplainResult, error) {
	var sqlID string
	var childNum int
	var sqlText string
	err := d.db.QueryRowContext(ctx, `
		SELECT COALESCE(s.sql_id, ''), COALESCE(s.sql_child_number, 0), COALESCE(SUBSTR(q.sql_text, 1, 1000), '')
		FROM v$session s
		LEFT JOIN v$sql q ON s.sql_id = q.sql_id AND s.sql_child_number = q.child_number
		WHERE s.sid = :1`, threadID).Scan(&sqlID, &childNum, &sqlText)
	if err != nil || sqlID == "" {
		return engine.ExplainResult{}, fmt.Errorf("session %d has no active SQL_ID", threadID)
	}

	rows, err := d.db.QueryContext(ctx, `SELECT plan_table_output FROM TABLE(DBMS_XPLAN.DISPLAY_CURSOR(:1, :2))`, sqlID, childNum)
	if err != nil {
		return engine.ExplainResult{}, err
	}
	defer rows.Close()

	var planRows [][]string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err == nil {
			planRows = append(planRows, []string{line})
		}
	}
	return engine.ExplainResult{
		Query:   sqlText,
		Columns: []string{"DBMS_XPLAN"},
		Rows:    planRows,
	}, nil
}

func (d *Driver) KillThread(ctx context.Context, threadID uint64) error {
	var serial uint64
	if err := d.db.QueryRowContext(ctx, `SELECT serial# FROM v$session WHERE sid = :1`, threadID).Scan(&serial); err != nil {
		return err
	}
	_, err := d.db.ExecContext(ctx, fmt.Sprintf("ALTER SYSTEM KILL SESSION '%d,%d' IMMEDIATE", threadID, serial))
	return err
}

func (d *Driver) KillUser(ctx context.Context, user string) (int, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT sid, serial# FROM v$session WHERE username = :1 AND type = 'USER'`, user)
	if err != nil {
		return 0, err
	}
	type pair struct{ sid, serial uint64 }
	var targets []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.sid, &p.serial); err == nil {
			targets = append(targets, p)
		}
	}
	_ = rows.Close()
	killed := 0
	for _, p := range targets {
		if _, err := d.db.ExecContext(ctx, fmt.Sprintf("ALTER SYSTEM KILL SESSION '%d,%d' IMMEDIATE", p.sid, p.serial)); err == nil {
			killed++
		}
	}
	return killed, nil
}

func (d *Driver) InnoDBStatus(ctx context.Context) (string, error) {
	return "", fmt.Errorf("InnoDB status is not applicable for Oracle DB")
}

func (d *Driver) Variables(ctx context.Context) ([]engine.KV, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT name, COALESCE(value, '') FROM v$parameter ORDER BY name`)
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
	return fmt.Errorf("FlushStatus is not applicable for Oracle DB")
}

func (d *Driver) ForceReplication(ctx context.Context) error {
	return fmt.Errorf("ForceReplication is not applicable for Oracle DB")
}
