# Quick start

mirador-server alone, with **built-in HTTPS** (Let's Encrypt). About 10
minutes. Files: `deploy/demarrage-rapide/`.

Other set-ups:

- behind Caddy, Traefik, nginx or Pangolin: [reverse-proxy.md](reverse-proxy.md);
- your own build and signing key: [distribution.md](distribution.md);
- LAN only, no public name: use your own certificate (company PKI) or an
  internal ACME server, see [§ 6](#6-lan-only-or-company-pki).

## 1. What you need

- A Linux host with Docker and Docker Compose (x86-64 or arm64).
- A DNS name pointing to this host, e.g. `mirador.example.org`.
- Ports open from where the machines and you are:
  - **443**: web interface, and certificate check by Let's Encrypt;
  - **9440**: agents.
- Memory: 300 MB for up to ~50 machines; see the README (Limits) above that.

## 2. Files

```bash
git clone https://github.com/prohand/mirador-stack.git
cd mirador-stack/deploy/demarrage-rapide
cp .env.exemple .env
nano .env
nano server.conf
```

In `.env`:

- `MIRADOR_IMAGE`: the server image with a **fixed version**, e.g.
  `ghcr.io/prohand/mirador-server:1.2.3` (see the Releases page);
- `TZ`: your time zone, e.g. `Europe/Berlin`, `America/New_York`.

In `server.conf`: `MIRADOR_TLS_AUTO=` your DNS name.

## 3. Secret key

```bash
mkdir -p secrets && openssl rand -base64 32 > secrets/mirador_cle
sudo chown 65532:65532 secrets/mirador_cle server.conf
sudo chmod 0400 secrets/mirador_cle server.conf
```

The server runs as user 65532 (not root): it must be able to read both
files.

> **Copy `secrets/mirador_cle` somewhere safe now** (password manager).
> It encrypts the stored secrets and the backups: without it, no backup can
> be restored.

## 4. Start

```bash
docker compose up -d
sleep 30 && docker compose ps
```

Expected: `healthy`. The first start obtains the certificate (a few
seconds). If not healthy:

```bash
docker compose logs --tail 30 mirador-server
```

- `certificat TLS automatique indisponible`: the DNS name does not point
  here, or port 443 is not reachable from the Internet.
- `permission denied` on `server.conf` or `mirador_cle`: redo step 3.

## 5. First account and assistant

```bash
docker logs mirador-server 2>&1 | grep mirador_premier_
```

Open `https://mirador.example.org/first-admin`, paste the token, choose a
user name and a password (12 characters minimum), then set up 2FA with an
authenticator app (Aegis, FreeOTP, 1Password…).

The **first-start assistant** opens:

1. language and time zone;
2. addresses: the interface (`https://mirador.example.org`) and the
   agents (`https://mirador.example.org:9440`);
3. what you use (Docker, SNMP, UniFi, bandwidth, IP addresses…): the rest
   is hidden from the menus, and can be shown again later
   (*Settings › Features*);
4. ready-made alerts (recommended);
5. what next: add a machine, or set up notifications.

Alerts start in **shadow mode**: they are computed and listed, nothing is
sent. Turn it off once a notification channel works (*Settings ›
Notifications*).

## 6. LAN only, or company PKI

Agents only accept HTTPS with a certificate they trust (system store).

- **Company ACME server** (step-ca, Smallstep, …): keep `MIRADOR_TLS_AUTO`
  and add `MIRADOR_TLS_AUTO_ACME=https://…/directory`.
- **Certificate files**: remove `MIRADOR_TLS_AUTO`, set
  `MIRADOR_TLS_CERTIFICAT` and `MIRADOR_TLS_CLE`, and mount the files
  read-only in `docker-compose.yml` (readable by user 65532).
- **Old Windows machines** (Server 2016/2019, Windows 10): the server
  accepts TLS 1.3 only; tick Security › Access › Accept TLS 1.2 in the
  interface (or `MIRADOR_TLS_12=oui` in `server.conf`) to also accept
  TLS 1.2 (strong suites only), see [windows.md](windows.md).
- Internal CA: install its certificate on each machine before the agent
  (`/usr/local/share/ca-certificates/` then `update-ca-certificates` on
  Debian / Ubuntu).

## 7. Add machines

*Machines › Add a machine*: the page gives two lines to paste as root on the
machine. The agent downloads from the server, checks its fingerprint, then
asks to be approved: *Machines › To approve* (button **Approve**).

For many machines (deployment token, MSI through GPO or Intune, Ansible):
see [agents.md](agents.md#mass-installation).

## 8. Updates and backups

- Server: change the version in `.env`, then `docker compose up -d`. Or from
  the interface, with the small `mirador-maj-serveur` helper on the host
  (*Settings › Server update*, see
  [administration-serveur.md](../administration-serveur.md)).
- Agents: *Agent updates* in the interface (signed versions).
- Backups: daily, encrypted, kept in the data volume. Copy them off the host
  (*Settings › mirador backup*; [sauvegarde-restauration.md](../sauvegarde-restauration.md)).
