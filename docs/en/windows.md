# Windows agent

On Windows, `mirador-agent` runs as a service. It follows the same rules as on Linux: it **opens no port**, **runs no
command** received from the server and only sends its data over HTTPS.

## Supported systems

- Windows Server 2016, 2019, 2022 and 2025, Windows 10 and 11.
- 64-bit only: amd64 (x64) or arm64.
- A single processor group, so 64 logical processors at most.

<a id="install-one-command"></a>
## Installing the agent

Mirador writes a command, which you paste into PowerShell.

1. In Mirador, open *Machines › Add a machine*, keep “Linux, Windows or FreeBSD machine” and create the install command.
2. On the machine, open **PowerShell as administrator** and paste the Windows command shown.
3. Approve the machine in *Machines › To approve*.

The command looks like this:

```powershell
$ProgressPreference='SilentlyContinue'; Invoke-WebRequest -UseBasicParsing https://mirador.example.org:9440/api/agent/v1/install/windows -OutFile mirador-agent-install.ps1
$env:MIRADOR_JETON='mirador_enrol_…'; powershell -ExecutionPolicy Bypass -File .\mirador-agent-install.ps1 -Serveur https://mirador.example.org:9440
```

Here's what the script does:

1. It downloads `mirador-agent.exe` from your server and checks its SHA-256 hash. The one-time token goes in a header,
   never in the address.
2. It copies the program to `C:\Program Files\mirador-agent\`, which only administrators can change.
3. It creates the `mirador-agent` service, with a delayed automatic start and a restart after a failure. The service runs
   as the **virtual account** `NT SERVICE\mirador-agent`, with no password and no administrator rights.
4. It writes the configuration to `C:\ProgramData\mirador-agent\agent.conf`, which the service can only read. The token
   goes in `C:\ProgramData\mirador-agent\donnees\`, reserved for the service and the administrators.
5. It checks the configuration and starts the service.

The script accepts these options:

| Option | Effect |
|---|---|
| `-Nom` | Names the machine. The default is the computer name, in lower case. |
| `-Site`, `-Environnement` | Suggests a site and a type. |
| `-SansLogs`, `-SansMetriques` | Doesn't send the logs, or doesn't send the metrics. |
| `-AvecLogs`, `-AvecMetriques` | Undoes one of those two choices. |
| `-Binaire FILE` | Installs a file you've already downloaded. |
| `-Sha256 HASH` | Refuses a binary with a different hash. |

When you run the script again, it keeps the current choices and the settings you added by hand in `agent.conf`.

<a id="tls12"></a>
<a id="old-windows-and-tls-13"></a>
### The download fails on an old Windows

When mirador-server handles HTTPS itself, it accepts **TLS 1.3 only** by default. PowerShell can't use it on Windows
Server 2016, Windows Server 2019 and Windows 10, so the download fails. The agent itself always speaks TLS 1.3 and isn't
affected.

You have three ways out:

- **Accept TLS 1.2 on the server**, which is the simplest. In *Settings › Security*, “Access” block, tick “Accept TLS 1.2
  (older Windows)”: it applies at once, with no restart. You can also add `MIRADOR_TLS_12=oui` to `server.conf` and
  restart the server; the box is then ticked and greyed out. The setting covers both listeners, agents and interface. Only
  strong suites are accepted (ECDHE key exchange, AES-GCM or ChaCha20), and any client that knows TLS 1.3 keeps using it.
- **Put Mirador behind a reverse proxy** that also accepts TLS 1.2 (see [reverse-proxy.md](reverse-proxy.md)).
- **Download the agent yourself**. Get `mirador-agent-X.Y.Z-windows-amd64.exe` and `SHA256SUMS` from the project's Releases
  page, then run the script with
  `-Binaire .\mirador-agent-X.Y.Z-windows-amd64.exe -Sha256 <hash from SHA256SUMS>`.

<a id="many-computers-msi-package"></a>
## Installing on many computers

For a GPO, Intune or `msiexec /qn`, use the MSI package with a **deployment token**, which works for several machines. The
steps are in [agents.md](agents.md#windows-msi-package). The MSI does the same work as the script (service, rights,
configuration), on amd64 only.

## What is collected

The metrics have the same names as on Linux, so that dashboards and rules work for both.

| Metric | Source |
|---|---|
| `node_cpu_seconds_total{cpu, mode}` (idle, user, system, irq, softirq = DPC) | Processor times |
| `node_boot_time_seconds`, `node_time_seconds` | Uptime and clock |
| `node_memory_MemTotal_bytes`, `node_memory_MemAvailable_bytes` | Memory status |
| `windows_memory_commit_bytes`, `windows_memory_commit_limit_bytes` | Committed memory (RAM and page file) |
| `node_filesystem_size/free/avail_bytes`, `node_filesystem_readonly` (`mountpoint="C:"`) | Fixed volumes |
| `node_disk_*` (reads, writes, bytes, time) | Volume counters |
| `node_network_*` (bytes, packets, errors, drops, up, speed) | Network adapters, without filters or loopback |
| `node_uname_info{sysname="Windows", release, version}` | Version, for example *Windows Server 2022 Standard 21H2 (20348.2849)* |
| `windows_service_running{name, start_mode}` | State of each service: 1 if running, 0 if stopped |
| `mirador_windows_antivirus_ok`, `mirador_windows_antivirus_signatures_timestamp_seconds` | Security Center (Defender service on a server) and signature date |
| `mirador_heure_synchronisee`, `mirador_heure_source_info{serveur, service}` | Clock synchronization and time server, every hour |
| `node_dmi_info`, `node_cpu_info` | Vendor, model, BIOS and CPU, read from the registry every hour |
| `mirador_windows_disque_chiffre` | BitLocker on the system drive |

The agent also follows Windows Server Backup and Veeam Agent backups through their event logs. On a Hyper-V host, it
collects the VMs if you add its account to the local "Hyper-V Administrators" group.

Some of the Linux agent's features don't exist on Windows yet: load average, swap, temperatures, SMART, firewall,
certificates, Docker, processes, open ports, Proxmox, IP address management, live view and automatic updates.

**For logs**, the agent reads the *System* and *Application* event logs, at the critical, error, warning and information
levels. It sends them in the same form as journald lines:

- `unit` is the event source.
- `ident` is the log name.
- `level` is crit, err, warning or info.
- The message starts with the event ID (`[7036] …`).

The *Security* log isn't sent in full. The agent only takes the few events that matter for cybersecurity: failed logons,
Remote Desktop logons, accounts created, deleted or locked out, passwords changed, members added to a group, and the log
being cleared.

## Monitoring template

The **Windows** template applies automatically to machines that send `node_uname_info{sysname="Windows"}`. It watches CPU,
available memory, committed memory, disk space, a disk that will be full within 4 days, stopped automatic services, network
errors, reboots and incoming traffic. You can adjust the thresholds per machine or per group.

The automatic services rule ignores the ones that stop on their own (update services, `sppsvc`, `RemoteRegistry`,
`BITS`…). Delayed and trigger-start services aren't checked.

With other templates, only HTTP(S), TCP port and DNS checks work on Windows. Process, ping, file and folder checks aren't
sent to the agent, and the machine's thresholds page says so.

## Files

| Path | Content | Rights |
|---|---|---|
| `C:\Program Files\mirador-agent\mirador-agent.exe` | The agent | Write for administrators, read for everyone |
| `C:\ProgramData\mirador-agent\agent.conf` | The configuration | Full for SYSTEM and administrators, read for the service |
| `C:\ProgramData\mirador-agent\donnees\` | The token, state, buffer and `agent.log` | Full for SYSTEM and administrators, modify for the service |

`agent.log` holds the agent's own messages. At 4 MiB, it becomes `agent.log.1` and a new file starts.

<a id="useful-commands-powershell-as-administrator"></a>
## Useful commands

Run these in PowerShell, opened as administrator:

```powershell
Get-Service mirador-agent                                   # state
Restart-Service mirador-agent
Get-Content C:\ProgramData\mirador-agent\donnees\agent.log -Tail 30
& 'C:\Program Files\mirador-agent\mirador-agent.exe' -une-fois -config C:\ProgramData\mirador-agent\agent.conf   # what would be sent
& 'C:\Program Files\mirador-agent\mirador-agent.exe' -diagnostic -config C:\ProgramData\mirador-agent\agent.conf  # link to the server
```

<a id="update-uninstall"></a>
## Updating or uninstalling

**To update**, run the install command again. You don't need a new enrolment token: the script uses the machine's own. The
Windows agent can't update itself yet.

**To uninstall**, run `.\mirador-agent-install.ps1 -Desinstaller`, then delete the machine in the interface. Add `-Purger`
to delete the configuration, the token and the state as well.

<a id="security-notes"></a>
## Security

The Windows binary **isn't signed**: it has no Authenticode certificate, and PowerShell 5.1 can't check an Ed25519
signature. The script compares the file with the hash sent by your server over the same HTTPS connection, and with `-Sha256`
if you gave one. For the strongest check, use `-Binaire` and `-Sha256` with the official `SHA256SUMS`.

The service account has no administrator rights. It reads the *System* and *Application* logs through their default rights.
For the *Security* log, the installation adds it to the "Event Log Readers" group.
