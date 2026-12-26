# Installing agents

`mirador-agent` sends a machine's metrics and logs to mirador-server, over
HTTPS. It **opens no port** and **runs no command** received from the
server. Français : [../agents.md](../agents.md).

## How it works

1. In mirador: *Machines › Add › Linux, Windows or FreeBSD machine*. Optionally pick
   the name, site, type and group, then **Create the install command**: an
   **enrolment token** is created.
2. Paste the command shown on the machine (as root on Linux, as
   administrator on Windows).
3. The machine shows up in *Machines › To approve*: approve it. It then
   gets its own token and starts sending.

The token is single-use and expires (1 h, 24 h or 7 days). It is shown only
once. For many machines, see [Mass installation](#mass-installation).

Address to give to the agents (the command shown by mirador already has the
right one):

- [quick start](quickstart.md) setup: your name **with port 9440**,
  e.g. `https://mirador.example.org:9440`;
- behind a [reverse proxy](reverse-proxy.md): the name kept for the agents, without a
  port, e.g. `https://agents.mirador.example.org`.

The machine's token is **changed automatically every 90 days**: the agent
receives the new one, saves it and restarts; the old one stays valid for
24 h after the first send with the new one. Nothing to do (a "token
renewed automatically" line in the audit log). A token given by hand
(Telegraf, script) is never changed.

## Linux

Any distribution **with systemd**: Debian, Ubuntu, RHEL, Rocky, Alma,
Fedora, openSUSE, Arch… CPUs: amd64, arm64 and **armv7** (Raspberry Pi on a
32-bit system).

```sh
curl -fsSL https://mirador.example.org:9440/api/agent/v1/install -o mirador-agent-install.sh
MIRADOR_JETON=mirador_enrol_… bash mirador-agent-install.sh --serveur https://mirador.example.org:9440
```

Useful options (full list: header of the script):

| Option | Effect |
|---|---|
| `--nom NAME` | machine name (default: short hostname; a name that is too common, such as `localhost`, is refused) |
| `--site S`, `--env T` | proposed site and type (the interface decides at approval) |
| `--sans-logs`, `--sans-metriques` | send only metrics, or only logs |
| `--auto-update` | signed updates installed automatically |
| `--avec-logs`, `--avec-metriques`, `--sans-auto-update` | the opposite; without these options, running the script again keeps the current choices |
| `--docker`, `--pare-feu`, `--smart` `oui\|non\|auto` | force (`oui`) or refuse (`non`) a collection (default: detection); the choice is kept when the script is run again, `auto` to go back to detection |
| `--ca FILE` | internal certificate authority (PEM), when the server certificate comes from a company PKI; copied to `/etc/mirador-agent/ca.pem` |
| `--proxy URL` | outgoing HTTP(S) proxy (`http://host:port`, `https://`, `socks5://`, or `direct`): see [Outgoing proxy](#proxy) |
| `--langue fr\|en` | language of the messages (default: the system's) |
| `--direct` | old mode without mirador-server (VictoriaMetrics / VictoriaLogs behind a proxy) |
| `--desinstaller` | remove the agent (then delete the machine in the interface) |

What the script does: `mirador-agent` system user without root rights,
binary in `/var/lib/mirador-agent/bin`, configuration in
`/etc/mirador-agent`, hardened systemd service, small root helper (every
15 min) for the measurements that need root.

Running the script again (or the Windows, FreeBSD or collector one) keeps the
settings added by hand in `agent.conf` (`MIRADOR_CHECKS=non`,
`MIRADOR_MASQUAGE_PLANCHER`…) and lists them on screen. A setting unknown to
the installed version is removed, with a message: it would prevent startup.

### Pending updates

The agent counts the packages to update with the machine's own tool: `apt`
(Debian, Ubuntu), `dnf` (RHEL, Rocky, Alma, Fedora) or `zypper` (openSUSE).
It runs them **without root**, on the local cache, every 6 h. The system
keeps the cache up to date (`apt`, `dnf-makecache`, `zypper` jobs): nothing
to do.

With `dnf` 5 or `zypper`, the memory limit of the service goes from 150 to
300 MB (these tools take ~150 MB for a few seconds).

### Load average in an LXC or a container

A container usually sees the load of **its host**, not its own. The agent
detects this and does not send it: no load chart, and no false alert. The host
still sends its own. CPU and memory do not change.

To get the load of each LXC, `lxcfs` must run with the `-l` option on the
Proxmox host; the agent then sends it by itself.

### SELinux

With SELinux "enforcing" (RHEL, Rocky, Alma, Fedora), the script labels the
binary folders (`bin_t`); otherwise systemd refuses to start the agent. The
label is removed on uninstall.

## FreeBSD

FreeBSD 14 and 15, amd64 and arm64: paste the FreeBSD command shown by the
interface into a root shell (sh or csh). rc.d service, unprivileged
account, no automatic update. Details: [freebsd.md](freebsd.md).

## Windows

Windows Server 2016 to 2025, Windows 10 and 11, 64-bit. Details:
[windows.md](windows.md).

**One machine**: paste the Windows command shown by the interface into
PowerShell as administrator.

**Many machines**: MSI package (GPO, Intune, `msiexec`), see below.

## Mass installation

### Deployment token

In *Machines › Add*, open **Options** and set **Machines** above 1 (up to
10,000); validity up to **30 days**. The same token then works for that
number of machines. No name is imposed: each machine keeps its hostname.
Each machine still has **to be approved** (button "Approve the N" in
*Machines*, above the pending machines).

From the command line on the server:

```sh
mirador-server jeton -machines 200 -duree 720h -site hq -groupe desktops
```

### Windows: MSI package

Download the MSI from *Machines › Add* (**Download the MSI** button) or from
the releases page (`mirador-agent-VERSION-windows-amd64.msi`).

**Intune or msiexec** (silent):

```bat
msiexec /i mirador-agent-windows-amd64.msi /qn SERVEUR=https://mirador.example.org:9440 JETON=mirador_enrol_…
```

Properties: `SERVEUR` (server), `JETON` (token), `NOM` (name), `SITE`,
`ENV`, `CA` (PEM file), `PROXY` (outgoing proxy), `SANSLOGS=1` (no logs),
`SANSMETRIQUES=1` (no metrics); `0` for the opposite; without them, a
reinstallation keeps the current choice. Neither the token nor the proxy is written to
the msiexec log.

**GPO** (software installation, which passes no properties): put a
`mirador-deploiement.conf` file next to the MSI, on the same share (the
interface shows its content):

```ini
MIRADOR_SERVEUR=https://mirador.example.org:9440
MIRADOR_JETON=mirador_enrol_…
```

Possible keys: `MIRADOR_SERVEUR`, `MIRADOR_JETON`, `MIRADOR_NOM`,
`MIRADOR_SITE`, `MIRADOR_ENV`, `MIRADOR_CA` (name of a PEM file next to the
MSI), `MIRADOR_PROXY`, `MIRADOR_JOURNAL=non`, `MIRADOR_METRIQUES=non`.
Removing a `=non` line keeps the current choice: write `=oui` (yes) to undo it.

**Update**: deploy the MSI of the new version, without properties: the
configuration is kept. **Removal**: uninstall the "mirador-agent" product
(the configuration stays in `C:\ProgramData\mirador-agent`).

The MSI is not signed (Authenticode): compare its hash with the release's
`SHA256SUMS`.

A **repair** of the MSI never changes the configuration (even with
`SERVEUR=…`): to change the address, see
[Changing the server address](#changer-adresse). A
`C:\ProgramData\mirador-agent` folder created beforehand by a user (not by an
administrator) is moved aside (`mirador-agent.suspect-…`) and the agent
starts from a fresh folder.

**Leaked token** (GPO share readable by every computer of the domain,
`msiexec` command line kept by Windows auditing or the EDR…):
*Machines › Add a machine › Active tokens › Revoke* (or
`mirador-server jetons` then `revoquer-jeton NUMBER`). Machines already
pending still need approval or refusal.

### Linux: Ansible, Salt, scripts

The same deployment token works for all machines:

```yaml
- name: Install mirador-agent
  ansible.builtin.shell: |
    curl -fsSL https://mirador.example.org:9440/api/agent/v1/install -o /tmp/mirador-agent-install.sh
    bash /tmp/mirador-agent-install.sh --serveur https://mirador.example.org:9440
  environment:
    MIRADOR_JETON: "{{ mirador_token }}"
  args:
    creates: /etc/mirador-agent/agent.conf
  no_log: true
```

### Many machines behind one address (NAT)

The server limits requests per address: 20 in a row, then one per second.
A refused machine retries on its own (30 s to 5 min): nothing is lost, the
arrivals are just spread out.

## Internal certificate authority

If the server certificate is signed by a company authority (not a public
one like Let's Encrypt), give its certificate (PEM) to the agent: `--ca`
(Linux), `-Ca` (PowerShell), `CA=` (MSI). It is **added** to the system's
authorities; only authority certificates are accepted.

<a id="proxy"></a>
## Outgoing proxy

For a machine that only reaches the Internet through a company proxy.

**At installation**: *Machines › Add › Options › HTTP(S) proxy*. The proxy is
added to the commands shown (download included): `--proxy` (Linux,
collector), `-Proxy` (PowerShell), `PROXY=` (MSI), `MIRADOR_PROXY=` (GPO
file). It is kept in `agent.conf` (`MIRADOR_PROXY`).

**Later, in the interface**: *Settings › Agent configuration › HTTP(S) proxy
to this server*, for all machines, a group or one machine. If the server
cannot be reached through this proxy for 5 minutes, the agent goes back to
its local setting on its own (a typo never cuts a machine off) and writes it
to its log.

Values:

| Value | Effect |
|---|---|
| `http://host:port` | HTTP proxy (`CONNECT` tunnel: HTTPS stays end to end) |
| `https://host:port`, `socks5://host:port` | proxy over HTTPS, or SOCKS5 |
| `direct` | never a proxy, even if `HTTPS_PROXY` is set |
| empty | the service's `HTTPS_PROXY` / `NO_PROXY` variables (default) |

A proxy **with a password** (`http://account:password@host:port`) is only
set in `agent.conf` (Linux: `--proxy`, mode 0640; Windows: `-Proxy` or
`PROXY=`): never in the interface (it would be stored in clear in the
database and sent to every machine). NTLM / Kerberos proxies are not
supported: ask for an exception without authentication for the server
address.

On Windows, the service sees neither the user's proxy nor the WinHTTP one
(`netsh winhttp`): this setting is what counts.

<a id="changer-adresse"></a>
## Changing the server address

The server address is in each machine's local file (`MIRADOR_SERVEUR`): the
server cannot change it remotely (by design). The token stays in place: no
re-enrolment.

1. Make the new address reachable **in addition to** the old one (DNS,
   proxy); in mirador, Settings › Interface: interface address and
   ingestion address.
2. Switch the machines:
   - Linux: `sed -i 's|^MIRADOR_SERVEUR=.*|MIRADOR_SERVEUR=https://new.address|' /etc/mirador-agent/agent.conf`
     then `systemctl restart mirador-agent` (collector:
     `/etc/mirador-collector/collector.conf`, `mirador-collector`);
   - Windows: the `MIRADOR_SERVEUR=` line of
     `C:\ProgramData\mirador-agent\agent.conf` (UTF-8 without BOM), then
     `Restart-Service mirador-agent`;
   - at scale: playbook
     [`mirador-changer-serveur.yml`](../../deploy/ansible/mirador-changer-serveur.yml)
     (Linux and Windows, agents and collectors; Ansible or Semaphore). From
     each machine it checks that the new address answers before touching
     it, changes only the `MIRADOR_SERVEUR` line, keeps a copy on Linux and
     restarts the service. Variables: `mirador_serveur` (required),
     `mirador_ancien_serveur` (recommended), `mirador_hotes`, `mirador_lot`.
     Try check mode (`--check`) first.
3. Check in Machines that all are seen within the last minute and that the
   **Address used** column shows the new address, then remove the old one.
   A machine still calling an address other than the configured ingestion
   address gets an « other address » badge and is listed in a banner at the
   top of the page (ignore it if the name is intended, for example an
   internal LAN address).

Interface under a new name: passkeys (bound to the name), trusted devices
and Web Push notifications have to be set up again.

<a id="problemes-courants"></a>
## Common problems

**A machine no longer sends?** Run the diagnostic on the machine:

```sh
sudo /var/lib/mirador-agent/bin/current -diagnostic     # Linux
sudo /usr/local/sbin/mirador-agent -diagnostic          # FreeBSD
sudo /var/lib/mirador-collector/bin/current -diagnostic # collector
```

```powershell
& 'C:\Program Files\mirador-agent\mirador-agent.exe' -diagnostic -config C:\ProgramData\mirador-agent\agent.conf
```

It checks, in order, the address, the proxy, DNS, the port, the
certificate, the server's answer to the token, the machine's clock and the
batches waiting on disk, then says where it is blocked and what to do (in
French). A single request to the server, which changes nothing; the token
is not shown.

| Symptom | Likely cause |
|---|---|
| "jeton d'enrôlement invalide, déjà utilisé ou expiré" (invalid, used or expired token) | token used up or expired: create another one |
| "nom déjà utilisé par une autre machine" (name already used) | pick another name (`--nom`, `NOM=`) |
| The machine does not show up in *To approve* | can the machine reach the server over HTTPS? `journalctl -u mirador-agent` (Linux), `C:\ProgramData\mirador-agent\donnees\agent.log` (Windows) |
| `x509: certificate signed by unknown authority` | internal authority: `--ca` option |
| PowerShell: download fails (Windows Server 2016/2019, Windows 10) | server in TLS 1.3 only: tick Security › Access › Accept TLS 1.2 (or `MIRADOR_TLS_12=oui` in `server.conf`), or use the MSI |
