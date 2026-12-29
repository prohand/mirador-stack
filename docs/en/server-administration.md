# Administering mirador-server from the command line

All commands run inside the container (nothing to install):

```bash
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf aide
```

Below, `MS` stands for `docker exec mirador-server /mirador-server -config /etc/mirador/server.conf`.
Options go **before** the machine name. Each action is written to the
audit log (never the tokens or enrolment tokens).

## Fleet size (SPEC.md § 141)

Nothing to set: mirador counts the approved machines, adds a 20 % margin
and adjusts its limits on its own, without a restart (every 5 minutes). For
about thirty machines, these are the usual limits.

- **Settings › Data retention › Fleet size**: number of machines seen,
  size used, limits, recommended container memory and disk (warning if the
  container memory limit is too tight). Optional field "Plan for more
  machines" before a large batch of new machines (empty = automatic).
- What follows from it:

| Machines | Max series | Target memory (GOMEMLIMIT) | Decoded / small / binary requests | Log buffers |
|---|---|---|---|---|
| up to 33 | 40,000 | 230 MiB | 4 / 16 / 2 | 1 |
| 50 | 60,000 | 255 MiB | 4 / 16 / 2 | 1 |
| 200 | 240,000 | 780 MiB | 4 / 20 / 2 | 5 |
| 500 | 600,000 | 1.8 GiB | 10 / 50 / 2 | 11 |
| 1,500 | 1,800,000 | 5.2 GiB | 30 / 150 / 5 | 32 |

- Container memory: **1.5 times** the target memory (Docker hard limit,
  `mem_limit` in the compose file), so ~345 MiB recommended for a small fleet (300 MiB is enough: alert
  only below 1.25 times the target memory), ~380 MiB
  for 50 machines, ~8 GB
  for 1,500. If `GOMEMLIMIT` is given to the container, mirador keeps it.
- **Keep at least 64 MiB between `mem_limit` and `GOMEMLIMIT`**: Go does
  not count the metrics database files loaded in memory (~50 MiB seen),
  Docker does. Without this room the kernel kills the server (seen with
  260 MiB under 300m). With 300m: `GOMEMLIMIT` at most 230 MiB. Otherwise
  the Health page warns (“Garbage collector” line), and mirador never sets
  its own cap higher.
- Disk (estimate, to be checked by measurement): ~73 MB per machine with
  the default durations. 50 machines ≈ 4 GB; 500 ≈ 37 GB; 1,500 ≈ 110 GB.
  Raise the size limits on the same page.

## Machines

| Need | Command |
|---|---|
| List machines (status, version, last received, addresses) | `MS machines` |
| Enrolment token (single use, 24 h by default) | `MS jeton` or `MS jeton -duree 2h` |
| Still-usable tokens, revoke a leaked token | `MS jetons` then `MS revoquer-jeton NUMBER` |
| Approve a waiting machine | `MS approuver NOM` (token limited to the request's address) or `MS approuver -sans-ip NOM` |
| Refuse a machine | `MS refuser NOM` |
| Cut off a machine's access | `MS revoquer NOM` (takes effect within 60 s) |
| Token without enrolment (manual install) | `MS token NOM` (shown only once; older ones are revoked) |
| Allowed addresses for the token | `MS ips NOM "203.0.113.7, 2001:db8:1:2::/64"`; `MS ips NOM ""` = all |
| Site, environment, group | `MS etiquettes -site bureau -env vm -groupe dns NOM` |

A machine that changes address gets 403 errors: it keeps its data and
retries. `MS machines` shows its new address ("DERNIÈRE IP", last IP); you
only need to fix the list with `MS ips`.

## LAN collector (mirador-collector)

The collector reads devices that have no agent (Synology, UniFi,
printer…) from the LAN (SPEC.md § 23.13). Part 3 of step 6: it installs,
enrols, receives its configuration and its updates; the data (syslog,
SNMP, probes, UniFi) comes with parts 4 to 6.

1. Machines › **+ Add a machine** › **LAN collector**, name (e.g.
   `collecteur-lan`), "Create the install command".
2. On a Debian/Ubuntu machine on the LAN (an LXC container is enough), as
   root: paste the command shown (`…/install/collecteur`, then
   `MIRADOR_JETON=… bash mirador-collector-install.sh --serveur …`).
3. Approve it in Machines › To approve ("Collector" badge afterwards).
4. Collector page › **Devices collected**: attach the devices, or create
   them from Machines › + Add a machine › Agentless device › *Collected
   by*. The collector is only allowed to send data for them.

Server unreachable (0.6.36): like the agent, the collector keeps on disk
what no longer fits in memory (`/var/lib/mirador-collector/tampon`,
20 MiB at most, `MIRADOR_TAMPON_DISQUE` to change it), syslog included,
and sends it again after a restart. Certificate probes run 8 at a time
(a network that is down no longer delays the others).

Syslog TLS (part 4):

1. **Settings › Certificates** › *DNS account and Let's Encrypt* (once
   for all collectors):
   DNS provider (deSEC, Cloudflare, OVHcloud, Gandi, Infomaniak or CSC), zone
   (e.g. `exemple.org`) and API credentials, with the least rights needed:
   - deSEC: token with a rule on `_acme-challenge.<certificate name>`;
   - Cloudflare: token "Zone › DNS › Edit" on this zone only;
   - OVHcloud: keys created on the API's `createToken` page, rights
     GET/POST/DELETE on `/domain/zone/<zone>/*`;
   - Gandi: personal access token limited to the domain;
   - Infomaniak: token `domain:read` and `dns:write`;
   - CSC (Domain Manager): API key and Bearer token, rights GET `/zones`
     and POST `/zones/edits` on the zone; without manual approval of
     changes. Slow publication: allow up to 20 min.
   First try recommended with Let's Encrypt's *staging* directory.
   *Maximum wait for DNS publication*: the server checks by itself that
   the record is published (the zone's DNS servers, outgoing port 53) and
   only waits as long as needed; this setting is only a maximum.
2. Collector page › *Syslog TLS*: private listen address of the collector
   (e.g. `192.168.1.10:6514`), certificate name (e.g.
   `syslog.lan.exemple.org`, which must point to this address: LAN DNS or
   A record), senders "device address".
3. The collector sends its request, the server gets the certificate (1 to
   5 min), the collector starts listening. The **step-by-step progress**
   (DNS account, request received, current Let's Encrypt step, certificate
   obtained, listening) is shown on the collector page and in Settings ›
   Certificates; the page reloads by itself while a step is moving. On each
   device: syslog over TCP + TLS to the certificate name and the chosen
   port.

SNMP v3 and probes (part 5), on the collector page: choose the device
(attached), its address, the preset (*synology* or *standard*), the SNMP
v3 user and its two passwords (DSM: Control Panel › Terminal & SNMP ›
SNMP v3, SHA authentication and AES encryption). Probes: one line
"address:port device" per HTTPS service on the LAN.

Follow-up on the collector: `journalctl -u mirador-collector -f`.
Uninstall: `bash mirador-collector-install.sh --desinstaller`.

Signature checked on reinstall (review of 28 Nov): if a public key is
already known (`--cle-publique`, or
`/etc/mirador-collector/cles-publiques.txt` from a previous install), the
script uses `openssl` 3 to check, **before running the binary**, the
signed manifest sent with it (signature, product, architecture,
fingerprint, size), then runs `-version` under the `mirador-collector`
account (never as root). Refused if: wrong signature, unsigned "embedded"
binary (publish the signed version of the collector first), openssl
missing or < 3.0, version older than the installed one (unless
`--accepter-version-ancienne`). `--sans-verification-signature` skips the
check (not recommended).

Network listening limited by systemd (review of 28 Nov): the collector
can only listen over TCP on a port from 1024 to 65535 (the syslog port
chosen in the interface); any UDP listening or listening on a port < 1024
is refused by the kernel (`SocketBindDeny`, systemd 249 or newer; ignored
otherwise). Check: `systemctl show mirador-collector -p SocketBindDeny`.

Process companion (0.6.13 and later): the
`mirador-collector-processus` service reads the processes of the
collector's machine (name, CPU, memory, account; never the command lines)
for the "Machine" page and the "probable cause" of alerts. It has no
network, runs under the `mirador-processus` account and runs from
`/usr/local/libexec/mirador-collector-processus`, placed there by root:
the collector, which listens on the LAN, can neither replace it nor
control it. It is installed (and updated) by the install script: run it
again once after updating the collector to 0.6.13.
Check: `systemctl status mirador-collector-processus`.

DHCP server search (optional): run the collector install script again with
`--dhcp`. A separate service, `mirador-collector-dhcp`, runs for a few seconds
every 15 min under the `mirador-dhcp` account, with the sole right to listen on
UDP port 68. The collector itself gains no right. The machine's firewall must
let this port in. To stop it: run again with `--sans-dhcp`. It is updated by the
install script. Check: `systemctl list-timers mirador-collector-dhcp.timer`.

## OPNsense (Telegraf) to mirador

OPNsense has no agent: it sends its metrics with Telegraf (plugin
`os-telegraf`), in InfluxDB v2 format. mirador receives them directly
(SPEC.md § 23.9), under the same names as today (`cpu_usage_idle`,
`pf_entries`…, label `host`): the "OPNsense" dashboard and the imported
rules work as they are.

1. A machine and its token (shown only once). In the interface:
   Machines › + Add a machine › "Agentless device" (name, site, type,
   group, allowed address, 2FA code); the page then shows the token and
   the Telegraf settings. Or on the command line:

   ```bash
   MS token opnsense
   MS ips opnsense "ADRESSE-PUBLIQUE-DU-PARE-FEU"
   MS etiquettes -site bureau -env firewall opnsense
   ```

   Device already created (for example attached to a collector for its
   syslog and its certificate): machine page › Settings › *Edit the
   machine* › *Token* › **New token** (shown only once). Both work
   together: Telegraf sends with this token, the collector keeps the
   syslog and the certificate probe.

2. In OPNsense, Services › Telegraf › Output, **InfluxDB v2** output:
   - URL: `https://ADRESSE-INGESTION/api/agent/v1/influx` (Telegraf adds
     `/api/v2/write` itself);
   - Token: the one from step 1;
   - Organization and Bucket: any value (ignored by mirador).

3. Check: `MS machines` (last received for `opnsense`), then the
   "OPNsense" dashboard. The machine page also shows this dashboard,
   filtered on the `host` label sent by Telegraf (0.6.11 and later).

The machine name (`instance`) is set by the token; the `host` label sent
by Telegraf is kept. Invalid lines are ignored and counted; compressed
body (gzip) accepted; 4 MiB at most after decompression.
During the parallel-run period, only one InfluxDB v2 output is possible
in the OPNsense interface: switching to mirador stops sending to
VictoriaMetrics (rule `OpnsenseMuet` of the old stack).

## Blocked flows: live map (SPEC.md § 135)

Network menu › *Blocked flows*: inbound flows coming from the Internet
and blocked by the firewalls, live, on a world map and on "My network"
(country → firewall → ports), over 1 h to 30 days.

Two sources, nothing more to install:

- **iptables on the machines**: kernel lines (`IN=… OUT= SRC=… DPT=…`)
  already read by the agent from the journal. The block rule only needs
  to log (`LOG` target with a prefix, e.g. `DROP_IN: `). Also kept in the
  logs.
- **OPNsense**: the collector reads the `filterlog` lines received over
  syslog, keeps only inbound blocks coming from a public address and
  sends counts every 10 s. The lines themselves are not kept (unless
  "Keep filterlog" is ticked in the syslog setting).

To check in OPNsense (once):

1. System › Settings › Logging › **Remote**, syslog destination to the
   collector:
   - **Applications**: the `filterlog` entry ("filter"); "firewall"
     alone only sends the service's log (aliases, reloads);
   - **Levels**: with **info** (blocks are at info level; from "notice"
     upwards, nothing arrives);
   - Save, then **Apply**.
   Finding of 27 Nov: without these two settings, no `filterlog` line
   arrived (`refus` counter "filterlog" at 0).
2. Firewall › Rules › WAN: the block rule (or the default block:
   Firewall › Settings › Logging, "Log packets blocked by the default
   rule") has **logging ticked**.
3. After 1 minute: Blocked flows page, "Blocked by" must show the
   firewall device. On the collector page, the series
   `mirador_collecteur_flux_bloques_total` goes up.

Setting for each machine (SPEC.md § 136): machine page › Settings ›
**Firewall**: automatic reading or only some prefixes (or no reading),
inbound and outbound, lines kept or not in Logs (not by default). The
block shows what the root helper found (iptables, nftables, ufw,
firewalld; logging rules and their rate limit) and, if a rule is missing,
the command to copy. mirador never changes the firewall. Overview:
"Sources" table at the bottom of the Blocked flows page.

Countries: GeoIP database (Settings › Features). "Country of your
firewalls" (same place, FR by default) sets the arrival point of the lines
on the map. Retention: 30 days (addresses: 7 days), in `flux.db` next to
the main database (not in backups: these are only counters).

## Monitoring templates

A template (Linux, Physical machine, Docker, Proxmox VE, Certificates, ZFS,
Software RAID, Web server, Backup, TCP ports, Processes, Reachability) applies in one go what needs to be monitored, with its alerts
and thresholds (SPEC.md § 24).

- Machine page, "Monitoring templates" block: one box per template
  ("★ detected" = found by the agent), a single "Save";
  "Settings…" sets the thresholds for this machine (empty field = group
  or template value) and its lists.
- Lists (Web server, Backup, TCP ports, Processes, Reachability): one
  value per line (address, host:port, file, name…), each tested by the
  machine's agent every minute. Per group in Machines › Templates, per
  machine in "Settings…" (the machine's list replaces the group's).
  "To fill in" badge if there is nothing to test. For an address:
  `non-verifie` (self-made certificate) and `contient=texte` after the
  address. No secrets in the lists: they appear in the metrics. Refusal
  on a machine: `MIRADOR_CHECKS=non` in
  `/etc/mirador-agent/agent.conf`. Refusal of `contient=` only:
  `MIRADOR_CHECKS_CONTIENT=non`. A new or changed `contient=` is taken
  at most once per hour (the old one stays in service meanwhile).
  Link-local addresses (169.254.x.x, fe80::, hosting provider metadata)
  are always refused.
- Masking of secrets in logs: "passwords", "tokens", "API keys" and
  "Authorization / Cookie" always stay active, even if the server sends
  an empty list. Only `MIRADOR_MASQUAGE_PLANCHER=non` in `agent.conf`
  makes them optional.
- Collector: `MIRADOR_SONDES=non` in `/etc/mirador-collector/collector.conf`
  refuses all probes requested by the server (LAN service discovery
  included). Loopback (127.0.0.1, ::1)
  and link-local are refused for the collector's probes; SNMP, UniFi and
  certificates only reach private addresses (checked at connection time,
  even for a DNS name).
- Machines › Templates: templates × groups table (all machines in a
  group get its templates), automatic application of detected templates
  (off by default), expected services and thresholds per group.
- Admin mode: after a correct 2FA code, no more code for 10 min (banner
  at the top, "Leave" to close it), except for account security.
- When a template has a rule equivalent to an imported rule (e.g.
  `LinuxDisqueFaible` and `DisqueFaible`), the imported rule goes silent
  for the machines that carry the template and keeps running for the
  others.
- A setting made by hand (Agent configuration, or "To monitor" on the
  machine) always wins over a template.
- Custom templates (Machines › Templates, "Custom templates"):
  "New template", "Duplicate" a built-in template (rules renamed
  "…Perso"), "Export as JSON" / "Import" to move a template from one
  server to another. A built-in template cannot be changed: duplicate it.
  Do not put a template and its copy on the same machines (duplicate
  alerts). Deletion is possible once it is removed from all machines and
  all groups.

## Agent configuration

JSON document with only the settings to change (same names as the
agent's remote configuration, SPEC § 6.7). Scopes: `defaut`,
`groupe:NOM`, `machine:NOM`; the most specific wins, setting by setting.

```bash
echo '{"intervalle":"60s","logs_debit":100}' | docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf config defaut -
MS voir-config srv-test-mirador
echo '{}' | docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf config defaut -
```

An unknown or out-of-range setting is refused right away. The agent
fetches its configuration every 5 min and restarts cleanly to apply it.

## Signed agent updates

Versions are **signed by GitHub CI** at each `vX.Y.Z` tag
(SPEC § 18.26) and imported from the interface. The server never has the
private key: it only checks the signature.

### Once only: the key

1. On the Windows PC (or any trusted workstation):
   `mirador-release-windows-amd64.exe cle` → creates `cle-mirador.json`
   (encrypted with a passphrase) and shows the **public** key and its
   fingerprint. Keep a copy of `cle-mirador.json` and of the passphrase
   off the PC: a lost key cannot be recovered.
2. GitHub, repository › **Settings › Environments › New environment**:
   `signature`.
   - **Deployment branches and tags** → *Selected branches and tags* →
     **Add deployment branch or tag rule** → *Tag* → `v*`.
   - **Environment secrets**:
     - `MIRADOR_CLE_SIGNATURE` = the whole content of `cle-mirador.json`;
     - `MIRADOR_PHRASE` = the passphrase.
3. Interface: **Agent updates › Public signing key**: paste the public
   key (2FA code); check the fingerprint.

Machines installed afterwards receive the key (root-owned file
`/etc/mirador-agent/cles-publiques.txt`). Those installed **before**: run
the script again once (it keeps everything else):

```bash
sudo bash mirador-agent-install.sh --serveur https://VOTRE-VHOST-INGESTION --mirador \
  --cle-publique CLE_PUBLIQUE --auto-update
```

### For each version

1. Publish the version, either way:
   - **button**: GitHub › *Actions* › *Release* › *Run workflow* (branch
     `main`), enter the version (e.g. `0.6.0`); the workflow checks that
     it is newer than the latest one and sets the tag `v0.6.0`;
   - **tag**: set the tag `vX.Y.Z` on `main` (GitHub › Releases › Draft a
     new release).

   The *Release* workflow checks that CI passed on this commit (without
   running it again; documentation-only commit: first run *Actions* ›
   *CI* › *Run workflow* on `main`), then publishes the server image
   (`:X.Y.Z` and `:latest`) **and** the GitHub Release: signed agent and
   collector (`.manifeste.json`), server without Docker, signing tool,
   `SHA256SUMS`, and notes written from the pull requests.

   Once, for the button: *Settings* › *Environments* › *signature* ›
   *Deployment branches and tags*: add the `main` branch (in addition to
   the `v*` tags), otherwise signing is refused when the release starts
   from the button.
2. Interface: **Agent updates › Import a signed version from GitHub**:
   enter `vX.Y.Z`, 2FA code, **Import**. The server downloads, checks the
   signature and the fingerprint, then publishes.
3. Assign the version, first to one machine to try it, then to all
   (see below).

Fork: set your own repository ("Change repository") and your own key;
without the secrets, its CI publishes the agent unsigned.

### Without GitHub (by hand)

1. Sign on the PC:

   ```bash
   mirador-release-windows-amd64.exe signer -cle cle-mirador.json -version 1.2.0 -arch amd64 mirador-agent-linux-amd64
   ```

2. Publish the binary and its manifest in the interface (Publish a
   version manually), or on the VPS:

   ```bash
   docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf \
     publier "$(cat mirador-agent-linux-amd64.manifeste.json)" - < mirador-agent-linux-amd64
   ```

### Root helper

The root helper (certificates, SMART, firewall) updates **itself** from
the signed and confirmed agent version, when automatic updates are on: it
checks the signature again itself with the key in
`/etc/mirador-agent/cles-publiques.txt` (SPEC § 22.5). To forbid this on
a machine: `MIRADOR_MAJ_RACINE=non` in `/etc/mirador-agent/agent.conf`
(or `--sans-maj-racine` at install); it then only changes when the install
script is run again.

### Changing the key

Set **both** keys in the interface (the current one and the new one),
run the script again with `--cle-publique ANCIENNE,NOUVELLE` on each
machine, replace the GitHub secrets with the new key, then remove the old
one. A key placed on a machine never changes without this option: even a
hacked server cannot put its own key there.

### Assigning a version

First to one machine to try it (machine page › Agent version), then to
all (Agent updates › Version for all machines). On the command line:

```bash
MS cible -machine srv-test-mirador 1.2.0
MS cible 1.2.0
```

Only agents installed with `--auto-update` update themselves. Each one
checks the signature and the fingerprint, and refuses an older version
(unless the manifest is signed with `-retour-autorise`, valid for 7 days
after signing: after that, sign it again). It tests the new version
(`-self-test`) before switching. If it cannot reach the server within
10 minutes, it goes back to the old version and does not retry this one;
`MS machines` shows the failure.

Machine page › "Update" block (SPEC § 44):
- **Retry the update** (after a failure) or **Update now** (assigned
  version not yet installed): the agent checks right away, without
  waiting for the time window (ignored for 24 h for this machine), with
  the same checks (signature, self-test, automatic rollback). 2FA code or
  admin mode; written to the audit log.
- An agent older than this feature does not retry a failed version on its
  own: once, on the machine, `sudo rm /var/lib/mirador-agent/bin/echec.json`
  (collector: `/var/lib/mirador-collector/bin/echec.json`), then the button.

Versions kept on the server (each version weighs ~10 MB per architecture;
those from GitHub are not in the backups): the target, the versions installed or being
tried on a machine, the 2 most recent (setting "Recent versions kept",
1 to 10) and those imported less than 24 h ago, for the fleet's
architectures only. The others are deleted at startup and then every day
(log: "versions de l'agent supprimées"); they can be imported again from
GitHub. Import only takes the fleet's architectures ("all architectures"
box for the rest). "Delete" button: refused for a version in use.

## Updating the server from the interface

*Settings › Server update* (SPEC § 102). The server does not change its
own image: it drops a request that is handled by `mirador-maj-serveur`, a
small service on the VPS (root, outside Docker, no open port). This
service:

- refuses a badly formed version or one that is not newer than the
  installed one;
- checks the image signature (same key as the agents) and downloads it by
  its signed digest;
- stops the server, copies its database to `/var/lib/mirador-maj-serveur/`
  (3 copies kept), changes the image in the compose `.env`, restarts;
- goes back on its own to the old image and the database copy if the new
  version has not started within 3 minutes;
- after a success, tidies up the images: `:X.Y.Z` tag on the new image
  and on the previous one (kept for a manual rollback), removal of the
  `:latest` tag and of older images (never an image used by a
  container). A tool that watches images (Arcane, Watchtower…) then sees
  the real version instead of announcing an update already done.

What the update **never** changes: the `docker-compose.yml`.
A service added later to the reference compose file
(`deploy/serveur/docker-compose.yml`, for example `mirador-olvid`) must be
copied by hand into the one on the VPS; to check:
`docker compose --profile olvid config --services`.

The interface is down for one to two minutes. The progress is shown on
the page (and the request is written to the audit log). 2FA code required,
even in admin mode.

By default, only with the button. "Nightly update" block: turn it on if
you want, with the hour (interface time zone). The server then requests
the latest version by itself during that hour; a version already tried
at night is not requested again (if it failed, it waits for the button).

### Installation (once)

The very first version that contains this service (0.6.0) is still
installed by hand (`docker pull` then restart). After that, on the VPS, in
the folder of the `docker-compose.yml` (not in `/home`, `/root` or `/tmp`,
hidden from the service: the script refuses them; `/opt/mirador` for example):

1. In `docker-compose.yml`, service `mirador-server`: the line
   `image: ${MIRADOR_IMAGE}` and the two volumes
   `./maj:/var/lib/mirador-maj` and `./maj-etat:/var/lib/mirador-maj-etat:ro`
   (see `deploy/serveur/docker-compose.yml`).
2. The script, with the running version and the public key (*Agent
   updates › Public key*). The exact address of the script, pinned to the
   version's commit (`…/mirador-stack/<commit>/deploy/…`), is in the
   Release notes; the tag address below also works, but a tag can be
   moved. The script is short: read it before running it.

   ```bash
   curl -fsSLO https://raw.githubusercontent.com/prohand/mirador-stack/v0.6.0/deploy/serveur/installer-maj-serveur.sh
   ```

   ```bash
   sudo sh installer-maj-serveur.sh --version 0.6.0 --cle-publique 'CLE_PUBLIQUE'
   ```

   It installs the binary after checking its fingerprint **and its
   signature** (manifest `mirador-maj-serveur-X.Y.Z-linux-ARCH.manifeste.json` from the
   Release, key `--cle-publique`, OpenSSL 3 required: Debian 12, Ubuntu
   22.04 or newer), creates `maj/` (for the server, owner 65532) and
   `maj-etat/` (root), writes `/etc/mirador-maj-serveur.conf`, adds
   `MIRADOR_VERSION` and `MIRADOR_IMAGE` to the `.env`, writes the
   systemd units itself (nothing is downloaded for them), enables
   `mirador-maj-serveur.path`, then checks everything.

   Signature missing or wrong: nothing is installed. Versions published
   before mirador-maj-serveur was signed have no manifest: first update
   the server by hand (`docker pull`), or add `--sans-signature` (not
   recommended: only the fingerprint, taken from the same Release, is
   then checked).
3. Restart the server so that it sees the folders:

   ```bash
   docker compose up -d
   ```

4. Check (to do again after a change):

   ```bash
   sudo mirador-maj-serveur verifier -config /etc/mirador-maj-serveur.conf
   ```

The service settings (folder, image, repository, key fingerprint) and the
points to fix are shown in *Settings › Server update*. They can only be
changed on the VPS (`/etc/mirador-maj-serveur.conf`, written by the
script), on purpose: they drive a root service.

If something goes wrong: `journalctl -u mirador-maj-serveur` (full
progress); the database from before each update stays in
`/var/lib/mirador-maj-serveur/avant-VERSION-DATE/`.

VPS restarted during an update: the update is resumed at startup (the new
version is kept if it starts, otherwise the old one is restored). Service
installed before this feature: run `installer-maj-serveur.sh` again once.

Turn off: `MIRADOR_MAJ_DEMANDE=non` in `server.conf`, or
`systemctl disable --now mirador-maj-serveur.path`.

## Backups

See `docs/en/backup-restore.md` (settings, SFTP, S3, restore).

## Alerts

Rules are in the database and re-read by the server within 10 s after a
change. mirador rules (OOM, backups, clock, server disk…) are added at
first startup.

1. Import the current vmalert rules, through standard input
   (`MSI` = `docker exec -i mirador-server /mirador-server -config
   /etc/mirador/server.conf`, with `-i`) — dry run first:

   ```bash
   MSI regles-importer -essai - < /opt/obs/rules/system.yml
   MSI regles-importer - < /opt/obs/rules/system.yml
   MSI regles-importer - < /opt/obs/rules/equipements.yml
   ```

   The report classifies each rule: `exact` (same expression), `approché`
   (adapted, see the note), `impossible` (not imported, or imported
   disabled). `-desactivees` imports everything disabled.

2. View:

   ```bash
   MS regles                  # list, severity, enabled or not
   MS etat-regles             # duration, results and errors of each rule
   MS alertes-en-cours        # active and pending
   MS alertes -limite 100     # history
   ```

3. Change: export, edit the YAML, import again (only changed rules are
   saved, with an audit line):

   ```bash
   MS regles-exporter > regles.yml
   MSI regles-importer - < regles.yml
   MS regle-desactiver TemperatureElevee
   MS regle-activer TemperatureElevee
   MS regle-supprimer TemperatureElevee
   ```

A deleted rule that was a mirador rule does not come back at restart. The
language is PromQL (the one of vmalert), with `lag()` added; details and
limits: SPEC.md § 17.1.

## Silencing and notifications

By default, mirador is in **shadow mode**: it computes everything and
writes in the history what it would have sent, without sending anything.

```bash
MS envois                       # what was sent (or would have been sent in shadow mode)
MS mode actif                   # send for real (channels: part 3)
MS mode ombre
```

Silences (label selector, as in the rules):

```bash
MS silence -pendant 3h -commentaire "migration" '{instance="pve1"}'
MS silence -debut "2026-11-12 22:00" -pendant 1h '{alertname="CpuEleve"}'
MS silences
MS silence-annuler 4
```

Maintenance windows (machine, group or selector; one-off or recurring):

```bash
MS maintenance -debut "2026-11-12 22:00" -pendant 2h machine:pve1
MS maintenance -jours dim -heure 03:00 -pendant 2h groupe:proxmox
MS maintenances
MS maintenance-supprimer 2
```

Inhibitions and dependencies (already set: those from alertmanager.yml,
and "devices via=collector → miradorcollector"):

```bash
MS inhibitions
MS dependances
MS dependance groupe:vms pve1                 # the VMs depend on Proxmox
MS dependance-supprimer 1
```

Containers in a restart loop because of the same failure (SPEC § 220): a
single alert, on the cause. Compose dependencies (`depends_on`) are read
automatically; the others are written in *Alerts › Silences and
dependencies › Container dependencies*, one per line:

```text
regroupement: oui
mail/cs-firewall-bouncer -> mail/crowdsec
mail/crowdsec -> sonde:LAPI CrowdSec
```

- Container: full name or Compose service; probe: name from the Probes
  page (for an API that answers 401 when all is well, set its expected
  code to 401).
- Impacted containers stay in the alert list, marked "impacted by …",
  without notification. The message of the cause says for example "LAPI
  CrowdSec unreachable → crowdsec and cs-firewall-bouncer in a restart
  loop", with the last "fatal" or "error" line of the container.
- An unknown or unreadable dependency: one alert per container, as
  before. `regroupement: non` turns it all off.

Acknowledgement (stops the reminders; the number is in `MS alertes`):

```bash
MS acquitter -commentaire "je regarde" 12
```

Settings (grouping, waits, reminders, link to the interface, time zone):

```bash
MS notif > notif.json                         # edit, then:
MSI notif-reglages - < notif.json
```

**Quiet hours** (0.6.36): from 10 pm to 7 am by default, warnings and
info messages go out **silently**; critical ones always make a sound.
Nothing is delayed. On ntfy, Gotify and Pushover, where the priority decides
the sound, it is lowered during these hours (the end of a critical alert
too). Settings › Notifications › "When to notify", or in
the JSON: `"heures_calmes": {"actif": true, "debut": "22:00", "fin": "07:00"}`
(time in the messages' time zone). To go back to an older server version:
remove this key first (the old server refuses a field it does not know).

**Server disk failure** (0.6.36): if writes of metrics or logs have been
failing without a break for 3 min (disk full, read-only file system…),
`/sante` answers 503 with the reason and the **heartbeat stops**: the
external service (HetrixTools…) then warns you. The agents keep their
data (503 response) and send it again after the repair. Series:
`mirador_ecritures_echec_total{base}`,
`mirador_logs_lignes_perdues_total`, `mirador_logs_blocs_abimes_total`.

## Notification channels

1. Show the settings, save them to a file, add the channel:

   ```bash
   MS notif > notif.json
   ```

   In `"canaux"`, add for example (the token is the one of the current
   bot, the `chat` the one of the Telegram group):

   ```json
   "telegram": {"actif": true, "jeton": "123456789:ABC…", "chat": "-100…",
                "acquitter": true, "acquitteurs": []},
   "heartbeat": {"actif": true, "url": "https://…hetrixtools…", "intervalle": "1m"}
   ```

   For the heartbeat, create a **new** HetrixTools monitor for mirador
   (the Alertmanager one stays for the old stack).

2. Save (secrets are encrypted; afterwards `notif` shows `***`, and you
   can send the file back with `***` to keep a secret):

   ```bash
   MSI notif-reglages - < notif.json
   rm notif.json        # it contained the secrets in clear text
   ```

3. Test, then check the state:

   ```bash
   MS notif-tester telegram
   MS notif-etat           # channels, down or not, queue, heartbeat
   MS envois               # history
   ```

"Acknowledge" button: with `"acquitter": true`, each Telegram alert has a
button; a press stops the reminders (written as "telegram:ID" in the
history). `"acquitteurs": [123456789]` limits the button to these
Telegram accounts (empty = any group member). The bot only reads presses
on its buttons, never the group's messages. The chat must be the numeric
ID of the group (`-100…`).

Backup channel and swapping: `"principal": "telegram", "secours": "ntfy"`;
to swap, exchange the two values and send the file again.
`"tous": ["critical"]` sends critical alerts on all active channels.
An ntfy or SMTP server on the local network needs `"reseau_prive": true`.
Even then, the server machine itself (127.0.0.1, ::1) and link-local
addresses (169.254.x, including cloud metadata) stay refused (SPEC § 181).

The mode stays **shadow** until `MS mode actif` has been run (refused if
the main channel is not configured).

## Comparison with vmalert

Removed on 8 Dec (SPEC § 161): the old monitoring has been stopped since
24 Nov. The commands `vmalert-reglages` and `comparer-vmalert` no longer
exist; the table of differences and the setting are erased on update.

## Web interface (fallback)

The interface replaces most of these commands (`docs/en/web-interface.md`).
If you can no longer log in:

- `utilisateurs`: list of accounts;
- `utilisateur-secours NOM`: temporary password (shown once), 2FA
  and single sign-on link erased, account re-enabled;
- `console-ips-vider`: empties the interface's allowed address list.
