package config

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Application metadata shared by CLI and TUI.
const (
	AppName        = "dbtop"
	AppVersion     = "3.1"
	AppReleaseDate = "2026-12-14"
	AppRepo        = "https://github.com/fevangelou/dbtop"
	AppUpdateURL   = "https://dbtop.nuevvo.com/updates/latest.json"
)

// EngineKind identifies the database engine type.
type EngineKind string

const (
	EngineAuto       EngineKind = ""
	EngineMySQL      EngineKind = "mysql"
	EnginePostgres   EngineKind = "postgres"
	EngineRedis      EngineKind = "redis"
	EngineSQLite     EngineKind = "sqlite"
	EngineMSSQL      EngineKind = "mssql"
	EngineOracle     EngineKind = "oracle"
	EngineClickHouse EngineKind = "clickhouse"
)

// Config holds all runtime configuration for dbtop.
type Config struct {
	Engine      EngineKind
	Host        string
	Port        int
	Socket      string
	User        string
	Password    string
	HasPassword bool
	PromptPass  bool
	Database    string
	TrustCert   bool // SQL Server: accept a remote server's certificate without verifying it

	Delay      time.Duration
	BatchMode  bool
	HideIdle   bool
	SortBy     string
	Reverse    bool
	NoColor    bool
	ForceColor bool
	SlowThresh    int // seconds
	LongThresh    int // seconds
	NoUpdateCheck bool

	ShowVersion bool

	// Track which connection fields were explicitly passed on the CLI
	explicitHost   bool
	explicitPort   bool
	explicitSocket bool
	explicitUser   bool
	explicitPass   bool
	explicitDB     bool
}

// SelectDetected applies a locally discovered engine's connection details
// without letting MySQL-specific ~/.my.cnf defaults leak into Postgres/Redis.
func (c *Config) SelectDetected(kind EngineKind, socket, host string, port int) {
	c.Engine = kind
	if kind != EngineMySQL {
		if !c.explicitSocket {
			c.Socket = socket
		}
		if !c.explicitPort && port > 0 {
			c.Port = port
		}
		if !c.explicitHost && host != "" {
			c.Host = host
		}
		if !c.explicitUser {
			c.User = ""
		}
		if !c.explicitPass {
			c.Password = ""
			c.HasPassword = false
		}
		if !c.explicitDB {
			c.Database = ""
		}

		// Load per-engine section ([postgres], [redis], [mssql], [oracle], [clickhouse], etc.)
		// from ~/.dbtop.conf or ~/.config/dbtop/config so auto-detected tabs use saved logins.
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			var sec Config
			_ = loadINIFile(filepath.Join(home, ".dbtop.conf"), []string{string(kind)}, &sec)
			_ = loadINIFile(filepath.Join(home, ".config", "dbtop", "config"), []string{string(kind)}, &sec)
			if !c.explicitHost && sec.Host != "" {
				c.Host = sec.Host
			}
			if !c.explicitPort && sec.Port > 0 {
				c.Port = sec.Port
			}
			if !c.explicitSocket && sec.Socket != "" {
				c.Socket = sec.Socket
			}
			if !c.explicitUser && sec.User != "" {
				c.User = sec.User
			}
			if !c.explicitPass && sec.HasPassword {
				c.Password = sec.Password
				c.HasPassword = true
			}
			if !c.explicitDB && sec.Database != "" {
				c.Database = sec.Database
			}
			if sec.TrustCert {
				c.TrustCert = true
			}
		}
	} else {
		if !c.explicitSocket && c.Socket == "" && c.Host == "localhost" && socket != "" {
			c.Socket = socket
		}
	}
}

// DefaultConfig returns sensible sysadmin defaults matching mytop v2.1.
func DefaultConfig() Config {
	return Config{
		Engine:     EngineAuto,
		Host:       "localhost",
		Port:       3306,
		User:       "root",
		Database:   "mysql",
		Delay:      1 * time.Second,
		HideIdle:   false,
		SortBy:     "time",
		Reverse:    true,
		SlowThresh: 10,
		LongThresh: 120,
	}
}

// Load parses config files (~/.my.cnf, ~/.mytop, ~/.dbtop.conf) and overlays CLI flags.
func Load(args []string) (Config, error) {
	cfg := DefaultConfig()

	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		// Layer 1: ~/.my.cnf ([client], [mytop], [dbtop])
		_ = loadINIFile(filepath.Join(home, ".my.cnf"), []string{"client", "mytop", "dbtop"}, &cfg)
		// Layer 2: ~/.mytop (flat key=value)
		_ = loadINIFile(filepath.Join(home, ".mytop"), []string{"", "mytop"}, &cfg)
		// Layer 3: ~/.dbtop.conf or ~/.config/dbtop/config
		_ = loadINIFile(filepath.Join(home, ".dbtop.conf"), []string{"", "dbtop", "mysql"}, &cfg)
		_ = loadINIFile(filepath.Join(home, ".config", "dbtop", "config"), []string{"", "dbtop", "mysql"}, &cfg)
	}

	fs := flag.NewFlagSet("dbtop", flag.ContinueOnError)
	var (
		flagMySQL      bool
		flagPostgres   bool
		flagRedis      bool
		flagSQLite     string
		flagMSSQL      bool
		flagOracle     bool
		flagClickHouse bool
		flagEngine     string
		flagUser     string
		flagPass     string
		flagPassLong string
		flagPrompt   bool
		flagHost     string
		flagPort     int
		flagSocket   string
		flagDB       string
		flagDelay    float64
		flagBatch    bool
		flagIdle     bool
		flagSort     string
		flagReverse  bool
		flagNoColor  bool
		flagColor    bool
		flagSlow      int
		flagLong      int
		flagNoUpdate  bool
		flagTrustCert bool
		flagVersion   bool
	)

	fs.BoolVar(&flagMySQL, "mysql", false, "Connect to MySQL / MariaDB / Percona")
	fs.BoolVar(&flagPostgres, "postgres", false, "Connect to PostgreSQL")
	fs.BoolVar(&flagRedis, "redis", false, "Connect to Redis / Valkey")
	fs.StringVar(&flagSQLite, "sqlite", "", "Inspect an SQLite database file path")
	fs.BoolVar(&flagMSSQL, "mssql", false, "Connect to Microsoft SQL Server")
	fs.BoolVar(&flagOracle, "oracle", false, "Connect to Oracle Database")
	fs.BoolVar(&flagClickHouse, "clickhouse", false, "Connect to ClickHouse")
	fs.StringVar(&flagEngine, "engine", "", "Database engine (mysql, postgres, redis, sqlite, mssql, oracle, clickhouse)")

	fs.StringVar(&flagUser, "u", "", "Database username")
	fs.StringVar(&flagUser, "user", "", "Database username")
	fs.StringVar(&flagPass, "p", "", "Database password")
	fs.StringVar(&flagPassLong, "password", "", "Database password")
	fs.BoolVar(&flagPrompt, "prompt", false, "Prompt for password")
	fs.StringVar(&flagHost, "h", "", "Database host")
	fs.StringVar(&flagHost, "host", "", "Database host")
	fs.IntVar(&flagPort, "P", 0, "Database port")
	fs.IntVar(&flagPort, "port", 0, "Database port")
	fs.StringVar(&flagSocket, "S", "", "Unix socket path")
	fs.StringVar(&flagSocket, "socket", "", "Unix socket path")
	fs.StringVar(&flagDB, "d", "", "Database name")
	fs.StringVar(&flagDB, "db", "", "Database name")

	fs.Float64Var(&flagDelay, "s", 0, "Refresh delay in seconds")
	fs.Float64Var(&flagDelay, "delay", 0, "Refresh delay in seconds")
	fs.BoolVar(&flagBatch, "b", false, "Batch mode (print once and exit)")
	fs.BoolVar(&flagBatch, "batch", false, "Batch mode (print once and exit)")
	fs.BoolVar(&flagIdle, "i", false, "Hide idle (sleeping) threads")
	fs.BoolVar(&flagIdle, "idle", false, "Hide idle (sleeping) threads")
	fs.StringVar(&flagSort, "o", "", "Sort field (time, user, db, host, id, state, cmd)")
	fs.StringVar(&flagSort, "sort", "", "Sort field (time, user, db, host, id, state, cmd)")
	fs.BoolVar(&flagReverse, "r", false, "Reverse sort order")
	fs.BoolVar(&flagNoColor, "nocolor", false, "Disable color output")
	fs.BoolVar(&flagColor, "color", false, "Force color output")
	fs.IntVar(&flagSlow, "slow", 0, "Slow query threshold in seconds")
	fs.IntVar(&flagLong, "long", 0, "Long query threshold in seconds")
	fs.BoolVar(&flagTrustCert, "trust-cert", false, "SQL Server: accept a remote server's certificate without verifying it")
	fs.BoolVar(&flagNoUpdate, "no-update-check", false, "Disable background update check")
	fs.BoolVar(&flagVersion, "version", false, "Print version and exit")

	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "dbtop - Modern, responsive multi-database monitoring TUI for Linux & BSD\n\nUsage:\n  dbtop [options]\n\nOptions:\n")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		return cfg, err
	}

	// Track which flags were explicitly set
	setFlags := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		setFlags[f.Name] = true
	})

	if flagMySQL {
		cfg.Engine = EngineMySQL
	} else if flagPostgres {
		cfg.Engine = EnginePostgres
	} else if flagRedis {
		cfg.Engine = EngineRedis
	} else if flagSQLite != "" {
		cfg.Engine = EngineSQLite
		cfg.Database = flagSQLite
		cfg.explicitDB = true
	} else if flagMSSQL {
		cfg.Engine = EngineMSSQL
	} else if flagOracle {
		cfg.Engine = EngineOracle
	} else if flagClickHouse {
		cfg.Engine = EngineClickHouse
	} else if flagEngine != "" {
		eng := strings.ToLower(flagEngine)
		if eng == "sqlserver" {
			eng = string(EngineMSSQL)
		}
		cfg.Engine = EngineKind(eng)
	}

	// If user explicitly chose a non-MySQL engine on the CLI, do not inherit MySQL ~/.my.cnf / ~/.mytop
	if cfg.Engine != EngineAuto && cfg.Engine != EngineMySQL {
		cfg = DefaultConfig()
		cfg.Engine = EngineAuto
		if flagPostgres {
			cfg.Engine = EnginePostgres
		} else if flagRedis {
			cfg.Engine = EngineRedis
		} else if flagSQLite != "" {
			cfg.Engine = EngineSQLite
			cfg.Database = flagSQLite
			cfg.explicitDB = true
		} else if flagMSSQL {
			cfg.Engine = EngineMSSQL
		} else if flagOracle {
			cfg.Engine = EngineOracle
		} else if flagClickHouse {
			cfg.Engine = EngineClickHouse
		} else if flagEngine != "" {
			eng := strings.ToLower(flagEngine)
			if eng == "sqlserver" {
				eng = string(EngineMSSQL)
			}
			cfg.Engine = EngineKind(eng)
		}
		if home != "" {
			_ = loadINIFile(filepath.Join(home, ".dbtop.conf"), []string{"", "dbtop", string(cfg.Engine)}, &cfg)
			_ = loadINIFile(filepath.Join(home, ".config", "dbtop", "config"), []string{"", "dbtop", string(cfg.Engine)}, &cfg)
		}
	}

	if setFlags["u"] || setFlags["user"] {
		cfg.User = flagUser
		cfg.explicitUser = true
	}
	if setFlags["p"] {
		cfg.Password = flagPass
		cfg.HasPassword = true
		cfg.explicitPass = true
	}
	if setFlags["password"] {
		cfg.Password = flagPassLong
		cfg.HasPassword = true
		cfg.explicitPass = true
	}
	if flagPrompt {
		cfg.PromptPass = true
		cfg.explicitPass = true
	}
	if setFlags["h"] || setFlags["host"] {
		cfg.Host = flagHost
		cfg.explicitHost = true
	}
	if setFlags["P"] || setFlags["port"] {
		cfg.Port = flagPort
		cfg.explicitPort = true
	}
	if setFlags["S"] || setFlags["socket"] {
		cfg.Socket = flagSocket
		cfg.explicitSocket = true
	}
	if setFlags["d"] || setFlags["db"] {
		cfg.Database = flagDB
		cfg.explicitDB = true
	}
	if (setFlags["s"] || setFlags["delay"]) && flagDelay > 0 {
		cfg.Delay = time.Duration(flagDelay * float64(time.Second))
	}
	if flagBatch {
		cfg.BatchMode = true
	}
	if flagIdle {
		cfg.HideIdle = true
	}
	if setFlags["o"] || setFlags["sort"] {
		cfg.SortBy = strings.ToLower(flagSort)
	}
	if flagReverse {
		cfg.Reverse = !cfg.Reverse
	}
	if flagNoColor {
		cfg.NoColor = true
	}
	if flagColor {
		cfg.ForceColor = true
	}
	if setFlags["slow"] && flagSlow > 0 {
		cfg.SlowThresh = flagSlow
	}
	if setFlags["long"] && flagLong > 0 {
		cfg.LongThresh = flagLong
	}
	if flagTrustCert {
		cfg.TrustCert = true
	}
	if flagNoUpdate {
		cfg.NoUpdateCheck = true
	}
	cfg.ShowVersion = flagVersion

	return cfg, nil
}

// loadINIFile parses flat key=value files (~/.mytop) or INI-sectioned files (~/.my.cnf).
func loadINIFile(path string, allowedSections []string, cfg *Config) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	allowed := make(map[string]bool, len(allowedSections))
	for _, s := range allowedSections {
		allowed[strings.ToLower(s)] = true
	}

	currentSection := ""
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			currentSection = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		if !allowed[currentSection] {
			continue
		}

		idx := strings.IndexByte(line, '=')
		if idx < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:idx]))
		val := strings.TrimSpace(line[idx+1:])
		// Strip matching surrounding quotes if present; otherwise strip trailing inline comments
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		} else {
			for i := 0; i < len(val); i++ {
				if (val[i] == '#' || val[i] == ';') && (i == 0 || val[i-1] == ' ' || val[i-1] == '\t') {
					val = strings.TrimSpace(val[:i])
					break
				}
			}
		}

		switch key {
		case "host":
			cfg.Host = val
		case "port":
			if p, err := strconv.Atoi(val); err == nil && p > 0 {
				cfg.Port = p
			}
		case "socket":
			cfg.Socket = val
		case "user":
			cfg.User = val
		case "pass", "password":
			cfg.Password = val
			cfg.HasPassword = true
		case "db", "database":
			cfg.Database = val
		case "delay":
			if d, err := strconv.ParseFloat(val, 64); err == nil && d > 0 {
				cfg.Delay = time.Duration(d * float64(time.Second))
			}
		case "idle":
			cfg.HideIdle = val == "1" || strings.EqualFold(val, "true") || strings.EqualFold(val, "yes")
		case "sort":
			cfg.SortBy = strings.ToLower(val)
		case "trust_cert":
			cfg.TrustCert = val == "1" || strings.EqualFold(val, "true") || strings.EqualFold(val, "yes")
		case "update_check":
			if val == "0" || strings.EqualFold(val, "false") || strings.EqualFold(val, "no") {
				cfg.NoUpdateCheck = true
			}
		}
	}
	return scanner.Err()
}
