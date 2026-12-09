# Official build or your own build

Two ways to get mirador. They do not mix: an installation only trusts the
public keys set in its interface.

| | 1. Official build | 2a. Your GitHub fork | 2b. Without GitHub |
|---|---|---|---|
| Server image | `ghcr.io/prohand/mirador-server:X.Y.Z` | `ghcr.io/YOU/mirador-server:X.Y.Z` | `docker build` at home |
| Agents | Releases of `prohand/mirador-stack` | Releases of your fork | `make agent` |
| Signature | project key (CI) | **your** key (your fork's CI) | **your** key, on your workstation |
| Updates from the interface | yes | yes (set the repository) | agents: yes (manual upload); server: by hand |

## 1. Official build

1. `.env`: `MIRADOR_IMAGE=ghcr.io/prohand/mirador-server:X.Y.Z` (fixed
   version, see the repository's Releases page).
2. Project public key: file `mirador-cle-publique.txt` of the Release.
   Check its fingerprint against the one published below, then paste it in
   *Agent updates › Public signing key*.
3. New versions: *Agent updates › Import from GitHub*
   (`vX.Y.Z`); server: *Settings › Server update*, or change the version
   then `docker compose pull && docker compose up -d`.

Fingerprint of the official key: *to be published by the maintainer* (shown
by the interface once pasted, and by `mirador-release cle`).

## 2a. Your GitHub fork (your own signing CI)

1. Fork the repository.
2. Create your key on a trusted workstation: `mirador-release cle` →
   `cle-mirador.json` (encrypted with a passphrase) and the **public** key.
   Keep a copy elsewhere: a lost key cannot be recovered.
3. In the fork, *Settings › Environments*: environment `signature` (tags
   `v*` only), secrets `MIRADOR_CLE_SIGNATURE` (content of
   `cle-mirador.json`) and `MIRADOR_PHRASE`.
4. Publish a version: *Actions › Release › Run workflow*. Image
   `ghcr.io/YOU/mirador-server`, signed binaries and `mirador-cle-publique.txt`
   in the Release.
5. Interface: *Agent updates* › **GitHub repository** = `YOU/mirador-stack`,
   and your public key.
6. Server updates from the interface:
   `installer-maj-serveur.sh --depot YOU/mirador-stack …`.

A private repository gives private images: `docker login ghcr.io` with a
token limited to `read:packages`.

## 2b. Without GitHub

On a machine with Go and Docker, from a copy of the repository:

```bash
# Server (image)
docker build -f deploy/serveur/Dockerfile --build-arg VERSION=1.2.3 -t mirador-server:1.2.3 .
# Agents and signing tool
make agent release VERSION=1.2.3
```

`.env`: `MIRADOR_IMAGE=mirador-server:1.2.3` (or your internal registry).

Sign the agents on your workstation (never on the server):

```bash
dist/mirador-release-linux-amd64 cle            # once
dist/mirador-release-linux-amd64 signer -cle cle-mirador.json -version 1.2.3 -arch amd64 dist/mirador-agent-linux-amd64
```

Then in the interface: public key (*Agent updates › Public signing key*)
and *Publish a version manually* (binary + manifest).

The built image embeds the agent of the same version: new machines install
it straight from the server, without GitHub.

## What never changes

- The private key **never** goes to the server; the server only verifies.
- An agent refuses a version whose signature matches no key in
  `/etc/mirador-agent/cles-publiques.txt` (written by the install script).
