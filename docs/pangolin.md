# mirador-server derrière Pangolin

Ce guide est à suivre **par vous**, sur le serveur. Rien n'est fait à distance.
Il remplace nginx par **Pangolin** (Traefik + tunnel Newt) devant mirador.

Toutes les valeurs de ce guide sont **fictives** : domaines en `exemple.fr`,
réseaux Docker `172.28.x.x`, adresses publiques de documentation
(`203.0.113.x`, `198.51.100.x`, `2001:db8::`). Remplacez-les par les vôtres.

Collez-moi les sorties marquées 📋 dans une nouvelle session.

## 1. Le principe

```
Internet ─▶ Traefik (Pangolin) ─▶ Newt ─▶ mirador-server ◀─▶ mirador-olvid
                                    └─ réseau « mirador » ─┘└─ réseau « olvid » ─┘
```

- **Deux ressources séparées** dans Pangolin, à ne jamais croiser :
  - console (interface web) : `console.exemple.fr` → port **9441** ;
  - ingestion (agents, collecteur, Proxmox, OPNsense) : `ingestion.exemple.fr` → port **9440**.
- mirador ne croit l'en-tête `X-Forwarded-For` que si la connexion vient de
  l'adresse déclarée dans `MIRADOR_PROXY` (ici : Newt). La console refuse
  tout ce qui ne vient pas de cette adresse (403 « accès direct refusé »).
- **Aucun port publié** par mirador ni par Olvid.
- Olvid est sur un réseau à part : Newt, exposé à Internet, ne peut pas le joindre.

Adresses utilisées dans ce guide :

| Élément | Réseau | Adresse |
|---|---|---|
| Newt | `mirador` | `172.28.10.2` (fixe) |
| mirador-server | `mirador` | `172.28.10.20` (fixe) |
| mirador-server | `mirador_olvid` | automatique |
| mirador-olvid | `mirador_olvid` | automatique |

## 2. Réseau `mirador` (une seule fois)

Il est partagé par **deux** fichiers compose (mirador et Pangolin) : il est
donc créé à la main et déclaré `external: true` des deux côtés.

```bash
docker network create --driver bridge --subnet 172.28.10.0/24 --gateway 172.28.10.1 --ip-range 172.28.10.128/25 mirador
```

- `.2` à `.127` : adresses fixes, choisies par vous (Newt, mirador-server).
- `.128` à `.254` (`--ip-range`) : adresses données par Docker. Sans cette
  plage, un autre conteneur peut prendre l'adresse fixe de mirador-server,
  qui refuse alors de démarrer.

Pourquoi `external: true` :

- un `docker compose down` de mirador ne supprime pas le réseau sous Newt ;
- Pangolin peut démarrer même si mirador n'a jamais été lancé ;
- les réglages du réseau sont à un seul endroit (la commande ci-dessus).

Avec `external: true`, le compose ne doit **rien** dire d'autre sur ce réseau
(ni `driver`, ni `ipam`, ni `enable_ipv6`) : selon la version de Compose,
ces options sont ignorées ou le fichier est refusé.

## 3. Compose de mirador (`/opt/mirador/docker-compose.yml`)

```yaml
# SPDX-License-Identifier: GPL-3.0-or-later
#
# mirador-server derrière Pangolin (Newt), réseau Docker dédié « mirador ».
# Aucun port publié : Newt (172.28.10.2) joint le conteneur par son IP fixe.
#
# Avant le premier lancement (dans le dossier de ce fichier) :
#   docker network create --driver bridge --subnet 172.28.10.0/24 \
#     --gateway 172.28.10.1 --ip-range 172.28.10.128/25 mirador
#   mkdir -p config secrets
#   openssl rand -base64 32 > secrets/mirador_cle && chmod 0400 secrets/mirador_cle
#   chown 65532:65532 secrets/mirador_cle
#   cp server.conf.exemple config/server.conf   (MIRADOR_PROXY=172.28.10.2)

name: mirador

services:
  mirador-server:
    image: ${MIRADOR_IMAGE:?MIRADOR_IMAGE manquant dans .env}
    container_name: mirador-server
    restart: unless-stopped
    # Arrêt propre : laisse le temps d'écrire les logs en cours
    # (10 s par défaut : jusqu'à 30 s de logs perdus).
    stop_grace_period: 30s
    user: "65532:65532"
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    mem_limit: 300m
    cpus: 1.0
    pids_limit: 200
    environment:
      TZ: Europe/Paris
      GOMEMLIMIT: 230MiB
      GOGC: "50"
    volumes:
      - mirador-donnees:/var/lib/mirador
      - ./config/server.conf:/etc/mirador/server.conf:ro
      - ./maj:/var/lib/mirador-maj
      - ./maj-etat:/var/lib/mirador-maj-etat:ro
    secrets: [mirador_cle]
    logging:
      options: { max-size: "10m", max-file: "3" }
    networks:
      mirador:
        ipv4_address: 172.28.10.20
      # Réseau privé avec Olvid : Newt n'y est pas.
      olvid: {}

  mirador-olvid:
    image: olvid/bot-daemon:2.0.1@sha256:1d8a70f49894a406e3e021ccffde46d48a5c2add58a99ff9e6bf8c683292a25f
    container_name: mirador-olvid
    profiles: [olvid]
    restart: unless-stopped
    entrypoint:
      - /bin/sh
      - -c
      - '[ -n "$$OLVID_ADMIN_CLIENT_KEY_CLI" ] || { echo "OLVID_ADMIN_CLIENT_KEY_CLI vide" >&2; exit 1; }; exec ./daemon.sh "$$@"'
      - daemon.sh
    environment:
      OLVID_ADMIN_CLIENT_KEY_CLI: ${OLVID_ADMIN_CLIENT_KEY_CLI:-}
      JAVA_TOOL_OPTIONS: "-Xmx128m"
      # Sans TZ, le daemon écrit ses heures en UTC (1 h de décalage avec
      # les logs de mirador en hiver).
      TZ: Europe/Paris
    volumes:
      - olvid-donnees:/daemon/data
      - olvid-sauvegardes:/daemon/backups
    mem_limit: 512m
    cpus: 1.0
    pids_limit: 300
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    logging:
      options: { max-size: "10m", max-file: "3" }
    # Seulement le réseau privé : injoignable depuis Newt et Pangolin.
    networks: [olvid]

volumes:
  mirador-donnees:
  olvid-donnees:
  olvid-sauvegardes:

secrets:
  mirador_cle:
    file: ./secrets/mirador_cle

networks:
  mirador:
    external: true   # créé à la main (section 2)
  # Réseau privé mirador-server <-> Olvid. Créé par ce compose : lui seul
  # l'utilise. Pas « internal » : Olvid doit joindre ses serveurs sur Internet.
  olvid:
    driver: bridge
    ipam:
      config:
        - subnet: 172.28.11.0/24
```

Vérifier que `172.28.11.0/24` est libre avant le premier lancement :

```bash
docker network ls -q | xargs docker network inspect --format '{{.Name}} {{range .IPAM.Config}}{{.Subnet}}{{end}}'
```

## 4. `config/server.conf`

```
MIRADOR_ECOUTE_AGENTS=0.0.0.0:9440
MIRADOR_ECOUTE_INTERFACE=0.0.0.0:9441
MIRADOR_DONNEES=/var/lib/mirador
MIRADOR_FICHIER_CLE=/run/secrets/mirador_cle
MIRADOR_PROXY=172.28.10.2
```

- `MIRADOR_PROXY` : **l'adresse de Newt seule**, jamais le `/24`. Sinon,
  n'importe quel conteneur du réseau pourrait se faire passer pour un autre
  client (fausse IP dans `X-Forwarded-For`).
- Si Newt tourne sur l'hôte (hors Docker), mettre la passerelle du réseau
  (`172.28.10.1`).
- Si Pangolin est sur la **même machine** et sans Newt, c'est le conteneur
  `gerbil` qu'il faut brancher sur le réseau `mirador` (Traefik vit dans son
  espace réseau), et c'est son adresse qui va dans `MIRADOR_PROXY`.

## 5. Newt, dans le compose de Pangolin

```yaml
services:
  newt:
    image: fosrl/newt:X.Y.Z   # version fixe, jamais « latest »
    restart: unless-stopped
    depends_on:
      pangolin:
        condition: service_healthy
      gerbil:
        condition: service_started
    environment:
      - PANGOLIN_ENDPOINT=https://pangolin.exemple.fr
      - NEWT_ID=${NEWT_ID:?}
      - NEWT_SECRET=${NEWT_SECRET:?}
      - TZ=Europe/Paris
    networks:
      pangolin: {}
      mirador:
        ipv4_address: 172.28.10.2

networks:
  # ... réseaux déjà déclarés par Pangolin
  mirador:
    external: true
```

Identifiants de Newt dans un `.env` à côté de ce compose, **jamais** dans
le compose lui-même :

```bash
printf 'NEWT_ID=...\nNEWT_SECRET=...\n' > .env && chmod 600 .env
```

Si un secret Newt a été affiché ou copié quelque part (capture, message,
dépôt) : le régénérer dans Pangolin (identifiants du site), puis mettre à
jour le `.env`.

## 6. Ressources dans Pangolin

Les noms des menus peuvent changer selon la version de Pangolin.

### Console : `console.exemple.fr` → `172.28.10.20:9441`

- HTTPS activé.
- **Authentification Pangolin (SSO) activée** : elle s'ajoute au mot de
  passe et à la 2FA de mirador.
- **En-tête Host personnalisé : vide.** mirador a besoin du vrai nom de
  domaine (contrôle d'origine des formulaires, passkeys).
- Règles, si vous le voulez : vos adresses ou votre pays seulement.
- Page de statut publique (si utilisée) : règle « toujours autoriser » sur
  les chemins `/statut/*` et `/statut.css`.

### Ingestion : `ingestion.exemple.fr` → `172.28.10.20:9440`

- Les agents ne savent pas passer le SSO de Pangolin. Garder le SSO activé,
  et ajouter une règle « **toujours autoriser** » par adresse ou bloc
  d'émetteurs : agents, collecteur, Proxmox, OPNsense. Exemples :
  `203.0.113.10`, `198.51.100.0/24`, `2001:db8:42::/48`.
- Les autres tombent sur la page de connexion de Pangolin.
- **Adresse publique qui change** (box d'un fournisseur grand public) : la
  règle casse à chaque changement. Désactiver alors le SSO **sur cette
  ressource seulement** (jamais sur la console) : l'ingestion reste protégée
  par le token de chaque machine, sa liste d'adresses (mettre le bloc du
  fournisseur), les limites de débit et de taille de mirador.
- La **liste de blocage** passe aussi par cette ressource
  (`/api/agent/blocklist/`) : une adresse qui la lit (VPS, OPNsense) doit
  donc être autorisée ici, comme un agent.
- Symptômes d'un agent bloqué par Pangolin (rien dans les logs de mirador) :
  `HTTP 401`, « réponse trop grosse » (page de connexion reçue à la place
  de la réponse), et `curl https://ingestion.exemple.fr/sante` qui répond
  `401` au lieu de `200`. Avant la création de la ressource :
  `tls: unrecognized name`.
- Dans mirador, remplir aussi la **liste d'adresses autorisées** de chaque
  machine (Machines › la machine) : le token ne marche que depuis ces adresses.
- Pas de limite de taille à régler : mirador borne lui-même les corps
  (32 Mio pour les agents, 1 Mio pour la console).

### Contrôle de santé (« Health check ») des deux ressources

Pangolin retire une cible en mauvaise santé : les visiteurs reçoivent alors
une erreur 503. Ses réglages d'origine la retirent au premier contrôle raté,
donc à chaque mise à jour de mirador, et il arrive qu'il ne la remette pas.

À régler sur la console **et** sur l'ingestion (Newt 1.12 ou plus récent) :

| Onglet | Réglage | Valeur |
|---|---|---|
| Stratégie | | TCP |
| Connexion | Port | `9441` pour la console, `9440` pour l'ingestion |
| Connexion | Délai d'attente | 5 |
| Avancé | Intervalle de santé | 15 |
| Avancé | Seuil de non-santé | 10 |
| Avancé | Intervalle malsain | 5 |
| Avancé | Seuil de santé | 1 |

- La cible n'est retirée qu'après 2 à 3 minutes de panne. Une mise à jour
  coupe mirador moins longtemps (25 secondes environ).
- **Pas de HTTP sur `/sante`** : cette page répond 503 quand le disque est
  plein. Pangolin couperait la console au moment où elle sert le plus.
- Avec une seule cible, le contrôle peut aussi rester désactivé : Pangolin
  n'a pas d'autre cible à proposer.

## 7. Traefik (fichiers de Pangolin)

- Dans `traefik_config.yml`, l'entrée `websecure` ne doit **pas** avoir
  `forwardedHeaders.insecure: true` ni de `trustedIPs` (sauf un CDN devant,
  avec ses blocs d'adresses). Traefik met alors l'adresse réelle du client
  en dernier dans `X-Forwarded-For`, et mirador lit la dernière.
- HSTS : mirador ne l'envoie que s'il fait le TLS lui-même. L'ajouter dans
  Traefik :

  ```yaml
  # dynamic_config.yml
  http:
    middlewares:
      securite-entetes:
        headers:
          stsSeconds: 31536000
          stsIncludeSubdomains: true
  ```

  ```yaml
  # traefik_config.yml
  entryPoints:
    websecure:
      http:
        middlewares:
          - securite-entetes@file
  ```

- Facultatif : le bouncer CrowdSec de Pangolin. Le scénario
  `deploy/crowdsec/mirador-bf.yaml` reste valable, car mirador écrit la
  vraie IP du client dans ses logs.

### CrowdSec AppSec : exclure l'API des agents

Depuis CrowdSec 1.8.3, l'AppSec essaie de décompresser le corps des requêtes.
Il ne connaît pas snappy, le format des métriques (Prometheus *remote write*),
et écrit à chaque envoi :

```
unable to decompress request body (snappy): …, inspecting it as-is
```

- **Rien n'est bloqué** : la requête est analysée telle quelle, les métriques
  arrivent. Seuls les logs de CrowdSec se remplissent.
- La liste blanche et les hooks de CrowdSec n'y changent rien : le message part
  avant. Il faut exclure l'API des agents **dans le proxy**.
- Il faut le plugin `crowdsec-bouncer-traefik-plugin` **1.8.2 ou plus**. Dans le
  middleware CrowdSec, au même niveau que `crowdsecAppsecEnabled` :

  ```yaml
  crowdsecAppsecEnabled: true
  crowdsecAppsecExcludedLocations:
    - ingestion.exemple.fr/api/agent/
  ```

- Toujours écrire le domaine : `/api/agent/` seul vaudrait pour tous vos sites.
- **Ne jamais exclure la console** (`console.exemple.fr`) : elle garde l'AppSec.
- Les bannissements d'adresses restent actifs sur l'API des agents (sauf avec
  `crowdsecMode: appsec`, qui ne les lit jamais), et mirador vérifie toujours le
  token de chaque machine.

## 8. Lancement

```bash
cd /opt/mirador && docker compose --profile olvid up -d
```

**Toujours avec `--profile olvid`.** Un `up -d` sans le profil recrée
mirador-server sans Olvid : le canal passe « en panne » au bout de
3 vérifications (3 min), et revient 3 vérifications réussies après le
retour d'Olvid. Prévoir ces quelques minutes à chaque changement de
réseau, de préférence à un moment calme.

## 9. Vérifications 📋

Qui est sur quel réseau :

```bash
docker network inspect mirador --format '{{range .Containers}}{{.Name}} {{.IPv4Address}}{{"\n"}}{{end}}'
```

Attendu : Newt et mirador-server seulement, **pas** Olvid.

```bash
docker network inspect mirador_olvid --format '{{range .Containers}}{{.Name}} {{.IPv4Address}}{{"\n"}}{{end}}'
```

Attendu : mirador-server et mirador-olvid seulement.

Olvid injoignable depuis le réseau de Newt, par son nom puis par son
adresse (prendre celle donnée par la commande précédente) :

```bash
docker run --rm --network mirador busybox nc -zv -w 3 mirador-olvid 50051
```

```bash
docker run --rm --network mirador busybox nc -zv -w 3 172.28.11.3 50051
```

Attendu : `bad address`, puis `timed out`. Jamais `open`.

Olvid joignable depuis son réseau :

```bash
docker run --rm --network mirador_olvid busybox nc -zv -w 3 mirador-olvid 50051
```

Attendu : `open`. Ensuite : `docker rmi busybox`.

Console refusée en direct depuis un autre conteneur :

```bash
docker run --rm --network mirador curlimages/curl -s -o /dev/null -w '%{http_code}\n' http://172.28.10.20:9441/
```

Attendu : `403`.

`MIRADOR_PROXY` juste :

```bash
docker logs mirador-server 2>&1 | grep "connexion directe refusée"
```

Attendu : rien (sauf les essais ci-dessus). Si toute la console répond 403,
l'adresse donnée par ces lignes (`ip=…`) est celle à mettre dans
`MIRADOR_PROXY`.

En-têtes de sécurité et vraie IP :

```bash
curl -sI https://console.exemple.fr/connexion | grep -iE '^HTTP|strict-transport|content-security'
```

```bash
curl -s -H 'X-Forwarded-For: 192.0.2.99' https://console.exemple.fr/connexion -o /dev/null
```

Puis, dans Audit : c'est votre vraie adresse qui apparaît, ni `192.0.2.99`
ni l'adresse de Newt.

Canal Olvid :

```bash
docker logs --since 10m mirador-server 2>&1 | grep -i "canal de notification"
```

Puis Réglages › Notifications › Olvid › message de test.

## 10. Pièges connus

- **Heures** : sans `TZ`, Olvid et `docker inspect` donnent l'heure en UTC,
  mirador en heure de Paris. Un écart d'une heure n'est pas une panne.
- **`docker logs` d'Olvid** : toujours avec `2>&1`, sinon les lignes de
  démarrage (sur la sortie d'erreur) passent à côté du `grep`.
- **Message de test réussi mais canal encore « en panne »** : normal. Le
  test ne compte pas ; il faut 3 vérifications réussies de suite (une par
  minute) pour le retour.
- **Changement de domaine de la console** : les passkeys sont liées à
  l'ancien domaine et sont à recréer. Garder un code de secours à la main.
- **Changement de domaine d'ingestion** : changer l'adresse d'ingestion
  dans Réglages **avant** de couper l'ancien accès, sinon les agents
  perdent le serveur.
- Ne pas laisser l'ancien accès nginx ouvert en parallèle.
- **Erreur 503 qui reste après une mise à jour**, alors que `docker ps`
  montre mirador « healthy » : Pangolin n'a pas remis la cible. La ressource
  est « En mauvaise santé » dans sa liste, et cette commande affiche `0` en
  face d'elle (nombre de cibles en service) :

  ```bash
  docker exec pangolin curl -s http://localhost:3001/api/v1/traefik-config | python3 -c 'import json,sys; [print(n, len(s.get("loadBalancer",{}).get("servers",[]))) for n,s in json.load(sys.stdin)["http"]["services"].items()]'
  ```

  Relancer Newt la remet en service (`newt` : le nom de votre conteneur).
  Les sites qui passent par lui sont coupés quelques secondes :

  ```bash
  docker restart newt
  ```

  Ensuite, régler le contrôle de santé (partie 6).

## 11. Modèle de menaces

| Menace | Protection |
|---|---|
| Fausse IP dans `X-Forwarded-For` | en-tête lu seulement depuis l'adresse exacte de Newt (`MIRADOR_PROXY`, pas un `/24`) |
| Conteneur voisin qui contourne Pangolin | console : 403 hors Newt ; ingestion : token + liste d'adresses par machine |
| Newt ou Pangolin compromis | n'atteint pas Olvid (réseau à part, vérifié par nom et par adresse) ; console protégée par mot de passe + 2FA |
| Secret Newt divulgué | `.env` en `chmod 600`, régénération dans Pangolin |
| Image Newt modifiée en amont | version fixe, jamais `latest` |
| Attaque de la page de connexion | SSO Pangolin devant, verrouillage par IP de mirador, CrowdSec facultatif |
| Agent volé ou token copié | token refusé hors de la liste d'adresses de la machine (403, écrit au journal) |
| Interception | HTTPS jusqu'à Traefik, HSTS ; ensuite tunnel WireGuard (Newt) puis réseau Docker local |
