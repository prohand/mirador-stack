# Detailed interface help

The help texts in the interface fit on one line (SPEC § 26). The details
are here: each "Learn more ›" link in the interface points to a section of
this page.

<a id="securite-mode-admin"></a>
## Security: admin mode

- After a correct 2FA code, the code is no longer asked for during the set
  time (1 min to 1 h, default 10 min).
- `0` turns the mode off: the code is asked for on every sensitive action.
- Account security (passwords, 2FA, passkeys, users) **always** asks for
  the code, even in admin mode.
- These also **always** ask for the code: "Close all others" (sessions)
  and adding a known SSH address by hand.
- It also opens at login (the second factor has just been given).
- A banner at the top of the page shows the end time; "Leave" ends it
  right away.

<a id="securite-adresses"></a>
## Security: allowed addresses

- Empty = all addresses. Otherwise: addresses or prefixes separated by
  commas (e.g. `192.168.1.0/24, 2001:db8::/32`).
- A change must be **confirmed within 2 minutes** (banner at the top of
  the page), otherwise the old list comes back: you cannot lock yourself
  out by mistake.

<a id="conservation-plafonds"></a>
## Left menu

- **Always visible**: Overview, Alerts, Logs, Cybersecurity.
- **Groups to unfold**: Infrastructure, Network, Analysis, Configuration. A click on the line opens or closes it; the choice
  is kept in this browser. The group of the current page opens by itself.
- **Badge of a closed group**: total of the counters of its pages (details on hover).
- **"Edit the menu"**: change the order inside a group, hide a page. "Default" restores the original order.

## Data retention

- Durations: `7d`, `30d`, `720h`, `1y`…
- Limit reached: the oldest data goes first (whole blocks or files, by a
  background task).
- Audit log and alert history: in the database, purged once a day, with
  no size limit (a few MiB per year).
- Only one duration per data type: a duration per group, per machine or
  per log type is not possible with the current storage engines (one
  retention per database, SPEC § 18.6).
- **Databases**: the space of deleted rows is given back to the disk at night, at 4 am (time zone of the backups), when a quarter of the
  database is empty. Once a week at most; pages may wait a few seconds.
- **Mail** (administrators): the trace of messages is kept 1 to 30 days, server by server. It is the same setting as on
  the Mail page. Lowering it deletes the oldest ones within the hour, with no way to cancel
  (confirmation and 2FA code required). "Default values" leaves it as is.

<a id="place-disque"></a>
## What fills the disks

- **Where**: page of a machine, System tab. The "What fills the disk" button leads there from a full disk alert.
- **When**: one read per night, between 2 and 5 am (machine time). Read sooner, every 2 h at most, if the disk suddenly takes
  at least 1 GB and 5% of its size.
- **First time**: about half an hour after the agent update. "Since yesterday" fills in the next day.
- **Shown**: folders and files of at least 100 MB and 1% of the space used, five folder levels at most.
- **Privacy**: in `/home`, a single level under each person's folder, and no file name. Elsewhere, a file is named only if it is
  technical (log, archive, database, VM disk…). No content is read.
- **Not read**: network shares, in-memory disks. Linux only.
- **"Used but not found"**: often a deleted log that a program keeps open. `sudo lsof +L1` gives its name.
- **Read stopped midway**: no new attempt before the next night.
- **Turn off**: `MIRADOR_PLACE_DISQUE=non` in `/etc/mirador-agent/agent.conf`.

<a id="installation-agent"></a>
## mirador server disk full

- Agents keep their measurements and send them again as soon as there is room. Nothing to restart.
- Signing in is refused: mirador must record the 2FA code that was used. A page that is already open still works.
- Free some space on the machine (old Docker images, system logs), then shorten the data retention in Settings.

## Install an agent

- Address used by the script: the **ingestion** address (agents' vhost,
  set in Settings › Interface), not the interface address.
- The script downloads the agent binary (amd64 or arm64, detected) with
  the token and checks its fingerprint.
- The token works only once and expires. Passed through the
  `MIRADOR_JETON` variable, it does not show in the process list; the
  space at the start of the line keeps it out of the bash history.
- The machine must be allowed in the ingestion vhost (nginx).
- Without curl: `wget -O mirador-agent-install.sh …`. Offline:
  `--binaire FICHIER`.
- Automatic updates: option `--auto-update` (kept on the machine);
  without it, run the script again to change version.
- Metrics and logs are then set per machine, per group or for all:
  Machines › Agent configuration ("Machine metrics", "Journal logs",
  "Docker logs").

<a id="machines-en-attente"></a>
## Machines: problems

- **A problem**: silent machine, ongoing alert, disk almost full, or failed agent update. Same number in the "Needs attention" box, the
  "Problems" filter and next to each site.
- **Which one**: written on the machine. Click an alert to open it.
- **"To update"**: security packages to install, counted separately.
- **"To review"** (the orange number in the menu): machines where the agent found something new to monitor. It is not a failure.

## Machines waiting for approval

- One row per machine, oldest request first. Name, site, type and group
  can be fixed on the row before **Approve**.
- Approving gives the machine a token: always **one at a time**.
- More than 5 requests: "Show the other N" link.
- Two orange badges, only **hints** (nothing is blocked):
  - **name to change?**: the name comes from the machine and it is too
    common (`debian`, `ubuntu`, `localhost`, `raspberrypi`, `pve`,
    `vps-…`, `ip-…`…). An alert "debian is not responding" would not say
    which machine it is, and a second `debian` would be refused.
  - **unknown address**: no approved machine has been seen on this
    network (same /24 in IPv4, same /64 in IPv6). Normal for a new
    hosting provider; if you were not expecting a machine, refuse it (the
    token may have leaked). Nothing is flagged for the very first machine.

<a id="cle-publique"></a>
## Updates: public signing key

- **Public** key shown by `mirador-release cle` on your workstation; the
  private key never leaves it.
- The install script fetches it from the server and writes it on the
  machine in a root-owned file (`/etc/mirador-agent/cles-publiques.txt`)
  that the agent cannot change.
- Changing it in the interface does **not** affect machines already
  installed: for them, run the script again with `--cle-publique`.
- Two keys at most: the current one and the next one (to change keys).

<a id="collecte-machine"></a>
## Machine: what is collected

- CPU and memory are always sent with "System".
- Never listed: virtual disks (loop, ram, dm-…), internal interfaces
  (docker, veth, lo…) and system mounts. Setting: Machines › Agent
  configuration.
- The choices go into the agent's typed configuration, applied at its
  next request (5 min at most); no command is sent.
- "Remove" stops sending, and so the related alerts; the history stays.
  Each change is written to the audit log.
- **Collection interval**: 10 s to 1 min (30 s by default). Beyond that,
  graphs and alerts are wrong: an older, longer setting is brought back
  to 1 min. "Silent agent" waits for two missed collections (at least
  1 min) before alerting.

<a id="certificats-agent"></a>
## Machine: monitored certificates

- Always looked for (local files on the machine):
  `/etc/letsencrypt/live/*/cert.pem`, `/etc/ssl/local/*.crt`,
  `/etc/ssl/local/*.pem`, `/etc/pve/local/pveproxy-ssl.pem`,
  `/etc/proxmox-backup/proxy.pem`.
- Added paths: under `/etc`, `/opt`, `/srv`, `/var/lib` or
  `/usr/local`; name ending in `.pem`, `.crt`, `.cer` or `.cert`; never a
  private key; 3 `*` wildcards at most; 20 paths.
- Read at the next run of the root helper (15 min at most).
- A machine can refuse these paths with
  `MIRADOR_CERTIFICATS_DISTANTS=non` in its local file.

<a id="notes-machine"></a>
## Machine: notes

- Free text (role, location, contact, where the room key is…), at most
  4,000 characters. Shown above the machine tabs and on the page of an
  alert about this machine. Empty: field in the Settings tab (admins).
- **No password here**: notes can be read by every account that sees the
  machine, and are copied into backups and the configuration export.
- The audit log records who changed them, not their text.

<a id="inventaire"></a>
## Machine: inventory

- Read by the agent (0.19 or later) once an hour, without running
  anything: vendor, model, chassis type, motherboard and BIOS
  (`/sys/class/dmi`), OS (`/etc/os-release`), CPU model (`/proc/cpuinfo`).
  No serial number.
- Empty or placeholder values ("To Be Filled By O.E.M.") are dropped. A VM
  shows what its hypervisor reports ("QEMU", "VMware"…).
- **Machines › Inventory** page: the whole fleet, search (model, OS,
  BIOS, time server…), [clock sync](#heure) of each machine, CSV export.
- **Windows**: the same information, read from the registry (agent 0.40 or later).
- **Warranty and end of support** (machine page, System tab): the end of
  support is found from the OS (Debian, Ubuntu, Red Hat and derivatives,
  Proxmox, Windows…); a date you enter takes precedence. The warranty is
  entered by hand. To turn it all off: Settings › Features.

<a id="failles-cve"></a>
## Updates: fixed vulnerabilities (CVE)

- For each pending security update (Debian and Ubuntu), the list of
  vulnerabilities it fixes and their severity, in the machine's Packages
  block. Link to the Debian or Ubuntu page of each CVE.
- **Off by default**: Settings › Features › "Vulnerabilities fixed by
  updates (CVE)". When enabled, the server sends `api.osv.dev` the name and
  version of the packages to update, and the distribution; never a
  machine's name or address. Unticking erases everything read.
- An update is checked once a day; the first list arrives within the
  hour. The Linux kernel often fixes hundreds of vulnerabilities: its
  severities fill in over several hours.
- Severity: Ubuntu priority, else CVSS 3 score, else Debian urgency;
  "severity unknown" if nothing is rated yet.
- **Already exploited**: the flaw is in CISA's public list (flaws really used by
  attackers), downloaded once a day; nothing is sent. Alert
  “FailleExploiteeACorriger”: install these updates first.
- The server must be able to reach `https://api.osv.dev` and
  `https://www.cisa.gov`. For information
  only: the update still has to be installed.

<a id="mailcow"></a>
<a id="messagerie"></a>
## Mail (mailcow, Stalwart)

- **One or more servers** (five at most): Mail › Settings › "Add another server". Choose the server at the top of
  the page.
- **mailcow**: System › Configuration › Access › API, "Read-Only Access" block. Enter the public IP address of the
  mirador server in the allowed IPs, activate, copy the key into mirador.
- **Stalwart**: two commands to copy from the settings page, one for the key, the other to receive its events.
  Your web server must let `/hook/` through from Stalwart. It keeps no history: messages show up from then on.
- **Key refused**: is the key copied correctly? Is the mirador server's address allowed (IPv4 and IPv6 if the
  server has both)?
- **Duplicate messages or no subject (mailcow)**: they have no Message-ID. In mailcow,
  `always_add_missing_headers = yes` in `data/conf/postfix/extra.cf`, then restart Postfix.
- **One message, four tabs**: Overview (what happened, in order), Logs, Antispam (each rule, what it counted and
  why), Security (SPF, DKIM, DMARC, country, blocklists, failed passwords from this address).
- **"Outcome unknown"**: went through the antispam, then nothing for an hour. Usually a message older than the first
  read: mailcow no longer had its log lines.
- **The list updates by itself** every 15 seconds. A mailcow message shows up within 30 seconds while the page is
  open; mirador reads once a minute the rest of the time.
- **Kept**: addresses, subject (mailcow, optional), size, score, replies; 7 days, 30 at most. Log lines and
  antispam detail: 7 days.
  Never the content.
- **Actions**: off by default. To release a message, retry the queue, block an address or cut off sending for a
  mailbox: Settings › Actions, with a write key. The mailcow one gives nearly all rights: only turn it on if
  needed. A 2FA code each time, everything is written in the audit log.
- **Hacked mailbox** (mailcow): "Cut off sending" only blocks its main password. Also remove its app passwords in
  mailcow: they have their own rights.
- **IMAP, POP3, SMTP, Sieve** under a mailcow mailbox: green dot, open; struck through, closed for the main
  password. "TLS required": an exchange without encryption is refused.
- **Password possibly stolen**: several failed attempts, then a successful sign-in from a network never seen. Ask
  the person; otherwise change the password and check their forwarding rules.
- **DMARC and TLS reports**: create a mailbox used only for this, write it in the DNS (`rua=mailto:…`), then
  Reports › "Read a mailbox". It is opened read-only. Or upload the files by hand.
  Once the mailbox is set: "To do" gives, for each domain, the missing DNS record, with your address. Mailbox on another
  domain: it also needs a permission record there (`DOMAIN._report._dmarc.…`), otherwise nothing arrives. First report:
  one to two days later.
- **"Stop counting"** (Reports): for a known mailing list or forwarding that you cannot fix. The address is still shown
  separately. It is not allowed for all that: with "quarantine" or "reject", its failing messages are set aside or refused.
- **Seen from the Internet** (Status tab): reverse name of your addresses, and certificate served by ports 25, 465, 587
  and 993. Read once a day. Right away: Domains page, "Read again now".
- **Reverse name (PTR)**: set at the hosting provider of the address, not in your DNS. Without it, Gmail and others refuse
  your emails. For IPv6 too.
- **Certificate already renewed, but the old one is still served**: restart Postfix and Dovecot.
- **"No answer" on port 25**: often closed for outgoing traffic at mirador's hosting provider. Not a failure, no alert.
- **Sorting rules**: on the page of a message, "forwarded to", "discarded", "refused", "out-of-office reply". Read from the
  Dovecot logs, kept for 7 days. A forwarding the person does not know about: the mailbox may be hacked.
- **Charts**: messages, junk and rejected, rejected passwords, delivery time, queue, fullest mailboxes, main correspondents.
  Over 24 hours, 7 or 30 days. Messages rejected before the spam analysis are not included.
  Under "Rejected passwords": the five most insistent addresses, with "Block".
- **Block several addresses**: Protection tab, tick the rows, then "Block in mailcow". Your own addresses have
  no box: "yours". If one of the chosen addresses is yours, nothing is blocked.
- **Scope of the block**: it is done by mailcow or Stalwart, for this mail server only, with no end date. Your other machines do not block the
  address.
- **Country**: flag before the address, if "Country of addresses (GeoIP)" is on (Settings › Features).
- **Most targeted mailboxes** (Protection): the first ten over 7 days, with the number of IP addresses. "Does not exist": neither a
  mailbox nor an alias (mailcow), the stranger guesses names. A single IP address: often a device still using the old password.
- **"Block in mirador"** (Protection, "Rejected passwords"): puts the ticked addresses in the block list, read by your firewalls and
  VPSes. 7 days, then 30 and 90 if they come back. The mailcow write key is not needed, but the list must be turned on (Blocked
  flows › Block list). To unblock: same page.
- **"A user's network"**: a mailbox has already been opened from this network (/24, or /64 in IPv6). mirador then refuses to block the
  address everywhere. A week of sign-ins must have been seen before the first block. A user never seen before, travelling for
  example, is still possible: look at the hosting provider and the targeted mailboxes before blocking.
- **Forwarding to the outside** (Protection, mailcow): each filter rule that sends the emails of a mailbox outside. First
  week: mirador learns, without alerts. Then it warns for each address never seen before. A redirection made by a mailcow
  alias is not a filter rule: it does not appear here.
- **Addresses that send your emails** (Status): yours, as seen in the DMARC reports. Their reverse name is checked too.
  DMARC reports are needed.
- **Automatic setup of mail apps** (Status): `autoconfig` and `autodiscover` of each domain, with the DNS record to copy.
  Optional. The server certificate must also contain these names.
- **Quarantine**: search, domain and sort by score. "Select all" only takes the lines shown.
- **Settings of this mailbox**: how often (15 min to 24 h), messages per read, reading at start, and what to do next:
  nothing, mark as read, or delete. Deleting is permanent (2FA code) and only touches messages whose reports are all
  in mirador.
- **"Internal"**: from one of your mailboxes to another.
- **Export (CSV)**: the messages with the chosen filters, 10,000 at most.
- **Alert "Attack on the mail server"**: 50 rejected passwords or more in one hour, and three times the usual. One a day at most.
- **Alerts**: unusual sending, stolen password, emails waiting, mailbox full, DNS changed, emails failing DMARC,
  new forwarding to the outside, reverse name missing, certificate about to expire, server silent.

<a id="pages-a-jour"></a>
## Pages that update by themselves

- **Overview, Alerts, Machines, Probes, Containers, Events, Tunnels, Tasks, Backups, wall display**: what changes shows up
  within a few seconds. Nothing to reload.
- **An alert's or an incident's own page**: keep it open during the outage. Status, chart and acknowledgement follow.
- **A machine's, probe's, container's or application's own page**: status, alerts and values follow too. So do Applications, Certificates,
  Deadlines, Disks, Power usage, Outages and Domains.
- While you type, select text or tick a box, nothing moves: the update waits.
- **Containers**: CPU and memory every second. "Live" button: pause. No button? The machine's agent is older than 0.52.0.
- **Nothing moves by itself?** Your proxy probably holds responses back (a setting often called "buffering"): turn it off for mirador. The page
  still reloads regularly.

<a id="tunnels"></a>
## Tunnels (Pangolin)

- **Turn off** without losing the settings: Settings › Features, as for mail. Nothing is read any more, no alert is
  sent, the page leaves the menu.
- **Page**: menu › Network › Tunnels, once a server is set. For the first one: Settings › Features, or Integrations. Five servers
  at most, one line per site: open, down, Newt version, traffic.
- **Self-hosted Pangolin**: in `config.yml`, `flags: enable_integration_api: true`, then an https address to port 3003
  (Traefik example in the Pangolin documentation, "Integration API"). This address only needs to be open to the public
  IP address of the mirador server.
- **Key**: in the organisation, "API Keys", with only the "List Sites" permission. mirador uses no other.
- **Address to enter**: the API one (`https://api.example.org`), not the dashboard one.
- **Alerts**: *TunnelCoupe* (5 min, critical) and *PangolinIllisible* (15 min). A site that never connected, or is
  waiting for approval, raises no alert.
- **Is mirador itself behind this Pangolin?** If the whole server goes down, mirador still warns you (it goes out without
  it), but its page can no longer be reached from outside.

<a id="crowdsec"></a>
## CrowdSec

- **Page**: menu › Network › CrowdSec (administrators), once it is set up. To start: Settings › Features, or Integrations.
  Replaces CrowdSec Web UI: overview, bans, alerts with their details, allowlists, CSV exports.
- **Account**, on the CrowdSec server, with a long password of your own:

```bash
cscli machines add mirador --password 'YOUR-PASSWORD' -f /dev/null
```

- CrowdSec in a container: same command after `docker exec crowdsec`. Keep `-f /dev/null`: without it, the command overwrites
  the credentials of the local CrowdSec. A bouncer key is not enough, it cannot read alerts.
- **Address**: the one of the local API (usually port 8080). Same machine with Docker: put both containers on the same Docker
  network, enter `http://crowdsec:8080` and tick "Private network". Another machine: through the local network or a VPN, with the
  same box, or with https. Do not open this API to the Internet.
- **Several CrowdSec servers**: Settings of the page › "Follow another CrowdSec", ten at most. "All" or a single one, at the top of the page.
  One that is down does not affect the others.
- **Up to date**: read every 15 s while the page is open, every minute otherwise.
- **Ban**: an address, a /24 or a /64, with the 2FA code, in every CrowdSec or a single one. Duration from the list, or "other…": `12h`, `3d`,
  `2 weeks`, from one minute to one year. "Require a captcha" instead of a ban: only if your bouncer can show one. Also from the page of an IP address.
  Refused for your machines, your address, the "never blocked" addresses and the CrowdSec allowlists.
- **Unban**: one or several ticked addresses. If it starts over, CrowdSec bans it again: to avoid that, add it to an allowlist.
- **Search** (alerts and bans): `ssh lyon` (both words), `country:FR`, `scenario=crowdsecurity/ssh-bf` (exactly), `-machine:mail` or `NOT mail`,
  `country:(FR OR DE)`, `ip:203.0.113.0/24`, `date>=2026-12-24`. The list of fields is under "How to search".
- **Saved searches**: "★ Searches" button. Each user has their own, 30 at most. Same name: the new one replaces the old one.
- **Deleting alerts**: tick boxes in "One by one", or the button on the page of the alert. Also deleted in CrowdSec, with no way back. Refused while
  the address is banned. CrowdSec only accepts this from its trusted addresses, in its `config.yaml` (then restart it):

```yaml
api:
  server:
    trusted_ips:
      - 127.0.0.1
      - ::1
      - MIRADOR-SERVER-ADDRESS
```

- **Metrics**: what CrowdSec reads, understands and sends. "nothing understood": this log is read for nothing, a collection is probably missing.
  "nothing read any more": file moved, or service stopped. CrowdSec only shows this page to its own machine; to open it to the private network
  (never to the Internet), in `config.yaml`:

```yaml
prometheus:
  enabled: true
  level: full
  listen_addr: PRIVATE-ADDRESS-OF-THIS-MACHINE
  listen_port: 6060
```

  Then, in Settings, one address per line (`http://10.0.0.5:6060/metrics`), one for each machine that reads logs, 20 at most in total.
- **Allowlists**: read only. To change them, on the CrowdSec server: `cscli allowlists add NAME ADDRESS`.
- **Not shown**: the community lists. They do block, but they are tens of thousands of addresses.
- **Elsewhere in mirador**: page of an IP address, Cybersecurity (Attacks, Timeline), Blocked flows, mirador health.
- **Alerts**: *CrowdsecIllisible* (15 min without an answer), *CrowdsecSansAlerte* (nothing for a day, although there are usually
  ten), *CrowdsecPic* (more than 30 alerts in one hour and five times the average).
- **Disable**: Settings tab of the page › "Disable CrowdSec", or Settings › Features. Nothing is read any more, the page leaves the menu, no alert is
  sent. Connection and history are kept. CrowdSec itself keeps running. To bring it back: Settings › Features.
- **Kept**: 90 days (details: 30 days) in `crowdsec.db`, not in the backups: mirador reads again what CrowdSec still has.
- **Removing CrowdSec Web UI**: once the mirador page suits you, stop its container, then delete its account. Its name is in
  `cscli machines list`:

```bash
cscli machines delete ACCOUNT-NAME
```

## Domains

- **Page**: menu › Network › Domains. Figures at the top, then "To do", grouped by domain, most serious first. "What to do"
  gives the record to write in the DNS when mirador knows it (check it before copying). Then the domains ending in the next
  12 months ("↻": renews by itself), and one line per name: expiry, registrar, certificate, DNS servers, email.
- **Domain page**: click on a name. Registry, websites and subdomains (which address and which machine), forged email,
  encryption, allowed authorities, certificates, changes, and your notes (price, renewal, who looks after it; "Edit" to change them).
- **"Read again now"**: reads right away instead of waiting for the next day. Registries and certificates: at least ten minutes
  between two readings.
- **Domain possibly transferred** (critical alert): the registrar changed, the lock was removed, a transfer is in progress or
  the domain is suspended. If it was not you: sign in to the registrar, refuse the transfer, change the password, put the lock
  back. The lock cannot be read for country extensions (`.fr`…).
- **Address of a website changed** (warning): a website points to an address that belongs to none of your machines. New hosting
  provider or CDN: "This is intended" in Cybersecurity. Your other addresses are written in Cybersecurity › Seen from the Internet.
- **Subdomain pointing to a name that is gone**: remove the alias (CNAME) from the DNS, someone else could take over that name.
- **"This is intended"**: under "⋯", on a "To do" item; it is no longer shown, here and in Cybersecurity. To bring it back:
  Cybersecurity, "accepted items".
- **Unknown expiry date**: some extensions (`.eu`, `.de`, `.io`, `.be`…) do not give it. Write it in the domain's notes, field
  "Expires on": same alerts, 30 days then 7 days before. Change it after each renewal.
- **Moving**: Settings › Export / import, "Domains" part: the list and the notes.
- **Where the names come from**: probes, mail servers, and the list at the bottom of the page.
- **DNS servers changed**: critical alert. If it was not you, the domain may have been stolen: sign in to the registrar,
  put the right servers back, change the password, turn on two-factor authentication.
- **Certificates to check**: Settings › Features (off). Reads the public logs through
  `api.certspotter.com`, which receives your domain names. Warns if an authority never seen before issues one.
  Not reported: a certificate from your usual authority for a name already known.
- **Allowed authorities (CAA)**: DNS record that says who may issue a certificate. Without it, any authority can. The line
  to add is suggested from your current certificate. If several authorities are used (subdomains included), list them all:
  a forgotten authority will no longer be able to renew.
- **DNSSEC "no answer from the DNS"**: the server's DNS most likely refuses the question (`systemd-resolved`, set this way on
  Ubuntu). mirador then tries the registry of the extension, if outgoing port 53 is open. If it is filtered, give mirador
  your hosting provider's DNS servers, in its `docker-compose.yml`, under `mirador-server:`:
  `dns: [192.0.2.1, 192.0.2.2]` (example addresses), then `docker compose up -d mirador-server`. First check that a
  container can reach them: `docker run --rm --network NETWORK alpine nslookup example.org 192.0.2.1`.

## Cybersecurity

- **Page**: menu › Cybersecurity (administrators), in eight tabs. "To handle": most serious
  first, with what to do; filter by topic, or arranged by machine.
- **Age**: "for 12 d" on each item. "For more than…": already there when mirador started counting.
- **Settled in the last 30 days**: what has been gone for an hour and a half. A silent machine settles nothing.
- **Attacks**: the most persistent addresses since yesterday: SSH, mail, logins to mirador, web attacks, blocked packets.
  Fewer than 5 wrong passwords (mail and mirador): a typo, not shown.
- **A number in the table can be opened**: the page of the address, over the same period. For blocked packets: which firewall, which port
  (or protocol, such as ICMP), which rule. Ports are kept for 7 days, for the 100 most blocked addresses of each hour; the rest is counted in "protocol and port not recorded".
  Same in Blocked flows, Mail, CrowdSec and the Web traffic rankings.
- **Attack map** (top of Attacks): one circle per country, bigger when there are more addresses; Europe has its own zoom. Two maps to
  choose from: the addresses that got through the firewall, or those it stopped. Since yesterday, or over 7 days.
- **Click a country**: the networks they come from, the machines targeted, and the table below shows only that country.
- **Block a network**: click a country, then "Block" next to the network. Its addresses already seen are listed, to tick or not; nothing
  is sent without your click. The rest of the network is not blocked. The block list must be on.
- **Most targeted ports** (stopped side): in packets, not addresses. A click opens Blocked flows on that port.
- **"Attack on SSH" alert** (Linux, FreeBSD): 100 failed logins or more in one hour on a machine, and three times the busiest hour of the week before.
  It stays 24 h, then closes. Nothing during the first two days after the update.
- **"Slow attack on SSH" alert**: 100 different addresses or more in one day on a machine, with few attempts each, and three times the busiest
  day of the week before. It closes at the end of the next day. Blocking is not enough: switch SSH to keys only.
- **Blocked networks: what came next** (below the map): after a block made from the map, tells from the next day whether that network came back. "Nothing more":
  the block worked. "Not blocked": other addresses of the same network, to block too. "Blocked, still get through": the machine named
  probably does not read the block list. Followed for 30 days; "Stop following" unblocks nothing.
- **▲ 5**: 5 more addresses yesterday than the day before. **New**: nothing from that country in the five days before. Not shown the first
  days (there must be something to compare) nor over 7 days. Days are counted in UTC.
- **Live attacks** ("Live" button): on a phone, or to leave on a wall screen. Circles: addresses that got through since yesterday. Blue line: stopped at the firewall; orange line: reached a
  service. Mail, CrowdSec and websites: up to one minute late. "Hide addresses" if visitors can see the screen. Esc to leave. An
  administrator account is needed; when the session ends, the screen asks to reload the page.
- **SSH keys** (Access tab): which key opens which machines. Give it a name to recognise it. The agent and its root
  helper must be up to date. Files set by `AuthorizedKeysFile` are read too. A machine where other keys may open
  (program, SSH certificates, `Match`) is listed under the table.
- **People**: attach accounts, keys, mailboxes and mirador account to each person. "Record their departure": everything still open,
  the command to close it, and a serious item until it is done. mirador closes nothing itself. Silent machine or stopped
  helper: the access stays "open, not rechecked". Mailbox: read again every hour; closed if disabled, not allowed to log
  in (mailcow) or deleted.
- **Planned departure**: enter the last day next to "Record their departure". An item and a message seven days before, then
  a message the day after with what is still open. Nothing is reported as to be closed before.
- **Their mail** (on the person's page): copies sent outside by a filter rule (mailcow), and the other addresses delivered to
  their mailbox, to give to someone else.
- **Mail forwards** (mailcow): one item per mailbox that sends copies outside, until "This is intended", or 30 days after the
  last copy. Aliases that deliver to another provider are reported too ("outside" in Mail › Mailboxes).
- **mirador account without 2FA**: reported after a week. Whoever has the password first creates it instead of the person.
- **mailcow not up to date**: for information, to handle from two months behind. Stalwart does not give its version.
- **Monthly report**: items fixed, new, open for more than 30 days, figures of the month. "Print" button (or PDF). A
  finished month no longer changes; kept two years. In small: the month before (current month: the same days).
  A message is sent on the 1st, with the figures and the link: Settings › Notifications, under "Weekly summary" (on). "Send now" to see it straight away.
  "Where attacks come from": the top five countries and networks. An address counts once a day. Compared with the month before
  when both months were counted from the 1st.
- **Passwords in the logs**: which program writes them, and of what kind. mirador never knows the secret: the agent masks
  it and counts. The item goes away two days after the last line.
- **Backups**: machines with no backup, late, or with a single copy. Same data as the Backups page.
- **Windows**: antivirus off or out of date, disk not encrypted.
- **Docker images**: Settings › Features › "Newer Docker images" (off). Once a day mirador asks the registry whether the
  tag has newer content. Not compared: images from a private registry, built by you, or pinned with `@sha256`.
- **"This is intended"** ("⋯" button of the line): hides an item; it stays under "accepted items" at the bottom of the card.
  Several at once: tick them, then choose at the bottom of the screen.
  "This is intended everywhere": the same item on all machines.
- **"Remind in 30 days"**: hides the item, then it comes back by itself. "Put back" to see it earlier.
- **Seen from the Internet**: enter your public addresses; the server tries their ports once a day
  (TCP). Do not block the address of the mirador server on these firewalls.
  "No answer": often, everything is closed. A second try, one hour later, confirms it.
- **Tasks and services**: cron, systemd services placed in `/etc`, `rc.local`, `ld.so.preload`.
  Installed software sometimes adds one: alert for information.
- **sudo without a password**: `NOPASSWD` rules. Only the account name is sent.
- **Outdated HTTPS**: sites of your probes that still accept TLS 1.0 or 1.1, tested once a day.
- **Forgotten accounts**: administrator accounts with no login for 90 days. To lock one:
  `sudo usermod -L -e 1 ACCOUNT`; to undo: `sudo usermod -U -e "" ACCOUNT`.
  Also: mirador accounts, and open mailboxes (mailcow only, Stalwart does not give the date).
- **Blacklists**: your public addresses are looked up once a day in six email lists. A list "that does
  not answer": the server's DNS is public or shared, a local one is needed.
- **Fake emails (SPF, DKIM, DMARC)**: [Domains](#domains) page.
- **HSTS**: add `Strict-Transport-Security: max-age=31536000` once the whole site uses HTTPS.
- **Accounts and privileges**: read from the logs of the machine (`useradd`, `usermod`, `passwd`,
  `sudo`). The journal must be sent to mirador.
- **Sensitive files**: accounts, authorized SSH keys, `sudoers`, SSH, PAM, and [your own folders](#traces-et-bilan). Only a
  fingerprint is sent, never the content. Read every 15 min.
- **SSH keys not watched**: run the agent's install command again on the machine (the root
  service was not allowed to read home directories).
- **Do not watch these files**: `MIRADOR_SECURITE=non` in `/etc/mirador-agent/agent.conf`.
- **Badge in the menu**: number of serious items (in red on the page).
- **[Check-up, signs of a break-in, watched files](#traces-et-bilan)**.
- **Table by machine**: most exposed first; "–": nothing, or not measured.
- **Containers with too many rights**: privileged mode, Docker socket, writable host directory.
  Needs an up-to-date agent. A container that needs them: "This is intended".
- **Container ports**: Docker opens them without going through ufw or firewalld. To keep a port
  local: `127.0.0.1:5432:5432`.
- **Failed logins to mirador**: by address, 7 days. The typed name is not kept.
- **Page of an address**: country, hosting provider, blocks, SSH logins and failed requests over
  7 days, "Block" button.
- **Timeline**: everything that happened on a machine or for an address, 30 days. Also from a
  security alert, the page of a machine and the page of an address.
- **"Suspicious chain of actions"**: abnormal SSH login (new address, after many attempts,
  unusual hour, malicious address), then a sensitive change within the hour. If it was you:
  "It's me" on the alert.
- **Unusual hour**: judged after 10 days of logins of the account on the machine.
- **Web attacks**: "Web traffic" must be enabled (Settings › Features) and the agent up to date.
  Only the path is sent, never the parameters. The alert page lists the requested pages and the
  site's answer; “to look at” means that a page did answer.
- **Known malicious addresses**: enable it in Settings › Features. The server downloads public
  lists once a day; it sends no address. Allow outgoing access to: `www.spamhaus.org`,
  `feodotracker.abuse.ch`, `lists.blocklist.de`, `cinsscore.com`, `rules.emergingthreats.net`.
- **Connection to a malicious address**: also needs a firewall that logs outgoing traffic
  (Blocked flows page).
- **Windows**: failed logins, locked or created accounts, remote desktop, log cleared. Run the
  agent's install command again once: it adds the right to read the security log.

<a id="traces-et-bilan"></a>
## Cybersecurity: check-up, signs of a break-in, watched files

For Linux machines with an up-to-date agent and its root helper. Read every 15 minutes. mirador changes nothing on the machine.

**Security check-up** (Cybersecurity › Machines, then the score)
- One score out of 100 per machine: SSH, accounts, updates, firewall, file permissions, Docker, shares, kernel. Up to 38 checks.
- A check that makes no sense (no Samba, LXC container…) does not count.
- A **serious** item: the score stays at 59 at most until it is fixed.
- "This is intended": no longer counts. "Intended everywhere": for every machine. To bring one back: "To handle", "accepted items".
- The score helps you sort. 100 does not mean the machine cannot be broken into.

**Signs of a break-in** (To handle, with an alert)
- Program started from `/tmp`, `/var/tmp` or `/dev/shm`, or that only exists in memory.
- Running program whose file was deleted. Often just an update: restart the service.
- Another account with root rights, library forced into every program (`/etc/ld.so.preload`).
- New file that gives root rights (SUID). `/home`, `/opt`, `/srv`…: read again every 6 hours only.
  More than 300,000 files or a slow disk: not searched, and “To handle” says so.
- A program that lives a few seconds between two readings is not seen.
- An intruder who is already root can lie to the agent: this helps, it is not a guarantee.

**What to do if it was not you**: do not power off right away. Cut the network of the machine, note what is running (`ps auxf`, `ss -tnp`),
then start again from a clean backup and change passwords and keys.

**Watched files** (page of the machine › Settings › Monitoring)
- Without doing anything: accounts (`/etc/passwd`, `group`, `shadow`), sudo, SSH, PAM, cron, services, session startup files.
- Your choice on top: 20 files or folders, under `/etc`, `/opt`, `/srv`, `/usr/local`, `/var/lib` or `/var/www`.
- 200 files per folder, 400 per machine. Bigger: left out, and the page of the machine says so. A network share is not read.
- File added, changed or deleted: one alert. More than 10 at once in a folder: a single alert, with the count.
- A link is not followed, but you are told if one is added or now points elsewhere.
- Only a fingerprint leaves the machine, never the content. File names are sent.
- To refuse the choices made in the interface on a machine: `MIRADOR_FICHIERS_DISTANTS=non` in `/etc/mirador-agent/agent.conf`.

**"Looks like"** (alerts, notifications, timeline)
- Which stage of an attack the event matches (way in, settling in, password theft…), with the number of the public MITRE ATT&CK® classification.
- It looks like it, it is not proof: an SSH key you added yourself looks like it too.

## Alert: see the original logs

- **"Logs that triggered the alert"** on an alert page: web attacks, SSH and Windows logins, stolen mail password, and your
  log alerts. The machine, the address (or your search) and the time are already chosen.
- **Container**: "Container logs at that time", from 15 min before the alert to 1 h after.
- **"Original lines not in the Logs page"**: the log is read and counted on the machine without being sent (web server file),
  or the lines are already deleted (Settings › Retention).

## "Processor taken by the hosting provider" alert

- **What it is**: the hypervisor does not leave the processor to your machine ("steal"). Your programs are not the cause.
- **When**: more than 10 % for 5 min; ends below 5 %. Adjustable in Configuration › Rules.
- **"High CPU" and load**: the message and the alert page give the share taken by the hosting provider, from 5 %.
- **What to do**: send the figure and the time to the hosting provider (`sar -u`, `%steal` column), ask for another physical machine.
- **VM at home**: too many virtual processors on the hypervisor.

<a id="rapport-du-mois"></a>
## Monthly report

- **Where**: Alerts › History › **Monthly report**. The whole fleet's month on one page, to print or keep as PDF.
- **Inside**: uptime, outages, alerts, failed tasks and backups, disks, updates, Internet connection, deadlines in the following 3 months.
- **Current month**: calculated when opened.
- **Finished month**: written once, on the 1st of the next month, then never changes. 24 months kept.
- **First report**: the month before this version was installed is written if its measurements are still there. The next ones come by themselves.
- **Departures**: not in this report, every account can read it.
- **No message sent**: the page is read or printed.

## Log alerts

- Logs page: do a search, then "Alert" › "Alert on this search".
- Choose a number of lines and a duration ("10 lines in 5 min"). Counted per machine.
- Lines are counted as they arrive: a new alert does not look at older ones.
- 30 alerts at most. Pause, change, delete: "Log alerts" page.

## Incident follow-up

- Page of an incident: "I'm on it", "Close", "Reopen", with a note if needed.
- A new alert in a closed incident reopens it.
- Closing an incident does not stop the alert: if it lasts, it stays on the Alerts page.

<a id="unifi"></a>
## Collector: UniFi controller

- **Read-only** local account: UniFi › Admins › add, role "View Only",
  local access only. Or an API key (UniFi OS).
- Certificate fingerprint (self-made certificate), from the collector:

  ```bash
  openssl s_client -connect IP:443 </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256
  ```

  The ":" are removed automatically.
- Passwords and API key: encrypted on the server, never shown again.

<a id="exporteurs"></a>
## Databases

- **At the top**: databases followed, total size, exports, then "To do": what is missing, said once, with the databases concerned.
- **Charts**: choose the measure (activity, connections, memory, size) and the period (1 h to 30 days) for all databases. Drag to zoom:
  every database shows the same moment. Double-click to go back. Red line: the limit, when the database gets close to it.
- **Red or orange edge**: the database itself has a problem. A backup or an old version stays in "To do".

PostgreSQL, MySQL, MariaDB, MongoDB, Redis, Valkey, SQLite and DuckDB: **Databases** page (in the menu once a database is known; otherwise `/databases`).

- **In Docker**: nothing to set up. The machine's agent finds the databases, and the page gives **a single block to paste**
  ("Found in Docker"). It creates an account that only sees the state of the database and starts a small container, the
  exporter. No open port, no collector; also works on a VPS.
  - Nothing shows up? Agent too old, or Docker not read (Containers page empty).
  - "Access denied" with MySQL or MariaDB: the root password changed since the container was created. Create the account by hand.
  - Exporter started by hand: add the label `mirador.base=CONTAINER_NAME`. `mirador.base=non`: the agent does not read it.
  - To stop monitoring a database: `docker rm -f mirador-NAME`, then drop the `mirador` account in the database.
- **Outside Docker, needed**: a collector on the same local network, and the database exporter (`postgres_exporter`,
  `mysqld_exporter`, `mongodb_exporter` or `redis_exporter`). The commands and the "Keep" filter to paste are on the page, "Monitor a database".
- **Shown**: connections in use, transactions or queries per second, slow queries, share read from memory, deadlocks,
  size of each database and its growth over 7 days (PostgreSQL), replica delay, version that no longer gets fixes,
  machine without a known backup.
- **Alerts ready to use**: database unreachable, connections at 85%, replica stopped, replica more than 5 min late,
  transaction forgotten for more than 30 min, PostgreSQL database growing by more than half its size (and 2 GB) in a day.
- **MongoDB**: connections, operations, cache, size, replica set members and their delay. Alerts: member lost, replica more
  than 5 min late.
- **Redis and Valkey**: memory and its limit, keys evicted for lack of room, last write to disk, replica. Alerts: memory at
  90% when Redis is not allowed to remove keys, failed write, replica cut off. Not monitored yet: kept apart, folded. It is
  often a plain cache.
- **Database export**: a backup made for the database itself (`pg_dump`, `mysqldump`, `mongodump`…), recognised among those
  mirador already follows. "None known" is not an alert: the machine's copy is still a backup. In Docker, "Make an export
  every night" gives the script. mirador exports nothing itself.
- **"unreachable"**: the exporter answers, not the database. **"no more readings"**: the exporter, the collector
  or the agent no longer answers.
- **PostgreSQL replica**: if the primary stops while nothing was pending, the replica says "up to date". "Database
  unreachable" on the primary is what warns you.
- **Not possible**: PostgreSQL or MySQL on a VPS without a collector and outside Docker.

**SQLite and DuckDB** (Linux): plain files, with no server to query.

- **Nothing to set up**: the agent finds those a program keeps open, containers included, every 15 minutes.
- **Shown**: size, growth over 7 days, journal, last write, program or container, machine without a known backup.
- **Never read**: the data. Only the size and the first 16 bytes (the file type) are looked at.
- **One is missing?** It is only opened now and then: give its path in `/etc/mirador-agent/agent.conf`, for example
  `MIRADOR_BASES_CHEMINS=/srv/app/ventes.duckdb` (several: separated by commas, `*` allowed).
- **None at all, or a container's is missing?** See "Not searched, or not everywhere" under the table: machines without a
  root helper, or whose helper is too old or lacks a permission, and the command to run again.
- **Alerts**: database growing by more than half its size (and 2 GB) in a day; journal over 1 GB not emptied for 6 h.
  In that case restart the application; never delete the `-wal` or `.wal` file, it contains data.
- **Do not look for them**: `MIRADOR_BASES_FICHIERS=non` in the same file.
- **LXC, Incus containers**: install an agent inside, the host's agent does not look into them.
- **Not found**: encrypted databases, browsers (on purpose), at most 30 databases per machine (the largest).

<a id="consommation"></a>
## Power consumption

Menu › **Consumption**, as soon as a device reports its watts (otherwise `/energy`).

- **Sources**: UPS plugged into a Synology NAS read over SNMP; UPS with a network card read over SNMP; a server's management card (iDRAC, iLO…); UPS monitored by
  NUT, with `nut_exporter` read by the collector.
- **Shown**: watts right now, 24 h average, kWh and cost per month and per year, 30-day curve.
- **Cost**: give the price per kWh in the page settings.
- **"Power to be given"**: the UPS only tells its load in %. Give its maximum power in **watts** (not VA).
- **Same UPS seen twice** (USB on the NAS and network card): it is counted twice. Set one to "no" in the settings.
- **Total**: once there is a UPS, management cards are not added, so that a server behind it is not counted twice. Can be
  changed for each device.
- **Turn the page off**: Settings › Features › "Power consumption". Nothing is computed then; the settings are kept.
- **Accuracy**: a UPS is often off by 5 to 10%. It is not a meter.

<a id="place-docker"></a>
## Docker: space to reclaim

- **Where**: Containers › **Space to reclaim**. Images and volumes without any container, even a stopped one, and the build cache.
- **To do once**: run the agent's install script again on the machine (the page gives the command). It updates the agent and
  opens three more reads on the Docker relay, which stays read-only. Settings and key are kept.
- **Reading**: once an hour. After a clean-up, wait for the next reading.
- **mirador deletes nothing**: it gives commands to copy, with every name written out.
- **Images**: harmless if they come from a registry, Docker downloads them again. An image built locally would have to be rebuilt.
- **Volumes**: they hold data. Deleting is permanent: look inside and back up first.
- **Volume sizes**: not read, Docker would have to go through all their files. A command to copy gives them.
- **Your own relay** (`--docker-proxy`): also allow `GET /images/json`, `/volumes` and `/system/df`
  (tecnativa relay: `IMAGES=1`, `VOLUMES=1`, `SYSTEM=1`).
- **Podman**: same page, `podman` commands. No build cache.

<a id="hors-site"></a>
## Off-site copy

- **Where**: Backups › **Off-site**. Does each VM or machine have a copy elsewhere, and how old is it?
- **On its own**: a location is "off-site" if the PBS server keeping it is on another site than the machine (site set on each machine's page).
- **You have to say it**: S3 storage, network share, restic or borg to another place. Choose "off-site" in the bottom table.
- **In orange**: no off-site copy, or one older than 8 days.
- **Nothing is counted** while no location is off-site: the page says so, with no badge.
- **Backup report**: one line with what has no recent copy outside. No alert.
- **Limit**: mirador knows a copy exists, not that it restores. See the Tests tab.

<a id="disques"></a>
## Disks

- **Where**: Machines › Inventory › **Disks**. Every disk in the fleet, the most damaged first.
- **Source**: the agent's root helper (SMART, with `smartmontools`) on physical machines; Synology NAS read over SNMP.
- **"To replace"**: sectors the disk can no longer read, replaced sectors rising over 28 days, or an SSD spare almost used up.
- **"To watch"**: a few replaced sectors but stable, a hot disk, or rising cable errors (change the cable first).
- **Commands**: `smartctl -t long` starts a test lasting several hours, harmless; `smartctl -a` shows the result. mirador does not run them.
- **Alerts** ("Physical" template): unreadable sectors, new uncorrected errors, NVMe spare below 20% (adjustable).
- **Sleeping disk**: it is not woken up to be read. The page shows its last known values, for 7 days.
- **Behind a RAID card**: the card often hides the disks. Look at the management card's page instead (iDRAC, iLO…).
- **Limit**: a disk can fail without any sign. Keep backups.

<a id="taille-des-vm"></a>
## VM sizing

- **Where**: Machines › Inventory › **VM sizing**.
- **What it is**: what each VM or container was given, compared with its busiest half hour over 30 days.
- **Sources**: Proxmox (agent and root helper on the node), ESXi, Hyper-V, libvirt.
- **A VM's memory**: read by the agent installed inside. Without an agent it is not judged: the host also counts the cache, so the figure would be too high.
- **"Too early"**: 7 days of measurements at today's size are needed. After a change of size, the count starts again. Better: wait 30 days.
- **Commands**: to copy, for Proxmox only. A VM needs a full stop then a start. mirador changes nothing.
- **Before shrinking**: think of rare jobs (year-end closing, big update).
- **Calculation**: kept for one hour.

<a id="comparer"></a>
## Compare two machines

- **Where**: Machines › Inventory › **Compare**, or the "Compare" button on a machine's page.
- **What for**: two machines should be the same, and one is doing worse.
- **Compared**: system, kernel, hardware, agent, updates, services started at boot, containers and their image. For administrators: ports open to the whole network and agent settings.
- **Usage** (7 days): shown side by side, never counted as a difference.
- **Not compared**: the list of every installed package (the agent does not send it), and settings that may hold a secret: template checks, collector, log masking.
- **An agent is needed** on both machines.

<a id="echeances"></a>
## Deadlines

- **Where**: Machines › Inventory › **Deadlines**. Everything with an end date, nearest first.
- **Inside**: certificates (HTTPS probes and files read by the agent), domains, end of support, warranties, database versions, planned departures.
- **Departures**: shown to administrators only. Set them in Cybersecurity › People.
- **Warranty**: to be entered on the machine's page. Once over for more than 30 days, it is no longer shown.
- **Colours**: red under 7 days or overdue, orange under 30 days (14 for a certificate, often renewed by itself).
- **"Renewed automatically"**: what you noted on the domain's page.
- **A wrong date**: correct it on its own page (link in the row).

### Contracts, licences, subscriptions

- **Where**: at the bottom of the Deadlines page, "Add a contract, a licence, a subscription" (administrators).
- **Alert**: 7 to 90 days before, your choice (30 by default), or none. It goes through your notifications (rule `EcheanceProche`, warning).
- **"Renews by itself"**: the alert is still sent, so you can cancel in time.
- **"+ 1 year"**: renewed, same day next year. The alert closes by itself.
- **Never renewed**: the alert stops 7 days after the date. The line stays red on the page.
- **Do not write there**: a password, a licence key. Every account that sees the page reads these lines.

<a id="si-elle-s-arrete"></a>
## If this machine goes down

- **Where**: page of a machine › **If it goes down**. To check before maintenance.
- **Inside**: machines and VMs that go down with it, applications, containers, probes, backup copies out of reach, backups due in the next 24 hours.
- **Where it comes from**: VM hosts, network map, mounted shared folders (NFS, SMB), dependencies written in Silences.
- **Applications**: "down" if a key element goes down, "degraded" otherwise.
- **Limits**: a second cable, a cluster that moves VMs or a second DNS are not known. The page therefore shows the worst case.
- **A link is missing**: write it in Silences › Dependencies.
- Nothing is stopped or controlled: mirador only reads.

<a id="dossier-de-reprise"></a>
## Recovery file

- **Where**: Machines › Inventory › **Recovery** (administrators).
- **What it is for**: everything is off, mirador too. This paper says in which order to switch things back on, with addresses, copies and your notes.
- **What to do**: download or print it, and keep it elsewhere. mirador shows the date of the last download, in orange after 90 days.
- **Order**: UPS and network, storage, VM hosts, DNS and directory, databases, the rest. A machine never comes before what it needs.
- **Change the step of a machine**: the choice on its line. It wins over what mirador found.
- **Instructions**: your text, written at the top (where the keys are, who to call). No password.
- **Sensitive paper**: it holds the addresses and notes of every machine. Each download is written in the audit.

## Collector: Prometheus exporters

Collector page › Collection tab › **Prometheus exporters** › "+ Read an
exporter".

- **Device**: the machine the series are stored under (attach it to the
  collector first).
- **Name (job)**: e.g. `node`, `nut`, `app`. Reserved: `snmp`, `unifi`,
  `leazone`, `sondes`, `certificats`, `netflow`, `syslog`,
  `mirador-agent`, `mirador-collector`.
- **Address**: LAN only, `http://` or `https://`, with the path (often
  `/metrics`). No redirect, no proxy.
- **Interval**: 15 s to 10 min (1 min by default).
- **Keep**: regular expression on the series name, to keep only part of
  them (e.g. `node_(cpu|memory|filesystem)_.*`).
- **Token**: sent as `Authorization: Bearer`, https only. Encrypted on the
  server, never shown again.
- **Fingerprint**: self-made certificate (same command as for UniFi).

Limits: 20 exporters per collector, 2,000 series per exporter (the rest
is "cut"), 8 labels per series, 8 MiB page at most. The exporter's `up`
and `mirador_…` series are ignored; its `instance`, `job`, `site`…
labels become `exported_…`.

Added series: `up` (1 read, 0 failed), `mirador_exporteur_series`,
`mirador_exporteur_series_coupees`, `mirador_exporteur_duree_secondes`,
`mirador_releve_erreur{motif}` on failure.

A collector with `MIRADOR_SONDES=non` in its local file reads no exporter
(same rule as probes).

<a id="modele-listes"></a>
## Custom templates: lists to test

- Each list is then filled per group or per machine, one value per line.
- Each line becomes an agent test, labelled `modele="<nom>"`.
- Several fields on one line: separate them with "|".

<a id="modele-regles"></a>
## Custom templates: rules

- PromQL expression (same reader as the "Rules" page).
- Test metrics: `mirador_check_ok`, `mirador_check_duree_secondes`,
  `mirador_check_http_code`… with the label `modele="…"`.
- "Replaces": name of an imported rule that goes silent on the
  template's machines (avoids duplicate alerts).
- "Recovery margin": in the threshold's unit; the alert only closes once the
  value is back past the threshold by this margin (avoids flapping alerts).
- "Pace": how often the rule is evaluated (empty: 1 min).

<a id="onduleur-reseau"></a>
## UPS with a network card

- **Add it**: collector page, SNMP reading, "onduleur" preset; address of the card and read-only community (v3 when possible).
- **Works with** cards that follow the UPS standard (UPS-MIB, RFC 1628, most of them) and APC cards.
- **Read**: mains or battery, battery charge and runtime, temperature, load, watts, voltages, alarms. Read-only: mirador cannot switch
  off or restart an outlet.
- **Nothing shows up?** Turn SNMP on in the card and allow the collector's address.
- **Alerts and charts** provided; the UPS also counts in "Consumption" and "Power cut".
- **Update the collector first**: an old one refuses this preset.

<a id="coupure-courant"></a>
## Power cut

- **One alert per site**: when a UPS switches to battery, machines of the same site that go silent are added to its "Power cut" alert
  instead of sending one message each. One message when power is back, with those still off.
- **Needed**: a UPS read over SNMP (its network card, or the Synology NAS it is plugged into), and the same **site** set on the UPS
  or the NAS (or its collector) and on the
  machines. Without a site, nothing is gathered.
- **NAS off, empty battery**: mirador does not say "power is back". It waits until the UPS answers again, 24 h at most.
- **Machines going off one after the other**: one message every 15 min at most.
- **Another UPS** (NUT…): create the rule, for example `network_ups_tools_ups_status{flag="OB"} == 1`, then add its name in
  Alerts › Mutes and maintenance › Dependencies, "Rules that mean "UPS on battery"".
- **See**: Alerts › Outages.

<a id="heartbeat"></a>
## Notifications: heartbeat

- A simple GET to the set address, at each interval.
- Independent of the channels: it stops if the server can no longer
  evaluate its rules, and the external service then warns you.
- Service on your local network (Uptime Kuma…): tick "Allow
  private addresses" at the top of the page (one box for every channel).

<a id="panneau-requetes"></a>
## Dashboards: panel queries

- An empty line is ignored; saving adds two free lines (12 queries at
  most).
- Variables: `$__rate_interval`, and the dashboard filters
  (`instance=~"$instance"`).
- Legend: `{{instance}}`, `{{device}}`…

<a id="application"></a>
## Notifications: app (push)

- **What it is**: alerts arrive as notifications on the phone or the
  browser, and the app icon shows the number of current alerts (badge).
- **Two settings** (Settings › Notifications › Application):
  - *Active*: the channel exists; it can be chosen as main or backup
    channel;
  - *Also receive alerts as notifications on the devices, in addition to
    Telegram* (the name of the main channel is shown): when another
    channel carries the message, the devices receive it too. These extra
    notifications do not count for the failover.
- **Each person subscribes their devices** in "My account" ›
  Notifications on this device (2FA code or admin mode). Ten devices at
  most per account.
- **iPhone, iPad**: first add mirador to the home screen (Share › Add to
  Home Screen), then turn it on from the app (iOS 16.4 or newer).
- **Which way the message goes**: through the browser's push service
  (Google, Apple, Mozilla, Microsoft). It is encrypted for the device:
  this service cannot read it. It knows the interface address and the
  time of sending.
- **The server must be able to reach out over HTTPS** to
  `fcm.googleapis.com`, `*.push.apple.com`, `*.push.services.mozilla.com`
  and `*.notify.windows.com` (server firewall).
- **Badge**: updated at each notification, and each time the app is
  opened. Without notifications (shadow mode, "Also receive alerts…" box
  unticked), it only changes when the app is opened.
- **A device no longer receives anything**: "Send a test notification";
  otherwise remove it and subscribe it again. A subscription refused by
  the service (app uninstalled) is deleted automatically.
- **Server restored without its database, or secrets key changed**: the
  notification key changes, all devices must subscribe again.

<a id="destinataires"></a>
## Notifications: recipients per site or group

- **Where**: Settings › Notifications › "Recipients per site or group".
- **What for**: notify a team only for its machines (e.g. the Lyon team
  for the lyon site, the backup team for the backup group).
- **In addition**: the main channel still receives everything. Nothing is
  lost if a recipient is misconfigured or unreachable.
- **Same channel, other destination**: same Telegram bot (another chat:
  `-100…` or `@channel`, the bot must be added to it), same e-mail server
  (other addresses), same ntfy server (another topic).
- **The message** only contains the alerts of the site's or group's
  machines. A message from mirador itself (channel down…) is not sent
  there.
- **"Test"** sends a test message to the recipient.
- **Sent messages history**: "telegram → site:lyon". No failover or queue
  for a recipient (the main channel has them).
- **Shadow mode**: nothing is sent to recipients either.

<a id="modeles"></a>
## Notifications: message templates

- **Where**: Settings › Notifications › "Edit templates".
- **One template per type**: alert, resolution, reminder, escalation,
  site unreachable; for all channels or for one only (the channel's
  template comes before the "all" one).
- **Syntax**: Go templates. `{{.Nb}}` shows a value;
  `{{range .Alertes}}…{{end}}` repeats for each alert;
  `{{if .Machine}}…{{end}}` shows only if the value exists.
- **Title**: separate for ntfy, e-mail (subject), phone, Gotify and the
  webhook JSON; on the first line (bold on Telegram) elsewhere.
- **Plain text**: no HTML tags; emojis are typed as they are.
- **Preview**: shows the sample message without saving anything.
  "Save and send a test" sends the sample alerts on the chosen channel.
- **On error**: an unreadable template is refused when saving; if it
  still fails when sending, the message goes out with mirador's
  formatting (no alert lost).
<a id="statut"></a>
## Public status page

- **Where**: Settings › Status page.
- **What it shows**: the chosen title, the current state of each ticked
  application (Operational, Degraded, Down), its uptime over 90 days
  (one bar per day) and the incidents of the last 14 days.
- **What it never shows**: machine names, IP addresses, alert messages,
  logs.
- **Access**: the secret address `/status/<jeton>` is enough (no
  account), even outside the allowed address list. "New address" makes
  the old one unusable. Unticking "Enabled" turns the page off.
- **Uptime**: computed from the history of "Application down" alerts
  (a "degraded" period counts as up, but colors the day orange).

<a id="carnet"></a>
## Work log

- **Where**: a machine's page › Activity › **Work log**.
- **What to note**: what mirador cannot see by itself: disk replaced, cable moved, firewall setting.
- **Where it shows**: as dotted lines on the machine's charts, and in "Changes before the alert" (24 h before).
- **Date**: now by default, or a past date ("noted later" is then written).
- **Who**: administrators write and remove. Every account that sees the machine can read: no password in it.
- **Limits**: 500 characters per entry, 2,000 entries per machine.
- **Kept**: until the machine is deleted. In the server backup, not in the configuration export.

<a id="changements"></a>
## Changes

- **What it is**: a block on a machine's page (SPEC § 47): what has
  changed over 7 days:
  - packages installed or updated (read from `/var/log/dpkg.log` by the
    agent);
  - reboots and kernel;
  - agent version;
  - containers recreated or restarted by hand;
  - settings made in mirador for the machine.
- **Display**: the 5 most recent; the others folded ("N older").
  Identical changes on the same day are grouped (×N). A long detail
  (list of packages) unfolds with a click.
- **On the graphs**: dotted lines (hover for the name), on the machine
  page and on dashboards ("web1 — Packages: …" when the graph shows
  several machines).
- **Alert page**: "Changes before the alert" block (24 h before it
  started) and dotted lines on its graph.
- Open by default if there has been a change in the last 24 h.

<a id="habitudes"></a>
## Unusual for this time of day

- **What it is**: mirador learns what is usual at each hour of the day
  for the CPU, memory, network and disk of each machine, from the last
  14 days (SPEC § 190). A backup that loads the disk every night is normal
  at night, not in the afternoon.
- **CPU and Memory graphs** (one machine): grey area = usual for this
  time of day.
- **Alerts** ("info" severity):
  - *Inhabituel*: average of the last 15 minutes well above the usual
    range for 30 min (at least +20 points of CPU, +15 points of memory,
    +20 Mbit/s of network, +20 MB/s of disk);
  - *InhabituelBas*: network traffic below a quarter of its usual level
    (only for machines that are usually busy).
- **Start**: nothing until there are ~5 days of history. Adjustable
  (delay, severity, disabling) in Rules.

<a id="schema-reseau"></a>
## Network map

- **What it is**: the *Network map* page, drawn automatically from what
  mirador already knows (SPEC § 214). Can be turned off in
  Settings › Features: unchecked, nothing is computed or read.
- **Logical**: IPAM subnets and their addresses. A subnet without a
  name shows its prefix (give it a name in the IPAM). Machines' internal
  bridges (Docker, LXD, Incus, libvirt…) are ignored.
- **Hosting**: hosts, VMs, LXC and containers. Sources: Proxmox, ESXi,
  Hyper-V, libvirt/KVM, Incus, LXD, LXC, nspawn, Docker and Podman (see
  [Linux hypervisors](help.md#hyperviseurs-linux)).
- **Physical** (cables, ports): what is plugged into which port of which
  switch. Sources, any brand:
  - SNMP reading of the switches on the collector page (v1, v2c or v3):
    LLDP, CDP (old Cisco) and the MAC table are read automatically,
    every 5 min;
  - UniFi controller (access points, switches, wired and Wi-Fi clients).
  - Solid line: cable seen; dashed: deduced (unmanaged switch when
    several devices are behind one port, VM without an agent).
  - Proxmox VMs are linked to their host by the MAC address of their
    network cards, even when their name in Proxmox differs from the
    machine name (root helper format 10 or later).
  - Known VMs and containers (Hosting tab): placed under their host, not
    on the switch port; the port's throughput is the host's.
  - **Direct Internet access**: machines with no known switch whose
    default route leaves through a public address (VPS); *Unknown
    connection*: the other machines whose cable is not known.
  - **Firewall without an agent** (OPNsense or pfSense through Telegraf):
    recognised as a router, at the top with Internet above. To link it to
    its switch, give its name (e.g. `fw`) to its LAN-side address in the
    IPAM, or as an alias in UniFi. UniFi: the ports' MAC table is enough
    (the controller does not list another vendor's gateway).
  - **LAG** (aggregated UniFi ports): a single "Port 12+13" link, speeds
    and throughputs added up.
- **Alert** *LienPlusLent* (warning): connected port whose speed has
  been lower than usual (highest of the last 7 days) for 15 min, often
  a damaged cable or a loose plug. The link turns orange on the map.
- **Throughput (live)**: the physical map with the throughput of each
  link, updated every 30 s for 15 min ("Stop" link to end it sooner).
  - Colour by link usage: green under 50%, orange 50 to 80%, red over
    80%; grey: throughput unknown.
  - ↓ to the device, ↑ to its parent (bit/s).
  - Throughput read on switch ports (SNMP, UniFi), otherwise on the
    machine's main network card (agent). The WAN is shown if the router
    has the agent. VMs: throughput of their own card (agent), otherwise
    none; VPS: throughput of their card.
  - Click a device: its throughput and the last hour's curve.

<a id="schema-export"></a>
### Missing VLAN number

The number comes from Leazone. If it is missing: IPAM › the subnet › “VLAN number” (administrator). The number entered takes precedence
over Leazone; empty: back to automatic.

## Network map: zoom, full screen, exports

- **Zoom**: − and + buttons above the map, or Ctrl + wheel; "Fit" goes
  back to the card's width (in full screen: the whole map visible).
  Zoomed map: drag it with the mouse to move it.
- **Full screen**: "Full screen" button, Esc to leave. Clicking an
  element opens its details on top, on the right (× to close).
- **Export** (menu above the map): the view and site shown.
  - **SVG image**: the map as on screen (same groups folded or
    unfolded), sharp at any size. Standalone file, no links.
  - **PNG image**: the same image, made by the browser (needs
    JavaScript).
  - **draw.io**: to open in diagrams.net (draw.io), editable boxes and
    links. The **complete** map: nothing folded ("+ N others"
    unfolded), laid out automatically.
  - **GraphML**: the complete map for yEd (boxes laid out) or Gephi.
  - **CSV**: one line per element, then one per link, for a
    spreadsheet (";" separator).
  - **JSON**: every detail, for a script: `elements` (id, genre, nom,
    etat, site, parent, ip, mac, machine, infos) and `liens` (source,
    cible, genre, ports, speed, throughput in the Throughput tab).
- Every export is recorded in the **Audit** log ("Network map
  exported").
- Same rights as the page: any account that sees it can export.

<a id="sondes"></a>
## Probes

- **What it is**: a regular test of a service, as a user would do it
  (SPEC § 48):
  - *HTTP(S)*: does the page answer with the right code (200 to 399 by
    default), and does it contain the expected text;
  - *TCP*: is the port open (SSH, database…);
  - *Ping*: does the machine answer;
  - *DNS*: does the DNS server answer for a name (and with the right
    address).
- **Run from**:
  - a *collector*: LAN services (Home Assistant, NAS, internet box…);
  - the *mirador server*: view from outside (Nextcloud, public site…).
    Local and private addresses refused.
- **Alerts provided**: *SondeEnEchec* (two failed tests in a row; the
  second one comes 20 s after the first, whatever the interval),
  *SondeLente* (slower than the threshold for 5 min). The reason for a
  failure is on the Probes page.
- **Ping from a collector**: the collector, without privileges, pings
  thanks to the `net.ipv4.ping_group_range` setting, which must contain
  its group. The install script sets it (file
  `/etc/sysctl.d/60-mirador-collector-ping.conf`, applied again at each
  collector start: an LXC container does not apply it on its own).
  Error "ping impossible sans droits" (ping not possible without
  privileges) on a collector already installed: run the install script
  again, or as root on the collector:
  `G=$(id -g mirador-collector)`, then
  `echo "net.ipv4.ping_group_range = $G $G" > /etc/sysctl.d/60-mirador-collector-ping.conf`,
  then `sysctl -p /etc/sysctl.d/60-mirador-collector-ping.conf` (if
  `sysctl net.ipv4.ping_group_range` shows `1 0`, the range is empty).
- **Suggested names**: the type, then the machine: "PING - nas",
  "SSH - nas", "HTTPS - nas". The port is only written when it is not the
  usual one (SSH 22, HTTP 80, HTTPS 443): "SSH 2222 - nas",
  "HTTPS 8443 - nas"; always for TCP ("TCP 9999 - nas"). A known service
  keeps its name ("Proxmox - pve1", "SMB 445 - nas"). The full name is
  used in alerts; where the machine is already shown (per-machine view,
  machine page), only "SSH" is displayed.
- **Last and next test**: under each probe's state, "Last test 14:32:05"
  and "Next around 14:33:05" (last test + interval); "Next test imminent"
  when that time has passed.
- **"Response time" chart** (probe page): hover to read a value, drag to
  zoom, double-click to go back. The "slow" threshold is written under the
  title, and drawn in red when it is close to the measurements.
- **Many probes** (1,000 at most): above 30, the Probes page groups them
  by machine (a probe without a machine: under the address it targets);
  groups with a problem are open and first, the others folded ("Show the
  N probes"). "Per machine / List" button; the list stops at 250 rows
  (probes with a problem first). Above ~100 probes, "Uptime 24 h" is
  computed from one point every few minutes (the Uptime page stays
  exact).
- **More than 50 probes on a collector**: update it first (0.7.16 or
  later). An older collector keeps its current configuration and no
  longer applies any change.
- **Edit, rename**: "Edit" link (Probes page, Probes block of the
  machine) or the probe's page. The new name follows in the applications
  and labels; the metrics history starts again under the new name.
- **Old collector**: it does not know probes; they are removed from its
  configuration until it is updated.
- **From a machine's page** (*Probes* block, SPEC § 60):
  - *Turn on ping*: run from the collector of the machine's site, chosen
    by default; if the machine has no site, choose the site (the
    collector) in the list; tick one or more addresses given by the agent
    (the default route one first), or type others (separated by commas):
    one ping per address;
  - *Suggested probes*: the agent lists the open ports and tries each one
    once, locally, to see whether it speaks HTTPS, HTTP or SSH; tick and
    *Save the probes*; unticking a probe already created for the machine
    removes it (same for a ping);
  - HTTPS by IP address: certificate not verified (it cannot match an
    address); to verify the certificate: "Edit" (probe's page), target
    the site's name and untick "Do not verify";
  - an old agent (before 0.3.9) does not give its addresses: ping is
    still possible by typing the address.

<a id="connexion-internet"></a>
## Internet connection

- **Where**: Probes › **Internet connection**. One card per site.
- **To do once**: two ping probes per site, run by the site's collector, to two different providers (for example `1.1.1.1` and `9.9.9.9`).
- **Two targets**: for each hour, the best one counts. So a target that is down does not blame the connection.
- **Packets lost**: less than 0.5%, good; 2% or more, bad. A try with no reply counts as all lost.
- **"Bad hours"**: one box per hour of the week. A band every evening: the line is full at that time, at your place or at the provider's.
- **Before calling the provider**: compare with a ping probe to your router. If the router loses packets too, the problem is on your side (cable, Wi-Fi).
- **File to send**: choose 30 days, then "Print".
- **Not measured**: throughput. A regular test would fill the line and get in the users' way.

<a id="chemin-reseau"></a>
## Probes: network path

- When a probe starts failing (two failed checks in a row), the server or
  the collector that runs it traces the path to its target, like
  "traceroute": the list of routers crossed. At most once every quarter
  of an hour. Never done by the agent.
- Probe page, "Network path" block: last trace (7 days). The last router
  that answers shows where it gets stuck (home router, ISP, host). "*":
  router that does not answer, often normal.
- Server probes: "Trace the path" button at any time.
- One ICMP echo per hop, 30 hops at most, without root rights. Same
  setting as ping probes: `net.ipv4.ping_group_range` must cover the
  service's group (otherwise the trace shows an error naming that
  setting).
  Collector 0.19 or later.

<a id="decouverte"></a>
## Probes: services found on the LAN

- **What it is**: once a day, the collectors look for open services on
  the LAN (SSH, web, DNS, Proxmox VE and Backup Server, Synology, Home
  Assistant, printers…) and the Probes page offers to turn them into
  probes in one click (SPEC § 197).
- **Turn on**: Settings › IPAM › "Service discovery" (off by default;
  IPAM itself does not need to be on).
- **Gently**:
  - only towards devices already in the collector's ARP table (turning
    on the IPAM ping scan finds more);
  - a fixed list of 17 TCP ports, inside the collector: the server can
    choose neither the ports nor the addresses;
  - a plain connection attempt, closed at once, nothing sent; 4 devices
    at a time, 1,024 at most.
- **Suggestions**: IPAM name (or fleet machine) in the probe name; a
  service already monitored is not suggested again; the probe runs from
  the collector that found it.
- Refused by a collector with `MIRADOR_SONDES=non`.

<a id="ipam"></a>
## IPAM: DHCP servers and ranges

- **Range almost full**: alert at 90 %, then at 100 %. Needs Leazone read by the collector. Addresses excluded in Leazone
  are not known: a range with exclusions may be full a little before 100 %.
- **Unknown DHCP server**: every 15 min, the collector asks who hands out addresses. It never takes one. Turn it on by
  running its installation again with `--dhcp` (`--sans-dhcp` to stop).
- **The first time**: your own server is "unknown", unless it is Leazone. IPAM page, "It's mine".
- **No answer**: the firewall of the collector's machine must let UDP port 68 in.
- **Limits**: only the networks where the collector has an interface (a VLAN without it is not seen). A fake server that
  copies the address of the real one is not told apart.

<a id="cluster-proxmox"></a>
## Proxmox cluster

- **Where**: page of a node, "Proxmox cluster". Nodes online, quorum, replications.
- **How**: the agent's root helper reads the Proxmox files every 5 min. No command is run. It must be up to date
  (format 14).
- **Alerts**: quorum lost (2 min, critical), node out (10 min), replication failed twice in a row.
- **Two-node cluster**: a single stopped node loses the quorum. A "QDevice" on a third machine avoids it.

<a id="heure"></a>
<a id="heure"></a>
## Clock synchronisation of machines (NTP)

- **Where**: **Machines › Inventory** page, "Clock (NTP)" column, with a filter; and the machine page, System tab.
- **Shown**: in sync or not, time server in use, service (chrony, systemd-timesyncd, ntpd, Windows), offset from one second up.
- **"stopped"**: the system no longer synchronises its clock. **"off"**: more than a minute away from mirador. **"not read"**: agent too old, or nothing to read.
- **No server shown**: chrony or ntpd refuses questions from the machine itself (`cmdport 0`, `restrict` without `127.0.0.1`). The state is still read.
- **Windows**: from the settings and the log of the time service, read every hour.

- **Alert** *HeureNonSynchronisee*: the system no longer synchronises its clock. It is sent before the time is wrong:
  Linux says so about 9 h after the last synchronisation.
- **What to do**: `timedatectl`, then the service (chrony, systemd-timesyncd, ntpd) and outgoing UDP port 123.
- **Not concerned**: containers (they use their host's clock), FreeBSD, Linux without systemd.

<a id="pbs"></a>
## Proxmox Backup Server

- **What it is**: on the PBS machine page (System tab), each datastore
  with its space, and each backup group (vm/100, ct/105, host/…,
  namespaces included) with the date of its last complete backup and
  its number of snapshots (SPEC § 198).
- **How**: the agent installed on the PBS; its root helper reads
  `/etc/proxmox-backup/datastore.cfg` and the datastore folders every
  15 min. No API, no token, nothing to set up.
- **Name**: the group comment in PBS, otherwise the VM name if a
  Proxmox VE node of the fleet knows it.
- **Alert** *SauvegardePBSAncienne*: no complete backup for 36 h. After
  8 days, the group is taken as abandoned (VM deleted): no more alert.
  Weekly backups: raise the threshold in Rules.
- PBS tasks (garbage collection, verify, prune, sync) are already on the
  Scheduled tasks page. “syncjob A → B”: copy between two datastores of the
  same PBS; “server/A ↔ B”: with another PBS.

<a id="bmc"></a>
## Collector: management cards (iDRAC, iLO, IPMI)

Collector page › Collection tab › **Management cards** › “+ Read a
management card” (SPEC § 199).

- **What is read**: overall health (system, processors, memory), power
  state, temperatures, fans, power supplies, power draw in watts. Shown
  on the device page (“Hardware” block). **Read only**: never power on,
  power off or console.
- **Account**: create a **read-only** one on the card:
  - iDRAC: “Read Only” role;
  - iLO: only the “Login” privilege;
  - IPMI: “User” privilege.
- **Protocol**:
  - **Redfish** (HTTPS): recent cards (iDRAC 8 and 9, iDRAC 7 with
    firmware 2.40 or later; iLO 5, 6, 7, iLO 4 with firmware 2.30 or
    later; Supermicro X10 and later; Lenovo XClarity; OpenBMC). Address:
    `192.168.1.50` or `https://192.168.1.50:8443`.
  - **IPMI 2.0** (UDP 623): older cards. IP address only (no name).
    “IPMI over LAN” must be enabled on the card. Password of 20
    characters at most.
- **Certificate** (Redfish): the card's is often self-signed. Without a
  fingerprint it is not checked; once the card is read, the “Trust this
  certificate” button fixes it: any other will be refused.
- **Password**: encrypted on the server, never shown again. Changing the
  address, protocol or user requires entering it again.
- **Interval**: 2 min by default (1 to 15 min). 20 cards at most.
- **Alerts**: *BmcSanteDegradee* (warning, 10 min), *BmcSanteCritique*
  and *BmcCapteurEnPanne* (critical, 5 min), *BmcInjoignable* (card not
  read for 15 min).
- A collector with `MIRADOR_SONDES=non` reads no card.

Series: `up`, `mirador_bmc_info`, `mirador_bmc_allume`,
`mirador_bmc_sante{partie}`, `mirador_bmc_capteur_sante{type,capteur}`,
`mirador_bmc_temperature_celsius`, `mirador_bmc_ventilateur`,
`mirador_bmc_puissance_watts`, `mirador_bmc_certificat_info`,
`mirador_releve_erreur{motif}` on failure.

<a id="vsphere"></a>
## Collector: VMware hosts (ESXi, vCenter)

Collector page › Collection tab › **VMware hosts** › « + Read a VMware
host » (SPEC § 214.8). The host must first be a device attached to the
collector (« Collected devices » block).

- **What is read**, through the vSphere API (SOAP, the only one on a
  standalone ESXi):
  - each VM: powered on or not, processors, memory, processor used,
    operating system, VMware Tools state, **snapshots** (count and date
    of the oldest);
  - the host: processor and memory used;
  - datastores: size, free space, mounted or not.

  VMs appear in **Network map › Hosting**. Templates are left out.
  **Read only**: never any action on the VMs.
- **Account**: on the ESXi (Host › Actions › Permissions), create a
  local user and give it the **« Read-only »** role at the root. On a
  vCenter: same role, at the vCenter level, with « Propagate to
  children ».
- **Address**: `192.168.1.30` or `https://192.168.1.30:443`.
- **Certificate**: an ESXi certificate is often self-signed. Without a
  fingerprint it is not verified; once the host has been read, the
  “Trust this certificate” button fixes it: any other is refused.
- **Password**: encrypted on the server, never shown again. Changing the
  address or the user requires typing it again.
- **Session**: opened once, kept between two readings (no login every
  2 min in the host's logs), closed when stopping.
- **Interval**: 2 min by default (1 to 15 min). 20 hosts at most.
- **Alert**: *InstantaneAncien* (warning): a snapshot (ESXi) or
  checkpoint (Hyper-V) older than 7 days. A lasting snapshot grows
  endlessly and slows the VM down.
- A collector with `MIRADOR_SONDES=non` reads no host.

Series (job `vsphere`): `up`, `mirador_vsphere_info`,
`mirador_vsphere_hote_cpu_ratio`, `mirador_vsphere_hote_memoire_octets`,
`mirador_vsphere_banque_octets`, `mirador_vsphere_banque_libre_octets`,
`mirador_vsphere_banque_accessible`, `mirador_vsphere_certificat_info`,
`mirador_invite_*` (common guest format),
`mirador_releve_erreur{motif}` on failure.

<a id="sauvegardes-api"></a>
## Collector: backup servers (Veeam, Commvault)

Collector page › Collection tab › **Backup servers** › “+ Read a backup
server” (SPEC § 257). The server must first be a device attached to the
collector.

- **What is read**, through the REST API, **read-only**: each job (last
  result, start and end time, next run, failure message, repository) and
  the repositories (Veeam) or storage pools (Commvault): size, free
  space, online or not. Jobs show up on **Backups** (like Proxmox Backup
  Server): follow them to be warned of a failure or a delay. Never any
  action.
- **Veeam Backup & Replication** (version 12 or later): backup server
  address, port **9419** (added if missing). Account: **“Veeam Backup
  Viewer”** role.
- **Commvault**: web server (Command Center) address, `https`. mirador
  tries `/commandcenter/api`, then `/webconsole/api`. Account: **“View”**
  role on the clients to follow.
- **Results**: Veeam “Warning” counts as success (message kept); Commvault
  “Completed w/ one or more errors” counts as failed (code 2).
- **Certificate**: without a fingerprint, the first one seen is kept;
  “Trust this certificate” fixes it. **Password**: encrypted, never shown.
- **Interval**: 5 min by default (2 to 60 min). 10 servers at most.
- **Alerts**: *SauvegardeAPIIllisible*, *DepotSauvegardePlein* (less than
  10 % free), *DepotSauvegardeHorsLigne*, plus the followed-task rules.

Series (job `sauvegardes_api`, label `logiciel`): `up`,
`mirador_sauvapi_info`, `mirador_sauvapi_travaux`,
`mirador_sauvapi_certificat_info`, `mirador_depot_octets`,
`mirador_depot_en_ligne`, `mirador_tache_*`, `mirador_releve_erreur{motif}`.

<a id="hyperv"></a>
## Windows agent: Hyper-V virtual machines

On a Windows host with the Hyper-V role, the agent reads the VMs from
WMI (SPEC § 214.8): state, processors, startup memory, processor used,
guest operating system, integration services (heartbeat),
**checkpoints** (count and date of the oldest). VMs appear in
**Network map › Hosting**. Reads only: the agent never calls a WMI
action (no start, no stop, no checkpoint).

**Rights**: Windows only lets administrators and the local
**« Hyper-V Administrators »** group read the VMs. The agent runs
without rights (account `NT SERVICE\mirador-agent`): by default it sees
Hyper-V but reads nothing, and the host panel says « VMs not read:
rights to grant to the agent account ». To read the VMs, on the host, in
an administrator PowerShell:

```powershell
# « Hyper-V Administrators » group (S-1-5-32-578, same in every language)
Add-LocalGroupMember -SID S-1-5-32-578 -Member "NT SERVICE\mirador-agent"
Restart-Service mirador-agent
```

To undo:

```powershell
Remove-LocalGroupMember -SID S-1-5-32-578 -Member "NT SERVICE\mirador-agent"
Restart-Service mirador-agent
```

- **What this group allows**: Hyper-V has no « read-only » right. This
  group can also start, stop, change or delete VMs. The agent does not
  use that, but a compromised agent could: only do it if this host's VMs
  must appear.
- **Rhythm**: at the agent's slow rhythm (1 min), 7 WMI queries.
- **Alert**: *InstantaneAncien*: a checkpoint older than 7 days
  (including a « recovery » checkpoint left by backup software).
- **Not yet**: memory used by each VM (only the startup memory).

Series: `mirador_hyperv_vms`, `mirador_hyperv_releve_erreur{motif}`
(`droits` or `wmi`), `mirador_invite_*` (platform `hyperv`).

<a id="hyperviseurs-linux"></a>
## Linux agent: libvirt/KVM, Incus, LXD, nspawn, Podman

The Linux agent finds the VMs and containers of these hypervisors on its
own (SPEC § 214.10). They appear in **Network map › Hosting**, like the
Proxmox ones. Nothing to set, no right to give.

- **Running**: read by the agent in the kernel cgroups, every minute:
  CPU and memory used, limits.
- **Full list** (stopped VMs, vCPUs, planned memory, system, snapshots):
  read by the root helper, every 15 min, read only:
  - libvirt/KVM: XML files of the VMs (`/etc/libvirt/qemu`) and of the
    snapshots. No connection to libvirtd;
  - Incus / LXD: local API, through its Unix socket, GET only (all
    projects);
  - nspawn: machines stored in `/var/lib/machines`.
- **Without the root helper**: only running guests, without snapshots.
- **Plain LXC** (no Incus or LXD): running containers, named "LXC".
- **Podman**: same read-only relay as Docker (compatible API), detected
  on its own ("Podman" instead of "Docker" in the map). The install
  script mounts the Docker socket: with Podman, the `podman-docker`
  package provides this socket, or give the address of a relay with
  `--docker-proxy` (not yet tried on a real Podman).
- **Alert** *InstantaneAncien*: libvirt or Incus snapshot older than
  7 days.
- **Not yet**: bhyve and jails (FreeBSD), libvirt VMs in session mode
  (non root), libvirt LXC.

Check on the host (paste the output in a new session if something is
missing):

```sh
ls /sys/fs/cgroup/machine.slice /sys/fs/cgroup | grep -E 'machine-|nspawn|lxc.payload'
sudo ls /etc/libvirt/qemu /var/lib/libvirt/qemu/snapshot
sudo head -c 2000 /run/mirador-agent/root.json
```

Series: `mirador_invite_*` (platforms `libvirt`, `incus`, `lxd`, `lxc`,
`nspawn`), `mirador_conteneurs_moteur_info{moteur,version}`.

<a id="trafic-web"></a>
## Web traffic: access logs

Opt-in module (**Settings › Features**, SPEC § 219). When
enabled, the agent reads the access logs of the machine's web servers
(nginx, Apache, Traefik, Caddy, HAProxy, Nginx Proxy Manager), on the host
or in container output. Every minute and per site it counts requests by
status family, response times and volumes. Raw lines never leave the
machine.

**Permissions**: for files on the host, re-run the agent install script
with `--trafic-web` (read access to the web servers' folders only).
Containers: nothing to do if the access log goes to standard output.

### Where to find what

| Page | Content |
|---|---|
| **Web traffic › Traffic** | figures, charts, sites, world map of requests by country (GeoIP, click: the country's requests; live: every second), rankings, live view; an orange line when a source needs fixing |
| **Web traffic › HTTP requests** | every request, one by one, live, with filters; pause, CSV export |
| **Web traffic › Sources** | every log found (one table, those to fix on top), “To fix” cards, machines (exclude), metrics pages |
| **Settings › Web traffic** | client paths and addresses, what is kept, data erasing |
| **Machine › Web traffic tab** | the machine's last hour: figures, sites, sources (when it has some) |

### Needs attention, and comparison with the day before

- **Compared with**: the same time yesterday (15 min, 1 h), the 24 h before, the 7 days before. Nothing is shown when the site was
  unknown or had almost no visit.
- **"Needs attention"**: site that no longer receives anything (its log still being read), more than 5% of 5xx errors, three times
  more or fewer requests, slow responses. These are not alerts: no message is sent.
- **"Hide"** (administrators): hides this line, for this site and this reason. Silent site or unusual traffic: 14 days; errors or slowness:
  until "Put back", in "Hidden". Useful for a site that keeps its connections open and looks slow. Alerts do not change.
- **Charts**: hover (or tap) to read the values; drag to zoom, double-click to go back; click a code (2xx, 5xx…) to hide it and see the
  others larger. Zooming in 24 h or 7 days shows more points. The page link keeps the zoom. Full screen at the top right; the week before, PNG and CSV under "⋯".
- **15 min and 1 h**: figures, charts and sites reloaded every minute.
- **Response time**: “> 30 s” = longer than the largest range measured (“> 2.5 s” until the agent is updated). Grey area
  (or dotted line, if short): no request at that time, or requests without duration (it says which): their log does not give it. A
  sentence under the chart names the machines. Gap: nothing was collected. Coloured area: between the median and the p95; the
  value written is the highest. Next to the time: requests per minute (a p95 over three requests is not worth much). The duration of
  WebSockets is not counted, nor that of mirador agents waiting for their configuration (40 s, on purpose), nor that
  of mirador pages that update by themselves.

### Seeing every request live

**HTTP requests** tab: requests come in one by one, newest at the top
(the last 1,000 stay on screen).

- **Filters**: machine, site, codes (2xx… or “Errors” = 4xx and 5xx),
  method, path (contains), client (exact address, or its start ending
  with “.”: `203.0.113.`), software (browsers, bots, tools), slower
  than (ms).
- **Click a value** in the table (machine, site, path, code, client…)
  to add it to the filters; the ✕ of a chip removes it.
- The filter goes to the agents: they send **every** request that
  matches (at most 200 per second and per machine). Without a filter,
  on a very busy site, a sample is shown (orange message).
- **Pause** freezes the screen (requests received show up on resume),
  **Clear screen**, **Export (CSV)** the lines on screen.
- Stops by itself after 15 min or 30 s after leaving the page. Nothing
  is kept. Paths without parameters, identifiers replaced with “…”,
  addresses according to the setting (Settings › Web traffic).
- Changing a filter does not reload the page: lines on screen that match
  stay. On a phone, the bar is folded: **Filters (n)** button.
- **Country** (when GeoIP is on): two-letter code (`FR`), or click a
  flag.
- **Block** (client filter = one full address): nftables and iptables
  commands to copy and run yourself (mirador touches no firewall), or
  **Add to the blocklist** when the list is published (Blocked
  flows › Blocklist, where it can be removed).
- **Blocklist** (Blocked flows › Blocklist): mirador suggests the persistent
  addresses, an administrator ticks the ones to block. **Publish
  without confirmation** blocks them on its own: not recommended, a source
  address can be made up. The address a machine uses to talk to the server
  is never blocked; one that a machine only claims to have stays to be
  confirmed, with the name of the machine.
  **Ranges**: from 3 persistent addresses in the same network, the `/24`
  (IPv4) or `/64` (IPv6) is suggested. A range also blocks the neighbours: it
  is always to be confirmed, and never suggested when it holds a protected
  address.
  **Mail**: an address with 20 rejected passwords or more is suggested too (number set in the settings, 0: no). Always to be confirmed.
  **A user's network**: a mailbox was opened from there in the last 30 days, or someone uses mirador from there (open session, device kept
  signed in). Never published on its own; already published: said above "Published addresses", with "Remove"; blocking by hand requires
  ticking "Block even a user's network".
  **Duration**: 1, 7,
  30 days, always, or auto (7 days, then 30 and 90 if the address comes back).
  The **hosting provider** is written next to each address. Figures at the top
  of the page; bar under each number: share of the most blocked one in the list.
  **Map**: a circle with a number for the most active countries, Europe enlarged in a corner; clicking a circle filters the page.
  **Packets blocked by the list**: those your VPSs dropped because the address is in the list. OPNsense reads the list but does not give
  this figure. **Firewall blocks** (addresses and ranges to confirm): all the blocks of your firewalls. Same name in
  Cybersecurity (tile, Attacks, Monthly report). Packets dropped by the list on your VPSs are not counted there.
  **VPS script**: reads the list again every 15 min. When mirador does not answer: five tries in about two minutes, then the
  `mirador-blocage` service reports a failure. The previous list stays in place. **Who reads the
  list**: last read and packets blocked by each VPS; an alert is sent when a
  usual reader stops reading. **Is this
  address blocked?**: type it, the page says whether it is, by which range and
  until when. Addresses that **often fail to log in over SSH** (20 times, can be
  changed) are suggested too. “Old script”: update it on that VPS. Monitored
  by **HetrixTools**: tick “Never block HetrixTools probes” in the list
  settings; their addresses are read again every day (outbound HTTPS to
  hetrixtools.com). The VPSs read
  the list on the **agents' address** (Settings ›
  Interface, ingestion address): nothing to open on the interface.
- **Create an alert**: opens a prefilled rule (machine, site, codes,
  slowness); set the threshold, test, then save.
- **5xx errors (24 h)**: when “Keep 5xx errors for 24 h” is checked
  (Settings › Web traffic, off by default), 5xx responses are kept one
  by one for 24 h (5,000 per machine at most) and can be filtered the
  same way. Unchecking erases them at once.
- From a web alert (errors, slowness, scan), a button opens this page
  already filtered.

### Completing a log

On the **Sources** page, each source to fix or complete has its “To fix”
card (“Fix ↓” link in the table): what is missing and the lines to copy.
Recommended settings, recognised out of the box:

- **nginx** (inside `http { }`):
  ```nginx
  log_format mirador '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time $host';
  access_log /var/log/nginx/access.log mirador;
  ```
- **Apache**:
  ```apache
  LogFormat "%h %l %u %t \"%r\" %>s %O \"%{Referer}i\" \"%{User-Agent}i\" %D %v" mirador
  CustomLog ${APACHE_LOG_DIR}/access.log mirador
  ```
- **Traefik** (static configuration):
  ```yaml
  accessLog:
    format: json
    fields:
      headers:
        names:
          User-Agent: keep
  ```
- **Caddy** (in the site block): `log { output stdout format json }`.
- **HAProxy** (in the `frontend`): `option httplog` and
  `http-request capture req.hdr(Host) len 64` (site name).

### mailcow's nginx

Its log is set in each site: adding a `site.*.custom` file would count every request twice. Its two templates must be changed, on the
mailcow machine:

```bash
cd /opt/mailcow-dockerized/data/conf/nginx/templates
grep -q 'log_format mirador' nginx.conf.j2 || sed -i '/^http {/r /dev/stdin' nginx.conf.j2 <<'FIN'
    log_format mirador '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time $host';
FIN
sed -i -E 's#access_log +/var/log/nginx/access.log( +main)?;#access_log /var/log/nginx/access.log mirador;#' nginx.conf.j2 sites-default.conf.j2
cd /opt/mailcow-dockerized && docker compose restart nginx-mailcow
docker compose exec nginx-mailcow nginx -t
```

- To undo: `git checkout data/conf/nginx/templates` (also discards your other changes in that folder), then restart `nginx-mailcow`.
  After a mailcow update, your changes have been committed: use `git checkout origin/master -- data/conf/nginx/templates` instead. Also
  delete `post_update_hook.sh` if it is only used for this.
- Already done before 28 December: run these commands again. mailcow's internal servers (ports 8081, 9081, 9082) still had no duration.
- Then clear the custom format in mirador: this format is recognised out of the box.

**Keeping this setting after a mailcow update.** `update.sh` keeps your changes, unless mailcow changed the same lines. For that case,
mailcow runs `post_update_hook.sh` at the end of every update, if this file exists. First check whether it already exists: the next
command would replace it (add its content by hand in that case).

```bash
ls -l /opt/mailcow-dockerized/post_update_hook.sh
```

```bash
cat > /opt/mailcow-dockerized/post_update_hook.sh <<'HOOK'
#!/bin/bash
# Puts the request duration back in nginx's log (for mirador).
cd "$(dirname "$0")/data/conf/nginx/templates" || exit 0
avant=$(cat nginx.conf.j2 sites-default.conf.j2 | sha256sum)
grep -q 'log_format mirador' nginx.conf.j2 || sed -i '/^http {/r /dev/stdin' nginx.conf.j2 <<'FIN'
    log_format mirador '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time $host';
FIN
# Format missing: change nothing, otherwise nginx would no longer start.
grep -q 'log_format mirador' nginx.conf.j2 || exit 0
sed -i -E 's#access_log +/var/log/nginx/access.log( +main)?;#access_log /var/log/nginx/access.log mirador;#' nginx.conf.j2 sites-default.conf.j2
apres=$(cat nginx.conf.j2 sites-default.conf.j2 | sha256sum)
[ "$avant" = "$apres" ] || { cd ../../../.. && docker compose restart nginx-mailcow; }
HOOK
```

- Try it: `bash /opt/mailcow-dockerized/post_update_hook.sh`. Nothing is shown if the setting is already in place.
- It restarts nginx only if it changed something, and touches nothing if mailcow changed its templates too much.

### Custom format

This field tells mirador how to read the log: it does not change the web server's configuration.

An nginx or Apache log with a home-made format: paste its `log_format`
or `LogFormat` line (whole, or the quoted part) into “Or enter its format”, in the
source's “To fix” card (Sources page, administrators). The format is checked straight away, then sent
to the agent, which tries it before the built-in formats.

- Required: the status code (`$status`, `%>s`).
- Used when present: address, site name (`$host`, `%v`), request,
  duration (`$request_time`, `%D`, `%T`), volumes, user agent.
- Rejected: two fields stuck together with no separator, more than 40
  fields, more than 1,000 characters. The format only splits the line: no
  regular expression, no command.

### Metrics pages (fallback)

When no log of a server is readable, the agent can read its metrics
page (**Metrics pages** card of the Sources page: pick the machine, the
server, the address):

| Server | To enable | Typical address | What is counted |
|---|---|---|---|
| Traefik | `--metrics.prometheus=true`, `--metrics.prometheus.addRoutersLabels=true` | `http://127.0.0.1:8080/metrics` | per router: codes, durations, volumes |
| Caddy | admin endpoint (port 2019), `metrics { per_host }` | `http://127.0.0.1:2019/metrics` | per host (or per server): codes, durations, volumes |
| nginx | `stub_status` in a `location` | `http://127.0.0.1/nginx_status` | total requests only |

- Literal IP address of the machine (`127.0.0.1`) or of the LAN, over
  `http`, no host name, no redirects: rejected otherwise.
- Read every 30 s, **only** when no log of the same server is read; the
  state is shown next to it ("read", "not read: the log is read",
  "unreachable"…).
- Series tagged `origine="metriques"`. No hourly rankings and no live
  requests from a metrics page (no paths, no addresses).

Check from the machine (paste the output into a new session):

```sh
curl -s http://127.0.0.1:8080/metrics | grep -c '^traefik_router_requests_total'
curl -s http://127.0.0.1:2019/metrics | grep -c '^caddy_http_request_duration_seconds_count'
curl -s http://127.0.0.1/nginx_status
```
