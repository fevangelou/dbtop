# Changelog

## v3.1 — 2026-12-14

### Security
- **SQL Server certificate checks:** Remote connections are now encrypted and the server's certificate is verified (previously any certificate was accepted). For a server with a self-signed certificate that you trust, use `--trust-cert` or `trust_cert=true` in the `[mssql]` section of `~/.dbtop.conf`. Local connections are unchanged.

## v3.0 — 2026-12-13

### Features
- **New Database Engines (Pure Go):**
  - **Microsoft SQL Server (`--mssql`):** Monitors `sys.dm_os_sys_info`, `sys.dm_os_performance_counters` (Batch Requests/sec & Buffer Cache Hit Ratio), `sys.dm_exec_sessions` / `sys.dm_exec_requests` (including `blocking_session_id` lock waits), `sys.dm_exec_query_stats`, `xp_readerrorlog` (with `/var/opt/mssql/log/errorlog` fallback), `sys.dm_exec_query_plan` for `EXPLAIN`, `KILL`, and `sys.configurations`.
  - **Oracle Database (`--oracle`):** Monitors `v$instance`, `v$sysstat`, `v$session` + `v$sql` (including `blocking_session` lock waits), `v$diag_alert_ext`, `DBMS_XPLAN.DISPLAY_CURSOR` for `EXPLAIN`, `ALTER SYSTEM KILL SESSION`, and `v$parameter`.
  - **ClickHouse (`--clickhouse`):** Monitors `system.events`, `system.metrics`, `system.processes`, `system.query_log`, `system.text_log` (with `/var/log/clickhouse-server/` fallback), `EXPLAIN`, `KILL QUERY`, and `system.settings`.
- **Blocked Sessions & Lock Tree (`L`):** Highlights blocked threads (`WAIT:<id>`) and blockers (`BLOCKER(<n>)`) inline in `# Active Threads` with a `[N LOCKED - L:Locks]` title badge, adds a dedicated `L` modal showing the blocking hierarchy across PostgreSQL (`pg_blocking_pids()`), MySQL/Percona 8+ (`performance_schema.data_lock_waits`), MariaDB/MySQL 5.7 (`information_schema.INNODB_LOCK_WAITS`), SQL Server (`blocking_session_id`), and Oracle DB (`blocking_session`), and includes lock waits in `-b` batch mode.
- **BSD Support (FreeBSD 13+, OpenBSD 7.4+, NetBSD 10+):** Refactored `sysmon`, `discovery`, `sqlite` open-file inspection (`fstat`), `postgres` peer-auth helper, and `updater` using Go build tags (`_linux.go`, `_bsd.go`) so `dbtop` compiles (`CGO_ENABLED=0`) and runs natively on FreeBSD (`amd64`/`arm64`), OpenBSD (`amd64`/`arm64`), and NetBSD (`amd64`).
- **Release Workflow & FreeBSD `pkg` Repository:** Added BSD static binary builds (`freebsd`, `openbsd`, `netbsd`) to GitHub Releases and `docs/updates/latest.json`, plus an automated `freebsd-repo` CI job publishing `docs/repos/freebsd/` (`FreeBSD:13|14|15:amd64|aarch64`).

## v2.0 — 2026-12-11

### Features
- **Background Update Check & Self-Update (`U`):** Checks `https://dbtop.nuevvo.com/updates/latest.json` 5 seconds after startup (disable with `--no-update-check` or `update_check=false`), displays `Update: vX.Y [U]` in the `# dbtop` window when a newer version is available, verifies the SHA-256 checksum, and atomically replaces the binary (or shows the package-manager upgrade command if installed in `/usr/bin/dbtop`).
- **Universal APT / RPM Repository & Distro Packaging Workflow:** Added `.nfpm.yaml` and `.github/workflows/release.yml` to build `.deb` (Ubuntu 18.04–26.04, Debian 10–13), `.rpm` (RHEL/CentOS/AlmaLinux/Rocky 7+, Fedora, openSUSE/SLES), and `.pkg.tar.zst` (Arch Linux) packages, and publish GPG-signed `docs/repos/apt/` and `docs/repos/rpm/` repositories alongside `docs/updates/latest.json`.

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
