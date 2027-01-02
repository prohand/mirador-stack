# mirador-server web interface

The web interface is where you watch your machines and set up Mirador day to day. This page explains how to open it
for the first time, protect it, get back in if you're locked out, and what each page of the menu holds.

<a id="1-first-administrator"></a>
## First administrator

There's no account to begin with. At startup, the server writes a single-use token to its log, and you use it to
create the first administrator.

1. Read the token in the log:

   ```bash
   docker logs mirador-server 2>&1 | grep mirador_premier_
   ```

2. Open `https://CONSOLE/first-admin`, paste the token, then choose a name and a password of at least 12 characters.
3. Log in. Two-factor authentication (2FA) is mandatory: scan the QR code with an app such as Aegis or FreeOTP, then
   enter the code it shows.

The token works only once. As long as there's no account, it changes every time the server restarts.

<a id="2-nginx-console-vhost"></a>
## Configure nginx

The interface listens on port 9441 and needs its own vhost. The agents keep theirs, the ingestion vhost
(`location /api/agent/` → 9440): don't put `/api/agent/` in the interface vhost.

Start with the login rate limit, in `/etc/nginx/conf.d/02-mirador.conf` (`http` context):

```nginx
limit_req_zone $binary_remote_addr zone=mirador_connexion:1m rate=10r/m;
```

Then create `/etc/nginx/sites-available/CONSOLE`, replacing CONSOLE with the name you chose:

```nginx
server {
  listen 80;
  listen [::]:80;
  server_name CONSOLE;
  location /.well-known/acme-challenge/ { root /var/www/html; }
  location / { return 301 https://$host$request_uri; }
}

server {
  listen 443 ssl;
  listen [::]:443 ssl;
  http2 on;
  server_name CONSOLE;

  ssl_certificate     /etc/letsencrypt/live/CONSOLE/fullchain.pem;
  ssl_certificate_key /etc/letsencrypt/live/CONSOLE/privkey.pem;
  ssl_protocols TLSv1.2 TLSv1.3;
  ssl_session_cache shared:TLSmirador:2m;

  server_tokens off;
  # mirador already sets CSP, X-Frame-Options, nosniff, Referrer-Policy.
  add_header Strict-Transport-Security "max-age=31536000; includeSubDomains" always;
  add_header X-Robots-Tag "noindex, nofollow, noarchive" always;

  # Address filtering (adapt it): allow / deny, geo, etc.

  client_max_body_size 2m;
  proxy_http_version 1.1;
  proxy_set_header   Host $host;                   # origin check (CSRF)
  proxy_set_header   X-Forwarded-For $remote_addr;  # real client address
  proxy_set_header   X-Forwarded-Proto $scheme;
  proxy_set_header   Connection "";

  location = /login      { limit_req zone=mirador_connexion burst=5 nodelay; proxy_pass http://172.30.0.20:9441; }
  location = /login/code { limit_req zone=mirador_connexion burst=5 nodelay; proxy_pass http://172.30.0.20:9441; }
  location = /updates/publish { client_max_body_size 32m; proxy_pass http://172.30.0.20:9441; }
  location / { proxy_pass http://172.30.0.20:9441; }
}
```

Two settings deserve attention:

- **The `Host $host` header is required.** Without it, an old browser may have its forms rejected with the message
  “request refused (origin)”.
- **`MIRADOR_PROXY`**, in the startup file, must hold the gateway of the `obs` network. This command prints it:
  `docker network inspect obs --format '{{(index .IPAM.Config 0).Gateway}}'`. Without this setting, every client seems
  to come from nginx, so locking out one of them locks out everybody.

When `MIRADOR_PROXY` is set and Mirador doesn't handle TLS itself, the interface only answers nginx and the machine it
runs on (for the healthcheck). Another container on the `obs` network gets “403 accès direct refusé”. If the whole
interface answers 403, the value of `MIRADOR_PROXY` is wrong: look for “connexion directe refusée” in the server log,
where the `ip=` field gives the address it saw.

To check the result:

```bash
curl -sI https://CONSOLE/login | grep -iE '^HTTP|content-security|x-frame|strict-transport'
curl -s https://CONSOLE/sante     # {"etat":"ok"}
```

<a id="3-roles-and-sensitive-actions"></a>
## Roles and sensitive actions

An account has one of two roles: **admin**, which can do everything, or **read-only**, which looks but changes
nothing. Even an administrator has to give a new 2FA code for actions that affect security.

### Limit an account to part of the fleet

A read-only account can be limited to certain machines. In Users, open “Edit”, then under “Access” choose one or more
sites, or one or more groups (one or the other, not both). With nothing selected, the account sees the whole fleet.

- The account only has the **Machines**, **Alerts** and **Logs** pages, filtered to those machines, and “My account”.
  The home page opens Machines.
- The other pages (overview, dashboards, settings…) are refused. Charts, alerts, logs and lists show nothing else,
  even if the person edits the page address by hand.
- A machine that moves to another site leaves the account's view right away.
- If you make the account an admin, the limit goes away.

### Actions that ask for the 2FA code again

| Subject | Actions concerned |
|---|---|
| Accounts and security | Accounts, security settings, install tokens and machine tokens |
| Machines | Approve, delete, change the site or group, rename a site |
| Agents | Updates, ingestion address |
| Alert rules | Edit, disable, delete, import, exclude machines |
| Silences and maintenance | Maintenance windows, inhibitions, dependencies, silences longer than 24 h |
| Notifications | Settings, message templates, disabling an incoming webhook |
| Scheduled tasks | Create a task that reports in, “New address”, “Stop tracking”, extend a task's allowed delay, “Do not monitor” a VM |
| Mirador's own data | Shorten retention, backup settings, “Back up now”, import a configuration, export with encrypted secrets |
| Public status page | Turn it on, save it while it's on, “New address” (turning it off doesn't ask for a code) |
| Web traffic | Sources and settings |

### Admin mode

After a correct code, **admin mode** opens: you don't have to enter the code again for a few minutes
([duration and setting](help.md#securite-mode-admin)). If it's closed, a dialog asks for the code when you submit. You
can also open it yourself in “My account”.

A few actions always ask for a code, even in this mode:

- Accounts: the Users page, password, 2FA, passkeys, recovery codes;
- Security settings, and importing the “securite” part;
- “Close all others” for sessions;
- Adding a known SSH address in Settings › Security. The “It's me” button on an alert does follow admin mode.

### Other safeguards

- **Clearing an account's 2FA**: “Clear 2FA” on the Users page also asks for a new, temporary password, which you pass
  on to the person. The `utilisateur-secours` command does the same thing.
- **Changing an account's password**: its passkeys and recovery codes are deleted at the same time, unless you untick
  the box.
- **Changing a channel's address** (ntfy, email, Olvid, UniFi, SNMP): you have to enter its secret again.
- **Changing the list of allowed addresses or your own role**: confirm within 2 minutes, in the red banner at the top
  of the page. Otherwise the old value comes back, so you can't lock yourself out by mistake.

<a id="4-crowdsec"></a>
## Block failed logins with CrowdSec

Mirador writes every failed login to the interface in the server log, always in the same format. CrowdSec can
therefore read it and ban the addresses that keep trying:

```json
{"level":"WARN","msg":"console : échec de connexion","ip":"203.0.113.9","utilisateur":"admin","raison":"mot de passe faux"}
```

If the text entered in the “Name” field doesn't look like an account name, the log contains
`"utilisateur":"(invalide)"`. A password typed in the wrong place doesn't end up there.

The files to give CrowdSec are ready for you to review and adapt: the parser `deploy/crowdsec/mirador-logs.yaml` and
the scenario `deploy/crowdsec/mirador-bf.yaml`. All that's left is to declare the source:

```yaml
# /etc/crowdsec/acquis.d/mirador.yaml
source: docker
container_name:
  - mirador-server
labels:
  type: mirador
```

### Security messages

Mirador also warns you itself, on the main notification channel, at most once an hour per subject:

- A wrong 2FA code after a correct password;
- A locked account;
- A successful login from a new address. The first login after a server restart counts as one.

### Lockout

After too many failures, the address or the account is locked, for 15 minutes by default. Each new lock of the same
address or account lasts twice as long: 30 minutes, 1 hour, and so on up to 24 hours. To lift everything, use
`utilisateur-secours`, described [below](#get-back-in).

<a id="5-recovery-you-can-no-longer-log-in"></a>
## Get back in

Run these commands on the server when the 2FA is lost, the password forgotten or the address list wrong:

```bash
# 2FA lost or password forgotten: temporary password, 2FA erased
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf utilisateur-secours admin
# wrong address list
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf console-ips-vider
# accounts
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf utilisateurs
```

They take effect within 10 seconds, without a restart. Restarting the server closes every session, except those of
trusted devices.

<a id="6-pages"></a>
## The pages of the menu

The pages are listed here in menu order: five that are always visible, then three groups you can unfold. Some only
appear once you've turned on the feature or set up the server they need, and others are for administrators only; it's
stated when that's the case. Everyone can [rearrange their own menu](help.md#left-menu).

### Always visible

#### Overview

This is the home page: machines, silent machines, current alerts, notification channels, backup, storage and the state
of the fleet. It refreshes every minute, and pauses when the tab is hidden.

The machine table adapts to what you're looking for:

- **Sort**: click a column title. A second click reverses the order, a third goes back to the order by severity.
- **“Show”** keeps only the machines that need attention (critical, silent or warning), a single severity, or those
  with items [to review](#choose-what-is-monitored-on-each-machine).
- **“Filter”** searches the name, site, type and group.
- **“Columns”** hides columns.

Sorting and columns are remembered in the browser.

#### Alerts

The page shows current alerts, with those open for 7 days or more kept apart. From the “⋯” menu of an alert, you can
acknowledge it to say you're on it, set a silence in one click, or open a prefilled form for another duration or a
recurring maintenance window. On its page, “Set up” changes its threshold, for the machine, its group or the whole
fleet.

The **Silences and maintenance** tab groups silences, maintenance windows, inhibitions and dependencies. You pick the
target from lists (alert, machines, label), for a duration or until a date, and a preview shows the alerts affected.
Everything can be edited later. A calendar shows the month's silences and maintenance windows. An inhibition is
written without PromQL: “while this alert is ongoing, mute … on the same machine”.

The **Deliveries** tab lists the messages sent. The **History** tab brings together events, incidents, uptime, the
[monthly report](help.md#rapport-du-mois) to print, and site outages, with a summary of the data caught up afterwards.
When all the machines of a site go silent at once, you get a single message, “Site X unreachable”, and a banner
appears.

#### Logs

This is where you search the logs of the whole fleet. Tabs separate the sources (“All”, “System”, “Docker”,
“Devices”), and the “Unit” or “Container” filter is brought forward depending on the tab. Each line shows its source
and program.

- **Search**: it returns the 2,000 most recent lines. The chart counts over the whole period.
- **Reading**: repeats are folded, a top list shows the most frequent messages, and a JSON message is formatted in the
  details. Addresses, numbers, keys, HTTP codes and errors are coloured; untick “Colors” for plain text.
- **Docker**: the level of a line is guessed from the message (`level=error`, `[warn]`, `ERROR`…). The “stderr” mark
  doesn't appear on an info, notice or debug line.
- **“Explore metrics”**: for administrators, when the feature is on, this tab plots any PromQL query without creating a
  dashboard. On a dashboard chart, the “⋯” menu opens it with the query already filled in.

#### Cybersecurity

This entry has three tabs: Security points, Blocked flows and CrowdSec. A read-only account only sees Blocked flows.

**Security points** opens on “To handle”: what needs action, sorted by severity, topic or machine, with the age of each
item and what has been settled. The other parts give each machine's security check-up with its
score out of 100, SSH keys and logins, who has access to what and departures, attacks, what can be seen from the
Internet, the timeline, and a monthly report to print. [Help](help.md#cybersecurity)

##### Blocked flows

These are the packets stopped by your firewalls: live, on a world map, and on “My network”, which shows where they
come from, what blocks them and what they're aimed at. The [block list](server-administration.md) is managed in the
same place.

##### CrowdSec

Once your CrowdSec is set up, administrators see its attacks, alerts, bans, metrics and allowlists, with a search. You
can also ban and unban an address from this page. [Help](help.md#crowdsec)

#### Dashboards

Graphs are arranged by topic, and each dashboard can be filtered by site, machine and period. Mirador ships dashboards
for Linux servers, Proxmox, OPNsense, Synology, UniFi, certificates, databases, containers and UPSes. You can
[edit them and create your own](#edit-dashboards).

##### Wall display

The “Wall display” button of the Dashboards page, or the address `/wall`, opens a page made for a screen on the wall:
the overview's banner, the machines that need attention first, gauges, and alert text in the tiles. Everything fits on
the screen, even with hundreds of machines. A button switches to full screen, and `/wall?site=…` shows a single site.
After a server update, the screen reloads by itself.

### Infrastructure

#### Machines

This is the list of your machines, and where you add new ones. The install command contains a token, which you can tie
to a name, a site, a type and a group. The new machine then waits for [your approval](help.md#machines-en-attente);
you can still correct its name at that point.

A machine's page gathers everything Mirador knows about it:

- **Right now**: click a tile for details (CPU per core, memory, disks, network). Your
  [free-text notes](help.md#notes-machine) are shown above the tabs.
- **Packages and Services**: these foldable blocks open by themselves when there's a problem.
- **Activity tab**: a timeline of the last 7 days shows alerts, outages, sending gaps and changes. The
  [work log](help.md#carnet) keeps a record of what you've done on the machine.
- **System tab**: summary, inventory, and the [vulnerabilities fixed](help.md#failles-cve) by each security package if
  you've turned that feature on.
- **Machine settings**: labels, addresses, token, target agent version, deletion. If you rename the machine, the
  history of the old name follows it in graphs and logs.
- **“If it goes down”**: this button shows [what would go down with it](help.md#si-elle-s-arrete).

The other tabs of the Machines page cover the whole fleet.

**System updates** shows pending packages (apt, dnf, zypper) read by the agents, by machine or by package, and how
long they've been pending. The orange badge counts the machines that have security updates. Mirador installs nothing:
it gives you the command to copy.

**Inventory** opens on “Hardware and system”: vendor, model, type, BIOS, operating system, CPU and clock sync (NTP) of
each machine, with search and CSV export. Warranty and end of support are there too, unless you turn that feature off.
[Help](help.md#inventaire)

| Inventory page | What it shows |
|---|---|
| Disks | The health of every disk, and `smartctl` commands to copy. [Help](help.md#disques) |
| VM sizing | VMs that are too large or too small. [Help](help.md#taille-des-vm) |
| Deadlines | Every end date in the fleet. At the bottom, your contracts, licences and subscriptions, with an alert before the date. [Help](help.md#echeances) |
| Compare | Two machines side by side. [Help](help.md#comparer) |
| Recovery | For administrators, the order in which to switch everything back on, to download beforehand. [Help](help.md#dossier-de-reprise) |

**Agents** is about the agents themselves. “Agent updates” lists the published versions and sets the fleet version and
the time window; you can also publish a version there (signed manifest and binary). “Agent configuration” applies in
layers: the defaults, then the group's values, then the machine's.

#### Containers

All the containers of the fleet are here, those with a problem first; the menu shows how many there are. CPU and
memory update every second while the page is open. You can filter by machine and by state, and the “Logs” button opens
the container's logs. The “Since” column and the package list need an up-to-date agent.

The **Space to reclaim** tab shows Docker images and volumes without a container and the build cache, with the
commands to copy. [Help](help.md#place-docker)

#### Applications

An application groups what keeps one service running: machines, containers, probes. You see its state at a glance:
down if an item marked as key has a problem, degraded if it's another one. Mirador suggests some based on your
containers; you can also build your own. A machine deleted from Mirador
makes the application degraded until you remove it from there, with “Edit”.

#### Databases

The page appears as soon as Mirador monitors a database. PostgreSQL, MySQL, MariaDB, MongoDB, Redis and Valkey are
read through their exporter: state, connections, memory, replicas, last export and graphs. The agent finds SQLite and
DuckDB files by itself, and gives their size, growth and last write. [Help](help.md#databases)

#### Scheduled tasks

Crons, timers and scheduled containers: the page checks that each task runs on time and succeeds. You track the ones
the agents have detected, or add one that tells Mirador about each run by calling an address. Backups have their own
page.

#### Backups

Every backup is gathered here, whatever the tool. Mirador reads or receives them; it never starts or restores any. It
knows these sources:

- Proxmox VE and Proxmox Backup Server;
- systemd timers and containers whose name points to a backup (restic, borg, pg_dump…);
- A signal sent to an address, in Healthchecks.io or Uptime Kuma format: `/start`, `/fail`, `/<code>`, with the size
  (`octets=`) and the number of files (`fichiers=`);
- A backup file or folder whose date and size Mirador checks;
- Windows Server Backup and Veeam Agent, read by the Windows agent;
- Veeam, Commvault and a Synology NAS (Hyper Backup, Active Backup), read by the collector.

The “Add a backup” button guides you tool by tool. If a task is recognised wrongly, its “Backup” setting (automatic,
yes or no) corrects it.

You can filter the list by site or on “With problems”. The tabs then give you:

- **Timeline**: one dot per run over 24 hours, 7 or 30 days (successful, failed, late), and those of the coming days.
- **Coverage**: the machines with no backup at all. “Do not monitor” sets aside those that don't need one.
- **Copies per VM**: the latest copy of each VM or machine, where it is, and how many there are.
- **Off-site**: what has no copy elsewhere. [Help](help.md#hors-site)
- **Storage**: the space on Proxmox Backup Server datastores, their latest verification and latest cleanup. An S3
  cache is recognised.
- **Restore tests**: the restores you've tried, with a reminder to do it again.

A report goes out every week, and you can turn it off. To turn off the whole page: Settings › Features.

#### Consumption

The page appears as soon as a UPS or a management card reports its watts. It shows power, kWh and cost per month, and
a 30-day curve. Give it the price per kWh and, if needed, the UPS's power rating. [Help](help.md#consommation)

### Network

#### Probes

A probe regularly tries a service the way a user would: web page, port, ping or DNS. You choose whether the test runs
from the server or from a collector on your network. When it fails, the probe's page shows the
[network path](help.md#chemin-reseau) to the target. [Help](help.md#sondes)

The **Internet connection** tab gives losses and bad hours, site by site. [Help](help.md#connexion-internet)

#### Domains

For each of your domain names, the page follows the expiry date, the registrar and its lock, the certificate, the DNS
servers and email protection. “To do” lists what's missing, with the DNS record to copy. Further down are the changes
of the last 30 days (DNS, registry, website addresses). “Read again now” saves you waiting for the next day's reading.

Each domain has its own page (`/domains/<domain>`): websites and subdomains, SPF, DKIM and DMARC, encryption, allowed
authorities (CAA) and your notes. The “Certificates to check” feature is off by default. [Help](help.md#domains)

#### Mail

This page is for administrators, once a mailcow or Stalwart server is set up. You follow each message's journey
(overview, log, antispam, security), the queue, quarantine, protection, mailboxes, DMARC reports and the server's
state. Mirador never reads the content of an email. [Help](help.md#messagerie)

#### Tunnels

Once a Pangolin server is set up, administrators see here the tunnel state of each site, the Newt version and the
traffic. [Help](help.md#tunnels)

#### Bandwidth

The page shows which machines are using the most network right now, with one value per second when live, or over a
past period. Star a machine to follow it even when it isn't among the top ones.

#### Web traffic

This page requires turning the feature on in Settings › Features. The agent then reads the access logs of your web
servers, and you see requests, errors, response times and volumes per site. [Help](help.md#trafic-web)

#### IPAM

Once IPAM is turned on, your subnets and their addresses fill in by themselves from the agents and the sources chosen
in Settings › IPAM. The page points out unknown devices, conflicts and subnets that are nearly full.
[Help](help.md#ipam)

#### Network map

Mirador draws your network from what it already knows: subnets, machines, hypervisors, containers and switch ports.
Click an item for its details. [Help](help.md#schema-reseau)

### Configuration

#### Rules

Rules decide when an alert fires. They're arranged by group; only the groups with an alert or an error are open.
Search and filters find the ones that are alerting, disabled, failing or have excluded machines.

- **Write a rule**: start from a template or the form, then test it over 24 hours or 7 days. The result is compared
  with the saved rule.
- **Exclude machines**: the rule stops firing for them, with no end date. You can also exclude a whole group or site,
  which then follows changes in the fleet. Use “Exclude machines…” on the rule, or “Stop alerting for…” on an alert.
  This works for template rules too.
- **Tabs**: “Import / export” in YAML, and “Changes”, the audit log filtered on the rules.

#### Integrations

Administrators find here everything Mirador reads and every channel it uses to notify you. An integration that is
failing turns red. It's also a good starting point for adding a device or a service.

Mail, tunnels and CrowdSec are turned on, set up and turned off here: “Open” leads to the page, “Set up” to its settings
and its switch. A service that is off keeps its settings and offers “Turn on”.

#### Settings

The page fits in six cards, with one line per page and the gist of its state.

- **Features**: what can be turned on or off (optional pages, IPAM, web traffic). For each feature, the page states what
  leaves the server.
- **Alerts and sending**: notifications, status page, home automation, silences and maintenance, and Olvid if it's on.
- **Data**: retention, Mirador's own backup, [configuration export and import](help.md#export-configuration).
- **Server**: server update, certificates, and the interface itself (time zone, language, addresses, appearance).
- **Access**: users, security (sessions, lockout, address list), single sign-on, audit log. For a read-only account,
  the audit log replaces with “•••” the mailboxes, IP addresses and accounts that come from administrator-only pages.
  It only sees how many log masking expressions you've written, not their text.
- **Inventory**: sites, types and groups, items and labels, agent configuration and updates.

#### Mirador health

This page watches Mirador itself: the server, the collectors, the agents, and what the server fetches from outside. A
service is only marked as needing attention if the failure lasts. “Per machine” also says whether each agent's connection
is [post-quantum](help.md#post-quantique).

### Pick machines in a form

Silences, maintenance windows, dependencies, sites and groups, excluded machines, known SSH addresses, new rule: the
same picker is used everywhere to choose machines. Type part of the name, filter by site or group, then tick.

- “Select all” takes the results shown, 50 at most.
- “+ whole site X” and “+ whole group Y” take the entire site or group.
- The chosen machines stay visible as ticked boxes: untick one to remove it.
- If JavaScript is off in the browser, paste the names in the field provided.

Recipients per site or group, known SSH addresses and saved log searches (✎) can also be edited later.

### Theme, colours and help

These choices are kept in your account and follow you from one device to another.

- **“Day”, “Night” or “Auto”**: click your name, at the bottom of the menu. “Auto” follows the computer or the phone. The theme in
  Settings › Interface is used for accounts that haven't chosen anything.
- **“With help” or “Without help”**, just above. “Without help” hides the texts under the fields, but warnings stay.
  The details are in the [interface help](help.md), where the “Learn more” links lead.
- **Themes**: click your name at the bottom of the menu, then “Appearance”. Nine themes to choose from, for your account
  only. Day, Night and Auto are in the same menu. “Go to…” (Ctrl+K) also finds the word “theme”.
- **“Colours and shapes”**, in “My account”, adds a sign to the state colours (✓ good, ▲ warning, ✕ error, ● info). It
  helps if you find red and green hard to tell apart.

All text colours have a contrast of at least 4.5:1, by day and by night.

<a id="7-olvid-from-the-interface"></a>
## Install Olvid from the interface

Olvid is an encrypted messaging app where Mirador can send your alerts, through a bot. You install it from the
interface, except for one step: starting the daemon on the server. The details are in [olvid.md](../olvid.md) (in
French).

1. In Settings › Notifications › Olvid, open the setup wizard. Start the daemon (`olvid` profile of the compose file),
   then paste its admin key. Mirador creates the bot and turns Olvid on; the “Olvid” tab only appears in the settings
   from then on.
2. Open Settings › Olvid. On your phone, in the Olvid app, choose *add a contact* and scan the bot's QR code.
3. The request appears in “Pending invitations”. Click “Accept”, then exchange the 4-digit codes: enter the page's
   code on the phone, and the phone's code on the page.
4. Choose the discussion that receives the alerts (a 2FA code is asked for), then click “Test Olvid” in
   Settings › Notifications.

<a id="8-geoip"></a>
## Address countries (GeoIP)

Mirador can show the country of an IP address. To do that, it downloads the DB-IP database every month, with a first
try 5 minutes after startup. The server must be able to reach `https://download.db-ip.com` outbound.

You can see the state of the database and turn the feature off in Settings › Features.

<a id="9-editing-dashboards-admins"></a>
## Edit dashboards

Administrators can change any dashboard, including those shipped with Mirador, and create new ones.

The **Dashboards** page is where you create, duplicate, export as JSON, import and delete a dashboard (deleting asks
for a 2FA code). You can import a Grafana export or a Mirador dashboard.

The built-in dashboards are offered at the bottom of that page: click “Preview”, then “Install”. Once installed, they
can be edited and deleted like the others. “Restore the original” puts back the shipped version, and a built-in
dashboard you've deleted is offered again.

### Change the layout

Open a dashboard, then “Edit”. You can then:

- Drag and drop the panels, even from one row to another, and the rows by their ⠿ handle. It's saved when you drop.
- Choose the width of each panel: auto, ¼, ⅓, ½, ⅔, ¾ or full.
- Add, rename, fold or delete a row.
- Change the dashboard's properties: title, description, period and filters.

Use a computer for the layout: drag and drop isn't guaranteed to work on a phone.

### Edit a panel

A panel can be a line, a number, bars or a table. You set its PromQL queries, unit, colour thresholds, the texts to
show instead of values, and its columns. The “Preview” button shows the result before you save.

You don't need to know PromQL. “Ready-made query” offers some by topic, including temperatures. An assistant builds
one from a metric, a calculation, a grouping and a filter. Under each query, a live check gives the error if there is
one, an explanation in plain language, clickable labels for the legend and a suggested unit.

Every change is checked (only part of the PromQL language is allowed) and written to the audit log. If the same
dashboard is open in two tabs, the second change is refused: “the dashboard changed in the meantime”.

<a id="10-choosing-what-is-monitored-on-each-machine"></a>
## Choose what is monitored on each machine

The agent discovers what a machine contains, and you decide what deserves monitoring. It all happens on the machine's
page, in the “To monitor on this machine” block.

- **“Detected, to review”**: what the agent found and isn't monitored yet, such as fans, ZFS pools, software RAID or
  new services. Choose “Monitor”, “Ignore” or “Later”.
- **“Monitored”**: what the machine sends. A red dot flags a problem. “Remove” stops the sending, and so the related
  alerts too; the history stays.
- **“Ignored or not present”**: “Restore” puts back the default value.

To finish, type your 2FA code and click “Save choices” (or “Monitor all”, or “Ignore all”). The machine applies the
choice at its next request, 5 minutes later at most, and the agent restarts by itself.

An orange number on “Machines”, in the menu, counts the machines that have something to review. You'll find them in
the “To review” column of the machine list and the overview, and by a badge next to their name.

### Apply to a whole group

With “Apply to”, choose the whole group: the choice then holds for every machine in the configuration group. Services
are the exception, they're set machine by machine.

### systemd services

By default, all the services started when the machine boots are monitored automatically. To stay in control, set “New
services” to “Suggest them to me before monitoring them”. Those already monitored stay so, and each new service first
goes through “to review”.

### Disks, interfaces and mounts

Under “System: disks, interfaces, mounts”, you keep or remove a specific disk, network interface or mount point.
“Restore” puts it back.

### Certificates

Under “Certificates”, the list shows the certificates found and the days left; you keep or remove each one. To look
for some elsewhere, use “Add paths”, one per line, for example `/etc/nginx/ssl/*.crt`. A path must follow these rules:

- It's under `/etc`, `/opt`, `/srv`, `/var/lib` or `/usr/local`;
- The name ends in `.pem`, `.crt`, `.cer` or `.cert`, and never points to a private key;
- It has 3 wildcards at most, and the machine has 20 paths at most.

New paths are read at the root helper's next run, within 15 minutes. A machine can refuse those coming from the
interface, with `MIRADOR_CERTIFICATS_DISTANTS=non` in its local file.

### Outdated agent, root helper

If the agent is too old, a message says so and the settings it doesn't know are greyed out until it's updated. The
rest works.

Removing “SMART disks”, “Firewall” or “Certificates” stops the sending, but the machine's root helper keeps taking its
readings. To stop it too, put `MIRADOR_SMART=non` (or `MIRADOR_PAREFEU=non`) in `/etc/mirador-agent/agent.conf`.

<a id="11-recovery-codes-and-passkeys-my-account"></a>
## Recovery codes and passkeys

A recovery code gets you in when the phone with your 2FA is lost. A passkey replaces the 2FA code, or even the
password, with a device's fingerprint, face or PIN code. You create both in “My account”.

### Recovery codes

Prepare them before you need them: “My account” › “Recovery codes”, enter a 2FA code, then “Create 10 new codes”.
They're shown only once. Keep them in your password manager or on paper.

The day the phone is lost:

1. Log in with your password, then click “Lost phone? Use a recovery code”. A code works only once.
2. In “Two-factor authentication”, open “Lost phone” and set up a new 2FA with another recovery code.

Each use sends a message on the notification channel. If you have no code and no phone left, run
`utilisateur-secours NOM` on the server ([server administration](server-administration.md)).

### Passkeys

To create one, go to “My account” › “Passkeys”, give a name and a 2FA code, click “Continue”, then “Create the passkey
on this device”.

When logging in, there are two ways to use it:

- Enter your password, then “Use a passkey” instead of the code;
- Or click “Log in with a passkey”, without a password. The device then asks for its PIN code, fingerprint or face. To
  forbid this second way, untick “Login with a passkey alone (no password)” in Settings › Security.

A few limits to know about:

- Open the interface by its domain name over HTTPS, not by an IP address. nginx must pass the `Host` header, which
  [the configuration above](#configure-nginx) already does.
- A passkey only works under the domain where it was created. If the interface changes domain, create it again.
- The 2FA code is still asked for sensitive actions.

<a id="12-shortcuts-and-binding-the-token-to-the-machine"></a>
## Shortcuts, and binding the token to the machine

**Ctrl+K**, or “Go to…” in the menu, takes you to a machine, a dashboard or a page in a few letters.

On a graph with 6 series or more, the “Filter series…” field keeps only those whose name contains your text.

### Bind the token to the machine

A token bound to its machine is refused if it's copied to another one. Turn this protection on from the machine's
page, in “Edit the machine”.

Unbind the token before reinstalling or cloning the machine, or going back to an older agent. If a bound machine goes
silent after a reinstall, click “Unbind”, wait a minute, then “Bind”.

<a id="13-on-a-phone-and-as-an-app"></a>
## On a phone, and as an app

The interface adapts to phones, and you can install it on the home screen like an app. There's nothing to install on
the server.

- **iPhone and iPad** (Safari): Share › “Add to Home Screen”.
- **Android** (Chrome): menu ⋮ › “Install app”. A long press on the icon then offers Alerts, Machines and Logs.

### What changes on a small screen

- The bottom bar has Home, Alerts, Machines, Logs, and “More” for the whole menu. The magnifier at the top opens “Go
  to…”.
- Tables become cards. On a machine's page, only the first section is open on the first visit; what you open after
  that is remembered.
- Touch a graph to read the values at that moment. You choose the period with the 1 h, 6 h, 24 h… buttons. PNG and CSV
  exports stay on large screens.

### Log in

The passkey is offered first: one gesture is enough. A link received by Telegram or email opens the right page
directly, after login if your session has ended.

By default, a session closes after 30 minutes without activity (Settings › Security). To avoid logging in every time
you open the app, tick “Stay logged in on this device”. There's no offline mode.

<a id="notifications-and-icon-badge"></a>
### Notifications and icon badge

The app can show alerts as notifications, and their number on its icon.

1. An administrator turns on the **Application** channel in Settings › Notifications. If they tick “Also receive
   alerts as notifications on the devices, in addition…”, the devices also receive what the main channel receives,
   Telegram for example.
2. Each person, on their phone, goes to “My account” › “Notifications on this device” and turns notifications on, then
   clicks “Send a test notification”.

On iPhone, this only works from the app installed on the home screen. Touching a notification opens the alert. For the
details, the firewall and troubleshooting, see the [notifications help](help.md#application).

<a id="14-single-sign-on-openid-connect"></a>
## Single sign-on (OpenID Connect)

Your users can log in with their Keycloak, Authentik, Entra ID, Google or Okta account instead of a Mirador password.
Everything is set in **Settings › Single sign-on**, with a 2FA code. Password login stays available, for the day the
provider is down.

### Set it up

1. At the provider, create a “confidential” client (authorization code) with the redirect URI shown on the page
   (`https://YOUR-CONSOLE/login/oidc/callback`).
2. In Mirador, enter the provider's address (the issuer, for example `https://idp.example.com/realms/home`), the
   client ID and the client secret, then tick the box that enables single sign-on.
3. A button appears on the login page.

The redirect URI comes from the interface address, which you enter only once, in Settings › Interface. If you change
it, a 2FA code is asked for and you have to declare the new redirect URI at the provider.

### Link between an account and an identity

The Mirador account name comes from the `preferred_username` claim, which you can change. If it's an email address,
only the domain you specify is accepted, and the name is the part before “@”.

At the first login, the account is linked to one identity at the provider, and no other can open it any more. To undo
the link: Users › “Edit” › “Remove SSO link”.

- **Existing account**: each person links it from “My account” › “Link my account”, after a password login. An option
  automatically links a read-only account with the same name, but never an admin account.
- **New account**: with the “Create the account at first login” option, the person gets the read-only role, or admin
  if they're in the administrators group.
- **Recovered account**: after `utilisateur-secours`, after the 2FA is cleared, or after a password change with the
  box that deletes passkeys and recovery codes, the link is removed and the identity doesn't come back by itself. The
  person logs in with their password, then links their account again.

### Who can get in, and 2FA

With the “Required group” option, only the members of that group at the provider get in.

Mirador's 2FA is always asked of administrators, for sensitive actions. Read-only accounts are only asked for it if
you tick the option. Otherwise, turn on two-factor authentication at the provider.

Sessions already opened through single sign-on are closed when you turn it off or change the provider, the client or
the required group. Ticking the 2FA option closes the ones opened without a code. Your own session stays open.
