package redis

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/fevangelou/dbtop/internal/config"
	"github.com/fevangelou/dbtop/internal/discovery"
	"github.com/fevangelou/dbtop/internal/engine"
	goredis "github.com/redis/go-redis/v9"
)

// Driver implements engine.Engine for Redis and Valkey.
type Driver struct {
	client   *goredis.Client
	cfg      config.Config
	flavor   string
	version  string
	hostname string
	logfile  string
}

// Connect opens a Redis/Valkey connection and verifies it with PING.
func Connect(ctx context.Context, cfg config.Config) (*Driver, error) {
	opts := &goredis.Options{
		DialTimeout:  5 * time.Second,
		ReadTimeout:  4 * time.Second,
		WriteTimeout: 4 * time.Second,
	}
	if cfg.Socket != "" {
		opts.Network = "unix"
		opts.Addr = cfg.Socket
	} else {
		host := cfg.Host
		if host == "" {
			host = "127.0.0.1"
		}
		port := cfg.Port
		if port == 0 || port == 3306 {
			port = 6379
		}
		opts.Network = "tcp"
		opts.Addr = fmt.Sprintf("%s:%d", host, port)
	}
	if cfg.User != "" && cfg.User != "root" {
		opts.Username = cfg.User
	}
	if cfg.HasPassword {
		opts.Password = cfg.Password
	} else if cfg.Socket != "" || cfg.Host == "" || cfg.Host == "localhost" || cfg.Host == "127.0.0.1" {
		if pw := readLocalRequirePass(); pw != "" {
			opts.Password = pw
		}
	}

	client := goredis.NewClient(opts)
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, err
	}

	d := &Driver{
		client: client,
		cfg:    cfg,
		flavor: "Redis",
	}
	if h, err := os.Hostname(); err == nil {
		d.hostname = h
	}
	if lf, err := client.ConfigGet(ctx, "logfile").Result(); err == nil {
		d.logfile = lf["logfile"]
	}
	if infoStr, err := client.Info(ctx, "server").Result(); err == nil {
		kv := parseInfo(infoStr)
		if v, ok := kv["valkey_version"]; ok && v != "" {
			d.flavor = "Valkey"
			d.version = v
		} else if v, ok := kv["redis_version"]; ok {
			d.version = v
		}
	}
	return d, nil
}

func (d *Driver) Name() string { return d.flavor }

func (d *Driver) ServerPIDs() []int {
	return discovery.FindProcessPIDs([]string{"redis-server", "valkey-server"})
}

func (d *Driver) Close() error { return d.client.Close() }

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

	infoStr, err := d.client.Info(ctx, "all").Result()
	if err != nil {
		return snap, err
	}
	info := parseInfo(infoStr)

	uptimeSec := parseUint(info["uptime_in_seconds"])
	snap.Server.Uptime = time.Duration(uptimeSec) * time.Second
	totalCmds := parseUint(info["total_commands_processed"])
	snap.Server.Questions = totalCmds
	snap.Server.QPS, _ = strconv.ParseFloat(info["instantaneous_ops_per_sec"], 64)
	if uptimeSec > 0 {
		snap.Server.AvgQPS = float64(totalCmds) / float64(uptimeSec)
	}
	snap.Server.ThreadsConnected = int(parseUint(info["connected_clients"]))
	snap.Server.ThreadsRunning = int(parseUint(info["blocked_clients"])) + 1

	hits := parseUint(info["keyspace_hits"])
	misses := parseUint(info["keyspace_misses"])
	if hits+misses > 0 {
		snap.Server.KeyCacheHitPct = (float64(hits) / float64(hits+misses)) * 100.0
	}

	inKbps, _ := strconv.ParseFloat(info["instantaneous_input_kbps"], 64)
	outKbps, _ := strconv.ParseFloat(info["instantaneous_output_kbps"], 64)
	snap.Server.BytesInPS = inKbps * 1024
	snap.Server.BytesOutPS = outKbps * 1024

	if info["role"] == "slave" || info["role"] == "replica" {
		snap.Server.HasReplication = true
		snap.Server.ReadOnly = true
		snap.Server.ReplicaRunning = info["master_link_status"] == "up"
		if lagStr, ok := info["master_last_io_seconds_ago"]; ok {
			if lag, err := strconv.ParseInt(lagStr, 10, 64); err == nil {
				snap.Server.ReplicaLagSec = &lag
			}
		}
	}

	snap.Commands = parseCmdStats(info, totalCmds)

	if clientList, err := d.client.ClientList(ctx).Result(); err == nil {
		snap.Threads = parseClientList(clientList)
		snap.Users, snap.UserSource = aggregateClients(snap.Threads), "CLIENT LIST"
	}

	if slowEntries, err := d.client.SlowLogGet(ctx, 25).Result(); err == nil {
		snap.SlowQueries = make([]engine.SlowQuery, 0, len(slowEntries))
		for _, sl := range slowEntries {
			ms := float64(sl.Duration) / float64(time.Millisecond)
			snap.SlowQueries = append(snap.SlowQueries, engine.SlowQuery{
				Digest:       strings.Join(sl.Args, " "),
				Count:        1,
				AvgLatencyMs: ms,
				MaxLatencyMs: ms,
			})
		}
		snap.Server.SlowQueriesTotal = uint64(len(slowEntries))
	}

	snap.ErrorLogs, snap.ErrorSource = d.readLogs()
	return snap, nil
}

func (d *Driver) readLogs() ([]engine.ErrorLogEntry, string) {
	path := d.logfile
	if path == "" {
		// Check common distro default log paths if logfile is empty (stdout/journald)
		for _, candidate := range []string{"/var/log/redis/redis-server.log", "/var/log/valkey/valkey-server.log"} {
			if _, err := os.Stat(candidate); err == nil {
				path = candidate
				break
			}
		}
	}
	if path == "" {
		return nil, "Redis/Valkey logs to stdout/syslog (no logfile configured)"
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, "unavailable"
	}
	defer f.Close()

	if info, err := f.Stat(); err == nil && info.Size() > 32*1024 {
		_, _ = f.Seek(info.Size()-32*1024, 0)
	}
	scanner := bufio.NewScanner(f)
	var out []engine.ErrorLogEntry
	for scanner.Scan() {
		out = append(out, engine.ErrorLogEntry{Message: scanner.Text()})
	}
	if len(out) > 30 {
		out = out[len(out)-30:]
	}
	return out, path
}

func (d *Driver) Explain(ctx context.Context, threadID uint64) (engine.ExplainResult, error) {
	return engine.ExplainResult{}, fmt.Errorf("EXPLAIN is not applicable to %s", d.flavor)
}

func (d *Driver) KillThread(ctx context.Context, threadID uint64) error {
	return d.client.Do(ctx, "CLIENT", "KILL", "ID", threadID).Err()
}

func (d *Driver) KillUser(ctx context.Context, user string) (int, error) {
	res, err := d.client.Do(ctx, "CLIENT", "KILL", "USER", user).Int()
	return res, err
}

func (d *Driver) InnoDBStatus(ctx context.Context) (string, error) {
	mem, err := d.client.Info(ctx, "memory", "keyspace", "persistence").Result()
	return mem, err
}

func (d *Driver) Variables(ctx context.Context) ([]engine.KV, error) {
	m, err := d.client.ConfigGet(ctx, "*").Result()
	if err != nil {
		return nil, err
	}
	out := make([]engine.KV, 0, len(m))
	for k, v := range m {
		out = append(out, engine.KV{Key: k, Value: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (d *Driver) FlushStatus(ctx context.Context) error {
	return d.client.ConfigResetStat(ctx).Err()
}

func (d *Driver) ForceReplication(ctx context.Context) error {
	return fmt.Errorf("not applicable to %s", d.flavor)
}

func parseInfo(raw string) map[string]string {
	m := make(map[string]string, 128)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if idx := strings.IndexByte(line, ':'); idx > 0 {
			m[line[:idx]] = line[idx+1:]
		}
	}
	return m
}

func parseCmdStats(info map[string]string, total uint64) []engine.CommandStat {
	var out []engine.CommandStat
	for k, v := range info {
		if !strings.HasPrefix(k, "cmdstat_") {
			continue
		}
		name := strings.TrimPrefix(k, "cmdstat_")
		var calls uint64
		for _, part := range strings.Split(v, ",") {
			if strings.HasPrefix(part, "calls=") {
				calls = parseUint(strings.TrimPrefix(part, "calls="))
			}
		}
		pct := 0.0
		if total > 0 {
			pct = float64(calls) / float64(total) * 100.0
		}
		out = append(out, engine.CommandStat{Name: name, Count: calls, Pct: pct})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	return out
}

func parseClientList(raw string) []engine.Thread {
	var out []engine.Thread
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var t engine.Thread
		var idle int64
		for _, tok := range strings.Fields(line) {
			eq := strings.IndexByte(tok, '=')
			if eq <= 0 {
				continue
			}
			k, v := tok[:eq], tok[eq+1:]
			switch k {
			case "id":
				t.ID, _ = strconv.ParseUint(v, 10, 64)
			case "addr":
				if idx := strings.LastIndexByte(v, ':'); idx > 0 {
					t.Host = v[:idx]
				} else {
					t.Host = v
				}
			case "user":
				t.User = v
			case "db":
				t.DB = "db" + v
			case "cmd":
				t.Command = v
			case "idle":
				idle, _ = strconv.ParseInt(v, 10, 64)
				t.TimeSec = idle
			case "flags":
				t.State = v
			case "name":
				if v != "" {
					t.Query = "name=" + v
				}
			}
		}
		if t.User == "" {
			t.User = "default"
		}
		out = append(out, t)
	}
	return out
}

func aggregateClients(threads []engine.Thread) []engine.UserStat {
	byUser := make(map[string]*engine.UserStat)
	for _, t := range threads {
		u, ok := byUser[t.User]
		if !ok {
			u = &engine.UserStat{User: t.User, Source: "CLIENT LIST"}
			byUser[t.User] = u
		}
		u.TotalThreads++
		if t.TimeSec == 0 {
			u.ActiveThreads++
		}
	}
	out := make([]engine.UserStat, 0, len(byUser))
	for _, u := range byUser {
		out = append(out, *u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TotalThreads > out[j].TotalThreads })
	return out
}

func parseUint(s string) uint64 {
	v, _ := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	return v
}

func readLocalRequirePass() string {
	candidates := []string{
		"/etc/redis/redis.conf",
		"/etc/redis.conf",
		"/etc/valkey/valkey.conf",
		"/etc/valkey.conf",
	}
	for _, path := range candidates {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) >= 2 && strings.EqualFold(fields[0], "requirepass") {
				pw := fields[1]
				if len(pw) >= 2 && ((pw[0] == '"' && pw[len(pw)-1] == '"') || (pw[0] == '\'' && pw[len(pw)-1] == '\'')) {
					pw = pw[1 : len(pw)-1]
				}
				_ = f.Close()
				return pw
			}
		}
		_ = f.Close()
	}
	return ""
}
