# Backing up and restoring mirador-server

`MS` = `docker exec mirador-server /mirador-server -config /etc/mirador/server.conf`
(see `docs/en/server-administration.md`).

## What is backed up

| Content | When | Size |
|---|---|---|
| Configuration: SQLite database (machines, hashed tokens, settings, audit…), agent binaries published by hand (not those from GitHub), startup file (for reference) | always | a few MB |
| Metrics (consistent snapshot) | option `metriques` | ~1 to 1.5 GB for 7 days |
| Logs | option `logs` | ~1 GB for 30 days |

**Not in the archive**, on purpose (space, and short-lived data):

| Content | File | After a restore |
|---|---|---|
| Traffic blocked by firewalls, failed SSH logins | `flux.db`, `flux-sortants.db` | history starts from zero |
| CrowdSec alerts and bans | `crowdsec.db` | mirador reads again what CrowdSec still has |
| Mail trace, DMARC reports | `mail-*.db` | history starts from zero |
| Agent binaries from GitHub | `versions/` | "Fetch from GitHub again" (see below) |

The settings of these features (lists, keys, servers) are in the database: they are backed up.

The archive is **encrypted** with the server's secrets key
(`/run/secrets/mirador_cle`). The key is never in the archive.

> **Keep a copy of the secrets key off the VPS** (password manager, USB
> stick). Without it, no archive can be restored, and the secrets in the
> database (SFTP, S3, later the notification channels) cannot be read.

## Weekly read-back check

- Once a week, right after a backup, mirador reads the last **local** archive back in full:
  decryption, fingerprint of every file, check of the database.
- Result in *Backups*, "Status" block. Damaged archive: critical alert "Mirador backup unreadable".
- The next archive is read back at once: if it is good, the alert closes.

<a id="relecture-des-copies-distantes"></a>

## Read-back of remote copies

- Once a month and per destination (SFTP, S3), right after a backup, mirador downloads the last copy and checks it like the
  local archive. Nothing is kept on the server, except the database during the check.
- Traffic: one download of the archive per month and per destination (some S3 providers charge for it).
- Damaged or missing copy, or wrong size: critical alert "Mirador remote copy unreadable". The next copy is read back at
  once: if it is good, the alert closes.
- **S3 key that can only write** (the safest setting): the copy cannot be read back, and no alert is sent. The page says so.
  To check one, download it with another key, then run `verifier-sauvegarde`.
- Network down: new attempt the next day, three times, then the following month. Duration: one hour at most per destination.

## Settings

By default: a backup of the configuration every night at 02:43 (UTC), 14
archives kept in the volume (`/var/lib/mirador/archives`). A time chosen in
the interface is kept in the interface's time zone: the backup runs at the
same time in summer and winter (`fuseau` field).

To change this (secrets are given in clear text and encrypted when saved;
`"***"` keeps the secret already saved):

```bash
docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf sauvegarde-reglages - <<'EOF'
{
  "actif": true,
  "heure": "02:43",
  "conserver": 14,
  "metriques": false,
  "logs": false,
  "sftp": {
    "hote": "sauvegardes.example.org:22",
    "utilisateur": "mirador",
    "dossier": "/srv/sauvegardes/mirador",
    "empreinte_hote": "SHA256:…",
    "cle_ssh": "-----BEGIN OPENSSH PRIVATE KEY-----\n…\n-----END OPENSSH PRIVATE KEY-----\n"
  }
}
EOF
```

- `empreinte_hote` is **required**: on the SFTP server,
  `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`. A different
  fingerprint = connection refused (fake server).
- The SSH key: a dedicated key, without a passphrase
  (`ssh-keygen -t ed25519 -N "" -f mirador-sauvegarde`), allowed only on
  the backup account.
- Mirador also keeps `conserver` archives on the SFTP server.

For S3 (Scaleway, OVH, AWS…), instead of `sftp` or in addition:

```json
"s3": {
  "adresse": "https://s3.fr-par.scw.cloud",
  "region": "fr-par",
  "seau": "mes-sauvegardes",
  "prefixe": "mirador/",
  "cle_acces": "SCW…",
  "secret": "…",
  "style_hote": false
}
```

- Mirador **deletes nothing** on S3: give it a key that can only
  **write** (even a compromised server will not be able to destroy the
  backups), and set the retention period with a **lifecycle rule** on the
  bucket (e.g. expiry after 30 days).
- An S3 upload is limited to 5 GiB: above that (metrics and logs
  included over a long period), use SFTP.

See the settings (secrets hidden), the history and the archives:

```bash
MS sauvegardes
```

A failing remote destination makes the backup fail (the local archive is
kept): the history shows the error, and the "backup failed or too old"
alert (step 4) will warn you.

Since 0.6.36:
- **Free space checked before starting**: the backup is refused
  ("place insuffisante…", not enough space) if less than the last archive
  × 1.2 plus 10 % of the disk is left. The failed backup alert warns you.
- **Retention before the archive**: the oldest archives are removed
  before writing the new one (never the last one), so never more than
  `conserver` archives on the disk, even during the backup.
- **SFTP**: the size of the uploaded file is compared with the local
  archive before renaming it; otherwise the upload fails and the
  temporary file is deleted.
- **"Before migration" copies** (`/var/lib/mirador/sauvegardes`): only
  the 3 most recent are kept.

## Back up now

```bash
MS sauvegarder
MS sauvegarder -metriques -logs
```

The backup is made by the running server (consistent copy, no
downtime). Measured throughput: ~280 MB/s, so a few seconds even with
metrics and logs.

Get a local archive on the VPS (it stays encrypted):

```bash
docker cp mirador-server:/var/lib/mirador/archives/mirador-20261110-024300.sauvegarde .
```

## Check an archive (without restoring anything)

```bash
docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf verifier-sauvegarde - < mirador-20261110-024300.sauvegarde
```

Decrypts everything, checks each fingerprint, then deletes the working
copy.

## Restore

Restoring is **always done into an empty volume**: it never replaces
existing data.

On a new machine (or after losing the VPS):

1. Put back `docker-compose.yml`, `config/server.conf` and **the same
   secrets key** (file of the `mirador_cle` secret).
2. Copy the archive to the machine.
3. Restore **before** the first start (the volume is still empty).
   The archive goes through standard input (`-T`): no folder to mount
   and no file permissions to set:

   ```bash
   docker compose run --rm -T mirador-server restaurer - < mirador-20261110-024300.sauvegarde
   ```

4. Start:

   ```bash
   docker compose up -d
   ```

On the same machine (damaged data): stop (`docker compose down`), change
the volume name in `docker-compose.yml` (e.g. `mirador-donnees-2`: the
old one is kept until you delete it), then steps 3 and 4.

After restoring:

- the agents carry on with their token (nothing to redo on the machines);
- *Agent updates*: a version marked "program missing" comes from GitHub and was
  not in the archive. "Fetch from GitHub again" puts it back (signature checked).
  Agents already installed do not need it to work;
- the original startup file is in
  `/var/lib/mirador/restauration/server.conf`, for comparison;
- an archive from a newer server version is refused: update the server
  first.

## What CI checks on each push

Test `TestSauvegardeRestauration`: a server receives data (machine,
token, configuration, metrics, logs); hot backup with the command; stop;
check; restore into an empty instance; restart; the token works, the
configuration, metrics and logs are found again; another key and a
non-empty folder are refused.
