# mirador-stack

[English](README.md) · **Français**

Supervision légère de machines Linux, Windows et FreeBSD, écrite en Go : métriques, logs,
alertes, notifications et tableaux de bord dans **un seul petit serveur**,
alimenté par des agents qui **n'ouvrent aucun port**.

Du homelab de 5 machines au parc d'entreprise d'environ 1 500 machines (une
seule organisation ; pas de mode multi-clients). Voir [Limites](#limites).

```
machines (mirador-agent) ──HTTPS, push──▶ mirador-server ──▶ interface web
                                          (métriques, logs,     (2FA)
                                           alertes, notifications)
```

## Pourquoi

- **Un serveur** au lieu de cinq (base de séries temporelles, logs, tableaux
  de bord, moteur d'alertes, routage des alertes). Budget mémoire par défaut :
  **< 256 Mio**.
- **Les agents n'écoutent jamais** et ne reçoivent aucune commande : leur
  configuration à distance est typée et vérifiée (pas de shell, pas de script).
- **Mises à jour signées** (Ed25519) des agents et du serveur, importées
  depuis l'interface ; la clé privée ne va jamais sur le serveur.
- **Sûr par défaut** : 2FA obligatoire, mots de passe Argon2id, CSP stricte,
  secrets et sauvegardes chiffrés, journal d'audit.

## Fonctions

- Enrôlement par jeton à usage unique, approuvé dans l'interface.
- Métriques (TSDB Prometheus, PromQL) et logs (journald, Docker, journaux
  d'événements Windows ; syslog par le collecteur du réseau local).
- Tableaux de bord modifiables, aide aux requêtes, recherche dans les logs,
  carte des flux bloqués.
- Règles d'alerte en PromQL : silences, maintenances, dépendances,
  regroupement, **mode ombre** (tout est calculé, rien n'est envoyé).
- Modèles de surveillance prêts à l'emploi (appliqués selon ce que fait
  chaque machine).
- Notifications : e-mail, Telegram, ntfy, Gotify, Discord, Slack,
  Microsoft Teams, Matrix, Pushover, webhook générique, Olvid, notifications
  du navigateur.
- Modules facultatifs (masquez ce qui ne vous sert pas) : Docker, bande
  passante, SNMP, UniFi, gestion des adresses IP (baux DHCP de dnsmasq,
  Pi-hole, ISC dhcpd, Kea), collecteur du réseau local.
- Exporteurs Prometheus (node_exporter, NUT…) lus par le collecteur du réseau local.
- Sondes : HTTP(S), TCP, ping et DNS, depuis le serveur (vue de
  l'extérieur) ou un collecteur du réseau local ; échéance des certificats
  TLS ; services trouvés sur le réseau local proposés en sondes en un clic.
- Matériel : cartes de gestion des serveurs (iDRAC, iLO, Supermicro,
  XClarity… en Redfish ou IPMI, lecture seule), Proxmox Backup Server
  (dernière sauvegarde de chaque VM / conteneur, place des datastores).
- Zone « inhabituel pour cette heure-ci » et repères de changements
  (mises à jour, redémarrages) sur les courbes.
- Page de statut publique (applications, disponibilité sur 90 jours,
  incidents).
- Connexion unique (OpenID Connect) et comptes limités à un site ou à un
  groupe.
- `mirador-agent -diagnostic` : dit pourquoi une machine n'envoie plus
  (DNS, pare-feu, certificat, token, heure).
- Import des règles Prometheus / vmalert existantes.
- Interface en français et en anglais.

## Démarrage rapide

Il faut : une machine Linux avec Docker, un nom DNS qui pointe dessus, les
ports 443 et 9440 ouverts. Guide complet :
[docs/demarrage-rapide.md](docs/demarrage-rapide.md).

```bash
git clone https://github.com/prohand/mirador-stack.git
cd mirador-stack/deploy/demarrage-rapide
cp .env.exemple .env
nano .env                               # MIRADOR_IMAGE (version), TZ
nano server.conf                        # MIRADOR_TLS_AUTO=votre.nom.dns
mkdir -p secrets && openssl rand -base64 32 > secrets/mirador_cle
sudo chown 65532:65532 secrets/mirador_cle server.conf
sudo chmod 0400 secrets/mirador_cle server.conf
docker compose up -d
docker logs mirador-server 2>&1 | grep mirador_premier_   # jeton à usage unique
```

Puis ouvrir `https://votre.nom.dns/first-admin`, créer le premier compte
et suivre l'**assistant de premier démarrage** (langue, fuseau, ce que vous
utilisez).

Vous avez déjà un proxy inverse (Caddy, Traefik, nginx, Pangolin) ? Voir
[docs/proxy-inverse.md](docs/proxy-inverse.md). Une installation prête avec
Caddy est dans `deploy/demarrage-rapide/avec-caddy/`.

## Deux façons de l'obtenir

| | Version officielle | Votre propre version |
|---|---|---|
| Image du serveur | `ghcr.io/prohand/mirador-server:X.Y.Z` | construite depuis ce dépôt |
| Binaires des agents | Releases GitHub, signés par le projet | signés avec **votre** clé |
| Confiance | clé publique du projet | votre clé publique seulement |

Les deux sont décrites dans [docs/distribution.md](docs/distribution.md).

**Clé publique du projet** (version officielle) : chaque version est signée
avec elle. Comparer avant de la coller dans *Mises à jour des agents* :

- clé : `ZJMViusTHrxsrOiJVhiPtwyddZ+ay2FO2jDuta7b51I=`
- empreinte, telle que l'interface l'affiche : `b16dcfedb63fcc3b`

## Limites

Mesurées avec des agents simulés (600 séries et ~10 lignes de logs toutes
les 30 s chacun, plus de 70 règles d'alerte), 0 erreur à chaque mesure. Taille du
conteneur dans `.env` (`MIRADOR_MEMOIRE`, `MIRADOR_GOMEMLIMIT`,
`MIRADOR_CPUS`) :

| Machines | Mémoire utilisée (max) | CPU (moyenne) | Écrit sur disque | Conseillé `mem_limit` / `GOMEMLIMIT` / CPU |
|---|---|---|---|---|
| 50 | 157 Mo | ~1 % d'un cœur | ~1,6 Go/jour | 300m / 230MiB / 1 (défaut) |
| 200 | 397 Mo | 4 % | ~7 Go/jour | 768m / 600MiB / 1 |
| 500 | 838 Mo | 11 % | ~13 Go/jour | 1536m / 1200MiB / 1 |
| 1 500 | 2,2 Go | 32 % | ~39 Go/jour | 4g / 3200MiB / 2 |

Les tailles conseillées gardent de la marge pour l'interface, les grosses
requêtes et le compactage du stockage toutes les 2 h (absent de ces
mesures de 20 min). Grand parc : volume des données sur SSD, et
conservation réglée selon le disque (*Réglages › Conservation des
données*). Détail : `docs/archives/PROGRES-2026.md` (SPEC § 167).

Agents : Linux (toute distribution avec systemd : Debian, Ubuntu, RHEL,
Rocky, Fedora, openSUSE… ; amd64, arm64, armv7), < 30 Mio de mémoire ;
Windows (Server 2016 et plus, 10, 11 ; amd64, arm64), installé comme
service en une commande PowerShell ou par paquet MSI (GPO, Intune) ;
FreeBSD 14 et 15 (amd64, arm64). Voir [docs/agents.md](docs/agents.md).

## Documentation

| Sujet | Fichier |
|---|---|
| Démarrage rapide | [docs/demarrage-rapide.md](docs/demarrage-rapide.md) |
| Proxy inverse | [docs/proxy-inverse.md](docs/proxy-inverse.md) |
| Version officielle ou la vôtre | [docs/distribution.md](docs/distribution.md) |
| Installer les agents (Linux, Windows, MSI, en masse) | [docs/agents.md](docs/agents.md) |
| Agent Windows | [docs/windows.md](docs/windows.md) |
| Agent FreeBSD | [docs/freebsd.md](docs/freebsd.md) |
| Interface web | [docs/interface-web.md](docs/interface-web.md) |
| Administration | [docs/administration-serveur.md](docs/administration-serveur.md) |
| Sauvegarde et restauration | [docs/sauvegarde-restauration.md](docs/sauvegarde-restauration.md) |
| Notifications Olvid | [docs/olvid.md](docs/olvid.md) |
| Traduire | [docs/traduction.md](docs/traduction.md) |

## Sécurité

Mots de passe Argon2id, **2FA obligatoire**, CSRF, CSP stricte (aucun script
en ligne), verrouillage des tentatives, rôles lecture / admin, journal
d'audit. Token par machine (haché, révocable, limitable à une adresse, renouvelé
tout seul tous les 90 jours), quotas de réception. Connexion unique
(OpenID Connect) en option. Secrets et sauvegardes chiffrés. CI : tests (avec
détection des accès concurrents), fuzzing, gosec, govulncheck, vérification
des licences.

Signaler une faille : [SECURITY.md](SECURITY.md).

## Licence

mirador-stack est un logiciel libre : vous pouvez le redistribuer et le modifier
selon les termes de la GNU General Public License publiée par la Free Software
Foundation, version 3 de la licence ou (à votre choix) toute version ultérieure.
Il est distribué sans aucune garantie. Voir [LICENSE](LICENSE).

Le client gRPC Olvid généré (`internal/server/notif/olvid/pb/`) reste sous
AGPL-3.0. Composants tiers et licences : [THIRD-PARTY.md](THIRD-PARTY.md).
