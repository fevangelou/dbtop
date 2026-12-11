# Changelog

## v1.2 — 2026-12-11

### Features
- **Multi-Database Tabs (Lazy-Connect + Active-Tab Polling):** Removed the startup picker in favor of an instant top-level database tab bar (`[`/`]`, `←`/`→`, or mouse click on desktop; header tap on mobile) that connects to each detected engine on demand and polls only the active tab.

## v1.1 — 2026-12-11

### Improvements
- **Batch Mode (`-b`) Slow Query Digest:** Batch output now appends the **Slow / Heavy Queries** section (`Count`, `AvgMs`, `MaxMs`, `RowsExam`, and full untruncated `Digest`) for cron/script exports.

## v1.0 — 2026-12-10

Initial public release of **dbtop**, a modern, zero-dependency multi-database monitoring TUI for Linux, written in Go.

### Highlights
- **Multi-Engine Support (Pure Go, Single Static Binary):**
  - **MySQL (5.x, 8.x, 9.x), MariaDB (10.3+, 11.x), and Percona Server:** Full `mytop`-compatible monitoring (`SHOW FULL PROCESSLIST`, `EXPLAIN`, `KILL`, `INNODB STATUS`, `GLOBAL VARIABLES`, `Com_*` summary, replication lag, `FLUSH STATUS`), per-user stats (`USER_STATISTICS` / `performance_schema`), slow query digests, and error log tailing (`performance_schema.error_log` or `log_error`).
  - **PostgreSQL:** `pg_stat_activity`, `pg_stat_database` TPS & buffer cache hit %, `pg_stat_statements` slow queries, `EXPLAIN`, `pg_terminate_backend`, `pg_settings`, recovery lag, `pg_current_logfile()` + `/var/log/postgresql` / `/var/log/pgsql` fallback, automatic Linux `peer` auth + `127.0.0.1:5432` fallback, and multi-PID CPU/RAM aggregation.
  - **Redis / Valkey:** `INFO ALL` metrics, `CLIENT LIST` & `CLIENT KILL ID`, `SLOWLOG GET`, `CONFIG GET *`, `cmdstat_*` summary, `requirepass` auto-loading (`redis.conf`/`valkey.conf`), and `logfile` tailing.
  - **SQLite:** Read-only file & WAL size/growth tracking, `/proc/*/fd` open-process inspection, table/index row counts, and `PRAGMA` inspection.
- **Auto-Discovery & Interactive Picker:** Scans local sockets, processes, and ports on Linux and prompts with a responsive engine picker when multiple databases are running.
- **Responsive `btop`-Style TUI:**
  - Wide multi-pane grid (`System vs. DB`, `dbtop` info, `Throughput & History` with Unicode Braille line graphs, `Active Threads`, `DB Users`, `Slow / Heavy Queries`, `Error Log`).
  - Medium tabbed layout and `<80`-column **Mobile Portrait** mode with 2-line thread cards, ANSI-safe tab bar, and `Tab or 2x-tap: Switch Window` hint.
  - Wrapped `f` Full Query modal, unclamped / vertical `\G`-wrapped `e` EXPLAIN modal, `y` OSC 52 query copy, and `m` mouse-capture toggle for free text selection.
  - Mouse support: drag horizontal borders to resize windows, click to focus, and scroll independently inside any panel, with persistent bottom-right footer hints.
- **Configuration Compatibility:** Reads `~/.my.cnf`, `~/.mytop`, `~/.dbtop.conf`, `~/.config/dbtop/config`, and `mytop`-style CLI flags without leaking MySQL defaults into non-MySQL engines.
