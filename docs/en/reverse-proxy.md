# mirador-server behind a reverse proxy

If you already run a reverse proxy, it takes care of HTTPS. Mirador then listens in clear text on the Docker network,
and none of its ports are published. You need two **separate** names (or ports), one for the interface and one for the
agents:

| Use | Example | To | What goes through |
|---|---|---|---|
| Interface | `mirador.example.org` | `mirador-server:9441` | Everything |
| Agents | `agents.mirador.example.org` | `mirador-server:9440` | Only `/api/agent/` and `/sante` |

Whichever proxy you use, the setting to get right is `MIRADOR_PROXY`, in `server.conf`. Set it to **the proxy's
address as seen from the container**, or to a small network that contains only the proxy. Mirador trusts the
`X-Forwarded-For` header only when it comes from there, and its interface refuses any direct access with a 403 error.

> **The whole interface answers 403?**
>
> The value of `MIRADOR_PROXY` is wrong. Look for `connexion directe refusée` in the server log: the address it saw is
> right next to it, in `ip=…`.

The agent listener, on port 9440, follows the same rule: only the proxy and the host itself are accepted, everyone
else gets a 403. If your agents reach it directly, without going through the proxy, set
`MIRADOR_AGENTS_SEULEMENT_PROXY=non`.

The proxy also has to meet these few points:

- It passes `Host`, which is used to check where forms come from, and puts the real client address in
  `X-Forwarded-For`.
- It accepts requests of 8 MB for the agents and 32 MB for `/updates/publish`, in the interface. 2 MB is enough
  everywhere else.
- It waits up to 600 s when reading for the agents, so that they have time to download their updates.

## Caddy

The `deploy/demarrage-rapide/avec-caddy/` folder has everything you need: the compose file, the `Caddyfile` and
`server.conf`. Caddy gets the certificates by itself, using ports 80 and 443.

```bash
cd deploy/demarrage-rapide/avec-caddy
cp .env.exemple .env      # MIRADOR_IMAGE, MIRADOR_DOMAINE, MIRADOR_DOMAINE_AGENTS, TZ
mkdir -p secrets && openssl rand -base64 32 > secrets/mirador_cle
sudo chown 65532:65532 secrets/mirador_cle server.conf
sudo chmod 0400 secrets/mirador_cle server.conf
docker compose up -d
```

The `172.31.250.0/29` subnet must be free on your side. If it isn't, change it in `docker-compose.yml` **and** in
`MIRADOR_PROXY`.

If you already have Caddy somewhere else, copy the two blocks of the `Caddyfile` and put that Caddy's address in
`MIRADOR_PROXY`.

## Traefik

Put Mirador and Traefik on a dedicated Docker network. In this example it is called `proxy`, its subnet is
`172.31.251.0/29` and Traefik has the address `172.31.251.2` on it, which gives `MIRADOR_PROXY=172.31.251.2`.

Add these labels to the `mirador-server` service in your compose file:

```yaml
    labels:
      traefik.enable: "true"
      # Interface
      traefik.http.routers.mirador.rule: Host(`mirador.example.org`)
      traefik.http.routers.mirador.entrypoints: websecure
      traefik.http.routers.mirador.tls.certresolver: letsencrypt
      traefik.http.routers.mirador.service: mirador
      traefik.http.services.mirador.loadbalancer.server.port: "9441"
      # Agents: their API only
      traefik.http.routers.mirador-agents.rule: Host(`agents.mirador.example.org`) && (PathPrefix(`/api/agent/`) || Path(`/sante`))
      traefik.http.routers.mirador-agents.entrypoints: websecure
      traefik.http.routers.mirador-agents.tls.certresolver: letsencrypt
      traefik.http.routers.mirador-agents.service: mirador-agents
      traefik.http.services.mirador-agents.loadbalancer.server.port: "9440"
```

In `certresolver`, write the name of the ACME resolver of **your** Traefik. There is nothing to set for `Host` and
`X-Forwarded-For`: Traefik passes them by default.

## nginx

The virtual host for the interface is in [web-interface.md](web-interface.md#2-nginx-console-vhost). Here is the one for
the agents. Replace `INGESTION` with the name you chose:

```nginx
# http context (e.g. /etc/nginx/conf.d/mirador.conf): rate limit.
limit_req_zone $binary_remote_addr zone=mirador_ingestion:1m rate=20r/s;

server {
  listen 443 ssl;
  listen [::]:443 ssl;
  http2 on;
  server_name INGESTION;                       # the name chosen for the agents
  ssl_certificate     /etc/letsencrypt/live/INGESTION/fullchain.pem;
  ssl_certificate_key /etc/letsencrypt/live/INGESTION/privkey.pem;
  ssl_protocols TLSv1.2 TLSv1.3;
  server_tokens off;

  # Optional: allowed addresses (Mirador still checks the token).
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
    proxy_read_timeout 600s;                    # agent updates
  }
  location = /sante { proxy_pass http://172.30.0.20:9440; }
  location / { return 404; }
}
```

In these examples, nginx is installed on the host. It reaches Mirador through its fixed address, `172.30.0.20`, and
`MIRADOR_PROXY` is the gateway of the Docker network.

Keep `http2 on` for the interface. Without HTTP/2, a browser opens only 6 connections per site, and each live page
keeps two of them: with three live windows, the next one doesn't open.

<a id="pangolin-tunnel-no-open-port-at-home"></a>
## Pangolin

Pangolin uses a tunnel, so you don't open any port at home. It has its own guide, in French:
[pangolin.md](../pangolin.md).

## CrowdSec AppSec: exclude the agents' API

If CrowdSec AppSec inspects the traffic of your agents, its logs fill up with “unable to decompress request body
(snappy)” messages. Since version 1.8.3, it writes one each time metrics are sent, because it doesn't know this
format. Nothing is blocked. CrowdSec allowlists and hooks don't help, because the message comes before them: you have
to exclude the agents' API **in the proxy**.

- **Traefik**: you need `crowdsec-bouncer-traefik-plugin` version 1.8.2 or later. In the CrowdSec middleware, at the
  same level as `crowdsecAppsecEnabled`, write:

  ```yaml
  crowdsecAppsecExcludedLocations:
    - agents.mirador.example.org/api/agent/
  ```

- **nginx**: in the agents virtual host, and only there, write:

  ```nginx
  location /api/agent/ {
    set $crowdsec_disable_appsec 1;
    # … the rest unchanged
  }
  ```

**Never exclude the interface.** Address bans stay active despite the exclusion, except with Traefik in
`crowdsecMode: appsec`, which never reads them.

## Check

Three requests are enough to know whether everything is connected properly. The expected answer is written at the end
of each line.

```bash
curl -s https://mirador.example.org/sante                       # {"etat":"ok"}
curl -s -o /dev/null -w '%{http_code}\n' -X POST https://agents.mirador.example.org/api/agent/v1/metrics   # 401
curl -s -o /dev/null -w '%{http_code}\n' https://agents.mirador.example.org/login                         # 404
```

The 401 is normal: the request has no token, but it did reach Mirador. The 404 for `/login` shows that the interface
isn't exposed on the agents name.
