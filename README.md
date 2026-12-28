# mirador-stack

**English** · [Français](README.fr.md)

Lightweight monitoring for Linux, Windows and FreeBSD machines, written in Go: metrics, logs,
alerts, notifications and dashboards in **one small server**, fed by agents
that **open no port**.

From a homelab of 5 machines to a company fleet of about 1,500 (one
organization; no multi-tenant mode). See [Limits](#limits).

```
machines (mirador-agent) ──HTTPS, push──▶ mirador-server ──▶ web interface
                                          (metrics, logs,      (2FA)
                                           alerts, notifications)
```

## Why

- **One server** instead of five (time-series database, log store, dashboards,
  alert engine, alert router). Default memory budget: **< 256 MiB**.
- **Agents never listen** and never receive commands: their remote
  configuration is typed and checked (no shell, no script).
- **Signed updates** (Ed25519) for agents and server, imported from the web
  interface; the private key never touches the server.
- **Secure by default**: mandatory 2FA, Argon2id passwords, strict CSP,
  encrypted secrets and backups, audit log.

## Features

- Enrolment by one-time token, approved in the interface.
- Metrics (Prometheus TSDB, PromQL) and logs (journald, Docker, Windows
  event logs; syslog through the LAN collector).
- Editable dashboards, query help, log search, blocked-traffic map.
- Alert rules in PromQL: silences, maintenance windows, dependencies,
  grouping, **shadow mode** (everything computed, nothing sent).
- Ready-made monitoring templates (applied to what each machine runs).
- Notifications: e-mail, Telegram, ntfy, Gotify, Discord, Slack,
  Microsoft Teams, Matrix, Pushover, generic webhook, Olvid, web push.
- Optional modules (hide what you don't use): Docker, bandwidth,
  SNMP, UniFi, IP address management (DHCP leases from dnsmasq, Pi-hole,
  ISC dhcpd, Kea), LAN collector.
- Prometheus exporters (node_exporter, NUT…) read by the LAN collector.
- Probes: HTTP(S), TCP, ping and DNS, from the server (outside view) or a
  LAN collector; TLS certificate expiry; services found on the LAN
  proposed as probes in one click.
- Hardware: server management cards (iDRAC, iLO, Supermicro, XClarity…
  through Redfish or IPMI, read only), Proxmox Backup Server (last backup
  of each VM / container, datastore space).
- "Unusual for this time of day" bands and change markers (updates,
  restarts) on the charts.
- Public status page (applications, 90-day availability, incidents).
- Single sign-on (OpenID Connect) and accounts limited to a site or group.
- `mirador-agent -diagnostic`: tells why a machine no longer sends (DNS,
  firewall, certificate, token, clock).
- Import of existing Prometheus / vmalert rules.
- Interface in English and French.

## Quick start

You need: a Linux host with Docker, a DNS name pointing to it, ports 443 and
9440 open. Full guide: [docs/en/quickstart.md](docs/en/quickstart.md).

```bash
git clone https://github.com/prohand/mirador-stack.git
cd mirador-stack/deploy/demarrage-rapide
cp .env.exemple .env
nano .env                               # MIRADOR_IMAGE (version), TZ
nano server.conf                        # MIRADOR_TLS_AUTO=your.dns.name
mkdir -p secrets && openssl rand -base64 32 > secrets/mirador_cle
sudo chown 65532:65532 secrets/mirador_cle server.conf
sudo chmod 0400 secrets/mirador_cle server.conf
docker compose up -d
docker logs mirador-server 2>&1 | grep mirador_premier_   # one-time token
```

Then open `https://your.dns.name/first-admin`, create the first account,
and follow the **first-start assistant** (language, time zone, what you use).

Already have a reverse proxy (Caddy, Traefik, nginx, Pangolin)? See
[docs/en/reverse-proxy.md](docs/en/reverse-proxy.md). A ready-made Caddy
setup is in `deploy/demarrage-rapide/avec-caddy/`.

## Two ways to get it

| | Official build | Your own build |
|---|---|---|
| Server image | `ghcr.io/prohand/mirador-server:X.Y.Z` | built from this repository |
| Agent binaries | GitHub Releases, signed by the project | signed with **your** key |
| Trust | project's public key | your public key only |

Both are described in [docs/en/distribution.md](docs/en/distribution.md).

**Project public key** (official build): every release is signed with it.
Compare before pasting it in *Agent updates*:

- key: `ZJMViusTHrxsrOiJVhiPtwyddZ+ay2FO2jDuta7b51I=`
- fingerprint, as shown by the interface: `b16dcfedb63fcc3b`

## Limits

Measured with simulated agents (600 series every 30 s and ~10 log lines
every 30 s each, 70+ alert rules), 0 error in every run. Set the container
size in `.env` (`MIRADOR_MEMOIRE`, `MIRADOR_GOMEMLIMIT`, `MIRADOR_CPUS`):

| Machines | Memory used (max) | CPU (average) | Written to disk | Advised `mem_limit` / `GOMEMLIMIT` / CPUs |
|---|---|---|---|---|
| 50 | 157 MB | ~1 % of a core | ~1.6 GB/day | 300m / 230MiB / 1 (default) |
| 200 | 397 MB | 4 % | ~7 GB/day | 768m / 600MiB / 1 |
| 500 | 838 MB | 11 % | ~13 GB/day | 1536m / 1200MiB / 1 |
| 1,500 | 2.2 GB | 32 % | ~39 GB/day | 4g / 3200MiB / 2 |

The advised sizes keep a margin for the interface, heavy queries and the
storage compaction every 2 hours (not in these 20-minute runs). Keep at
least 64 MiB between `mem_limit` and `GOMEMLIMIT`: Go does not count the
database files loaded in memory, Docker does (the Health page warns). Large
fleets: put the data volume on an SSD, and size the retention (*Settings ›
Data retention*) to your disk. Details: `docs/archives/PROGRES-2026.md` (SPEC § 167).

Agents: Linux (any distribution with systemd: Debian, Ubuntu, RHEL,
Rocky, Fedora, openSUSE…; amd64, arm64, armv7), < 30 MiB of memory;
Windows (Server 2016+, 10, 11; amd64, arm64), installed as a service with
one PowerShell command or an MSI package (GPO, Intune); FreeBSD 14 and 15
(amd64, arm64). See [docs/en/agents.md](docs/en/agents.md).

## Documentation

| Topic | File |
|---|---|
| Quick start | [docs/en/quickstart.md](docs/en/quickstart.md) |
| Reverse proxy | [docs/en/reverse-proxy.md](docs/en/reverse-proxy.md) |
| Official or self-built | [docs/en/distribution.md](docs/en/distribution.md) |
| Agent installation (Linux, Windows, MSI, mass deployment) | [docs/en/agents.md](docs/en/agents.md) |
| Windows agent | [docs/en/windows.md](docs/en/windows.md) |
| FreeBSD agent | [docs/en/freebsd.md](docs/en/freebsd.md) |
| Web interface | [docs/en/web-interface.md](docs/en/web-interface.md) |
| Administration | [docs/en/server-administration.md](docs/en/server-administration.md) |
| Backup and restore | [docs/en/backup-restore.md](docs/en/backup-restore.md) |
| Help pages of the interface | [docs/en/help.md](docs/en/help.md) |
| Translating | [docs/en/translation.md](docs/en/translation.md) |


## Security

Passwords Argon2id, **2FA required**, CSRF protection, strict CSP (no inline
script), login lock-out, read / admin roles, audit log. Per-machine agent
tokens (hashed, revocable, optionally bound to an address, renewed
automatically every 90 days), ingestion quotas. Optional single sign-on
(OpenID Connect).
Secrets and backups encrypted at rest. CI: tests with race detector, fuzzing,
gosec, govulncheck, licence check.

Report a vulnerability: [SECURITY.md](SECURITY.md).

## Licence

mirador-stack is free software: you can redistribute it and/or modify it under
the terms of the GNU General Public License as published by the Free Software
Foundation, either version 3 of the License, or (at your option) any later
version. It comes with no warranty. See [LICENSE](LICENSE).

The generated Olvid gRPC client (`internal/server/notif/olvid/pb/`) is under
AGPL-3.0. Third-party components: [THIRD-PARTY.md](THIRD-PARTY.md).
