# Version officielle ou votre propre version

Deux façons d'obtenir mirador. Elles ne se mélangent pas : une installation
ne fait confiance qu'aux clés publiques réglées dans son interface.

| | 1. Version officielle | 2a. Votre fork GitHub | 2b. Sans GitHub |
|---|---|---|---|
| Image du serveur | `ghcr.io/prohand/mirador-server:X.Y.Z` | `ghcr.io/VOUS/mirador-server:X.Y.Z` | `docker build` chez vous |
| Agents | Releases de `prohand/mirador-stack` | Releases de votre fork | `make agent` |
| Signature | clé du projet (CI) | **votre** clé (CI de votre fork) | **votre** clé, sur votre poste |
| Mises à jour depuis l'interface | oui | oui (régler le dépôt) | agents : oui (publication à la main) ; serveur : à la main |

## 1. Version officielle

1. `.env` : `MIRADOR_IMAGE=ghcr.io/prohand/mirador-server:X.Y.Z` (version
   figée, voir la page Releases du dépôt).
2. Clé publique du projet : fichier `mirador-cle-publique.txt` de la
   Release. Vérifier son empreinte avec celle publiée ci-dessous, puis la
   coller dans *Mises à jour des agents › Clé publique de signature*.
3. Nouvelles versions : *Mises à jour des agents › Importer une version
   signée depuis GitHub* (`vX.Y.Z`) ; serveur : *Réglages › Mise à jour du
   serveur* ou `docker compose pull && docker compose up -d` après avoir
   changé la version.

Empreinte de la clé officielle : *à publier par le mainteneur* (affichée
par l'interface après collage, et par `mirador-release cle`).

## 2a. Votre fork GitHub (CI de signature à vous)

1. Forker le dépôt.
2. Créer votre clé sur un poste de confiance :
   `mirador-release cle` → `cle-mirador.json` (chiffré par une phrase) et la
   clé **publique**. Garder une copie hors du poste : une clé perdue ne se
   retrouve pas.
3. Dans le fork, *Settings › Environments* : environnement `signature`
   (tags `v*` seulement), secrets `MIRADOR_CLE_SIGNATURE` (contenu de
   `cle-mirador.json`) et `MIRADOR_PHRASE`. Détail :
   [administration-serveur.md › Une seule fois : la clé](administration-serveur.md#une-seule-fois--la-clé).
4. Publier une version : *Actions › Release › Run workflow*. Image
   `ghcr.io/VOUS/mirador-server`, binaires signés et `mirador-cle-publique.txt`
   dans la Release.
5. Interface : *Mises à jour des agents* › **Dépôt GitHub** = `VOUS/mirador-stack`,
   et votre clé publique.
6. Mise à jour du serveur depuis l'interface :
   `installer-maj-serveur.sh --depot VOUS/mirador-stack …`.

Un dépôt privé donne des images privées : `docker login ghcr.io` avec un
jeton limité à `read:packages`.

## 2b. Sans GitHub

Sur une machine avec Go et Docker, depuis une copie du dépôt :

```bash
# Serveur (image)
docker build -f deploy/serveur/Dockerfile --build-arg VERSION=1.2.3 -t mirador-server:1.2.3 .
# Agents et outil de signature
make agent release VERSION=1.2.3
```

`.env` : `MIRADOR_IMAGE=mirador-server:1.2.3` (ou votre registre interne).

Signature des agents, sur votre poste (jamais sur le serveur) :

```bash
dist/mirador-release-linux-amd64 cle            # une seule fois
dist/mirador-release-linux-amd64 signer -cle cle-mirador.json -version 1.2.3 -arch amd64 dist/mirador-agent-linux-amd64
```

Puis, dans l'interface : clé publique (*Mises à jour des agents › Clé
publique de signature*) et *Publier une version à la main* (binaire +
manifeste). Détail : [administration-serveur.md › Sans GitHub](administration-serveur.md#sans-github-à-la-main).

L'image construite embarque l'agent de la même version : les nouvelles
machines l'installent directement depuis le serveur, sans GitHub.

## Ce qui ne change pas

- La clé privée ne va **jamais** sur le serveur ; le serveur vérifie
  seulement.
- Un agent refuse une version dont la signature ne correspond pas à une clé
  de `/etc/mirador-agent/cles-publiques.txt` (posé par le script
  d'installation).
