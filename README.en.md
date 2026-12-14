English | [简体中文](README.md)

# Panel — Lightweight Linux Server Management Panel

[![License: GPL-3.0](https://img.shields.io/badge/License-GPL--3.0-blue.svg)](LICENSE)
[![Fully Open Source](https://img.shields.io/badge/Fully%20Open%20Source-100%25-brightgreen.svg)](https://github.com/moer9618/mpanel)

Go backend + vanilla HTML/CSS/JS frontend (no frameworks, no build step),
single-binary deployment, supporting mainstream Linux distros:
Debian/Ubuntu (apt), Rocky/AlmaLinux/CentOS/Fedora (dnf/yum), Alpine (apk).

**Fully open source**: All code is public on GitHub under the GPL-3.0
license — use it, modify it, and contribute.

![Login](docs/login.png)

![Dashboard](docs/dashboard.png)

> **Project status**: This project is in early development with rapid
> iteration and may contain undiscovered bugs. Please evaluate it in a
> non-production environment first, and back up your data before
> deploying to production.
>
> **Development note**: This project was primarily developed with the
> assistance of [Devin](https://devin.ai) (Cognition AI) powered by the SWE-2 Flash model;
> human developers were responsible for requirements, key decisions,
> and testing.

## Features

- **System monitor**: real-time CPU/memory/disk/network charts, process
  management, systemd service management
- **Project hosting**: HTML / Python / Node.js / Go / Java / reverse
  proxy / custom — multi-version SDKs, process supervision, nginx sites,
  SSL (acme.sh), WAF, access stats, backups
- **Docker**: one-click install, container/image/network/volume
  management, Compose orchestration
- **Databases**: MySQL / PostgreSQL / MongoDB / Redis — online queries,
  import/export, scheduled backups
- **Cron jobs**: cron expressions, custom commands, run history,
  database backups
- **Software store**: apt/dnf/yum/apk mapped per distro —
  install/uninstall/version switching, mirror switching
- **Security**: firewall (ufw/firewalld), fail2ban, SSH hardening,
  global WAF, persisted login rate-limiting, audit log
- **File manager**: upload/download, online editing, compress/extract,
  recycle bin, share links
- **Misc**: web terminal (PTY + VT100 emulator), command execution,
  system update, one-click upgrade

## Installation

### One-line script

```bash
wget -O install.sh https://api.roun.cn/panel/install.sh && sudo bash install.sh
```

Auto-detects the package manager: Debian/Ubuntu → apt,
Rocky/AlmaLinux/Fedora → dnf, CentOS 7 → yum, Alpine → apk.
Installs a systemd service and generates a random admin password.

Custom binary URL / GitHub Release install:

```bash
PANEL_BIN_URL=https://example.com/panel-linux-amd64 bash install.sh
PANEL_REPO=owner/name PANEL_TAG=v1.0.0 bash install.sh
```

### Manual deployment

Requires **Go 1.24+**, Linux only.

The frontend's only external dependency is ECharts (already vendored,
no CDN needed). If `web/vendor/echarts.min.js` is missing:

```bash
curl -L -o web/vendor/echarts.min.js "https://cdn.jsdelivr.net/npm/echarts@5.5.1/dist/echarts.min.js"
```

```bash
go mod tidy
go build -o panel .
./panel                      # default 127.0.0.1:8080
./panel -addr 0.0.0.0:8080   # listen on all interfaces (use with proxy/firewall)
./panel -file-root /var/www  # set file manager root
./panel -mode dev            # dev mode (or via config file)
```

### Configuration

Located at `~/.config/panel/config.json` (mode 600):

```json
{
  "listen": "127.0.0.1:8080",
  "file_root": "/home/youruser",
  "mode": "prod",
  "db_path": "~/.config/panel/panel.db",
  "lang": "en"
}
```

- `"mode": "dev"` — auto-creates `admin / admin` on first start, for development
- `"mode": "prod"` (default) — generates a random admin password and prints it once
- `sec_path` (security entrance) is **not in this file** — auto-generated
  randomly on first deploy and stored in the database; change it later in
  the web UI under Settings. All requests must carry the `/<sec_path>/`
  prefix to reach the panel; unauthorized access returns a decoy status
  code, hiding the panel from scanners

Data (users, JWT secret, projects, cron jobs, audit log, login rate-limit
state, etc.) is stored in SQLite `panel.db` (GORM + glebarez/sqlite, pure
Go driver, no CGO).

### systemd unit example

```ini
[Unit]
Description=Server Panel
After=network.target

[Service]
ExecStart=/usr/local/bin/panel -addr 127.0.0.1:8080
Restart=always
User=root

[Install]
WantedBy=multi-user.target
```

## Development

```bash
go build ./...           # build
go vet ./...             # static analysis
gofmt -l internal/       # format check (should print nothing)
go test ./internal/...   # unit tests (16 packages covered)
node --check web/js/*.js # frontend syntax check
node web/test/i18n.test.mjs  # i18n dictionary consistency check
```

## Technical notes

- Routing: Go `http.ServeMux` method patterns; frontend embedded via `go:embed`
- Metrics: `gopsutil/v4` (reads /proc, /sys across distros)
- Process CPU%: dual-sample `/proc/[pid]/stat` delta; project processes
  tagged via `PANEL_PROJECT` env var
- Database: SQLite (glebarez/sqlite, pure Go), GORM ORM
- Terminal: `creack/pty` + `coder/websocket`; `term.js` is a ~400-line
  VT100 subset emulator
- File sandbox: `os.Root` + `openat2`/`RESOLVE_BENEATH` kernel-level
  escape prevention; lexical checks as fallback
- nginx config: programmatically generated (sites/WAF/proxy/SSL), backed
  up before write, validated with `nginx -t`, rolled back on failure
- SSH config: same policy (backup + `sshd -t` + auto-rollback, prevents
  lockout)
- Package management: unified abstraction over apt/dnf/yum/apk;
  `sh -c` command construction is injection-hardened
- WAF/GeoIP: pure-Go rule engine; GeoIP uses the free db-ip.com country
  database (CSV → nginx geo format + binary-searched IP ranges)

## Acknowledgments

Thanks to [Devin](https://devin.ai) (Cognition AI) for providing free
AI coding models that let every developer turn ideas into working
software at lower cost and higher efficiency.
Most of this project's code was generated with the assistance of an AI
coding agent powered by the SWE-2 Flash model, with human developers
responsible for requirements, decisions, and quality assurance.
