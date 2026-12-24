# mirador-server behind a reverse proxy

The proxy does HTTPS; mirador listens in clear text on the Docker network,
with no published port. Two **separate** names (or ports):

| Use | Example | To | Content |
|---|---|---|---|
| Interface | `mirador.example.org` | `mirador-server:9441` | everything |
| Agents | `agents.mirador.example.org` | `mirador-server:9440` | only `/api/agent/` and `/sante` |

Common rules:

- `MIRADOR_PROXY` (`server.conf`) = **the proxy's address as seen from the
  container** (or a small network holding only it). mirador trusts
  `X-Forwarded-For` only from there; the interface refuses direct access
  (403). If the whole interface answers 403, the value is wrong: the server
  log shows the address seen (`connexion directe refusée`, `ip=…`).
- The agent listener (9440) follows the same rule: only the proxy and the
  host itself (403 otherwise). For agents that reach it directly, without
  the proxy: `MIRADOR_AGENTS_SEULEMENT_PROXY=non`.
- The proxy must pass `Host` (form origin check) and set `X-Forwarded-For`
  to the real client address.
- Request size: 8 MB for agents, 32 MB for `/updates/publish` (interface),
  2 MB elsewhere.
- Read timeout: 600 s for agents (update downloads).

## Caddy

Ready to use: `deploy/demarrage-rapide/avec-caddy/` (compose, Caddyfile,
server.conf). Caddy gets the certificates itself (ports 80 and 443).

```bash
cd deploy/demarrage-rapide/avec-caddy
cp .env.exemple .env      # MIRADOR_IMAGE, MIRADOR_DOMAINE, MIRADOR_DOMAINE_AGENTS, TZ
mkdir -p secrets && openssl rand -base64 32 > secrets/mirador_cle
sudo chown 65532:65532 secrets/mirador_cle server.conf
sudo chmod 0400 secrets/mirador_cle server.conf
docker compose up -d
```

Subnet `172.31.250.0/29` must be free; otherwise change it in
`docker-compose.yml` **and** `MIRADOR_PROXY`.

Caddy already running elsewhere: copy the two blocks of the `Caddyfile`, and
put its address in `MIRADOR_PROXY`.

## Traefik

mirador and Traefik on a dedicated Docker network (e.g. `proxy`, subnet
`172.31.251.0/29`, Traefik at `172.31.251.2`); `MIRADOR_PROXY=172.31.251.2`.

Labels of the `mirador-server` service:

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

`certresolver`: the name of the ACME resolver of **your** Traefik. Traefik
passes `Host` and `X-Forwarded-For` by default.

## nginx

Interface virtual host: [interface-web.md § 2](../interface-web.md#2-nginx-vhost-de-la-console)
(French). Agents virtual host: example in
[proxy-inverse.md › nginx](../proxy-inverse.md#nginx) (French; the
nginx block itself needs no translation).
In those examples mirador has a fixed address (`172.30.0.20`) and
`MIRADOR_PROXY` is the Docker network gateway (nginx on the host).

## Pangolin (tunnel, no open port at home)

Full guide (French): [pangolin.md](../pangolin.md).

## CrowdSec AppSec: exclude the agents' API

Since CrowdSec 1.8.3, AppSec logs “unable to decompress request body (snappy)”
each time metrics are sent: it does not know this format. Nothing is blocked,
but its logs fill up. CrowdSec allowlists and hooks do not help (the message
comes before them): exclude the agents' API **in the proxy**.

- **Traefik**: `crowdsec-bouncer-traefik-plugin` 1.8.2 or later; in the CrowdSec
  middleware, at the same level as `crowdsecAppsecEnabled`:

  ```yaml
  crowdsecAppsecExcludedLocations:
    - agents.mirador.example.org/api/agent/
  ```

- **nginx**: in the agents virtual host only:

  ```nginx
  location /api/agent/ {
    set $crowdsec_disable_appsec 1;
    # … the rest unchanged
  }
  ```

- **Never exclude the interface.** Address bans stay active (except Traefik with
  `crowdsecMode: appsec`, which never reads them).

## Check

```bash
curl -s https://mirador.example.org/sante                       # {"etat":"ok"}
curl -s -o /dev/null -w '%{http_code}\n' -X POST https://agents.mirador.example.org/api/agent/v1/metrics   # 401
curl -s -o /dev/null -w '%{http_code}\n' https://agents.mirador.example.org/login                         # 404
```

401 without a token: the request reaches mirador. 404 for `/login` on the
agents name: the interface is not exposed there.
