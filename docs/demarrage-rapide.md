# Démarrage rapide

mirador-server seul, avec **HTTPS intégré** (Let's Encrypt). Environ 10
minutes. Fichiers : `deploy/demarrage-rapide/`.

Autres installations :

- derrière Caddy, Traefik, nginx ou Pangolin : [proxy-inverse.md](proxy-inverse.md) ;
- votre propre version et votre clé de signature : [distribution.md](distribution.md) ;
- réseau local seulement, sans nom public : votre certificat (PKI
  d'entreprise) ou une autorité ACME interne, voir [§ 6](#6-réseau-local-seulement-ou-pki-dentreprise) ;
- à côté d'une supervision existante : [migration/](migration/README.md).

## 1. Ce qu'il faut

- Une machine Linux avec Docker et Docker Compose (x86-64 ou arm64).
- Un nom DNS qui pointe dessus, ex. `mirador.example.org`.
- Ports ouverts depuis les machines et depuis votre poste :
  - **443** : interface web, et vérification du certificat par Let's Encrypt ;
  - **9440** : agents.
- Mémoire : 300 Mo jusqu'à ~50 machines ; au-delà, voir le README (Limites).

## 2. Fichiers

```bash
git clone https://github.com/prohand/mirador-stack.git
cd mirador-stack/deploy/demarrage-rapide
cp .env.exemple .env
```

Dans `.env` :

- `MIRADOR_IMAGE` : l'image du serveur avec une **version figée**, ex.
  `ghcr.io/prohand/mirador-server:1.2.3` (voir la page Releases) ;
- `TZ` : votre fuseau, ex. `Europe/Paris`.

Dans `server.conf` : `MIRADOR_TLS_AUTO=` votre nom DNS.

## 3. Clé secrète

```bash
mkdir -p secrets && openssl rand -base64 32 > secrets/mirador_cle
sudo chown 65532:65532 secrets/mirador_cle server.conf
sudo chmod 0400 secrets/mirador_cle server.conf
```

Le serveur tourne en utilisateur 65532 (pas root) : il doit pouvoir lire
les deux fichiers.

> **Copiez tout de suite `secrets/mirador_cle` en lieu sûr** (gestionnaire
> de mots de passe). Elle chiffre les secrets enregistrés et les
> sauvegardes : sans elle, aucune sauvegarde ne se restaure.

## 4. Démarrage

```bash
docker compose up -d
sleep 30 && docker compose ps
```

Attendu : `healthy`. Le premier démarrage obtient le certificat (quelques
secondes). Sinon :

```bash
docker compose logs --tail 30 mirador-server
```

- `certificat TLS automatique indisponible` : le nom DNS ne pointe pas ici,
  ou le port 443 n'est pas joignable depuis Internet.
- `permission denied` sur `server.conf` ou `mirador_cle` : refaire l'étape 3.

## 5. Premier compte et assistant

```bash
docker logs mirador-server 2>&1 | grep mirador_premier_
```

Ouvrir `https://mirador.example.org/first-admin`, coller le jeton, choisir
un nom et un mot de passe (12 caractères au moins), puis régler la 2FA avec
une application (Aegis, FreeOTP, 1Password…).

L'**assistant de premier démarrage** s'ouvre :

1. langue et fuseau ;
2. adresses : l'interface (`https://mirador.example.org`) et les agents
   (`https://mirador.example.org:9440`) ;
3. ce que vous utilisez (Docker, SNMP, UniFi, bande passante, adresses
   IP…) : le reste est masqué des menus, et peut être réaffiché
   (*Réglages › Interface › Modules affichés*) ;
4. alertes prêtes à l'emploi (conseillé) ;
5. la suite : ajouter une machine, ou régler les notifications.

Les alertes démarrent en **mode ombre** : elles sont calculées et listées,
rien n'est envoyé. À couper une fois un canal de notification vérifié
(*Réglages › Notifications*).

## 6. Réseau local seulement, ou PKI d'entreprise

Les agents n'acceptent que du HTTPS avec un certificat de confiance
(magasin du système).

- **Autorité ACME interne** (step-ca, Smallstep…) : garder
  `MIRADOR_TLS_AUTO` et ajouter `MIRADOR_TLS_AUTO_ACME=https://…/directory`.
- **Fichiers de certificat** : retirer `MIRADOR_TLS_AUTO`, régler
  `MIRADOR_TLS_CERTIFICAT` et `MIRADOR_TLS_CLE`, et monter les fichiers en
  lecture seule dans `docker-compose.yml` (lisibles par l'utilisateur 65532).
- **Anciens Windows** (Server 2016/2019, Windows 10) : le serveur n'accepte
  que TLS 1.3 ; cocher Sécurité › Accès › Accepter TLS 1.2 dans l'interface
  (ou `MIRADOR_TLS_12=oui` dans `server.conf`) pour accepter aussi TLS 1.2
  (suites sûres seulement), voir [windows.md](windows.md).
- Autorité interne : installer son certificat sur chaque machine avant
  l'agent (`/usr/local/share/ca-certificates/` puis
  `update-ca-certificates` sur Debian / Ubuntu).

## 7. Ajouter des machines

*Machines › Ajouter une machine* : la page donne deux lignes à coller en
root sur la machine. L'agent se télécharge depuis le serveur, vérifie son
empreinte, puis demande à être approuvé : *Machines › À approuver*
(bouton **Approuver**).

Beaucoup de machines (jeton de déploiement, MSI par GPO ou Intune, Ansible) :
[agents.md](agents.md#installation-en-masse).

## 8. Mises à jour et sauvegardes

- Serveur : changer la version dans `.env`, puis `docker compose up -d`. Ou
  depuis l'interface, avec le petit service `mirador-maj-serveur` sur l'hôte
  (*Réglages › Mise à jour du serveur*, voir
  [administration-serveur.md](administration-serveur.md)).
- Agents : *Mises à jour des agents* dans l'interface (versions signées).
- Sauvegardes : quotidiennes, chiffrées, dans le volume des données. Les
  copier hors de la machine (*Réglages › Sauvegardes* ;
  [sauvegarde-restauration.md](sauvegarde-restauration.md)).
