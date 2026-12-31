# Version officielle ou votre propre version

Vous pouvez installer la version publiée par le projet, ou construire et signer la vôtre. Les deux ne se mélangent
pas : une installation ne fait confiance qu'aux clés publiques réglées dans son interface.

Le tableau aide à choisir. La version officielle convient à la plupart des installations.

| | 1. Version officielle | 2a. Votre fork GitHub | 2b. Sans GitHub |
|---|---|---|---|
| Image du serveur | `ghcr.io/prohand/mirador-server:X.Y.Z` | `ghcr.io/VOUS/mirador-server:X.Y.Z` | `docker build` chez vous |
| Agents | Releases de `prohand/mirador-stack` | Releases de votre fork | `make agent` |
| Signature | Clé du projet, par la CI | **Votre** clé, par la CI de votre fork | **Votre** clé, sur votre poste |
| Mises à jour depuis l'interface | Oui | Oui, après avoir réglé le dépôt | Agents : oui, en publiant à la main. Serveur : à la main |

## 1. Version officielle

Vous utilisez l'image et les agents publiés par le projet, et vous vérifiez une fois sa clé.

1. Dans `.env`, écrivez `MIRADOR_IMAGE=ghcr.io/prohand/mirador-server:X.Y.Z` avec une version figée. La page Releases
   du dépôt donne la dernière.
2. Récupérez la clé publique du projet, dans le fichier `mirador-cle-publique.txt` de la Release. Comparez son
   empreinte avec celle donnée ci-dessous, puis collez la clé dans « Mises à jour des agents › Clé publique de
   signature ».

L'empreinte de la clé officielle est `b16dcfedb63fcc3b`. L'interface l'affiche une fois la clé collée.

Quand une nouvelle version sort, prenez celle des agents dans « Mises à jour des agents », carte « Importer depuis
GitHub » (`vX.Y.Z`). Pour le serveur, passez par « Réglages › Mise à jour du serveur », ou changez la version dans
`.env` puis lancez `docker compose pull && docker compose up -d`.

<a id="2a-votre-fork-github-ci-de-signature-à-vous"></a>
## 2a. Votre fork GitHub

La CI de votre fork construit l'image et les agents, et les signe avec votre clé.

1. Forkez le dépôt.
2. Créez votre clé sur un poste de confiance avec `mirador-release cle`. Vous obtenez `cle-mirador.json`, chiffré par
   une phrase de passe, et la commande affiche la clé **publique** et son empreinte. Gardez une copie du fichier et de
   la phrase ailleurs que sur ce poste : une clé perdue ne se retrouve pas.
3. Dans le fork, ouvrez « Settings › Environments » et créez l'environnement `signature`, limité aux tags `v*`.
   Ajoutez-y deux secrets : `MIRADOR_CLE_SIGNATURE`, avec le contenu de `cle-mirador.json`, et `MIRADOR_PHRASE`, avec
   la phrase de passe. Le détail est dans
   [administration-serveur.md](administration-serveur.md#une-seule-fois--la-clé).
4. Publiez une version avec « Actions › Release › Run workflow ». Vous obtenez l'image `ghcr.io/VOUS/mirador-server`
   et, dans la Release, les programmes signés et `mirador-cle-publique.txt`.
5. Dans l'interface de Mirador, page « Mises à jour des agents », réglez « Dépôt GitHub » sur `VOUS/mirador-stack` et
   collez votre clé publique.
6. Pour mettre à jour le serveur depuis l'interface, installez le service de mise à jour avec
   `installer-maj-serveur.sh --depot VOUS/mirador-stack …`.

Si votre dépôt est privé, ses images le sont aussi. Connectez alors le serveur avec `docker login ghcr.io` et un jeton
limité à `read:packages`.

## 2b. Sans GitHub

Vous construisez tout vous-même, sur une machine avec Go et Docker, depuis une copie du dépôt :

```bash
# Serveur (image)
docker build -f deploy/serveur/Dockerfile --build-arg VERSION=1.2.3 -t mirador-server:1.2.3 .
# Agents et outil de signature
make agent release VERSION=1.2.3
```

Dans `.env`, écrivez ensuite `MIRADOR_IMAGE=mirador-server:1.2.3`, ou l'adresse de votre registre interne.

Signez les agents sur votre poste, jamais sur le serveur :

```bash
dist/mirador-release-linux-amd64 cle            # une seule fois
dist/mirador-release-linux-amd64 signer -cle cle-mirador.json -version 1.2.3 -arch amd64 dist/mirador-agent-linux-amd64
```

Dans l'interface, collez votre clé publique dans « Mises à jour des agents › Clé publique de signature ». Ouvrez
ensuite « Publier une version à la main » et envoyez le programme avec son manifeste. Le détail est dans
[administration-serveur.md](administration-serveur.md#sans-github-à-la-main).

L'image que vous venez de construire contient l'agent de la même version. Les nouvelles machines l'installent
directement depuis votre serveur, sans passer par GitHub.

## 2c. La nouvelle clé de signature

La clé actuelle (Ed25519) sera remplacée courant 2027 par une clé double, ECDSA P-384 et ML-DSA, qui résiste aussi à
un futur ordinateur quantique. Mirador sait déjà la créer et lire ses signatures :

```bash
dist/mirador-release-linux-amd64 cle-double
```

Vous obtenez `cle-mirador-double.json`, chiffré par une phrase de passe, et `cle-mirador-double.publique.txt`, la clé
publique. Gardez le premier hors ligne, avec une copie ailleurs.

Les machines la reçoivent par un document signé avec la clé actuelle : voir
[l'aide](aide.md#nouvelle-cle). La CI ne signe pas encore avec la nouvelle clé : ne la posez pas à la main sur une
machine, elle refuserait toutes les versions.

## Ce qui ne change pas

Dans les trois cas, deux règles protègent vos machines :

- La clé privée ne va **jamais** sur le serveur, qui se contente de vérifier les signatures.
- Un agent refuse toute version dont la signature ne correspond pas à l'une des clés de
  `/etc/mirador-agent/cles-publiques.txt`. C'est le script d'installation qui écrit ce fichier.
