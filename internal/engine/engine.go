package engine

import (
	"context"
	"time"
)

// ServerInfo summarizes database server health and throughput.
type ServerInfo struct {
	Flavor           string
	Version          string
	Hostname         string
	Uptime           time.Duration
	Questions        uint64
	QPS              float64
	AvgQPS           float64
	SlowQueriesTotal uint64
	ThreadsConnected int
	ThreadsRunning   int
	HasQueryCache    bool
	QCacheHitPct     float64
	KeyCacheHitPct   float64
	BytesInPS        float64
	BytesOutPS       float64
	ReadOnly         bool
	HasReplication   bool
	ReplicaLagSec    *int64
	ReplicaRunning   bool
	ReplicaError     string
}

// Thread represents an active or sleeping database connection/query.
type Thread struct {
	ID            uint64
	User          string
	Host          string
	DB            string
	Command       string
	TimeSec       int64
	State         string
	Query         string
	BlockedBy     []uint64
	BlockingCount int
}

// LockWait describes a blocked session waiting on a blocking session.
type LockWait struct {
	BlockedID    uint64
	BlockedUser  string
	BlockedDB    string
	WaitSec      int64
	BlockedQuery string
	BlockerID    uint64
	BlockerUser  string
	BlockerState string
	BlockerTime  int64
	BlockerQuery string
	LockDetail   string
}

// UserStat represents per-user resource and query consumption.
type UserStat struct {
	User          string
	ActiveThreads int
	TotalThreads  int
	Statements    uint64
	QPS           float64
	AvgLatencyMs  float64
	MemoryBytes   uint64
	CPUTimeSec    float64
	Source        string // "perf_schema", "userstat", or "processlist"
}

// SlowQuery represents an aggregated slow/heavy query digest or live slow query.
type SlowQuery struct {
	Schema       string
	Digest       string
	Count        uint64
	AvgLatencyMs float64
	MaxLatencyMs float64
	RowsExamined uint64
	FullScans    uint64
}

// ErrorLogEntry represents a recent line from the DB error log.
type ErrorLogEntry struct {
	Timestamp string
	Priority  string
	Subsystem string
	Message   string
}

// CommandStat represents a Com_* counter for command summary mode.
type CommandStat struct {
	Name   string
	Count  uint64
	PerSec float64
	Pct    float64
}

// KV is a generic key-value pair (e.g. SHOW GLOBAL VARIABLES).
type KV struct {
	Key   string
	Value string
}

// ExplainResult holds tabular EXPLAIN output for a thread's query.
type ExplainResult struct {
	Query   string
	Columns []string
	Rows    [][]string
}

// Snapshot is a single polling tick of all database metrics.
type Snapshot struct {
	Timestamp   time.Time
	Server      ServerInfo
	Threads     []Thread
	LockWaits   []LockWait
	Users       []UserStat
	UserSource  string
	SlowQueries []SlowQuery
	ErrorLogs   []ErrorLogEntry
	ErrorSource string
	Commands    []CommandStat
}

// Engine defines the contract any database backend (MySQL, Postgres, Redis, SQLite) implements.
type Engine interface {
	Name() string
	ServerPIDs() []int
	Close() error
	Sample(ctx context.Context) (Snapshot, error)
	Explain(ctx context.Context, threadID uint64) (ExplainResult, error)
	KillThread(ctx context.Context, threadID uint64) error
	KillUser(ctx context.Context, user string) (int, error)
	InnoDBStatus(ctx context.Context) (string, error)
	Variables(ctx context.Context) ([]KV, error)
	FlushStatus(ctx context.Context) error
	ForceReplication(ctx context.Context) error
}
