# Installing agents

`mirador-agent` is the small program that sends a machine's metrics and logs to Mirador over HTTPS. It **opens no port**
and **runs no command** received from the server. Français : [../agents.md](../agents.md).

<a id="how-it-works"></a>
## Adding a machine

Mirador writes the install command, you paste it on the machine, then you give your approval.

1. In Mirador, open *Machines › Add a machine* and keep “Linux, Windows or FreeBSD machine”. The name, site, type and
   group are optional. Click “Create the install command”: the command appears, with an **enrolment token** in it.
2. Paste that command on the machine, as root on Linux and FreeBSD, as administrator on Windows.
3. The machine shows up in *Machines › To approve*. Approve it: it then gets its own token and starts sending data.

The enrolment token works only once and expires after 1 hour, 24 hours or 7 days, whichever you chose. It's shown only
once. If you have many machines, read [Mass installation](#mass-installation) instead.

The command already contains the right server address. If you have to write it yourself:

- After a [quick start](quickstart.md) setup, it's your name **with port 9440**, for example
  `https://mirador.example.org:9440`.
- Behind a [reverse proxy](reverse-proxy.md), it's the name you keep for the agents, without a port, for example
  `https://agents.mirador.example.org`.

The machine's own token is **renewed automatically every 90 days**. The agent receives the new one, saves it and
restarts; the old one stays valid for 24 hours after the first send with the new one. You have nothing to do, and the
audit log keeps a trace of it (“Token of … renewed automatically”). A token you gave to Telegraf or to a script yourself
is never changed.

## Linux

The agent runs on any distribution **with systemd**: Debian, Ubuntu, RHEL, Rocky, Alma, Fedora, openSUSE, Arch… It's
built for amd64, arm64 and **armv7** (Raspberry Pi on a 32-bit system).

```sh
curl -fsSL https://mirador.example.org:9440/api/agent/v1/install -o mirador-agent-install.sh
MIRADOR_JETON=mirador_enrol_… bash mirador-agent-install.sh --serveur https://mirador.example.org:9440
```

These are the most useful options. The full list is at the top of the script.

| Option | Effect |
|---|---|
| `--nom NAME` | Names the machine. The default is the short hostname; a name that's too common, such as `localhost`, is refused. |
| `--site S`, `--env T` | Suggests a site and a type. The final choice is made in the interface, at approval. |
| `--sans-logs`, `--sans-metriques` | Sends only the metrics, or only the logs. |
| `--auto-update` | Installs signed updates automatically. |
| `--avec-logs`, `--avec-metriques`, `--sans-auto-update` | Does the opposite of the options above. Without them, running the script again keeps the current choices. |
| `--docker`, `--pare-feu`, `--smart` `oui\|non\|auto` | Forces (`oui`) or refuses (`non`) a collection: Docker, firewall or SMART. By default, the script detects what's there. Your choice is kept when you run the script again; `auto` goes back to detection. |
| `--ca FILE` | Accepts the certificate of an internal authority (PEM), when the server's own comes from a company PKI. The file is copied to `/etc/mirador-agent/ca.pem`. |
| `--proxy URL` | Goes out through an HTTP(S) proxy (`http://host:port`, `https://`, `socks5://`, or `direct`). See [Outgoing proxy](#proxy). |
| `--langue fr\|en` | Sets the language of the messages. The default is the system's language. |
| `--direct` | Sends straight to VictoriaMetrics and VictoriaLogs behind a proxy, without mirador-server. This is an old mode. |
| `--desinstaller` | Uninstalls the agent. You then have to delete the machine in the interface. |

The script creates a `mirador-agent` system user without root rights, puts the binary in `/var/lib/mirador-agent/bin` and
the configuration in `/etc/mirador-agent`, then starts a hardened systemd service. A small root helper runs separately
every 15 minutes, for the measurements only root can read.

You can safely run the script again, and that's true of the Windows, FreeBSD and collector scripts as well. It keeps the
settings you added by hand in `agent.conf` (`MIRADOR_CHECKS=non`, `MIRADOR_MASQUAGE_PLANCHER`…) and lists them on screen.
If the installed version doesn't know a setting, the script removes it and tells you, because the agent would refuse to
start.

### Pending updates

The agent counts the packages to update with the machine's own tool: `apt` (Debian, Ubuntu), `dnf` (RHEL, Rocky, Alma,
Fedora) or `zypper` (openSUSE). It runs it every 6 hours, **without root**, on the local cache. The system keeps that
cache up to date with its own `apt`, `dnf-makecache` or `zypper` jobs, so there's nothing to set up.

`dnf` 5 and `zypper` use about 150 MB for a few seconds. On those machines, the service's memory limit is therefore
raised from 150 to 300 MB.

<a id="load-average-in-an-lxc-or-a-container"></a>
### Load average in an LXC or container

A container usually sees the load of **its host**, not its own. The agent notices this and doesn't send it, which avoids
false alerts; the machine then has no load chart. The host keeps sending its own load, and the container's CPU and memory
figures aren't affected.

To get the load of each LXC, run `lxcfs` with the `-l` option on the Proxmox host. The agent then sends it without any
other setting.

### SELinux

When SELinux is in "enforcing" mode (RHEL, Rocky, Alma, Fedora), systemd refuses to start a program from a folder that
doesn't have the right label. The script therefore puts the `bin_t` label on the binary folders. The label is removed when
you uninstall.

## FreeBSD

The agent runs on FreeBSD 14 and 15, on amd64 and arm64. Paste the FreeBSD command shown by the interface into a root
shell (sh or csh). The agent becomes an rc.d service, under an unprivileged account. It doesn't update itself.
[freebsd.md](freebsd.md) has all the details.

## Windows

The agent runs on Windows Server 2016 to 2025, Windows 10 and 11, 64-bit. [windows.md](windows.md) has all the details.

For **a single machine**, paste the Windows command shown by the interface into PowerShell, opened as administrator. For
**many machines**, use the MSI package with a GPO, Intune or `msiexec`, as described below.

## Mass installation

### Deployment token

A deployment token works for several machines, so you only have one command to roll out.

In *Machines › Add a machine*, unfold the options and set “Machines” above 1 (10,000 at most). The token can last up to
**30 days**. Leave the name empty: each machine keeps its hostname. Each one still has **to be approved**, and an
“Approve all N” button above the pending machines accepts them all at once.

You can also create the token from the command line, on the server:

```sh
mirador-server jeton -machines 200 -duree 720h -site hq -groupe desktops
```

### Windows: MSI package

Download the MSI from *Machines › Add a machine* (the “Download the MSI (amd64)” button, shown with the command) or from
the releases page (`mirador-agent-VERSION-windows-amd64.msi`).

**With Intune or msiexec**, the installation is silent:

```bat
msiexec /i mirador-agent-windows-amd64.msi /qn SERVEUR=https://mirador.example.org:9440 JETON=mirador_enrol_…
```

The available properties are `SERVEUR` (server), `JETON` (token), `NOM` (name), `SITE`, `ENV` (type), `CA` (a PEM file),
`PROXY` (the outgoing proxy), `SANSLOGS=1` (no logs) and `SANSMETRIQUES=1` (no metrics). For the last two, `0` does the
opposite; if you leave them out, a reinstallation keeps the current choice. Neither the token nor the proxy is written to
the msiexec log.

**With a GPO** (software installation), you can't pass properties. Put a `mirador-deploiement.conf` file next to the MSI,
on the same share. The interface gives you its content:

```ini
MIRADOR_SERVEUR=https://mirador.example.org:9440
MIRADOR_JETON=mirador_enrol_…
```

This file accepts the keys `MIRADOR_SERVEUR`, `MIRADOR_JETON`, `MIRADOR_NOM`, `MIRADOR_SITE`, `MIRADOR_ENV`, `MIRADOR_CA`
(the name of a PEM file next to the MSI), `MIRADOR_PROXY`, `MIRADOR_JOURNAL=non` (no logs) and `MIRADOR_METRIQUES=non` (no
metrics). Removing a `=non` line doesn't change the current choice: write `=oui` (yes) to undo it.

**To update**, deploy the MSI of the new version, without properties. The configuration is kept.

**To uninstall**, go through Windows ("mirador-agent" product). The configuration stays in `C:\ProgramData\mirador-agent`.

A few things to know:

- The MSI isn't signed (Authenticode). Compare its hash with the release's `SHA256SUMS` file.
- **Repairing** the MSI never changes the configuration, even with `SERVEUR=…`. To change the address, see
  [Changing the server address](#changer-adresse).
- If an ordinary user (not an administrator) created the `C:\ProgramData\mirador-agent` folder beforehand, that folder is
  moved aside as `mirador-agent.suspect-…` and the agent starts from a fresh one.

**If the token has leaked**, revoke it. This happens easily: every computer of the domain can read the GPO share, and
Windows auditing or the EDR sometimes keeps the `msiexec` command line. Go to
*Machines › Add a machine › Active tokens* and click “Revoke”. On the server, `mirador-server jetons` lists the numbers,
then `revoquer-jeton NUMBER` revokes the right one. Machines that are already pending still need to be approved or
refused.

### Linux: Ansible, Salt, scripts

The same deployment token works for all the machines. With Ansible, a single task is enough:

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

The server limits enrolment requests per address: 20 in a row, then one per second. A machine that's turned away tries
again on its own, after 30 seconds to 5 minutes. None is lost, they just arrive more spread out.

## Internal certificate authority

If the server certificate is signed by your company's own authority, and not by a public one like Let's Encrypt, the agent
doesn't recognize it. Give it that authority's certificate (PEM): `--ca` on Linux, `-Ca` with PowerShell, `CA=` with the
MSI. It's **added** to the ones the system already knows. Only an authority certificate is accepted.

<a id="proxy"></a>
## Outgoing proxy

This setting is for machines that can only reach the Internet through a company proxy.

**During installation**, fill in “HTTP(S) proxy” in the options of *Machines › Add a machine*. The proxy is added to the
commands shown, download included: `--proxy` on Linux and for the collector, `-Proxy` with PowerShell, `PROXY=` with the
MSI, `MIRADOR_PROXY=` in the GPO file. It's then kept in `agent.conf` (`MIRADOR_PROXY`).

**Later on**, change it in *Machines › Agent configuration*, “Sending to the server”, field “HTTP(S) proxy to this server”, for all machines, a
group or a single machine. A typo never cuts a machine off: if the server stays unreachable through this proxy for
5 minutes, the agent goes back to its local setting and writes it to its log.

| Value | Effect |
|---|---|
| `http://host:port` | Goes through an HTTP proxy, in a `CONNECT` tunnel: HTTPS stays encrypted end to end. |
| `https://host:port`, `socks5://host:port` | Goes through a proxy over HTTPS, or through a SOCKS5 proxy. |
| `direct` | Never uses a proxy, even if `HTTPS_PROXY` is set. |
| Empty | Follows the service's `HTTPS_PROXY` and `NO_PROXY` variables. This is the default. |

A proxy **with a password** (`http://account:password@host:port`) can only be set in `agent.conf`: with `--proxy` on Linux
(the file has mode 0640), with `-Proxy` or `PROXY=` on Windows. Don't put it in the interface: it would be stored in clear
text in the database and sent to every machine.

NTLM and Kerberos proxies aren't supported. Ask for an exception without authentication for the server address.

On Windows, the service sees neither the user's proxy nor the WinHTTP one (`netsh winhttp`). This setting is the only one
it looks at.

<a id="changer-adresse"></a>
## Changing the server address

Each machine keeps the server address in a local file (`MIRADOR_SERVEUR`). By design, the server can't change it
remotely, so you have to go through the machines. Their tokens stay in place, so you don't have to enrol them again.

1. Make the new address reachable **in addition to** the old one (DNS, proxy). In Mirador, open *Settings › Interface* and
   change the interface address and the ingestion address.
2. Switch the machines over:
   - On Linux, run
     `sed -i 's|^MIRADOR_SERVEUR=.*|MIRADOR_SERVEUR=https://new.address|' /etc/mirador-agent/agent.conf`,
     then `systemctl restart mirador-agent`. For a collector, the file is `/etc/mirador-collector/collector.conf` and the
     service is `mirador-collector`.
   - On Windows, change the `MIRADOR_SERVEUR=` line of `C:\ProgramData\mirador-agent\agent.conf` (UTF-8 without BOM), then
     run `Restart-Service mirador-agent`.
   - For a whole fleet, use the
     [`mirador-changer-serveur.yml`](../../deploy/ansible/mirador-changer-serveur.yml) playbook, described below.
3. On the Machines page, check that every machine was seen less than a minute ago and that the “Address used” column shows
   the new address. You can then remove the old one.

The playbook runs with Ansible or Semaphore, on Linux and Windows, for agents and collectors. It first checks, from each
machine, that the new address answers. It then changes only the `MIRADOR_SERVEUR` line, keeps a copy of the file on Linux
and restarts the service. It takes four variables: `mirador_serveur` (required), `mirador_ancien_serveur` (the old
address, recommended), `mirador_hotes` (hosts) and `mirador_lot` (batch). Try it in check mode (`--check`) first.

A machine that still calls an address other than the configured ingestion address gets an “other address” badge. A banner
at the top of the Machines page lists them. Ignore it if you did mean to use that name, for example an internal address on
the local network.

If the interface gets a new name too, passkeys (they're tied to the name), trusted devices and Web Push notifications have
to be set up again.

<a id="problemes-courants"></a>
## Common problems

When a machine stops sending, run the diagnostic on that machine:

```sh
sudo /var/lib/mirador-agent/bin/current -diagnostic     # Linux
sudo /usr/local/sbin/mirador-agent -diagnostic          # FreeBSD
sudo /var/lib/mirador-collector/bin/current -diagnostic # collector
```

```powershell
& 'C:\Program Files\mirador-agent\mirador-agent.exe' -diagnostic -config C:\ProgramData\mirador-agent\agent.conf
```

It follows the path of a send: the address, the proxy, DNS, the port, the certificate, the server's answer to the token,
the machine's clock and the batches waiting on disk. It tells you where things are stuck and what to do, in French. It
sends a single request to the server, which changes nothing, and never shows the token.

| Symptom | Likely cause |
|---|---|
| "jeton d'enrôlement invalide, déjà utilisé ou expiré" (invalid, used or expired token) | The token has already been used or has expired. Create another one. |
| "nom déjà utilisé par une autre machine" (name already used) | Pick another name (`--nom`, `NOM=`). |
| The machine doesn't show up in *To approve* | The machine probably can't reach the server over HTTPS. Look at `journalctl -u mirador-agent` on Linux, `C:\ProgramData\mirador-agent\donnees\agent.log` on Windows. |
| `x509: certificate signed by unknown authority` | The certificate comes from an internal authority. Add the `--ca` option. |
| PowerShell can't download (Windows Server 2016/2019, Windows 10) | The server only accepts TLS 1.3. Tick “Accept TLS 1.2 (older Windows)” in *Settings › Security*, “Access” block (or set `MIRADOR_TLS_12=oui` in `server.conf`), or use the MSI. |
