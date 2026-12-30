# Quick start

This page installs the Mirador server with Docker, with nothing in front of it: it handles **HTTPS** itself, with a
Let's Encrypt certificate. Allow about ten minutes. The files are in `deploy/demarrage-rapide/`.

For other situations:

- You already run Caddy, Traefik, nginx or Pangolin: [reverse-proxy.md](reverse-proxy.md).
- You want to build your own version and sign it with your own key: [distribution.md](distribution.md).
- The server stays on the LAN, with no public name: see [part 6](#6-lan-only-or-company-pki).

## 1. What you need

- A Linux host with Docker and Docker Compose, on x86-64 or arm64.
- A DNS name that points to this host, for example `mirador.example.org`.
- Two ports that your machines and your own computer can reach: **443** for the web interface, and **9440** for the
  agents. Let's Encrypt also uses 443 to check the certificate.
- 300 MB of memory for up to about 50 machines. Beyond that, the README gives the recommended sizes under “Limits”.

## 2. Files

Get the repository, then open the two files you need to adapt.

```bash
git clone https://github.com/prohand/mirador-stack.git
cd mirador-stack/deploy/demarrage-rapide
cp .env.exemple .env
nano .env
nano server.conf
```

Set two values in `.env`:

- `MIRADOR_IMAGE` is the server image. Use a **fixed version**, for example `ghcr.io/prohand/mirador-server:1.2.3`.
  The repository's Releases page shows the latest one.
- `TZ` is your time zone, for example `Europe/Berlin` or `America/New_York`.

In `server.conf`, write your DNS name after `MIRADOR_TLS_AUTO=`.

## 3. Secret key

This key encrypts the secrets stored in Mirador, and the backups. The server doesn't run as root but as user 65532,
which is why both files must belong to that user.

```bash
mkdir -p secrets && openssl rand -base64 32 > secrets/mirador_cle
sudo chown 65532:65532 secrets/mirador_cle server.conf
sudo chmod 0400 secrets/mirador_cle server.conf
```

> **Copy `secrets/mirador_cle` somewhere safe right now**, for example into your password manager. Without this key, no
> backup can be restored.

## 4. Start

The first time it starts, the server fetches its certificate. This takes a few seconds.

```bash
docker compose up -d
sleep 30 && docker compose ps
```

You should see `healthy` in the status column. If you don't, look at the log:

```bash
docker compose logs --tail 30 mirador-server
```

The two most common causes (the server writes its log in French):

| Message | What is going on |
|---|---|
| `certificat TLS automatique indisponible` | The DNS name doesn't point to this host, or port 443 can't be reached from the Internet. |
| `permission denied` on `server.conf` or `mirador_cle` | The server can't read the file: do step 3 again. |

## 5. First account and assistant

The server has written a token to its log. You need it to create the first account.

```bash
docker logs mirador-server 2>&1 | grep mirador_premier_
```

Open `https://mirador.example.org/first-admin` and paste the token. Choose a user name and a password of at least 12
characters, then set up two-factor authentication (2FA) with an app such as Aegis, FreeOTP or 1Password.

An **assistant** then opens and goes through, in this order:

1. Your language and time zone.
2. The addresses of the interface (`https://mirador.example.org`) and of the agents
   (`https://mirador.example.org:9440`).
3. What you use: Docker, SNMP, UniFi, bandwidth, IP addresses… Everything else disappears from the menus, and you can
   bring it back in “Settings › Features”.
4. Whether you want the ready-made alerts. We recommend them.
5. What you want to do next: add a machine, or set up notifications.

Alerts start in **shadow mode**: Mirador computes and shows them, but sends no message. Once a notification channel
works, turn sending on in “Settings › Notifications”.

## 6. LAN only, or company PKI

Agents only talk to the server over HTTPS, and only if the machine trusts the certificate, which means the authority
that signed it must be in the system store. Without a public name, you have two options:

- **An internal ACME server** (step-ca, Smallstep…). Keep `MIRADOR_TLS_AUTO` and add
  `MIRADOR_TLS_AUTO_ACME=https://…/directory`.
- **Your own certificate files.** Remove `MIRADOR_TLS_AUTO`, set `MIRADOR_TLS_CERTIFICAT` and `MIRADOR_TLS_CLE`, then
  mount both files read-only in `docker-compose.yml`. User 65532 must be able to read them.

If your authority is internal, install its certificate on each machine before you install the agent. On Debian and
Ubuntu, copy it to `/usr/local/share/ca-certificates/`, then run `update-ca-certificates`.

By default, the server only accepts TLS 1.3, so **older Windows versions** (Server 2016 and 2019, Windows 10) fail to
download the agent. For those, tick “Accept TLS 1.2” in “Security › Access”, or write `MIRADOR_TLS_12=oui` in
`server.conf`. Only the strong TLS 1.2 suites are then accepted. See [windows.md](windows.md) for more.

## 7. Add machines

In “Machines › Add a machine”, Mirador gives you two lines to paste on the machine as root. The agent is downloaded
from your own server, the script checks its fingerprint, then the machine asks to join. All you have left to do is
click “Approve” in “Machines › To approve”.

To install many machines at once, with a deployment token, an MSI through GPO or Intune, or Ansible, see
[agents.md](agents.md#mass-installation).

## 8. Updates and backups

**The server** is updated by changing the version in `.env`, then running `docker compose up -d`. You can also do it
from the interface, in “Settings › Server update”, if you install the small `mirador-maj-serveur` service on the host.
Setting it up is described in [server-administration.md](server-administration.md).

**The agents** are updated from the “Agent updates” page, with signed versions.

**Backups** run on their own, every day. They are encrypted, but stay in the data volume. Set up a copy to another
place in “Settings › mirador backup”. For the rest, see [backup-restore.md](backup-restore.md).
