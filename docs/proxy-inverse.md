# mirador-server derrière un proxy inverse

Le proxy fait le HTTPS ; mirador écoute en clair sur le réseau Docker, sans
port publié. Deux noms (ou deux ports) **séparés** :

| Usage | Exemple | Vers | Contenu |
|---|---|---|---|
| Interface | `mirador.example.org` | `mirador-server:9441` | tout |
| Agents | `agents.mirador.example.org` | `mirador-server:9440` | seulement `/api/agent/` et `/sante` |

Règles communes :

- `MIRADOR_PROXY` (fichier `server.conf`) = **adresse du proxy vue depuis
  le conteneur** (ou un petit réseau qui ne contient que lui). mirador ne
  croit `X-Forwarded-For` que venant de là ; l'interface refuse tout accès
  direct (403 « accès direct refusé »). Si toute l'interface répond 403, la
  valeur est fausse : le journal donne l'adresse vue (`connexion directe
  refusée`, `ip=…`).
- L'écoute des agents (9440) suit la même règle : seulement le proxy et la
  machine elle-même (403 sinon). Pour des agents qui la joignent en direct
  sans passer par le proxy : `MIRADOR_AGENTS_SEULEMENT_PROXY=non`.
- Le proxy doit transmettre `Host` (contrôle d'origine des formulaires) et
  poser `X-Forwarded-For` avec l'adresse réelle du client.
- Taille des requêtes : 8 Mo pour les agents, 32 Mo pour
  `/updates/publish` (interface), 2 Mo ailleurs suffisent.
- Délai de lecture : 600 s pour les agents (téléchargement des mises à jour).

## Caddy

Prêt à l'emploi : `deploy/demarrage-rapide/avec-caddy/` (compose, Caddyfile,
server.conf). Caddy obtient les certificats seul (ports 80 et 443).

```bash
cd deploy/demarrage-rapide/avec-caddy
cp .env.exemple .env      # MIRADOR_IMAGE, MIRADOR_DOMAINE, MIRADOR_DOMAINE_AGENTS, TZ
mkdir -p secrets && openssl rand -base64 32 > secrets/mirador_cle
sudo chown 65532:65532 secrets/mirador_cle server.conf
sudo chmod 0400 secrets/mirador_cle server.conf
docker compose up -d
```

Le sous-réseau `172.31.250.0/29` doit être libre ; sinon le changer dans
`docker-compose.yml` **et** `MIRADOR_PROXY`.

Caddy déjà en place ailleurs : reprendre les deux blocs du `Caddyfile`, et
mettre son adresse dans `MIRADOR_PROXY`.

## Traefik

mirador et Traefik sur un réseau Docker dédié (ex. `proxy`, sous-réseau
`172.31.251.0/29`, Traefik en `172.31.251.2`) ; `MIRADOR_PROXY=172.31.251.2`.

Étiquettes du service `mirador-server` (à ajouter au compose) :

```yaml
    labels:
      traefik.enable: "true"
      # Interface
      traefik.http.routers.mirador.rule: Host(`mirador.example.org`)
      traefik.http.routers.mirador.entrypoints: websecure
      traefik.http.routers.mirador.tls.certresolver: letsencrypt
      traefik.http.routers.mirador.service: mirador
      traefik.http.services.mirador.loadbalancer.server.port: "9441"
      # Agents : seulement leur API
      traefik.http.routers.mirador-agents.rule: Host(`agents.mirador.example.org`) && (PathPrefix(`/api/agent/`) || Path(`/sante`))
      traefik.http.routers.mirador-agents.entrypoints: websecure
      traefik.http.routers.mirador-agents.tls.certresolver: letsencrypt
      traefik.http.routers.mirador-agents.service: mirador-agents
      traefik.http.services.mirador-agents.loadbalancer.server.port: "9440"
```

- `certresolver` : le nom du résolveur ACME de **votre** Traefik.
- Traefik transmet `Host` et `X-Forwarded-For` par défaut.

## nginx

Vhost de l'interface : [interface-web.md § 2](interface-web.md#2-nginx-vhost-de-la-console).
Vhost des agents (exemple, remplacer `INGESTION` par le nom choisi) :

```nginx
# Contexte http (ex. /etc/nginx/conf.d/mirador.conf) : limite de débit.
limit_req_zone $binary_remote_addr zone=mirador_ingestion:1m rate=20r/s;

server {
  listen 443 ssl;
  listen [::]:443 ssl;
  http2 on;
  server_name INGESTION;                       # nom choisi pour les agents
  ssl_certificate     /etc/letsencrypt/live/INGESTION/fullchain.pem;
  ssl_certificate_key /etc/letsencrypt/live/INGESTION/privkey.pem;
  ssl_protocols TLSv1.2 TLSv1.3;
  server_tokens off;

  # Facultatif : adresses autorisées (le token reste vérifié par mirador).
  # allow 203.0.113.0/24;
  # deny  all;

  location /api/agent/ {
    limit_req zone=mirador_ingestion burst=50 nodelay;
    proxy_pass         http://172.30.0.20:9440;
    proxy_http_version 1.1;
    proxy_set_header   Host $host;
    proxy_set_header   X-Forwarded-For $remote_addr;
    proxy_set_header   Connection "";
    client_max_body_size 8m;
    proxy_read_timeout 600s;                    # mises à jour de l'agent
  }
  location = /sante { proxy_pass http://172.30.0.20:9440; }
  location / { return 404; }
}
```

Dans ces exemples, mirador est joint par son adresse fixe (`172.30.0.20`)
et `MIRADOR_PROXY` est la passerelle du réseau Docker (nginx sur l'hôte).

## Pangolin (tunnel, sans port ouvert chez vous)

Guide complet : [pangolin.md](pangolin.md).

## CrowdSec AppSec : exclure l'API des agents

Depuis CrowdSec 1.8.3, l'AppSec écrit « unable to decompress request body
(snappy) » à chaque envoi de métriques : il ne connaît pas ce format. Rien n'est
bloqué, mais ses logs se remplissent. La liste blanche et les hooks de CrowdSec
n'y changent rien (le message part avant) : exclure l'API des agents **dans le
proxy**.

- **Traefik** : plugin `crowdsec-bouncer-traefik-plugin` 1.8.2 ou plus ; dans le
  middleware CrowdSec, au même niveau que `crowdsecAppsecEnabled` :

  ```yaml
  crowdsecAppsecExcludedLocations:
    - agents.mirador.example.org/api/agent/
  ```

- **nginx** : dans le vhost des agents seulement :

  ```nginx
  location /api/agent/ {
    set $crowdsec_disable_appsec 1;
    # … le reste sans changement
  }
  ```

- **Ne jamais exclure l'interface.** Les bannissements d'adresses restent actifs
  (sauf Traefik avec `crowdsecMode: appsec`, qui ne les lit jamais).

## Vérifier

```bash
curl -s https://mirador.example.org/sante                       # {"etat":"ok"}
curl -s -o /dev/null -w '%{http_code}\n' -X POST https://agents.mirador.example.org/api/agent/v1/metrics   # 401
curl -s -o /dev/null -w '%{http_code}\n' https://agents.mirador.example.org/login                         # 404
```

401 sans token : la requête atteint bien mirador. 404 sur `/login` côté
agents : l'interface n'y est pas exposée.
