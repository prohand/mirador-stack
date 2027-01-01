# mirador-server derrière un proxy inverse

Si vous avez déjà un proxy inverse, c'est lui qui s'occupe du HTTPS. Mirador écoute alors en clair sur le réseau
Docker, et aucun de ses ports n'est publié. Il vous faut deux noms **séparés** (ou deux ports), un pour l'interface et
un pour les agents :

| Usage | Exemple | Vers | Ce qui passe |
|---|---|---|---|
| Interface | `mirador.example.org` | `mirador-server:9441` | Tout |
| Agents | `agents.mirador.example.org` | `mirador-server:9440` | Seulement `/api/agent/` et `/sante` |

Quel que soit le proxy, le point à ne pas rater est `MIRADOR_PROXY`, dans `server.conf`. Écrivez-y **l'adresse du
proxy vue depuis le conteneur**, ou un petit réseau qui ne contient que lui. Mirador ne croit l'en-tête
`X-Forwarded-For` que s'il vient de là, et son interface refuse tout accès direct avec une erreur 403 « accès direct
refusé ».

> **Toute l'interface répond 403 ?**
>
> La valeur de `MIRADOR_PROXY` est fausse. Cherchez `connexion directe refusée` dans le journal du serveur : l'adresse
> qu'il a vue est écrite juste à côté, dans `ip=…`.

L'écoute des agents, sur le port 9440, suit la même règle : seuls le proxy et la machine elle-même sont acceptés, les
autres reçoivent un 403. Si vos agents la joignent en direct, sans passer par le proxy, réglez
`MIRADOR_AGENTS_SEULEMENT_PROXY=non`.

Le proxy doit aussi respecter ces quelques points :

- Il transmet `Host`, qui sert à contrôler l'origine des formulaires, et met dans `X-Forwarded-For` l'adresse réelle
  du client.
- Il accepte des requêtes de 8 Mo pour les agents et de 32 Mo pour `/updates/publish`, dans l'interface. 2 Mo
  suffisent partout ailleurs.
- Il attend jusqu'à 600 s en lecture pour les agents, le temps qu'ils téléchargent leurs mises à jour.

## Caddy

Le dossier `deploy/demarrage-rapide/avec-caddy/` contient tout ce qu'il faut : le compose, le `Caddyfile` et le
`server.conf`. Caddy obtient les certificats tout seul, avec les ports 80 et 443.

```bash
cd deploy/demarrage-rapide/avec-caddy
cp .env.exemple .env      # MIRADOR_IMAGE, MIRADOR_DOMAINE, MIRADOR_DOMAINE_AGENTS, TZ
mkdir -p secrets && openssl rand -base64 32 > secrets/mirador_cle
sudo chown 65532:65532 secrets/mirador_cle server.conf
sudo chmod 0400 secrets/mirador_cle server.conf
docker compose up -d
```

Le sous-réseau `172.31.250.0/29` doit être libre chez vous. S'il ne l'est pas, changez-le dans `docker-compose.yml`
**et** dans `MIRADOR_PROXY`.

Si vous avez déjà un Caddy ailleurs, reprenez les deux blocs du `Caddyfile` et mettez l'adresse de ce Caddy dans
`MIRADOR_PROXY`.

## Traefik

Mettez Mirador et Traefik sur un réseau Docker dédié. Dans cet exemple, il s'appelle `proxy`, son sous-réseau est
`172.31.251.0/29` et Traefik y a l'adresse `172.31.251.2`, ce qui donne `MIRADOR_PROXY=172.31.251.2`.

Ajoutez ces étiquettes au service `mirador-server` de votre compose :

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

Dans `certresolver`, écrivez le nom du résolveur ACME de **votre** Traefik. Pour `Host` et `X-Forwarded-For`, il n'y a
rien à régler : Traefik les transmet par défaut.

## nginx

Le vhost de l'interface est dans [interface-web.md](interface-web.md#2-nginx-vhost-de-la-console). Voici celui des
agents, où vous remplacez `INGESTION` par le nom que vous avez choisi :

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

Dans ces exemples, nginx est installé sur l'hôte. Il joint Mirador par son adresse fixe, `172.30.0.20`, et
`MIRADOR_PROXY` est la passerelle du réseau Docker.

Gardez `http2 on` pour l'interface. Sans HTTP/2, un navigateur n'ouvre que 6 connexions par site, et chaque page en
direct en garde deux : avec trois fenêtres en direct, la suivante ne s'ouvre plus.

<a id="pangolin-tunnel-sans-port-ouvert-chez-vous"></a>
## Pangolin

Pangolin passe par un tunnel : vous n'ouvrez aucun port chez vous. L'installation a son propre guide,
[pangolin.md](pangolin.md).

## CrowdSec AppSec : exclure l'API des agents

Si l'AppSec de CrowdSec inspecte le trafic de vos agents, ses logs se remplissent de messages « unable to decompress
request body (snappy) ». Depuis sa version 1.8.3, il en écrit un à chaque envoi de métriques, parce qu'il ne connaît
pas ce format. Rien n'est bloqué. La liste blanche et les hooks de CrowdSec n'y changent rien, car le message part
avant eux : il faut exclure l'API des agents **dans le proxy**.

- **Traefik** : il faut le plugin `crowdsec-bouncer-traefik-plugin` en version 1.8.2 ou plus. Dans le middleware
  CrowdSec, au même niveau que `crowdsecAppsecEnabled`, écrivez :

  ```yaml
  crowdsecAppsecExcludedLocations:
    - agents.mirador.example.org/api/agent/
  ```

- **nginx** : dans le vhost des agents, et seulement là, écrivez :

  ```nginx
  location /api/agent/ {
    set $crowdsec_disable_appsec 1;
    # … le reste sans changement
  }
  ```

**N'excluez jamais l'interface.** Les bannissements d'adresses restent actifs malgré l'exclusion, sauf avec Traefik en
`crowdsecMode: appsec`, qui ne les lit jamais.

## Vérifier

Trois requêtes suffisent pour savoir si tout est branché comme il faut. La réponse attendue est écrite au bout de
chaque ligne.

```bash
curl -s https://mirador.example.org/sante                       # {"etat":"ok"}
curl -s -o /dev/null -w '%{http_code}\n' -X POST https://agents.mirador.example.org/api/agent/v1/metrics   # 401
curl -s -o /dev/null -w '%{http_code}\n' https://agents.mirador.example.org/login                         # 404
```

Le 401 est normal : la requête n'a pas de jeton, mais elle a bien atteint Mirador. Le 404 sur `/login` montre que
l'interface n'est pas exposée sur le nom des agents.
