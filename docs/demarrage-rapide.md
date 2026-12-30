# Démarrage rapide

Cette page installe le serveur Mirador avec Docker, sans rien devant lui : il s'occupe lui-même du **HTTPS**, avec un
certificat Let's Encrypt. Comptez une dizaine de minutes. Les fichiers sont dans `deploy/demarrage-rapide/`.

Pour une autre situation :

- Vous avez déjà Caddy, Traefik, nginx ou Pangolin : [proxy-inverse.md](proxy-inverse.md).
- Vous voulez construire votre propre version et la signer avec votre clé : [distribution.md](distribution.md).
- Le serveur reste sur le réseau local, sans nom public : voyez la
  [partie 6](#6-réseau-local-seulement-ou-pki-dentreprise).

## 1. Ce qu'il faut

- Une machine Linux avec Docker et Docker Compose, en x86-64 ou en arm64.
- Un nom DNS qui pointe sur cette machine, par exemple `mirador.example.org`.
- Deux ports joignables depuis vos machines et depuis votre poste : le **443** pour l'interface web, et le **9440**
  pour les agents. Let's Encrypt passe aussi par le 443 pour vérifier le certificat.
- 300 Mo de mémoire jusqu'à 50 machines environ. Au-delà, le README donne les tailles conseillées dans sa partie
  « Limites ».

## 2. Fichiers

Récupérez le dépôt, puis ouvrez les deux fichiers à adapter.

```bash
git clone https://github.com/prohand/mirador-stack.git
cd mirador-stack/deploy/demarrage-rapide
cp .env.exemple .env
nano .env
nano server.conf
```

Dans `.env`, réglez deux valeurs :

- `MIRADOR_IMAGE` est l'image du serveur. Indiquez une **version figée**, par exemple
  `ghcr.io/prohand/mirador-server:1.2.3`. La page Releases du dépôt donne la dernière.
- `TZ` est votre fuseau horaire, par exemple `Europe/Paris`.

Dans `server.conf`, écrivez votre nom DNS après `MIRADOR_TLS_AUTO=`.

## 3. Clé secrète

Cette clé chiffre les secrets enregistrés dans Mirador et les sauvegardes. Le serveur ne tourne pas en root, il
utilise le compte 65532 : c'est pourquoi les deux fichiers doivent lui appartenir.

```bash
mkdir -p secrets && openssl rand -base64 32 > secrets/mirador_cle
sudo chown 65532:65532 secrets/mirador_cle server.conf
sudo chmod 0400 secrets/mirador_cle server.conf
```

> **Copiez tout de suite `secrets/mirador_cle` en lieu sûr**, par exemple dans votre gestionnaire de mots de passe.
> Sans cette clé, aucune sauvegarde ne peut être restaurée.

## 4. Démarrage

Au premier démarrage, le serveur va chercher son certificat. Cela prend quelques secondes.

```bash
docker compose up -d
sleep 30 && docker compose ps
```

Vous devez lire `healthy` dans la colonne d'état. Sinon, regardez le journal :

```bash
docker compose logs --tail 30 mirador-server
```

Les deux causes les plus courantes :

| Message | Ce qui se passe |
|---|---|
| `certificat TLS automatique indisponible` | Le nom DNS ne pointe pas sur cette machine, ou le port 443 n'est pas joignable depuis Internet. |
| `permission denied` sur `server.conf` ou `mirador_cle` | Le serveur ne peut pas lire le fichier : refaites l'étape 3. |

## 5. Premier compte et assistant

Le serveur a écrit dans son journal un jeton qui permet de créer le premier compte.

```bash
docker logs mirador-server 2>&1 | grep mirador_premier_
```

Ouvrez `https://mirador.example.org/first-admin` et collez le jeton. Choisissez un nom et un mot de passe d'au moins
12 caractères, puis réglez la double authentification (2FA) avec une application comme Aegis, FreeOTP ou 1Password.

Un **assistant** s'ouvre ensuite. Il vous demande, dans l'ordre :

1. La langue et le fuseau horaire.
2. Les adresses de l'interface (`https://mirador.example.org`) et des agents (`https://mirador.example.org:9440`).
3. Ce que vous utilisez : Docker, SNMP, UniFi, bande passante, adresses IP… Le reste disparaît des menus, et vous
   pourrez le remettre dans « Réglages › Fonctions ».
4. Si vous voulez les alertes prêtes à l'emploi. C'est conseillé.
5. Ce que vous faites ensuite : ajouter une machine, ou régler les notifications.

Au départ, les alertes sont en **mode ombre** : Mirador les calcule et les affiche, mais n'envoie aucun message. Quand
un canal de notification fonctionne, activez l'envoi dans « Réglages › Notifications ».

## 6. Réseau local seulement, ou PKI d'entreprise

Les agents ne parlent au serveur qu'en HTTPS, et seulement si la machine fait confiance au certificat, c'est-à-dire si
l'autorité qui l'a signé est dans le magasin du système. Sans nom public, vous avez deux solutions :

- **Une autorité ACME interne** (step-ca, Smallstep…). Gardez `MIRADOR_TLS_AUTO` et ajoutez
  `MIRADOR_TLS_AUTO_ACME=https://…/directory`.
- **Vos propres fichiers de certificat.** Retirez `MIRADOR_TLS_AUTO`, réglez `MIRADOR_TLS_CERTIFICAT` et
  `MIRADOR_TLS_CLE`, puis montez les deux fichiers en lecture seule dans `docker-compose.yml`. Le compte 65532 doit
  pouvoir les lire.

Si votre autorité est interne, installez son certificat sur chaque machine avant d'y mettre l'agent. Sur Debian et
Ubuntu, copiez-le dans `/usr/local/share/ca-certificates/`, puis lancez `update-ca-certificates`.

Par défaut, le serveur n'accepte que TLS 1.3. Les **Windows plus anciens** (Server 2016 et 2019, Windows 10)
n'arrivent alors pas à télécharger l'agent. Pour eux, cochez « Accepter TLS 1.2 » dans « Sécurité › Accès », ou
écrivez `MIRADOR_TLS_12=oui` dans `server.conf`. Seules les suites sûres de TLS 1.2 sont alors acceptées. La page
[windows.md](windows.md) en dit plus.

## 7. Ajouter des machines

Dans « Machines › Ajouter une machine », Mirador vous donne deux lignes à coller en root sur la machine. L'agent se
télécharge depuis votre serveur, le script vérifie son empreinte, puis la machine demande à entrer. Il vous reste à
cliquer sur « Approuver » dans « Machines › À approuver ».

Pour installer beaucoup de machines d'un coup, avec un jeton de déploiement, un MSI par GPO ou Intune, ou Ansible,
voyez [agents.md](agents.md#installation-en-masse).

## 8. Mises à jour et sauvegardes

**Le serveur** se met à jour en changeant la version dans `.env`, puis avec `docker compose up -d`. Vous pouvez aussi
le faire depuis l'interface, dans « Réglages › Mise à jour du serveur », si vous installez sur l'hôte le petit service
`mirador-maj-serveur`. Son installation est décrite dans [administration-serveur.md](administration-serveur.md).

**Les agents** se mettent à jour depuis la page « Mises à jour des agents », avec des versions signées.

**Les sauvegardes** se font seules, chaque jour. Elles sont chiffrées, mais restent dans le volume des données. Réglez
une copie vers un autre endroit dans « Réglages › Sauvegarde de mirador ». La suite est dans
[sauvegarde-restauration.md](sauvegarde-restauration.md).
