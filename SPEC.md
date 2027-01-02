# SPEC.md — cahier des charges de mirador-stack

- Version : 1.0 — **validée par l'utilisateur le 07/11/2026** (fin de l'étape 1).
- Toute modification ultérieure est notée ici avec sa date et sa raison.
- Référence complète : `docs/BRIEF.md`. Ce document ne le répète pas : il le
  traduit en décisions, en inventaire de l'existant et en points à trancher.
- Légende : **[Décidé]** = validé par l'utilisateur ou proposé dans cette PR ;
  **[À mesurer]** = choix provisoire, confirmé ou changé après mesure ;
  **[Ouvert]** = attend une réponse (voir `PROGRES.md`).

---

## 1. Objet et périmètre

- Outil de supervision perso en Go, mode **push uniquement**, pour remplacer à terme :
  Grafana Alloy + VictoriaMetrics + VictoriaLogs + vmalert + Alertmanager + Grafana.
- Quatre binaires :
  - `mirador-agent` : sur chaque machine Linux, collecte et envoie. **N'ouvre jamais de port.**
  - `mirador-server` : sur le VPS, derrière nginx. Stockage, alertes, notifications, interface web.
  - `mirador-release` : sur le poste de l'utilisateur, signe les versions de l'agent (Ed25519).
  - `mirador-collector` (étape 6, **[Décidé]** réponse du 07/11) : sur le collecteur LAN,
    reçoit ce qui ne sait pas pousser seul et pousse vers le serveur (§ 5.3).
- Hors périmètre :
  - mise à jour du serveur par le mécanisme de mise à jour des agents ;
  - agents Docker (mis à jour par leur image) ;
  - tout ce qui ressemble à de l'exécution à distance (voir § 12) ;
  - surveillance de disponibilité des services publics (outil externe déjà
    en place) : **elle reste**, indépendante, comme second filet.

---

## 2. Parc et contraintes chiffrées (réponses du 07/11)

| Élément | Valeur |
|---|---|
| Machines | 25 aujourd'hui, 25 dans 2 ans |
| Détail | 2 Proxmox physiques, 1 OPNsense, 2 NAS Synology, 1 contrôleur UniFi (1 borne, 1 switch), plusieurs VM Linux, plusieurs VPS Ubuntu 24.04, 1 collecteur LAN (LXC) |
| arm64 | aucune (compilation arm64 gardée, non testée sur du réel) |
| Agents Linux | Debian / Ubuntu uniquement |
| Sans agent | OPNsense, Synology, UniFi (+ metric server Proxmox) |
| VPS de supervision | 4 Go RAM (3,73 Gio vus par Docker), 2 vCPU, disque 38 Go : **17 Go utilisés, 22 Go libres** (`df -h /`) |
| Conservation actuelle | 30 jours (métriques et logs) |
| Docker sur le VPS | oui (stack obs et autres services) |

### 2.1 Mesures de la stack actuelle (07/11, sur le VPS)

**RAM et CPU (instantané `docker stats`)**

| Conteneur | RAM | CPU (instantané) |
|---|---|---|
| obs-victoriametrics | 248 Mio | 26,8 % (un seul relevé, sans doute une fusion en cours) |
| obs-victorialogs | 187 Mio | 1,4 % |
| obs-grafana | 291 Mio | 1,3 % |
| obs-alertmanager | 24 Mio | 0,1 % |
| obs-vmalert | 14 Mio | 1,1 % |
| obs-vmalert-logs | 5 Mio | 0,1 % |
| **Total stack obs** | **≈ 770 Mio** | — |
| docker-socket-proxy (déjà en place) | 17,6 Mio | 0,03 % |

→ L'objectif mirador (< 256 Mio) fait ~3 fois moins que la stack actuelle.
→ Le proxy de socket Docker coûte ~18 Mio : à ajouter au budget des machines
Docker (§ 6.5).

**Métriques**

- Taille sur disque de VictoriaMetrics : **1,1 Go** pour 30 jours.
- `series/count` : **94 953 séries**. Ce chiffre compte toutes les séries vues
  sur la période (y compris celles qui ont disparu : conteneurs recréés, etc.),
  pas seulement les séries actives. Le nombre de séries actives reste à mesurer.
- Soit ~3 800 séries par machine sur 30 jours, bien plus que les 500 par agent
  prévus par le brief. Cause probable : Alloy envoie tout ce que node_exporter
  produit, alors que les règles et dashboards n'utilisent qu'une petite partie
  (§ 4.1).

**Logs sur 24 h (champ message seul, sans les labels)**

| Source (`job`) | Lignes / jour | Volume / jour |
|---|---|---|
| docker | 862 461 | 172 Mo |
| journal | 482 015 | 87 Mo |
| syslog | 52 501 | 2,9 Mo |
| loki.source.journal.system | 5 302 | 0,3 Mo |
| unifi | 98 | 14 Ko |
| **Total** | **≈ 1,40 million (≈ 16 lignes/s en moyenne)** | **≈ 262 Mo** |

- Docker = 61 % des lignes : premier poste à filtrer (quels conteneurs ? mesure
  demandée dans `PROGRES.md`).
- `loki.source.journal.system` : nom de job par défaut d'Alloy sur une machine dont
  la config ne fixe pas `job` ; le dashboard Logs l'accepte déjà. mirador
  normalisera en `journal`.
- Sur 30 jours : ~7,9 Go de texte brut, soit de l'ordre de **1 à 1,5 Go
  compressé** (zstd, rapport 5 à 8 sur des logs). Taille réelle de VictoriaLogs
  sur disque : à mesurer (`du` absent de l'image, autre commande dans `PROGRES.md`).

**Conséquences**

- Les tests de charge gardent **50 agents** (marge × 2 sur le parc réel), avec le
  nombre de séries par agent **mesuré** à l'étape 2 (et non 500 supposé).
- Le jeu de logs simulé (étape 3) reprend ce profil : ~16 lignes/s en moyenne,
  pics à × 10, 60 % Docker, ~190 octets par ligne.
- Pendant la migration, la stack actuelle (~770 Mio) et mirador tournent ensemble :
  la RAM suffit.
- **Disque** : 22 Go libres. Plafond mirador par défaut : **10 Gio** (réponse du 10/11 ; 8 Go au départ) pendant la période
  en parallèle (il reste ~14 Go de marge). Ajustable dans l'interface.

---

## 3. Analyse du dossier `reference/`

### 3.1 Contenu (après ajout des fichiers manquants)

| Fichier | Contenu |
|---|---|
| `system.yml` | 31 règles vmalert (hôtes Linux, sécurité, matériel, Docker), dont `Watchdog` |
| `equipements.yml` | 39 règles vmalert (Synology, sources muettes, OPNsense, UniFi) |
| `syslog.yml` | 1 règle d'enregistrement LogsQL : `syslog_lignes_24h{env, src_ip}` (toutes les 15 min) |
| `alertmanager.yml` | routage Telegram + heartbeat HetrixTools + 3 inhibitions |
| `telegram.tmpl` | modèle de message Telegram (HTML) |
| `obs-agent-install.sh` | installeur Alloy + 4 collecteurs « textfile » (VM, VPS) |
| `config-proxmox.alloy` | config Alloy des 2 Proxmox (+ SMART via `smartctl_exporter`) |
| `obs-collecteur-install.sh` | collecteur LAN : syslog TLS, SNMP v3, sondes TLS distantes, unpoller |
| `supervision-push-v2.md` | document d'architecture complet (VPS, nginx, Proxmox, OPNsense, Synology, UniFi, règles, déploiement) |
| `grafana/*.json` | 8 dashboards, 181 panneaux au total |

### 3.2 Corrections et constats

- **70 règles d'alerte** (31 + 39, `Watchdog` compris) **+ 1 règle
  d'enregistrement** (`syslog_lignes_24h`). Pas 72.
- **Métriques `smartctl_*`** : viennent de `smartctl_exporter` installé à la main
  sur chaque Proxmox, en root, sur `127.0.0.1:9633`, lu toutes les 120 s
  (`supervision-push-v2.md` § 6.3, `config-proxmox.alloy`). Pas sur les VPS ni les VM.
- `supervision-push-v2.md` § 11.2 décrit aussi 5 règles d'alerte LogsQL
  (`logs.yml`). **[Décidé]** Ce sont des **ajouts possibles**, pas des règles
  existantes (réponse du 07/11, sauf indication contraire). Voir § 4.6 bis.
- Les règles et dashboards utilisent du **MetricsQL** (`lag()`) et du **LogsQL** :
  l'import doit traduire, pas copier (§ 9.2).
- Valeur figée dans une règle : limite de la table d'états OPNsense `605600` →
  paramètre modifiable dans l'interface.
- Label de la machine **différent selon la source** :
  - `instance` : métriques des agents (nom choisi), SNMP (nom `--nas`), sondes TLS, UniFi ;
  - `host` : logs, Telegraf (OPNsense), metric server Proxmox ;
  - `nodename` : invités Proxmox (VM/LXC) dans le metric server.
  Voir § 4.5.
- Aucun secret réel dans `reference/` : tokens d'exemple (`T0k3n_...`), IP de
  documentation (`192.0.2.x`, `203.0.113.x`), domaine `example.org`.

---

## 4. Ce qu'il faut garder

### 4.1 Métriques système des agents (format node_exporter)

Collecteurs actifs aujourd'hui, à reproduire avec **les mêmes noms et labels** à
l'étape 2 (pour que dashboards et règles actuels marchent) :

- `cpu`, `stat`, `loadavg`, `pressure` (PSI), `meminfo`, `vmstat`
- `filesystem`, `diskstats`, `filefd`
- `netdev`, `netstat`
- `systemd` (avec `node_systemd_service_restart_total`)
- `hwmon` (+ `thermal_zone` sur les Proxmox), `uname`, `time`, `os`

Filtres actuels, gardés comme **valeurs par défaut** (réglables plus tard) :

- Points de montage exclus : `/dev`, `/proc`, `/sys`, `/run/credentials/*`,
  `/var/lib/docker/*`, `/var/lib/containers/*`, `/var/lib/lxcfs/*`.
- Types de FS exclus : autofs, binfmt_misc, bpf, cgroup, cgroup2, configfs, debugfs,
  devpts, devtmpfs, fuse.lxcfs, fusectl, hugetlbfs, iso9660, mqueue, nsfs, overlay,
  proc, procfs, pstore, rpc_pipefs, securityfs, selinuxfs, squashfs, sysfs, tracefs.
- Disques exclus : `ram*`, `loop*`, `fd*`, `dm-*`, `sr*`, `nbd*`, `zd*`.
- Interfaces exclues : `veth*`, `docker*`, `br-*`, `lo`, `virbr*`, `tap*`, `fwbr*`, `fwln*`, `fwpr*`.
- Unités systemd : `*.service`, `*.timer`, `*.mount`.
- Métriques jetées : `go_*`, `promhttp_*`, `node_scrape_collector_*`, `node_textfile_*`,
  `node_systemd_unit_start_time_seconds`, et `node_systemd_unit_state` pour les
  états `inactive|activating|deactivating`.
- Intervalle : 30 s.

**[Décidé] Collecter ce qui sert, pas tout node_exporter.**
Les 70 règles et les 8 dashboards n'utilisent que **42 métriques `node_*`** côté
agents (liste ci-dessous). L'agent produit ces métriques, avec les mêmes noms et
labels, et pas les centaines d'autres de node_exporter. Gain attendu : beaucoup
moins de séries (RAM et disque du serveur, réseau, CPU de l'agent).

- CPU, charge : `node_cpu_seconds_total`, `node_load5`
- Mémoire : `node_memory_MemAvailable_bytes`, `node_memory_MemTotal_bytes`,
  `node_memory_SwapFree_bytes`, `node_memory_SwapTotal_bytes`, `node_vmstat_pswpin`,
  `node_vmstat_pswpout`
- PSI : `node_pressure_cpu_waiting_seconds_total`, `node_pressure_io_stalled_seconds_total`,
  `node_pressure_memory_stalled_seconds_total`
- Disques : `node_filesystem_avail_bytes`, `node_filesystem_size_bytes`,
  `node_filesystem_files`, `node_filesystem_files_free`, `node_disk_io_time_seconds_total`,
  `node_disk_read_bytes_total`, `node_disk_written_bytes_total`
- Réseau : `node_network_{receive,transmit}_bytes_total`,
  `node_network_{receive,transmit}_errs_total`, `node_network_{receive,transmit}_drop_total`
- systemd : `node_systemd_unit_state`, `node_systemd_service_restart_total`,
  `node_systemd_unit_enabled_active`, `node_systemd_enabled_units_total`,
  `node_systemd_enabled_units_down`
- Système : `node_uname_info`, `node_boot_time_seconds`, `node_time_seconds`,
  `node_hwmon_temp_celsius`
- Pare-feu : `node_firewall_input_policy_drop` (+ `node_firewall_input_rules`)
- Docker : `node_docker_up`, `node_docker_container_{running,restart_count,oom_killed,healthy,cpu_seconds_total,memory_bytes,memory_limit_bytes}`
- Certificats : `ssl_cert_not_after_timestamp_seconds`, `ssl_certs_found_total`,
  `ssl_certs_read_errors_total`
- SMART : les 5 `smartctl_*` du § 4.2

Ajouts proposés (peu de séries, utiles au détail machine ou aux nouvelles alertes) :
`node_vmstat_oom_kill` (OOM, § 4.6 bis), `node_load1`, `node_load15`,
`node_memory_Cached_bytes`, `node_memory_Buffers_bytes`, `node_thermal_zone_temp`
(Proxmox), métriques de mises à jour en attente, métriques internes de l'agent.
Les autres métriques Docker d'`obs-docker.py` (réseau, blkio, nb par état) restent
disponibles mais désactivées par défaut.

Nombre de séries par machine : **mesuré à l'étape 2** et comparé à Alloy.

### 4.2 Métriques « maison » (collecteurs textfile et exporters actuels)

À reproduire **dans l'agent Go**, sans script, sans Python, sans exporter séparé :

| Origine actuelle | Métriques | Fréquence actuelle |
|---|---|---|
| `obs-systemd.sh` | `node_systemd_unit_enabled_active{name}`, `node_systemd_enabled_units_total`, `node_systemd_enabled_units_down` | 15 min |
| `obs-certs.sh` | `ssl_cert_not_after_timestamp_seconds{path,cn,issuer}`, `ssl_cert_not_before_timestamp_seconds`, `ssl_certs_found_total`, `ssl_certs_read_errors_total` | 15 min |
| `obs-firewall.sh` | `node_firewall_input_policy_drop{tool,policy}`, `node_firewall_input_rules` | 15 min |
| `obs-docker.py` | `node_docker_up`, `node_docker_containers{state}`, `node_docker_container_running{name,project,state,restart_policy}`, `..._restart_count`, `..._oom_killed`, `..._healthy`, `..._cpu_seconds_total`, `..._memory_bytes`, `..._memory_limit_bytes`, `..._network_{receive,transmit}_bytes_total`, `..._blkio_{read,write}_bytes_total` | 1 min |
| `smartctl_exporter` (Proxmox) | utilisées : `smartctl_device_smart_status`, `smartctl_device_temperature{temperature_type}`, `smartctl_device_attribute{attribute_name,attribute_value_type}` (`Reallocated_Sector_Ct`, `Current_Pending_Sector`), `smartctl_device_power_on_seconds`, `smartctl_device_available_spare` | 2 min |

Logique fine à conserver (elle évite des fausses alertes) :

- `obs-systemd` : exclure unités modèles (`@.service`), `Type=oneshot`,
  `ConditionResult=no`, unités activées par socket/timer/path, tâches de démarrage
  terminées avec code 0 en moins de 2 min, et une liste d'exclusions (aujourd'hui
  `/etc/obs-systemd-ignore`, demain un réglage de l'interface).
- `obs-certs` : chemins `/etc/letsencrypt/live/*/cert.pem`, `/etc/ssl/local/*.crt|*.pem`,
  `/etc/pve/local/pveproxy-ssl.pem`, `/etc/proxmox-backup/proxy.pem` ; dédoublonnage
  par inode ; pas de `pve-ssl.pem` ni `pve-root-ca.pem`.
- `obs-firewall` : iptables (y compris ufw, iptables-nft) puis nftables natif.
- `obs-docker` : mémoire = usage − `inactive_file` ; `healthy` absent sans healthcheck.
- SMART : seulement sur machines physiques (pas sur VPS ni VM). Contrôleur RAID
  matériel : options `-d megaraid,N` à prévoir (réglage typé, pas de commande libre).

Nouveau (demandé par le brief) : mises à jour en attente.

### 4.3 Logs

- journald : labels `unit`, `level`, `ident`, `job=journal`, `host`. Reprise au
  maximum 12 h en arrière au démarrage.
- Docker : labels `container`, `stream`, `job=docker`, `host`.
- Filtrage à la source (valeurs par défaut) :
  - niveau `debug` jeté ;
  - bruit systemd jeté : `session opened/closed for user`, `pam_unix(cron`,
    `Started/Starting Session`, `Removed/Created slice` ;
  - limite 200 lignes/s, rafale 500, par machine.
- Flux entrants bloqués (VPS) : lignes noyau iptables `IN=... OUT= ... SRC=...`,
  avec nom de la règle (préfixe `regle: IN=`), IP source, port visé, pays (GeoIP).
  **[Décidé]** gardé (réponse 4). Voir § 6.6.
- Syslog des appliances (collecteur LAN) : labels `job=syslog`, `host`, `app`,
  `level`, `src_ip`, `env` (rôle : `firewall`, `nas`) ; `filterlog` d'OPNsense
  jeté par défaut (plusieurs Go/jour) ; limite 500 lignes/s, rafale 1000.
- UniFi (unpoller → logs) : `job=unifi`, `env=reseau`, `app` (`unifi_event`,
  `unifi_alarm`, `unifi_ids`, `unifi_anomaly`), `level`, `key`.

### 4.4 Sources sans agent (étape 6)

| Source | Aujourd'hui | Métriques / labels clés |
|---|---|---|
| Proxmox | metric server natif, protocole InfluxDB v2, `Authorization: Token ...`, 30 s ; Proxmox appelle `GET /health` avant d'accepter la cible | `cpustat_*`, `memory_*`, `nics_*`, `system_*`, `blockstat_*` ; labels `object` (nodes, qemu, lxc, storages), `host`, `nodename` |
| OPNsense | Telegraf (`os-telegraf`), InfluxDB v2, `Token`, 30 s | `cpu_usage_*`, `mem_used_percent`, `swap_used_percent`, `disk_used_percent`, `system_*`, `processes_*`, `net_*`, `pf_*`, `ping_*`, `unbound_*` ; label `host` |
| Synology ×2 | SNMP v3 (SHA + AES) depuis le collecteur, 60 s ; modules `synology`, `if_mib`, `system`, `ucd_system_stats`, `ucd_memory` | MIB Synology (system, power, fans, raid, disk, ups, upgrade, storageIO, services), `ifHC*`, `sysUpTime` ; `job=snmp`, `instance`, `env=nas` |
| UniFi | unpoller (API HTTPS du contrôleur, compte lecture seule) sur le collecteur, 60 s | `unpoller_device_*`, `unpoller_client_*`, `unpoller_site_*` ; `job=unifi`, `env=reseau` |
| Certificats distants | sonde HTTPS (blackbox) depuis le collecteur, 5 min, certificat lu sans vérification | renommé en `ssl_cert_not_after_timestamp_seconds{job="certs", instance=NOM, path=https://HOTE:PORT}` + `probe_ssl_last_chain_info`, `probe_success` |
| Syslog | TLS sur 6514 (TLS 1.2 min.), RFC 5424, certificat Let's Encrypt (défi DNS deSEC), liste d'IP autorisées avec rôle | voir § 4.3 |

### 4.5 Labels

- **[Décidé]** Étape 2 : on garde **exactement** les labels actuels (`instance` pour
  les métriques, `host` pour les logs) — réponse 4.
- **[Décidé]** Stockage natif (étape 3) : un seul identifiant interne de machine,
  présenté sous `host` **et** `instance` pour rester compatible avec les règles
  importées. Les invités Proxmox (`nodename`) sont rattachés à leur nœud.
- Nom de machine : mêmes règles que le script (refus des noms génériques,
  format `^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`).

### 4.6 Les 70 règles d'alerte

Source mirador prévue : **A** = agent, **R** = assistant root de l'agent (§ 6.4),
**S** = SNMP, **T** = Telegraf OPNsense, **P** = Proxmox, **U** = UniFi,
**L** = syslog / logs, **I** = interne au serveur. S, T, P, U, L arrivent à l'étape 6.

| # | Règle | Gravité | Durée | Source | Remarque pour la traduction |
|---|---|---|---|---|---|
| 1 | Watchdog | none | — | I | devient le heartbeat HetrixTools interne (§ 10) |
| 2 | AgentMuet | critical | — | I | « dernière donnée > 60 s », détecté par le serveur |
| 3 | CpuEleve | warning | 1m | A | |
| 4 | LoadAverageEleve | warning | 10m | A | load5 / nb de cœurs > 2 |
| 5 | MemoireFaible | warning | 10m | A | |
| 6 | SwapIntensif | warning | 15m | A | |
| 7 | DisqueFaible | warning | 5m | A | |
| 8 | DisqueSaturationPrevue | warning | 1h | A | tendance (`predict_linear` 12 h → 4 j) |
| 9 | InodesFaibles | warning | 15m | A | |
| 10 | ServiceSystemdEnEchec | critical | 5m | A | exclusion `fwupd-refresh.service` |
| 11 | ServiceAutomatiqueArrete | warning | 10m | A | |
| 12 | ServiceRedemarreEnBoucle | warning | 10m | A | |
| 13 | IoDisqueSature | warning | 15m | A | |
| 14 | TraficAnormal | warning | 10m | A | > 800 Mbit/s entrant |
| 15 | ErreursReseau | warning | 15m | A | |
| 16 | TemperatureElevee | warning | 10m | A | |
| 17 | RedemarrageInattendu | info | — | A | |
| 18 | PareFeuNonRestrictif | critical | 5m | R | |
| 19 | CertificatExpireBientot | warning | 10m | A | < 21 j (agents **et** sondes distantes) |
| 20 | CertificatExpireTresBientot | critical | 10m | A | < 7 j |
| 21 | CollecteCertificatsMuette | warning | 1h | A | « en avait sur 7 j, n'en a plus » |
| 22 | CertificatsIllisibles | info | 1h | A | |
| 23 | SmartEnEchec | critical | 5m | R | Proxmox uniquement |
| 24 | SecteursRealloues | warning | — | R | hausse sur 24 h |
| 25 | DisqueChaud | warning | 20m | R | |
| 26 | DockerInjoignable | critical | 3m | A | via proxy de socket |
| 27 | ConteneurArrete | critical | 3m | A | seulement `always`/`unless-stopped` |
| 28 | ConteneurRedemarreEnBoucle | warning | — | A | |
| 29 | ConteneurNonSain | warning | 5m | A | |
| 30 | ConteneurTueParOOM | warning | — | A | |
| 31 | ConteneurMemoireSaturee | warning | 10m | A | |
| 32 | SynologyInjoignable | critical | 10m | S | `via=collecteur` |
| 33 | SynologySystemeEnPanne | critical | 5m | S | |
| 34 | SynologyAlimentationEnPanne | critical | 5m | S | |
| 35 | SynologyVentilateurHS | critical | 5m | S | |
| 36 | SynologyVolumeDegrade | critical | 2m | S | inhibe #37 |
| 37 | SynologyVolumeEnReparation | warning | — | S | |
| 38 | SynologyDisqueAvertissement | warning | 10m | S | |
| 39 | SynologyDisqueCritique | critical | 5m | S | |
| 40 | SynologyNouveauxSecteursDefectueux | warning | — | S | hausse sur 24 h |
| 41 | SynologyVolumePresquePlein | warning | 30m | S | > 90 % |
| 42 | SynologyVolumePlein | critical | 10m | S | > 97 % |
| 43 | SynologyTemperatureElevee | warning | 15m | S | |
| 44 | SynologyDisqueChaud | warning | 20m | S | |
| 45 | SynologyOnduleurSurBatterie | critical | 1m | S | état onduleur en label (`upsInfoStatus=~"OB.*"`) |
| 46 | SynologyMiseAJourDSM | info | 1d | S | |
| 47 | OpnsenseMuet | critical | 2m | I | source muette > 5 min |
| 48 | ProxmoxMuet | critical | 2m | I | idem |
| 49 | UnifiMuet | critical | 2m | I | idem, `via=collecteur` |
| 50 | CertificatIllisible | warning | 30m | S | sonde HTTPS distante, `via=collecteur` |
| 51 | SyslogMuet | warning | — | I | remplace la règle d'enregistrement `syslog_lignes_24h` : « dernière ligne reçue de cette IP » tenu à l'ingestion |
| 52 | OpnsenseCpuEleve | warning | 5m | T | |
| 53 | OpnsenseMemoireFaible | warning | 10m | T | |
| 54 | OpnsenseSwapUtilise | warning | 15m | T | |
| 55 | OpnsenseDisquePresquePlein | warning | 15m | T | |
| 56 | OpnsenseDisquePlein | critical | 5m | T | |
| 57 | OpnsenseRedemarre | warning | — | T | |
| 58 | OpnsenseTableEtatsPresquePleine | warning | 10m | T | limite 605600 → paramètre |
| 59 | OpnsenseTableEtatsPleine | critical | 2m | T | idem |
| 60 | OpnsenseEtatsAnormaux | warning | 10m | T | 5 × moyenne 7 j et > 20 000 |
| 61 | OpnsensePertesPaquets | warning | 10m | T | |
| 62 | OpnsenseLatenceElevee | warning | 15m | T | |
| 63 | OpnsenseErreursInterface | warning | 15m | T | |
| 64 | UnifiEquipementDeconnecte | critical | 5m | U | `via=collecteur` |
| 65 | UnifiEquipementRedemarre | warning | — | U | idem |
| 66 | UnifiCpuEleve | warning | 15m | U | idem |
| 67 | UnifiMemoireSaturee | warning | 15m | U | idem |
| 68 | UnifiTemperatureElevee | warning | 15m | U | idem |
| 69 | UnifiErreursPort | warning | 15m | U | idem |
| 70 | UnifiMiseAJourDisponible | info | 1d | U | idem |

Fonctions utilisées (à couvrir par le langage d'alertes, § 9.2) : seuil, rapport de
deux métriques, `rate`, `increase`, `resets`, `lag`, `predict_linear`,
`avg_over_time` (7 j), `max_over_time` (7 j), agrégations `min/max/avg/count by`,
filtres de labels (égalité, différence, regex), `and`, `or`, `time()`.

### 4.6 bis Ajouts possibles (règles de logs du document, § 11.2)

Pas en service aujourd'hui (réponse du 07/11). Proposés comme **modèles prêts à
l'emploi, désactivés par défaut**, sauf l'OOM.

| Règle | Gravité | Proposition mirador | Coût |
|---|---|---|---|
| **OomKiller** | critical | **[Décidé] activée par défaut.** Basée sur le compteur noyau `oom_kill` de `/proc/vmstat` (métrique `node_vmstat_oom_kill`) : hausse sur 5 min > 0 → alerte. Le message ajoute le processus tué, lu dans la ligne noyau `Out of memory: Killed process ...` du journal (déjà lu par l'agent). | quasi nul : un compteur lu avec les autres, pas de recherche dans les logs |
| PicErreursSysteme | warning | > 50 lignes de niveau err/crit/alert/emerg en 5 min par machine : compteur tenu par l'agent pendant le filtrage | faible |
| EchecsAuthSsh | warning | > 20 `Failed password` de `sshd` en 10 min : compteur tenu par l'agent | faible |
| ErreursKernelDisque | critical | `I/O error`, `medium error`, `EXT4-fs error` dans les lignes noyau : compteur tenu par l'agent | faible |
| ConteneurEnBoucle | warning | `panic:`, `FATAL`, `Segmentation fault` > 5 en 15 min par conteneur | faible ; recoupe ConteneurRedemarreEnBoucle |

- **[Décidé]** Principe : les alertes « sur les logs » deviennent des **compteurs
  calculés par l'agent au fil de l'eau** (motifs figés et typés, pas d'expression
  libre envoyée par le serveur), envoyés comme des métriques. Le serveur ne relit
  jamais les logs stockés pour évaluer une alerte.
- L'OOM des conteneurs reste couvert par `ConteneurTueParOOM` (# 30).

### 4.7 Routage, modèle de message et inhibitions

Réglages par défaut de mirador, repris d'Alertmanager :

- `critical` → Telegram **avec son**, regroupement 10 s, rappel toutes les 2 h.
- `warning` / `info` → Telegram **silencieux**, regroupement 30 s, rappel toutes les 12 h.
- Regroupement par `alertname` + `instance`, intervalle de groupe 5 min.
- Messages de résolution envoyés.
- Modèle (`telegram.tmpl`), à garder comme modèle par défaut :
  - pastille de gravité 🔴 critical / 🟠 warning / 🔵 autre ;
  - nom de l'alerte en gras, résumé, description en italique ;
  - machine (`instance`, sinon `host`, sinon `src_ip`) + « depuis JJ/MM HH:MM » ;
  - résolution : ✅ « Résolu », nom, résumé, machine, « fin JJ/MM HH:MM » ;
  - **ajouts mirador** : valeur, durée, lien direct vers l'alerte, canal utilisé si secours.
- Heartbeat HetrixTools : toutes les minutes (indépendant des canaux).
- Inhibitions :
  - machine muette → ses alertes `warning`/`info` sont tues ;
  - collecteur LAN muet → toutes les alertes `via=collecteur` sont tues
    (dans mirador : **dépendance** « équipements → collecteur ») ;
  - `SynologyVolumeDegrade` tue `SynologyVolumeEnReparation` sur la même machine.

### 4.8 Dashboards (8 tableaux, 181 panneaux)

Rafraîchissement actuel : 1 min (flux bloqués : 10 s, certificats : 5 min).
Périodes par défaut : 6 h (certificats : 30 j, flux bloqués : 15 min).

**Serveurs Linux** (24 panneaux ; filtres site / env / machine, hors Proxmox)

- Vue d'ensemble : nb de machines, machines muettes (> 5 min), services en échec,
  services auto arrêtés, conteneurs arrêtés, INPUT pas en DROP, disques > 85 %.
- Tableau « État du parc » : dernière donnée, CPU, mémoire, disque le plus plein,
  load/cœur, uptime, services en échec, auto arrêtés, pare-feu, Docker.
- Ressources : CPU, load/cœur, mémoire, swap.
- Disques : occupation des FS, saturation (io_time), débit lecture/écriture.
- Réseau : trafic (hors interfaces virtuelles), erreurs et pertes.
- Services et sécurité : unités en échec, activées mais arrêtées, pare-feu.
- Docker : état des conteneurs, consommation (CPU, mémoire, redémarrages, santé),
  top 10 CPU, top 10 mémoire.

**Proxmox** (31 ; filtre nœud)

- Vue d'ensemble : nœuds actifs, VM en marche, LXC en marche, uptime le plus court.
- Nœuds (metric server) : CPU, load, mémoire, iowait et swap, trafic, ARC ZFS.
- Nœuds (agent) : débit des disques physiques, PSI.
- Invités : inventaire (CPU, mémoire, uptime), top CPU / mémoire / disque / réseau,
  I/O par disque virtuel, PSI par invité.
- Stockages : occupation, évolution de l'espace libre.
- Matériel : températures (hwmon), température des disques, état SMART
  (statut, heures, température), secteurs réalloués / en attente, réserve SSD.
- systemd : en échec, activées mais arrêtées, nb de services, redémarrages sur 24 h.

**OPNsense** (30 ; filtres hôte, interface)

- État : dernière remontée, uptime, CPU, mémoire, load/cœur, disque /, swap, états pf.
- Système : CPU (user/system/irq), mémoire et swap, load, disques, processus (total, en cours, zombies).
- Réseau : trafic, paquets/s, erreurs et pertes par interface.
- pf : table d'états, créations/suppressions, règles et recherches.
- Latence et DNS : ping (latence, pertes) par cible, Unbound (requêtes, cache).
- Logs (syslog) : lignes, erreurs, avertissements, applications, volume par
  application, programmes en erreur, erreurs/avertissements, recherche.

**Synology** (31 ; filtre NAS)

- État : joignable, système, alimentation, ventilateurs, volumes, santé disques,
  température, mise à jour DSM.
- NAS : modèle, version, uptime, CPU, mémoire, température (avec repli sur la MIB UCD
  si le module Synology ne donne pas CPU/mémoire).
- Stockage : volumes (état, taille, libre, %, spare), disques (modèle, état, santé,
  température, secteurs défectueux, retries, durée de vie restante), I/O et charge par disque.
- Réseau et services : trafic, erreurs, utilisateurs connectés par service.
- Onduleur : état, charge batterie, autonomie, charge.
- Logs (syslog) : comme OPNsense.

**UniFi** (30 ; filtres équipement, ESSID)

- État : dernière collecte, équipements, déconnectés, clients Wi-Fi / filaires,
  mises à jour, satisfaction Wi-Fi, signal le plus faible.
- Équipements : inventaire (type, modèle, version, IP, uptime, CPU, mémoire, clients),
  CPU, mémoire, température.
- Wi-Fi : clients par borne et par réseau, occupation des canaux, 15 clients au
  signal le plus faible, satisfaction par borne.
- Trafic : par équipement, top 10 clients.
- Ports des switchs : top 10 trafic, PoE, erreurs/pertes, vitesse négociée.
- Événements du contrôleur (logs) : événements, alarmes, IDS/IPS, anomalies,
  volume par type, top événements, liste.

**Logs** (13 ; filtres site, env, machine, source, niveau, recherche libre)

- Vue d'ensemble : lignes, machines émettrices, erreurs système, erreurs conteneurs.
- Volume par machine, logs système par niveau, volume d'erreurs par machine.
- Palmarès : machines, programmes, conteneurs les plus en erreur.
- Listes : erreurs système, erreurs conteneurs, recherche dans tous les logs.
- « Erreur conteneur » = recherche insensible à la casse de `error`, `err`, `fatal`,
  `panic`, `critical`, `traceback`, `segmentation fault`, `...Exception`, y compris
  avec codes couleur ANSI.

**Certificats TLS** (9 ; filtre machine)

- Certificats suivis, expirés, < 7 j, < 21 j, échéance la plus proche.
- Inventaire (machine, chemin, CN, émetteur, jours restants) fusionnant certificats
  locaux (agents) et distants (sondes, CN/émetteur via `probe_ssl_last_chain_info`).
- Jours restants, évolution des échéances, état de la collecte par machine.

**Flux entrants bloqués** (13 ; filtres env, machine, règle)

- Flux, IP sources distinctes, pays, ports visés.
- Carte du monde par pays, top pays, flux par machine, flux par règle, évolution.
- Top IP (avec pays), adresses par règle, top ports, derniers flux.
- Filtre de base : lignes noyau `IN=x OUT=` avec `SRC=`, sans interfaces virtuelles,
  sans broadcast/multicast, sans `0.0.0.0` ni `fe80:`.
- **[Décidé]** la même carte pour OPNsense, plus tard (réponse 4, voir § 6.6).

**Ce qu'il faudra traduire**

| Langage | Où | Éléments utilisés |
|---|---|---|
| PromQL standard | tous les tableaux métriques | `rate`, `increase`, `topk`, `bottomk`, `min/max/avg/sum/count by`, `or vector(0)`, `> bool`, `timestamp()`, `time()`, `label_replace`, `group_left`, sélection par regex sur `__name__`, `label_values()` pour les filtres |
| MetricsQL (VictoriaMetrics) | Serveurs Linux (machines, muettes, état du parc) | `lag()` → dans mirador : « dernière donnée reçue », tenu à l'ingestion |
| Macro Grafana | partout | `$__rate_interval` → pas automatique selon la période affichée |
| LogsQL (VictoriaLogs) | Logs, Flux bloqués, OPNsense, Synology, UniFi, `syslog.yml` | filtres de champs (`=`, `:~` regex, `-~` négation, `i()` casse), `stats count() / count_uniq() by`, `extract_regexp`, `extract`, `filter`, `sort`, `limit`, `_time:` |

**[Décidé]** Pas de moteur PromQL/LogsQL complet côté interface : chaque panneau
devient une **requête nommée** écrite en Go (paramètres : machine, période, filtres),
calculée côté serveur, mise en cache bornée. Moins de RAM et de CPU qu'un moteur
générique, et rien d'arbitraire n'est exécuté. Les vues perso (étape 5) réutilisent
le petit langage des alertes (§ 9.2).

---

## 5. Architecture

```
 machines (mirador-agent)             VPS
 ┌──────────────────────┐   HTTPS    ┌──────────┐   ┌───────────────────────────┐
 │ collecte /proc /sys  │──(sortant)─▶  nginx   │──▶│ mirador-server            │
 │ journald, Docker     │  token     │ TLS      │   │  - écoute agents (token)  │
 │ tampon mémoire borné │            │ liste IP │   │  - écoute interface web   │
 └──────────────────────┘            │ filtre IP│   │  - SQLite / TSDB / logs   │
 collecteur LAN (Alloy → étape 6)    └──────────┘   │  - alertes, notifications │
 Proxmox / OPNsense (InfluxDB push)                 └───────────────────────────┘
 poste admin : mirador-release (signe)              daemon Olvid (127.0.0.1)
```

- **[Décidé]** Deux écoutes séparées dans `mirador-server` : agents (token) et
  interface (session + 2FA). Par défaut sur `127.0.0.1`, nginx devant.
- **[Décidé]** Fichier de démarrage limité à : adresses d'écoute, TLS, chemin de la
  base, clé de chiffrement des secrets. Tout le reste dans l'interface.
- **[Décidé]** nginx garde : TLS, liste d'IP, limites de débit, filtrage
  géographique pour l'interface. Plus de correspondance token → nom (gérée par l'enrôlement).
- **[Décidé]** mirador-server ne fait confiance à `X-Real-IP` / `X-Forwarded-For`
  que si la connexion vient de l'adresse du proxy déclarée dans le fichier de démarrage.

### 5.1 Accès réseau (d'après `supervision-push-v2.md` § 4)

| Vhost | Aujourd'hui | Avec mirador |
|---|---|---|
| ingestion | liste blanche d'IP **+** token par machine (map nginx), écriture seule | liste blanche d'IP dans nginx ; tokens vérifiés par mirador (hachés, révocables) |
| console | filtrage par adresses dans nginx, Grafana derrière | **sous-domaine dédié**, même filtrage + liste d'IP (réponse 5) ; mirador ajoute 2FA et sa propre liste d'IP (réglage interface) |
| backends | non exposés, accès par tunnel SSH | idem : seules les deux écoutes de mirador sont derrière nginx |

### 5.2 Protocole agent ↔ serveur

- **[Décidé]** HTTPS sortant uniquement, l'agent n'ouvre aucun port.
- **[Décidé]** Versionné dans l'URL : `/api/agent/v1/...`. Le serveur accepte au
  moins N et N-1 et signale les agents trop anciens.
- Points d'entrée prévus : `enroll`, `metrics`, `logs`, `config` (GET, ETag),
  `update` (GET, ETag), `heartbeat`.
- **[Décidé]** Métriques : Prometheus *remote write* (protobuf + snappy), encodeur
  écrit à la main (peu de champs) → même code pour VictoriaMetrics (étape 2) et
  mirador-server (étape 3), sans grosse dépendance.
- **[Décidé]** Logs : JSON par ligne, compressé (zstd si accepté, sinon gzip).
  À l'étape 2 : format `jsonline` de VictoriaLogs.
- **[Décidé]** Compatibilité InfluxDB v2 côté serveur (étape 6) pour Proxmox et
  Telegraf : `POST /api/v2/write` (line protocol), `Authorization: Token ...` accepté
  en plus de `Bearer`, `GET /health` qui répond au format InfluxDB. Noms produits :
  `mesure_champ` + tags en labels (comme VictoriaMetrics aujourd'hui).
- Configuration distante : JSON **strictement typé** (champs inconnus refusés,
  bornes vérifiées). Jamais de commande, de chemin d'exécutable ni de script.

### 5.3 Collecteur LAN **[Décidé, réponse du 07/11]**

- Aujourd'hui : un LXC Debian (512 Mo conseillés) avec Alloy + unpoller, qui
  **écoute** le syslog TLS sur 6514 côté LAN, interroge SNMP v3 et l'API UniFi,
  sonde des certificats, puis pousse tout en HTTPS.
- **Jusqu'à l'étape 6 : Alloy reste en place sur le collecteur**, inchangé.
  `mirador-agent` peut y être installé comme sur toute VM (métriques et journal de
  la machine), sans toucher à la partie collecteur.
- **À l'étape 6 : binaire séparé `mirador-collector`** (pas un rôle de l'agent) :
  - c'est le **seul** composant mirador qui écoute un port : syslog TLS (6514 par
    défaut), **sur l'adresse LAN uniquement**, TLS 1.2 minimum, liste d'IP émettrices
    avec leur rôle (`firewall`, `nas`), limite de débit ;
  - SNMP v3, sondes TLS et API UniFi : connexions **sortantes** depuis le collecteur ;
  - pousse vers le serveur en HTTPS avec son propre token (même protocole que l'agent) ;
  - cibles et secrets SNMP/UniFi saisis dans l'interface, transmis dans sa
    configuration typée, chiffrés ; jamais de commande ;
  - unpoller : d'abord lu en local (`127.0.0.1:9130`), client Go natif étudié à
    l'étape 6 (mêmes noms de métriques) ;
  - même durcissement que l'agent (utilisateur dédié, systemd strict, mise à jour signée).
- `mirador-agent` **n'ouvre jamais de port**, sur aucune machine.

#### 5.3.1 Gestion de `mirador-collector` depuis l'interface **[Décidé, demande du 07/11]**

Même principe que l'agent : le collecteur **interroge** le serveur (configuration
typée, ETag, toutes les 1 à 5 min + délai aléatoire). Le serveur ne lui envoie
jamais rien de lui-même, et jamais de commande.

- **Installation et enrôlement** : script d'installation avec un token d'enrôlement
  à usage unique ; le collecteur apparaît « en attente d'approbation » ; approbation,
  nom, site, token définitif (haché, révocable). Plusieurs collecteurs possibles
  (un par site).
- **Réglages dans l'interface** (valeurs typées, bornes, défaut, « rétablir »,
  audit, application à chaud) :
  - **syslog** : activé ou non, adresse d'écoute (choisie parmi les adresses LAN que
    le collecteur déclare ; jamais `0.0.0.0` ni une adresse publique), port, liste
    d'IP émettrices avec rôle (`firewall`, `nas`…), `filterlog` gardé ou jeté,
    limites de débit ;
  - **SNMP v3** : équipements (nom, adresse, préréglage — Synology, onduleur,
    switch…), utilisateur, protocoles d'authentification et de chiffrement,
    intervalle ;
  - **UniFi** : adresse du contrôleur, compte lecture seule ou clé API, vérification
    du certificat, intervalle, types d'événements gardés ;
  - **sondes de certificats** : liste `NOM = hôte:port`, intervalle ;
  - **général** : intervalles, tailles de tampon, niveau de log, mode debug temporaire.
- **Secrets** (mots de passe SNMP, compte ou clé UniFi) : saisis dans l'interface,
  chiffrés au repos sur le serveur, jamais ré-affichés ni journalisés ; transmis au
  collecteur dans sa configuration (HTTPS) ; gardés par le collecteur dans un
  fichier de cache `0600` (utilisateur dédié) pour redémarrer même si le serveur est
  injoignable — comme `/etc/alloy/snmp-auth.yml` aujourd'hui.
- **État affiché** : en ligne / muet, version, consommation (RAM, CPU), pour chaque
  source la dernière donnée reçue et les erreurs (SNMP injoignable, mot de passe
  refusé, contrôleur UniFi en échec), lignes syslog reçues et rejetées par motif
  (IP non autorisée, débit, `filterlog`), échéance de son certificat TLS.
- **Mise à jour** : même mécanisme signé que l'agent (version cible, déploiement,
  retour arrière automatique), même page « Mises à jour ».
- **Tests depuis l'interface** — **[Décidé]** : bouton « tester » sur une cible
  SNMP ou UniFi. Ce n'est pas une commande : le serveur ajoute à la configuration
  une **demande de test typée** (identifiant de la cible déjà configurée, rien
  d'autre) ; le collecteur la voit à sa prochaine interrogation (« accélérée » à
  quelques secondes tant qu'un test est en attente), lit quelques OID fixes ou fait
  une connexion de lecture, et renvoie le résultat. Aucun paramètre libre, aucune
  adresse qui ne soit pas déjà dans la configuration.
- **Certificat TLS du syslog** — **[à trancher à l'étape 6]** : aujourd'hui certbot +
  défi DNS deSEC sur le collecteur. Options :
  - (a) le collecteur obtient lui-même le certificat (ACME, défi DNS deSEC) ; jeton
    deSEC saisi dans l'interface comme secret, limité à l'enregistrement
    `_acme-challenge` du collecteur ; renouvellement automatique, échéance affichée ;
  - (b) garder certbot sur la machine, le collecteur relit le certificat quand il change.
  (a) est plus simple à gérer depuis l'interface ; (b) ajoute moins de code.
- **Ce qui reste hors interface** (posé par le script d'installation, local) :
  adresse du serveur, token, utilisateur système, unité systemd.

---

## 6. Agent (`mirador-agent`)

### 6.1 Objectifs de consommation

| Mesure | Objectif | Plafond dur |
|---|---|---|
| RAM résidente | < 30 Mio | 150 Mio (`MemoryMax`) |
| CPU moyen | < 1 % d'un cœur | — |
| Écritures disque en régime normal | ~0 (curseur journald : 1 écriture / 5 min max) | — |

Pour comparaison : Alloy consomme 80 à 150 Mo par machine aujourd'hui
(`supervision-push-v2.md` § 1).

Unité systemd : `Nice=19`, `CPUWeight=10`, `IOSchedulingClass=idle`,
`MemoryMax=150M`, `GOMEMLIMIT` ≈ 25 Mio.

### 6.2 Collecteurs et intervalles par défaut

| Collecteur | Méthode | Intervalle | Justification coût |
|---|---|---|---|
| CPU, mémoire, swap, load, PSI, vmstat, fd, uptime, time, uname, os | lecture `/proc` | 30 s | lecture directe, tampons réutilisés |
| Disques, FS, inodes | `/proc/diskstats`, `/proc/self/mountinfo`, `statfs` | 30 s | pas de `df` |
| Réseau | `/proc/net/dev`, `/proc/net/snmp`, `/proc/net/netstat` | 30 s | |
| hwmon, thermal_zone | `/sys/class/hwmon`, `/sys/class/thermal` | 60 s | change peu |
| systemd (état des unités) | D-Bus (une connexion permanente) | 60 s | pas de `systemctl` lancé à chaque cycle |
| systemd « activé mais arrêté » | D-Bus | 5 min | |
| Docker | API du **proxy de socket** en lecture seule (HTTP stdlib) | 60 s | `stats` en « one-shot » |
| Certificats locaux | lecture des fichiers + `crypto/x509` | 6 h | pas d'`openssl` |
| SMART | assistant root (§ 6.4) | 30 min | fork rare, root isolé |
| Pare-feu | assistant root (§ 6.4) | 15 min | idem |
| Mises à jour en attente | `apt-get --simulate upgrade` (chemin figé) | 6 h | fork rare accepté |
| Logs journald | un seul `journalctl --follow -o export` permanent (chemin figé) | flux | voir ci-dessous |
| Logs Docker | API du proxy (`/logs?follow`) | flux | |

- **[À mesurer]** journald : la lecture native demande `libsystemd` (cgo, pas de
  binaire statique). Proposition : **un seul** `journalctl` permanent, relancé avec
  délai croissant s'il meurt, curseur en mémoire écrit au plus toutes les 5 min.
  Sa RAM compte dans le budget. Alternative étudiée en étape 2 : lecteur Go pur.
- Masquage des données sensibles **dans l'agent avant envoi** : modèles prêts à
  l'emploi + expressions perso ; moteur `regexp` de Go (temps linéaire) + limites
  (longueur d'expression, nombre de règles, longueur de ligne).

### 6.3 Envoi et tampon

- Envoi groupé toutes les 10 s (métriques) / 5 s (logs), compressé.
- Tampon **en mémoire, borné** (ex. 8 Mio métriques, 4 Mio logs). Plein → on jette
  les plus anciens et on compte les pertes. Jamais d'écriture disque intensive.
  *(Complété le 20/11, § 100 : tampon disque borné à 20 Mo, utilisé seulement
  pendant une coupure.)*
  *(Différence avec Alloy, qui garde 4 h de WAL sur disque.)*
- Reprise avec délai croissant + aléa quand le serveur est injoignable.
- Tampons réutilisés, pas de réflexion ni de `fmt` dans les boucles de collecte.
  Objectif mesuré par benchmark : 0 allocation par point en régime établi.

### 6.4 Droits : agent sans root + assistant root **[Décidé, réponse 3]**

- `mirador-agent` tourne sous un utilisateur dédié `mirador-agent`, groupe
  `systemd-journal` (lecture du journal). **Pas** dans le groupe `docker`.
- **Assistant root** :
  - une copie du binaire, posée par le script d'installation dans un dossier
    appartenant à root (ex. `/usr/local/lib/mirador-agent/`), lancée par un
    **timer systemd** (`mirador-agent-root.timer`, toutes les 15 min) avec une
    sous-commande fixe ;
  - fait uniquement : lecture du pare-feu (`iptables -S INPUT`, `nft list ruleset`)
    et SMART (`smartctl --json`, toutes les 30 min, machines physiques), chemins et
    arguments figés dans le code ;
  - écrit un petit fichier JSON dans `/run/mirador-agent/` (mémoire, pas de disque),
    lisible par le groupe de l'agent ; l'agent le lit et l'envoie ;
  - **jamais** mis à jour par la mise à jour automatique : seulement par le script
    d'installation (lancé à la main) ;
  - aucune entrée réseau, aucune lecture de la configuration distante.
- Remplace `smartctl_exporter` (root, écoute sur 127.0.0.1:9633) et les scripts
  `obs-firewall.sh` / `obs-certs.sh` / `obs-systemd.sh`.

### 6.5 Docker par proxy de socket **[Décidé, réponse 3]**

- `tecnativa/docker-socket-proxy`, déjà utilisé sur le VPS : l'agent ne touche
  jamais `/var/run/docker.sock`.
- Autorisations minimales : `CONTAINERS=1` (liste, inspect, stats, logs),
  `POST=0` (aucune écriture). Tout le reste à 0. Image figée par version.
- Écoute du proxy : `127.0.0.1` uniquement (ou socket Unix partagé).
- Coût mesuré sur le VPS (proxy déjà en place) : **~18 Mio de RAM**, CPU
  négligeable. Sur une machine Docker, le budget total devient donc
  agent (< 30 Mio) + proxy (~18 Mio). Un proxy déjà présent
  peut être réutilisé s'il a les mêmes droits en lecture seule.
- Limite connue : `inspect` renvoie les variables d'environnement des conteneurs
  (qui peuvent contenir des secrets). L'agent ne lit pas ce champ, mais un agent
  compromis le pourrait → noté dans le modèle de menaces.

### 6.6 Flux entrants bloqués et GéoIP **[Décidé]**

- L'agent extrait des lignes noyau (déjà lues dans le journal) : règle, IP source,
  port, protocole, interface. Mêmes filtres que le dashboard (§ 4.8).
- **GéoIP côté serveur**, pas dans l'agent : la base DB-IP (~8 Mo) n'est chargée
  qu'une fois sur le VPS au lieu de chaque VPS supervisé → économise ~8 Mo de RAM
  par agent et un téléchargement mensuel par machine.
- À l'étape 2 (envoi direct vers VictoriaLogs), la carte actuelle reste alimentée
  par Alloy, qui tourne en parallèle.
- **[Décidé]** Économie d'I/O (étape 3) : en plus des lignes brutes, l'agent envoie
  des compteurs par minute (règle, pays, port, IP) ; la carte se calcule sur ces
  compteurs, et la rétention des lignes brutes peut être plus courte.
- OPNsense (plus tard, étape 6) : `filterlog` est jeté aujourd'hui (plusieurs Go/jour).
  Pour la carte, le collecteur ne garderait que les **blocages entrants sur WAN**,
  agrégés en compteurs par minute, sans stocker chaque ligne.

### 6.7 Configuration distante (prévue dès l'étape 2, désactivée)

- Récupérée toutes les 5 à 10 min (+ délai aléatoire), requête conditionnelle ETag.
- Défaut global → surcharge par groupe → surcharge par machine.
- Contenu : intervalles, collecteurs actifs, exclusions, filtres de logs, règles de
  masquage, tailles de tampon, intervalle de récupération. Que des valeurs typées.

### 6.8 Mise à jour signée (prévue dès l'étape 2, désactivée)

- Activée seulement avec `--auto-update` à l'installation.
- Version assignée plus récente → téléchargement dans un dossier temporaire →
  SHA-256 → signature Ed25519 (clé publique intégrée + 1 clé de rotation) → refus
  d'une version plus ancienne (sauf instruction signée) → `--self-test` → lien
  `current` remplacé atomiquement → redémarrage par systemd → retour arrière
  automatique si le nouvel agent ne se signale pas dans les minutes qui suivent.
- **[Décidé]** Compromis : `/var/lib/mirador-agent/bin/` appartient à l'utilisateur
  du service, lien `current` utilisé par l'unité → mise à jour **sans root**.
  Un agent compromis peut remplacer son propre binaire, mais n'obtient rien de plus
  que ses propres droits : l'assistant root (§ 6.4) est hors de ce dossier.

---

## 7. Serveur (`mirador-server`)

### 7.1 Objectifs de consommation **[Décidé, à confirmer par mesure]**

| Mesure | Objectif (50 agents × ~500 séries, 30 s) |
|---|---|
| RAM résidente (hors daemon Olvid) | < 256 Mio |
| CPU moyen | < 5 % d'un cœur |
| Écritures disque moyennes | < 1 Mo/s |

Pour comparaison, mesuré le 07/11 : stack actuelle ≈ 770 Mio (dont Grafana 291,
VictoriaMetrics 248, VictoriaLogs 187), § 2.1.

### 7.2 Stockage (tout derrière des interfaces Go `Écrire / Lire / Purger`)

- **SQLite** (`modernc.org/sqlite`, pur Go, WAL) : configuration, règles, silences,
  utilisateurs, tokens (hachés), historique d'alertes, audit, envois de notifications.
  Pas de cgo, un fichier, sauvegarde à chaud simple ; un peu plus de CPU que la
  version cgo, sans importance à ce volume. Transactions groupées, index limités.
- **Métriques — [À mesurer]** bibliothèque Prometheus TSDB en première option.
  - Pour : éprouvée, blocs de 2 h compactés, suppression **par blocs entiers**,
    rétention par durée et par taille.
  - Contre : dépendances lourdes ; pas d'agrégation native → agrégats 30 j dans une
    seconde base (pas de 5 min) alimentée par mirador.
  - À vérifier : changement de rétention **à chaud** ; sinon, mirador supprime
    lui-même les blocs trop anciens.
  - Repère actuel : VictoriaMetrics occupe 1,1 Go pour 30 j ; 94 953 séries vues
    sur la période (séries actives : à mesurer).
  - Risque : la RAM de la TSDB Prometheus croît avec le nombre de **séries actives**.
    Avec ~95 000 séries, l'objectif de 256 Mio serait très probablement dépassé.
    Parade : la collecte limitée aux métriques utiles (§ 4.1) ; la mesure de
    l'étape 3 tranchera. Si l'objectif n'est pas tenu : moteur plus simple écrit
    pour mirador (blocs par période compressés), derrière la même interface.
- **Logs — [À mesurer]** comparatif chiffré avant choix :
  (a) segments zstd par période + petit index (machine, unité, niveau, temps) ;
  (b) SQLite FTS5. Mesures : RAM, I/O, taille disque, vitesse de recherche.
  - Estimation à partir des mesures du 07/11 (262 Mo de texte par jour) :
    (a) ≈ 1 à 1,5 Go pour 30 j ; (b) SQLite ne compresse pas → ≈ 8 Go de texte
    + l'index plein texte, soit **au-delà du plafond de 8 Go**. La comparaison
    reste faite (brief), mais (a) part favori.
- Possibilité de brancher VictoriaMetrics / VictoriaLogs comme stockage.
- Rétention réglable dans l'interface. **Défauts** : brut 7 j, agrégé 30 j, logs
  30 j, plafond total **10 Gio** (réponse du 10/11) pendant la période en parallèle (22 Go libres
  mesurés, l'ancienne stack garde sa part). Ajustable dans l'interface.
- Purge par tâche de fond à faible priorité, `VACUUM` hors heures de pointe.

### 7.3 Autres règles serveur

- Cache mémoire borné, lectures paginées, jamais de chargement complet.
- Quotas par agent, limite de cardinalité, limite de débit, décalage d'horloge.
- Migrations SQLite versionnées, sauvegarde automatique avant migration.
- Sauvegarde à chaud chiffrée (local, SFTP, S3), restauration testée en CI.
- Métriques internes protégées par authentification.

---

## 8. Interface web

- **[Décidé]** Rendu côté serveur (`html/template`, échappement automatique) + un peu
  de JavaScript sans framework. Fichiers statiques embarqués (`embed`), pré-compressés.
- **[Décidé]** Graphiques : petite bibliothèque embarquée (proposition : uPlot,
  MIT, ~50 Ko). Carte du monde (flux bloqués) : fond SVG embarqué, pas de tuiles externes.
- Mise à jour par requêtes légères ; pause quand l'onglet est caché.
- Adaptée au téléphone.
- Pages de départ = les 8 tableaux du § 4.8 + vue d'ensemble, détail machine,
  alertes, logs, configuration.
- Page **« Collecteurs »** (étape 6, quand le binaire existe) : liste, état,
  réglages et secrets des sources sans agent, tests, mises à jour (§ 5.3.1).
- Chaque réglage : défaut, bornes, « rétablir », ligne d'audit, application à chaud.

---

## 9. Alertes

### 9.1 Principes

- Règles en base, rechargées sans redémarrage, import/export YAML versionné.
- Langage **restreint**, sans exécution de code.
- Dépendances, maintenance, ack, silences, inhibitions, rappels, historique.
- Mode « ombre » + comparaison avec vmalert.

### 9.2 Évaluation incrémentale **[Remplacé le 10/11 : voir § 17.1]**

> Étape 4 : le « sous-ensemble maison » ci-dessous est remplacé par le moteur
> PromQL de la bibliothèque Prometheus (déjà présente pour la TSDB), restreint
> et mesuré (§ 17.1). Le texte d'origine est gardé pour l'historique.

- Pas de moteur PromQL complet. Un **sous-ensemble** couvrant les fonctions du
  § 4.6, avec un état en mémoire par série :
  - `lag` / « source muette » → « dernière donnée reçue à », tenu à l'ingestion
    (remplace aussi la règle d'enregistrement `syslog_lignes_24h`) ;
  - `rate` / `increase` / `resets` → fenêtre glissante courte en mémoire ;
  - `avg/max_over_time` sur 7 j, `predict_linear` → calculés sur les agrégats.
- Import des 70 règles avec rapport « équivalent exact / approché / impossible ».

---

## 10. Notifications

- Canaux = modules derrière une interface Go commune.
- **[Décidé]** **Telegram principal.** **Olvid optionnel** (secours, puis principal
  si le test est concluant). ntfy et e-mail : non utilisés aujourd'hui → l'interface
  Go les prévoit, modules écrits plus tard, désactivés par défaut.
- **Sans Olvid, il n'y a qu'un canal** : la bascule n'a alors pas de secours. Le
  heartbeat HetrixTools reste le filet indépendant (il prévient si le serveur ne
  notifie plus), et la panne de Telegram est affichée dans l'interface et gardée en
  file d'attente bornée jusqu'au retour.
- Surveillance continue de chaque canal, bascule automatique avec anti-rebond,
  message « canal principal en panne » sur le secours, retour à la normale, file
  d'attente bornée sur disque si tout est en panne.
- Telegram : test de joignabilité sans message (`getMe`, toutes les 5 min).
- Heartbeat HetrixTools indépendant, **arrêté si le serveur ne peut plus évaluer
  ses règles**.
- **Olvid — référence : `prohand/gladys-olvid`** (intégration Olvid de Gladys,
  v1.4.0, Node.js, licence AGPL-3.0). **L'utilisateur en est l'auteur** : sa
  logique, ses choix et ses textes peuvent être repris librement, réécrits en Go,
  avec la provenance notée en commentaire. Ce qu'il montre en pratique :
  - **profil Olvid particulier, sans abonnement Enterprise ni Keycloak** : un profil
    normal, rencontré comme n'importe quel utilisateur (lien d'invitation + code à
    4 chiffres échangé des deux côtés). La FAQ Olvid parle d'« Olvid Enterprise »,
    mais l'usage réel de gladys-olvid montre que le profil perso fonctionne ;
  - daemon `olvid/bot-daemon:2.0.1`, API gRPC sur 50051, **aucun port publié**
    (réseau Docker privé) ; données dans `/daemon/data` (identité, contacts,
    messages) et `/daemon/backups` ;
  - le daemon est une **application Java** : gladys-olvid le lance avec
    `-Xmx512m` (tas Java limité à 512 Mo) et une limite conteneur de 2 Go, 1 CPU ;
  - clé **admin** (aléatoire, `openssl rand -hex 32`) utilisée seulement pour le
    provisionnement : créer le profil, puis une **clé client limitée à ce profil**
    que l'intégration utilise ensuite ;
  - réglages du profil par l'API : acceptation automatique des invitations
    (désactivable), **conservation des messages** (30 j par défaut, pour la place
    disque et la confidentialité) ;
  - santé : `ping` toutes les 60 s ; **chaque appel gRPC borné à 15 s** (la
    bibliothèque officielle Node ne met ni délai ni keepalive : un daemon disparu
    sans fermer la connexion bloquerait tout) ; reconnexion 5 s pendant 12 essais
    puis délai croissant jusqu'à 5 min ;
  - file d'envoi bornée (20 messages, 5 min max) quand le daemon est coupé ;
  - envoi : texte découpé en morceaux si trop long, image en pièce jointe ;
    discussions de **groupe ignorées en réception** (un message reçu agit avec les
    droits de l'utilisateur lié : logique seulement en tête-à-tête) ;
  - contacts non liés limités à 5 messages / 15 min, puis silence.

- **[Décidé]** Conception Olvid pour mirador (module écrit à l'étape 4, après le test) :
  - le daemon tourne dans **son propre `docker compose`** sur le VPS, lancé par
    l'utilisateur (mirador ne pilote pas Docker : il lui faudrait le socket Docker,
    équivalent root). Fichier compose fourni, image figée par version, gRPC sur
    `127.0.0.1:50051` ou réseau Docker interne uniquement ;
  - client gRPC **Go généré** depuis la description protobuf officielle
    (Olvid-Bot-Protobuf) ; dépendance `google.golang.org/grpc` côté **serveur
    seulement** (jamais dans l'agent) ;
  - clé admin saisie une fois dans l'interface (secret, écriture seule, chiffré),
    utilisée pour créer la clé client du profil ; ensuite seule la clé client sert ;
  - **chaque appel gRPC avec délai** (15 s) **et keepalive HTTP/2** (le client Go le
    permet) ; ping toutes les 60 s ; même schéma de reconnexion ;
  - envoi des alertes en **tête-à-tête** au(x) contact(s) choisi(s) ; groupe en option
    si le test le valide ;
  - invitations : **acceptation automatique désactivée par défaut** ; l'interface
    affiche le lien d'invitation, les invitations en cours, le code à 4 chiffres, et
    permet de valider ;
  - réception (étape 4, optionnelle) : seul un contact lié peut répondre, et
    seulement pour **acquitter une alerte** (pas d'autre action), avec limite de débit ;
  - conservation des messages dans le daemon : 30 j par défaut, réglable ;
  - sauvegarde : le volume `/daemon/data` contient l'identité → inclus dans la
    procédure de sauvegarde documentée (sinon les contacts devront réinviter).

- **Coût — [À mesurer]** : un daemon Java pèse probablement plus que mirador-server
  lui-même. Test de l'étape 4 avec `-Xmx256m` puis `-Xmx512m`, mesure de la RAM
  réelle, du CPU et du disque. Budget à confirmer : il est **compté à part** de
  l'objectif < 256 Mio du serveur. VPS : ~3,7 Gio, ~1,4 Gio utilisés aujourd'hui
  par les conteneurs → la place existe, mais le chiffre sera reporté dans `PROGRES.md`.

- **Point à vérifier à l'étape 4** : le brief demande de savoir si le bot est
  connecté aux **serveurs Olvid** (pas seulement si le daemon répond). `ping` ne
  teste que le daemon, et un envoi peut réussir localement puis attendre le réseau.
  Pistes : statut d'envoi/réception des messages dans l'API, ou message de contrôle
  périodique vers un contact technique. Si aucune piste ne marche : un envoi non
  confirmé après N minutes compte comme une panne.

- **[Décidé]** Étape 4 : **test du daemon** avant d'écrire le module : profil perso,
  envoi à un contact (et à un groupe), mesure RAM/CPU/disque, comportement quand le
  réseau Olvid est coupé. Je fournis les commandes, l'utilisateur les lance et colle
  les sorties. Si le test échoue : Olvid abandonné, autre secours proposé.

---

## 11. Sécurité

### 11.1 Exigences clés (rappel du brief)

- Agent : aucune commande reçue, **aucun port ouvert**, binaire signé uniquement.
  Seul `mirador-collector` (étape 6) écoute, sur le LAN uniquement (§ 5.3).
- Interface : Argon2id + 2FA obligatoire, pas de compte par défaut, sessions serveur
  courtes, cookies `HttpOnly`/`Secure`/`SameSite=Strict`, CSRF, CSP stricte, journal
  lisible par CrowdSec, rôles lecture / admin, ré-saisie 2FA pour les actions
  sensibles, annulation auto au bout de 2 min des réglages qui peuvent enfermer dehors.
- Secrets chiffrés au repos, jamais ré-affichés ni journalisés.
- Processus non-root, durcissement systemd.
- CI : `go vet`, `gosec`, `govulncheck`, tests de sécurité, dépendances figées, SBOM.

### 11.2 Modèle de menaces global

| Menace | Conséquence | Parade principale |
|---|---|---|
| Serveur compromis | prise de contrôle des agents | agents sans commande, binaires signés hors serveur, config typée |
| Token d'agent volé | fausses données, saturation | token par machine, haché, révocable ; quotas ; liste d'IP nginx |
| Attaque de l'interface depuis Internet | accès aux données et réglages | filtrage par adresses (nginx), 2FA, limitation des tentatives, CrowdSec, CSP, CSRF |
| Logs malveillants (contenu non fiable) | XSS | échappement systématique, CSP sans inline |
| Expression régulière abusive | CPU à 100 % | `regexp` linéaire + limites |
| Webhook vers le réseau interne | SSRF | liste de destinations, IP privées bloquées par défaut |
| Canal de notification bloqué (vécu) | alertes perdues | surveillance des canaux, bascule, heartbeat externe |
| Disque plein sur le VPS | perte de données | quotas, plafond de stockage, alerte de remplissage |
| Agent compromis | se remplace lui-même, lit les variables d'env. des conteneurs via le proxy | droits limités à l'utilisateur de l'agent ; assistant root hors de portée ; proxy en lecture seule |
| `mirador-collector` compromis (étape 6) | faux syslog, accès SNMP/UniFi | binaire séparé de l'agent, écoute LAN seule, TLS + liste d'IP, secrets limités (SNMP lecture, compte UniFi lecture seule) |
| Serveur compromis → collecteur | écoute détournée, secrets lus | adresse d'écoute limitée aux adresses LAN déclarées par le collecteur ; config typée sans commande ; tests limités aux cibles déjà configurées ; comptes SNMP/UniFi en lecture seule |
| `X-Forwarded-For` falsifié | contournement liste d'IP / limites | en-tête cru seulement depuis l'adresse du proxy |
| Token volé : noms de métriques du serveur (§ 144) | règles d'alerte en erreur pour tout le parc | noms `mirador_*` du serveur refusés à l'ingestion ; règles robustes aux doublons ; règle `ReglesEnErreur` |
| Compte local sur une machine surveillée (§ 144) | lecture des fichiers des conteneurs par le relais Docker | relais à liste blanche de chemins, réservé à root et `mirador-agent` (iptables) |
| Serveur compromis → réinstallation (§ 144) | root sur la machine réinstallée | manifeste signé vérifié par le script (openssl ≥ 3) dès qu'une clé est connue |

### 11.3 Modèle de menaces de l'étape 1

- Pas de code. Risques : secret copié dans le dépôt, données privées dans `reference/`.
- Vérifié : pas de secret réel dans `reference/` (tokens d'exemple, IP de doc,
  `example.org`).
- À l'étape 2 : `.gitignore` des fichiers de clé (`*.key`, clés privées).

---

## 12. Nyx

- Source : `prohand/nyx-stack`, cloné en lecture seule (commit `5a54cdc`, v0.1.0,
  Rust, GPL-3.0). Code, docs et interface lus. **Aucun code repris** : seulement
  des idées, réécrites en Go avec ma propre conception.
- Architecture Nyx en bref : agent Rust en root, rapport JSON en POST toutes les
  15 s, ordres du serveur renvoyés dans la réponse, signature HMAC (clé partagée par
  hôte), PocketBase embarqué, interface React, notifications via Shoutrrr.

### 12.1 Ce que je retiens

| Idée Nyx | Ce que ça devient dans mirador | Pourquoi |
|---|---|---|
| Données lentes (conteneurs, SMART, mises à jour) envoyées **seulement si elles changent** + drapeau « resync » quand le serveur redémarre | même principe dans le protocole v1 | rapports minuscules : moins de CPU, réseau et écritures |
| Intervalle de rapport fixé par le serveur dans la réponse (borné) | idem, mais comme **valeur typée** de la config distante | pas de nouvelle connexion entrante, réglage depuis l'interface |
| Logs « en direct » à la demande : le serveur répond « quelqu'un regarde », l'agent envoie toutes les 2 s, s'arrête seul | idem, sans rien stocker en plus | zéro coût quand personne ne regarde |
| Alertes par **réconciliation** : ensemble « voulu » avec clés stables, on n'écrit que les différences ; grâce au redémarrage du serveur | base du moteur incrémental (§ 9.2) | pas de rescan, écritures minimales |
| Hystérésis (plusieurs points de marge avant de redescendre) | option par règle, en plus de la durée « pendant X min » | moins d'alertes qui clignotent |
| Battement de cœur du serveur écrit en base | distinguer « machine muette » et « serveur arrêté » après coupure | pas de fausse alerte au redémarrage |
| Détection séparée de l'envoi : événements → règles avec cadence (immédiat groupé, quotidien, hebdo, mensuel) | regroupement + **condensé** possible pour les `info` (ex. mises à jour DSM / UniFi) | moins de bruit sur Telegram |
| Modèles de messages avec **aperçu** et bouton « tester le canal » | idem pour Telegram et Olvid | demandé par le brief |
| Secret passé sur l'entrée standard et non en argument | règle générale pour tout appel externe éventuel | pas de fuite dans `ps` |
| SMART résumé en mots simples (vie restante, secteurs, octets écrits, n° de série) ; lecture **sans réveiller** les disques en veille (`-n standby`) | dans l'assistant root et le détail machine | moins d'usure, lecture plus claire |
| SNMP **100 % déclaratif** : une sonde = liste d'éléments (OID, agrégation, débit, échelle, seuils) ; préréglages = simples données | préréglages Synology (repris de la MIB actuelle), UPS, switch | ajout d'un équipement sans code |
| Sonde HTTPS qui lit le certificat sans le vérifier | sondes TLS du collecteur (§ 5.3) | comme aujourd'hui (blackbox) |
| Pages en **blocs réordonnables**, masquables, 1 à 4 colonnes, mise en page séparée ordinateur / téléphone, blocs sans objet masqués (ex. SMART sur une VM) | « vues personnalisables » de l'étape 5 | demandé par le brief, utile sur mobile |
| Arbre des hôtes : invités sous leur nœud Proxmox | vue Proxmox et dépendances (§ 9) | lecture naturelle, sert aussi aux dépendances |
| Logs repliés (compteur de répétitions) + « services les plus bavards » | page Logs | lisibilité, et aide à régler les filtres |
| Rafraîchissement suspendu quand l'onglet est caché ; service worker qui ne met jamais `/api` en cache | interface web | moins de requêtes, pas de données périmées |
| Type d'hôte (VM, physique, LXC, VPS, Proxmox) modifiable, recoupé avec la détection | champ machine dans l'interface | adapte les collecteurs (pas de SMART sur VPS) |
| Lots d'écriture toutes les N min + fusion horaire après 7 j, en transactions qui reprennent proprement | agrégation des métriques (§ 7.2) | I/O groupées, purge simple |
| Unité systemd en priorité basse (`Nice`, `IOSchedulingClass=idle`, `CPUWeight`) | déjà prévu, réglages plus bas encore (§ 6.1) | brief |
| Tests unitaires collés à chaque module ; commentaires « champ absent des anciens agents » | règle de code mirador | compatibilité du protocole suivie dans le code |

### 12.2 Ce que j'écarte

| Élément Nyx | Raison |
|---|---|
| Ordres envoyés à l'agent (mise à jour système `apt upgrade`, déploiement Git avec commandes install/build/start) | exécution à distance : **interdite** par le brief |
| Agent en root (et conteneur `privileged`, socket Docker monté) | mirador : agent sans root + assistant root figé + proxy de socket (§ 6.4, § 6.5) |
| Signature HMAC avec clé partagée stockée **en clair** sur le serveur ; binaire d'auto-mise à jour vérifié par cette même clé ; install initiale sans vérification | « qui contrôle le serveur contrôle les agents » (Nyx le dit lui-même) → mirador : Ed25519, clé privée hors serveur, token haché |
| Pas de nonce (rejeu possible 5 min) | mirador : TLS obligatoire + horodatage + identifiant de requête unique |
| Pas de file d'approbation des machines | mirador : enrôlement à usage unique + approbation dans l'interface |
| Premier compte créé par le premier visiteur ; tous admins ; sessions sans état non révocables ; pas de TOTP ni de HSTS | mirador : jeton console, rôles, sessions côté serveur, 2FA obligatoire, HSTS |
| CSP qui autorise `style-src 'unsafe-inline'` | mirador : CSP stricte sans inline |
| PocketBase (binaire embarqué lancé sur un port local) | SQLite pur Go dans le même processus, stockage derrière interfaces |
| Logs et métriques récentes seulement en RAM (perdus au redémarrage) | mirador stocke les logs (recherche sur 30 j) |
| Pas de tampon si le serveur est injoignable (métriques perdues) | mirador : tampon mémoire borné (§ 6.3) |
| Shoutrrr (URL de canal en clair, un processus par envoi), pas de bascule entre canaux | modules Go internes avec surveillance d'état et bascule (§ 10) |
| Interface React + Vite (build Node) | rendu serveur Go + peu de JS : rien à compiler côté front, maintenable seul |
| Graphiques en SVG fait main | gardé en tête comme alternative ; uPlot (canvas) préféré pour les longues séries (moins de nœuds DOM, plus fluide sur téléphone) |
| Partie « Manager » (inventaire, Kanban, tâches), Nextcloud, EDF Tempo, prises Meross, lien noVNC, serveur MCP | hors périmètre supervision, surface d'attaque en plus. **IPAM** : retenu le 08/12 à la demande de l'utilisateur, sous une autre forme (rempli tout seul, désactivable, § 158) |
| Pages de statut publiques, murs d'écran | exposition publique (page de statut finalement acceptée le 20/11 avec protections : § 84) ; murs d'écran éventuellement plus tard (clé dans le `#` de l'URL : bonne idée à garder) |
| Suivi de tunnels VPN | pas de VPN dans cette infrastructure |
| Sondes ping / HTTP / DNS depuis le serveur | un outil externe s'en charge déjà |
| Proxmox via `pvesh` lancé par l'agent | mirador garde le metric server natif (InfluxDB) + agent sur le nœud |
| Rôle Ansible, paquets .deb/.rpm | déploiement à la main par script (brief) ; paquets éventuellement plus tard |

---

## 13. Plan et critères de fin d'étape

| Étape | Livrable | Fin d'étape quand… |
|---|---|---|
| 1 | `SPEC.md`, `CLAUDE.md`, `PROGRES.md` | SPEC validée |
| 2 | `mirador-agent` → VictoriaMetrics / VictoriaLogs, assistant root, accès Docker par proxy | métriques et logs identiques à Alloy sur 1 machine en parallèle, 31 règles de `system.yml` OK, RAM/CPU/I/O < objectifs, benchmarks + fuzzing |
| 3 | `mirador-server` + stockage + enrôlement + config + mises à jour signées + `mirador-release` | test de charge 50 agents avec rapport, choix TSDB et logs chiffrés, sauvegarde/restauration testée en CI |
| 4 | Alertes + notifications (Telegram ; Olvid après test du daemon) | 70 règles importées avec rapport + alerte OOM, mode ombre, bascule testée de bout en bout |
| 5 | Interface web | 8 tableaux + pages et réglages du brief, tests de sécurité |
| 6 | Sources sans agent + `mirador-collector` **géré depuis l'interface** | InfluxDB (Proxmox, Telegraf), SNMP v3, UniFi, syslog TLS, sondes TLS, fuzzing des formats ; enrôlement, réglages, secrets, état, tests et mises à jour du collecteur dans l'interface ; Alloy retiré du collecteur seulement après validation |
| 7 | Bascule | comparaison avec l'ancienne stack, arrêt sur validation explicite |

---

## 14. Licence **[Décidé, réponse du 07/11]**

- **GPL-3.0-or-later**, comme Nyx (« version 3 de la licence, ou toute version
  ultérieure »). Texte officiel dans `LICENSE` à la racine.
- Chaque fichier Go porte un en-tête court :
  `// SPDX-License-Identifier: GPL-3.0-or-later`.
- Dépendances : licences **compatibles GPL-3.0** uniquement (MIT, BSD, ISC,
  Apache-2.0, MPL-2.0…). Vérifiées en CI à partir du SBOM, liste dans
  `THIRD-PARTY.md` à chaque version.
- Conséquences :
  - Nyx est aussi en GPL-3.0-or-later : reprendre un passage serait possible côté
    licence, mais la règle reste **demander d'abord** (brief) et citer la source ;
  - gladys-olvid (AGPL-3.0) : l'utilisateur en est l'auteur, la reprise en Go sous
    GPL-3.0 est donc possible ;
  - la base GéoIP DB-IP (CC BY 4.0) n'est pas du code : citée dans l'interface
    (« IP Geolocation by DB-IP »), comme aujourd'hui.

---

## 15. Étape 2 — choix techniques et modèle de menaces (en cours)

### 15.1 Test en parallèle d'Alloy (réponses du 07/11)

- Machine de test : **srv-test**.
- mirador envoie sous **`instance` / `host` = `srv-test-mirador`** (mêmes `job`,
  `site`, `env`) : pas de mélange avec les séries d'Alloy, comparaison directe dans
  les dashboards.
- Sur cette machine, **Alloy envoie sous le nom `srvtest`** (`OBS_NAME`, sans
  tiret) : c'est ce nom qu'il faut comparer à `srv-test-mirador` (précision du
  08/11). Le script d'installation refuse un nom identique à celui d'Alloy
  en mode étape 2 seulement (même base) ; vers mirador-server (base séparée),
  le même nom est permis (correction du 11/11, à l'enrôlement de srv-test).
- Les alertes déclenchées pour `srv-test-mirador` **partent normalement** (utile
  pour comparer).
- Accès d'ingestion : une ligne de token en plus dans la `map` nginx actuelle
  (essai vers VictoriaMetrics seulement ; avec mirador-server, plus de `map` : § 16.5).

### 15.2 Choix (avec leur coût)

| Choix | Raison | Coût mesuré ou attendu |
|---|---|---|
| Go 1.27.5 (dernière version disponible ; 1.27.3 → 1.27.4 le 11/11 pour GO-2026-6859 ; 1.27.4 → 1.27.5 et `golang.org/x/net` v0.64.0 le 11/12 pour GO-2026-7037, 7038, 7039, 7049, 7051, 7052), fixée dans `go.mod` (`toolchain`) | versions maintenues = correctifs de sécurité ; `govulncheck` propre | aucun |
| Module Go `mirador-stack` (nom du brief) | demandé tel quel | aucun |
| Une seule dépendance pour l'instant : `klauspost/compress` (snappy, zstd) | plus rapide que la bibliothèque standard, sans cgo, licence BSD | +~0,3 Mo de binaire |
| Encodeur protobuf *remote write* écrit à la main | 4 messages simples ; évite une grosse bibliothèque et ses allocations | **0 allocation** pour 576 points, 0,17 ms |
| Lot réutilisé + étiquettes en tableau fixe + « interneur » de chaînes | pas d'allocation par point | **0 allocation** par point |
| Lecture de `/proc` dans un tampon réutilisé, analyse en octets | pas de découpage en chaînes | 43 petites allocations par cycle (ouverture des fichiers), cycle complet 0,18 à 0,22 ms |
| Chemins de fichiers calculés une fois au démarrage | évite une allocation par fichier et par cycle | — |
| `statfs` avec délai (5 s) pour NFS/CIFS/sshfs, montage bloqué sauté ensuite | un serveur NFS mort bloquait toute la collecte (problème connu de node_exporter) | une goroutine par montage réseau et par cycle |
| Liste des capteurs de température relue toutes les 10 min seulement | lire les dossiers à chaque cycle coûte des allocations | — |
| Collecte et envoi dans deux goroutines séparées | un serveur lent ne retarde pas la collecte ; à l'arrêt, 5 s pour vider la file | — |
| File d'envoi en mémoire, bornée (8 Mio par défaut), les plus anciens jetés | jamais d'écriture disque, jamais de croissance sans limite | 8 Mio ≈ 2 300 cycles (≈ 19 h à 30 s) à ~3,5 Ko par lot compressé |
| Reprise : délai doublé de 1 s à 5 min, ± 20 % d'aléa | 25 agents ne reviennent pas tous en même temps après une coupure | — |
| HTTP 400 (et 413 depuis l'étape 3) → lot abandonné ; 401/403/429/5xx → on garde et on réessaie | un lot mal formé ne bloque pas la file ; un token pas encore ajouté dans nginx ne fait rien perdre | — |
| `GOMEMLIMIT` à 25 Mio par défaut (si systemd ne le fixe pas) | le ramasse-miettes travaille plus tôt, la RAM reste basse | un peu plus de CPU de ramassage, négligeable à ce volume |
| Configuration locale au format `CLE=valeur` (comme `/etc/default`) | lisible et modifiable à la main, sans dépendance YAML ; clé inconnue = erreur | — |
| Token dans un fichier séparé, refusé s'il est lisible par tous | le fichier de configuration peut être lu, copié ou affiché sans exposer le token | — |
| Compilation `CGO_ENABLED=0`, `-trimpath`, `-buildid=` | binaire statique et **reproductible** (vérifié : mêmes empreintes après vidage du cache) | binaire 7,3 Mo (amd64), 6,7 Mo (arm64) |
| Métriques internes `mirador_agent_*` (RAM, CPU, file, envois, durée et erreurs par collecteur) | supervision de la supervision (brief) | ~30 séries par machine |

### 15.2 bis Partie 3 : systemd, mises à jour, Docker

| Choix | Raison | Coût |
|---|---|---|
| systemd par **D-Bus** (`godbus/dbus`), lecture seule, une connexion permanente | aucun `systemctl` lancé ; méthodes de lecture autorisées sans droits | +0,45 Mo de binaire ; décodage par réflexion, acceptable à ce rythme |
| État des unités : **un** appel `ListUnits` toutes les 60 s | une seule requête pour toutes les unités | négligeable |
| Redémarrages (`NRestarts`) et « activé mais arrêté » : un appel par service, **toutes les 5 min** ; dernière valeur renvoyée toutes les 60 s | les règles (1 h, 10 min) n'ont pas besoin de plus | ~2 appels D-Bus par service toutes les 5 min |
| Mêmes exclusions qu'`obs-systemd.sh` ; liste perso dans `MIRADOR_SYSTEMD_IGNORER` | évite les fausses alertes déjà réglées chez l'utilisateur | — |
| Pas d'étiquette `type` sur `node_systemd_unit_state` (contrairement à node_exporter) | elle demande un appel D-Bus par service à chaque passage ; aucune règle ni dashboard ne l'utilise | — |
| Mises à jour : `/usr/bin/apt-get --simulate --quiet dist-upgrade`, **toutes les 6 h**, en tâche de fond, sans root, environnement minimal (`LANG=C`), sortie limitée à 2 Mio, délai 2 min | la simulation lit les listes déjà téléchargées par `apt-daily` ; aucun fork répété | un processus toutes les 6 h |
| Nouvelles métriques : `apt_upgrades_pending`, `apt_upgrades_security_pending` (origine contenant `-security`), `node_reboot_required` (`/run/reboot-required`) | absentes de la stack actuelle, demandées par le brief | 3 séries |
| Docker par **proxy de socket** (`MIRADOR_DOCKER`, désactivé par défaut) : `http://127.0.0.1:PORT` ou `unix:///chemin` uniquement | jamais le socket Docker direct (réponse 3) ; jamais un proxy distant (non chiffré) | 1 + 2 × N requêtes locales toutes les 60 s (N = conteneurs) |
| Décodage JSON limité aux champs utiles, réponse bornée à 4 Mio | les variables d'environnement des conteneurs ne sont jamais lues (vérifié par un test) | allocations à chaque passage (60 s), acceptables |
| Mesures rares renvoyées à chaque passage | sinon VictoriaMetrics juge la série disparue après 5 min et les règles ne la voient plus | quelques points de plus |

**Certificats** : prévus en partie 3 au départ, déplacés en **partie 4** (assistant
root). `/etc/letsencrypt/live/` et `/etc/pve/` ne sont lisibles que par root :
l'agent sans droits ne peut pas les lire.

### 15.2 ter Partie 4 : assistant root

| Choix | Raison | Coût |
|---|---|---|
| Même binaire, option `-collecte-root`, **copie posée par le script d'installation** dans un dossier root (jamais touchée par la mise à jour automatique) | un agent compromis ne peut pas modifier ce que root exécute (réponse 3) | ~8 Mo de disque |
| Lancé par un **timer systemd toutes les 15 min** (oneshot), puis s'arrête | aucun processus root permanent | quelques ms de CPU toutes les 15 min |
| Écrit `/run/mirador-agent/root.json` (tmpfs), de façon atomique, droits `0640` | pas d'écriture disque ; l'agent ne lit jamais un fichier à moitié écrit | < 1 Ko |
| Programmes figés : `/usr/sbin/iptables -S INPUT`, `/usr/sbin/ip6tables -S` (IPv6, § 229), `/usr/sbin/nft list ruleset`, `/usr/sbin/smartctl --scan-open --json` puis `--json --all --nocheck=standby [-d type] /dev/…` | aucune commande ni argument ne vient de la configuration ; nom de disque et type vérifiés par expression régulière | — |
| Programme refusé s'il n'appartient pas à root ou s'il est modifiable par un autre | défense en profondeur avant de lancer quoi que ce soit en root | un `stat` |
| SMART relu toutes les **30 min** (mesure précédente reprise entre-temps) ; disques en veille **non réveillés** | moins d'usure (idée de Nyx) ; les règles SMART ont des durées de 5 à 20 min | — |
| Certificats lus en Go (`crypto/x509`), motifs `MIRADOR_CERTIFICATS` (défaut : ceux d'`obs-certs.sh`), dédoublonnage par inode | `/etc/letsencrypt/live` et `/etc/pve` réservés à root ; plus d'`openssl` | — |
| Attributs SMART gardés : `Reallocated_Sector_Ct`, `Current_Pending_Sector`, `Offline_Uncorrectable`, `Reported_Uncorrect`, `UDMA_CRC_Error_Count` (brut) | ceux des règles et dashboards + signes de dégradation | quelques séries par disque |
| Activation par la configuration locale (`MIRADOR_PAREFEU`, `MIRADOR_SMART`), décidée par le script d'installation (détection, comme `obs-agent-install.sh`) | même logique qu'aujourd'hui (pare-feu : VPS ou INPUT restrictif ; SMART : machines physiques) | — |
| Côté agent : fichier relu seulement s'il a changé ; valeurs renvoyées toutes les 60 s ; fichier de plus de 2 h ignoré, son âge envoyé (`mirador_agent_root_age_seconds`) | assistant arrêté = détectable par une alerte (étape 4) au lieu de valeurs figées | — |

### 15.2 quater Partie 5a : logs du journal

| Choix | Raison | Coût mesuré ou attendu |
|---|---|---|
| **Un seul** `/usr/bin/journalctl --follow -o json` permanent, options figées, relancé avec délai croissant s'il meurt | lecture native = libsystemd (cgo) ; pas de fork répété | un processus permanent (RAM à mesurer sur srv-test) |
| `-p 0..6` : le niveau debug est jeté **par journalctl** | filtrage à la source (comme Alloy, mais plus tôt) | moins de lignes à lire |
| `--output-fields` limité à 5 champs | moins de JSON à lire | — |
| Reprise par curseur (`--after-cursor`, au plus 12 h en arrière) ; sans curseur, départ à la fin (`-n 0`) | pas de relecture complète ; pas de déluge au premier démarrage | — |
| Curseur écrit sur disque **au plus toutes les 5 min** et à l'arrêt (écriture atomique, `/var/lib/mirador-agent/journal.cursor`) | « aucune écriture disque en régime normal, ou très rare » | ~70 octets / 5 min |
| Bruit jeté (mêmes motifs qu'Alloy), limite **200 lignes/s, rafale 500** (seau à jetons), lignes jetées comptées | protège le serveur si une machine s'emballe | — |
| **Masquage à la source** : modèles `mots_de_passe`, `tokens`, `cles_api`, `autorisation`, `cartes` (clé de Luhn) actifs ; `emails` disponible ; jusqu'à 10 expressions perso (`MIRADOR_MASQUAGE_PERSO_1..10`, 256 caractères max) | brief ; moteur `regexp` linéaire ; chaque modèle n'est essayé que si un mot-indice est présent | **13 µs par ligne** (benchmark), soit ≈ 0,02 % d'un cœur à 16 lignes/s |
| Ligne coupée à 16 Kio, ligne lue limitée à 256 Kio | protection mémoire | — |
| Compteurs calculés par l'agent (§ 4.6 bis) : `mirador_logs_lines_total{level}`, `mirador_logs_dropped_total{reason}`, `mirador_logs_ssh_auth_failures_total`, `mirador_logs_kernel_disk_errors_total`, `mirador_logs_oom_kills_total{process}` (50 processus max, puis « autre ») | alertes de logs sans relire les logs côté serveur | quelques séries |
| Envoi : format `jsonline` de VictoriaLogs, JSON écrit à la main, **gzip** (niveau rapide), lot toutes les 5 s ou 512 Kio, file bornée à **4 Mio** | mêmes étiquettes qu'Alloy (`host`, `job`, `site`, `env`, `unit`, `level`, `ident`) ; `_stream_fields` ajouté automatiquement à l'URL | gzip choisi car accepté partout ; zstd possible ensuite (à vérifier sur la version de VictoriaLogs) |

### 15.2 quinquies Partie 5b : logs Docker

| Choix | Raison | Coût |
|---|---|---|
| Lecture par le **proxy de socket** (`/containers/{id}/logs?follow=1&timestamps=1`), GET seulement (vérifié par un test) | même règle que les métriques Docker (réponse 3) | une connexion HTTP locale ouverte par conteneur en marche |
| Liste des conteneurs relue toutes les 30 s ; un flux par conteneur ; tampon de 16 Kio | suit les créations et arrêts de conteneurs | ~16 Kio + une goroutine par conteneur |
| Au premier passage, départ à « maintenant » ; après une coupure, reprise à la dernière ligne reçue, **sans doublon** (testé) | pas de déluge au démarrage ; rien de perdu après un redémarrage de conteneur ou une coupure du proxy | rien sur disque (position en mémoire) |
| Formats multiplexé (sans TTY) et brut (avec TTY) gérés ; trame > 1 Mio jetée | protection mémoire | — |
| Mêmes étiquettes qu'Alloy : `job="docker"`, `container`, `stream` | dashboard Logs inchangé | — |
| Même filtrage, même **limite de débit partagée** avec le journal, même masquage | comme le `stage.limit` d'Alloy (par machine) | — |
| Compteur `mirador_logs_container_crash_lines_total{container}` (`panic:`, `FATAL`, `Segmentation fault`), 200 conteneurs max | règle ConteneurEnBoucle (§ 4.6 bis) sans relire les logs | quelques séries |

À vérifier sur srv-test : vrai `journalctl` (pas de journal ici), RAM de
journalctl, et acceptation du format par VictoriaLogs v1.52.0 (le lancement
local de VictoriaLogs a été refusé par le contrôle de sécurité de
l'environnement de développement).

### 15.2 sexies Partie 6 : prévu pour le serveur, désactivé

> **Branché à l'étape 3, partie 5** (§ 16.7), seulement quand `MIRADOR_SERVEUR`
> est renseigné ; le mode de l'étape 2 (VictoriaMetrics) reste inchangé.

Code écrit et testé, **non branché** sur la boucle de l'agent tant que
`mirador-server` n'existe pas (étape 3).

| Élément | Ce qui est prêt | Garde-fous testés |
|---|---|---|
| Protocole v1 (`internal/protocole`) | chemins `/api/agent/v1/…` (enroll, metrics, logs, config, update, binary, heartbeat), en-têtes `X-Mirador-Protocole` et `X-Mirador-Version`, messages typés | partagé par l'agent et le futur serveur |
| Configuration distante (`internal/agent/distant`) | document JSON de réglages **facultatifs** (intervalles, tampons, exclusions, collecteurs, filtres et masquage des logs, niveau de log, rythme de récupération 5 min à 1 h) ; requête conditionnelle **ETag** (304 = rien transféré) | tout champ inconnu fait refuser le document entier (commande, script, adresse du serveur, chemin de fichier : **absents du schéma**) ; mêmes bornes que le fichier local ; en cas d'erreur, la configuration actuelle est gardée ; fuzzing |
| Enrôlement | jeton à usage unique → « en attente » → nouvelle demande toutes les 30 s → token définitif écrit en `0600` (atomique) | refus explicite géré ; identifiant aléatoire par installation |
| Mise à jour signée (`internal/agent/majagent`) | vérification du manifeste **avant** téléchargement, puis du binaire ; installation dans `/var/lib/mirador-agent/bin/`, `-self-test` du nouveau binaire, lien `current` remplacé de façon atomique, marqueur d'essai, `Confirmer()`, `RetourArriere()` (option `-retour-arriere`) ; seules la version actuelle et la précédente sont gardées | signature Ed25519 sur un message qui inclut version, architecture, SHA-256, taille et autorisation de retour arrière (tout champ modifié casse la signature) ; 2 clés publiques possibles (rotation) ; **aucune clé intégrée = aucune mise à jour** ; version plus ancienne refusée sauf instruction signée ; binaire qui rate son self-test supprimé, lien inchangé |
| Clés publiques | `cles/publiques.txt`, intégrées par `make agent` (`-ldflags -X`) | vide aujourd'hui (la clé sera créée avec `mirador-release` à l'étape 3) ; jamais de clé privée dans le dépôt | **Remplacé le 11/11 : clé posée à l'installation (§ 18.25).**

Orchestration prévue (partie 7) : après la bascule, l'ancien agent s'arrête,
systemd lance le nouveau ; s'il ne démarre pas, `OnFailure=` lance l'unité
`mirador-agent-retour` (ancien binaire, `-retour-arriere`) ; s'il démarre mais
ne joint pas le serveur dans les minutes qui suivent, il se remet lui-même à la
version précédente. Le serveur voit l'échec dans le battement suivant.

### 15.2 septies Partie 7 : installation et unités systemd

- Script `deploy/agent/mirador-agent-install.sh` : une commande, rejouable,
  options `--detection`, `--afficher-config`, `--desinstaller` ; détection
  comme `obs-agent-install.sh` (Docker, INPUT restrictif, machine physique) ;
  reprend `/etc/obs-systemd-ignore` dans `MIRADOR_SYSTEMD_IGNORER`.
- Fichiers : `/etc/mirador-agent/` (root:mirador-agent, 0750 ; config et token
  0640), `/var/lib/mirador-agent/bin/` (à l'agent : mise à jour sans root),
  `/usr/local/lib/mirador-agent/mirador-agent` (copie root de l'assistant).
- `mirador-agent.service` : utilisateur `mirador-agent` + groupe
  `systemd-journal`, aucune capacité, `Nice=19`, `CPUWeight=10`,
  `IOSchedulingClass=idle`, `MemoryMax=150M`, `GOMEMLIMIT=25MiB`, système en
  lecture seule sauf `/var/lib/mirador-agent`, `/home` en lecture seule (pour
  que `statfs` voie les vrais montages), appels système en liste blanche
  (`@system-service`, refus = erreur et non arrêt brutal), familles réseau
  `AF_INET/AF_INET6/AF_UNIX`.
- `mirador-agent-root.service` + `.timer` (15 min) : root, groupe
  `mirador-agent` pour le fichier de résultat, capacités limitées
  (`CAP_NET_ADMIN`, `CAP_NET_RAW`, `CAP_SYS_RAWIO`, `CAP_SYS_ADMIN`,
  `CAP_DAC_READ_SEARCH`), **aucun trafic IP** (`IPAddressDeny=any`), système en
  lecture seule sauf `/run/mirador-agent` (et le verrou d'iptables).
- `mirador-agent-retour.service` : lancé par `OnFailure=` après 5 échecs de
  démarrage en 5 min, seulement s'il y a une mise à jour en essai.
- Proxy Docker : conteneur `mirador-docker-proxy`
  (`tecnativa/docker-socket-proxy:v0.5.0`, version figée), socket en lecture
  seule, `CONTAINERS=1`, `POST=0`, `INFO=0`, système de fichiers en lecture
  seule, 64 Mio max (32 jusqu'au 25/11 : 29,8 utilisés, trop juste),
  écoute sur `127.0.0.1:12375` seulement. Un proxy existant
  peut être réutilisé (`--docker-proxy`). Depuis le 24/11 (§ 126) : sur son
  propre réseau Docker `mirador-docker`, adresse fixe `172.31.254.2`.
- Binaires : dans la Release de chaque version (agent signé et son
  manifeste) ; la CI ne garde plus d'artefact depuis le 16/11 (le
  stockage Actions, 0,5 Go par mois partagé avec les paquets privés,
  était plein). L'image du serveur sur ghcr.io est publique (ne compte
  pas). Le workflow `nettoyage` (chaque lundi, à la demande) supprime tout
  artefact qui resterait, avec le jeton de l'exécution (droit « actions »
  seulement, commande `gh`, aucune action tierce).
- Guide pas à pas : `docs/installation-agent.md`. Mesures sur la machine :
  `deploy/agent/mesurer.sh` (lecture seule, compare à Alloy).

### 15.3 Différences connues avec node_exporter / Alloy

- `node_cpu_seconds_total` : pas de ligne « cpu » totale (node_exporter ne l'envoie
  pas non plus) ; temps en secondes (÷ 100), comme node_exporter.
- `node_systemd_unit_state` : **une seule série par unité** (`state="failed"`,
  0 ou 1) au lieu de deux chez Alloy (`active` + `failed`) ; seules les unités
  réellement chargées (`LoadState=loaded`, comme node_exporter). Les règles et
  dashboards n'utilisent que `state="failed"`. Mesuré le 09/11 sur srv-test :
  438 séries `unit_state` avant correction contre 382 chez Alloy ; attendu
  après : ~190. Total machine attendu ~600 séries contre 1 053 pour Alloy.
- `node_systemd_timer_last_trigger_seconds` (Alloy) : non envoyé, inutilisé.
- `node_hwmon_temp_celsius` : même règle de nommage de l'étiquette `chip`, réécrite.
  À comparer sur srv-test (peut-être sans capteur, c'est une VM).
- Seules les 42 métriques utilisées (+ ajouts § 4.1) sont envoyées : les
  dashboards communautaires comme « Node Exporter Full » seront incomplets pour
  `srv-test-mirador`. Voulu.

### 15.3 bis Règle de calcul du budget mémoire **[Décidé, mesure du 09/11]**

- Budget de l'agent (< 30 Mio) = mémoire résidente de `mirador-agent`
  **+ mémoire propre (`RssAnon`) de son `journalctl`**.
- La partie `RssFile` de `journalctl` (fichiers du journal projetés en mémoire,
  ~52 Mo sur srv-test) n'est pas comptée : c'est du cache de fichiers,
  partagé avec journald et récupérable par le noyau, pas de la mémoire prise
  par l'agent. Mesure : `RssAnon` = 292 Ko, `RssFile` = 52 Mo.
- `mesurer.sh` affiche les deux (colonne « propre moy »).

### 15.4 Modèle de menaces (parties 1 et 2)

| Menace | Parade |
|---|---|
| Fichier de configuration modifié par un tiers | lu seulement au démarrage ; clé inconnue, valeur hors bornes ou expression invalide = refus de démarrer ; aucun champ ne peut contenir de commande |
| Token volé en lisant la configuration | token dans un fichier à part, `0600`/`0640`, refusé s'il est lisible par tous |
| Interception ou faux serveur | HTTPS obligatoire (TLS 1.2 minimum, certificat vérifié) ; `http://` accepté seulement vers `127.0.0.1` |
| Identifiants dans l'URL qui fuiraient dans les journaux | refusés par la validation |
| Contenu de `/proc` inattendu (noyau différent, fichier tronqué) | analyseurs tolérants, testés par fuzzing ; fichier > 4 Mio refusé |
| Montage réseau bloqué | délai de 5 s, montage sauté ensuite |
| Serveur injoignable longtemps | file bornée en mémoire, plus anciens lots jetés et comptés |
| Agent qui consomme trop | `MemoryMax=150M` (systemd, partie 7), `GOMEMLIMIT`, priorité basse |
| Proxy Docker détourné pour écrire | l'agent n'envoie que des GET (vérifié par un test) ; le proxy doit être en `POST=0` |
| Secrets dans les variables d'environnement des conteneurs | jamais décodés ni envoyés (test dédié) ; un agent compromis pourrait les lire via `inspect` : limite connue du proxy, notée § 6.5 |
| Proxy Docker distant | refusé par la validation : 127.0.0.1 ou socket Unix seulement |
| `apt-get` remplacé par un programme piégé | chemin absolu figé `/usr/bin/apt-get` (appartient à root) ; aucun argument ne vient de la configuration |
| D-Bus | lecture seule ; aucune méthode qui démarre, arrête ou modifie une unité n'est appelée |
| Assistant root détourné par l'agent | l'agent ne peut ni modifier son binaire (dossier root), ni sa configuration (`/etc/mirador-agent`, root), ni ses arguments (fixés dans l'unité systemd) ; il ne fait que lire le résultat |
| Fichier `root.json` falsifié | écrit par root dans `/run/mirador-agent` ; côté agent : taille bornée (1 Mio), champs inconnus refusés |
| Programme externe remplacé (`iptables`, `smartctl`) | chemin absolu figé ; refusé s'il n'appartient pas à root ou s'il est modifiable par d'autres |
| Injection par un nom de disque | nom (`/dev/…`) et type (`sat`, `megaraid,0`…) vérifiés ; aucun shell : arguments passés tels quels |
| Lecture de clés privées par l'assistant | un fichier sans certificat est seulement compté comme erreur ; son contenu n'est ni gardé ni envoyé |
| Assistant qui consomme ou bloque | délai de 1 min par programme, sortie bornée à 4 Mio ; durcissement systemd en partie 7 (pas de réseau sortant, système en lecture seule sauf `/run/mirador-agent`) |
| Token visible par d'autres utilisateurs de la machine | `/etc/mirador-agent/token` en 0640 root:mirador-agent ; affiché une seule fois (ligne nginx) |
| Binaire de test falsifié entre la CI et la machine | empreinte `SHA256SUMS` à vérifier (guide § 1) ; transfert par `scp` |
| Proxy Docker exposé | écoute sur 127.0.0.1 seulement, lecture seule, écritures refusées (`POST=0`) |
| Agent qui modifie ses propres unités ou sa configuration | fichiers à root ; l'agent n'écrit que dans `/var/lib/mirador-agent` |
| Données sensibles dans les logs | masquage dans l'agent **avant** envoi ; testé (mots de passe, tokens, en-têtes, cartes) |
| Expression de masquage abusive | moteur linéaire, 10 expressions max de 256 caractères, ligne coupée à 16 Kio |
| Curseur de journal falsifié | format vérifié (`^[A-Za-z0-9=;_-]+$`) ; passé comme argument, jamais à un shell |
| Log qui casse le JSON (guillemets, octets invalides, codes couleur) | échappement maison testé par fuzzing ; octets invalides remplacés |
| journalctl bloqué | arrêt par SIGTERM, attente de 2 s maximum |

---

## § 16 à § 550 : dans les archives

- `docs/archives/SPEC-016-150.md`, `docs/archives/SPEC-151-300.md`, `docs/archives/SPEC-301-450.md`,
  `docs/archives/SPEC-451-550.md`.
- Liste de tous les titres : `docs/archives/README.md`. Ces décisions restent valables.

---

## 551. « Mirador » avec sa majuscule et deux textes corrigés (demande du 30/12) **[Validé le 31/12]**

- **Vu** : le site et la documentation écrivent « Mirador », l'interface « mirador ». L'aide des machines en attente disait « une par une » alors qu'un bouton les approuve toutes. En anglais, « Pays des adresses (GéoIP) » avait deux noms.
- **Maintenant** : « Mirador » partout où c'est le nom du produit : pages, titres, logo, application installée, notifications, mails, messages de l'agent, traductions ; puis, après la 0.55.2, les scripts d'installation et le playbook Ansible. « Address countries (GeoIP) » partout en anglais.
- **Reste en minuscules** : ce qui est technique, sinon des réglages déjà en place ne marcheraient plus. Commandes et services (`mirador-agent`), mesures (`mirador_…`, `job="mirador"`), comptes proposés (CrowdSec, bases de données), format de log nginx et Apache, origine des règles, nom dans l'application de codes 2FA, motif des bannissements envoyés à CrowdSec.
- **Bases déjà en service** : au démarrage, les règles fournies prennent le nouveau texte, une seule fois. Un texte réécrit par l'utilisateur ne change pas, ni l'activation ou les seuils.
- **Anciens messages** (alertes passées, agents pas encore à jour) : gardés comme ils sont, et toujours traduits en anglais.
- **À savoir** : les titres des notifications et des mails changent (« [Mirador] … », « Mirador : … »). Un tri de mails sensible aux majuscules est à adapter.
- **Écarté** : changer aussi les identifiants techniques (risque réel, rien à y gagner à l'écran).

**Menaces** : aucune, textes seulement. **Coût** : au démarrage, une comparaison de textes par règle ; en anglais, un second essai seulement pour un texte sans traduction qui cite « mirador ». **Tests** : `TestMajusculeReglesEnBase`, `TestAncienTexteEnMinuscules`, et `TestTextesDesPages` refuse maintenant « mirador » en minuscules dans un texte.

## 552. Une erreur n'arrête plus tout le serveur (demande du 30/12) **[Validé le 31/12]**

- **Vu** : une erreur de programme dans une tâche de fond arrêtait tout Mirador, même pour une fonction secondaire (images Docker, HetrixTools…).
- **Maintenant** : `internal/gardien` lance chaque tâche. En cas d'erreur, il l'écrit dans les logs avec le détail, prévient, et relance seulement cette tâche après 1 s, puis 10 s, 1 min, 5 min et 15 min si elle retombe.
- **Tâches essentielles** (réception, alertes, regroupement, envoi) : pas relancées sur place. Un verrou ou un état à moitié écrit pourrait rester ; le serveur s'arrête proprement et Docker le relance de zéro.
- **Travaux lancés à part** par une page ou une tâche : protégés aussi, le travail est perdu mais pas le serveur. Trois verrous rendus sûrs (motifs des logs, flux bloqués).
- **Message** : un par tâche et par heure au plus ; ligne orange pendant 24 h dans Santé de Mirador.
- **Limite, à dire clairement** : Go ne permet pas de rattraper un « fatal error » (deux écritures en même temps dans une table, mémoire épuisée). Le plantage de la 0.49 était de ceux-là : il aurait eu lieu quand même. C'est le § 553 qui le rend visible.
- **Écarté** : un programme séparé par fonction (mémoire multipliée) . Le même gardien dans l'agent et le collecteur, écarté ici, a été ajouté ensuite (§ 557).

**Menaces** : le texte d'une erreur peut contenir une donnée reçue ; seules les erreurs de Go elles-mêmes sont montrées, sinon le type. Une tâche qu'on ferait planter exprès attend de plus en plus longtemps, sans remplir les messages. **Coût** : nul tant que tout va bien. **Tests** : `TestTourner`, `TestEssentielle`, `TestRattraper`, `TestArretPendantLaPause`, `TestIncidentsBornes`, et `TestTravauxProteges` qui refuse tout nouveau travail lancé sans protection.

## 553. Mirador dit quand il s'est arrêté tout seul (demande du 30/12) **[Validé le 31/12]**

- **Vu** : après un plantage, Docker relance Mirador en quelques secondes et rien ne le dit.
- **Maintenant** : au retour, un message (heure, durée sans surveillance, cause) et une ligne orange pendant 24 h. Santé de Mirador garde les derniers arrêts, avec la version.
- **Comment** : `marche.json` dans le dossier des données, dont la date est rafraîchie chaque minute. Go écrit la trace d'un plantage dans `plantage.txt` ; au démarrage suivant elle devient `plantage-dernier.txt`.
- **Causes** : mise à jour, arrêt demandé, erreur du programme (nom de la fonction), machine redémarrée brutalement (numéro de démarrage du noyau), arrêté net (mémoire, `docker kill`).
- **Plantage en boucle** : un message par heure, avec le nombre d'arrêts passés sous silence.
- **Écarté** : lire les journaux de Docker (demanderait un accès au Docker de la machine) ; une table de la base (illisible si c'est elle qui est en cause).

**Menaces** : la trace reste sur le serveur, lisible par son compte seulement ; l'écran montre la première ligne à l'administrateur seul. Fichier abîmé ou effacé : le serveur démarre quand même. **Coût** : une date changée par minute, quelques Kio. **Tests** : `TestPlantage` (vrais plantages dans un programme à part), `TestArrets`, `TestAnnoncer`, `TestFichierAbime`, `TestMarcheDuServeur`.

## 554. Réponses venues d'Internet : essais avec des données abîmées (demande du 30/12) **[Validé le 31/12]**

- **Fait** : huit lecteurs essayés avec des réponses faussées au hasard : fiches de domaines (RDAP), failles (OSV et CVSS), listes d'adresses, registres d'images, certificats publics, DNS, bases de pays. Aucun ne plante.
- **Un défaut trouvé** : dans une liste d'adresses malveillantes, une seule ligne de plus de 64 Kio faisait perdre toute la suite, sans le dire. Corrigé.
- **Après chaque fusion et le dimanche** (pas sur les branches, pour économiser les minutes de GitHub) : un troisième lot « Internet » dans la CI. Neuf essais de ce genre existaient dans le dépôt sans jamais être lancés : ils le sont. En tout, 42 cibles.

**Menaces** : c'est le sujet même. **Coût** : rien en service ; environ 7 minutes de CI par fusion. **Tests** : les onze cibles `Fuzz…` du lot, et `TestLigneDemesuree`.

## 555. Domotique : accès en lecture seule (demande du 30/12) **[Validé le 31/12]**

- **Maintenant** : Réglages › Domotique crée un jeton ; `GET /api/v1/state` rend l'état en JSON (alertes, machines, sondes, conteneurs, tâches, sauvegardes). Exemples prêts à coller pour Home Assistant, Gladys et `curl`.
- **Des nombres seulement** au départ ; les noms des machines et des alertes sur une case à part.
- **Mêmes comptes que l'interface** : silences, conditions en attente et alertes prises en charge ne comptent pas.
- **Coupé par défaut**, aussi dans Réglages › Fonctions. Le code 2FA est demandé pour ouvrir ou montrer plus, pas pour couper.
- **Compte impossible** (stockage en panne) : réponse 503, jamais « tout va bien ».
- **Écarté** : MQTT (un serveur de plus à régler) ; un compte par appareil ; toute action, même « prendre en charge ».
- **Pas dans l'export de configuration** : un jeton se recrée en un clic.

**Menaces** : jeton volé → il ne lit que des nombres (ou des noms si la case est cochée) et n'ouvre aucune autre page ; il se remplace en un clic. Jeton de 256 bits, gardé en empreinte SHA-256, comparé en temps constant, jamais accepté dans l'adresse (elle finirait dans les logs d'un proxy). La liste d'adresses autorisées passe avant. 60 lectures par minute et par adresse ; refus notés dans l'audit, en nombre borné. **Coût** : une réponse calculée toutes les 10 s au plus, quel que soit le nombre de lecteurs ; mesures dans `PROGRES.md`. **Tests** : `TestDomotique`, `TestDomotiqueLimites`.

## 556. Clavier et lecteurs d'écran (demande du 30/12) **[Validé le 31/12]**

- **Contrôle** : l'outil axe-core passé sur plus de 400 pages de la démonstration. 14 sortes de défauts au départ, 3 à la fin.
- **Corrigé** :
  - Logs : l'heure est un vrai bouton qui ouvre le détail ; la souris clique toujours toute la ligne.
  - Dessins avec des liens (cartes, frises, schéma réseau) : leurs liens étaient cachés aux lecteurs d'écran.
  - Colonnes sans titre : elles ont un nom (« Actions », « Machine »…).
  - Barre du haut et écran mural : repères de page et titre principal.
  - Contrastes : écran mural et classements des flux bloqués. Liens au milieu d'un texte : soulignés d'un trait fin.
  - Petites cibles (étoile des tableaux, calendrier des silences, noms de machines) : 24 px.
- **Laissé, volontairement** :
  - Un lien ou une case dans un titre repliable (alertes, sondes, cybersécurité) : utilisable au clavier et permis par la norme HTML ; le sortir du titre coûterait un clic à tous.
  - Colonnes d'actions : l'outil veut un texte visible, le nom donné aux lecteurs d'écran suffit.
  - « Modifier le menu » : signalé seulement quand le menu est à moitié défilé.

**Menaces** : aucune. **Coût** : aucun, balises et couleurs seulement. **Test** : axe-core avant et après, et les contrastes dans les huit apparences, jour et nuit.

## 557. Une erreur n'arrête plus tout l'agent ni tout le collecteur (demande du 30/12) **[Validé le 31/12]**

- **Vu** : le § 552 protégeait le serveur seulement. Dans le collecteur, une réponse mal lue d'UniFi ou d'un paquet NetFlow arrêtait aussi SNMP, syslog et les sondes.
- **Collecteur** : chaque relevé a son gardien (un par équipement SNMP, UniFi, Leazone, chaque exporteur, carte de gestion, VMware, sauvegardes, scan, découverte, sondes). Un message syslog ou un paquet NetFlow illisible : lui seul est perdu.
- **Agent** : un relevé en erreur est mis de côté 1 min, puis 5 min, 15 min et 1 h ; les autres mesures partent. Logs, pannes en direct, trafic web, vérifications : protégés aussi.
- **Relance propre** : ce qu'une tâche avait lancé s'arrête avant qu'elle reparte, rien ne tourne en double.
- **Erreurs à la chaîne** : une trace par minute et par tâche dans les logs, les autres sont comptées.
- **Reste essentiel** (le programme redémarre) : la liaison avec le serveur, les envois et la boucle principale. Et un « fatal error » de Go ne se rattrape toujours pas (§ 552).

**Menaces** : un équipement du réseau qui envoie exprès un message piégé ne coupe plus la surveillance des autres et ne remplit pas les logs. **Coût** : voir `PROGRES.md`. **Tests** : `TestLancer`, `TestErreursRepetees`, `TestReleveEnErreur`, `TestPaquetFatal`, `TestMessageFatal`.

## 558. L'agent ne reste plus arrêté après plusieurs plantages (demande du 30/12) **[Validé le 31/12]**

- **Vu** : systemd abandonne après 5 démarrages en 5 minutes. L'agent restait alors arrêté jusqu'à une intervention à la main.
- **Maintenant** : au troisième arrêt imprévu en 5 minutes, l'agent (ou le collecteur) dit pourquoi au serveur, attend 5 minutes, puis reprend. Il n'atteint plus la limite de systemd.
- **Pas compté** : mise à jour, changement de configuration, arrêt demandé, coupure de la machine.
- **Pas pendant l'essai d'une nouvelle version** : ce sont ces 5 démarrages ratés qui remettent la précédente.
- **Fait dans le programme**, pas dans le service : une mise à jour de l'agent suffit, le script d'installation n'est pas à relancer. Vaut aussi pour FreeBSD et Windows.
- **Limite** : un programme qui plante avant même de lire son jeton ne peut pas faire cette pause.
- **Écarté** : relever la limite de systemd (à refaire sur chaque machine, et boucle sans fin en cas de vrai défaut).

**Menaces** : quelqu'un qui peut faire planter l'agent gagne 5 minutes sans surveillance ; la machine passe en muette et l'alerte du § 559 part. **Coût** : un petit fichier (`marche.json`) écrit au démarrage et à l'arrêt, rien entre les deux. **Tests** : `TestAgentEnBoucle`, `TestMarche`, et un vrai agent arrêté net trois fois.

## 559. Voir les erreurs d'un agent (demande du 30/12) **[Validé le 31/12]**

- **Fiche d'une machine, onglet Activité** : bloc « Erreurs de l'agent » (ou « du collecteur ») avec l'heure, la durée, la cause, le détail et la version. Ouvert pendant un jour, puis replié ; absent s'il n'y a rien.
- **Règle fournie** `AgentPlanteEnBoucle` : trois arrêts imprévus en une heure, avertissement.
- **Comment** : l'agent envoie ces erreurs après un battement (`POST /api/agent/v1/marche`), et les redit à chaque démarrage pendant 24 h si la réponse s'est perdue ; le serveur ignore les doublons.
- **Chemin à part**, pas un champ de plus dans le battement : un serveur plus ancien refuserait tout le battement. Il répond 404, l'agent n'insiste pas.
- **Garde** : 30 jours, 100 lignes par machine (table `incidents_agent`), effacées avec la machine.

**Menaces** : une machine compromise peut inventer des erreurs, sur sa propre fiche seulement ; causes en liste fermée, textes d'une ligne, 300 caractères, échappés à l'écran, 20 par envoi. Le détail ne contient jamais une donnée lue : seulement le texte de Go et le nom de la fonction. **Coût** : une lecture d'une table presque vide à chaque passage des mesures internes. **Tests** : `TestIncidentsAgent`, `TestIncidentValider`, `TestRegleAgentEnBoucle`, `TestErreursAgentFiche`.

## 560. Page d'un conteneur supprimé (demande du 30/12) **[Validé le 31/12]**

- **Vu** : un ancien lien vers un conteneur supprimé (bases de données, alerte, favori) menait à « Page introuvable ».
- **Maintenant** : la page dit sur quelle machine et quand il a été vu, avec ses derniers logs, la machine et ses autres conteneurs. Si la machine aussi est muette, elle dit que le conteneur tourne peut-être encore.
- **Jamais vu en 30 jours** : toujours « Page introuvable ».

**Menaces** : un compte limité ne voit que ses machines, les autres restent « introuvables » ; les noms de l'adresse sont mis entre guillemets avant la lecture. **Coût** : une lecture d'une série sur 30 jours, à l'ouverture de cette page seulement. **Test** : `TestConteneurDisparu`.

## 561. Liens et accessibilité contrôlés à chaque changement d'interface (demande du 30/12) **[Validé le 31/12]**

- **Maintenant** : l'essai des navigateurs sur GitHub (§ 528) suit aussi les liens de la démonstration (environ 870 adresses, ancres comprises) et passe axe-core sur les pages principales. Un lien cassé ou un bouton sans nom bloque la pull request.
- **Trouvé dès le premier passage, et corrigé** : des liens ouvraient la bonne page au mauvais endroit.
  - Bande passante › Courbe : va aux courbes du réseau, dans les deux langues.
  - Cybersécurité, failles et machines à redémarrer : vont aux paquets de la machine.
  - Santé de Mirador et Intégrations, SNMP : vont au bloc SNMP du collecteur.
  - « Équipement absent » : va au bon formulaire.
  - Frise d'un incident : ses liens étaient cachés aux lecteurs d'écran.
- **Exceptions** : les trois du § 556, écrites dans `controles.js` avec leur raison.
- **Essai Firefox raté deux fois le 30/12** (menu d'une alerte) : expliqué. L'alerte d'exemple se terminait quand la démonstration démarrait juste avant la 39e seconde de la minute, moment où sa règle est évaluée : sa machine n'était pas encore inscrite. Elle l'est maintenant avant le démarrage. Retard forcé de 62 s : raté avant, bon après. Mirador n'est pas en cause.
- **« Mise à jour toute seule »** (Safari) : Firefox et Safari agissaient en même temps sur le même compte. Ils passent l'un après l'autre, et l'essai acquitte vraiment l'alerte depuis un autre onglet.
- **Numéro de version à la main** (Mise à jour) : la case a maintenant un nom pour les lecteurs d'écran.

**Menaces** : une dépendance de plus, axe-core (MPL-2.0), figée par empreinte, utilisée par GitHub seulement ; rien n'en va dans les programmes. **Coût** : une vingtaine de secondes de CI, aucun en service. **Test** : l'essai lui-même, qui échoue s'il suit moins de 100 pages.

## 562. Toute adresse IP publique mène à sa fiche (demande du 30/12) **[Validé le 30/12]**

- **Vu** : dans beaucoup de pages, une adresse d'Internet était écrite sans lien. Il fallait la copier pour ouvrir sa fiche.
- **Maintenant** : l'adresse est soulignée en pointillé et ouvre sa fiche. Logs, alertes, incidents, événements, flux bloqués, attaques en direct, chronologie, CrowdSec, trafic web, messagerie, audit, machines, sondes, domaines, IPAM.
- **Là où le clic sert déjà** (filtre du trafic web, flux sortants vers les logs, alerte d'une ligne) : ce clic ne change pas, une petite icône « Fiche » est à côté.
- **Laissées en texte** : cases à cocher, titres de blocs à déplier, commandes à copier, exemples, écran mural, schéma réseau, plages entières (/24), adresses privées et numéros de version.
- **Comptes en lecture** : le texte seul, comme avant. La fiche est réservée aux administrateurs.
- **Comment** : une seule fonction, `{{avecFiches …}}` dans les gabarits (`{{ficheDe …}}` pour l'icône). La page est nettoyée de ces liens si elle n'est pas pour un administrateur : un oubli donne du texte, jamais un lien refusé. Vues en direct : le serveur dit quelle adresse a une fiche, le navigateur ne décide de rien.
- **Pour que ça dure** : l'essai des navigateurs signale toute adresse publique écrite sans lien (au moins 50 pages relues).

**Menaces** : un texte venu d'un journal pourrait contenir du HTML ; il est échappé avant la pose du lien, et le lien est fait de l'adresse relue par Go, jamais du texte reçu. Grand écran : « masquer les adresses » retire aussi le lien, qui les dirait. **Coût** : 1,5 µs par ligne de log avec une adresse, 0,5 µs sans ; rien de gardé en mémoire, rien sur le disque. **Tests** : `TestAvecFiches`, `TestFicheDe`, `TestSansFiches`, `TestFichesDirect`, `TestFichesTraficDirect`, `TestPageLogsColoration` (compte en lecture), et l'essai des navigateurs.

## 563. Les noms de machines et de domaines mènent à leur fiche (demande du 30/12) **[Validé le 30/12]**

- **Vu** (relevé de 4 532 pages) : le nom d'une machine ou d'un domaine était souvent écrit sans lien. Il fallait passer par le menu.
- **Maintenant** : le nom est souligné en pointillé, comme une adresse IP (§ 562). Alertes passées, événements, incidents, logs (en direct aussi), flux bloqués, attaques, sauvegardes, bases, mises à jour, sondes, cluster Proxmox, IPAM, échéances, rapport du mois, messagerie, domaines. Une base de données sous Docker ouvre son conteneur.
- **Là où le clic sert déjà** (filtre du trafic web, bilan de sécurité, échéances, classement CrowdSec) : il ne change pas, une petite icône de machine est à côté.
- **Laissés en texte** : schéma réseau (dessin), écran mural, réglages, exemples, commandes à copier, titres à déplier.
- **Comment** : le gabarit écrit toujours le lien (`{{nomMachine …}}`, `{{nomDomaine …}}`). Avant l'envoi, un nom sans fiche (équipement, machine supprimée, domaine pas suivi) redevient du texte. Écarté : vérifier chaque nom dans chaque page, trop facile à oublier.
- **Pour que ça dure** : l'essai des navigateurs signale tout nom connu écrit sans lien. Il a trouvé un oubli dès son premier passage.

**Menaces** : un nom peut venir d'un journal ou d'un équipement ; nom et lien sont échappés. Compte limité à certaines machines : seules les siennes ont un lien, un nom ne dit rien de plus qu'avant. **Coût** : 0,2 µs par nom ; la liste des machines est lue une fois par page, seulement s'il y a un nom ; rien de gardé en mémoire, rien sur le disque. **Tests** : `TestNomsEnLien`, `TestGarderNoms`, `TestFicheMachine` (compte limité), `TestNomsDansLesPages`, et l'essai des navigateurs.

## 564. Page Règles plus claire (demande du 30/12) **[Validé le 31/12]**

- **Vu** : « Mes règles » contenait surtout des règles fournies par Mirador ; une longue liste de groupes fermés ne disait pas ce qu'ils surveillent ; rien ne montrait quelles règles sonnent souvent ; une soixantaine de noms étaient mal écrits (« Cert expire bientôt », « Port ferme », « Linux redémarre »).
- **Parties** : À regarder, Mes règles (créées ou importées), Fournies par Mirador, Posées par les modèles. La partie vient de l'origine de chaque règle : un même groupe (« Hôte ») peut être dans deux parties.
- **Rien à surveiller chez vous pour l'instant** : groupes fournis dont toutes les règles actives attendent une mesure jamais reçue (§ 276), et sans alerte cette semaine ; repliés en bas. Une recherche ou un filtre les montre à leur place habituelle.
- **Groupe fermé** : ses premières règles et ses alertes de la semaine, sur deux colonnes à partir de 1200 px.
- **« 7 jours »** : alertes en cours à un moment des 7 derniers jours, même commencées avant (sinon une alerte ouverte depuis 20 jours donnait « 1 en alerte, 0 en 7 jours »). Le lien ouvre la même liste (`/alerts?regle=…&jours=7`).
- **Page d'une règle** : état, alertes de la semaine, gravité, origine, bouton Désactiver et 10 dernières alertes, au-dessus du formulaire. Une règle de modèle s'ouvre toujours dans son modèle.
- **Noms** : corrigés partout (pages, messages), en français et en anglais ; groupes sans tiret bas (« Sources muettes »). Les noms techniques ne changent pas : liens, exports et silences restent bons.
- **Recherche** : les nombres des filtres comptent les règles trouvées.
- **Écarté** : signaler qu'une règle importée est remplacée par une règle fournie. Un seul cas connu (`ProxmoxMuet`), supprimé par l'utilisateur.

**Menaces** : page refusée aux comptes limités à certaines machines, comme avant ; le lien « 7 jours » passe par la page Alertes, qui ne montre que leurs machines. Désactiver depuis la page d'une règle demande le même code 2FA que dans la liste ; l'adresse de retour est fabriquée par le serveur. **Coût** : une lecture de la base par ouverture de la page, 1 ms avec 2 000 alertes dans la semaine et 20 000 en tout ; rien de gardé en mémoire, rien sur le disque. **Tests** : `TestPartiesDesRegles`, `TestAlertesDeLaSemaine`, `TestEtatDeLaRegle`, `TestReglesCompteLimite`, `TestApercuDuGroupe`, `TestGroupesLisibles`.

## 565. Nouvelle règle, journal d'audit, noms en double, modèles (demande du 30/12) **[Validé le 31/12]**

- **Nouvelle règle** : le type d'abord (`/rules/new?type=cpu`), puis son formulaire seul. Avant, sept formulaires presque identiques et le formulaire complet étaient ouverts ensemble (3 524 px de haut, 6 888 au téléphone ; maintenant 1 029 et 1 458). Sans script : de simples liens. Une saisie refusée revient sur le même type.
- **Journal d'audit** : noms de champs et valeurs avec les mots de l'interface (« Gravité : Avertissement », « Active : oui »), nom affiché des règles, « créée », « modifiée », « activée » ou « désactivée » selon ce qui a changé. « < », « > » et « & » ne sont plus écrits en code (`\u003c`). « Détail » : un champ par ligne. La recherche trouve le nom affiché et le nom technique. La base n'est pas réécrite ; l'export CSV garde les valeurs enregistrées.
- **Noms en double** : « Tâche planifiée en échec (critique) », « Tâche planifiée en retard (critique) », « Base qui grossit vite (fichier) ». Un test refuse un nouveau doublon, sauf entre une règle et celle qui la remplace.
- **Règle remplacée** : « Remplacée par le modèle ZFS (2 machines) » sous la règle, dans la liste et sur sa page. Lu dans les séries dont le moteur se sert pour faire taire la règle : la page dit donc ce qui se passe vraiment.
- **Modèles de surveillance** : ceux portés, détectés ou cochés pour un groupe passent en premier ; détail sur deux colonnes, sans « 0 seuil · 0 service » ; règles avec leur nom affiché.
- **Écarté** : lire les modèles de chaque machine dans la base (une à deux requêtes par machine) ; garder la saisie après une erreur (la page est redemandée, comme avant).

**Menaces** : le type vient de l'adresse et n'est comparé qu'aux types connus ; un autre ramène au choix. Valeurs de l'audit échappées par le gabarit. Compte « lecture » : les valeurs réservées restent masquées, et la recherche par nom affiché ne porte que sur les règles, déjà visibles pour lui. **Coût** : page Règles, deux lectures de séries en plus, 4 à 5 ms avec 500 machines, gardées avec les autres lectures de la page ; feuille de style +0,4 Ko compressée ; rien sur le disque. **Tests** : `TestTypeDeNouvelleRegle`, `TestAuditEnClair`, `TestJSONLisible`, `TestNomsDeReglesUniques`, `TestRegleRemplaceeParUnModele`, `TestModelesUtilisesDAbord`.

## 566. Silences, audit, disponibilité, santé et reprise plus clairs (demande du 30/12) **[Validé le 31/12]**

- **Silences et maintenances** : une règle de silence est une phrase (« Quand « Agent muet » est en cours, Mirador fait taire les avertissements et les infos de la même machine. ») ; `site:maison` devient « Site maison », et le nom d'une machine ouvre sa fiche. Le texte enregistré reste dans l'info-bulle. Une cible écrite à la main, sans équivalent sûr en mots, reste telle quelle. Listes de choix et calendrier : noms affichés des règles.
- **Journal d'audit** : chaque action a sa phrase (une centaine étaient montrées avec leur code, « ipam reseau vlan »). Un test lit le code et refuse une action sans phrase. Maintenances, silences, dépendances, échéances, rôles, étapes, tâches : découpés en champs. Sondes et applications : les noms ajoutés, supprimés ou modifiés, au lieu de « 5 éléments → 44 éléments ». Seuils des modèles et réglages des agents : leurs titres, avec l'unité.
- **Une maintenance d'une seule fois** est notée au journal avec ses dates dès sa création (avant : seulement quand on la modifiait).
- **Disponibilité** : au-dessus de 10 éléments, ceux qui ont eu un arrêt ou qui sont sous l'objectif restent visibles, les autres sont repliés avec leur nombre (5 047 → 900 px, au téléphone 5 924 → 931). L'objectif se change par « ⋯ ».
- **Santé de Mirador** : les services qui vont bien sont repliés sur tous les écrans, plus seulement au téléphone (3 939 → 1 611 px). « Tous », touché deux fois, ouvre tout.
- **Dossier de reprise** : l'étape se change par « ⋯ » ; « étape choisie » signale une étape changée à la main.
- **Textes** : plus de « 4 base(s) » ni « Clé(s) publique(s) ».
- **Imprimé, ou sans script** : tout est montré, rien n'est replié.
- **Écarté** : réécrire les anciennes lignes du journal. L'affichage seulement change ; l'export CSV garde ce qui a été enregistré.

**Menaces** : cibles, commentaires et noms viennent de saisies ou d'équipements ; ils sont échappés par le gabarit, et aucun HTML n'est fabriqué à la main. Compte « lecture » : les valeurs réservées sont masquées avant d'être relues, donc jamais découpées. Un texte d'une forme inconnue est montré tel quel : rien n'est perdu ni deviné. **Coût** : 2 à 4 µs par ligne du journal ; aucune lecture de plus ; feuille de style +0,15 Ko compressée ; rien de gardé en mémoire, rien sur le disque. **Tests** : `TestCibleEnClair`, `TestAuditTextesEnClair`, `TestAuditListesEnClair`, `TestActionsAuditOntUnePhrase`, `TestPageSourdineEnClair`, `TestPlusDePlurielsEntreParentheses`.

## 567. Alerte, événements, bases, conteneur, domaine et mises à jour des agents plus clairs (demande du 31/12) **[Validé le 31/12]**

- **Page d'une alerte** : « Acquitter » et « Silence » n'y sont plus qu'une fois, en haut, avec le commentaire, « 7 jours » et les liens vers une autre durée. Bloc État : plus de lignes vides ou répétées ; valeurs dites avec leur moment (« au début 80 · plus haut 95 · maintenant 82 »). Le sélecteur passe dans « Étiquettes brutes ».
- **Événements** : à partir de trois réglages qui se suivent le même jour, une seule ligne à déplier, avec le nombre et les auteurs. Rien n'est réuni quand on choisit le type « Réglage » ou un élément précis. Colonne de droite : la machine, ou rien (avant : « machine:2 physique », « 2 »).
- **Bases de données** : grandes cartes pour celles à regarder. Au-dessus de deux qui vont bien, celles-ci tiennent en une ligne chacune (connexions, taille), à déplier. Un lien vers une base ouvre sa ligne.
- **Conteneur** : les changements de sa machine sont à part, sous « Sur sa machine ». « Alertes en cours » n'est montré que s'il y en a une ; « Dernières alertes » dit le reste.
- **Domaine** : plus de colonne « Domaine » quand toutes les lignes parlent du même.
- **Mises à jour des agents** : les machines en premier, celles en échec ou en retard d'abord ; celles à jour sont repliées avec leur nombre, sauf si un filtre est choisi. « Déployer par vagues » est replié tant que rien n'est lancé.
- **Textes** : « 3 machine(s) » et « 5 invité(s) » accordés sur Intégrations ; en anglais, six noms de règles traduits et guillemets anglais. Un test refuse une règle fournie sans nom anglais.
- **Imprimé** : réglages réunis et machines à jour sont montrés en entier.
- **Adresses** : celle du sélecteur d'une alerte ouvre sa fiche ; l'écran mural, laissé en texte (SPEC § 562), porte la marque qui le dit à l'essai des navigateurs.
- **Écarté** : réunir les réglages par auteur. Deux personnes qui règlent en même temps donneraient des lignes entremêlées ; les noms sont dits sur la ligne.

**Menaces** : aucune action nouvelle. Le silence de 7 jours demande toujours le code 2FA, vérifié par le serveur. Commentaires, auteurs et noms sont échappés par le gabarit. Compte « lecture » : aucun bouton de plus, valeurs réservées toujours masquées. **Coût** : aucune lecture de plus dans la base ; les courbes des bases repliées ne sont demandées qu'à l'ouverture ; feuille de style +0,75 Ko compressée ; rien de gardé en mémoire, rien sur le disque. **Tests** : `TestValeursAlerte`, `TestPageAlerteSansDoublon`, `TestReunirReglages`, `TestPageEvenementsReglages`, `TestBasesRepliees`, `TestFicheConteneurEvenementsMachine`, `TestDomaineUnSeulNom`, `TestMajARegarder`, `TestNomsDeReglesEnAnglais`.

## 568. IPAM, configuration des agents, incident, conteneurs, cybersécurité, échéances et consommation plus clairs (demande du 31/12) **[Validé le 31/12]**

- **IPAM** : la plage DHCP est écrite « 192.168.1.100 à .199 », comme « Premières libres », et les colonnes sont mieux réparties. Avant, sur grand écran, elle passait par-dessus la colonne voisine.
- **Vue d'ensemble** : « 3 sauvegardes à regarder », le reste dessous (avant : « 3 sauvegardes en échec, en retard ou inhabituelle(s) »).
- **Configuration des agents** : six sujets à déplier, avec le nombre de réglages faits ici ; ouverts si l'un d'eux est réglé. Un champ vide montre la valeur utilisée et d'où elle vient : groupe, modèle de surveillance, « Par défaut » ou défaut de l'agent (le code de l'agent lui-même, avec les différences de Windows, de FreeBSD et du collecteur). La portée se choisit dans une liste. Une valeur refusée ne fait plus tout retaper ; le proxy n'est pas gardé (il est refusé justement quand il contient un mot de passe).
- **Défaut corrigé** : les deux tampons sont demandés en Mio mais étaient enregistrés en octets. « 16 » était donc toujours refusé. Une valeur déjà enregistrée est relue en Mio.
- **Texte corrigé** : récupération de la configuration « toutes les 5 à 60 min » (avant : 1 à 60, que l'agent refuse).
- **Incident de plus d'un jour** : la frise est la liste simple du téléphone, avec le nombre d'événements non montrés à leur place. Un incident court garde sa frise.
- **Conteneurs** : à partir de trois projets sans problème, chacun tient sur une ligne avec les noms de ses conteneurs. Chercher ou filtrer les ouvre, puis les remet comme avant. Un projet à problème reste ouvert.
- **Cybersécurité** : les explications d'un sujet sont sous « Que faire », comme sur la page d'un domaine.
- **Échéances** : « Modifier » reste visible, « + 1 an » et « Retirer » sont dans « ⋯ ». **Consommation** : réglages repliés, sauf s'il manque le prix ou une puissance.
- **Imprimé** : ce qui est replié est montré, avec les valeurs héritées.
- **Écarté** : ouvrir d'office la page sur la machine d'où l'on vient. Le lien de chaque machine le fait déjà.

**Menaces** : aucune action nouvelle ; enregistrer demande toujours le code 2FA et la valeur est revérifiée avec le code de l'agent. Les valeurs héritées montrées étaient déjà lisibles, avec le même compte, en choisissant la portée au-dessus. Noms de groupe et de machine échappés par le gabarit. **Coût** : page Configuration des agents, trois petites lectures de plus dans la base (groupe, modèles, défaut) ; valeurs de l'agent calculées une fois (moins de 10 Ko) ; feuille de style +0,8 Ko compressée ; rien sur le disque. **Tests** : `TestFinCourte`, `TestGroupesAgentComplets`, `TestGroupesAgentEnAnglais`, `TestConfigAgentsHeritage`, `TestProjetsReplies`, `TestPuissanceAbsente`, `TestSauvegardesARegarderAccord`, `TestIncidentLong`.

## 569. Sauvegardes, rapports, règles « machine en panne », formulaires refusés, applications, cartes (demande du 31/12) **[Validé le 31/12]**

- **Défaut corrigé, Sauvegardes** : dans « Modifier », « Enregistrer », « Nouvelle adresse » et « Ne plus suivre » répondaient « Action inconnue ». Ces formulaires, montrés sur deux pages, partaient vers la page affichée. Un test refuse un formulaire partagé sans adresse.
- **Défaut corrigé, rapport du mois et résumé de la semaine** : ils comptent aussi les sauvegardes Proxmox en échec non suivies, PBS trop anciennes, les serveurs de sauvegarde illisibles, les dépôts hors ligne et les trois règles du modèle « Sauvegarde ». Avant, le rapport pouvait écrire « Aucun échec ni retard signalé » à tort. Un dépôt bientôt plein et une VM sans sauvegarde ne comptent pas : ce n'est ni un échec ni un retard. Un test oblige à trancher pour chaque nouvelle règle.
- **Règles « machine en panne » et « onduleur sur batterie »** : un nom inconnu est refusé, avec le nom le plus proche (« Vouliez-vous dire « AgentMuet » ? »). Un nom déjà enregistré dont la règle a été supprimée est accepté, et la page dit qu'il est sans effet.
- **Valeur refusée** : la saisie est remise dans le formulaire sur toutes les pages, volet ouvert, avec un lien vers le champ. Fait par le navigateur (`js/37-refused-form.js`) : un seul mécanisme au lieu d'un par page. Sans script, les grands champs sont gardés par le serveur, comme avant.
- **Messages d'erreur** : le nom affiché du champ (« Métriques brutes, plafond : nombre de Go ») à la place du nom interne (« max_brut_go »). Remplacé au moment d'afficher : la ligne de commande et le journal gardent le nom technique.
- **Applications** : une sonde clé sans aucun essai (neuve, cible changée) donne « État inconnu » et sa vraie cause, au lieu de « En panne » avec la cause d'un autre élément. **L'alerte ne change pas** : si la sonde reste sans essai, « Application en panne » part toujours après 2 min.
- **Carte CrowdSec** : nombres plus grands, sur un rond plein, qui restent lisibles quand la carte rétrécit. Un clic sur le rond ouvre le pays.
- **Trafic web › Sources** : une correction prend toute la largeur et ses commandes passent à la ligne.
- **Écarté** : garder la saisie sur le serveur pour chaque page (une liste de champs à tenir par formulaire, et des valeurs en mémoire) ; remettre un texte à masquer essayé dans « Configuration des agents » (il peut contenir un secret).

**Menaces** : la saisie est gardée dans l'onglet seulement (`sessionStorage`), effacée à la page suivante, 10 min au plus, jamais envoyée. Jamais gardés : mots de passe, codes 2FA, champs cachés, fichiers, champs dont le nom parle de clé, jeton, secret ou proxy, champs marqués `data-secret` (clé SSH, essai du masquage) et adresses qui contiennent un mot de passe. Un test oblige chaque champ secret lu par le serveur à être un mot de passe ou à porter cette marque. Rien n'est renvoyé tout seul : il faut cliquer de nouveau, et le code 2FA est redemandé. Les valeurs sont remises comme valeurs de champ, jamais comme HTML ; les noms de règles sont échappés par le gabarit. **Coût** : aucune lecture de plus, sauf la liste des règles à l'enregistrement des noms ; rien de gardé en mémoire sur le serveur, rien sur le disque ; script +1,8 Ko et feuille de style +0,3 Ko compressés. **Tests** : `TestMorceauxPartagesAvecAdresse`, `TestModifierDepuisSauvegardes`, `TestReglesTachesToutesComptees`, `TestNomProche`, `TestReglesPanneNomInconnu`, `TestChampsSecretsJamaisGardes`, `TestChampEnClair`, `TestCauseApplication`, `TestPageApplicationSansEssai`, `TestCalculerSansEssai` ; dans un vrai navigateur, 35 formulaires envoyés avec des valeurs fausses.

## 570. Auteurs, dates, connexion Internet, noms de machine, schéma au téléphone, sites en double (demande du 31/12) **[Validé le 31/12]**

- **Défaut corrigé, auteurs** : « admin » au lieu de « web:admin » sur toutes les pages, et dans les messages envoyés (« acquittée par admin »). Le nom complet reste au survol dans l'audit, et dans le webhook sortant (un script peut le lire). Un test refuse un auteur affiché sans ce nettoyage.
- **Défaut corrigé, adresse bannie et alerte CrowdSec** : « bannie jusqu'au 31/12/2026 14:30 » au lieu de « jusqu'au dans 1 h 58 ».
- **Défaut corrigé, connexion Internet** : « aucune réponse » seulement si aucun essai n'a réussi de toute l'heure. Entre les deux (la moitié des essais ratés ou plus) : « pas mesuré », car le temps du milieu serait celui des essais ratés. La colonne « max » a la même marge que les autres tableaux.
- **Défaut corrigé, messages** : un message qui commence par un nom le garde tel quel (« dhcp1 : sauvegarde manuelle »). Un nom : une machine connue, ou un mot avec un chiffre, un point, « / », « _ » ou « @ ».
- **Défaut corrigé, schéma réseau au téléphone** : tout le dessin est montré à l'ouverture et avec « Ajuster » ; « + » agrandit (avant, le premier appui rétrécissait le dessin). 100 % : 640 px au moins, comme avant.
- **Défaut corrigé, sites, types et groupes** : un nom déjà pris à une majuscule près est refusé (« Cave » et « cave »). Renommer vers lui propose la fusion. Un site proposé par une machine prend l'écriture déjà connue. Les doublons déjà là ne sont pas touchés : les réunir avec « Renommer ».
- **Messages précis** au lieu de « Fait » : site d'une machine, version, fenêtre de mise à jour, dépendance, règle de silence, rôle, compte désactivé, réactivé ou supprimé.
- **Si une machine s'arrête** : conteneurs, sondes et équipements en liste, chacun en lien vers sa page.
- **Mon compte** : « canal Application pas actif » n'est en rouge que si un appareil est abonné. **Santé de Mirador** au téléphone : la ligne repliée ne dépasse plus.
- **Écarté** : réunir tout seul les sites en double (cela change la configuration des agents et ce que voient les comptes limités : à l'administrateur de le faire).

**Menaces** : aucun droit, aucune route ni donnée de plus. Les noms et les liens restent échappés par le gabarit. **Coût** : la liste des machines, souvent déjà lue, à chaque message d'une action ; rien de gardé en mémoire ni sur le disque ; style et script : moins de 0,5 Ko compressés. **Tests** : `TestAuteursLisibles`, `TestMajusculeMessage`, `TestInternetHeureMoitiePerdue`, `TestSitesSansDoublonDeMajuscules`, `TestMessagesPrecis`.

## 571. Session expirée pendant une saisie, comptes « Lecture seule », notes du journal d'audit (demande du 31/12) **[Validé le 31/12]**

- **Défaut corrigé, session expirée** : un formulaire envoyé trop tard mène à la connexion (« Session expirée : rien n'a été enregistré »), puis à la même page avec la saisie remise. Avant : une page blanche, saisie perdue. Un appel de script reçoit toujours le code 401.
- **Défaut corrigé, page refusée** : « Page non autorisée », avec le menu et un lien de retour, au lieu d'un texte brut. Vaut aussi pour un compte limité à un site ou à un groupe, dont le menu garde son périmètre.
- **Défaut corrigé, liens vers un refus** : pour un compte « Lecture seule », un lien vers une page réservée devient du texte (journal d'audit, Santé de Mirador). Un seul endroit (`compte_lecture.go`), une liste comparée aux routes par un test.
- **Défaut corrigé, « Mode administration »** : ne s'ouvre plus et ne s'affiche plus pour un compte « Lecture seule ». Pour abonner un appareil aux notifications, ce compte donne son code 2FA à chaque fois.
- **Défaut corrigé, journal d'audit et historique des règles** : les notes n'affichent plus de renvoi interne. La base et l'export CSV ne changent pas.
- **Réglages en lecture seule** : les champs d'un formulaire que le serveur refuserait sont bloqués, et la page le dit en haut. Fait au moment d'envoyer la page, pour toutes les pages, y compris les prochaines. « Mon compte », les recherches de logs et l'essai du masquage restent utilisables.
- **Écarté** : une condition par champ dans chaque gabarit (des centaines d'endroits, faciles à oublier) ; garder la saisie sur le serveur.

**Menaces** : aucun droit ne change, le serveur refuse toujours avant de lire la demande ; bloquer un champ ou un lien n'est qu'un affichage. Le cookie `__Host-mirador-reprise` ne contient que « 1 » (10 min, `HttpOnly`, `Secure`, `SameSite=Lax` pour survivre à la connexion unique). La saisie reste dans l'onglet, sans mot de passe ni clé (§ 569), jusqu'à la page suivante ; elle n'est remise qu'au même compte. Le retour après connexion est toujours une adresse de ce site. Un envoi venu d'un autre site est refusé avant tout cela. **Coût** : administrateur, rien ; autre compte, environ 0,2 ms et 240 Ko de mémoire passagère par page (mesuré sur la page Notifications, 47 Ko) ; aucun disque ; style et script : +0,3 Ko compressés. **Tests** : `TestPagesAdmin`, `TestBloquerFormulaires`, `TestCompteLecture571`, `TestSessionFiniePendantSaisie`, `TestNotesDuJournal`.

## 572. Fiche modifiée à deux, tableaux sans données, compte limité, serveur sans machine (demande du 31/12) **[Validé le 31/12]**

- **Défaut corrigé, modification à deux** (ou deux onglets) : le second enregistrement effaçait le premier sans le dire. Juste avant l'envoi, la page est relue. Si un champ a changé sur le serveur et que l'envoi le remettrait à une autre valeur, rien n'est envoyé : la saisie reste, un message montre les valeurs actuelles, avec « Prendre ces valeurs » et « Enregistrer ma saisie ». Un champ changé des deux côtés de la même façon ne bloque pas.
- Un seul mécanisme (`js/38-changed-meanwhile.js`) pour les 85 formulaires qui remplacent une fiche (`data-garde`). Un test refuse un nouveau formulaire rempli par le serveur sans cette marque, sauf s'il est compté avec sa raison. Les tableaux ont déjà leur contrôle sur le serveur.
- **Défaut corrigé, tableaux proposés** : un zéro calculé (« or vector(0) ») ne compte plus comme une donnée. Un tableau sans mesure est rangé dans « Sans données chez vous », et n'est plus dit « tout va bien ».
- **Défaut corrigé, compte limité à un site ou à un groupe** : il peut ranger son menu et sa vue d'ensemble, et garder ses recherches de logs. Avant, les boutons étaient proposés et le serveur refusait.
- **Tableaux, case sans mesure** : « — » avec la raison au survol, au lieu d'une case blanche ; une erreur de lecture s'y voit aussi. La ligne « Pas de données sur la période » prend toute la largeur.
- **Serveur sans machine** : la vue d'ensemble, la ruche, les sauvegardes et le schéma réseau disent « aucune machine pour l'instant », au lieu de « toutes répondent » ou « chaque machine en a une ».
- **Santé de Mirador** : IPAM désactivé, le lien mène directement au réglage.
- **Écarté** : un numéro de version par fiche sur le serveur (une colonne par table et une vérification dans chacun des 85 enregistrements) ; réunir tout seul les deux saisies (le résultat n'aurait été choisi par personne).

**Limites** : contrôle fait par le navigateur. Sans script, ou si la page ne se relit pas en 5 s, l'envoi part comme avant. Deux envois à la même fraction de seconde passent encore. Mots de passe et clés ne sont pas comparés : le serveur ne les renvoie jamais.

**Menaces** : aucun droit de plus pour modifier Mirador ; le serveur vérifie toujours tout. Les trois adresses ouvertes au compte limité n'écrivent que dans son propre compte (numéro pris dans la session), et une recherche relue reste filtrée par son périmètre. Les valeurs d'une autre personne sont écrites en texte, jamais en HTML ; un champ secret est nommé sans sa valeur. Les valeurs de départ gardées dans l'onglet suivent les règles du § 569. La relecture ne compte pas comme une activité de la session. **Coût** : une page relue par enregistrement (4 à 15 ms et 8 à 26 Ko mesurés) ; rien de gardé en mémoire sur le serveur, rien sur le disque ; script +2,9 Ko et feuille de style +0,2 Ko compressés. **Tests** : `TestFormulairesGardes`, `TestScriptGarde`, `TestPageParEnvoi`, `TestZeroCalcule`, `TestCompteLimitePreferences`, `TestTextesSansMachine`, `TestSanteIpamLien` ; dans un vrai navigateur, 92 formulaires essayés sans changement puis avec un changement ailleurs, et un essai à deux onglets ajouté à la CI (Chromium, Firefox, Safari).

## 573. Application dont une machine est supprimée, exports pour un tableur, pages introuvables, serveur coupé à l'enregistrement (demande du 31/12) **[Validé le 31/12]**

- **Défaut corrigé, applications** : une machine supprimée restait « OK » dans l'application qui la cite, faute d'alerte à son nom. Elle est dite « Machine supprimée », à retirer de l'application, sans lien mort, et l'application passe en « Dégradée » (pas « En panne » : la suppression est voulue). L'alerte « Application dégradée » et la page de statut (« Perturbé ») suivent, tant que la machine n'est pas retirée. La page de suppression d'une machine le dit avant.
- Conteneur d'une machine supprimée : même texte. Clé, l'application est « En panne », comme avant ; sinon elle est « Dégradée » (avant : ignoré).
- **Défaut corrigé, exports CSV** : l'audit, CrowdSec, l'inventaire et les messages ont le même format que les logs et le schéma réseau : séparateur « ; », marque des accents, titres traduits, virgule décimale en français, « oui » et « non ». Un seul endroit (`export_tableur.go`), un test refuse un export écrit à part. **Un script qui lit ces quatre fichiers est à adapter.** Le JSON de CrowdSec ne change pas.
- **Défaut corrigé, pages introuvables** : un message, une alerte CrowdSec, un détail de machine ou une sauvegarde qui n'existe plus donne la page « introuvable » normale, avec le menu et un lien de retour, au lieu de « 404 page not found ». Vaut aussi pour une fonction pas activée.
- **Serveur coupé à l'enregistrement** : juste avant l'envoi d'un formulaire, un petit fichier est demandé au serveur (en-têtes seuls). Sans réponse, rien n'est envoyé : la page et la saisie restent, une boîte propose « Réessayer ». Rien n'est renvoyé tout seul. Un code 2FA déjà saisi est redemandé.
- **Réglages › IPAM** : « Valeurs par défaut » demande une confirmation.
- **Anglais** : les raisons d'une mise à jour d'agent ratée sont traduites.
- **Écarté** : retirer tout seul une machine supprimée de ses applications (l'application pourrait se retrouver vide, ou « OK » sans rien vérifier) ; demander `/sante` avant l'envoi (il répond « en panne » quand le disque est plein, et bloquerait le réglage qui libère de la place) ; garder les envois en attente et les refaire plus tard (l'action partirait sans que personne la voie).

**Limites** : une coupure dans la fraction de seconde entre l'essai et l'envoi mène encore à la page d'erreur. Les listes qui s'envoient dès qu'on choisit et le déplacement d'un panneau à la souris ne sont pas concernés.

**Menaces** : aucun droit, aucune route ni donnée de plus. Pour un compte limité à un site, une machine d'un autre site n'est jamais dite « supprimée » : la liste complète sert à cette seule question. La page introuvable est la même pour une machine cachée et une machine qui n'existe pas. Le fichier demandé avant l'envoi est public (icône). Les cellules des exports restent protégées contre les formules. **Coût** : une demande de plus par envoi (moins de 1 ms sur le serveur, aucun disque) ; la liste des machines, déjà lue, sert aux applications ; rien de gardé en mémoire ni sur le disque ; script +0,8 Ko compressé. **Tests** : `TestCalculerMachineSupprimee`, `TestApplicationMachineSupprimee`, `TestExportsTableur`, `TestPageIntrouvable573`, `TestServeurAbsent`, `TestIpamDefautConfirme`, `TestMajEchecEnAnglais` ; dans un vrai navigateur, 141 formulaires envoyés serveur coupé puis rétabli, et un essai de coupure ajouté à la CI (Chromium, Firefox, Safari).

## 574. Fluidité : rester au même endroit, barre d'attente, recherche sans recharger la page (demande du 31/12) **[Validé le 31/12]**

- **Mesuré d'abord** (47 pages, téléphone simulé avec un processeur 4 fois plus lent) : pages affichées en moins de 0,5 s, un geste en moins de 60 ms, blocs mis à jour sans faire bouger la page. Rien à gagner là. Ce qui gênait se passait entre deux pages.
- **Même endroit après une action** : 40 actions sur 53 essayées ramenaient en haut de la page. La place et les volets ouverts sont notés au départ et repris à l'arrivée, si c'est la même page. Le résultat s'affiche en bas de l'écran pendant 7 s ; il reste aussi en haut de la page.
  - En haut comme avant : un refus, un message long ou qui donne un jeton à copier. Une ancre choisie par le serveur est respectée.
  - Volet de saisie (« + Ajouter ») : refermé après l'envoi, comme avant.
  - Règles : activer ou désactiver depuis une liste filtrée ramène à cette liste filtrée.
- **Barre d'attente** : une fine barre en haut de l'écran quand la page suivante met plus de 0,2 s. Pas pour un fichier téléchargé ni un nouvel onglet ; 15 s au plus.
- **Recherche sans recharger** (Règles, Machines, Sondes, Audit, IPAM, Éléments) : seules les zones marquées `data-zone-recherche` sont remplacées, 0,35 s après la dernière lettre (avant : toute la page, après 0,6 s). Le champ n'est jamais touché : aucune lettre perdue, et le clavier du téléphone n'a plus de raison de se fermer. L'adresse suit la recherche.
- **Filtres au milieu d'une page** (blocs `data-garder-place` de CrowdSec, Flux bloqués, Trafic web, Inventaire) : la page reste en place. « Suivants » et les onglets vont toujours en haut.
- **Écarté** : envoyer les actions en fond et ne changer qu'une ligne (chaque page aurait son propre cas, et un état faux à l'écran en cas d'oubli) ; garder les pages dans le navigateur pour le retour arrière (elles resteraient lisibles après une déconnexion, SPEC § 221) ; un pourcentage dans la barre (le navigateur ne le connaît pas).

**Limites** : sans JavaScript, tout marche comme avant. Firefox peut montrer le haut de la page un court instant avant de revenir en place (il ne connaît pas `blocking="render"`). Le clavier d'un vrai téléphone n'a pas été essayé.

**Menaces** : aucun droit, aucune route ni donnée de plus. La place notée reste dans l'onglet (`sessionStorage`) : une adresse de page, des hauteurs, des noms de volets ; ni saisie ni jeton ; effacée à la lecture, périmée après une minute. L'adresse de retour des règles est lue dans l'en-tête `Referer` et n'est gardée que si c'est `/rules` ; seuls ses filtres sont repris. Les zones viennent du serveur, déjà protégées, lues sans exécuter de script. **Coût** : aucune demande de plus au serveur ; une recherche demande la même page qu'avant, sans relire les styles ni les scripts ; rien de gardé en mémoire ni sur le disque ; scripts +1,7 Ko compressés. **Tests** : `TestPlaceGardee`, `TestActionRegleGardeLaListe`, `TestRechercheSansRecharger`, `TestZonesDeRecherche`, `TestBarreAttente` ; dans un vrai navigateur, actions rejouées, recherche comparée à la page rechargée (6 pages, téléphone et ordinateur), message et barre dans les huit apparences ; deux essais ajoutés à la CI (Chromium, Firefox, Safari).

## 575. Chiffrement post-quantique : état visible et test (demande du 31/12) **[Validé le 31/12]**

- **Constat** : l'échange de clés post-quantique (`X25519MLKEM768`) est déjà choisi entre l'agent, le serveur et un proxy récent, et pour les sauvegardes par SSH. Go le propose de lui-même. Rien ne le montrait, et rien n'empêchait de le perdre.
- **Sites suivis par une sonde HTTPS** : « post-quantique : oui » ou « non », page Sondes et fiche de la sonde. Lu pendant l'essai ordinaire : aucune connexion de plus. C'est l'échange du site sondé, pas celui du site où il renvoie.
- **Agents et collecteurs** : l'agent dit l'échange de sa liaison avec son battement. Lui seul le sait : derrière un proxy, le serveur ne voit pas ce chiffrement. Montré sur la fiche de la machine et dans Santé de Mirador (compteur et colonne « Liaison »).
- **Test automatique** : une vraie liaison entre les réglages de l'agent et ceux du serveur, et une vraie sauvegarde vers un serveur SSH qui n'accepte que le post-quantique. Un second test refuse toute option qui retirerait cet échange du code ou des fichiers de construction.
- **Séries permises par sonde** : 12 au lieu de 8. Mille sondes HTTPS dépassaient déjà le total permis avant cet ajout.
- **Écarté** : un champ de plus dans le battement (un serveur plus ancien refuserait tout le battement ; un en-tête inconnu est ignoré) ; une métrique par agent (une série de plus par machine pour une valeur qui ne change presque jamais) ; une alerte ou une ligne dans Cybersécurité (un équipement du réseau local ne peut souvent pas le faire).

**Limites** : pour un agent, c'est l'échange avec ce qui est en face de lui (proxy ou serveur), pas entre le proxy et Mirador. Agent plus ancien : « inconnue ». Collecteur plus ancien : rien n'est écrit sous la sonde.

**Reste en 256 bits**, à traiter à part (NIST, 30/12/2026 : courbes de moins de 384 bits dépréciées, interdites après fin 2027) : la signature des mises à jour (Ed25519), les clés des certificats demandés par Mirador (P-256). Clés d'accès et notifications du navigateur : fixés par leurs normes.

**Menaces** : aucun droit, aucune route ni port de plus. L'en-tête est déclaratif : un agent piraté peut mentir sur sa propre liaison, sans autre effet que l'affichage. Le serveur ne garde qu'un nom d'une liste fermée, jamais le texte reçu. **Coût** : agent, un battement de plus par démarrage et environ 35 octets par battement (une fois par minute) ; serveur, une colonne d'une quinzaine d'octets par machine, écrite avec le battement ; une série de plus par sonde HTTPS, presque toujours la même valeur. **Tests** : `TestLiaisonPostQuantique`, `TestRienNeRetireLePostQuantique`, `TestDestinationSFTP`, `TestEchange`, `TestSondePostQuantique`, `TestBattementEchange`, `TestEchangeAuBattement`, `TestLiaisonAgents`, `TestPucePostQuantique`, `TestFicheSondePostQuantique`.

## 576. Clés de 384 bits : certificats, conseils SSH et point de Cybersécurité (demande du 31/12) **[Validé le 31/12]**

- **Pourquoi** : le NIST (30/12/2026) déclare dépréciées les courbes de moins de 384 bits, P-256 et Ed25519 compris, et les interdit après fin 2027. Aucune attaque réelle connue.
- **Certificat du syslog (collecteur)** : une nouvelle clé est en P-384. Un collecteur déjà installé prépare sa nouvelle clé à côté (`syslog.key.suivante`), demande un certificat pour elle et garde l'ancienne en service jusqu'à sa réception. Aucune coupure ; un échec de l'autorité laisse tout en l'état.
- **Compte ACME (serveur)** : une clé P-256 est remplacée par une clé P-384 sur le même compte (RFC 8555, § 7.3.5), juste après un certificat obtenu. Le compte ne change pas, un enregistrement CAA qui le cite reste bon. Refus de l'autorité : l'ancienne clé reste, nouvel essai au certificat suivant. Borné à 30 s, sinon la bibliothèque réessaie sans fin sur une erreur 5xx et retient le certificat.
- **Cybersécurité** : point « Clés SSH à remplacer avant fin 2027 », pour information, une ligne par clé avec les machines qu'elle ouvre. « C'est voulu » possible. Le tableau « qui ouvre quoi » le dit aussi.
- **Conseils** : `ssh-keygen -t ecdsa -b 384` à la place d'Ed25519 (interface, aide, sauvegarde SFTP). La documentation SFTP donnait l'empreinte de la clé Ed25519 du serveur ; Mirador demande d'abord sa clé ECDSA, c'est donc cette empreinte qu'il faut.
- **Écarté** : une ligne par compte et par machine (la même clé ouvre souvent tout le parc) ; la gravité « à traiter » (pas de danger immédiat) ; signaler les clés RSA (échéance fin 2028 et après).

**Limites** : le certificat automatique du serveur (`MIRADOR_TLS_AUTO`) reste en P-256, la bibliothèque `autocert` ne laisse pas le choix ; derrière un proxy, ce mode ne sert pas. Clés d'accès et notifications du navigateur : fixés par leurs normes. Une clé sur support physique (FIDO) est signalée aussi : « C'est voulu » si aucun modèle P-384 n'existe.

**Menaces** : aucun droit ni port de plus. La clé préparée a les mêmes droits (0600) que l'ancienne et ne quitte pas le collecteur. **Coût** : un fichier de 288 octets le temps du passage, un certificat de plus par collecteur, une requête ACME de plus une seule fois ; aucune lecture de plus dans Cybersécurité qu'une requête déjà faite pour les clés faibles. **Tests** : `TestPassageCleP384`, `TestCompteP384`, `TestSourcesCyber`.

## 577. Double signature des mises à jour (plan) **[Validé le 31/12 ; étape 1 codée, § 578 ; étape 2 codée, § 579 ; étape 3 codée, § 580 ; étape 4 codée, § 581 ; étape 5 pas encore demandée]**

**But** : qu'une mise à jour reste sûre après fin 2027, puis face à un ordinateur quantique, sans relancer l'installation sur chaque machine.

**Choix proposé** : remplacer Ed25519 par deux signatures, **ECDSA P-384 et ML-DSA-65**.
- ML-DSA-65 est post-quantique et fourni par Go. Mais OpenSSL ne le vérifie qu'à partir de la version 3.5 : les scripts d'installation ne pourraient plus rien vérifier sur Debian 12 ou Ubuntu 24.04.
- P-384 se vérifie partout. Les scripts vérifient P-384 (et ML-DSA si OpenSSL le permet) ; les programmes Mirador exigent les deux.
- Garder Ed25519 à côté de ML-DSA (idée de départ) laisserait les scripts sans signature valable après 2027.

**Ce qui bloque un changement direct** (vérifié dans le code) :
- La clé publique est un fichier root posé à l'installation ; le serveur ne peut pas la changer, exprès (SPEC § 18.25).
- Agents, collecteurs, serveur et assistant refusent un manifeste avec un champ inconnu, et une clé qui ne fait pas 32 octets.
- Les scripts refusent un en-tête de manifeste de plus de 4 000 caractères ; une signature ML-DSA-65 en fait 4 412 en base64.

**Étapes**
1. **Préparer (début 2027)**. `mirador-release` crée la nouvelle clé (un fichier, une phrase de passe, les deux clés dedans). Les programmes apprennent à lire les nouvelles signatures, dans un fichier à part (`.signatures.json`) : les anciennes versions ne le voient pas. Version encore signée en Ed25519 seul.
2. **Transmettre la clé**. Un document « nouvelle clé », signé par l'ancienne clé Ed25519, part avec les mises à jour. L'assistant root le vérifie avec le fichier root, puis y ajoute la nouvelle clé. Le serveur ne fait que transporter : piraté, il ne peut pas en fabriquer un.
3. **Signer des deux façons**. Chaque version porte l'ancienne signature et les deux nouvelles. Une machine qui a reçu la nouvelle clé exige aussitôt P-384 et ML-DSA, et n'accepte plus de document « nouvelle clé » signé en Ed25519.
4. **Suivre**. La page Mises à jour montre les machines qui n'ont pas la nouvelle clé.
5. **Arrêter Ed25519 (automne 2027)**, une fois toutes les machines passées.

**À faire par l'utilisateur** : créer la nouvelle clé sur son poste et la garder hors ligne comme l'actuelle ; la déposer dans les secrets GitHub de la signature ; coller la clé publique dans l'interface ; relancer une commande sur le serveur pour `mirador-maj-serveur`, et sur les machines sans assistant root ou sans mise à jour automatique.

**Risques** : clé perdue pendant le passage (l'ancienne reste valable jusqu'à l'étape 5) ; machine éteinte toute l'année 2027 (relancer l'installation) ; Ed25519 cassé avant la fin (chaque machine passée est déjà protégée, d'où l'intérêt de commencer tôt). Agents Windows et FreeBSD : pas signés aujourd'hui, comparés par empreinte, donc pas concernés.

**Coût attendu** : environ 5 Ko de plus par version et par architecture ; vérification 0,14 ms pour ML-DSA (mesuré), une fois par mise à jour ; aucune mémoire en marche normale.

## 578. Double signature, étape 1 : nouvelle clé et lecture des signatures (demande du 31/12) **[Validé le 31/12]**

- **`mirador-release cle-double`** : crée une clé P-384 et une clé ML-DSA-65 dans un seul fichier, une seule phrase de passe, chiffré comme l'actuelle (Argon2id, AES-256-GCM). La clé publique, d'environ 2 700 caractères, est écrite dans un fichier `.publique.txt`.
- **`mirador-release signer-double`** : relit un manifeste déjà signé, vérifie que c'est bien celui du binaire, puis écrit `.signatures.json` à côté. `verifier` accepte la nouvelle clé.
- **Serveur** : importe `.signatures.json` si la version en a un, le garde en base et le donne aux agents qui l'annoncent par un en-tête. Il en contrôle la forme ; ce sont les machines qui vérifient les signatures. La publication à la main ne prend pas encore ce fichier.
- **Agent, collecteur et assistant root** : ils cherchent la nouvelle clé dans `cles-publiques-v2.txt`, un fichier root (place changée au § 579). Présente : P-384 **et** ML-DSA exigées, Ed25519 ne suffit plus. Absente (toutes les machines aujourd'hui) : rien ne change.
- **`mirador-maj-serveur`** : même règle pour l'image du serveur, si une clé double est dans `CLES_PUBLIQUES`.
- **Rien de visible** : les versions restent signées en Ed25519 seul, l'interface et les scripts d'installation ne changent pas. Aucune machine ne reçoit la nouvelle clé avant l'étape 2.
- **Écarté** : la clé double dans `cles-publiques.txt` (après un retour arrière, une version plus ancienne refuserait tout le fichier et ne se mettrait plus à jour) ; un champ dans le manifeste (les versions d'avant le refusent) ; une capacité de plus (leur liste est au bord des 100 caractères qu'un vieux serveur accepte) ; accepter une seule des deux signatures.

**À ne pas faire avant l'étape 3** : poser à la main une clé double sur une machine. Elle refuserait toutes les versions, encore signées en Ed25519 seul.

**Menaces** : aucun droit, aucune route ni port de plus. Un serveur piraté peut cacher les nouvelles signatures : la machine qui a la nouvelle clé refuse alors la version. Fichier de clés abîmé, trop gros ou modifiable par un autre que root : refus, jamais un retour silencieux à Ed25519. Signatures abîmées : refus. La clé publique est liée au fichier chiffré, la remplacer se voit. **Coût** : vérification 0,64 ms et 10 Ko de mémoire (mesuré, lecture de la clé comprise), une fois par mise à jour ; un petit fichier de plus lu à ce moment ; environ 4,6 Ko par version et par architecture quand les signatures existeront ; agent +20 Ko sur le disque ; aucune mémoire en marche normale. **Tests** : `TestDeuxSignaturesExigees`, `TestLireFichier`, `TestCleEcrite`, `TestCleDouble`, `TestFichierClesDoubles`, `TestInstallerGardeLesSignatures`, `TestMettreAJourAssistant`, `TestCleDoubleChiffree`, `TestSignerDouble`, `TestParcoursCleDouble`, `TestNouvellesSignatures`, `TestNouvellesSignaturesAgent`, `TestEmpreinteCleDouble`.

## 579. Double signature, étape 2 : transmettre la nouvelle clé (demande du 31/12) **[Validé le 31/12]**

- **`mirador-release annoncer-cle`** : la clé actuelle signe la nouvelle clé publique. Le document `mirador-nouvelle-cle.json` n'est pas un secret.
- **Interface** (Mises à jour des agents › Clé publique de signature, code 2FA, audit) : on y colle ce document. Le serveur le refuse s'il n'est pas signé par une clé actuelle.
- **Transport** : le serveur joint le document à une mise à jour, seulement si cette version est signée par la nouvelle clé et si l'agent sait le lire.
- **Machine** : elle vérifie le document avec la clé posée à l'installation, puis que la version reçue porte bien les deux nouvelles signatures. Alors seulement elle prend la clé. Un document arrivé trop tôt ne peut donc pas bloquer les mises à jour.
- **Ensuite** : Ed25519 seul est refusé, et aucun autre document n'est accepté.
- **Assistant root** : il vérifie tout lui-même, puis écrit `/usr/local/lib/mirador-agent/cles-publiques-v2.txt`. Un assistant déjà à jour prend la clé au passage suivant ; un assistant trop ancien, à la version d'après.
- **Collecteur, et agent sans assistant root** : ils gardent le document dans leur dossier et le revérifient à chaque mise à jour. Aucune commande à lancer, contrairement au plan du § 577.
- **Script avec `--cle-publique`** : il retire la clé double. C'est la sortie de secours.

**Changé par rapport au plan** : le fichier root n'est pas dans `/etc/mirador-agent`. L'unité systemd de l'assistant interdit d'y écrire, et la changer aurait demandé de relancer le script partout. Son propre dossier est déjà ouvert à l'écriture et appartient à root.

**Écarté** : le document envoyé dès qu'il est collé (les machines refuseraient les versions encore signées en Ed25519 seul) ; signer le document aussi avec la nouvelle clé (une version signée par elle le prouve déjà) ; la clé posée par les scripts d'installation (étape 3).

**Limites** : une machine sans mise à jour automatique ne reçoit rien, elle passera par le script (étape 3). Le script vérifie encore Ed25519 seul. `mirador-maj-serveur` ne lit pas le document : une commande sur le serveur à l'étape 3. Une machine passée à la nouvelle clé refuse les anciennes versions proposées par le serveur ; le retour arrière automatique après un essai raté marche toujours, il ne télécharge rien.

**Tant que l'étape 3 n'est pas faite** : aucune version ne porte les nouvelles signatures, donc aucune machine ne change de clé, même si le document est collé.

**Menaces** : un serveur piraté ne peut pas fabriquer de document, seulement le cacher : la machine reste à Ed25519, comme aujourd'hui. Document signé pour une autre clé ou modifié : ignoré. Document gardé abîmé : mise à jour refusée, jamais Ed25519 seul ; le serveur peut le renvoyer. Un agent piraté peut effacer son document, mais pas le fichier de root. Une signature de version ne peut pas servir de document, les textes signés diffèrent. Aucun port ni droit de plus. **Coût** : 2,9 Ko en base et dans la réponse de mise à jour, un petit fichier par machine ; une vérification de plus par mise à jour (moins de 1 ms) ; rien en marche normale. **Tests** : `TestAnnonce`, `TestAdopterNouvelleCle`, `TestAssistantPrendLaNouvelleCle`, `TestNouvellesSignatures`, `TestParcoursCleDouble`, `TestPageNouvelleCle`.

## 580. Double signature, étape 3 : signer des deux façons (demande du 31/12) **[Validé le 31/12]**

- **GitHub** : avec deux secrets de plus (`MIRADOR_CLE_DOUBLE`, `MIRADOR_PHRASE_DOUBLE`), chaque version porte aussi les signatures P-384 et ML-DSA (`.signatures.json`), image du serveur comprise, et le document `mirador-nouvelle-cle.json`. Sans ces secrets, rien ne change. Un seul des deux : la publication s'arrête. Chaque signature est vérifiée avant l'envoi (`.github/signature-double.sh`).
- **Scripts de l'agent et du collecteur** : mêmes règles que l'agent. Ils prennent la nouvelle clé avec une version signée par elle, l'écrivent dans un fichier de root, puis l'exigent. Un serveur qui cache les nouvelles signatures est refusé.
- **Collecteur** : il lit maintenant ce fichier de root (`/etc/mirador-collector/cles-publiques-v2.txt`), en plus du document qu'il garde.
- **`installer-maj-serveur.sh`** : relancé une fois, il trouve la nouvelle clé dans la version, la vérifie avec l'actuelle et l'ajoute aux réglages. Les mises à jour du serveur l'exigent ensuite.
- **Publier à la main** : un champ de plus, facultatif, pour `.signatures.json` (et un troisième argument à la commande `publier`).
- **Route** `GET /api/agent/v1/install/signatures` : les signatures et le document pour le script, avec le même jeton et les mêmes limites que le binaire.

**Choix** : une route à part plutôt que des en-têtes (10 Ko d'en-têtes : nginx et d'autres proxys répondraient 502). ML-DSA vérifiée par les scripts seulement avec OpenSSL 3.5 ou plus (Debian 13) ; avant, P-384 seule, et l'agent installé exige les deux à la mise à jour suivante. Le document n'est pas importé tout seul depuis GitHub : changer de clé reste une décision de l'administrateur.

**Ordre** : les secrets peuvent être ajoutés quand on veut. Un agent trop ancien pour lire la nouvelle signature se met à jour avec Ed25519, puis prend la clé à la version suivante.

**Limites** : agents Windows et FreeBSD pas signés, comme avant. `--cle-publique` n'accepte que la clé actuelle : à compléter avant l'arrêt d'Ed25519 (étape 5). Une première installation sans `--cle-publique` ne vérifie rien, comme avant : l'agent prendra la clé à sa première mise à jour.

**Menaces** : la nouvelle clé privée est au même endroit que l'actuelle (secrets GitHub, environnement `signature`, votre accord à chaque publication) ; un vol de ces secrets reste le plus gros risque. Document gardé par un agent piraté : lu sous le compte de l'agent, jamais par root, et cru seulement avec la signature de la clé actuelle. Quelqu'un qui modifie une Release sans les clés peut seulement retirer les nouveaux fichiers : une machine qui a la clé refuse, les autres restent à Ed25519. Aucun port ni droit de plus. **Coût** : une requête et 7,5 Ko par lancement du script, si la version est signée des deux façons ; 4,7 Ko par fichier signé dans la Release ; rien en marche normale. **Tests** : `TestVerifierNouvelleSignature` (avec OpenSSL 3.0 et 3.5), `TestScriptMajServeurNouvelleCle`, `TestParcoursCleDouble` (script de la CI compris), `TestNouvellesSignatures` (route), `TestPublierAvecSignatures`, `TestCommandes`. Les deux scripts d'installation ont aussi été lancés en entier contre un serveur d'essai : clé posée, puis version sans nouvelle signature refusée, puis sortie avec `--cle-publique`.

## 581. Double signature, étape 4 : suivre le passage (demande du 31/12) **[Validé le 31/12]**

- **Page Mises à jour des agents**, volet « Clé publique de signature » : nombre de machines qui ont la nouvelle clé, puis les autres rangées par raison, avec ce qu'il faut faire. Raisons : mise à jour en échec, autre nouvelle clé, sans contact depuis plus de 24 h, mises à jour automatiques coupées, agent trop ancien, en attente. Le compte est aussi dans le titre du volet. Rien n'est montré tant qu'aucune nouvelle clé n'est annoncée.
- **Agent et collecteur** : ils disent au serveur, avec chaque battement, l'empreinte de la nouvelle clé qu'ils exigent (en-tête `X-Mirador-Cle-Double`), ou pourquoi ils n'en ont pas (`aucune`, `manuelle`).
- **Serveur** : une ligne à part si le service de mise à jour du serveur (`mirador-maj-serveur`) n'a pas la clé. « Toutes les machines ont la nouvelle clé » n'est écrit que s'il l'a aussi.

**Choix** : un en-tête, pas un champ du battement (un serveur plus ancien refuserait le champ). Les machines sont groupées par raison plutôt que dans un tableau de plus : la page a déjà la liste des machines, et ici c'est le geste à faire qui compte. Agents Windows et FreeBSD comptés à part : leurs versions ne sont pas signées. Pas d'alerte : rien ne presse avant l'automne 2027.

**Limites** : un agent d'avant cette version n'annonce rien et reste « trop ancien » jusqu'à sa mise à jour. L'agent lit ses clés au démarrage et quand il en prend une : un fichier changé à la main est vu à son prochain démarrage. Le script d'installation redémarre toujours l'agent.

**Menaces** : l'annonce est une simple déclaration de la machine ; elle ne donne aucun droit et ne change pas ce que le serveur envoie. Une machine piratée peut mentir sur elle-même seulement : la page dirait « passée » à tort, sans effet sur les autres. Avant l'arrêt d'Ed25519 (étape 5), chaque machine continue de vérifier elle-même. Seul un format connu est gardé (`aucune`, `manuelle`, empreintes de 16 caractères) ; l'empreinte d'une clé publique n'est pas un secret. Aucun port ni droit de plus. **Coût** : 40 octets d'en-tête par minute et par agent, moins de 1 ms de lecture au démarrage de l'agent ; 16 octets par machine en base, écrits avec le battement ; la page lit un petit fichier de plus. **Tests** : `TestBattementCleDouble`, `TestAdopterNouvelleCle` (annonce après l'adoption), `TestCleDoubleAuBattement`, `TestSuiviCle`, `TestPageSuiviCle`.

## 582. Verrou de connexion et raison en anglais (demande du 31/12) **[Validé le 02/01]**

- **Verrou de connexion** : le 5e échec bloque l'adresse et remet le compteur à zéro. Une requête déjà en route, passée devant le contrôle du blocage juste avant, trouvait un compteur vide et obtenait un essai de plus. Même défaut pour le code 2FA, la passkey et le verrou du compte. Le blocage est maintenant regardé aussi au moment où l'essai est accordé, sous le même verrou de programme que le compteur.
- **Mises à jour des agents, en anglais** : la raison d'un échec restait en français, pour la machine d'essai et dans la liste. Elle passe par la traduction, comme déjà dans Machines et la fiche. Même chose pour un relevé des paquets en échec, dans Mises à jour système et la fiche de la machine.
- **Trouvé par** `TestRafaleMotsDePasse`, rouge une fois sur `main` le 31/12 (6 essais au lieu de 5), reproduit 1 fois sur 36 séries.

**Écarté** : ne pas remettre le compteur à zéro quand le verrou se pose (il fermerait l'adresse au premier échec après la fin du blocage, dans la même fenêtre de 15 minutes) ; retirer le premier contrôle (il donne le bon message, avant tout calcul).

**Menaces** : avant, au plus 5 essais de plus par blocage, seulement avec des requêtes simultanées, et chaque blocage suivant durait deux fois plus longtemps. Une adresse déjà connue d'un compte garde son passage quand c'est le compte qui est bloqué : un inconnu ne peut toujours pas fermer la porte à l'administrateur. La réponse ne dit toujours pas si un nom existe. **Coût** : deux lectures en mémoire par essai de connexion, rien d'autre. **Tests** : `TestVerrouPoseEntreLesDeuxControles` (échoue à coup sûr sans la correction), `TestRafaleMotsDePasse`, `TestRafaleCodes`, `TestEchecMajTraduit`, `TestEchecPaquetsTraduit`.

## 583. Test qui échouait au hasard et erreurs traduites (demande du 31/12) **[Validé le 02/01]**

- **`TestNouvellesSignatures`** : le test posait deux documents « nouvelle clé » dans l'ordre d'une table Go, qui change à chaque lancement. Si le mauvais passait en dernier, le serveur ne le joignait pas, à raison, et le test échouait : 27 fois sur 180. L'ordre est fixe. Rien ne change dans Mirador.
- **Interface en anglais** : neuf messages d'erreur restaient en français. Fonctions (base des pays, listes d'adresses malveillantes, failles), Flux bloqués (hébergeurs, sondes HetrixTools), Notifications (canal en panne), paquets d'une machine, chemin réseau d'une sonde, cartes d'Intégrations. Ils passent par la traduction, et les textes qui manquaient sont ajoutés.
- **Règle** : une erreur montrée dans une page s'écrit `{{t .Erreur}}`. Un test relit toutes les pages et refuse l'oubli.

**Menaces** : rien de nouveau, le texte reste échappé par la page. **Coût** : une recherche dans la table des traductions, seulement en anglais et quand il y a une erreur. **Tests** : `TestNouvellesSignatures` (180 essais de suite sans échec), `TestErreursPasseesParLaTraduction`, `TestErreursTraduites`.

## 584. Menu, Réglages et Intégrations plus simples (demande du 31/12) **[Validé le 02/01]**

Points 2 à 5 de la simplification, comme sur les maquettes.

- **Un seul endroit par service** : Messagerie, Tunnels et CrowdSec quittent Réglages › Fonctions. Intégrations a « Ouvrir » et « Régler », sans interrupteur dans la liste. L'interrupteur est dans « Régler », avec une phrase qui dit ce qu'il coupe. Un service éteint garde sa carte, marquée « éteinte », avec « Allumer ».
- **Réglages** : 6 cartes au lieu de 17, une ligne par page. Une ligne montre le plus important de son état, le reste au survol. « Ailleurs dans Mirador » disparaît : ces pages sont dans la carte de leur sujet. IPAM et Trafic web passent dans le groupe Fonctions.
- **Cybersécurité** : une entrée du menu, trois onglets (Points de sécurité, Flux bloqués, CrowdSec). Un compte « Lecture seule » n'y voit que Flux bloqués, comme avant.
- **Menu** : 28 entrées avant, 24 maintenant. Le groupe Analyse disparaît : Tableaux passe en haut, Explorer est un onglet de Logs, l'écran mural est un bouton de Tableaux.
- **Explorer depuis une courbe** : le menu « ⋯ » d'une courbe de tableau ouvre sa requête dans Explorer, filtres remplacés. Plusieurs requêtes : on choisit laquelle.
- **Rien ne casse** : mêmes adresses, donc les favoris marchent. Un menu personnalisé garde son ordre ; les entrées retirées sont ignorées. « Aller à… » trouve toujours les pages déplacées.

**Menaces** : aucun droit ne change. Points de sécurité, CrowdSec et Explorer restent réservés aux administrateurs, vérifié par le serveur et pas seulement par le menu. La requête reprise d'une courbe passe les mêmes contrôles qu'une requête tapée à la main. Éteindre un service passe par les mêmes droits et le même journal d'audit. **Coût** : rien de plus en mémoire ni sur le disque. **Tests** : `TestOngletsSecurite`, `TestBoutonEcranMural`, `TestExplorerDepuisUneCourbe`, `TestFonctionsAutresPages`, `TestReglagesUtilisateursSecurite`.

## 585. Régler le seuil depuis l'alerte (demande du 31/12) **[Validé le 02/01]**

Point 1 de la simplification, comme sur la maquette. Avant, changer un seuil demandait de trouver la règle, puis son modèle, puis la bonne case.

- **Bouton « Régler »** sur la page d'une alerte en cours, à côté d'Acquitter et de Silence : le seuil, sa valeur d'aujourd'hui et d'où elle vient, puis « Pour qui ? » : la machine, son groupe ou tout le parc, avec le nombre de machines touchées.
- **Tout le parc** : nouveau. Une valeur pour toutes les machines qui ont le modèle. Ordre : machine, puis groupe, puis parc, puis valeur d'origine. Elle n'applique le modèle à aucune machine de plus.
- **Le réglage s'applique toujours à la machine de l'alerte** : si elle (ou son groupe, quand on choisit le parc) avait sa propre valeur, elle est retirée. Les autres machines et groupes gardent la leur ; leur nombre est écrit.
- **« Revenir à la valeur d'origine »** : seulement si un réglage existe, pour ce que l'on a choisi.
- **Règle sans seuil, ou règle à vous** : « Régler » ouvre la règle ou le modèle.
- **Page Modèles** : les seuils du parc se voient et se changent au-dessus de ceux des groupes. Les cases vides montrent la valeur reçue, parc compris.

**Choix** : une ligne de plus dans la table des modèles attribués (portée `parc`, état `seuils`), donc aucune migration. Sur une machine, le seuil s'écrit comme dans sa page de seuils, lisible par les versions d'avant. Un modèle sans seuil dans la règle n'a rien à régler ici : pas de formulaire vide. Écarté : changer la règle elle-même (elle est réécrite à chaque version).

**Limites** : retour à une version plus ancienne : les seuils du parc y sont ignorés, le reste marche pareil. L'alerte ne se ferme pas à l'instant : le nouveau seuil est lu dans la minute.

**Menaces** : réservé aux administrateurs, avec le code 2FA ou le mode administration, comme les pages de réglage. La règle, le seuil et la machine viennent de l'alerte gardée par le serveur, pas du formulaire. Valeur hors des limites du modèle : refusée. Tout est dans l'audit. Un seuil trop large pour tout le parc rendrait Mirador muet : le nombre de machines est écrit avant d'enregistrer. **Coût** : une lecture de la base au lieu de deux par machine et par minute ; trois petites lectures à l'ouverture d'une alerte en cours. **Tests** : `TestReglerSeuil`, `TestReglerDepuisAlerte`.

## 586. Traductions par sujet et documents rangés (demande du 31/12) **[Validé le 02/01]**

Points 6 et 7 de la simplification. Rien ne change à l'écran.

- **Traductions anglaises** : 125 fichiers avant, un par demande ou presque ; 20 maintenant, un par sujet (alertes, machines, messagerie…). Un texte utilisé à plusieurs endroits est dans `commun.json`. Chaque texte est écrit une seule fois ; `js.json` reste à part, les scripts ne lisent que lui.
- **Contrôle** : catalogue lu avant et après, 12 969 textes identiques, mot pour mot. Un test refuse un nom de fichier avec une date, plus de 25 fichiers, ou un texte écrit deux fois.
- **`SPEC.md`** : les sections § 491 à 581, déjà publiées et en service, passent à « Validé le 31/12 » (votre accord du 31/12). Le § 577 garde son étape 5 (arrêt d'Ed25519) à décider.
- **Archives** : § 451 à 550 dans `SPEC-451-550.md` et `PROGRES-451-550.md`, mot pour mot. Contrôle ligne à ligne : aucune perdue. `SPEC.md` passe de 340 à 180 Ko, `PROGRES.md` de 60 à 21 Ko.

**Menaces** : aucune, textes seulement. **Coût** : 105 petits fichiers de moins à lire au démarrage du serveur, mémoire inchangée. **Tests** : `TestFichiersParSujet`, `TestClesTraduites`.

## 587. Seuils réglables pour OPNsense, le NAS et UniFi (demande du 01/01) **[Validé le 02/01]**

Ces trois modèles avaient leurs seuils écrits dans les règles : « Régler » (§ 585) ouvrait un modèle sans rien à changer.

- **16 règles** ont maintenant un seuil réglable, pour la machine, son groupe ou tout le parc. OPNsense : processeur, mémoire, swap, disque (deux niveaux), table d'états (deux niveaux), pertes de paquets, latence. NAS : volume (deux niveaux), température, disque chaud. UniFi : processeur, mémoire, température.
- **Taille de la table d'états d'OPNsense** : 605 600 était écrit en dur, comme prévu « modifiable » au § 4 et jamais fait. Elle se règle dans le modèle ; `pfctl -sm` la donne.
- **Valeurs d'origine inchangées** : les alertes se déclenchent pour les mêmes mesures qu'avant.
- **Alertes en cours pendant la mise à jour** : elles restent ouvertes. Sans rien faire, elles se seraient fermées puis rouvertes, le temps que le serveur écrive les nouveaux seuils. Cela corrige aussi le même cas après un arrêt de plus de 5 minutes, pour tous les modèles.

**Choix** : une règle de modèle peut maintenant diviser par un paramètre, en plus de s'y comparer. Ce paramètre est une taille, pas un seuil : « Régler » ne le propose pas. Il sert aussi aux modèles personnels. Écarté : demander la taille à OPNsense (Telegraf ne l'envoie pas) ; régler aussi les compteurs d'erreurs et les états anormaux (peu de raisons de les changer).

**Limites** : sur la page d'une alerte « table d'états », la courbe commence à la mise à jour de Mirador (la taille n'était pas enregistrée avant). Une alerte encore « en attente » au moment de la mise à jour recommence son délai. Un retour à la normale pendant les 3 minutes qui suivent un démarrage est annoncé à la fin de ces 3 minutes.

**Menaces** : mêmes droits que les autres seuils (administrateur, code 2FA ou mode administration, audit). Valeurs bornées par le modèle ; la taille vaut au moins 1 000, donc jamais de division par zéro. Un seuil trop large rend l'alerte muette, comme pour les autres modèles. **Coût** : 10 séries de plus par OPNsense, 4 par NAS, 3 par machine UniFi, un point par minute, toujours la même valeur, donc presque rien sur le disque. Aucun calcul de plus à part la comparaison. **Tests** : `TestSeuilsDesEquipements` (anciennes et nouvelles règles comparées sur les mêmes mesures), `TestParametreDiviseur`, `TestSeuilDeModelePasEncoreEcrit`.

## 588. Documentation à jour de la simplification (demande du 01/01) **[Validé le 02/01]**

Oublié au § 584 : seule l'aide française avait suivi.

- **« Interface web », en français et en anglais** : cinq pages toujours visibles et trois groupes ; Flux bloqués et CrowdSec sous Cybersécurité, Explorer sous Logs, l'écran mural sous Tableaux ; Messagerie, Tunnels et CrowdSec se règlent dans Intégrations ; Réglages en six cartes.
- **Aide en anglais** : même menu, « Turn off » et « Turn on » dans Intégrations, et le bouton « Régler » d'une alerte (« Set up »), qui manquait.
- **Guide d'administration** : Flux bloqués est dans Cybersécurité.

**Menaces** : aucune, textes seulement. **Coût** : aucun. **Contrôle** : textes comparés aux écrans de la démonstration ; 115 liens internes des documents vérifiés.

## 589. Modèles et seuils dans l'export de la configuration (demande du 01/01) **[Validé le 02/01]**

L'export disait « toute la configuration », mais les modèles appliqués et leurs seuils n'y étaient pas.

- **Dans le fichier** : modèles appliqués à chaque machine et à chaque groupe, seuils (machine, groupe, parc), modèles retirés exprès d'une machine, listes à tester, services attendus changés, modèles personnels, application automatique.
- **À l'import** : case « Modèles et seuils ». Ceux du fichier remplacent ceux d'ici, les autres restent. Une ligne de résultat par machine ou par groupe. Deux imports du même fichier : « déjà là », rien n'est réécrit. Un groupe inconnu est créé ; une machine inconnue est signalée.
- **La page ne promet plus « toute »** la configuration : elle dit ce qui n'est pas dans le fichier (comptes, sondes, tableaux, applications, IPAM, schéma, intégrations) et renvoie vers la sauvegarde, qui contient tout cela.
- **Aide** : une section sur l'export et l'import, en français et en anglais.

**Choix** : machines désignées par leur nom, comme le reste du fichier. Import après les règles et les machines, pour que les groupes et les règles des modèles personnels soient déjà là. Écarté : vider les modèles absents du fichier (un fichier partiel couperait la surveillance).

**Limites** : une version plus ancienne refuse un fichier qui contient cette partie, comme pour les domaines. Les autres réglages cités plus haut restent hors de l'export.

**Menaces** : mêmes droits qu'avant (administrateur, code 2FA ou mode administration). Chaque modèle et chaque seuil passe par les mêmes contrôles et le même journal d'audit que la page Modèles : un fichier retouché ne peut ni lancer une commande, ni sortir des bornes. Une adresse à tester avec un jeton (`?token=…`) est coupée dans les deux exports, avec ou sans secrets, car elle n'est pas chiffrée en base ; à l'import, celle d'ici est gardée si c'est la même, sinon la ligne est laissée et signalée. **Coût** : trois petites lectures de la base au moment de l'export, rien le reste du temps. **Tests** : `TestExportModeles`.

## 590. Jeton d'une adresse testée, retiré de l'export des agents (demande du 01/01) **[Validé le 02/01]**

**Défaut** : une adresse web testée par un agent (`https://…?token=…`) était écrite en entier dans l'export, partie « config_agents », même « sans les secrets ». Vu par un essai. Il datait d'avant le § 589 ; le journal d'audit, lui, la masquait déjà.

- **Export** : toute adresse est coupée avant « ? » dans la configuration des agents, avec ou sans secrets, comme au § 589. Elle n'est pas chiffrée en base : un fichier « secrets chiffrés » la montrerait en clair.
- **Import** : l'adresse coupée reprend celle d'ici si c'est la même. Plusieurs adresses pareilles avec des jetons différents : reprises dans l'ordre s'il y en a autant, sinon refusé. Sans correspondance, la configuration de cette machine ou de ce groupe n'est pas changée, et le rapport le dit.
- **Modèles (§ 589)** : même calcul. Deux adresses pareilles y recevaient le premier jeton ; corrigé avant publication.

**Limites** : les fichiers déjà exportés gardent leur jeton, l'aide le dit. Une adresse avec des paramètres sans secret (`?module=x`) est coupée aussi : on ne sait pas les distinguer. **Menaces** : lecture d'un fichier d'export par quelqu'un d'autre ; envoi d'un jeton vers une autre adresse par un fichier retouché, impossible (le reste de l'adresse doit être le même). **Coût** : aucun hors de l'export et de l'import. **Tests** : `TestExportAdressesAgents`, `TestRendreAdresses`.

## 591. « Régler » sur les alertes fournies par Mirador (demande du 01/01) **[Validé le 02/01]**

Le § 585 ne donnait la case « seuil » qu'aux alertes des modèles. Pour les autres, « Régler » ouvrait la règle et son PromQL.

- **36 règles** ont maintenant la même case : sauvegarde trop ancienne, file des mails, domaine qui expire, horloge décalée, bases, trafic web, disque du serveur… Le seuil vaut pour tout le parc ; « Revenir à la valeur d'origine » rend exactement la règle fournie.
- **Unités lisibles** : heures, jours, minutes, pour cent, Go, Mbit/s, au lieu de `36 * 3600` ou `2e9`.
- **Textes** : douze alertes citaient leur seuil (« moins de 10 % libre ») et auraient menti une fois réglées. Elles donnent la valeur mesurée, ou ne citent plus de nombre. Corrigé au démarrage, sauf si vous aviez réécrit le texte.

**Choix** : le nombre est changé dans la règle elle-même, rien de plus en base, et la page Règles montre la même chose. L'expression doit être celle d'origine, au nombre près : réécrite, le bouton ouvre la règle comme avant. Écarté : un seuil par machine (il faudrait réécrire les 36 expressions ; « Ne plus alerter pour » reste là).

**Limites** : `SudoRefuse` et `TraficWebSilence` ont plusieurs nombres et gardent le lien vers la règle. Un seuil changé fait de la règle un choix de l'utilisateur : une correction future de son expression ne s'y appliquera pas, comme pour une règle modifiée à la main.

**Menaces** : administrateur seulement, code 2FA ou mode administration, journal d'audit ; seul un nombre entre deux bornes entre dans l'expression, jamais du texte. **Coût** : aucune série ni requête de plus. **Tests** : `TestSeuilsFournis` (les 36 seuils, et toute nouvelle règle avec un nombre doit y être ou dire pourquoi), `TestTextesSansSeuil`, `TestReglerAlerteFournie`.

## 592. Jeton d'une adresse testée : cinq endroits de plus (demande du 01/01) **[Validé le 02/01]**

Suite des § 304 et 590. Une adresse à tester peut porter un jeton (`https://hôte/état?token=…`). Il restait visible à cinq endroits, même pour un compte « Lecture seule ».

- **Fichier d'un modèle personnel** : adresse coupée avant le jeton. À l'import sur le même serveur, elle reprend celle d'ici ; ailleurs, le fichier est refusé avec la raison.
- **Pages des modèles** : un compte en lecture voit l'adresse coupée. L'administrateur la voit entière, car il la modifie.
- **Tableaux créés à la main** : courbes, barres, chiffres et tableaux montrent l'adresse coupée. Deux adresses pareilles au jeton près gardent chacune leur ligne.
- **Journal du collecteur** : un exporteur en panne y écrivait son adresse entière. `token=` était déjà masqué dans les logs, mais pas `key=` ni un nom inconnu.
- **Journal d'audit** : les modèles personnels y étaient écrits entiers. Corrigé, et les anciennes lignes sont nettoyées une fois au démarrage.

**Nom d'un test** : une alerte remplaçait toujours le nom par l'adresse coupée. Seul un nom tiré de l'adresse l'est encore ; « Mon site » reste « Mon site ».

**Choix** : couper à l'affichage, pas dans les mesures : l'adresse entière dit de quel test il s'agit (§ 304). Les séries et l'historique ne changent pas.

**Limites** : un jeton dans le chemin (`/hook/abc123`) n'est pas reconnu. Une requête écrite par un administrateur, et la liste des étiquettes qui l'aide, gardent l'adresse entière. Les lignes déjà écrites dans les logs par le collecteur restent jusqu'à la fin de leur durée de garde : si une adresse d'exporteur porte une clé, la changer.

**Menaces** : un compte en lecture, ou une personne qui reçoit un fichier de modèle, n'apprend plus le jeton. **Coût** : une recherche de texte par étiquette affichée, aucune copie s'il n'y a rien à couper ; un nettoyage de l'audit, une seule fois. **Tests** : `TestCourbesSansJeton`, `TestModeleExporteSansJeton`, `TestPagesModelesSansJeton`, `TestNettoyerAuditModeles`, `TestErreurSansCle`.

## 593. Huit retouches de présentation (demande du 01/01) **[Validé le 02/01]**

- **Conteneurs au téléphone** : le nom à gauche, l'état à droite, sur chaque carte. Avant, la pastille d'état décalait le nom.
- **Cybersécurité** : les six chiffres sont sur la même ligne. « 18 graves » est écrit en toutes lettres sur l'onglet et « dont 18 graves » sous les 60 points : le 18 du menu se comprend.
- **Sondes** : une sonde qui va bien tient sur une ligne. Ses heures d'essai sont en info-bulle et dans « ⋯ », avec « Vérifier maintenant ». Les sondes en échec, lentes, muettes, en retard ou jamais essayées gardent les heures et le bouton. Recherche et choix de la vue sur une seule ligne.
- **Tableaux** : « Installer » en blanc, « Aperçu » en lien. Le bleu reste pour « Nouveau tableau ».
- **Machines** : cartes de même largeur, et les sites de une à cinq machines se suivent sur la même ligne. L'ordre du clavier ne change pas. Un collecteur sans équipement ni mesure prend une petite carte.
- **Deuxième rangée d'onglets** : texte souligné (Cybersécurité, Historique, Agents, Réglages…). Ardoise, Sobre et Éditorial soulignent déjà la première : la deuxième y reste en cases.
- **Chiffres en haut de page** : le même bandeau partout sur ordinateur, avec un voyant ; les pastilles restent au téléphone.
- **Blocs à déplier** : le même chevron partout, à la place du triangle noir.

**Choix** : une place par nombre de tuiles, calculée par le serveur (`Colonnes`), et la grille de la page fait le reste, sans script. Écarté : deux lignes de chiffres par sonde, ou les heures retirées tout à fait.

**Limites** : un site peut monter à côté d'un plus petit s'il tient dans la place libre : l'ordre à l'écran n'est alors plus tout à fait alphabétique. Un ancien Safari peut garder son triangle.

**Menaces** : aucune nouvelle entrée ; « Vérifier maintenant » envoie le même formulaire, avec les mêmes droits. **Coût** : deux images de 200 octets, gardées par le navigateur ; aucune requête ni calcul de plus sur le serveur. **Tests** : `TestSondesSobres`, `TestColonnesDesSites`, `TestPresentation593`.

## 594. Six retouches de présentation, suite (demande du 01/01) **[Validé le 02/01]**

Les pages qui faisaient encore autrement que les autres.

- **Chiffres en haut de page** : Bases de données a un voyant et passe en pastilles au téléphone ; Bande passante aussi. Exception voulue : « En direct » garde deux grandes cases, car ses nombres changent chaque seconde.
- **Textes coupés** : le texte d'aide des champs de recherche est plus court sur Inventaire, Mises à jour système, Messagerie, Éléments et Requêtes HTTP.
- **« Relire maintenant »** : même bouton sur Domaines, Messagerie, Tunnels et CrowdSec ; « Relire » au téléphone.
- **Recherche pendant la saisie** sur Inventaire et Mises à jour système (§ 574). « Filtrer » ne reste que sans JavaScript. L'export et les nombres suivent ; le choix « Mise à l'heure » est gardé quand on cherche.
- **Filtre choisi** : entouré, plus jamais en bleu plein (Mises à jour système, Agents, Messagerie).
- **Tunnels** : bouton « + Ajouter un serveur » en haut de la page, qui ouvre le bloc du bas.

**Menaces** : aucune nouvelle entrée ; la recherche lit les mêmes pages, avec les mêmes droits. **Coût** : une lecture de la page 0,35 s après la dernière lettre, au lieu d'une page entière rechargée. **Tests** : `TestPresentation594`, `TestZonesDeRecherche` (trois adresses de plus).

## 595. Sept points : unités, chiffres et filtres (demande du 01/01) **[Validé le 02/01]**

- **Unités** : Ko, Mo, Go partout, avec 1 Ko = 1024 octets. Une case disait « 2,1 Go » et la courbe à côté « 2,1 Gio ». L'axe des courbes a des valeurs rondes (« 1 Go », « 512 Mo ») au lieu de « 953,7 Mio ».
  - Conséquence : les pages qui comptaient en 1000 (Bande passante, tableaux en `decbytes` ou `Bps`) montrent des nombres plus petits de 2 à 9 % (450,0 Mo devient 429,2 Mo). La mesure ne change pas. Les débits en bits (Mbit/s) restent en 1000.
- **Place prévue** (Conservation des données) : « environ » au lieu de « au plus » ; ce qui n'est pas encore mesuré est dit.
- **Règles** : le groupe dit « 2 alertes en cours » ; le filtre « En alerte » compte les règles.
- **Incident** : texte entier dans la frise en liste (300 caractères au plus, 60 avant). La frise sur un axe garde 60.
- **Disques, Taille des VM, Place à récupérer** : bandeau de chiffres commun, pastilles au téléphone.
- **Filtres** : la liste change dès qu'on choisit (Événements, Envois, Chronologie, CrowdSec, alertes passées). « Filtrer » ne reste que sans JavaScript. CrowdSec garde « Chercher » à côté du champ de texte.
- **Fiche d'un domaine** : chemin « Domaines › » en haut, comme les autres fiches.

**Menaces** : aucune nouvelle entrée, mêmes lectures et mêmes droits. **Coût** : aucun sur le serveur ; `graphes.js` prend 0,4 Ko de plus compressé. **Tests** : `TestPresentation595`, `TestPlacePrevueNonMesuree`, `TestFormater`.

## 596. Problèmes cachés et retouches (demande du 01/01) **[Validé le 02/01]**

- **Schéma réseau** : les sous-réseaux IPv6 ne sont pas dessinés, mais leurs conflits et leurs appareils inconnus sont comptés (« dont 1 en IPv6 »). Avant, le schéma disait 0 conflit et l'IPAM 1.
- **Messagerie, onglet État** : la pastille compte les conteneurs arrêtés, les noms inverses et les certificats à corriger (rouge) ou à revoir (orange), en plus de la mise à jour (bleu si elle est seule). Le détail est dans la bulle. Un nom pas encore vérifié, ou qui donne une adresse privée, ne compte pas.
- **Fiche d'une machine** : « 1 en échec » sur le bloc Sondes replié ; « 1 ping » n'est plus en vert.
- **Quarantaine** : la liste change dès qu'on choisit le domaine ou le tri.
- **Onglet Système au téléphone** : une rangée qui défile, les problèmes d'abord ; « 3 » au lieu de « 3 tâches » sous « Tâches planifiées ».
- **Textes** : « 65 Go / 105 Go », « 62 % », « 6 604 kWh », et « Stalwart » écrit une fois.
- **Apparence Sobre** : la rangée de chiffres ne fait plus déborder le Schéma réseau au téléphone (défaut plus ancien, trouvé pendant les contrôles).

**Menaces** : aucune nouvelle entrée, mêmes droits. **Coût** : une lecture de plus du dernier relevé DNS, déjà en base, à l'ouverture de Messagerie (page entière en 2,5 ms sur la démonstration). **Tests** : `TestSchemaConflitIPv6`, `TestPastilleEtatMail`, `TestTailleDF`, `TestPucesSobreDefilent`, `TestMailTiers`.

## 597. Six points, et bibliothèques à jour (demande du 01/01) **[Validé le 02/01]**

- **Codes de secours** (Sécurité de l'interface, Bilan) : quand le seul administrateur n'a plus aucun code de secours, la ligne passe en « ! » orange avec le lien pour en créer. Avant, elle restait cochée en vert. Le nombre de « points à regarder » des Réglages en tient compte.
- **Chemin en haut** : un webhook entrant, une machine et une personne de Cybersécurité ont le même chemin que les autres fiches, et leur nom en titre. Les onglets ne sont plus montrés sur ces deux fiches de Cybersécurité : le chemin ramène à la liste. Une personne retirée de la liste donne une page « Personne introuvable ».
- **Disponibilité** : la colonne s'appelle « Un carré par jour » (30 jours glissants touchent 31 dates : « 31 derniers jours » semblait faux).
- **Rapports du mois au téléphone** : deux chiffres par ligne.
- **Échéances au téléphone** : les filtres sur une rangée qui défile.
- **Coupures** : une colonne sans aucune mesure n'est pas montrée, ni son explication.

**Bibliothèques** :
- Toutes les bibliothèques choisies par Mirador sont à leur dernière version (il ne manquait qu'`aws-sdk-go-v2`), et 32 de celles qu'elles amènent ont été montées (AWS, Azure, Google, OpenTelemetry…).
- **Laissées exprès** : `modernc.org/libc` et `memory` (SQLite n'est essayé qu'avec la version qu'il demande), et `k8s.io/*` (version demandée par Prometheus).
- Déjà à jour : Go, actions GitHub, images Docker, Playwright, axe-core, uPlot.
- **CI** : gosec 2.31.0 et govulncheck 1.11.0. Le nouveau gosec montre 7 points, relus un par un : aucun défaut (morceaux de requête fixes, fichier à lire par le groupe de l'agent, écoute déjà limitée à une carte, boucle sûre). Notés dans le code.
- `THIRD-PARTY.md` : 42 numéros de version étaient déjà anciens, tous remis à jour. Licences comparées avant et après : inchangées.

**Menaces** : aucune nouvelle entrée, mêmes droits ; govulncheck ne trouve aucune faille connue. **Coût** : une petite lecture de plus à l'ouverture des Réglages et de la Sécurité ; serveur vide pendant 50 s, avant et après : même calcul (0,4 s), mêmes écritures (3,1 Mo), mémoire 90 et 86 Mo ; programme du serveur 0,2 Mo plus petit, agent et collecteur de même taille. **Tests** : `TestSeulAdminSansCodesDeSecours`, `TestFilWebhooksEtCyber`, `TestCoupuresColonnesVides`, `TestTelephone597`.

## 598. Bouton « Régler » en anglais et chiffres des Sondes (demande du 01/01) **[Validé le 02/01]**

Deux petits défauts vus en refaisant les captures du site pour la 0.60.0.

- **Alerte, en anglais** : le bouton « Régler » s'appelait « Settings », alors que l'aide, et le même bouton ailleurs dans Mirador, disent « Set up ». Il s'appelle « Set up » partout, aussi sur les canaux de Notifications.
- **Sondes** : quand des sondes ne donnent plus de nouvelles, la case « En problème » s'ajoute en haut. Sur un écran de 1240 px, la dernière case passait seule à la ligne. Six cases tiennent maintenant sur une ligne sur ordinateur, et en deux rangées de trois sur tablette. Le téléphone ne change pas.

**Choix** : corriger le bouton plutôt que l'aide, car « Settings » est déjà le nom de la page Réglages. **Menaces** : aucune nouvelle entrée, mêmes droits. **Coût** : deux règles de style, rien de plus en mémoire ni sur le disque. **Tests** : `TestReglerMemeNomQueLAide`, `TestSixiemeCaseSurLaLigne`.

## 599. Lent ou en panne : l'application ou le proxy (demande du 01/01) **[Validé le 01/01]**

Idée tirée de l'étude de `traefik-log-dashboard` (AGPL-3.0) : inspiration seulement, aucun code repris. Les § 599 à 603 forment un seul lot.

- **Agent** : chaque ligne du journal dit, si possible, qui a répondu (application, proxy seul, pas de réponse) et le temps pris par l'application.

| Serveur | D'où vient l'information |
|---|---|
| Traefik (JSON) | `OriginStatus`, `OriginDuration`, `Overhead` : déjà dans son journal |
| nginx | `$upstream_response_time` et `$upstream_header_time`, ajoutés au réglage conseillé |
| HAProxy | minuteur `Tr` et état de fin |
| Nginx Proxy Manager | code rendu derrière, sans le temps |
| Apache, Caddy | rien : la page ne montre rien de plus |

- **Pages** : part de l'application sous le p95, 5xx sans réponse de l'application, cause écrite dans « À regarder », colonne « Réponse de » dans Requêtes HTTP.
- **Cause écrite seulement si elle est sûre** : plus de la moitié des 5xx de même origine ; 70 % du temps ou plus (« à cause de »), 30 % ou moins (« pas à cause de »), la part seule entre les deux.
- **Traefik et les 502** : son journal dit « 502 rendu par le service » même quand l'application est injoignable. Seule la taille de sa réponse le distingue (« Bad Gateway », 11 octets). Sans cette taille : « inconnu ».
- **Ancien serveur, nouvel agent** : il refuserait ces champs. L'agent ne les envoie qu'après avoir lu l'en-tête `X-Mirador-Web-Origine`, et les retire au premier refus.

**Choix** : des compteurs par site plutôt qu'un histogramme de l'application (5 séries au lieu de 14). **Limites** : Traefik compte la réponse jusqu'au dernier octet, donc un visiteur lent monte la part de l'application ; nginx sans `$request_time` ne donne pas la part. **Menaces** : deux nombres de plus par requête, vérifiés par le serveur (valeur connue, durée finie et positive) ; aucune adresse ni aucun chemin de plus. **Coût** : 5 séries par site dont le journal le dit, 50 sites au plus par machine ; aucune lecture de fichier en plus. **Tests** : `TestOrigineReponse`, `TestOrigineSansDureeTotale`, `TestChampsAmontSansEffet`, `TestCompteursOrigine`, `TestOrigineSelonServeur`, `TestOrigineServeurRevenuEnArriere`, `TestLigneOrigine`, `TestTraficWebOrigine`.

## 600. Chiffres du trafic web cliquables (demande du 01/01) **[Validé le 01/01]**

- **Requêtes** ouvre Requêtes HTTP, **Erreurs 5xx** les erreurs gardées 24 h (ou le direct filtré si l'option n'est pas cochée), **p95** les requêtes de plus de 800 ms. Les filtres machine et site suivent.
- « Chemins, adresses et requêtes » coupé : pas de lien, il n'y a rien à montrer. « Volume » reste sans lien.

**Menaces** : aucune nouvelle entrée. **Coût** : aucun. **Tests** : `TestTraficWebOrigine`.

## 601. Résumé des requêtes affichées (demande du 01/01) **[Validé le 01/01]**

- Au-dessus du tableau, en direct comme dans la vue 24 h : nombre, part d'erreurs, médiane, p95, part de l'application.
- **Nuage de points** : l'heure et la durée de chaque requête (échelle logarithmique), les erreurs par-dessus et plus grosses. Le point le plus proche de la souris est décrit en dessous ; un clic montre sa ligne, ou dit qu'elle est déjà sortie du tableau. « Pause » arrête les deux au même endroit.
- **Affiner** : les cinq sites, chemins et codes les plus présents, pour filtrer ou écarter (≠).
- Calcul dans le navigateur, sur les 1 000 lignes gardées au plus, toutes les 5 s au plus. Rien ne bouge sous la souris ni sous le clavier. Replié au téléphone ; ailleurs, le choix est gardé dans le navigateur.
- Corrigé au passage : le tableau de cette page était coupé à gauche, et son message « en attente » ne se voyait presque pas. Les codes et les noms de sites sont plus faciles à toucher (24 px).
- Trafic web et Requêtes HTTP sont ajoutés à l'essai des navigateurs sur GitHub. Son relais passe en HTTP/2, comme le proxy conseillé : en HTTP/1.1, trois pages en direct prennent les 6 connexions du navigateur et bloquent la suivante. (Ce n'était pas la cause du blocage vu sur GitHub : SPEC § 604.) L'aide du proxy le dit, et l'essai explique maintenant pourquoi une page ne s'ouvre pas.

**Choix** : quatre tracés SVG, un par famille de codes, plutôt que 1 000 éléments. **Menaces** : tout est posé en texte, jamais en HTML. **Coût** : rien sur le serveur ni sur l'agent. **Limite** : le résumé parle des lignes affichées, pas de tout le trafic ; le titre le dit. **Tests** : `TestRequetesSauf`, `TestScriptMiradorParties`, essai dans les navigateurs (CI).

## 602. « Tout sauf » et recherches enregistrées (demande du 01/01) **[Validé le 01/01]**

- **Tout sauf** : ⇄ sur une puce inverse le filtre. Site, codes, méthode, chemin, client, pays et logiciel ; 10 valeurs par champ.
- **Raccourcis** : « Sans les robots » et « Sans mon adresse » (masquée comme les autres si le réglage le demande, absente si les adresses ne sont pas gardées).
- **Recherches** : 30 par compte, comme pour les logs et CrowdSec. Même nom : la nouvelle remplace l'ancienne.
- Le filtre part aux agents. Un agent plus ancien l'ignore : le serveur refait alors le tri, et le nombre de requêtes devient une estimation.

**Choix** : des paramètres à part (`sauf_client=…`) ; un agent plus ancien prendrait `client=!…` pour une vraie valeur. **Limite** : une valeur avec une virgule ne peut pas être écartée. **Menaces** : valeurs bornées et revérifiées à chaque lecture ; chaque compte ne voit et ne supprime que ses recherches. **Coût** : table `recherches_web`, une lecture à l'ouverture de la page. **Tests** : `TestFiltreSauf`, `TestRequetesSauf`.

## 603. Trafic web sur 30 jours (demande du 01/01) **[Validé le 01/01]**

- Courbes, chiffres, sites et classements des 30 derniers jours, un point par heure.
- Pas de comparaison avec les 30 jours d'avant : ils ne sont plus gardés.

**Choix** : un point par heure plutôt que toutes les 3 heures : 8 % plus long à ouvrir, mais la courbe va jusqu'à la dernière heure. **Menaces** : aucune nouvelle entrée. **Coût** (10 machines, 50 sites, 1 160 séries, 31 millions de points) : 2,2 s à la première ouverture, 5 ms ensuite. **Tests** : `TestTraficWebOrigine`, mesure `TestCoutTraficWeb`.

## 604. Requêtes HTTP figée dans le moteur de Safari (trouvé par l'essai sur GitHub, 01/01) **[Validé le 01/01]**

- **Défaut** : dans le WebKit 27.2 de l'essai, la page Requêtes HTTP se figeait. Chaque lien ajouté coûtait 1,3 ms, et le direct en ajoute des centaines par seconde.
- **Cause** : la règle de préchargement des pages (SPEC § 200) listait une vingtaine de motifs d'adresse. Ce moteur les relit tous pour chaque lien ajouté.
- **Correction** : la même règle écrite avec un seul sélecteur CSS. Chrome et Edge préchargent toujours au survol, avec les mêmes exclusions ; les ancres d'une même page ne sont plus visées.

**Choix** : garder la règle plutôt que de la retirer pour Safari (pas de tri par navigateur). **Limite** : mesuré dans le WebKit de Playwright, pas dans un vrai Safari. **Menaces** : mêmes adresses exclues (déconnexion, exports, flux, téléchargements), comparées sur 3 492 liens de 20 pages. **Coût** (400 liens ajoutés, WebKit sur GitHub) : 517 ms avant ; 26 ms avec un sélecteur court ; 14 ms sans aucune règle. Rien de plus sur le serveur ni sur l'agent. **Tests** : `TestPrechargement` refuse le retour d'un motif d'adresse ; essai des navigateurs.

## 605. Relecture du trafic web avant la fusion (demande du 01/01) **[Validé le 01/01]**

- **Part de l'application** : avec un journal qui ne donne jamais son temps (Traefik en texte, Nginx Proxy Manager), un refus rendu par le proxy seul faisait écrire « 0 % du temps, pas à cause de l'application ». Sans ce temps, la part n'est plus dite, ni dans la page ni par l'agent.
- **Longue liste « tout sauf »** : au-delà de 600 octets, l'agent ignorait tout le filtre et envoyait des requêtes au hasard. La limite passe à 2 000 octets ; au-delà, les listes les plus longues restent au serveur, qui fait ce tri ; le compte peut alors être une estimation (« ≈ »).
- **Résumé des requêtes** : sur un site calme, il restait caché ou en retard sur le tableau. Il se met à jour 5 s après au plus tard, et dès que la souris ou le clavier quitte le bloc.
- **nginx, format personnalisé sans guillemets** : avec deux serveurs essayés (« 502, 200 »), un code ou une taille était pris pour un temps, et une grande valeur faisait refuser tout le relevé. La liste est lue en entier ; un temps impossible est ignoré.

**Choix** : 2 000 octets et pas plus, car un proxy comme nginx refuse une réponse dont les en-têtes dépassent 4 Ko. **Limite** : un agent pas encore à jour ignore un filtre de plus de 600 octets ; le serveur trie, le compte devient une estimation. **Menaces** : aucune nouvelle entrée, mêmes bornes vérifiées des deux côtés. **Coût** : un octet par site dans l'agent. **Tests** : `TestPartInconnue`, `TestFiltrePourAgents`, `TestOrigineReponse`, `TestLecteurRQ` ; résumé essayé dans le navigateur.

## 606. Alertes d'un événement passé : « C'est moi », clore, fin prévue (demande du 01/01) **[Validé le 01/01]**

Constat : un incident clos gardait à l'écran « Compte créé, supprimé ou modifié » pendant 24 h, avec « prochain contrôle dans 13 s ». Rien n'était pourtant en panne.

- **« C'est moi »** : un clic ferme l'alerte et garde le nom. Cinq règles : compte modifié, droits d'administration, fichier sensible, tâche système, nouveau fichier root. Bouton sur la page de l'alerte, et dans le menu « ⋯ » de la liste.
- **« Clore »** un incident ferme aussi ces alertes-là. Une vraie panne garde la sienne, et le message le dit.
- **« Se ferme seule demain vers 20:29 »** remplace « prochain contrôle » pour ces alertes.
- **Si cela se reproduit, une nouvelle alerte part** : c'est le changement vu qui est reconnu, pas le compte ni le fichier. Un changement arrivé après l'affichage de la page n'est pas reconnu non plus.
- Trouvé au passage : les logs d'un incident défilent aussi au clavier.

**Choix** : la marque est posée sur la ligne du changement plutôt que dans une table à part : elle suit la machine renommée ou supprimée, et part avec elle au bout de 90 jours. L'alerte se ferme à l'instant ; sa série reste lisible 5 min, le moteur l'ignore donc 6 min. **Limites** : si le même changement revient dans ces 6 minutes, l'alerte part à la fin du délai. Un redémarrage de Mirador juste après le clic peut rouvrir l'alerte quelques minutes. Les connexions SSH gardent leur « C'est moi » à elles, qui retient l'adresse : « Clore » ne les ferme pas. **Menaces** : une session volée pourrait cacher une trace. Pas de code demandé pour autant : elle peut déjà poser un silence d'un jour, l'alerte a été envoyée, le nom et l'heure restent dans l'historique et le journal d'audit, et le clic ne vaut que pour ce changement. Administrateurs seulement. **Coût** : une colonne ; 2,3 ms de lecture à l'affichage (450 000 changements, 50 machines), seulement s'il y a une telle alerte ; 10 à 20 ms par clic ; rien sur les agents. **Tests** : `TestReconnaitre`, `TestFermerALaMain`, `TestChangementReconnuPlusEcrit`, `TestCestMoiEvenement`, `TestCloreFermeEvenements`, `TestTexteSeFerme`.

## 607. Sites que Chrome refusera le 15 mars 2027, publication et nouvelle clé (accord du 01/01) **[Validé le 01/01]**

Constat : Google l'annonce, Chrome n'accepte plus à partir du 15 mars 2027 les autorités de certification qui ont une clé P-256 ; Edge ferait de même. Un site peut donc tomber en erreur avec un certificat encore valable.

- **Sondes HTTPS** : « refusé par Chrome dès le 15 mars 2027 », page Sondes, fiche de la sonde et Cybersécurité, si le certificat sert encore ce jour-là. S'il finit avant : simple information dans Cybersécurité.
- **Ce qui compte** : la clé des autorités (racine et intermédiaires), jamais celle du site. Autorité privée : rien, Chrome ne la refuse pas. Plusieurs chemins possibles (certificat croisé) : signalé seulement si tous passent par une clé P-256.
- **Publication** : mauvais fichier dans le secret `MIRADOR_CLE_DOUBLE` (arrivé à la 0.62.0) : un message dit quoi coller, au lieu d'une erreur Python.
- **Nouvelle clé** : la page et l'aide disent de la coller **avant** de mettre les agents à jour. Sinon, ils la prennent à la version suivante.

**Choix** : autorité publique reconnue à la preuve d'inscription dans les registres publics (SCT), que Chrome exige d'elles et qu'une autorité privée n'a pas ; pas de liste d'autorités à tenir à jour. Pas d'alerte envoyée : rien n'est en panne avant le 15 mars, la page Cybersécurité suffit. La série n'existe que pour les sites concernés : la limite de 12 séries par sonde, et la réserve de rattrapage qui en dépend, ne bougent pas. **Limites** : chemins calculés avec les autorités connues du système de Mirador (ou du collecteur), pas avec la liste de Chrome ; sonde « certificat non vérifié » : rien. Après un changement de certificat, la ligne part en 65 min au plus. Le collecteur doit être à jour pour ses propres sondes. **Menaces** : rien de nouveau n'est demandé au site, tout vient du certificat déjà reçu ; l'adresse est montrée sans son chemin. Le message de publication ne montre jamais ce qui a été collé. **Coût** : 25 ns par essai, aucune mémoire ; une série par site concerné ; deux lectures de plus par page. **Tests** : `TestAutoriteP256` (vrais certificats, dont un croisé), `TestPastilleRefusChrome`, `TestCyberExpose`, `TestParcoursCleDouble`.

## 608. « Acquitter » dans le menu « ⋯ » (demande du 01/01) **[Validé le 01/01]**

- **Liste des alertes** : « Acquitter » (4 h, 24 h, jusqu'à la fin) passe en tête du menu « ⋯ », au-dessus de « Silence ». Il ne reste qu'un bouton par ligne, au lieu de deux.
- **Page d'une alerte** : rien ne change, la place ne manque pas. « Acquitter les N » d'un groupe reste visible.
- Au téléphone, les boutons de durée du menu font 36 px de haut au lieu de 27.

**Menaces et coût** : aucun changement, même formulaire et mêmes droits. **Tests** : `TestPageAlertesSimple`.

## 609. Alerte d'une adresse bloquée, et titres de la page Règles (demande du 01/01) **[Validé le 01/01]**

Constat : « Attaques web » compte les requêtes de l'heure écoulée. L'alerte restait donc affichée une heure après le blocage de l'adresse.

- **Adresse bloquée** (liste de blocage ou CrowdSec) : ses alertes « Attaques web » et « Connexions Windows ratées » se ferment. Tout de suite si le blocage est fait dans Mirador, en deux minutes environ si CrowdSec bannit seul.
- **Nouvelle règle « Adresse bloquée qui passe encore »** : 20 essais ou plus en une heure, comptés à partir de 20 min après le blocage (les machines relisent la liste toutes les 15 min). Elle signale une machine qui ne lit pas la liste, ou un site derrière Cloudflare ou un tunnel.
- **Page Règles** : « Fournies par Mirador » devient « Générales » (pour tout le parc), « Posées par les modèles » devient « Par type de machine » (elles se règlent dans le modèle). Les deux venaient de Mirador, les anciens titres ne disaient pas la différence.

**Choix** : la série d'une adresse bloquée est écrite à 0 plutôt que retirée, sinon sa dernière valeur resterait lisible 5 min. Bannie par CrowdSec : les réponses 403 ne comptent pas, ce sont celles que le proxy arrête et écrit quand même dans son journal. Un captcha n'est pas un blocage. **Limites** : une adresse bloquée avant cette version n'a pas de date de début, son alerte garde l'ancien comportement ; de même pour une adresse publiée sans confirmation juste avant un redémarrage. Adresse masquée par le réglage du trafic web : rien à reconnaître. Débloquée dans l'heure, son alerte peut revenir. **Menaces** : une adresse bloquée par erreur ne cache rien, ce qui passe encore a sa propre alerte, plus grave que la première (avertissement au lieu d'information). Aucune nouvelle entrée, mêmes droits. **Coût** : une lecture du réglage par minute, seulement s'il y a des attaques ; 1,5 ms pour 500 adresses bloquées et 100 attaquants ; 0,2 ms par attaquant avec 20 000 bannissements CrowdSec. Une date par blocage dans le réglage. Rien sur les agents. **Tests** : `TestBlocagesPourAlertes`, `TestSuivreAuto`, `TestBloquerFermeAlerte`, `TestApresBlocage`, `TestAttaquesAdresseBloquee`, `TestPartiesDesRegles`.

## 610. Erreur 503 derrière Pangolin, et liaison avec Olvid (demande du 02/01) **[Validé le 02/01]**

Constat : après la mise à jour 0.64.0, la console est restée en erreur 503 alors que Mirador allait bien. Pangolin l'avait retirée pendant les 25 secondes de redémarrage, puis ne l'avait pas remise.

- **Guide Pangolin** : réglages du contrôle de santé pour qu'une mise à jour ne retire plus la cible, et comment reconnaître puis réparer ce 503.
- **Liaison avec Olvid** : Mirador vérifiait la connexion toutes les 30 s, même sans rien envoyer. gRPC en accepte une toutes les 5 minutes, et seulement pendant un appel : le daemon coupait la connexion (« too_many_pings »), qui se rétablissait seule. Mirador attend maintenant 6 minutes, et seulement pendant un appel.

**Choix** : contrôle TCP plutôt que `/sante`, qui répond 503 quand le disque est plein : la console serait coupée au moment où elle sert le plus. Olvid : garder la vérification plutôt que la retirer, car son délai de 10 s règle aussi l'attente de TCP. **Limites** : l'oubli vient de Pangolin ou de Newt, pas de Mirador ; une panne de plus de 2 à 3 minutes peut encore le provoquer. Sa cause exacte n'est pas prouvée. **Menaces** : aucune nouvelle entrée, rien de changé aux accès. **Coût** : deux petits paquets de moins par minute vers Olvid ; RAM et disque inchangés. **Mesuré** : vrai contrôle de Newt 1.23.0, coupure de 25 s : cible retirée en 3 s avec un seuil de 1, jamais avec 15 s et un seuil de 10 (retirée à 148 s si la panne dure). Olvid, serveur gRPC d'essai : coupé au bout de 2 min avant, tenu après ; daemon disparu repéré en 10,6 s dans les deux cas. **Tests** : `TestVerificationOlvid`.

## 611. Thèmes plus faciles à trouver (demande du 02/01) **[Validé le 02/01]**

Constat : les huit thèmes sont dans Mon compte, mais rien n'y menait. Le menu sous le nom ne montrait que Jour, Nuit et Auto, et « Aller à… » n'avait pas d'entrée.

- **Menu sous le nom** : lien « Apparence », juste sous « Mon compte ».
- **« Aller à… »** : entrée « Apparence (thème) ». La recherche ne tient plus compte des accents : « theme » trouve « thème », « securite » trouve « Sécurité ».
- **Réglages › Interface** : lien « Choisir mon thème » à côté de l'apparence par défaut.

**Choix** : un lien vers le bloc existant plutôt que les huit thèmes dans le menu, qui serait trop long au téléphone. **Menaces** : aucune, liens vers une page déjà ouverte à chaque compte. **Coût** : un lien par page, la recherche reste dans le navigateur. **Tests** : `TestThemesFacilesATrouver`, et essai au navigateur.

## 612. Revue de bugs du 02/01 : historique effacé et désinstallation (demande du 02/01) **[Validé le 02/01]**

Revue de tout Mirador : 75 bugs, dont 3 graves. Les 3 graves sont ici, les autres au § 614.

- **Mesures effacées au redémarrage** : le serveur ouvrait ses bases avec 7 et 30 jours, donc effaçait le reste, avant de lire le réglage de conservation. Le réglage est maintenant lu avant l'ouverture.
- **Logs effacés si le réglage est illisible** (arrêt au mauvais moment) : les durées par défaut ne s'appliquent plus dans ce cas. Rien ne change, et le réglage est relu au tour suivant. La purge du jour et le formulaire font de même.
- **Désinstallation de l'agent sous Linux** : elle s'arrêtait sans message si `acl` était présent et que `--trafic-web` n'avait jamais servi.

**Choix** : réglage illisible au démarrage, les durées les plus longues et sans plafond : perdre de la place se répare, perdre l'historique non. Un champ inconnu dans ce réglage (retour à une version plus ancienne) est ignoré. **Limites** : ce qui a déjà été effacé ne revient pas. **Menaces** : aucune nouvelle entrée. **Coût** : une lecture en base au démarrage. **Tests** : `TestRedemarrageGardeHistorique`, `TestConservationIllisibleNEffaceRien`, `TestDesinstallerSansTraficWeb`, qui échouent sans la correction.

## 613. Thème « Leazone » (demande du 02/01) **[Validé le 02/01]**

Neuvième thème, aux couleurs du projet Leazone, du même auteur. Maquette montrée et acceptée le 02/01.

- **Repris de Leazone** : menu bleu nuit de jour comme de nuit, fond gris-bleu très pâle, cadres blancs à bord fin, même bleu, mêmes couleurs d'état, même police. Les couleurs ont été converties une par une. Les huit autres thèmes ne changent pas.
- **Police** : Atkinson Hyperlegible Next (licence OFL, texte joint), servie par Mirador. Les adresses et les lignes de logs gardent la police à chasse fixe du système.
- **Graphiques** (demande du 02/01, acceptée) : les six couleurs de courbes de Leazone, dans son ordre, de jour et de nuit. Mirador en utilise huit : un olive et un magenta sont ajoutés, choisis par calcul pour se distinguer de leurs voisines, daltoniens compris. Une courbe seule a le dégradé de Leazone (28 % en haut, 2 % en bas). À plusieurs courbes, rien ne change : pas de fond, ou la teinte unie des aires empilées.
- **Où** : Mon compte › Apparence, pour son compte seulement. Jour, Nuit et Auto marchent comme pour les autres.

**Limites** : le logo reste celui de Mirador. L'orange et le vert de Leazone sont un peu clairs sur fond blanc (2,9 et 2,5 pour 1) : le nom et la valeur restent écrits dans la légende. Sa cinquième couleur est proche du rouge des erreurs. **Menaces** : rien de nouveau (fichier statique, choix pris dans une liste fermée). **Coût** : 33 Ko de police, chargés seulement avec ce thème (Inter n'est alors plus demandée d'avance) ; environ 5,5 Ko de feuille de style avant compression. **Tests** : `TestApparences`, `TestContrastesApparences`, `TestThemes289`, `TestCourbesLeazone` ; essai dans un navigateur aux quatre largeurs, de jour et de nuit.

## 614. Revue de bugs du 02/01 : les 72 autres (demande du 02/01) **[Validé le 02/01]**

Suite du § 612. Chaque correction a son essai, qui échoue sans elle.

**Agent, collecteur et scripts**
- Secrets masqués dans les logs : `Authorization: ApiKey …`, `--token`, `--secret` et `--api-key` suivis d'une espace.
- mirador-blocage garde sa liste si un proxy renvoie une réponse vide, et le dit.
- Mise à jour de l'agent : plus de redémarrage en boucle avec un disque plein, l'essai reprend après un arrêt de la machine, une ancienne version absente ne bloque plus la suite.
- Visiteurs en IPv6 lus dans les journaux HAProxy. Journal tourné avec du retard : lu jusqu'au bout.
- Journal système, services Windows, paquets, VM libvirt, réglage SSH, tâches Proxmox, cartes de gestion : lectures corrigées.
- Installation : pare-feu nftables strict reconnu, `.env` sans fin de ligne, dossier avec « / » final. Sous Windows, une configuration refusée ne remplace plus l'ancienne.
- Publication : 0.6.0 acceptée après 0.6.0-rc1.

**Alertes et notifications**
- Un canal qui refuse tous les messages est dit en panne. Il n'est « revenu » que si un message passe vraiment.
- Message trop long : coupé entre deux alertes, jamais juste après le titre.
- Deux alertes qui se taisaient l'une l'autre partent. Une dépendance en boucle entre machines est refusée.
- Certificats et domaines : « expire dans 8 h », puis « a expiré ». Les textes déjà en base sont remplacés, sauf ceux réécrits par l'utilisateur.
- Certificat du syslog demandé tout de suite après un changement de nom.

**Serveur et pages**
- Vagues de mise à jour : une machine fixée à une autre version, ou sans programme publié, ne bloque plus la vague et elle est nommée. Une machine arrivée en cours est servie.
- Réglages : rien n'est réécrit après une lecture ratée, et deux changements faits au même moment sont gardés.
- Un bannissement fait dans Mirador n'est plus compté comme une attaque.
- Un certificat expiré est dit à l'accueil, même si une autre ligne passe avant.
- Copie distante S3 : préfixe avec espace ou accent accepté. Restauration possible depuis un partage réseau.
- Conservation abîmée : « Valeurs par défaut » la remplace, avec confirmation, code et 5 minutes d'attente.
- Page de statut : plus jamais verte sans information (« État inconnu »). Un incident fini a sa date de fin.
- Notifications, « Valeurs par défaut » : le mode, l'adresse, la langue et les modèles de messages sont gardés.
- Machine renommée : ses alertes et recherches de logs, silences et maintenances suivent. Un compte limité garde ses anciennes alertes, et seulement les siennes.
- Sauvegardes : deux machines au même nom court (`srv.paris` et `srv.lyon`) ne sont plus confondues.
- Logs en direct et requêtes HTTP en direct : ni ligne perdue, ni doublon, dans le bon ordre.
- Logs : « Voir autour » trouve la ligne sur une machine bavarde ; une alerte sans aucun mot est refusée.
- Une page rechargée en fond ne perd plus une saisie ; deux pages ouvertes en même temps ne mélangent plus leurs listes.
- Nombres : « NaN » et infini refusés (un seul effaçait tous les objectifs de disponibilité).

**Choix** : en cas de doute, Mirador garde les données et le dit, plutôt que de repartir des valeurs par défaut. Un champ inconnu dans un réglage (retour à une version plus ancienne) est ignoré. **Limites** : le rapport du mois est figé 1 à 2 heures plus tard (les jours sont comptés en UTC) ; les chiffres déjà enregistrés ne sont pas refaits ; pas essayé sur de vrais HAProxy, Proxmox, libvirt, Redfish, S3 ni Olvid (simulés), Windows par les essais sur GitHub. **Menaces** : deux fuites de moins (secrets dans les logs, compte limité qui perdait ou voyait mal d'anciennes alertes) ; aucune nouvelle entrée, aucun port. **Coût** : aucune migration ; l'agent ne fait rien de plus à chaque tour ; le serveur garde quelques octets par alerte en cours pour repérer les boucles.

## 615. Seconde relecture : pages, CrowdSec, réseau, CI (demande du 02/01) **[Validé le 02/01]**

Relecture des zones pas vues au § 614 : 36 défauts, tous corrigés. Les corrections ont elles-mêmes été relues à part, ce qui en a donné 8 de plus.

**Pages**
- Touche Entrée dans Notifications, Sauvegarde de Mirador, Sécurité, Olvid et un panneau de tableau : elle active « Enregistrer » (ou « Aperçu »), plus « Mode ombre » ni « Valeurs par défaut ».
- Utilisateurs : un nouveau mot de passe tapé puis Entrée est bien changé. Avant, la page disait « rôle changé » et l'oubliait. Rôle et mot de passe en même temps : refusé, avec la raison.
- UniFi : l'intervalle réglé est montré, donc gardé quand on change autre chose.
- Une recherche sans résultat ne dit plus « tout va bien » (Tâches, Sauvegardes).
- Filtres gardés d'un clic à l'autre : Mises à jour des agents, Éléments, Machines, Alertes, Logs en groupes.
- Essai du masquage : les cases et les expressions restent après « Tester ».
- Mots restés en code ou en anglais traduits : gravités, rôles, état d'une machine.

**CrowdSec**
- Une adresse bannie deux fois compte une fois. Bannie par une plage : c'est la plage qu'on retire.
- Un captcha ne cache plus un bannissement ; une durée énorme est refusée.
- « Débannir » ramène à la liste avec ses filtres.

**Schéma réseau et audit**
- Une adresse publique dans un de vos sous-réseaux reste sur ce réseau ; plus de lien en double ; filtre de site respecté, exports compris.
- IPAM illisible : la page le dit, au lieu de « désactivé ».
- Le filtre d'une catégorie du journal montre exactement les lignes qui portent son étiquette.

**CI, publication et diagnostic**
- Sur `main`, des tâches ne sont sautées que si la CI du commit précédent a réussi. Sinon un push de documentation pouvait rendre publiable un code en échec.
- Image `latest` : seulement la version finale la plus récente, jamais un brouillon.
- Licences : contrôle fait aussi pour Windows et FreeBSD (`go-ole`, MIT, ajoutée à `THIRD-PARTY.md`).
- Diagnostic de l'agent : Ko et Mo ; le conseil pour le proxy donne le vrai port.

**Choix** : le bouton « Enregistrer » caché en tête du formulaire, plutôt que de déplacer les autres boutons : rien ne change à l'écran. **Limites** : une version créée en brouillon puis publiée à la main ne prend pas `latest` ; une configuration d'agents abîmée en base ne se répare pas depuis l'interface (jamais vu). **Menaces** : deux pièges de moins (réglages remis par défaut par erreur, mot de passe cru changé) ; la CI lit l'état des passages précédents (`actions: read`), rien de plus. **Coût** : une lecture de plus par passage de CI sur `main` ; rien pour l'agent ni pour le serveur. **Tests** : `TestEntreeEnregistre`, `TestMotDePasseAvecEntree`, `TestFiltresGardes`, `TestCrowdsecRelecture`, `TestSchemaPubliqueDansSousReseau`, `TestSchemaPhysiqueSiteEtExports`, `TestSchemaIpamIllisible`, `TestAuditFiltreCommeEtiquette` et les autres de `relecture2_test.go` et `relecture3_test.go`, vus en échec sans les corrections ; touche Entrée essayée dans un navigateur.

## 616. Le script `mirador-blocage` se met à jour seul (demande du 02/01) **[Validé le 02/01]**

Jusqu'ici, chaque nouvelle version du script était à relancer à la main sur chaque VPS. À partir de la version 6, elle arrive avec l'agent.

- **Le script est dans l'agent.** Un seul fichier source (`deploy/blocage`), embarqué dans le serveur (installation) et dans l'agent. Il est donc couvert par la signature de l'agent.
- **L'assistant root le pose.** Une fois l'assistant à jour (signature vérifiée par root), il écrit le script de son propre binaire dans `/usr/local/lib/mirador-agent/mirador-blocage.sh`. Seulement si `mirador-blocage` est déjà installé : il n'installe jamais le blocage lui-même.
- **Le script vient le prendre.** À sa lecture suivante (15 min), si la version posée est plus grande que la sienne, il l'essaie : c'est elle qui lit et applique la liste. Si elle réussit, elle le remplace. Sinon il garde la sienne, applique la liste et le dit dans le journal.
- **Rien d'autre ne bouge** : adresse de lecture, minuterie, table nftables.
- **« Qui lit la liste »** montre la version du script de chaque VPS, à partir de la version 3.
- Aide en anglais complétée au passage : thèmes, « État inconnu », sonde renommée.

**Choix**
- Le script ne vient jamais du serveur. Il tourne en root : un serveur piraté aurait pu faire lancer ce qu'il veut sur tous les VPS.
- C'est le script qui se remplace, pas l'assistant : l'assistant ne peut écrire que dans son dossier, et cela reste ainsi.
- Jamais de retour à une version plus ancienne.

**Limites**
- Le script en place est à relancer à la main une dernière fois : les versions 5 et plus anciennes ne savent pas regarder ce dossier.
- Sans agent, ou avec `MIRADOR_MAJ_AUTO=non` ou `MIRADOR_MAJ_RACINE=non` : toujours à la main.
- Si une nouvelle version change la minuterie ou le service, il faudra relancer l'installation : seul le script est remplacé.
- Une version qui échoue est réessayée à chaque lecture, jusqu'à la suivante. Serveur injoignable pendant l'essai : les deux versions font leurs cinq essais (4 à 5 min en tout), puis le service se met en échec comme avant.

**Menaces**
- Fichier posé par un autre que root : le dossier et le fichier doivent être à root, sans lien et sans droit d'écriture pour le groupe ni les autres ; sinon il est ignoré et le journal le dit.
- Fichier changé entre le contrôle et la pose : le script travaille sur sa propre copie ; ce qui est essayé est ce qui est installé.
- Coupure pendant la pose : écriture à côté puis renommage, jamais de script à moitié écrit.
- L'agent, sans root, ne peut ni écrire ce fichier ni choisir son contenu. Aucun port, aucune commande venue du serveur.

**Coût** : 10 Ko de plus dans l'agent et sur le disque des VPS concernés ; l'assistant lit ces 10 Ko toutes les 15 min et n'écrit que si le contenu change ; aucune connexion de plus ; aucune migration.

**Tests** : `TestScriptBlocageSeMetAJour` (le vrai script : version plus récente, égale, plus ancienne, abîmée, en échec, modifiable par d'autres, lien, disque plein), `TestPoserScriptBlocage`. Essai complet dans un conteneur : vrai assistant root, vrais chemins et vrai nftables, de la version 5 à la 6.

## 617. Supprimer un groupe supprime aussi ce qui ne sert qu'à lui (demande du 02/01) **[Validé le 02/01]**

Avant, les maintenances, dépendances, réglages d'agent et modèles d'un groupe supprimé restaient. Un groupe recréé au même nom les retrouvait sans le vouloir. « Fais au mieux » : même choix que pour une machine supprimée.

- **Supprimés avec le groupe** : ses maintenances, ses dépendances, ses réglages d'agent et ses modèles. La question de confirmation en donne la liste, et le message dit combien sont partis.
- **Gardés, et signalés** : comptes limités, exclusions de règles, règles, tableaux et destinataires qui portent son nom.
- **Refusé** si une machine est encore dans le groupe, ou si une machine en cours d'ajout doit y entrer.
- « Aussi utilisé par » montre aussi les dépendances, pour les sites et les groupes.

**Choix** : un compte limité à ce groupe garde sa limite, car un périmètre vidé lui montrerait tout le parc. Pour un site, rien n'est supprimé avec lui : des équipements sans agent peuvent encore en dépendre. **Limites** : pas de retour en arrière d'un clic ; le journal d'audit garde le contenu de chaque élément supprimé, pour le refaire à la main. **Menaces** : réservé aux administrateurs ; tout se fait en une fois ou pas du tout, après un contrôle dans la même opération ; mots de passe masqués dans le journal. **Coût** : quelques lectures à la suppression seulement ; aucune migration, rien pour l'agent. **Tests** : `TestGroupeSupprimeAvecSesReglages`.

**Aussi dans cette PR** : dans l'inventaire du tableau « Proxmox VE », une VM suivie par un agent mène à sa fiche ; sur la page d'une alerte, l'adresse du titre « Requêtes de … » aussi (oublis des § 562 et 563). L'essai des navigateurs ne lisait que trois tableaux de bord, pris au hasard de l'ordre d'arrivée ; il les lit tous maintenant.

## 618. Pages rapides sur un gros parc (demande du 02/01) **[Validé le 02/01]**

« Inventaire, taille des VM est longue à s'ouvrir », puis « Optimise tout pour un gros parc ». Mesuré d'abord, sur un parc inventé : 300 machines, 400 VM, 300 disques, 900 conteneurs, 150 sondes, 30 jours de mesures.

- **Fichiers de mesures regroupés.** La vraie cause : ils restaient par morceaux de 2 h, soit 360 fichiers pour 30 jours, tous ouverts à chaque lecture. Ils sont maintenant regroupés (6 h pour les mesures fines, 54 h pour les agrégées, avec les durées par défaut), comme le fait Prometheus. Rien ne change dans les mesures.
- **Lecture pas à pas.** Une courbe de 30 jours avance d'un point au suivant, au lieu de rechercher sa place dans tous les fichiers à chaque pas.
- **Disques** : seuls les 5 attributs utiles sont lus, et la semaine passée n'est relue que pour les disques endormis.
- **Filtres des tableaux de bord** : seuls les noms sont lus, plus les valeurs.
- **Ancien résultat montré tout de suite** : Taille des VM (passé 1 h, pendant 24 h) et « plein dans 12 j » (passé 10 min, pendant 3 h). Le nouveau se calcule derrière, pour l'ouverture suivante.

| Page, première ouverture | Avant | Après |
|---|---|---|
| Taille des VM | 25,4 s | 1,7 s |
| Rapport du mois | 3,2 s | 0,1 s |
| Disques | 2,6 s | 0,13 s |
| Bande passante, 7 jours | 2,6 s | 0,9 s |
| Liste des tableaux de bord | 0,45 s | 0,23 s |
| Vue d'ensemble | 0,85 s | 0,8 s |
| Tableau Serveurs Linux | 0,9 s | 1,0 s |

Les deux dernières gagnent surtout ensuite : avant, l'attente revenait toutes les 10 min (calcul « plein dans 12 j ») ; maintenant il se fait derrière. Les autres pages s'ouvraient déjà en moins de 0,5 s.

**Choix** : un dixième de la durée gardée au plus par fichier, 6 h au moins. Les données sont effacées par fichiers entiers : elles restent donc au plus un dixième de temps en trop, jamais en moins.

**Limites**
- Au premier démarrage, l'existant est regroupé en fond : 40 s de travail pour ce gros parc, bien moins pour un petit.
- Un changement de durée de conservation agit tout de suite ; la taille des fichiers suit au redémarrage suivant.
- Avec un plafond de taille, les mesures agrégées partent par morceaux de 54 h au lieu de 2 h.
- Juste après un redémarrage, la première ouverture de Taille des VM attend encore le calcul.

**Menaces** : les limites de lecture (points, séries, 10 s, places par compte) ne changent pas. Un compte limité garde son périmètre, y compris dans les calculs faits derrière ; si une machine supprimée portait un de ses noms, ses filtres sont lus comme avant, avec les dates. Un même calcul ne tourne qu'une fois à la fois, 2 min au plus.

**Coût** : mémoire prise pour ouvrir toutes les pages, 2,1 Go en tout au lieu de 20 Go. Disque : mesures agrégées, 452 Mo au lieu de 871 ; mesures fines, 360 Mo au lieu de 430. Écritures en plus : chaque mesure est réécrite 2 à 3 fois, 100 à 150 Mo par jour pour ce parc (calculé). Regroupement : 171 Mo de mémoire au plus fort. Aucune migration, rien pour l'agent.

**Tests** : `TestBlocsRegroupes`, `TestBlocMax`, `TestLecturePasAPas`, `TestDisqueEnVeilleMemeNom`, `TestTailleVMRefaiteDerriere`. Mesure à refaire à la main : `MESURE_GROS=300 go test ./internal/server/ -run 'TestMesureGrosParc$' -v`.

## 619. Fiche d'une adresse IP au téléphone (retour du 02/01) **[Validé le 02/01]**

- **Boutons rangés** : deux par ligne, de même largeur ; « Bloquer » en couleur, sur toute la largeur. Avant, chacun était sur sa ligne, sans espace.
- **Durée** : « Auto : 7, 30 puis 90 jours », qui tient dans le champ. Le détail reste dans la bulle.
- **Date de fin du blocage et auteur** : toujours affichés, même avec les textes d'aide cachés.
- **CrowdSec** : champs sur toute la largeur.
- Espace entre la recherche et la période ; plus de « › » seul devant un message, ni de « · » après une attaque sans exemple.

**Menaces** : aucune nouvelle, mêmes formulaires et mêmes droits. **Coût** : quelques lignes de style. **Tests** : `TestTexteChronoSansExemple` ; adresse bloquée, à confirmer, libre et bannie regardées à 390, 768 et 1400 px.

**Aussi dans cette PR** : sur la page d'une alerte, le nom du collecteur ou du domaine mène à sa fiche (`TestAlerteLienCollecteur`).

## 620. Page d'une alerte : boutons rangés, requêtes en une phrase (02/01) **[Validé le 02/01]**

Demande du 02/01, avec une capture d'une alerte « Attaques web » : « optimise ici ».

- **Avant** : quatre rangées de boutons, les logs et l'adresse en double dans le bloc « Requêtes », trois phrases pour dire que les pages ne sont pas gardées, dont une fausse (« supprimées après 7 jours » alors qu'il y en avait trop d'un coup).
- **Maintenant** : une rangée d'actions (Acquitter, Silence, Régler, Vérifier), puis une rangée de liens (logs, requêtes de l'adresse, « Bloquer l'adresse », chronologie, graphique), chacun une seule fois.
- **Bloc « Requêtes »** : sans page gardée, une seule phrase avec le nombre et la vraie raison.
- **Cherché ailleurs** (5 161 pages au téléphone) : quatre informations étaient cachées avec les textes d'aide, comme la fin du blocage du § 619. Elles restent visibles : dernier relevé de l'IPAM, date des listes CrowdSec, auteur d'une note de domaine, période et nombre des classements de flux. « Nouvelle adresse de lecture » ne touche plus « Enregistrer ».
- **Coût, menaces** : aucun calcul ni donnée en plus. « Bloquer l'adresse » reste réservé à l'administrateur et ouvre la fiche, où le blocage se confirme.
- **Essais** : `TestRequetesAlerte` (raison juste, lien une seule fois).

## 621. Listes plus hautes au téléphone, courbes qui disent de qui elles parlent (02/01) **[Validé le 02/01]**

Demande du 02/01 : « Tu en vois d'autres ? », quatre points proposés et acceptés.

- **Courbes sans nom** : avec plusieurs conteneurs, la légende de la mémoire répétait « limite ». Maintenant « appli » et « appli (limite) ». Même défaut trouvé ailleurs et corrigé : redémarrages des conteneurs, températures et disques de « Serveurs Linux », secteurs réalloués de « Proxmox » (le nom de la machine est devant).
- **Requêtes HTTP au téléphone** : la vue « Erreurs 5xx (24 h) » laissait les filtres ouverts. Ils sont repliés, comme dans la vue en direct.
- **CrowdSec au téléphone** : recherche et bouton sur une ligne, exports dans « ⋯ », « Bannir une adresse » moins haut.
- **Flux bloqués** : « En direct » et « Entrants / Sortants » sur la même ligne au téléphone ; la phrase sur la liste de blocage passe dans « En savoir plus ».
- **Un tableau déjà modifié à la main** garde ses anciennes légendes.
- **Coût, menaces** : aucune requête ni donnée en plus.
- **Essai** : `TestLegendesDisentDeQui` refuse une courbe qui ne dit pas de qui elle parle.

## 622. Thème « Leazone » au plus près, icône devant chaque titre, onglets qui ne bougent plus (02/01) **[À valider]**

Cinq retours du 02/01, avec des captures.

**Bases de données : fichiers du système à part**
- Les petites bases posées par le système (`quirks.db` de fwupd, PackageKit, etc.) se répétaient pour chaque machine. Elles passent dans un volet replié « Bases du système », une ligne par fichier avec le nombre de machines.
- Reconnues par leur dossier (`/var/lib/fwupd`, `/var/lib/PackageKit`, `/var/cache`…), jamais par leur nom seul : une base à vous garde sa ligne.

**Onglets à la même place**
- Flux bloqués : les onglets passaient sous les filtres selon la vue. Ils sont maintenant tout en haut, dans les quatre vues.
- Même défaut corrigé dans Fonctions, Utilisateurs, Inventaire, Mises à jour système, Conteneurs et Place à récupérer : ce qui passait au-dessus des onglets va dessous, ou disparaît (chemin en double). CrowdSec au téléphone : l'en-tête tient sur une ligne.
- Cherché en suivant 129 liens d'onglets. Reste : la vue « Débits » du schéma réseau (20 px), et au téléphone quatre pages dont le titre ou les boutons prennent deux lignes.

**Icône devant le titre de chaque page**, dans les neuf thèmes
- Posée par le serveur à l'envoi (`icones_pages.go`) : rien à écrire dans les pages. Par défaut, l'icône de l'entrée du menu ; `iconesPages` en donne une plus juste aux pages de Réglages et aux onglets. Une nouvelle page a donc la sienne d'office.
- Décorative : les lecteurs d'écran ne la lisent pas.

**Thème « Leazone »** : « reprendre un maximum de choses du style de Leazone ». Les huit autres ne changent pas.
- Menu plus serré, une icône à chaque ligne, titres de groupe petits et gris ; boutons et champs à angles de 6 px ; étiquettes rondes ; ligne de titres des tableaux grisée ; icône simple devant le titre d'un bloc ; carré cerné devant celui de la page ; police à chasse fixe Atkinson Hyperlegible Mono (OFL, texte joint).
- **Graphiques** : légende au-dessus (noms seuls), lignes horizontales à valeurs rondes, points seulement là où le curseur passe, bulle au survol avec toutes les valeurs (et le total si les aires sont empilées), flèches gauche et droite au clavier, tableau « Voir les valeurs » sous la courbe.
- Gardé de Mirador : zoom, seuil, bandes d'alertes, comparaison d'une semaine, exports.

**Choix** : réécrit d'après le rendu de Leazone (même auteur), sans reprendre ses composants React : aucune bibliothèque en plus. Le style des graphiques dépend d'une seule variable, `--courbe-bulle`.

**Pas repris** : la recherche et le choix du thème en barre du haut, la page de connexion (le thème est propre au compte) et le logo.

**Limites** : au-delà de 10 courbes, la bulle montre les 10 plus hautes et le nombre des autres ; le tableau les a toutes. Le bord des champs reste plus foncé que dans Leazone, pour rester lisible (3 pour 1).

**Menaces** : rien de nouveau. Noms et valeurs des courbes sont écrits comme du texte, jamais comme du HTML ; l'icône vient d'une liste fermée. Aucune donnée ni requête en plus.

**Coût** : 0,04 ms par page pour l'icône. Une fois compressés : script des courbes +2,7 Ko, feuille de style +1,7 Ko. Police : 17 Ko, demandée seulement avec ce thème. Le tableau des valeurs n'est construit qu'à l'ouverture. Rien pour l'agent, aucune migration.

**Tests** : `TestPageBasesFichier`, `TestOngletsFluxEnHaut`, `TestIconesPagesConnues`, `TestIconeDevantLeTitre`, `TestGraduationsLeazone`, `TestCourbesLeazone`. 62 pages contrôlées par script (débordement, icône, titre) à 390, 768, 1024 et 1400 px avec « Leazone », et au téléphone avec sept autres thèmes ; six pages regardées dans les neuf thèmes, de jour et de nuit ; impression, contraste élevé, clavier, axe-core avec ce thème.

## 623. Thème « Leazone » : titres de colonnes écrits par-dessus les alertes (02/01) **[À valider]**

Retour du 02/01, avec une capture, sur la 0.67.0 (§ 622).

- **Défaut** : dans Alertes, les titres « Alerte », « 6 dernières heures », « Depuis » s'écrivaient une seconde fois, coupés, derrière le nom de la machine. Ce sont les titres sans hauteur de chaque groupe, gardés pour les lecteurs d'écran. Le réglage des tableaux du thème passait devant.
- **Correction** : ce réglage n'a plus de priorité (`:where`), un tableau qui a ses propres titres garde les siens.
- **Cherché ailleurs** : 78 pages comparées, élément par élément, entre « Classique » et « Leazone » à 390, 768, 1024 et 1400 px. Seules les deux vues des alertes étaient touchées. Les huit autres thèmes n'ont pas le défaut.
- **Aussi** : titres de colonnes un peu plus petits sur tablette ; coins arrondis de la ligne de titres des alertes. Un tableau de bord avait deux icônes devant son titre (la sienne et celle de la page), dans les neuf thèmes : il garde la sienne.
- **Coût, menaces** : rien de nouveau. **Tests** : `TestTitresCachesDesGroupesAlertes`, `TestIconeDevantLeTitre`.

## 624. Cinq petits défauts d'affichage (02/01) **[À valider]**

Trouvés en regardant les vues que les contrôles des § 622 et 623 n'avaient pas couvertes : menu réduit ou en haut, écran mural, tablette, téléphone, graphique en grand, comparaison de semaines.

- **Graphiques au téléphone** (neuf thèmes) : le bouton « ⋯ » a la même hauteur que « Agrandir », 36 px au lieu de 28.
- **Graphiques des tableaux de bord** : l'icône est au milieu de son titre, à 8 px de lui. Elle était 4 px trop haut avec « Leazone ».
- **Bulle du thème « Leazone »** : sans mesure à cet instant, « pas de mesure » au lieu de « — » à côté du trait de couleur. Aucune mesure sur toutes les courbes empilées : plus de « 0 au total ».
- **Schéma réseau** : les onglets passent juste sous le titre, les chiffres dessous. Ils descendaient de 20 px sur la vue « Débits », dont les chiffres prennent deux lignes.
- **Silences et maintenances, en anglais** : pour ne pas réunir les coupures de courant, on écrit « none », comme le dit maintenant l'aide. Avant, seul le mot français « aucune » marchait, « none » était refusé. Une seule forme en base (« aucune »), montrée dans la langue de la page ; rien à refaire pour qui l'a déjà réglé.

**Coût, menaces** : rien de nouveau, aucune donnée ni requête en plus. **Tests** : `TestOngletsSchemaSousLeTitre`, `TestBulleSansMesure`, `TestAucuneRegleCourantAnglais`.

## 625. Revue complète : stabilité, performances, sécurité (02/01) **[À valider]**

Demandes du 02/01 : une revue complète (40 défauts, dont 3 graves), puis « corrige tout et vérifie ce que tu n'as pas pu vérifier ». Aucune faille trouvée pour entrer sans compte, dépasser ses droits ou lancer une commande sur une machine.

**Les 3 graves**
- **Disque plein puis redémarrage** : le serveur ne démarrait plus. Il démarre avec les règles déjà en base et les alertes partent (SQLite en mode exclusif, sans fichier partagé).
- **Mail piégé** : 29 Ko envoyés à la boîte des rapports DMARC prenaient jusqu'à 1 Go de mémoire. Chaque morceau de XML, les attributs, les en-têtes et les parties d'un mail sont bornés.
- **Gros parc** : l'historique des tâches était relu en entier à chaque page. Une petite lecture par tâche ; la fiche d'une machine ne lit que les siennes.

**Alertes**
- File d'envoi à part : un canal muet ne retarde plus les autres, un message de sécurité n'est ni perdu ni répété.
- **Heure du serveur** (`internal/server/heuresure`) : un bond de plus d'une heure en avant n'est accepté que si deux machines le confirment, ou si aucune ne dit le contraire pendant 30 min. Rien n'est effacé pendant 24 h ensuite. Un recul n'arrête plus les règles ni les sauvegardes.
- Pare-feu : plus de fausse alerte « ACCEPT » avec une très longue liste nftables. Plus de 2 000 conteneurs : leurs alertes restent regroupées.

**mirador-blocage, version 7**
- Les réponses à ce que le VPS demande lui-même passent. L'adresse bloquée ne peut rien ouvrir, et ses connexions en cours sont coupées.
- Les adresses publiques de Mirador ne peuvent plus être bloquées.

**Connexion et droits**
- Connexion unique avec un fournisseur d'un autre domaine : elle aboutit (retour par la page relais du § 34.5, tout revérifié au second passage). Changer ce réglage ferme les sessions concernées.
- « Lecture seule » : les expressions de masquage ne sont plus lisibles, même dans l'audit déjà écrit.
- Exports : une formule cachée au milieu d'une case est neutralisée partout.

**Interface**
- Une mise à jour en fond ne fait plus perdre un code 2FA, une recherche ni un texte sélectionné.
- Alertes et Requêtes HTTP ouvertes longtemps : plus de mémoire perdue ni de dessin sans fin.
- Écran mural et page de statut : rechargés seuls après une mise à jour. Notification touchée : aucune fenêtre ouverte n'est remplacée.

**Agents et collecteur**
- Assistant root : relevé écrit avant SMART et les datastores PBS, puis complété ; SMART a 90 s en tout.
- Agent : bus système muet, saut d'heure, disque plein, baux Kea, arrêt sans serveur, ligne vide « \r\n » dans un journal web. Mise à jour ratée : l'ancien agent repart.
- Collecteur : appareils UniFi du même nom, site UniFi en erreur, version ESXi, réponse VMware piégée. Pangolin et VMware : plus de lecture sans fin.

**Trouvés en vérifiant le reste**
- Serveur tué pendant la copie d'avant migration : 5 relances sur 30 refusaient de démarrer. La copie est écrite à côté puis renommée, et une copie de moins de 10 min sert encore.
- Cybersécurité : un rapport mensuel n'est plus figé quand une lecture a échoué, la chronologie dit quand elle est coupée, trois chiffres étaient faux.

**Gros parc**
- Au-delà de 300 lignes (Tâches, Conteneurs, Disponibilité) : les 200 premières et toutes celles à problème, puis « Tout afficher ». Comptes, recherche et filtres portent sur toute la liste. En dessous, rien ne change.
- Migration 0094 : index courts pour les alertes et les changements. Celui de l'audit ne range que deux actions : un index complet aurait pris 25 Mo et une écriture par ligne.
- Classements du trafic web de 7 et 30 jours gardés 5 min (les agents les envoient une fois par heure) ; périmètre du compte dans la clé.

**Menaces**
- mirador-blocage suit les connexions : une adresse bloquée n'obtient que les réponses à une demande du VPS. Limite : un échange UDP que le VPS relance lui-même passe.
- Heure : il faut que deux machines au moins donnent la nouvelle heure, et nettement plus que celles qui donnent l'ancienne. Un parc de deux machines, toutes deux piratées, pourrait donc faire accepter une heure fausse. Rien n'est effacé pendant 24 h et un message part.
- Page relais de la connexion unique : elle ne reprend que trois paramètres connus et n'est pas gardée par le navigateur ; l'état est toujours lié au cookie du navigateur et ne sert qu'une fois.
- Le cache des classements ne sert jamais le périmètre d'un autre compte, et il est vidé quand des adresses sont masquées.

**Coût** : serveur : 1 Mo au plus pour les classements, 8 Mo d'index sur une base d'un million de lignes d'audit et 51 000 alertes (rien de visible sur un petit parc). Agent : rien. Mesures dans `PROGRES.md`.

**Tests** : essais ajoutés pour chaque point, dont `TestHeureDuServeurFausse`, `TestCopieCoupeeAvantMigration`, `TestRapportPasFigeSurUneLectureRatee`, `TestMigrationIndexGrosParc`. Essais au hasard (fuzz) sur NetFlow, syslog, DHCP, réception des mesures et journaux. Services simulés muets, lents, coupés ou piégés (22 sortes). Connexion unique entre deux domaines dans les trois navigateurs.

**Pas vérifiable ici** : un vrai Windows, un vrai FreeBSD, de vrais Pangolin, vCenter, PBS, CrowdSec et mailcow, une vraie notification sur un téléphone. Plusieurs jours de marche d'affilée.

**Choix gardé** : retirer Pangolin ne demande pas de code 2FA, comme Messagerie et CrowdSec.

## 626. Page Sauvegardes : doublons, VM supprimées, tailles justes, suivi groupé (02/01) **[À valider]**

Demandes du 02/01, capture à l'appui : « Que pourrait-on améliorer ici ? » puis « Fais les 7 » ; ensuite « Et ceci je ne sais pas ce que c'est » (`proxmox-backup-daily-update`) et « J'ai des VMs supprimées qui apparaissent encore ».

**Sauvegardes détectées** (`sauvegardes_proposees.go`)
- **Doublons** : une sauvegarde Proxmox vers un PBS est vue deux fois. La copie reçue par PBS est rangée sous « Déjà couvertes par une sauvegarde suivie » si sa VM est dans une sauvegarde Proxmox suivie et qu'elle est arrivée pendant une de ses exécutions (5 min de marge). Elle reste proposée si elle est en échec ou arrêtée alors que Proxmox dit « réussi », ou si deux VM du parc ont ce numéro. Un `vzdump 101` lancé à part, vieux de plus de 36 h, est rangé aussi si la sauvegarde suivie a réussi depuis.
- **VM supprimées** : le contrôle du § 238 ne regardait que PBS. Il regarde aussi `vzdump 109` : un Proxmox ne sauvegarde que ses VM et celles de son cluster. Liste de VM pas lue : rien n'est caché.
- **Noms** : « CT 200 · dns » et « Datastore principal », à la place de « backup principal:ct-200 ». Le nom technique reste la clé.
- **Tâches du système** : `proxmox-backup-daily-update` (recherche des mises à jour de PBS) et `dpkg-db-backup` ne sont plus prises pour des sauvegardes.
- **Plusieurs à la fois** : cases à cocher, « Suivre la sélection » (200 au plus). Réglages de départ : chaque jour, 2 h de marge ; selon le timer pour systemd. « Ignorer » passe dans « ⋯ ».

**Sauvegardes suivies**
- **Taille** : envoyé / total, par VM et en tout (« 8,7 Go / 69,6 Go »). L'agent lit dans le journal vzdump la part déjà présente sur PBS. Deux séries de plus par VM : `mirador_tache_vm_envoye_octets`, `mirador_tache_vm_total_octets`. L'alerte « Taille en baisse » compare maintenant la taille de la VM sur PBS : avant, la quantité lue, qui change d'un jour à l'autre, la faisait partir à tort.
- **Détail par VM** : sur toute la largeur, sous la ligne, en colonnes, échecs en premier. Il suit sa ligne au tri et au filtre (`data-suite`).
- **Carrés de l'historique** : un clic, un doigt ou Entrée donne la date, la durée et la raison (« bien plus long que d'habitude »). Aussi dans Tâches et sur la fiche d'une machine.

**Coût** : agent : rien de plus à lire, le journal l'était déjà. Serveur : une lecture en moins pour le suivi, 17 ms pour 2 000 VM (mesures dans `PROGRES.md`).

**Menaces** : le suivi groupé n'accepte que des tâches vraiment détectées, réservé aux administrateurs, une ligne d'audit par tâche. Aucune sauvegarde cachée en silence : les listes « déjà couvertes », « masquées » et « ignorées » restent affichées avec leur nombre.

**Écarté** : demander à l'API de PBS la taille après déduplication : il faudrait un jeton.

**Tests** : `TestTailleEnvoyee`, `TestCouvertePar`, `TestInviteSupprime`, `TestPageSauvegardes626`, `TestFriseRaisonOrange`, `TestTriAvecLigneDeDetail`. Sauvegardes vers un PBS : lignes relevées par l'utilisateur sur un vrai nœud le 02/01, lues correctement et ajoutées à `TestTailleEnvoyee`. Vers un dossier : journaux d'exemple seulement.

## 627. Sauvegardes : vérification et élagage des datastores PBS (02/01) **[Validé le 02/01]**

Demande du 02/01 : « Dans la partie sauvegarde tu peux rajouter le pruning, les verifs ? ». L'agent lisait déjà ces tâches ; Sauvegardes ne montrait que la date de la dernière vérification et du dernier nettoyage.

- **Colonne « Élagage (prune) »** dans le tableau du stockage. Aucun élagage vu : un tiret, pas une alerte, car Proxmox VE peut supprimer lui-même les vieilles copies.
- **Bloc « Entretien des datastores »** (`entretien_pbs.go`) : une ligne par travail (vérification, élagage, nettoyage) avec dernier passage, durée, résultat, historique et « Voir l'erreur ». Problèmes en premier.
- **Copies abîmées** : si une vérification échoue, les VM touchées sont nommées, avec le nombre de copies.
- **« Suivre »** : alerte si le travail échoue ou ne tourne plus. Rythme proposé d'après l'historique : jour, semaine ou mois.
- **Élagages VM par VM** (lancés par Proxmox VE après chaque sauvegarde) : une seule ligne par datastore, chiffres additionnés sur le dernier passage (36 h).
- **Travail disparu** : trop vieux alors qu'un autre du même genre tourne sur le même datastore, il n'est plus montré. Une vérification lancée à la main puis refaite non plus.
- **Trop ancien** : vérification et élagage après 35 jours, nettoyage après 8 jours. L'élagage compte aussi dans la pastille de l'onglet et le rapport de la semaine.
- **Onglet Sauvegardes** : une ligne de rappel avec l'état des trois, et un lien.
- **Nettoyage** : nommé « Nettoyage (garbage collector) », « Nettoyage (GC) » en titre de colonne. Demande du 02/01 « Ajoute le garbage collector aussi » : il était là, mais pas reconnu sous « Nettoyage ».
- **Chiffres de PBS** : « 345,6 Go (7,39 %) » au lieu de « 345.6 GiB (7.39%) », aussi dans Tâches planifiées.
- **Impression** : en « Ardoise » de nuit, les titres de colonnes sortaient en gris pâle sur toutes les pages ; corrigé.

**Coût** : aucune lecture de plus, ni sur l'agent ni sur le serveur : tout est tiré de ce que la page lisait déjà (mesures dans `PROGRES.md`).

**Menaces** : lecture seule, Mirador ne lance ni vérification ni élagage. Les noms viennent de l'agent et passent par l'échappement des pages. « Suivre » est réservé aux administrateurs et noté dans l'audit, comme avant.

**Écarté** : l'état de vérification de chaque copie, VM par VM. Il faudrait ouvrir un fichier par copie sur le serveur PBS à chaque passage.

**Tests** : `TestEntretiensPBS`, `TestPageEntretien`, `TestReglageEntretien`, `TestValeurPBS`.

## 628. Sauvegardes d'un NAS Synology : Hyper Backup et Active Backup (02/01) **[À valider]**

Demandes du 02/01 : « Tu peux rajouter Hyper Backup et Active Backup de Synology ? », puis « Regarde ici https://github.com/prohand/gladys-synology ». La connexion à DSM et la liste des API viennent de ce dépôt (même auteur), réécrites en Go.

- **Où** : page du collecteur, bloc « Serveurs de sauvegarde », à côté de Veeam et Commvault (§ 257). Port 5001 ajouté s'il manque.
- **Lu** : pour chaque tâche, dernier résultat, début, fin, prochaine heure. Hyper Backup : versions gardées. Active Backup : machines réussies, erreurs, avertissements, taille envoyée.
- **Résultats** : réussie ; « Échec partiel » (code 2) ; échec ou sauvegarde annulée (code 1).
- **Affichage** : pages Sauvegardes et Intégrations, et alertes des tâches suivies, comme les autres outils.
- **Un outil sur deux ne répond pas** : l'autre est quand même lu, et la cause est affichée.
- **Ancien collecteur** : le NAS n'est ni proposé ni envoyé (capacité `sauv-synology`).
- **Colonnes de Sauvegardes** : le champ « Filtrer ce tableau » faisait double emploi avec la recherche à partir de six lignes ; retiré.

**Coût** : collecteur seulement, toutes les 5 minutes. Par relevé : une demande pour Active Backup, et pour Hyper Backup une, plus une par tâche ; API relues toutes les heures, versions comptées après une nouvelle sauvegarde ou 6 h (mesures dans `PROGRES.md`).

**Menaces**
- **Compte administrateur** : DSM ne montre ces outils qu'au groupe « administrators ». Un vol de ce mot de passe serait grave. L'aide demande un compte réservé à Mirador, sans accès aux dossiers ni aux applications.
- **Secrets** : mot de passe et clé 2FA chiffrés sur le serveur, jamais réaffichés ni notés dans l'audit. Le collecteur les reçoit en clair, comme ceux de Veeam. Changer d'adresse, d'utilisateur ou d'empreinte oblige à les ressaisir.
- **Clé 2FA au même endroit que le mot de passe** : elle ne protège donc pas d'un vol sur le serveur ou le collecteur, seulement d'un mot de passe trouvé ailleurs.
- **Lecture seule** : le collecteur n'appelle que des lectures, sur le LAN, en `https`, certificat épinglé. Les secrets partent dans le corps de la demande, pas dans l'adresse, pour ne pas finir dans un journal.
- **Blocage par le NAS** : pause de 30 minutes dès le deuxième refus de suite.
- **Réponses du NAS** : tailles et nombres bornés, essais au hasard (fuzz).

**Écarté** : « Active Backup for Microsoft 365 » et « Google Workspace », la place des destinations d'Hyper Backup, la lecture en SSH.

**Pas vérifiable ici** : aucun vrai NAS. Synology ne documente pas ces API ; les réponses d'exemple suivent gladys-synology et des projets publics. Le format des dates d'Hyper Backup est à confirmer.

**Tests** : `TestSynology`, `TestSynologyConnexionRefusee`, `TestSynology2FA`, `TestSynologyUnSeulOutil`, `TestSynologySeries`, `TestDateEtFuseauDSM`, `FuzzSynology`, `TestSynologyInterface`, `TestSynologyCollecteur`, `TestCalculerPartielSynology`.

## 629. Certificats à vérifier : panne de Cert Spotter (02/01) **[À valider]**

Capture du 02/01 : la carte montrait « réponse 503 de Cert Spotter » en orange. Le service extérieur était en panne, rien à faire pour l'utilisateur.

- **Message** : « Cert Spotter est en panne (réponse 503). Mirador réessaie tout seul, rien à faire. », en gris.
- **Orange** seulement si la panne dure : deux jours sans lecture complète, ou quatre essais ratés pour un domaine jamais lu. Même règle pour la pastille de la page Fonctions.
- **Derniers résultats** et leur date : gardés pendant la panne.
- **Nouvel essai** : après 30 minutes, puis le double à chaque fois, 6 heures au plus (avant : 6 heures tout de suite).

**Coût** : deux demandes de plus par domaine le premier jour d'une panne, aucune ensuite.

**Menaces** : un certificat créé pendant la panne est signalé à la première lecture réussie ; le retard est affiché.

**Tests** : `TestTransparence`, `TestCertSpotterEnPanne`.
