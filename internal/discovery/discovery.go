package discovery

import (
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fevangelou/dbtop/internal/config"
)

// DetectedEngine represents a locally discovered database instance.
type DetectedEngine struct {
	Kind        config.EngineKind
	DisplayName string
	Socket      string
	Host        string
	Port        int
	PID         int
	Supported   bool
}

var mysqlSocketCandidates = []string{
	"/var/run/mysqld/mysqld.sock",
	"/run/mysqld/mysqld.sock",
	"/var/lib/mysql/mysql.sock",
	"/tmp/mysql.sock",
	"/run/mariadb/mariadb.sock",
}

var pgSocketCandidates = []string{
	"/var/run/postgresql/.s.PGSQL.5432",
	"/tmp/.s.PGSQL.5432",
}

var redisSocketCandidates = []string{
	"/var/run/redis/redis-server.sock",
	"/run/redis/redis-server.sock",
	"/var/run/valkey/valkey-server.sock",
	"/run/valkey/valkey-server.sock",
	"/tmp/redis.sock",
}

// DetectLocalEngines scans Linux /proc and standard Unix socket paths for running DBs.
func DetectLocalEngines() []DetectedEngine {
	var engines []DetectedEngine

	mysqlPID, mysqlName, mysqlCmdSocket := findProcess([]string{"mariadbd", "mysqld"})
	mysqlSock := firstExistingSocket(append([]string{mysqlCmdSocket}, mysqlSocketCandidates...))
	mysqlPortOpen := isLocalPortOpen(3306)

	if mysqlPID > 0 || mysqlSock != "" || mysqlPortOpen {
		display := "MySQL / MariaDB"
		if strings.Contains(mysqlName, "mariadbd") {
			display = "MariaDB"
		} else if strings.Contains(mysqlName, "mysqld") {
			display = "MySQL"
		}
		engines = append(engines, DetectedEngine{
			Kind:        config.EngineMySQL,
			DisplayName: display,
			Socket:      mysqlSock,
			Host:        "localhost",
			Port:        3306,
			PID:         mysqlPID,
			Supported:   true,
		})
	}

	pgPID, _, _ := findProcess([]string{"postgres", "postmaster"})
	pgSock := firstExistingSocket(pgSocketCandidates)
	pgPortOpen := isLocalPortOpen(5432)

	if pgPID > 0 || pgSock != "" || pgPortOpen {
		engines = append(engines, DetectedEngine{
			Kind:        config.EnginePostgres,
			DisplayName: "PostgreSQL",
			Socket:      pgSock,
			Host:        "localhost",
			Port:        5432,
			PID:         pgPID,
			Supported:   true,
		})
	}

	redisPID, redisName, _ := findProcess([]string{"redis-server", "valkey-server"})
	redisSock := firstExistingSocket(redisSocketCandidates)
	redisPortOpen := isLocalPortOpen(6379)

	if redisPID > 0 || redisSock != "" || redisPortOpen {
		display := "Redis / Valkey"
		if strings.Contains(redisName, "valkey") {
			display = "Valkey"
		} else if strings.Contains(redisName, "redis") {
			display = "Redis"
		}
		engines = append(engines, DetectedEngine{
			Kind:        config.EngineRedis,
			DisplayName: display,
			Socket:      redisSock,
			Host:        "localhost",
			Port:        6379,
			PID:         redisPID,
			Supported:   true,
		})
	}

	mssqlPID, _, _ := findProcess([]string{"sqlservr"})
	mssqlPortOpen := isLocalPortOpen(1433)
	if mssqlPID > 0 || mssqlPortOpen {
		engines = append(engines, DetectedEngine{
			Kind:        config.EngineMSSQL,
			DisplayName: "SQL Server",
			Host:        "127.0.0.1",
			Port:        1433,
			PID:         mssqlPID,
			Supported:   true,
		})
	}

	oraclePID, _, _ := findProcess([]string{"ora_pmon_*", "tnslsnr", "oracle*"})
	oraclePortOpen := isLocalPortOpen(1521)
	if oraclePID > 0 || oraclePortOpen {
		engines = append(engines, DetectedEngine{
			Kind:        config.EngineOracle,
			DisplayName: "Oracle DB",
			Host:        "127.0.0.1",
			Port:        1521,
			PID:         oraclePID,
			Supported:   true,
		})
	}

	chPID, _, _ := findProcess([]string{"clickhouse-serv*", "clickhouse"})
	chPortOpen := isLocalPortOpen(9000)
	if chPID > 0 || chPortOpen {
		engines = append(engines, DetectedEngine{
			Kind:        config.EngineClickHouse,
			DisplayName: "ClickHouse",
			Host:        "127.0.0.1",
			Port:        9000,
			PID:         chPID,
			Supported:   true,
		})
	}

	return engines
}

// FindMySQLPID locates the running mysqld/mariadbd PID on Linux.
func FindMySQLPID() int {
	pid, _, _ := findProcess([]string{"mariadbd", "mysqld"})
	return pid
}

// IsProcessAlive reports whether a local OS process PID currently exists.
func IsProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

func matchProcName(comm, pattern string) bool {
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(comm, strings.TrimSuffix(pattern, "*"))
	}
	return comm == pattern
}

func firstExistingSocket(candidates []string) string {
	for _, p := range candidates {
		if p == "" {
			continue
		}
		info, err := os.Stat(p)
		if err == nil && (info.Mode()&os.ModeSocket != 0) {
			return p
		}
	}
	return ""
}

func isLocalPortOpen(port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 120*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
