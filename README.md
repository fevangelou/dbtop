<p>
  <img alt="dbtop" src="docs/images/logo/dbtop-logo-full-animated.svg" width="800" />
</p>

# dbtop

**Latest Version:** **v3.1** — released on December 14, 2026 ([CHANGELOG](CHANGELOG.md))

A modern take on database monitoring, in a responsive `htop`/`btop`-like terminal UI (TUI) for **Linux & BSD**—inspired by [mytop](https://github.com/fevangelou/mytop) and [btop/bpytop](https://github.com/aristocratos/bpytop).

**dbtop** ships as a single static binary with native pure-Go drivers for **MySQL**, **MariaDB**, **Percona**, **PostgreSQL**, **Redis / Valkey**, **SQLite**, **SQL Server**, **Oracle DB**, and **ClickHouse**.

![dbtop MySQL](docs/screenshots/dbtop-mysql.png)

---

## Quick Install (Linux & BSD)

Download the prebuilt static binary for your OS and architecture directly into `/usr/local/bin/dbtop`:

### Linux — Intel / AMD (`x86_64`)
```bash
curl -fsSL -o /usr/local/bin/dbtop https://github.com/fevangelou/dbtop/releases/latest/download/dbtop-linux-amd64 && chmod +x /usr/local/bin/dbtop
```

### Linux — ARM (`aarch64` / `arm64`)
```bash
curl -fsSL -o /usr/local/bin/dbtop https://github.com/fevangelou/dbtop/releases/latest/download/dbtop-linux-arm64 && chmod +x /usr/local/bin/dbtop
```

### BSD (FreeBSD, OpenBSD, NetBSD)
```bash
# FreeBSD (or dbtop-freebsd-arm64)
fetch -o /usr/local/bin/dbtop https://github.com/fevangelou/dbtop/releases/latest/download/dbtop-freebsd-amd64 && chmod +x /usr/local/bin/dbtop

# OpenBSD (or dbtop-openbsd-arm64)
ftp -o /usr/local/bin/dbtop https://github.com/fevangelou/dbtop/releases/latest/download/dbtop-openbsd-amd64 && chmod +x /usr/local/bin/dbtop

# NetBSD (amd64 only)
mkdir -p /usr/local/bin && ftp -o /usr/local/bin/dbtop https://github.com/fevangelou/dbtop/releases/latest/download/dbtop-netbsd-amd64 && chmod +x /usr/local/bin/dbtop
```

Run anywhere:
```bash
dbtop
```

*(If you prefer building from source with Go 1.26+: `git clone https://github.com/fevangelou/dbtop && cd dbtop && go build -o dbtop ./cmd/dbtop`.)*

---

## Package Repositories (Automatic OS Updates — 64-bit `x86_64` / `arm64`)

Because **dbtop** is a static zero-dependency binary (`CGO_ENABLED=0`), the universal `apt` and `rpm` repositories hosted on `dbtop.nuevvo.com` support older and newer 64-bit Linux releases alike. FreeBSD has its own native `pkg` repository:

### Debian (10–13) & Ubuntu (18.04–26.04)
```bash
curl -fsSL https://dbtop.nuevvo.com/repos/gpg.asc | sudo gpg --dearmor -o /usr/share/keyrings/dbtop.gpg
echo "deb [arch=amd64,arm64 signed-by=/usr/share/keyrings/dbtop.gpg] https://dbtop.nuevvo.com/repos/apt stable main" | sudo tee /etc/apt/sources.list.d/dbtop.list
sudo apt update && sudo apt install dbtop
```

### RHEL / CentOS / AlmaLinux / Rocky (7+) & Fedora
```bash
sudo tee /etc/yum.repos.d/dbtop.repo <<'EOF'
[dbtop]
name=dbtop repository
baseurl=https://dbtop.nuevvo.com/repos/rpm
enabled=1
gpgcheck=1
gpgkey=https://dbtop.nuevvo.com/repos/gpg.asc
EOF
sudo dnf install dbtop   # or: sudo yum install dbtop
```

### openSUSE / SLES
```bash
sudo rpm --import https://dbtop.nuevvo.com/repos/gpg.asc
sudo zypper addrepo https://dbtop.nuevvo.com/repos/rpm dbtop
sudo zypper refresh && sudo zypper install dbtop
```

### Arch Linux
Download the `.pkg.tar.zst` package from [GitHub Releases](https://github.com/fevangelou/dbtop/releases/latest) and install with `sudo pacman -U dbtop-*.pkg.tar.zst`.

### FreeBSD (13.0+ / 14.x / 15.x — `pkg`)
```bash
sudo mkdir -p /usr/local/etc/pkg/repos
sudo tee /usr/local/etc/pkg/repos/dbtop.conf <<'EOF'
dbtop: {
  url: "https://dbtop.nuevvo.com/repos/freebsd/${ABI}",
  enabled: yes
}
EOF
sudo pkg update && sudo pkg install dbtop
```

#### Why FreeBSD has a native repository (while OpenBSD & NetBSD use direct binaries)
Each BSD variant uses a distinct package manager, archive format, and signing model: FreeBSD uses `pkg` (`.pkg` + `pkg repo`), OpenBSD uses `pkg_add` with `signify` keys and strict release-coupled `PKG_PATH` directories, and NetBSD uses `pkgin`/`pkg_summary`. Because **dbtop** is a single static `CGO_ENABLED=0` binary with built-in SHA-256 verified self-updating (`U`), maintaining a native repository makes the most sense for FreeBSD's `pkg`, while OpenBSD and NetBSD stay clean and zero-friction via direct binary install + `U` self-update.

### Migrating from a manual `curl` install to a package
Linux packages install to `/usr/bin/dbtop`, whereas the manual `curl` command installs to `/usr/local/bin/dbtop` (which takes precedence in `$PATH`). If you are switching to `apt`, `dnf`, `zypper`, or `pacman`, remove the old manual binary first:
```bash
sudo rm -f /usr/local/bin/dbtop && hash -r
```
*(If you prefer staying on the standalone `/usr/local/bin/dbtop` binary, `v2.0` and newer update themselves when you press `U` inside `dbtop`; on `v1.x`, re-run the `curl` one-liner once to get there.)*

On FreeBSD, the `pkg` package and the manual binary share the same path (`/usr/local/bin/dbtop`). `dbtop` checks which one you have: a `pkg` install is upgraded with `sudo pkg upgrade dbtop`, and `U` leaves it alone.

---

## Why dbtop?

As a sysadmin, monitoring databases on production servers usually means juggling fragmented tools (`mytop`, `innotop`, `pg_top`, `redis-cli --stat`) or fighting distro package conflicts (`DBD::mysql` vs `DBD::MariaDB`, `libmysqlclient` vs `MariaDB-common`, PEP 668 Python restrictions, or missing C compilers).

**dbtop** solves this with:
- **Zero runtime dependencies:** A single static Go binary—drop it onto Debian, Ubuntu, RHEL, AlmaLinux, Rocky, Alpine, FreeBSD, OpenBSD, or NetBSD and run it immediately.
- **One tool for multiple engines:** Automatically detects locally running **MySQL / MariaDB / Percona**, **PostgreSQL**, **SQL Server**, **Oracle DB**, **ClickHouse**, and **Redis / Valkey** instances and opens directly into a tabbed dashboard—lazy-connecting to each engine on demand and polling only the active tab (`[`/`]`, `←`/`→`, or mouse click to switch).
- **System vs. DB resource comparison:** Reads Linux `/proc` or BSD `sysctl`/`ps` directly to show system-wide CPU/RAM/Swap/Load side-by-side with the database's own CPU, RSS memory, and OS threads (plus disk I/O on Linux).
- **Responsive desktop & mobile portrait TUI:** Multi-pane `btop`-style grid on wide screens, tabbed card layout on narrow mobile SSH screens (`<80` columns)—no more switching to landscape just to read a query.
- **Mouse-friendly:** Drag horizontal window borders to resize panes, click to focus, and scroll independently inside any window.

---

## Supported Databases

<table>
  <tr>
    <td align="center" width="150">
      <img src="docs/images/databases/mysql.svg" width="48" height="48" alt="MySQL" /><br />
      <strong>MySQL</strong><br />
      <sub>5.x, 8.x, 9.x</sub>
    </td>
    <td align="center" width="150">
      <img src="docs/images/databases/mariadb.svg" width="48" height="48" alt="MariaDB" /><br />
      <strong>MariaDB</strong><br />
      <sub>10.3+, 11.x</sub>
    </td>
    <td align="center" width="150">
      <img src="docs/images/databases/percona.svg" width="96" height="48" alt="Percona Server" /><br />
      <strong>Percona</strong><br />
      <sub>Server / XtraDB</sub>
    </td>
    <td align="center" width="150">
      <img src="docs/images/databases/postgresql.svg" width="48" height="48" alt="PostgreSQL" /><br />
      <strong>PostgreSQL</strong><br />
      <sub>12+</sub>
    </td>
    <td align="center" width="150">
      <img src="docs/images/databases/mssql.svg" width="48" height="48" alt="SQL Server" /><br />
      <strong>SQL Server</strong><br />
      <sub>2019, 2022+</sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="150">
      <img src="docs/images/databases/oracle.svg" width="48" height="48" alt="Oracle DB" /><br />
      <strong>Oracle DB</strong><br />
      <sub>19c, 21c, 23ai</sub>
    </td>
    <td align="center" width="150">
      <img src="docs/images/databases/clickhouse.svg" width="48" height="48" alt="ClickHouse" /><br />
      <strong>ClickHouse</strong><br />
      <sub>23+ / 26+</sub>
    </td>
    <td align="center" width="150">
      <img src="docs/images/databases/redis.svg" width="48" height="48" alt="Redis" /><br />
      <strong>Redis</strong><br />
      <sub>6.x, 7.x, 8.x</sub>
    </td>
    <td align="center" width="150">
      <img src="docs/images/databases/valkey.svg" width="48" height="48" alt="Valkey" /><br />
      <strong>Valkey</strong><br />
      <sub>7.2+, 8.x</sub>
    </td>
    <td align="center" width="150">
      <img src="docs/images/databases/sqlite.svg" width="48" height="48" alt="SQLite" /><br />
      <strong>SQLite</strong><br />
      <sub>3.x (File &amp; WAL)</sub>
    </td>
  </tr>
</table>

---

## Screencasts

Two short tours of **dbtop** on a server running MySQL, PostgreSQL, and Redis. Watch them with step-by-step chapters on [dbtop.nuevvo.com](https://dbtop.nuevvo.com/#screencasts).

### Desktop (`134×38` terminal)
Start on the MySQL tab, switch to PostgreSQL (`]`), open a full query (`f`), drag a border to resize the windows, and open the help (`?`).

![dbtop desktop screencast](docs/screenshots/dbtop-desktop-preview.gif)

*Also available as [MP4](docs/screenshots/dbtop-desktop-preview.mp4).*

### Mobile Portrait (Pixel 10, Termius over SSH)
**dbtop** opens on **Active Threads**, with the engine shown in the header (`[1/3] MySQL`); double-tap the tab bar (or press `Tab`) to move through **System vs. DB**, **QPS & History**, **DB Users**, **Slow Queries** and the **Error Log**, one window at a time.

<img alt="dbtop mobile screencast on a Pixel 10" src="docs/screenshots/dbtop-mobile-preview.gif" width="320" />

*Also available as [MP4](docs/screenshots/dbtop-mobile-preview.mp4).*

---

## Screenshots

### PostgreSQL
![dbtop PostgreSQL](docs/screenshots/dbtop-postgres.png)

### Redis / Valkey
![dbtop Redis](docs/screenshots/dbtop-redis.png)

### SQLite File & Process Inspector
![dbtop SQLite](docs/screenshots/dbtop-sqlite.png)

### Microsoft SQL Server (with Blocked Sessions & Lock Tree)
![dbtop SQL Server](docs/screenshots/dbtop-mssql.png)

### Oracle Database
![dbtop Oracle DB](docs/screenshots/dbtop-oracle.png)

### ClickHouse
![dbtop ClickHouse](docs/screenshots/dbtop-clickhouse.png)

### FreeBSD 14.5-RELEASE
![dbtop FreeBSD](docs/screenshots/dbtop-freebsd.png)

### Tablet / Medium Mode (`80–114` columns)
![dbtop Tablet](docs/screenshots/dbtop-tablet.png)

### Mobile Portrait Mode (`<80` columns)
![dbtop Mobile Portrait](docs/screenshots/dbtop-mobile.png)

---

## Features

### Supported Engines
| Engine | Flag | What's Monitored |
| :--- | :--- | :--- |
| **MySQL** (5.x, 8.x, 9.x) | `--mysql` | `SHOW FULL PROCESSLIST`, QPS/Net/KeyCache, Braille history graph, `EXPLAIN`, `KILL`, InnoDB status, `GLOBAL VARIABLES`, `Com_*` summary, replication lag, per-user stats (`performance_schema`), slow digests, `performance_schema.error_log` / `log_error` |
| **MariaDB** (10.3+, 11.x) | `--mysql` | Full support including `USER_STATISTICS` (`userstat=ON`), `SHOW SLAVE STATUS`, and `log_error` tailing |
| **Percona Server** | `--mysql` | Automatic Percona flavor detection, `USER_STATISTICS`, and full MySQL-compatible monitoring |
| **PostgreSQL** | `--postgres` | `pg_stat_activity`, `pg_stat_database` (TPS & buffer hit %), `EXPLAIN`, `pg_terminate_backend`, `pg_stat_statements`, `pg_settings`, recovery/replica lag, `pg_current_logfile()`, multi-PID CPU/RAM aggregation |
| **Redis / Valkey** | `--redis` | `INFO ALL` (ops/sec, hit %, net I/O, replication), `CLIENT LIST`, `CLIENT KILL ID`, `SLOWLOG GET`, `CONFIG GET *`, `cmdstat_*` summary |
| **SQLite** | `--sqlite <path>` | Read-only file & WAL size/growth tracking, OS PIDs holding the `.db`/`-wal`/`-shm` files open (`/proc/*/fd` on Linux, `fstat` on BSD), table/index row counts, and `PRAGMA` inspection |
| **SQL Server** | `--mssql` | `sys.dm_exec_sessions` / `sys.dm_exec_requests`, blocking session lock tree, Batch Requests/sec & Buffer Cache Hit %, `sys.dm_exec_query_stats`, `xp_readerrorlog`, `sys.dm_exec_query_plan` (`EXPLAIN`), `KILL`, `sys.configurations` |
| **Oracle DB** | `--oracle` | `v$session` + `v$sql` (including `blocking_session` lock tree), `v$sysstat`, `v$diag_alert_ext`, `DBMS_XPLAN.DISPLAY_CURSOR` (`EXPLAIN`), `ALTER SYSTEM KILL SESSION`, `v$parameter` |
| **ClickHouse** | `--clickhouse` | `system.processes`, `system.events` / `system.metrics`, `system.query_log`, `system.text_log`, `EXPLAIN`, `KILL QUERY`, `system.settings` |

### TUI & Controls
- **Multi-Database Tabs:** When several engines run on the same host, **dbtop** opens straight into a tab bar at the top—one tab per engine—connecting to each on demand and polling only the active tab. Switch with `[`/`]`, `←`/`→`, or a mouse click on desktop, or tap the header (`[1/3] MySQL`) on mobile. SQLite is the exception: since it needs a file path, `--sqlite <path>` opens it on its own, in a single view without tabs.
- **Braille Line Graph:** 2×4 Unicode Braille dot-matrix throughput history graph.
- **Mouse Border Resizing:** Drag the border between **Active Threads** and the bottom row (or between the top row and **Active Threads**) to resize windows live. Press `=` to reset.
- **Independent Per-Panel Scrolling:** Mouse wheel scrolls whichever panel you hover over; `↑`/`↓`/`j`/`k`/`PgUp`/`PgDn` scroll whichever panel is focused.
- **Wrapped Full Query & Unclamped `EXPLAIN`:** Long SQL queries wrap cleanly in the `f` Full Query modal, and `e` (`EXPLAIN`) automatically switches to vertical `\G`-style rows with comma/space wrapping when columns exceed the terminal width.
- **Text Selection & Clipboard Copy:** Press `y` to copy the selected query via OSC 52, press `m` to toggle mouse capture off/on for normal mouse selection, or hold `Shift`+Drag anytime.
- **Blocked Sessions & Lock Tree (`L`):** Automatically flags blocked sessions (`WAIT:<id>`) and blockers (`BLOCKER(<n>)`) inline in `# Active Threads` with a `[N LOCKED - L:Locks]` badge, and opens a dedicated `L` Lock Tree modal (and `-b` batch section) across PostgreSQL (`pg_blocking_pids()`), MySQL/Percona, MariaDB, SQL Server, and Oracle DB.
- **Contextual Action Hints:** Displays `f:Full query  e:Explain  L:Locks  y:Copy  K:Kill` at the bottom-right of `# Active Threads`, keeps global shortcuts visible in the bottom-right footer, and shows a mobile-only `Tab or 2x-tap: Switch Window` hint in portrait mode (`<80` columns) where tapping/double-tapping in mobile terminals (e.g., Termius on Android/iOS) switches between windows.
- **Batch Mode (`-b`):** Print a single clean snapshot to stdout and exit (great for scripts/cron), including **Blocked Sessions / Lock Waits** and the **Slow / Heavy Queries** digests (`Count`, `AvgMs`, `MaxMs`, `RowsExam`, and the full, untruncated `Digest`) when there are any.

---

## Dashboard Windows & Optional Enrichment

`dbtop` works out of the box with zero database configuration, and automatically unlocks richer metrics when optional server features are enabled:

1. **`# System vs. DB`**
   - Compares system-wide CPU, RAM, Swap, Load Average, and Uptime against the database server's own CPU %, RSS memory, and OS thread count. On Linux these come from `/proc`, which also provides the database's disk I/O; on BSD they come from `sysctl`, `ps`, and the system's swap tools.
   - For multi-process engines like **PostgreSQL**, resource usage is aggregated across all worker PIDs. For **SQLite**, it tracks the PIDs currently holding the database file open.
   - *Augment (Linux):* Run `dbtop` as `root` (or the DB OS user) to also read `/proc/<pid>/io` for live disk read/write rates.

2. **`# dbtop`**
   - Displays the `dbtop` version, release date, repository link, and live/paused refresh interval.

3. **`# Throughput & History`**
   - Shows engine flavor/version, hostname, live & average QPS/TPS/ops-per-sec, running vs. connected threads, network I/O, cache hit ratio, replication lag, and a high-precision Unicode Braille line graph.

4. **`# Active Threads`**
   - Displays live connections and running queries (`SHOW FULL PROCESSLIST` on MySQL/MariaDB/Percona, `pg_stat_activity` on PostgreSQL, `sys.dm_exec_sessions` on SQL Server, `v$session` on Oracle DB, `system.processes` on ClickHouse, `CLIENT LIST` on Redis/Valkey, or the processes holding the file open on SQLite).
   - Supports live filtering (`u`/`d`/`h`), sorting (`o`/`O`), hiding sleeping threads (`i`), full query view (`f`), `EXPLAIN` (`e`), `KILL` (`K`/`x`), and the lock tree (`L`).
   - Blocked sessions show `WAIT:<id>` and their blockers `BLOCKER(<n>)` in the `State` column, with a `[N LOCKED - L:Locks]` badge in the window title.

5. **`# DB Users`**
   - Summarizes active vs. total connections (`Act/T`), QPS, and RAM/CPU per database user.
   - *Default:* Aggregates live connections from the active process/client list.
   - *Augment (MySQL / Percona):* With `performance_schema = ON`, `dbtop` automatically pulls per-user **QPS** and **RAM usage** from `performance_schema.memory_summary_by_user_by_event_name` and `events_statements_summary_by_user_by_event_name`.
   - *Augment (MariaDB / Percona):* With `userstat = ON` (`SET GLOBAL userstat = 1;`), `dbtop` pulls per-user **QPS** and **CPU time** from `information_schema.USER_STATISTICS`.
   - *SQLite:* Displays `.db` file size, `-wal` file size, `journal_mode`, and total page memory.

6. **`# Slow / Heavy Queries`**
   - Highlights the heaviest or slowest queries on the server.
   - *Default:* Shows live queries exceeding `--slow` (default `10s`), or Redis `SLOWLOG GET`.
   - *Augment (MySQL / MariaDB / Percona):* With `performance_schema = ON`, `dbtop` automatically switches to historical **query digests** (`events_statements_summary_by_digest`) ranked by total wait time, showing execution count and average latency.
   - *Augment (PostgreSQL):* Installing the `pg_stat_statements` extension (`CREATE EXTENSION pg_stat_statements;`) unlocks historical slow query digests ranked by `total_exec_time`.
   - *SQL Server / Oracle DB / ClickHouse:* Reads `sys.dm_exec_query_stats`, `v$sql`, and `system.query_log` respectively.
   - *SQLite:* Lists tables and indexes from `sqlite_master` with live row counts.

7. **`# Error Log`**
   - Shows the most recent server warnings and errors without leaving the TUI.
   - *MySQL 8.0.22+ (local or remote):* Automatically queries `performance_schema.error_log` over SQL when `performance_schema = ON`, so it works even over remote TCP connections.
   - *Older MySQL / MariaDB / Percona:* Tails the local `log_error` file directly when `dbtop` has filesystem read access (e.g., running as `root`).
   - *PostgreSQL:* Uses `pg_current_logfile()` when `logging_collector = on`, or automatically falls back to `log_directory`, `/var/log/postgresql`, and `/var/log/pgsql` (such as default Debian/Ubuntu installs).
   - *Redis / Valkey:* Reads `CONFIG GET logfile` (or `/var/log/redis/redis-server.log` / `/var/log/valkey/valkey-server.log`) when configured, or notes stdout/syslog logging.
   - *SQL Server:* Reads `xp_readerrorlog`, or falls back to `/var/opt/mssql/log/errorlog`.
   - *Oracle DB:* Reads the alert log through `v$diag_alert_ext`.
   - *ClickHouse:* Reads `system.text_log`, or falls back to `/var/log/clickhouse-server/`.

---

## Requirements

- **Supported Operating Systems:**
  - **Linux:** `x86_64` (`amd64`) and `arm64` (`aarch64`) — uses `/proc` for system and database process metrics.
  - **FreeBSD:** `13.0+`, `14.x`, `15.x` (`amd64` / `arm64`) — uses `sysctl`, `swapinfo`, `ps`, and `fstat`.
  - **OpenBSD:** `7.4+` (`amd64` / `arm64`) — uses `sysctl`, `vmstat`, `swapctl`, `ps`, and `fstat`.
  - **NetBSD:** `10.0+` (`amd64`) — uses `sysctl`, `vmstat`, `swapctl`, `ps`, and `fstat`. *(Note: `netbsd/arm64` is not currently built because `modernc.org/sqlite` does not support `netbsd/arm64`.)*
- **Runtime dependencies:** None.
- **Zero-Config Local Authentication (when run as `root` / `sudo dbtop`):**
  - *MySQL / MariaDB / Percona:* Automatically inherits `[client]` credentials from `~/.my.cnf` or `~/.mytop` without leaking them into other engines.
  - *PostgreSQL:* Automatically handles `peer` authentication on the local Unix socket (Linux, FreeBSD, and OpenBSD) by temporarily adopting the target OS user (e.g. `postgres`) to open the socket, then restoring `root` for system metrics and log access (with TCP `127.0.0.1:5432` fallback).
  - *Redis / Valkey:* Automatically reads `requirepass` from `/etc/redis/redis.conf`, `/etc/redis.conf`, `/etc/valkey/valkey.conf`, or `/etc/valkey.conf` when no `-p` / `--password` flag is provided.
- **Credentials for SQL Server, Oracle DB, and ClickHouse:** these have no zero-config login, so save them in `~/.dbtop.conf` (see [Configuration Files](#configuration-files)) and auto-detected tabs will use them, or pass them along with the engine flag, e.g. `dbtop --mssql -u sa --prompt`. Defaults when omitted: SQL Server `sa` / `master` on port `1433`, Oracle DB `system` / service `ORCL` on port `1521`, ClickHouse `default` / `default` on port `9000`.
- **Remote SQL Server connections** are encrypted and the server's certificate is verified. SQL Server's default self-signed certificate doesn't pass that check; if you trust the server and the network, use `--trust-cert` (or `trust_cert=true` in the `[mssql]` section).
- **Optional DB settings for richer metrics:**
  - *MySQL / MariaDB:* `performance_schema=ON` (or `userstat=ON` on MariaDB/Percona) for per-user memory/CPU and slow query digests.
  - *PostgreSQL:* `pg_stat_statements` extension for historical slow query digests.

---

## Usage Guide

### Command Line Options

```bash
# Auto-detect local databases (one tab per engine if several are running)
dbtop

# Target a specific engine directly
dbtop --mysql
dbtop --postgres
dbtop --redis
dbtop --sqlite /var/lib/app/production.db
dbtop --mssql
dbtop --oracle
dbtop --clickhouse

# Connect to a remote server
dbtop --mysql -h db.example.com -P 3306 -u admin --prompt -d myapp

# Batch mode (non-interactive snapshot)
dbtop --mysql -b
```

| Flag | Description |
| :--- | :--- |
| `--mysql` | Connect to MySQL / MariaDB / Percona |
| `--postgres` | Connect to PostgreSQL |
| `--redis` | Connect to Redis / Valkey |
| `--sqlite <path>` | Inspect an SQLite database file (read-only) |
| `--mssql` | Connect to Microsoft SQL Server |
| `--oracle` | Connect to Oracle Database |
| `--clickhouse` | Connect to ClickHouse |
| `-u`, `--user <user>` | Database username |
| `-p`, `--password <pass>` | Database password |
| `--prompt` | Prompt interactively for password |
| `-h`, `--host <host>` | Database host (default: `localhost`) |
| `-P`, `--port <port>` | Database port |
| `-S`, `--socket <path>` | Unix socket path |
| `-d`, `--db <name>` | Database name (service name on Oracle DB) |
| `-s`, `--delay <sec>` | Refresh interval in seconds (default: `1`) |
| `-b`, `--batch` | Batch mode (print once and exit) |
| `-i`, `--idle` | Hide idle (`Sleep`) threads |
| `-o`, `--sort <field>` | Sort by `time`, `user`, `db`, `host`, `id`, `state`, `cmd` |
| `-r` | Reverse sort order |
| `--slow <sec>` | Slow query highlight threshold (default: `10`s) |
| `--long <sec>` | Long query highlight threshold (default: `120`s) |
| `--trust-cert` | SQL Server: accept a remote server's certificate without verifying it |
| `--no-update-check` | Disable background version update check |
| `--version` | Print version and exit |

### Configuration Files

You don't need a configuration file to run `dbtop`—if you're running as `root` on a local server (or already have `~/.my.cnf`), the defaults work out of the box.

When you want to save connection details or customize defaults, `dbtop` reads these files in order (later files override earlier ones, and CLI flags override everything):

#### 1. `~/.my.cnf` (MySQL / MariaDB / Percona standard config)
If you already use the `mysql` CLI without typing a password, `dbtop --mysql` will automatically reuse your `[client]` credentials:

```ini
# Standard section shared with the mysql/mariadb CLI
[client]
user=root
password=mysecretpassword
host=localhost
socket=/var/run/mysqld/mysqld.sock

# Optional: override settings specifically for dbtop (or mytop)
[dbtop]
delay=1
idle=false
```

#### 2. `~/.mytop` (Classic mytop format, MySQL / MariaDB / Percona)
If you're migrating from `mytop`, your existing `~/.mytop` file works without any changes:

```ini
# Flat key=value format (no [section] headers needed)
host=localhost
port=3306
db=mysql
user=myuser
pass=mypassword
delay=1
socket=/var/run/mysqld/mysqld.sock
```

#### 3. `~/.dbtop.conf` or `~/.config/dbtop/config` (All engines)
Use this file for global `dbtop` preferences or per-engine connection defaults. Every engine except SQLite has its own section, used both for auto-detected tabs and when you start `dbtop` with that engine's flag:

```ini
# Global settings applied to every database engine
[dbtop]
delay=1          # Refresh interval in seconds (default: 1)
idle=false       # Set to true to hide sleeping/idle threads on startup
sort=time        # Default sort column: time, user, db, host, id, state, cmd

# Settings used only when connecting to MySQL / MariaDB / Percona
[mysql]
host=localhost
port=3306
user=root
password=mysecretpassword
db=mysql
socket=/var/run/mysqld/mysqld.sock

# Settings used only when connecting to PostgreSQL (--postgres)
[postgres]
host=localhost
port=5432
user=postgres
password=pgsecret
db=postgres

# Settings used only when connecting to Redis / Valkey (--redis)
[redis]
host=127.0.0.1
port=6379
# user=default   # Optional ACL username (Redis 6+)
# password=      # Optional AUTH password

# Settings used only when connecting to SQL Server (--mssql)
[mssql]
host=127.0.0.1
port=1433
user=sa
password=mssqlsecret
db=master
# trust_cert=true   # Accept a remote server's certificate without verifying it

# Settings used only when connecting to Oracle DB (--oracle)
[oracle]
host=127.0.0.1
port=1521
user=system
password=orasecret
db=ORCL          # Service name

# Settings used only when connecting to ClickHouse (--clickhouse)
[clickhouse]
host=127.0.0.1
port=9000
user=default
password=chsecret
db=default
```

### Interactive Keys
| Key | Action |
| :--- | :--- |
| `Tab` / `1`–`6` | Focus panel (or switch tabs in mobile portrait mode) |
| `[` / `]` or `←` / `→` | Switch database engine tab (when multiple engines are running) |
| `z` / `=` | Zoom focused panel full-screen / Reset layout sizes |
| `m` | Toggle mouse capture (for free text selection, or hold `Shift`+Drag) |
| `y` | Copy selected thread's SQL query to clipboard (OSC 52) |
| `↑`/`↓` or `j`/`k` | Select thread or scroll inside focused panel |
| `f` | Show full wrapped SQL query & details for selected thread |
| `e` | Run `EXPLAIN` on selected thread's query (unclamped / `\G` vertical wrap) |
| `K` / `x` | Kill selected thread (with confirmation) |
| `L` | Show Blocked Sessions & Lock Tree (PostgreSQL, MySQL/MariaDB/Percona, SQL Server, Oracle DB) |
| `I` | Show engine status (`INNODB STATUS` / Redis `INFO` / SQLite `PRAGMA`s) |
| `V` | Browse server variables / settings |
| `c` | Show command summary (`Com_*` / `cmdstat_*`) |
| `r` | Reset status counters (`FLUSH STATUS` / `pg_stat_reset()` / `CONFIG RESETSTAT`) |
| `u` / `d` / `h` / `F` | Filter threads by user, database, host / Clear all filters |
| `i` | Toggle hiding idle (`Sleep`) threads |
| `o` / `O` | Cycle sort column / Reverse sort order |
| `s` / `p` | Change refresh interval / Pause live updates |
| `U` | Self-update `dbtop` when a new release is available (SHA-256 verified) |
| `?` | Open Help |
| `q` / `Ctrl+C` | Quit |

---

## Feedback & Issues

Found a bug, have an idea, or want **dbtop** to support another engine? Please use the repository's [GitHub Issues](https://github.com/fevangelou/dbtop/issues) for all feedback, bug reports, feature requests and questions. Search the [existing issues](https://github.com/fevangelou/dbtop/issues?q=is%3Aissue) first; if yours is already there, add your details or a 👍 to it.

A good bug report includes:
- Your operating system (Linux distribution or BSD variant) and version, its architecture (`x86_64` / `arm64`), and the output of `dbtop --version`.
- The database engine and version (e.g. MySQL 8.4, PostgreSQL 16, SQL Server 2022, Redis 7.2), and whether it's local or remote.
- How you ran **dbtop**: the flags you used, and whether you ran it as `root` / `sudo` or as a regular user.
- Your terminal app and size (desktop, tablet or mobile layout), if it's a display issue.
- What you expected and what happened instead, with a screenshot or `dbtop -b` output if it helps. Please remove anything sensitive (hostnames, users, queries) first.

[Open a new issue](https://github.com/fevangelou/dbtop/issues/new)

---

## Third-Party Software

**dbtop** is built in pure Go (`CGO_ENABLED=0`) using the following open-source libraries and drivers:

- **TUI & Terminal Rendering:**
  - [charmbracelet/bubbletea](https://github.com/charmbracelet/bubbletea) — Elm-architecture terminal UI framework
  - [charmbracelet/lipgloss](https://github.com/charmbracelet/lipgloss) — Declarative terminal styling and layout
  - [charmbracelet/x/term](https://github.com/charmbracelet/x/term) — Terminal size and raw-mode helpers
- **Database Drivers (Pure Go):**
  - [go-sql-driver/mysql](https://github.com/go-sql-driver/mysql) — MySQL / MariaDB / Percona driver
  - [jackc/pgx/v5](https://github.com/jackc/pgx) — PostgreSQL driver
  - [redis/go-redis/v9](https://github.com/redis/go-redis) — Redis / Valkey client
  - [modernc.org/sqlite](https://gitlab.com/cznic/sqlite) — Pure-Go SQLite driver
  - [microsoft/go-mssqldb](https://github.com/microsoft/go-mssqldb) — Microsoft SQL Server driver
  - [sijms/go-ora/v2](https://github.com/sijms/go-ora) — Pure-Go Oracle Database driver
  - [ClickHouse/clickhouse-go/v2](https://github.com/ClickHouse/clickhouse-go) — ClickHouse native driver
- **System Metrics (Linux & BSD):**
  - [golang.org/x/sys](https://cs.opensource.google/go/x/sys) — Low-level `unix` syscalls and BSD `sysctl`

---

## License

dbtop is released under the [GNU General Public License v3.0 (GPL-3.0)](LICENSE).

## Credits

Made by [Nuevvo](https://nuevvo.com). Follow Nuevvo on [X](https://x.com/nuevvo) and [Facebook](https://www.facebook.com/nuevvo).

Copyright © 2010 - 2026 Nuevvo Webware P.C.
