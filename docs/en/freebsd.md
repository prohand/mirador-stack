# FreeBSD agent

On FreeBSD, `mirador-agent` runs as an rc.d service, under an unprivileged account. It follows the same rules as on Linux:
it **opens no port**, **runs no command** received from the server and only sends its data over HTTPS.

## Supported systems

- FreeBSD 14 and 15. Every change to the agent is tested on 14.5 and 15.1, in real VMs. FreeBSD 13 should work, but it
  isn't tested.
- Processors: amd64 and arm64. 32-bit ARMv7 isn't supported.
- Physical machine, VM, or jail with its own network stack (VNET).

<a id="installation-one-command"></a>
## Installing the agent

Mirador writes a command, which you paste on the machine. You need `curl` first (`pkg install curl`): `fetch`, the tool in
the base system, can't send the token in a header, and a token in the address would end up in the server logs.

1. In Mirador, open *Machines › Add a machine*, keep “Linux, Windows or FreeBSD machine” and create the install command.
2. On the machine, **as root** (sh or csh), paste the FreeBSD command shown.
3. Approve the machine in *Machines › To approve*.

The command looks like this:

```sh
curl -fsSL https://mirador.example.org:9440/api/agent/v1/install/freebsd -o mirador-agent-install-freebsd.sh
env MIRADOR_JETON=mirador_enrol_… sh mirador-agent-install-freebsd.sh --serveur https://mirador.example.org:9440
```

Here's what the script does:

1. It downloads `mirador-agent` for your processor from your server, with the token in a header, and checks its SHA-256
   hash.
2. It creates the `mirador-agent` system account, with no password and no shell.
3. It copies the binary to `/usr/local/sbin/mirador-agent`. The file belongs to root, so the agent can't change it.
4. It writes the configuration to `/usr/local/etc/mirador-agent/agent.conf`, which belongs to root and which the agent can
   read. The token goes in `/var/db/mirador-agent/`, reserved for the agent.
5. It checks the configuration under the agent's account.
6. It writes the `/usr/local/etc/rc.d/mirador_agent` service, enables it (`sysrc mirador_agent_enable=YES`) and starts it.

The script accepts these options:

| Option | Effect |
|---|---|
| `--nom` | Names the machine. |
| `--site`, `--env` | Suggests a site and a type. |
| `--sans-logs`, `--sans-metriques` | Doesn't send the logs, or doesn't send the metrics. |
| `--avec-logs`, `--avec-metriques` | Undoes one of those two choices. |
| `--ca FILE` | Accepts the certificate of an internal authority. |
| `--proxy URL` | Goes out through a proxy (see [agents.md](agents.md#proxy)). |
| `--binaire FILE` | Installs a file you've already downloaded. |
| `--sha256 HASH` | Refuses a binary with a different hash. |
| `--afficher-config` | Shows the configuration and stops. |
| `--desinstaller` | Uninstalls the agent. |
| `--langue fr\|en` | Sets the language of the messages. |

When you run the script again, it keeps the current choices and the settings you added by hand in `agent.conf`.

## Service

The service starts the agent through `daemon(8)`, under the `mirador-agent` account. If the agent stops, it's started again
after 10 seconds. Its messages go to syslog with the `mirador-agent` tag, so you'll find them in `/var/log/messages`.

```sh
service mirador_agent status
service mirador_agent restart
grep mirador-agent /var/log/messages | tail -30
/usr/local/sbin/mirador-agent -une-fois -config /usr/local/etc/mirador-agent/agent.conf   # what would be sent
/usr/local/sbin/mirador-agent -diagnostic -config /usr/local/etc/mirador-agent/agent.conf   # link to the server
```

## What is collected

The metrics have the same names as on Linux, so that dashboards and rules work for both. The agent reads everything with
`sysctl`, `getfsstat` and `statfs`, without running any external program and without root rights.

| Metric | Source |
|---|---|
| `node_cpu_seconds_total{cpu, mode}` (user, nice, system, irq, idle) | `kern.cp_times` |
| `node_load1/5/15` | `vm.loadavg` |
| `node_boot_time_seconds`, `node_time_seconds` | `kern.boottime` and the clock |
| `node_memory_MemTotal/MemFree/MemAvailable_bytes` | `hw.physmem` and the free pages. Available memory counts free, inactive and laundry pages. |
| `node_memory_SwapTotal/SwapFree_bytes` | `vm.swap_info` |
| `node_filesystem_size/free/avail_bytes`, `files`, `files_free`, `readonly` | `getfsstat` for the list, `statfs` for the current figures. File systems such as devfs, tmpfs, nullfs and procfs are ignored. |
| `node_network_*` (bytes, packets, errors, drops, state, speed) | `net.link.generic.ifdata`. Loopback, pflog, pfsync, enc, epair, bridge, tap and tun interfaces are ignored. |
| `node_uname_info{sysname="FreeBSD", release, version}` | `uname` |

You can adjust the noise thresholds and the exclusions in *Machines › Agent configuration*, as on Linux.

Some of the Linux agent's features don't exist on FreeBSD yet: disk activity, temperatures, SMART, ZFS pool state, pf
firewall, rc.d services, pending package updates, certificates, Docker, processes, open ports, IPAM, live view, automatic
updates, and the "process" and "ping" checks.

**For logs**, the agent reads `/var/log/messages` every 2 seconds and follows the rotation done by `newsyslog`. With
FreeBSD's default settings, everyone can read this file. In each line, `ident` is the program name, for example `sshd`. As
the file doesn't record the level, the agent guesses it from the text (*error*, *warning*…). The noise and masking filters
are the same as on Linux.

## Monitoring template

The **FreeBSD** template applies automatically to machines that send `node_uname_info{sysname="FreeBSD"}`. It watches CPU,
load per core, available memory, disk space, inodes, a disk that will be full within 4 days, network errors, reboots and
incoming traffic. Inodes are only watched on UFS, because ZFS has no fixed limit. You can adjust the thresholds per machine
or per group.

## Files

| Path | Content | Rights |
|---|---|---|
| `/usr/local/sbin/mirador-agent` | The agent | root, 0755 |
| `/usr/local/etc/mirador-agent/agent.conf` | The configuration | root:mirador-agent, 0640 |
| `/usr/local/etc/rc.d/mirador_agent` | The service | root, 0555 |
| `/var/db/mirador-agent/` | The machine token, enrolment token, state, buffer and syslog position | mirador-agent, 0700 |

<a id="update-uninstall"></a>
## Updating or uninstalling

**To update**, run the install command again. You don't need a new enrolment token: the script uses the machine's own. The
FreeBSD agent can't update itself yet, because only the Linux builds are signed and published as updates.

**To uninstall**, run `sh mirador-agent-install-freebsd.sh --desinstaller`, then delete the machine in the interface.

## Security

- The FreeBSD binary **isn't signed**, like the Windows one. The script compares it with the hash sent by your server over
  the same HTTPS connection, and with `--sha256` if you gave one. For the strongest check, download
  `mirador-agent-X.Y.Z-freebsd-amd64` and `SHA256SUMS` from the project's releases page, then use `--binaire` and
  `--sha256`.
- The token and the proxy go through a curl configuration file, in a temporary folder reserved for root (0700). They never
  appear on a command line that `ps` can show.
- The agent's files are written with `install -S`, which writes a temporary file and then renames it. Root therefore never
  follows a symbolic link planted in `/var/db/mirador-agent`.
