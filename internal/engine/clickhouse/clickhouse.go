package clickhouse

import (
	"context"
	"database/sql"
	"fmt"
	"hash/fnv"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	_ "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/fevangelou/dbtop/internal/config"
	"github.com/fevangelou/dbtop/internal/discovery"
	"github.com/fevangelou/dbtop/internal/engine"
)

// Driver implements engine.Engine for ClickHouse.
type Driver struct {
	db       *sql.DB
	cfg      config.Config
	version  string
	hostname string

	mu         sync.Mutex
	queryIDMap map[uint64]string
	queryMap   map[uint64]string

	prevTime     time.Time
	prevQueries  uint64
	prevBytesIn  uint64
	prevBytesOut uint64
	hasPrev      bool
}

// Connect opens a ClickHouse connection using clickhouse-go/v2.
func Connect(ctx context.Context, cfg config.Config) (*Driver, error) {
	user := cfg.User
	if user == "" || user == "root" {
		user = "default"
	}
	dbName := cfg.Database
	if dbName == "" || dbName == "mysql" {
		dbName = "default"
	}
	port := cfg.Port
	if port == 0 || port == 3306 {
		port = 9000
	}
	host := cfg.Host
	if host == "" {
		host = "127.0.0.1"
	}

	q := url.Values{}
	q.Set("dial_timeout", "5s")

	u := &url.URL{
		Scheme:   "clickhouse",
		Host:     fmt.Sprintf("%s:%d", host, port),
		Path:     "/" + dbName,
		RawQuery: q.Encode(),
	}
	if cfg.HasPassword {
		u.User = url.UserPassword(user, cfg.Password)
	} else {
		u.User = url.User(user)
	}

	db, err := sql.Open("clickhouse", u.String())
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

	d := &Driver{
		db:         db,
		cfg:        cfg,
		queryIDMap: make(map[uint64]string),
		queryMap:   make(map[uint64]string),
	}
	_ = d.db.QueryRowContext(ctx, `SELECT version(), hostName()`).Scan(&d.version, &d.hostname)
	if d.version == "" {
		d.version = "ClickHouse"
	}
	return d, nil
}

func (d *Driver) Name() string {
	return "ClickHouse"
}

func (d *Driver) ServerPIDs() []int {
	return discovery.FindProcessPIDs([]string{"clickhouse-serv*", "clickhouse"})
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
			Flavor:   "ClickHouse",
			Version:  d.version,
			Hostname: d.hostname,
		},
	}

	if err := d.readServerInfo(ctx, &snap.Server, now); err != nil {
		return snap, err
	}
	threads, users, err := d.readActivity(ctx)
	if err != nil {
		return snap, err
	}
	snap.Threads = threads
	snap.Users = users
	snap.UserSource = "system.processes"

	if slow, err := d.readSlowQueries(ctx); err == nil {
		snap.SlowQueries = slow
	}
	logs, src := d.readErrorLogs(ctx)
	snap.ErrorLogs = logs
	snap.ErrorSource = src
	return snap, nil
}

func (d *Driver) readServerInfo(ctx context.Context, info *engine.ServerInfo, now time.Time) error {
	var uptimeSec uint64
	if err := d.db.QueryRowContext(ctx, `SELECT toUInt64(uptime())`).Scan(&uptimeSec); err != nil {
		return err
	}
	info.Uptime = time.Duration(uptimeSec) * time.Second

	var queries, bytesIn, bytesOut, markHits, markMisses uint64
	rows, err := d.db.QueryContext(ctx, `
		SELECT event, toUInt64(value)
		FROM system.events
		WHERE event IN ('Query', 'NetworkReceiveBytes', 'NetworkSendBytes', 'MarkCacheHits', 'MarkCacheMisses')`)
	if err == nil {
		for rows.Next() {
			var ev string
			var val uint64
			if err := rows.Scan(&ev, &val); err == nil {
				switch ev {
				case "Query":
					queries = val
				case "NetworkReceiveBytes":
					bytesIn = val
				case "NetworkSendBytes":
					bytesOut = val
				case "MarkCacheHits":
					markHits = val
				case "MarkCacheMisses":
					markMisses = val
				}
			}
		}
		_ = rows.Close()
	}

	info.Questions = queries
	if d.hasPrev {
		dt := now.Sub(d.prevTime).Seconds()
		if dt > 0 {
			if queries >= d.prevQueries {
				info.QPS = float64(queries-d.prevQueries) / dt
			}
			if bytesIn >= d.prevBytesIn {
				info.BytesInPS = float64(bytesIn-d.prevBytesIn) / dt
			}
			if bytesOut >= d.prevBytesOut {
				info.BytesOutPS = float64(bytesOut-d.prevBytesOut) / dt
			}
		}
	}
	if info.Uptime.Seconds() > 0 {
		info.AvgQPS = float64(queries) / info.Uptime.Seconds()
	}
	if markHits+markMisses > 0 {
		info.KeyCacheHitPct = float64(markHits) / float64(markHits+markMisses) * 100.0
	}
	d.prevQueries = queries
	d.prevBytesIn = bytesIn
	d.prevBytesOut = bytesOut
	d.prevTime = now
	d.hasPrev = true

	mRows, err := d.db.QueryContext(ctx, `
		SELECT metric, toInt64(value)
		FROM system.metrics
		WHERE metric IN ('Query', 'TCPConnection', 'HTTPConnection', 'MySQLConnection', 'PostgreSQLConnection')`)
	if err == nil {
		var connTotal int
		for mRows.Next() {
			var m string
			var v int
			if err := mRows.Scan(&m, &v); err == nil {
				if m == "Query" {
					info.ThreadsRunning = v
				} else {
					connTotal += v
				}
			}
		}
		info.ThreadsConnected = connTotal
		_ = mRows.Close()
	}

	return nil
}

func hashQueryID(qid string) uint64 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(qid))
	id := uint64(h.Sum32())
	if id == 0 {
		return 1
	}
	return id
}

func (d *Driver) readActivity(ctx context.Context) ([]engine.Thread, []engine.UserStat, error) {
	rows, err := d.db.QueryContext(ctx, `
		SELECT
			query_id,
			user,
			toString(address),
			current_database,
			toString(query_kind),
			toInt64(elapsed),
			if(is_cancelled, 'Cancelling', 'Query'),
			query,
			toUInt64(memory_usage)
		FROM system.processes
		ORDER BY elapsed DESC`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var threads []engine.Thread
	newIDMap := make(map[uint64]string)
	newQueryMap := make(map[uint64]string)
	userAgg := make(map[string]*engine.UserStat)

	for rows.Next() {
		var qid string
		var t engine.Thread
		var memBytes uint64
		if err := rows.Scan(
			&qid, &t.User, &t.Host, &t.DB, &t.Command,
			&t.TimeSec, &t.State, &t.Query, &memBytes,
		); err != nil {
			continue
		}
		if t.TimeSec < 0 {
			t.TimeSec = 0
		}
		t.Query = strings.Join(strings.Fields(t.Query), " ")
		t.ID = hashQueryID(qid)
		newIDMap[t.ID] = qid
		newQueryMap[t.ID] = t.Query
		threads = append(threads, t)

		uName := t.User
		if uName == "" {
			uName = "default"
		}
		ua, ok := userAgg[uName]
		if !ok {
			ua = &engine.UserStat{User: uName, Source: "system.processes"}
			userAgg[uName] = ua
		}
		ua.TotalThreads++
		ua.ActiveThreads++
		ua.MemoryBytes += memBytes
	}

	d.mu.Lock()
	d.queryIDMap = newIDMap
	d.queryMap = newQueryMap
	d.mu.Unlock()

	users := make([]engine.UserStat, 0, len(userAgg))
	for _, u := range userAgg {
		users = append(users, *u)
	}
	sort.Slice(users, func(i, j int) bool {
		if users[i].MemoryBytes != users[j].MemoryBytes {
			return users[i].MemoryBytes > users[j].MemoryBytes
		}
		return users[i].ActiveThreads > users[j].ActiveThreads
	})

	return threads, users, nil
}

func (d *Driver) readSlowQueries(ctx context.Context) ([]engine.SlowQuery, error) {
	rows, err := d.db.QueryContext(ctx, `
		SELECT
			current_database,
			any(substring(query, 1, 200)),
			toUInt64(count()),
			avg(query_duration_ms),
			toFloat64(max(query_duration_ms)),
			toUInt64(sum(read_rows))
		FROM system.query_log
		WHERE type = 'QueryFinish' AND event_time >= now() - INTERVAL 1 HOUR
		GROUP BY current_database, normalized_query_hash
		ORDER BY sum(query_duration_ms) DESC
		LIMIT 20`)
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
		SELECT
			formatDateTime(event_time, '%Y-%m-%d %H:%i:%S'),
			toString(level),
			logger_name,
			substring(message, 1, 200)
		FROM system.text_log
		WHERE level IN ('Fatal', 'Critical', 'Error', 'Warning')
		ORDER BY event_time DESC
		LIMIT 30`)
	if err == nil {
		defer rows.Close()
		var out []engine.ErrorLogEntry
		for rows.Next() {
			var e engine.ErrorLogEntry
			if err := rows.Scan(&e.Timestamp, &e.Priority, &e.Subsystem, &e.Message); err == nil {
				out = append(out, e)
			}
		}
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
		if len(out) > 0 {
			return out, "system.text_log"
		}
	}

	for _, path := range []string{
		"/var/log/clickhouse-server/clickhouse-server.err.log",
		"/var/log/clickhouse-server/clickhouse-server.log",
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		if len(lines) > 30 {
			lines = lines[len(lines)-30:]
		}
		var out []engine.ErrorLogEntry
		for _, ln := range lines {
			ln = strings.TrimSpace(ln)
			if ln != "" {
				out = append(out, engine.ErrorLogEntry{Message: ln})
			}
		}
		return out, path
	}
	return nil, "unavailable"
}

func (d *Driver) Explain(ctx context.Context, threadID uint64) (engine.ExplainResult, error) {
	d.mu.Lock()
	query := d.queryMap[threadID]
	d.mu.Unlock()
	if query == "" {
		return engine.ExplainResult{}, fmt.Errorf("no active query found for thread %d", threadID)
	}

	rows, err := d.db.QueryContext(ctx, "EXPLAIN "+query)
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
		Query:   query,
		Columns: []string{"EXPLAIN"},
		Rows:    planRows,
	}, nil
}

func (d *Driver) KillThread(ctx context.Context, threadID uint64) error {
	d.mu.Lock()
	qid := d.queryIDMap[threadID]
	d.mu.Unlock()
	if qid == "" {
		return fmt.Errorf("query ID not found for thread %d", threadID)
	}
	_, err := d.db.ExecContext(ctx, `KILL QUERY WHERE query_id = ?`, qid)
	return err
}

func (d *Driver) KillUser(ctx context.Context, user string) (int, error) {
	_, err := d.db.ExecContext(ctx, `KILL QUERY WHERE user = ?`, user)
	if err != nil {
		return 0, err
	}
	return 1, nil
}

func (d *Driver) InnoDBStatus(ctx context.Context) (string, error) {
	return "", fmt.Errorf("InnoDB status is not applicable for ClickHouse")
}

func (d *Driver) Variables(ctx context.Context) ([]engine.KV, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT name, value FROM system.settings ORDER BY name`)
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
	return fmt.Errorf("FlushStatus is not applicable for ClickHouse")
}

func (d *Driver) ForceReplication(ctx context.Context) error {
	return fmt.Errorf("ForceReplication is not applicable for ClickHouse")
}
