# FreeBSD agent

`mirador-agent` also runs on FreeBSD, as an rc.d service. Same rules as on
Linux: it **opens no port**, **runs no order** received from the server,
runs under an unprivileged account and only sends over HTTPS.

## Supported systems

- FreeBSD 14 and 15 (tested on every agent change: 14.5 and 15.1, in a
  real CI VM); 13 should work, untested.
- amd64 and arm64. No 32-bit ARMv7.
- Physical machine, VM, or jail with its own network stack (VNET).

## Installation (one command)

In mirador: *Machines › Add › Linux, Windows or FreeBSD machine*, create the
installation command, then on the FreeBSD machine, **as root** (sh or csh),
paste the FreeBSD command shown. It looks like:

```sh
curl -fsSL https://mirador.example.org:9440/api/agent/v1/install/freebsd -o mirador-agent-install-freebsd.sh
env MIRADOR_JETON=mirador_enrol_… sh mirador-agent-install-freebsd.sh --serveur https://mirador.example.org:9440
```

Then approve the machine in *Machines › Pending approval*.

`curl` is required (`pkg install curl`): `fetch`, the base system tool,
cannot send the token in a header (putting it in the URL would show it in
the server logs).

The script:

1. downloads `mirador-agent` (FreeBSD, amd64 or arm64) from your server,
   with the token in a header, and checks its SHA-256 fingerprint;
2. creates the `mirador-agent` system account (no password, no shell);
3. copies the binary to `/usr/local/sbin/mirador-agent` (root: the agent
   cannot change it);
4. writes `/usr/local/etc/mirador-agent/agent.conf` (root, readable by the
   agent) and the token in `/var/db/mirador-agent/` (agent only);
5. checks the configuration under the agent account;
6. writes the `/usr/local/etc/rc.d/mirador_agent` service, enables it
   (`sysrc mirador_agent_enable=YES`) and starts it.

Options: `--nom`, `--site`, `--env`, `--sans-logs`, `--sans-metriques`,
`--ca FILE` (internal authority), `--proxy URL` (outgoing proxy, see
[agents.md](agents.md#proxy)), `--binaire FILE` (install an already
downloaded file), `--sha256 FINGERPRINT` (refuse a binary with another
fingerprint), `--afficher-config`, `--desinstaller`, `--langue fr|en`.
Running the script again keeps the current choices (`--avec-logs`,
`--avec-metriques` to undo them) and the settings added by hand in
`agent.conf`.

## Service

The service starts the agent through `daemon(8)`: restarted 10 s after a
stop, under the `mirador-agent` account, its messages in syslog (tag
`mirador-agent`, so in `/var/log/messages`).

```sh
service mirador_agent status
service mirador_agent restart
grep mirador-agent /var/log/messages | tail -30
/usr/local/sbin/mirador-agent -une-fois -config /usr/local/etc/mirador-agent/agent.conf   # what would be sent
/usr/local/sbin/mirador-agent -diagnostic -config /usr/local/etc/mirador-agent/agent.conf   # link to the server
```

## What is collected

Same metric names as on Linux: dashboards and rules work for both.
Everything is read with `sysctl`, `getfsstat` and `statfs`, without external
programs or root rights.

| Metric | Source |
|---|---|
| `node_cpu_seconds_total{cpu, mode}` (user, nice, system, irq, idle) | `kern.cp_times` |
| `node_load1/5/15` | `vm.loadavg` |
| `node_boot_time_seconds`, `node_time_seconds` | `kern.boottime`, clock |
| `node_memory_MemTotal/MemFree/MemAvailable_bytes` | `hw.physmem`, free pages; available = free + inactive + laundry |
| `node_memory_SwapTotal/SwapFree_bytes` | `vm.swap_info` |
| `node_filesystem_size/free/avail_bytes`, `files`, `files_free`, `readonly` | `getfsstat` (list) and `statfs` (current figures); devfs, tmpfs, nullfs, procfs… ignored |
| `node_network_*` (bytes, packets, errors, drops, state, speed) | `net.link.generic.ifdata` (loopback, pflog, pfsync, enc, epair, bridge, tap, tun ignored) |
| `node_uname_info{sysname="FreeBSD", release, version}` | `uname` |

Noise thresholds and exclusions: adjustable in *Settings › Agent
configuration*, as on Linux.

Not (yet) on FreeBSD: disk activity, temperatures, SMART, ZFS (pool
state), pf firewall, rc.d services, pending package updates, certificates,
Docker, processes, open ports, IPAM, live check, automatic updates, "process" and "ping" checks.

**Logs**: `/var/log/messages` (world-readable with FreeBSD's default
settings), read every 2 s; rotation by `newsyslog` is followed. BSD syslog
format: `ident` = program (e.g. `sshd`), level guessed from the text
(*error*, *warning*…) since the file does not record it. Same noise and
masking filters as on Linux.

## Monitoring template

The **FreeBSD** template applies to machines sending
`node_uname_info{sysname="FreeBSD"}`. Rules (thresholds adjustable per
machine or per group): CPU, load per core, available memory, disk space,
inodes (UFS only: ZFS has no fixed limit), disk full within 4 days,
network errors, reboot, incoming traffic.

## Files

| Path | Content | Rights |
|---|---|---|
| `/usr/local/sbin/mirador-agent` | agent | root, 0755 |
| `/usr/local/etc/mirador-agent/agent.conf` | configuration | root:mirador-agent, 0640 |
| `/usr/local/etc/rc.d/mirador_agent` | service | root, 0555 |
| `/var/db/mirador-agent/` | token, enrolment token, state, buffer, syslog position | mirador-agent, 0700 |

## Update, uninstall

- **Update**: run the installation command again (no enrolment token
  needed once the machine is enrolled: the script uses the machine token).
  No automatic update on FreeBSD for now: only Linux builds are signed and
  published as updates.
- **Uninstall**: `sh mirador-agent-install-freebsd.sh --desinstaller`, then
  remove the machine in the interface.

## Security

- The FreeBSD binary **is not signed** (as on Windows). The script compares
  it with the fingerprint sent by your server in the same HTTPS connection,
  and with `--sha256` if given. Safest check: download
  `mirador-agent-X.Y.Z-freebsd-amd64` and `SHA256SUMS` from the project's
  releases page, then `--binaire` + `--sha256`.
- The token and the proxy go through a curl configuration file (root 0700
  temporary folder): never on a command line visible in `ps`.
- The agent files are written with `install -S` (temporary file, then
  rename): a symbolic link planted in `/var/db/mirador-agent` is never
  followed by root.
