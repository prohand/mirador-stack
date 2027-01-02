# Administering mirador-server from the command line

This page is the reference for the server commands, and for the settings that need a trip to the terminal: collector,
OPNsense, signing key, updates. The web interface does almost everything else.

There's nothing to install. The commands run inside the container, and `aide` prints the full list:

```bash
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf aide
```

Below, `MS` stands for `docker exec mirador-server /mirador-server -config /etc/mirador/server.conf`.
Always put options **before** the machine name. Every action goes to the audit log, but a token is never written there.

<a id="fleet-size-specmd--141"></a>
## Fleet size

Mirador adapts to the number of machines by itself. It counts the approved ones, adds a 20% margin and adjusts its limits
every 5 minutes, without a restart. With thirty machines or so, you have nothing to set.

The “Fleet size” block, in Settings › Data retention, shows the number of machines seen, the size used, the limits, and
the recommended memory and disk. It warns you if the container's memory limit is too tight. Before a large batch of new
machines, fill in “Plan for more machines”; left empty, the calculation stays automatic.

This is what Mirador uses for each size, margin included:

| Machines | Max series | Target memory (GOMEMLIMIT) | Decoded / small / binary requests | Log buffers |
|---|---|---|---|---|
| Up to 33 | 40,000 | 230 MiB | 4 / 16 / 2 | 1 |
| 50 | 60,000 | 255 MiB | 4 / 16 / 2 | 1 |
| 200 | 240,000 | 780 MiB | 4 / 20 / 2 | 5 |
| 500 | 600,000 | 1.8 GiB | 10 / 50 / 2 | 11 |
| 1,500 | 1,800,000 | 5.2 GiB | 30 / 150 / 5 | 32 |

### Container memory

Give the container **1.5 times** the target memory. This is Docker's hard limit, `mem_limit` in the compose file. That
comes to about 345 MiB for a small fleet, 380 MiB for 50 machines and 8 GB for 1,500. A small fleet gets by with 300 MiB:
the warning only appears below 1.25 times the target memory.

If the container is given a `GOMEMLIMIT`, Mirador keeps your value. The compose file we provide does this (230 MiB, under a
300 MiB limit), so raise both as your fleet grows.

**Keep at least 64 MiB between `mem_limit` and `GOMEMLIMIT`.** Docker counts the metrics database files loaded in memory
(about 50 MiB), Go doesn't. Without that room, the kernel ends up killing the server. With a limit of `300m`, don't go
above 230 MiB for `GOMEMLIMIT`. If the gap is too small, the “Garbage collector” line on the Health page says so. When
Mirador picks its own cap, it always leaves this gap.

### Disk space

Allow about 73 MB per machine with the default retention, which makes roughly 4 GB for 50 machines, 37 GB for 500 and
110 GB for 1,500. These are estimates, so check them against real usage. You can raise the size limits on the same page.

## Machines

These commands cover the life of a machine, from enrolment to cutting off its access. A machine uses two kinds of token:
an enrolment token, which works once to introduce itself, then its own token, which it uses to send its data.

| Need | Command |
|---|---|
| List the machines (status, version, last received, addresses) | `MS machines` |
| Create an enrolment token (single use, valid for 24 h by default) | `MS jeton` or `MS jeton -duree 2h` |
| List the enrolment tokens that still work, then revoke a leaked one | `MS jetons` then `MS revoquer-jeton NUMBER` |
| Approve a pending machine | `MS approuver NOM` (its token only works from the address of the request) or `MS approuver -sans-ip NOM` |
| Refuse a machine | `MS refuser NOM` |
| Cut off a machine's access | `MS revoquer NOM` (takes effect within 60 s) |
| Create a machine's token without enrolment (manual install) | `MS token NOM` (shown only once; older ones are revoked) |
| Choose the addresses allowed for that token | `MS ips NOM "203.0.113.7, 2001:db8:1:2::/64"`; `MS ips NOM ""` allows them all |
| Change the site, environment or group | `MS etiquettes -site bureau -env vm -groupe dns NOM` |

A machine whose address changes gets 403 errors. It doesn't lose anything: it keeps its data and retries. Read its new
address in the “DERNIÈRE IP” (last IP) column of `MS machines`, then fix the list with `MS ips`.

## LAN collector (mirador-collector)

The collector is installed on one machine of your local network and reads the devices that have no agent: Synology, UniFi,
printer, firewall… An LXC container is enough for it.

### Installing the collector

1. Open Machines › “+ Add a machine” › “LAN collector”. Give it a name, for example `collecteur-lan`, then click “Create
   the install command”.
2. On a Debian or Ubuntu machine on the LAN, as root, paste the command shown. It downloads the script
   (`…/install/collecteur`), then runs `MIRADOR_JETON=… bash mirador-collector-install.sh --serveur …`.
3. Approve the collector on the Machines page. It then carries the “Collector” badge.
4. On the collector's page, in the “What this collector collects” block, attach your devices. If they don't exist yet,
   create them from Machines › “+ Add a machine” › “Agentless device”, and choose the collector under “Collected by”.

The collector can only send data for the devices attached to it.

To follow what it's doing, run `journalctl -u mirador-collector -f` on its machine. To uninstall it, run
`bash mirador-collector-install.sh --desinstaller`.

### If the server stops answering

Like the agent, the collector keeps its data and sends it later, syslog included. What no longer fits in memory goes to
disk, in `/var/lib/mirador-collector/tampon`, and survives a restart. This buffer is limited to 20 MiB;
`MIRADOR_TAMPON_DISQUE` changes its size.

### Receiving syslog over TLS

The collector can receive your devices' logs, encrypted. For that it needs a certificate, which the server requests from
Let's Encrypt through your DNS.

**1. Set up the DNS account**, once for all collectors, in Settings › Certificates, “DNS account and Let's Encrypt” block.
Enter the provider, the zone (for example `exemple.org`) and API credentials with as few rights as possible:

| Provider | Rights to give |
|---|---|
| deSEC | A token with a rule on `_acme-challenge.<certificate name>` |
| Cloudflare | A “Zone › DNS › Edit” token, on this zone only |
| OVHcloud | Keys created on the API's `createToken` page, with GET, POST and DELETE rights on `/domain/zone/<zone>/*` |
| Gandi | A personal access token limited to the domain |
| Infomaniak | A token with `domain:read` and `dns:write` |
| CSC (Domain Manager) | An API key and a Bearer token, with GET `/zones` and POST `/zones/edits` rights on the zone, without manual approval of changes. Publication is slow: allow up to 20 min |

Make your first attempt with Let's Encrypt's *staging* directory. The server checks by itself that the record is published,
by asking the zone's DNS servers (outgoing port 53). It only waits as long as it has to: “Maximum wait for DNS publication”
is just an upper limit.

**2. Start listening**, on the collector's page, “Syslog TLS” block. Choose the private address and port to listen on (for
example `192.168.1.10:6514`), then the certificate name (for example `syslog.lan.exemple.org`). That name must lead to that
address, through the LAN DNS or an A record.

The collector sends its request, the server gets the certificate in 1 to 5 min, then the collector starts listening. You can
follow each step on the collector's page and in Settings › Certificates. The page reloads by itself while a step is moving.

**3. Add the senders** in the same block: the address of each one, and the device it belongs to. Any other sender is
refused.

**4. Set up each device** to send its syslog over TCP + TLS, to the certificate name and the port you chose.

### Reading SNMP and watching certificates

On the collector's page, in the “SNMP” block, choose an attached device, its address, the preset that suits it (*synology*,
*onduleur* for a UPS, or *standard*), then the SNMP v3 user and its two passwords. On a Synology, first turn on SNMP v3 in
DSM: Control Panel › Terminal & SNMP › SNMP v3, with SHA authentication and AES encryption.

The “Certificate probes” block watches the expiry of HTTPS certificates on the LAN. Add one probe per service: its
`address:port` and the device it belongs to. Probes run 8 at a time, so a network that's down doesn't hold up the others.

### Signature check

When you run the script again on a machine that already knows a public key, it checks the binary **before running it**. The
key comes from `--cle-publique` or from the previous install (`/etc/mirador-collector/cles-publiques.txt`). With `openssl` 3,
the script checks the signed manifest: signature, product, architecture, fingerprint and size. It then runs `-version` under
the `mirador-collector` account, never as root.

The install is refused in these cases:

- The signature is wrong.
- The binary is the one embedded in the server, which isn't signed. Publish the signed version of the collector first.
- `openssl` is missing, or older than version 3.0.
- The version is older than the one in place, unless you add `--accepter-version-ancienne`.

The `--sans-verification-signature` option skips the check. It isn't recommended.

### Open ports on the LAN

Unlike the agent, the collector listens on the network. systemd limits what it can open: over TCP, a port from 1024 to 65535
(the syslog one, chosen in the interface); over UDP, port 2055 only, for NetFlow. The kernel refuses anything else. This
protection (`SocketBindDeny`) needs systemd 249 or newer; older versions ignore it.

To check it: `systemctl show mirador-collector -p SocketBindDeny`.

### Processes on the collector's machine

A separate service, `mirador-collector-processus`, reads the processes of the collector's machine: name, CPU, memory and
account, never the command lines. The machine's page and the “probable cause” of alerts use this data.

This service has no network access and runs under its own account, `mirador-processus`. Its program,
`/usr/local/libexec/mirador-collector-processus`, belongs to root: the collector, which is exposed to the LAN, can neither
replace it nor control it. Only the install script puts it there and updates it. So run the script again once if your
collector dates from before version 0.6.13.

To check its state: `systemctl status mirador-collector-processus`.

### Looking for unknown DHCP servers

This search is optional. To turn it on, run the collector's install script again with `--dhcp`; to turn it off, with
`--sans-dhcp`.

A separate service, `mirador-collector-dhcp`, then runs for a few seconds every 15 min. It uses the `mirador-dhcp` account,
whose only right is to listen on UDP port 68; the collector itself gains no rights. The machine's firewall must let this
port in. This service, too, is updated by the install script.

To check that it's scheduled: `systemctl list-timers mirador-collector-dhcp.timer`.

## OPNsense (Telegraf) to Mirador

OPNsense has no agent. It sends its own metrics with Telegraf (the `os-telegraf` plugin), in InfluxDB v2 format. Mirador
receives them directly and keeps Telegraf's names (`cpu_usage_idle`, `pf_entries`…, `host` label), so the “OPNsense”
dashboard and your imported rules work as they are.

1. Create the device and its token, which is shown only once. In the interface, open Machines › “+ Add a machine” ›
   “Agentless device”, then enter the name, site, type, group and allowed address. The page then shows the token and the
   Telegraf settings. On the command line:

   ```bash
   MS token opnsense
   MS ips opnsense "ADRESSE-PUBLIQUE-DU-PARE-FEU"
   MS etiquettes -site bureau -env firewall opnsense
   ```

   If the device already exists, for example because a collector receives its syslog, open the Settings tab of its page,
   then “Edit the machine”, and click “New token”. Both work together: Telegraf sends with this token, and the collector
   keeps the syslog and the certificate probe.

2. In OPNsense, open Services › Telegraf › Output and fill in the **InfluxDB v2** output:
   - URL: `https://ADRESSE-INGESTION/api/agent/v1/influx` (Telegraf adds `/api/v2/write` itself).
   - Token: the one from step 1.
   - Organization and Bucket: whatever you like, Mirador ignores them.

3. Check when `opnsense` was last received with `MS machines`, then open the “OPNsense” dashboard. The machine's page shows
   the same dashboard, limited to this firewall.

The OPNsense interface accepts only one InfluxDB v2 output. If you were already sending your metrics somewhere else, for
example to VictoriaMetrics, that stops.

The machine name (`instance`) is set by the token, and Telegraf's `host` label is kept. Compressed requests (gzip) are
accepted, up to 4 MiB after decompression. Invalid lines are ignored and counted.

<a id="blocked-flows-live-map-specmd--135"></a>
## Blocked flows: live map

The Cybersecurity › Blocked flows page shows, live, what your firewalls block from the Internet. It has a world map and the “My
network” diagram (countries, firewalls, ports), over a period of 1 h to 30 days.

Two sources feed it, with nothing more to install:

- **Machines, with iptables.** The agent already reads the kernel lines (`IN=… OUT= SRC=… DPT=…`) from the journal. The block
  rule only has to log, with the `LOG` target and a prefix, for example `DROP_IN: `.
- **OPNsense.** The collector reads the `filterlog` lines received over syslog. It only counts inbound blocks coming from a
  public address, and sends the counts every 10 s. The lines themselves aren't kept, unless you ask for it in the
  collector's “Syslog TLS” block.

### Setting up OPNsense

To do once:

1. In System › Settings › Logging › **Remote**, set the syslog destination to the collector, click Save, then **Apply**. The
   next two settings matter; without them, no `filterlog` line arrives:
   - **Applications**: choose the `filterlog` entry (“filter”). The “firewall” entry only sends the service's own log
     (aliases, reloads).
   - **Levels**: include **info**, which is the level of blocks. From “notice” upwards, nothing arrives.
2. In Firewall › Rules › WAN, tick **logging** on the block rule. For the default block, the box is in Firewall › Settings ›
   Logging: “Log packets blocked by the default rule”.
3. Wait a minute, then open the Blocked flows page: “Blocked by” should show your firewall. On the collector's page, the
   `mirador_collecteur_flux_bloques_total` series goes up.

### Settings for each machine

On a machine's page, Settings tab, the “Firewall” block decides what the agent reads: every block line, only some prefixes,
or nothing. You also choose the direction (inbound, outbound) and whether the lines are kept in Logs, which they aren't by
default.

The block shows what the root helper found: iptables, nftables, ufw or firewalld, the logging rules and their rate limit. If
a rule is missing, it gives you the command to copy. Mirador never changes the firewall.

The “Sources” table, at the bottom of the Blocked flows page, sums up all the machines.

### Countries and retention

Countries come from the GeoIP database, which you turn on in Settings › Features. In the same place, “Country of your
firewalls” (FR by default) sets where the lines end on the map.

Counts are kept for 30 days, and addresses for 7 days. They live in `flux.db`, next to the main database. This file isn't
backed up, since it only holds counters.

## Monitoring templates

A template applies everything to monitor in one go, with the alerts and their thresholds. There are templates for Linux,
Physical machine, Docker, Proxmox VE, Certificates, ZFS, Software RAID, Web server, Backup, TCP ports, Processes and
Reachability, among others.

### Choosing the templates

On a machine's page, in the “Monitoring templates” block, tick the templates you want and save. Those the agent recognized
are already ticked and carry the “★ Detected · to save” badge. The “Settings…” link changes the thresholds for this machine; an empty field takes the value
of the group or the template.

For several machines at once, open Machines › Templates. The table crosses templates and groups: every machine in a group
gets its templates. You also set the expected services and thresholds per group there, and the automatic application of
detected templates, which is off by default.

A setting made by hand always wins over a template, whether it comes from “Agent configuration” or from the “To monitor on
this machine” block. When a template has the equivalent of an imported rule (for example `LinuxDisqueFaible` and
`DisqueFaible`), the imported rule goes quiet for the machines with the template and keeps running for the others.

### Lists to test

The Web server, Backup, TCP ports, Processes and Reachability templates need a list, with one value per line (address,
host:port, file, name…). The machine's agent tests each value every minute. The “To fill in” badge means the list is empty.

You fill in the list per group in Machines › Templates, or per machine in “Settings…”. The machine's list replaces the
group's.

After an address, you can add two options:

- `non-verifie` accepts a self-made certificate.
- `contient=texte` checks that the page contains this text. A new or changed `contient=` is only picked up once per hour at
  most; the old one is used in the meantime.

Don't put secrets in these lists: they appear in the metrics.

### What a machine can refuse

These settings are made on the machine. The server can't change them.

| Setting | File | Effect |
|---|---|---|
| `MIRADOR_CHECKS=non` | `/etc/mirador-agent/agent.conf` | The agent refuses all the tests from the lists |
| `MIRADOR_CHECKS_CONTIENT=non` | `/etc/mirador-agent/agent.conf` | The agent refuses only the `contient=` ones |
| `MIRADOR_MASQUAGE_PLANCHER=non` | `/etc/mirador-agent/agent.conf` | The basic masking of secrets in logs becomes optional |
| `MIRADOR_SONDES=non` | `/etc/mirador-collector/collector.conf` | The collector refuses every probe requested by the server, including the discovery of LAN services |

Some protections apply without any setting:

- The agent always refuses link-local addresses (169.254.x.x, fe80::), where hosting providers serve their metadata.
- In logs, passwords, tokens, API keys and Authorization and Cookie headers stay masked, even if the server sends an empty
  list.
- The collector's probes never target its own machine (127.0.0.1, ::1) or link-local addresses. For SNMP, UniFi and
  certificates, it only reaches private addresses. This is checked at connection time, even for a DNS name.

### Custom templates

In Machines › Templates, “Custom templates” block, the “New template” button starts from scratch. A built-in template can't
be changed, but “Duplicate” makes a copy of your own, whose rules get a name ending in “…Perso”. Don't put a template and its
copy on the same machines: you'd get every alert twice.

“Export as JSON” and “Import” move a template from one server to another. To delete a custom template, first remove it from
all machines and all groups.

### Admin mode

These changes ask for a 2FA code. After a correct code, admin mode opens and the interface stops asking for 10 min (the
default), except for account security. A banner at the top of the page reminds you; “Leave” closes it.

## Agent configuration

You can change agent settings from the server, without touching the machines. Write a JSON document with only the settings to
change, then give its scope: `defaut` for the whole fleet, `groupe:NOM` or `machine:NOM`. The most specific scope wins,
setting by setting. An empty document (`{}`) clears the settings of that scope.

```bash
echo '{"intervalle":"60s","logs_debit":100}' | docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf config defaut -
MS voir-config srv-test-mirador
echo '{}' | docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf config defaut -
```

The server refuses an unknown or out-of-range setting right away. Agents re-read their configuration every 5 min and restart
cleanly to apply it.

## Signed agent updates

Every version of the agent is signed, and the server checks the signature before offering it to the machines. It never has
the private key.

With the official versions, the key already exists: [Official build or your own build](distribution.md) tells you where to get
it. The sections about the key and publishing are for you if you publish your own versions. GitHub CI then signs them at each
`vX.Y.Z` tag.

### Once only: the key

1. On a workstation you trust, a Windows PC for example, run `mirador-release-windows-amd64.exe cle`. The command creates
   `cle-mirador.json`, encrypted with a passphrase, and shows the **public** key and its fingerprint. Keep a copy of the file
   and the passphrase somewhere other than this workstation: a lost key can't be recovered.
2. On GitHub, in your repository, open **Settings › Environments › New environment** and create the `signature`
   environment:
   - Under **Deployment branches and tags**, choose *Selected branches and tags*, then **Add deployment branch or tag rule**,
     *Tag*, `v*`.
   - Under **Environment secrets**, create `MIRADOR_CLE_SIGNATURE` with the whole content of `cle-mirador.json`, and
     `MIRADOR_PHRASE` with the passphrase.
3. In Mirador, open Machines › Agent updates, then “Public signing key”. Paste the public key and compare the fingerprint
   shown with the one from step 1.

Machines installed afterwards receive the key, in a file owned by root (`/etc/mirador-agent/cles-publiques.txt`). On those
installed **before**, run the script again once. It keeps everything else:

```bash
sudo bash mirador-agent-install.sh --serveur https://VOTRE-VHOST-INGESTION --mirador \
  --cle-publique CLE_PUBLIQUE --auto-update
```

### For each version

**1. Publish the version**, in one of two ways:

- **With the button.** On GitHub, open *Actions* › *Release* › *Run workflow*, branch `main`, and enter the version (for
  example `0.6.0`). The workflow checks that it's newer than the latest one and sets the tag `v0.6.0`. The first time, add the
  `main` branch in *Settings* › *Environments* › *signature* › *Deployment branches and tags*, next to the `v*` tags.
  Otherwise the signature is refused.
- **With a tag.** Set the tag `vX.Y.Z` on `main` (GitHub › Releases › Draft a new release).

The *Release* workflow checks that CI passed on this commit, without running it again. If the commit only changes
documentation, first run *Actions* › *CI* › *Run workflow* on `main`. The workflow then publishes:

- The server image, as `:X.Y.Z` and `:latest`.
- The GitHub Release: the signed agent and collector (`.manifeste.json`), the server without Docker, the signing tool,
  `SHA256SUMS`, and notes drawn from the pull requests.

**2. Import it** in Machines › Agent updates, “Import from GitHub” step: choose the version and click “Import”. The server
downloads it and checks its signature and fingerprint before keeping it.

**3. Assign it**, first to a test machine, then to all of them. The “Assigning a version” section has the details.

If you work from a fork, set your own repository (“GitHub repository”, on the same page) and your own key. Without the
secrets, its CI publishes an unsigned agent.

### Without GitHub (by hand)

1. Sign the binary on your workstation:

   ```bash
   mirador-release-windows-amd64.exe signer -cle cle-mirador.json -version 1.2.0 -arch amd64 mirador-agent-linux-amd64
   ```

2. Publish the binary and its manifest in the interface, with “Publish a version manually”, or from the VPS:

   ```bash
   docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf \
     publier "$(cat mirador-agent-linux-amd64.manifeste.json)" - < mirador-agent-linux-amd64
   ```

   With the new key, add the `.signatures.json` file: in the interface, in its own field; in the command,
   `"$(cat mirador-agent-linux-amd64.signatures.json)"` after the dash.

### Root helper

The root helper reads what the agent can't read by itself: certificates, SMART, firewall. When automatic updates are on, it
updates itself from the signed and confirmed version of the agent. It checks the signature again on its own, with the key in
`/etc/mirador-agent/cles-publiques.txt`.

To forbid this on a machine, put `MIRADOR_MAJ_RACINE=non` in `/etc/mirador-agent/agent.conf`, or install with
`--sans-maj-racine`. The helper then only changes when you run the install script again.

If the `mirador-blocage` script is installed on the machine, the root helper also puts its new version in
`/usr/local/lib/mirador-agent`. The script takes it at its next read. `MIRADOR_MAJ_RACINE=non` forbids this too.

### Changing the key

1. Set **both** keys in the interface, the current one and the new one.
2. Run the script again on each machine with `--cle-publique ANCIENNE,NOUVELLE`.
3. Replace the GitHub secrets with the new key.
4. Remove the old key from the interface.

A key placed on a machine never changes without this option. Even a hacked server can't put its own there.

### Assigning a version

Start with a test machine, then move on to the whole fleet. In the interface, these are the “Test on one machine” and “Deploy
to the whole fleet” steps of the Agent updates page. On the command line:

```bash
MS cible -machine srv-test-mirador 1.2.0
MS cible 1.2.0
```

Only agents installed with `--auto-update` update themselves. Each one checks the signature and the fingerprint, then tests
the new version (`-self-test`) before switching. If it can't reach the server within 10 minutes, it goes back to the old
version and doesn't retry this one. `MS machines` shows the failure.

An agent refuses a version older than its own, unless the manifest is signed with `-retour-autorise`. That permission lasts
7 days after signing; after that, sign it again.

### Restarting an update

The “Update” block on a machine's page offers “Retry the update” after a failure, or “Update now” if the assigned version
isn't installed yet. The agent does it right away, with the same checks and the same automatic rollback. The time window is
ignored for 24 h for this machine. The action needs a 2FA code or admin mode, and is written to the audit log.

Very old agents don't retry a failed version, even with this button. On the machine, run
`sudo rm /var/lib/mirador-agent/bin/echec.json` once (for a collector, `/var/lib/mirador-collector/bin/echec.json`), then
click again.

### Versions kept on the server

A version takes about 10 MB per architecture. The server keeps, for your fleet's architectures only:

- The target version.
- The versions installed or being tried on a machine.
- The 2 most recent ones. The “Recent versions kept” setting goes from 1 to 10.
- Those imported less than 24 h ago.

It deletes the others at startup, then every day, and writes it to its log (“versions de l'agent supprimées”). A version that
came from GitHub can be imported again at any time, so it isn't in the backups. The “Delete” button refuses a version in use.

Importing only takes your fleet's architectures. Tick “all architectures” to get the rest.

## Updating the server from the interface

The Settings › Server update page updates Mirador itself. The server doesn't change its own image: it drops a request, which
is handled by `mirador-maj-serveur`, a small service installed on the VPS. This service runs as root, outside Docker, and
opens no port.

The interface is down for one to two minutes, and the page shows the progress. A 2FA code is always required, even in admin
mode, and the request is written to the audit log.

Here's what the service does:

1. It refuses a badly formed version, or one that isn't newer than the installed one.
2. It checks the image's signature, with the same key as the agents, and downloads it by its signed digest.
3. It stops the server, copies its database to `/var/lib/mirador-maj-serveur/` (3 copies kept), changes the image in the
   compose `.env`, then starts it again.
4. If the new version hasn't started within 3 minutes, it puts back the old image and the copy of the database.
5. If all is well, it tidies up the images. The new one and the previous one carry their `:X.Y.Z` tag, and the previous one
   stays there for a manual rollback. The `:latest` tag and older images are removed, except those a container is using. A
   tool that watches images (Arcane, Watchtower…) then sees the real version.

The update **never** touches the `docker-compose.yml`. If a service is added to the reference compose file
(`deploy/serveur/docker-compose.yml`), like `mirador-olvid`, copy it by hand into the one on the VPS. To check:
`docker compose --profile olvid config --services`.

### Nightly update

By default, nothing happens without your click. The “Nightly update” block lets the server request the latest version by
itself, during the hour you choose (interface time zone). A version already tried at night isn't requested again: if it
failed, it waits for the button.

### Installation (once)

You need a server in version 0.6.0 or newer. Work on the VPS, in the folder of the `docker-compose.yml`. That folder can't be
in `/home`, `/root` or `/tmp`, which the service doesn't see; the script refuses them. `/opt/mirador` is fine.

1. In `docker-compose.yml`, check that the `mirador-server` service has the line `image: ${MIRADOR_IMAGE}` and the two volumes
   `./maj:/var/lib/mirador-maj` and `./maj-etat:/var/lib/mirador-maj-etat:ro`. Use `deploy/serveur/docker-compose.yml` as a
   model.
2. Download the script and read it: it's short. The address below uses the version's tag, and a tag can be moved. The Release
   notes give the exact address, pinned to the commit (`…/mirador-stack/<commit>/deploy/…`).

   ```bash
   curl -fsSLO https://raw.githubusercontent.com/prohand/mirador-stack/v0.6.0/deploy/serveur/installer-maj-serveur.sh
   ```

   Run it with the version in use and the public key (Agent updates › “Public signing key”):

   ```bash
   sudo sh installer-maj-serveur.sh --version 0.6.0 --cle-publique 'CLE_PUBLIQUE'
   ```

3. Restart the server so that it sees the new folders:

   ```bash
   docker compose up -d
   ```

4. Check the installation. Do this again after every change:

   ```bash
   sudo mirador-maj-serveur verifier -config /etc/mirador-maj-serveur.conf
   ```

The script checks the binary's fingerprint **and its signature** before installing it. For that it reads the
`mirador-maj-serveur-X.Y.Z-linux-ARCH.manifeste.json` manifest from the Release, with the key given in `--cle-publique`.
OpenSSL 3 is required (Debian 12, Ubuntu 22.04 or newer). After that, it:

- Creates `maj/` (written by the server, owner 65532) and `maj-etat/` (owned by root).
- Writes `/etc/mirador-maj-serveur.conf` and adds `MIRADOR_VERSION` and `MIRADOR_IMAGE` to the `.env`. Run again from
  another folder, it keeps this file and only changes the compose folder in it.
- Writes the systemd units itself, without downloading anything for them, and enables `mirador-maj-serveur.path`.
- Checks everything.

If the signature is missing or wrong, nothing is installed. The oldest versions have no manifest for this service: in that
case, first update the server by hand (`docker pull`, then restart). The `--sans-signature` option exists but isn't
recommended, because only the fingerprint, taken from the same Release, is then checked.

### Settings, failures and turning it off

The service settings (folder, image, repository, key fingerprint) and the points to fix are shown in Settings › Server
update. They can only be changed on the VPS, in `/etc/mirador-maj-serveur.conf`. That's on purpose: they drive a root
service, which a hacked interface must not be able to hijack.

If an update goes wrong, `journalctl -u mirador-maj-serveur` shows every step. The database from before each update stays
in `/var/lib/mirador-maj-serveur/avant-VERSION-DATE/`.

If the VPS restarts in the middle of an update, the service picks it up at startup. It keeps the new version if it starts,
otherwise it goes back to the old one. If your service is too old for this, run `installer-maj-serveur.sh` again once.

When a version is signed with the [new key](help.md#nouvelle-cle), run `installer-maj-serveur.sh` again once, with the
version in service and the current public key. The script finds the new key in the version, checks that the current key
announces it, then adds it to `/etc/mirador-maj-serveur.conf`. Later server updates must be signed with it.

To turn this feature off, put `MIRADOR_MAJ_DEMANDE=non` in `server.conf`, or run
`systemctl disable --now mirador-maj-serveur.path`.

## Backups

The settings, remote copies (SFTP, S3) and restoring have their own page: [Backing up and restoring](backup-restore.md).

<a id="comparison-with-vmalert"></a>
## Alerts

Alert rules live in the database. At first startup, Mirador adds its own (out of memory, backups, clock, server disk…). You
can add yours, for example those of an existing vmalert. A change is picked up within 10 s.

The language is PromQL, as in vmalert, with `lag()` added.

Some commands read a file from standard input and need `-i`. Below, `MSI` stands for
`docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf`.

### Importing vmalert rules

Start with a dry run, which prints the report without saving anything:

```bash
MSI regles-importer -essai - < /opt/obs/rules/system.yml
MSI regles-importer - < /opt/obs/rules/system.yml
MSI regles-importer - < /opt/obs/rules/equipements.yml
```

The report sorts each rule:

| Result | What it means |
|---|---|
| `exact` | The rule keeps the same expression |
| `approché` (approximate) | The rule was adapted; read the note |
| `impossible` | The rule isn't imported, or it is but disabled |

With `-desactivees`, all the rules arrive disabled.

### Viewing rules and alerts

```bash
MS regles                  # list, severity, enabled or not
MS etat-regles             # duration, results and errors of each rule
MS alertes-en-cours        # active and pending
MS alertes -limite 100     # history
```

### Changing rules

Export them, edit the YAML, then import it again. Only the rules that changed are saved, with an audit line.

```bash
MS regles-exporter > regles.yml
MSI regles-importer - < regles.yml
MS regle-desactiver TemperatureElevee
MS regle-activer TemperatureElevee
MS regle-supprimer TemperatureElevee
```

If you delete a rule that Mirador added, it doesn't come back at restart.

## Silencing and notifications

At first, Mirador is in **shadow mode**. It computes everything and writes in the history what it would have sent, without
sending anything. Look at what would have gone out, then switch to active mode once a channel is set up:

```bash
MS envois                       # what was sent (or would have been sent in shadow mode)
MS mode actif                   # send for real (notification channels)
MS mode ombre
```

### Silences

A silence holds back the notifications of alerts that match a label selector, written as in the rules:

```bash
MS silence -pendant 3h -commentaire "migration" '{instance="pve1"}'
MS silence -debut "2026-11-12 22:00" -pendant 1h '{alertname="CpuEleve"}'
MS silences
MS silence-annuler 4
```

### Maintenance windows

A maintenance window targets a machine, a group or a selector. It happens once or repeats:

```bash
MS maintenance -debut "2026-11-12 22:00" -pendant 2h machine:pve1
MS maintenance -jours dim -heure 03:00 -pendant 2h groupe:proxmox
MS maintenances
MS maintenance-supprimer 2
```

### Inhibitions and dependencies

They save you from getting several alerts for one failure. Mirador already comes with a few. For example, devices read by a
collector (`via=collecteur`) depend on `miradorcollector`. To see them and add your own:

```bash
MS inhibitions
MS dependances
MS dependance groupe:vms pve1                 # the VMs depend on Proxmox
MS dependance-supprimer 1
```

Two machines cannot depend on each other, even through a third one: Mirador refuses. And if older rules made two alerts
silence each other, both are sent.

### Containers looping on the same failure

When several containers keep restarting for the same reason, you get a single alert, on the cause. Mirador reads Compose
dependencies (`depends_on`) by itself. Write the others in Alerts › Silences and dependencies, “Container dependencies” block,
one per line:

```text
regroupement: oui
mail/cs-firewall-bouncer -> mail/crowdsec
mail/crowdsec -> sonde:LAPI CrowdSec
```

Refer to a container by its full name or its Compose service, and to a probe by its name on the Probes page. If an API
answers 401 when all is well, set the expected code of its probe to 401.

The affected containers stay in the alert list, marked “impacted by …”, without a notification. The message about the cause
names them, for example “LAPI CrowdSec unreachable → crowdsec and cs-firewall-bouncer in a restart loop”, with the last
“fatal” or “error” line of the container.

If a dependency is unknown or unreadable, you get one alert per container. `regroupement: non` turns it all off.

### Acknowledging an alert

Acknowledging an alert stops its reminders. `MS alertes` gives you its number:

```bash
MS acquitter -commentaire "je regarde" 12
```

### Notification settings

Grouping, waits, reminders, link to the interface, time zone: it's all in one JSON file, to export, edit and send back:

```bash
MS notif > notif.json                         # edit, then:
MSI notif-reglages - < notif.json
```

### Quiet hours

From 10 pm to 7 am by default, warnings and info messages go out **silently**. Critical alerts always make a sound, and
nothing is delayed. On ntfy, Gotify and Pushover, where the priority decides the sound, Mirador lowers it during these hours,
including for the end of a critical alert.

Change the hours in Settings › Notifications, “When to notify” block, or in the JSON, using the time zone of the messages:
`"heures_calmes": {"actif": true, "debut": "22:00", "fin": "07:00"}`.

If you go back to a server older than version 0.6.36, remove this key first: that server refuses a field it doesn't know.

### If the server's disk stops working

A full disk, or a file system that has gone read-only, stops Mirador from saving anything. When writes of metrics or logs have
been failing without a break for 3 min, `/sante` answers 503 with the reason and the **heartbeat stops**. The outside service
waiting for it (HetrixTools or another) then warns you.

The agents get a 503 too. They keep their data and send it again after the repair. Three series track these failures:
`mirador_ecritures_echec_total{base}`, `mirador_logs_lignes_perdues_total` and `mirador_logs_blocs_abimes_total`.

**Disk full at restart**: Mirador still starts with the rules it already has, and alerts are sent. Nothing is saved while
space is missing. Free some space, then restart the container.

### If the server's clock is wrong

A forward jump of more than one hour is treated as doubtful. Mirador keeps the previous time, deletes nothing and sends you a
message. It takes the new time when at least two machines report it, or when none reports the old one for 30 min.

- Check the server's time with `timedatectl`, then turn synchronization back on.
- If all your machines follow the same wrong time server, the wrong time may be accepted. Nothing is deleted for 24 h, and a
  message warns you if metrics are dated in the future: restore the last backup made before that.

## Notification channels

A channel is where the messages go: Telegram, ntfy, email… You can set everything in Settings › Notifications. On the command
line, the example below sets up Telegram and the heartbeat.

1. Save the current settings to a file:

   ```bash
   MS notif > notif.json
   ```

   In `"canaux"`, add your bot's token and the `chat`, which is the numeric ID of the Telegram group (`-100…`). For the
   heartbeat, create a monitor just for Mirador in HetrixTools or a similar service.

   ```json
   "telegram": {"actif": true, "jeton": "123456789:ABC…", "chat": "-100…",
                "acquitter": true, "acquitteurs": []},
   "heartbeat": {"actif": true, "url": "https://…hetrixtools…", "intervalle": "1m"}
   ```

2. Send the file back, then delete it:

   ```bash
   MSI notif-reglages - < notif.json
   rm notif.json        # it contained the secrets in clear text
   ```

   Secrets are encrypted on the server. From then on, `notif` shows `***` in their place; leave `***` in the file to keep a
   secret as it is.

3. Send a test message, then look at the state:

   ```bash
   MS notif-tester telegram
   MS notif-etat           # channels, down or not, queue, heartbeat
   MS envois               # history
   ```

Nothing goes out until you run `MS mode actif`. That command is refused if the main channel isn't configured.

### The “Acknowledge” button in Telegram

With `"acquitter": true`, every Telegram alert has a button. Pressing it stops the reminders and leaves “telegram:ID” in the
history. `"acquitteurs": [123456789]` keeps the button for these Telegram accounts; an empty list opens it to the whole group.
The bot only reads presses on its buttons, never the group's messages.

### Backup channel

`"principal": "telegram", "secours": "ntfy"` sends alerts through ntfy when Telegram is down. To swap them, exchange the two
values and send the file again. `"tous": ["critical"]` sends critical alerts to all active channels.

### Local ntfy or SMTP server

An ntfy or SMTP server on your local network needs `"reseau_prive": true`. Even with this setting, Mirador refuses the server's
own machine (127.0.0.1, ::1) and link-local addresses (169.254.x, where cloud metadata lives).

## Web interface (fallback)

The interface replaces most of these commands; it's described in [Web interface](web-interface.md). If you can no longer log
in, use these commands, still after `MS`:

| Command | Effect |
|---|---|
| `utilisateurs` | Lists the accounts |
| `utilisateur-secours NOM` | Gives a temporary password (shown once), clears the 2FA and the single sign-on link, re-enables the account and closes its sessions |
| `console-ips-vider` | Empties the interface's list of allowed addresses |
