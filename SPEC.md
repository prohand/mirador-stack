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

## § 16 à § 450 : dans les archives

- `docs/archives/SPEC-016-150.md`, `docs/archives/SPEC-151-300.md`, `docs/archives/SPEC-301-450.md`.
- Liste de tous les titres : `docs/archives/README.md`. Ces décisions restent valables.

---

## 451. Performances : agent, serveur, collecteur, interface **[Validé le 27/12]**

- **Méthode** : profils CPU et mémoire de chaque programme, puis correction de ce qui coûte vraiment. Mesures sur la machine de test,
  pas sur le VPS.
- **Interface, corrigé** :
  - une courbe n'est plus redemandée chaque minute quand elle n'a pas de nouveau point : au rythme de ses points, 5 min au plus. Quatre
    courbes ouvertes 20 min : 16 demandes au lieu de 80 sur 24 h et 7 j, 40 au lieu de 80 sur 6 h, inchangé sur 1 h ;
  - pastille « dernière donnée il y a… » : elle tient compte de l'écart entre deux points (sur 7 j : 33 min) ;
  - style et scripts servis sans leurs commentaires (retirés au démarrage, le dépôt ne change pas). Première visite, compressé :
    `mirador.css` 116 → 85 Ko, `mirador.js` 90 → 60 Ko, `graphes.js` 18 → 12 Ko. Pas un « minifieur » : le code servi reste lisible ;
  - carte du monde : chaque point est écrit par rapport au précédent, sans perte. « Trafic web » 61 → 43 Ko, « Flux bloqués » 64 → 45 Ko.
- **Serveur, corrigé** :
  - réponse d'une courbe : compresseur partagé avec les pages au lieu d'un neuf (~1 Mio) à chaque fois ; une réservation par série au lieu
    d'une par point ;
  - liste des règles : une définition déjà décodée n'est plus décodée à chaque page (clé = son texte, donc jamais périmée ; 1 024 au plus).
  - Mémoire allouée par l'interface, mêmes 471 requêtes : 1 045 → 809 Mo (−23 %).
- **Agent, corrigé** : `/proc` et `/sys` lus par appels système directs, une lecture de moins par processus, liste des processus sans tri.
  Un cycle : 0,85 → 0,68 ms (−20 %), 704 → 458 allocations.
- **Regardé, laissé tel quel** :
  - collecteur : 1,2 µs par ligne syslog, 0,25 µs par flux NetFlow, 1,4 ms par page Prometheus de 110 Ko, 7 ms par liste UniFi de 1 Mo ;
  - règles d'alerte : 0,20 % d'un cœur pour 179 règles et 50 machines ;
  - calcul des courbes par le moteur PromQL : premier poste du serveur quand on navigue (un tiers du CPU). Une réserve de résultats
    prendrait de la mémoire et devrait tenir compte des droits de chaque compte ; demander moins souvent suffit.
- **Coût** : serveur complet (50 agents, 471 requêtes en 3 min) : 7,2 % d'un cœur avant et après, charge et navigateur compris (ce test ne
  laisse pas de courbes ouvertes, il ne voit donc pas le gain principal) ; mémoire relevée au plus 213 → 210 Mo. Au repos, 30 000 séries :
  0,8 % d'un cœur (avant corrections). Disque et réseau des agents : inchangés.
- **À savoir** : sur 24 h et plus, une alerte nouvelle peut mettre 5 min (au lieu d'une) à se marquer sur une courbe déjà ouverte. La page
  Alertes, elle, ne change pas.
- **Menaces** : aucune nouvelle. Rien n'est gardé d'un compte à l'autre ; la réserve des règles rend une copie, bornée.
- **Tests** : `TestAlleger`, `TestRaccourcirChemin`, `TestCourbeCompresseePartagee`, `TestDefinitionGardee`, `TestLecteur`. Dans un navigateur :
  les 4 355 règles de style sont identiques avant et après, demandes de courbes comptées avec une horloge simulée.

## 452. Navigation et options en double **[Validé le 27/12]**

- **Demande** : « Regarde au niveau navigation si on peut optimiser. Regarde aussi si des options ne sont pas en doublon », puis « Fais tout ».
- **Options, une seule saisie** :
  - **adresse de l'interface** : seulement dans Réglages › Interface. La connexion unique la reprend et affiche l'adresse de retour à déclarer.
    Connexion unique active : la changer demande le code 2FA, même en mode administration, et une adresse inutilisable (vide, avec un
    chemin) est refusée. Deux adresses différentes déjà saisies : la connexion unique **garde la sienne** (elle est déclarée chez le
    fournisseur) ; une case sur sa page la remplace ;
  - **adresses privées** des notifications : une case pour tous les canaux, au lieu d'une pour le webhook et d'une pour ntfy, e-mail et
    heartbeat. Elle est cochée si l'une des deux l'était ; rien ne change avant le prochain « Enregistrer » de la page ;
  - Fonctions › **SNMP, UniFi, Leazone** : cases retirées. Elles cachaient un bloc vide de la page du collecteur, sans arrêter de relevé.
- **Menu, 29 → 26 entrées** :
  - **Flux bloqués** entre dans Réseau (il fallait passer par Tableaux ou la recherche) ;
  - **Éléments** sort : ses listes existent déjà. La page reste, par les étiquettes, Ctrl+K et le bas de Réglages ;
  - **Utilisateurs, Sécurité, Journal d'audit** : Réglages › Accès, avec Connexion unique. « Serveur et accès » devient « Serveur » ;
  - **Alertes** : 4 onglets au lieu de 7. Événements, Incidents, Coupures et Disponibilité sont sous « Historique » ;
  - Réglages › « Sauvegardes » devient **« Sauvegarde de mirador »**, pour ne plus la confondre avec la page Sauvegardes du parc.
- **Suite** (« Tu vois d'autres choses ? », « Fais tout ») :
  - **une sauvegarde à un seul endroit** : une sauvegarde suivie ou détectée n'est plus répétée dans Tâches planifiées ni comptée deux fois
    dans le menu. Tâches montre un lien (« 3 sauvegardes suivies dans la page Sauvegardes ») ; la vue d'ensemble a une ligne pour chacune.
    Module Sauvegardes décoché : elles restent dans Tâches. La fiche d'une machine montre toujours les deux ;
  - **Règles › Modifications** ouvre le journal d'audit filtré sur les règles (mêmes lignes, avec filtres, dates et export). L'ancienne
    adresse y mène aussi ;
  - Réglages › Trafic web : la carte « Module », qui renvoyait seulement à Fonctions, est une ligne en bas de page ;
  - **chemins périmés** : 5 alertes, l'assistant et l'ajout d'une machine citaient d'anciennes places du menu. Les règles déjà en base sont
    corrigées une fois au démarrage, sauf un texte réécrit par l'utilisateur.
- **Gardé** : aucune adresse de page ne change (favoris, liens des messages). Menus personnalisés : ordre et pages masquées gardés, les
  entrées retirées sont ignorées ; un raccourci du bas vers l'une d'elles disparaît (barre par défaut s'il n'en reste aucun). Compte
  « lecture » : « Accès » montre seulement le journal d'audit.
- **Corrigé au passage** : téléphone, page d'un collecteur : 40 px de trop en apparence Terminal ; impression : la seconde rangée
  d'onglets de Réglages ne s'imprime plus.
- **Retour à une version d'avant** : les réglages restent écrits comme avant (adresse aussi dans la connexion unique, choix aussi dans le
  webhook), l'ancienne version les relit.
- **Coût** : aucun relevé ni calcul nouveau ; une lecture de réglage de plus à l'ouverture de deux pages.
- **Menaces** : adresse de retour détournée par une session volée → code 2FA frais, et le fournisseur n'accepte que les adresses
  déclarées. La case unique élargit la permission du webhook aux autres canaux : elle le dit, et reste décochée d'office.
- **Tests** : `TestMenuEntreesRetirees`, `TestReglagesAcces`, `TestOngletsAlertes`, `TestAdresseInterfaceUnique`,
  `TestAdressesPriveesUneCase`, `TestModulesEquipementsRetires`, `TestSauvegardeUnSeulEndroit`, `TestRenvoisUtiles`,
  `TestCheminsDesPages`. 20 pages vérifiées dans les huit apparences à 390, 768, 1024 et 1400 px.

## 453. Nettoyage du code **[Validé le 27/12]**

- **Demande** : « Regarde pour nettoyer et optimiser le code sans rien casser ».
- **Règle suivie** : retirer seulement ce qui est prouvé inutile. Aucun comportement, aucun texte, aucune page ne change.
- **Retiré** :
  - code du serveur jamais appelé : 5 fonctions, un champ, 7 fonctions et 2 morceaux de gabarit, un calcul fait deux fois (schéma) ;
  - 22 fonctions appelées par les tests seulement (textes en français d'office) : rangées dans `francais_test.go`, hors du serveur ;
  - 8 recherches dans une liste écrites à la main : `slices.Contains` ; 2 fonctions recopiées sous un autre nom ;
  - 8 paramètres jamais lus ;
  - 58 règles de style sans élément (anciennes pages).
- **Gardé exprès** : code Windows et FreeBSD (vu comme inutile depuis Linux), fonctions des tests d'autres paquets, petites copies entre
  l'agent et le serveur (l'agent n'importe pas le serveur : il reste petit), traductions d'anciens textes d'alertes (historique).
- **Coût** : rien de mesurable en RAM ni en CPU ; ce gain est au § 451. Le code est plus court d'environ 300 lignes.
- **Menaces** : aucune surface nouvelle.
- **Contrôles** : tous les tests ; recherche de code mort (`deadcode`) vide côté tests ; 92 pages comparées élément par élément (place,
  taille, couleurs) avec l'ancienne et la nouvelle feuille de style, à 390 px de jour et 1400 px de nuit : aucun écart dû au changement.

## 454. Contrôle de stabilité **[Validé le 27/12]**

- **Demande** : « Je veux que ça soit stable ». Aucune fonction ajoutée. Essais avec les vrais programmes (serveur et agent), en HTTPS.
- **Mise à jour depuis la 0.42.1, retour en arrière, nouvelle mise à jour** : pages, menu personnalisé, connexion unique et fonctions
  décochées d'avant repris. Aucune migration de base : le retour en arrière marche avec les mêmes données.
- **Arrêts brutaux** : serveur tué 5 fois, dont une coupure de 33 s où l'agent est tué aussi. Aucun trou de mesure, bases intactes.
- **Disque du serveur plein** 50 s : aucun arrêt, mesures renvoyées par l'agent, reprise sans redémarrage.
- **Charge** : 20 000 pages en trois fois 14 s : mémoire de 134 à 149 Mio, puis 132 au repos ; aucune erreur. 3 500 demandes sur un serveur
  compilé avec la détection des accès concurrents : aucun trouvé.
- **Tests instables** : tous les paquets sauf `server` et `console` lancés trois fois dans le désordre : aucun échec.
- **Corrigé** :
  - disque plein, la connexion répondait « base indisponible » sans rien au journal. Elle dit maintenant quoi faire, et l'erreur est au
    journal. Elle reste refusée : un code 2FA qui n'est pas noté pourrait servir deux fois ;
  - Connexion unique qui garde une adresse d'avant : la page disait aussi, à tort, que l'adresse venait de Réglages › Interface.
- **Coût** : aucun. **Menaces** : l'état « disque plein » n'est dit qu'après le bon mot de passe ou une signature de passkey juste.
- **Tests** : `TestConnexionDisquePlein`, `TestAdresseInterfaceUnique`.
- **Pas essayé** : le collecteur (son code ne change pas), un vrai VPS, plusieurs jours de marche.

## 455. Liste de blocage : page plus soignée (demande du 27/12) **[Fait, validé le 27/12]**

- **Demande** : « améliorer la vue de liste de blocage pour que cela soit plus stylé ». Aucune règle de blocage ne change.
- **Avant** : une seule longue carte, tout au même niveau, beaucoup de texte.
- **Fait** :
  - en haut : état (vert : publiée, orange : illisible), recherche d'une adresse, puis cinq chiffres : adresses et plages bloquées, à
    confirmer, lecteurs à jour, paquets bloqués en 30 jours ;
  - résultat de la recherche coloré : orange si bloquée, vert si protégée ou pas bloquée ;
  - une carte par sujet : plages, adresses, « Qui lit la liste » (une tuile par lecteur) ;
  - barre fine sous chaque nombre de blocages : part du plus bloqué de la liste ;
  - groupes par hébergeur : pays, nombre d'adresses et total sur une ligne ; choix « Par hébergeur / Liste simple » en haut ;
  - lignes cochées surlignées, nombre de cochées, et les boutons suivent la page tant qu'une case est cochée ;
  - publiées, protégées, réglages et mode d'emploi : repliés en bas.
- **Choix** : barres en SVG dans la page (la CSP interdit le style dans le HTML) ; aucune couleur en dur ; pas de nouvelle page.
- **Coût** : aucune lecture de plus. Page de 120 lignes : 4,8 → 5,4 ms ; 75 → 102 Kio avant compression.
- **Menaces** : rien de nouveau : mêmes boutons, mêmes droits. Un compte en lecture n'a ni case ni bouton. Une ligne cachée par le filtre
  reste décochée, et le compteur le dit.
- **Contrôles** : 8 apparences, jour et nuit, 390, 768, 1024 et 1400 px : aucun débordement, aucun texte sous 4,5:1 ; clavier, impression,
  contraste élevé, anglais.
- **Tests** : `TestPageBlocage`, `TestPartsBlocage`. **À mettre à jour** : le serveur seulement.

## 456. Trafic web : courbe « Temps de réponse » plus lisible (demande du 27/12) **[Fait, validé le 27/12]**

- **Retour** (capture) : peu de requêtes, donc de longues diagonales en pointillé de 5 à 440 ms. On croit à une lente montée ; il n'y avait
  en fait aucune requête.
- **Fait** :
  - trois instants de suite sans requête, ou plus : zone grise « aucune requête », sans trait. Un ou deux : pointillé, comme avant ;
  - une mesure seule entre deux zones reste visible (un point), aussi sur téléphone ;
  - surface colorée entre la médiane et le p95 ;
  - la valeur la plus haute est écrite sur la courbe (suit le zoom) ;
  - à côté de l'heure : requêtes par minute. Un p95 sur trois requêtes ne vaut pas grand-chose, on le voit maintenant.
- **Écarté** : regrouper les minutes peu chargées (les points ne seraient plus ceux de la courbe des requêtes, juste au-dessus).
- **Coût** : aucune lecture de plus, le nombre vient des mêmes données ; moins de 1 Kio par page.
- **Menaces** : aucune donnée nouvelle.
- **Contrôles** : données de la capture rejouées, et un trafic continu ; jour et nuit, 390, 768 et 1400 px ; textes de la courbe à 4,5:1 au
  moins dans les 8 apparences.
- **Tests** : `TestCourbeTempsNombre`, `TestCourbeCalme`. **À mettre à jour** : le serveur seulement.

## 457. Même style soigné sur toutes les pages (demande du 27/12) **[Fait, validé le 27/12]**

- **Demande** : « Tu peux faire plus classe ? Regarde aussi sur d'autres pages ».
- **Constat** (30 pages regardées côte à côte) : les chiffres du haut avaient cinq styles différents, avec un trait de couleur qui suivait
  l'arrondi des cases ; émojis dans les onglets de Flux bloqués.
- **Fait** :
  - un seul **bandeau de chiffres** partout : une surface, des filets fins, le nom au-dessus du chiffre. Pages : Vue d'ensemble, Machines,
    fiche d'une machine, Mises à jour (système, agents, serveur), Tâches, Sauvegardes, Bases, Cybersécurité, Flux bloqués, Trafic web, Bande
    passante, sous-réseaux et applications ;
  - un **voyant** devant le nom à la place du trait : allumé avec un halo (rouge, orange, bleu, vert), anneau vide quand il n'y a rien ;
  - cartes de machines, d'applications, de bases et d'intégrations : un repère droit et court à hauteur du titre ;
  - **Liste de blocage** : état, courbe des 30 jours et chiffres dans un seul panneau en haut (la courbe était en bas de page) ;
  - onglets de Flux bloqués : icônes dessinées, nombre à confirmer en pastille ;
  - Trafic web : filtres posés sur la page, sans grande carte vide ; flèches de tri plus discrètes ; recherche de Cybersécurité à droite.
- **Choix** : un bloc de style commun à la fin de `mirador.css`, avec l'arrondi et la police de chaque apparence. Téléphone : les
  pastilles sur une ligne restent ; Bases passe à deux cases par ligne.
- **Accessibilité** : option « signes » (✕ et ▲) gardée ; voyants visibles en contraste élevé et à l'impression ; contour au clavier.
- **Coût** : aucune lecture de plus ; feuille de style 115 → 116 Kio compressée.
- **Menaces** : rien de nouveau (apparence seulement).
- **Contrôles** : 15 pages dans les 8 apparences, à 390, 768, 1024, 1200 et 1400 px (720 affichages) : aucun débordement, aucun mot coupé,
  aucun texte des bandeaux sous 4,5:1.
- **Tests** : `TestPageBlocage` complété. **À mettre à jour** : le serveur seulement.

## 458. « Disque plein » : cache S3 du PBS ignoré, disque nommé (retour du 27/12) **[Fait, validé le 27/12]**

- **Retour** (captures) : « 1 machine à regarder : pbs : disque plein dans 28 j ». C'est le cache d'un datastore PBS sur S3, à 48 %. PBS
  remplit ce cache puis le vide lui-même. La prévision avait été retirée le 17/12, mais seulement dans Sauvegardes.
- **Fait** :
  - plus de prévision (place et inodes) pour ce disque : vue d'ensemble, Machines, graphiques « Occupation des systèmes de fichiers »,
    écran mural, bilan de la semaine ;
  - le bandeau nomme le disque : « pbs : disque /mnt/data plein dans 12 j ».
- **Comment** : l'agent dit déjà quel datastore est sur S3, mais pas son chemin. Le serveur prend le disque de la même machine qui a exactement
  la même taille ; s'il y en a plusieurs, celui dont la place libre est la plus proche. `/` garde toujours sa prévision.
- **Limite** : il faut que l'assistant root du PBS voie la ligne `backend … type=s3` (pastille « cache S3 » dans Sauvegardes › Stockage). Un
  cache qui n'est plus dans `datastore.cfg` garde sa prévision.
- **Reste vrai** : le pourcentage est affiché, et les alertes « disque presque plein » marchent aussi pour ce disque.
- **Corrigé au passage** : grand parc (plus de 1 500 disques), un nom de machine avec un point rendait la requête invalide.
- **Coût** : une lecture de plus toutes les 10 minutes, quatre de plus s'il y a un datastore sur S3.
- **Menaces** : au pire, un agent qui ment cache la prévision de ses propres disques ; il pouvait déjà envoyer de fausses mesures.
- **Tests** : `TestPrevisionSansCacheS3`, `TestPaquetsDisquesNomAvecPoint`. **À mettre à jour** : le serveur seulement.

## 459. Une alerte prise en charge ne colore plus la machine (retour du 27/12) **[Validé le 27/12]**

- **Retour** : 19 alertes prises en charge, et presque toutes les machines restent orange dans « Le parc d'un coup d'œil ».
- **Cause** : choix du 15/11 (§ 30), la couleur d'une machine comptait toujours ses alertes prises en charge. Le § 449 n'avait corrigé que
  le bandeau du haut.
- **Fait**, une seule règle pour la vue d'ensemble, la page Machines, la ruche, l'écran mural et le schéma réseau :
  - alertes toutes prises en charge : machine en vert, « En ligne », absente du filtre « Problèmes » ;
  - rien n'est caché : pastille grise « 2 prises en charge » sur la page Machines, nombre au survol dans la vue d'ensemble, bloc « Prises en
    charge » inchangé.
- **Gardé** : une alerte **critique** prise en charge laisse la machine en rouge (§ 449). Muette, mise à jour en échec, disque bientôt plein :
  la couleur reste. Fin de la prise en charge ou « Reprendre » : la couleur revient.
- **Coût** : une requête de plus sur le schéma réseau, seulement s'il y a des alertes ; rien ailleurs. **Menaces** : seul un administrateur
  prend en charge une alerte, et c'est noté au journal d'audit (§ 30) ; 24 h au plus depuis l'interface, ou jusqu'à la fin de l'alerte.
- **Tests** : `TestCouleurSansPrises`, `TestSchemaSansPrises`, `TestBandeauToutAcquitte`. **À mettre à jour** : le serveur seulement.

## 460. Trafic web : « aucune requête » était faux pour un journal sans durée (retour du 27/12) **[Validé le 27/12]**

- **Retour** (capture) : la courbe « Temps de réponse » dit « aucune requête », alors que celle du dessus en montre 5 par minute.
- **Cause** : la zone grise du § 456 ne regardait que les requêtes dont la durée est connue. Un journal sans durée (format « combined » de
  nginx et Apache) compte ses requêtes, mais ne donne pas leur durée.
- **Fait** :
  - zone grise : « requêtes sans durée » s'il y en a eu, « aucune requête » seulement si c'est vrai ;
  - à côté de l'heure : « durée connue : 0,7 sur 6,7 req/min » ;
  - sous la courbe, si moins de 95 % des requêtes ont une durée : la part connue, les machines concernées et un lien vers les sources, où
    le format à coller est donné.
- **Corrigé au passage** : sur 24 h et 7 jours, le nombre de requêtes par minute à côté de l'heure était 600 ou 3 600 fois trop grand. La
  courbe elle-même était juste.
- **Coût** : une lecture de plus, seulement quand on zoome sur cette courbe. **Menaces** : aucune donnée nouvelle.
- **Tests** : `TestCourbeSansDuree`, `TestPhraseSansDuree`, `TestNombreLonguePeriode`. **À mettre à jour** : le serveur seulement.

## 461. Le lieu de la machine remplaçait le nom du site web (retour du 27/12) **[Validé le 27/12]**

- **Retour** (captures) : 80 % des requêtes sans durée, alors qu'aucun journal n'est « sans durée » ; 7 781 lignes lues en une heure sur une
  machine, mais 261 requêtes affichées ; sites nommés d'après des lieux.
- **Cause** : à la réception, le serveur pose le lieu de la machine dans l'étiquette « site » et son groupe dans « groupe ». Il écrasait donc
  le nom du site web. Tous les sites d'une machine devenaient une seule série : un point gardé, les autres perdus. Les requêtes venaient d'un
  site, les durées d'un autre. Seulement si la machine a un lieu dans sa fiche.
- **Même défaut, plus grave**, sur Proxmox Backup : si la machine PBS a un groupe, tous les groupes de sauvegardes (`vm/100`, `ct/105`…)
  devenaient un seul. « Pas de sauvegarde depuis 36 h » pouvait donc rester muette. Et sur les processus : conteneur ou service remplacé.
- **Fait** : ces étiquettes-là, sur ces mesures-là seulement, ne sont plus remplacées. Partout ailleurs, la fiche décide toujours (§ 319).
- **Alerte « ne reçoit plus de requêtes »** : le faux site s'arrête à la mise à jour ; la règle l'ignore (corrigée au démarrage si elle n'a
  pas été modifiée).
- **Part sans durée** (§ 460) : comptée site par site, WebSocket à part ; la machine est nommée même si son journal a deux formats.
- **mailcow** : trois serveurs internes (8081, 9081, 9082) écrivent dans le même journal, sans durée. Les commandes de l'aide les changent
  aussi ; à relancer si elles l'ont déjà été.
- **Historique** : les points perdus ne reviennent pas. Le faux site reste visible sur 24 h puis 7 jours.
- **Coût** : une série par site au lieu d'une par machine, soit ce que prévoyait déjà le § 219 (50 sites par machine au plus) ; aucune mesure
  de plus envoyée par l'agent. **Menaces** : silences, périmètres et exclusions lisent le lieu dans la fiche, pas dans l'étiquette ; une
  machine ne choisit donc toujours pas son lieu.
- **Tests** : `TestEtiquettesPropres`, `TestPhraseSansDuree`, `TestCorrectionTraficWebSilence461`, règles web avec un faux site.
  **À mettre à jour** : le serveur seulement.

## 462. Aide mailcow : garder le réglage après une mise à jour (demande du 27/12) **[Validé le 27/12]**

- **Demande** : ne pas avoir à relancer les commandes du § 446 après une mise à jour de mailcow.
- **Vérifié dans `update.sh`** : il enregistre les changements locaux, puis les fusionne ; en cas de conflit, mailcow gagne. Il lance
  `post_update_hook.sh` à la fin, si ce fichier existe.
- **Fait**, dans l'aide seulement (français et anglais) : ce fichier prêt à copier. Il remet le réglage s'il manque, ne redémarre nginx que
  s'il a changé quelque chose, et ne fait rien si le format ne peut pas être déclaré (sinon nginx ne démarrerait plus).
- **Corrigé** : après une mise à jour, « revenir en arrière » demande `git checkout origin/master -- …`.
- **Coût** : aucun, texte seulement. **Menaces** : fichier créé par l'administrateur sur sa machine ; mirador ne lance rien.
- **Essayé** sur les modèles officiels : réglage effacé, déjà en place, modèle trop changé. En place chez l'utilisateur.

## 463. Trafic web : attente des agents mirador, et ancien faux site (retour du 27/12) **[Validé le 27/12]**

- **Retour** (capture après la 0.44.2) : les sites sont enfin séparés, mais « Temps de réponse p95 : > 30 s » et « − 94 % ».
- **Cause du « > 30 s »** : un agent demande sa configuration, et le serveur garde exprès la demande ouverte 40 s (réponse 304). Quand
  mirador est derrière un proxy lu, ces attentes font plus de 5 % des requêtes : le p95 ne montre qu'elles, et l'alerte « Site web lent » sonne (seconde capture).
- **Fait, dans l'agent** : la durée de cette adresse (`/api/agent/v1/config`) n'est plus comptée, comme un WebSocket. La requête, si.
- **Cause du « − 94 % »** : comparaison avec le faux site d'avant la 0.44.2 (§ 461), qui portait le nom du lieu de la machine.
- **Fait, sur le serveur** : ce faux site n'est plus comparé à la veille, ni annoncé « ne reçoit plus rien ».
- **Part sans durée** (§ 460) : un site dont plus de la moitié des requêtes a une durée n'est plus signalé.
- **Coût** : une comparaison de texte par ligne lue. **Menaces** : un site tiers avec la même adresse n'aurait pas de durée pour elle ; rien
  d'autre ne change.
- **Tests** : `TestAttenteAgentMirador`, `TestTraficWebVeille`, `TestPhraseSansDuree`. **À mettre à jour** : le serveur, et les agents des
  machines qui servent de proxy à mirador.

## 464. Conteneur relancé : l'alerte se ferme tout de suite ; prochain contrôle toujours visible (retour du 27/12) **[Validé le 27/12]**

- **Retour** : « Docker : conteneur arrêté » reste ouverte alors que le conteneur a redémarré et que le contrôle vient d'être fait ; et
  « prochain contrôle » ne s'affiche qu'au survol.
- **Cause** : l'agent met l'état dans une étiquette (`state="exited"`, puis `state="running"`). Au redémarrage, une nouvelle série
  commence ; l'ancienne, à 0, reste lisible 5 min. « Vérifier » n'y changeait rien. Pire : la règle attend 3 min, donc un conteneur
  relancé en 20 s pouvait donner une fausse alerte. À l'inverse, un conteneur arrêté pouvait rester « en marche » 5 min dans Applications.
- **Fait, sur le serveur** : seul l'état le plus récent de chaque conteneur compte (`alertes.ExprConteneurArrete`, `ExprConteneurs`) : règle
  du modèle Docker, assistant de règles, page Conteneurs, compteur du menu, Applications, tableaux livrés. Les règles déjà en base écrites
  avec l'ancienne expression sont corrigées au démarrage ; une règle modifiée par l'utilisateur n'est pas touchée.
- **Fait, dans l'agent** : l'état des conteneurs n'est plus allégé (SPEC § 100). Relancé moins de 2 min après son arrêt, « en marche » ne
  repartait pas tout de suite.
- **« Prochain contrôle »** : toujours visible sous « Depuis », au téléphone aussi (remplace le choix du § 224.5).
- **Écarté** : retirer l'étiquette `state` (tableaux et règles des utilisateurs) ; écrire une fin de série à la réception (retards d'envoi).
- **Pas changé** : l'alerte attend toujours 3 min avant de s'ouvrir ; un conteneur supprimé reste lisible 5 min.
- **Coût** : la règle lit la même mesure trois fois au lieu d'une ; agent : un point par conteneur et par minute. **Menaces** : aucune entrée,
  aucun port ni droit de plus.
- **Tests** : `TestConteneurDernierEtat` (ancienne règle montrée fausse), `TestRegleConteneurArrete`, `TestAllegeurEtatConteneur`.
  **À mettre à jour** : le serveur ; les agents des machines Docker pour le cas « moins de 2 min ».

## 465. Messagerie : « envoi coupé » à tort (retour du 27/12) **[Validé le 27/12]**

- **Retour** (capture) : toutes les boîtes mailcow portent « envoi coupé » en rouge, dont une qui vient d'envoyer 113 messages.
- **Cause** : mirador lit `smtp_access` de la boîte. Dans mailcow, ce droit ne vaut que pour le mot de passe principal ; les mots de passe
  d'application ont les leurs (lu dans son code : `functions.auth.inc.php`).
- **Fait** : la pastille rouge est retirée ; le droit se lit dans la ligne des protocoles (§ 466).
- **Même limite pour l'action « Couper l'envoi »** : elle ne bloque que le mot de passe principal. La confirmation, le résultat et l'aide le
  disent maintenant. L'action elle-même n'a pas changé.
- **Écarté** : lire les mots de passe d'application par l'API, qui rend aussi leur empreinte ; mirador n'a pas à la recevoir.
- **Proposé, pas fait** : « Fermer la boîte » (mailcow : `active` = 2) bloque toute connexion, mots de passe d'application compris ; la boîte
  reçoit toujours.
- **Coût** : aucun, rien de plus n'est lu. **Menaces** : avant, une boîte piratée par un mot de passe d'application semblait coupée.
- **Tests** : `TestPageMail`. **À mettre à jour** : le serveur seulement.

## 466. Messagerie : protocoles de chaque boîte mailcow (demande du 27/12) **[Validé le 27/12]**

- **Demande** (capture d'un autre outil) : « IMAP POP3 SMTP Sieve TLS » sous chaque boîte.
- **Fait** : point vert = ouvert, barré = fermé, pour le mot de passe principal. Une phrase sous le tableau le dit, et rappelle que les mots
  de passe d'application ont leurs propres droits.
- **TLS** : « TLS exigé », « … pour recevoir » ou « … pour envoyer », seulement s'il l'est. Barré, il aurait fait croire à des échanges en clair.
- **Stalwart** : rien, il ne donne pas ces droits.
- **Coût** : aucune lecture de plus (déjà dans la réponse de `mailbox/all`). **Menaces** : aucune donnée secrète, rien d'écrit en base.
- **Tests** : `TestAccesBoite`, `TestPageMail`. **À mettre à jour** : le serveur seulement.

## 467. Affichage parfait au téléphone, à la tablette et au grand écran (demande du 27/12) **[Validé le 28/12]**

- **Demande** : « Je veux que tout soit parfait au niveau affichage sur mobile et sur grand écran ».
- **Méthode** : un navigateur ouvre 435 pages de la démonstration à 360, 390, 768, 1024, 1400, 1920, 2560 et 3840 px, plus un téléphone couché
  (844 × 390). Il mesure ce qui déborde, ce qui est coupé, les mots cassés et les champs trop petits. Pages touchées : aussi dans les huit
  apparences (jour ou nuit), en anglais, imprimées, au clavier et en contraste élevé.
- **Partout** : compte, aides et thème forment un seul bloc en bas du menu. Avant, « Avec aides » était rogné et « Jour / Nuit / Auto » sortait de
  l'écran en 1366 × 768. Au clavier, le lien choisi s'arrête au-dessus du bloc. Menu en haut (réglage) : les entrées passent à la ligne au
  lieu de sortir de l'écran.
- **Téléphone** : plus de débordement (Disponibilité sur 90 jours, Alertes sur 7 jours) ; noms de machines entiers dans Sondes ; « Ctrl + molette »
  caché sur écran tactile ; champ de filtre à 16 px (l'iPhone ne zoome plus) ; adresses coupées après « / », « . » ou « @ ».
- **Tablette** : tableau « Ce que relève ce collecteur » : il défile (des colonnes étaient impossibles à atteindre) ; mots entiers dans Conteneurs,
  Bande passante, Messagerie, Sondes et Sauvegardes ; bouton court « Vérifier » ; colonne « Démarré » des conteneurs cachée (elle reste
  dans la fiche).
- **Grand écran** : colonnes alignées d'un tableau à l'autre (IPAM, Conteneurs par projet) ; liste de la Messagerie plus large dès 1600 px ;
  boutons de titre au bord droit.
- **Ardoise** : les choix trop longs glissent (ils étaient coupés, sans moyen d'y aller). **Terminal** : plus de bouton coupé au milieu d'un mot.
- **Impression d'une page de nuit** : pastilles, jauges et étiquettes aussi en couleurs de jour.
- **Reste tel quel** : le tableau à 9 colonnes « Serveurs Linux » défile dans son cadre à 1400 px ; un chemin ou un jeton très long peut encore
  passer à la ligne au milieu.
- **Coût** : style + 2,7 ko compressés, gardés par le navigateur ; aucune requête, aucun script de plus ; RAM et CPU du serveur inchangés.
  **Menaces** : aucune ; `coupeURL` échappe chaque caractère et n'ajoute que `<wbr>`.
- **Tests** : `TestAffichage467`, `TestCoupeURL`, `TestPageMail`. **À mettre à jour** : le serveur seulement.

## 468. Chasse aux bugs (demande du 27/12) **[Validé le 28/12]**

- **Demande** : « Passe aux bugs, je veux que ça soit parfait ».
- **Méthode** : relecture du serveur, de l'agent, du collecteur et de l'interface ; 6 400 adresses de la démonstration ouvertes en français et en
  anglais ; 435 pages et environ 2 500 clics dans un vrai navigateur ; détecteur de conflits de Go. 31 défauts trouvés et corrigés.
- **Alertes** : après une coupure de courant acquittée, l'extinction du NAS n'ouvre plus une seconde alerte ; mirador redémarré pendant une
  coupure annonce quand même le retour ; une messagerie qui ne répond plus ne ferme plus l'alerte « file d'attente » ou « boîte pleine ».
- **Tunnels Pangolin** : leur état survit au redémarrage de mirador (gardé en base).
- **Consommation** : un serveur éteint garde ses chiffres du mois ; un appareil lu toutes les 15 min n'est plus dit muet ; tout muet = « — »,
  pas « 0 W » ; total partiel = « sans les appareils muets ».
- **IPAM** : une lecture ratée est dite, et ne crée plus de faux « serveur DHCP inconnu » ; deux sites avec le même réseau ne mélangent plus leurs
  plages ; un collecteur renommé garde ses serveurs DHCP connus. Leazone sans VLAN n'est plus pris pour un inconnu.
- **Agent, heure** : chrony sans `rtcsync` ne passe plus pour « pas à l'heure ». Chrony dit lui-même s'il l'est (« leap status » de sa réponse).
- **Agent, clés SSH** : les comptes du système ne prennent plus la place des vrais au-delà de 100 dossiers ; si une borne coupe, la page le dit
  (« trop de comptes ou de clés pour tout lire »). Taille juste pour les certificats RSA.
- **Agent, bases en fichier** : un programme à beaucoup de processus n'arrête plus la recherche ; base partagée par deux conteneurs : plus de
  double ; conteneur recréé : son nom reste ; identifiant sans nom : plus de lien vers une fiche introuvable.
- **Agent, bases sous Docker** : une mesure PostgreSQL à 8 étiquettes était jetée sans rien dire (l'alerte « transaction trop longue » avec elle).
  L'étiquette `server` laisse la place ; si une mesure est quand même perdue, le journal le dit une fois.
- **Agent, secrets dans les logs** : un nom (`default/tls-cert-2024`), une date ou un `file:…` ne sont plus signalés. UUID, base64 et jetons
  le sont toujours.
- **Courbes** : masquer une courbe pendant un filtre ne masque plus les autres ; une courbe masquée le reste après un filtre ; « −7 j » pendant un
  zoom : le double-clic revient à la période entière ; état juste pour les lecteurs d'écran.
- **Divers** : Ctrl+K ne propose plus de page interdite ou vide ; « autres » du Trafic web ne mène plus à une liste vide ; fiche d'un mail : un
  lien sur liste noire n'accuse plus l'adresse de l'expéditeur ; `mirador_certificat_inconnu` ne peut plus être envoyé par une machine.
- **Réglages › Fonctions** : enregistré d'un seul coup, ou pas du tout. Avant, si la base tombait en panne au milieu, le début était gardé.
- **Messagerie muette et mirador redémarré en même temps** : les derniers chiffres (messages en attente, boîtes à 80 % ou plus) sont gardés en
  base ; l'alerte ne se ferme plus. Pareil si seule la liste des boîtes ne répond pas.
- **Mise à jour du serveur depuis l'interface** : abandonnée (copie de la base ratée, délai passé), elle relance le serveur dans tous les cas, avec
  son propre délai. Avant, l'état disait « relancé » sans vérifier et mirador pouvait rester éteint. Retour arrière sans la base d'avant : dit
  dans le message final, au lieu de « base remise ». Après un retour arrière, trois copies de la base au plus restent sur le disque.
- **Import de la configuration** : le même fichier importé deux fois ne double plus les maintenances, inhibitions et dépendances (« déjà là »).
  Un export dont une lecture rate est refusé, au lieu d'être incomplet sans le dire.
- **Laissé** : l'assistant de démarrage enregistre encore étape par étape ; une panne au milieu est dite, et il suffit de recommencer.
- **Coût** : aucune requête réseau de plus. Une ligne en base pour les tunnels et une par messagerie, écrites quand elles changent. **Menaces** : rien de plus n'est
  ouvert ; le nom réservé ferme une porte ; les valeurs qui suivent « token= », « password= »… sont toujours masquées dans les logs, seule
  l'alerte « secret dans les logs » change.
- **Tests** : un par défaut (`revue_468_test.go`, `masque_468_test.go`, et dans les fichiers voisins). Courbes : vérifiées dans Chromium.
  **Pas essayé** : vrai chrony, vrai Leazone, vrai onduleur, Safari et Firefox ; la mise à jour du serveur avec un vrai Docker (Docker simulé).
  **À mettre à jour** : le serveur, les agents, le collecteur, et `mirador-maj-serveur` sur le VPS.

## 469. Moins d'appels à mirador, moins de CPU et de mémoire (demande du 27/12) **[Validé le 28/12]**

- **Demande** : « Regarde si tu peux optimiser la mémoire / le CPU et les appels à mirador sur serveur / agent / collecteur ».
- **Méthode** : profils du serveur sous charge (50 agents et un navigateur, 3 min), puis compte des requêtes que chaque programme fait en une
  heure. Les calculs avaient déjà été revus au § 451 ; ce qui restait à gagner, ce sont les requêtes.
- **Agent, logs** : envoyés toutes les 10 s au lieu de 2, le journal et Docker dans la même requête. Toujours 2 s si une ligne du journal est une
  erreur (ou pire), ou si une page de logs « en direct » est ouverte. C'est le serveur qui le dit, dans sa réponse à chaque envoi
  (`X-Mirador-Logs-Attente`) ; avec un serveur plus ancien, l'agent garde 2 s.
- **Agent et collecteur, connexion** : une seule connexion HTTPS vers le serveur au lieu de trois (métriques, logs, configuration), quatre avec
  NetFlow. Moins de « ping » pour vérifier chaque connexion, et moins de négociations TLS après une coupure.
- **Collecteur** : les relevés de 5 s partent ensemble. Avant, chaque sonde et chaque équipement faisait sa propre requête. Une sonde en échec, un
  équipement injoignable ou « Vérifier maintenant » partent tout de suite.
- **Collecteur, UniFi et Leazone** : la connexion est gardée d'un relevé à l'autre ; avant, elle était refaite dès que le rythme dépassait la
  minute (Leazone : 5 min par défaut, donc à chaque fois).
- **Requêtes par heure, au plus** (calcul, machine qui écrit des logs en continu) :

  | | Avant | Après |
  |---|---|---|
  | Agent avec Docker | 3 860 | 620 |
  | Collecteur, relevés de 50 sondes et 20 équipements à la minute | 4 200 | 720 |

- **Mesures** (machine de test, client compris) : 10 s de logs d'une machine : 3,6 → 0,6 ms et 647 → 118 Ko alloués ; une minute de 50 sondes :
  13 → 0,7 ms et 1 614 → 193 Ko. Une connexion ouverte : 67 Kio (les deux bouts), donc environ 3 Mio de moins sur le serveur pour 50 agents.
  Regrouper un relevé : 0,15 µs. Disque : rien de plus. Serveur complet sous charge : 210 Mo au plus (216 avant), CPU pareil : ce test
  n'envoie pas de petits lots.
- **À savoir** : une ligne ordinaire arrive dans la page Logs en 10 s au plus au lieu de 2 ; les règles d'alerte sur les logs aussi, sauf erreurs.
  « En direct » : les 10 premières secondes, le temps que les agents l'apprennent. Docker ne donne pas de niveau : ses erreurs suivent le rythme
  ordinaire. Coupure de courant : l'agent relit le journal, rien ne se perd ; le collecteur peut perdre 10 s de syslog au lieu de 2.
- **Regardé, laissé tel quel** : calcul des courbes (premier poste du serveur quand on navigue, voir § 451) ; modèles de pages (12 Mo en mémoire,
  déjà partagés entre les pages) ; battement chaque minute (« agent muet » en dépend) ; demande de configuration gardée 45 s (au-delà, des
  proxys coupent).
- **Menaces** : l'attente reçue du serveur est bornée de 2 à 10 s dans l'agent : un serveur compromis ne peut pas retenir les logs. Un envoi
  groupé reste sous 512 Kio non compressés, sauf relevé plus gros à lui seul (limite du serveur : 4 Mio). Aucun port, aucun droit de plus.
- **Tests** : `TestGroupe`, `TestGroupeBorne`, `TestCadence`, `TestLotUrgent`, `TestLogsUneSeuleRequete`, `TestConnexionPartagee`, `TestLogsAttente`,
  `TestRegarde` ; bancs `BenchmarkAppels`, `BenchmarkGroupe`. **Pas essayé** : derrière un vrai proxy d'entreprise, vrai UniFi, vrai Leazone.
  **À mettre à jour** : le serveur d'abord, puis les agents et le collecteur (dans l'autre ordre tout marche, sans le gain sur les logs).

## 470. Page Domaines : à faire, registre, sites, fiche, notes (demande du 28/12) **[Validé le 28/12]**

- **Demande** : « Est-ce que l'on peut ajouter des choses et améliorer la page domaine ? », sept points proposés, « Fais tout ».
- **1. Registre** : bureau d'enregistrement, verrou de transfert, date de création. Alerte critique *DomaineRegistre* (« Domaine peut-être
  transféré ») si le bureau change, si le verrou est retiré, si un transfert est en cours ou si le domaine est suspendu. Lu dans la même réponse
  RDAP que la date d'expiration : aucune demande de plus. Les noms de personnes de la réponse ne sont ni lus ni gardés.
- **2. Adresse des sites** (A et AAAA) : avertissement *DomaineAdresse* quand toutes les adresses d'un site changent, vers une qui n'est à aucune
  de vos machines ni écrite dans « Vu d'Internet ». Un réseau déjà vu (/24 en IPv4, /48 en IPv6) n'est pas un changement : les CDN tournent. La
  première lecture apprend sans rien dire ; une panne du DNS n'est jamais prise pour un changement.
- **3. « À faire »** en haut de page, du plus grave au moins grave : ce que la page Cybersécurité dit des domaines, plus les dates. Cinq points
  montrés, les autres et les conseils facultatifs repliés. SPF, DKIM, DMARC et CAA : la ligne à écrire (nom, type, valeur) avec « Copier », seulement
  quand mirador la connaît. Un point accepté par « C'est voulu » n'y revient pas.
- **4. Fiche par domaine** (`/domains/<domaine>`) : registre, notes, sites, faux mails, chiffrement, CAA, certificats, changements. Un sous-domaine
  mène à la fiche de son domaine ; un nom inconnu : « introuvable ».
- **5. Sites et sous-domaines** : adresse, alias, machine qui la porte, état de la sonde. Un alias vers un nom qui n'existe plus est signalé :
  quelqu'un d'autre peut parfois reprendre ce nom. Noms pris dans les sondes et les certificats publics (si activés), 40 par domaine au plus.
- **6. « Relire maintenant »** : DNS, registres et certificats. Dix minutes au moins entre deux lectures des registres et des certificats.
- **7. Notes** : prix par an, renouvellement automatique ou à la main, qui s'en occupe, texte libre. Somme des prix sous la liste.
- **Limites** : les extensions de pays (`.fr`…) ne montrent pas le verrou, donc rien n'est reproché ; `.eu`, `.de`, `.io`, `.be` n'ont pas de
  registre RDAP public connu (déjà le cas pour l'expiration). Un alias perdu n'est vu que si son nom est dans une sonde ou un certificat.
- **Menaces** : aucun port, aucun nouveau service extérieur. Les réponses du DNS et des registres sont bornées et affichées comme du texte. Les
  noms internes ne sortent pas plus qu'avant : seuls les noms placés sous un domaine suivi sont demandés, au résolveur du serveur. Notes : écrites par un
  administrateur, dans le journal d'audit sans leur contenu, lisibles par les comptes en lecture (la page le dit : pas de mot de passe). Comptes
  limités à un site : page fermée, comme avant. La ligne proposée est à vérifier avant de l'écrire : mirador ne touche jamais au DNS.
- **Coût** : trois questions DNS par nom et par jour. Cas ordinaire (5 domaines, 40 noms) : 6 Ko en base, relus en 0,07 ms chaque minute.
  Pire cas permis (50 domaines, 2 000 noms) : 6 000 questions par jour, 254 Ko en base, 4,8 ms par minute (0,008 % d'un cœur) et 1,2 Mo de mémoire
  le temps de la lecture ; page 11 ms. Disque : une écriture par relecture. Agents et collecteur : rien.
- **Tests** : `TestRegistre`, `TestRegistreChange`, `TestRegistreEnBase`, `TestNotes`, `TestRepartir`, `TestAdressesSites`, `TestBorner`,
  `TestHotesPanne`, `TestAlias`, `TestProposer`, `TestFicheDomaine`, `TestMesureDomaines`, `TestPageCAA`. Interface mesurée dans les huit
  apparences, jour et nuit, à 390 et 1400 px (contraste, débordement), à 768 et 1024 px en Classique ; clavier et impression. **Pas essayé** : vos domaines, un vrai transfert, un vrai
  détournement. **À mettre à jour** : le serveur seulement.

## 471. Domaines : certificats à vérifier, dits clairement (retour du 28/12) **[Validé le 28/12]**

- **Retour** : « Le texte est bizarre ici ? » : la carte « Certificats créés pour vos domaines » disait seulement « Aucun certificat inattendu ».
  On ne savait pas si mirador en avait vu ou pas, et l'explication est cachée en « Sans aides ».
- **Changement** : un seul nom partout, « Certificats à vérifier » (page Domaines, fiche, Réglages › Fonctions, Cybersécurité, état des
  lectures). Carte vide : « Rien à vérifier · aucun certificat pour un nom nouveau, ni d'une autorité nouvelle. Lu il y a 2 h. »
- **Trouvé en même temps, corrigé** : la fiche d'un domaine montrait la dernière lecture, l'erreur et l'attente de **tous** les domaines, donc
  « rien » pour un domaine jamais lu ; la limite de 50 certificats était appliquée avant de garder ceux du domaine, un certificat à vérifier
  pouvait manquer dans sa fiche ; « en attente de première lecture » était caché en « Sans aides ».
- **Menaces** : rien de nouveau n'est lu ni envoyé. **Coût** : aucun, moins de lignes triées pour une fiche.
- **Tests** : `TestCertificatsParDomaine`. **À mettre à jour** : le serveur seulement.

## 472. Domaines : date à la main, « C'est voulu », export (accord du 28/12 : « Fais tout ») **[Validé le 28/12]**

- **Date d'expiration à la main** : `.eu`, `.de`, `.io`, `.be`… ne la donnent pas, donc aucune alerte. Champ « Expire le » dans les notes,
  montré seulement si le registre ne donne rien. Celle du registre passe toujours devant ; celle des notes n'est jamais recopiée comme une
  date lue. Mêmes alertes (30 et 7 jours). Sans date : un conseil le dit, une fois. Migration 0083.
- **« C'est voulu » sur la page Domaines** : point par point (avant : tous les points mail d'un domaine à la fois, et depuis
  Cybersécurité seulement). Même liste que Cybersécurité ; un point accepté seul n'y compte plus.
- **Export / import** : partie « Domaines » (liste et notes). À l'import : domaines ajoutés, jamais retirés ; une note du fichier
  remplace celle du même domaine. Un fichier d'avant est accepté ; un serveur plus ancien refuse le nouveau fichier.
- **Menaces** : écriture réservée aux administrateurs, jeton de formulaire, journal d'audit ; le retour après « C'est voulu » ne mène qu'à
  la page Domaines ; date et noms importés vérifiés comme à la saisie.
- **Coût** : une jointure sur une table de quelques lignes. Page Domaines 2,0 ms avant et après ; fiche 1,7 → 2,2 ms.
- **Tests** : `TestDomaines472`, `TestSuivi`.

## 473. Messagerie, onglet Rapports : vue d'ensemble et lignes DNS (demandes du 28/12) **[Validé le 28/12]**

- **Retours** : boîte lue mais page vide, sans dire pourquoi ; « reprendre des idées de mailcow Logs Viewer » (capture). Organisation
  reprise d'après la capture, aucun code.
- **En haut** : domaines avec des rapports, messages vus, part qui passe DMARC, domaines qui arrêtent les faux mails.
- **À faire** : conseils tirés des rapports, et pour chaque domaine ce que son DNS demande : à cette boîte, ailleurs, ou à personne, avec
  la ligne à copier. La ligne garde tout ce qui est déjà écrit. Rien n'est proposé si la ligne lue est coupée ou écrite deux fois.
- **Boîte sur un autre domaine** : il doit donner son accord (RFC 7489 § 7.1), sinon les rapports ne partent pas. Vérifié une fois par
  jour ; la ligne est donnée.
- **Messages par jour** (vert : passent, rouge : échouent), puis un tableau par domaine, puis le détail comme avant.
- **Boîte** : nombre de messages et de rapports de la dernière lecture ; phrase claire quand aucun rapport n'est arrivé ; « Ne plus lire
  cette boîte » rangé dans ses réglages.
- **Menaces** : les adresses lues dans le DNS ne servent qu'à une question DNS (5 au plus par domaine), jamais à une connexion ; textes
  échappés ; aucune ligne proposée pour une adresse qui demanderait un codage.
- **Coût** : une question DNS par jour et par domaine dont la boîte est ailleurs ; une requête SQL de plus par page. Démonstration
  (180 rapports) : page 3,2 → 4,1 ms sur 30 jours, 2,7 → 3,9 ms sur 90 jours, 35 → 48 Ko. RAM : rien de gardé.
- **Tests** : `TestDemanderRapports`, `TestSansAccord`, `TestDemandesRapports`, `TestPageRapports`, `TestReglagesBoiteRapports`, `TestGarder`.
- **Pas essayé** : une vraie boîte de l'utilisateur.

## 474. Documents : anciennes sections aux archives (accord du 28/12) **[Validé le 28/12]**

- `SPEC.md` faisait 1,6 Mo et `PROGRES.md` 334 Ko, à relire à chaque session. § 16 à 450 et l'avancement d'avant le § 451 sont dans
  `docs/archives/`, mot pour mot (contrôle ligne à ligne : aucune perdue), avec la liste des titres. Reste : 145 Ko et 12 Ko.
- « Prochaine étape » réécrite ; l'ancienne, du 10/12, est aux archives.
- **Coût** : aucun, rien de tout cela n'est dans les programmes.

## 475. Messagerie : vos serveurs vus d'Internet (accord du 28/12 : « Oui », cinq idées reprises de mailcow Logs Viewer) **[Validé le 28/12]**

- **Origine** des § 475 à 478 : les fonctions de mailcow Logs Viewer qui manquaient ici. Idées seulement, aucun code repris.
- **Quels serveurs** : celui de l'adresse écrite dans Messagerie, et ceux que ses domaines annoncent (MX) s'ils sont à vous (même adresse, ou
  adresse publique déclarée). Le relais d'un tiers n'est pas interrogé.
- **Nom inverse** (PTR) de chaque adresse, IPv4 et IPv6 : absent, mène ailleurs, autre nom valable, ou le bon.
- **Adresse web derrière un proxy** (Cloudflare, Pangolin) : si aucun port mail ne répond et qu'aucun domaine n'annonce ce nom, le nom inverse
  n'est pas jugé. Sinon mirador alerterait sur l'adresse du proxy.
- **Certificat** vraiment servi par les ports 25 (STARTTLS), 465 et 993 (587 : § 480) : date de fin, nom, autorité. Montre un Postfix ou un Dovecot pas
  relancé après un renouvellement, ce que le site web ne montre pas.
- **Port muet** : dit « pas de réponse depuis mirador », jamais une alerte (le 25 est souvent fermé en sortie chez les hébergeurs). Ce qui a
  été lu avant reste affiché une semaine.
- **Deux alertes** : *MailNomInverse* ; *MailCertificatExpire*, 14 jours avant la fin, ou au dernier quart pour un certificat de quelques jours.
- **Menaces** : adresses internes refusées au moment de la connexion ; ni compte ni mail envoyé, seulement EHLO et au revoir ; certificat lu
  sans être cru, puis vérifié ; textes du DNS et du certificat coupés à 300 signes et échappés ; dix serveurs au plus, 15 s par port.
- **Coût** : une fois par jour et par serveur, trois connexions et quelques questions DNS ; moins de 1 Ko en base ; RAM : rien de gardé.
  Page État (démonstration) : 1,0 → 1,2 ms, 32 → 34 Ko.
- **Tests** : `TestServeursMail` (faux DNS, vrais échanges TLS et STARTTLS), `TestMailTiers`, règles et séries.
- **Pas essayé** : un vrai serveur de messagerie.

## 476. Rapports DMARC : adresses à ne plus compter (accord du 28/12) **[Validé le 28/12]**

- **Bouton « Ne plus compter »** sur une adresse qui échoue, pour un domaine : liste de diffusion ou transfert connus, que l'on ne peut pas
  corriger. Pourcentage, messages par jour et conseils ne la comptent plus. Elle reste visible à part, avec « Compter à nouveau ».
- **Par adresse IP**, pas par nom : le nom écrit dans un rapport peut être inventé par l'expéditeur.
- **Jamais une de vos machines** : son échec est à corriger. Si une adresse écartée devient la vôtre, elle compte de nouveau.
- **Rien n'est autorisé** : c'est écrit sur la page. Avec « quarantine » ou « reject », ses messages qui échouent sont arrêtés.
- **Menaces** : administrateurs seulement, jeton de formulaire, audit ; adresse déjà vue dans un rapport ; 1 000 au plus.
- **Coût** : une petite table dans la base des rapports, créée au démarrage. Page Rapports : 2,8 → 3,4 ms, 48 → 54 Ko.
- **Tests** : `TestGarder`, `TestMailTiers`.

## 477. Messagerie : ce que les règles de tri ont fait d'un message (accord du 28/12) **[Validé le 28/12]**

- **Sur la page d'un message** : « transféré à », « jeté », « refusé », « réponse d'absence envoyée à », « pas rangé » avec la raison.
- **Défaut corrigé** : un message transféré ou jeté était dit « Livré dans la boîte ».
- **Utile contre le piratage** : une règle de transfert ajoutée par un voleur se voit.
- **D'où** : lignes de Dovecot (mailcow) déjà gardées 7 jours, lues à l'affichage. Rien de plus en base, aucune lecture de plus.
- **Menaces** : seules les lignes « sieve » de Dovecot sont lues, au début du texte ; un nom de dossier piégé ne fait pas croire à un transfert.
- **Coût** : page d'un message 1,7 → 1,9 ms.
- **Tests** : `TestSuites`, `FuzzLireDovecot`, `TestMailTiers`.
- **Pas essayé** : les journaux d'une vraie boîte avec des règles. « Transféré », « jeté » et « pas rangé » : textes retrouvés dans des journaux
  publiés. « Refusé » et « réponse d'absence » : écrits de mémoire, à confirmer ; s'ils diffèrent, rien ne s'affiche.

## 478. Quarantaine : recherche, domaine, tri par score (accord du 28/12) **[Validé le 28/12]**

- **Recherche** (adresse, sujet, numéro), **domaine**, **tri** : récents, score le plus haut, le plus bas.
- **Filtre fait par le serveur** : « Tout cocher » n'emporte jamais une ligne cachée. Après une action, le même filtre revient.
- **Menaces** : textes coupés et échappés ; actions inchangées (administrateurs, code 2FA, audit).
- **Coût** : sur la liste déjà en mémoire, sans nouvelle lecture de mailcow. Page : 0,7 → 0,8 ms, 63 → 64 Ko.
- **Tests** : `TestMailTiers`.

## 479. Messagerie : alerte « nouveau transfert vers l'extérieur » (accord du 28/12 : « Fais tout ») **[Validé le 28/12]**

- **Pourquoi** : après un vol de mot de passe, un pirate ajoute souvent une règle qui lui envoie une copie des mails.
- **Alerte** *MailTransfertNouveau* (avertissement, 24 h) : une boîte se met à transférer vers une adresse jamais vue, hors de vos domaines.
- **Une semaine d'apprentissage** par serveur, sans alerte. Ensuite, chaque couple boîte et adresse n'alerte qu'une fois.
- **Onglet Protection** : boîte, adresse, nombre, premier et dernier, pastille « nouveau », 90 jours.
- **D'où** : lignes « forwarded to » de Dovecot, déjà lues (mailcow). Stalwart ne les donne pas.
- **Limites** : vu au premier mail transféré, pas à la création de la règle ; un alias de mailcow vers l'extérieur n'est pas une règle de tri ; un
  transfert ajouté pendant la première semaine ne prévient pas, mais il est dans le tableau.
- **Menaces** : textes coupés, échappés ; une boîte qui crée des milliers de règles ne remplit pas la base (5 000 lignes au plus, 400 jours).
- **Coût** : une petite table, une écriture par mail transféré, une question SQL par minute. Page Protection (démonstration) : 2,5 ms.
- **Tests** : `TestTransferts`, `TestMailTiers`, règles et séries. **Pas essayé** : une vraie règle de transfert.

## 480. Messagerie : port 587 et adresse qui envoie vraiment (accord du 28/12) **[Validé le 28/12]**

- **Port 587** : certificat vérifié comme les autres (STARTTLS). Même alerte *MailCertificatExpire*.
- **Adresse d'envoi** : elle peut être différente de celle du nom du serveur (proxy, plusieurs adresses). mirador la prend dans les rapports DMARC
  de la semaine, puis vérifie son nom inverse. Un nom valable suffit. Même alerte *MailNomInverse*.
- **Seulement vos adresses** : un rapport peut être inventé, une adresse inconnue n'est ni interrogée ni affichée.
- **Coût** : une connexion de plus par serveur et par jour ; une ou deux questions DNS par adresse et par jour, 20 adresses au plus.
- **Tests** : `TestServeursMail`, `TestEnvoi`, `TestGarder`. **Pas essayé** : un vrai port 587, de vrais rapports.

## 481. Messagerie : réglage automatique des logiciels (accord du 28/12) **[Validé le 28/12]**

- **`autoconfig.` et `autodiscover.`** de chaque domaine qui reçoit ses mails chez vous : en place, ailleurs ou absent, avec la ligne CNAME à copier.
  `autodiscover` accepté aussi par une ligne SRV.
- **Facultatif** : jamais d'alerte, pas dans « À faire ».
- **DNS seulement** : les sites ne sont pas ouverts, le certificat de ces noms n'est pas vérifié ; la page le rappelle.
- **Menaces** : réponses du DNS coupées et échappées ; une adresse interne est dite « pas vérifié ».
- **Coût** : deux ou trois questions DNS par domaine et par jour. Page État (démonstration) : 1,1 ms, 36 Ko.
- **Tests** : `TestReglageAuto`, `TestMailTiers`. **Pas essayé** : Outlook, Thunderbird, un téléphone.

## 482. Messagerie : graphiques (demande du 28/12) **[Validé le 28/12]**

- **Onglet « Graphiques »**, sur 24 heures, 7 ou 30 jours (selon la durée gardée) : messages reçus, envoyés, internes ; indésirables et refusés ;
  mots de passe refusés ; délai de livraison (médiane et 95 %) ; file d'attente ; boîtes les plus pleines ; principaux correspondants.
- **Barres** pour ce qui se compte, courbes pour ce qui se mesure. Ajoutées à `graphes.js` : survol, zoom, plein écran, PNG et CSV comme ailleurs.
- **Les mêmes nombres en tableau**, pour le lecteur d'écran et l'impression.
- **Couleurs** : trois couleurs vérifiées par calcul, de jour et de nuit, pour les personnes qui voient mal les couleurs. Orange et rouge gardés
  pour les indésirables et les refus.
- **Axe des jours** : quand un jour avait deux repères, son nom était écrit deux fois ; l'heure est au second. Vaut pour toutes les courbes.
- **Pas compté** : les refus faits avant l'analyse (onglet Protection). Après un changement d'heure, les barres d'avant sont décalées d'une heure.
- **Menaces** : administrateurs seulement, page et données ; adresses des boîtes échappées dans la question aux métriques.
- **Coût** : rien de plus en base ; calculé à l'ouverture, puis toutes les 5 minutes si la page est visible. Démonstration : 3,1 à 4,9 ms, 45 Ko.
  Pire cas (200 000 messages, 30 jours) : 0,5 s ; 7 jours : 0,15 s. RAM : rien de gardé.
- **Tests** : `TestGraphiques`, `TestMailTiers`. **Pas essayé** : Safari, Firefox, un an de vrais relevés.

## 483. Messagerie : bloquer depuis le graphique, et plusieurs à la fois (accord du 28/12) **[Validé le 28/12]**

- **Onglet Graphiques** : sous « Mots de passe refusés », les cinq adresses les plus insistantes de la période, avec « Bloquer ». Après, retour
  au même onglet, sur la même période.
- **Onglet Protection** : cases à cocher dans « Mots de passe refusés » et « Refusés dès l'entrée », et « Bloquer dans mailcow » ou « dans Stalwart » (100 au plus).
- **Vos adresses** : « à vous » à la place du bouton. Avant : celles des machines et la vôtre étaient refusées ; en plus : celles écrites dans
  « Vu d'Internet ». Si une seule adresse choisie est à vous, rien n'est bloqué.
- **Portée, écrite sur la page et dans la confirmation** (demande du 28/12) : fait par mailcow ou Stalwart, pour ce serveur de messagerie
  seulement ; vos autres machines ne bloquent pas l'adresse.
- **Pas de blocage automatique par mirador** : mailcow le fait déjà ; un utilisateur qui se trompe de mot de passe serait enfermé dehors.
- **Menaces** : rien de nouveau. Clé d'écriture, confirmation, code 2FA et journal d'audit comme avant. Le bouton d'une ligne a son
  propre formulaire : les cases cochées ne partent pas avec. La période de retour vient d'une liste fixe.
- **Coût** : une question SQL de plus à l'ouverture de Graphiques. Démonstration : Graphiques 4,2 à 5,5 ms (avant : 3,1 à 4,9), Protection 2,8 ms
  (avant : 2,5).
- **Tests** : `TestPageMail`. **Pas essayé** : un vrai mailcow, un vrai Stalwart.

## 484. Messagerie : bloquer aussi dans mirador, jamais un utilisateur connu (demande du 28/12) **[Validé le 28/12]**

- **« Bloquer dans mirador »**, à côté de « Bloquer dans mailcow », pour les adresses cochées dans « Mots de passe refusés ». Elles vont dans la
  liste de blocage du § 303, lue par les pare-feu et les VPS : 7 jours, puis 30 et 90 si elles reviennent. Débloquer : Flux bloqués.
- **Sans clé d'écriture** de mailcow. La liste doit être allumée ; sinon, un lien le dit.
- **Pas un de vos utilisateurs** : refusé si une boîte a été ouverte avec succès depuis le même réseau (/24, ou /64 en IPv6) dans les 30 derniers
  jours, sur n'importe lequel de vos serveurs de messagerie. Pastille « réseau d'un utilisateur ». Une connexion juste après beaucoup d'essais ratés ne
  compte pas : c'est peut-être le voleur.
- **Pas encore sûr** : moins d'une semaine de connexions réussies vues, ou liste des connexions illisible : pas de bouton, et refus côté serveur.
- **Limite** : un utilisateur jamais vu (voyage, nouveau téléphone) ne peut pas être reconnu. La décision reste à l'administrateur.
- **Tout ou rien** : une seule adresse refusée, et aucune n'est ajoutée.
- **Menaces** : administrateurs, confirmation, code 2FA, journal d'audit. Tout est vérifié à nouveau par le serveur. S'ajoutent les protections
  de la liste : machines, adresses autorisées, SSH connues, « jamais bloquées ». Personne ne peut faire bloquer une adresse sans ce clic.
- **Coût** : une lecture de la table des connexions à l'ouverture de Protection et de Graphiques. Pire cas (50 000 lignes, le maximum gardé) : 0,07 s.
  Démonstration : Protection 3,2 ms, Graphiques 4,1 à 6,0 ms.
- **Tests** : `TestUtilisateurs`, `TestPageMail`. **Pas essayé** : de vraies connexions, un vrai pare-feu.

## 485. Messagerie et liste de blocage : même protection partout, adresses proposées, pays, boîtes visées (accord du 28/12) **[Validé le 28/12]**

- **Réseau d'un utilisateur protégé partout** : page d'une adresse, Cybersécurité, Requêtes HTTP, « À confirmer », plages. Refusé, sauf si
  l'administrateur coche « Bloquer même le réseau d'un utilisateur » (un voleur peut être chez le même opérateur). Le nom de la boîte n'est
  montré qu'aux administrateurs.
- **« Publier sans confirmation »** : une adresse du réseau d'un utilisateur n'est plus publiée toute seule, elle passe dans « À confirmer ».
- **À confirmer** : adresses avec 20 mots de passe de messagerie refusés ou plus (réglage, 0 : non), avec leur colonne. Jamais publiées sans
  confirmation. Celles du réseau d'un utilisateur, vues seulement là, ne sont pas proposées : c'est souvent un ancien mot de passe. SSH et
  messagerie se partagent la moitié des 100 places, les pires d'abord.
- **Pays** : drapeau dans les listes de Protection et de Graphiques. Base déjà sur le serveur, rien n'est demandé dehors.
- **Boîtes les plus visées** : dix au plus, essais, nombre d'adresses IP, « n'existe pas » (mailcow seulement : les alias de Stalwart ne sont
  pas lus).
- **Menaces** : le nom de la boîte visée est choisi par l'inconnu, il est coupé et échappé. Une adresse IP de connexion ne s'invente pas (TCP).
  Une base de messagerie illisible : la liste d'avant reste servie, rien n'est écrit.
- **Coût** : deux lectures de plus toutes les 10 minutes, au calcul de la liste. Pire cas (50 000 essais, le maximum gardé) : 0,05 s chacune.
  Démonstration : Protection 2,9 ms, Liste de blocage 1,4, page d'une adresse 5,9, Cybersécurité 18,7.
- **Tests** : `TestInsistantsVisees`, `TestUtilisateurs`, `TestPageMail`. **Pas essayé** : un vrai pare-feu, un vrai mailcow.

## 486. Messagerie : cinq ajouts sur le blocage et l'alerte (accord du 28/12) **[Validé le 28/12]**

- **« Bloquer dans mailcow » n'a pas de date de fin** : écrit sous le bouton et dans la confirmation (mailcow et Stalwart). Dans mirador :
  7 jours, puis 30 et 90.
- **Comptes de mirador protégés** : le réseau (/24, /64) d'où quelqu'un se sert de mirador compte comme celui d'un utilisateur. Connus :
  sessions ouvertes et appareils restés connectés. Pas connue : une session fermée, mirador ne garde pas son adresse.
- **Déjà bloqué par erreur** : une adresse ou une plage publiée du réseau d'un utilisateur passe en tête d'« Adresses publiées », avec une
  pastille et « Retirer » ; la liste s'ouvre toute seule et une phrase le dit. Administrateurs seulement.
- **Alerte « Attaque sur la messagerie »** (`MailAttaque`, avertissement) : sur un jour, une heure avec 50 mots de passe refusés ou plus, et au
  moins trois fois la plus grosse heure des 7 jours d'avant. Reste affichée 24 h, puis cette journée devient l'habitude : une par jour au plus.
  Rien les deux premiers jours, ni si les messages ne sont gardés qu'un jour. Attaque de plus de 50 000 essais par jour : l'habitude n'est plus gardée, l'alerte reste ouverte.
- **Résumé de la semaine** : la ligne « Mails » dit aussi les mots de passe refusés (dès 10) et la boîte la plus visée.
- **Menaces** : le nom tapé par un inconnu n'entre ni dans l'alerte ni dans le résumé (seulement une boîte qui existe). Un voleur connecté à
  mirador protégerait son réseau : la case « Bloquer même le réseau d'un utilisateur » passe outre.
- **Coût** : une question de plus par minute et par serveur, 0,014 s au pire (50 000 essais). Démonstration : Protection 4 ms, Liste de
  blocage 1,5, page d'une adresse 6,1. RAM : rien de gardé.
- **Tests** : `TestAttaque`, `TestPageMail`. **Pas essayé** : un vrai mailcow, un vrai pare-feu, une vraie attaque.

## 487. Cybersécurité : attaques de partout, boîtes mail des personnes, « Redire dans 30 jours », rapport comparé (accord du 28/12) **[Validé le 28/12]**

- **Attaques** : le tableau ajoute les mots de passe de messagerie refusés, les connexions ratées à mirador et les attaques web. Une colonne
  vide n'est pas montrée. Ordre : un mot de passe essayé compte 20, une attaque web 5, un paquet bloqué 1. Moins de 5 mots de passe faux
  (messagerie et mirador ensemble) et rien d'autre : une faute de frappe, pas montrée. Adresses du réseau local : pas montrées pour ces trois sources.
- **Personnes** : ses boîtes mail se cochent comme ses comptes. Après son départ, une boîte ouverte est un point grave. Fermée : désactivée,
  « connexion interdite » (mailcow) ou supprimée. Liste des boîtes illisible, ou coupée à 2 000 : la boîte reste « ouverte, pas revérifiée ».
  mirador ne ferme rien lui-même.
- **« Redire dans 30 jours »** à côté de « C'est voulu », dans Cybersécurité et Domaines. Le point revient tout seul, avec son âge d'origine ;
  l'alerte d'un port ouvert reprend aussi. « Remettre » le fait revenir avant. Pas pour « C'est voulu partout ».
- **Rapport du mois** : mots de passe de messagerie refusés, et le mois d'avant en petit sous chaque chiffre. Mois en cours : seulement les
  points ouverts et les totaux par jour, sur les mêmes jours. Rien si le mois d'avant n'est pas fini ou pas suivi en entier ; un zéro n'est pas montré.
- **Chronologie d'une adresse** : ses mots de passe de messagerie refusés, par tranche de 10 minutes. Pas dans la chronologie générale ni
  avec une machine choisie : trop de lignes.
- **Menaces** : le nom de boîte tapé par un inconnu est échappé. Un inconnu ne peut pas remplir le tableau (dix lignes). Reporter un point :
  administrateurs, journal d'audit (`cyber_reporte`). Les boîtes d'une personne ne sont vues que des administrateurs.
- **Coût** : pire cas (50 000 essais, le maximum gardé), 0,02 s pour la chronologie, 0,02 s par heure pour le rapport. Démonstration : Attaques
  19,6 ms (avant : 20,1), Personnes 1,6, Rapport 3,3, Chronologie 2,8, À traiter 4,5. RAM : rien de gardé. Disque : quelques octets par jour.
- **Tests** : `TestAttaquesToutesSources`, `TestPersonneBoite`, `TestPointReporte`, `TestRapportCompare`, `TestChronoMessagerie`.
  **Pas essayé** : un vrai mailcow, un vrai Stalwart, un vrai départ.

## 488. Cybersécurité : attaques web d'une adresse, oubliés, départ prévu, message du mois (accord du 28/12) **[Validé le 28/12]**

- **Page d'une adresse** (défaut corrigé) : elle disait « Rien d'autre » pour une adresse montrée dans Attaques pour ses attaques web. Une
  section « Attaques web, 7 jours » : machine, genre, chemin, nombre ; « le site a répondu » en premier. Quinze lignes au plus, le total est entier.
- **Boîtes mail pas ouvertes depuis trois mois** (information) : mailcow seulement, Stalwart ne donne pas la dernière connexion. Jamais ouverte :
  dit seulement si mailcow donne sa date de création, sinon elle est peut-être neuve. Boîte désactivée ou « connexion interdite » : rien. Cent au plus.
- **Comptes de mirador pas utilisés depuis trois mois** (information) : code, passkey, code de secours, connexion unique et appareils restés
  connectés comptent. Avant, seule la connexion par code notait sa date : corrigé, la page Utilisateurs est donc juste aussi.
- **Départ prévu** : son dernier jour, à deux ans près, à côté de « Noter son départ ». Point « attention » dès sept jours avant ; message ce
  jour-là, puis un le lendemain avec le nombre d'accès ouverts. Le lendemain à minuit (fuseau de l'interface), elle est « partie » : ses accès ouverts
  deviennent des points graves. mirador ne ferme rien lui-même. Le point n'entre pas dans les « réglés ».
- **Message du mois** : le 1er, les chiffres du mois fini, ceux d'avant entre parenthèses et le lien. Coché par défaut (Réglages ›
  Notifications). Rien si le mois n'a pas de rapport.
- **Envoi** : canaux de l'info, sans son, à partir de l'heure du résumé de la semaine. Noté avant l'envoi : jamais deux fois. Serveur éteint
  plus de trois jours : pas envoyé, la page le dit.
- **Menaces** : le chemin d'une attaque est choisi par un inconnu, il est coupé et échappé ; il n'entre pas dans les messages. Le message d'un départ
  contient le nom de la personne et passe par les canaux choisis. Prévoir un départ : administrateurs, journal d'audit.
- **Coût** : une lecture de plus par page d'adresse, par l'index ; deux petites lectures toutes les 10 minutes. Démonstration : À traiter 4,6 ms
  (avant : 4,5), Personnes 1,2, page d'une adresse 5,7 (avant : 6,1). RAM : rien de gardé. Disque : une date par personne. Agents : rien ne change.
- **Tests** : `TestAdresseAttaquesWeb`, `TestBoitesOubliees`, `TestMiradorOublies`, `TestDepartPrevu`, `TestMessageRapport`.
  **Pas essayé** : un vrai mailcow, un vrai envoi de message, un vrai changement de mois.

## 489. Cybersécurité : comptes sans 2FA, transferts de mails, mailcow pas à jour, essai du rapport (accord du 28/12) **[Validé le 28/12]**

- **Compte de mirador sans 2FA depuis une semaine** (attention) : le premier qui a le mot de passe crée la 2FA à sa place. La semaine
  repart quand un administrateur efface la 2FA, change le mot de passe ou réactive le compte. Pas dit pour un compte lié à la
  connexion unique, ni une deuxième fois dans « pas utilisés depuis trois mois ». mirador ne ferme pas le compte lui-même.
- **Transferts de mails vers l'extérieur** (mailcow) : un point par boîte et par adresse, jusqu'à « C'est voulu ». Adresse jamais vue :
  attention. Déjà là quand mirador a commencé à regarder : information. Avant, l'alerte partait après 24 h sans rien laisser ; elle
  part toujours, mais n'est plus répétée dans Cybersécurité. Le point part 30 jours après la dernière copie.
- **Fiche d'une personne** : copies envoyées dehors sur 90 jours, et autres adresses livrées dans sa boîte (alias), à donner à quelqu'un
  d'autre. « Encore depuis son départ » : « connexion interdite » n'arrête pas une règle de tri. « Ce que mirador ne voit pas » ne
  parle plus des transferts quand toutes ses boîtes sont sur mailcow. Alias d'un domaine entier : pas montré.
- **mailcow pas à jour** : information, attention dès deux mois de retard. « C'est voulu » vaut pour une version, pas la suivante.
  Stalwart ne dit pas sa version.
- **« Envoyer maintenant »** pour le rapport du mois : le dernier mois fini, sinon le mois en cours. L'envoi du 1er part quand même.
- **Menaces** : l'adresse d'un transfert est choisie par le propriétaire de la boîte (ou un pirate) : échappée, coupée, jamais dans un
  lien. Fiche et points : administrateurs seulement.
- **Coût** : deux lectures de plus au calcul de la liste. Démonstration : À traiter 4,6 → 5,7 ms, fiche d'une personne 1,7. RAM et disque : rien
  de gardé. Agents : rien ne change.
- **Tests** : `TestMiradorSans2FA`, `TestTransfertsPersonne`, `TestVersionMail`, `TestEssaiRapport`. **Pas essayé** : un vrai mailcow, un
  vrai envoi de message.

## 490. Cybersécurité : alias qui envoient les mails dehors (accord du 28/12) **[Validé le 28/12]**

- **Alias qui envoient les mails dehors** (mailcow, information) : un point par alias et par adresse, jusqu'à « C'est voulu ». Une nouvelle
  adresse est un nouveau point. Le § 489 ne voyait que les règles de tri d'une boîte. Alias désactivé : rien. 200 lignes au plus.
- **Messagerie › Boîtes** : pastille « dehors » à côté de l'alias.
- **Chez vous** : les domaines de tous les serveurs suivis, et ceux de vos boîtes et alias. Destinations de mailcow (`null@localhost`,
  `spam@localhost`, `ham@localhost`) : pas dehors. Domaines pas encore lus : rien n'est dit.
- **Menaces** : adresses écrites dans mailcow, échappées et coupées. Administrateurs seulement.
- **Coût** : aucune lecture de plus, tout est déjà en mémoire. Démonstration, 100 lectures : À traiter 4,0 à 4,6 ms, avec ou sans ce point.
- **Tests** : `TestAliasDehors`. **Pas essayé** : un vrai mailcow. Stalwart : ses alias
  mènent à une de vos boîtes ; ses listes de diffusion ne sont pas lues.

## 491. Page « Disques » : tous les disques du parc (accord du 28/12) **[À valider]**

- **Machines › Inventaire › Disques** (`/disks`) : santé, température, âge, secteurs remplacés, en attente, erreurs non corrigées, réserve des
  SSD NVMe. Idée de Scrutiny, sans reprendre de code. Sources déjà là : SMART de l'assistant root, NAS Synology en SNMP.
- **À remplacer** : secteurs en attente ou non corrigés, hausse des secteurs remplacés en 28 jours, réserve sous 20 %. **À surveiller** :
  secteurs remplacés mais stables, disque chaud, erreurs de câble en hausse. La raison est toujours écrite.
- **Trois alertes de plus** (modèle « Physique ») : secteurs illisibles, nouvelles erreurs non corrigées, réserve NVMe basse (seuil réglable).
- **Commandes `smartctl` à copier** : mirador ne les lance pas. Un nom de disque bizarre ne donne pas de commande.
- **Onglets de Machines en deux niveaux** : Machines, Mises à jour système, Inventaire (matériel, disques, taille des VM, échéances), Agents (mises à
  jour, modèles, configuration). Il y en aurait eu neuf sur une ligne.
- **Menaces** : modèle et nom de disque viennent de la machine, échappés. Tous les comptes peuvent lire, comme l'inventaire.
- **Coût** : 3,4 ms par page. RAM et disque : rien de gardé. Agents : rien ne change.
- **Tests** : `TestPageDisques`, `TestPeripherique`. **Pas essayé** : un vrai disque malade, un vrai NAS.

## 492. Page « Taille des VM » : trop grandes, trop petites (accord du 28/12) **[À valider]**

- **Machines › Inventaire › Taille des VM** (`/vm-sizing`) : cœurs et mémoire donnés, comparés à la demi-heure la plus chargée des 30 derniers
  jours. Proxmox, ESXi, Hyper-V, libvirt. Total donné par hôte, et mémoire à récupérer.
- **Trop petite** : plus de 85 % du processeur ou 90 % de la mémoire plus de 5 % du temps. **Trop grande** : une taille plus petite suffit, avec
  25 à 40 % de marge. Moins de 7 jours de mesures : pas d'avis.
- **Mémoire d'une VM** : lue par l'agent dedans. Sans agent, pas jugée : l'hôte compte aussi le cache.
- **Commandes `qm set` et `pct set` à copier** (Proxmox). mirador ne change rien. Numéro de VM qui n'est pas un nombre : pas de commande.
- **Coût** : premier calcul 2,8 s pour 60 VM sur 30 jours, puis gardé une heure (3,6 ms). RAM : + 7 Mo pendant ce calcul. Agents : rien ne change.
- **Tests** : `TestJugerTailleVM`, `TestPageTailleVM`. **Pas essayé** : un vrai hôte ESXi, Hyper-V ou libvirt.

## 493. Page « Connexion Internet » (accord du 28/12) **[À valider]**

- **Sondes › Connexion Internet** (`/internet`) : par site, paquets perdus, temps de réponse, temps sans aucune réponse, mauvaises heures de la
  semaine, dix pires heures. 7 ou 30 jours, à imprimer pour un opérateur. Idée de SmokePing, sans reprendre de code.
- **Sources** : les sondes ping vers une adresse d'Internet, déjà là. Aucune sonde n'est créée toute seule : la page dit quoi ajouter.
- **Deux cibles** : la meilleure compte à chaque heure. Une cible en panne n'accuse pas la connexion. Une seule cible : la page le dit.
- **Essai sans réponse** : compté comme tout perdu. Son délai dépassé n'entre pas dans le temps de réponse.
- **Impression** : les cases des « mauvaises heures » sortaient en couleurs de nuit (comme l'activité d'une machine) ; corrigé pour les deux.
- **Écarté** : les tests de débit réguliers, qui rempliraient la ligne.
- **Menaces** : adresses des cibles visibles de tous les comptes, comme la page Sondes. Quarante cibles au plus.
- **Coût** : 8,6 ms (7 jours), 23,8 ms (30 jours). RAM et disque : rien de gardé.
- **Tests** : `TestDehors`, `TestLienInternet`, `TestPageInternet`. **Pas essayé** : une vraie ligne qui perd des paquets.

## 494. Page « Échéances » (accord du 28/12) **[À valider]**

- **Machines › Inventaire › Échéances** (`/deadlines`) : certificats (sondes HTTPS et fichiers), domaines, fins de support, garanties, versions de
  bases de données, départs prévus. Dépassées, 30 jours, 3 mois, un an ; au-delà, seulement comptées. Filtre par genre, impression.
- **Rien de neuf n'est lu** : chaque date vient de sa page, avec un lien pour la corriger.
- **Un site suivi par deux sondes** : une ligne, la date la plus proche. Garantie finie depuis plus de 30 jours : plus montrée.
- **Menaces** : les départs contiennent des noms de personnes : administrateurs seulement.
- **Coût** : 4,1 ms. RAM et disque : rien de gardé.
- **Tests** : `TestEcheancesEtRapport`. **Pas essayé** : un parc avec beaucoup de certificats.

## 495. Rapport du mois de tout le parc (accord du 28/12) **[À valider]**

- **Alertes › Historique › Rapport du mois** (`/monthly-report`) : disponibilité et coupures (même calcul que Disponibilité), alertes, tâches et
  sauvegardes en échec, disques, mises à jour, connexion Internet, échéances des 3 mois suivants. Une page à imprimer. Idée de Checkmk.
- **Mois fini** : écrit une fois, une heure après la fin du mois, puis ne change plus (l'état des disques ce jour-là ne se relit pas après). 24 mois
  gardés. Lecture ratée : nouvel essai une heure plus tard. Serveur éteint plus de 28 jours : ce mois-là manque.
- **Chiffres du mois d'avant** à côté, sauf pour un mois en cours (un mois entier et un début de mois ne se comparent pas).
- **Aucun message envoyé** : le résumé de la semaine et le rapport de sécurité existent déjà.
- **Menaces** : lu par tous les comptes, donc sans les départs. Le rapport de sécurité reste à part, pour les administrateurs.
- **Coût** : 21,9 ms par page. Disque : une ligne par mois (migration 0084). Agents : rien ne change.
- **Tests** : `TestEcheancesEtRapport` (mois en cours, puis figé une seule fois). **Pas essayé** : un vrai changement de mois.

## 496. Docker : place à récupérer (accord du 28/12) **[À valider]**

- **Conteneurs › Place à récupérer** (`/containers/space`) : par machine, images et volumes sans aucun conteneur (même arrêté), cache de
  construction, et commandes à copier. Idée de Dockhand et Portainer, aucun code repris.
- **mirador n'efface rien** : pas d'ordre envoyé à l'agent. Chaque image et chaque volume est nommé dans la commande : pas de
  `prune -a`, qui prendrait aussi ce qui est arrivé depuis le relevé. Volumes à part, repliés, « définitif ».
- **Agent** : une lecture par heure. `/system/df` limité aux images et au cache (API 1.42 et plus), sinon `/images/json`. 40 images et
  40 volumes nommés au plus, les totaux comptent tout. Parti depuis le relevé d'avant : envoyé une fois à 0.
- **Taille des volumes pas lue** : Docker parcourrait tous leurs fichiers. La page donne la commande.
- **Relais** : trois lectures de plus, en GET. `/system/df` seulement avec `type=image&type=build-cache`, sinon 403. Il faut relancer le
  script d'installation, qui met aussi l'agent à jour ; tant que ce n'est pas fait, la page le dit et le reste marche comme avant.
- **Menaces** : un compte de l'agent volé lit en plus la liste des images et des volumes. `/volumes` peut contenir le mot de passe d'un
  partage réseau (options du volume) : l'agent ne le lit pas et ne l'envoie pas, mais le relais ne sait pas le retirer. Noms vérifiés
  avant d'entrer dans une commande. Comptes limités à des machines : pas d'accès à la page.
- **Coût** : agent, 33 à 52 ms une fois par heure, contre 4 à 5 ms pour un relevé (Docker 29, 4 images) ; 300 images et 100 volumes : 1,8 ms de
  calcul et 0,6 Mo de mémoire, rendus après. Rien sur le disque. Serveur : 3,7 ms par page, au plus
  88 séries par machine. Pas d'écriture en base.
- **Tests** : `TestDockerPlace`, `TestVersionPlace`, `TestPagePlaceDocker`, `TestListeBlancheRelais`. **Essayé** sur un vrai Docker 29 à travers
  un vrai HAProxy 2.8 avec cette configuration : relevé juste, commandes bonnes, écritures et autres chemins refusés.
- **Pas essayé** : Podman, Docker d'avant la 23, une machine avec des centaines d'images. Image à plusieurs noms : un nom retiré par relevé.
- **Pas d'alerte** : l'alerte « disque presque plein » existe déjà.

## 497. Sauvegardes : copie hors du site (accord du 28/12) **[À valider]**

- **Sauvegardes › Hors du site** : pour chaque VM ou machine, la copie la plus récente gardée ailleurs, et le nombre de copies sur place.
- **« Ailleurs »** : dit par l'administrateur, sinon le serveur PBS est sur un autre site que le nœud ou la machine sauvegardée. Site inconnu, stockage
  S3 ou partage réseau : sur place tant que l'administrateur ne dit rien. Se tromper dans ce sens ne donne jamais une fausse sécurité.
- **Un numéro de VM sur deux clusters** : le nom départage ; sinon les deux sites comptent.
- **Orange** : aucune copie ailleurs, ou plus de 8 jours. Rien n'est compté tant qu'aucun endroit n'est ailleurs. VM sans doute supprimées : écartées.
- **Rapport des sauvegardes** : une ligne de plus. Pas d'alerte.
- **Menaces** : lu par les comptes qui voient déjà Sauvegardes ; choix réservé aux administrateurs, noté au journal d'audit, 5 000 au plus.
- **Coût** : une lecture de métrique de plus par page. RAM : rien de gardé. Disque : un réglage. Agents : rien ne change.
- **Tests** : `TestHorsSite`. **Pas essayé** : deux vrais PBS sur deux sites.

## 498. Carnet d'interventions (accord du 28/12) **[À valider]**

- **Page d'une machine › Activité** : ce que l'administrateur a fait, avec la date. Aussi en pointillés sur les courbes et dans « Changements avant
  l'alerte ». Les notes de machine restent pour ce qui est toujours vrai.
- **Date passée acceptée** (« noté plus tard » est écrit), jamais dans le futur. 500 caractères, 2 000 lignes par machine.
- **Machine renommée** : le carnet suit. Supprimée : il part avec elle, et l'aperçu de la suppression le dit.
- **Menaces** : texte lu par tous les comptes qui voient la machine ; la page dit de ne pas y mettre de mot de passe. Le journal d'audit garde la
  longueur, pas le texte. Pas dans l'export de configuration, mais dans la sauvegarde du serveur.
- **Coût** : une lecture en base par page. Disque : une ligne par intervention (migration 0085). Agents : rien ne change.
- **Tests** : `TestCarnetInterventions`, `TestApercuMachine`.

## 499. Comparer deux machines (accord du 28/12) **[À valider]**

- **Machines › Inventaire › Comparer** (`/compare`), et un bouton sur la page d'une machine. Système, matériel, agent, mises à jour, services
  lancés au démarrage, conteneurs et leur image ; différences marquées. Usage sur 7 jours à côté, jamais compté.
- **Pas comparé** : la liste de tous les paquets installés, que l'agent n'envoie pas (seulement ceux à mettre à jour, en nombre).
- **Menaces** : ports ouverts et réglages de l'agent pour les administrateurs seulement. Les réglages qui peuvent contenir une adresse à
  identifiant ou un motif privé (sondes des modèles, collecteur, masquage) ne sont jamais montrés. Compte limité : seulement ses machines ; un nom
  hors de son périmètre répond « Machine inconnue », comme un nom qui n'existe pas.
- **Coût** : 5,6 ms par page. RAM et disque : rien de gardé. Agents : rien ne change. 60 noms par liste au plus.
- **Tests** : `TestComparerMachines`, `TestComparerCompteLimite`.

## 500. Échéances à la main (accord du 28/12) **[À valider]**

- **Machines › Inventaire › Échéances** : contrats, licences, abonnements et autres, écrits par un administrateur, mélangés aux dates que mirador
  trouve seul. Boutons « + 1 an », Modifier, Retirer. Aussi dans « À regarder » et dans le résumé de la semaine.
- **Alerte** : règle `EcheanceProche` (avertissement), 7 à 90 jours avant au choix, ou aucune. Elle part aussi pour ce qui se renouvelle tout seul,
  pour pouvoir résilier à temps. Elle s'arrête 7 jours après la date ; la ligne reste rouge sur la page.
- **Choix** : table `echeances_perso` (migration 0086), 500 lignes au plus. La série `mirador_echeance_proche_jours` n'existe que pendant le rappel.
  Deux lignes de même nom et même genre : une seule série, la date la plus proche.
- **Menaces** : écriture réservée aux administrateurs ; la page le dit : pas de mot de passe ni de clé de licence. La note n'est ni dans l'audit, ni
  dans l'alerte. Comptes limités : page fermée.
- **Coût** : page 4,8 ms (4,1 avant). Une petite lecture de la base par minute. Une série par échéance pendant son rappel. Agents : rien ne change.
- **Tests** : `TestEcheanceARappeler`, `TestEcheanceValider`, `TestEcheancesPerso`, `TestUnAnApres`, `TestAlertesDeBoutEnBout`.

## 501. Si cette machine s'arrête (accord du 28/12) **[À valider]**

- **Page d'une machine › Si elle s'arrête** (`/machines/{nom}/impact`) : machines et VM qui tombent avec elle et pourquoi, applications en panne ou
  dégradées, conteneurs, sondes, ce qu'un collecteur ne verra plus, copies hors d'accès, sauvegardes prévues dans les 24 heures, rôle DNS ou annuaire.
  Et ce dont elle a besoin elle-même. Lien vers une maintenance.
- **D'où viennent les liens** : hôtes des VM, dossiers partagés montés, dépendances de Silences, schéma réseau. Une seule raison par machine, la plus sûre.
- **Pire cas** : second câble, cluster qui déplace les VM et second DNS ne sont pas connus. C'est écrit sur la page.
- **Menaces** : lecture seule, rien n'est commandé. Page fermée aux comptes limités (elle montre des machines voisines).
- **Coût** : 6,3 ms par page, rien de gardé, rien en base. Agents : rien ne change.
- **Tests** : `TestPageImpact`, `TestServeurPartage`, `TestOrdreReprise`, `TestRepriseCompteLimite`.

## 502. Dossier de reprise (accord du 28/12) **[À valider]**

- **Machines › Inventaire › Reprise** (`/recovery`, administrateurs) : par site, dans quel ordre tout rallumer, avec adresses, modèle, dépendances, VM,
  conteneurs, copies et leur date, notes. À imprimer, ou à télécharger en texte simple. Consignes de l'administrateur en tête.
- **Ordre** : onduleurs et réseau, stockage, hôtes des VM, DNS et annuaire, bases, le reste. Une machine n'est jamais avant ce dont elle a besoin. Un hôte
  passe avant sa propre VM, même si cette VM lui donne le réseau. L'étape d'une machine se change à la main ; ce choix passe avant tout.
- **À garder ailleurs** : la page le rappelle et montre la date du dernier téléchargement, en orange après 90 jours.
- **Choix** : colonne `reprise_etape` de `machines`, donc suivie si la machine est renommée ou supprimée.
- **Menaces** : ce papier décrit tout le parc. Administrateurs seulement, chaque téléchargement noté dans l'audit, rappel « papier sensible ».
  Le contenu des consignes n'est pas dans l'audit. Noms venus des machines nettoyés dans le texte.
- **Coût** : 7,8 ms par page, rien de gardé. Un réglage en base. Agents : rien ne change.
- **Tests** : `TestOrdreReprise`, `TestDossierReprise`, `TestRepriseCompteLimite`.

## 503. Recherche de bugs dans ce qui est nouveau depuis la 0.46.0 (demande du 28/12) **[À valider]**

- **Rapport du mois** : une lecture de la base ratée empêche maintenant de figer un mois faux ; plus de faux « incomplet » les deux premières heures du mois.
- **Place Docker** : une image refaite n'apparaît plus deux fois sous le même nom (la commande aurait pu viser la mauvaise). Commandes liées par
  « && » : collées d'un coup, la ligne suivante ne répond plus à la question de Docker. L'agent n'attend plus un Docker lent : 2 s au plus par
  tour, la réponse est prise plus tard ; 2 minutes au plus par lecture.
- **Taille des VM** : une VM agrandie est jugée depuis son changement de taille, plus sur l'ancienne (changement vu à 6 heures près). Un résultat
  calculé après une lecture ratée n'est plus gardé une heure.
- **Disques** : un disque en veille reste dans la liste 7 jours, avec ses dernières valeurs et sans température. Avant : disparu après 2 heures.
- **Hors du site** : une sauvegarde Proxmox vers un second stockage compte, même si la VM est aussi dans un PBS. Proxmox ne dit pas la sorte du
  stockage : celui qui a rempli un PBS pendant la tâche est reconnu à l'heure. Dans le doute, il ne compte pas.
- **Échéances** : une date écrite à la main à plus d'un an est montrée (« Plus tard »), donc on peut la corriger.
- **Si elle s'arrête, Reprise** : relevés des tâches illisibles dits aussi dans le fichier texte ; dépendances écrites pour plusieurs machines d'un
  coup comprises. Une dépendance qui ne vise que certaines alertes n'est pas prise pour toute la machine.
- **Adresses IP** : une case du plan dont la ligne est cachée par un filtre, ou sur une autre page, mène à la liste complète.
- **Menaces** : rien de nouveau à lire ni à écrire ; l'agent fait les mêmes lectures, une fois par heure.
- **Coût** : voir `PROGRES.md`. Agent : une lecture en attente au plus à la fois.
- **Tests** : un par défaut, en échec sans la correction : `TestDockerPlace`, `TestDockerPlaceLente`, `TestTailleVMChangee`, `TestDisqueEnVeille`, `TestHorsSite`,
  `TestEcheancesEtRapport`, `TestEcheancesPerso`, `TestRepriseIncomplete`, `TestDependancePlusieurs`, `TestPagePlaceDocker`, `TestIpamAncresEtMachines`.

## 504. CrowdSec dans mirador, à la place de CrowdSec Web UI (accord du 28/12) **[À valider]**

- **Page** : `/crowdsec`, menu Réseau (administrateurs), dès qu'il est réglé. Vue d'ensemble (24 h à 90 jours : courbe, adresses, scénarios, pays,
  machines, hébergeurs), bannissements, alertes avec filtres et détail, listes blanches, réglages. Exports CSV.
- **Bannir, débannir** : une adresse, un /24 ou un /64, de 4 h à un an ; débannir jusqu'à 100 adresses cochées. Aussi depuis la page d'une adresse IP.
- **Croisements** : page d'une adresse, Attaques (colonne et pastille « bannie par CrowdSec »), Chronologie, Flux bloqués, Santé, Intégrations,
  recherche. Interrupteur dans Réglages › Fonctions.
- **Alertes** : `CrowdsecIllisible`, `CrowdsecSansAlerte` (répond, mais ne détecte plus rien depuis un jour), `CrowdsecPic`.
- **Choix** : mirador parle à l'API locale de CrowdSec avec un compte « machine » (une clé de bouncer ne lit pas les alertes). Lecture chaque minute,
  bannissements en cours toutes les 5 min, listes blanches chaque heure. Les pages lisent la copie locale `crowdsec.db`, jamais CrowdSec.
  Gardé 90 jours (détail 30), 100 000 alertes au plus. Hors sauvegardes : relu depuis CrowdSec.
- **Provenance** : CrowdSec Web UI (AGPL-3.0) a servi d'inspiration pour la liste des fonctions ; aucun code copié.
- **Écarté** : MQTT, robots Telegram et Discord (les notifications de mirador suffisent), plages plus larges que /24 et /64. Listes communautaires pas montrées (des dizaines de milliers d'adresses). Listes blanches
  à lire seulement : l'API ne permet pas de les changer, la page donne la commande.
- **Menaces** :
  - se couper l'accès : mêmes refus que la liste de blocage (machines, adresse de l'administrateur, « jamais bloquées », réseau d'un utilisateur),
    plus les listes blanches de CrowdSec, qu'il ne regarde pas lui-même pour un ajout à la main ;
  - compte volé : administrateurs, code 2FA et audit pour bannir, débannir et régler ;
  - vol du mot de passe : gardé chiffré, jamais montré, jamais envoyé à une nouvelle adresse sans le ressaisir ; http seulement vers un réseau privé ;
  - détourner le serveur : adresse interne refusée sans la case « Réseau privé », boucle locale et adresses de lien local toujours refusées, aucune redirection suivie ;
  - textes écrits par l'attaquant (chemins, noms d'utilisateur) : échappés, raccourcis, cellules CSV protégées ;
  - réponse énorme : lue au fil de l'eau, 128 Mio et 2 000 bannissements par alerte au plus.
- **Coût** : voir `PROGRES.md`. Agents : rien ne change.
- **Tests** : `TestPageCrowdsec`, `TestLectureCrowdsec`, `TestBannirCrowdsec`, `TestPannesCrowdsec`, `TestReponseCoupee`, `TestAdresseCrowdsec`,
  `TestAdressesPermises`, `TestSilenceEtPic`, `TestPurgeCrowdsec` ; `TestCrowdsecReel` contre un vrai CrowdSec compilé ici.
- **Pas essayé** : le CrowdSec de l'utilisateur, une version ancienne, un proxy avec connexion devant l'API, l'effet du bannissement sur un vrai bouncer.

## 505. CrowdSec : nouvelle présentation et ce qui manquait (accord du 28/12) **[À valider]**

- **Présentation** : grand chiffre, carte des attaques et courbe ensemble ; « À regarder » (machine muette, adresses qui reviennent ou jamais bannies,
  scénario nouveau) ; adresses regroupées ; classements cliquables.
- **Plusieurs CrowdSec** : dix au plus, lus en même temps, un en panne ne gêne pas les autres. Une seule base : le numéro d'une alerte porte celui de
  son CrowdSec, jamais redonné. Les trois alertes de mirador disent lequel.
- **Recherche écrite** : mots, `champ:valeur`, `=`, `<`, `>`, SAUF, OU, parenthèses, plages d'adresses, dates. Une faute est dite et ne montre rien
  (montrer tout ferait croire à une réponse). Recherches gardées par utilisateur (30), table `recherches_crowdsec`, migration 0087.
- **Effacer des alertes** : cochées (100 au plus) ou depuis leur page. Refusé si un bannissement est en cours ou fini depuis moins de deux minutes :
  les bouncers doivent d'abord l'apprendre.
- **Bannir** : captcha, durée libre (une minute à un an), dans tous les CrowdSec ou un seul.
- **Mesures** : pages `/metrics` de CrowdSec, 20 au plus en tout, lues toutes les 5 min. Dit les logs plus lus et ceux jamais compris. Une heure de recul,
  en mémoire seulement (6 relevés, 100 lignes par tableau) : rien sur disque, ce sont des chiffres pour vérifier, pas un historique.
- **Menaces** :
  - injection par la recherche : valeurs toujours passées en paramètres, champs pris dans une liste fermée, 500 caractères et 40 mots au plus, essai au hasard (`FuzzRecherche`) ;
  - effacer des traces : administrateurs, code 2FA, et l'audit garde l'adresse, le scénario et la date de chaque alerte effacée ;
  - page de mesures piégée : mêmes adresses permises que l'API, 8 Mio au plus, textes échappés et raccourcis ;
  - recherche d'un autre utilisateur : lue et supprimée seulement avec son propre compte ; adresse gardée refaite à partir de paramètres connus.
- **Provenance** : idées de CrowdSec Web UI (AGPL-3.0), aucun code copié.
- **Écarté** : MQTT et Telegram (pas demandés).
- **Coût** : voir `PROGRES.md`. Agents : rien ne change.
- **Tests** : `TestCrowdsecComplet`, `TestDureeEcrite`, `TestPlusieursCrowdsec`, `TestMesures`, `TestRelevesGardes`, `FuzzRecherche` ; captcha, effacer et plusieurs
  lectures vérifiés contre un vrai CrowdSec compilé ici.
- **Pas essayé** : les mesures d'un vrai CrowdSec qui lit des logs (celui d'essai n'en lit pas : exemple écrit d'après son code) ; un captcha montré par un vrai bouncer.

## 506. Fausse alerte « le disque du serveur se remplit vite » (retour du 28/12) **[À valider]**

- **Vu** : alerte « plein dans moins de 3 jours » avec 17,6 Go libres sur 37,7, mirador stable à 4 Go.
- **Cause probable** : la règle traçait une droite sur 6 h. Un seul gros fichier (environ 1 Go : image Docker, copie de sauvegarde) penche cette droite et
  annonce un disque plein, pendant près de 6 h.
- **Maintenant** : chacune des trois tranches de 2 h doit aussi se remplir, à la moitié de ce rythme au moins. Un saut n'est que dans une tranche.
- **Écarté** : ajouter seulement « moins de 30 % libres », comme pour les machines : la fausse alerte resterait sous ce seuil, et un vrai
  remplissage serait vu plus tard.
- **Le texte** dit maintenant quoi regarder : « Autres fichiers », images Docker, journal du système.
- **Règle déjà en place** : corrigée seule au démarrage, si elle n'a pas été modifiée.
- **Coût** : une série relue toutes les 5 min, pas mesurable. **Menaces** : rien de nouveau.
- **Test** : `TestServeurDisqueSeRemplitVite` (sept cas, ancienne et nouvelle règle).

## 507. Une icône sur chaque bloc (accord du 28/12) **[À valider]**

- **Demande** : comme dans CrowdSec Web UI, sur toutes les pages. Choix parmi les maquettes : icône sur un petit carré teinté, orange pour
  « À regarder » et « À faire ».
- **Partout** : devant le titre de chaque bloc, blocs repliés compris. Courbes et tableaux des tableaux de bord : icône d'après les mots du titre, en français et en
  anglais ; celle choisie dans l'éditeur passe avant.
- **Pas d'icône** : simples séparations entre des blocs (sites, familles de règles, rangées), tuiles à un seul chiffre, listes groupées (une ligne
  de filtre ou un nom de machine suffit), écran mural, page de statut publique, mails.
- **Une seule couleur**, celle de l'apparence : une couleur par sujet ferait croire à un état. L'orange veut toujours dire « à voir ».
- **Technique** : `{{ic "nom"}}` dans le gabarit (`icones_blocs.go`), dessins du dépôt, six nouveaux. Aucun fichier de plus à charger, rien repris de CrowdSec Web UI.
- **Lecteurs d'écran** : icônes cachées (`aria-hidden`), le titre suffit.
- **Menaces** : rien de nouveau ; noms d'icônes échappés, jamais tirés d'une donnée.
- **Coût** : voir `PROGRES.md`. Agents : rien ne change.
- **Test** : `TestIconesDesBlocs` refuse un titre de bloc sans icône, ou une icône qui n'existe pas.

## 508. Désactiver CrowdSec depuis sa page (demande du 28/12) **[À valider]**

- **Avant** : seulement dans Réglages › Fonctions ; rien ne le disait sur la page CrowdSec.
- **Maintenant** : bouton « Désactiver CrowdSec » dans son onglet Réglages, et « Activer CrowdSec » sur la page désactivée. Même réglage que la case de
  Réglages › Fonctions, noté dans l'audit.
- **Désactivé** : aucune demande à CrowdSec, page hors du menu, plus d'alerte, ni bannir ni débannir. Connexion et historique gardés. CrowdSec lui-même
  continue : mirador ne l'arrête pas.
- **Réactivé** : les alertes arrivées entre-temps sont lues.
- **Corrigé** : dernier CrowdSec retiré pendant l'arrêt, le suivant serait resté désactivé ; et l'historique ne vieillissait plus (90 jours dépassés).
- **Pas de code 2FA**, comme pour la messagerie et les tunnels : rien ne sort de plus, et CrowdSec protège toujours.
- **Menaces** : couper pour cacher une attaque : administrateurs seulement, audit gardé, et CrowdSec garde ses alertes.
- **Coût** : rien. **Test** : `TestCrowdsecDesactive`.

## 509. Liste de blocage : dire ce que comptent les chiffres ; oublis en anglais (accord du 28/12) **[À valider]**

- **Retour** : « paquets bloqués » ne disait pas s'il s'agit de la liste ou du pare-feu en général.
- **Paquets bloqués** (30 jours, et 7 jours par VPS) : seulement ceux jetés grâce à la liste, comptés par le script des VPS. La page le dit, et rappelle
  qu'OPNsense ne donne pas ce chiffre.
- **Colonne « Bloquée »** (adresses et plages à confirmer) devient « Blocages des pare-feu » : c'est le compte général, avant la liste.
- **Anglais** : Trafic web écrivait ses valeurs à la française (« 20,8 Mo »), l'onglet « Mesures » de CrowdSec n'était pas traduit ; plus cinq petits
  textes ou unités (audit, domaines, schéma réseau, tableaux). Trouvés en lisant 151 pages de la démo en anglais.
- **Français** : Trafic web écrit « 1,2 M », plus « 1.2 M ».
- **Relecture de 153 pages en français** (demande du 28/12, « d'autres trucs de ce genre ») :
  - Cybersécurité : « Bloqués » et « Paquets bloqués » deviennent « Blocages des pare-feu » ; les tuiles disent leur période (elle n'était que dans la bulle).
  - Flux bloqués : liste activée, la page dit que les paquets jetés par la liste sur les VPS sont comptés à part. Santé : « bloqués par la liste 7 j ».
  - Disques : « Secteurs en attente », « Erreurs non corrigées ». Envois : « En file d'attente », « Échec », « Résumé » (« En_file », « Echec » avant).
  - Trafic web : « le 28/12 à 13:50 », « 1 029 ».
  - Accents oubliés dans les règles et tableaux livrés (OPNsense, UniFi, Synology, onduleur) : « Mémoire utilisée à 92 % » au lieu de « Memoire utilisee a ».
    Règles et tableaux se mettent à jour seuls au démarrage ; un tableau modifié dans l'interface garde ses textes. Les anciennes traductions restent pour l'historique.
- **Calcul** : aucun chiffre ne change. **Menaces** : rien de nouveau. **Coût** : rien de mesurable. Agents et script des VPS : rien ne change.
- **Tests** : `TestTraficWebValeursEnAnglais`, `TestAuditCaracteresEnAnglais`, `TestValeur` ; `TestStatutsEnClair`, `TestNombreCourt`,
  `TestTextesLivresAvecAccents` ; `TestClesTraduites` lit aussi les noms d'onglets.

## 510. D'où viennent les attaques : une carte, et un grand écran en direct (accord du 28/12 sur maquettes) **[À valider]**

- **Demande** : dans Cybersécurité, une carte avec tous les flux. Retenu : la carte (A) et le grand écran (C).

**Carte, en haut de l'onglet Attaques**
- **On compte des adresses**, une fois chacune, depuis hier. Compter les paquets : les blocages, des milliers par jour, cacheraient tout le reste.
- **Orange** : l'adresse a passé le pare-feu (SSH, attaque web, alerte CrowdSec, 5 mots de passe faux ou plus à la messagerie et à mirador). **Bleu** :
  seulement arrêtées.
- **CrowdSec** : un scénario né du pare-feu (balayage de ports) ou un bannissement à la main ne compte pas comme « passé ».
- **Filtres** : par genre et par pays, sur la carte, le tableau et dans l'adresse de la page. Appliqués avant de couper la liste (100 adresses au plus, 10 sans filtre).
- **Pastilles des pays** sous la carte : les petits pays d'Europe sont trop serrés pour un clic, et c'est le chemin au clavier.
- **Limite** : les blocages gardent les 1 000 plus grosses adresses de chaque heure ; « arrêtées » est donc un minimum pendant un gros balayage.

**Grand écran « Attaques en direct »** (`/cybersecurity/live`, bouton sur la carte ou recherche « Aller à »)
- **Trait bleu** arrêté au cercle du pare-feu, **trait orange** jusqu'aux serveurs. À droite les derniers événements, en bas les chiffres de l'heure.
- **Toujours sombre**, dans les huit apparences : fait pour être lu de loin.
- **Chaque mot de passe refusé** y est montré dès le premier, même une faute de frappe ; la carte, elle, attend le cinquième.
- **Heure affichée** : celle de l'attaque. Les blocages arrivent tout de suite ; messagerie, CrowdSec et sites web jusqu'à une minute après.
- **Après un redémarrage du serveur**, les compteurs repartent de zéro : l'écran dit « depuis 22:26 » pendant la première heure.
- **« Masquer les adresses »** : pour un écran vu par des visiteurs ; le choix reste dans ce navigateur.
- **Session** : l'écran affiché la garde ouverte, comme l'écran mural, jusqu'à la durée maximale réglée ; ensuite il le dit.

**Technique** : paquet `attaques`, en mémoire (200 derniers essais, un compteur par minute et par genre sur une heure). Rien sur le disque, aucune migration,
aucune demande de plus aux agents, à CrowdSec ou à la messagerie : ce qui est déjà lu est aussi envoyé là. Couleurs du grand écran : calculées toutes les 5 min, une fois
pour tous les écrans.

**Menaces**
- Page et flux : administrateurs seulement, session revérifiée toutes les 10 s, 8 écrans au plus (places partagées avec Flux bloqués).
- Texte choisi par l'attaquant (site, scénario) : écrit en texte, jamais en HTML ; coupé à 80 octets.
- Nom de compte essayé : jamais envoyé à l'écran ; c'est parfois un mot de passe tapé au mauvais endroit.
- Rafale d'attaques : mémoire fixe, un envoi par seconde, un seul dessin par pays.
- Écran laissé sans surveillance : la session d'un administrateur y reste ouverte. À mettre dans un lieu fermé.

**Coût** : voir `PROGRES.md`. **Tests** : `TestCarteAttaques`, `TestAdressePasse`, `TestAttaquesDirect`, `TestAttaquesDirectSources`, paquet `attaques`,
`BenchmarkAttaquesDepuis`.

## 511. Plus de fichiers surveillés, et des dossiers au choix (accord du 28/12 : « Fais 1 à 4 ») **[À valider]**

- **D'où ça vient** : idées reprises de Wazuh (surveillance de fichiers, bilan, traces, classement des attaques). Aucun code ni règle copié.
- **Sans rien régler**, en plus de sudo, SSH, cron et services : `/etc/passwd`, `group`, `shadow`, PAM, fichiers lus à l'ouverture d'une session.
- **Au choix**, sur la fiche de la machine ou pour un groupe : 20 fichiers ou dossiers, sous `/etc`, `/opt`, `/srv`, `/usr/local`, `/var/lib`, `/var/www`.
- **Limites** : 200 fichiers par dossier, 400 par machine. Un dossier trop gros ou sur un partage réseau est laissé de côté en entier, et la fiche le dit.
- **Liens** : pas suivis, mais leur destination compte (un lien dans `/etc/nginx/conf.d` change le site). **Gros fichier** (plus de 1 Mio) : pas lu ; taille,
  dates et numéro sur le disque, dont la date de changement que `touch` ne sait pas remettre.
- **Dossier choisi effacé** : dit. **Plus de 10 fichiers d'un coup** : une seule phrase, pour ne pas noyer le reste.
- **Pas de fausse alerte** : choisir un dossier, le retirer ou mettre l'agent à jour ne signale rien ; un relevé manqué non plus. Compte créé ou mot de passe
  changé : dit une seule fois (les logs le disent déjà).
- **Menaces**
  - serveur piraté qui choisit des chemins : liste fermée de dossiers, liens suivis puis revérifiés, `/home` et `/root` refusés ; seule une empreinte part.
    `MIRADOR_FICHIERS_DISTANTS=non` refuse tout choix venu du serveur ;
  - empreinte de `/etc/shadow` : celle du fichier entier, coupée à 64 bits. Chaque mot de passe y a déjà son sel au hasard : elle ne permet pas d'en essayer.
    Fichiers choisis : empreinte salée par machine, pour qu'on ne puisse pas deviner un petit contenu ;
  - dossier rempli exprès par un pirate : bornes ci-dessus, et le passage à « trop de fichiers » se voit sur la fiche et donne une
    alerte (« Dossier plus surveillé »). Noms bornés à 256 Kio en tout : `root.json` (1 Mio) porte aussi tout le reste.
- **Tests** : `TestChoisis`, `TestChoisisPieges`, `TestDossiers`, `TestValiderCheminSurveille`, paquets `racine` et `changements`, `TestSurveillanceDansLInterface`, `TestElementsSelonCapacite`.

## 512. Traces de piratage (accord du 28/12) **[À valider]**

- **Cherché toutes les 15 min** par l'assistant root, sans lancer de commande : programme lancé depuis un dossier temporaire ou qui n'existe qu'en mémoire,
  programme dont le fichier a été effacé, autre compte root, bibliothèque forcée, fichier SUID nouveau. `/home`, `/opt`, `/srv`… : toutes les 6 h.
- **Dossier de plus de 300 000 fichiers, trop lent ou illisible** : laissé de côté, et « À traiter » le dit. 40 s au plus par passage, la suite au passage suivant.
- **Trois règles** : « Trace de piratage » (avertissement), « Programme dont le fichier a disparu » (information, souvent une mise à jour), « Nouveau fichier avec les droits root ».
- **« C'est voulu »** : le point disparaît et l'alerte n'est plus envoyée. Un numéro qui change dans le nom du fichier ne fait pas revenir le point.
- **Écarté** : arrêter le programme ou couper la machine tout seul (jamais de commande à distance) ; base de signatures (lourde, à tenir à jour).
- **Menaces**
  - pirate déjà root : il peut mentir à l'agent. C'est une aide, pas une garantie ; c'est écrit dans l'aide ;
  - noms choisis par le pirate : raccourcis, échappés, nombre borné par machine. Un programme en mémoire sans nom est dit quand même ;
  - alerte noyée par beaucoup d'autres : le plus grave d'abord, et 40 au plus par machine, sans prendre la place des autres machines ;
  - un million de fichiers créés pour bloquer l'assistant : dossiers lus par morceaux de 512, jamais entiers en mémoire ;
  - arguments des programmes : jamais lus (ils portent parfois un mot de passe).
- **Limites** : un programme de quelques secondes entre deux relevés n'est pas vu ; Linux seulement.
- **Tests** : `TestRacineTraces`, `TestSuidEnPlusieursFois`, `TestParcourir`, `TestTracesParMachine`, `TestBilanMachines`, paquets `racine` et `cyber`.

## 513. Bilan de sécurité par machine (accord du 28/12) **[À valider]**

- **38 contrôles**, dont 13 calculés par le serveur avec ce qu'il a déjà (SSH, mises à jour, pare-feu, ports, sudo, heure). Une note sur 100 : poids des
  contrôles bons sur le total. Un point grave plafonne la note à 59.
- **Chaque point raté** : ce qui a été vu, pourquoi, et la commande pour corriger. mirador ne la lance jamais.
- **Sans objet = pas compté** : pas de Samba, pas de Docker, conteneur LXC (le noyau est celui de l'hôte).
- **Un seul « C'est voulu »** : accepter un point dans « À traiter » l'accepte aussi dans la note. « Voulu partout » pour toutes les machines.
- **SSH** : « mot de passe vide » et « root par mot de passe » sont deux points séparés ; accepter l'un ne cache pas l'autre.
- **Points graves** : aussi dans « À traiter ». Les autres restent dans le bilan, pour ne pas noyer la liste.
- **Écarté** : les listes officielles de 200 contrôles et plus (CIS) : trop de points sans effet réel sur un petit parc, et textes non libres.
- **Menaces** : la page dit les points faibles de chaque machine : administrateurs seulement. Les relevés ne portent que des noms de fichiers et de réglages.
- **Tests** : `TestBilanMachines`, `TestBilanSSHDeuxPoints`, `TestNoteBilan`, `TestTextesBilanTraduits`, `TestCommandesEnCode`, `BenchmarkBilans`, `controles_test.go`.

## 514. « Ressemble à » : le type d'attaque sur chaque alerte (accord du 28/12) **[À valider]**

- **Classement MITRE ATT&CK®** (public, connu des outils de sécurité) : étape en français simple et numéro, avec un lien vers la fiche.
- **Où** : page d'une alerte, notifications, chronologie (étiquette et filtre par étape).
- **Seulement quand ça a un sens** : une panne de disque n'a pas de type. Numéros vérifiés dans les données publiques v20.2.
- **Marque** : ATT&CK® est cité, ses textes ne sont pas repris.
- **Menaces** : table fixe dans le programme, aucun appel dehors ; le lien ne s'ouvre que si on clique.
- **Coût** : une recherche dans une table. Agents : rien ne change.
- **Tests** : `TestTypesAttaque`, `TestChronologie`, `TestMessageRessemble`.

## 515. Carte des attaques plus lisible (accord du 29/12 sur maquettes) **[À valider]**

- **Défaut corrigé** : la carte colorait les pays, donc 8 adresses en Russie se voyaient plus que 13 en Allemagne. France et Allemagne n'avaient pas de
  chiffre, et Singapour n'était pas sur la carte.
- **Un rond par pays**, sa surface selon le nombre d'adresses. Deux ronds l'un sur l'autre se poussent un peu.
- **Zoom sur l'Europe**, dans un coin (en dessous sur téléphone). Sur la carte du monde, l'Europe est un seul rond : son total.
- **Deux cartes** : adresses passées (orange), adresses arrêtées (bleu). Avant, l'orange cachait le bleu dans presque tous les pays.
- **Un clic sur un pays** : adresses passées et arrêtées, trois premiers réseaux, trois premières machines visées (ou pare-feu, côté arrêtées).
- **Ce qui change** : « Hier : 5 de plus qu'avant-hier », ▲ à côté d'un pays (3 adresses de plus au moins, et 20 %), « nouveau » s'il n'y avait rien les cinq jours d'avant.
- **Depuis hier ou 7 jours** : pas plus, les adresses ne sont pas gardées plus longtemps. Tout est dans l'adresse de la page (`periode`, `cote`, `par`, `pays`).

**Honnêteté des chiffres**
- On compare deux jours entiers (UTC) : aujourd'hui n'est pas fini. Les connexions SSH ratées sont comptées par jour, pas par heure.
- Rien n'est comparé si mirador n'a pas de données d'il y a trois jours ou plus (tout serait « nouveau »), ou si une lecture est incomplète (plus de 50 000 lignes).
- Côté arrêtées, pas de comparaison : seules les 1 000 plus grosses adresses de chaque heure sont gardées.
- Réseaux : cherchés pour les 500 adresses les plus insistantes du pays ; la page le dit.
- Limite connue : le zoom cache un bout du Pacifique ; les îles qui s'y trouvent restent dans la liste sous la carte.

**Menaces**
- Choix dans l'adresse de la page : comparés à une liste fermée, ignorés sinon. Noms de réseaux et de machines : échappés.
- Rafale d'attaques : 50 000 lignes lues au plus par source, 500 réseaux cherchés, 16 pays dans la liste.
- Page des administrateurs seulement, comme avant. Aucune écriture, aucun appel dehors.

**Coût** : voir `PROGRES.md`. **Tests** : `TestCarteAttaquesPays`, `TestRondsAttaques`, `TestEvolutionTropTot`, `TestEvolutionIncomplete`, `TestEcartPays`,
`BenchmarkAttaquesDepuis`, `BenchmarkEvolution`.

## 516. Attaques : bloquer un réseau, ports visés, alerte SSH, rapport du mois, grand écran (accord du 29/12) **[À valider]**

- **« Vos serveurs » en vert** : sur la carte bleue, le point se confondait avec les ronds.
- **Ports les plus visés** : six, côté arrêtées, du pays choisi ou de tous. Ce sont des paquets, la page le dit. Un clic ouvre Flux bloqués.
- **Bloquer un réseau** : dans le détail d'un pays. La page montre les adresses déjà vues de ce réseau (100 au plus), cochées ; un clic les envoie à la
  liste de blocage. Écartées d'avance, avec leur nombre : déjà bloquées, protégées, sur le réseau d'un utilisateur.
- **Alerte `SshAttaque`** : par machine, 100 connexions ratées en une heure et trois fois la plus grosse heure des sept jours d'avant. Fermée 24 h après.
  Une ligne par heure et par machine visée (`ssh_heures`, sans adresse), gardée 9 jours. Les logs en retard comptent à leur heure à eux.
- **Rapport du mois** : adresses passées, cinq pays, cinq réseaux. Noté chaque heure (les adresses s'effacent après 7 jours) ; aucune adresse dans le rapport.
- **Grand écran** : mêmes ronds et même zoom que la page ; plus de pays coloré selon le nombre. Le total de l'Europe n'y est pas : votre pare-feu est dessiné là.
- **Écarté** : bloquer un pays entier (de vrais visiteurs, des serveurs de mails et des mises à jour en viennent) ; bloquer toute la plage d'un réseau.

**Honnêteté des chiffres**
- Rapport : une adresse vue trois jours compte trois fois, la page le dit. Comparé seulement si les deux mois sont comptés depuis le 1er ; sinon la date de début est écrite.
- Réseaux : cherchés pour 500 adresses par jour au plus. 40 pays et 20 réseaux gardés par jour : un très petit peut manquer.
- Alerte SSH : une attaque lente (moins de 100 par heure) n'est pas vue ici : voir § 517. Une attaque de même force dans la semaine ne la relance pas.

**Menaces**
- Se bloquer soi-même : mêmes contrôles que la liste de blocage, refaits à l'envoi ; administrateurs seulement, jeton du formulaire, trace dans l'audit.
- Nom de réseau dans l'adresse de la page : comparé aux réseaux du pays, sinon ignoré ; 200 caractères au plus ; échappé.
- Adresse de retour après un blocage : réécrite avec les seuls filtres connus, elle ne peut pas mener ailleurs.
- Faux échecs SSH écrits dans les logs : lus seulement dans le journal de `sshd`, comme avant ; 200 machines au plus.
- Grand écran : ronds écrits par le script comme du texte, jamais comme du HTML ; aucune adresse dedans.

**Coût** : voir `PROGRES.md`. **Tests** : `TestBloquerReseau`, `TestRetourAttaques`, `TestRapportOrigines`, `TestAttaquesSSH`, `TestAttaquesSSHTropTot`, `TestPortsVises`,
`TestSuiteCyber`, `TestAttaquesDirect`, `BenchmarkPortsEtAttaques`, `BenchmarkEvolution`.

## 517. Attaques : attaque SSH lente, suite d'un blocage, nettoyage du code (accord du 29/12) **[À valider]**

- **Alerte `SshAttaqueLente`** : par machine, 100 adresses différentes en un jour (UTC) et trois fois le plus gros des sept jours d'avant. Regarde aujourd'hui
  et hier : elle se ferme à la fin du lendemain. Lue dans `ssh_echecs`, déjà gardé : rien de plus sur le disque.
- **Pas deux alertes pour la même attaque** : si une heure de ces deux jours a déjà déclenché `SshAttaque` sur cette machine, la lente se tait.
- **Réseaux bloqués : la suite** : un blocage depuis la carte est suivi 30 jours, 20 réseaux au plus. Compté une fois par heure, jamais à l'ouverture de la page :
  - passées depuis : adresses de ce réseau qui ont encore passé le pare-feu ;
  - pas bloquées : celles qui ne sont pas dans la liste, avec un lien pour les ajouter ;
  - bloquées, passent encore : celles qu'on avait bloquées, avec trois machines au plus. Ces machines ne lisent sans doute pas la liste.
- **Bloqué de nouveau** : le compte repart. **« Ne plus suivre »** : ne débloque rien.
- **Nettoyage** : `golangci-lint` donnait 942 remarques, pas 14 (il en cachait la plupart). 847 sont des fermetures et des affichages sans suite à donner. Le tri est
  écrit dans `.golangci.yml` ; ce qui comptait est corrigé, et l'outil donne maintenant 0. Aucun changement voulu dans le fonctionnement.
- **Écarté** : les conditions que l'outil voulait retourner (`!(a && b)`) : moins lisibles, dont une dans la connexion.

**Honnêteté des chiffres**
- Le jour du blocage n'est pas compté : les adresses sont connues par jour, on ne sait pas si elles sont passées avant ou après.
- Sur les 7 derniers jours au plus. « Plus rien » veut dire : rien vu passer, pas que le réseau a cessé d'essayer.
- 5 000 couples adresse et machine gardés par jour : pendant une très grosse attaque, l'alerte compte au moins ce nombre.
- Alerte lente : rien les deux premiers jours de comptage. Une machine toujours attaquée par 100 adresses par jour n'alerte pas : c'est son habitude.

**Menaces**
- Nom de réseau envoyé par la page : gardé seulement s'il est bien celui d'une des adresses bloquées ; échappé à l'affichage.
- Suivi : administrateurs, jeton du formulaire. Taille bornée : 20 réseaux, les adresses d'un formulaire (100) par blocage.
- Blocage pendant le compte : le réglage est relu avant d'être écrit, sous le même verrou que la liste de blocage.

**Coût** : voir `PROGRES.md`. **Tests** : `TestAttaquesLentes`, `TestSuiteCyber`, `TestSuiviReseau`, `BenchmarkPortsEtAttaques`.

## 518. Moins de place sur le disque (accord du 29/12) **[À valider]**

- **Sauvegardes** : les programmes d'agent venus de GitHub n'y sont plus. Ils faisaient presque toute la taille de l'archive de chaque nuit : 18 Mo pour deux versions
  en x86 seul, 34 Mo avec l'ARM, soit 250 à 470 Mo pour 14 archives, et autant sur chaque copie distante. Ceux publiés à la main y restent : rien d'autre ne les a.
  - Après une restauration : « programme absent » sur la page des mises à jour, et un bouton pour le reprendre. En attendant, aucune mise à jour n'est proposée aux agents.
  - Les anciennes archives se restaurent comme avant.
- **Bases SQLite** : la place des lignes effacées est rendue au disque, à 4 h (fuseau des sauvegardes), si un quart de la base au moins est vide, et 16 Mo au moins.
  Une fois par semaine au plus par base. Le journal d'une base (`-wal`) est ramené à 16 Mo ; avant, il gardait la taille de sa plus grosse écriture.
- **Logs** : compression d'un cran au-dessus. Les anciens blocs se lisent sans rien changer.
- **Page Conservation** : la base de CrowdSec n'était pas comptée dans « base en tout ».
- **Écarté** : compresser les agents dans l'image (60 Mo par image, mais du code en plus à l'installation) ; bases en `auto_vacuum` (elles se fragmentent et écrivent plus à
  chaque effacement) ; un cran de plus pour les logs (30 Mo de mémoire de plus, 5 fois plus lent, pour 0,4 point).

**Menaces et pannes**
- Disque plein pendant la compaction : refusée s'il ne reste pas deux fois la partie utile de la base, plus 512 Mo.
- Arrêt brutal pendant la compaction : SQLite reprend la base d'avant. Deux minutes au plus, puis abandon sans dégât.
- Mémoire : la copie de travail est écrite dans le dossier des données (`SQLITE_TMPDIR`), pas en mémoire. L'image n'a pas de `/tmp` : essayé sans, comme dans l'image.
- Pages et réception attendent pendant la compaction d'une base (moins d'une seconde pour 50 à 120 Mo). Les agents renvoient ce qui n'est pas passé.
- Reprise sur GitHub : même contrôle que l'import (signature, puis empreinte), code 2FA, audit.

**Coût** : voir `PROGRES.md`. **Tests** : `TestCompacter`, `TestCompacterPeuVide`, `TestLimiteWAL`, `TestCompacterBases`, `TestVersionsGitHubHorsArchive`, `TestVersionAbsente`.

## 519. Ce qui remplit un disque (accord du 29/12) **[À valider]**

- **Agent** (assistant root, format 17, facultatif) : lit les disques locaux une fois par nuit, entre 2 h et 5 h selon le nom de la machine (les VM d'un même hôte ne
  lisent pas toutes ensemble). Relu plus tôt si une partition prend d'un coup 1 Gio et 5 % de sa taille, deux heures au moins après la lecture d'avant.
  Priorité la plus basse (processeur et disque), deux minutes au plus par lecture.
- **Envoyé** : 40 dossiers et 10 fichiers au plus par partition, 10 partitions, à partir de 100 Mio et de 1 % de la place prise ; cinq niveaux au plus. Un dossier dont presque tout est dans un
  seul sous-dossier n'est pas envoyé : le sous-dossier suffit.
- **Page d'une machine**, onglet Système : taille, part, écart avec la veille et la semaine d'avant (lus dans les métriques, rien de plus à garder). En tête, ce qui a le plus grossi.
  Place prise sans fichier retrouvé : dite, avec la commande pour voir quel programme garde un fichier effacé.
- **Alertes** « Disque plein » et « Disque bientôt plein » : bouton « Ce qui remplit le disque ».
- **Écarté** : effacer depuis mirador (l'agent ne fait que lire) ; `du` (un programme de plus, et sa sortie à relire) ; `fanotify` (coûte à chaque écriture).

**Menaces**
- Noms de dossiers : ils partent vers le serveur. Dans `/home`, un seul niveau sous le dossier de chaque personne. Un fichier n'est nommé que s'il est technique (log, archive, base,
  disque de VM). Aucun contenu lu. `MIRADOR_PLACE_DISQUE=non` coupe tout, dans le fichier de la machine seulement.
- Lien symbolique posé pour faire sortir la lecture d'un disque : le dernier maillon du chemin est refusé s'il est un lien, et le numéro du disque est contrôlé (sauf Btrfs).
- Disque qui ne répond plus : l'assistant écrit d'abord ses autres mesures, puis abandonne la lecture au bout de deux minutes.
- Nom de dossier piégé : texte échappé à l'affichage.

**Tests** : `TestMontagesDisque`, `TestPlaceDue`, `TestMesurerPlace`, `TestChoisirPlace`, `TestPlaceMachine`, `BenchmarkPlace`.

## 520. Relecture des sauvegardes (accord du 29/12) **[À valider]**

- Une fois par semaine, juste après une sauvegarde, la dernière archive locale est relue en entier : déchiffrement, empreinte de chaque fichier, contrôle de la base (`quick_check`).
  Sauvegardes arrêtées : elle est relue quand même.
- Archive abîmée : alerte critique « Sauvegarde de mirador illisible ». L'archive suivante est relue aussitôt, l'alerte se ferme si elle est bonne.
- Résultat sur la page Sauvegardes. L'aide dit maintenant ce qui n'est **pas** dans l'archive : flux bloqués, CrowdSec, trace des mails et rapports DMARC.
- **Pas fait** : relire les copies distantes. Il faudrait tout retélécharger, ce qui se paie souvent sur un stockage S3.

**Menaces et pannes**
- Disque du serveur presque plein pendant la relecture : l'archive n'est pas mise en cause, nouvel essai une heure après.
- La base relue est écrite en clair dans le dossier des données (là où est déjà la vraie), droits réservés au serveur, puis effacée. Reste d'une relecture coupée : effacé au bout d'un jour.
- 30 minutes au plus. Arrêt du serveur : la relecture s'arrête aussitôt.

**Tests** : `TestRelecture`, `TestRelectureEmpechee`, `BenchmarkRelire`.

## 521. Des alertes SSH aux logs (accord du 29/12) **[À valider]**

- Alertes « Attaque SSH » et « Attaque SSH lente » : bouton vers les connexions ratées de la machine, à la bonne heure (depuis le début de la journée pour l'attaque lente).
- Recherche sur `preauth`, mot que sshd écrit à la fin de chaque connexion coupée avant d'avoir réussi. Pas de lignes gardées pour la machine : c'est dit, sans lien vers une page vide.

**Coût** : une recherche bornée à l'ouverture de l'alerte, comme pour les autres. **Test** : `TestLogsDeLAlerte`.

## 522. Lien vers un bloc : titre visible (accord du 29/12) **[À valider]**

- **Défaut** : un lien vers un bloc d'une page (« Ce qui remplit le disque » depuis une alerte, par exemple) arrivait avec le titre du bloc caché sous les onglets
  de la machine, ou sous la barre du haut sur téléphone.
- **Correction** : le bloc s'arrête 70 px plus bas, dans toutes les pages. Une règle de style, aucun script.

**Coût et menaces** : rien de nouveau. **Vérifié** à 390, 768, 1024 et 1400 px.

## 523. Pannes annoncées plus vite, et mirador plus léger (accord du 29/12 : « Fais tout au mieux ») **[À valider]**

- **Sondes** : après un échec, second essai 20 s plus tard au lieu d'attendre le tour suivant (60 s d'habitude). Un troisième 8 s après, puis rythme
  normal : un service qui redémarre en moins d'une demi-minute n'envoie rien. Il faut toujours deux échecs de suite.
- **Alertes** : les règles sont relues dès qu'une sonde tombe ou revient, au lieu d'attendre leur tour. Le message part à la fin de l'attente, pas au tour de 5 s d'après.
- **Mémoire du serveur** : compression des logs avec une fenêtre de 512 Kio au lieu de 8 Mio ; deux moteurs de calcul partagés au lieu de deux par lecteur ;
  pages préparées à leur première ouverture, 24 gardées par langue (18 Mio par langue avant, 2 à 7 après, 2 ms par page préparée).
- **Courbes des tableaux** : gardées 10 s, 200 000 points au plus (3 Mio). Plusieurs écrans sur le même tableau : un seul calcul.
- **Agent** : durée et erreurs de chaque collecteur envoyées seulement s'il dépasse 0,5 s ou s'il a raté. Une série sur sept en moins.
- **Développement** : tests GitHub en cinq lots, contrôle ARM 32 bits dans `make verif`.
- **Écarté** : second essai à 10 s (fausses alertes au redémarrage) ; garder les courbes des comptes limités.

**Menaces**
- Courbe d'un autre compte montrée à un compte limité : rien n'est gardé ni repris pour lui, ses mesures sont toujours filtrées à la lecture.
- Service en panne harcelé d'essais : deux essais rapprochés au plus par panne, puis rythme normal.
- Faute dans une page vue seulement à l'ouverture : un test prépare les 119 pages dans les deux langues.

**Tests** : `internal/sondes/rapproche_523_test.go`, `echeance_523_test.go`, `sondes_reveil_test.go`, `TestApresSonde`, `TestToutesLesPages`, `TestPagesOubliees`, `TestCourbesGardees`,
`TestCourbesGardeesPlace`, `TestMesuresInternesUtiles`.

## 524. Pages à jour au moment du changement (accord du 29/12) **[À valider]**

- **Avant** : Vue d'ensemble, Alertes, Machines, Sondes, Conteneurs, Événements et écran mural se rechargeaient toutes les 30 s ou plus.
- **Maintenant** : le serveur annonce « les alertes ont changé », et la page redemande seulement les blocs concernés, 2 s plus tard au plus. Le rechargement régulier reste, en secours.
- **Jamais dérangé** : rien ne bouge pendant une saisie, une sélection de texte, une case cochée ou un menu ouvert ; la mise à jour attend la fin. Filtres et recherche gardés.
- **Techniquement** : flux `GET /changes` (comme « Attaques en direct »). Il ne transporte que le nom du sujet, jamais une donnée. Coupé quand l'onglet est caché.
- **Écarté** : WebSocket (une dépendance et un protocole de plus, sans rien apporter ici) ; envoyer les blocs tout faits (il faudrait les droits de chacun pour chaque annonce).

**Menaces**
- Compte limité : prévenu seulement pour ses machines, sinon il saurait qu'il se passe quelque chose ailleurs.
- Beaucoup d'onglets ouverts : 64 flux au plus, deux secondes au moins entre deux annonces, fin de session revérifiée. Au-delà, la page garde son rechargement régulier.
- Page rechargée en fond : ne compte pas comme une action, la session expire comme avant.

**Tests** : `vivant_test.go`, `annonces_test.go`, `annonces_serveur_test.go`, `TestRechargementGardeLaSaisie`.

## 525. CrowdSec toutes les 15 secondes, page ouverte (accord du 29/12) **[À valider]**

- CrowdSec et Cybersécurité ouvertes : alertes récentes lues toutes les 15 s, au lieu d'une minute. Personne ne regarde : une fois par minute, comme avant.
- Un bannissement fait ailleurs apparaît sans recharger la page.
- Lecture rapide des seules alertes récentes ; la liste complète des bannissements garde son rythme.

**Menaces** : CrowdSec trop sollicité : une seule lecture pour toutes les pages ouvertes, arrêtée 40 s après la dernière. Un compte limité ne peut pas la lancer.
**Test** : `TestLectureRapide`.

## 526. Conteneurs en direct (accord du 29/12) **[À valider]**

- Page Conteneurs : processeur et mémoire chaque seconde, tant qu'elle est ouverte. Bouton « En direct » pour mettre en pause.
- **Agent** : lit deux petits fichiers du noyau par conteneur (cgroup v1 ou v2). Docker n'est pas interrogé : sa réponse coûte 1 à 2 s de calcul par conteneur.
- **Limites** : agent 0.52.0 ou plus, Linux, 200 conteneurs par machine, 20 machines par page. Les autres gardent leur relevé habituel.
- **Rien de gardé** : ni sur le disque, ni en mémoire, à part le dernier relevé.

**Menaces**
- Agent piraté qui envoie de faux noms ou trop de lignes : 200 conteneurs et 40 Kio au plus, texte écrit sans HTML, et seuls les conteneurs déjà dans la page changent.
- Compte limité : ses machines seulement, contrôlées à l'ouverture du flux et ensuite.
- Aucun port ouvert, aucune commande : le serveur dit seulement « quelqu'un regarde », comme pour la bande passante.
- Processus remplacé par un autre avec le même numéro : l'identifiant du conteneur est vérifié dans le chemin.

**Tests** : `internal/agent/direct/conteneurs_test.go`, `TestHubConteneurs`, `TestBoucleDirectConteneurs`, `TestConteneursDirect`, `TestSaitDirectConteneurs`.

## 527. Fiche d'une alerte et dernières pages à jour toutes seules (accord du 29/12 : « Fais 1 et 2 ») **[À valider]**

- **Fiche d'une alerte** : état, valeurs, prise en charge, incident et courbe suivent la panne. À la fin de l'alerte, les boutons partent.
- **Aussi** : fiche d'un incident, Tunnels, Tâches planifiées, Sauvegardes, et la sauvegarde de mirador (« en cours », « réussie »).
- **Même mécanisme** que le § 524 : 2 s environ après l'annonce, sinon une fois par minute. Nouvelles annonces :
  - une tâche **suivie** vient de finir, ou un signal curl arrive ;
  - la sauvegarde du serveur commence, finit ou est relue ;
  - un tunnel s'ouvre ou se coupe, un serveur Pangolin ne répond plus.
- **Rien ne se perd** : zoom de la courbe, commentaire commencé, volets ouverts. Tant qu'on écrit dans un bloc, il attend.
- **Pas la page Configuration des agents** : ce ne sont que des réglages, rien n'y change tout seul.
- **Coût** : aucun sans page ouverte. Page ouverte : une lecture de 4 à 9 ms par minute, et à chaque annonce.
  Les tâches non suivies et les octets des tunnels n'annoncent rien : ils changent sans arrêt.

**Menaces** : les mêmes qu'au § 524. L'annonce ne dit que le sujet (« taches », « tunnels ») ; un compte limité n'est prévenu que pour ses machines.

**Tests** : `TestFicheAlerteVivante`, `TestPagesVivantes`, `TestPingPrevient`, `TestNoteurPrevient`, `TestDeuxServeurs`, `TestPlanificateur`.

## 528. Interface essayée dans Firefox et Safari (accord du 29/12) **[À valider]**

- **Avant** : seul Chrome avait servi aux essais.
- **Maintenant** : à chaque changement de l'interface, GitHub ouvre 28 pages dans Firefox et dans WebKit, le moteur de Safari, en 390, 768 et 1400 px.
- **Contrôlé** : connexion avec le code 2FA, aucune erreur de script ni règle de sécurité refusée, aucune page qui déborde, mise à jour toute seule,
  jour et nuit, courbes, recherche rapide, menus.
- **Outil** : Playwright (licence Apache-2.0), figé par son verrou, dans `.github/navigateurs/`. Rien n'en va dans les binaires. Données inventées
  (serveur de démonstration), certificat jetable créé pendant l'essai.
- **Limite** : WebKit sous Linux n'est pas tout à fait le Safari d'un iPhone. Notifications, application installée et clavier de l'iPhone restent à essayer à la main.
- **Premier passage (29/12)** : Firefox 162 et WebKit 27.2, aucun défaut dans mirador. Téléphone : boutons un peu plus hauts au doigt, comme voulu.
- **Coût** : 5 minutes GitHub environ, seulement si l'interface change. Rien sur le VPS ni sur les machines.

**Menaces** : paquet npm piégé. Version et empreinte figées, scripts d'installation du paquet coupés, tâche sans secret et en lecture seule.

**À la main** : `node .github/navigateurs/essai.js 127.0.0.1:18080 /tmp/secret firefox webkit`, démonstration lancée (`CLAUDE.md`).

## 529. Incident long lisible (accord du 29/12 : « Fais 1 à 6 ») **[À valider]**

- **Défaut** : un incident de plusieurs jours montrait « 14:06 → 14:42 » sans date, et la frise perdait le début.
- **Maintenant** : la date est écrite dès que l'incident passe minuit. La frise garde les 5 premiers événements et les 9 derniers, et dit combien manquent.
- **Aussi** : une autre machine bavarde ne chasse plus les événements de l'incident. Chaque machine de l'incident est lue à part (5 au plus).
- **Coût** : 9 ms par affichage. Lectures en plus seulement si l'incident dure plus d'une heure.

**Menaces** : aucune donnée nouvelle ; un compte limité ne voit que ses machines, comme avant.
**Test** : `TestIncidentLong`.

## 530. Fiche d'une machine à jour toute seule (accord du 29/12) **[À valider]**

- **Suivent** : état du titre, message « muette », tuiles, matériel, alertes, frise, changements, système, paquets, tâches, services, sondes, chiffres des onglets.
- **Ne bougent pas** : formulaires, notes, onglet Réglages. Les courbes et « En ce moment » avaient déjà leur propre rythme.
- **Gardés** : onglet, volets ouverts, filtre des services, « Lire la suite » ouvert sur téléphone.
- **Clic en cours** : rien n'est remplacé entre l'appui et le relâché (dix secondes au plus), sur toutes les pages.
- **Coût** : 11 à 14 ms par lecture, une fois par minute et par page ouverte, et à chaque annonce. Rien sans page ouverte.

**Menaces** : les mêmes qu'au § 524.
**Test** : `TestFicheMachineVivante`.

## 531. Autres pages à jour toutes seules (accord du 29/12) **[À valider]**

- **Pages** : fiches d'une sonde, d'un conteneur et d'une application ; Applications, Certificats, Échéances, Disques, Consommation, Coupures.
- **Écartées** : Connexion Internet et Disponibilité (calculées sur des jours), mises à jour et IPAM (formulaires dans les listes), réglages.
- **Coût** : 3 à 8 ms par lecture, page ouverte seulement.
- `onglet-systeme.png`, qui ne servait à rien, est supprimé du dépôt.

**Menaces** : les mêmes qu'au § 524.
**Test** : `TestPagesVivantes`.

## 532. Copies distantes relues chaque mois (accord du 29/12) **[À valider]**

- **Avant** : seule l'archive locale était relue (§ 520). Une copie abîmée sur le NAS ou le S3 ne se voyait que le jour où on en avait besoin.
- **Maintenant** : une fois par mois et par destination, juste après une sauvegarde, la dernière copie est téléchargée et contrôlée en entier.
- **Copie abîmée, absente ou d'une autre taille** : alerte critique `CopieDistanteIllisible`. La copie suivante est relue aussitôt ; bonne, elle ferme l'alerte.
- **Clé S3 qui ne peut qu'écrire** : c'est le réglage le plus sûr. Pas d'alerte ; la page Sauvegardes dit que la copie n'est pas relue.
- **Réseau coupé ou disque du serveur plein** : ce n'est pas la faute de la copie. Nouvel essai le lendemain ; réseau : trois fois, puis le mois suivant.
- **Coût** : un téléchargement par mois et par destination. Lecture au fil de l'eau : 1 Mio de mémoire en plus, seule la base est écrite, le temps du contrôle.
  Une heure au plus par destination ; une sauvegarde demandée pendant ce temps attend.

**Menaces**
- Destination piratée qui envoie sans fin : la taille est comparée avant de lire, et la lecture s'arrête à la taille attendue.
- Archive piégée : mêmes contrôles qu'une restauration (chiffrement vérifié, chemins, tailles). Rien n'est restauré.
- Clé : aucun droit de plus n'est demandé. Le secret reste chiffré en base et n'apparaît pas dans les messages.
- Faux serveur SFTP : l'empreinte est vérifiée, comme pour l'envoi.

**Tests** : `TestRelectureDistanteSFTP`, `TestRelectureDistanteS3`, `TestCopiesDistantesAffichees`.

## 533. Bibliothèques à jour (accord du 29/12) **[À valider]**

- Neuf bibliothèques directes : Prometheus 3.17, common 0.75, compress 1.21, gRPC 1.86, `x/crypto` 0.62, `x/net` 0.65, `x/term` 0.49, AWS 1.51.3, go-ipmi 0.9.3.
- **Prometheus 3.17** : calculs de requêtes plus légers, corrections du stockage. Aucun changement à faire dans mirador ; la base des métriques garde son format.
- **Licences** : contrôlées (`make verif`), toutes compatibles GPL-3.0.
- **Taille** : serveur +1,4 % (52,7 Mo), agent +0,3 % (10,8 Mo).
- **Mémoire et processeur** : voir `PROGRES.md`.

**Menaces** : bibliothèque piégée. Versions et empreintes figées dans `go.sum`, vérifiées par le serveur public de Go.

## 534. Domaines : par domaine, et à jour toute seule (accord du 29/12 : « Fais tout ») **[À valider]**

- **À faire** : rangé par domaine, le plus grave d'abord. Seul le premier est ouvert ; les conseils facultatifs sont à part.
- **Chiffres en tête** : prochaine fin de domaine, points à corriger, prix par an.
- **Fins de domaine** : les 12 prochains mois. Les noms sans date connue sont écrits dessous.
- **Fiche** : une seule liste de protections (en place, à revoir, facultatif). Notes en lecture, « Modifier » ouvre le formulaire.
- **À jour toute seule** : après une lecture du registre, du DNS ou des certificats, ou un point accepté. Nouveau sujet `domaines` (§ 524).
- **« C'est voulu »** : un même problème vu par deux contrôles s'accepte en un clic.
- **Coût** : 3 à 4 ms par lecture, page ouverte seulement. Rien de plus n'est gardé.

**Menaces** : l'annonce dit seulement « domaines », sans nom ni contenu. Un clic accepte 20 points au plus, avec les mêmes droits et contrôles qu'avant.
**Tests** : `TestGrouperAFaire`, `TestFinsParMois`, `TestAccepterPlusieursPoints`, `TestDomainesVivants`.

## 535. Textes plus courts, un seul mot par chose (accord du 29/12) **[À valider]**

- **Longueur** : 200 caractères au plus par texte de page (le plus long en avait 484). Le détail utile passe sous « En savoir plus ».
- **Mêmes mots** : « jeton » (plus « token »), « exporteur », « mail », « silence » (plus « sourdine »), « règle de silence » (plus « inhibition »),
  « retenir » un certificat et « toujours suivre » une machine (plus « épingler »).
- **Trois verbes** : « supprimer » pour de bon ; « retirer » d'une liste ; « effacer » un filtre. Windows garde « Journal effacé ».
- **« empreinte »** reste : c'est le mot exact pour une clé ou un certificat.
- **Notes des règles** : plus de « SPEC § … » ni de « demande du … » à l'écran, même pour les notes déjà en base (nettoyées à l'affichage).
- **Pas changés** : la réponse « token refusé » (les agents et Ansible la lisent), les noms de fichiers, les commandes, et le texte des règles
  d'alerte (déjà dans les bases, un texte changé pourrait passer pour une règle modifiée).
- **Coût** : aucun.

**Menaces** : un texte raccourci qui cacherait un risque. Les avertissements (données envoyées dehors, suppression définitive, mot de passe chiffré) sont gardés dans la partie visible.
**Tests** : `TestTextesDesPages` (longueur, mots abandonnés), `TestNoteLisible`.

## 536. Interface plus simple (accord du 29/12 : « Fais tout ») **[À valider]**

- **Cybersécurité** : « C'est voulu » et « Redire dans 30 jours » dans « ⋯ » ; cases pour en traiter plusieurs d'un coup (200 au plus).
  Menu et onglet comptent la même chose (les graves) ; la première case donne le total et les graves.
- **Sondes** : « Vérifier » reste visible ; modifier, mettre en pause et supprimer dans « ⋯ ».
- **Fiche d'une machine** : notes en lecture, « Modifier » ouvre le formulaire.
- **Alertes** : rangement dans « Affichage ▾ », deux rangées d'onglets au lieu de trois ; blocs repliés tous pareils.
- **Menu de gauche** : compte, aides et thème s'ouvrent en cliquant sur le nom ; se déconnecter reste à un clic.
- **Courbes** : « agrandir » visible, le reste dans « ⋯ » (au téléphone aussi, où PNG et CSV manquaient).
- **Messagerie** : premier message montré d'office sur grand écran, sans changer l'adresse de la page.
- **Partout pareil** : « OK » et « À jour » en vert, « + Nouvelle règle » en bouton, titres sans majuscules, « Échec » sans répétition,
  filtres des alertes à partir de 6 alertes, 24 px au moins pour ce qui se touche au téléphone.
- **Coût** : aucun relevé en plus ; une lecture de message en plus à l'ouverture de Messagerie, sur grand écran seulement.

**Menaces** : accepter trop de points d'un coup cacherait un vrai problème. Il faut cocher, la barre dit combien, et tout se remet depuis « points acceptés ».
Mêmes droits et même jeton de formulaire qu'avant ; un seul point mal formé, et rien n'est écrit. Supprimer une sonde demande toujours confirmation et code 2FA.
**Tests** : `TestLotCyber`, `TestAccepterUnLot`, `TestPagesRangees`.

## 537. Plantage du serveur : noms gardés après la lecture (29/12) **[À valider]**

- **Vu** : `fatal error: fault`, code de sortie 2, version 0.49. Docker a relancé le serveur en une seconde. Même défaut jusqu'à la 0.52.0.
- **Cause** : la base des mesures prête ses textes sans les copier. La liste des machines supprimées (§ 160) les gardait 10 s ;
  le fichier d'où ils venaient a été effacé pendant ce temps (ménage normal de la base). Go ne peut pas rattraper cette erreur.
- **Quand** : seulement s'il reste des mesures d'une machine supprimée, et si le ménage tombe dans ces 10 s. D'où sa rareté.
- **Correction** : `metriques.Valeurs` copie les noms avant de fermer la lecture ; plus aucun autre code ne lit ces listes directement.
- **Coût** : la copie d'un nom par machine toutes les 10 s au plus, quand une page lit des mesures.

**Menaces** : aucune donnée exposée ; l'effet était un arrêt d'une seconde, avec jusqu'à 30 s de logs non écrits.
**Ailleurs** (relu le 29/12) : aucun autre cas. Seule la base des mesures prête des fichiers ouverts ; ses séries et courbes sont copiées par Prometheus.
Le comptage des logs prête aussi ses textes, mais ne garde que des nombres. SQLite, agent, collecteur, lectures Windows : textes copiés.

**Tests** : `TestValeursApresFermeture` (reproduit le plantage avec l'ancienne lecture), `TestResultatsApresFermeture` (dix sortes de requêtes
relues après la fermeture de la base), `TestValeursSeulement` (interdit d'y revenir).

## 538. Liste de blocage : plusieurs essais avant l'échec (accord du 29/12) **[À valider]**

- **Vu** : « mirador-blocage.service en échec sur mail », pour un arrêt d'une seconde du serveur. Le script avait reçu autre chose qu'une liste (sans doute une page du proxy) et l'avait refusé, à raison. Le script n'essayait qu'une fois.
- **Maintenant** : cinq essais, après 10, 20, 40 puis 60 s, si mirador ne répond pas ou si ce qui arrive n'est pas une liste. Une mise à jour du serveur ou une petite coupure ne donne plus d'alerte.
- **Toujours signalé** : panne de plus de deux minutes environ, contenu refusé cinq fois de suite, plus aucune lecture depuis 3 h (§ 326).
- **À l'installation** : un seul essai, l'erreur se voit tout de suite.
- **Script version 4**, à relancer une fois par serveur ; les versions 2 et 3 marchent encore, sans avertissement dans mirador. Ses fichiers systemd sont lisibles par tous (aucun secret dedans) : systemd ne s'en plaint plus.
- **Coût** : rien de plus quand le premier essai réussit ; sinon quatre petites requêtes de plus par quart d'heure et par serveur.

**Menaces** : l'adresse de lecture reste donnée à curl par l'entrée standard (invisible dans `ps`) ; contrôle des lignes et ancienne liste gardée : inchangés.
**Tests** : `TestScriptBlocageEssais` lance le vrai script, avec de faux curl, nft et sleep.

## 539. Cartes Flux bloqués et Trafic web : ronds lisibles (retour du 29/12) **[À valider]**

- **Vu** : les ronds d'Europe se couvraient, leurs chiffres se mélangeaient à la couleur des pays, et le Canada était montré dans l'Arctique.
- **Maintenant**, comme la carte de Cybersécurité (§ 515) : ronds pleins, zoom sur l'Europe, deux ronds proches se poussent. Un clic sur un rond filtre par pays.
- **Combien** : les 5 premiers pays hors d'Europe et les 8 premiers d'Europe. La couleur des pays dit le reste.
- **En direct** : le rond du pays s'allume, son chiffre reste lisible ; les traits passent dessous. Un pays d'Europe s'allume dans le zoom.
- **Tablette et écran moyen** : « Top pays » passe sous la carte ; il cachait l'Asie du Sud-Est.
- **CrowdSec et grand écran** : seulement les places corrigées (Canada, Russie…).

**Menaces** : aucune nouvelle, mêmes chiffres, même échappement. **Coût** : voir `PROGRES.md`. **Tests** : `TestRondsDesPays`, `TestGabaritsAvecDonnees`.

## 540. Alerte « Processeur pris par l'hébergeur » (accord du 29/12) **[À valider]**

- **Vu** : « CPU élevé » sur un VPS, alors que ses programmes n'utilisaient que 4 %. L'hyperviseur lui prenait 37 à 43 % du processeur (« steal »), visible seulement dans les graphiques.
- **Nouvelle alerte**, posée d'office : plus de 10 % pendant 5 min, avertissement, fin sous 5 %. Elle dit quoi envoyer à l'hébergeur.
- **« CPU élevé » et charge** : ligne « Raison » avec la part prise par l'hébergeur et celle de la machine, dans le message et sur la page de l'alerte. Rien sous 5 %.
- **Les deux peuvent sonner** : « CPU élevé » reste vrai, et sa raison dit pourquoi.
- **Pourquoi 5 min** : l'incident du 29/12 a duré dix minutes ; un délai de dix minutes l'aurait manqué.
- **Corrigé au passage** : la courbe d'une alerte écrite « 100 × … » (comme « CPU élevé » créée depuis le modèle) était en secondes ; elle est en %.
- **Windows et FreeBSD** : cette mesure n'existe pas, rien ne sonne. Les raisons sont aussi traduites dans les messages en anglais.

**Menaces** : aucune donnée nouvelle ; le nom de la machine est échappé dans la requête. **Coût** : une lecture de quelques compteurs par minute : 0,4 ms pour 40 machines ; la raison, 0,2 ms par message ou page ouverte. Rien de plus sur le disque ni sur les agents.
**Tests** : `TestProcesseurPrisParHebergeur` rejoue l'incident du 29/12.

## 541. Agent arrêté par sa propre limite de mémoire (retour du 29/12) **[À valider]**

- **Vu** : « Processus tué (manque de mémoire) » sur un serveur de mails, 260 000 fichiers. Le programme tué est l'assistant root, limité à 100 Mio par systemd ; la machine ne manquait de rien.
- **Cause** : pour connaître la taille d'un fichier, le noyau garde sa fiche en mémoire, et systemd la compte dans la limite. Sur ext4 avec le noyau 6.8 (Ubuntu 24.04), à ce moment-là, le noyau n'a pas le
  droit de jeter les anciennes fiches : il arrête le programme. Reproduit avec ce noyau : 16 Mio pour le programme, 92 pour les fiches.
- **Cherché ailleurs** (« Regarde si le problème n'est pas encore ailleurs »), toutes les lectures de dossiers relues. Même arrêt reproduit à deux autres endroits :
  - assistant root : fichiers SUID des dossiers ouverts à tous (§ 512) ;
  - **agent principal** : sonde « dossier » (200 000 fichiers, limite de 150 Mio). La sonde « fichier » avec un joker a la même forme, en plus petit : corrigée aussi.
- **Pas concernés** : serveur (il ne regarde que ses propres fichiers), collecteur et mise à jour du serveur (aucune lecture de ce genre), certificats (10 000 noms au plus, puis le programme s'arrête).
- **Correction**, dans `internal/agent/memfiches` : au premier fichier puis tous les 2 048, l'agent regarde sa mémoire. Aux trois quarts de la limite, il en demande un peu trop puis la rend : à cet instant, le noyau
  peut jeter les fiches. Une demande à la fois, même si plusieurs sondes tournent.
- **Lecture des disques arrêtée en route** : l'essai est noté avant de commencer (format 18, facultatif). Pas de nouvel essai avant la nuit suivante ; avant, il recommençait tous les quarts d'heure.
- **Écarté** : `MemoryHigh` dans le service (marche aussi, mais il faudrait relancer le script sur chaque machine) ; une limite plus haute (il suffirait de plus de fichiers).

**Menaces** : un compte sans droits pouvait arrêter l'assistant avec beaucoup de fichiers dans `/tmp`, et couper les mesures qui suivent ; ce n'est plus le cas. Aucun droit de plus, limites inchangées.
**Coût** : voir `PROGRES.md`. **Tests** : `TestSuivi`, `TestPlaceEssaiPasFini`, et essais dans une machine virtuelle au noyau 6.8.0-163.

## 542. Trafic web : pages de mirador plus comptées comme lentes, bouton « Masquer » (accord du 29/12) **[À valider]**

- **Vu** : « À regarder » disait mirador lent. Ses pages gardent une connexion ouverte pour se mettre à jour toutes seules ; le proxy note sa durée (des minutes), et mirador la prenait pour un temps de réponse.
- **Maintenant** : l'agent reconnaît ces connexions par leur chemin (`protocole.FluxConsole`). La requête reste comptée, pas sa durée. En direct, « plus lent que » ne les montre plus.
- **Limite** : si mirador est servi sous un sous-chemin, ou si le chemin manque au journal, rien ne change. Les autres sites avec des connexions gardées ouvertes restent signalés : pour eux, « Masquer ». Rien à changer dans Traefik (choix de l'utilisateur).
- **« Masquer »** sur chaque ligne de « À regarder », pour les administrateurs. Site muet ou trafic inhabituel : 14 jours ; erreurs ou lenteur : sans date de fin. « Masqués » les liste, avec « Remettre ».
- **Seulement à l'écran** : les alertes ne changent pas. Une autre raison sur le même site est toujours montrée.

**Menaces** : un masque peut cacher un vrai défaut : administrateurs seulement, noté dans l'audit, liste visible, 500 au plus. Retour après le clic : page de mirador seulement.
**Coût** : une lecture de réglage par page ; une comparaison de texte par requête web lue. **Tests** : `TestFluxConsole` (toute page en direct ajoutée plus tard doit être reconnue), `TestFluxMiradorPasLents`, `TestMasquerTraficWeb`.

## 543. Un chiffre ouvre ce qu'il compte (demande du 29/12) **[À valider]**

- **Demande** : cliquer sur le chiffre d'une adresse pour voir exactement ce qui a été bloqué, et pareil sur les pages semblables.
- **Cybersécurité › Attaques** : chaque chiffre ouvre la fiche de l'adresse au bon endroit, sur la même période. Le total de la fiche est celui du tableau.
- **Fiche d'une adresse** : choix de la période (depuis hier, 1, 3 ou 7 jours) et nouveaux blocs : par quel pare-feu, vers quel port, par quelle règle ; messagerie (boîtes essayées, messages refusés).
- **Ports par adresse** : le serveur ne les gardait pas. Il note maintenant, chaque heure, les 100 adresses les plus bloquées et 6 ports chacune, 7 jours. Le reste est compté en une ligne « pas notés un par un » : la somme est toujours juste. Les blocages d'avant la mise à jour y sont aussi.
- **Pareil sur** : Flux bloqués (adresses insistantes), Messagerie (adresses, et « qui essaie » pour une boîte), CrowdSec (événements d'une alerte), classements de Trafic web (requêtes en direct).
- **Laissés tels quels** : réseaux entiers, « Blocages » de la messagerie (la raison est déjà sur la ligne), origines, sources DMARC.

**Menaces** : la fiche reste réservée aux administrateurs ; un compte en lecture garde des chiffres sans lien. Ports, règles et noms de boîtes viennent de l'extérieur : échappés. Un balayage de ports ne remplit rien : 20 détails par adresse et 10 000 par heure en mémoire, 600 lignes par heure sur le disque.
**Coût** : voir `PROGRES.md`. **Tests** : `TestPortsAdresse`, `TestFicheAdresse`, `TestFicheAdresseMessagerie`.

## 544. « Chercher dans les logs » d'une adresse : rapide (retour du 29/12) **[À valider]**

- **Vu** : le bouton de la fiche d'une adresse est lent. Il cherche l'adresse comme un morceau de texte : le serveur relisait tous les logs des 24 h.
- **Maintenant** : chaque bloc de logs garde aussi, dans son petit index, les adresses IPv4 entières. Le serveur saute les blocs où l'adresse n'est pas.
- **Adresse entière** : chercher `203.0.113.7` ne montre plus `203.0.113.71`.
- **Logs déjà là** : pas réécrits. Ils sont encore tous ouverts, mais leurs lignes ne sont plus découpées si le texte cherché n'y est pas. La pleine vitesse vient un jour après la mise à jour.
- **Toute recherche de texte y gagne** : les mots du milieu d'une phrase passent aussi par l'index.
- **Écarté** : chercher les quatre nombres comme des mots (trop courants) ; un index de plus sur le disque.

**Retour en arrière** : une version plus ancienne lit ces blocs sans rien changer (le nombre de fonctions du filtre est écrit dans chaque bloc).
**Menaces** : aucune donnée nouvelle ; un log rempli d'adresses agrandit un peu l'index de son bloc, comme des mots.
**Coût** : voir `PROGRES.md`. **Tests** : `TestAdresses`, `TestChercherAdresse`, `TestAdresseBlocAncien`.

## 545. « En direct » au téléphone dans Attaques (retour du 29/12) **[À valider]**

- Le bouton était caché sous 640 px : la page était pensée pour un écran mural. Il est montré partout et s'appelle « En direct ».

**Menaces, coût** : aucun ; même page, mêmes droits. **Test** : vérifié à 390, 768, 1024 et 1400 px.

## 546. Machines : un seul compte des problèmes (retour du 29/12) **[À valider]**

- **Vu** : « 13 problèmes » en haut de la page Machines, 2 seulement en défilant, sans dire lesquels.
- **Cause** : trois comptes différents. La case « À regarder » laissait de côté les machines muettes et les paquets de sécurité ; le filtre « Problèmes » et les titres des blocs les comptaient ; la pastille du menu compte les machines où il reste des éléments « à valider ».
- **Un problème** : machine muette ou jamais vue, alerte en cours, disque bientôt plein, mise à jour de l'agent en échec. Même nombre dans la case, le filtre et les blocs.
- **Paquets de sécurité** : comptés à part, « 3 à mettre à jour » à côté du nom du bloc. Ils ont déjà leur case et leur filtre.
- **Pastille du menu** : inchangée ; un filtre « À valider (13) » montre maintenant ces machines.
- **La raison est écrite** : une seule alerte, son nom, et un clic l'ouvre ; plusieurs, un clic mène à leur liste. La présentation « Tableau » a une colonne « À regarder » : une alerte ou un disque plein n'y était écrit nulle part.

**Menaces** : aucune donnée nouvelle, mêmes droits ; noms d'alertes échappés. **Coût** : aucune lecture de plus. **Test** : `TestUnSeulCompteDeProblemes`.

## 547. Fiche d'une adresse : le protocole quand il n'y a pas de port (retour du 29/12) **[À valider]**

- **Vu** : 5 529 paquets « autres, pas notés un par un », alors que c'est de l'ICMP.
- **Cause probable** : ces paquets datent d'avant la 0.55.0, qui a commencé à garder ports et protocoles par adresse. Depuis, un ping bloqué est bien noté (vérifié avec une vraie ligne de journal).
- **Maintenant** : sans port, la fiche écrit le protocole (« ICMP », « GRE »). Pour les anciens paquets : « protocole et port pas notés », avec un lien vers les logs.
- **Date corrigée** : cette ligne donnait l'heure du dernier blocage tout court ; elle donne celle du dernier blocage sans détail.
- **Écarté** : retrouver le protocole des anciens paquets dans les logs. Ces lignes disparaissent seules en 7 jours.
- **Anglais** : la colonne « Paquets » s'affichait « Packages » ; elle dit « Paquets bloqués » (« Blocked packets »).

**Menaces** : aucune donnée nouvelle ; protocole échappé. **Coût** : une petite lecture de plus par la clé, seulement s'il reste des paquets sans détail. **Tests** : `TestICMPNote`, `TestPortsAdresse`, `TestFicheAdresse`.

## 548. « Mon réseau » entier au téléphone (retour du 29/12) **[À valider]**

- **Vu** : au téléphone, le schéma de Flux bloqués faisait 760 px de large. On ne voyait que « d'où ça vient » ; il fallait le faire glisser.
- **Maintenant** : jusqu'à 640 px, les trois colonnes tiennent dans l'écran. Même dessin, places resserrées par le script ; pays, pare-feu et ports restent cliquables.
- **Pour gagner la place** : nom de pare-feu coupé après 10 lettres s'il en a plus de 11 ; type du pare-feu et nom du service non écrits (ils sont juste en dessous, dans les choix et « Chemins »).
- **Écarté** : un deuxième dessin fait par le serveur (page plus lourde pour tout le monde) ; réduire l'image entière (textes illisibles).
- Sans JavaScript, et de 641 à 900 px : comme avant, à faire glisser.

**Menaces** : aucune. **Coût** : un calcul dans le navigateur, une fois par changement de largeur. **Test** : `TestPlacesDuSchemaTelephone`, puis vérifié à 320, 390, 430, 640, 768 et 1400 px.

## 549. « Sources » des flux bloqués en clair (retour du 29/12) **[À valider]**

- **Vu** : « Journalisation : reçues » et « Bloqués 24 h » ne disent pas de quoi on parle.
- **Maintenant** : une phrase en haut du bloc (« Un pare-feu écrit dans ses logs les paquets qu'il bloque. mirador lit ces logs et compte les paquets. ») ; colonnes « Logs du pare-feu », « Paquets bloqués, 24 h » et « Dernier blocage ».
- **États** : « reçus par mirador », « aucun blocage écrit en 24 h », « aucun » (règle LOG à ajouter), « lecture désactivée », « inconnue ». Dessous, la conséquence : si la règle limite les lignes écrites, il peut y avoir plus de paquets bloqués que le nombre affiché.

**Menaces, coût** : aucun, textes seulement. **Test** : `TestEtatsSources`.

## 550. Documentation réécrite et aide rangée par sujet (demande du 30/12) **[À valider]**

- **Vu** : l'aide faisait 68 sections à la suite, dans l'ordre où les fonctions sont arrivées ; les pages étaient des listes serrées, pleines de renvois à ce cahier des charges.
- **Maintenant** : `docs/aide.md` et `docs/en/help.md` sont rangés en dix sujets (interface, machines, alertes, cybersécurité, messagerie et domaines, VM et bases, sauvegardes, réseau et sondes, équipements, trafic web). Toutes les pages publiées de `docs/` sont réécrites en phrases simples, dans les deux langues.
- **Gardé** : toutes les ancres, donc les liens « En savoir plus » des versions déjà installées ; les commandes. Trois ancres étaient posées devant la mauvaise section (`conservation-plafonds`, `installation-agent`, `machines-en-attente`), une devant un sous-titre (`schema-export`) : remises à leur place.
- **Corrigé d'après le code** : l'agent Windows lit quelques événements du journal Sécurité ; plusieurs machines en attente s'approuvent d'un coup ; le collecteur peut aussi écouter en UDP 2055 ; noms de boutons qui avaient changé.
- **Écarté** : un fichier par sujet dans le dépôt (les liens des versions installées visent `aide.md#…`). Le site, lui, en fait dix pages.
- **Règle** : un chapitre de l'aide (`##`) ajouté ou retiré se reporte dans `SUJETS`, dans `outils/construire-docs.py` du site.

**Menaces, coût** : aucun, textes seulement. **Test** : `TestLiensDocs` (pages et ancres visées par l'interface), puis les liens vers la documentation dans tout le dépôt.

## 551. « Mirador » avec sa majuscule et deux textes corrigés (demande du 30/12) **[À valider]**

- **Vu** : le site et la documentation écrivent « Mirador », l'interface « mirador ». L'aide des machines en attente disait « une par une » alors qu'un bouton les approuve toutes. En anglais, « Pays des adresses (GéoIP) » avait deux noms.
- **Maintenant** : « Mirador » partout où c'est le nom du produit : pages, titres, logo, application installée, notifications, mails, messages de l'agent, traductions ; puis, après la 0.55.2, les scripts d'installation et le playbook Ansible. « Address countries (GeoIP) » partout en anglais.
- **Reste en minuscules** : ce qui est technique, sinon des réglages déjà en place ne marcheraient plus. Commandes et services (`mirador-agent`), mesures (`mirador_…`, `job="mirador"`), comptes proposés (CrowdSec, bases de données), format de log nginx et Apache, origine des règles, nom dans l'application de codes 2FA, motif des bannissements envoyés à CrowdSec.
- **Bases déjà en service** : au démarrage, les règles fournies prennent le nouveau texte, une seule fois. Un texte réécrit par l'utilisateur ne change pas, ni l'activation ou les seuils.
- **Anciens messages** (alertes passées, agents pas encore à jour) : gardés comme ils sont, et toujours traduits en anglais.
- **À savoir** : les titres des notifications et des mails changent (« [Mirador] … », « Mirador : … »). Un tri de mails sensible aux majuscules est à adapter.
- **Écarté** : changer aussi les identifiants techniques (risque réel, rien à y gagner à l'écran).

**Menaces** : aucune, textes seulement. **Coût** : au démarrage, une comparaison de textes par règle ; en anglais, un second essai seulement pour un texte sans traduction qui cite « mirador ». **Tests** : `TestMajusculeReglesEnBase`, `TestAncienTexteEnMinuscules`, et `TestTextesDesPages` refuse maintenant « mirador » en minuscules dans un texte.

## 552. Une erreur n'arrête plus tout le serveur (demande du 30/12) **[À valider]**

- **Vu** : une erreur de programme dans une tâche de fond arrêtait tout Mirador, même pour une fonction secondaire (images Docker, HetrixTools…).
- **Maintenant** : `internal/gardien` lance chaque tâche. En cas d'erreur, il l'écrit dans les logs avec le détail, prévient, et relance seulement cette tâche après 1 s, puis 10 s, 1 min, 5 min et 15 min si elle retombe.
- **Tâches essentielles** (réception, alertes, regroupement, envoi) : pas relancées sur place. Un verrou ou un état à moitié écrit pourrait rester ; le serveur s'arrête proprement et Docker le relance de zéro.
- **Travaux lancés à part** par une page ou une tâche : protégés aussi, le travail est perdu mais pas le serveur. Trois verrous rendus sûrs (motifs des logs, flux bloqués).
- **Message** : un par tâche et par heure au plus ; ligne orange pendant 24 h dans Santé de Mirador.
- **Limite, à dire clairement** : Go ne permet pas de rattraper un « fatal error » (deux écritures en même temps dans une table, mémoire épuisée). Le plantage de la 0.49 était de ceux-là : il aurait eu lieu quand même. C'est le § 553 qui le rend visible.
- **Écarté** : un programme séparé par fonction (mémoire multipliée) . Le même gardien dans l'agent et le collecteur, écarté ici, a été ajouté ensuite (§ 557).

**Menaces** : le texte d'une erreur peut contenir une donnée reçue ; seules les erreurs de Go elles-mêmes sont montrées, sinon le type. Une tâche qu'on ferait planter exprès attend de plus en plus longtemps, sans remplir les messages. **Coût** : nul tant que tout va bien. **Tests** : `TestTourner`, `TestEssentielle`, `TestRattraper`, `TestArretPendantLaPause`, `TestIncidentsBornes`, et `TestTravauxProteges` qui refuse tout nouveau travail lancé sans protection.

## 553. Mirador dit quand il s'est arrêté tout seul (demande du 30/12) **[À valider]**

- **Vu** : après un plantage, Docker relance Mirador en quelques secondes et rien ne le dit.
- **Maintenant** : au retour, un message (heure, durée sans surveillance, cause) et une ligne orange pendant 24 h. Santé de Mirador garde les derniers arrêts, avec la version.
- **Comment** : `marche.json` dans le dossier des données, dont la date est rafraîchie chaque minute. Go écrit la trace d'un plantage dans `plantage.txt` ; au démarrage suivant elle devient `plantage-dernier.txt`.
- **Causes** : mise à jour, arrêt demandé, erreur du programme (nom de la fonction), machine redémarrée brutalement (numéro de démarrage du noyau), arrêté net (mémoire, `docker kill`).
- **Plantage en boucle** : un message par heure, avec le nombre d'arrêts passés sous silence.
- **Écarté** : lire les journaux de Docker (demanderait un accès au Docker de la machine) ; une table de la base (illisible si c'est elle qui est en cause).

**Menaces** : la trace reste sur le serveur, lisible par son compte seulement ; l'écran montre la première ligne à l'administrateur seul. Fichier abîmé ou effacé : le serveur démarre quand même. **Coût** : une date changée par minute, quelques Kio. **Tests** : `TestPlantage` (vrais plantages dans un programme à part), `TestArrets`, `TestAnnoncer`, `TestFichierAbime`, `TestMarcheDuServeur`.

## 554. Réponses venues d'Internet : essais avec des données abîmées (demande du 30/12) **[À valider]**

- **Fait** : huit lecteurs essayés avec des réponses faussées au hasard : fiches de domaines (RDAP), failles (OSV et CVSS), listes d'adresses, registres d'images, certificats publics, DNS, bases de pays. Aucun ne plante.
- **Un défaut trouvé** : dans une liste d'adresses malveillantes, une seule ligne de plus de 64 Kio faisait perdre toute la suite, sans le dire. Corrigé.
- **Après chaque fusion et le dimanche** (pas sur les branches, pour économiser les minutes de GitHub) : un troisième lot « Internet » dans la CI. Neuf essais de ce genre existaient dans le dépôt sans jamais être lancés : ils le sont. En tout, 42 cibles.

**Menaces** : c'est le sujet même. **Coût** : rien en service ; environ 7 minutes de CI par fusion. **Tests** : les onze cibles `Fuzz…` du lot, et `TestLigneDemesuree`.

## 555. Domotique : accès en lecture seule (demande du 30/12) **[À valider]**

- **Maintenant** : Réglages › Domotique crée un jeton ; `GET /api/v1/state` rend l'état en JSON (alertes, machines, sondes, conteneurs, tâches, sauvegardes). Exemples prêts à coller pour Home Assistant, Gladys et `curl`.
- **Des nombres seulement** au départ ; les noms des machines et des alertes sur une case à part.
- **Mêmes comptes que l'interface** : silences, conditions en attente et alertes prises en charge ne comptent pas.
- **Coupé par défaut**, aussi dans Réglages › Fonctions. Le code 2FA est demandé pour ouvrir ou montrer plus, pas pour couper.
- **Compte impossible** (stockage en panne) : réponse 503, jamais « tout va bien ».
- **Écarté** : MQTT (un serveur de plus à régler) ; un compte par appareil ; toute action, même « prendre en charge ».
- **Pas dans l'export de configuration** : un jeton se recrée en un clic.

**Menaces** : jeton volé → il ne lit que des nombres (ou des noms si la case est cochée) et n'ouvre aucune autre page ; il se remplace en un clic. Jeton de 256 bits, gardé en empreinte SHA-256, comparé en temps constant, jamais accepté dans l'adresse (elle finirait dans les logs d'un proxy). La liste d'adresses autorisées passe avant. 60 lectures par minute et par adresse ; refus notés dans l'audit, en nombre borné. **Coût** : une réponse calculée toutes les 10 s au plus, quel que soit le nombre de lecteurs ; mesures dans `PROGRES.md`. **Tests** : `TestDomotique`, `TestDomotiqueLimites`.

## 556. Clavier et lecteurs d'écran (demande du 30/12) **[À valider]**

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

## 557. Une erreur n'arrête plus tout l'agent ni tout le collecteur (demande du 30/12) **[À valider]**

- **Vu** : le § 552 protégeait le serveur seulement. Dans le collecteur, une réponse mal lue d'UniFi ou d'un paquet NetFlow arrêtait aussi SNMP, syslog et les sondes.
- **Collecteur** : chaque relevé a son gardien (un par équipement SNMP, UniFi, Leazone, chaque exporteur, carte de gestion, VMware, sauvegardes, scan, découverte, sondes). Un message syslog ou un paquet NetFlow illisible : lui seul est perdu.
- **Agent** : un relevé en erreur est mis de côté 1 min, puis 5 min, 15 min et 1 h ; les autres mesures partent. Logs, pannes en direct, trafic web, vérifications : protégés aussi.
- **Relance propre** : ce qu'une tâche avait lancé s'arrête avant qu'elle reparte, rien ne tourne en double.
- **Erreurs à la chaîne** : une trace par minute et par tâche dans les logs, les autres sont comptées.
- **Reste essentiel** (le programme redémarre) : la liaison avec le serveur, les envois et la boucle principale. Et un « fatal error » de Go ne se rattrape toujours pas (§ 552).

**Menaces** : un équipement du réseau qui envoie exprès un message piégé ne coupe plus la surveillance des autres et ne remplit pas les logs. **Coût** : voir `PROGRES.md`. **Tests** : `TestLancer`, `TestErreursRepetees`, `TestReleveEnErreur`, `TestPaquetFatal`, `TestMessageFatal`.

## 558. L'agent ne reste plus arrêté après plusieurs plantages (demande du 30/12) **[À valider]**

- **Vu** : systemd abandonne après 5 démarrages en 5 minutes. L'agent restait alors arrêté jusqu'à une intervention à la main.
- **Maintenant** : au troisième arrêt imprévu en 5 minutes, l'agent (ou le collecteur) dit pourquoi au serveur, attend 5 minutes, puis reprend. Il n'atteint plus la limite de systemd.
- **Pas compté** : mise à jour, changement de configuration, arrêt demandé, coupure de la machine.
- **Pas pendant l'essai d'une nouvelle version** : ce sont ces 5 démarrages ratés qui remettent la précédente.
- **Fait dans le programme**, pas dans le service : une mise à jour de l'agent suffit, le script d'installation n'est pas à relancer. Vaut aussi pour FreeBSD et Windows.
- **Limite** : un programme qui plante avant même de lire son jeton ne peut pas faire cette pause.
- **Écarté** : relever la limite de systemd (à refaire sur chaque machine, et boucle sans fin en cas de vrai défaut).

**Menaces** : quelqu'un qui peut faire planter l'agent gagne 5 minutes sans surveillance ; la machine passe en muette et l'alerte du § 559 part. **Coût** : un petit fichier (`marche.json`) écrit au démarrage et à l'arrêt, rien entre les deux. **Tests** : `TestAgentEnBoucle`, `TestMarche`, et un vrai agent arrêté net trois fois.

## 559. Voir les erreurs d'un agent (demande du 30/12) **[À valider]**

- **Fiche d'une machine, onglet Activité** : bloc « Erreurs de l'agent » (ou « du collecteur ») avec l'heure, la durée, la cause, le détail et la version. Ouvert pendant un jour, puis replié ; absent s'il n'y a rien.
- **Règle fournie** `AgentPlanteEnBoucle` : trois arrêts imprévus en une heure, avertissement.
- **Comment** : l'agent envoie ces erreurs après un battement (`POST /api/agent/v1/marche`), et les redit à chaque démarrage pendant 24 h si la réponse s'est perdue ; le serveur ignore les doublons.
- **Chemin à part**, pas un champ de plus dans le battement : un serveur plus ancien refuserait tout le battement. Il répond 404, l'agent n'insiste pas.
- **Garde** : 30 jours, 100 lignes par machine (table `incidents_agent`), effacées avec la machine.

**Menaces** : une machine compromise peut inventer des erreurs, sur sa propre fiche seulement ; causes en liste fermée, textes d'une ligne, 300 caractères, échappés à l'écran, 20 par envoi. Le détail ne contient jamais une donnée lue : seulement le texte de Go et le nom de la fonction. **Coût** : une lecture d'une table presque vide à chaque passage des mesures internes. **Tests** : `TestIncidentsAgent`, `TestIncidentValider`, `TestRegleAgentEnBoucle`, `TestErreursAgentFiche`.

## 560. Page d'un conteneur supprimé (demande du 30/12) **[À valider]**

- **Vu** : un ancien lien vers un conteneur supprimé (bases de données, alerte, favori) menait à « Page introuvable ».
- **Maintenant** : la page dit sur quelle machine et quand il a été vu, avec ses derniers logs, la machine et ses autres conteneurs. Si la machine aussi est muette, elle dit que le conteneur tourne peut-être encore.
- **Jamais vu en 30 jours** : toujours « Page introuvable ».

**Menaces** : un compte limité ne voit que ses machines, les autres restent « introuvables » ; les noms de l'adresse sont mis entre guillemets avant la lecture. **Coût** : une lecture d'une série sur 30 jours, à l'ouverture de cette page seulement. **Test** : `TestConteneurDisparu`.

## 561. Liens et accessibilité contrôlés à chaque changement d'interface (demande du 30/12) **[À valider]**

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

## 564. Page Règles plus claire (demande du 30/12) **[À valider]**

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

## 565. Nouvelle règle, journal d'audit, noms en double, modèles (demande du 30/12) **[À valider]**

- **Nouvelle règle** : le type d'abord (`/rules/new?type=cpu`), puis son formulaire seul. Avant, sept formulaires presque identiques et le formulaire complet étaient ouverts ensemble (3 524 px de haut, 6 888 au téléphone ; maintenant 1 029 et 1 458). Sans script : de simples liens. Une saisie refusée revient sur le même type.
- **Journal d'audit** : noms de champs et valeurs avec les mots de l'interface (« Gravité : Avertissement », « Active : oui »), nom affiché des règles, « créée », « modifiée », « activée » ou « désactivée » selon ce qui a changé. « < », « > » et « & » ne sont plus écrits en code (`\u003c`). « Détail » : un champ par ligne. La recherche trouve le nom affiché et le nom technique. La base n'est pas réécrite ; l'export CSV garde les valeurs enregistrées.
- **Noms en double** : « Tâche planifiée en échec (critique) », « Tâche planifiée en retard (critique) », « Base qui grossit vite (fichier) ». Un test refuse un nouveau doublon, sauf entre une règle et celle qui la remplace.
- **Règle remplacée** : « Remplacée par le modèle ZFS (2 machines) » sous la règle, dans la liste et sur sa page. Lu dans les séries dont le moteur se sert pour faire taire la règle : la page dit donc ce qui se passe vraiment.
- **Modèles de surveillance** : ceux portés, détectés ou cochés pour un groupe passent en premier ; détail sur deux colonnes, sans « 0 seuil · 0 service » ; règles avec leur nom affiché.
- **Écarté** : lire les modèles de chaque machine dans la base (une à deux requêtes par machine) ; garder la saisie après une erreur (la page est redemandée, comme avant).

**Menaces** : le type vient de l'adresse et n'est comparé qu'aux types connus ; un autre ramène au choix. Valeurs de l'audit échappées par le gabarit. Compte « lecture » : les valeurs réservées restent masquées, et la recherche par nom affiché ne porte que sur les règles, déjà visibles pour lui. **Coût** : page Règles, deux lectures de séries en plus, 4 à 5 ms avec 500 machines, gardées avec les autres lectures de la page ; feuille de style +0,4 Ko compressée ; rien sur le disque. **Tests** : `TestTypeDeNouvelleRegle`, `TestAuditEnClair`, `TestJSONLisible`, `TestNomsDeReglesUniques`, `TestRegleRemplaceeParUnModele`, `TestModelesUtilisesDAbord`.

## 566. Silences, audit, disponibilité, santé et reprise plus clairs (demande du 30/12) **[À valider]**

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

## 567. Alerte, événements, bases, conteneur, domaine et mises à jour des agents plus clairs (demande du 31/12) **[À valider]**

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

## 568. IPAM, configuration des agents, incident, conteneurs, cybersécurité, échéances et consommation plus clairs (demande du 31/12) **[À valider]**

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

## 569. Sauvegardes, rapports, règles « machine en panne », formulaires refusés, applications, cartes (demande du 31/12) **[À valider]**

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

## 570. Auteurs, dates, connexion Internet, noms de machine, schéma au téléphone, sites en double (demande du 31/12) **[À valider]**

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

## 571. Session expirée pendant une saisie, comptes « Lecture seule », notes du journal d'audit (demande du 31/12) **[À valider]**

- **Défaut corrigé, session expirée** : un formulaire envoyé trop tard mène à la connexion (« Session expirée : rien n'a été enregistré »), puis à la même page avec la saisie remise. Avant : une page blanche, saisie perdue. Un appel de script reçoit toujours le code 401.
- **Défaut corrigé, page refusée** : « Page non autorisée », avec le menu et un lien de retour, au lieu d'un texte brut. Vaut aussi pour un compte limité à un site ou à un groupe, dont le menu garde son périmètre.
- **Défaut corrigé, liens vers un refus** : pour un compte « Lecture seule », un lien vers une page réservée devient du texte (journal d'audit, Santé de Mirador). Un seul endroit (`compte_lecture.go`), une liste comparée aux routes par un test.
- **Défaut corrigé, « Mode administration »** : ne s'ouvre plus et ne s'affiche plus pour un compte « Lecture seule ». Pour abonner un appareil aux notifications, ce compte donne son code 2FA à chaque fois.
- **Défaut corrigé, journal d'audit et historique des règles** : les notes n'affichent plus de renvoi interne. La base et l'export CSV ne changent pas.
- **Réglages en lecture seule** : les champs d'un formulaire que le serveur refuserait sont bloqués, et la page le dit en haut. Fait au moment d'envoyer la page, pour toutes les pages, y compris les prochaines. « Mon compte », les recherches de logs et l'essai du masquage restent utilisables.
- **Écarté** : une condition par champ dans chaque gabarit (des centaines d'endroits, faciles à oublier) ; garder la saisie sur le serveur.

**Menaces** : aucun droit ne change, le serveur refuse toujours avant de lire la demande ; bloquer un champ ou un lien n'est qu'un affichage. Le cookie `__Host-mirador-reprise` ne contient que « 1 » (10 min, `HttpOnly`, `Secure`, `SameSite=Lax` pour survivre à la connexion unique). La saisie reste dans l'onglet, sans mot de passe ni clé (§ 569), jusqu'à la page suivante ; elle n'est remise qu'au même compte. Le retour après connexion est toujours une adresse de ce site. Un envoi venu d'un autre site est refusé avant tout cela. **Coût** : administrateur, rien ; autre compte, environ 0,2 ms et 240 Ko de mémoire passagère par page (mesuré sur la page Notifications, 47 Ko) ; aucun disque ; style et script : +0,3 Ko compressés. **Tests** : `TestPagesAdmin`, `TestBloquerFormulaires`, `TestCompteLecture571`, `TestSessionFiniePendantSaisie`, `TestNotesDuJournal`.

## 572. Fiche modifiée à deux, tableaux sans données, compte limité, serveur sans machine (demande du 31/12) **[À valider]**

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

## 573. Application dont une machine est supprimée, exports pour un tableur, pages introuvables, serveur coupé à l'enregistrement (demande du 31/12) **[À valider]**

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

## 574. Fluidité : rester au même endroit, barre d'attente, recherche sans recharger la page (demande du 31/12) **[À valider]**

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

## 575. Chiffrement post-quantique : état visible et test (demande du 31/12) **[À valider]**

- **Constat** : l'échange de clés post-quantique (`X25519MLKEM768`) est déjà choisi entre l'agent, le serveur et un proxy récent, et pour les sauvegardes par SSH. Go le propose de lui-même. Rien ne le montrait, et rien n'empêchait de le perdre.
- **Sites suivis par une sonde HTTPS** : « post-quantique : oui » ou « non », page Sondes et fiche de la sonde. Lu pendant l'essai ordinaire : aucune connexion de plus. C'est l'échange du site sondé, pas celui du site où il renvoie.
- **Agents et collecteurs** : l'agent dit l'échange de sa liaison avec son battement. Lui seul le sait : derrière un proxy, le serveur ne voit pas ce chiffrement. Montré sur la fiche de la machine et dans Santé de Mirador (compteur et colonne « Liaison »).
- **Test automatique** : une vraie liaison entre les réglages de l'agent et ceux du serveur, et une vraie sauvegarde vers un serveur SSH qui n'accepte que le post-quantique. Un second test refuse toute option qui retirerait cet échange du code ou des fichiers de construction.
- **Séries permises par sonde** : 12 au lieu de 8. Mille sondes HTTPS dépassaient déjà le total permis avant cet ajout.
- **Écarté** : un champ de plus dans le battement (un serveur plus ancien refuserait tout le battement ; un en-tête inconnu est ignoré) ; une métrique par agent (une série de plus par machine pour une valeur qui ne change presque jamais) ; une alerte ou une ligne dans Cybersécurité (un équipement du réseau local ne peut souvent pas le faire).

**Limites** : pour un agent, c'est l'échange avec ce qui est en face de lui (proxy ou serveur), pas entre le proxy et Mirador. Agent plus ancien : « inconnue ». Collecteur plus ancien : rien n'est écrit sous la sonde.

**Reste en 256 bits**, à traiter à part (NIST, 30/12/2026 : courbes de moins de 384 bits dépréciées, interdites après fin 2027) : la signature des mises à jour (Ed25519), les clés des certificats demandés par Mirador (P-256). Clés d'accès et notifications du navigateur : fixés par leurs normes.

**Menaces** : aucun droit, aucune route ni port de plus. L'en-tête est déclaratif : un agent piraté peut mentir sur sa propre liaison, sans autre effet que l'affichage. Le serveur ne garde qu'un nom d'une liste fermée, jamais le texte reçu. **Coût** : agent, un battement de plus par démarrage et environ 35 octets par battement (une fois par minute) ; serveur, une colonne d'une quinzaine d'octets par machine, écrite avec le battement ; une série de plus par sonde HTTPS, presque toujours la même valeur. **Tests** : `TestLiaisonPostQuantique`, `TestRienNeRetireLePostQuantique`, `TestDestinationSFTP`, `TestEchange`, `TestSondePostQuantique`, `TestBattementEchange`, `TestEchangeAuBattement`, `TestLiaisonAgents`, `TestPucePostQuantique`, `TestFicheSondePostQuantique`.

## 576. Clés de 384 bits : certificats, conseils SSH et point de Cybersécurité (demande du 31/12) **[À valider]**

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

## 578. Double signature, étape 1 : nouvelle clé et lecture des signatures (demande du 31/12) **[À valider]**

- **`mirador-release cle-double`** : crée une clé P-384 et une clé ML-DSA-65 dans un seul fichier, une seule phrase de passe, chiffré comme l'actuelle (Argon2id, AES-256-GCM). La clé publique, d'environ 2 700 caractères, est écrite dans un fichier `.publique.txt`.
- **`mirador-release signer-double`** : relit un manifeste déjà signé, vérifie que c'est bien celui du binaire, puis écrit `.signatures.json` à côté. `verifier` accepte la nouvelle clé.
- **Serveur** : importe `.signatures.json` si la version en a un, le garde en base et le donne aux agents qui l'annoncent par un en-tête. Il en contrôle la forme ; ce sont les machines qui vérifient les signatures. La publication à la main ne prend pas encore ce fichier.
- **Agent, collecteur et assistant root** : ils cherchent la nouvelle clé dans `cles-publiques-v2.txt`, un fichier root (place changée au § 579). Présente : P-384 **et** ML-DSA exigées, Ed25519 ne suffit plus. Absente (toutes les machines aujourd'hui) : rien ne change.
- **`mirador-maj-serveur`** : même règle pour l'image du serveur, si une clé double est dans `CLES_PUBLIQUES`.
- **Rien de visible** : les versions restent signées en Ed25519 seul, l'interface et les scripts d'installation ne changent pas. Aucune machine ne reçoit la nouvelle clé avant l'étape 2.
- **Écarté** : la clé double dans `cles-publiques.txt` (après un retour arrière, une version plus ancienne refuserait tout le fichier et ne se mettrait plus à jour) ; un champ dans le manifeste (les versions d'avant le refusent) ; une capacité de plus (leur liste est au bord des 100 caractères qu'un vieux serveur accepte) ; accepter une seule des deux signatures.

**À ne pas faire avant l'étape 3** : poser à la main une clé double sur une machine. Elle refuserait toutes les versions, encore signées en Ed25519 seul.

**Menaces** : aucun droit, aucune route ni port de plus. Un serveur piraté peut cacher les nouvelles signatures : la machine qui a la nouvelle clé refuse alors la version. Fichier de clés abîmé, trop gros ou modifiable par un autre que root : refus, jamais un retour silencieux à Ed25519. Signatures abîmées : refus. La clé publique est liée au fichier chiffré, la remplacer se voit. **Coût** : vérification 0,64 ms et 10 Ko de mémoire (mesuré, lecture de la clé comprise), une fois par mise à jour ; un petit fichier de plus lu à ce moment ; environ 4,6 Ko par version et par architecture quand les signatures existeront ; agent +20 Ko sur le disque ; aucune mémoire en marche normale. **Tests** : `TestDeuxSignaturesExigees`, `TestLireFichier`, `TestCleEcrite`, `TestCleDouble`, `TestFichierClesDoubles`, `TestInstallerGardeLesSignatures`, `TestMettreAJourAssistant`, `TestCleDoubleChiffree`, `TestSignerDouble`, `TestParcoursCleDouble`, `TestNouvellesSignatures`, `TestNouvellesSignaturesAgent`, `TestEmpreinteCleDouble`.

## 579. Double signature, étape 2 : transmettre la nouvelle clé (demande du 31/12) **[À valider]**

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

## 580. Double signature, étape 3 : signer des deux façons (demande du 31/12) **[À valider]**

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

## 581. Double signature, étape 4 : suivre le passage (demande du 31/12) **[À valider]**

- **Page Mises à jour des agents**, volet « Clé publique de signature » : nombre de machines qui ont la nouvelle clé, puis les autres rangées par raison, avec ce qu'il faut faire. Raisons : mise à jour en échec, autre nouvelle clé, sans contact depuis plus de 24 h, mises à jour automatiques coupées, agent trop ancien, en attente. Le compte est aussi dans le titre du volet. Rien n'est montré tant qu'aucune nouvelle clé n'est annoncée.
- **Agent et collecteur** : ils disent au serveur, avec chaque battement, l'empreinte de la nouvelle clé qu'ils exigent (en-tête `X-Mirador-Cle-Double`), ou pourquoi ils n'en ont pas (`aucune`, `manuelle`).
- **Serveur** : une ligne à part si le service de mise à jour du serveur (`mirador-maj-serveur`) n'a pas la clé. « Toutes les machines ont la nouvelle clé » n'est écrit que s'il l'a aussi.

**Choix** : un en-tête, pas un champ du battement (un serveur plus ancien refuserait le champ). Les machines sont groupées par raison plutôt que dans un tableau de plus : la page a déjà la liste des machines, et ici c'est le geste à faire qui compte. Agents Windows et FreeBSD comptés à part : leurs versions ne sont pas signées. Pas d'alerte : rien ne presse avant l'automne 2027.

**Limites** : un agent d'avant cette version n'annonce rien et reste « trop ancien » jusqu'à sa mise à jour. L'agent lit ses clés au démarrage et quand il en prend une : un fichier changé à la main est vu à son prochain démarrage. Le script d'installation redémarre toujours l'agent.

**Menaces** : l'annonce est une simple déclaration de la machine ; elle ne donne aucun droit et ne change pas ce que le serveur envoie. Une machine piratée peut mentir sur elle-même seulement : la page dirait « passée » à tort, sans effet sur les autres. Avant l'arrêt d'Ed25519 (étape 5), chaque machine continue de vérifier elle-même. Seul un format connu est gardé (`aucune`, `manuelle`, empreintes de 16 caractères) ; l'empreinte d'une clé publique n'est pas un secret. Aucun port ni droit de plus. **Coût** : 40 octets d'en-tête par minute et par agent, moins de 1 ms de lecture au démarrage de l'agent ; 16 octets par machine en base, écrits avec le battement ; la page lit un petit fichier de plus. **Tests** : `TestBattementCleDouble`, `TestAdopterNouvelleCle` (annonce après l'adoption), `TestCleDoubleAuBattement`, `TestSuiviCle`, `TestPageSuiviCle`.

## 582. Verrou de connexion et raison en anglais (demande du 31/12) **[À valider]**

- **Verrou de connexion** : le 5e échec bloque l'adresse et remet le compteur à zéro. Une requête déjà en route, passée devant le contrôle du blocage juste avant, trouvait un compteur vide et obtenait un essai de plus. Même défaut pour le code 2FA, la passkey et le verrou du compte. Le blocage est maintenant regardé aussi au moment où l'essai est accordé, sous le même verrou de programme que le compteur.
- **Mises à jour des agents, en anglais** : la raison d'un échec restait en français, pour la machine d'essai et dans la liste. Elle passe par la traduction, comme déjà dans Machines et la fiche. Même chose pour un relevé des paquets en échec, dans Mises à jour système et la fiche de la machine.
- **Trouvé par** `TestRafaleMotsDePasse`, rouge une fois sur `main` le 31/12 (6 essais au lieu de 5), reproduit 1 fois sur 36 séries.

**Écarté** : ne pas remettre le compteur à zéro quand le verrou se pose (il fermerait l'adresse au premier échec après la fin du blocage, dans la même fenêtre de 15 minutes) ; retirer le premier contrôle (il donne le bon message, avant tout calcul).

**Menaces** : avant, au plus 5 essais de plus par blocage, seulement avec des requêtes simultanées, et chaque blocage suivant durait deux fois plus longtemps. Une adresse déjà connue d'un compte garde son passage quand c'est le compte qui est bloqué : un inconnu ne peut toujours pas fermer la porte à l'administrateur. La réponse ne dit toujours pas si un nom existe. **Coût** : deux lectures en mémoire par essai de connexion, rien d'autre. **Tests** : `TestVerrouPoseEntreLesDeuxControles` (échoue à coup sûr sans la correction), `TestRafaleMotsDePasse`, `TestRafaleCodes`, `TestEchecMajTraduit`, `TestEchecPaquetsTraduit`.

## 583. Test qui échouait au hasard et erreurs traduites (demande du 31/12) **[À valider]**

- **`TestNouvellesSignatures`** : le test posait deux documents « nouvelle clé » dans l'ordre d'une table Go, qui change à chaque lancement. Si le mauvais passait en dernier, le serveur ne le joignait pas, à raison, et le test échouait : 27 fois sur 180. L'ordre est fixe. Rien ne change dans Mirador.
- **Interface en anglais** : neuf messages d'erreur restaient en français. Fonctions (base des pays, listes d'adresses malveillantes, failles), Flux bloqués (hébergeurs, sondes HetrixTools), Notifications (canal en panne), paquets d'une machine, chemin réseau d'une sonde, cartes d'Intégrations. Ils passent par la traduction, et les textes qui manquaient sont ajoutés.
- **Règle** : une erreur montrée dans une page s'écrit `{{t .Erreur}}`. Un test relit toutes les pages et refuse l'oubli.

**Menaces** : rien de nouveau, le texte reste échappé par la page. **Coût** : une recherche dans la table des traductions, seulement en anglais et quand il y a une erreur. **Tests** : `TestNouvellesSignatures` (180 essais de suite sans échec), `TestErreursPasseesParLaTraduction`, `TestErreursTraduites`.

## 584. Menu, Réglages et Intégrations plus simples (demande du 31/12) **[À valider]**

Points 2 à 5 de la simplification, comme sur les maquettes.

- **Un seul endroit par service** : Messagerie, Tunnels et CrowdSec quittent Réglages › Fonctions. Intégrations a « Ouvrir » et « Régler », sans interrupteur dans la liste. L'interrupteur est dans « Régler », avec une phrase qui dit ce qu'il coupe. Un service éteint garde sa carte, marquée « éteinte », avec « Allumer ».
- **Réglages** : 6 cartes au lieu de 17, une ligne par page. Une ligne montre le plus important de son état, le reste au survol. « Ailleurs dans Mirador » disparaît : ces pages sont dans la carte de leur sujet. IPAM et Trafic web passent dans le groupe Fonctions.
- **Cybersécurité** : une entrée du menu, trois onglets (Points de sécurité, Flux bloqués, CrowdSec). Un compte « Lecture seule » n'y voit que Flux bloqués, comme avant.
- **Menu** : 28 entrées avant, 24 maintenant. Le groupe Analyse disparaît : Tableaux passe en haut, Explorer est un onglet de Logs, l'écran mural est un bouton de Tableaux.
- **Explorer depuis une courbe** : le menu « ⋯ » d'une courbe de tableau ouvre sa requête dans Explorer, filtres remplacés. Plusieurs requêtes : on choisit laquelle.
- **Rien ne casse** : mêmes adresses, donc les favoris marchent. Un menu personnalisé garde son ordre ; les entrées retirées sont ignorées. « Aller à… » trouve toujours les pages déplacées.

**Menaces** : aucun droit ne change. Points de sécurité, CrowdSec et Explorer restent réservés aux administrateurs, vérifié par le serveur et pas seulement par le menu. La requête reprise d'une courbe passe les mêmes contrôles qu'une requête tapée à la main. Éteindre un service passe par les mêmes droits et le même journal d'audit. **Coût** : rien de plus en mémoire ni sur le disque. **Tests** : `TestOngletsSecurite`, `TestBoutonEcranMural`, `TestExplorerDepuisUneCourbe`, `TestFonctionsAutresPages`, `TestReglagesUtilisateursSecurite`.

## 585. Régler le seuil depuis l'alerte (demande du 31/12) **[À valider]**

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
