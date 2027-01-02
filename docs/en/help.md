# Detailed help for the interface

Help texts in the interface fit on one line. The details are here, arranged by subject: each
“Learn more ›” link in the interface opens a section of this page.

## Interface and settings

This chapter explains how the interface behaves day to day, and what Mirador's own settings do: security, data
retention, signing key, status page.

### Left menu

Five pages are always visible: Overview, Alerts, Logs, Cybersecurity and Dashboards. The others sit in three groups you
can unfold: Infrastructure, Network and Configuration.

Some pages are tabs of another one:

- **Cybersecurity** brings together security points, blocked flows and CrowdSec.
- **Logs** also has “Explore metrics”, if you turned Explorer on in Settings › Features.
- **Dashboards** has a “Wall display” button. On a dashboard chart, the “⋯” menu offers “Open in Explorer”.

Click a group's name to open or close it; your browser remembers the choice. The group of the page you're looking at
opens by itself. When a group is closed, its badge adds up the counters of its pages. Hover over it for the details.

“Edit the menu” lets you change the order of the pages inside a group, or hide some of them. “Default” restores the
original order.

<a id="pages-a-jour"></a>
### Pages that update by themselves

You don't need to reload pages: whatever changes shows up within a few seconds. This goes for the Overview, Alerts,
Machines, Probes, Containers, Events, Tunnels, Tasks and Backups pages and the wall display, and also for
Applications, Certificates, Deadlines, Disks, Consumption, Outages and Domains.

Detail pages keep up too. During an outage, you can leave the page of the alert or incident open: its status, chart
and acknowledgement stay current. The same goes for the status, alerts and values of a machine, a probe, a container
or an application.

While you're typing, selecting text, entering a 2FA code or have a box ticked, nothing moves: the update waits.

On the Containers page, CPU and memory change every second. The “Live” button pauses the display. If you don't see it,
the machine's agent is older than version 0.52.0.

If nothing moves by itself, your proxy is probably holding responses back. The setting is often called “buffering”:
turn it off for Mirador. In the meantime, the page still reloads regularly.

<a id="securite-mode-admin"></a><a id="security-admin-mode"></a>
### Admin mode

Admin mode saves you from typing the 2FA code for every sensitive action. Once you've given a correct code, Mirador
doesn't ask again for the time you've set: 1 min to 1 h, 10 min by default. Set it to `0` to turn the mode off; the
code is then asked for on every sensitive action.

It also opens when you sign in, since you've just given your second factor. A banner at the top of the page shows when
it ends, and “Leave” ends it right away.

Some actions always ask for the code, even in admin mode:

- Anything to do with account security: passwords, 2FA, passkeys, users.
- “Close all others”, which closes your other sessions.
- Adding a known SSH address by hand.

<a id="securite-adresses"></a><a id="security-allowed-addresses"></a>
### Allowed addresses

This setting limits which addresses can open the interface. Leave it empty and every address gets in. Otherwise, enter
addresses or prefixes separated by commas, for example `192.168.1.0/24, 2001:db8::/32`.

After a change, a banner at the top of the page asks you to **confirm it within 2 minutes**. If you don't, the old
list comes back, so a typo can't lock you out.

<a id="export-configuration"></a>
### Export and import the configuration

Settings › Export / import gives a YAML file with your settings: rules, notifications, retention, security, backup, agent
configuration, machines, templates and thresholds, silences, domains and interface. Use it to keep a record, to compare,
or to bring a part over to another server.

When importing, you tick the parts to apply. Mirador then gives the result line by line. Importing the same file twice
doesn't duplicate anything.

**Templates and thresholds.** This part holds the templates applied to each machine and group, the thresholds, the
expected services and your custom templates. Those in the file replace the server's; the others stay. A machine the server
doesn't know is reported and left aside.

**Passwords and keys.** “Export without secrets” replaces them with `***`. An address to test that contains a
token is always cut before the token. When you import on the same server, it gets its token back. On another server, it
is reported: enter it in the interface. A file exported with version 0.59.0 or earlier may still contain this token in
the “config_agents” part.

**What isn't in it**: accounts, probes, dashboards, applications, IPAM, network diagram and integrations. To move to
another server, use a [backup](backup-restore.md), which includes all of it.

<a id="conservation-plafonds"></a>
### Data retention

This is where you choose how long Mirador keeps each type of data. Write a duration as `7d`, `30d`, `720h` or `1y`. It
applies to the whole fleet: you can't set a different one per group, per machine or per log type.

When a size limit is reached, a background task deletes the oldest data, in whole blocks or files.

The audit log and the alert history live in the database. They're purged once a day and have no size limit; expect a
few MiB per year.

**Database space.** Deleting rows doesn't free the disk right away. The space is given back at night, at 4 am (in the
backups' time zone), when a quarter of the database is empty. This happens once a week at most, and pages may wait a
few seconds while it runs.

**Mail.** Administrators set how long the trace of messages is kept, server by server, from 1 to 30 days. It's the
same setting as on the Mail page. Be careful when you lower it: the oldest traces are deleted within the hour and
can't be brought back. That's why Mirador asks for a confirmation and the 2FA code. The “Default values” button leaves
this setting alone.

### Mirador server disk full

Agents keep their measurements and send them again as soon as there's room. There's nothing to restart.

Signing in, however, no longer works, because Mirador has to record the 2FA code that was used and has no room to
write it. A page that's already open keeps working.

1. Free some space on the machine: old Docker images, system logs.
2. Then shorten the data retention in Settings.

<a id="cle-publique"></a><a id="updates-public-signing-key"></a>
### Public signing key

Machines use this key to check the signature of agent updates. The `mirador-release cle` command, run on your
workstation, shows the **public** key to paste here. The private key never leaves your workstation.

When you install an agent, the script fetches the public key from the server and writes it to
`/etc/mirador-agent/cles-publiques.txt`. That file belongs to root and the agent can't change it.

So changing the key in the interface **does nothing** to machines that are already installed. For those, run the
script again with `--cle-publique`. You can store two keys at most, the current one and the next one, which lets you
move from one to the other.

<a id="nouvelle-cle"></a>
### New signing key

During 2027, the current key (Ed25519) will be replaced by a double key, ECDSA P-384 and ML-DSA. Machines switch to it by
themselves, without running the script again:

1. Get the `mirador-nouvelle-cle.json` file from the version on GitHub. It is there as soon as that version is signed both
   ways, and it is not a secret. If you sign your own versions,
   [Official build or your own build](distribution.md#nouvelle-cle) explains how to create it.
2. Paste its content here, **before you update the agents**. The server checks that it is signed by the current key, and
   can't make one itself.
3. Update the agents. Each machine takes the new key together with the version.

If the agents were already up to date when you pasted the document, they stay “Pending” and take the key **with the next
version**. There is nothing to do again and no hurry: the old key still works.

Nothing changes before the first version signed both ways. Each machine then takes the new key with that version. From
then on, it requires both new signatures and refuses a version signed with the old key only.

The installation script follows the same rules: run again on a machine without automatic updates, it installs the new key.
It checks the P-384 signature; it needs OpenSSL 3.5 to check ML-DSA as well.

The page shows how many machines have the new key. The others are grouped by reason:

| Reason | What to do |
|---|---|
| Update failed | Read the reason in the list of machines, fix it, then “Retry”. |
| Another new key | Run the installation script on the machine again with `--cle-publique`. |
| No contact for more than 24 h | Turn the machine back on: the key then comes with an update. |
| Automatic updates turned off | Run the installation script on the machine again. |
| Agent too old | Nothing, if it updates by itself: it takes the key with the next version. Otherwise, run the script again. |
| Pending | Nothing: the key comes with the next version signed by it, even if the agent is already up to date. |
| Server update | Run `installer-maj-serveur.sh` on the server again, once a version signed by the new key is published. |

Windows and FreeBSD agents aren't affected: their versions aren't signed.

“Remove” stops sending the key. Machines that already have the new key keep it. To make a machine forget it, remove the key
here first, then run the script on the machine again with `--cle-publique`.

<a id="panneau-requetes"></a><a id="dashboards-panel-queries"></a>
### Panel queries

A dashboard panel takes 12 queries at most. Empty lines are ignored, and each time you save, two free lines are added.

- In a query, you can use the `$__rate_interval` variable and the dashboard's filters, for example
  `instance=~"$instance"`.
- In a legend, write a label's name between braces: `{{instance}}`, `{{device}}`…

<a id="statut"></a>
### Public status page

This page shows your users whether your applications are working, without giving them an account. You set it up in
Settings › Status page, where you choose its title and tick the applications to show.

For each application, it shows:

- Its current state: “Operational”, “Degraded” or “Down”; “Unknown state” if Mirador has had no measurement for
  15 minutes and no current alert for it.
- Its uptime over 90 days, with one bar per day.
- The incidents of the last 14 days.

It never shows machine names, IP addresses, alert messages or logs.

**Access.** The secret address `/status/<jeton>` is all it takes to read the page, even from an address that isn't on
the allowed list. If it has been passed around too much, “New address” creates another one and the old one stops
working. To turn the page off, untick “Enabled”.

**How uptime is worked out.** It comes from the history of “Application down” alerts. A degraded period counts as up,
but the day shows in orange.

<a id="domotique"></a>
### Home automation: read Mirador's status

Home Assistant, Gladys or a script can ask Mirador how many alerts are active, how many machines are offline, and
whether a probe or a backup is failing. It is read-only: nothing can be changed through this access. It is off to begin
with.

1. Open Settings › Home automation, then “Create a token and enable”. The 2FA code is required.
2. Copy the token right away: it is only shown once. Mirador keeps nothing but a fingerprint of it.
3. The page gives you examples to paste, already filled in with your address.

The answer contains numbers. To get machine and alert names as well, tick “Also give machine and alert names”: only do
so if you trust the device that reads them.

| Field | What it is |
|---|---|
| `status` | `ok`, `warning` (a warning is active) or `critical` (a critical alert is active) |
| `alerts.total` | Alerts to deal with. Acknowledged ones are kept apart, in `alerts.acknowledged` |
| `machines.online`, `machines.offline` | Machines that answer, silent machines |
| `probes.failing`, `containers.failing` | Failing probes, containers with a problem |
| `tasks.failing`, `backups.failing` | Tasks and backups with a problem |

**Who can read.** It takes the token **and** an address allowed in Settings › Security, if you set up a list there. Add
the address of your home automation box if needed.

**How often.** One read a minute is enough. Mirador keeps its answer for 10 seconds and refuses more than 60 reads a
minute from the same address.

**What refusals mean.** 404: access is off. 401: wrong token. 403: address not allowed. 429: too many reads. 503:
Mirador could not work out the numbers; it says so rather than claiming everything is fine.

**With Gladys.** In a scene, add the “Make an HTTP request” action as a GET, with the `Authorization` header. Run a test:
the fields of the answer are then offered in the following actions.

<a id="arrets"></a>
### If Mirador stops or hits an error

**A part of Mirador hits an error.** It restarts on its own and everything else keeps running. The Mirador health page
shows it for a day, and a message goes out on your channels (one per hour at most for the same part).

**Mirador stops on its own.** When it comes back, it tells you: the time, how long there was no monitoring, and the
cause. The Mirador health page keeps the latest stops, under “Mirador stops”:

- **Update**, **requested stop**: nothing to do.
- **Program error**: the name of the function is written next to it. The full details are in the `plantage-dernier.txt`
  file of the data folder; attach it to your report.
- **The machine restarted abruptly**: a power cut, or a forced restart.
- **Killed**: often a lack of memory, or a `docker kill`.

The time of an unexpected stop is accurate to within a minute.

**An agent or the collector hits an error.** Only the reading at fault stops, then it resumes. If the whole program
stops three times in 5 minutes, it waits 5 minutes before resuming. Everything is written on the machine page, Activity
tab, under “Agent errors”. An alert goes out after three unexpected stops in one hour.

## Machines

This chapter follows a machine through its life in Mirador: installing the agent, letting it in, knowing what it
collects, then reading its pages (disks, inventory, changes, deadlines).

<a id="installation-agent"></a>
### Install an agent

The Machines › Add a machine page gives you a command to paste on the machine. The script detects the processor (amd64
or arm64), downloads the agent from your own server and checks its fingerprint.

It uses the **ingestion** address, the one reserved for agents, rather than the interface address. You set it in
Settings › Interface. If an nginx protects that address, the machine has to be allowed there.

The token in the command works only once and eventually expires. It's passed through the `MIRADOR_JETON` variable, so
it doesn't show up in the process list. Keep the space at the start of the line too: it stops the command from staying
in the bash history.

| Your case | What to do |
|---|---|
| The machine doesn't have curl | Download the script with `wget -O mirador-agent-install.sh …` |
| The machine can't download from the server | Copy the binary onto it, then add `--binaire FICHIER` |
| You want automatic updates | Add `--auto-update`; the choice is kept on the machine |
| You'd rather update it yourself | Run the script again to change version |

You then set up metrics and logs for one machine, a group or the whole fleet, in Machines › Agents › Agent
configuration. Look for “Machine metrics”, “Journal logs” and “Docker logs”.

<a id="machines-en-attente"></a>
### Machines waiting for approval

A new machine can't send anything until you've approved it. Requests are at the top of the Machines page, one per row,
oldest first. Beyond 5, a “Show the other N” link brings up the rest.

Before you click “Approve”, fix the name, site, type and group right there on the row if you need to. Approving gives
the machine a token, so it's best to look at requests one at a time. If there are several and you recognise them all,
a button below the list approves them in one go. Each one then keeps the site, type and group it already has.

Two orange badges may catch your eye. They're only hints: nothing is blocked.

- **“Name to change?”**: the machine introduced itself with a name that's too common (`debian`, `ubuntu`, `localhost`,
  `raspberrypi`, `pve`, `vps-…`, `ip-…`…). An alert saying “debian is not responding” wouldn't tell you which machine
  it is, and a second `debian` would be refused.
- **“Unknown address”**: no approved machine has been seen on this network (same /24 in IPv4, same /64 in IPv6).
  That's normal with a new hosting provider. If you weren't expecting a machine, refuse it: the token may have leaked.
  The very first machine is never flagged.

<a id="machines-problems"></a>
### Machines that need attention

A machine needs attention when it's silent, has an ongoing alert, has a disk that's almost full, or failed to update
its agent. You'll find the same number in the “Needs attention” box, in the “Problems” filter and next to each site.
The reason is written on the machine; if it's an alert, click it to open it.

Two other counters don't mean something is broken:

- **“To update”**: there are security packages to install. These machines are counted separately.
- **“To review”**: the agent found something new to monitor. This is the orange number in the menu.

<a id="collecte-machine"></a><a id="machine-what-is-collected"></a>
### What is collected on a machine

You choose what the agent sends. “System” always includes CPU and memory. Virtual disks (loop, ram, dm-…), internal
interfaces (docker, veth, lo…) and system mounts don't appear in the list; you set these exclusions in Machines ›
Agents › Agent configuration, “Disks and network left out”.

“Remove” stops a metric from being sent, and with it the alerts that depend on it. The history already received stays.

The agent applies your choices the next time it asks for them, within 5 min. All it receives is a list of settings,
never a command to run. Every change is written to the audit log.

**Collection interval.** It ranges from 10 s to 1 min, 30 s by default. A longer interval would make charts and alerts
wrong, so an older setting above 1 min is brought back to 1 min. The “Silent agent” alert waits for two missed
collections, and at least 1 min, before it fires.

<a id="place-disque"></a>
### What fills the disks

When a disk is filling up, Mirador shows you the folders and files taking the space. It's in the System tab of a
machine's page; from a full disk alert, the “What fills the disk” button takes you straight there. This works on Linux
only.

The agent reads the disks once a night, between 2 and 5 am (the machine's time). If a disk suddenly takes at least
1 GB and 5% of its size, it's read again without waiting for the night, every 2 h at most. A read that stops midway
isn't tried again until the next night. The first time, allow about half an hour after the agent update. The “Since
yesterday” column fills in the next day.

You see the folders and files of at least 100 MB that make up at least 1% of the space used, down to five folder
levels. Network shares and in-memory disks aren't read.

**Privacy.** No content is read. In `/home`, the list stops one level below each person's folder and gives no file
names. Elsewhere, a file is named only if it's technical: log, archive, database, VM disk…

**Space that's used but not found.** It's often a deleted log that a program keeps open. `sudo lsof +L1` gives you its
name; the space comes back when that program restarts.

**Turning this off.** Write `MIRADOR_PLACE_DISQUE=non` in `/etc/mirador-agent/agent.conf`.

<a id="disques"></a>
### Disks

The Machines › Inventory › Disks page gathers every disk in the fleet, the most damaged first. It helps you replace
one before it fails. Keep backups all the same: a disk can die without any warning.

The values come from SMART. On a physical machine, the agent's root helper reads them with `smartmontools`. Those of
Synology NAS units arrive over SNMP.

| State | What Mirador saw | What to do |
|---|---|---|
| “To replace” | Unreadable sectors, replaced sectors rising over 28 days, or an SSD spare that's almost used up | Replace the disk |
| “To watch” | A few replaced sectors that are stable, a hot disk, or rising cable errors | Keep an eye on it; for cable errors, change the cable first |

If in doubt, run `smartctl -t long` on the machine: the test takes several hours and is harmless. `smartctl -a` then
shows the result. Mirador doesn't run these commands itself.

The “Physical” template alerts you to unreadable sectors, new uncorrected errors, or an NVMe disk whose spare drops
below 20% (you can change the threshold).

- **Sleeping disk**: Mirador doesn't wake it up to read it. The page shows its last known values for 7 days.
- **Disk behind a RAID card**: the card often hides the disks. Look at the management card's page instead (iDRAC,
  iLO…).

<a id="comparer"></a>
### Compare two machines

Use this page when two machines should be identical and one is doing worse than the other. Open Machines › Inventory ›
Compare, or click “Compare” on a machine's page. Both need an agent.

Mirador compares the system, kernel, hardware, agent, updates, services started at boot, containers and their image.
Administrators also see the ports open to the whole network and the agent settings. Usage over the last 7 days is
shown alongside, but never counted as a difference.

Two things aren't compared:

- The list of every installed package, because the agent doesn't send it.
- Settings that may hold a secret: template checks, collector, log masking.

<a id="inventaire"></a><a id="machine-inventory"></a>
### Inventory

The Machines › Inventory page lists the hardware and system of the whole fleet. You can search for a model, an OS, a
BIOS or a time server, see each machine's [clock sync](#heure), and export everything to CSV.

The agent reads this once an hour, without running any program. It finds the vendor, model, chassis type, motherboard
and BIOS in `/sys/class/dmi`, the OS in `/etc/os-release` and the CPU model in `/proc/cpuinfo`. On Windows, it all
comes from the registry. You need agent 0.19 or later, 0.40 on Windows.

The serial number isn't collected. Empty or placeholder values (“To Be Filled By O.E.M.”) are dropped. A VM shows
whatever its hypervisor reports: “QEMU”, “VMware”…

**Warranty and end of support.** They're on the machine's page, in the System tab. Mirador works out the end of
support from the OS (Debian, Ubuntu, Red Hat and derivatives, Proxmox, Windows…). If you enter a date, yours wins. The
warranty is always entered by hand. To turn it all off, go to Settings › Features.

<a id="notes-machine"></a><a id="machine-notes"></a>
### Notes on a machine

Write down what's good to know on the day something breaks: what the machine is for, where it is, who to call, where
to find the room key. Notes appear above the machine's tabs and on the page of its alerts.

Administrators write them, as free text of 4,000 characters at most. While there are none, the field is in the
Settings tab. The audit log records who changed them, not what was written.

**Don't put a password in them.** Every account that sees the machine can read its notes, and they're copied into
backups and into the configuration export.

<a id="certificats-agent"></a><a id="machine-monitored-certificates"></a>
### Certificates monitored on a machine

The agent watches the end date of certificates stored in files on the machine. It always looks in these places:

- `/etc/letsencrypt/live/*/cert.pem`
- `/etc/ssl/local/*.crt` and `/etc/ssl/local/*.pem`
- `/etc/pve/local/pveproxy-ssl.pem`
- `/etc/proxmox-backup/proxy.pem`

You can add up to 20 paths. Each one must:

- Be under `/etc`, `/opt`, `/srv`, `/var/lib` or `/usr/local`.
- End in `.pem`, `.crt`, `.cer` or `.cert`.
- Contain 3 `*` wildcards at most.
- Never point to a private key.

The root helper reads them on its next run, within 15 min. A machine can refuse the paths added from the interface:
write `MIRADOR_CERTIFICATS_DISTANTS=non` in its local file.

<a id="heure"></a>
### Clock synchronisation of machines (NTP)

Mirador checks that each machine keeps its clock in sync. Look at the “Clock (NTP)” column of the Machines › Inventory
page, which has its own filter, or at the System tab of a machine's page.

You'll see the time server in use, the service (chrony, systemd-timesyncd, ntpd or the Windows one) and the offset,
from one second up.

| State | What it means |
|---|---|
| “stopped” | The system no longer synchronises its clock |
| “off” | The clock is more than a minute away from Mirador's |
| “not read” | The agent is too old, or there's nothing to read |

If the state is known but the time server is missing, chrony or ntpd is refusing questions from the machine itself
(`cmdport 0`, or `restrict` without `127.0.0.1`).

The *HeureNonSynchronisee* alert fires when the system no longer synchronises its clock, before the time is actually
wrong: Linux reports it about 9 h after the last synchronisation. If you get it:

1. Run `timedatectl` on the machine.
2. Check the time service: chrony, systemd-timesyncd or ntpd.
3. Check that outgoing UDP port 123 is open.

On Windows, the state comes from the settings and the log of the time service, read again every hour. Containers,
FreeBSD and Linux without systemd aren't concerned; a container uses its host's clock.

<a id="failles-cve"></a><a id="updates-fixed-vulnerabilities-cve"></a>
### Vulnerabilities fixed by updates (CVE)

Mirador can tell you which vulnerabilities each pending security update fixes, and how serious they are. The list is
in the machine's Packages block, with a link to the Debian or Ubuntu page of each CVE. Only Debian and Ubuntu are
covered. Installing the update is still up to you.

It's **off by default**, because the server has to ask an outside service. To turn it on, tick “Vulnerabilities fixed
by updates (CVE)” in Settings › Features. The server then sends `api.osv.dev` the name and version of the packages to
update, along with the distribution. It never sends a machine's name or address. If you untick the box, everything
that was read is deleted.

The server must be able to reach `https://api.osv.dev` and `https://www.cisa.gov`. The first list arrives within the
hour, then each update is checked once a day. The Linux kernel often fixes hundreds of vulnerabilities, so its
severities fill in over several hours.

The severity is Ubuntu's priority, or failing that the CVSS 3 score, or failing that Debian's urgency. If nothing has
been rated yet, you'll read “severity unknown”.

**Already exploited vulnerabilities.** Start with these. They're in CISA's public list of flaws really used by
attackers. Mirador downloads that list once a day without sending anything, and the “FailleExploiteeACorriger” alert
lets you know.

<a id="changements"></a>
### Changes

The Changes block on a machine's page lists what has changed over the last 7 days:

- Packages installed or updated, which the agent reads from `/var/log/dpkg.log`.
- Reboots and kernel changes.
- The agent version.
- Containers recreated or restarted by hand.
- Settings made in Mirador for this machine.

The 5 most recent are shown, the others are folded. Identical changes on the same day are grouped (×N), and a long
detail, such as a list of packages, unfolds with a click. The block is open by default if something changed in the
last 24 h.

You'll find these changes in two other places:

- **On the charts** of the machine and of dashboards, as dotted lines. Hover over a line to read its name; it starts
  with the machine's name when the chart shows several (“web1 — Packages: …”).
- **On an alert's page**, in the “Changes before the alert” block, which covers the 24 h before it started. They're
  also dotted lines on its chart.

<a id="habitudes"></a>
### Unusual for this time of day

A backup that loads the disk every night is normal at night, but not in the afternoon. So Mirador learns what's usual
at each hour of the day for each machine's CPU, memory, network and disk, from the last 14 days. It needs about 5 days
of history to get started.

On the CPU and Memory charts of a single machine, the grey area shows what's usual at this time of day.

Two alerts, with “info” severity, make use of it:

- *Inhabituel* (unusual): the average of the last 15 minutes stays well above the usual level for 30 min. The gap has
  to be at least 20 points of CPU, 15 points of memory, 20 Mbit/s of network or 20 MB/s of disk.
- *InhabituelBas* (unusually low): network traffic stays below a quarter of its usual level. Only machines that are
  usually busy are watched.

You can change their delay and severity in Configuration › Rules, or turn them off there.

<a id="carnet"></a>
### Work log

The work log is for noting what Mirador can't see by itself: a disk replaced, a cable moved, a firewall setting. It's
on a machine's page, under Activity › Work log.

Each entry then shows as a dotted line on the machine's charts, and in “Changes before the alert” if it dates from the
24 h before. The suggested date is now; you can enter a past one, and “noted later” is added.

Administrators write and remove entries. Every account that sees the machine can read them, so don't put a password
there.

An entry holds 500 characters at most, and a machine can have 2,000 of them. They're kept until the machine is
deleted. They're part of the server backup, but not of the configuration export.

<a id="echeances"></a>
### Deadlines

The Machines › Inventory › Deadlines page gathers everything that has an end date, nearest first: certificates (seen
by HTTPS probes or read by the agent), domains, end of support, warranties, database versions and planned departures.

A row is red under 7 days or once the date has passed, orange under 30 days. For a certificate, orange only starts at
14 days, because many of them renew by themselves.

- **Warranty**: enter it on the machine's page. It leaves the list 30 days after it ends.
- **Departures**: you set them in Cybersecurity › People, and only administrators see them here.
- **“renews by itself”**: that's what you noted on the domain's page.
- **Wrong date**: correct it on its own page, by following the link in the row.

#### Contracts, licences, subscriptions

Administrators can add their own dates at the bottom of the Deadlines page, with “Add a contract, a licence, a
subscription”.

For each one, choose when to be warned: 7 to 90 days before (30 by default), or never. The alert is a warning, from
the `EcheanceProche` rule, and goes through your usual notifications. If you tick “renews by itself”, it's still sent,
so that you can cancel in time.

Once the contract is renewed, click “+ 1 year”: the date moves to the same day next year and the alert closes. If it
isn't renewed, the alert stops 7 days after the date, and the row stays red on the page.

**Don't write a password or a licence key there**: every account that sees the page can read these rows.

## Alerts and notifications

This chapter has two parts. The first helps you understand an alert and follow it up; the second covers who gets the
messages, through which channel and with what wording.

<a id="rules-page"></a>
### Rules page

Configuration › Rules sorts your alert rules into several parts.

| Part | What it contains |
|---|---|
| Needs attention | Groups with an ongoing alert, an error, or a rule that no longer gets its metrics |
| My rules | The ones you created or imported |
| General | Mirador's own rules for all machines, such as “Web attacks”. Set them in the rule |
| By type of machine | The ones from monitoring templates (Linux, Windows, Docker, NAS…), for machines that use the template. Set them in the template |
| Nothing to monitor here for now | Groups without any metric, such as UPS rules if you have none |

**"7 days" column.** It counts the alerts of the last 7 days, including the ones still ongoing. Click the number to see
them. A rule that fires often probably has a threshold set too low.

**"Metric not found".** One of your rules waits for a metric Mirador does not receive, so it will never fire. The name may
be misspelled, or the rule comes from an older monitoring tool. Fix it or delete it.

**Page of a rule.** The top of the page tells whether it is firing now, where it comes from and its latest alerts. You can
also disable it there. A rule set by a template is changed in that template.

**Change a threshold from the alert.** On the page of an ongoing alert, click “Set up”. Enter the new threshold, then
choose who it is for: the machine, its group or the whole fleet. Machines and groups that already have their own value
keep it. “Back to the original value” cancels your setting. The change applies within a minute. Thresholds for the whole
fleet are on the Templates page.

This also works for OPNsense, the Synology NAS and UniFi devices: processor, memory, disk, temperatures, packet loss…

An alert supplied by Mirador without a template (mail queue, backup too old, domain about to expire…) has the same box.
Its threshold then applies to the whole fleet. If you rewrote the rule's expression, “Set up” opens the rule.

**Size of the OPNsense state table.** The “state table almost full” alert compares with 605,600 states. Your firewall may
have another size. Run this command on OPNsense and read the “states” line:

```bash
pfctl -sm
```

If the number is different, enter it on the Templates page › OPNsense, under “State table size”.

**"Replaced by the template ZFS (2 machines)".** The template has its own rule for the same problem. On those machines only the
template's rule fires; elsewhere, the supplied rule still applies. You are therefore not alerted twice.

**New rule.** First choose what you want to monitor (CPU, memory, disk, service…), then fill in the form. "Custom" opens the
full form, with the PromQL expression.

**Changes.** This tab opens the audit log on the rules: who created, changed or disabled what, with the old and new values.
The search accepts both the displayed name and the technical name.

<a id="alert-see-the-original-logs"></a>
### Find the logs behind an alert

When an alert comes from the logs, its page has a “Logs that triggered the alert” link. It opens the Logs page with
the machine, the address (or your search) and the time already filled in. You'll find it on web attacks, SSH and
Windows logins, stolen mail passwords and your own log alerts.

For a container, the link is called “Container logs at that time”. It covers the 15 min before the alert and the hour
that follows.

If the page says “Original lines not in the Logs page”, there are two possible reasons:

- The log is read and counted on the machine without being sent. That's the case for a web server's file.
- The lines have already been deleted. You set how long they're kept in Settings › Retention.

<a id="processor-taken-by-the-hosting-provider-alert"></a>
### “Processor taken by the hosting provider” alert

This alert tells you that the hypervisor isn't leaving your machine enough processor. The lost time is called “steal”,
and your programs have nothing to do with it.

It fires when steal goes over 10 % for 5 min, and closes once it's back under 5 %. You can change these values in
Configuration › Rules. The “High CPU” and load alerts also give the share taken by the hosting provider, from 5 % up.

- **With a hosting provider**: send them the figure and the time, and ask for another physical machine. `sar -u` gives
  the value, in the `%steal` column.
- **On your own hypervisor**: it's carrying too many virtual processors.

### Log alerts

Mirador can warn you when too many lines match a search, for example “10 lines in 5 min”.

1. On the Logs page, run your search.
2. Open “Alert”, then “Alert on this search”.
3. Choose the number of lines and the duration.

Lines are counted machine by machine, as they arrive. A new alert therefore doesn't look at older ones.

The “Log alerts” page is where you pause, edit or delete them. You can have 30 at most.

### Incident follow-up

An incident's page lets you say where you stand: “I'm on it”, “Close” or “Reopen”, with a note if you need one.

Closing an incident closes its alerts about a past event: account, rights, sensitive file, system task. A problem that is
still there keeps its alert on the Alerts page. And if a new alert arrives in a closed incident, it reopens.

### Alert about a past event

An account created or a sensitive file changed is not an outage. The alert stays for a day so you can see it, then closes
by itself: the page tells you when.

If it was you, click “It's me”. The alert closes at once and your name is kept. In the list, this button is in the “⋯”
menu. If the same thing happens again, a new alert is sent.

This button exists for a changed account, administrator rights given, a sensitive file changed, a system task changed and
a new file with root rights.

After a day, the timeline turns into a list: the first events, then the last ones. The rest is further down, under
“Everything that happened”.

<a id="application"></a><a id="notifications-app-push"></a>
### Phone and browser notifications

Mirador can send alerts as notifications to your phones and browsers. The app icon then carries a badge with the
number of current alerts.

First, an administrator opens the channel in Settings › Notifications › Application:

- “Active” creates the channel. You can then pick it as the main or the backup channel.
- “Also receive alerts as notifications on the devices, in addition to Telegram” (you'll see the name of your own main
  channel) sends a copy to the devices when another channel carries the message. These copies don't count for the
  switch to the backup channel.

Then each person subscribes their own devices in “My account”, under “Notifications on this device”. It takes a 2FA
code or admin mode, and an account can have ten devices at most.

Tapping a notification shows the window already open on that alert, or opens a new one. Your other windows and the wall
display don't change.

**iPhone and iPad.** First add Mirador to the home screen (Share › Add to Home Screen), then turn notifications on
from the app. You need iOS 16.4 or newer.

**The route a message takes.** It goes through the browser's push service: Google, Apple, Mozilla or Microsoft. It's
encrypted for the device, so that service can't read it. It does know the address of your interface and the time of
each message.

The server's firewall must allow outgoing HTTPS to:

- `fcm.googleapis.com`
- `*.push.apple.com`
- `*.push.services.mozilla.com`
- `*.notify.windows.com`

**When the badge changes.** It updates with each notification and each time you open the app. If you don't get
notifications (shadow mode, or “Also receive alerts…” unticked), it only changes when you open the app.

**A device no longer receives anything.** Try “Send a test notification”. If nothing arrives, remove the device and
subscribe it again. When the push service refuses a subscription, for example because the app was uninstalled, Mirador
deletes it by itself.

**After a restore.** If the server was restored without its database, or if the secrets key has changed, the
notification key changes too. Every device then has to be subscribed again.

<a id="destinataires"></a><a id="notifications-recipients-per-site-or-group"></a>
### Recipients per site or group

You can notify a team for its own machines only: the Lyon team for the lyon site, the backup team for the backup
group. You set this up in Settings › Notifications › “Recipients per site or group”.

The main channel still receives everything, so you lose nothing if a recipient is misconfigured or unreachable.

A recipient uses a channel you've already set up, with another destination:

| Channel | What changes |
|---|---|
| Telegram | Another chat, `-100…` or `@channel`, to which the same bot has been added |
| Email | Other addresses, with the same mail server |
| ntfy | Another topic, on the same server |

The message only contains alerts for the machines of that site or group. Messages about Mirador itself, such as a
channel being down, aren't sent there.

“Test” sends the recipient a test message. In the delivery history, its messages show up as “telegram → site:lyon”. A
recipient has no backup channel and no queue: only the main channel has them. In shadow mode, it receives nothing
either.

<a id="modeles"></a><a id="notifications-message-templates"></a>
### Message templates

If you don't like the wording of the messages, rewrite it in Settings › Notifications › “Edit templates”.

There's one template per type of message: alert, resolution, reminder, escalation and site unreachable. Each applies
to all channels or to just one; a channel's own template takes precedence over the one for all channels.

The syntax is that of Go templates:

| What you write | What it does |
|---|---|
| `{{.Nb}}` | Shows a value |
| `{{range .Alertes}}…{{end}}` | Repeats the text for each alert |
| `{{if .Machine}}…{{end}}` | Shows the text only if the value exists |

Write plain text, without HTML tags. Emojis are typed as they are. The title is sent separately for ntfy, email (it's
the subject), phones, Gotify and the webhook's JSON. Elsewhere it becomes the first line, in bold on Telegram.

“Preview” shows the result on sample alerts, without saving anything. “Save and send a test” sends those same alerts
to the channel you choose.

A mistake in a template never costs you an alert. An unreadable template is refused when you save it, and if it still
fails when a message is sent, the message goes out with Mirador's own formatting.

<a id="heartbeat"></a><a id="notifications-heartbeat"></a>
### Heartbeat

The heartbeat warns you when Mirador itself stops. At each interval, the server makes a simple GET request to the
address of an outside service. If it can no longer evaluate its rules, the calls stop and that service alerts you. It
doesn't depend on any other notification channel.

If the service is on your local network (Uptime Kuma…), tick “Allow private addresses” at the top of the page. The
same box applies to every channel.

<a id="modele-listes"></a><a id="custom-templates-lists-to-test"></a>
### Custom templates: lists

A list holds what the agent has to test. You create it in the template, then fill it in for each group or machine,
with one value per line.

Each line becomes an agent test, labelled `modele="<nom>"`. If a line has several fields, separate them with “|”.

<a id="modele-regles"></a>
### Custom templates: rules

A rule raises an alert from the result of these tests. You write it in PromQL, as on the Rules page. The tests'
metrics are called `mirador_check_ok`, `mirador_check_duree_secondes`, `mirador_check_http_code`… and carry the label
`modele="…"`.

| Field | What it's for |
|---|---|
| “Replaces” | The name of an imported rule to silence on the template's machines, to avoid duplicate alerts |
| “Recovery margin” | How far back past the threshold the value must go before the alert closes, in the threshold's unit. A value hovering around the threshold then no longer makes the alert flap |
| “Pace” | How often the rule is evaluated. Empty means 1 min |

## Cybersecurity

This chapter explains how Mirador spots what's risky on your machines, shows who is attacking you and helps you
respond. It also covers the security check-up, the monthly report and connecting CrowdSec.

### Cybersecurity

The Cybersecurity page gathers everything that needs your attention on the security side, and tells you what to do about
each item. It's in the menu, for administrators only, with eight tabs: To handle, Machines, Access, People, Attacks,
Seen from the Internet, Timeline and Monthly report.

#### Handle the reported items

The “To handle” tab lists the items, most serious first. You can filter by topic or arrange them by machine. The number
shown in the menu is the count of serious items, in red on the page.

Each item shows its age, such as “for 12 d”. “For more than…” means the problem was already there when Mirador started
counting.

An item goes away by itself once the problem is fixed. It then moves to “Settled in the last 30 days”, about an hour and
a half later. A silent machine settles nothing: its items stay open.

If an item doesn't apply to you, open the “⋯” button on its line:

- “This is intended” hides the item. You can find it again under “accepted items”, at the bottom of the card.
- “This is intended everywhere” hides the same item on all machines.
- “Remind in 30 days” hides the item, then it comes back by itself. “Put back” brings it back earlier.

To handle several at once, tick them, then choose the action at the bottom of the screen.

The Machines tab shows the same information machine by machine, most exposed first. A “–” means there is nothing, or that
it isn't measured. Click the score to open [the security check-up](#traces-et-bilan).

#### See who is attacking you

The Attacks tab lists the most persistent addresses since yesterday: SSH, mail, logins to Mirador, web attacks and
packets blocked by your firewalls. Fewer than 5 wrong passwords on mail or on Mirador is probably a typo, so the address
isn't shown.

Click a number in the table to open the page of the address over the same period. For a block, it tells you which firewall
stopped it, on which port (or protocol, such as ICMP) and by which rule. Numbers can also be opened in Blocked flows,
Mail, CrowdSec and the Web traffic rankings.

Everywhere else, an internet address with a dotted underline opens too: logs, alerts, timeline, audit… Where the click
already filters, a small icon next to the address opens its page. You need an administrator account.

Machine and domain names open the same way, with any account.

Mirador keeps the ports for 7 days, for the 100 most blocked addresses of each hour. The rest is counted under “protocol
and port not recorded”.

#### Read the attack map

At the top of the Attacks tab, the map shows one circle per country, bigger when there are more addresses. Europe has its
own zoom. You can choose between two maps, since yesterday or over 7 days: the addresses that got through the firewall,
and those it stopped.

Click a country to see the networks the attacks come from and the machines they target. The table below then shows only
that country.

- **▲ 5**: there were 5 more addresses yesterday than the day before.
- **New**: nothing had come from this country in the five days before.

These two markers don't appear during the first days, because there's nothing to compare with, or on the 7-day view. Days
are counted in UTC: in France, a day runs from 1 am to 1 am in winter, and from 2 am to 2 am in summer.

On the stopped side, “Most targeted ports” counts packets, not addresses. A click opens Blocked flows on that port.

#### Block a network from the map

The blocklist must be on.

1. Click a country on the map.
2. Click “Block” next to the network. Mirador shows the addresses it has already seen from that network.
3. Tick the ones to block, then confirm. Nothing is sent without your click.

The rest of the network isn't blocked. From the next day, the “Blocked networks: what came next” block, below the map,
tells you whether that network came back:

| Result | What it means |
|---|---|
| “Nothing more” | The block worked. |
| “Not blocked” | Other addresses of the same network are trying. Block them too. |
| “Blocked, still get through” | The machine named probably doesn't read the blocklist. |

Each network is followed for 30 days. “Stop tracking” ends that, and unblocks nothing.

#### Show the attacks live

The “Live” button opens an animated map, to look at on a phone or leave on a wall display. The circles are the addresses
that got through since yesterday. A blue line is an address stopped at the firewall, an orange line one that reached a
service. Mail, CrowdSec and websites are up to one minute late.

If visitors can see the screen, turn on “Hide addresses”. Press Esc to leave. You need an administrator account, and when
the session ends, the screen asks you to reload the page.

#### Get alerted about an attack or a suspicious login

**“Attack on SSH”** (Linux and FreeBSD) fires from 100 failed logins in one hour on a machine, if that is also at least
three times the busiest hour of the week before. It stays on for 24 h, then closes. It doesn't fire during the first two
days, while Mirador learns what's usual.

**“Slow attack on SSH”** catches spread-out attacks: at least 100 different addresses in one day on a machine, with few
attempts each, and three times the busiest day of the week before. It closes at the end of the next day. Blocking the
addresses isn't enough here: switch SSH to keys only.

**“Suspicious chain of actions”** reports an abnormal SSH login followed, within the hour, by a sensitive change. A login
is abnormal if the address is new or malicious, if it succeeds after many attempts, or if the hour is unusual for that
account on that machine. Mirador waits for 10 days of logins before it judges the hour. If it was you, click “It's me” on
the alert.

On Windows, Mirador follows failed logins, locked or created accounts, remote desktop and the clearing of the log. Run
the agent's install command again once: it gives the agent the right to read the security log.

#### Spot web attacks and malicious addresses

For **web attacks**, turn on “Web traffic” (Settings › Features) and use an up-to-date agent. Only the requested path is
sent to Mirador, never the parameters. The alert page shows the requested pages and the site's answer. “To check” means
that a page did answer.

**Blocked address.** As soon as an address is blocked, by the blocklist or by CrowdSec, its “Web attacks” and “Failed
Windows logins” alerts close. Mirador no longer counts what it did before.

If it still gets in 20 min later, another alert is sent: “Blocked address still getting through”. Then check:

- whether the machine reads the blocklist (Blocked flows › Blocklist), or whether CrowdSec has a “bouncer” there;
- whether the site is behind Cloudflare or a tunnel. The firewall does not see the real address: block it there.

**Known malicious addresses** are turned on in Settings › Features. The server then downloads public lists once a day. It
sends no address. Allow it to reach:

- `www.spamhaus.org`
- `feodotracker.abuse.ch`
- `lists.blocklist.de`
- `cinsscore.com`
- `rules.emergingthreats.net`

To also be warned when one of your machines connects to a malicious address, you need a firewall that logs outgoing
traffic (Blocked flows page).

#### Investigate an address or a machine

The **page of an address** gives its country, its hosting provider, its blocks, its SSH logins and its failed requests
over 7 days. The “Block” button is there too.

The **timeline** lists, in order, everything that happened on a machine or for an address over 30 days. You can also open
it from a security alert, the page of a machine or the page of an address.

**Failed logins to Mirador** are listed by address, over 7 days. The name that was typed isn't kept.

#### Watch accounts and SSH keys

In the Access tab, a table shows which **SSH key** opens which machines. Give each key a name so you recognise it.
“To replace before the end of 2027”: Ed25519 or 256-bit ECDSA key, which
[NIST](https://csrc.nist.gov/projects/crypto-transitions) asks everyone to stop using after that date. For a new key:
`ssh-keygen -t ecdsa -b 384`. The agent and its root helper must be up to date. Mirador also reads the files set by `AuthorizedKeysFile`. If other keys may
open a machine (program, SSH certificates, `Match`), it's listed below the table.

If the keys of a machine aren't watched, the root service isn't allowed to read the home directories. Run the agent's
install command again on that machine.

Mirador also reports:

- **Changes to accounts and privileges.** They're read from the logs of the machine (`useradd`, `usermod`, `passwd`,
  `sudo`), so its journal must be sent to Mirador.
- **Passwordless sudo rules** (`NOPASSWD`). Only the account name is sent.
- **Forgotten accounts**: administrators who haven't logged in for 90 days, Mirador accounts, and mailboxes still open
  (mailcow only, because Stalwart doesn't give the date).
- **Mirador accounts without 2FA**, after a week. Until 2FA is set up, someone who has stolen the password can set it up
  instead of the person.

To lock a forgotten account: `sudo usermod -L -e 1 ACCOUNT`. To open it again: `sudo usermod -U -e "" ACCOUNT`.

#### Prepare and follow a departure

In the People tab, attach to each person their accounts, keys, mailboxes and Mirador account. The day they leave, click
“Record their departure”. Mirador shows everything that's still open, with the command to close it, and keeps a serious
item until it's done. It closes nothing itself.

If you know the date in advance, enter the last day next to “Record their departure”. An item and a message arrive seven
days before, then a message the day after the departure, with what's still open. Before that date, nothing is reported as
needing to be closed.

If the machine is silent or the helper is stopped, the access stays “open”, marked “not rechecked”. Mailboxes are read
again every hour. A mailbox counts as closed if it's disabled, deleted, or not allowed to log in (mailcow).

On the person's page, “Their mail” shows the copies sent outside by a filter rule (mailcow), and the other addresses
delivered to their mailbox, to give to someone else.

#### Watch mail forwards

With mailcow, each mailbox that sends copies outside gives an item. It stays until you choose “This is intended”, or until
30 days after the last copy. Mirador also reports the aliases that deliver to another provider, marked “outside” in Mail ›
Mailboxes.

#### Check machines, software and containers

- **Backups**: machines with no backup, a late one, or a single copy. It's the same data as the Backups page.
- **Windows**: antivirus off or out of date, disk not encrypted.
- **Tasks and services**: additions to cron, systemd services placed in `/etc`, `rc.local` and `ld.so.preload`.
  Installing software sometimes adds one, so the alert is for information.
- **Sensitive files**: accounts, authorized SSH keys, `sudoers`, SSH, PAM and
  [the folders you choose](#traces-et-bilan). They're read every 15 minutes. Only a fingerprint is sent, never the
  content. To leave these files out on a machine, write `MIRADOR_SECURITE=non` in `/etc/mirador-agent/agent.conf`.
- **Passwords in the logs**: which program writes them, and of what kind. The agent masks the secret and only counts, so
  Mirador never knows it. The item goes away two days after the last line.
- **mailcow not up to date**: for information at first, to handle once it's two months behind. Stalwart doesn't give its
  version.
- **Containers with too many rights**: privileged mode, Docker socket, writable host directory. You need an up-to-date
  agent. If the container really needs them, choose “This is intended”.
- **Container ports**: Docker opens them without going through ufw or firewalld. To keep a port local, write
  `127.0.0.1:5432:5432`.
- **Docker images**: turn this on in Settings › Features, “Newer Docker images” (off by default). Once a day, Mirador asks
  the registry whether the tag has newer content. It doesn't compare images from a private registry, images you build
  yourself, or images pinned with `@sha256`.

#### See what is open from the Internet

In the Seen from the Internet tab, enter your public addresses. The server tries their ports once a day, over TCP. Don't
block the address of the Mirador server on these firewalls, or the result will be wrong. “No answer” often means that
everything is closed. A second try confirms it an hour later.

The same addresses are looked up once a day in six email **blacklists**. If a list doesn't answer, the server's DNS is
public or shared: it needs a local one.

For your websites, Mirador also reports:

- **Outdated HTTPS**: the sites followed by your probes that still accept TLS 1.0 or 1.1, tested once a day.
- **Refused by Chrome from March 15, 2027**: sites whose [authority has a P-256 key](#autorite-p256).
- **Missing HSTS**: add `Strict-Transport-Security: max-age=31536000` once the whole site uses HTTPS.

Protection against forged emails (SPF, DKIM, DMARC) is on the [Domains](#domains) page.

#### Read the security report

The Monthly report tab counts the items fixed, the new ones, those open for more than 30 days, and the figures of the
month. The small figures are the month before or, for the current month, the same days of the month before. The “Print”
button can also make a PDF. A finished month no longer changes, and reports are kept for two years.

“Where attacks come from” gives the top five countries and networks. An address counts once a day there. The comparison
with the month before appears when both months were counted from the 1st.

A message goes out on the 1st of the month with the figures and the link. You set it in Settings › Notifications, under
“Weekly summary”, and it's on by default. Click “Send now” to see it straight away.

<a id="traces-et-bilan"></a>
### Cybersecurity: check-up, signs of a break-in, watched files

On each Linux machine, Mirador checks the security settings, looks for signs of a break-in and watches the important
files. The agent and its root helper must be up to date. Readings happen every 15 minutes, and Mirador changes nothing on
the machine.

#### Read the security check-up

Open Cybersecurity › Machines, then click the score. Each machine gets a score out of 100, based on up to 38 checks: SSH,
accounts, updates, firewall, file permissions, Docker, shares, kernel. A check that makes no sense on the machine (no
Samba, LXC container…) doesn't count.

As long as a **serious** item remains, the score doesn't go above 59.

“This is intended” takes a check out of the score, and “Intended everywhere” takes it out for all machines. To bring it
back, go to “To handle”, then “accepted items”.

The score tells you which machine to start with. Even at 100, a machine can be broken into.

#### Recognise signs of a break-in

These signs appear in “To handle”, with an alert:

- A program started from `/tmp`, `/var/tmp` or `/dev/shm`, or that only exists in memory.
- A running program whose file was deleted. It's often just an update: restart the service.
- Another account with root rights, or a library forced into every program (`/etc/ld.so.preload`).
- A new file that gives root rights (SUID). `/home`, `/opt`, `/srv` and similar directories are only read again every 6
  hours. With more than 300,000 files, or a disk that's too slow, the search isn't done, and “To handle” says so.

This search has its limits. A program that only lives a few seconds between two readings isn't seen, and an intruder who
is already root can lie to the agent.

**If it wasn't you**, don't power the machine off right away:

1. Cut its network.
2. Note what's running, with `ps auxf` and `ss -tnp`.
3. Start again from a clean backup.
4. Change the passwords and the keys.

#### Choose the watched files

Mirador follows by default the accounts (`/etc/passwd`, `group`, `shadow`), sudo, SSH, PAM, cron, services and session
startup files. You get an alert when a file is added, changed or deleted. Above 10 files at once in a folder, a single
alert gives the count.

To follow others, open the page of the machine › Settings › Monitoring. You can choose 20 files or folders, under `/etc`,
`/opt`, `/srv`, `/usr/local`, `/var/lib` or `/var/www`. The limit is 200 files per folder and 400 per machine. A bigger
folder is left out, and the page of the machine says so.

Network shares aren't read. A link isn't followed, but Mirador tells you if one is added or now points elsewhere.

The content never leaves the machine, only a fingerprint and the name of the file. To make a machine refuse the choices
made in the interface, write `MIRADOR_FICHIERS_DISTANTS=non` in `/etc/mirador-agent/agent.conf`.

#### Understand “Looks like”

Alerts, notifications and the timeline tell you which stage of an attack an event looks like: way in, settling in,
password theft… The number is the one from the public MITRE ATT&CK® classification. It proves nothing: an SSH key you
added yourself looks like it too.

<a id="rapport-du-mois"></a>
### Monthly report

This report sums up the month of the whole fleet on one page, to read, print or keep as a PDF. Open Alerts › History ›
**Monthly report**.

It covers uptime, outages, alerts, failed tasks and backups, disks, updates, the Internet connection and the deadlines of
the following 3 months. Every account can read it, which is why people's departures aren't in it.

The current month is calculated when you open the page. A finished month is written once, on the 1st of the next month,
and never changes. Mirador keeps 24 months. The very first report covers the month before the installation, if its
measurements are still there.

Mirador sends no message for this report.

<a id="crowdsec"></a>
### CrowdSec

If you use CrowdSec, Mirador shows its alerts and bans, and lets you ban or unban an address. The page replaces CrowdSec
Web UI: overview, bans, alert details, allowlists and CSV exports. Once connected, it's in Cybersecurity ›
CrowdSec, for administrators.

The data is read again every 15 s while the page is open, and every minute the rest of the time. You'll also find
CrowdSec on the page of an IP address, in Cybersecurity (Attacks and Timeline), in Blocked flows and on the “mirador
health” page.

#### Connect CrowdSec

On the CrowdSec server, create an account for Mirador with a long password of your own:

```bash
cscli machines add mirador --password 'YOUR-PASSWORD' -f /dev/null
```

Keep `-f /dev/null`: without it, the command overwrites the credentials of the local CrowdSec. If CrowdSec runs in a
container, put `docker exec crowdsec` in front of the same command. A bouncer key isn't enough, because it can't read
alerts.

Then open Integrations › CrowdSec and enter the address of CrowdSec's local API (usually port 8080):

- **Same machine, with Docker**: put both containers on the same Docker network, enter `http://crowdsec:8080` and tick
  “Private network”.
- **Another machine**: go through the local network or a VPN and tick the same box, or use https.

Don't open this API to the Internet.

To follow more, go to the page's Settings tab › “Follow another CrowdSec”. You can connect up to ten, and choose “All” or
a single one at the top of the page. If one goes down, the others carry on.

#### Ban and unban an address

You can ban an address, a /24 or a /64, in every CrowdSec or in a single one. Choose a duration from the list, or
“other…” to write your own, from one minute to one year: `12h`, `3d`, `2 weeks`. The 2FA code is required. You can also do
it from the page of an IP address.

“Require a captcha” replaces the ban, if your bouncer can show one.

Mirador refuses to ban your machines, your own address, the “never blocked” addresses and those on the CrowdSec
allowlists.

To unban, tick one or more addresses. If one starts again, CrowdSec bans it again. To avoid that, add it to an allowlist.

#### Search alerts and bans

| What you type | What Mirador looks for |
|---|---|
| `ssh lyon` | Both words |
| `country:FR` | A country |
| `scenario=crowdsecurity/ssh-bf` | Exactly this value |
| `-machine:mail` or `NOT mail` | Everything except what matches |
| `country:(FR OR DE)` | Either value |
| `ip:203.0.113.0/24` | The addresses of a network |
| `date>=2026-12-24` | From this date |
| `events>50` | More than 50 events |

The list of fields is under “How to search”.

The “★ Searches” button keeps your searches, 30 at most. Each user has their own. If you reuse a name, the new search
replaces the old one.

#### Delete alerts

Tick the alerts in “One by one”, or use the button on the page of the alert. They're deleted in CrowdSec too, with no way
back. Mirador refuses while the address is banned.

CrowdSec only accepts deletions from its trusted addresses. Add the one of the Mirador server to its `config.yaml`, then
restart CrowdSec:

```yaml
api:
  server:
    trusted_ips:
      - 127.0.0.1
      - ::1
      - MIRADOR-SERVER-ADDRESS
```

#### Check that CrowdSec reads your logs

The Metrics tab shows what CrowdSec reads, understands and sends:

- “nothing understood”: this log is read for nothing, a collection is probably missing.
- “nothing read any more”: the file was moved, or the service is stopped.

CrowdSec only shows these metrics to its own machine. To open them to the private network, and never to the Internet,
edit `config.yaml`:

```yaml
prometheus:
  enabled: true
  level: full
  listen_addr: PRIVATE-ADDRESS-OF-THIS-MACHINE
  listen_port: 6060
```

Then, in the page's Settings tab, enter one address per line (`http://10.0.0.5:6060/metrics`). You need one for each
machine that reads logs, 20 at most in total.

#### Allowlists and community lists

Mirador shows the allowlists but can't change them. To add an address, run this on the CrowdSec server:
`cscli allowlists add NAME ADDRESS`.

The community lists aren't shown. They do block, but they hold tens of thousands of addresses.

#### Alerts about CrowdSec

| Alert | When it fires |
|---|---|
| *CrowdsecIllisible* | CrowdSec hasn't answered for 15 min. |
| *CrowdsecSansAlerte* | Nothing for a day, although there are usually at least ten alerts. |
| *CrowdsecPic* | More than 30 alerts in one hour, and five times the average. |

#### History and turning it off

Mirador keeps the alerts for 90 days, and their details for 30 days, in `crowdsec.db`. This file isn't in the backups:
after a restore, Mirador reads again what CrowdSec still has.

To stop following CrowdSec, click “Turn off” in the page's Settings tab (Integrations › CrowdSec › “Set up”). Mirador
then reads nothing, sends no alerts, and the tab disappears. The connection and the history are kept, and CrowdSec itself
keeps running. To turn it back on, click “Turn on” in Integrations.

#### Remove CrowdSec Web UI

Once the Mirador page suits you, stop the CrowdSec Web UI container, then delete its account. Its name is in
`cscli machines list`:

```bash
cscli machines delete ACCOUNT-NAME
```

## Mail and domains

This chapter explains how to follow your mailcow and Stalwart mail servers, find an email, spot a hacked mailbox and
watch your domain names.

<a id="mailcow"></a>
<a id="messagerie"></a>
### Mail (mailcow, Stalwart)

The Mail page shows what happens to each email, who is trying to guess your mailbox passwords, and whether other servers
are likely to refuse your emails. Mirador can follow up to five servers. To begin with, it only reads.

#### Connect a server

**mailcow.** In mailcow, open System › Configuration › Access › API, “Read-Only Access” block.

1. Enter the public IP address of the Mirador server in the allowed IPs.
2. Activate the access.
3. Copy the key into Mirador.

**Stalwart.** The settings page gives you two commands to copy: one for the key, the other to receive its events. Your web
server must let `/hook/` through from Stalwart. Stalwart keeps no history, so messages only show up from then on.

**Another server.** Go to Mail › Settings › “Add another server”. You then choose the server at the top of the page.

If the key is refused, check that you copied all of it and that the Mirador server's address is allowed, in IPv4 and IPv6
if the server has both.

#### Find a message

The list updates by itself every 15 seconds. While the page is open, a mailcow email shows up within 30 seconds. The rest
of the time, Mirador reads once a minute.

Click a message to open its four tabs:

| Tab | What it shows |
|---|---|
| Summary | What happened, in order |
| Logs | The log lines of the message |
| Antispam | Each rule, what it counted and why |
| Security | SPF, DKIM, DMARC, country, blacklists, failed attempts from this address |

“Internal” means a message from one of your mailboxes to another. If a filter rule of the mailbox stepped in, the page of
the message says “forwarded to”, “discarded”, “refused” or “out-of-office reply”. Mirador reads this from the Dovecot
logs, kept for 7 days.

“Outcome unknown” means the message went through the antispam, then nothing for an hour. It's usually an email older than
the first read: mailcow no longer had its log lines.

With mailcow, duplicate messages or messages without a subject have no Message-ID. In mailcow, write
`always_add_missing_headers = yes` in `data/conf/postfix/extra.cf`, then restart Postfix.

“Export (CSV)” gives you the messages that match the chosen filters, 10,000 at most (“;” separator).

#### Read the charts

Over 24 hours, 7 or 30 days, the charts show messages, junk and rejected messages, rejected passwords, delivery time, the
queue, the fullest mailboxes and your main correspondents. Messages rejected before the spam analysis aren't included.
Under “Rejected passwords” you'll find the five most persistent addresses, with a “Block” button.

A flag appears in front of each address if “Address countries (GeoIP)” is on (Settings › Features).

#### See who is trying to get in

The Protection tab lists the rejected passwords and the ten most targeted mailboxes over 7 days, with the number of IP
addresses trying. A single address is often a device still using the old password. “Does not exist” means there's neither
a mailbox nor an alias with that name (mailcow): a stranger is guessing names.

#### Block addresses

In the Protection tab, tick the rows, then choose where to block.

| | “Block in mailcow” | “Block in mirador” |
|---|---|---|
| Who blocks | This mail server only (mailcow or Stalwart) | All your firewalls and VPSes that read the blocklist |
| How long | No end date | 7 days, then 30 and 90 if the address comes back |
| What you need | Actions turned on, with a write key | The blocklist turned on (Blocked flows › Blocklist) |
| To unblock | Protection tab | Blocked flows › Blocklist |

Your own addresses have no box: they're marked “yours”. If one of the chosen addresses is yours all the same, nothing is
blocked.

“A user's network” means that a mailbox has already been opened from this network (/24, or /64 in IPv6). Mirador then
refuses to block the address everywhere. To learn these networks, it needs a week of sign-ins before the first block. It
can still miss a user it has never seen, someone travelling for example: look at the hosting provider and the targeted
mailboxes before you block.

#### Deal with a hacked mailbox

Mirador reports a **password possibly stolen** when several failed attempts are followed by a successful sign-in from a
network it has never seen. Ask the person if it was them. If not, change their password and check their forwarding rules.

A forward the person doesn't know about is another sign. For mailcow, the Protection tab lists each filter rule that sends
the emails of a mailbox outside. During the first week, Mirador learns without alerting. After that, it warns you about
each address it has never seen. A redirection made by a mailcow alias isn't a filter rule and doesn't appear here.

“Cut off sending” (mailcow) only blocks the main password of the mailbox. Also remove its app passwords in mailcow,
because they have their own rights.

Under each mailcow mailbox, a green dot in front of IMAP, POP3, SMTP or Sieve means access is open. A name struck through
is closed for the main password. “TLS required” means that an exchange without encryption is refused.

#### Act from Mirador

Actions are off by default. Turn them on in Mail › Settings › Actions, with a write key, if you want to release a
message, retry the queue, block an address in the mail server or cut off sending for a mailbox.

The mailcow write key gives nearly all rights, so only add it if you need it. Mirador asks for a 2FA code for each action
and records everything in the audit log.

In the quarantine, you can search, pick a domain and sort by score. “Select all” only takes the rows shown.

#### Receive the DMARC and TLS reports

Google, Microsoft and others can tell you every day who sends emails with your domain name.

1. Create a mailbox used only for these reports.
2. Write its address in the DNS of each domain (`rua=mailto:…`).
3. In Reports, open “Read a mailbox” and connect it. Mirador opens it read-only.

Once the mailbox is set up, “To do” gives, for each domain, the missing DNS record, with your address. If the mailbox is on
another domain, that domain's DNS also needs a permission record (`DOMAIN._report._dmarc.…`), otherwise nothing arrives.
Allow one to two days before the first report. You can also upload the files by hand.

In the settings of this mailbox, you choose how often it's read (from 15 min to 24 h), the number of messages per read,
whether to read at start, and what to do next: nothing, mark as read, or delete. Deleting is permanent, asks for the 2FA
code and only touches messages whose reports are all in Mirador.

“Stop counting” is for a known mailing list or forward that you can't fix. The address is still shown separately, but that
doesn't allow it: with “quarantine” or “reject”, its failing messages are still set aside or refused.

#### Check that others accept your emails

In the Status tab, the “Seen from the Internet” block checks the reverse name of your addresses, and the certificate served
by ports 25, 465, 587 and 993. Mirador reads this once a day. To read it right away, click “Read again now” on the Domains
page.

- **Missing reverse name (PTR)**: set it at the hosting provider of the address, because it isn't in your DNS. Without it,
  Gmail and others refuse your emails, over IPv6 too.
- **Old certificate still served although it was renewed**: restart Postfix and Dovecot.
- **“No answer” on port 25**: this port is often closed for outgoing traffic at Mirador's hosting provider. It isn't a
  failure, and there's no alert.

“Addresses that send your emails” lists the ones of yours that DMARC reports have seen. Their reverse name is checked too.
You need to receive DMARC reports for this.

“Automatic setup of mail apps” checks `autoconfig` and `autodiscover` for each domain, and gives you the DNS record to
copy. It's optional. The server certificate must also contain these names.

#### Mail alerts

“Attack on the mail server” fires from 50 rejected passwords in one hour, if that is also at least three times the usual.
You get one a day at most.

Mirador also warns you about:

- Unusual sending, a stolen password, a new forward to the outside.
- Emails waiting, a full mailbox, a silent server.
- A DNS change, emails failing DMARC, a missing reverse name, a certificate about to expire.

#### What Mirador keeps from your emails

Mirador never keeps the content. It keeps the addresses, the subject (mailcow, optional), the size, the score and the
replies for 7 days, or up to 30 if you set it that way. The log lines and the antispam detail are kept for 7 days.

### Domains

The Domains page warns you before a name expires, when its DNS changes or when it may be getting stolen. It also checks the
protection against forged emails. Open the menu › Network › Domains.

#### Read the page

Below the figures at the top, “To do” groups the items by domain, most serious first. “What to do” gives the record to
write in the DNS when Mirador knows it. Check it before you copy it. To hide an item, open “⋯” then “This is intended”: it
goes away here and in Cybersecurity. To bring it back, go to Cybersecurity, “accepted items”.

Next come the domains ending in the next 12 months (“↻”: renews by itself), then one line per name, with the expiry,
registrar, certificate, DNS servers and email.

Click a name to open its page. It shows the registry, the websites and subdomains (which address and which machine),
forged email, encryption, allowed authorities, certificates, changes and your notes. “Edit” lets you note the price, the
renewal and who looks after it.

Domains are read every day. “Read again now” doesn't wait for the next day. For registries and certificates, at least ten
minutes must pass between two readings.

#### Where the names come from

Mirador finds the names in your probes and your mail servers. Add the others to the list at the bottom of the page. To take
the list and the notes to another server, use Settings › Export / import, “Domains” part.

#### Follow the expiry date

Mirador alerts you 30 days, then 7 days before a domain ends. Some extensions (`.eu`, `.de`, `.io`, `.be`…) don't give the
date. Write it in the domain's notes, field “Expires on”, to get the same alerts, and change it after each renewal.

#### Respond if a domain may have been stolen

These two alerts are critical:

- **Domain possibly transferred**: the registrar changed, the lock was removed, a transfer is in progress or the domain is
  suspended. For country extensions (`.fr`…), Mirador can't read the lock.
- **DNS servers changed**: someone may have taken control of the domain.

If it wasn't you, sign in to the registrar, then:

1. Refuse the transfer, if there is one.
2. Change the password and turn on two-factor authentication.
3. Put the right DNS servers and the lock back.

#### Check where your websites point

**Address of a website changed** (warning): a website points to an address that belongs to none of your machines. If it's a
new hosting provider or a CDN, choose “This is intended” in Cybersecurity. If the address is yours, add it in
Cybersecurity › Seen from the Internet.

**Subdomain pointing to a name that is gone**: remove the alias (CNAME) from the DNS, because someone else could take over
that name.

#### Watch the certificates

“Certificates to check” is turned on in Settings › Features (off by default). Mirador then reads the public logs through
`api.certspotter.com`, which receives your domain names. It warns you if an authority it has never seen issues a
certificate for one of them. It doesn't report a certificate from your usual authority for a name it already knows.

“Cert Spotter is down” means that this service isn't answering; your certificates have nothing to do with it. Mirador keeps
the last results and tries again on its own, first after 30 minutes. The message turns orange after two days.

The **CAA** DNS record says which authorities may issue a certificate. Without it, any of them can. Mirador suggests the
line to add from your current certificate. If you use several authorities, subdomains included, list them all: a forgotten
authority will no longer be able to renew.

#### Fix “no answer from DNS” for DNSSEC

The server's DNS most likely refuses the question, which is what `systemd-resolved` does as set up on Ubuntu. Mirador then
tries the registry of the extension, if outgoing port 53 is open. If it's filtered, give Mirador your hosting provider's
DNS servers. The addresses below are examples.

1. Check that a container can reach these DNS servers:
   `docker run --rm --network NETWORK alpine nslookup example.org 192.0.2.1`.
2. In Mirador's `docker-compose.yml`, under `mirador-server:`, add `dns: [192.0.2.1, 192.0.2.2]`.
3. Run `docker compose up -d mirador-server`.

## VMs, containers and databases

This chapter explains how Mirador finds your virtual machines, containers and databases, and what each one needs from you.
It also helps you spot what is badly sized or kept for no reason.

<a id="taille-des-vm"></a>
### VM sizing

This page compares what you gave each VM or container with what it really used: its busiest half hour over the last 30
days. Open it from Machines › Inventory › **VM sizing**. Mirador changes nothing, it only makes suggestions.

It covers Proxmox (with the agent and its root helper on each node), ESXi, Hyper-V and libvirt hosts.

A VM's memory is read by the agent installed inside it. Without an agent it isn't judged: the host also counts the cache,
so the figure would be too high.

“Too early” means there aren't yet 7 days of measurements at the current size. The count starts again after every change of
size. Before you decide anything, it's better to wait 30 days.

For Proxmox only, the page gives you commands to copy. A VM takes its new size after a full stop and a start. Before you
shrink one, think of rare jobs such as year-end closing or a big update.

The result is kept for one hour, so a very recent measurement may not be in it yet.

<a id="cluster-proxmox"></a>
### Proxmox cluster

A node's page has a “Proxmox cluster” block with the nodes online, the quorum and the replications.

The agent's root helper reads the Proxmox files every 5 minutes, without running any command. If the block is missing,
update the helper: it needs format 14 or later.

Mirador alerts you in three cases:

| Problem | After |
|---|---|
| The quorum is lost (critical) | 2 min |
| A node has left the cluster | 10 min |
| A replication failed | 2 attempts in a row |

In a two-node cluster, one stopped node is enough to lose the quorum. A “QDevice” on a third machine avoids that.

<a id="hyperviseurs-linux"></a><a id="linux-agent-libvirtkvm-incus-lxd-nspawn-podman"></a>
### Libvirt/KVM, Incus, LXD, nspawn and Podman

The Linux agent finds the VMs and containers of these hypervisors on its own. There is nothing to set up and no permission
to grant. They appear in **Network map › Hosting**, like the Proxmox ones.

The information comes from two places:

- The agent reads the running guests from the kernel cgroups every minute: CPU, memory used and limits.
- The root helper reads the full list every 15 minutes: stopped VMs, vCPUs, planned memory, operating system, snapshots.

The helper only reads, and its source depends on the hypervisor:

- **Libvirt/KVM**: the XML files of the VMs (`/etc/libvirt/qemu`) and of their snapshots. It doesn't connect to libvirtd.
- **Incus and LXD**: the local API, through its Unix socket and with GET only, for all projects.
- **Nspawn**: the machines stored in `/var/lib/machines`.

Without the root helper, you only see running guests, without their snapshots. With plain LXC (no Incus or LXD), running
containers appear under the name “LXC”.

Podman is read through the same read-only relay as Docker, because its API is compatible. The map then says “Podman”. The
install script mounts the Docker socket, which the `podman-docker` package provides. You can also give the address of a
relay with `--docker-proxy`, although this hasn't been tried on a real Podman yet.

A libvirt or Incus snapshot older than 7 days triggers the *InstantaneAncien* alert.

Mirador doesn't read bhyve and jails (FreeBSD), libvirt VMs in session mode (non root) or libvirt LXC yet.

If a VM or container is missing, run these commands on the host to see what the agent and its helper can see:

```sh
ls /sys/fs/cgroup/machine.slice /sys/fs/cgroup | grep -E 'machine-|nspawn|lxc.payload'
sudo ls /etc/libvirt/qemu /var/lib/libvirt/qemu/snapshot
sudo head -c 2000 /run/mirador-agent/root.json
```

For your dashboards and rules, the series are `mirador_invite_*` (platforms `libvirt`, `incus`, `lxd`, `lxc` and `nspawn`)
and `mirador_conteneurs_moteur_info{moteur,version}`.

<a id="hyperv"></a><a id="windows-agent-hyper-v-virtual-machines"></a>
### Hyper-V virtual machines

On a Windows host with the Hyper-V role, the agent reads the VMs from WMI and shows them in **Network map › Hosting**. For
each one you get its state, its processors and how busy they are, its startup memory, the guest operating system, the
integration services (heartbeat) and the **checkpoints**, with their number and the date of the oldest. The memory each VM
actually uses isn't read yet.

#### Let the agent read the VMs

Windows only lets administrators and the local **“Hyper-V Administrators”** group read the VMs. The agent runs without
rights, under the `NT SERVICE\mirador-agent` account: by default it sees Hyper-V but none of the VMs. The host's panel then
says “VMs not read: rights to grant to the agent account”.

> **Before you add the agent to this group**
>
> Hyper-V has no “read-only” right. This group can also start, stop, change or delete VMs. The agent never calls these
> actions, but a compromised agent could. Only do this if you really want to see this host's VMs.

On the host, in an administrator PowerShell:

```powershell
# « Hyper-V Administrators » group (S-1-5-32-578, same in every language)
Add-LocalGroupMember -SID S-1-5-32-578 -Member "NT SERVICE\mirador-agent"
Restart-Service mirador-agent
```

To undo it:

```powershell
Remove-LocalGroupMember -SID S-1-5-32-578 -Member "NT SERVICE\mirador-agent"
Restart-Service mirador-agent
```

#### Readings, alert and series

The agent reads Hyper-V once a minute, with 7 WMI queries.

A checkpoint older than 7 days triggers the *InstantaneAncien* alert. This includes the “recovery” checkpoints that backup
software sometimes leaves behind.

The series are `mirador_hyperv_vms`, `mirador_hyperv_releve_erreur{motif}` (`droits` for rights, or `wmi`) and
`mirador_invite_*` (platform `hyperv`).

<a id="vsphere"></a><a id="collector-vmware-hosts-esxi-vcenter"></a>
### VMware hosts (ESXi, vCenter)

A collector can read your ESXi hosts and vCenters through the vSphere API (SOAP, the only one on a standalone ESXi). It
only reads and never acts on the VMs. They appear in **Network map › Hosting**, except templates, which are left out.

You get:

- For each VM: powered on or not, processors and how busy they are, memory, operating system, VMware Tools state, number of
  **snapshots** and date of the oldest.
- For the host: processor and memory used.
- For the datastores: size, free space, mounted or not.

#### Add a host

1. Attach the host to the collector first: it must be listed in the collector's “Devices collected” block.
2. Create a read account. On an ESXi (Host › Actions › Permissions), create a local user and give it the **“Read-only”**
   role at the root. On a vCenter, give that role at the vCenter level and tick “Propagate to children”.
3. Open the collector's page, Collection tab, **VMware hosts** block, then “+ Read a VMware host”.
4. Enter the address, as `192.168.1.30` or `https://192.168.1.30:443`, then the account.
5. Once the host has been read, click “Trust this certificate”. Any other certificate is refused from then on.

An ESXi certificate is often self-signed. Until you trust it, or enter its fingerprint yourself, it isn't checked.

#### Good to know

- The password is encrypted on the server and never shown again. If you change the address or the user, you have to type it
  again.
- The host is read every 2 minutes. You can set this from 1 to 15 minutes, with 20 hosts at most.
- The session stays open between two readings, so the host's logs don't fill up with logins. It is closed when the
  collector stops.
- A collector with `MIRADOR_SONDES=non` reads no host.

A snapshot older than 7 days triggers the *InstantaneAncien* alert (warning), because it keeps growing and slows the VM
down.

The series have the job `vsphere`: `up`, `mirador_vsphere_info`, `mirador_vsphere_hote_cpu_ratio`,
`mirador_vsphere_hote_memoire_octets`, `mirador_vsphere_banque_octets`, `mirador_vsphere_banque_libre_octets`,
`mirador_vsphere_banque_accessible`, `mirador_vsphere_certificat_info` and `mirador_invite_*`, the format shared by all
guests. On failure, `mirador_releve_erreur{motif}` gives the reason.

<a id="place-docker"></a><a id="docker-space-to-reclaim"></a>
### Space to reclaim with Docker

This page shows what takes up disk space for nothing: the images and volumes that no container uses, not even a stopped
one, and the build cache. Open it from Containers › **Space to reclaim**.

Mirador deletes nothing. It gives you the commands to copy, with every name written out.

- **Images**: you can safely delete them if they come from a registry, since Docker downloads them again. An image built
  locally would have to be rebuilt.
- **Volumes**: they hold data, and deleting them is permanent. Look inside and back up first.

#### Allow the reading, once

Run the agent's install script again on the machine, with the command the page gives you. It updates the agent and opens
three more reads on the Docker relay, which stays read-only. Your settings and the key are kept.

If you use your own relay (`--docker-proxy`), also allow `GET /images/json`, `/volumes` and `/system/df`. With the
tecnativa relay, those are `IMAGES=1`, `VOLUMES=1` and `SYSTEM=1`.

#### Good to know

- The reading takes place once an hour. After a clean-up, wait for the next one.
- Volume sizes aren't read, because Docker would have to go through all their files. A command to copy gives them.
- With Podman the page is the same and the commands use `podman`. There is no build cache.

<a id="exporteurs"></a>
### Databases

The **Databases** page brings together your PostgreSQL, MySQL, MariaDB, MongoDB, Redis, Valkey, SQLite and DuckDB
databases. It appears in the menu once a database is known. Until then, open `/databases`.

#### Read the page

At the top you see how many databases are monitored, their total size and which ones have an export. The “To do” block then
lists what is missing, said only once, with the databases concerned.

For the charts, choose the measure (activity, connections, memory or size) and the period, from 1 hour to 30 days. Your
choice applies to every database. Drag to zoom: every chart moves to the same moment. Double-click to go back. A red line marks the limit
when a database gets close to it.

Databases to look at get a large card. Beyond two, the healthy ones take one line each: tap a line to see its chart and
figures.

A red or orange edge means the database itself has a problem. A missing backup or an old version stays in “To do”.

Two states look alike:

- **“unreachable”**: the exporter answers but can't read the database.
- **“no more readings”**: the exporter, the collector or the agent no longer answers.

#### Monitor a database in Docker

The machine's agent finds the databases on its own. Under “Found in Docker, not monitored yet”, the page gives you **a
single block to paste** on the machine. It creates an account that only sees the state of the database, and starts a small
container, the exporter. There is no port to open and no collector to install, and it also works on a VPS.

If something goes wrong:

- **No database shows up**: the agent is too old, or it isn't reading Docker. In that case the Containers page is empty.
- **“Access denied” with MySQL or MariaDB**: the root password has changed since the container was created. Create the
  account by hand.
- **You started the exporter yourself**: give it the label `mirador.base=CONTAINER_NAME`. With `mirador.base=non`, the
  agent doesn't read it.

To stop monitoring a database, run `docker rm -f mirador-NAME`, then drop the `mirador` account in the database.

#### Monitor a database without Docker

You need a collector on the same local network and the exporter for that database: `postgres_exporter`, `mysqld_exporter`,
`mongodb_exporter` or `redis_exporter`. The “Monitor a database” block on the page gives you the commands and the filter to
paste into “Keep”.

This means a PostgreSQL or MySQL database installed without Docker on a VPS can't be monitored if there is no collector.

#### Alerts for every engine

Two alerts are ready whichever exporter you use: the database is unreachable, or 85% of its connections are taken.

#### PostgreSQL, MySQL and MariaDB

The page shows connections in use, transactions or queries per second, slow queries, the share read from memory, deadlocks
and replica delay. For PostgreSQL it also gives the size of each database and its growth over 7 days. It points out a
version that no longer gets fixes, and a machine without a known backup.

You are alerted in these cases:

- A replica has stopped, or is more than 5 minutes late.
- A transaction has been forgotten for more than 30 minutes.
- A PostgreSQL database has grown in one day by more than half its size and more than 2 GB.

A PostgreSQL replica may say “up to date” while the primary is down, if nothing was pending. The “database unreachable”
alert on the primary is what warns you.

#### MongoDB

The page shows connections, operations, cache, size, the replica set members and their delay. An alert is sent if a member
is lost or if a replica is more than 5 minutes late.

#### Redis and Valkey

The page shows memory and its limit, keys evicted for lack of room, the last write to disk and the replica. An alert is
sent in these cases:

- Memory is 90% full and Redis isn't allowed to remove keys.
- A write to disk failed.
- A replica can no longer reach its primary.

The Redis and Valkey instances you don't monitor are kept apart, in a folded panel: they are often plain caches.

#### Exports

An export is a backup made for the database itself, with `pg_dump`, `mysqldump`, `mongodump`… Mirador recognises it among
the backups it already follows, and exports nothing itself. In Docker, “Make an export every night” gives you the script.

“none known” isn't an alert: the copy of the machine is still a backup.

#### SQLite and DuckDB

These databases are plain files, with no server to query. On Linux, the agent looks every 15 minutes for the ones a program
keeps open, containers included. There is nothing to set up.

The page gives the size, the growth over 7 days, the journal, the last write, the program or container, and points out a
machine without a known backup. Mirador never reads the data: it only looks at the size and the first 16 bytes, which give
the file type.

If a database is missing:

- **It is only opened now and then**: give its path in `/etc/mirador-agent/agent.conf`, for example
  `MIRADOR_BASES_CHEMINS=/srv/app/ventes.duckdb`. Separate several paths with commas; `*` is allowed.
- **None show up, or one in a container is missing**: open “Not searched, or not everywhere” under the table. It lists the
  machines without a root helper, those whose helper is too old or lacks a permission, and the command to run again.
- **It is in an LXC or Incus container**: install an agent inside, because the host's agent doesn't look into them.

Small databases that come with the system (firmware, packages…) are kept apart, in “System databases” under the table: one
line per file, with the number of machines.

Encrypted databases aren't found, and browser databases are left out on purpose. Only the 30 largest databases of each
machine are kept.

Two alerts are ready:

- The database has grown in one day by more than half its size and more than 2 GB.
- The journal is over 1 GB and hasn't been emptied for 6 hours. Restart the application when this happens.

> **Never delete the `-wal` or `.wal` file**
>
> This journal contains data from the database.

To turn this search off, add `MIRADOR_BASES_FICHIERS=non` to the same `agent.conf` file.

## Backups and recovery

This chapter explains where the backups Mirador shows come from, and how to tell whether a copy exists somewhere else. It
also helps you prepare for shutting down one machine, or the whole site.

<a id="detected-backups"></a>
### Track detected backups

Mirador recognises your backups on its own and offers them at the bottom of the Backups page. Until you track them, they never
alert. “Track” sets how often they are expected and the margin. To go faster, tick several of them, then “Track the
selection”: they are then expected every day, with a 2-hour margin. “Ignore” is in “⋯”.

- **Already covered**: a Proxmox backup sent to your PBS is seen twice, by Proxmox VE and by PBS. If you track the Proxmox VE
  one, the copies PBS received meanwhile are put aside. A failed PBS copy is still offered if Proxmox says it succeeded.
- **Deleted VMs**: a VM missing from Proxmox, with no backup for 36 hours, is no longer offered.

The Size column shows what was sent, then the total size of the VMs: “8.7 GB / 69.6 GB”. This needs an up-to-date agent on your
Proxmox VE nodes. Click the small squares to see the date, duration and reason of each one: orange means much longer than usual.

<a id="hors-site"></a>
### Off-site copy

The Backups › **Off-site** tab tells you whether each VM or machine has a copy elsewhere, and how old it is. A machine turns
orange if it has no off-site copy, or if that copy is older than 8 days.

With Proxmox Backup Server, Mirador works this out on its own: a copy is off-site if the PBS server that keeps it is on
another site than the machine. You set the site on each machine's page.

For S3 storage, a network share, or restic and borg to another place, you have to say so yourself: choose “off-site” in the
bottom table. While no location is off-site, nothing is counted. The page says so, with no badge.

This check doesn't send an alert. The backup report has one line listing what has no recent copy outside.

Mirador knows that a copy exists, but it can't tell whether it restores. Use the Restore tests tab for that.

<a id="pbs"></a>
### Proxmox Backup Server

Install the agent on your PBS server: there is no API or token to set up. Its page, System tab, then shows each datastore
with its space, and each backup group (vm/100, ct/105, host/…), namespaces included. For each group you get the date of the
last complete backup and the number of snapshots.

The agent's root helper reads `/etc/proxmox-backup/datastore.cfg` and the datastore folders every 15 minutes. A group is
named after the comment you gave it in PBS. Without a comment, it takes the name of the VM, if a Proxmox VE node of the
fleet knows it.

The *SauvegardePBSAncienne* alert is sent when a group has had no complete backup for 36 hours. If you back up once a week,
set 180 hours with “Set up”, on the alert's page. After 8 days the group is considered abandoned (a deleted VM, for example) and the alert
stops.

Verification, pruning and garbage collection are in **Backups › Storage**, **Datastore upkeep** block: last run, copies verified,
removed and kept, space freed. If a verification fails, the VMs whose copy is damaged are named. “Track” sends an alert if a
job fails or stops running. Prunes started by Proxmox VE, VM by VM, take one line per datastore.

All PBS tasks, sync included, also stay on the Scheduled tasks page. “syncjob A → B” is a copy between two
datastores of the same PBS, and “server/A ↔ B” is a copy with another PBS.

<a id="sauvegardes-api"></a><a id="collector-backup-servers-veeam-commvault"></a><a id="veeam-and-commvault"></a>
### Veeam, Commvault and Synology NAS

A collector can read your Veeam or Commvault server, or your Synology NAS (Hyper Backup and Active Backup for Business). It only reads: it never starts or stops a job, and
never changes a setting.

- **Jobs** show up on **Backups**, like those of Proxmox Backup Server. Each one shows its last result, start and end times,
  next run, failure message and repository. Follow them to be warned of a failure or a delay.
- **A Synology NAS** also gives the number of versions kept (Hyper Backup), the machines backed up, the errors and the
  amount sent (Active Backup).
- **Repositories** (Veeam) or storage pools (Commvault) are in the “Backup storage” block, with their size, their free space
  and whether they are online. The space of a Synology NAS is read over SNMP.

#### Add a server

1. Attach the server to the collector first, as a device.
2. Create a read account on the backup server, with the role given below.
3. Open the collector's page, Collection tab, **Backup servers** block, then “+ Read a backup server”.
4. Enter the address and the account.
5. Once the server has been read, click “Trust this certificate”. Without a fingerprint, the first certificate seen is kept.

| | Veeam Backup & Replication | Commvault | Synology NAS |
|---|---|---|---|
| Version | 12 or later | | DSM 7 |
| Address | The backup server's, port **9419** (added if missing) | The web server's (Command Center), over `https` | The NAS's, port **5001** (added if missing) |
| Account role | **“Veeam Backup Viewer”** (Menu › Users and Roles) | **“View”** on the clients to follow | **“administrators”** group (see below) |

With Commvault, Mirador tries `/commandcenter/api`, then `/webconsole/api`.

To check a Veeam access from the collector's machine, run this command with your own address and account. It asks for the
password, which doesn't stay in the history.

```bash
curl -sk -H 'x-api-version: 1.1-rev0' --data-urlencode grant_type=password --data-urlencode username=READER --data-urlencode "password=$(read -rsp 'Password: ' p; echo "$p")" https://192.168.1.40:9419/api/oauth2/token | head -c 200
```

#### Prepare a Synology NAS

Synology has no read-only role for these two tools: DSM only shows them to the “administrators” group. So create an account
used only by Mirador, and close everything else to it:

1. In DSM, open **Control Panel › User & Group**, then create an account with a long password.
2. Put it in the **administrators** group.
3. Give it “No access” to every shared folder, and “Deny” to every application except DSM.
4. If two-factor authentication is required for administrators, turn it on for this account and copy its secret key into
   “2FA key of the account”. Mirador then works out the code itself.
5. In **Security › Protection**, allow the collector's address if auto block is on.

If a backup doesn't show up, also allow Hyper Backup or Active Backup for Business for this account. After two refused
logins in a row, Mirador waits 30 minutes so that the NAS doesn't block its address.

Synology doesn't document an API for Hyper Backup and Active Backup: an update of the NAS may require an update of Mirador.
If only one of the two tools stops answering, the other is still read.

#### Results and alerts

The products don't treat a partial success the same way. A Veeam “Warning” counts as a success, and its message is kept.
A Commvault “Completed w/ one or more errors” counts as a failure (code 2), because files are missing. A backup partly
done by a Synology NAS shows “Partial failure”.

On top of the alerts for the tasks you follow (failed or late), three alerts watch the server:

| Alert | When |
|---|---|
| *SauvegardeAPIIllisible* | The server couldn't be read for 30 min |
| *DepotSauvegardePlein* | A repository has less than 10% free space |
| *DepotSauvegardeHorsLigne* | A repository is offline |

#### Good to know

- The password and the 2FA key are encrypted on the server and never shown again.
- The server is read every 5 minutes. You can set this from 2 to 60 minutes, with 10 servers at most.
- A collector with `MIRADOR_SONDES=non` reads no server.

The series have the job `sauvegardes_api` and the label `logiciel`: `up`, `mirador_sauvapi_info`, `mirador_sauvapi_travaux`,
`mirador_sauvapi_certificat_info`, `mirador_depot_octets`, `mirador_depot_en_ligne` and `mirador_tache_*`, the format shared
by all tasks. On failure, `mirador_releve_erreur{motif}` gives the reason.

<a id="si-elle-s-arrete"></a>
### If this machine goes down

Before maintenance, this page tells you what will go down with the machine. Open it from the machine's page with the **If it
goes down** button. Mirador only reads: it doesn't stop or control anything.

You see:

- The machines and VMs that go down with it.
- The applications: “down” if a key element goes down, “degraded” otherwise.
- The containers and probes affected.
- The backup copies out of reach, and the backups due in the next 24 hours.

Mirador relies on the VM hosts, the network map, the mounted shared folders (NFS, SMB) and the dependencies written in
Silences. If a link is missing, add it in Silences › Dependencies.

The page shows the worst case. Mirador can't know that there is a second cable, that a cluster will move the VMs or that a
second DNS will take over.

<a id="dossier-de-reprise"></a>
### Recovery file

The day everything is off, Mirador is off too. This document then tells you in which order to switch things back on, with
the addresses, the copies and your notes. Administrators find it in Machines › Inventory › **Recovery**.

Download or print it, and keep it somewhere other than Mirador. The page shows the date of the last download, in orange
after 90 days.

> **This is a sensitive paper**
>
> It holds the addresses and notes of every machine. Each download is written to the audit log.

This is the order it suggests, and a machine never comes before what it needs:

1. UPSes and network.
2. Storage.
3. VM hosts.
4. DNS and directory.
5. Databases.
6. The rest.

To change a machine's step, press “⋯” on its line and choose another one. Your choice wins over what Mirador found.

You can also write your own instructions, which are placed at the top: where the keys are, who to call. Don't put a password
in them.

## Network and probes

This chapter shows how to check that your services and your internet connection respond, and how to see what your
network looks like. It also covers DHCP servers and Pangolin tunnels.

<a id="sondes"></a>
### Probes

A probe tests a service at regular intervals, the way a user would, and warns you when it stops responding. There
are four types:

| Type | What the probe checks |
|---|---|
| HTTP(S) | The page returns the right code (200 to 399 by default), contains the expected text and doesn't contain the forbidden text (“Must not contain”, for example “maintenance”) |
| TCP | The port is open (SSH, database…) |
| Ping | The machine responds |
| DNS | The DNS server responds for a name, with the right address |

A ping probe sends 3 echoes per test. One reply is enough for it to be OK. The loss is shown (“loss 33 %”), and the
time is the average round trip. If the name has both an IPv4 and an IPv6 address, Mirador tries the second one when
the first doesn't respond.

#### Choose where the probe runs from

- **From a collector**: for LAN services, such as Home Assistant, a NAS or your router.
- **From the Mirador server**: to see a Nextcloud or a public site from outside. Local and private addresses are
  refused.

#### Create probes from a machine

Open the machine's page and go to the “Probes” block. Mirador suggests what the agent found there.

**For a ping**, tick one or more of the addresses given by the agent, then click “Save the ping”. The one used by
the default route comes first. You can type others, separated by commas. Each address gets its own ping. It runs
from the collector of the machine's site, which is picked for you. If the machine has no site, choose one from the
list.

**For services**, the agent lists the open ports and tries each one once, locally, to find out whether it speaks
HTTPS, HTTP or SSH. Tick the ones you want under “Suggested probes”, then click “Save the probes”.

Unticking a ping or a probe that already exists for the machine removes it.

An HTTPS probe that targets an IP address doesn't verify the certificate, because a certificate can't match an
address. To verify it, click “Edit” on the probe's page, target the site's name and untick “Do not verify”.

An agent older than version 0.3.9 doesn't report its addresses. You can still ping the machine by typing the
address.

#### Understand the suggested names

Mirador suggests the type followed by the machine: “PING - nas”, “SSH - nas”, “HTTPS - nas”.

- The port is added when it isn't the usual one (SSH 22, HTTP 80, HTTPS 443): “SSH 2222 - nas”, “HTTPS 8443 - nas”.
  For TCP it's always there: “TCP 9999 - nas”.
- A known service keeps its name: “Proxmox - pve1”, “SMB 445 - nas”.

Alerts use the full name. Where the machine is already shown (per-machine view, machine page), you only see “SSH”.

#### Edit, rename, pause

You'll find the “Edit” link on the Probes page, in the machine's “Probes” block and on the probe's own page. If you
rename a probe, the new name follows in the applications, labels, silences, maintenances and its uptime goal, but the
metrics history starts again from zero under that name.

Before doing maintenance, click “⏸ Pause” on the probe's page or on the Probes page. The probe is kept, with no
tests and no alerts, until you click “▶ Resume”.

#### Get warned

Two alerts are included:

- *SondeEnEchec* (probe failing) goes out after two failed tests in a row. The second test runs 20 s after the
  first, whatever the probe's interval. The reason for the failure is written on the Probes page.
- *SondeLente* (probe slow) goes out when the response stays above the threshold for 5 min.

Tests can be up to 1 h apart. The last result then stays on screen, and is still used by the alerts, until the next
one.

#### Read the state and the chart

Under each probe's state you can read the time of the last test (“Last test 14:32:05”) and of the next one (“Next
around 14:33:05”). A result takes a few seconds to arrive. If it's still missing 30 s after the expected time, the
page says “Late (due around …)”.

A probe has “no news” when no test has arrived for two intervals plus 2 min. It's then neither OK nor failing. Check
the state of the collector: it may be stopped, or cut off from the network.

On the “Response time” chart of the probe's page, hover to read a value, drag to zoom, double-click to go back. The
slow threshold is written under the title, and drawn in red when it's close to the measurements.

<a id="post-quantique"></a>
#### Post-quantum connection: yes or no

Someone can record an encrypted exchange today and read it years from now with a quantum computer. A **post-quantum**
key exchange (`X25519MLKEM768`) prevents this. Mirador shows where it is in place:

- **sites followed by an HTTPS probe**: “post-quantum: yes” or “no”, on the Probes page and on the page of the probe;
- **agents and collectors**: on the machine page, under “Machine details”;
- **all the agents at once**: on the Mirador health page, “post-quantum” counter and “Connection” column.

There is nothing to turn on in Mirador: the agent and the server choose it by themselves. “Classical” or “no” is not a
failure, the exchange is still encrypted. It means that the web server or proxy on the other side is too old, or that its
list of key exchanges was shortened by hand. “Unknown”: the agent needs an update.

Fix it before the end of 2027: [NIST](https://csrc.nist.gov/projects/crypto-transitions) asks everyone to leave elliptic
curves smaller than 384 bits by then, the ones most classical exchanges use.

<a id="autorite-p256"></a>
#### Sites that Chrome will refuse on March 15, 2027

On that day, Chrome and Edge stop accepting certification authorities that have a **P-256** key
([Google's announcement](https://blog.google/security/keeping-https-connections-safe-in-chrome/)). Visitors then see an
error, even if the site's certificate is still valid. Mirador reads this at each test of an HTTPS probe:

- **the certificate is still in use on that day**: “refused by Chrome from March 15, 2027”, on the Probes page, the page of
  the probe and the Cybersecurity page;
- **it ends before**: for information only, on the Cybersecurity page. Check where the next one comes from.

To fix it, get a new certificate from an authority that uses P-384 or RSA, such as Let's Encrypt. The line goes away within
the hour. The site's own key isn't affected, nor are private authorities (`step-ca`, company authority). A probe set to
“certificate not verified” says nothing.

#### Follow a lot of probes

Mirador accepts 1,000 probes at most. Above 30, the Probes page groups them by machine, or by target address for
those without a machine. Groups with a problem are open and come first, the others are folded (“Show the N probes”).

The “Per machine / List” button switches views. The list stops at 250 rows, with failing probes first. Above a
hundred probes or so, “Uptime 24 h” is computed from one point every few minutes. The Uptime page stays exact.

#### Allow ping on a collector

The collector runs without special privileges. To ping, it needs the `net.ipv4.ping_group_range` setting to include
its group. The install script takes care of it, in the file `/etc/sysctl.d/60-mirador-collector-ping.conf`. That
file is applied again each time the collector starts, because an LXC container doesn't do it on its own.

If a collector that's already installed shows “ping impossible sans droits” (ping not possible without privileges),
run the install script again. You can also type these commands on the collector, as root:

```sh
G=$(id -g mirador-collector)
echo "net.ipv4.ping_group_range = $G $G" > /etc/sysctl.d/60-mirador-collector-ping.conf
sysctl -p /etc/sysctl.d/60-mirador-collector-ping.conf
```

To see the current setting: `sysctl net.ipv4.ping_group_range`. If it prints `1 0`, the range is empty and nobody
can ping.

#### Update an old collector

- With more than 50 probes on one collector, it needs version 0.7.16 or later. Update it before you add the probes:
  an older collector keeps the configuration it has and stops applying any change.
- A collector too old to know about probes doesn't get any until it's updated.
- A collector that doesn't know about forbidden text runs the probe without that check. The page tells you:
  “forbidden text not checked”.

<a id="decouverte"></a>
### Probes: services found on the LAN

Once a day, the collectors can look for open services on the LAN: SSH, web, DNS, Proxmox VE and Backup Server,
Synology, Home Assistant, printers… The Probes page then offers to turn them into probes in one click.

This search is off by default. Turn it on in **Settings › IPAM**, “Service discovery”. IPAM itself doesn't have to
be on.

Each suggestion uses the name known to IPAM, or that of the machine in your fleet. A service you already monitor
isn't suggested again. The probe runs from the collector that found the service.

The search stays light:

- The collector only tries devices already in its ARP table. If you also turn on the IPAM ping scan, it finds more.
- The list of 17 TCP ports is built into the collector. The server can't choose the ports or the addresses.
- Each attempt opens a connection and closes it straight away, without sending anything. It tries 4 devices at a
  time, 1,024 at most.

A collector set up with `MIRADOR_SONDES=non` refuses this search.

<a id="chemin-reseau"></a>
### Probes: network path

When a probe starts failing (two failed tests in a row), Mirador traces the path to its target, like “traceroute”
does. You get the list of routers crossed, in the “Network path” block of the probe's page. The last trace stays
there for 7 days.

The last router that responds shows where things get stuck: your router, the provider or the host. A star (“*”) is a
router that doesn't respond, which is often normal.

The trace is made by the server or the collector that runs the probe, never by an agent, and at most once every
quarter of an hour. For probes run by the server, the “Trace the path” button starts one at any time.

Each hop gets one ICMP echo, up to 30 hops, without root privileges. It needs the same setting as ping probes:
`net.ipv4.ping_group_range` must cover the service's group, otherwise the trace shows an error naming that setting.
The collector must also be version 0.19 or later.

<a id="connexion-internet"></a>
### Internet connection

The **Probes › Internet connection** page shows how good your line is, with one card per site. Its main use is to
tell whether a problem comes from your side or from the provider.

#### Set up the measurements

Add two ping probes per site, run by the site's collector, to two different providers (for example `1.1.1.1` and
`9.9.9.9`). For each hour, Mirador keeps the better of the two. A target that goes down therefore doesn't make your
connection look bad.

Throughput isn't measured: a regular test would fill the line and get in your users' way.

#### Read the page

With less than 0.5% of packets lost, the line is good. From 2%, it's bad. A test with no reply at all counts as a
total loss.

“Bad hours” shows one box per hour of the week. A band that comes back every evening means the line is full at that
time, at your end or at the provider's.

#### Before you call the provider

1. Compare with a ping probe to your router. If the router loses packets too, the problem is on your side: cable or
   Wi-Fi.
2. If the router is fine, choose “30 days”, then “Print”. You have a file to send.

<a id="schema-reseau"></a>
### Network map

Mirador draws your network by itself, from what it already knows. If the page is no use to you, untick it in
**Settings › Features**: nothing is computed or collected any more.

#### Logical view

It shows the IPAM subnets and their addresses. A subnet without a name shows its prefix; give it a name in IPAM. The
machines' internal bridges (Docker, LXD, Incus, libvirt…) are ignored.

#### Hosting

It places VMs, LXCs and containers under their host. The information comes from Proxmox, ESXi, Hyper-V, libvirt/KVM,
Incus, LXD, LXC, nspawn, Docker and Podman (see [Linux hypervisors](help.md#hyperviseurs-linux)).

#### Physical view

It shows which device is plugged into which port of which switch. Two sources feed it:

- **Switches read over SNMP** (v1, v2c or v3), from any vendor, declared on the collector's page. LLDP, CDP (old
  Cisco) and the MAC table are read automatically, every 5 min.
- **The UniFi controller**: access points, switches, wired and Wi-Fi clients.

A solid line is a cable that was seen. A dashed line is a deduced link: an unmanaged switch when several devices are
behind one port, or a VM without an agent.

Known VMs and containers sit under their host rather than on the switch port, whose throughput is the host's. A
Proxmox VM is linked to its host by the MAC address of its network cards, even when its name in Proxmox differs from
the machine's. This needs the root helper in format 10 or later.

Machines with no known switch have their own groups:

- **Direct Internet access**: their default route goes out through a public address, like a VPS.
- **Unknown connection**: every other machine whose cable isn't known.

#### Firewalls, aggregated ports and other cases

**Firewall without an agent.** OPNsense and pfSense monitored through Telegraf are recognised as routers, placed at
the top with Internet above them. To link yours to its switch, give its name (for example `fw`) to its LAN-side
address in IPAM, or as an alias in UniFi. The UniFi controller doesn't list another vendor's gateway, but the MAC
table of its ports is enough.

**Aggregated UniFi ports (LAG).** They show as a single link, “Port 12+13”, with speeds and throughput added up.

**IP phone.** If it's seen through LLDP, the computer plugged into its socket is drawn behind it.

**Two devices with the same name.** Two `raspberrypi` machines are drawn separately, each recognised by its MAC
address. For two UniFi devices, the controller doesn't say which one the port measurements come from, so neither
speed nor throughput is shown. Give them different names in UniFi.

#### Link slower than usual

The *LienPlusLent* alert (slower link, warning) reports a connected port whose speed has been lower, for 15 min,
than its highest of the last 7 days. It's often a damaged cable or a loose plug. The link turns orange on the map.

#### Live throughput

The “Throughput (live)” view adds the throughput of each link to the physical map. It updates every 30 s for 15 min;
the “Stop” link ends it sooner. Click a device to see its throughput and the chart of the last hour.

The colour shows how busy the link is:

| Colour | Usage |
|---|---|
| Green | Under 50% |
| Orange | 50 to 80% |
| Red | Over 80% |
| Grey | Throughput unknown |

The ↓ arrow goes to the device, ↑ to its parent, in bit/s.

Throughput is read on the switch ports (SNMP, UniFi). Failing that, Mirador uses the machine's main network card, as
reported by the agent. The WAN is shown if the router has the agent. For a VM, it's the throughput of its own card
if it has the agent, otherwise nothing. For a VPS, it's that of its card.

#### Missing VLAN number

The number comes from Leazone. If it's missing, an administrator can enter it: open the subnet in IPAM and fill in
“VLAN number”. Your value takes precedence over Leazone's. Clear the field to go back to automatic.

<a id="schema-export"></a>
### Network map: zoom, full screen, exports

The buttons above the map let you enlarge or export it.

#### Zoom and full screen

Zoom with the − and + buttons, or with Ctrl + wheel. Once the map is enlarged, drag it with the mouse to move
around. “Fit” goes back to the width of the card or, in full screen, to the whole map.

“Full screen” fills the window, and Esc gets you out. Clicking an element opens its details on top, on the right;
the × closes them.

#### Export the map

The “Export” menu uses the view and the site on screen. Any account that can see the page can export, and every
export is recorded in the Audit log (“Network map exported”).

| Format | What you get |
|---|---|
| **SVG image** | The map as on screen, with the same groups folded or unfolded, sharp at any size. The file stands alone, with no links |
| **PNG image** | The same image, made by the browser (needs JavaScript) |
| **draw.io** | Editable boxes and links, to open in diagrams.net (draw.io). The map is complete, with “+ N more” unfolded, and laid out automatically |
| **GraphML** | The complete map, for yEd (boxes laid out) or Gephi |
| **CSV** | One line per element, then one per link, for a spreadsheet (“;” separator) |
| **JSON** | Every detail, for a script |

The JSON has two lists, with French field names. `elements` gives each element's id, kind, name, state, site,
parent, IP, MAC, machine and other information. `liens` (links) gives the source, target, kind, ports and speed,
plus the throughput if you export from the throughput view.

<a id="ipam"></a>
### IPAM: DHCP servers and ranges

Mirador warns you when a DHCP range fills up, and when an unknown DHCP server shows up on the network.

#### Range almost full

The alert goes out at 90%, then at 100%. The collector has to read Leazone for this. Mirador doesn't know which
addresses you excluded in Leazone, so a range with exclusions may be full a little before 100%.

#### Unknown DHCP server

Every 15 min, the collector asks the network who hands out addresses. It never takes one.

1. Run the collector's installation again with `--dhcp` (`--sans-dhcp` stops the search).
2. If the collector's machine has a firewall, let UDP port 68 in. Without it, no answer gets through.
3. The first time, your own server is reported as unknown, unless it's Leazone. On the IPAM page, click “It's mine”.

The collector only sees the networks where it has an interface. It can't search a VLAN it isn't part of. A fake
server that copies the address of the real one can't be told apart from it.

<a id="tunnels"></a>
### Tunnels (Pangolin)

Mirador can follow your Pangolin servers and warn you when the tunnel to a site goes down. The **Network › Tunnels**
page shows one line per site: open or down, Newt version, traffic. You can follow five servers at most.

#### Add a server

The page only appears in the menu once a server is set up. For the first one, go through
**Integrations › Pangolin**.

1. If you host Pangolin yourself, turn on its integration API in `config.yml`:
   `flags: enable_integration_api: true`.
2. Give that API an https address that leads to port 3003. The Pangolin documentation has an example for Traefik
   (“Integration API”). This address only needs to be open to the public IP address of the Mirador server.
3. In the Pangolin organisation, open “API Keys” and create a key with only the “List Sites” permission. Mirador
   uses no other.
4. In Mirador, enter the address of the API (`https://api.example.org`), not that of the Pangolin dashboard.

#### Alerts and limits

*TunnelCoupe* (tunnel down, critical) goes out after 5 min. *PangolinIllisible* (Pangolin unreadable) goes out when
Mirador hasn't been able to read the API for 15 min. A site that never connected, or is waiting for approval, raises
nothing.

If Mirador itself sits behind this Pangolin and the whole server goes down, it still warns you, because its messages
go out without passing through Pangolin. Its page, though, can no longer be reached from outside.

#### Turn the feature off

Click “Turn off” at the bottom of the page. Nothing is read any more, no alert goes out and the page leaves the menu. Your
settings are kept. To turn it back on, click “Turn on” in **Integrations**. Mail is turned off the same way, in Mail ›
Settings.

## Devices without an agent, and power

Some devices can't run an agent: a Wi-Fi controller, a server's management card, a UPS. This chapter explains how to have a
collector read them, and how Mirador follows power cuts and power consumption.

<a id="unifi"></a><a id="collector-unifi-controller"></a>
### UniFi controller

A collector can read your UniFi controller: its access points, its switches and its wired and Wi-Fi clients.

Create a **read-only** local account for this: in UniFi › Admins, add an account with the “View Only” role and local access
only. On UniFi OS, an API key also works.

If the controller's certificate is self-signed, enter its fingerprint. Run this command from the collector:

```bash
openssl s_client -connect IP:443 </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256
```

You can paste the result as it is, the “:” are removed for you.

The password and the API key are encrypted on the server and never shown again.

<a id="bmc"></a><a id="collector-management-cards-idrac-ilo-ipmi"></a>
### Management cards (iDRAC, iLO, IPMI)

A server's management card knows the state of its hardware, even when the operating system no longer answers. A collector
can read the overall health (system, processors, memory), the power state, temperatures, fans, power supplies and the power
draw in watts. It all appears on the device's page, in the “Hardware” block.

Mirador only reads. It never powers the server on or off, and doesn't open its console.

#### Add a card

1. Create a **read-only** account on the card: “Read Only” role on iDRAC, only the “Login” privilege on iLO, “User”
   privilege for IPMI.
2. Open the collector's page, Collection tab, **Management cards** block, then “+ Read a management card”.
3. Choose the protocol from the table below, then enter the address and the account.
4. With Redfish, once the card has been read, click “Trust this certificate”. Any other certificate is refused from then on.

| Protocol | For which cards | Address |
|---|---|---|
| **Redfish** (HTTPS) | iDRAC 8 and 9, iDRAC 7 with firmware 2.40 or later; iLO 5, 6 and 7, iLO 4 with firmware 2.30 or later; Supermicro X10 and later; Lenovo XClarity; OpenBMC | `192.168.1.50` or `https://192.168.1.50:8443` |
| **IPMI 2.0** (UDP 623) | Older cards | The IP address only, no name |

A card's certificate is often self-signed. Until you trust it, or enter its fingerprint yourself, it isn't checked.

For IPMI, turn on “IPMI over LAN” on the card. The password is limited to 20 characters.

#### Alerts

| Alert | Severity | When |
|---|---|---|
| *BmcSanteDegradee* | Warning | The card has reported degraded health for 10 min |
| *BmcSanteCritique* | Critical | The card has reported critical health for 5 min |
| *BmcCapteurEnPanne* | Critical | A sensor has been faulty for 5 min |
| *BmcInjoignable* | Warning | The card couldn't be read for 15 min |

#### Good to know

- The password is encrypted on the server and never shown again. If you change the address, the protocol or the user, you
  have to type it again.
- The card is read every 2 minutes. You can set this from 1 to 15 minutes, with 20 cards at most.
- A collector with `MIRADOR_SONDES=non` reads no card.

The series are `up`, `mirador_bmc_info`, `mirador_bmc_allume`, `mirador_bmc_sante{partie}`,
`mirador_bmc_capteur_sante{type,capteur}`, `mirador_bmc_temperature_celsius`, `mirador_bmc_ventilateur`,
`mirador_bmc_puissance_watts` and `mirador_bmc_certificat_info`. On failure, `mirador_releve_erreur{motif}` gives the
reason.

<a id="collector-prometheus-exporters"></a>
### Prometheus exporters

If an application or a device on your network already has a Prometheus exporter, a collector can read it. Attach the device
to the collector first. Then open the collector's page, Collection tab, **Prometheus exporters** block, and “+ Read an
exporter”.

| Field | What to enter |
|---|---|
| Device | The machine the series are stored under |
| Name (job) | For example `node`, `nut` or `app` |
| Address | A LAN address, with `http://` or `https://` and the path (often `/metrics`). No redirect, no proxy |
| Interval | From 15 s to 10 min, 1 min by default |
| Keep | A regular expression on the series name, to keep only part of them |
| Token | Sent as `Authorization: Bearer`, over https only. It is encrypted on the server and never shown again |
| Fingerprint | For a self-signed certificate, with the same command as for [UniFi](#unifi) |

For example, `node_(cpu|memory|filesystem)_.*` in “Keep” only lets through the CPU, memory and file system series of
`node_exporter`.

These job names are reserved: `snmp`, `unifi`, `leazone`, `sondes`, `certificats`, `netflow`, `syslog`, `mirador-agent` and
`mirador-collector`.

A collector reads 20 exporters at most. For each one it keeps 2,000 series and cuts the rest, with at most 8 labels per
series and a page of 8 MiB.

The exporter's own `up` and `mirador_…` series are ignored. Its `instance`, `job`, `site`… labels become `exported_…`.

Mirador adds its own series: `up` (1 if the exporter was read, 0 if it failed), `mirador_exporteur_series`,
`mirador_exporteur_series_coupees` and `mirador_exporteur_duree_secondes`. On failure, `mirador_releve_erreur{motif}` gives
the reason.

As with probes, a collector with `MIRADOR_SONDES=non` in its local file reads no exporter.

<a id="onduleur-reseau"></a>
### UPS with a network card

A UPS that has its own network card can be read over SNMP by a collector. Mirador reads the power source (mains or battery),
the battery charge and runtime, the temperature, the load, the watts, the voltages and the alarms. It only reads, and can't
switch off or restart an outlet.

This works with APC cards and with those that follow the UPS standard (UPS-MIB, RFC 1628), which is most of them.

1. Update the collector. An old one refuses the “onduleur” (UPS) preset.
2. On the collector's page, add an SNMP collection with the “onduleur” preset.
3. Enter the card's address and a read-only community. Use SNMP v3 if the card supports it.

If nothing shows up, check that SNMP is turned on in the card and that it allows the collector's address.

Alerts and charts are provided. The UPS also counts towards [power cuts](#coupure-courant) and
[power consumption](#consommation).

<a id="coupure-courant"></a>
### Power cut

When a UPS switches to battery, you get a single “Power cut” alert for the whole site. Machines of the same site that go
silent are added to it, instead of sending one message each. When power is back, one message tells you which ones are still
off.

#### What you need

- A UPS read over SNMP, through its network card or through the Synology NAS it is plugged into.
- The same **site** set on the machines and on the UPS or the NAS (or its collector). Without a site, nothing is grouped.

For another UPS, for example one monitored by NUT:

1. Create a rule, such as `network_ups_tools_ups_status{flag="OB"} == 1`.
2. Open Alerts › Silences and maintenance › Dependencies.
3. Add the name of your rule to the “Rules that mean “UPS on battery”” field.

#### During the power cut

If machines go off one after the other, you get one message every 15 minutes at most.

If the NAS goes off because the battery is empty, Mirador doesn't announce that power is back. It waits for the UPS to
answer again, for 24 hours at most.

Past power cuts are in Alerts › Outages.

<a id="consommation"></a>
### Power consumption

The **Consumption** page tells you how much power your devices use and what they cost you. It shows the watts right now, the
24-hour average, the kWh and cost per month and per year, and a 30-day chart. It appears in the menu as soon as a device
reports its watts. Until then, open `/energy`.

The watts can come from these devices:

- A UPS plugged into a Synology NAS that is read over SNMP.
- A UPS with a network card, read over SNMP.
- A server's management card (iDRAC, iLO…).
- A UPS monitored by NUT, with `nut_exporter` read by the collector.

#### Set up the page

To see the cost, enter the price per kWh in the page's settings.

“power to be given” means that the UPS only reports its load in %. Enter its maximum power in **watts**, not VA.

#### Avoid counting twice

Once there is a UPS, management cards aren't added to the total, because the server is probably plugged in behind it. You
can change this for each device.

A UPS seen both by the NAS (over USB) and through its network card is counted twice. Set one of the two to “no” in the
settings.

#### Good to know

A UPS is often off by 5 to 10%. Don't take these figures for those of a meter.

To turn the page off, open Settings › Features › “Power consumption”. Nothing is computed any more, and your settings are
kept.

## Web traffic

This chapter shows how to follow what your web servers receive: how many requests, how many errors, how fast, and
from whom. You'll also find how to block an address and how to complete an access log.

<a id="trafic-web"></a>
### Web traffic: access logs

The agent reads the access logs of the machine's web servers: nginx, Apache, Traefik, Caddy, HAProxy and Nginx Proxy
Manager. It finds them on the host or in container output. Every minute, for each site, it counts requests by status
family, response times and volumes. Raw lines never leave the machine.

The feature is off to begin with. Turn it on in **Settings › Features**, then let the agent read the logs:

- **Files on the host**: run the agent's install script again with `--trafic-web`. It opens read access to the web
  servers' folders only.
- **Containers**: nothing to do if the log goes to standard output.

#### Where to find what

| Page | What you'll find there |
|---|---|
| **Web traffic › Traffic** | Figures, charts, sites, rankings and the live view. The world map shows requests by country (with GeoIP); a click opens that country's requests, and in live mode it moves every second. An orange line appears when a source needs fixing |
| **Web traffic › HTTP requests** | Every request, one by one, live, with filters, a pause and a CSV export |
| **Web traffic › Sources** | Every log found, those to fix on top, the “To fix” cards, the machines (to exclude some) and the metrics pages |
| **Settings › Web traffic** | Client paths and addresses, what is kept, deleting the data |
| **Machine › Web traffic tab** | The machine's last hour: figures, sites and sources, if it has any |

<a id="needs-attention-and-comparison-with-the-day-before"></a>
#### Spot what changes

Each figure is compared with a similar period: the same time yesterday for 15 min and 1 h, the 24 h before, or the 7
days before. Nothing is shown if the site was unknown or had almost no visits.

“Needs attention” lists the sites worth a look:

- A site that no longer receives anything, although its log is still being read.
- More than 5% of 5xx errors.
- Three times more, or three times fewer, requests.
- Slow responses.

These aren't alerts: no message is sent.

An administrator can click “Hide” to hide a line, for that site and that reason. It helps with a site that keeps its
connections open and looks slow. A silent site or unusual traffic stays hidden for 14 days. Errors or slowness stay
hidden until you click “Put back”, under “Hidden”. The alerts don't change.

#### Read the charts

- Hover (or tap) to read the values.
- Drag to zoom, double-click to go back. Over 24 h or 7 days, zooming in shows more points. The page link keeps the
  zoom.
- Click a code (2xx, 5xx…) to hide it and see the others larger.
- Full screen is at the top right. The week before and the PNG and CSV exports are under “⋯”.

Over 15 min and 1 h, the figures, charts and sites reload every minute.

#### Understand response times

The coloured area runs from the median to the p95, and the value written is the highest. Next to the time you'll see
the number of requests per minute: a p95 worked out from three requests isn't worth much.

- **A value of “> 30 s”**: the response took longer than the largest range measured. You'll see “> 2.5 s” until the
  agent is updated.
- **Grey area, or a dotted line if it's short**: there were no requests, or their log doesn't give the duration. The
  chart says which, and a sentence below it names the machines concerned.
- **Gap in the chart**: nothing was collected at that time.

Some durations aren't counted, because they're long by nature: those of WebSockets, of Mirador agents waiting for
their configuration (40 s), and of Mirador pages that update by themselves.

<a id="seeing-every-request-live"></a>
#### Know whether it's the application or the proxy

When the log allows it, Mirador says where a slowdown or a failure comes from:

- **Under the response time**, the share of the time spent in the application. High: look at the application. Low:
  look at the proxy or the visitor's connection.
- **Under the 5xx errors**, how many got no answer from the application: it's stopped, or too slow.
- **In HTTP requests**, the “Answered by” column: application, proxy alone, or no answer.

| Server | What it tells |
|---|---|
| Traefik in JSON | Everything, with nothing to set up |
| nginx | Everything, with the `app` and `entete` fields of the recommended setting below |
| HAProxy with `option httplog` | Everything, with nothing to set up |
| Nginx Proxy Manager | Who answered, without the time |
| Apache, Caddy | Nothing: their log doesn't contain it |

Traefik counts the answer up to its last byte. A visitor on a slow connection, or a large file, therefore raises the
application's share.

**30 days.** This period shows the curves and rankings of the month. It isn't compared with the month before, which is
no longer kept.

#### See every request live

The **HTTP requests** tab shows requests one by one, newest at the top. The last 1,000 stay on screen. The live view
stops by itself after 15 min, or 30 s after you leave the page, and nothing is kept.

**Filter.** You can choose:

- The machine, the site and the method.
- The codes (2xx…, or “Errors” for 4xx and 5xx).
- Part of the path.
- The client, by its exact address or by the start of it ending with “.” (`203.0.113.`).
- The software: browsers, bots or tools.
- A minimum duration, with “Slower than (ms)”.
- The country, if GeoIP is on: a two-letter code (`FR`), or a click on a flag.

Clicking a value in the table adds it to the filters, and the ✕ on a chip removes it. The page doesn't reload: lines
already on screen that match the filter stay. On a phone, the bar is folded under the **Filters (n)** button. The
figures at the top of **Traffic** also open this page, already filtered.

**Everything except.** The ⇄ button on a chip reverses the filter: everything except this value. Two shortcuts are
ready: “Without bots” and “Without my address”. You can exclude 10 values per field.

**Keep a search.** In the “★ Searches” menu, give the current filter a name. It is yours only, and you can keep 30.

**The summary.** Above the table, a block sums up the lines shown: errors, response times, and one dot per request by
time and duration. Click a dot to see its line. Below, the most frequent sites, paths and codes are there to filter, or
to exclude with ≠.

The filter goes to the agents, which send every matching request, up to 200 per second and per machine. On a very
busy site with no filter, you only see a sample; an orange message says so.

**Keep or clear the screen.** “Pause” freezes the display, and requests received in the meantime appear when you
resume. “Clear screen” removes the lines, “Export (CSV)” saves them.

**Sensitive data.** Paths are shown without their parameters, and identifiers are replaced with “…”. Addresses
follow the choice made in **Settings › Web traffic**.

**Create an alert.** This button opens a rule already filled in with the machine, the site, the codes and the
slowness. Set the threshold, test, then save. The other way round, a web alert (errors, slowness, scan) has a button
that opens this page already filtered.

#### Keep 5xx errors for 24 h

To look back at a past error, tick “Keep 5xx errors for 24 h” in **Settings › Web traffic**. The box is unticked by
default. 5xx responses are then kept one by one for 24 h, 5,000 per machine at most. You'll find them under “5xx
errors (24 h)”, with the same filters. Unticking the box deletes them straight away.

#### Block an address

On the **HTTP requests** page, filter on one full address. “Block” then gives you two ways to do it:

- Commands for nftables and iptables, to copy and run yourself. Mirador doesn't touch any firewall.
- **Add to the blocklist**, if the list is published. You can remove the address later in **Blocked flows ›
  Blocklist**.

To find out whether an address is already blocked, type it in “Is this address blocked?”, on the blocklist page.
You'll see whether it is, by which range and until when.

#### Manage the blocklist

The **Blocked flows › Blocklist** page holds the addresses your firewalls and VPSs should refuse. Mirador suggests
the persistent addresses, and an administrator ticks the ones to block. The hosting provider is written next to each
one.

**What gets suggested:**

- Addresses your firewalls block often.
- Those that often fail to log in over SSH: 20 times, adjustable.
- Those with 20 or more refused mail passwords. You can change that number in the settings, or set 0 to ignore them.
  They always need confirming.
- A range, as soon as 3 persistent addresses are in the same network: the `/24` for IPv4, the `/64` for IPv6.
  Blocking a range also blocks the neighbours, so it always needs confirming. It's never suggested if it holds a
  protected address.

**The duration** is up to you: 1, 7 or 30 days, always, or auto. In auto, the block lasts 7 days, then 30 and 90 if
the address comes back.

**“Publish without confirmation”** blocks the addresses without asking you. It's not recommended: a source address
can be made up.

#### Avoid blocking someone by mistake

The address a machine uses to talk to the server is never blocked. One that a machine only claims to have still
needs confirming, and is shown with the machine's name.

Mirador never blocks itself. It looks up in the DNS the address of its interface and its ingestion address
(**Settings › Interface**), then refuses those addresses and the ranges that contain them. If they were already in the
list, they leave it. If the DNS doesn't answer, add them to “Never blocked”.

A user's network is protected too. Mirador recognises a network from which a mailbox was opened successfully in the
last 30 days, or from which someone uses Mirador (open session, device kept signed in). Such an address is never
published on its own. If it already is, a message above “Published addresses” says so, with a “Remove” button. To
block it by hand, you have to tick “Block even a user's network”.

If you use HetrixTools for monitoring, tick “Never block HetrixTools probes” in the list settings. Their addresses
are read again every day, over outbound HTTPS to hetrixtools.com.

#### Follow the VPSs that read the list

A script installed on each VPS reads the list again every 15 min, on the agents' address (**Settings › Interface**,
ingestion address). You don't have to open anything on the interface.

If Mirador doesn't answer, the script makes five attempts in about two minutes, then the `mirador-blocage` service
reports a failure. The previous list stays in place. The same goes when a proxy answers instead of Mirador: sign-in
page, redirect or empty reply. A script from Mirador 0.64.0 or older still takes an empty reply for an empty list: reinstall
it if a proxy can answer that way.

**Updating the script.** From version 6, it updates itself on the VPSs where the agent is installed:

- The new version comes with the agent, whose signature has been checked. It never comes from the server.
- The script tries it before replacing itself. If the trial fails, it keeps its version and goes on blocking.
- Allow up to an hour after the agent update.

**What the script cuts.** A blocked address can no longer open a connection to the VPS or to its containers. The
connections it already had are cut. From version 7, replies to what the VPS itself asks for get through. Before, one of
Mirador's own addresses listed by mistake kept the VPS from reading the corrected list.

An older script has to be reinstalled one last time: **How to use it**, at the bottom of the page. Without the agent, or if
automatic updates of the agent or the root helper are off on that VPS, you still reinstall it by hand.

“Who reads the list” gives the last read and the number of packets blocked by each VPS, along with the script version. An alert goes out when a
usual reader stops reading. “old script” tells you to update it on that VPS.

#### Read the blocklist figures

- **Packets blocked by the list**: those your VPSs dropped because the address is in the list. OPNsense reads the
  list but doesn't give this figure.
- **Firewall blocks**: all the blocks made by your firewalls, for the addresses and ranges to confirm. The
  Cybersecurity page uses the same name (tile, Attacks, Monthly report). Packets dropped by the list on your VPSs
  aren't counted there.
- **Bar under each number**: its share compared with the most blocked one in the list.
- **Map**: a numbered circle per country, for the most active ones, with Europe enlarged in a corner. Clicking a
  circle filters the page.

<a id="completing-a-log"></a>
#### Complete a log

A log may lack the duration of requests or the name of the site. On the **Sources** page, each source concerned has
its “To fix” card, opened by the “Fix ↓” link in the table. It says what's missing and gives the lines to copy.

Here are the recommended settings. Mirador recognises them with nothing more to set up.

- **nginx**, inside `http { }`:

  ```nginx
  log_format mirador '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time $host app="$upstream_response_time" entete="$upstream_header_time"';
  access_log /var/log/nginx/access.log mirador;
  ```

  The last two fields say who answered: the application, or nginx alone. A log already set up without them is still
  understood, it just doesn't give this information.

- **Apache**:

  ```apache
  LogFormat "%h %l %u %t \"%r\" %>s %O \"%{Referer}i\" \"%{User-Agent}i\" %D %v" mirador
  CustomLog ${APACHE_LOG_DIR}/access.log mirador
  ```

- **Traefik**, in the static configuration:

  ```yaml
  accessLog:
    format: json
    fields:
      headers:
        names:
          User-Agent: keep
  ```

- **Caddy**, in the site block: `log { output stdout format json }`.
- **HAProxy**, in the `frontend`: `option httplog`, and `http-request capture req.hdr(Host) len 64` for the site
  name.

#### mailcow's nginx

mailcow sets its log in each site. An extra `site.*.custom` file would therefore count every request twice. You have
to change its two templates, on the mailcow machine:

```bash
cd /opt/mailcow-dockerized/data/conf/nginx/templates
grep -q 'log_format mirador' nginx.conf.j2 || sed -i '/^http {/r /dev/stdin' nginx.conf.j2 <<'FIN'
    log_format mirador '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time $host app="$upstream_response_time" entete="$upstream_header_time"';
FIN
sed -i -E 's#access_log +/var/log/nginx/access.log( +main)?;#access_log /var/log/nginx/access.log mirador;#' nginx.conf.j2 sites-default.conf.j2
cd /opt/mailcow-dockerized && docker compose restart nginx-mailcow
docker compose exec nginx-mailcow nginx -t
```

Then clear the custom format in Mirador, if you had entered one: this format is recognised out of the box.

mailcow's internal servers (ports 8081, 9081, 9082) are covered. If they still have no duration after an older
setup, run these commands again.

Set up before version 0.61? It still works. To also know who answered, the application or nginx, add the last two
fields to it:

```bash
cd /opt/mailcow-dockerized/data/conf/nginx/templates
sed -i "s#request_time \$host';#request_time \$host app=\"\$upstream_response_time\" entete=\"\$upstream_header_time\"';#" nginx.conf.j2
cd /opt/mailcow-dockerized && docker compose restart nginx-mailcow
```

**Keep this setting after a mailcow update.** `update.sh` keeps your changes, unless mailcow changed the same lines.
For that case, mailcow runs `post_update_hook.sh` at the end of every update, if the file exists.

First check whether it's already there:

```bash
ls -l /opt/mailcow-dockerized/post_update_hook.sh
```

If it isn't, run the command below. If it is, the command would replace it: add the same lines to it by hand instead.

```bash
cat > /opt/mailcow-dockerized/post_update_hook.sh <<'HOOK'
#!/bin/bash
# Puts the request duration back in nginx's log (for mirador).
cd "$(dirname "$0")/data/conf/nginx/templates" || exit 0
avant=$(cat nginx.conf.j2 sites-default.conf.j2 | sha256sum)
grep -q 'log_format mirador' nginx.conf.j2 || sed -i '/^http {/r /dev/stdin' nginx.conf.j2 <<'FIN'
    log_format mirador '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time $host app="$upstream_response_time" entete="$upstream_header_time"';
FIN
# Format missing: change nothing, otherwise nginx would no longer start.
grep -q 'log_format mirador' nginx.conf.j2 || exit 0
sed -i -E 's#access_log +/var/log/nginx/access.log( +main)?;#access_log /var/log/nginx/access.log mirador;#' nginx.conf.j2 sites-default.conf.j2
apres=$(cat nginx.conf.j2 sites-default.conf.j2 | sha256sum)
[ "$avant" = "$apres" ] || { cd ../../../.. && docker compose restart nginx-mailcow; }
HOOK
```

Try it with `bash /opt/mailcow-dockerized/post_update_hook.sh`. Nothing is shown if the setting is already in place.
The script only restarts nginx if it changed something, and touches nothing if mailcow changed its templates too
much.

**Undo it.** In the mailcow folder, run `git checkout data/conf/nginx/templates`, then restart `nginx-mailcow`. Be
careful, this also discards your other changes in that folder. If mailcow has been updated in the meantime, it has
committed your changes: use `git checkout origin/master -- data/conf/nginx/templates` instead. Also delete
`post_update_hook.sh` if it's only used for this.

#### Custom format

If your nginx or Apache log has a format of your own, tell Mirador how to read it. This doesn't change the web
server's configuration.

1. On the **Sources** page, open the source's “To fix” card (administrators only).
2. In “Or enter its format”, paste your `log_format` or `LogFormat` line, whole or just the quoted part.
3. Save. The format is checked straight away, then sent to the agent, which tries it before the ones it recognises
   by itself.

Only the status code is required (`$status`, `%>s`). When they're present, Mirador also uses the address, the site
name (`$host`, `%v`), the request, the duration (`$request_time`, `%D`, `%T`), the volumes and the software.

A format is rejected if two fields are stuck together with no separator, if it has more than 40 fields or more than
1,000 characters. It only serves to split the line: it can't contain a regular expression or a command.

#### Metrics pages (fallback)

When none of a server's logs can be read, the agent can read its metrics page. You lose the hourly rankings and the
live requests, because these pages give neither paths nor addresses.

Declare it in the **Metrics pages** card of the Sources page: pick the machine, the server and the address.

| Server | To enable | Typical address | What is counted |
|---|---|---|---|
| Traefik | `--metrics.prometheus=true`, `--metrics.prometheus.addRoutersLabels=true` | `http://127.0.0.1:8080/metrics` | Codes, durations and volumes, per router |
| Caddy | Admin endpoint (port 2019), `metrics { per_host }` | `http://127.0.0.1:2019/metrics` | Codes, durations and volumes, per host (or per server) |
| nginx | `stub_status` in a `location` | `http://127.0.0.1/nginx_status` | Total requests only |

The address must be an IP address, the machine's own (`127.0.0.1`) or one on the LAN, over `http`, with no host name
and no redirect. Anything else is rejected.

The page is read every 30 s, and only when no log of the same server is read. Its state is shown next to it: read,
not read because the log is, unreachable… The series that come from it carry the label `origine="metriques"`.

To check from the machine that the page responds:

```sh
curl -s http://127.0.0.1:8080/metrics | grep -c '^traefik_router_requests_total'
curl -s http://127.0.0.1:2019/metrics | grep -c '^caddy_http_request_duration_seconds_count'
curl -s http://127.0.0.1/nginx_status
```
