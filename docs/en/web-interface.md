# mirador-server web interface

Reference: SPEC § 18. Nothing here is applied automatically: you run the
commands yourself.

## 1. First administrator

- No account exists at the start. At startup, the server writes a
  **single-use token** to its log:

  ```bash
  docker logs mirador-server 2>&1 | grep mirador_premier_
  ```

- Open `https://CONSOLE/first-admin`, paste the token, choose a name and
  a password (at least 12 characters).
- Log in: **2FA is mandatory**; scan the QR code with an app (Aegis,
  FreeOTP…) and enter a code.
- The token works only once; it changes at each restart as long as no
  account exists.

## 2. nginx (console vhost)

A vhost **dedicated** to the interface (port 9441). The agents stay on the
ingestion vhost (`location /api/agent/` → 9440): do not put `/api/agent/`
here.

`/etc/nginx/conf.d/02-mirador.conf` (`http` context):

```nginx
limit_req_zone $binary_remote_addr zone=mirador_connexion:1m rate=10r/m;
```

`/etc/nginx/sites-available/CONSOLE` (replace CONSOLE with the chosen name):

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

- `Host $host` is **required**: without it, forms may be refused
  ("request refused (origin)") on an old browser.
- `MIRADOR_PROXY` (startup file) = gateway of the `obs` network
  (`docker network inspect obs --format '{{(index .IPAM.Config 0).Gateway}}'`);
  otherwise all clients seem to come from nginx (lockout shared by all).
- With `MIRADOR_PROXY` (and without TLS done by mirador), the interface
  only answers nginx and the machine itself (healthcheck): another
  container on the `obs` network gets "403 accès direct refusé" (direct
  access refused). If the whole interface answers 403, `MIRADOR_PROXY` is
  wrong: the server log gives the address seen ("connexion directe
  refusée", ip=…).

Check:

```bash
curl -sI https://CONSOLE/connexion | grep -iE '^HTTP|content-security|x-frame|strict-transport'
curl -s https://CONSOLE/sante     # {"etat":"ok"}
```

## 3. Roles and sensitive actions

- **admin**: everything; **read-only**: viewing only.
- **Limited access** (read-only accounts only): Users › “Modify” ›
  **Access**, select one or more **sites**, or one or more **groups**
  (not both). Nothing selected = the whole fleet.
  - The account only sees **Machines**, **Alerts** and **Logs**, filtered
    to the machines of those sites (or groups), and “My account”.
  - Charts, alerts, logs and lists show nothing else, even when the page
    address is changed by hand.
  - Other pages (overview, dashboards, settings…) are refused; the home
    page opens Machines.
  - A machine moved to another site leaves the access right away.
  - Making the account “admin” removes the limit.
- The **2FA code is asked for again** for: accounts, security, enrolment
  tokens and tokens, deleting machines or rules, agent updates, reducing
  retention, notification and backup settings, configuration import.
  Since 16 Nov, also for: ingestion address, rules (edit, disable,
  import), maintenance windows, inhibitions, dependencies, silences
  longer than 24 h, export with encrypted secrets.
  Since 28 Nov, also for: scheduled tasks (create a task to report, "New
  address", "Stop tracking", "Do not monitor" a VM), public status page
  (enabling it or saving it while enabled, "New address"; disabling it
  does not ask).
  Since 12 Dec, also for: excluded machines of a rule.
  Since 24 Dec, also for: approving a machine, its site and group,
  renaming a site, "Back up now", extending the delay of a task, message
  templates, web traffic (sources and settings), disabling an incoming
  webhook.
- **Always a code entered again**, even in admin mode: accounts
  ("Users", password, 2FA, passkeys, recovery codes), security settings,
  import of the "securite" part, "Close all others" (sessions), adding a
  known SSH address (Settings › Security; "It's me" on an alert follows
  admin mode).
- **Admin mode**: after a correct code, no more code for a few minutes
  (except the "always" list above). If the mode is closed, a dialog asks
  for the code when sending; you can also open it in "My account".
- **Users** (admin): "Clear 2FA" also asks for a new password (temporary,
  to give to the person), like `utilisateur-secours`. "Change password"
  also clears the account's passkeys and recovery codes (box ticked by
  default).
- Changing a channel's address (ntfy, e-mail, Olvid, UniFi, SNMP) requires
  **entering its secret again**.
- Changing the **address list** or **your own role**: must be confirmed
  within 2 minutes (red banner at the top), otherwise the old value comes
  back.

## 4. CrowdSec

Each failure is written to the server log, in a fixed format:

```json
{"level":"WARN","msg":"console : échec de connexion","ip":"203.0.113.9","utilisateur":"admin","raison":"mot de passe faux"}
```

Text entered in the "Name" field that does not look like an account name
is written as `"utilisateur":"(invalide)"` (a password typed in the wrong
place does not go into the log).

Security messages (main notification channel, at most 1 per hour and per
subject):

- wrong 2FA code after a correct password;
- account locked;
- successful login from a new address (also at the first login after a
  server restart).

Progressive lockout: each new lock of the same address or the same
account lasts twice as long (15 min, 30 min, 1 h… 24 h at most).
Lift everything: `utilisateur-secours` (§ 5).

Ready-made files (to review and adapt): `deploy/crowdsec/mirador-logs.yaml`
(parser) and `deploy/crowdsec/mirador-bf.yaml` (scenario). Acquisition:

```yaml
# /etc/crowdsec/acquis.d/mirador.yaml
source: docker
container_name:
  - mirador-server
labels:
  type: mirador
```

## 5. Recovery (you can no longer log in)

```bash
# 2FA lost or password forgotten: temporary password, 2FA erased
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf utilisateur-secours admin
# wrong address list
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf console-ips-vider
# accounts
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf utilisateurs
```

Takes effect within 10 s, without a restart. A server restart closes all
sessions (they are in memory).

## 6. Pages

| Page | Content |
|---|---|
| Overview | machines, silent machines, alerts, channels, backup, storage, fleet status (refreshed every minute, paused if the tab is hidden); machine table with bars, sorting, filter, hideable columns, alerts and items "to review" (§ 10) |
| Machines | enrolment token (optional name, site, type, group), approval (name can be fixed), labels, renaming (history of the old name attached to the new one in graphs and logs), addresses, token, target version, deletion; machine graphs; foldable Packages and Services blocks (open by default if there is a problem); details on click on the "Right now" tiles (CPU per core, memory, disks, network); **free-text notes** above the tabs; **7-day timeline** at the top of the Activity tab (alerts, outages, sending gaps, changes); System tab: summary tiles, Inventory block, "Fixed vulnerabilities" column for security packages (when enabled, [help](help.md#failles-cve)); probe page: "Network path" ([help](help.md#chemin-reseau)) |
| Updates | published versions, global version, time window, publishing (signed manifest + binary) |
| Containers | all Docker containers of the fleet, problems first (counter in the menu); CPU and memory every second while the page is open (SPEC § 526); machine and status filters; "Logs" button; "Since" and the package list need an up-to-date agent (SPEC § 42) |
| Databases | PostgreSQL, MySQL, MariaDB, MongoDB, Redis and Valkey read through their exporter: state, connections, memory, replicas, last export (SPEC § 430 and 431); graphs; SQLite and DuckDB found by the agent: size, growth, last write (SPEC § 427); help to monitor a database. In the menu as soon as there is one (SPEC § 406, [help](help.md#databases)) |
| Power consumption | watts from UPSes and management cards, kWh and cost per month, 30-day curve; price per kWh and UPS power to be set. In the menu as soon as a device reports its consumption (SPEC § 433, [help](help.md#consommation)) |
| Backups | every backup, only here (no longer on the Scheduled tasks page, SPEC § 452), whatever the source: Proxmox VE and Backup Server, systemd timers and containers (restic, borg, pg_dump…, recognised by name), ping URL (Healthchecks.io and Uptime Kuma format: `/start`, `/fail`, `/<code>`, size `octets=` and file count `fichiers=`), checked files, Windows Server Backup and Veeam Agent (Windows agent). "With problems" filter, per site, timeline (one dot per run over 24 h, 7 or 30 days: successful, failed, late, and those of the coming days; SPEC § 417), detected backups to follow, machines with no backup at all ("Do not monitor"), PBS datastore space (S3 cache recognised) with their latest verification and cleanup, latest copy per VM or machine (when, where, how many copies), restore tests to record, with a reminder (SPEC § 279), weekly report that can be turned off, "Add a backup" guide per tool. "Backup" setting (automatic / yes / no) in each task's settings. Module can be turned off (Settings › Features). mirador never starts nor restores anything (SPEC § 236) |
| Domains | under Probes: "To do" with the DNS record to copy; expiry, registrar and lock, certificate, DNS servers, email of each name; changes over 30 days (DNS, registry, website addresses); certificates to check (off by default); "Read again now". One page per domain (`/domains/<domain>`): websites and subdomains, SPF / DKIM / DMARC, encryption, allowed authorities (CAA), notes (SPEC § 393 to 395, 403 and 470, [help](help.md#domains)) |
| CrowdSec | administrators, once a CrowdSec is set: attacks seen, bans, alerts, search, metrics (SPEC § 504 and 505, [help](help.md#crowdsec)) |
| Tunnels | administrators, once a Pangolin server is set: tunnel state of each site, Newt version, traffic (SPEC § 411, [help](help.md#tunnels)) |
| CrowdSec | administrators, once it is set up: alerts and bans of your CrowdSec, banning and unbanning, allowlists (SPEC § 504, [help](help.md#crowdsec)) |
| Mail | administrators, once a mailcow or Stalwart server is set: messages (overview, logs, antispam and security of each one), queue, quarantine, protection, mailboxes, DMARC reports, status; never the content of a message (SPEC § 375 to 413, [help](help.md#messagerie)) |
| Cybersecurity | administrators; "To handle" by severity, topic or machine, with the age of each item and what was settled; Machines (security check-up, score out of 100), Access (SSH keys, logins), People (who opens what, departures), Attacks, Seen from the Internet, Timeline, Monthly report to print (SPEC § 396 to 405, 511 to 514, [help](help.md#cybersecurity)) |
| Alerts | current, open for 7 days or more shown apart (SPEC § 281), history, details, acknowledgement, one-click silence (or prefilled "Other duration…", "Recurring maintenance…"); silences, maintenance windows, inhibitions, dependencies, editable after adding, target picked from lists (alert, machines, one label) with a preview of the affected alerts, duration or end date (SPEC § 215); sent messages; site outages (summary of data catch-up, SPEC § 39). When all machines of a site go silent at the same time: a single "Site X unreachable" message and a banner. Silences and maintenance page: **monthly calendar** (recurring maintenance windows unfolded, silences) |
| Rules | list by group (collapsed, except those with an alert or an error), search and filters (alerting, disabled, in error, with excluded machines); templates, form, test over 24 h or 7 days, compared with the saved rule (SPEC § 428); **excluded machines** of a rule, or a whole group / site that follows the fleet ("Exclude…" button, or "Stop alerting for this machine" on an alert: no end date, also for template rules); YAML Import / export and Changes tabs (audit log filtered on the rules) |
| Logs | source tabs (All · System · Docker · Devices; Unit or Container filter shown first), source badge and program on each line, container « stderr » (not shown on an info, notice or debug line), level of Docker lines guessed from the message (level=error, [warn], ERROR…); bounded search (2,000 most recent lines), chart counted over the whole period, repeats folded, top list; colours (addresses, numbers, keys, HTTP codes, errors…), a « Colors » box for plain text, JSON messages formatted in the details; blocked flows |
| Dashboards | Linux servers, Proxmox, OPNsense, Synology, UniFi, Certificates (converted from Grafana dashboards), and those created here; all editable (§ 9) |
| Blocked flows | in the menu, under Network (SPEC § 452): flows blocked by the firewalls, live, on a world map and on "My network"; block list ([details](server-administration.md)) |
| Wall display | `/wall` (menu, under Dashboards): for a wall display, same banner as the overview, machines to look at first, gauges, alert text in the tiles, Full screen button; fits the screen even with hundreds of machines; `/wall?site=…` for a single site (SPEC § 235) |
| Settings | features (everything that can be turned on or off: modules, IPAM, GeoIP, vulnerabilities of updates, Explorer, status page, single sign-on, mail, tunnels; what leaves the server is stated), notifications, (Olvid), retention, mirador backup, sites / types / configuration groups, access (users, security, single sign-on, audit: SPEC § 452), interface (time zone, language, addresses, appearance), export / import; same names and same order in the tabs and the cards. At the bottom, "Elsewhere in mirador": the settings stored with what they relate to (agent configuration and updates in Machines, silences in Alerts, users, security, audit) |
| Agent configuration | tab in Machines: default → group → machine |
| System updates | tab in Machines: pending packages (apt, dnf, zypper) read by the agents; by machine or by package, "Pending since", command to copy (mirador installs nothing); orange badge = machines with security updates (SPEC § 233) |
| Inventory | tab in Machines: vendor, model, type, BIOS, OS, CPU and clock sync (NTP, server in use, SPEC § 426) of each machine, search, CSV export; warranty and end of support, module can be turned off (SPEC § 280) ([help](help.md#inventaire)) |
| Disks, VM sizing, Deadlines | tabs in Machines › Inventory: health of every disk, `smartctl` commands to copy (SPEC § 491, [help](help.md#disques)); VMs too large or too small (SPEC § 492, [help](help.md#taille-des-vm)); every end date in the fleet (SPEC § 494, [help](help.md#echeances)) |
| Compare, Off-site, Work log | tab in Machines › Inventory: two machines side by side (SPEC § 499, [help](help.md#comparer)); tab in Backups: what has no copy elsewhere (SPEC § 497, [help](help.md#hors-site)); a machine's page › Activity: what you did on it (SPEC § 498, [help](help.md#carnet)) |
| Contracts and licences, If it goes down, Recovery | bottom of the Deadlines page: what you write by hand, with an alert before the date (SPEC § 500, [help](help.md#echeances)); button on a machine's page: what goes down with it (SPEC § 501, [help](help.md#si-elle-s-arrete)); tab in Machines › Inventory, administrators: in which order to switch everything back on, to download beforehand (SPEC § 502, [help](help.md#dossier-de-reprise)) |
| Space to reclaim | tab in Containers: Docker images and volumes without a container, build cache, commands to copy (SPEC § 496, [help](help.md#place-docker)) |
| Internet connection, Monthly report | tab in Probes: losses and bad hours per site (SPEC § 493, [help](help.md#connexion-internet)); Alerts › History: the fleet's month, to print (SPEC § 495, [help](help.md#rapport-du-mois)) |
| Users, Security, Audit | Settings › Access (SPEC § 452): accounts, sessions, lockout, address list, audit log |
| Mirador health | what keeps mirador running: server, collectors, agents, and what the server fetches from outside; "to look at" only when a failure lasts (SPEC § 270, 335 and 414) |

**Picking machines** (SPEC § 216): the same picker everywhere (silences,
maintenance windows, dependencies, Sites and groups, Excluded machines,
Known SSH addresses, New rule). Type part of the name, filter by site or
group, check; "Check all" takes the displayed results (50 at most);
"+ whole site X" / "+ whole group Y" takes the whole site or group. Chosen
machines are checked boxes: uncheck to remove. Without JavaScript, paste
the names in the field provided. **Edit** also exists for recipients per
site or group, known SSH addresses and saved log searches (✎).
Inhibitions: "while this alert is ongoing, mute … on the same machine",
without PromQL, with a preview.

Colours and shapes: in **My account**, the "Colours and shapes" box adds
a sign to the state colours (✓ good, ▲ warning, ✕ error, ● info), useful
when red and green are hard to tell apart. Kept in the account. All text
colours have a contrast of at least 4.5:1, in light and dark themes.

Theme: **Day / Night / Auto** at the bottom of the menu (Auto follows the
computer or the phone). The choice is kept in each user's account; the
theme in Settings › Interface is used for accounts that have chosen
nothing.

Help: **With help / Without help**, just above (kept in the account).
"Without help" hides the help texts under the fields; warnings stay.
The detailed help is in [`help.md`](help.md) ("Learn more" links).

## 7. Olvid from the interface

1. Settings › Notifications › Olvid › **setup assistant**
   ([olvid.md](../olvid.md) § 0, French): start the daemon (`olvid`
   profile of the compose file), paste its admin key; mirador creates the
   bot and turns Olvid on. The "Olvid" tab only appears once Olvid is
   turned on.
2. Settings › Olvid: in the Olvid app on the phone, *add a contact* and
   scan the bot's QR code.
3. The request appears in "Pending invitations": **Accept**, then
   exchange the 4-digit codes (the one shown here, to enter on the phone;
   the one on the phone, to enter here).
4. Choose the discussion that receives the alerts (2FA code), then "Test
   Olvid" in Settings › Notifications.

## 8. GeoIP

- Automatic: the server downloads the DB-IP database every month (first
  try 5 min after startup). It must be able to reach
  `https://download.db-ip.com` outbound.
- Status and disabling: Settings › Features.

## 9. Editing dashboards (admins)

- **Dashboards** › "Manage dashboards": create, duplicate, export (JSON),
  import (Grafana export or mirador dashboard), delete (2FA code).
- The 6 **built-in** dashboards are offered (at the bottom of the
  Dashboards page): "Preview" then "Install". Once installed, they can be
  edited and deleted like the others; "Restore the original" puts back
  the shipped version; a deleted built-in dashboard is offered again.
- In a dashboard, "Edit this dashboard":
  - **drag and drop** the panels (also from one row to another) and the
    rows by their ⠿ handle; saved on drop;
  - **width** of each panel: auto, ¼, ⅓, ½, ⅔, ¾, full;
  - rows: add, rename, fold, delete;
  - queries: **ready-made query** (list by theme, including
    temperatures), **assistant without PromQL** (metric, calculation,
    grouping, filter), and under each query a **live check** (error,
    explanation in plain language, clickable labels for the legend,
    suggested unit);
  - panel: type (line, number, bars, table), PromQL queries, unit, color
    thresholds, texts instead of values, columns; **Preview** button
    before saving;
  - properties: title, description, period, filters.
- Every change is checked (restricted PromQL language) and written to the
  audit log. Two tabs open: the second change is refused ("the dashboard
  changed in the meantime").
- On a phone, drag and drop is not guaranteed: use a computer for the
  layout.

## 10. Choosing what is monitored on each machine

On a machine's page, "To monitor on this machine" block (SPEC § 19).

- **Detected, to review**: what the agent found and is not monitored yet
  (fans, ZFS pools, software RAID, new services). Choose "Monitor",
  "Ignore" or leave "Later".
- **Monitored**: what the machine sends. A red dot flags a problem.
  "Remove" stops sending (and so the related alerts); the history stays.
- **Ignored or not present**: "Restore" puts back the default value.
- Type the **2FA code**, then "Save choices" (or "Monitor all" /
  "Ignore all"). The machine applies the choice at its next request
  (5 min at most); the agent restarts by itself.
- "Apply to: the whole group" saves the choice for all machines of the
  configuration group. Services stay per machine.
- **systemd services**: by default, all services started at boot are
  tracked automatically. With "New services: suggest them to me before
  monitoring them", those tracked today stay tracked, and each new
  service appears in "to review".
- An agent that is too old shows a message: the new settings are greyed
  out until it is updated; the rest works.
- Removing "SMART disks", "Firewall" or "Certificates" stops sending, not
  the machine's root helper. To stop it too: `MIRADOR_SMART=non`
  (or `MIRADOR_PAREFEU=non`) in `/etc/mirador-agent/agent.conf`.
- **Item by item** (SPEC § 21, recent agent):
  - "System: disks, interfaces, mounts": keep or remove a specific disk,
    network interface or mount point; "Restore" puts it back;
  - "Certificates": the list of certificates found, with the days left;
    keep or remove each one. "Add paths": one per line, for example
    `/etc/nginx/ssl/*.crt`. Rules: under `/etc`, `/opt`, `/srv`,
    `/var/lib` or `/usr/local`, name ending in `.pem`, `.crt`, `.cer` or
    `.cert`, never a private key, 3 wildcards at most, 20 paths.
    Read at the next run of the root helper (15 min at most);
  - a machine can refuse the paths coming from the interface:
    `MIRADOR_CERTIFICATS_DISTANTS=non` in its local file.
- **"To review" signal**: orange counter on "Machines" in the menu
  (number of machines concerned), "To review" column in the machine list
  and the overview, badge next to the machine name.

Overview:

- a click on "Machine", "Status", "CPU", "Memory", "Disk", "Alerts",
  "To review" or "Seen" sorts; a second click reverses; a third goes back
  to the order by severity;
- "Show" keeps only the machines that need attention (critical, silent
  or warning), a single severity, or those that have items to review;
- "Filter" searches in the name, site, type and group;
- "Columns" hides columns; sorting and columns are kept in the browser.

## 11. Recovery codes and passkeys ("My account")

SPEC § 20.

**Recovery codes** (2FA phone lost):

- "My account" › "Recovery codes" › 2FA code › "Create 10 new codes".
  They are shown **only once**: store them in the password manager or on
  paper.
- At login, after the password: "Lost phone? Use a recovery code". A code
  works only once.
- Once logged in: "Two-factor authentication" › "Lost phone" to set up a
  new 2FA with another recovery code.
- Each use sends a message on the notification channel.
- No code left, no phone: `utilisateur-secours NOM` on the server
  (`docs/en/server-administration.md`).

**Passkeys**:

- "My account" › "Passkeys" › name + 2FA code › "Continue", then
  "Create the passkey on this device".
- At login, two ways:
  - password, then "Use a passkey" instead of the code;
  - "Log in with a passkey", without a password: the device then asks for
    its PIN code, fingerprint or face.
- To forbid passkey-only login: "Security" › untick "Allow login with a
  passkey alone".
- You must open the interface by its **domain name over HTTPS** (not by
  an IP address). nginx must pass the `Host` header (already the case
  with the configuration in § 2).
- A passkey only works under the domain where it was created: if the
  interface domain changes, you must create it again.
- The 2FA code is still asked for sensitive actions.

## 12. Shortcuts and binding the token to the machine

- **Ctrl+K** (or "Go to…" in the menu): go to a machine, a dashboard or a
  page by typing a few letters.
- **Series filter**: on a graph with 6 series or more, the "Filter
  series…" field keeps only those whose name contains the text.
- **Bind the token to the machine** (machine page › "Edit the
  machine"): the token is then refused if it is copied to another
  machine. Unbind it before reinstalling or cloning the machine, or going
  back to an older agent. If a bound machine goes silent after a
  reinstall: "Unbind", wait a minute, "Bind".


## 13. On a phone, and as an app

Install mirador on the home screen (nothing to install on the server):

- **iPhone / iPad** (Safari): Share › "Add to Home Screen".
- **Android** (Chrome): menu ⋮ › "Install app".

A long press on the icon offers Alerts, Machines and Logs (Android).

On a phone:

- bottom bar: Home, Alerts, Machines, Logs, and "More" for the whole
  menu; the magnifier at the top opens "Go to…";
- tables become cards; on a machine's page, only the first section is
  open on the first visit (what you open is remembered);
- touching a graph shows the values at that moment; the period is chosen
  with the 1 h, 6 h, 24 h… buttons; PNG and CSV exports stay on large
  screens.

Login:

- the **passkey** is offered first (one gesture);
- a link received by Telegram or e-mail opens the right page directly; if
  the session has ended, you get there after logging in.

Sessions stay short (30 min without activity by default, Settings ›
Security). There is no offline mode.

### Notifications and icon badge

1. An administrator turns on the channel in Settings › Notifications ›
   **Application** ("Also receive alerts as notifications on the
   devices, in addition to Telegram" box ticked: the devices also receive
   what Telegram receives).
2. Each person, on their phone: "My account" › **Notifications on this
   device** › Enable, then "Send a test notification".

On iPhone: only from the app installed on the home screen. Touching a
notification opens the alert. Details, firewall and troubleshooting:
`docs/en/help.md` ("Notifications: app").

## 14. Single sign-on (OpenID Connect)

Keycloak, Authentik, Entra ID, Google, Okta… replace the password.
Everything is set in **Settings › Single sign-on** (2FA code asked).

1. At the provider: create a "confidential" client (authorization code),
   with the **redirect URI** shown on the page
   (`https://YOUR-CONSOLE/login/oidc/callback`).
2. In mirador: provider address (issuer, e.g.
   `https://idp.example.com/realms/home`), client ID and secret, tick
   "Enable". The interface address is entered only once, in Settings ›
   Interface (SPEC § 452): changing it asks for the 2FA code and changes the
   return address to declare.
3. A button appears on the login page.

Accounts:
- **Account name** = `preferred_username` claim (configurable). An e-mail
  address is only accepted from the given domain; the name is the part
  before "@".
- Each account is **linked to one provider identity** at its first login;
  another identity can no longer open it. Remove the link: Users › Modify ›
  "Remove SSO link".
- **Recovered account** (`utilisateur-secours`, 2FA erased, or password
  changed with the box that also clears passkeys and codes): the link is
  removed and that identity does not come back by itself. The person logs in
  with the password, then links it again from "My account".
- **Existing account**: everyone links it from **My account › Link my
  account** (after a password login). Option: link a read-only account with
  the same name automatically. Never an admin account automatically.
- **New account** ("Create the account" option): read-only role, or admin
  if the person is in the **administrators group**.
- **Required group** (option): only its members get in.
- **2FA**: mirador's is always asked of admins (sensitive actions); for
  read-only accounts only if the option is ticked (otherwise, enable
  two-factor authentication at the provider).
- Password login stays available (fallback if the provider is down).
