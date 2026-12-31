# Backing up and restoring mirador-server

Mirador backs itself up every night. This page explains what an archive contains, how to send it to another machine,
and how to start over from it. You can set almost everything in “Settings › mirador backup”; the commands are mostly
for the day when the interface is gone.

In the examples, `MS` stands for `docker exec mirador-server /mirador-server -config /etc/mirador/server.conf`. The
other server commands are in [server-administration.md](server-administration.md).

## What is backed up

| Content | When | Size |
|---|---|---|
| The configuration: SQLite database (machines, hashed tokens, settings, audit…), agent binaries published by hand, and the startup file for reference | Always | A few MB |
| The metrics, in a consistent snapshot | With the `metriques` option | About 1 to 1.5 GB for 7 days |
| The logs | With the `logs` option | About 1 GB for 30 days |

Some data is **not in the archive**, because it takes up space and is only useful for a while. Its settings (lists,
keys, servers) are in the database, so those are backed up.

| Content | File | After a restore |
|---|---|---|
| Traffic blocked by firewalls, failed SSH logins | `flux.db`, `flux-sortants.db` | The history starts from zero |
| CrowdSec alerts and bans | `crowdsec.db` | Mirador reads again what CrowdSec still has |
| Mail trace, DMARC reports | `mail-*.db` | The history starts from zero |
| Agent binaries from GitHub | `versions/` | One click on “Fetch from GitHub again” brings them back, see [Restore](#restore) |

The archive is **encrypted** with the server's secrets key (`/run/secrets/mirador_cle`). That key is never in the
archive.

> **Keep a copy of the secrets key off the VPS**, in a password manager or on a USB stick. Without it, no archive can be
> restored, and the secrets in the database (SFTP, S3, notification channels) can't be read.

<a id="weekly-read-back-check"></a>
## Checking the local archive

Once a week, right after a backup, Mirador reads the latest **local** archive in full to make sure it can be used. It
decrypts it, verifies the fingerprint of every file and checks the database.

The result is shown in “Settings › mirador backup”, in the “Status” block. If the archive is damaged, you get the
critical alert “Mirador backup unreadable”. The next archive is then checked as soon as it is made, and the alert
closes if that one is good.

<a id="relecture-des-copies-distantes"></a><a id="read-back-of-remote-copies"></a>
## Checking the remote copies

Once a month and for each destination (SFTP, S3), Mirador downloads the latest copy right after a backup and checks it
like the local archive. Nothing stays on the server, except the database during the check. A check takes at most one
hour per destination. This means one full download of the archive per month and per destination, which some S3
providers charge for.

If the copy is damaged, missing or the wrong size, you get the critical alert “Mirador remote copy unreadable”. The
next copy is checked at once, and the alert closes if that one is good.

Two situations prevent the check without raising an alert:

- **The S3 key can only write.** This is the safest setting, and the page tells you that the copy isn't checked. To
  check one from time to time, download it with another key, then run `verifier-sauvegarde`.
- **The network is down.** Mirador tries again the next day, three times in a row, then waits until the following
  month.

## Settings

Out of the box, you get a backup of the configuration every night at 02:43 (UTC), and the last 14 archives stay in the
volume, in `/var/lib/mirador/archives`. A time chosen in the interface follows the interface's time zone, so the
backup runs at the same time in summer and winter. That time zone is stored in the `fuseau` field.

You can set everything from the command line. Give the secrets in clear text, they are encrypted when saved. Write
`"***"` to keep a secret that is already saved.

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

### Copy over SFTP

- `empreinte_hote` is **required**. To get it, run `ssh-keygen -lf /etc/ssh/ssh_host_ecdsa_key.pub` on the SFTP
  server. If the fingerprint doesn't match, Mirador refuses the connection: this is what protects it from a fake
  server.
- For `cle_ssh`, create a key just for this, without a passphrase
  (`ssh-keygen -t ecdsa -b 384 -N "" -f mirador-sauvegarde`), and allow it only on the backup account.
- The number of archives to keep (`conserver`) also applies to the SFTP server.

After the upload, Mirador compares the size of the file with the local archive before giving it its final name. If
they differ, the upload counts as failed and the temporary file is deleted.

### Copy to S3

Scaleway, OVH, AWS and others are all set up the same way, instead of `sftp` or in addition to it:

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

Mirador **deletes nothing** on S3. Give it a key that can only **write**: even if the server is compromised, your
backups can't be destroyed. To limit how many you keep, set a **lifecycle rule** on the bucket, for example expiry
after 30 days.

An S3 upload is limited to 5 GiB. If your archive is larger than that, with metrics and logs over a long period, use
SFTP.

### Keeping an eye on backups

This command shows the settings (secrets hidden), the history and the archives:

```bash
MS sauvegardes
```

If a remote copy fails, the whole backup is recorded as failed, but the local archive is kept. The history gives the
error, and an alert warns you. Another alert is sent when the last successful backup is too old.

### Disk space

Mirador checks the free space before it starts. It needs at least 1.2 times the size of the last archive, plus 10 % of
the disk. Otherwise the backup is refused with the message “place insuffisante…” (not enough space), and the failed
backup alert warns you.

The oldest archives are deleted before the new one is written, and the latest one is never touched. So there are never
more than `conserver` archives on the disk, even during a backup.

Before changing its database during an update, the server also keeps a copy of it in `/var/lib/mirador/sauvegardes`.
Only the 3 most recent copies stay.

## Back up now

You may want a backup right before you work on the server, for example. The second command adds the metrics and the
logs.

```bash
MS sauvegarder
MS sauvegarder -metriques -logs
```

The running server makes the copy, without stopping. Even with metrics and logs, it takes a few seconds.

To get an archive out of the volume, copy it to the VPS. It stays encrypted.

```bash
docker cp mirador-server:/var/lib/mirador/archives/mirador-20261110-024300.sauvegarde .
```

<a id="check-an-archive-without-restoring-anything"></a>
## Check an archive

This command decrypts the whole archive and checks every fingerprint, then deletes its working copy. It doesn't
restore anything.

```bash
docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf verifier-sauvegarde - < mirador-20261110-024300.sauvegarde
```

## Restore

A restore is **always done into an empty volume**, so it can never replace existing data.

On a new machine, or after losing the VPS:

1. Put back `docker-compose.yml`, `config/server.conf` and **the same secrets key**, that is, the file of the
   `mirador_cle` secret.
2. Copy the archive to the machine.
3. Restore **before** the first start, while the volume is still empty. With `-T`, the archive goes through standard
   input, so you have no folder to mount and no file permissions to set.

   ```bash
   docker compose run --rm -T mirador-server restaurer - < mirador-20261110-024300.sauvegarde
   ```

4. Start the server:

   ```bash
   docker compose up -d
   ```

If you stay on the same machine because its data is damaged, stop the server with `docker compose down`. Then change
the volume name in `docker-compose.yml`, for example to `mirador-donnees-2`, and carry on with steps 3 and 4. The old
volume stays there until you delete it.

An archive made by a newer version of the server is refused: update the server first.

Once the server is running again:

- The agents carry on with their token, so there is nothing to redo on the machines.
- In “Agent updates”, a version marked “program missing” came from GitHub and wasn't in the archive. Click “Fetch from
  GitHub again”: Mirador downloads it again and checks its signature. Agents that are already installed don't need it
  to work.
- The original startup file is in `/var/lib/mirador/restauration/server.conf`, if you want to compare.

<a id="what-ci-checks-on-each-push"></a>
## The automatic test

Every time Mirador's code changes, the `TestSauvegardeRestauration` test goes through a complete restore. It backs up
a running server with the command, stops it, checks the archive, restores it into an empty instance and starts again.
A machine's token must still work, and the configuration, metrics and logs must be there. It also checks that a
different key and a non-empty folder are refused.
