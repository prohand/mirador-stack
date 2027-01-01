# Official build or your own build

You can install the version published by the project, or build and sign your own. The two don't mix: an installation
only trusts the public keys set in its interface.

The table helps you choose. The official build suits most installations.

| | 1. Official build | 2a. Your GitHub fork | 2b. Without GitHub |
|---|---|---|---|
| Server image | `ghcr.io/prohand/mirador-server:X.Y.Z` | `ghcr.io/YOU/mirador-server:X.Y.Z` | `docker build` on your side |
| Agents | Releases of `prohand/mirador-stack` | Releases of your fork | `make agent` |
| Signature | Project key, by the CI | **Your** key, by your fork's CI | **Your** key, on your workstation |
| Updates from the interface | Yes | Yes, once the repository is set | Agents: yes, by publishing them manually. Server: by hand |

## 1. Official build

You use the image and the agents published by the project, and check its key once.

1. In `.env`, write `MIRADOR_IMAGE=ghcr.io/prohand/mirador-server:X.Y.Z` with a fixed version. The repository's
   Releases page shows the latest one.
2. Get the project's public key, in the `mirador-cle-publique.txt` file of the Release. Compare its fingerprint with
   the one given below, then paste the key in “Agent updates › Public signing key”.

The fingerprint of the official key is `b16dcfedb63fcc3b`. The interface shows it once the key is pasted.

When a new version comes out, get the one for the agents in “Agent updates”, on the “Import from GitHub” card
(`vX.Y.Z`). For the server, use “Settings › Server update”, or change the version in `.env` and run
`docker compose pull && docker compose up -d`.

<a id="2a-your-github-fork-your-own-signing-ci"></a>
## 2a. Your GitHub fork

Your fork's CI builds the image and the agents, and signs them with your key.

1. Fork the repository.
2. Create your key on a trusted workstation with `mirador-release cle`. You get `cle-mirador.json`, encrypted with a
   passphrase, and the command shows the **public** key and its fingerprint. Keep a copy of the file and the
   passphrase somewhere other than that workstation: a lost key can't be recovered.
3. In the fork, open “Settings › Environments” and create the `signature` environment, limited to `v*` tags. Add two
   secrets to it: `MIRADOR_CLE_SIGNATURE`, with the content of `cle-mirador.json`, and `MIRADOR_PHRASE`, with the
   passphrase.
4. Publish a version with “Actions › Release › Run workflow”. You get the `ghcr.io/YOU/mirador-server` image and, in
   the Release, the signed binaries and `mirador-cle-publique.txt`.
5. In the Mirador interface, on the “Agent updates” page, set “GitHub repository” to `YOU/mirador-stack` and paste
   your public key.
6. To update the server from the interface, install the update service with
   `installer-maj-serveur.sh --depot YOU/mirador-stack …`.

If your repository is private, so are its images. In that case, log the server in with `docker login ghcr.io` and a
token limited to `read:packages`.

## 2b. Without GitHub

You build everything yourself, on a machine with Go and Docker, from a copy of the repository:

```bash
# Server (image)
docker build -f deploy/serveur/Dockerfile --build-arg VERSION=1.2.3 -t mirador-server:1.2.3 .
# Agents and signing tool
make agent release VERSION=1.2.3
```

Then write `MIRADOR_IMAGE=mirador-server:1.2.3` in `.env`, or the address of your internal registry.

Sign the agents on your workstation, never on the server:

```bash
dist/mirador-release-linux-amd64 cle            # once
dist/mirador-release-linux-amd64 signer -cle cle-mirador.json -version 1.2.3 -arch amd64 dist/mirador-agent-linux-amd64
```

In the interface, paste your public key in “Agent updates › Public signing key”. Then open “Publish a version
manually” and upload the binary with its manifest.

The image you just built contains the agent of the same version. New machines install it straight from your server,
without going through GitHub.

<a id="nouvelle-cle"></a>
## 2c. The new signing key

During 2027, the current key (Ed25519) will be replaced by a double key, ECDSA P-384 and ML-DSA, which also resists a
future quantum computer. With the official versions, you have nothing to create: follow [the help](help.md#nouvelle-cle).
If you sign your own versions, first create the key on your workstation:

```bash
dist/mirador-release-linux-amd64 cle-double
```

You get `cle-mirador-double.json`, encrypted with a passphrase, and `cle-mirador-double.publique.txt`, the public key.
Keep a copy of the first one and of the passphrase somewhere other than that workstation.

**With GitHub**, add two secrets to the `signature` environment, next to the first two:

- `MIRADOR_CLE_DOUBLE`, with the whole content of `cle-mirador-double.json` (it starts with a brace), not the content of
  the `.publique.txt` file. Otherwise, publishing stops and says so.
- `MIRADOR_PHRASE_DOUBLE`, with its passphrase.

From the next version on, the CI signs both ways and adds `mirador-nouvelle-cle.json` to the Release. Without these
secrets, nothing changes.

**Without GitHub**, add the new signatures after `signer`, then have the current key announce the new one, once:

```bash
dist/mirador-release-linux-amd64 signer-double -cle cle-mirador-double.json \
  dist/mirador-agent-linux-amd64.manifeste.json dist/mirador-agent-linux-amd64
```

```bash
dist/mirador-release-linux-amd64 annoncer-cle -cle cle-mirador.json cle-mirador-double.publique.txt
```

Then paste `mirador-nouvelle-cle.json` in the interface. Once your machines have this key, always sign both ways: they
refuse a version signed with the old key only.

## What never changes

In all three cases, two rules protect your machines:

- The private key **never** goes to the server, which only verifies signatures.
- An agent refuses any version whose signature doesn't match one of the keys in
  `/etc/mirador-agent/cles-publiques.txt`. The install script writes that file.
