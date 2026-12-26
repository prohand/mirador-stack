# Windows agent

`mirador-agent` also runs on Windows, as a service. Same rules as on Linux:
it **opens no port**, **runs no command** received from the server, and only
sends over HTTPS.

## Supported systems

- Windows Server 2016, 2019, 2022, 2025; Windows 10 and 11.
- 64-bit only: amd64 (x64) or arm64.
- One processor group (up to 64 logical processors).

## Install (one command)

In mirador: *Machines › Add › Linux, Windows or FreeBSD machine*, create the install
command, then on the Windows machine, in **PowerShell as administrator**,
paste the Windows command shown. It looks like:

```powershell
$ProgressPreference='SilentlyContinue'; Invoke-WebRequest -UseBasicParsing https://mirador.example.org:9440/api/agent/v1/install/windows -OutFile mirador-agent-install.ps1
$env:MIRADOR_JETON='mirador_enrol_…'; powershell -ExecutionPolicy Bypass -File .\mirador-agent-install.ps1 -Serveur https://mirador.example.org:9440
```

Then approve the machine in *Machines › To approve*.

The script:

1. downloads `mirador-agent.exe` from your server (the one-time token goes in
   a header, never in the address) and checks its SHA-256;
2. copies it to `C:\Program Files\mirador-agent\` (writable by
   administrators only);
3. creates the `mirador-agent` service: automatic (delayed) start, restarted
   after a failure, running as the **virtual account**
   `NT SERVICE\mirador-agent` (no password, no administrator rights);
4. writes `C:\ProgramData\mirador-agent\agent.conf` (read-only for the
   service) and the token in `C:\ProgramData\mirador-agent\donnees\`
   (service and administrators only);
5. checks the configuration, starts the service.

Options: `-Nom` (machine name, default: computer name in lower case),
`-Site`, `-Environnement`, `-SansLogs`, `-SansMetriques`, `-Binaire FILE`
(install a file already downloaded), `-Sha256 HASH` (refuse a binary with
another hash). Running the script again keeps the current choices
(`-AvecLogs`, `-AvecMetriques` to undo them) and the settings added by hand
in `agent.conf`.

<a id="tls12"></a>
### Old Windows and TLS 1.3

When mirador-server handles HTTPS itself, it accepts **TLS 1.3 only** by
default. PowerShell on Windows Server 2016/2019 and Windows 10 cannot use
TLS 1.3, so the download fails. Solutions:

- **simplest**: tick **Security › Access › Accept TLS 1.2** in the interface
  (applied at once, no restart), or add `MIRADOR_TLS_12=oui` to
  `server.conf` and restart the server (the box is then ticked and greyed
  out): TLS 1.2 is then also accepted, with strong suites only (ECDHE
  key exchange, AES-GCM or ChaCha20); TLS 1.3 stays preferred for every
  client that has it. Applies to both listeners (agents and interface);
- or put mirador behind a reverse proxy that also accepts TLS 1.2 (see
  [reverse-proxy.md](reverse-proxy.md)); or
- download `mirador-agent-X.Y.Z-windows-amd64.exe` and `SHA256SUMS` from the
  project's Releases page, and run the script with
  `-Binaire .\mirador-agent-X.Y.Z-windows-amd64.exe -Sha256 <hash from SHA256SUMS>`.

The agent itself (written in Go) always speaks TLS 1.3: only the download
by PowerShell is affected.

## Many computers: MSI package

For a GPO, Intune or `msiexec /qn`: MSI package and **deployment token**
(one token for N machines), see
[agents.md](agents.md#windows-msi-package). The MSI does the same work as
the script (service, rights, configuration); amd64 only.

## What is collected

Same metric names as on Linux, so dashboards and rules work for both:

| Metric | Source |
|---|---|
| `node_cpu_seconds_total{cpu, mode}` (idle, user, system, irq, softirq = DPC) | processor times |
| `node_boot_time_seconds`, `node_time_seconds` | uptime, clock |
| `node_memory_MemTotal_bytes`, `node_memory_MemAvailable_bytes` | memory status |
| `windows_memory_commit_bytes`, `windows_memory_commit_limit_bytes` | committed memory (RAM + page file) |
| `node_filesystem_size/free/avail_bytes`, `node_filesystem_readonly` (`mountpoint="C:"`) | fixed volumes |
| `node_disk_*` (reads, writes, bytes, time) | volume counters |
| `node_network_*` (bytes, packets, errors, drops, up, speed) | network adapters (filters and loopback ignored) |
| `node_uname_info{sysname="Windows", release, version}` | version (e.g. *Windows Server 2022 Standard 21H2 (20348.2849)*) |
| `windows_service_running{name, start_mode}` | 1 if running, 0 if not, for each service |
| `mirador_windows_antivirus_ok`, `mirador_windows_antivirus_signatures_timestamp_seconds` | Security Center (Defender service on a server), signature date |
| `mirador_heure_synchronisee`, `mirador_heure_source_info{serveur, service}` | clock sync and time server, every hour |
| `node_dmi_info`, `node_cpu_info` | vendor, model, BIOS, CPU: registry, every hour |
| `mirador_windows_disque_chiffre` | BitLocker on the system drive |

Not on Windows (yet): load average, swap, temperatures, SMART, firewall,
certificates, Docker, processes, open ports, Proxmox, IP address
management, live view, automatic updates.

**Logs**: *System* and *Application* event logs (levels critical, error,
warning, information), sent like journald lines: `unit` = event source,
`ident` = log name, `level` = crit/err/warning/info, message starting with
the event ID (`[7036] …`). The *Security* log is not read.

## Monitoring template

The **Windows** template is applied to machines that send
`node_uname_info{sysname="Windows"}`. Rules (thresholds adjustable per
machine or group): CPU, available memory, committed memory, disk space,
disk full within 4 days, automatic service stopped, network errors,
reboot, incoming traffic.

"Automatic service stopped" ignores services that stop on their own
(update services, `sppsvc`, `RemoteRegistry`, `BITS`…); delayed and
trigger-start services are not checked.

Checks from other templates that work on Windows: HTTP(S), TCP port and DNS.
Process, ping, file and folder checks are not sent to the agent (the
machine's thresholds page says so).

## Files

| Path | Content | Rights |
|---|---|---|
| `C:\Program Files\mirador-agent\mirador-agent.exe` | agent | administrators write, everyone read |
| `C:\ProgramData\mirador-agent\agent.conf` | configuration | SYSTEM + administrators full, service read |
| `C:\ProgramData\mirador-agent\donnees\` | token, state, buffer, `agent.log` | SYSTEM + administrators full, service modify |

`agent.log` (4 MiB, then `agent.log.1`) holds the agent's own messages.

## Useful commands (PowerShell as administrator)

```powershell
Get-Service mirador-agent                                   # state
Restart-Service mirador-agent
Get-Content C:\ProgramData\mirador-agent\donnees\agent.log -Tail 30
& 'C:\Program Files\mirador-agent\mirador-agent.exe' -une-fois -config C:\ProgramData\mirador-agent\agent.conf   # what would be sent
& 'C:\Program Files\mirador-agent\mirador-agent.exe' -diagnostic -config C:\ProgramData\mirador-agent\agent.conf  # link to the server
```

## Update, uninstall

- **Update**: run the install command again (a new one-time token is not
  needed once the machine is enrolled: the script uses the machine token).
  Automatic updates are not available on Windows yet.
- **Uninstall**: `.\mirador-agent-install.ps1 -Desinstaller` (add `-Purger`
  to also delete configuration, token and state), then remove the machine in
  the interface.

## Security notes

- The binary is **not signed** for Windows (no Ed25519 check in PowerShell
  5.1, no Authenticode certificate). The script compares it with the hash
  sent by your server over the same HTTPS connection, and with `-Sha256` if
  given. For the strongest check, use `-Binaire` + `-Sha256` with the
  official `SHA256SUMS`.
- The service account has no administrator rights; it reads the event logs
  through the default rights of the *System* and *Application* logs.
