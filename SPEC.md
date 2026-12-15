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
| Programmes figés : `/usr/sbin/iptables -S INPUT`, `/usr/sbin/nft list ruleset`, `/usr/sbin/smartctl --scan-open --json` puis `--json --all --nocheck=standby [-d type] /dev/…` | aucune commande ni argument ne vient de la configuration ; nom de disque et type vérifiés par expression régulière | — |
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

## 16. Étape 3 — serveur et stockage (en cours)

### 16.1 Décisions de stockage, mesurées (partie 1, 09/11)

Bancs d'essai reproductibles : module `bancs/stockage` (`go test -run TestBancTSDB`,
`go test -run TestBancLogs`). Profil simulé d'après les mesures réelles :
~600 séries par agent, logs à 60 % Docker, ~190 octets par ligne.

**Métriques : Prometheus TSDB retenue** (première option du brief).

| Mesure (50 agents, 30 000 séries, 1 000 points/s, 12 h simulées) | Résultat |
|---|---|
| CPU d'ingestion | 0,39 µs par point → **0,04 % d'un cœur** en temps réel |
| RAM avec `GOMEMLIMIT=120MiB` | 128 Mo résidents, dont **96 Mo propres** (le reste : fichiers projetés) ; tas Go ~50 Mo stable |
| RAM sans plafond | 186 Mo (Go garde la mémoire libérée) → le serveur fixera `GOMEMLIMIT` |
| Disque, blocs compactés | **2,1 octets par point** → ~176 Mo/jour pour 50 agents, ~90 Mo/jour pour le parc réel |
| WAL (journal d'écriture) | ~240 Mo gardés, ~0,5 Go écrits par jour (≈ 5,5 Ko/s, objectif < 1 Mo/s) |
| WAL compressé zstd | −30 % seulement, CPU × 5 → **non retenu** |
| Rétention changée à chaud | ✅ `ApplyConfig` : 4 blocs sur 5 supprimés **entiers** à la relecture suivante (≤ 1 min) |
| Purge par taille | ✅ option `MaxBytes` de la bibliothèque, à chaud aussi |

Réponse au brief (« mesure sa RAM avec 50 machines et dis-moi si elle respecte
mes objectifs ») : **oui**, ~100 Mo pour 30 000 séries avec un plafond Go, ce
qui laisse ~150 Mo pour le reste du serveur dans l'objectif de 256 Mio.

**Logs : moteur (a) segments zstd + index retenu**, (b) SQLite FTS5 écarté.

| Mesure (1 jour du parc réel : 1,4 M lignes, 135 Mo de texte) | (a) segments zstd | (b) SQLite FTS5 |
|---|---|---|
| CPU d'écriture | **0,72 µs/ligne** | 12,2 µs/ligne |
| Octets écrits | **34 Mo/jour** | 1 511 Mo/jour |
| Taille stockée | **34 Mo/jour** (~1 Go / 30 j) | 370 Mo/jour (~11 Go / 30 j, au-delà du plafond) |
| Erreurs d'une machine sur 1 h | 18 ms | 4 ms |
| Texte sur 24 h, toutes machines | 0,4 s | 0,08 s |
| Texte sur 24 h, une machine | 0,4 s | **23,7 s** (mauvais plan de requête) |
| Purge de 12 h | suppression de fichiers entiers | 10,7 s, 500 Mo écrits |

- Choix (a) : 17 fois moins de CPU, 44 fois moins d'écritures, 11 fois moins de
  disque, purge par fichiers entiers (exigence du brief). FTS5 n'est meilleur que
  sur certaines recherches de texte, et peut être très lent selon les filtres.
- Limite connue de (a) : une recherche de texte lit tous les blocs de la période
  (0,4 s par jour ; ~12 s sur 30 jours). Parades prévues (partie 4) : décompression
  en parallèle bornée, petit index de mots par bloc (filtre de Bloom) pour sauter
  les blocs sans le mot cherché, limites de durée et de taille des recherches
  (brief), résultats paginés.
- Stockage : un fichier par heure (et par flux si besoin), blocs de 256 Kio
  compressés, index en mémoire reconstruit au démarrage ; rétention et plafond
  de taille appliqués en supprimant des fichiers entiers.

**Configuration et données d'administration** : SQLite pur Go
(`modernc.org/sqlite`, WAL), comme prévu § 7.2.

### 16.2 Réponses du 09/11

| Question | Réponse | Conséquences |
|---|---|---|
| WAL des métriques | **gardé** | aucune perte au redémarrage brutal ; ~0,5 Go écrits/jour (≈ 5,5 Ko/s) |
| Installation du serveur | **conteneur Docker** (mise à jour plus simple) | image `FROM scratch` : binaire statique + certificats racine, utilisateur non root (uid 65532), système de fichiers en lecture seule, `cap_drop: ALL`, `no-new-privileges`, limite mémoire ; données dans un volume ; réseau Docker dédié avec IP fixe, **aucun port publié** (nginx joint le conteneur par son IP, comme la stack actuelle) ; image construite par la CI, version figée par étiquette |
| `mirador-release` | **Windows** | binaire `mirador-release.exe` (windows/amd64, statique) ; clé privée Ed25519 dans un fichier **chiffré par une phrase de passe** (Argon2id + AES-256-GCM), jamais en clair sur le disque, jamais sur le serveur ni dans le dépôt |

Remplace, pour le serveur, le durcissement systemd prévu § 11.1 par son
équivalent Docker (même intention : non-root, lecture seule, aucune capacité).

### 16.3 Partie 2 : squelette du serveur

| Choix | Raison | Coût mesuré |
|---|---|---|
| Fichier de démarrage `CLE=valeur` limité à : écoutes, TLS, dossier des données, fichier de clé, **adresse de nginx** (`MIRADOR_PROXY`) | brief ; `MIRADOR_PROXY` est la seule exception : sans elle, l'IP réelle des clients (limites, liste d'IP, journal des connexions) serait inconnue avant même que l'interface existe | — |
| Clé des secrets : 32 octets en base64 dans un fichier (secret Docker), refusée si lisible par tous | jamais dans le fichier de démarrage ni dans l'image | — |
| SQLite : WAL, clés étrangères, `busy_timeout`, une connexion, fichier `0600` | § 7.2 | base vide 48 Ko |
| Schéma initial : machines, tokens (**empreinte SHA-256 seulement**), jetons d'enrôlement (empreinte, expiration, usage unique), réglages (JSON), audit | brief | — |
| Migrations SQL numérotées, embarquées, une transaction chacune ; **copie cohérente (`VACUUM INTO`) avant toute migration** d'une base existante ; base plus récente que le binaire refusée | brief (« sauvegarde automatique avant migration, retour arrière possible ») | — |
| Deux serveurs HTTP séparés (agents : 9440, interface : 9441), délais sur toutes les phases, en-têtes ≤ 16 Kio, corps ≤ 32 Mio (agents) / 1 Mio (interface) | § 5, protection contre les clients lents | — |
| IP du client : celle de la connexion, sauf si elle vient de nginx (dernière adresse de `X-Forwarded-For`) | un client ne peut pas usurper une IP | — |
| En-têtes de sécurité de l'interface : CSP stricte sans `unsafe-inline`, `frame-ancestors 'none'`, `X-Frame-Options`, `nosniff`, `Referrer-Policy`, `Permissions-Policy`, COOP/CORP, `no-store` | § 11.1 | — |
| `/sante` sur les deux écoutes : « ok » ou « base indisponible », aucune version ni chemin | healthcheck Docker et nginx sans fuite d'information | — |
| Image `FROM scratch` + certificats racine, uid 65532, option `-sante` pour le healthcheck (pas de shell dans l'image) ; Compose : lecture seule, `cap_drop: ALL`, `no-new-privileges`, `mem_limit: 300m`, `GOMEMLIMIT=200MiB`, réseau `obs`, IP fixe 172.30.0.20, aucun port publié | § 16.2 | binaire 12 Mo |
| Journaux du serveur en JSON (slog) | lisibles par machine (CrowdSec à l'étape 5) | — |

Mesure au repos (machine de développement) : **12,7 Mo** résidents dont 2,2 Mo
propres.

Modèle de menaces (partie 2) :

| Menace | Parade |
|---|---|
| Fichier de démarrage modifié | clé inconnue = refus de démarrer ; monté en lecture seule dans le conteneur |
| Vol de la base | tokens et jetons stockés sous forme d'empreinte ; secrets chiffrés (étape 4/5) ; fichier `0600` ; copies `0600` |
| Migration ratée | transaction par migration ; copie avant migration ; refus d'une base plus récente |
| Client lent ou requête énorme | délais sur toutes les phases, tailles bornées |
| Usurpation d'IP | `X-Forwarded-For` lu seulement depuis nginx |
| Conteneur compromis | non root, aucune capacité, système en lecture seule, pas de shell, aucun port publié |
| Image modifiée | construite par la CI depuis le dépôt, version figée dans Compose |

### 16.4 Partie 3 : réception des données (ingestion)

Points d'entrée : `POST /api/agent/v1/metrics` (remote write 1.0, protobuf +
snappy) et `POST /api/agent/v1/logs` (jsonline, gzip ou non). Formats
inchangés : l'agent de l'étape 2 fonctionne sans modification de format.

| Choix | Raison | Coût mesuré |
|---|---|---|
| Token `Bearer` → **SHA-256** → recherche en base (token non révoqué, machine `approuvee`) ; cache borné (4 096), 60 s si accepté, 10 s si refusé | brief ; token aléatoire 256 bits : un hachage lent est inutile | 1 requête SQLite par minute et par machine |
| **Nom de la machine imposé par le serveur** : `instance` (métriques) et `host` (logs) remplacés par le nom lié au token ; un collecteur (étape 6) garde l'`instance` de l'équipement et reçoit `collecteur=<nom>` | un token volé ne peut pas écrire au nom d'une autre machine | — |
| Décodeur protobuf écrit à la main, borné : 4 Mio décompressés (taille lue **avant** décompression), 20 000 séries, 200 000 points, 64 étiquettes, nom ≤ 256 o, valeur ≤ 2 048 o ; noms vérifiés, `__…` réservés refusés, doublons refusés, UTF-8 vérifié ; champs inconnus sautés | même raison que l'encodeur de l'agent ; pas de grosse bibliothèque | **~1 µs par série** (lot de 800 séries : 0,76 ms) → ~0,04 % d'un cœur pour 25 agents |
| Structure invalide → 400 (lot abandonné) ; série non conforme → ignorée et comptée, le reste du lot est gardé | une étiquette fausse ne fait pas perdre tout le lot | — |
| jsonline : 4 Mio décompressés (**bombe gzip** arrêtée), 20 000 lignes, ligne ≤ 128 Kio (au-delà : sautée), message ≤ 64 Kio, 32 champs texte (objets ignorés), heure illisible → heure de réception | protection mémoire | **~4,4 µs par ligne** → ~6 s de CPU par jour pour le parc |
| 4 requêtes décodées en même temps au plus, sinon 503 | pire cas mesuré ~16 Mo par requête → **64 Mo au plus** | — |
| Débit (seaux à jetons, 10 000 clés au plus) : 50 req/s par IP (plusieurs machines derrière un NAT), 5 req/s par machine (rafale 50), **échecs d'authentification : 10 puis 1 toutes les 5 s par IP** | brief ; force brute inutile et coûteuse | — |
| Quotas de séries actives (vues depuis < 1 h) : **5 000 par machine**, **2 000 par nom de métrique** (cardinalité), **40 000 au total** ; une **nouvelle** série au-delà est refusée, les séries connues passent toujours | une étiquette qui explose ne sature ni le stockage ni les métriques normales ; 40 000 tient dans le budget mémoire (§ 16.1) | **2,7 Mo** pour 40 000 séries suivies |
| Quota de logs : 15 000 lignes/min par machine (l'agent en envoie au plus 12 000) ; au-delà **429** + `Retry-After` : l'agent garde le lot et réessaie | brief (« refusées ») ; rien n'est perdu pour un pic court ; la file de l'agent est bornée | — |
| Horloge : l'agent envoie son heure d'envoi (`X-Mirador-Heure`) ; écart ≤ 30 s ignoré, ≤ 10 min **corrigé**, au-delà **refusé (400)** ; l'écart est gardé par machine (alerte à l'étape 4) | mesure juste même pour un lot resté en file d'attente ; sans l'en-tête, seuls les points > 10 min dans le futur sont écartés | — |
| `vu_le` gardé en mémoire, écrit en base **une fois par minute** (une transaction) et à l'arrêt | pas d'écriture disque par requête | — |
| Agent : 413 traité comme 400 (lot abandonné) | un lot trop gros ne passera jamais | — |
| Partie 3 seule : données vérifiées puis **jetées** (stockage branché en partie 4) | étape par étape | — |

Mesure au repos avec l'ingestion : **11,5 Mo** résidents, dont 2,1 Mo propres.
Test de bout en bout : le code d'envoi de l'agent parle au vrai serveur
(métriques, logs, en-tête d'heure). Fuzzing des deux décodeurs dans la CI.

Modèle de menaces (partie 3) :

| Menace | Parade |
|---|---|
| Token volé sur une machine | il n'écrit qu'au nom de cette machine (nom imposé) ; inutilisable hors des adresses de la machine si la liste est remplie (§ 16.5) ; quotas ; révocation (effet ≤ 60 s, immédiat via `Oublier`) |
| Base volée | seulement des empreintes SHA-256 de tokens aléatoires |
| Force brute de tokens | 256 bits ; 10 échecs puis 1 essai / 5 s par IP ; liste d'IP de nginx |
| Machine non approuvée ou refusée | 401 tant que le statut n'est pas `approuvee` |
| Bombe snappy / gzip | taille annoncée vérifiée avant décompression ; lecture bornée |
| Protobuf ou JSON piégé | décodeurs bornés, fuzzés ; types protobuf « groupe » refusés |
| Explosion de cardinalité | quotas par machine, par nom, au total |
| Déluge de logs | quota par machine (429) ; limite de l'agent en amont |
| Horloge fausse (volontaire ou non) | corrigée jusqu'à 10 min, refusée au-delà ; écart conservé pour alerte |
| Inondation de requêtes | débit par IP et par machine ; 4 décodages simultanés ; nginx en amont (tampon des corps) |
| Avalanche d'adresses ou de faux tokens | tables bornées (seaux 10 000, cache 4 096 vidé si plein) |
| Fuite d'information | messages d'erreur courts et fixes, texte brut, `nosniff` ; jamais le token dans le journal |

### 16.5 Accès d'ingestion : nginx par IP seulement **[Décidé, réponse du 09/11]**

- nginx ne garde, pour mirador, que : TLS, **liste d'IP**, limite de débit,
  taille des corps. **Plus de `map` de tokens** dans sa configuration.
- Les tokens sont **gérés uniquement par mirador-server** : créés à
  l'enrôlement (partie 5), stockés en empreinte, révoqués ou recréés dans
  l'interface (étape 5) ; en attendant l'interface, par des commandes du
  serveur (partie 5).
- **Token lié à des adresses** (réponse « oui » du 09/11) : chaque machine a une
  liste d'adresses ou de préfixes autorisés (`ips_autorisees`, migration 0002),
  réglable dans l'interface. Vide = toute adresse admise par nginx.
  - Hors liste → **403** : l'agent garde ses lots et réessaie ; rien n'est perdu
    le temps de corriger la liste. Compté comme un échec d'authentification
    pour l'adresse, et écrit dans le journal du serveur.
  - Préfixes acceptés (ex. `2001:db8:1:2::/64` pour une IPv6 qui change, ou le
    bloc d'un fournisseur) ; IPv4 écrite en IPv6 reconnue.
  - Liste illisible → tout est refusé (jamais tout accepté) ; l'interface
    vérifiera la saisie avec la même fonction (`LireIPs`).
  - La **dernière adresse vue** (`derniere_ip`) est gardée, écrite avec `vu_le`
    une fois par minute : l'interface la proposera pour remplir ou corriger la
    liste. À l'approbation d'un enrôlement, l'adresse de la demande sera
    proposée (case cochée par défaut).
  - Coût : une comparaison par préfixe et par requête, rien en plus en base.
- Période en parallèle : la `map` actuelle reste pour VictoriaMetrics (Alloy,
  Proxmox, OPNsense) jusqu'à la bascule (étape 7) ; elle ne s'applique pas aux
  adresses de mirador.
- Étape 6 : Proxmox et OPNsense envoient « `Token xxx` » au lieu de
  « `Bearer xxx` » ; mirador acceptera les deux à ce moment-là.
- Exemple nginx (à adapter par l'utilisateur, rien n'est appliqué par Claude) :

```nginx
location /api/agent/ {
    include /etc/nginx/ip-ingestion.conf;   # allow ...; deny all;
    limit_req zone=ingestion burst=50 nodelay;
    client_max_body_size 8m;
    proxy_set_header X-Forwarded-For $remote_addr;
    proxy_pass http://172.30.0.20:9440;
}
```

  `MIRADOR_PROXY` (fichier de démarrage) doit contenir l'adresse de nginx,
  sinon toutes les requêtes sembleraient venir de nginx (limites par IP et
  liaison token ↔ IP inopérantes).

### 16.6 Partie 4 : stockage branché

**Métriques** (`internal/server/stockage/metriques`) : TSDB de Prometheus (§ 16.1).

| Choix | Raison | Coût mesuré |
|---|---|---|
| Deux bases : `brut/` (tous les points, **7 j**) et `agrege/` (**un point par 5 min, 30 j**) | brief | agrégats : ~10 fois moins de points que le brut à 30 s |
| Agrégat : **moyenne** pour une jauge, **dernière valeur** pour un compteur (`_total`, `_count`, `_sum`, `_bucket`) | `rate` / `increase` restent justes sur les agrégats | — |
| Points en retard acceptés jusqu'à **24 h** (fenêtre « hors ordre » de la TSDB ; 4 h au départ, corrigé en partie 5) | file d'attente d'un agent après une coupure du serveur (8 Mio ≈ **19 h** de lots) ; au-delà : refusés et comptés, le lot n'échoue pas | mesuré : rattraper 20 h pour 9 000 séries (21,6 M points) prend 8 s, tas stable ~25 Mo |
| Les agrégats attendent ces 24 h avant de calculer une fenêtre ; progression gardée sur disque | agrégats toujours complets, reprise sans trou ni doublon ; sans gêne : les 7 derniers jours sont lus dans le brut | — |
| Lecture : brut si la période tient dans sa rétention, agrégats sinon ; limites de séries et de points | protection mémoire | — |
| Rétention et plafond de taille **à chaud** (`ApplyConfig`, fenêtre de retard redonnée) ; suppression de **blocs entiers** | brief ; testé | — |
| Dépendances de la TSDB : 77 modules compilés (licences Apache-2.0 / MIT / BSD relues, THIRD-PARTY.md), dont les SDK des nuages tirés par la configuration de Prometheus, **jamais appelés** | seule bibliothèque mesurée qui tient le budget ; la réécrire coûterait des mois et un risque | binaire **12 → 24,6 Mo** ; RAM ~+1 Mo ; govulncheck en CI |

**Logs** (`internal/server/stockage/journaux`) : option (a) du § 16.1.

| Choix | Raison | Coût mesuré (1 journée du parc : 1,4 M lignes) |
|---|---|---|
| Un fichier par heure de réception ; blocs zstd de ~256 Kio de texte, écrits au plus tard après **30 s** | purge par fichiers entiers ; arrêt brutal : au plus 30 s de logs perdus (arrêt normal : rien) | écriture **2,3 µs/ligne** (~3 s de CPU par jour) ; disque **37 Mo/jour** (~1,1 Go / 30 j) |
| En-tête de bloc : période, valeurs de `host`, `job`, `level`, `unit`, `container`, `site`, `env` (64 max), **filtre de Bloom** des mots (8 bits/mot) ; CRC32C de l'en-tête et des données | sauter les blocs inutiles sans les décompresser ; bloc abîmé détecté et écarté, fin de fichier tronquée coupée au redémarrage | Bloom : ~10 % du disque |
| En mémoire : 24 octets par bloc + un résumé par fichier ; le reste est relu sur disque à la demande | 30 j ≈ 30 000 blocs ≈ 1 Mo | index relu en **15 ms** au démarrage (1 jour) |
| Recherche : champs exacts, **mots entiers** (Bloom), **morceau de texte** (sans Bloom) ; plus récentes d'abord, arrêt dès que la limite est atteinte ; 2 décompressions en parallèle | brief (recherche bornée) | mot rare sur 24 h : **8 ms** (979 blocs sautés sur 980) ; erreurs d'une machine sur 1 h : 21 ms ; morceau de texte sur 24 h : 0,66 s ; 500 dernières lignes : 8 ms |
| Limites : période ≤ 31 j, ≤ 10 000 lignes, ≤ 20 000 blocs lus, ≤ 10 s ; au-delà résultat partiel marqué « tronqué » | protection CPU / mémoire | morceau de texte sur 30 j ≈ 20 s → tronqué à 10 s : préférer les mots entiers |
| Rétention (30 j) et plafond de taille à chaud ; jamais le fichier en cours | brief | — |

Serveur complet (ingestion + stockage), **50 agents × 600 séries / 30 s + logs**,
3 min (machine de développement, générateur de charge dans le même processus) :
RSS stable **~119 Mo** (96 Mo propres), **0,43 %** d'un cœur. Mesure longue et
I/O par jour : partie 7.

Fuzzing : le lecteur d'en-tête de bloc a trouvé un **vrai défaut** (longueur
d'une chaîne comparée au tampon avant d'être lue → plantage sur fichier abîmé),
corrigé ; le cas est gardé comme test.

Modèle de menaces (partie 4) :

| Menace | Parade |
|---|---|
| Disque plein | rétention et plafonds de taille par base, appliqués à chaud ; suppression de fichiers entiers |
| Fichier de logs abîmé ou modifié | CRC32C ; tailles bornées avant toute allocation ; bloc écarté ; lecteur fuzzé en CI |
| Arrêt brutal | métriques : WAL (rien perdu) ; logs : ≤ 30 s ; fin tronquée coupée au redémarrage |
| Recherche coûteuse (volontaire ou non) | période, lignes, blocs et durée bornés ; 2 cœurs au plus |
| Données très anciennes ou futures | > 24 h de retard refusé ; futur : écarté à l'ingestion (§ 16.4) |
| Dépendance vulnérable | govulncheck en CI (code réellement appelé) ; mise à jour de `golang.org/x/net` faite |

### 16.7 Partie 5 : enrôlement, configuration, battements, mises à jour

Rappel : la machine **demande** toujours ; le serveur ne fait que répondre,
avec des valeurs typées. Jamais de commande, de script ni de chemin.

| Élément | Choix | Raison / coût |
|---|---|---|
| Enrôlement | jeton à usage unique (24 h par défaut, 7 j max), empreinte seule en base ; 1re demande = machine « en attente » ; seule l'installation qui a utilisé le jeton (identifiant aléatoire de 128 bits) peut suivre la demande ; nom unique ; à l'approbation, token de 256 bits (`mirador_…`) remis ; une nouvelle remise (réponse perdue) **révoque** le précédent | brief ; un jeton volé après usage ne donne rien ; 10 jetons faux puis 1 essai / 10 s par IP |
| Approbation | commande `approuver` (interface à l'étape 5) ; par défaut, l'adresse de la demande devient la **seule adresse autorisée** du token (§ 16.5) ; `-sans-ip` sinon | réponse du 09/11 |
| Configuration distante | portées `defaut` → `groupe:NOM` → `machine:NOM`, fusion réglage par réglage ; document vérifié **à l'enregistrement** avec le code de l'agent (champs connus, mêmes bornes) puis à chaque envoi ; ETag (304 : rien transféré) | § 6.7 ; un document faux ne part jamais |
| Application chez l'agent | récupération toutes les 5 min (± 20 %) ; document gardé sur disque, agent **redémarré proprement** pour l'appliquer (quelques secondes) ; au démarrage, la dernière configuration gardée est relue sans attendre le réseau | plus simple et plus sûr que reconfigurer chaque collecteur à chaud ; changements rares |
| Battement | toutes les minutes (± 20 %) : version, architecture, démarrage, essai ou échec de mise à jour ; écrit en base une fois par minute (une transaction) | « agent muet » et suivi des mises à jour |
| Publication d'une version | manifeste signé sur le PC Windows (`mirador-release`) ; le serveur **revérifie la signature** avec les mêmes clés publiques que l'agent (aucune clé privée sur le serveur) ; binaire et manifeste passés par l'entrée standard de `docker exec` | une erreur se voit tout de suite, pas sur 25 machines |
| Distribution | version assignée globalement ou par machine ; une machine ne peut télécharger **que** la version qui lui est assignée, pour son architecture | — |
| Mise à jour chez l'agent | seulement avec `MIRADOR_MAJ_AUTO=oui` dans le fichier **local** (jamais réglable à distance) ; manifeste vérifié **avant** téléchargement ; binaire vérifié ; `-self-test` ; bascule atomique ; redémarrage ; **retour arrière** si pas de battement réussi en 10 min ; une version en échec n'est **pas retentée** (signalée au serveur) | § 6.8 |
| Clés publiques | `cles/publiques.txt` intégré par `go:embed` dans l'agent **et** le serveur (même résultat avec `make` et l'image Docker) | une seule source | **Remplacé le 11/11 : clé posée à l'installation (§ 18.25).**
| `mirador-release` (Windows) | Ed25519 ; clé privée chiffrée : **Argon2id** (3 passes, 256 Mio, 4 fils) + **AES-256-GCM**, clé publique et paramètres liés au chiffré ; fichier jamais écrasé ; phrase de passe ≥ 12 caractères, toujours tapée au clavier ; refuse de signer un fichier qui n'est pas un exécutable Linux de l'architecture annoncée | réponse du 09/11 ; binaire de 3,9 Mo |
| Commandes du serveur | `machines`, `jeton`, `approuver`, `refuser`, `revoquer`, `token`, `ips`, `etiquettes`, `config`, `voir-config`, `publier`, `cible` (`docs/administration-serveur.md`) ; base ouverte directement (SQLite accepte un second processus), jamais migrée par une commande ; audit sans secret | en attendant l'interface ; une révocation prend effet en 60 s au plus |

Coût : binaire de l'agent 7,3 → 8,1 Mo (client du serveur, vérification des
mises à jour) ; quelques requêtes par minute. Mémoire de l'agent dans ce mode :
à mesurer sur srv-test quand il passera sur mirador-server (partie 7).

Défauts trouvés et corrigés pendant cette partie (par les tests de bout en bout) :

- la configuration distante gardée sur disque ne se relisait pas (durées
  réécrites en nombre) : l'agent serait reparti sur sa seule configuration
  locale après un redémarrage ;
- le serveur refusait de publier une version d'une autre architecture que la
  sienne (vérification de l'agent réutilisée telle quelle) ;
- la fenêtre de retard des métriques (4 h, partie 4) était plus courte que la
  file d'attente de l'agent (~19 h) : portée à 24 h (§ 16.6).

Modèle de menaces (partie 5) :

| Menace | Parade |
|---|---|
| Jeton d'enrôlement volé | usage unique, durée limitée ; après la 1re demande, seule l'installation d'origine peut continuer ; la machine reste « en attente » tant que l'administrateur n'a pas approuvé un nom qu'il reconnaît |
| Force brute de jetons | 256 bits ; 10 échecs puis 1 essai / 10 s par IP ; liste d'IP de nginx |
| Serveur compromis | ne peut pousser **aucune commande** ; configuration limitée aux champs typés de l'agent ; ne peut pas activer les mises à jour (réglage local) ; ne peut pas signer un binaire (clé privée sur le PC Windows seulement) ; peut seulement retenir une version ou couper l'accès |
| Binaire modifié sur le serveur ou en route | signature Ed25519 et SHA-256 vérifiés par l'agent ; version plus ancienne refusée sauf autorisation signée |
| Mauvaise version poussée | essai sur une seule machine d'abord (`cible -machine`) ; self-test ; retour arrière automatique ; version en échec non retentée |
| Vol du fichier de clé de signature | inutilisable sans la phrase de passe ; Argon2id rend chaque essai coûteux (256 Mio, ~1 s) |
| Perte de la clé de signature | copie hors du PC ; une 2e clé publique peut être ajoutée (rotation) |
| Document de configuration piégé | champs inconnus refusés (commande, script, URL, chemin absents du schéma) ; vérifié avant enregistrement, avant envoi, et chez l'agent |
| Fuite de secrets | tokens et jetons affichés une seule fois, jamais journalisés ni dans l'audit ; empreintes seulement en base ; fichiers 0600 |

### 16.8 Comparatif DuckDB (demande du 10/11) — **[Décidé : on garde la TSDB et le moteur de logs]**

Question : remplacer la TSDB de Prometheus (et éventuellement le moteur de
logs) par DuckDB, pour n'avoir que SQLite + DuckDB. Banc reproductible dans
`bancs/stockage` (`TestBancDuckMetriques`, `TestBancDuckLogs`), mêmes données
et mêmes requêtes que les bancs de la partie 1. DuckDB 2.0.0, pilote
`github.com/duckdb/duckdb-go/v2`, plafond mémoire 100 Mo (et 50 Mo), 2 fils.

**Métriques** (50 agents × 600 séries, 30 s, 12 h simulées) :

| Mesure | TSDB Prometheus | DuckDB, écriture par requête | DuckDB, écriture regroupée par cycle + partitions triées |
|---|---|---|---|
| CPU | 0,04 % d'un cœur | 0,19 % | **0,05 %** |
| RAM propre (en régime) | ~100 Mo (`GOMEMLIMIT=120MiB`) | ~120 Mo | **~55 à 75 Mo** |
| Disque | **2,1 o/point → 176 Mo/jour** | 7,1 o/point → 583 Mo/jour | 5,5 o/point → **450 Mo/jour** (×2,6) |
| Écrit sur disque | **~1,3 Go/jour** | ~2,9 Go/jour | ~3,5 à 4 Go/jour (×3) |
| Q1 : 5 séries d'une machine, 1 h | **0,06 ms** | 7,7 ms | 3,7 ms |
| Q2 : moyenne 5 min, 250 séries, 12 h | **28 ms** | 71 ms | 45 ms |
| Q3 : dernière valeur, 10 000 séries | 11 ms | 16 ms | 12 ms |
| Q4 : agrégats 5 min, toutes séries, 2 h | 850 ms (calcul en Go) | 70 ms | **41 ms** (SQL) |
| Purge | blocs entiers (à chaud) | fichier de partition entier (DELETE ne rend pas la place) | idem |

- « Écriture regroupée par cycle » : le serveur garderait les points en
  mémoire jusqu'à 30 s avant de les écrire. Un arrêt brutal perdrait ces
  secondes, sauf à ne répondre à l'agent qu'après l'écriture.
- Sur 7 jours de brut : ~1,2 Go (TSDB) contre ~3,2 Go (DuckDB), pour un
  plafond total de 8 Go.

**Logs** (1 journée du parc : 1,4 M lignes, 135 Mo de texte) :

| Mesure | Moteur actuel (segments zstd) | DuckDB | SQLite FTS5 (rappel) |
|---|---|---|---|
| CPU d'écriture | 0,6 µs/ligne (prototype) ; 2,3 µs avec index et Bloom (moteur réel, § 16.6) | 3,4 µs/ligne | 11,5 µs/ligne |
| Disque | **34–37 Mo/jour** | 58 Mo/jour | 370 Mo/jour |
| Écrit sur disque | **34–37 Mo/jour** | 274 Mo/jour | 1 511 Mo/jour |
| **RAM ajoutée** | **quelques Mo** (index de 24 o/bloc) | **+140 à 170 Mo** (même plafonné à 50 Mo) | — |
| Erreurs d'une machine, 1 h | 21 ms (moteur réel) | **3 ms** | 4 ms |
| Mot rare, 24 h | **8 ms** (Bloom) | 45–68 ms | — |
| Morceau de texte, 24 h | 660 ms (moteur réel) | **45–68 ms** | 76 ms à 24 s |
| Purge | fichiers entiers | DELETE ne rend pas la place → fichier par jour | 10 s, 500 Mo écrits |

**Coûts communs à DuckDB** :

- moteur **C++** dans le serveur : compilation cgo, binaire **71 Mo**
  (DuckDB seul, statique) au lieu de 24,6 Mo pour tout le serveur actuel ;
  avertissements glibc en statique ; image Docker plus grosse ; govulncheck
  n'analyse pas le C++ ;
- en échange, les 77 modules Go tirés par Prometheus disparaissent ;
- requêtes en **SQL** : agrégations et tableaux plus simples à écrire.

**Lecture des résultats** :

- **Logs avec DuckDB : non.** +140 à 170 Mo de RAM (le plafond n'est pas
  tenu), ajoutés aux métriques, dépassent le budget de 256 Mio. Écritures ×7
  et disque ×1,6. Seul gain : la recherche de texte libre.
- **Métriques avec DuckDB : possible, mais plus cher en disque.** Moins de RAM
  (bon point), CPU équivalent. Mais disque ×2,6 et écritures ×3, cgo, binaire
  ×3 ; et pour tenir le CPU, il faut regrouper les écritures (perte possible
  de 30 s à l'arrêt brutal, ou réponse retardée aux agents).

**Décision du 10/11** : choix 1, on garde la TSDB de Prometheus pour les
métriques et le moteur de segments zstd pour les logs.

**Encodage XOR2 de la TSDB** (mesuré le 10/11, même banc, 2 essais par
variante) : 2,09 → **1,90 octet par point** (172 → 157 Mo/jour pour 30 000
séries, **−9 %**) ; CPU (0,39 µs/point), temps des requêtes et RAM identiques
(écarts de RAM dans les deux sens d'un essai à l'autre). **Activé** dans le
serveur ; les blocs déjà écrits en XOR restent lisibles (testé).

Autres moteurs examinés (sans banc) : VictoriaMetrics plus économe en disque
mais pas prévu pour être intégré à un autre programme (en service séparé :
248 Mo de RAM mesurés sur le VPS) ; InfluxDB, TimescaleDB, QuestDB,
ClickHouse : serveurs complets, hors budget mémoire ; moteur maison : gain
faible pour un coût et un risque élevés.

### 16.9 Partie 6 : sauvegarde et restauration

| Élément | Choix | Raison / coût mesuré |
|---|---|---|
| Contenu | toujours : base SQLite (`VACUUM INTO`, cohérent à chaud), binaires de l'agent publiés, fichier de démarrage (pour mémoire) ; en option : métriques (instantané de la TSDB, tête comprise) et logs (segments jusqu'à une taille figée) | brief (« configuration toujours, métriques et logs en option ») |
| Format | tar → zstd → chiffrement ; manifeste final avec l'empreinte SHA-256 de chaque fichier | une seule passe, en flux |
| Chiffrement | AES-256-GCM par segments de 64 Kio ; clé de chaque archive dérivée (HKDF-SHA256) de la clé des secrets et d'un sel aléatoire ; nonce = numéro de segment + marque « dernier » | modification, réordonnancement, segment ôté, fin coupée : détectés (testés) ; la clé n'est jamais dans l'archive |
| Destinations | dossier local (volume, toujours) ; **SFTP** (empreinte de l'hôte obligatoire, nom provisoire puis renommage, rétention distante) ; **S3** (un envoi signé SigV4 avec la bibliothèque AWS déjà présente ; ≤ 5 Gio) | brief ; S3 sans suppression : clé en **écriture seule** + règle de cycle de vie → un serveur compromis ne peut pas détruire les sauvegardes |
| Secrets (clé SSH, secret S3) | chiffrés en base (paquet `secrets` : AES-256-GCM, clé dérivée de la clé des secrets, usage lié au chiffré) ; masqués à l'affichage et dans l'audit ; « *** » = garder | brief (secrets chiffrés) ; réutilisé pour les notifications (étape 4) |
| Planification | chaque jour à l'heure réglée (UTC), défaut 02:43, configuration seule, 14 archives ; demandes par commande (et interface, étape 5) déposées en base et faites par le serveur en marche (seul à pouvoir copier la TSDB) | aucun nouveau port ; historique en base (migration 0004) pour l'alerte « sauvegarde en échec ou trop ancienne » (étape 4, règle : 26 h) |
| Restauration | seulement dans un dossier **vide** ; tout est déchiffré et vérifié (empreintes, version de la base) avant d'être mis en place ; archive d'un serveur plus récent refusée ; `verifier-sauvegarde` contrôle sans restaurer | jamais d'écrasement de données |
| Coût | configuration seule : 5 Ko en 5 ms ; débit ~280 Mo/s en sauvegarde, ~500 Mo/s en restauration (données déjà compressées, cas le plus défavorable) → ~8 s pour un serveur plein (~2 Go) | sous charge (30 000 séries) : aucune hausse de RAM mesurée |
| Test en CI | `TestSauvegardeRestauration` : données réelles, sauvegarde à chaud par la commande, restauration sur une instance vide, vérification (token, configuration, métriques, logs) ; fuzzing du lecteur d'archive | brief |

Défaut trouvé par la mesure et corrigé : deux sauvegardes dans la même
seconde avaient le même nom (la seconde échouait) → numéro ajouté.

Modèle de menaces (partie 6) :

| Menace | Parade |
|---|---|
| Vol d'une archive | chiffrée ; inutilisable sans la clé des secrets (gardée à part) |
| Archive modifiée ou piégée | GCM par segment + empreintes ; chemins vérifiés (rien hors du dossier, seulement les dossiers attendus) ; tailles bornées ; lecteur fuzzé en CI |
| Faux serveur SFTP | empreinte de l'hôte obligatoire |
| Serveur mirador compromis qui détruit les sauvegardes | S3 : clé en écriture seule, rétention par le compartiment ; SFTP : compte dédié (le serveur SFTP peut garder ses propres instantanés) |
| Vol de la base | secrets de destination chiffrés avec la clé des secrets (fichier séparé) |
| Restauration par erreur sur des données vivantes | refusée si le dossier n'est pas vide |
| Perte de la clé des secrets | documentée : copie hors du VPS obligatoire ; sans elle, les archives sont illisibles (c'est voulu) |

### 16.10 Partie 7 : test de charge, image Docker, installation

**Test de charge** (`TestChargeServeur`, `CHARGE=1`) : vrai binaire du serveur
dans son propre processus, `GOMEMLIMIT=200MiB` comme dans le conteneur ;
**50 agents** simulés en HTTP comme de vrais agents (600 séries chacun toutes
les 30 s = 30 000 séries, ~10 lignes de logs / 30 s chacun ≈ 1,4 M lignes par
jour, battement chaque minute, configuration toutes les 5 min) ; 2 h 30 de
données passées envoyées d'abord (file d'attente vidée en respectant les
limites de débit), pour que la **première compaction de la TSDB** tombe dans
la mesure. Mesures prises dans `/proc/<pid>` du serveur seul.

Mesure : **37 min** en temps réel (le conteneur de développement a redémarré
ensuite ; la compaction, moment le plus chargé, avait eu lieu à la 26e
minute). Données brutes : `docs/mesures/charge-50-agents-2026-11-10.csv`.

| Mesure | Résultat | Objectif (§ 7.1) |
|---|---|---|
| Requêtes | 9 650, **0 erreur** | — |
| CPU moyen | **0,55 %** d'un cœur (pic 1,1 % pendant la compaction) | < 5 % |
| RAM propre | 113 à 127 Mo (moyenne 122 Mo) ; **RSS max 157 Mo** | < 256 Mio |
| Écritures | 0,7 Mo/min en régime + 41 Mo par compaction (toutes les 2 h) → **~1,6 Go/jour ≈ 19 Ko/s** | < 1 Mo/s |
| Comparaison | stack actuelle : ~770 Mio de RAM (VictoriaMetrics 248, VictoriaLogs 187, Grafana 291) | — |

À confirmer sur le VPS par la mesure de 24 h (`docs/migration/installation-en-parallele.md`
§ 5), avec les vraies machines.

**Image Docker** : construite et essayée par la CI à chaque envoi (démarrage
en lecture seule, sans capacité, `no-new-privileges` ; état « healthy » ;
sauvegarde dans le conteneur) ; publiée sur `ghcr.io/prohand/mirador-server`
**seulement** pour un tag de version `v*` posé volontairement. L'image
contient la licence GPL et la liste des composants tiers (`/licences`) ; le
contexte de construction ne contient que le code nécessaire (`.dockerignore`).
SQLite garde ses tables temporaires en mémoire : l'image n'a pas de `/tmp`.

**Consultation sans interface** : `voir-metriques` et `voir-logs` interrogent
le serveur en marche par un **socket Unix** du dossier des données (0600,
aucun port réseau, lecture seule).

**Installation sur le VPS** : `docs/migration/installation-en-parallele.md`, à faire par
l'utilisateur. Point relevé : le vhost d'ingestion actuel refuse **au niveau
du serveur** toute requête sans token de la `map` ; le contrôle est déplacé
dans les deux anciennes `location` (VictoriaMetrics, VictoriaLogs), et la
`location /api/agent/` de mirador n'est filtrée que par IP (§ 16.5). nginx
doit transmettre `X-Forwarded-For` (aujourd'hui seulement `X-Real-IP`).

Modèle de menaces (partie 7) :

| Menace | Parade |
|---|---|
| Image publiée par erreur ou modifiée | publication seulement sur tag de version ; construite par la CI depuis le dépôt ; version figée dans Compose |
| Contexte de construction qui embarque des fichiers privés | `.dockerignore` en liste blanche (code et licence seulement) |
| Socket d'administration détourné | fichier 0600 dans le volume, propriétaire = utilisateur du serveur ; lecture seule ; aucun port |
| Agents bloqués ou acceptés par erreur après le changement nginx | `curl` de vérification (401 attendu de mirador) dans le guide ; anciennes routes toujours protégées par la `map` |

---

## 17. Étape 4 — alertes et notifications (en cours)

Plan de l'étape (une partie = un ou plusieurs commits, mesures à chaque fois) :

| Partie | Contenu |
|---|---|
| 1 | Moteur d'évaluation, règles en base rechargées à chaud, historique, import des 70 règles + rapport, règles mirador (OOM, sauvegarde, horloge…), métriques internes, commandes, banc |
| 2 | Silences, inhibitions, dépendances entre équipements, fenêtres de maintenance, accusés de réception, regroupement et rappels, mode « ombre » |
| 3 | Notifications : interface commune, Telegram, ntfy, e-mail ; surveillance des canaux, bascule principal ↔ secours avec anti-rebond, file d'attente bornée sur disque, historique des envois, test d'envoi, heartbeat HetrixTools ; bout en bout avec panne simulée |
| 4 | Olvid : test du daemon par l'utilisateur (commandes fournies), puis module gRPC si le test est concluant |
| 5 | Comparaison avec vmalert (mode ombre), test de charge avec alertes, bilan RAM / CPU / I/O |

### 17.1 Langage et moteur : PromQL restreint **[Décidé, réponse du 10/11]**

Le § 9.2 prévoyait un sous-ensemble de PromQL écrit pour mirador. Mesure faite,
je propose d'utiliser **le moteur PromQL de la bibliothèque Prometheus**, déjà
compilé avec la TSDB :

| Critère | Sous-ensemble maison (§ 9.2) | Moteur PromQL de la bibliothèque (retenu) |
|---|---|---|
| Règles actuelles | à traduire une par une, rapport « approché » probable sur les jointures (`on(instance)`, `and`, `or`, `{__name__=~…}`) | **68 / 70 identiques** (texte inchangé), 2 sans équivalent (Watchdog, SyslogMuet : voir § 17.2) |
| Comparaison avec vmalert (mode ombre) | écarts possibles dus au langage | même langage, même résultat attendu |
| Code à maintenir | analyseur + évaluateur (plusieurs milliers de lignes) | ~250 lignes de restriction et d'adaptation ; le moteur est celui de Prometheus, éprouvé |
| Dépendances | aucune | +2 petits modules BSD-3 (`facette/natsort`, `edsrzf/mmap-go`) |
| Binaire du serveur | — | **25,8 → 27,1 Mo** (+1,3 Mo) |
| CPU (banc § 17.4) | non mesuré | **0,53 à 0,76 % d'un cœur** pour 75 règles sur 28 300 séries |

Restrictions (langage restreint du brief, « sans exécution de code ») :

- PromQL lit et calcule, il ne peut rien exécuter ; en plus, **liste blanche de
  51 fonctions** (`langage.go`) : rien d'expérimental, rien qui n'a pas été relu ;
- pas de modificateur `@`, pas de décalage négatif ; fenêtre ≤ 7 j (rétention brute) ;
- expression ≤ 4 Kio ; **1 000 000 de points** chargés au plus par évaluation
  (~16 Mo), **10 s** au plus ; une règle à la fois (pas de pic parallèle) ;
- modèles de texte (résumé, description) : `text/template` avec seulement des
  fonctions de mise en forme (`humanize`, `humanizePercentage`,
  `humanizeDuration`…), **aucune requête** depuis un modèle (Prometheus en
  permet), texte produit ≤ 2 Kio.

Ajout mirador : **`lag()`** (fonction MetricsQL de VictoriaMetrics, utilisée
par AgentMuet et les 3 « sources muettes ») : secondes depuis le dernier point
de chaque série dans la fenêtre, même sens que MetricsQL.

Réponse à « évaluation incrémentale, pas de rescan complet » du brief : chaque
évaluation relit **seulement la fenêtre de la règle** (pas l'historique), dans
la base brute ; les fenêtres de 1 à 10 min sont dans la tête de la TSDB (en
mémoire). Les fenêtres longues (7 j, 1 j, 12 h) coûtent le plus (§ 17.4) mais
restent sous 0,2 % d'un cœur au total. Si le parc grossit : règles longues
évaluées toutes les 5 min au lieu de 1 (réglage par règle, déjà possible).

### 17.2 Règles : stockage, format, import

| Élément | Choix | Raison / coût |
|---|---|---|
| Stockage | table `regles` (JSON vérifié à l'écriture **et** à la lecture), audit de chaque changement (avant / après) | brief (« règles dans la base, rechargées sans redémarrage ») |
| Rechargement | compteur `generations.regles` augmenté dans la transaction de chaque modification ; le serveur le relit toutes les 10 s (une requête d'une ligne) et ne relit la table que s'il a changé | effet ≤ 10 s, pas de relecture inutile |
| Format d'une règle | champs de vmalert en français : `nom`, `groupe`, `intervalle`, `expr`, `pour`, `garder` (= `keep_firing_for`, anti-clignotement), `gravite`, `etiquettes`, `resume`, `description`, `active`, `origine`, `note` | lisible et modifiable à la main ; même sens que vmalert |
| Export / import | YAML mirador versionné (`version: 1`), relu strictement (champ inconnu = refus) ; import vmalert reconnu tout seul ; rapport règle par règle (exact / approché / impossible) ; option `-essai` | brief (export YAML, suivi Git, rapport d'import) |
| Règles mirador | posées **une fois** (une règle supprimée ne revient pas) : `OomKiller` (activée, § 4.6 bis), `SauvegardeTropAncienne` (26 h), `SauvegardeEnEchec`, `HorlogeDecalee` (> 60 s pendant 10 min), `MiseAJourAgentEchouee`, `ServeurDisquePresquePlein` (< 10 %), `EvaluationAlertesLente` | brief (supervision de la supervision) |

Rapport d'import des fichiers actuels (`TestImportRegLesActuelles`) :

| Classement | Nombre | Règles |
|---|---|---|
| exact | 68 | toutes les autres (dont 37 règles de sources sans agent, notées « données attendues à l'étape 6 ») |
| impossible | 2 | **Watchdog** : remplacée par le heartbeat HetrixTools du serveur (partie 3) ; **SyslogMuet** : lit `syslog_lignes_24h`, calculée aujourd'hui par vmalert-logs → importée **désactivée**, remplacée à l'étape 6 par « dernière ligne reçue » tenue à l'ingestion syslog |

### 17.3 États, historique, métriques internes

- États : `en_attente` (condition vraie, durée « pour » pas atteinte) →
  `active` → `resolue`. Étiquettes de l'alerte = celles de la série sans
  `__name__` + celles de la règle + `alertname` + `severity` (comme vmalert :
  silences et routages restent compatibles).
- **Écriture en base seulement quand l'état change** (début, passage en
  alerte, fin), en une transaction par tour d'évaluation ; une alerte en
  attente qui disparaît est effacée (pas de bruit dans l'historique).
  Historique : début, passage en alerte, fin, valeur au début, valeur
  maximale, dernière valeur, résumé ; purge des alertes résolues après 180 j.
- **Redémarrage du serveur** : alertes en cours relues (pas de nouvelle
  notification, « depuis » conservé, durée « pour » continuée) ; **délai de
  3 min** après le démarrage pendant lequel rien ne passe en alerte (les agents
  vident leur file d'attente ; sinon AgentMuet partirait pour tout le parc).
- Erreur d'évaluation (règle) : état gardé tel quel, erreur affichée
  (`etat-regles`), écrite une fois dans le journal. Une panne du **stockage**
  ou un délai dépassé marque le tour « en échec » : c'est ce qui arrêtera le
  heartbeat (partie 3) ; une règle mal écrite, elle, ne le coupe pas.
- **Métriques internes** (`interne.go`), écrites chaque minute dans la base,
  `instance="mirador-server"`, `job="mirador"` : dernière sauvegarde réussie
  (à défaut : démarrage du serveur), dernière sauvegarde en échec, décalage
  d'horloge et mise à jour en échec par machine, disque libre / total, taille
  de la base et des métriques, RSS, points reçus / refusés, temps d'évaluation
  par minute, alertes actives par gravité, règles en erreur. Coût : ~50 séries.
- Commandes : `regles`, `regles-importer`, `regles-exporter`, `regle-activer`,
  `regle-desactiver`, `regle-supprimer`, `alertes`, `etat-regles`,
  `alertes-en-cours` (`docs/administration-serveur.md`).

### 17.4 Mesures de la partie 1 (machine de développement, 4 cœurs)

Banc `TestBancAlertes` (`BANC_ALERTES=1`) : 68 règles importées + 7 règles
mirador ; **50 machines × 566 séries = 28 300 séries** (profil de l'étape 2 :
200 unités systemd, 10 conteneurs, 5 systèmes de fichiers…) ; 2 h d'historique
pour tout, **7 j** pour `ssl_certs_found_total` et `node_uname_info`, **24 h**
pour les systèmes de fichiers et SMART (fenêtres longues réellement remplies) :
9,7 millions de points.

| Mesure | Résultat |
|---|---|
| Un tour complet (75 règles) | 230 à 300 ms |
| Coût en régime (chaque règle à son intervalle, 30 s ou 1 min) | **0,53 à 0,76 % d'un cœur** (objectif serveur complet : < 5 %) |
| Règles les plus chères | CollecteCertificatsMuette (7 j) 65 ms, ServiceRedemarreEnBoucle (1 h × 5 000 séries) 36 ms, DisqueSaturationPrevue (12 h) 31 ms, SecteursRealloues (24 h) 19 ms |
| Mémoire allouée par tour | 40 Mo (libérée aussitôt) ; pic de tas +74 Mo au-dessus du départ, déchets non ramassés compris (avec `GOMEMLIMIT` le ramasse-miettes passe plus tôt) |
| Écritures en base | une transaction par tour **seulement si un état change** ; rien en régime calme |
| Binaire | +1,3 Mo |

À mesurer en partie 5 : RAM du serveur complet sous charge **avec** les
alertes (test de charge de l'étape 3 + règles).

### 17.5 Modèle de menaces (partie 1)

| Menace | Parade |
|---|---|
| Règle qui épuise la mémoire ou le CPU (volontaire ou non) | 1 000 000 de points et 10 s par évaluation ; une règle à la fois ; fenêtre ≤ 7 j ; expression ≤ 4 Kio ; durée de chaque règle affichée + alerte EvaluationAlertesLente |
| Règle qui exécute du code ou lit hors des métriques | PromQL ne peut que lire la base des métriques ; liste blanche de fonctions ; modèles de texte sans requête ni accès externe |
| Fichier de règles piégé (YAML géant, alias en boucle) | 2 Mio au plus ; lecture stricte (champ inconnu refusé) ; tout est vérifié avant enregistrement, tout ou rien |
| Définition abîmée en base | relue et vérifiée au chargement ; erreur signalée, jamais ignorée en silence |
| Avalanche de fausses alertes au redémarrage | état relu depuis la base ; délai de 3 min |
| Panne du stockage pendant l'évaluation | état gardé (ni début, ni fin) ; tour marqué en échec (heartbeat coupé, partie 3) |
| Modification d'une règle sans trace | audit avant / après de chaque changement |

### 17.6 Partie 2 : sourdine, regroupement, rappels, mode ombre

Paquet `internal/server/notif`. Chemin d'une alerte : moteur (début / fin) →
**aiguillage** (groupe, sourdine, attente, rappels) → envoi (partie 3) ou
simple note en **mode ombre**.

| Élément | Choix | Raison / coût |
|---|---|---|
| Regroupement | par `alertname` + `instance` (réglable) ; une alerte est rangée **dès son arrivée** ; premier message après l'**attente** (critical 10 s, warning / info 30 s), ensuite au plus un message par **intervalle** (5 min) ; message de fin pour une alerte annoncée ; une alerte jamais annoncée (finie pendant l'attente) ne fait aucun bruit | repris d'Alertmanager (SPEC § 4.7), même comportement qu'aujourd'hui |
| Rappels | critical toutes les 2 h, warning / info toutes les 12 h, tant que l'alerte dure et n'est **pas acquittée** ; 0 = jamais | brief (« rappels tant qu'une alerte n'est pas acquittée ») |
| Accusé de réception | `acquitter N -commentaire "…"` : qui, quand, commentaire gardés avec l'alerte (historique) ; arrête les rappels ; la fin est quand même annoncée | brief ; depuis Telegram / Olvid : partie 3 / 4 |
| Silences | sélecteur d'étiquettes PromQL (`{instance="pve1"}`, `=~` permis : expressions RE2, temps linéaire), début, durée (1 min à 90 j), auteur, commentaire ; annulables ; gardés pour l'historique | brief ; même syntaxe que les règles |
| Maintenances | cible `machine:NOM`, `groupe:NOM` (groupe réglé sur la machine) ou sélecteur ; ponctuelle ou **récurrente** (jours, heure, durée ≤ 7 j, fuseau Europe/Paris, passage à l'heure d'été compris) ; reprise automatique à la fin | brief |
| Inhibitions | source, cible, étiquettes égales ; posées par défaut : `AgentMuet` tue les warning / info de la même machine ; `SynologyVolumeDegrade` tue `SynologyVolumeEnReparation` | repris d'alertmanager.yml |
| Dépendances | enfant (`machine:`, `groupe:` ou sélecteur) → parent (machine) ; parent « en panne » = une alerte active d'une règle de la liste `regles_panne` (AgentMuet, ProxmoxMuet, OpnsenseMuet, UnifiMuet, SynologyInjoignable) ; les alertes des enfants sont tues, le message du parent dit « + N alertes d'équipements dépendants en sourdine » ; posée par défaut : `{via="collecteur"}` → `miradorcollector` (3e inhibition d'Alertmanager ; nom donné le 10/11) ; un seul niveau (pas de chaîne) | brief (« regroupées ou supprimées ») |
| Après la sourdine | une alerte toujours active à la fin d'un silence ou d'une maintenance est alors annoncée | même comportement qu'Alertmanager |
| **Mode ombre** | **par défaut** : tout est calculé, et chaque message qui serait parti est noté dans l'historique des envois (`envois`, statut `ombre`, texte complet) ; `mode actif` pour envoyer | brief ; vmalert et Alertmanager notifient pendant la période en parallèle |
| Message | modèle Telegram actuel (pastille, nom en gras, résumé, description en italique, machine, « depuis ») + valeur, durée, lien direct vers l'alerte (`lien` = adresse de l'interface), mention du canal de secours ; HTML **échappé** (le résumé contient des étiquettes, donc des données venues des machines) ; message trop long coupé entre deux alertes | SPEC § 4.7, brief |
| Relecture | réglages, sourdine et acquittements relus quand leur compteur change (≤ 5 s), et chaque minute (groupes des machines) ; redémarrage : les alertes actives sont tenues pour déjà annoncées (pas de doublon, rappels repris) | à chaud, sans redémarrage |
| Historique | `envois` : quand, canal, statut, type, gravité, nombre, durée, erreur, texte (≤ 4 Kio) ; purge après 180 j | brief (« historique des envois ») |
| Coût | un tour toutes les 5 s : quelques comparaisons par alerte active ; 3 lectures d'une ligne (compteurs) ; **aucune écriture** hors envoi | négligeable (non mesurable dans le banc) |

Commandes : `silence`, `silences`, `silence-annuler`, `maintenance`,
`maintenances`, `maintenance-supprimer`, `inhibition`, `inhibitions`,
`inhibition-supprimer`, `dependance`, `dependances`, `dependance-supprimer`,
`acquitter`, `envois`, `notif`, `notif-reglages`, `mode`.

Modèle de menaces (partie 2) :

| Menace | Parade |
|---|---|
| Silence trop large qui cache tout (erreur ou malveillance) | durée ≤ 90 j ; audit (qui, quoi) ; liste des silences et raison de sourdine de chaque alerte (`alertes-en-cours`) ; **sélecteur qui viserait tout refusé** (`{}`, `{instance=~".*"}` : au moins un filtre précis, testé) |
| Expression régulière abusive dans un sélecteur | RE2 (temps linéaire), sélecteur ≤ 1 Kio |
| Contenu des alertes (étiquettes venues des machines) dans un message HTML | échappement systématique, testé avec `<script>` |
| Déluge de messages | regroupement, intervalle de 5 min par groupe, dépendances, inhibitions |
| Rappels qui ne s'arrêtent jamais | acquittement ; rappel 0 = jamais |
| Mode ombre oublié | affiché par `alertes-en-cours` et `notif` ; l'interface l'affichera en permanence |

### 17.7 Partie 3 : canaux, bascule, file d'attente, heartbeat

| Élément | Choix | Raison / coût |
|---|---|---|
| Interface commune | `Canal` : `Envoyer(message)` et `Verifier()` (sans message) ; un canal = une structure + sa configuration ; Olvid s'ajoutera de la même façon (partie 4) | brief (« on peut en ajouter d'autres sans toucher au reste ») |
| Telegram | API Bot, `sendMessage` en HTML (modèle actuel), son seulement pour critical (comme aujourd'hui) ; vérification `getMe` **toutes les 5 min** (aucun message) ; adresse de l'API figée dans le code | brief ; détecte le blocage par le pare-feu vécu avant d'en avoir besoin |
| ntfy | `POST` sur `https://serveur/sujet`, titre, priorité (urgent / default / low), jeton facultatif ; vérification `/v1/health` chaque minute | brief ; désactivé par défaut |
| E-mail | SMTP **STARTTLS ou TLS obligatoire** (jamais en clair), authentification, texte brut UTF-8 ; vérification = connexion + chiffrement + authentification, sans message | brief ; désactivé par défaut ; **pas testé contre un vrai serveur** (seulement la configuration) : à essayer chez l'utilisateur s'il l'active |
| Principal / secours | deux réglages (`principal`, `secours`), **inversables** en changeant deux valeurs (testé) ; au départ Telegram principal, pas de secours | brief, SPEC § 10 |
| Routage par gravité | liste `tous` : gravités envoyées sur **tous** les canaux actifs en même temps (ex. `["critical"]`) ; les autres sur le principal seul (secours s'il est en panne) | brief (« critique sur plusieurs canaux, info sur un seul ») |
| Anti-rebond | panne après **3** échecs de suite (vérifications **ou** envois : un envoi raté compte, le daemon peut tourner sans réseau), retour après **3** vérifications réussies de suite ; réglables 1 à 20 ; un canal en panne est revérifié chaque minute | brief |
| Messages de bascule | une seule fois par changement d'état : « canal X (principal) en panne : erreur ; les alertes partent par : Y » sur les autres canaux ; « canal X revenu à la normale » sur le canal revenu et les autres ; le secours en panne est annoncé sur le principal ; chaque alerte envoyée par le secours le dit en tête | brief |
| Tout en panne | message gardé dans `file_notifications` (SQLite, **500 au plus**, les plus anciens partent d'abord), renvoyé dans l'ordre dès qu'un canal marche, avec « En attente depuis le JJ/MM HH:MM » | brief (« file bornée, sur disque léger, heure d'origine ») ; une ligne par message, seulement pendant une panne |
| Historique | chaque essai noté (`envois`) : canal, statut (`ok`, `echec`, `en_file`, `ombre`), secours oui / non, durée, erreur, texte | brief |
| Test d'envoi | `notif-tester CANAL` : demande déposée en base, faite par le **serveur en marche** (seul à détenir les secrets déchiffrés), résultat affiché | brief (« bouton envoyer un test », interface à l'étape 5) |
| Heartbeat | URL (secret) appelée chaque minute **seulement si les règles ont été évaluées sans panne du stockage depuis moins de 3 intervalles** ; sinon suspendu (HetrixTools prévient) ; indépendant des canaux et du mode ombre ; **désactivé par défaut** : utiliser un **nouveau** moniteur HetrixTools pour mirador (celui d'Alertmanager reste pour l'ancienne stack) | brief (« si le serveur ne peut plus évaluer ses règles, le heartbeat s'arrête ») |
| Secrets | jeton Telegram, jeton ntfy, mot de passe SMTP, URL du heartbeat : **chiffrés** en base (paquet `secrets`, usage lié au champ), jamais affichés (`***`), jamais dans l'audit ni le journal ; « *** » à l'enregistrement = garder | brief |
| Réseau | délais sur toutes les phases (10 s connexion, 15 s réponse, 30 s par envoi) ; TLS 1.2 au moins ; **redirections non suivies** ; **adresses internes refusées** pour ntfy, SMTP et heartbeat (loopback, privées, lien local, CGNAT), vérifiées sur l'adresse réellement jointe après DNS ; `reseau_prive` pour un ntfy ou un SMTP du réseau local ; erreurs **sans l'URL** (elle contient le jeton Telegram) | brief (« webhooks protégés contre le SSRF ») |
| Mode actif | refusé tant que le canal principal n'est pas configuré | évite de croire que les alertes partent |
| Coût | 1 requête HTTPS toutes les 5 min (Telegram) + 1 par minute et par autre canal actif + 1 par minute (heartbeat) ; RAM : quelques clients HTTP (~1 Mo) ; disque : une ligne par envoi | négligeable devant le budget (§ 7.1) |

Accusé de réception depuis Telegram : **fait** (réponse « oui » du 10/11), § 17.10.

Commandes : `notif-reglages` (secrets en clair chiffrés à l'enregistrement),
`notif` (secrets masqués), `notif-tester`, `notif-etat`, `mode`.

Modèle de menaces (partie 3) :

| Menace | Parade |
|---|---|
| Vol de la base | secrets chiffrés (clé des secrets à part) ; usage lié au champ (un secret ne peut pas être déplacé) |
| Fuite du jeton Telegram par un message d'erreur ou le journal | erreurs réseau réécrites sans l'URL (testé) ; jamais journalisé ni dans l'audit (testé) |
| SSRF par l'adresse ntfy, SMTP ou heartbeat | https obligatoire, adresses internes refusées après résolution DNS, redirections non suivies |
| Canal bloqué sans que personne ne le voie (vécu) | vérification sans message de chaque canal ; panne annoncée sur l'autre canal ; heartbeat externe |
| Faux « retour à la normale » qui clignote | 3 vérifications réussies de suite ; un message par changement d'état seulement |
| Tous les canaux en panne longtemps | file bornée (500) : la mémoire et le disque ne grossissent pas ; heartbeat externe toujours appelé |
| Contenu piégé dans un message (étiquettes venues des machines) | HTML échappé (Telegram) ; e-mail en texte brut, en-têtes sans retour à la ligne, sujet encodé |
| SMTP en clair ou TLS rétrogradé | STARTTLS obligatoire ou TLS direct, TLS 1.2 au moins, nom du serveur vérifié |
| Serveur arrêté ou bloqué | heartbeat suspendu → HetrixTools prévient de l'extérieur |

### 17.8 Partie 4 (Olvid) et partie 5 (comparaison avec vmalert)

**Olvid — ce que dit la documentation officielle** (lue le 10/11,
<https://doc.bot.olvid.io>, version 2.0.1) :

- daemon `olvid/bot-daemon:2.0.1`, gRPC sur 50051, données dans
  `/daemon/data` ; outil en ligne de commande `olvid/bot-python-runner:2.0.1`
  (`olvid-cli`) ; clé admin `OLVID_ADMIN_CLIENT_KEY_CLI` ; `identity new`
  crée le bot et affiche **une fois** la clé client ;
- envoi : `MessageSend(discussion_id, body)` ; liste : `DiscussionList` ;
- santé : `Ping` (sans authentification) ne dit **que** « le daemon répond » ;
  **aucun appel ne donne l'état de connexion aux serveurs Olvid** ;
- en revanche, notifications **`MessageUploaded`** (message sortant arrivé sur
  le serveur Olvid), `MessageDelivered`, `MessageRead` (non garanties pour les
  messages éphémères) ;
- licence du daemon : **non indiquée** dans la documentation (à vérifier sur
  l'image ou auprès d'Olvid) ; nom exact de la métadonnée gRPC de la clé
  client : à relever dans Olvid-Bot-Protobuf au moment d'écrire le module.

**Conception proposée** (complète § 10) : un envoi Olvid ne compte comme
réussi qu'à la réception de `MessageUploaded` dans les **2 min** ; sinon c'est
un échec (bascule). Vérification sans message : `Ping` chaque minute + état du
dernier envoi. Option (désactivée par défaut) : message de contrôle quotidien
vers une discussion technique, pour détecter une coupure même sans alerte.

**Test à faire par l'utilisateur** : `docs/migration/test-olvid.md` (installation sans
port publié, identité, contact, groupe, mesure RAM/CPU/disque avec
`-Xmx256m` puis `-Xmx128m`, coupure réseau simulée par `iptables` dans
`DOCKER-USER`). Le module n'est écrit qu'après ce test (§ 10, décidé).

**Comparaison avec vmalert** (partie 5, mode ombre) :

| Élément | Choix | Raison / coût |
|---|---|---|
| Source | `GET /api/v1/alerts` de vmalert (lecture seule), réseau Docker interne ; 10 s et 4 Mio au plus ; redirections non suivies ; désactivé par défaut (`vmalert-reglages`) | brief (« un écran compare ses alertes à celles de vmalert ») |
| Comparaison | par **règle et machine**, alertes `firing` seulement ; seulement les machines **approuvées dans mirador** (vmalert surveille tout le parc, mirador une partie pendant la période en parallèle) ; nom ramené à celui de vmalert (suffixe `-mirador` retiré, ou table de correspondances) ; Watchdog ignorée | comparaison juste dès la première machine |
| Résultat | `commune`, `manquante` (vmalert seul), `en_trop` (mirador seul) | brief (« présentes des deux côtés, manquantes, en trop ») |
| Historique | toutes les 5 min, chaque écart ouvre un **épisode** (début, fin) dans `ecarts_vmalert` ; un écart qui dure est une seule ligne | rapport sur la durée de la période en parallèle |
| Rapport | `comparer-vmalert` : maintenant + 7 derniers jours ; `-csv` : 30 jours pour un tableur ; l'écran viendra à l'étape 5 | brief (« rapport exportable ») |
| Coût | une requête HTTP toutes les 5 min, une transaction seulement quand un écart change | négligeable |

Modèle de menaces (parties 4 et 5) :

| Menace | Parade |
|---|---|
| Daemon Olvid exposé | aucun port publié ; réseau Docker interne ; clé admin dans un fichier `.env` en 0600, jamais dans le compose ni le dépôt |
| Vol de l'identité du bot | volume `data/` sur le VPS seulement, à sauvegarder chiffré comme le reste |
| Daemon qui tourne sans réseau Olvid (alertes perdues sans le savoir) | envoi réussi seulement avec `MessageUploaded` ; test de coupure fait avant d'écrire le module |
| Réponse de vmalert énorme ou piégée | 4 Mio, 10 s, JSON décodé dans des champs fixes ; seulement des noms et des étiquettes comparés, jamais exécutés |

### 17.9 Mesure sous charge avec les alertes (10/11)

Test de charge de l'étape 3 (`TestChargeServeur`, 50 agents × 600 séries,
logs, battements, 2 h 30 de rattrapage puis 12 min de mesure), **avec les 68
règles importées + 7 règles mirador**. Données : `docs/mesures/charge-50-agents-alertes-*.csv`.

| Mesure | Étape 3 (sans alertes) | Étape 4 (avec alertes) | Avec `GOGC=50` | Objectif |
|---|---|---|---|---|
| Requêtes / erreurs | 9 650 / 0 | 3 150 / 0 | 3 150 / 0 | — |
| CPU moyen | 0,55 % | **1,00 %** | 1,00 % | < 5 % ✅ |
| RAM propre (moyenne) | 122 Mo | **185 Mo** | 175 Mo | < 256 Mio ✅ (marge ~70 Mo) |
| RSS max | 157 Mo | **218 Mo** | 205 Mo | < 256 Mio ✅ (marge ~38 Mo) |
| Écritures | ~19 Ko/s | ~23 Ko/s | ~18 Ko/s | < 1 Mo/s ✅ |

Lecture : objectifs tenus, mais le moteur d'alertes ajoute **~60 Mo** de RAM
(10 seulement dus au ramasse-miettes, d'après l'essai `GOGC=50`). Le parc
réel (25 machines) est deux fois plus petit que le test. Pistes, par ordre de
coût : (1) `GOGC=50` dans le conteneur (−10 Mo, CPU inchangé) ; (2) profil
mémoire (`pprof`) pour trouver ce qui est gardé entre deux évaluations ;
(3) règles à fenêtre longue évaluées toutes les 5 min ; (4) limite de points
par évaluation abaissée.

**Profil mémoire (10/11, `TestProfilAlertes`)** : même charge dans un seul
processus, profil du tas après 5 min **avec** les 75 règles, puis 5 min
**sans** aucune règle.

| | Avec les règles | Sans règle |
|---|---|---|
| Tas utilisé | 180,1 Mo | 179,6 Mo |
| RAM propre (générateur compris) | 161,8 Mo | 162,4 Mo |
| Différence des profils | — | **−3,5 Mo** au total |

- **Le moteur d'alertes ne garde presque rien** entre deux évaluations.
- Premier poste du tas : **42,6 Mo dans les morceaux « hors ordre » de la
  TSDB** (`OOOChunk.Insert`, 55 Mo avec ce qui l'entoure). Cause très
  probable : le serveur écrit maintenant ses métriques internes **dès le
  démarrage**, à l'heure courante ; les 2 h 30 de rattrapage des agents
  arrivent ensuite « dans le passé » et passent par la voie hors ordre de la
  TSDB (jusqu'à 32 points non compressés par série en mémoire, × 30 000
  séries). À l'étape 3, le rattrapage commençait sur une base vide, donc en
  ordre.
- En production, ce cas arrive vraiment : après une coupure, la file
  d'attente des agents arrive alors que d'autres données récentes sont déjà
  écrites. La mémoire est rendue quand la TSDB compacte (toutes les 1 à 2 h).
- **Essai `OutOfOrderCapMax` 32 → 8** (mesuré le 10/11, même charge, deux
  passages) : tas 180 → 172 Mo (−8 Mo), **RAM propre inchangée** (162 Mo),
  écritures disque **+29 %** (181 → 233 Mo sur l'essai). Les points ne sont
  plus gardés en mémoire, mais la TSDB garde une référence par morceau écrit
  sur disque (30 Mo) : le gain disparaît. **[Décidé : on garde 32]** (valeur
  de la bibliothèque) ; le réglage `metriques.HorsOrdreMax` reste dans le code
  pour d'autres essais.

### 17.10 Réponses du 10/11 et suites

| Question | Réponse | Conséquence |
|---|---|---|
| PromQL à la place du langage maison | **oui** | § 17.1 décidé |
| Accusé de réception depuis Telegram | **oui** | fait (ci-dessous) |
| Nom du collecteur LAN | **`miradorcollector`** | dépendance par défaut `{via="collecteur"}` → `miradorcollector` |
| `GOGC=50` | **oui** | ajouté au `docker-compose.yml` du serveur |
| Olvid | test fait en partie (ci-dessous) | coupure à refaire (`docs/migration/test-olvid.md` § 5) |
| **Demande** : gérer l'invitation Olvid dans l'interface web | **[Décidé]** | étape 5 : page Olvid (lien d'invitation, QR code, invitations en attente, saisie des codes SAS, contacts, choix de la discussion ou du groupe) ; le module Olvid exposera ces actions (appels `Invitation*` et `Contact*` de l'API, clé client seulement) |

**Accusé de réception depuis Telegram**

| Élément | Choix | Raison / coût |
|---|---|---|
| Bouton | `"acquitter": true` : un bouton « ✔ Acquitter » par alerte active sous le message (8 au plus, un par ligne) ; pas de bouton sur un message de fin | réponse du 10/11 |
| Lecture | `getUpdates` toutes les **15 s** (sans attente), en sortie, **seulement les appuis sur boutons** (`allowed_updates: callback_query`) : le bot ne lit jamais les messages du groupe | aucun port ouvert ; 4 petites requêtes par minute |
| Contrôles | appui venu d'un autre groupe : ignoré ; liste `acquitteurs` (identifiants Telegram) : si remplie, les autres sont refusés et journalisés ; 20 acquittements par minute au plus ; identifiant numérique du groupe obligatoire | un bouton transféré ou un inconnu ne peut rien faire |
| Effet | même acquittement que la commande : arrête les rappels, gardé dans l'historique (`telegram:ID (@nom)`, « depuis Telegram ») et l'audit ; réponse affichée à la personne, bouton retiré | brief (« depuis la notification si le canal le permet ») |
| Seule action possible | acquitter une alerte en cours, par son numéro ; rien d'autre | aucun ordre ne passe par Telegram |

Point à savoir : `getUpdates` ne marche pas si un *webhook* est posé sur le
bot, ou si un autre programme lit les mises à jour du même bot. Alertmanager
ne fait qu'envoyer : pas de conflit.

**Olvid — résultats du 10/11** (VPS, `olvid/bot-daemon:2.0.1`)

| Mesure | `-Xmx256m` | `-Xmx128m` |
|---|---|---|
| RAM du conteneur (15 min au repos) | **~210 Mio** | **~170 Mio** |
| CPU | 0,11 à 0,26 % (pics à 1,6 %) | 0,10 à 0,34 % (pic 1,2 %) |

- Daemon : démarre en ~2 s, base interne SQLite, graine de sauvegarde créée
  dans `backups/` (à garder, comme `data/`).
- Identité, contact, envoi en tête-à-tête : **ok**. Groupes : création ok,
  ajout d'un contact en « membre en attente » ok ; envoi au groupe : à
  vérifier après acceptation.
- Coupure : le test n'a pas eu lieu (mauvaise identité dans le CLI). Mais
  les logs montrent que **le daemon voit lui-même la perte du serveur
  Olvid** en ~20 s (`Websocket … sent ping but didn't receive pong within
  20000ms`) et réessaie avec une attente croissante. Cet état n'est pas
  dans l'API documentée : mirador gardera la règle « envoi confirmé par
  `MessageUploaded` dans les 2 min, sinon échec ».
- Coût : ~170 Mio avec `-Xmx128m`, **compté à part** du budget du serveur
  (§ 10). VPS : 3,7 Gio, stack actuelle ~770 Mio + mirador ~200 Mio +
  Olvid ~170 Mio : la place existe. Choix proposé : `-Xmx128m` si le message
  de test est bien passé.

Modèle de menaces (accusé de réception Telegram) :

| Menace | Parade |
|---|---|
| Quelqu'un acquitte à ma place (membre du groupe, message transféré) | chat vérifié ; liste `acquitteurs` ; qui est noté dans l'historique et l'audit |
| Avalanche d'appuis | 20 par minute ; une seule action possible (acquitter) |
| Le bot lit des messages privés du groupe | seuls les appuis sur boutons sont demandés à Telegram |
| Faux appui avec un numéro d'alerte au hasard | l'alerte doit être en cours ; refus sinon (« déjà finie ou inconnue ») ; ne fait qu'arrêter des rappels |

**Olvid — second essai du 10/11** (installation neuve, une seule identité,
`-Xmx128m`)

| Contrôle | Résultat |
|---|---|
| Envoi en tête-à-tête avec `-Xmx128m` | ✅ reçu |
| Envoi dans un groupe (contact ajouté, invitation acceptée sur le téléphone) | ✅ reçu |
| Disque | `data/` 5,3 Mo, `backups/` 8 Ko |
| `message send` pendant la coupure | **répond « envoyé » tout de suite** (id O3) : le daemon accepte le message, il ne dit pas qu'il est parti |
| Détection de la coupure par le daemon | 33 s (websocket sans réponse), puis réessais avec attente croissante (0,9 s → 56 s) ; message gardé et réessayé |
| Retour du réseau | websocket reconnecté **1 s** après, « retrying all scheduled network jobs » |
| Message envoyé pendant la coupure | **reçu à 11:46**, juste après le retour : rien n'est perdu |

Conséquences pour le module (à écrire) :

- **Olvid retenu** comme canal (test concluant), `-Xmx128m` (~170 Mio,
  compté à part du serveur).
- Un `MessageSend` réussi **ne prouve rien** : l'envoi ne compte comme réussi
  qu'avec la notification `MessageUploaded` ; sans elle au bout de **2 min**,
  c'est un échec et la bascule s'applique (§ 17.8, confirmé par l'essai).
- Le message gardé par le daemon arrivera **en retard** au retour du réseau
  (doublon possible avec le secours) : question posée à l'utilisateur.
- **Licence** : la description protobuf officielle (`olvid-io/Olvid-Bot-Protobuf`)
  est sous **AGPL-3.0**. Le client Go généré en dériverait. L'AGPL-3.0 est
  compatible avec la GPL-3.0 (article 13 de la GPL-3.0), mais la partie
  Olvid du serveur serait alors sous AGPL : obligation de fournir le code
  source à qui utilise le serveur par le réseau. Question posée à
  l'utilisateur avant d'écrire le module (`CLAUDE.md` : dépendances
  compatibles GPL-3.0 seulement).

### 17.11 Partie 4 : module Olvid (réponses du 10/11)

Réponses : licence AGPL du protobuf **acceptée** ; si l'alerte est partie
par le secours, le message Olvid doit être **annulé** (pas de doublon en
retard).

| Élément | Choix | Raison / coût |
|---|---|---|
| Client | généré depuis `olvid-io/Olvid-Bot-Protobuf` **v2.0.1** (même version que le daemon) avec buf + protoc-gen-go + protoc-gen-go-grpc ; dans `internal/server/notif/olvid/pb/`, **sous AGPL-3.0** (en-tête, licence, `LISEZMOI.md`) ; régénération : `make olvid-pb` | § 10 (client Go généré) ; réponse 1 |
| Dépendances | `google.golang.org/grpc` et `protobuf`, déjà compilés avec la TSDB, maintenant utilisés directement | aucun module nouveau |
| Coût | binaire **27,1 → 29,7 Mo** (+2,6 Mo de code généré) ; RAM : une connexion gRPC (~quelques centaines de Ko) | — |
| Connexion | réseau Docker `obs` (adresse fixe du daemon), sans TLS, aucun port publié ; en-tête `daemon-client-key` (relevé dans le client Python officiel) ; **délai de 15 s sur chaque appel** et **keepalive HTTP/2** (30 s), repris de gladys-olvid | un daemon disparu ne bloque rien |
| Envoi | abonnement `MessageUploaded` (messages sortants de la discussion) **avant** l'envoi, `MessageSend` (texte brut, sans aperçu de lien), attente de la confirmation (**30 s** par défaut, 5 s à 5 min) | essai du 10/11 : `MessageSend` répond « envoyé » même coupé |
| Sans confirmation | **`MessageDelete`** (dans le daemon seulement) puis échec → bascule sur le secours ; si l'annulation échoue, l'erreur le dit (« doublon possible ») | réponse 2 ; à confirmer par l'essai `docs/olvid.md` § 4 |
| Vérification | chaque minute : `Ping` + `AuthenticationTest` (clé acceptée), sans message ; ne peut pas voir la perte des serveurs Olvid (aucun appel) : c'est la confirmation des envois qui la détecte | brief (« un échec d'envoi compte comme une panne ») |
| Secret | clé client chiffrée en base (usage `notif.olvid.cle`), masquée, hors audit | brief |
| Tests | faux daemon gRPC (mêmes services générés) : envoi confirmé ; coupure (accepté, jamais confirmé) → échec en 1 s et message annulé ; mauvaise clé refusée sans être montrée ; daemon arrêté | brief (simulation de panne) |
| Gestion de l'invitation | dans l'interface web (étape 5, § 17.10) | demande de l'utilisateur |

Installation à côté de mirador : `docs/olvid.md` (compose sur le réseau
`obs`, réglages du canal, essai de l'annulation).

Modèle de menaces (module Olvid) :

| Menace | Parade |
|---|---|
| Daemon joignable depuis l'extérieur | aucun port publié ; seul le réseau Docker interne |
| Vol de la clé client | chiffrée en base ; jamais affichée, ni dans l'audit ni dans les erreurs (testé) ; elle ne donne accès qu'à l'identité du bot |
| Daemon qui accepte mais ne livre pas (réseau Olvid coupé) | confirmation obligatoire ; sinon annulation et secours |
| Doublon en retard | annulation dans le daemon ; à confirmer par l'essai |
| Code généré modifié à la main | régénéré par script depuis l'étiquette officielle ; en-tête « DO NOT EDIT » |
| Code généré signalé par gosec (`unsafe` de protobuf) | exclu de gosec (`-exclude-generated`) ; notre code reste analysé |


---

## 18. Étape 5 — interface web (10/11)

| Partie | Contenu |
|---|---|
| 1 | Socle sécurité : comptes, 2FA, sessions, CSRF, verrouillage, CrowdSec, rôles, premier admin, liste d'adresses à confirmer |
| 2 | Vue d'ensemble, machines, enrôlement, mises à jour des agents, tableaux de bord (moteur + 6 tableaux convertis), courbes |
| 3 | Alertes, sourdine (silences, maintenances, inhibitions, dépendances), envois, comparaison vmalert, règles (formulaire, modèles, test 24 h, YAML) |
| 4 | Logs (recherche bornée), flux entrants bloqués |
| 5 | Réglages : notifications, conservation des données, sauvegardes, agents, interface, audit, export / import YAML |
| 6 | Mesures, documentation (`docs/interface-web.md`), CrowdSec (`deploy/crowdsec/`) |

Code : `internal/server/console/` (Go + `html/template`), fichiers
statiques et gabarits embarqués. Tests : `internal/server/console/*_test.go`
et `internal/server/console_e2e_test.go` (vrai serveur, données, connexion
2FA, chaque page, chaque formulaire important).

### 18.1 Choix techniques et coût

| Élément | Choix | Raison / coût mesuré |
|---|---|---|
| Rendu | `html/template` côté serveur (échappement automatique), ~200 lignes de JavaScript sans framework (`mirador.js`, `graphes.js`) | § 8 ; rien à compiler côté navigateur, maintenable seul |
| Graphiques | **uPlot 1.6.32** (MIT, 51 Ko, ~22 Ko compressé), embarqué ; données en JSON alignées (un tableau de temps + une valeur par série), **compressées gzip** | § 8 ; canvas : léger sur téléphone ; aucun `eval` ni `innerHTML` de style (compatible CSP stricte, vérifié : 0 erreur dans la console du navigateur) |
| Statiques | embarqués (`embed`), compressés **une fois au démarrage**, adresse avec empreinte (`?v=`) → gardés un an par le navigateur | 1 requête par fichier et par version |
| Rafraîchissement | fragments rechargés toutes les 60 s, **en pause quand l'onglet est caché** ; courbes idem | brief (« pas de rafraîchissement agressif ») |
| Requêtes des pages | **PromQL restreint** (même liste blanche que les règles) via `alertes.Lecteur` : 2 requêtes à la fois, 500 000 points, 10 s, 2 000 séries, 1 500 pas ; base brute ou agrégée selon la période ; **cache de 20 s** (400 entrées) | remplace les « requêtes nommées en Go » du § 4.8 : les 134 panneaux Grafana gardent leur requête telle quelle |
| Tableaux de bord | **données JSON versionnées** (`console/tableaux/*.json`), converties une fois depuis `reference/grafana/` par `grafana.go` (`CONVERTIR_GRAFANA=1 go test …`) : 6 tableaux, 134 panneaux ; LogsQL et carte non repris (listés dans chaque tableau) | ajouter un tableau = un fichier ; chaque expression est vérifiée par un test |
| Sessions | **en mémoire** (empreinte SHA-256 de l'identifiant, 1 000 au plus) ; compte relu en base toutes les 10 s au plus | aucune écriture disque par requête ; un redémarrage ferme les sessions (acceptable, plus sûr) |
| Mots de passe | **Argon2id** 19 Mio / 2 passes / 1 fil (minimum OWASP), **2 calculs à la fois au plus** | ~35 ms par connexion ; 38 Mio au pire même sous une avalanche de tentatives |
| 2FA | **TOTP** (RFC 6238, écrit ici, ~60 lignes), anti-rejeu (dernier pas gardé, mise à jour conditionnelle) ; QR code dessiné par le serveur (`rsc.io/qr`, BSD-3) | WebAuthn non fait (bibliothèque lourde + JS) : le brief accepte « TOTP ou WebAuthn » |
| Recherche de logs | 2 recherches à la fois au plus, limites du moteur (31 j, 10 000 lignes, 10 s) ; lignes répétées repliées ; palmarès calculé sur les lignes trouvées seulement | protection CPU |
| Envoi d'une version d'agent | formulaire ≤ 30 Mio gardé **en mémoire** (pas de fichier temporaire : l'image n'a pas de `/tmp`) ; limite de corps à 31 Mio pour cette seule adresse, 1 Mio ailleurs | pic de ~30 Mo pendant une publication (rare) |
| Binaire | 29,7 → **30,8 Mo** (+1,0 Mo : gabarits, uPlot, tableaux, QR) | — |

### 18.2 Sécurité de l'interface

- Aucun compte par défaut : jeton à usage unique dans le journal ; annulé
  dès qu'un compte existe.
- Mot de passe (12 à 128 caractères) puis **code 2FA obligatoire** ; 2FA créée
  à la première connexion ; nouvelle 2FA appliquée seulement après un code
  juste de la nouvelle (on ne s'enferme pas dehors).
- Cookie `__Host-mirador` : `Secure`, `HttpOnly`, `SameSite=Strict`, sans
  date (fermé avec le navigateur) ; **nouvel identifiant** après le mot de
  passe et après la 2FA ; inactivité 30 min, durée max 12 h (réglables).
- **CSRF** : jeton par session (champ caché ou en-tête `X-CSRF`) + contrôle
  d'origine (`Sec-Fetch-Site`, à défaut `Origin` = `Host`).
- Verrouillage : 5 échecs / 15 min par adresse (réglable), 15 par compte ;
  même message et même durée de calcul pour un compte inconnu ; chaque échec
  dans le journal sous une forme fixe (**CrowdSec** : `deploy/crowdsec/`).
- Rôles admin / lecture ; **code 2FA redemandé** pour les actions sensibles
  (liste : `docs/interface-web.md` § 3) ; dernier admin impossible à
  supprimer, rétrograder ou désactiver.
- **Liste d'adresses** et **changement de son propre rôle** : appliqués puis
  annulés automatiquement sans confirmation sous 2 min ; une liste qui exclut
  l'adresse actuelle est refusée.
- Secrets (Telegram, Olvid, ntfy, SMTP, heartbeat, SFTP, S3) : champs en
  écriture seule (vide = garder), chiffrés, jamais réaffichés ni dans
  l'audit (testé).
- En-têtes de l'étape 3 (CSP sans `unsafe-inline`, aucun style en ligne dans
  les gabarits, `frame-ancestors 'none'`, `nosniff`…) ; HSTS par nginx.
- Logs et étiquettes = contenu non fiable : toujours du texte échappé (testé
  avec `<script>`) ; export CSV protégé contre l'injection de formules.
- Requêtes SQL paramétrées ; filtres des tableaux limités à des caractères
  sûrs et transformés en **égalité exacte** (jamais d'expression régulière
  fournie par l'utilisateur dans une requête de tableau).
- Secours sans interface : `utilisateur-secours`, `console-ips-vider`.

### 18.3 Modèle de menaces (étape 5)

| Menace | Parade |
|---|---|
| Vol du mot de passe | 2FA obligatoire ; verrouillage ; CrowdSec ; liste d'adresses |
| Force brute en masse | 2 calculs Argon2id à la fois ; tables de verrouillage bornées (10 000) ; nginx + CrowdSec en amont |
| Vol du cookie | `HttpOnly`, `Secure`, `__Host-` ; sessions courtes ; fermeture à distance (page Sécurité) ; changement de mot de passe = toutes les sessions fermées |
| Fixation de session | nouvel identifiant à chaque étape de connexion |
| CSRF | `SameSite=Strict` + jeton + origine |
| XSS par des logs ou des étiquettes | échappement de `html/template`, CSP sans script en ligne |
| Rejeu d'un code 2FA | dernier pas accepté gardé ; mise à jour conditionnelle (une seule requête gagne) |
| S'enfermer dehors | liste d'adresses / rôle à confirmer sous 2 min ; dernier admin protégé ; commandes de secours |
| Admin dont la session est volée | code 2FA pour chaque action sensible |
| Page lourde qui sature le serveur | limites du lecteur PromQL et des recherches ; cache ; 1 Mio par requête |
| Fichier importé piégé (YAML) | 4 Mio, champs inconnus refusés, chaque partie passe par sa fonction habituelle (mêmes contrôles) |
| Énumération des adresses | toute adresse inconnue renvoie vers la connexion (pas de 404 sans session) |

### 18.4 Mesures (`MESURE_INTERFACE=1 go test -run TestMesureInterface ./internal/server`)

50 machines (~35 séries chacune, 6 h de données à 30 s), 20 passages sur
11 pages, machine de développement (4 cœurs).

| Page | Médiane | Max | Taille |
|---|---|---|---|
| Vue d'ensemble | 3 ms | 4 ms | 21 Ko |
| Tableau « Serveurs Linux » (6 h ou 7 j) | 3 ms | 7 ms | 32 Ko |
| Machine, alertes, règles, logs | 1 à 2 ms | 2 ms | 2 à 10 Ko |
| Courbe CPU, 50 séries (JSON) | 22 ms | 34 ms | 267 Ko avant gzip (~5 fois moins compressé) |
| Connexion (Argon2id) | 35 ms | — | — |

- CPU : ~7 ms par requête en moyenne (les courbes coûtent le plus). Un
  tableau ouvert, rafraîchi chaque minute : **~0,3 % d'un cœur**.
- Mémoire : tas Go +20 Mo environ pendant l'essai en rafale, rendu ensuite ;
  au repos l'interface ne garde que les sessions et le cache (≤ 400 résultats).
- Pas encore mesuré sous la charge complète (50 agents + règles +
  interface) : à faire avec le test de charge de l'étape 3 (§ 18.7).

### 18.5 Écarts avec le brief et restes à faire

| Point | État |
|---|---|
| Page Olvid (invitations, QR, codes SAS, contacts) — décidé le 10/11 | **fait** (réponse du 10/11 : « maintenant »), § 18.9 |
| Vues personnalisables (blocs réordonnables, ordinateur / téléphone) | **pas fait** ; le format JSON des tableaux le permettra (tableaux en base) |
| GéoIP des flux bloqués | **fait, automatique** (réponse du 10/11), § 18.8 : pays par adresse et palmarès des pays ; la **carte** du monde elle-même reste à faire (fond SVG embarqué) |
| Destinataire par règle | **non voulu** (réponse du 10/11) : un seul canal à la fois, § 18.10 |
| WebAuthn | non : TOTP seul (§ 18.1) |
| Collecteurs | étape 6 |
| Tableau « Logs » de Grafana (13 panneaux LogsQL) | remplacé par la page Logs (recherche, palmarès) ; courbes de volume par machine non faites |
| Rétention par groupe, machine ou type de log | voir § 18.6 |

### 18.6 Conservation des données

- Durées (brut, agrégé, logs) et plafonds de taille réglables, appliqués **à
  chaud** aux moteurs (suppression de blocs / fichiers entiers) ; défauts
  7 j / 30 j / 30 j et **5 + 1 + 4 Gio = 10 Gio** (réponse du 10/11).
- Page : place occupée, séries actives, plus ancienne donnée, volume de logs
  par jour, disque libre ; **estimation** avant validation (d'après le volume
  mesuré).
- Réduction : case de confirmation + code 2FA, puis **appliquée après 5 min,
  annulable** ; audit de chaque étape ; règle `ServeurDisqueSeRemplitVite`
  (`predict_linear` sur 6 h, plein dans moins de 3 jours).
- **Limite signalée (brief)** : la TSDB et le stockage des logs n'ont qu'une
  rétention par base. Une durée **par groupe, par machine ou par type de log**
  demanderait une base par catégorie (plus de RAM, plus de fichiers ouverts).
  Proposition si besoin : deux bases de logs (« docker » à 7 j, le reste à
  30 j), Docker faisant 61 % des lignes.

### 18.7 À faire avant la validation

- ~~Test de charge complet avec un navigateur qui regarde un tableau (RAM < 256 Mio ?).~~
  **Fait le 11/11** (`MESURE_COMPLETE=1 DUREE=6m go test ./internal/server -run TestMesureComplete`) :
  50 agents (~640 séries chacun / 30 s, 6 h d'historique) + logs du parc, et
  en même temps un navigateur (vue d'ensemble rafraîchie, tableau Linux et
  ses 18 courbes, périodes 6 h et 7 j, éditeur de panneau avec la liste des
  métriques, vérification d'une requête à chaque tour) ; GOMEMLIMIT 200 Mio,
  GOGC 50 comme en production. **Pic 211 Mio** (VmHWM du processus, qui
  contient aussi le générateur de charge et le navigateur), RSS courant
  164 à 197 Mio, tas Go max 139 Mio ; CPU 2,3 % d'un cœur en moyenne sur
  6 min (805 requêtes de l'interface). Objectif < 256 Mio : **tenu**, marge
  ~45 Mio.
- Essai sur le VPS derrière nginx (`docs/interface-web.md`).

### 18.8 GéoIP automatique **[Décidé, réponse du 10/11 : « automatique »]**

| Élément | Choix | Raison / coût mesuré |
|---|---|---|
| Base | DB-IP « country lite » (CC BY 4.0, mention « IP Geolocation by DB-IP » sur les pages) | gratuite, sans compte ; mise à jour mensuelle par DB-IP |
| Téléchargement | **par le serveur, automatique** : chaque mois, adresse **figée dans le code** (`download.db-ip.com`), premier essai 5 min après le démarrage puis toutes les 6 h tant que la base du mois manque ; mois précédent si celle du mois n'est pas encore publiée ; 64 Mio au plus ; **vérifiée avant de remplacer** l'ancienne ; désactivable (Réglages › Interface) | brief ; aucun réglage d'adresse (pas de SSRF possible) ; 4,6 Mo par mois sur le réseau |
| Disque | fichier compressé gardé tel quel (4,6 Mo) dans le dossier des données | — |
| Mémoire | **chargée seulement à l'usage** (page « Flux bloqués »), libérée après 10 min sans usage ; on garde le début de chaque plage (IPv4 : 4 octets, IPv6 : 64 premiers bits) | mesuré sur la vraie base (11/2026) : 363 000 plages IPv4, 369 000 IPv6, **6,3 Mo**, chargée en **0,3 s** ; 0 octet le reste du temps |
| Réseau du conteneur | le serveur doit pouvoir joindre `download.db-ip.com` en HTTPS (sortie) | comme Telegram aujourd'hui |

### 18.9 Page Olvid **[Décidé, réponse du 10/11 : « maintenant »]**

- Réglages › Olvid : **lien d'invitation du bot et son QR code** (à scanner
  dans l'application), invitation d'une personne par **son** lien (seuls les
  liens `https://invitation.olvid.io/#…` sont acceptés), invitations en
  cours avec leur état, **acceptation**, **code à 4 chiffres** à donner et à
  saisir, refus / suppression, contacts, **choix de la discussion** qui
  reçoit les alertes (code 2FA).
- Appels gRPC avec la **clé client** du bot seulement (jamais la clé admin),
  15 s par appel ; logique reprise de gladys-olvid, réécrite en Go.
- Acceptation automatique des invitations : **toujours désactivée**.
- Testé avec un faux daemon gRPC (états, codes, lien étranger refusé,
  mauvaise clé refusée sans être montrée). Essai réel à faire sur le VPS.
- Menace ajoutée : un lien piégé collé dans le formulaire → seul le domaine
  d'invitation d'Olvid est accepté, et l'action est notée dans l'audit.

### 18.10 Un seul canal à la fois **[Décidé, réponse du 10/11]**

- Toutes les alertes, quelle que soit leur gravité, partent sur **le canal
  principal** choisi dans l'interface. Si le principal est en panne
  (3 échecs de suite), elles partent sur **le secours**, avec le message
  « canal principal en panne » ; retour sur le principal après 3
  vérifications réussies (déjà en place depuis l'étape 4, testé de bout en
  bout). Inversion principal / secours en un clic.
- Remplace le routage « critique sur tous les canaux » prévu au brief :
  l'option est retirée de l'interface et de l'import (liste `tous` toujours
  vide) ; le code de l'étape 4 la garde, inutilisée.
- La gravité ne règle plus que les délais (attente, écart, rappels) et le son.
- Pas de destinataire par règle.

### 18.11 Design de l'interface **[Décidé, réponses du 10/11]**

- Pistes dessinées et comparées sur une page de maquettes (12 pistes) ;
  choix : **B2** (clair, aéré, cartes blanches, bleu `#2F5BEA`, titres en
  Space Grotesk, texte en Inter), avec les **cartes de chiffres de la piste
  B** (pastille d'icône colorée, gros chiffre, ligne de détail colorée).
- **Menu à gauche**, repliable (icônes seules ; le choix est retenu dans le
  navigateur), ou **en haut** : réglage « Position du menu » (Réglages ›
  Interface), avec « menu replié par défaut ». Sur téléphone : toujours en
  haut, déroulant.
- **Thèmes clair et sombre** (automatique selon l'appareil, ou forcé).
- Vue d'ensemble : 4 chiffres clés (machines, alertes, notifications,
  stockage), alertes en cours, **tableau des machines** (état, petite
  courbe CPU sur 6 h, CPU, mémoire, disque, dernière donnée), sauvegarde,
  canaux. Une seule requête PromQL pour toutes les petites courbes,
  gardée 60 s.
- Polices **embarquées** (123 Ko, licence OFL), icônes SVG dessinées dans la
  page : aucune ressource externe, CSP inchangée ; fichiers statiques avec
  ETag (304 si déjà reçus).
- Coût : binaire +0,2 Mo ; aucune requête en plus côté serveur hors la
  courbe des machines (une requête par minute au plus).

Défaut trouvé pendant ce travail et corrigé : deux écritures (« Réglages ›
Interface » et création d'un compte dont le nom est pris) relisaient la
base pendant leur propre transaction ; la base n'ayant qu'une connexion,
**toute l'interface se figeait**. Corrigé, test `TestPasDeBlocageBase`
ajouté, et toutes les transactions de l'interface relues.

### 18.12 Retours du 10/11 sur l'affichage **[Décidé]**

- **Majuscules** : première lettre en majuscule pour les libellés, cases,
  listes, pastilles et messages (fonction `majusculeDebut`, accents compris).
  Les noms de produits gardent leur graphie (ntfy, vmalert, starttls).
- **Tailles** : virgule décimale (« 20,5 Go ») ; formulaire « Conservation »
  en tableau aligné (durée, plafond, limites).
- **Adresse d'ingestion** (Réglages › Interface › Adresse du serveur) :
  `https://hôte[:port]`, sans chemin. La page Machines montre la commande
  d'installation complète ; après « Créer un jeton », la commande contient le
  jeton. Le jeton n'est affiché que dans cette réponse (ni session, ni base
  en clair) ; recharger ne recrée rien (code 2FA à usage unique).
- **Olvid** : l'onglet et la page n'apparaissent que si le canal Olvid est
  **activé** (case « Actif »). Le numéro de discussion n'est exigé que si
  Olvid est le canal principal ou de secours : on active Olvid (adresse +
  clé), puis on choisit la discussion dans la page Olvid. Sans discussion,
  l'envoi échoue avec un message clair.
- **Heartbeat** : plus seulement HetrixTools. Choix du service
  (HetrixTools, Healthchecks.io, Uptime Kuma, Better Stack, UptimeRobot,
  Cronitor, autre) : tous reçoivent un simple GET, le choix sert à
  l'affichage et aux exemples d'adresse. Bouton « Tester le heartbeat ».
  Service sur le réseau local : même case « adresse privée » que ntfy / SMTP
  (protection SSRF sinon).
- Coût : une lecture SQLite de plus par page (réglages des notifications,
  quelques centaines d'octets) ; rien d'autre.

### 18.13 Installer Olvid depuis l'interface **[Décidé, réponse du 10/11 : « oui »]**

- Demande : déployer le conteneur Olvid depuis l'interface, comme les
  intégrations de Gladys. **Écarté** : piloter Docker depuis mirador (socket
  Docker = droits root sur le VPS ; un proxy filtré ne suffit pas, créer un
  conteneur suffit à devenir root). SPEC § 10 inchangé.
- **Retenu** : le daemon est un service du compose de mirador, lancé
  seulement avec le profil `olvid` (`docker compose --profile olvid up -d`),
  nommé `mirador-olvid` (joint par son nom sur le réseau `obs`, aucun port
  publié). Puis un **assistant** (Réglages › Olvid › installer, admin + 2FA) :
  1. « Vérifier que le daemon répond » (Ping, sans clé) ;
  2. avec la clé **admin** du daemon, donnée une fois : identité du bot
     reprise (même nom) ou créée, puis **clé client** dédiée
     (`mirador-server`) ; canal Olvid enregistré et activé ;
  3. renvoi vers la page Olvid (invitations, codes, discussion).
- Menaces : la clé admin ne passe que dans cette requête (HTTPS, admin, 2FA),
  n'est ni gardée, ni journalisée, ni écrite dans l'audit ; seule la clé
  client est gardée, chiffrée. Adresse du daemon libre (admin seulement) :
  réseau interne attendu.
- Coût : aucun pour mirador hors de l'assistant ; daemon ~170 Mio quand le
  profil est lancé (SPEC § 17.10).

### 18.14 Tableaux modifiables **[Décidé, réponses du 10/11]**

Réponses : glisser-déposer (« un peu de javascript »), **admins
seulement**, **avant** la validation de l'étape 5 ; les 6 tableaux fournis
modifiables **et** supprimables.

- Stockage : table `tableaux` (migration 0008) : une ligne par tableau en
  service. Les 6 tableaux fournis sont **proposés** (catalogue : aperçu avec
  ses données, « Installer »), pas installés d'office (demande du 10/11).
  Installé tel quel = ligne au contenu vide (il suit les versions de
  mirador) ; modifié = son JSON ; « Rétablir l'original » revide le contenu ;
  supprimer efface la ligne (un tableau fourni retourne au catalogue). La
  fiche d'une machine garde ses graphiques (tableau Linux du catalogue).
- En mémoire : l'ensemble en service est recalculé après chaque changement
  (pointeur atomique, jamais modifié sur place). Quelques dizaines de Kio.
- Éditeur sans JSON : rangées (ajout, titre, repliée, suppression), panneaux
  (formulaire complet, aperçu calculé sans enregistrer, dupliquer,
  supprimer), largeur en douzièmes (auto, ¼, ⅓, ½, ⅔, ¾, pleine), ordre par
  glisser-déposer (HTML5, ~70 lignes de JS, envoi par formulaire ordinaire),
  propriétés et filtres. Import Grafana (convertisseur existant) ou JSON
  mirador, export JSON.
- Menaces : admins seulement, CSRF comme partout ; suppression = code 2FA ;
  chaque tableau est revérifié en entier (PromQL restreint, 80 panneaux,
  12 requêtes, 512 Kio) ; empreinte du contenu contre l'écrasement par un
  onglet ancien ; ordre reçu vérifié (chaque rangée et chaque panneau une
  seule fois) ; audit de chaque changement (4 Kio du JSON avant / après).
  Les valeurs de filtres restent limitées (pas de PromQL injecté).
- Coût : aucun hors de l'édition ; une requête SQL par changement ;
  l'aperçu d'un panneau = les mêmes requêtes que son affichage.
- Pas fait : édition au doigt sur téléphone (le glisser-déposer HTML5 n'y
  est pas fiable) ; les tableaux ne sont pas dans l'export YAML de la
  configuration (ils ont leur export JSON ; la sauvegarde de la base les
  contient).

### 18.15 Site et type choisis dans l'interface **[Décidé, réponse du 10/11]**

- Demande : enlever `--site` et `--env` du script, et choisir le site et le
  type à l'ajout de la machine ou après.
- Le jeton d'enrôlement porte le site, le type (étiquette `env`) et le groupe
  (migration 0009) ; la machine créée à sa demande les reçoit ; ils se
  corrigent à l'approbation ou dans la fiche de la machine.
- **Le serveur les impose** aux métriques et aux logs d'un agent, comme il
  impose déjà le nom (`instance` / `host`) : un changement dans l'interface
  vaut tout de suite, sans toucher à la machine. Fiche vide = étiquettes de
  l'agent gardées (machines déjà installées). Jamais pour un collecteur (ses
  séries décrivent d'autres appareils).
- Agent : `MIRADOR_SITE` / `MIRADOR_ENV` facultatifs avec mirador-server
  (`MIRADOR_SERVEUR`), toujours obligatoires sans lui ; script :
  `--site` / `--env` facultatifs avec `--jeton` / `--mirador`, repris de
  l'installation précédente s'ils ne sont pas redonnés.
- **Listes** (demande du 10/11) : sites et types se créent dans Réglages ›
  Sites et types (réglage `machines.listes`) ; les formulaires (jeton,
  approbation, fiche) proposent des listes déroulantes et le serveur refuse
  une valeur hors liste (la valeur actuelle d'une machine reste permise).
  Premier passage : listes tirées des machines existantes (+ types vm, vps,
  physique, nas, conteneur). Une valeur utilisée ne peut pas être supprimée.
  La ligne de commande `jeton -site -env` reste libre (secours).
- Coût : deux colonnes de plus lues avec le token (déjà en cache).
- Comme pour un renommage, changer le site ou le type crée de nouvelles
  séries ; l'historique garde les anciennes valeurs.

### 18.16 Conservation du journal d'audit et de l'historique **[Décidé, demande du 10/11]**

- Avant : audit jamais purgé, alertes résolues et envois gardés 180 j (fixé
  dans le code).
- Maintenant, dans « Conservation des données » : **journal d'audit**
  (défaut 365 j, de 90 j à 10 ans) et **alertes résolues et envois** (défaut
  180 j, de 30 à 730 j). Purge une fois par jour (ligne par ligne, SQLite) ;
  une purge de l'audit écrit elle-même une ligne d'audit.
- Menace : un admin malveillant qui voudrait effacer ses traces. Garde-fous :
  90 j minimum, et une baisse est une **réduction** comme les autres
  (confirmation, code 2FA, appliquée après 5 min, annulable, auditée).
- Page : nombre de lignes d'audit, taille approchée, plus ancienne ligne ;
  nombre d'alertes résolues et d'envois gardés.

### 18.17 Retours sur la v0.2.3 **[Décidé, 11/11]**

- Page Tableaux : « Logs » et « Flux entrants bloqués » ne sont plus
  installés d'office ; proposés comme raccourcis (Aperçu, Installer,
  Retirer ; réglage `tableaux.pages`). Les pages restent dans le menu Logs.
- Icône et couleur **du tableau** (à côté du titre, dans la liste et sur la
  page), choisies dans ses propriétés ; une par défaut pour les 6 tableaux
  fournis. 48 icônes (26 de plus), dessinées ici (aucune ressource externe).
- Affichage : un tableau suivi d'un formulaire dans une carte ne le chevauche
  plus ; champs de durée de « Conservation » assez larges ; lien
  « Supprimer » en rouge.

### 18.18 Aide aux requêtes PromQL des tableaux **[Décidé, réponse du 11/11 : 1 + 2 + 4 + 5]**

- **Requêtes toutes faites** (≈ 40, `modeles_requetes.go`) : système, disques,
  **températures** (capteurs hwmon, zones thermiques, disques SMART, NAS
  Synology, UniFi), réseau, services, Docker, sécurité (pare-feu, SSH,
  erreurs disque, certificats), agents. « Insérer » remplit la première
  ligne vide (ou tout le panneau : titre, type, unité, couleurs, icône) ;
  les filtres du tableau sont ajoutés tout seuls. Chaque modèle est vérifié
  par un test (avec et sans filtres).
- **Assistant en 4 choix** : métrique réellement reçue (liste du stockage,
  cache 5 min, description en français quand elle est connue), calcul
  (valeur, débit, augmentation, moyenne 5 min), combinaison + regroupement
  (étiquettes de la métrique), filtre en plus. La requête est construite
  **côté serveur** à partir de valeurs contrôlées (noms et valeurs simples :
  rien ne peut sortir de la chaîne PromQL), puis reste modifiable.
- **Vérification en direct** (700 ms après la frappe) : erreur en français,
  nombre de séries, une valeur d'exemple, **phrase qui explique la requête**,
  **étiquettes cliquables** pour la légende, **unité proposée** (Appliquer).
- Menaces : admins seulement, CSRF (en-tête X-CSRF), même lecteur restreint
  que les tableaux (2 requêtes à la fois, 500 000 points, 10 s) ; réponses
  insérées comme texte (jamais HTML). Coût : une requête par vérification
  (cache 20 s) ; liste des métriques une fois par 5 min.
- Pas fait (choix du 11/11) : autocomplétion pendant la frappe.

### 18.19 Installation de l'agent par téléchargement HTTPS **[Décidé, demande du 11/11]**

- Plus de copie manuelle du script ni du binaire : la machine les télécharge
  auprès de mirador-server (**vhost d'ingestion**, adresse réglée dans
  Réglages › Interface ; chemins `/api/agent/v1/install` et
  `/api/agent/v1/install/binary?arch=amd64|arm64`). Le **script est public**
  (il est dans le dépôt ; demande du 11/11 : pas d'en-tête à taper) ; le
  **binaire exige le jeton d'enrôlement**, que le script envoie dans l'en-tête
  `Authorization` (jamais dans l'adresse, donc ni dans les journaux nginx ni
  dans l'historique).
- Commande affichée par l'interface (Machines › Ajouter une machine), jeton
  compris : `curl https://INGESTION/api/agent/v1/install -o mirador-agent-install.sh` puis
  `bash mirador-agent-install.sh --serveur … --jeton …`. Le script détecte
  l'architecture, télécharge le binaire (curl ou wget, HTTPS seulement) et
  vérifie son empreinte SHA-256 (en-tête `X-Mirador-SHA256`).
- Binaire servi : la **version globale publiée** (signée, vérifiée à la
  publication) si elle existe pour l'architecture, sinon celui **embarqué
  dans l'image** du serveur (construit par la CI avec le serveur, même
  version ; amd64 et arm64, +~16 Mo d'image, rien en mémoire).
- Menaces : jeton exigé (valable, non expiré, token pas encore remis) ;
  essais faux comptés par adresse (même limite que l'enrôlement) ; nginx ne
  laisse passer que les adresses autorisées ; architecture vérifiée (pas de
  chemin fourni par le client). La confiance repose sur HTTPS vers son
  propre serveur, comme pour l'enrôlement ; les mises à jour suivantes
  restent signées (ed25519).
- `--binaire FICHIER` reste possible (machine sans accès au serveur).

### 18.20 Carte des flux bloqués et volume des logs **[Décidé, demande du 11/11]**

- **Carte du monde** (page Flux entrants bloqués) : fond Natural Earth
  1:110m (domaine public, 174 pays, noms français), converti une fois en
  contours SVG (`scripts/generer-carte.py` → `carte_monde.go`, 118 Ko de
  source, ~35 Ko compressé dans la page). Dessinée **côté serveur** : chaque
  pays a une classe de couleur (6 niveaux, échelle logarithmique) et une
  infobulle (nom, nombre de flux). Aucun script ni ressource externe ; CSP
  inchangée. Visible quand la GéoIP est chargée. Le palmarès des pays
  affiche aussi le nom en français.
- **Volume des logs par machine** : le serveur compte les lignes reçues par
  hôte (`host`) à l'ingestion (2 000 hôtes au plus, puis « autres »), et
  écrit chaque minute `mirador_logs_recues_total{instance=…}` (métrique
  interne, job="mirador"). Courbes « lignes par minute » sur la page Logs
  (toutes les machines) et dans la fiche de chaque machine ; deux requêtes
  toutes faites (volume, machines les plus bavardes). Compte aussi ce que le
  collecteur enverra (étape 6). Coût : un compteur par hôte, une série par
  hôte.

### 18.21 Métriques seules, logs seuls, ou les deux **[Décidé, demande du 11/11]**

- Nouveau réglage de l'agent `metriques` (défaut oui) : `MIRADOR_METRIQUES`
  dans le fichier local, `metriques` dans la configuration distante (défaut,
  groupe ou machine : interface › Configuration des agents, « Métriques de la
  machine »). Les logs avaient déjà `journal` et `logs_docker`.
- Métriques désactivées (« logs seulement ») : aucun collecteur ne tourne ;
  l'agent n'envoie que ses propres métriques (~20 séries : version, mémoire,
  file d'envoi, compteurs de logs) : la machine reste vue (pas « muette ») et
  son agent reste supervisé.
- Installation : choix « Envoyer » sur la page Machines (métriques et logs /
  métriques seulement / logs seulement) → `--sans-logs` ou `--sans-metriques`
  ajouté à la commande. Les deux à la fois : refusé (rien à envoyer).
- Au passage : à l'arrêt, l'agent attend la fin de ses lecteurs de logs
  avant le dernier lot (curseur du journal toujours écrit ; corrige un test
  qui échouait au hasard).

### 18.22 Revue de sécurité du 11/11 (ensemble + connexion) **[Fait]**

Deux revues en lecture seule : l'ensemble du projet, et l'authentification
de l'interface en profondeur. Aucun constat critique ni élevé. Corrigé :

| Gravité | Constat | Correction |
|---|---|---|
| Moyenne | Verrous de connexion contournables : clé = adresse IPv6 complète, table vidée en entier quand pleine (verrou du compte effacé par 10 000 noms bidon) | adresses IPv6 regroupées par /64 ; tables adresses / comptes séparées ; un verrou actif n'est jamais effacé (§ verrou.go) |
| Moyenne | Changement de mot de passe : Argon2id avant le verrou, réponse différente selon que le mot de passe est juste (oracle avec un cookie volé) | verrou vérifié d'abord, même message, échecs comptés par adresse et compte, 5 échecs ferment la session |
| Moyenne | Code 2FA des actions sensibles limité par adresse seulement (cookie volé + rotation IPv6) | compté aussi par compte et par session (5 → session fermée) |
| Moyenne | Script d'installation : écritures root dans `/var/lib/mirador-agent` (dossier de l'agent) → un agent compromis pouvait faire écrire root ailleurs par un lien | écritures faites sous l'identité de l'agent (`runuser`), contenu par l'entrée standard |
| Faible | Verrou de compte = déni de service possible sur l'admin | adresses de confiance (connexion réussie < 30 j) non bloquées par le verrou du compte ; `utilisateur-secours` lève les verrous du serveur en marche |
| Faible | Création de la 2FA sans relire le compte | compte relu (désactivé, génération, 2FA déjà là), 5 codes faux au plus |
| Faible | File Argon2id sans délai | attente bornée à 10 s, puis « serveur occupé » (pas compté comme échec) |
| Faible | Une réussite remettait à zéro le compteur de l'adresse | plus maintenant (seul celui du compte) |
| Faible | Assistant root qui lisait la configuration distante (fichier de l'agent) | ne la lit plus |
| Faible | Jeton d'enrôlement visible dans `ps` (`curl -H …`, `--jeton …`) | en-tête passé par un fichier de configuration curl / wget (root 0700) ; jeton par `MIRADOR_JETON` dans la commande affichée |
| Faible | Limiteurs de l'ingestion saturables (une simple vérification créait une entrée) ; IPv6 par adresse | vérification sans création ; IPv6 par /64 (ingestion, enrôlement, installation) |
| Faible | Une machine pouvait occuper les 4 places de décodage avec des corps lents | 3 envois (POST) en cours au plus par machine (métriques, logs, battement) ; corps à recevoir en 30 s |
| Faible | `POST /confirmer` ouvert au rôle lecture | auteur du changement ou admin seulement |
| Faible | Page Olvid (lien d'invitation, contacts) en lecture seule | admins seulement |
| Info | Configuration distante des agents sans code 2FA | code 2FA exigé |
| Info | Suppression d'un compte : sessions pas fermées (recherche faite après) | fermées (compte lu avant) |
| Info | Cache de construction partagé branches / version | version publiée construite sans cache |

Accepté ou reporté (expliqué) :
- Binaire de l'agent à l'installation non signé (seulement l'empreinte
  envoyée par le serveur, en HTTPS) : la confiance repose sur son propre
  serveur, comme l'enrôlement ; les mises à jour restent signées (Ed25519).
  Possible plus tard : servir le manifeste signé quand une version est publiée.
- Olvid en gRPC sans TLS : le daemon est sur le réseau Docker interne
  (`mirador-olvid`, aucun port publié) ; ne pas le placer sur une autre machine.
- Réseau Docker `obs` partagé avec la stack actuelle : un autre conteneur de
  ce réseau joint mirador sans nginx (comme aujourd'hui pour VictoriaMetrics).
- Actions GitHub et images de base figées par version, pas par empreinte :
  à faire si le dépôt s'ouvre à d'autres personnes.
- `MIRADOR_PROXY` vide derrière nginx : tous les clients auraient la même
  adresse (verrous partagés) ; la doc d'installation le règle.
- Pas de nouveau calcul de l'empreinte Argon2id si ses paramètres changent.

### 18.23 Groupe, nom de la machine et historique après renommage **[Décidé, réponses du 11/11]**

Questions : « À quoi correspond groupe ? Comment le nom de la machine est
repris ? » Réponses : 1. Oui, 2. Oui, 3. Oui, 4. Après (essai sur le VPS
après ces changements) ; « Il faudrait reprendre l'historique entre
l'ancien nom et le nouveau ».

- **Groupe de configuration** : nom expliqué partout. Liste gérée comme les
  sites et types (Réglages › Sites, types et groupes, nombre de machines,
  suppression refusée si utilisé), listes déroulantes au jeton, à
  l'approbation et dans la fiche. La page « Configuration des agents »
  montre chaque groupe et ses machines.
- **Étiquette `groupe`** imposée par l'ingestion (comme `site` et `env`,
  agents seulement) aux métriques et aux logs ; champ indexé dans les blocs
  de logs (filtre de la page Logs). Coût : une étiquette de plus par
  série (quelques octets, même nombre de séries).
- **Nom** : facultatif à la création du jeton (sinon le nom d'hôte proposé
  par la machine) ; vérifié libre (machines, anciens noms, autres jetons
  valables). Corrigeable à l'approbation (champ « Nom »). Toujours
  modifiable ensuite (fiche › Renommer).
- **Historique après renommage** : la base des métriques et les fichiers de
  logs ne se réécrivent pas. L'ancien nom est gardé (table `noms_anciens`,
  migration 0010) et rattaché au nouveau **à la lecture**, dans l'interface :
  - métriques : enveloppe du lecteur PromQL ; un filtre sur `instance`
    porte sur le nom affiché (traduit en liste exacte des noms stockés),
    les séries de l'ancien nom sont montrées sous le nouveau et fusionnées
    avec lui (une courbe continue, pas de double compte dans `sum`) ;
  - logs : filtre machine élargi aux anciens noms (index des blocs
    compris), nom affiché remplacé.
  - Coût : nul tant qu'aucune machine n'a été renommée ; sinon une lecture
    des valeurs de `instance` par sélection et un tri des séries trouvées
    (quelques ms pour 50 machines).
  - Les règles d'alerte lisent les données telles quelles (elles regardent
    les dernières minutes, toujours sous le nouveau nom).
  - Un ancien nom reste réservé (pas de jeton ni de renommage d'une autre
    machine vers lui) ; y revenir l'enlève de la liste. Une machine
    renommée avant approbation n'a pas d'ancien nom (aucune donnée).
- Menaces : un admin peut rattacher l'historique d'une machine à une autre
  seulement en renommant la première (journal d'audit) ; les noms restent
  au format strict (lettres, chiffres, `. _ -`), passés comme valeurs
  exactes (expression régulière échappée).

**Site et type proposés par la machine (11/11, enrôlement de srv-test)** :
l'agent envoie à l'enrôlement le site et le type de sa configuration
(`--site` / `--env`, installation précédente, ou à défaut `OBS_SITE` /
`OBS_ENV` d'Alloy). Le serveur les garde seulement si le jeton n'en donne
pas ; ils sont pré-remplis à l'approbation (corrigeables) et ajoutés aux
listes si l'admin les garde. Jamais le groupe (il décide de la
configuration de l'agent : choix de l'admin seulement). Champs facultatifs
du protocole (anciens agents : rien ne change).

**GéoIP (11/11)** : bouton « Télécharger maintenant » ; case cochée →
essai dans la minute ; après un échec, nouvel essai 30 min plus tard (au
lieu de 6 h) ; case **décochée → base effacée** du disque et de la mémoire.
La carte des flux bloqués est toujours affichée quand la case est cochée,
avec la raison si elle est vide (base pas encore là, aucune adresse
publique).

### 18.24 CI : économie de minutes GitHub Actions **[Fait, 11/11]**

Constat : 90 % du forfait mensuel (2 000 min) utilisé au 11/11. Un push
coûtait ~33 min facturées : 8 tâches, chacune arrondie à la minute
supérieure, test de sauvegarde / restauration lancé deux fois, benchmarks
à chaque push. Changements (durée d'une CI inchangée, ~7 min, celle des
tests) :

| Avant | Après |
|---|---|
| tout push lance la CI | push de documentation seule (`*.md`, `docs/`, `reference/`) : rien (les tags passent toujours) |
| contrôles et compilation : 2 tâches | 1 tâche |
| fuzzing : 4 tâches × (14 cibles / 4) × 20 s | 1 tâche, 14 cibles × 15 s |
| sauvegarde / restauration lancée 2 fois | 1 fois (dans `go test -race ./...`) |
| benchmarks à chaque push | à la demande (Actions › CI › Run workflow) |

Côté méthode : commits regroupés, push moins souvent (un push par lot de
changements, pas par petite correction).

### 18.25 Clé publique de signature posée à l'installation **[Décidé, réponse du 11/11]**

Question de l'utilisateur : « Pourquoi intégrer la clé publique au code ? Le
code est public. » Une clé publique n'est pas un secret (elle vérifie, elle
ne signe pas) ; mais intégrée au code, chaque utilisateur du projet devrait
compiler ses binaires avec sa clé. Choix : **clé posée à l'installation**.

| Élément | Choix | Raison / coût |
|---|---|---|
| Où l'agent lit la clé | `/etc/mirador-agent/cles-publiques.txt` (`MIRADOR_FICHIER_CLES`), **root:root 0644**, relu à chaque mise à jour proposée | l'agent (utilisateur sans droits) lit, ne peut pas modifier ; refus si le fichier est un lien, n'appartient pas à root ou est modifiable par le groupe / les autres |
| D'où vient la clé | interface : Mises à jour des agents › Clé publique (admin, code 2FA, audit) ; servie en clair sur `GET /api/agent/v1/cles` ; le script la demande à la **première** installation, ou la prend de `--cle-publique` | même confiance qu'à l'installation (le binaire vient déjà du serveur) |
| Changement | jamais à distance : seulement en relançant le script avec `--cle-publique` | un serveur piraté ne peut pas remplacer la clé des machines déjà installées, donc ne peut pas leur faire accepter un faux agent |
| Rotation | deux clés au plus (l'actuelle et la suivante) | changer de clé sans coupure |
| Serveur | vérifie chaque version publiée avec les clés réglées ; refus tant qu'aucune clé n'est réglée | erreur vue tout de suite, pas sur 25 machines |
| Empreinte | 16 premiers caractères hexadécimaux du SHA-256 de la clé, affichée par `mirador-release`, l'interface et le script | comparer d'un coup d'œil |
| `cles/publiques.txt` | gardé, facultatif (pour qui compile lui-même) ; s'ajoute au fichier | — |
| Relancer le script sur une machine enrôlée (ajout du 11/11) | sans jeton ni `--binaire` : le binaire est téléchargé avec le **token de la machine** (mêmes règles que l'ingestion : valable, non révoqué, adresse autorisée) ; `--binaire` téléchargé à la main (non exécutable) : copie privée rendue exécutable | vu à l'enrôlement de la machine de test : deux erreurs évitables |
| Coût | une lecture d'un fichier de 200 octets par version proposée | négligeable |

Menaces :

| Menace | Parade |
|---|---|
| Serveur piraté qui veut pousser un faux agent | la clé des machines installées ne vient plus du serveur ; signature exigée |
| Agent compromis qui remplace la clé | fichier root non modifiable par l'agent ; droits vérifiés à chaque lecture |
| Serveur piraté au moment d'une **nouvelle** installation | même risque qu'avant (le binaire vient aussi du serveur) ; empreinte affichée par le script, à comparer avec `mirador-release` |

### 18.26 Versions de l'agent signées par la CI de GitHub **[Décidé, réponse du 11/11]**

Demande : « se passer de l'étape du PC et tout faire via l'interface web ».
La clé privée ne peut pas aller sur le serveur (un serveur piraté signerait
un faux agent pour tout le parc). Choix (option 3) : **signature par la CI
de GitHub à chaque tag**, import depuis l'interface. Change la décision du
brief « mirador-release signe sur mon poste » (gardée en secours).

| Élément | Choix | Raison / coût |
|---|---|---|
| Où est la clé privée | secrets de l'environnement GitHub `signature` (`MIRADOR_CLE_SIGNATURE` = fichier chiffré de mirador-release, `MIRADOR_PHRASE`), environnement limité aux tags `v*` | une branche modifiée (y compris par une session Claude) ne peut pas lire les secrets ; les forks et PR externes non plus |
| Signature | tâche `versions-agent` de la CI, après contrôles et tests : `make agent VERSION=X.Y.Z`, `mirador-release signer` (phrase lue dans `MIRADOR_PHRASE`), fichiers ajoutés à la Release du tag | même outil et même format que la signature sur le PC |
| Import | interface (admin, code 2FA) : version `vX.Y.Z` → le serveur télécharge `releases/download/vX.Y.Z/mirador-agent-X.Y.Z-linux-{amd64,arm64}[.manifeste.json]`, vérifie la **signature avant** de télécharger le binaire, puis `Publier` (empreinte, taille) ; en arrière-plan (~20 Mo) | HTTPS seulement ; redirections suivies seulement vers `github.com` / `*.githubusercontent.com` ; manifeste ≤ 64 Kio, binaire ≤ 64 Mio |
| Dépôt source | réglage `maj.depot_versions` (défaut `prohand/mirador-stack`) | un fork règle le sien ; changer de dépôt sans changer de clé ne fait rien accepter de plus |
| Sans secrets | binaires ajoutés à la Release sans signature (avertissement) | un fork sans clé reste utilisable (installation, mise à jour à la main) |
| Confiance | presque la même qu'avant : les binaires signés sur le PC venaient déjà de la CI de GitHub ; le serveur n'a toujours pas la clé | compte GitHub à protéger (2FA, seul à écrire) |

Menaces :

| Menace | Parade |
|---|---|
| Serveur piraté | pas de clé privée sur le serveur ; les agents n'acceptent que des versions signées |
| Workflow modifié sur une branche pour lire la clé | secrets d'environnement limités aux tags `v*` ; `main` protégée (PR obligatoire) |
| Compte GitHub piraté | peut signer : protéger le compte (2FA, clés de sécurité) ; c'était déjà le cas (le code venait de GitHub) |
| GitHub ou réseau qui sert un autre fichier | signature vérifiée avec la clé réglée ; empreinte et taille vérifiées |

### 18.27 Deuxième revue du 11/11 : connexion et architecture **[Correction faite ; propositions traitées : § 18.28, § 18.29, réseau Docker à l'étape 7 (§ 40)]**

Revue en lecture du code de connexion (mot de passe, 2FA, sessions,
verrous), du déploiement et de l'organisation du code.

Corrigé (gravité moyenne) :

| Constat | Correction |
|---|---|
| Verrou contournable par une rafale : le verrou était lu avant le calcul, l'échec compté après. Des requêtes envoyées en même temps passaient toutes le contrôle. Mesuré : 40 mots de passe essayés au lieu de 5 depuis une adresse (`TestRafaleMotsDePasse`). Même principe pour les codes 2FA (mesuré : 6 au lieu de 5 ; en théorie plus avec beaucoup de sessions partielles) | un essai est **réservé avant** la vérification (`verrous.debuter`) : échecs récents + essais en cours ≥ seuil → refus (429, non compté, écrit dans le journal). Appliqué au mot de passe, au code 2FA, aux actions sensibles et au changement de mot de passe. Coût : une table en mémoire qui ne contient que les requêtes en cours |

Propositions de sécurité (état au 16/11) :

| Gravité | Constat | Proposition |
|---|---|---|
| Moyenne (**fait**, § 18.28) | Mot de passe volé : rien ne prévient l'admin. Les codes 2FA faux après un bon mot de passe ne font qu'une ligne de journal | notification (canal existant) sur « code 2FA faux après un bon mot de passe », « compte verrouillé » et « connexion depuis une nouvelle adresse » |
| Faible (**fait**, § 18.28) | Le nom saisi est écrit tel quel dans le journal : un mot de passe tapé par erreur dans le champ « Nom » s'y retrouve (et part vers CrowdSec) | écrire le nom seulement s'il a la forme d'un nom valide, sinon « (invalide) » |
| Faible (**fait**, § 18.29) | Durée du verrou fixe (15 min) : un attaquant patient recommence sans fin | durée doublée à chaque nouveau verrou du même compte (plafond 24 h) |
| Faible (**fait**, § 18.29) | Sessions partielles sans limite par compte (avec le bon mot de passe) | 3 sessions partielles au plus par compte, la plus ancienne est fermée |
| Faible (**accepté**) | Redémarrage = verrous oubliés | acceptable (CrowdSec garde ses bannissements) ; à noter |
| Info (**fait autrement**, § 18.29) | Pas de liste de mots de passe trop courants | petite liste embarquée (~10 Ko) ou rien : 12 caractères + 2FA suffisent |
| Info (**gardé**) | `Sec-Fetch-Site: none` accepté pour une écriture | garder (jeton CSRF + `SameSite=Strict` couvrent) |

Vérifié, rien à redire : cookie `__Host-`, nouvel identifiant à chaque
étape, empreinte SHA-256 de l'identifiant, Argon2id + leurre, anti-rejeu
TOTP, CSRF, CSP sans script en ligne, corps limité à 1 Mio, adresse du
client prise seulement derrière le proxy déclaré, nom d'utilisateur sensible
à la casse (pas de contournement du verrou par « Admin »).

Propositions d'architecture (état au 16/11) :

| Sujet | Constat | Proposition | Coût |
|---|---|---|---|
| Paquet `console` (**fait**, § 18.29) | 10 500 lignes, 30 % du code : pages, comptes, sessions, verrous, tableaux mélangés | sortir l'authentification dans `internal/server/auth` (comptes, mot de passe, TOTP, sessions, verrous) : plus facile à relire et à tester seul | aucun à l'exécution |
| Réseau Docker `obs` (**reporté à l'étape 7**) | partagé avec l'ancienne stack : un autre conteneur joint mirador sans nginx | réseau dédié `mirador` (nginx de l'hôte + Olvid seulement) à la bascule (étape 7) | aucun |
| Écoutes (**fait**, § 18.29) | `0.0.0.0` dans le conteneur, protection = pas de port publié | garder, mais refuser au démarrage une écoute hors boucle locale sans `MIRADOR_PROXY` ni TLS | aucun |
| Dépendances (**fait en partie**, § 18.29) | AWS SDK, SFTP, Prometheus, gRPC dans un seul binaire : grosse surface | `govulncheck` déjà en CI ; ajouter Dependabot (ou Renovate) et figer les actions par empreinte | aucun |
| Démarrage (**fait**, § 18.29) | `Demarrer` ferme à la main à chaque erreur (`errors.Join(…Close())` répété 8 fois) | une liste de « fermetures » dépilée en cas d'erreur | aucun |
| Réglages (**écarté après mesure**, § 18.29) | relus en base toutes les 5 s par la console (5 requêtes SQLite par tour) | un numéro de version des réglages, relu seul ; le reste seulement s'il change | moins d'I/O |
| Sessions (**gardé**) | en mémoire : un redémarrage (mise à jour) déconnecte tout le monde | garder (plus sûr, zéro écriture disque) | — |

### 18.28 Messages de sécurité et nom dans le journal **[Fait, validé le 11/11]**

Deux propositions du § 18.27 retenues (« oui » du 11/11).

Messages envoyés à l'administrateur par les canaux de notification :

| Événement | Texte | Pourquoi |
|---|---|---|
| Code 2FA faux après un mot de passe juste | compte, adresse | le mot de passe est sans doute connu de quelqu'un d'autre |
| Compte verrouillé | compte, dernière adresse | attaque en cours sur ce compte |
| Connexion réussie depuis une nouvelle adresse | compte, adresse | session ouverte ailleurs que d'habitude |

- Chemin des alertes critiques : canal principal, secours si panne, file
  d'attente si tout est en panne. **Mode ombre** : seulement noté dans
  l'historique des envois (type `securite`).
- Envoi à part : la page de connexion n'attend pas le canal.
- **Un message par heure et par sujet** au plus (table bornée à 1 000) : un
  attaquant ne peut pas noyer l'administrateur.
- Compte verrouillé : message seulement si le compte existe.
- Adresses connues gardées en mémoire (30 jours) : la première connexion
  après un redémarrage du serveur prévient aussi.
- Jamais de mot de passe ni de code dans le texte (testé).
- Coût : rien au repos ; un envoi par événement.

Nom dans le journal : un texte saisi dans le champ « Nom » qui n'a pas la
forme d'un nom de compte est écrit `(invalide)`. Un mot de passe tapé au
mauvais endroit ne va plus dans le journal ni vers CrowdSec. La forme de la
ligne ne change pas (`deploy/crowdsec/` inchangé).

| Menace | Parade |
|---|---|
| Inconnu qui déclenche des messages en rafale | 1 message / heure / sujet ; rien pour un compte inconnu |
| Durée de réponse qui trahit l'envoi | envoi hors de la requête |
| Secret dans un message ou dans le journal | texte fixe + nom du compte + adresse seulement ; nom filtré |

### 18.29 Reste des propositions du § 18.27 **[Fait, « fait le reste » du 12/11]**

Sécurité de la connexion :

| Sujet | Décision | Coût |
|---|---|---|
| Verrou progressif | chaque nouveau verrou de la même adresse ou du même compte dure 2 fois plus (15 min, 30 min, 1 h… **24 h au plus**) ; série oubliée après 24 h sans verrou, ou après une connexion réussie (compte). La durée réelle est dans le journal et dans le message à l'admin | un entier par compteur |
| Sessions partielles | **3** sessions « avant le code » au plus par compte ; la plus ancienne est fermée | aucun |
| Mots de passe trop simples | refusés : un caractère ou un motif court répété, une suite (`123456789012`, `abcdef…`), le nom du compte ou « mirador » avec moins de 8 autres caractères utiles. **Pas de liste embarquée** (rien à maintenir, 0 octet) ; 12 caractères + 2FA font le reste | aucun |
| Verrous oubliés au redémarrage | accepté : rien sur disque ; CrowdSec garde ses bannissements | — |
| `Sec-Fetch-Site: none` | gardé : jeton CSRF + `SameSite=Strict` couvrent | — |

Adresse de confiance (connexion réussie < 30 j) : toujours exemptée du
verrou du **compte**, même long. Sinon : `utilisateur-secours`.

Architecture :

| Sujet | Décision | Coût |
|---|---|---|
| Paquet `internal/server/auth` | comptes, mots de passe, TOTP, sessions, verrous (1 250 lignes) sortis de `console` (10 500 → 9 760 lignes). `auth` ne connaît pas `console` ; ses tests unitaires l'ont suivi. Aucun changement de comportement. `Auditer` reste dans `console` ; `auth` écrit dans la même table (`auditer`, à changer ensemble) | aucun à l'exécution |
| Écoute ouverte | refus au démarrage si une écoute sort de la machine sans `MIRADOR_PROXY` ni TLS (interface en clair, verrous communs à tous). `127.0.0.1`, `::1`, `localhost` : acceptés sans rien | aucun |
| Démarrage | une liste de fermetures dépilée en cas d'échec (10 fermetures recopiées → 1) | aucun |
| Dependabot | modules Go, actions GitHub, images Docker ; **une fois par mois, regroupé** (5 pull requests au plus). Coût : ~7 min de CI par pull request (§ 18.24) ; supprimer `.github/dependabot.yml` pour l'arrêter | minutes de CI |
| Actions figées par empreinte | **pas fait** : il faut les empreintes exactes de chaque action, que je ne peux pas vérifier d'ici. À faire à la main (`uses: actions/checkout@<sha> # v4`) | — |
| Réglages relus toutes les 5 s | **écarté après mesure** : un passage = 52 µs, 18 Ko alloués, aucune écriture disque, soit 0,001 % d'un cœur. Un numéro de version ajouterait du code pour un gain non mesurable | — |
| Réseau Docker dédié | **reporté à l'étape 7** : tant que la comparaison avec vmalert tourne, mirador doit joindre l'ancienne stack sur `obs` | — |

Menaces (ajouts) :

| Menace | Parade |
|---|---|
| Attaquant patient qui revient après chaque verrou | verrou doublé jusqu'à 24 h ; message à l'admin (§ 18.28) |
| Mot de passe connu : centaines de sessions partielles pour essayer des codes | 3 par compte ; essais réservés (§ 18.27) |
| Serveur exposé par erreur sans nginx | refus de démarrer |
| Dépendance avec une faille connue | `govulncheck` en CI + Dependabot |

---

## 19. Idées reprises de Beszel : surveillance par machine et vue d'ensemble **[Validé le 16/11 — demande du 12/11]**

- Source : `github.com/henrygd/beszel` (Go, licence MIT), documentation lue
  le 12/11. **Aucun code repris** : seulement des idées, réécrites ici.
- Branche : `claude/laughing-sagan-7w7xrm`. Maquette validée le 12/11
  (deux écrans : vue d'ensemble, page machine).

### 19.1 Ce que je retiens, ce que j'écarte

| Idée Beszel | Dans mirador | Pourquoi |
|---|---|---|
| Barres colorées, tri, filtre, choix des colonnes dans la liste des machines | vue d'ensemble (§ 19.5) | on voit d'un coup d'œil la machine qui va mal |
| Bandeau d'identité sous le nom de la machine | page machine | plus court que le tableau « Identité » (gardé, replié) |
| Vitesse des ventilateurs (`/sys/class/hwmon`) | collecteur « matériel », éteint par défaut | panne matérielle non vue aujourd'hui |
| Santé des pools ZFS | idem, lu dans `/proc/spl/kstat/zfs/*/state` | pas de commande `zpool`, pas de root |
| État du RAID logiciel (mdraid) par sysfs | idem, `/sys/block/md*/md/degraded` | idem |
| Sondes ajoutées dans l'interface, par machine | devient « ce que la machine envoie se choisit dans l'interface », avec détection | demande de l'utilisateur |

| Écarté | Raison |
|---|---|
| Mode SSH (le hub se connecte à l'agent, port 45876) | l'agent n'ouvre jamais de port |
| Mise à jour de l'agent depuis GitHub | mirador : versions signées Ed25519, clé hors serveur |
| PocketBase, Shoutrrr | déjà écartés (§ 12.2) |
| Socket Docker monté, capacités `SYS_RAWIO` / `SYS_ADMIN` pour SMART | proxy en lecture seule et assistant root gardés |
| OAuth / OIDC, partage entre utilisateurs | surface d'attaque en plus, un seul admin |
| GPU, batterie, Wi-Fi, Podman, Windows | absents du parc |
| Sondes de port (TCP, HTTP, ping, DNS) | **refusé par l'utilisateur le 12/11** |
| CPU et mémoire par service systemd | pas demandé ; beaucoup de séries, à mesurer d'abord |
| Scrub ZFS, usage par dataset | demande la commande `zpool` (root) ; seule la santé est lue |

### 19.2 Principe **[Décidé, réponses du 12/11]**

- Ce qui était collecté avant **reste actif** sans rien valider.
- Tout ce qui est surveillé **peut être retiré**, machine par machine.
- Les **nouveautés** (ventilateurs, ZFS, RAID logiciel, et les services si on
  le demande) ne sont pas surveillées sans validation : l'agent dit seulement
  « ça existe », l'interface propose.
- Services systemd proposés : seulement ceux démarrés au boot et qui
  devraient tourner (mêmes exclusions qu'avant, § 4.2), sans les services de
  base (`systemd-*`, `getty@`, `user@`, `dbus*`).

### 19.3 Agent

| Réglage (local `MIRADOR_…` et distant) | Défaut | Effet |
|---|---|---|
| `temperatures` | oui | capteurs de `/sys` |
| `docker_metriques` | oui | métriques des conteneurs (les logs ont leur propre réglage) |
| `envoyer_pare_feu`, `envoyer_smart`, `envoyer_certificats` | oui | résultats de l'assistant root envoyés ou non |
| `ventilateurs`, `zfs`, `mdraid` | **non** | nouveaux collecteurs |
| `systemd_validation` + `systemd_surveiller` | non | seuls les services de la liste sont suivis |

- Collecteur « matériel » : lecture directe de `/sys` et `/proc`, **aucune
  commande, aucun droit en plus**. Rythme lent (60 s) ; liste des éléments
  relue toutes les 10 min.
- Métriques (noms de node_exporter quand ils existent) :
  `node_hwmon_fan_rpm{chip,sensor}`, `node_zfs_zpool_state{zpool,state}`
  (toujours `state="online"` à 0 ou 1, plus l'état courant s'il diffère),
  `node_md_degraded{device}` (disques manquants), `node_md_disks_required{device}`.
- Détection : un genre éteint n'envoie qu'**une série par élément trouvé**,
  `mirador_agent_detecte{genre,nom}` (genres : `ventilateurs`, `zfs`,
  `mdraid`, `service`). Pas de nouveau point d'entrée, pas de table en plus.
- **Limite connue** : `envoyer_smart = non` (et pare-feu, certificats) arrête
  l'**envoi**, pas l'assistant root : il ne lit jamais la configuration
  distante (§ 6.4), il continue donc de lancer `smartctl` toutes les 30 min.
  Pour l'arrêter vraiment : `MIRADOR_SMART=non` dans le fichier local.
- À vérifier sur une vraie machine (rien de tel ici) : le fichier
  `/proc/spl/kstat/zfs/<pool>/state` sur les Proxmox (OpenZFS ≥ 0.8), les
  capteurs `fan*_input`, une grappe `md`.

### 19.4 Serveur et compatibilité

- Les choix sont des **clés de la configuration distante** (valeurs typées,
  mêmes contrôles et même audit que « Configuration des agents »), à la
  portée de la machine ou du groupe. Les services sont toujours réglés par
  machine.
- **Ancien agent** : il refuserait tout le document à cause d'une clé
  inconnue. L'agent annonce donc ce qu'il sait faire (en-tête
  `X-Mirador-Capacites: surveillance`, ignoré par un ancien serveur) ; sans
  cet en-tête, le serveur **retire** les clés nouvelles du document (ETag
  recalculé). La capacité est gardée sur la fiche (migration 0011) et
  l'interface bloque les réglages nouveaux pour un agent trop ancien.
- État affiché : **aucun stockage en plus**. Il se déduit d'une requête sur
  les dernières métriques de la machine (en cache 60 s) et de sa
  configuration effective.
- La page « Configuration des agents » garde ces clés quand on enregistre
  une portée (« retirer la portée » les enlève aussi).
- Trois règles fournies, actives par défaut, sans effet là où rien n'est
  validé : `PoolZfsDegrade` (critique, 2 min), `RaidLogicielDegrade`
  (critique, 2 min), `VentilateurArrete` (avertissement, 10 min, seulement si
  le ventilateur a tourné dans les 24 h). Un service validé qui s'arrête est
  couvert par `ServiceAutomatiqueArrete` (règle 11).

### 19.5 Interface

- **Page machine**, bloc « À surveiller sur cette machine » : « Détecté, à
  valider » (Surveiller / Ignorer / Plus tard), « Surveillé » (Garder /
  Retirer, avec un point rouge si quelque chose ne va pas), « Ignoré ou
  absent » (Rétablir). Boutons « Tout surveiller » et « Tout ignorer ». Choix
  pour la machine ou pour tout son groupe.
- **Un seul formulaire, un seul code 2FA** pour tous les choix : changer la
  configuration d'un agent est une action sensible (revue du 11/11). Écart
  avec la maquette, qui montrait un bouton par ligne.
- Services : repliés ; option « Nouveaux services : me les proposer avant
  de les surveiller » (au départ, ceux suivis aujourd'hui restent suivis).
- **Vue d'ensemble** : barres CPU / mémoire / disque (vert < 70 %, orange
  70 à 85 %, rouge au-dessus, chiffre toujours affiché), tri par colonne
  (3 clics : décroissant, croissant, ordre par gravité), filtre, colonnes
  masquables, cloche avec le nombre d'alertes, colonne « À valider ». Tri et
  colonnes retenus dans le navigateur ; le tableau n'est pas rechargé
  pendant une saisie.
- **Ajouté ensuite** (réponse du 12/11, « maintenant ») : recherche rapide,
  sous-titres, filtre des courbes, empreinte de la machine (§ 19.8).
- **Pas fait** : bouton 1 / 2 colonnes. Écart : la colonne « Réseau » de la
  maquette n'y est pas (une requête de plus par minute pour un chiffre peu
  utile).

### 19.8 Compléments du 12/11

- **Recherche rapide** : Ctrl+K (ou bouton « Aller à… » du menu) ouvre une
  liste des pages, des machines et des tableaux ; flèches et Entrée. La
  liste est lue une fois à l'ouverture (`/donnees/aller`), le filtrage se
  fait dans le navigateur : aucune requête pendant la frappe.
- **Sous-titres** : une ligne sous le titre des 18 graphiques fournis qui
  n'en avaient pas (« Serveurs Linux » et « Proxmox »). Un tableau déjà
  installé ou modifié garde son texte : « Rétablir » pour prendre le nouveau.
- **Filtre des courbes** : à partir de 6 courbes (conteneurs, machines…),
  un champ au-dessus du graphique ne garde que celles dont le nom contient
  le texte tapé. Rien n'est redemandé au serveur.
- **Empreinte de la machine** (idée de Beszel) :
  - l'agent envoie `X-Mirador-Empreinte` : SHA-256 de `/etc/machine-id`
    (32 chiffres hexadécimaux ; l'identifiant lui-même ne sort pas), et
    seulement vers mirador-server ;
  - le serveur garde la dernière empreinte reçue (écrite avec « vu le »,
    une fois par minute : pas d'écriture en plus) ;
  - **option par machine**, éteinte par défaut : « Lier le token à cette
    machine » (code 2FA). Lié, le token est refusé (403) s'il vient d'une
    autre machine ou sans empreinte ;
  - **limite** : cela protège d'un token qui fuit seul (sauvegarde, journal,
    copie d'un fichier). Qui lit le token sur la machine peut aussi lire
    `/etc/machine-id` ;
  - **à savoir** : délier avant de réinstaller ou de cloner la machine, et
    avant de revenir à un agent plus ancien, sinon elle est refusée. Un
    retour arrière automatique après une mise à jour ratée vers une version
    sans empreinte serait bloqué de la même façon : lier seulement quand
    toutes les versions en service envoient l'empreinte ;
  - migration 0013.

### 19.6 Coût mesuré (machine de développement, 4 cœurs)

| Mesure | Résultat | Objectif |
|---|---|---|
| Agent, collecteur « matériel », détection seule | 0,13 µs par passage, 0 allocation | < 1 % d'un cœur ✅ |
| Agent, tout activé (2 ventilateurs, 1 pool, 1 grappe) | 21 µs par passage (toutes les 60 s), 20 allocations (ouverture des fichiers) | idem ✅ |
| Agent, RAM | pas de tampon en plus ; non mesurée sur une vraie machine | < 30 Mio, à confirmer |
| Séries en plus par machine | 1 par élément détecté ; 1 par ventilateur, 1 à 2 par pool, 2 par grappe une fois validés | — |
| Serveur, classement d'une machine | 4,2 µs | — |
| Serveur, page machine / fragment de la vue d'ensemble (5 machines, démonstration) | 3 à 5 ms | — |
| Serveur, écritures disque | aucune hors enregistrement d'un choix | ✅ |

Non mesuré : RAM du serveur sous charge (50 agents). Rien n'est gardé en
mémoire en plus du cache de requêtes existant (deux entrées de plus par
page machine ouverte, une pour la vue d'ensemble) ; à confirmer au prochain
test de charge.

### 19.7 Modèle de menaces

| Menace | Parade |
|---|---|
| Session volée qui éteint la surveillance d'une machine | code 2FA à chaque enregistrement ; ligne d'audit ; un code ne sert qu'une fois |
| Serveur compromis qui pousse une configuration malveillante | inchangé : que des booléens et des noms de services validés (`….service`, 200 au plus) ; jamais de commande ni de chemin |
| Machine compromise qui ment sur ce qu'elle détecte | elle ne peut que proposer ; rien n'est activé sans l'admin ; noms limités à des caractères sûrs, 64 éléments et 100 services au plus |
| Nom de service ou de pool piégé (XSS) | échappé par `html/template` ; formats vérifiés à l'entrée |
| En-tête de capacité falsifié | il ne donne aucun droit : il change seulement les clés que l'agent reçoit pour lui-même |
| Ancien agent cassé par une clé inconnue | clés nouvelles retirées pour lui (§ 19.4), testé |

---

## 20. Codes de secours de la 2FA et passkeys **[Validé le 16/11 — demande du 12/11]**

Même branche que le § 19 (`claude/laughing-sagan-7w7xrm`).

### 20.1 Codes de secours

- **10 codes** par compte, forme `XXXX-XXXX-XXXX` (12 signes sans 0, O, 1,
  I : 60 bits d'aléa). Créés dans « Mon compte » avec le code 2FA, **affichés
  une seule fois**. En créer de nouveaux annule les anciens.
- En base : seulement l'empreinte SHA-256 (un code a assez d'aléa pour se
  passer d'Argon2id : pas de calcul lourd à la connexion).
- Un code **remplace le code 2FA une seule fois** :
  - à la connexion (lien « Téléphone perdu ? ») ;
  - pour préparer une nouvelle 2FA dans « Mon compte » (sinon un téléphone
    perdu enfermerait dehors).
- Il ne sert **pas** aux autres actions sensibles : elles gardent le code de
  l'application.
- Un code faux compte comme un code 2FA faux (verrous, CrowdSec, 5 essais).
- Chaque usage : ligne d'audit, ligne de journal, et message à
  l'administrateur avec le nombre de codes restants.
- La remise à zéro de la 2FA par un administrateur, ou la commande
  `utilisateur-secours`, efface aussi les codes de secours et les passkeys
  (compte repris en main).

### 20.2 Passkeys (WebAuthn)

- **Deux usages** (réponse du 12/11 : « je veux les 2 ») :
  1. après le mot de passe, la passkey **remplace le code 2FA** ;
  2. **passkey seule**, sans mot de passe : bouton « Se connecter avec une
     passkey » sur la page de connexion. La clé dit de quel compte il
     s'agit, et l'appareil **doit vérifier l'utilisateur** (code PIN,
     empreinte, visage) : cela fait deux facteurs. Une clé qui ne fait que
     « toucher » est refusée ici (elle reste valable après le mot de passe).
- La passkey seule demande une clé « découvrable » (téléphone, ordinateur,
  gestionnaire de mots de passe, clé USB récente). Réglage « Sécurité » pour
  l'interdire ; autorisée par défaut.
- Défi de la passkey seule : demandé au clic, gardé en mémoire (2 000 au
  plus, 5 min, usage unique) puisqu'il n'y a pas encore de session.
- La 2FA par application reste obligatoire et reste demandée pour les
  actions sensibles.
- Création dans « Mon compte » : nom + code 2FA, puis le navigateur crée la
  clé. 10 passkeys au plus par compte. Suppression avec le code 2FA.
- **Aucune dépendance ajoutée** : vérification écrite ici (~450 lignes avec
  le lecteur CBOR), avec la bibliothèque standard de Go. Une bibliothèque
  WebAuthn aurait amené une dizaine de modules pour des fonctions dont on ne
  se sert pas (attestation des fabricants, TPM).
- Algorithmes acceptés : ES256 (P-256), Ed25519, RS256 (Windows Hello).
- Ce qui est vérifié : défi aléatoire à usage unique (5 min, dans la
  session), type d'opération, **origine** (anti-hameçonnage), domaine,
  présence de l'utilisateur, signature, compteur de signatures s'il est
  utilisé. Attestation du fabricant non demandée (« none »).
- Le serveur ne garde que la clé publique, le domaine et un compteur.
- **Domaine** : celui sous lequel l'interface est ouverte (en-tête `Host`,
  transmis par nginx). Une passkey ne marche que sous le domaine où elle a
  été créée. Sous une adresse IP, les passkeys sont refusées (les
  navigateurs l'imposent) et la page le dit. HTTPS obligatoire, sauf
  `localhost`.
- Script : `passkey.js` (3,9 Ko, sans dépendance, CSP inchangée).

### 20.3 Coût

| Mesure | Résultat |
|---|---|
| Connexion par passkey (vérification ES256) | 0,09 ms, 1,7 Ko alloués (machine de développement) |
| Code de secours | une empreinte SHA-256 + une écriture |
| RAM | un défi de 43 caractères par session en cours ; rien d'autre |
| Disque | 2 tables (migration 0012) ; une écriture par usage |
| Binaire | pas de dépendance en plus |

### 20.4 Essais

- Tests unitaires : les 3 algorithmes, défi faux ou rejoué, autre origine,
  autre domaine, autre clé, signature tronquée, compteur en recul, entrées
  aléatoires (fuzzing du lecteur CBOR et des vérifications : 400 000
  essais sans plantage).
- Bout en bout : création, connexion, suppression avec un faux
  authentificateur ; codes de secours (une fois, pas deux, pas pour un
  autre compte).
- **Vrai navigateur** (Chromium, authentificateur virtuel, sur
  `localhost`) : création d'une passkey, connexion par passkey, connexion
  par code de secours.
- **Pas essayé** : un vrai téléphone, une vraie clé USB, Firefox, Safari,
  Windows Hello (RS256 n'est testé qu'avec le faux authentificateur), et
  derrière nginx.

### 20.5 Modèle de menaces

| Menace | Parade |
|---|---|
| Fausse page de connexion (hameçonnage) | la passkey est liée au domaine par le navigateur ; le serveur revérifie l'origine et le domaine |
| Réponse rejouée | défi aléatoire, effacé dès le premier essai, valable 5 min |
| Passkey ajoutée par une session volée | code 2FA demandé pour préparer la création ; audit |
| Codes de secours volés en base | empreintes seulement ; 60 bits d'aléa |
| Essais de codes de secours en rafale | mêmes verrous que le code 2FA (adresse, compte, 5 essais par session) |
| Même code utilisé deux fois en même temps | mise à jour conditionnelle (`utilise_le = 0`) |
| Donnée piégée envoyée par le navigateur | lecteur CBOR borné (profondeur 6, 64 éléments, tailles limitées), fuzzing |
| En-tête `Host` falsifié | il ne change que le domaine attendu pour sa propre requête ; une clé créée ailleurs reste refusée |
| Passkey seule : appareil volé et déverrouillé | vérification de l'utilisateur exigée à chaque connexion ; supprimer la passkey (ou remise à zéro par un admin) |
| Passkey seule : remplissage de la mémoire par des demandes de défi | 2 000 défis au plus, 5 min ; refusé pour une adresse verrouillée |
| Téléphone volé avec la 2FA | l'administrateur remet la 2FA à zéro : codes et passkeys effacés |
| Mot de passe connu de l'attaquant | la passkey ou le code reste nécessaire ; message à l'administrateur à chaque essai faux |


---

### 20.9 Passkey sur téléphone (correction du 14/11)

Retour : « la passkey ne marche pas sur mobile ». Cause la plus probable,
corrigée : en connexion **sans mot de passe**, le script demandait le défi
au serveur **puis** la passkey ; Safari (iPhone, iPad) refuse une demande
WebAuthn faite après une attente réseau (le clic n'est plus « récent »).
Le défi est maintenant préparé dès l'affichage de la page de connexion
(renouvelé toutes les 4 min, valable 5 min, à usage unique) : au clic, la
passkey est demandée tout de suite. Le message d'erreur affiche aussi le
nom technique de l'erreur (`NotAllowedError`…) pour diagnostiquer un autre
cas. Côté serveur, rien à changer : compteur à 0 des passkeys
synchronisées (iCloud, Google) accepté, formats d'attestation ignorés
(« none » demandé), origine vérifiée. Vérifié dans Chromium avec un
authentificateur virtuel (création puis connexion sans mot de passe).

## 21. Élément par élément, signal « à valider », réglages rangés **[Validé le 16/11 — demandes du 12/11]**

Branche : `claude/affectionate-albattani-izl0lb`. Demandes :

- gérer ce qui est surveillé **dans** « Système » et « Certificats » ;
- réponse « tout gérer depuis l'interface » (y compris les chemins de
  certificats, au prix d'un écart avec la revue du 11/11, voir § 21.3) ;
- une info visible quand une machine a quelque chose de nouveau à valider ;
- un menu Réglages cohérent ;
- tri et filtre sur « État » et « À valider » dans la vue d'ensemble.

### 21.1 Agent

| Réglage (distant, et local `MIRADOR_…`) | Effet |
|---|---|
| `ignorer_disques` / `MIRADOR_IGNORER_DISQUES` | disques retirés (noms exacts, 100 au plus) |
| `ignorer_interfaces` / `MIRADOR_IGNORER_INTERFACES` | interfaces retirées (100 au plus) |
| `ignorer_montages` / `MIRADOR_IGNORER_MONTAGES` | points de montage retirés (chemins exacts, 100 au plus) |
| `certificats_ignorer` | certificats lus mais pas envoyés (chemins exacts, 200 au plus) |
| `certificats_ajout` | chemins en plus de `MIRADOR_CERTIFICATS`, lus par l'assistant root (20 au plus, règles du § 21.3) |
| `MIRADOR_CERTIFICATS_DISTANTS` (local seulement, défaut oui) | non = l'assistant root ignore `certificats_ajout` |

- Les listes s'ajoutent aux expressions `MIRADOR_EXCLURE_*` (même filtre,
  une table de noms en plus : pas de coût mesurable).
- `ssl_certs_found_total` compte les certificats **envoyés** (les retirés
  n'y sont plus).
- Nouvelle capacité annoncée : `elements` (en-tête `X-Mirador-Capacites:
  surveillance,elements`). Le serveur retire ces clés pour un agent qui ne
  l'annonce pas (0.2.12 compris) : il refuserait sinon tout le document.

### 21.2 Interface

- Page machine, bloc « À surveiller » :
  - « Système : disques, interfaces, montages » (replié) : un tableau,
    Garder / Retirer / Rétablir par ligne ;
  - « Certificats » (replié, visible même si aucun certificat n'est encore
    trouvé) : fichier, nom, émetteur, jours restants (rouge < 7, orange
    < 21), Garder / Retirer ; chemins ajoutés (Retirer) ; champ « Ajouter
    des chemins » ;
  - même formulaire et **même code 2FA** que le reste du bloc ; toujours à
    la portée de la machine ;
  - rien de stocké en plus : le détail vient des dernières métriques (4
    noms de métriques ajoutés à la requête du bloc, une série par élément)
    et de la configuration.
- Signal « à valider » : compteur **orange** sur « Machines » dans le menu
  (nombre de machines concernées, sur toutes les pages), colonne dans la
  liste des machines, pastille à côté du nom de la machine. Le calcul est
  gardé 60 s (oublié dès qu'un choix est enregistré).
- Vue d'ensemble : tri sur « État » (par gravité), « À valider » et « Vu » ;
  liste « Afficher » (toutes, à regarder, critiques, muettes,
  avertissement, en ligne, à valider), retenue dans le navigateur.
- Réglages : **une seule liste** en Go sert aux onglets et aux cartes
  (mêmes noms, même ordre). Onglets : Notifications, Olvid (si activé),
  Conservation des données, Sauvegardes, Sites, types et groupes,
  Interface, Export / import (devenu une page). Les réglages rangés
  ailleurs sont rappelés sous « Ailleurs dans mirador » avec leur place :
  Configuration et Mises à jour des agents (Machines, avec les onglets de
  Machines), Silences et maintenances (Alertes), Utilisateurs, Sécurité,
  Journal d'audit.

### 21.3 Chemins de certificats venus du serveur : écart assumé **[Décidé, validé par l'utilisateur le 12/11]**

La revue du 11/11 avait décidé : « root ne lit jamais la configuration
distante » (le fichier gardé appartient à l'agent, sans root). Choix de
l'utilisateur le 12/11 : tout gérer depuis l'interface. L'assistant root lit
donc **une seule clé** de ce fichier, avec ces règles :

| Contrôle | Où |
|---|---|
| Fichier ouvert sans suivre de lien (`O_NOFOLLOW`), sans bloquer, fichier ordinaire, 256 Kio au plus ; message d'erreur sans contenu du fichier | assistant root |
| Chemin absolu, sans `..`, `//`, `/./`, ni caractère de contrôle | agent à la réception, serveur à l'enregistrement, assistant root avant lecture |
| Dossiers autorisés : `/etc/`, `/opt/`, `/srv/`, `/var/lib/`, `/usr/local/`, `/usr/share/ca-certificates/` (ajout du 12/11, § 22.4) (pas `/proc`, `/sys`, `/dev`, `/run`, `/tmp`, `/home`, `/root`) | idem |
| Nom en `.pem`, `.crt`, `.cer` ou `.cert` (écrit en toutes lettres) | idem |
| Aucun nom contenant « key » ou « priv » (clé privée), ni dans le motif, ni dans le fichier trouvé, ni dans sa cible réelle | idem + assistant root |
| Cible réelle (liens suivis) dans un dossier autorisé | assistant root |
| 3 jokers au plus, 20 chemins, 100 fichiers examinés par chemin | idem |
| Fichier ouvert sans bloquer (tube, périphérique), fichier ordinaire, 1 Mio au plus | assistant root (aussi pour les chemins locaux) |
| Sortie : chemin, nom (CN), émetteur, dates : rien d'autre du fichier | inchangé |
| Veto local : `MIRADOR_CERTIFICATS_DISTANTS=non` | fichier local, que le serveur ne peut pas changer |

Ce qui reste possible pour un attaquant qui tient le serveur ou le compte
de l'agent : faire lire à root un fichier `*.pem` / `*.crt` d'un dossier
autorisé, et savoir s'il contient un certificat (et lequel). Un certificat
n'est pas un secret. Il ne peut ni lire une clé privée nommée comme telle,
ni `/etc/shadow`, ni bloquer l'assistant.

### 21.4 Coût mesuré (machine de développement, 4 cœurs)

| Mesure | Résultat | Objectif |
|---|---|---|
| Agent, disques + réseau, sans / avec 4 noms retirés | 8,8 / 7,7 µs par passage, 6 allocations (identique) | < 1 % d'un cœur ✅ |
| Assistant root, 20 certificats, chemin local / distant | 0,22 / 0,31 ms toutes les 15 min | ✅ |
| Serveur, classement du bloc d'une machine | 5,4 µs (4,2 avant) | — |
| Serveur, compteur du menu | 1 requête + 1 lecture SQLite par machine ayant une détection, au plus une fois par minute | — |
| Séries en plus | aucune côté agent ; la requête du bloc lit des séries déjà envoyées | ✅ |
| Écritures disque | seulement à l'enregistrement d'un choix | ✅ |

### 21.5 Modèle de menaces

| Menace | Parade |
|---|---|
| Serveur compromis qui fait lire un fichier sensible à root | règles du § 21.3 ; veto local |
| Compte de l'agent compromis qui modifie le fichier gardé | même chose : root revérifie chaque chemin ; lien symbolique refusé |
| Session volée qui retire un disque ou un certificat (alerte masquée) | code 2FA à chaque enregistrement ; ligne d'audit |
| Nom piégé (XSS) dans un disque, un montage, un CN | échappé par `html/template` ; noms vérifiés à l'entrée |
| Ancien agent cassé par une clé inconnue | clés retirées pour lui selon ses capacités (testé avec 0.2.12) |
| Formulaire géant | 600 éléments au plus par envoi, 20 chemins ajoutés |

## 22. Retours du 12/11 : temps réel, paquets, certificats, filtres **[Validé le 16/11]**

Retours après l'essai de la partie 5 quater (§ 21) et réponses du 12/11
(« configuration en temps réel : oui », « logs 1 à 2 s », « métriques 30 s
réglables par machine », « paquets : vue d'ensemble, en-tête, alerte »).

### 22.1 Configuration en temps réel

| Élément | Choix | Raison / coût |
|---|---|---|
| Principe | l'agent garde sa demande de configuration ouverte (`X-Mirador-Attendre: 40`) ; le serveur répond dès que la configuration de la machine change, sur « Actualiser », ou au bout de 45 s au plus | l'agent n'ouvre toujours aucun port ; changements appliqués en 1 à 2 s au lieu de 5 min |
| Serveur | signal en mémoire réveillé par `DefinirConfig` (et donc `ModifierConfig`) ; la place de décodage de l'ingestion est rendue pendant l'attente ; 45 s < délai d'écriture (60 s) du serveur et de nginx | une goroutine et une connexion TLS par machine (quelques dizaines de Ko) ; aucune requête en base pendant l'attente |
| Compatibilité | le serveur l'annonce (`X-Mirador-Attente: 1`) ; sans cette réponse (ancien serveur), l'agent garde le rythme de 5 min | pas de boucle rapide contre un ancien serveur |
| Agent | une demande au plus toutes les 2 s | protège le serveur si une réponse revient tout de suite |
| Commande en ligne (`mirador-server config`, autre processus) | pas de signal : appliquée à la fin de l'attente en cours (45 s au plus) | — |

Un changement de configuration fait toujours redémarrer l'agent par systemd
(choix de l'utilisateur du 12/11 : pas de relance « sur place ») ; plusieurs
choix enregistrés d'affilée peuvent donc déclencher une règle de type
« service qui redémarre en boucle ».

### 22.2 « Actualiser » et assistant root

| Élément | Choix |
|---|---|
| Bouton « Actualiser » (fiche machine, bloc « À surveiller », admin) | rien n'est modifié (pas de code 2FA) ; numéro de demande en mémoire, réveille l'agent en attente |
| Agent | à la demande, touche `/var/lib/mirador-agent/actualiser-racine` (une fois par minute au plus) |
| Script d'installation | unité `mirador-agent-root.path` (`PathModified`, `TriggerLimitIntervalSec=60`, `TriggerLimitBurst=3`) qui lance `mirador-agent-root.service` ; à poser en relançant le script une fois |
| Menace | un agent compromis peut seulement déclencher des passages de l'assistant (même programme, mêmes règles) ; systemd coupe au-delà de 3 par minute, le minuteur de 15 min reste |
| Version de l'assistant | l'agent envoie `mirador_agent_root_info{version}` ; la fiche signale un assistant plus ancien que l'agent, avec la commande de réinstallation (l'assistant n'est jamais mis à jour automatiquement) |
| Chemins de certificats ajoutés | compte rendu par chemin (`mirador_agent_certificats_chemin_fichiers` / `_lus`) : lu, aucun fichier, aucun certificat lisible, pas encore lu, assistant trop ancien |

### 22.3 Paquets, logs, métriques, filtres

- Paquets (`apt_upgrades_pending`, `apt_upgrades_security_pending`,
  `node_reboot_required`) : colonne « Mises à jour » de la vue d'ensemble
  (tri, filtre « Mises à jour en attente »), en-tête de la fiche machine,
  règle mirador `MisesAJourSecuriteEnAttente` (sécurité en attente depuis
  3 jours, avertissement).
- Logs : lots toutes les 2 s au lieu de 5 (un lot vide n'envoie rien).
- Métriques : 30 s par défaut ; intervalle affiché dans la fiche avec un
  lien vers son réglage par machine (10 s à 5 min).
- « Alertes en cours » : tri par colonne et filtres gravité + texte.
- Service ignoré : retiré tout de suite de « à valider ».
- Réglages : barre d'onglets retirée de la page d'accueil des réglages.
- Code 2FA des actions sensibles : nom d'utilisateur caché pour le
  remplissage par Vaultwarden.

### 22.4 Chemins de certificats : raison précise, certificats d'autorités **[Fait, demande du 12/11]**

Constat : `/etc/ssl/certs/GlobalSign_ECC_Root_CA_-_R4.pem` ajouté dans
l'interface donnait « 1 fichier trouvé, aucun certificat lisible (clé
privée, lien hors dossier autorisé, autre format) ». C'est un lien vers
`/usr/share/ca-certificates/mozilla/…`, hors des dossiers autorisés.

- Raison précise par fichier écarté : nom de clé privée, lien vers un
  dossier non autorisé (ou lien cassé), pas un certificat lisible, déjà lu
  par un autre chemin. Assistant root : compteurs dans `root.json` ; agent :
  `mirador_agent_certificats_chemin_ecartes{chemin, raison}` ; interface :
  « aucun lu : lien vers un dossier non autorisé (1) ».
- `/usr/share/ca-certificates/` ajouté aux dossiers autorisés (une seule
  liste pour le serveur, l'agent et l'assistant root) : certificats publics
  des autorités, cibles des liens de `/etc/ssl/certs`. Le reste de
  `/usr/share` reste refusé. Risque : nul (fichiers publics, lecture seule,
  mêmes contrôles de nom et de format).

### 22.5 Assistant root : vraie version requise, mise à jour signée par lui-même **[Fait, demande du 12/11 « a et b, avec une sécurité »]**

Constat : « Assistant root en 0.2.15, agent en 0.2.17 » affiché alors que
l'assistant n'avait pas changé (0.2.16 et 0.2.17 ne touchaient que le
serveur) ; et l'assistant ne se mettait à jour qu'en relançant le script.

**a. Fausse alerte** : l'assistant écrit un numéro de comportement
(`FormatAssistant`, 2 aujourd'hui) dans `root.json`, qui ne change que
lorsque l'assistant change. L'agent envoie `mirador_agent_root_a_jour`
(1 si le numéro suffit) ; l'interface n'alerte que sur 0 (agents plus
anciens : comparaison des versions, comme avant).

**b. Mise à jour par lui-même** : à chacun de ses passages (15 min, ou
« Actualiser »), l'assistant root peut se remplacer par la version de
l'agent en service.

| Sécurité | Comment |
|---|---|
| Accord local | seulement avec `MIRADOR_MAJ_AUTO=oui` ; `MIRADOR_MAJ_RACINE=non` (ou `--sans-maj-racine` à l'installation) l'interdit ; fichier `agent.conf` appartenant à root, que ni l'agent ni le serveur ne peuvent changer |
| Version déjà éprouvée | seulement la version en service de l'agent, une fois **confirmée** (plus de `essai.json`) : vérifiée, testée, et a tourné |
| Jamais de retour arrière | version strictement plus récente que l'assistant, même signée « retour autorisé » |
| Signature revérifiée par root | manifeste gardé par l'agent à côté du binaire (`mirador-agent-X.manifeste.json`), signature Ed25519 vérifiée avec la clé du fichier root `/etc/mirador-agent/cles-publiques.txt` (droits revérifiés) ; architecture vérifiée |
| Fichiers de l'agent non fiables | nom du lien `current` vérifié, fichiers ouverts sans suivre de lien et sans bloquer, taille bornée ; empreinte et taille vérifiées sur les octets lus, puis ces octets-là écrits |
| Remplacement sûr | seulement dans `/usr/local/lib/mirador-agent/` (seul dossier en écriture ajouté à l'unité root) ; fichier `.nouveau` puis renommage atomique ; ancienne version gardée (`.precedent`) |
| Traces | message dans le journal de `mirador-agent-root` ; refus écrit dans `root.json` (erreurs de l'assistant) |

Risque accepté (expliqué à l'utilisateur) : avec la clé de signature (secret
GitHub), un attaquant pourrait faire installer son programme **en root**
(avant : seulement sous l'identité de l'agent). La protection reste la
clé : environnement GitHub limité aux tags, 2FA du compte. Le refus local
`MIRADOR_MAJ_RACINE=non` reste possible machine par machine.

Mise en route : relancer le script une fois (assistant au format 2 et
dossier en écriture dans l'unité) ; ensuite, l'assistant suit l'agent seul.
La version actuelle de l'agent (installée avant ce changement) n'a pas de
manifeste gardé : l'assistant attend la version suivante.

Correction du 13/11 : le nettoyage qui suit la confirmation d'une version
effaçait aussi son manifeste (0.2.18 et 0.2.19 touchées : l'assistant
attendait sans rien dire). Corrigé en 0.2.20 ; un manifeste absent est
maintenant écrit dans le journal de l'assistant. Comme c'est la nouvelle
version qui confirme (et donc nettoie), la 0.2.20 garde son propre
manifeste : l'assistant la suit dès qu'elle est confirmée.


### 22.6 Versions de l'agent gardées sur le serveur **[Validé le 16/11 — mesure du 13/11]**

Constat (mesure réelle de 18 h 40, `PROGRES.md`) : dossier `versions` à
166 Mo (12 versions × amd64 + arm64), recopié dans chaque sauvegarde
(8 Ko → 19 Mo → 51 Mo en 3 jours ; ~1 Go avec 14 jours gardés).

| Règle | Pourquoi |
|---|---|
| Gardées : cible globale, cibles propres, version en service et à l'essai sur chaque machine (sauf refusées) | jamais retirer ce qu'une machine utilise ou va télécharger |
| + les **2** plus récentes (numéro, pas date d'import ; réglable de 1 à 10 dans Mises à jour, demande du 13/11) | retour arrière rapide sans réimport |
| + celles importées depuis **moins de 24 h** | le temps d'en faire la cible (retour arrière vers une ancienne) |
| Seulement les architectures du parc (toutes si aucune machine) | arm64 inutile ici : la moitié de la place |
| Purge 2 min après le démarrage, puis toutes les 24 h ; fichiers orphelins (`.tmp`, sans ligne en base) effacés | coût : quelques requêtes SQL par jour |
| Import : architectures du parc seulement, case « toutes les architectures » | ne pas télécharger ce qui serait purgé |
| Bouton « Supprimer » (2FA), refusé pour une version en service ; audit `version_supprimee` | tout est réimportable depuis GitHub (signé) |

Une machine d'une architecture absente s'installe avec le binaire intégré à
l'image du serveur (`binaireInstallation`), puis on importe sa version.
Effet attendu ici : versions ~30 Mo (≈ 4 versions amd64), archive de
sauvegarde ~15 Mo au lieu de 51 Mo.

Menaces : un attaquant connecté en admin peut supprimer des versions →
2FA, audit, versions en service protégées, réimport possible ; la purge
lit seulement la base (aucun chemin venu de l'extérieur : noms fabriqués
par `nomBinaire`, fichiers orphelins filtrés par une expression stricte,
fichiers ordinaires seulement).
---

## 23. Étape 6 — sources sans agent et `mirador-collector` **[Décidé le 13/11 ; code après validation de l'étape 5]**

Rien n'est codé. Ce brouillon reprend ce qui est déjà décidé (§ 4.4, § 5.2,
§ 5.3, § 5.3.1, § 11.2) et propose le découpage, les choix techniques et le
modèle de menaces. Les points marqués **[Question]** attendent une réponse.

### 23.1 Ce qui existe déjà et sera réutilisé

| Brique | Reprise pour le collecteur |
|---|---|
| enrôlement, token haché, approbation | même chemin, type « collecteur » |
| configuration distante typée (long-poll, ETag) | même chemin, schéma propre au collecteur |
| envoi métriques (remote write) et logs (JSON + zstd) | même code (`internal/agent/envoi`, `remotewrite`) |
| mise à jour signée, essai, retour arrière | même code (`majagent`), binaire `mirador-collector-*` |
| secrets chiffrés au repos, jamais ré-affichés | même paquet (`internal/server/secrets`) |
| règles importées (37 « données attendues à l'étape 6 ») | rien à refaire si les noms de métriques sont les mêmes qu'aujourd'hui |

### 23.2 Découpage proposé (chaque partie marche seule)

| Partie | Contenu | Pourquoi dans cet ordre |
|---|---|---|
| 1 | Serveur : entrée InfluxDB v2 (`POST /api/v2/write`, `GET /health`) pour Proxmox et Telegraf (OPNsense) | aucun binaire nouveau ; supprime déjà un usage de VictoriaMetrics |
| 2 | `mirador-collector` : squelette, enrôlement, configuration, mise à jour, page « Collecteurs » | socle des parties 3 à 5 |
| 3 | Syslog TLS (écoute LAN) | remplace la partie la plus exposée d'Alloy |
| 4 | SNMP v3 (Synology) et sondes de certificats distants | sorties seulement |
| 5 | UniFi (métriques et événements) | dépend de la question 3 |
| 6 | Mesures, comparaison avec Alloy pendant quelques jours, puis retrait d'Alloy **sur validation** | critère de fin d'étape (§ 13) |

### 23.3 Choix techniques proposés (coût RAM / CPU / disque)

- **Entrée InfluxDB** : lecteur du *line protocol* écrit à la main (format
  simple), bornes strictes (taille du corps, nombre de champs, longueur des
  noms), fuzzing. Noms produits `mesure_champ` + tags en étiquettes, comme
  VictoriaMetrics aujourd'hui. Coût : quelques centaines de lignes, aucune
  dépendance. Token `Authorization: Token …` accepté en plus de `Bearer`.
- **Syslog** : TLS 1.2 minimum, trame RFC 5425 (longueur en tête) et, par
  compatibilité, une ligne par message ; formats RFC 5424 et RFC 3164 ; lecteur
  écrit à la main, fuzzing. Limites : 8 Kio par message, 32 connexions,
  connexion fermée après 5 min sans rien, 500 lignes/s par émetteur (rafale
  1000), `filterlog` jeté par défaut. Tampon borné en mémoire (pas de disque) :
  au-delà, les lignes sont comptées comme perdues. Coût visé : < 5 Mio pour
  ~0,6 ligne/s en moyenne (52 500 lignes/jour aujourd'hui).
- **SNMP v3** : bibliothèque `gosnmp` (BSD-2-Clause, compatible GPL-3.0). Écrire
  soi-même la sécurité SNMP v3 (USM) serait risqué. Seulement GET/WALK, en
  lecture, sur une liste d'OID **figée dans le code** par préréglage
  (Synology, interfaces, système), avec les mêmes noms de métriques que
  `snmp_exporter` aujourd'hui. Pas de fichier MIB à charger.
- **Sondes de certificats** : connexion TLS, lecture du certificat sans le
  valider, mêmes noms qu'aujourd'hui (`ssl_cert_not_after_timestamp_seconds`,
  `probe_success`). Aucune dépendance.
- **UniFi** : voir **[Question 3]**. Lecture seule de l'API du contrôleur.
- **Proxmox, SMART** : déjà couvert par `mirador-agent` + assistant root si
  l'agent est installé sur les Proxmox (plus besoin de `smartctl_exporter`).
- **Objectifs du collecteur** (proposés) : < 40 Mio de RAM, < 1 % d'un cœur
  en moyenne, aucune écriture disque en régime normal (sauf le cache de
  configuration). Référence à mesurer : Alloy + unpoller sur le collecteur
  actuel (LXC, 512 Mo conseillés).

### 23.4 Modèle de menaces de l'étape 6

| Menace | Conséquence | Parade |
|---|---|---|
| Émetteur syslog inconnu sur le LAN | fausses lignes, saturation | liste d'IP émettrices avec rôle, TLS obligatoire, limites par émetteur et globales, lignes refusées comptées par motif |
| Message syslog piégé | plantage, XSS dans l'interface, CPU | lecteur borné et testé par fuzzing ; échappement à l'affichage (déjà en place) ; pas d'expression régulière fournie de l'extérieur |
| Écoute détournée vers Internet | port ouvert au monde | adresse d'écoute choisie parmi les adresses **privées** déclarées par le collecteur ; jamais `0.0.0.0` ni une adresse publique ; refus au démarrage sinon |
| Corps InfluxDB énorme ou piégé | mémoire, CPU du serveur | taille du corps bornée, lecture en flux, fuzzing, token par équipement, quotas d'ingestion existants |
| Secrets SNMP / UniFi volés | lecture des équipements | comptes en **lecture seule** ; chiffrés sur le serveur ; fichier cache `0600` sur le collecteur ; jamais dans les logs ni ré-affichés |
| Serveur compromis | collecteur détourné | config typée sans commande ; tests limités aux cibles déjà configurées (§ 5.3.1) ; mises à jour signées hors serveur |
| Contrôleur UniFi au certificat auto-signé | interception | vérification du certificat activée par défaut ; sinon empreinte du certificat épinglée dans la configuration |
| Collecteur compromis | faux syslog, accès aux équipements | utilisateur dédié, systemd strict, `CAP_NET_BIND_SERVICE` seulement si port < 1024 (6514 n'en a pas besoin), aucun accès Docker ni root |

### 23.5 Questions à l'utilisateur (5 au plus)

1. **[Question 1]** Proxmox et OPNsense envoient-ils **directement** au serveur
   (comme aujourd'hui vers VictoriaMetrics), ou via le collecteur ? Proposé :
   directement (rien à coder côté collecteur).
2. **[Question 2]** Certificat du syslog : (a) obtenu par le collecteur
   (ACME, défi DNS) ou (b) certbot garde la main, le collecteur relit le
   fichier quand il change ? Proposé : (b) (moins de code, rien de nouveau à
   protéger).
3. **[Question 3]** UniFi : (a) garder unpoller au début et le lire en local,
   ou (b) client Go natif tout de suite (unpoller retiré, RAM en moins, plus de
   code) ? Proposé : (a) puis (b) une fois le reste validé.
4. **[Question 4]** Ordre des parties (§ 23.2) : d'accord pour commencer par
   l'entrée InfluxDB côté serveur ?
5. **[Question 5]** Mesure de référence : coller la consommation d'Alloy et
   d'unpoller sur le collecteur actuel (commandes dans `PROGRES.md`).

### 23.6 Réponses du 13/11 et conséquences

| # | Réponse | Conséquence proposée |
|---|---|---|
| 1 | Proxmox : agent seul, sans le flux InfluxDB, si possible ; OPNsense : pas le choix | **Proxmox par l'agent** (§ 23.7) ; entrée InfluxDB gardée pour **OPNsense seul** (Telegraf) |
| 2 | (a), avec le renouvellement géré dans l'interface | certificat du syslog obtenu par ACME, renouvelé automatiquement, état et bouton « Renouveler » dans l'interface (§ 23.8) |
| 3 | (b) | client UniFi natif dans le collecteur, unpoller retiré |
| 4 | voir 1 | nouvel ordre (§ 23.9) |
| 5 | mesure du collecteur actuel | Alloy : 155 Mo résidents (179 Mo pour systemd), 0,86 % d'un cœur en moyenne (256 s de CPU en 8 h 13) ; unpoller : 26 Mo ; **référence : ~180 Mo** pour < 40 Mio visés |

### 23.7 Proxmox par l'agent, sans metric server **[Décidé, réponse du 13/11]**

Ce que le metric server donne aujourd'hui, et d'où l'agent peut le lire, sans
`pvesh`, sans API, sans token dans Proxmox (écarté au § 12 : `pvesh` lancé par
l'agent) :

| Donnée | Source lue par l'agent | Coût |
|---|---|---|
| nœud : CPU, load, mémoire, swap, réseau, disques | déjà collecté (comme toute machine) | 0 |
| ARC ZFS, état des pools | `/proc/spl/kstat/zfs/` (déjà lu pour l'état des pools) | quelques fichiers |
| invités : CPU, mémoire, I/O disque, PSI | cgroups v2 : `/sys/fs/cgroup/qemu.slice/<id>.scope/`, `/sys/fs/cgroup/lxc/<id>/` (lisibles sans root) | ~5 petits fichiers par invité, toutes les 30 s |
| invités : réseau | interfaces `tap<id>i<n>` (VM) et `veth<id>i<n>` (LXC), déjà collectées | 0 |
| invités : liste, nom, en marche ou arrêté | `/etc/pve/.vmlist` et ligne `name:`/`hostname:` des fichiers de `/etc/pve/` : réservés à root → **assistant root** (lecture seule, chemins figés) | 1 lecture / 15 min |
| stockages : occupation | systèmes de fichiers déjà collectés ; pools ZFS par kstat | 0 |

Limites (dites à l'avance) :
- mémoire d'une VM = mémoire prise par son processus QEMU côté hôte, pas
  la mémoire vue de l'intérieur (le metric server ne la donne qu'avec le
  ballon ou l'agent invité) ;
- place libre dans le disque d'une VM : seulement si l'agent mirador tourne
  dans la VM (cas normal ici).

Conséquences : le tableau « Proxmox » (31 panneaux) et les règles qui lisent
le metric server sont réécrits avec les nouveaux noms
(`mirador_pve_invite_*{id, nom, type}`) ; `ProxmoxMuet` devient l'`AgentMuet`
du nœud. Aucun port, aucun token ajouté sur Proxmox. Le metric server reste
utilisable pendant la comparaison.

#### 23.7.1 Partie 1a faite (13/11) : collecte **[Fait, à tester sur un nœud]**

- Agent (`collect/proxmox.go`), lancé seulement si `qemu.slice` ou `lxc`
  existe dans les cgroups : `mirador_pve_invite_en_marche`,
  `_cpu_secondes_total`, `_memoire_octets` (sans le cache inactif, comme
  `docker stats`), `_disque_lus_octets_total`, `_disque_ecrits_octets_total`,
  `_pression_secondes_total{ressource,niveau}`, `_reseau_recus_octets_total`
  et `_reseau_envoyes_octets_total` (vus de l'invité), étiquettes `id`,
  `type` (`qemu`, `lxc`).
- Disques des **VM** : Proxmox n'active pas le contrôleur `io` pour
  `qemu.slice` (constaté sur Proxmox 9.2 : pas d'`io.stat`). L'agent lit
  alors les compteurs des volumes de la VM, vus comme disques du nœud
  (`/sys/block/<dev>/stat`, lisibles sans root) : ZFS par les liens
  `/dev/zvol/<pool>/…/vm-<id>-disk-<n>` → `zdN`, LVM par
  `/sys/block/dm-N/dm/name` (`<vg>-vm--<id>--disk--<n>`) ; partitions et
  modèles ignorés ; table refaite toutes les 10 collectes. LXC : `io.stat`
  du cgroup quand il existe.
- Disques **en fichier** (qcow2 sur un stockage « dossier », cas réel du
  13/11) : ni `io.stat` ni volume. **[Décidé, réponse du 13/11 : choix 1,
  rythme réglable dans l'interface]** L'assistant root lit
  `/proc/<pid>/io` (`read_bytes`, `write_bytes`) des processus du cgroup de
  chaque VM (root seulement). Réglage « Disques des VM Proxmox »
  (`proxmox_disques`, 1 à 15 min, défaut 5 min, capacité d'agent
  `proxmox`) : l'agent écrit « disques » dans le fichier surveillé par
  `mirador-agent-root.path` ; l'assistant fait alors un passage **léger**
  (disques des VM seulement, le reste repris du dernier passage complet
  de moins de 20 min ; contenu non fiable qui ne peut que réduire le
  travail, demande vieille de plus d'une minute ignorée). Valeurs
  envoyées sous les mêmes noms (`mirador_pve_invite_disque_*`), mises à
  jour au rythme réglé : courbes en moyenne sur 2 × ce rythme.
  Priorité : `io.stat` > volumes ZFS/LVM > assistant root.
  Constaté le 13/11 : lecture refusée (« permission denied »). Le noyau ne
  montre `/proc/<pid>/io` d'un processus root qu'à un appelant du même
  **groupe** (ou avec `CAP_SYS_PTRACE`) ; l'assistant tournait dans le
  groupe `mirador-agent`. Corrigé sans droit en plus : unité de
  l'assistant en `Group=root`, et `/run/mirador-agent` créé par
  `/etc/tmpfiles.d/mirador-agent.conf` en `2750 root:mirador-agent`
  (bit setgid : `root.json` garde le groupe de l'agent). Prend effet
  en relançant le script une fois.
  **Pas suffisant** (vérifié le 13/11 avec `setpriv --bounding-set=-sys_ptrace`) :
  QEMU est protégé par le noyau (pas « inspectable »), même root a besoin
  de `CAP_SYS_PTRACE`. **[Décidé, réponse du 13/11]** `CAP_SYS_PTRACE`
  ajouté au jeu de droits de l'unité de l'assistant root (0.2.25). Risque :
  l'assistant pourrait inspecter tout processus ; il a déjà
  `CAP_SYS_ADMIN` (plus large) et son code ne lit que `/proc/<pid>/io` des
  processus du cgroup de chaque VM (pid numérique lu dans le cgroup).
  Alternative écartée : pas de disque par VM pour les disques qcow2.
  Coût : un passage léger ≈ lancement du programme (~30 ms de CPU) ; à
  1 min, ~0,05 % d'un cœur.
- Assistant root (`racine/proxmox.go`) : `/etc/pve/.vmlist` + configuration
  courante de chaque invité de CE nœud (nom, mémoire, cœurs × sockets ; les
  instantanés et toutes les autres clés sont ignorés), fichiers lus sans
  suivre de lien et bornés. L'agent envoie `mirador_pve_invite_info{id,type,
  nom,noeud}`, `_memoire_max_octets`, `_coeurs`. Invité arrêté :
  `info` présent, `en_marche` absent.
- Assistant au format 3 ; exigé seulement sur un nœud Proxmox
  (`FormatRequis`) : pas d'alerte « trop ancien » ailleurs.
- Coût mesuré (30 invités, banc d'essai) : 0,83 ms par cycle de 30 s
  (~0,003 % d'un cœur), ~68 Ko de mémoire temporaire par cycle (ouverture
  des fichiers), chemins gardés en cache ; assistant : quelques fichiers
  de /etc/pve toutes les 15 min. Aucune écriture disque.
- Menaces : noms d'invités venus de /etc/pve (écrits par un admin Proxmox)
  → format strict (sinon non gardé) et échappement à l'affichage ; lien à
  la place d'un fichier de configuration → refusé ; .vmlist énorme ou
  abîmé → borné, erreur dans `root.json` ; aucune clé sensible lue
  (mot de passe cloud-init, `args`).
- Total disque de toutes les VM : `mirador_pve_vms_disque_lus_octets_total`,
  `_ecrits_` (`qemu.slice/io.stat`, toutes les 30 s).

#### 23.7.2 Partie 1b faite (13/11) : tableau et règles **[Validé le 16/11]**

- Tableau « Proxmox VE » réécrit (même nom `proxmox` : un tableau installé
  sans modification suit tout seul ; modifié : « Rétablir ») : vue
  d'ensemble (nœuds, VM et LXC en marche, invités arrêtés, uptime), nœuds
  (`node_*` de l'agent), disque de toutes les VM, inventaire des invités
  (état, CPU en % des cœurs alloués, mémoire, mémoire configurée, cœurs),
  CPU / mémoire / disque (moyenne 15 min) / réseau / pression par invité,
  stockage (systèmes de fichiers, pools ZFS), matériel (températures,
  SMART de l'assistant root), services systemd. Nom de l'invité joint par
  `* on(instance, id) group_left(nom) mirador_pve_invite_info`.
  Testé sur des données simulées (`tableau_proxmox_test.go`).
- 3 règles fournies (groupe `proxmox`, posées au démarrage suivant) :
  `ProxmoxInviteCpuSature` (> 95 % des cœurs, 15 min),
  `ProxmoxConteneurMemoireSaturee` (LXC seulement, > 95 % de la mémoire
  configurée, 15 min : pour une VM, la mémoire vue de l'hôte ne dit rien
  du manque de mémoire dans l'invité), `ProxmoxListeInvitesIndisponible`
  (invités en marche sans liste de l'assistant root, 30 min).
- Règle importée `ProxmoxMuet` (lit le metric server) : à désactiver dans
  « Règles » quand le metric server est coupé ; la panne d'un nœud est
  alors couverte par `AgentMuet`.

### 23.8 Certificat du syslog par ACME, géré dans l'interface **[Décidé, réponse du 13/11]**

- Protocole ACME avec `golang.org/x/crypto/acme` (déjà dans les
  dépendances : rien de nouveau à embarquer), défi DNS-01 chez deSEC (un appel
  HTTPS simple, écrit à la main).
- **La clé privée TLS ne quitte jamais le collecteur** : il la crée et envoie
  seulement une demande de certificat (CSR) au serveur.
- **Le serveur fait la démarche ACME** (le VPS sort déjà sur Internet ; le
  jeton deSEC, secret chiffré, reste sur le serveur et n'est jamais envoyé au
  collecteur) puis renvoie le certificat dans la configuration du collecteur.
  Collecteur compromis : ni jeton deSEC ni compte ACME à voler.
- Jeton deSEC limité à l'enregistrement `_acme-challenge` du nom du collecteur
  (règle de jeton deSEC), saisi une fois dans l'interface.
- Interface : nom du certificat, échéance, dernier renouvellement et son
  résultat, bouton « Renouveler maintenant » (2FA), renouvellement
  automatique 30 jours avant l'échéance, alerte si échec ou si moins de 14 jours.
- Le collecteur recharge le certificat sans couper les connexions en cours.

### 23.9 Ordre **[Décidé, 13/11]** (remplace § 23.2)

| Partie | Contenu |
|---|---|
| 1 | Proxmox dans l'agent (cgroups, assistant root pour la liste des invités), tableau et règles réécrits |
| 2 | Serveur : entrée InfluxDB pour OPNsense (Telegraf) — **fait le 14/11** (§ 23.10) |
| 3 | `mirador-collector` : squelette, enrôlement, configuration, mise à jour, page « Collecteurs » — **fait le 14/11** (§ 23.13) |
| 4 | Syslog TLS + certificat ACME géré dans l'interface — **fait le 14/11** (§ 23.14) |
| 5 | SNMP v3 (Synology) et sondes de certificats — **fait le 14/11** (§ 23.15) |
| 6 | Client UniFi natif (unpoller retiré) — **fait le 14/11** (§ 23.16) |
| 7 | Mesures, comparaison avec Alloy, retrait d'Alloy sur validation |

### 23.10 Partie 2 faite (14/11) : entrée InfluxDB v2 **[Fait, à tester avec OPNsense]**

- Adresse : `POST /api/agent/v1/influx/api/v2/write` (Telegraf ajoute
  `/api/v2/write` à l'URL donnée), `GET …/influx/health` et `…/ping` sans
  token (réponse fixe). Sous `/api/agent/` : même bloc nginx que les agents.
- Accueil identique aux agents : token par machine (`Token …` d'InfluxDB
  accepté en plus de `Bearer …`), adresses autorisées, limites par adresse
  et par machine, quotas de séries, nom imposé (`instance`) ; étiquette
  `host` de Telegraf gardée (règles et tableau actuels inchangés).
- Lecteur du *line protocol* écrit à la main (`ingestion/influx.go`) :
  échappements, textes ignorés, booléens 1/0, entiers `i` et `u`,
  précision `ns`/`us`/`ms`/`s`, gzip ; noms `mesure_champ` nettoyés comme
  VictoriaMetrics. Ligne invalide : ignorée et comptée ; aucune ligne
  valable : 400 ; au-delà de 4 Mio décompressés, 20 000 séries ou
  200 000 points : 413.
- Création depuis l'interface (demande du 14/11) : Machines › « Équipement
  sans agent » : machine approuvée tout de suite, adresses autorisées,
  site / type / groupe, token affiché une seule fois avec les réglages de
  Telegraf ; refusé pour un nom existant (le token d'une machine en
  service n'est jamais remplacé par ce formulaire) ; code 2FA, audit
  `token_manuel`.
- Coût mesuré : pires cas de 4 Mio (champs, tags, lignes, guillemets,
  antislash) traités en 4 à 120 ms ; un envoi normal d'OPNsense (~300
  séries toutes les 30 s) : négligeable. Aucune dépendance ajoutée.
- Menaces : corps piégé (bornes ci-dessus, fuzzing `FuzzDecoderInflux` en
  CI), étiquettes réservées (`__…`) refusées, valeurs non UTF-8 refusées,
  NaN / infini refusés ; `/health` sans token ne dit rien (texte fixe) et
  passe par la limite par adresse ; token d'OPNsense volé : mêmes parades
  que pour un agent (adresses autorisées, révocation).

### 23.11 Page Logs : listes déroulantes (demande du 14/11) **[Validé le 16/11]**

- Chaque filtre (Machine, Source, Niveau, Unité, Conteneur, Site, Type,
  Groupe) devient une liste « (tous) + valeurs » ; la valeur choisie y est
  toujours.
- Machines, sites, types et groupes : base (machines, Réglages › Sites,
  types et groupes). Niveaux : les 8 niveaux syslog + ceux vus.
- Source, niveau, unité, conteneur : valeurs **vues dans les lignes
  reçues** par le moteur de logs, gardées en mémoire (500 par champ au
  plus, les plus anciennes oubliées). Coût : 4 recherches dans une table
  par ligne reçue (~16 lignes/s), quelques Ko de mémoire. La liste
  repart vide au redémarrage du serveur et se remplit au fil des lignes
  (pas de relecture du disque).

### 23.12 Message « nouvelle adresse » répété (correction du 14/11) **[Fait]**

Les adresses déjà connues d'un compte n'étaient gardées qu'en mémoire :
après chaque redémarrage du serveur (5 mises à jour le 13/11), la
connexion suivante redonnait le message. Elles sont maintenant en base
(table `adresses_connues`, migration 0014 : compte, adresse ou /64 IPv6,
dernière connexion). Une adresse non revue depuis 30 jours redevient
« nouvelle » et est effacée. Si la base ne répond pas, la mémoire sert
(comme avant). Le verrouillage des comptes n'est pas changé (mémoire).
Coût : une lecture et une écriture SQLite par connexion réussie.

### 23.13 Partie 3 faite (14/11) : `mirador-collector`, le squelette **[Fait, à tester sur le LAN]**

Choix faits sans question (dans la ligne des § 23.3 à 23.9) :

- **Binaire séparé** `mirador-collector` (l'agent n'ouvre jamais de port),
  qui **réutilise** le code de l'agent : fichier de configuration (mêmes
  clés `MIRADOR_*`, valeurs par défaut propres : `DefautCollecteur`),
  enrôlement, configuration distante (long-poll, ETag), file et envoi
  remote write, mise à jour signée avec essai et retour arrière. Il ne
  relève pas la machine où il tourne (un mirador-agent s'en charge si
  besoin) : pas de systemd, de journal, de Docker ni d'assistant root.
- **Produit signé** : le manifeste porte `produit` (`mirador-collector`) et
  le nom du produit est la première ligne du message signé. Un binaire de
  l'agent ne peut pas être installé comme collecteur, ni l'inverse. Les
  manifestes de l'agent restent **sans** ce champ (les agents déjà
  installés savent les lire). `mirador-release signer -produit
  mirador-collector …` ; la CI signe et publie les deux produits à chaque
  tag ; l'import GitHub prend le collecteur s'il est publié.
- **Serveur** : binaires rangés par produit (migration 0019 : table
  `versions_binaires`, reprise de `versions_agent`) ; un collecteur reçoit
  le manifeste et le binaire de `mirador-collector` pour la version cible
  (globale ou propre), un agent ceux de `mirador-agent`. Installation :
  `…/install/collecteur` (script public) et `…/install/binary?produit=
  mirador-collector` (avec le jeton) ; binaires du collecteur embarqués
  dans l'image du serveur.
- **Type choisi au jeton** : « Ajouter une machine » › Machine : *Agent* ou
  *Collecteur du LAN* ; la machine créée à l'enrôlement prend le type du
  jeton, jamais celui qu'elle annoncerait.
- **Équipements rattachés** (table `equipements_collecteur`, un équipement
  → un collecteur) : page du collecteur (« Rattacher », « Détacher »),
  page de l'équipement (« Relevé par »), « Équipement sans agent » ›
  *Relevé par* un collecteur (pas de token). La liste est posée par le
  serveur dans la clé `collecteur.equipements` de la configuration du
  collecteur (une liste saisie à la main est remplacée), envoyée seulement
  au binaire qui annonce la capacité `collecteur`.
- **Contrôle à l'arrivée** : un collecteur ne peut envoyer que pour
  lui-même et ses équipements rattachés (approuvés). Série d'une autre
  `instance` : refusée et comptée (`SeriesHorsParc`, avertissement dans le
  journal). Site, type et groupe : ceux de la **fiche de l'équipement**.
  Étiquette `collecteur` = nom du collecteur (sourdine « collecteur muet »
  déjà en place). Logs : hôte rattaché gardé, hôte inconnu rangé sous le
  nom du collecteur (champ `hote_annonce`). Les équipements relevés sont
  notés « vus » à chaque donnée reçue (sans adresse).
- **Mesures propres** : `mirador_collecteur_info{version}`,
  `mirador_collecteur_equipements`, et les métriques internes de l'agent
  (mêmes noms), `job="mirador-collector"`.
- **Installation** : `mirador-collector-install.sh` (utilisateur dédié
  sans droits, `/etc/mirador-collector`, `/var/lib/mirador-collector`,
  unité systemd durcie sans aucun droit particulier, `MemoryMax=120M`,
  `GOMEMLIMIT=35MiB`, retour arrière automatique).

**Coût mesuré** (binaire réel, serveur injoignable, 40 s) : **12,5 Mo
résidents** (4,5 Mo de mémoire propre), moins de 10 ms de CPU (~0 %),
binaire 7,7 Mo. Objectif < 40 Mio : ✅ (référence actuelle : Alloy +
unpoller ≈ 180 Mo). Serveur : une lecture SQL par collecteur toutes les
30 s (liste en cache), une table de plus.

**Menaces** (complète § 23.4) :
- Collecteur compromis : ne peut parler que pour ses équipements
  (contrôle serveur, liste en base, rattachement réservé aux admins avec
  code 2FA et audit) ; ses logs d'hôtes inconnus restent sous son nom.
- Serveur compromis : peut changer la liste des équipements (n'élargit que
  ce que le serveur accepte lui-même), jamais faire exécuter quoi que ce
  soit ; mises à jour signées hors serveur, produit vérifié.
- Mauvais binaire poussé : produit dans le message signé → refusé.
- Agent qui s'annoncerait collecteur : le type vient du jeton créé par
  l'admin ; la capacité seule n'ouvre que la clé `collecteur` de sa
  configuration, sans droit d'envoi en plus.

### 23.14 Partie 4 faite (14/11) : syslog TLS et certificat ACME **[Fait, à tester sur le LAN]**

**Réception (collecteur)**
- Réglage par collecteur (page du collecteur › *Syslog TLS*, clé
  `collecteur.syslog`) : adresse d'écoute (**IP privée** du LAN : port ≥ 1024,
  6514 conseillé ; jamais `0.0.0.0`, la boucle locale ni une adresse
  publique : refusé à l'enregistrement et revérifié au démarrage), nom du
  certificat, **émetteurs** « adresse ou réseau du LAN → équipement
  rattaché », `filterlog` jeté par défaut.
- Un émetteur inconnu est coupé **avant** la poignée de main TLS. 32
  connexions au plus, 4 par adresse, 10 s pour la poignée de main, 5 min
  sans rien = fermée. TLS 1.2 minimum.
- Lecteur écrit à la main (trames RFC 5425 « longueur espace message », ou
  une ligne par message ; formats RFC 5424 et RFC 3164), 8 Kio par message,
  UTF-8 rendu valide, testé par fuzzing (CI). Le fuzzing a trouvé un défaut
  avant la livraison (nom du programme qui dépassait 48 octets après
  remplacement des caractères invalides) : corrigé.
- L'**hôte vient de l'adresse** de l'émetteur, jamais du message. Heure :
  celle du message RFC 5424 si elle est plausible (−24 h, +5 min), sinon
  l'heure de réception. Débit par équipement 500 lignes/s (rafale 1 000),
  réglable ; au-delà, compté et jeté. Masquage des mots de passe, tokens…
  comme les logs de l'agent.
- Envoi : lots (job `syslog`, champs `host`, `ident`, `level`) toutes les
  2 s ou dès 512 Kio, file de 4 Mio en mémoire (pas de disque), même envoi
  que les logs de l'agent ; le serveur range chaque ligne sous l'équipement
  (contrôle de la partie 3).
- Mesures : `mirador_collecteur_syslog_ecoute`, `_connexions`,
  `_lignes_total{equipement}`, `_refus_total{motif}` (émetteur inconnu, trop
  de connexions, TLS, trame, format, débit, filterlog, file pleine),
  `_certificat_fin_timestamp_seconds`.

**Certificat (serveur)** — réponse 2 du 13/11 (§ 23.8)
- Le collecteur crée sa clé ECDSA P-256 (`/var/lib/mirador-collector/syslog.key`,
  0600, ne sort jamais) et joint une **demande (CSR)** à son battement.
- Le serveur la vérifie (signature, clé, un seul nom) et fait la démarche
  **ACME** (`golang.org/x/crypto/acme`, déjà dans les dépendances) avec le
  défi **DNS-01 chez deSEC** (un appel PATCH écrit à la main, enregistrement
  `_acme-challenge…` posé puis retiré). Jeton deSEC et clé du compte ACME
  **chiffrés** sur le serveur, jamais envoyés au collecteur ni réaffichés,
  absents de l'audit.
- Certificat vérifié (même clé, bon nom) puis posé dans la configuration du
  collecteur (`collecteur.syslog.certificat`, jamais saisi à la main) ; le
  collecteur redémarre et ouvre l'écoute. Renouvellement automatique
  30 jours avant l'échéance ; nouvelle clé = nouveau certificat ; échec :
  message sur la page, nouvel essai toutes les 6 h ; **« Renouveler
  maintenant »** (code 2FA).
- Alertes fournies : `CertificatSyslogBientotExpire` (< 14 jours) et
  `CertificatSyslogRenouvellementEchoue` (groupe `collecteurs`).
- Testé sans réseau : faux serveur ACME (RFC 8555, le strict nécessaire) et
  faux deSEC ; démarche complète, renouvellement, échec et attente.

**Coût mesuré** (banc d'essai) : **7 µs par ligne** (lecture, masquage, mise
en lot), soit ~0,0005 % d'un cœur au rythme actuel (0,6 ligne/s,
52 500/jour) et 0,35 % à 500 lignes/s. **Corrigé le 21/11 (§ 117)** : sur
le vrai binaire, ~120 µs par ligne tout compris (appels système et réveils,
un par message ; l'analyse est minoritaire) : 0,01 % au rythme actuel,
~2,4 % à 200 lignes/s, ~6 % à la limite de 500 lignes/s ; poignée de main
TLS ~0,9 ms par connexion. Mémoire : file d'attente de 1 000
lignes (quelques centaines de Ko en vrai, 8 Mio au pire), lots de 512 Kio,
file d'envoi de 4 Mio. Aucune écriture disque (sauf la clé, une fois).
Serveur : un passage par minute sur la table des certificats.

**Menaces** (complète § 23.4)
- Écoute détournée vers Internet : adresse privée obligatoire (deux
  contrôles) ; le collecteur ne peut pas écouter ailleurs.
- Émetteur inconnu ou usurpant un nom : coupé avant le TLS ; le nom vient
  de l'adresse ; débit et connexions bornés.
- Message piégé : lecteur borné et fuzzé ; échappement à l'affichage.
- Vol du jeton deSEC : il reste sur le serveur, chiffré, limité par la règle
  de jeton deSEC au seul enregistrement du défi.
- Collecteur compromis : n'a ni jeton deSEC ni compte ACME ; sa clé ne vaut
  que pour son propre nom.
- Serveur compromis : pourrait obtenir un certificat pour le nom réglé
  (comme aujourd'hui avec certbot) ; ne peut pas lire la clé du collecteur.

**À savoir** : le syslog distant des équipements UniFi n'existe souvent qu'en
UDP sans chiffrement ; ses événements arriveront par le client UniFi natif
(partie 6). OPNsense et Synology savent envoyer en TLS.

### 23.15 Partie 5 faite (14/11) : SNMP v3 et sondes de certificats **[Fait, à vérifier sur le NAS]**

- **SNMP v3** avec `gosnmp` (BSD-2-Clause, § 23.3 ; seule dépendance
  ajoutée) : **authPriv obligatoire** (SHA/SHA256/SHA512 + AES/AES256),
  GET et GETBULK seulement, liste d'OID **figée dans le code** :
  - *standard* : `sysUpTime`, mémoire et CPU UCD-SNMP (`memTotalReal`,
    `memAvailReal`, `memBuffer`, `memCached`, `ssCpuIdle`), interfaces
    IF-MIB (`ifHCInOctets`, `ifHCOutOctets`, erreurs et rejets, étiquettes
    `ifName` et `ifIndex`) ;
  - *synology* : en plus, SYNOLOGY-SYSTEM/DISK/RAID/UPS/SERVICES/STORAGEIO
    (`systemStatus`, `temperature`, `powerStatus`, ventilateurs,
    `modelName`, `version`, `upgradeAvailable`, `cpuUtilization`,
    `memUtilization`, onduleur, disques par `diskID`, volumes par
    `raidName`, services par `serviceName`, E/S par `storageIODevice`).
  Noms et étiquettes de **snmp_exporter** (textes en métrique « info »,
  valeur 1), `job="snmp"`, `instance` = équipement rattaché, plus `up` et
  `snmp_scrape_duration_seconds` : les 13 règles Synology importées et le
  tableau « Synology » marchent sans changement. 2 000 lignes par table au
  plus ; textes rendus lisibles (UTF-8, 128 caractères).
- **Sondes de certificats** : poignée de main TLS (certificat lu sans être
  validé : seule l'échéance compte), toutes les 5 min ;
  `ssl_cert_not_after_timestamp_seconds`, `probe_success`,
  `probe_ssl_last_chain_info{subject, issuer}`, `probe_duration_seconds`,
  `job="certs"`, `path` = adresse : tableau « Certificats TLS » et règle
  `CertificatIllisible` inchangés.
- **Secrets** : mots de passe SNMP **chiffrés en base** (`secrets`, usage
  `collecteur.snmp`), jamais réaffichés (vides à la modification =
  gardés), déchiffrés seulement à l'envoi de la configuration au
  collecteur (HTTPS, même ETag) ; secret illisible = rien n'est envoyé. Sur
  le collecteur : fichier de cache `0600`, utilisateur dédié. Un secret
  encore chiffré reçu par le collecteur est refusé.
- Adresses du LAN seulement (IP privée ou nom d'hôte simple) ; cibles et
  sondes d'un équipement détaché retirées de la configuration.
- Interface : page du collecteur › *SNMP v3 et sondes de certificats*.

**À vérifier sur le NAS** (les OID `cpuUtilization` et `memUtilization`
dépendent de la version de DSM) : commande dans `PROGRES.md`.

**Coût mesuré** : 16 µs de traitement par relevé Synology (hors réseau), une
dizaine d'échanges UDP par minute et par équipement ; sondes : une
connexion TLS toutes les 5 min par service. Binaire du collecteur : 8,8 Mo
(+1 Mo avec gosnmp). RAM : quelques dizaines de Ko par relevé.

**Menaces** : comptes SNMP en lecture seule conseillés ; jamais d'écriture
SNMP (pas de SET dans le code) ; secrets chiffrés au repos et absents de
l'audit (seule la valeur chiffrée y passe) ; serveur compromis : peut lire
les mots de passe SNMP (comme toute configuration qu'il envoie) mais pas
faire écrire le collecteur sur un équipement ; sonde vers un service du LAN
seulement.

### 23.16 Partie 6 faite (14/11) : client UniFi natif **[Fait, à brancher sur le contrôleur]**

Réponse 3 du 13/11 : client Go natif, unpoller retiré (−26 Mo sur le
collecteur).

- Lecture seule de l'API « stat » du contrôleur UniFi Network : sites,
  appareils (`stat/device`), clients (`stat/sta`), santé (`stat/health`).
  Aucune dépendance ajoutée (HTTP et JSON de la bibliothèque standard).
- Accès : **compte local en lecture seule** (UniFi OS : `/api/auth/login`
  puis chemins `/proxy/network/…` ; contrôleur logiciel : `/api/login`,
  essayé si le premier n'existe pas) ou **clé API** (UniFi OS, en-tête
  `X-API-KEY`). Secrets chiffrés en base, déchiffrés à l'envoi au
  collecteur (comme le SNMP).
- Certificat **vérifié** par défaut ; certificat fait maison : **empreinte
  SHA-256 épinglée** (vérifiée à chaque connexion, session reprise
  comprise : `VerifyConnection`, signalé par gosec et corrigé avant la
  livraison). Pas de proxy, pas de redirection suivie, réponses de 16 Mio
  au plus ; adresse du LAN seulement.
- Métriques aux **noms et étiquettes d'unpoller** (`job="unifi"`, `instance`
  = équipement du contrôleur) : `unpoller_device_info`, `_uptime_seconds`,
  `_cpu_utilization_ratio`, `_memory_utilization_ratio`,
  `_temperature_celsius{temp_area}`, `_stations{station_type}`,
  `_receive/transmit_bytes_total`, `_upgradeable`, ports
  (`_port_*{port_num, port_name}` : octets, erreurs, rejets, vitesse, PoE),
  radios (`_radio_channel_utilization_total_ratio{radio}`), clients
  (`unpoller_client_*{name, mac, wired, essid, ap_name, radio}`),
  `unpoller_site_disconnected{subsystem}`, plus `up`. Règles UniFi
  importées (dont `UnifiMuet`) et tableau « UniFi » inchangés. 300
  appareils, 1 000 clients, 64 ports par appareil au plus.
- Interface : page du collecteur › *Contrôleur UniFi*.

**Coût mesuré** : 16 µs de traitement par site (3 appareils, 2 clients ;
quelques centaines de µs pour un site de 50 clients), 5 requêtes HTTPS par
minute. Remplace unpoller (26 Mo).

**Menaces** : compte en lecture seule (le client ne fait que des GET après
la connexion) ; contrôleur usurpé sur le LAN : certificat vérifié ou
épinglé ; secrets chiffrés au repos ; réponse piégée : taille bornée,
décodage typé, nombres illisibles ignorés, textes nettoyés.

### 23.17 Fournisseurs DNS du défi ACME (demande du 14/11) **[Validé le 16/11]**

Demande : « rajouter des fournisseurs proposés par ACME », sans délégation
par CNAME (réponse « 2. Non »).

- Choix dans *Réglages du certificat* : **deSEC** (défaut, comme avant),
  **Cloudflare**, **OVHcloud**, **Gandi LiveDNS**, **Infomaniak**, **CSC**
  (Domain Manager, ajouté le 14/11 à la demande). Ce sont
  des fournisseurs courants des clients ACME (lego, acme.sh) avec une API
  publique stable et des jetons limitables.
- Code : interface `FournisseurDNS` (poser / retirer le TXT
  `_acme-challenge…`), un client HTTPS écrit à la main par fournisseur
  (`internal/server/certsyslog/dns.go`). **Aucune dépendance ajoutée** :
  une bibliothèque multi-fournisseurs (lego) ajouterait des dizaines de
  modules pour 5 appels.
- Signature OVH : SHA-1 imposé par leur API (`$1$` + SHA-1 de
  secret+clé consommateur+méthode+URL+corps+heure). Ce n'est pas un choix
  de chiffrement de mirador (`#nosec` justifié).
- Identifiants : champs non secrets (point d'accès et clé d'application
  OVH) en clair dans les réglages ; secrets chiffrés (JSON, usage
  `certsyslog.dns`), jamais réaffichés ni envoyés au collecteur. Secret
  laissé vide = gardé si le fournisseur ne change pas ; changer de
  fournisseur demande ses identifiants. L'ancien jeton deSEC est toujours lu
  (rien à refaire).
- Droits conseillés : Cloudflare « Zone › DNS › Modifier » sur la seule
  zone ; OVH : GET/POST/DELETE sur `/domain/zone/<zone>/*` ; Gandi : jeton
  d'accès personnel limité au domaine ; Infomaniak : jeton `domain:read`,
  `dns:write` ; CSC : clé d'API + jeton Bearer, droits GET `/zones` et POST
  `/zones/edits` sur la zone (API activée par le chargé de compte CSC).
- CSC : chaque changement est une « modification de zone » publiée par CSC
  (jusqu'à ~15 min). Le serveur suit son état (`/zones/edits/status/<id>`,
  toutes les 10 s) puis attend 3 min avant la validation ; démarche bornée
  à 30 min. Une modification « en attente d'approbation » est signalée
  (approbation manuelle à retirer pour le compte API). L'adresse d'état est
  reconstruite sur la base connue : le jeton ne part jamais vers une
  adresse donnée par une réponse. Premier essai conseillé sur l'annuaire *staging* de
  Let's Encrypt.

**Coût** : quelques appels HTTPS par certificat (tous les 60 jours) ;
mémoire et CPU négligeables, binaire du serveur à peine plus gros.

**Menaces** : vol des identifiants DNS → ils restent sur le serveur,
chiffrés ; conseiller des jetons limités à la zone (le serveur ne peut pas
vérifier la portée chez le fournisseur). Réponse piégée d'une API : lue au
plus 1 Mo, décodage typé. Pas de redirection vers une autre adresse
configurable : seules les adresses officielles sont codées.

---

## 24. Modèles de surveillance **[Décidé le 14/11 — parties A, B et C faites, validées le 16/11]**

Demande du 14/11 : « dire : cette machine est une machine Linux, donc tu fais
ces checks » ; « si je veux les certificats, on les lui attribue depuis
l'interface » ; détection automatique qui propose les modèles. Réponses :
modèles **cumulables**, attribuables à une **machine** ou à un **groupe**,
**seuils réglables par machine**, à faire **avant** la suite de l'étape 6 ;
une règle de modèle **remplace** la règle importée équivalente pour les
machines qui portent le modèle.

### 24.1 Ce qu'est un modèle

Un fichier JSON (fournis : `internal/server/modeles/fournis/*.json`, comme les
tableaux) :

| Champ | Rôle |
|---|---|
| `nom`, `titre`, `description`, `icone` | affichage |
| `detection` | expression PromQL qui renvoie une série par `instance` où le modèle s'applique (ex. `count by (instance) (node_docker_up)`) : sert aux propositions |
| `config` | clés de la configuration distante des agents (valeurs typées, vérifiées par le code de l'agent ; jamais de commande) |
| `parametres` | seuils nommés (nombre, unité, défaut, bornes), réglables par groupe puis par machine |
| `regles` | règles d'alerte ; `$parametre` à droite d'une comparaison ; `remplace` : nom de la règle importée équivalente |

### 24.2 Attribution et assemblage

- Table `modeles_attribues` (portée `machine:ID` ou `groupe:NOM`, modèle,
  état `actif` ou `ignore`, paramètres). Modèles d'une machine = ceux de son
  groupe + les siens, moins ceux qu'elle ignore. Paramètres : machine > groupe
  > défaut du modèle.
- Configuration des agents : défaut → **modèles** (par ordre de nom) → groupe
  → machine. Un réglage fait à la main l'emporte toujours sur un modèle.
- Séries internes écrites chaque minute par le serveur, pour chaque machine
  approuvée : `mirador_modele_parametre{instance, modele, parametre}` (valeur
  effective) et `mirador_machine_regle_remplacee{instance, regle}`.
- Règles d'un modèle : posées une fois au démarrage (origine `modele:NOM`,
  groupe `modele_NOM`), modifiables ou désactivables dans « Règles » comme
  les autres. `$p` devient `on(instance) group_left()
  mirador_modele_parametre{modele="…", parametre="p"}` : la règle ne voit que
  les machines qui portent le modèle, chacune avec son seuil.
- Remplacement : une règle importée (`vmalert:…`) nommée dans un `remplace`
  est évaluée avec `unless on(instance) mirador_machine_regle_remplacee{regle=…}`
  : elle se tait pour les machines qui portent le modèle, continue pour les
  autres. Effet sur la comparaison avec vmalert : écart attendu (même
  problème, nom de règle différent).

### 24.3 Détection et propositions

L'expression `detection` de chaque modèle est évaluée (1 fois par minute au
plus, en cache) ; un modèle détecté, ni attribué ni ignoré, est **proposé**
sur la page de la machine (« Ajouter » / « Ignorer ») et compté dans la
liste des machines. Rien n'est attribué sans validation.

### 24.4 Parties

| Partie | Contenu |
|---|---|
| A | serveur : modèles fournis (Linux, Physique, Docker, Proxmox, Certificats, ZFS, RAID logiciel), attribution machine et groupe, paramètres par machine, assemblage, séries internes, règles et remplacement, détection, interface |
| B | agent : catalogue de checks (HTTP(S), port TCP, processus, fichier récent, taille de dossier, DNS, ping) et modèles « Serveur web », « Sauvegarde » |
| C | modèles personnels créés ou modifiés dans l'interface |

### 24.5 Coût et menaces

- Coût : une lecture SQL par configuration assemblée ; séries internes
  ≈ machines × paramètres (une vingtaine par machine) ; détection : 7
  requêtes instantanées par minute au plus.
- Menaces : un modèle ne contient que des valeurs typées (vérifiées comme
  toute configuration d'agent) et des règles PromQL (même lecteur borné que
  les autres règles) ; attribution réservée aux admins (CSRF, audit) ;
  paramètres bornés (min, max) ; `$p` seulement après un opérateur de
  comparaison (vérifié au chargement) ; un modèle ne peut pas rendre une
  machine muette (rien n'y est désactivé par défaut).

### 24.6 Partie A faite (14/11)

- 7 modèles fournis : Linux (systemd, mises à jour ; seuils CPU 90 %,
  charge 2 par cœur, mémoire 10 %, disque 15 %, inodes 10 % : ceux des
  règles importées), Machine physique (températures 80 °C, disques 55 °C,
  ventilateurs, SMART), Docker (mémoire des conteneurs 90 %), Proxmox VE
  (invités : CPU 95 %, mémoire des LXC 95 %), Certificats (21 et 7 jours),
  ZFS, RAID logiciel. 12 règles de modèle ; chacune remplace l'équivalente
  (importée de vmalert, ou fournie pour Proxmox).
- Page de la machine, bloc « Modèles de surveillance » : proposés
  (détectés) avec « Ajouter » / « Ignorer », appliqués (d'où ils viennent,
  seuils de la machine, « Retirer »), « Ajouter un modèle », ignorés avec
  « reprendre ». Pastille « N modèle(s) proposé(s) » et colonne « À
  valider » de la liste des machines. Page « Modèles » (onglet de
  Machines) : catalogue, règles, machines qui portent ou où le modèle est
  détecté, attribution aux groupes et seuils du groupe.
- Code 2FA pour ajouter, retirer, régler les seuils (change la
  configuration de l'agent et les alertes) ; « Ignorer » sans code.
- Mesures : configuration assemblée = 2 lectures SQL de plus ; séries
  internes = ~1 + nombre de paramètres par modèle et par machine (Linux :
  6 séries + 5 « remplacée ») ; détection = 7 requêtes instantanées,
  passées par le cache des requêtes de l'interface (1 min).

### 24.7 Services des modèles (demande du 14/11) **[Validé le 16/11]**

- Chaque modèle a une liste de services systemd attendus (départ : Docker
  → `containerd`, `docker` ; Proxmox → `pve-cluster`, `pvedaemon`,
  `pveproxy`, `pvestatd`), modifiable dans Machines › Modèles (code 2FA,
  audit `modele_services`, réglage `modeles.services.NOM`). Noms vérifiés
  (`.service` ou `.timer`), 100 au plus.
- Sur les machines du modèle : ajoutés à `systemd_surveiller` (surveillés
  même en validation service par service) ; série interne
  `mirador_modele_service{instance, modele, name}`.
- Règle fournie `ServiceDuModeleAbsent` : service attendu que l'agent ne
  voit pas (pas installé, désinstallé, nom faux) pendant 15 min. Un
  service en échec ou arrêté reste signalé par les règles des services
  (pas de doublon).

### 24.8 Interface simplifiée (demande du 14/11 : « plus simple ») **[Validé le 16/11]**

1. **Mode administration** : après un code 2FA juste, les actions
   sensibles passent sans nouveau code pendant 10 min (comme le « sudo » de
   GitHub) ; bandeau « Mode administration jusqu'à HH:MM » avec « Quitter » ;
   champs du code masqués. Toujours un code frais pour la sécurité des
   comptes (mot de passe, 2FA, codes de secours, passkeys, utilisateurs,
   page Sécurité). Le mode tient dans la session (mémoire) : fermé à la
   déconnexion et au redémarrage du serveur. Menace : poste laissé ouvert →
   10 min au plus, sessions courtes inchangées.
2. **Page de la machine** : une case par modèle (« ★ détecté », « du
   groupe », « auto », « ignoré »), un seul « Enregistrer » ; un modèle
   détecté laissé décoché devient « ignoré » (plus proposé) ; décocher un
   modèle du groupe le retire pour la machine seule. Seuils sur une page à
   part (`/machines/NOM/modeles/MODELE`, lien « Seuils… »).
3. **Application automatique** (réglage `modeles.auto`, non par défaut) :
   une fois par minute, les modèles détectés (ni appliqués ni ignorés) sont
   appliqués (auteur `auto`, audit), signalés par les canaux de
   notification (un message par machine et par modèle, au plus une fois par
   heure) et marqués « auto » ; décochés, ils ne reviennent pas.
4. **Page « Modèles »** : tableau modèles × groupes avec un seul
   « Enregistrer », nombre de machines et de détections sans attribution ;
   détail replié par modèle (règles, services, seuils par groupe).

### 24.9 Retours du 14/11 : 100 modèles, services détectés, durée du mode administration **[Validé le 16/11]**

- **Beaucoup de modèles** : le tableau modèles × groupes et la liste des
  cases d'une machine ont le filtre et le tri communs à tous les tableaux
  (champ « Filtrer » dès 6 lignes, tri par colonne). Les détails restent
  repliés. Avec les modèles personnels (partie C), une « famille » (Système,
  Matériel, Applications, Réseau) pourra ranger la liste si besoin.
- **Services** : l'agent voit les services de chaque machine (tous, ou les
  services validés en mode « un par un »). La liste d'un modèle reste
  choisie par l'admin, mais la page « Modèles » **suggère** les services vus
  sur **toutes** les machines du modèle et **pas** sur toutes les autres
  (propres au modèle), hors services de base (systemd-*, ssh, cron, dbus…)
  et déjà listés, 20 au plus : cases cochées, « Ajouter à la liste ».
- **Durée du mode administration** réglable dans Réglages › Sécurité
  (`mode_admin`) : 0 = désactivé (code à chaque action sensible), 1 min à
  1 h, défaut 10 min. Changer ce réglage demande un code frais (sécurité).

### 24.10 Partie B : checks faits par l'agent **[Validé le 16/11 — « Fais la b », 14/11]**

Un modèle peut avoir des **listes** (adresses, ports, fichiers…) : chaque
ligne devient un **check** fait par l'agent de la machine, étiqueté avec le
nom du modèle. Les règles du modèle filtrent sur `modele="…"`.

| Type | Ce que fait l'agent | Mesures (étiquettes `type, nom, modele, cible`) |
|---|---|---|
| `http` | GET d'une adresse http(s), sans proxy, 3 redirections au plus, 64 Kio lus au plus ; code 2xx/3xx ; texte attendu (`contient=`) ; certificat vérifié sauf `non-verifie` | `mirador_check_ok`, `_duree_secondes`, `_http_code`, `_certificat_fin_timestamp_seconds` |
| `tcp` | connexion ouverte puis refermée | `_ok`, `_duree_secondes` |
| `processus` | processus de ce nom (`/proc/PID/comm`), mémoire résidente totale | `_processus_nombre`, `_processus_memoire_octets` |
| `fichier` | le fichier, ou le plus récent d'un motif `*` (sauvegardes datées) : date et taille (rien n'est lu dedans) | `_fichier_age_secondes`, `_fichier_taille_octets` |
| `dossier` | taille et nombre de fichiers (sans suivre les liens), 200 000 entrées au plus, toutes les 15 min | `_dossier_taille_octets`, `_dossier_fichiers`, `_dossier_incomplet` |
| `dns` | résolution avec les serveurs DNS de la machine | `_dns_adresses` |
| `ping` | un écho ICMP par socket « datagramme » (sans root : `net.ipv4.ping_group_range`) | `_ok`, `_duree_secondes` |

- **Modèles fournis** (5 de plus, 12 en tout) : *Serveur web* (adresses ;
  temps max 2000 ms, certificat 14 jours ; détecté si nginx, apache2,
  httpd, caddy, traefik ou lighttpd tourne), *Sauvegarde* (fichiers,
  dossiers ; âge max 26 h, taille min 1 Mo ; détecté si borgmatic, restic,
  rsnapshot, duplicati, urbackup, Proxmox Backup Server ou bacula tourne),
  *Ports TCP*, *Processus* (nombre min 1), *Joignabilité* (ping, noms DNS ;
  latence max 200 ms). 13 règles.
- **Listes** : saisies par groupe (page « Modèles ») et par machine (page
  « Réglages… » du modèle), une valeur par ligne, `#` = commentaire ; la
  liste de la machine remplace celle du groupe (même vidée) ; identique à
  celle du groupe : rien n'est enregistré (reste héritée). Pastille « à
  remplir » sur la machine quand toutes les listes sont vides. Migration
  0016 : colonne `listes` dans `modeles_attribues`.
- **Envoi** : clé `checks` de la configuration distante (liste typée,
  vérifiée par le code de l'agent : `DisallowUnknownFields`, format de
  chaque cible). Envoyée seulement aux agents qui annoncent la capacité
  `checks` ; sinon la page le signale (« agent trop ancien »).
- **Rythme** : tâche de fond de l'agent, toutes les 60 s (dossiers 15 min),
  8 checks à la fois au plus, délai 10 s par check (30 s au plus) : un site
  lent ne retarde pas la collecte.

**Coût** (banc d'essai `BenchmarkPassage`, 40 checks : 10 http, 10 tcp, 10
processus sur le vrai /proc, 10 fichiers) : **6,5 ms par passage** toutes les
60 s, soit ~0,01 % d'un cœur ; 1,8 Mo de mémoire temporaire par passage
(rendue par le ramasse-miettes) ; aucune écriture disque. Le check
`processus` relit /proc à chaque fois (≈ 1 ms pour 500 processus) : à
regrouper si beaucoup de checks de ce type. Séries : 2 à 5 par check, 50
checks au plus par machine. Côté serveur : un calcul de plus à chaque
configuration assemblée. Objectifs agent (< 30 Mio, < 1 % d'un cœur)
inchangés ✅.

**Menaces** :
- Jamais de commande : 7 types fixés dans le code de l'agent, cibles
  vérifiées (adresse http(s) sans identifiant, hôte:port, chemin absolu sans
  `..`, nom de processus de 15 caractères).
- Un serveur compromis pourrait faire **sonder le réseau local** par les
  agents (ports, adresses) : 50 checks au plus, une requête par minute et
  par check, résultat réduit à « ok / durée / code » (le contenu des pages
  n'est jamais renvoyé ; un fichier n'est jamais lu, seules sa date et sa
  taille). Refus local possible : ligne `MIRADOR_CHECKS=non` dans
  `/etc/mirador-agent/agent.conf` (fichier de root, le serveur ne peut pas
  le changer) ; l'agent ignore alors la clé `checks`.
- *Corrigé le 28/11 (§ 144)* : `contient=` donne un oui / non, donc un
  serveur compromis pouvait lire une page morceau par morceau en changeant
  le texte cherché. Parades : un `contient` nouveau ou changé une fois par
  heure au plus, refus local `MIRADOR_CHECKS_CONTIENT=non`, lien local
  (169.254.0.0/16, fe80::/10, métadonnées d'hébergeur) toujours refusé.
- Fichiers et dossiers : l'agent ne voit que ce que son utilisateur
  (`mirador-agent`, sans droits) peut lire.
- Les cibles apparaissent dans les mesures (étiquette `cible`) : l'interface
  rappelle de n'y mettre aucun secret ; une adresse avec identifiant est
  refusée.
- `non-verifie` : choisi par l'admin pour un certificat maison ; la date de
  fin reste mesurée et alertée.

### 24.11 Partie C : modèles personnels **[Validé le 16/11 — « Fais la partie c », 14/11]**

Choix faits sans question (valeurs par défaut, à corriger si besoin) :

- **Créer** un modèle vide (« Nouveau modèle »), **dupliquer** un modèle
  livré (règles renommées avec le suffixe « Perso », filtre
  `modele="…"` des règles réécrit pour la copie), ou **importer** le JSON
  exporté d'un autre serveur. Tout modèle (livré ou personnel) s'**exporte**
  en JSON.
- Un modèle livré ne se modifie pas : il est mis à jour avec mirador. Pour
  l'adapter : le dupliquer (ne pas porter les deux sur les mêmes machines :
  alertes en double).
- **Formulaire** sans JavaScript : titre, description, détection (PromQL),
  services attendus, tableaux des listes, des seuils et des règles (lignes
  vides pour ajouter, nom vidé pour retirer) ; configuration des agents en
  JSON dans « Avancé ». Après une erreur, la page est réaffichée avec la
  saisie.
- **Rangement** : table `modeles_perso` (migration 0017), JSON du modèle,
  relu au démarrage et après chaque changement. Même format et mêmes
  contrôles que les modèles livrés. Un modèle abîmé, ou dont le nom est pris
  plus tard par un modèle livré, est laissé de côté (journal du serveur) ;
  les autres servent.
- **Règles** : posées à l'enregistrement (origine `modele:NOM`) ; une règle
  désactivée dans « Règles » le reste ; une règle retirée du modèle est
  retirée de la base. Le remplacement des règles importées (`remplace`) est
  pris en compte sans redémarrage (le moteur d'alertes consulte la liste à
  chaque évaluation).
- **Suppression** refusée tant que le modèle est attribué (machines ou
  groupes cités) ; sinon modèle, règles, lignes « ignoré » et liste de
  services retirés.

**Coût** : un modèle fait 1 à 5 Ko (64 Kio au plus), 200 modèles personnels
au plus : < 1 Mo en mémoire dans un cas courant (13 Mo au pire). Détection :
une requête instantanée par minute et par modèle qui en a une (cache du
lecteur). Moteur d'alertes : une lecture de table en mémoire de plus par
règle et par évaluation (négligeable). Aucun coût côté agent (mêmes clés de
configuration et mêmes checks qu'en partie B).

**Menaces** :
- Réservé aux admins (code 2FA ou mode administration, CSRF, audit
  `modele_perso` et `modele_perso_supprime` avec le JSON avant/après).
- Contenu typé seulement : configuration vérifiée par le code de l'agent
  (jamais de commande), règles et détection par le lecteur PromQL borné,
  JSON lu avec refus des champs inconnus, tailles bornées (64 Kio, 30
  seuils, 10 listes, 50 règles, 200 modèles).
- Un modèle personnel ne peut pas **prendre le nom** d'un modèle livré, ni
  celui d'une règle existante (sinon il pourrait remplacer
  `AgentMuet` par une règle qui ne sonne jamais) ; une règle qui filtre
  les tests d'un autre modèle est refusée (elle ne sonnerait jamais).
- Un import ne remplace jamais un modèle livré.
- Les pages échappent tout le texte saisi (gabarits Go) ; le nom du fichier
  exporté vient du nom du modèle (minuscules, chiffres, « - »).

## 25. Design « A bis » et thème par utilisateur **[Validé le 16/11 — choix du 14/11 : « À bis les deux »]**

Propositions montrées en maquette (A épuré, B compact, C doux, D
technique, A bis = A avec le menu noir) ; choix : **A bis**, avec le mode
jour/nuit **par utilisateur**.

### 25.1 Design

- Gris neutres (texte #18181B, fond #F7F7F8 ; nuit : fond #0C0D10, cartes
  #15161A), **un seul bleu** (#3E63DD, nuit #7C9BFF) ; vert, orange et rouge
  réservés aux états.
- **Menu noir** à gauche (#111318), jour comme nuit : page active sur fond
  gris foncé en blanc, compteurs en orange ou rouge doux, recherche
  « Aller à… » dans un champ sombre.
- Une seule police (Inter, déjà embarquée) ; titres plus petits (22 px,
  graisse 650) ; chiffres alignés (`tabular-nums`).
- Cartes sans ombre, trait fin, coins de 12 px ; en-têtes de tableau
  discrets ; onglets en segments ; boutons et champs de 36 px.
- Mode ombre : la grande bande jaune devient une petite pastille en haut à
  droite de chaque page (lien vers les réglages des notifications).
- Rien n'a changé dans les pages elles-mêmes (mêmes gabarits, mêmes
  formulaires) : seule la feuille de style et le cadre (`base.html`).

### 25.2 Thème par utilisateur

- Sélecteur **Jour / Nuit / Auto** en bas du menu, sous le compte (Auto =
  réglage de l'ordinateur ou du téléphone). Menu replié : une seule icône
  qui passe au choix suivant à chaque clic.
- Le thème change tout de suite (attribut `data-theme`, courbes
  redessinées), puis le choix est enregistré dans le compte
  (`POST /compte/theme`, migration 0018 : colonne `theme` des
  utilisateurs) : le même choix sur tous ses appareils. Sans JavaScript, le
  formulaire enregistre et revient à la page.
- Le thème du serveur (Réglages › Interface) reste la valeur des comptes qui
  n'ont rien choisi.

**Coût** : une colonne en base (lue avec le compte, déjà en cache 10 s),
une requête à chaque changement de thème ; feuille de style de même taille
(~40 Ko) ; aucune police de plus (Space Grotesk n'est plus utilisée).

**Menaces** : préférence d'affichage seulement (pas d'audit) ; jeton CSRF
obligatoire (formulaire ou en-tête `X-CSRF`) ; valeur parmi `clair`,
`sombre`, `auto` ; retour après le formulaire limité à un chemin du site
(`//…`, `https://…`, `\` refusés → « / »).

---

## 26. Aides allégées (demande du 14/11, choix « A b d ») **[Validé le 16/11]**

Demande : « épurer dans les réglages et ailleurs ce qui est affiché en tant
qu'aide ». Maquettes A+B+D et C montrées ; choix : **A + B + D**.

- **A — une ligne** : chaque aide tient en une phrase. Le détail part dans
  `docs/aide.md` ; un lien « En savoir plus › » y mène (dépôt public, ouvert
  dans un nouvel onglet).
- **B — bouton par utilisateur** : « Avec aides / Sans aides » en bas du
  menu, au-dessus de Jour / Nuit / Auto. Retenu dans le compte (colonne
  `utilisateurs.sans_aides`, migration 0021), appliqué tout de suite par
  `mirador.js`, sans JavaScript par le formulaire.
- **D — relecture** : 143 `<small>` relus. Environ 60 sont des données
  (dates, états, rôles, valeurs) : inchangés. 81 aides (`class="aide"`)
  raccourcies ; 3 retirées (cellules « — », renvoi à la SPEC). Durées par
  défaut écrites simplement (« 30 min », « 7 j », « 1 an » : fonction
  `dureeC`).
- **Avertissements toujours affichés** (pas de classe `aide`) : votre
  adresse et la confirmation sous 2 min, clé publique (machines déjà
  installées), délier avant de réinstaller, base GéoIP effacée, attribution
  DB-IP (licence CC BY), bascule InfluxDB, « rien de secret » dans les
  listes, import (« *** » et ajouts), alertes en double d'une copie de
  modèle.

**Coût** : une colonne en base, une requête par clic, quelques lignes de
CSS et de JavaScript ; pages un peu plus légères.

**Menaces** : préférence d'affichage (pas d'audit) ; jeton CSRF obligatoire ;
valeur `avec` ou `sans` seulement ; retour limité à un chemin du site (même
contrôle que le thème). Liens de doc : adresse fixe dans le code.

---

## 27. Retours du 14/11 au soir **[Validé le 16/11]**

- **Champ « Mode administration » rempli par le gestionnaire de mots de
  passe** : le libellé contenait « code 2FA », pris pour un champ de code à
  usage unique. Libellé : « Durée du mode administration », sans « code »
  ni « 2FA » autour ; `autocomplete="off"` et marques « à ignorer »
  (Bitwarden, LastPass, 1Password).
- **Mode administration après une reconnexion** : il était lié à la
  session, donc fermé par la déconnexion. Il s'ouvre maintenant à la
  connexion, puisque le second facteur (code, passkey ou code de secours)
  vient d'être donné, et le bandeau s'affiche. Même durée réglée ; 0 = pas
  de mode administration. Menace : aucune nouvelle, la connexion vaut un
  code juste ; « Quitter » le ferme toujours.
- **Modèles des machines déjà en place** : un modèle détecté est coché
  d'office sur la page de la machine (« ★ détecté · à enregistrer ») et
  appliqué à l'enregistrement ; décoché, il n'est plus proposé. La page
  Modèles liste les modèles détectés pas encore cochés et propose de les
  cocher d'un coup (code 2FA ou mode administration, audit).
  L'application automatique (désactivée par défaut) ne change pas.
- **Le modèle gère la surveillance et les métriques** (demande : « il
  faudrait que cela soit enlevé dans tous les cas ») : décocher un modèle
  (machine, groupe, ou suppression d'un modèle personnel) arrête ses
  alertes **et** coupe pour la machine les relevés qu'il allume (clés
  `docker_metriques`, `systemd`, `mises_a_jour`, `temperatures`… mises à
  `false` dans la configuration de la machine), même s'ils étaient réglés
  avant les modèles. Une clé allumée par un autre modèle encore porté reste
  allumée. Recocher le modèle lève la coupure : il rallume ses relevés. Les
  tests de l'agent (listes) partent avec le modèle ; l'historique reste.
  Chaque changement de configuration passe par l'audit habituel.
- **Règles complètes dans les modèles** (« il manque des règles ») : chaque
  modèle livré porte maintenant les règles de son domaine ; chacune
  remplace, sur les machines du modèle, la règle importée ou fournie
  équivalente (pas d'alerte en double ; les machines sans le modèle gardent
  l'ancienne règle). 19 règles ajoutées :
  - Docker (6) : démon injoignable, conteneur arrêté, redémarrages en
    boucle (seuil réglable), pas en bonne santé, tué par manque de mémoire,
    mémoire ;
  - Linux (13) : + services en échec, service automatique arrêté, service
    en boucle, swap intensif, disque bientôt plein, I/O saturée, erreurs
    réseau, redémarrage ;
  - Machine physique (4) : + SMART en échec, secteurs réalloués ;
  - Certificats (4) : + collecte muette, certificats illisibles ;
  - ZFS (1) : pool dégradé ; RAID logiciel (1) : grappe dégradée.
- **Services attendus** : services systemd qui doivent exister et tourner
  sur toutes les machines du modèle (ex. `docker.service`). Suggestions
  corrigées : seulement les services **actifs** (plus les « oneshot » du
  démarrage), présents sur toutes les machines du modèle et sur **aucune**
  autre, hors services de distribution (liste étendue) ; 10 au plus ;
  **plus cochés d'office** ; affichés en liste.
- **Toutes les règles liées aux modèles** (choix du 15/11 : « 1. Oui,
  2. auto ») :
  1. Règle de modèle **sans seuil** : limitée aux machines qui portent le
     modèle (`… and on (instance) mirador_machine_modele{modele="…"}`) ;
     avant, elle s'appliquait partout (alerte en double avec la règle
     importée sur les machines sans le modèle).
  2. Linux : + pare-feu non restrictif (et relevé du pare-feu allumé), trafic
     anormal (seuil réglable, défaut 800 Mbit/s).
  3. **Modèles d'équipement**, repris des règles importées (mêmes
     expressions, mêmes textes, étiquette `via=collecteur` gardée) :
     **NAS Synology** (15 règles, détecté par `systemStatus{job="snmp"}`),
     **OPNsense** (12, `pf_entries`), **UniFi** (7, `unpoller_device_info` ;
     regroupements gardant `instance`). Champ `auto` : appliqués **dès la
     détection**, même si l'application automatique générale est coupée ;
     décochés ensuite, ils ne reviennent pas.
  4. Page Règles : « Règles importées remplacées par un modèle ». Une règle
     **ne sert plus** si chaque machine ou source où son modèle est détecté
     le porte ; sinon « sert encore » avec la liste. Bouton « Retirer les N
     règles qui ne servent plus » (code 2FA, audit ; export YAML pour revenir
     en arrière). Seules les règles importées de vmalert sont concernées.
  Restent générales : Watchdog, AgentMuet, les « … muet » (OPNsense,
  Proxmox, UniFi, Syslog) et CertificatIllisible (sondes du collecteur).
  Coût : quelques requêtes de détection en plus par minute (une par modèle).
- **Une seule source pour les règles d'un modèle : le modèle** (choix du
  15/11) :
  - au démarrage, `modeles.Synchroniser` remet à jour les règles des
    modèles livrés (une amélioration d'une version arrive seule), garde le
    choix « active / désactivée », et retire les règles d'un modèle livré
    qui n'existent plus (ou d'un modèle disparu) ; remplace la pose unique
    d'avant ;
  - page Règles : une règle de modèle est marquée « modèle X » (lien vers
    le modèle) ; elle se **désactive** ou se **réactive** ici, mais ne se
    modifie ni ne se supprime (renvoi au modèle ; copie personnelle pour un
    modèle livré) ;
  - côté serveur : `alertes.Enregistrer` refuse d'écraser une règle de
    modèle depuis une autre source (import YAML, formulaire) ; les
    modèles personnels gardent leurs règles à jour à leur enregistrement.
  Menace : aucune nouvelle (mêmes contrôles et audit). Coût : une
  comparaison des règles au démarrage.
- **Passkey Bitwarden sur iPhone (`NotAllowedError`)** : la même passkey
  marche sur le PC, et Bitwarden iPhone marche sur webauthn.io (qui demande
  `userVerification: "preferred"`). La connexion sans mot de passe demandait
  `"required"`, que Bitwarden iPhone semble refuser. Elle demande maintenant
  `"preferred"` ; la sécurité ne change pas : le serveur refuse toujours une
  réponse sans le drapeau « utilisateur vérifié » (test
  `auth/passkey_test.go`). À confirmer sur l'iPhone.
- Coût : nul (mêmes requêtes que l'affichage existant).

---

## 28. Pages Alertes et Audit lisibles (maquettes validées le 15/11) **[Validé le 16/11]**

**Alertes** (recommandations 1, 2, 3, 4, 6) :
- 4 tuiles : critiques, avertissements, infos, « nouvelles depuis ta
  dernière visite » (heure de la visite précédente gardée dans le
  navigateur, rien sur le serveur) ;
- alertes en cours **groupées par machine** (ou par règle, ou en liste) ;
- sur chaque ligne : **Acquitter**, **Silence** (1 h, 4 h, 24 h ; même
  sélecteur que le silence en un clic), **Graphique** (fiche de l'alerte) ;
- **mini-courbe des 6 dernières heures** avec le seuil en pointillé : la
  partie gauche de la comparaison de la règle (en passant « and/unless »
  des règles de modèle) est relue sur 6 h au pas de 5 min, la série qui
  correspond aux étiquettes de l'alerte est tracée ; la partie droite donne
  le seuil (nombre, ou seuil de la machine pour une règle de modèle). Pas de
  courbe pour une règle qui n'est pas une simple comparaison (« a or b »).
  30 courbes au plus par affichage ;
- fiche d'une alerte : courbe sur 24 h ;
- bloc rechargé toutes les 30 s (fragment), nombre d'alertes dans le titre
  de l'onglet.

**Audit** (recommandations 1, 2, 3, 4, 6, 7, plus 5 et 8) :
- actions en **français** (dictionnaire des codes ; code inconnu affiché
  lisiblement), rangées en **catégories** de couleur (Sécurité, Comptes,
  Machines, Modèles, Règles, Alertes, Notifications, Mises à jour,
  Réglages) ;
- **seulement ce qui a changé** (documents JSON aplatis et comparés clé par
  clé, 8 lignes au plus) ; le JSON complet reste dans « Détail » ;
- lignes groupées par jour, séparation bien marquée (bandeau de couleur
  avec « Aujourd'hui · dimanche 15/11 », « Hier · … » ou la date, retour du
  15/11) ; liens vers la règle, le modèle, la machine,
  les utilisateurs ;
- filtres : catégorie, qui, période (24 h, 7 j, 30 j, tout), recherche,
  actions automatiques (mirador, auto, agents ; masquées par défaut, leur
  nombre est affiché), **sensibles seulement** (pastille « sensible » : 2FA,
  passkeys, comptes, adresses autorisées, clés publiques, dépôt, export…) ;
- **export CSV** de la vue filtrée (10 000 lignes au plus ; cellules
  commençant par = + - @ préfixées pour qu'un tableur n'exécute rien).

**Historique des alertes** (recommandations 7 et 8, demandées le 15/11) :
- **frise** sur 24 h (graduations toutes les 3 h) ou 7 jours (une par
  jour) : une ligne par machine (les 25 qui ont eu le plus d'alertes), une
  barre par alerte, du passage en alerte à la fin (ou maintenant), couleur
  de la gravité, infobulle (règle, heure, durée), clic → fiche de l'alerte ;
  nom de la machine → historique filtré ;
- **les plus bruyantes** : 10 règles qui ont sonné le plus souvent sur la
  période (fois, machines, durée totale), lien « Régler les seuils du
  modèle » ou « Régler la règle » ;
- lecture : une requête SQL par affichage (alertes qui chevauchent la
  période, 5 000 au plus), SVG en attributs (pas de style en ligne : CSP).

**Conditions « en attente »** (retour du 15/11 : « les alertes semblent mal
calculées ») : une règle avec un délai (ex. MisesAJourSecuriteEnAttente,
72 h) a une condition vraie avant d'être une alerte. Elle n'était pas
comptée (juste) mais apparaissait dans « Alertes en cours » (trompeur).
Elle est maintenant dans un bloc à part « En attente » (vue d'ensemble,
page Alertes, page de la machine), avec « deviendra une alerte dans … si
elle dure » ; la pastille « N alerte(s) » de la machine ne la compte plus.

**Coût** : page Alertes : une requête de plage par alerte en cours (30 au
plus) toutes les 30 s quand la page est ouverte ; audit : mêmes requêtes
qu'avant, filtres en SQL.

**Menaces** : aucune nouvelle donnée affichée (l'audit montrait déjà
avant/après) ; actions d'alerte réservées aux administrateurs, jeton
CSRF ; retour après action limité à un chemin du site ; SVG construit de
nombres et de couleurs fixes ; export CSV protégé contre les formules.

---

## 29. Page d'une machine et graphiques (maquette validée le 15/11) **[Validé le 16/11]**

**Page d'une machine** — ordre : en-tête, alertes en cours et en attente,
**En ce moment**, graphiques, **Surveillance et modèles** (repliable, ouvert
d'office s'il y a quelque chose à valider ou un modèle détecté), détails,
modifier.
- **En ce moment** : CPU, mémoire, disque le plus plein (point de montage et
  place libre), swap, charge par cœur, durée depuis le démarrage. Couleur
  selon le seuil du modèle Linux de la machine (ses valeurs par défaut s'il
  n'est pas porté) : vert, orange à 80 % du seuil, rouge au seuil.
  Quelques requêtes instantanées par affichage.
- Sommaire (sections, surveillance, logs) et **boutons de période**.
- Graphiques sur **2 colonnes** (1 sur téléphone) ; panneaux sans données
  regroupés en une ligne « Pas de données sur la période : … » ; sections
  repliées retenues dans le navigateur.
- **Seuil du modèle sur la courbe** (pointillé rouge) : champ
  `seuil_modele` d'un panneau (modèle, paramètre, `inverse` pour « % libre »,
  `facteur` d'unité) ; la valeur vient des seuils effectifs de la machine
  (`seuil` dans le JSON de la courbe, seulement pour une seule machine).
  Serveurs Linux : CPU, charge, mémoire, trafic. Un seuil plus de 2 fois
  au-dessus des valeurs n'est pas tracé (il écraserait la courbe).

**Graphiques, partout** :
- légende en français (« Heure : 15 nov. 10:18 »), pastilles cliquables
  pour masquer une courbe ; axe des temps en français ;
- aire légère sous une courbe seule, trait plus épais ;
- axe depuis zéro ; 0 à 100 % fixe pour les pourcentages ; libellés de
  l'axe jamais coupés ;
- **survol synchronisé** entre les courbes de la page ;
- **zoom** en glissant (le rechargement automatique attend alors) ;
  double-clic pour revenir.

**Accents** des titres et descriptions des tableaux fournis (« Mémoire
utilisée », « Réseau », « Unités en échec »…).

**Coût** : navigateur seulement pour les graphiques ; page machine : 7 à 8
requêtes instantanées de plus.

**Menaces** : aucune nouvelle donnée ; nom de machine contrôlé avant d'entrer
dans une requête ; pas de style en ligne (CSP).

---

## 30. Acquittement : prises en charge, durée, par qui, escalade (choix du 15/11) **[Validé le 16/11]**

- **Défaut corrigé** : la page lisait l'état « acquittée » dans la mémoire du
  moteur d'alertes, qui ne le reçoit pas : une alerte acquittée semblait ne
  pas changer. Il est maintenant lu en base (une requête par affichage).
- **Durée** (migration 0022, colonne `acquittee_jusqua`) : bouton
  « Acquitter ▾ » : **4 h** (défaut, aussi pour le bouton Telegram),
  **24 h**, **jusqu'à la fin** (ancien fonctionnement, gardé pour la ligne de
  commande). À l'échéance, l'aiguillage lève la prise en charge (audit
  `acquittement_expire`) et envoie **un rappel tout de suite** si l'alerte
  dure.
- **Prises en charge** : bloc à part, grisé (vue d'ensemble, page Alertes,
  page machine), « par X à HH:MM, jusqu'au … » ; hors des compteurs et des
  tuiles ; bouton **Reprendre** (de nouveau à traiter, audit
  `acquittement_repris`). La couleur d'une machine dans le parc compte
  toujours ses alertes prises en charge.
- **Escalade** (option, **coupée par défaut**) : réglage par gravité dans
  Notifications › Routage ; une alerte toujours pas prise en charge après ce
  délai part **aussi sur le canal de secours**, une fois, marquée « ⏫
  Escalade ».

**Coût** : une requête de plus par affichage ; une requête par tour de
l'aiguillage pour les échéances.

**Menaces** : actions réservées aux administrateurs (jeton CSRF) ;
audit de chaque prise en charge, reprise et échéance ; durée bornée aux
choix proposés (24 h au plus depuis l'interface).


## 31. Métriques et graphiques : 11 améliorations (demande du 15/11) **[Validé le 16/11]**

Livrées en trois fois. Maquettes de 1, 7 et 9 validées le 15/11.

### 31.1 Livraison 1 **[Validé le 16/11]**

- **Alertes et événements sur les courbes d'une machine** (page machine
  seulement, paramètre `annoter=1`) :
  - alertes de la période en **bandes** (orange : avertissement, rouge :
    critique, bleu : info), avec un liseré en haut ;
  - événements en **traits gris pointillés** : redémarrage (valeurs de
    `node_boot_time_seconds` dans la période), nouvelle version de l'agent
    (première apparition d'une version de `mirador_agent_info`),
    changements faits dans l'interface pour la machine (audit, hors actions
    automatiques) ; 20 au plus ;
  - noms **au survol** seulement (ligne sous la courbe), pour ne pas
    charger le dessin.
- **Âge des données** : pastille dans le titre de chaque courbe de la page
  machine, verte « il y a 25 s », orange « dernière donnée il y a 12 min »
  au-delà de 5 minutes (heure de `timestamp(mirador_agent_info)`). Sur les
  tableaux : pastille orange seulement, quand la courbe s'arrête.
- **Disques : « plein dans X j »** sur les barres « Occupation des systèmes
  de fichiers » (option de panneau `prevision_disque`) et, pour le disque le
  plus pressé, dans le parc de la vue d'ensemble. Calcul :
  place libre ÷ pente de la place libre sur **7 jours** (`deriv`), affiché
  seulement **sous 30 jours** et si la place diminue ; rouge sous 7 jours.

**Coût** :

| Ajout | Coût |
|---|---|
| Annotations | 3 petites requêtes PromQL + 2 lectures SQLite par machine et période, gardées 30 s (toutes les courbes d'une page les partagent) |
| Prévision des disques | 2 requêtes, dont une sur 7 jours : au plus **44 ms, 28 Mio passagers** pour 50 systèmes de fichiers (mesuré sur points bruts ; la base agrégée en a 5 fois moins) ; gardée **10 min** (1 min si rien à prévoir) |
| Navigateur | dessin sur le même canevas uPlot, pas de bibliothèque en plus |

**Piège évité** : une lecture qui remonte à plus de 7 jours est servie par
la base **agrégée** (un point par 5 min, en retard, vide au début). La
pente est donc calculée sur **7 jours moins 1 heure** (`[167h]`, reste
dans la base brute), et la place libre actuelle lue à part puis divisée
dans le serveur (juste aussi si la conservation brute est réglée plus
courte). Test de non-régression avec deux bases.

**Menaces** : lecture seule ; nom de machine vérifié (mêmes caractères
permis que les filtres) avant d'entrer dans une requête ; requêtes SQL
paramétrées ; noms d'événements écrits en texte (`textContent`), jamais en
HTML. Les phrases de l'audit montrées au survol sont celles de la page
Audit, réservée aux mêmes comptes.

### 31.2 Livraison 2 **[Validé le 16/11]**

Petite barre d'outils en haut à droite de chaque courbe :

- **« −7 j »** (courbe seule) : la même période **il y a 7 jours** en
  pointillé gris (paramètre `comparer=1` : une seconde requête sur la
  période décalée, mêmes instants). Pas pour les aires empilées ni au-delà
  de 7 jours de période.
- **« ⤢ » Agrandir** : la carte passe en plein écran, Échap pour revenir.
- **PNG** : image de la courbe avec titre et période (canevas copié dans
  le navigateur, rien côté serveur).
- **CSV** : valeurs de la période pour un tableur français (« ; » entre
  colonnes, virgule décimale, UTF-8 avec BOM), fait dans le navigateur.

Et :

- **Aires empilées** (option de panneau `empile`) : deux courbes ajoutées à
  « Ressources » : **CPU par mode** (user, system, iowait, steal… en % de
  la machine) et **Répartition de la mémoire** (utilisée, cache, libre ; le
  haut de la pile = mémoire totale). La légende montre la valeur propre de
  chaque part. Cache = min(Cached + Buffers, MemAvailable) : pas de
  nouvelle métrique dans l'agent.
- **Zoom partagé et dans l'adresse** : glisser sur une courbe zoome
  **toutes** les courbes de la page et écrit `de=…&a=…` dans l'adresse
  (`history.replaceState`) ; le lien copié rouvre la même vue ; double-clic
  pour revenir. La période était déjà dans l'adresse (`periode=`).

**Coût** : « −7 j » double la requête de la courbe concernée, seulement
quand on clique ; les deux courbes empilées ajoutent 2 requêtes par page
machine (environ 1 ms chacune sur une machine) ; plein écran, PNG, CSV et
zoom : navigateur seulement.

**Menaces** : rien de nouveau côté serveur hors `comparer` (même
contrôle des filtres) ; noms des fichiers exportés nettoyés (lettres,
chiffres, tirets) ; cellules CSV entre guillemets si besoin ; les valeurs
`de` et `a` de l'adresse sont lues comme des nombres entiers seulement.

### 31.3 Livraison 3 **[Validé le 16/11]**

- **Les plus gourmands** (page machine, sous « En ce moment ») : les
  5 conteneurs Docker qui prennent le plus de **processeur** (part de toute
  la machine, sur 5 min) et de **mémoire** (octets et part de la mémoire de
  la machine). Carte absente sans conteneurs. Les **processus** ne sont pas
  relevés par l'agent : les ajouter demanderait de lire `/proc/*/stat` à
  chaque passage (plus de CPU sur chaque machine) ; pas fait sans accord.
- **Le parc sur 24 h** (vue d'ensemble, sous le parc) : carte de chaleur,
  une ligne par machine, une case par heure, **processeur** et **mémoire**
  côte à côte ; 6 teintes (< 20 %, 20, 40, 60, 75, ≥ 90 %), valeur au survol,
  plus forte heure en bout de ligne ; 100 machines au plus.
- **Écran mural** (`/mur`, lien « Écran mural ↗ » au-dessus du parc) :
  sans menu, thème sombre, grands caractères ; compteurs (critiques,
  avertissements, muettes, machines), 8 alertes en cours au plus (ou « Tout
  va bien »), une tuile par machine (état, CPU, mémoire, disque, « plein
  dans X j ») ; rechargé toutes les 30 s (`<meta http-equiv="refresh">`,
  pas de script).

**Coût** :

| Ajout | Coût |
|---|---|
| Plus gourmands | 3 petites requêtes par page machine (cache commun de 20 s) |
| Carte de chaleur | 2 requêtes sur 24 h, pas d'une heure : **46 ms, 26 Mio passagers** pour 50 machines (4 cœurs, 8 modes) ; gardée **5 min** |
| Écran mural | les mêmes données que la vue d'ensemble, une fois toutes les 30 s par écran |

**Menaces** : lecture seule, réservé aux comptes connectés (même droit que
la vue d'ensemble) ; un écran mural garde une session ouverte : utiliser
un compte en **lecture seule** pour lui (la session expire comme les
autres) ; pas de formulaire ni d'action sur la page ; nom de machine
vérifié avant d'entrer dans une requête.

## 32. Certificats : réglage général et avancement (demande du 15/11) **[Validé le 16/11]**

- **Réglages › Certificats** (nouvelle page) : le compte DNS et
  Let's Encrypt (fournisseur, zone, jeton, annuaire), **communs à tous les
  collecteurs**, quittent la page du collecteur. La page liste aussi tous
  les collecteurs : nom du certificat, « où en est-on », fin, bouton
  « Renouveler », et l'avancement pas à pas.
- **Page du collecteur** : seulement ce qui est à lui (écoute, nom du
  certificat, émetteurs), l'avancement, « Renouveler maintenant », un lien
  vers Réglages › Certificats et un message si le compte DNS n'est pas réglé.
- **Avancement** (6 pas) : compte DNS réglé → syslog réglé sur le
  collecteur → demande du collecteur reçue → Let's Encrypt (étape en
  cours parmi 6 : compte, commande, TXT posé, attente de publication
  « jusqu'à HH:MM », vérification, signature) → certificat obtenu →
  installé sur le collecteur, écoute ouverte (confirmé par ses mesures
  `mirador_collecteur_syslog_ecoute` et la fin du certificat chargé). En
  échec : l'étape fautive, le message et l'heure du nouvel essai.
  La page se recharge seule toutes les 15 s tant qu'une étape avance (pas
  pendant la saisie d'un champ).
- Migration 0023 : colonnes `etape`, `etape_le`, `etape_jusqua` ; la
  démarche ACME note chaque étape (contexte de suivi), effacées une fois le
  certificat obtenu, gardées en cas d'échec.
- La commande d'installation affichée reprend le nom choisi (`--nom`).
- **Publication DNS vérifiée** (demande du 16/11) : après la pose du TXT,
  le serveur interroge directement les serveurs DNS qui font autorité pour
  la zone (6 au plus), toutes les 10 s, et demande la vérification à
  Let's Encrypt dès que l'enregistrement est visible partout (« visible sur
  1/2 serveurs DNS » dans l'avancement). Le délai réglé dans Réglages ›
  Certificats devient un **maximum** (défaut 3 min, CSC 20 min ; 10 s à
  30 min). Serveurs DNS injoignables depuis le serveur (port 53 sortant
  fermé) : attente fixe comme avant (1 min, CSC 3 min), dite dans
  l'avancement.

**Coût** : une écriture SQLite par étape (6 par certificat, tous les
60 jours) ; 2 petites requêtes de mesures par collecteur à l'affichage des
pages. Rechargement seulement pendant une démarche.

**Menaces** : mêmes droits qu'avant (lecture pour voir, admin + code 2FA
pour régler et renouveler) ; secrets DNS toujours chiffrés et jamais
réaffichés ; « Renouveler » vérifie que la cible est bien un collecteur ;
messages d'erreur ACME tronqués à 500 caractères et affichés en texte.

## 33. Page Logs refaite (maquette validée le 16/11) **[Validé le 16/11]**

- **Filtres rangés** : machine, niveau (dont « err et plus grave » et
  « warning et plus grave »), période, un champ « Rechercher » (mots
  entiers ; `"texte exact"` entre guillemets) ; le reste dans « Plus de
  filtres ». Filtres actifs en **pastilles** retirables (bleu : inclus,
  rouge : exclu). Anciennes adresses (`mots=`, `contient=`) toujours lues.
- **Exclusion** (« − exclure ») faite par le moteur de logs (nouveau
  champ `Exclus` de la requête) : la limite de lignes reste juste ; un
  bloc dont toutes les valeurs sont exclues n'est pas lu.
- **Raccourcis** : les 4 fournis et les **recherches enregistrées** de
  chaque utilisateur (★, 30 au plus, migration 0024 ; paramètres connus
  seulement, revérifiés ; préférence personnelle sans code 2FA).
- **Histogramme** des lignes trouvées (60 tranches, erreurs en rouge,
  avertissements en orange, SVG sans style en ligne) ; glisser = zoom
  (`de`, `a` dans l'adresse).
- **Lignes compactes** : heure seule, séparateur par jour, erreurs et
  avertissements teintés, mots cherchés surlignés, répétitions repliées.
  **Détail au clic** : tous les champs avec « ＋ filtrer / － exclure »,
  « Voir autour », copier la ligne, copier en JSON, copier le lien.
- **Messages regroupés** : IP, nombres, identifiants, hexadécimal
  remplacés (`IP`, `N`, `UUID`, `HEX`) ; tri plus fréquents / rares /
  erreurs ; « Ces lignes » filtre sur le message type.
- **Contexte** (« Voir autour ») : 20 lignes avant et après sur la même
  machine (toutes sources, ±1 h), « 20 de plus ».
- **Mode direct** : `/logs/direct` toutes les 5 s, lignes ajoutées en haut
  (construites avec `textContent`), pause au survol ou ligne ouverte,
  arrêt seul après 30 min.
- **Export** CSV (« ; », BOM, cellules commençant par = + - @ protégées)
  ou texte, 10 000 lignes au plus. « Charger plus ancien » pour la suite.
- La courbe « volume par machine » reste sur la page de chaque machine.

**Coût** : une recherche lit 2 000 lignes au plus (au lieu de 300 à 2 000)
pour l'histogramme et les regroupements ; calcul mesuré **44 ms et 4 Mio
passagers** pour 2 000 lignes. Mode direct : une petite recherche (15 min
au plus) toutes les 5 s par onglet actif, 30 min au plus. Toujours
2 recherches en même temps au plus.

**Menaces** : contenu des logs toujours échappé (gabarits, JSON,
`textContent`) ; valeurs des filtres et exclusions vérifiées (mêmes
caractères permis qu'avant, 10 exclusions au plus) ; recherches
enregistrées réduites aux paramètres connus et liées à leur utilisateur
(suppression vérifiée) ; formulaires avec jeton CSRF ; export protégé
contre les formules de tableur.

## 34. Audit du 16/11 : sécurité, graphique, téléphone, application installable **[Validé le 16/11]**

Demande du 16/11 : audit du projet (sécurité, design, graphique), failles de
l'interface et de la connexion, puis améliorations pour le mode application
sur téléphone. Réponse : « fait tout ». Aucune faille critique ni haute
trouvée ; ce qui suit corrige les faiblesses relevées.

### 34.1 Connexion

- **Verrou de compte** : les comptes qui existent ont leur propre table
  (`auth/verrou.go`). Avant, 10 000 échecs sur des noms inventés (environ
  2 000 adresses, soit un bloc IPv6 /48) chassaient le compteur d'un vrai
  compte pas encore verrouillé (mesuré : 14 échecs oubliés). Les noms
  inconnus sont comptés à part, mêmes seuils, mêmes messages : la réponse ne
  dit toujours pas si un nom existe.
- **Passkey seule** : 10 défis au plus par adresse (ou /64), le plus ancien
  de l'adresse est remplacé. Avant, 2 000 demandes d'une seule adresse
  bloquaient ce mode de connexion 5 min pour tout le monde.

### 34.2 Console

- **Code 2FA ou mode administration** maintenant demandé pour : adresse
  d'ingestion (reprise dans la commande d'installation lancée en root),
  règles (modifier, désactiver, importer ; l'essai et « activer » restent
  libres), maintenances, inhibitions, dépendances, silences de plus de 24 h,
  adresse de vmalert, essai de connexion Olvid, export avec les secrets
  chiffrés (devenu un POST).
- **Import de la partie « securite »** : nouveau code 2FA, toujours, comme la
  page Sécurité (avant : le mode administration suffisait).
- Le code est demandé dans une **boîte** au moment d'envoyer (boutons
  `data-code`), sans perdre la saisie ; sans JavaScript, le serveur répond
  « code 2FA demandé » et le mode administration s'ouvre depuis « Mon
  compte » (`POST /mode-admin/ouvrir`). Un code absent n'est pas compté
  comme un essai manqué.
- **Secret gardé et adresse changée** : refusé pour ntfy (même serveur
  exigé, le sujet peut changer), e-mail, Olvid, UniFi (adresse ou empreinte)
  et SNMP. Le secret doit être ressaisi : il ne part plus vers une nouvelle
  adresse par « Tester ».
- **Rôle avant le corps** : un compte lecture est refusé avant la lecture de
  la requête (jusqu'à 31 Mio sur la publication d'une version).
- **Adresse de vmalert** : ni `?` ni `#`.
- **Secrets chiffrés** remplacés par `***` dans l'audit des configurations
  d'agents et dans l'export « sans secret » ; à l'import, `***` reprend la
  valeur actuelle (équipement retrouvé par son champ `machine`).
- **Rôle lecture** : le sujet ntfy n'est plus montré.
- **Export CSV d'une courbe** : cellules commençant par `= + - @` protégées.
- **Import « interface »** : ligne d'audit, mode debug jamais importé.

### 34.3 Application installable (PWA)

Manifeste (`statique/mirador.webmanifest`), icônes PNG 192 / 512 /
masquable / iOS 180 (`scripts/generer-icones.py`), couleur de barre, zones
sûres de l'écran (encoche). Raccourcis : Alertes, Machines, Logs.

**Pas de service worker** : il n'est plus nécessaire pour installer
l'application, et sans lui aucune page connectée ne peut rester en cache
sur le téléphone. Page « hors ligne », notifications push et pastille sur
l'icône : option non faite, à décider (une table, un canal, des clés VAPID).

### 34.4 Téléphone

- Barre de navigation en bas (Accueil, Alertes, Machines, Logs, « Plus »
  qui ouvre tout le menu) ; en-tête sur une ligne ; bandeau du mode
  administration sur une ligne.
- Écran tactile (`pointer: coarse`) : champs à 16 px (sinon iOS zoome à la
  saisie), boutons de 44 px.
- Tableaux marqués `data-cartes` affichés en cartes sous 640 px (titre de
  colonne copié dans `data-label` par `mirador.js`) ; `data-cartes="serrees"`
  pour les longues listes (règles).
- Page d'une machine : à la première visite sur téléphone, seule la
  première section est ouverte ; les exports PNG / CSV restent sur grand
  écran.
- **Courbes demandées à l'affichage** (`IntersectionObserver`, 400 px
  d'avance), puis rafraîchies seulement tant qu'elles sont à l'écran.
- Courbes : dernière valeur dans la légende ; aide affichée une seule fois
  par page, adaptée au doigt. Correction de l'audit : sur écran tactile, le
  zoom « glisser » de uPlot ne gênait pas le défilement (il ne réagit qu'à
  la souris) ; seule l'aide était fausse.
- Graphique : nom « mirador » visible sur la page de connexion (thème
  clair), textes de 12 px au moins (hors carte de chaleur), « 1 machine » /
  « 3 machines » (`accord`, `accorderTexte`), colonne « Vu il y a ».

### 34.5 Connexion depuis un lien

- **Page demandée gardée** (`suite`) : après la connexion on arrive sur la
  page du lien (alerte d'une notification), plus sur l'accueil.
- **Lien ouvert depuis un autre site** (Telegram, e-mail) : le cookie
  `SameSite=Strict` n'est pas envoyé au premier passage. Une page relais
  recharge la même adresse « de l'intérieur » ; le cookie part alors et la
  page s'affiche sans reconnexion. Vérifié dans Chromium.
- Passkey proposée en premier sur écran tactile. La proposition automatique
  dans le champ « Nom » (WebAuthn conditionnel) n'est **pas** faite : non
  testable ici sur iPhone, et la connexion par passkey y a déjà été fragile.

### 34.6 Machine muette (retour du 16/11)

« Un agent muet ne devrait rien remonter d'autre. » Cause : le serveur
écrivait `mirador_modele_service` (services attendus par un modèle) même
pour une machine muette ; l'état des services n'arrivant plus, la règle
`ServiceDuModeleAbsent` les croyait tous désinstallés.

- Les services attendus ne sont écrits que pour une machine vue depuis
  moins de 3 min (`interne.go`). Plus court que le « pour » de la règle
  (15 min) : la série disparaît avant que l'alerte ne parte. Les autres
  séries du modèle restent écrites (règles importées toujours remplacées).
- Affichage : les alertes inhibées ou dont le parent est en panne vont dans
  un bloc replié « Masquées par une panne », hors compte. Silences et
  maintenances restent dans la liste.

**Coût** (objectif serveur < 256 Mio, < 5 % d'un cœur : inchangé) :

- mémoire : une table de plus pour les noms inconnus, bornée à 10 000
  compteurs (environ 1 Mo au pire, vide en temps normal) ; rien d'autre ;
- CPU : page d'une machine, **4 courbes demandées au chargement au lieu de
  13** sur un écran 1440 × 900, **0 sur téléphone** avant défilement
  (mesuré dans Chromium, serveur de démonstration) ;
- disque : aucune écriture ajoutée ; binaire + ~60 Ko (icônes 45 Ko,
  manifeste, styles et scripts).

**Menaces** :

- page relais : seulement pour afficher une page (GET, navigation, document)
  sans cookie, vers un chemin de ce site vérifié (`suiteLocale`) ; une
  écriture venue d'un autre site reste refusée (origine + jeton CSRF + cookie
  Strict). Le cookie n'est pas affaibli. Ce que le relais change : un lien
  d'un autre site ouvre la page connectée, comme avec un cookie « Lax » ;
  aucun GET ne modifie d'état ;
- `suite` : chemin local seulement, jamais les pages de connexion ni les
  adresses des scripts, 512 caractères au plus, gardé dans la session ;
- boîte du code 2FA : simple confort, tout est vérifié par le serveur ;
- manifeste et icônes : publics, sans donnée ; pas de service worker, donc
  pas de cache de pages ni de code qui survit à une mise à jour.

**Non fait, noté** : copie d'un secret SNMP chiffré vers la portée d'un
autre collecteur par l'import (admin avec code) ; assistant root : le
fichier ouvert est le chemin trouvé, pas le chemin réel vérifié (course
possible seulement pour qui écrit déjà dans `/etc/…`, et seuls le nom et
les dates d'un certificat sortent) ; actions GitHub non figées par empreinte.

## 35. Notifications push et pastille de l'icône (demande du 16/11) **[Validé le 16/11]**

Suite de § 34.3 (« fais ceci : notifications push, pastille sur l'icône »).

### 35.1 Choix

- **Canal « application »**, comme les autres : il peut être principal ou
  secours (décision du 10/11 : un seul canal à la fois). En plus, réglage
  **Copie** (coché par défaut) : quand un autre canal porte le message, les
  appareils abonnés le reçoivent aussi. Sans copie, la pastille ne serait
  à jour que si l'application était le canal principal.
- La copie **ne compte pas pour la bascule** ni pour la file d'attente : un
  téléphone éteint n'est pas une panne. Sans appareil abonné, rien n'est
  fait ni noté. Elle est notée dans l'historique des envois (« … (copie) »).
- Mode ombre : rien ne part, comme pour les autres canaux.
- **Chaque compte abonne ses appareils** (« Mon compte »), 10 au plus ; code
  2FA ou mode administration. Tous les comptes actifs reçoivent les mêmes
  alertes (pas de choix par règle ou par personne).
- **Pastille** : nombre d'alertes actives non prises en charge, envoyé dans
  chaque notification ; remise à jour à chaque page ouverte (`push.js`).

### 35.2 Technique, sans dépendance

Paquet `internal/server/webpush` (~250 lignes, bibliothèque standard) plutôt
qu'une bibliothèque : chiffrement RFC 8291 / 8188 (ECDH P-256, HKDF,
AES-128-GCM), jeton VAPID RFC 8292 (ES256). Coût d'une dépendance évité :
licence à vérifier, code tiers dans le serveur.

- Clé VAPID du serveur : créée au premier besoin, clé privée chiffrée en
  base avec la clé des secrets (`notif.push.vapid`).
- Table `abonnements_push` (migration 0025) : adresse du service de push,
  clés de l'appareil, origine, nom d'appareil (« Chrome sur Android », tiré
  du navigateur ; le texte complet n'est pas gardé).
- `sw.js` (2,5 Ko), servi à la racine : affiche la notification, règle la
  pastille, ouvre la page au toucher. **Aucune interception de requête,
  aucun cache** (testé : pas de `fetch`, pas de `caches`).
- Abonnement refusé par le service (404 / 410) : effacé ; 30 échecs de
  suite : effacé aussi.

### 35.3 Coût

- CPU : **0,15 ms et 17 Ko passagers par appareil et par notification**
  (chiffrement + jeton, mesuré) ; 4 appareils servis en même temps.
- RAM : rien de permanent. Disque : une ligne par appareil, une écriture
  par envoi réussi (date du dernier envoi).
- Réseau : une requête HTTPS sortante par appareil et par notification.
- Binaire : + ~9 Ko de scripts ; aucune dépendance ajoutée.

Objectif serveur (< 256 Mio, < 5 % d'un cœur) : inchangé.

### 35.4 Menaces

- **Adresse de l'abonnement fournie par le navigateur** (donc par
  l'utilisateur, même en lecture seule) : le serveur n'appelle que les
  services de push connus (`fcm.googleapis.com`, `*.push.apple.com`,
  `*.push.services.mozilla.com`, `*.notify.windows.com`, `jmt17.google.com`),
  en HTTPS, port 443, sans redirection, et jamais une adresse interne
  (contrôle de l'adresse réellement jointe, comme ntfy). Pas de SSRF.
- **Contenu** : chiffré pour l'appareil ; le service de push ne voit que
  l'adresse de l'interface (champ « sub » du jeton), l'heure et la taille.
- **Session volée** : s'abonner demande le code 2FA ou le mode
  administration ; abonnement et retrait sont dans l'audit (sans l'adresse
  de l'abonnement, qui vaut un secret et n'est jamais affichée ni
  journalisée).
- **Base volée** : sans la clé des secrets, pas de clé VAPID, donc pas
  d'envoi possible vers les appareils.
- **Compte désactivé ou supprimé** : plus servi ; abonnements effacés avec
  le compte.
- **Notification piégée** : le lien ouvert au toucher est toujours un
  chemin de ce site (`sw.js` refuse `//hôte` et `\`).
- **Service worker** : même origine, script embarqué, CSP inchangée ; sans
  gestion des requêtes, il ne peut ni garder ni modifier une page.
- **Avalanche d'essais** : une notification d'essai par session toutes les
  10 s.

### 35.5 Vérifications

- Vecteur de test de la RFC 8291 : corps chiffré identique à l'octet près
  (`TestVecteurRFC8291`).
- Hors dépôt : message déchiffré à l'identique par la bibliothèque
  `http_ece` (Node) et jeton vérifié par `jws`.
- Chromium : service worker actif à la racine, notification affichée à la
  réception d'un push, lien piégé ramené à « / », abonnement complet depuis
  « Mon compte » (appareil listé, marqué « cet appareil »).
- **Envoi réel accepté par le service de push de Google** (HTTP 2xx).
- **Non vérifié ici** : l'arrivée de la notification sur un vrai téléphone
  (iPhone, Android) et la pastille sur l'icône ; à faire chez toi.

### 35.6 Limites connues

- iOS : seulement dans l'application installée (iOS 16.4+). La pastille
  n'existe que pour une application installée (Android, iOS, ordinateur).
- Pas de notification « silencieuse » pour baisser la pastille : iOS exige
  qu'un push affiche quelque chose. Elle baisse au message « résolu » et à
  l'ouverture de l'application.
- Navigateur dont le service de push n'est pas dans la liste : refusé, avec
  le nom de l'hôte dans le message (à ajouter à `hotesPush`).


## 36. Page Machines plus claire (choix du 16/11 : B + C, page à part) **[Validé le 16/11]**

Maquettes A, B, C présentées le 16/11 ; choix : **B** (liste par site avec
filtres) + **C** (ajout guidé sur sa propre page). Les deux pastilles des
machines en attente sont acceptées.

### 36.1 Liste (`/machines`)

- En tête : nombre de machines, de sites, d'attentes ; bouton
  **+ Ajouter une machine** (administrateurs).
- **À approuver (N)** en haut, une ligne par machine (la plus ancienne
  d'abord) : nom modifiable, origine du nom, adresse et âge de la demande,
  site / type / groupe, « limiter à l'adresse », **Approuver** et
  **Refuser** côte à côte. 5 lignes au plus, puis « Voir les N autres »
  (`?attente=toutes`). Pas de « tout approuver » : approuver donne un token.
- Recherche (nom, site, type, groupe), filtres **Toutes / Problèmes /
  Agents / Collecteurs et équipements**, regroupement **Par site / Par
  groupe / Liste**. Tout est dans l'adresse
  (`/machines?vue=groupe&filtre=problemes&q=web`) : favori possible, pas de
  JavaScript. Valeurs inconnues ramenées au choix par défaut ; recherche
  bornée à 100 caractères.
- Un bloc repliable par site (ou groupe) : « N machines », « N problèmes »
  ou « tout va bien ». Problème = machine muette (plus de 5 min) ou mise à
  jour en échec. Dans un bloc : problèmes d'abord, puis par nom ; un
  équipement est placé sous son collecteur (« ↳ … relevé par … ») ; un
  collecteur remonte si l'un de ses équipements a un problème.
- Colonne « Adresse » retirée de la liste (elle reste sur la page de la
  machine). Refusées repliées en bas, « refusée » écrit en français.

### 36.2 Pastilles des machines en attente (indices, rien n'est bloqué)

- **nom à changer ?** : nom proposé par la machine (pas choisi au jeton)
  dans une liste fixe de noms d'hôte courants (`debian`, `ubuntu`,
  `localhost`, `raspberrypi`, `pve`…) ou commençant par `vps-`, `ip-`,
  `ubuntu-`, `debian-` (noms d'hébergeurs).
- **adresse inconnue** : l'adresse de la demande n'est dans le réseau
  (/24 IPv4, /64 IPv6) d'aucune machine approuvée (dernière adresse vue ou
  adresse d'enrôlement). Rien pour la première machine, ni pour une
  adresse illisible. Coût : nul (adresses déjà en base).

### 36.3 Ajout (`/machines/ajouter`, administrateurs)

- Étapes visibles : 1. Quoi ? (Machine Linux / Collecteur du LAN /
  Équipement sans agent, `?quoi=`), 2. Réglages (seulement les champs
  utiles ; envoi, mises à jour et durée du jeton repliés dans « Options »),
  3. Commande à coller (affichée **après** la création du jeton, bouton
  **Copier**), 4. Approuver (lien vers « À approuver »). Pour un équipement :
  token et réglages Telegraf affichés une seule fois, bouton Copier.
- Formulaires et contrôles inchangés (`POST /machines/jeton`,
  `POST /machines/equipement`, code 2FA) ; ils affichent maintenant cette
  page, et y reviennent en cas d'erreur.
- Noms **réservés** : `ajouter`, `jeton`, `equipement` (adresses de
  l'interface sous `/machines/`) refusés pour une machine (jeton, enrôlement,
  équipement, renommage). Sans cela la page d'une telle machine serait
  inaccessible.

### 36.4 Bug corrigé au passage

- Depuis § 35, `<body>` portait `data-alertes` (nombre d'alertes pour la
  pastille de l'icône). mirador.js le prenait pour une liste d'alertes : il
  triait et filtrait le premier tableau de la page, puis plantait. Effets :
  plus de cartes sur téléphone, plus de tri des tableaux, plus de bouton
  Copier sur la plupart des pages. Attribut renommé `data-nb-alertes`
  (test de non-régression).

### 36.5 Coût

- Tout est calculé à l'affichage, en mémoire, sur la liste des machines
  déjà lue (une requête SQL en plus : équipements → collecteur). Rien en
  base, aucune collecte. Mesure : voir PROGRES.md.

### 36.6 Menaces

- Recherche et filtres : lus dans l'adresse, ramenés à des valeurs
  admises, échappés par les gabarits ; jamais dans une requête SQL.
- Page d'ajout : réservée aux administrateurs (comme avant), jetons et
  tokens toujours affichés une seule fois, jamais gardés en clair.
- Les pastilles ne remplacent pas le jugement de l'admin : un attaquant
  qui a le jeton et une adresse « connue » n'en a pas. Elles aident
  seulement à voir l'inattendu.

## 37. Carte du parc, liste des versions, écran mural (demandes du 16/11) **[Validé le 16/11]**

### 37.1 « Le parc sur 24 h » avec beaucoup de machines (choix 1 + 2 + 3)

Avant : 100 machines au plus, les premières par ordre alphabétique (les
autres disparaissaient sans le dire), triées par nom, 20 px par ligne.

- **Tri par pic** sur 24 h, les plus chargées en haut (machines sans
  données en bas), dans chaque carte (processeur, mémoire).
- **10 lignes** d'office, puis « Voir les N autres » (mirador.js ; sans
  JavaScript, tout reste affiché).
- **Au-delà de 100** : les 100 plus chargées gardées, et « + N machines non
  affichées (les moins chargées) ».
- **Suit les filtres du tableau du parc** juste au-dessus (texte et
  « Afficher ») ; message si plus rien ne correspond. Une machine absente
  du tableau n'est montrée que sans filtre.
- Coût : aucune requête en plus (les deux requêtes de la carte, gardées
  5 min, renvoyaient déjà toutes les machines) ; un tri de quelques
  centaines de lignes.

### 37.2 Liste des versions à importer (5 dernières)

- « Importer une version signée » propose une **liste des 5 dernières
  versions** du dépôt, avec leur date ; « (déjà importée) » pour celles qui
  sont là ; la plus récente non importée est choisie d'office. Un champ
  « ou autre » garde la saisie d'une version plus ancienne.
- Source : flux Atom des Releases (`https://github.com/DÉPÔT/releases.atom`),
  **même hôte que les téléchargements** (rien à ouvrir de plus dans le
  pare-feu), sans clé d'API. Lu par le serveur, 1 Mo au plus, 4 s au plus ;
  gardé 10 min (1 min après un échec). Seulement pour les administrateurs.
- GitHub injoignable : message « liste indisponible » et le champ à taper,
  comme avant.
- Menaces : le flux n'est qu'une liste de noms ; chaque nom est vérifié
  (`vX.Y.Z`) avant d'être affiché ou utilisé, et la **signature** reste
  vérifiée à l'import. Un flux trafiqué peut au pire proposer un nom de
  version : l'import d'un binaire non signé par la clé est refusé.

### 37.3 Écran mural : rappel des alertes prises en charge

- Avant : les alertes acquittées n'y étaient pas, et l'écran affichait
  « Tout va bien » alors qu'il en restait.
- Maintenant : bloc **Prises en charge (N)** sous les alertes en cours,
  plus discret (bord pointillé, texte plus petit) : machine, alerte, par
  qui, jusqu'à quand, depuis quand ; 6 lignes au plus, puis « … et N en
  tout ». S'il n'y a que des alertes prises en charge : « Rien à traiter »
  au lieu de « Tout va bien ».
- Corrigé au passage : « depuis il y a 10 min » → « depuis 10 min ».

## 38. Réglages, Utilisateurs, Sécurité plus clairs (choix du 16/11 : R, N, U, S) **[Validé le 16/11]**

Maquettes présentées le 16/11 ; toutes retenues, barre d'enregistrement en
bas, dans la même pull request que § 36 et § 37.

### 38.1 Raccourcis retirés de la page Tableaux

- « Logs » et « Flux entrants bloqués » n'étaient que des liens vers des
  pages déjà dans le menu Logs : retirés. Le réglage `tableaux.pages`
  éventuellement en base est ignoré.

### 38.2 Bloc « Général » des notifications rangé à sa place

| Réglage | Avant | Maintenant |
|---|---|---|
| Mode (ombre / actif) | liste dans « Général » | bandeau en haut de Notifications, bouton « Activer l'envoi » / « Passer en ombre » (code 2FA) |
| Adresse de l'interface (lien dans les messages) | « Général » | Réglages › Interface, carte « Adresse de cette interface » |
| Fuseau des messages | « Général » (doublon) | **un seul fuseau**, celui de Réglages › Interface ; l'enregistrer aligne celui des messages (message tant qu'ils diffèrent) |
| Regrouper par (étiquettes) | « Général » | carte « Routage par gravité » |
| Règles « machine en panne » | « Général » | Alertes › Silences et maintenances › Dépendances |

- Stockage inchangé (réglages des notifications) : export / import YAML
  identiques. Le formulaire des notifications **garde** ces valeurs quand
  elles n'y sont plus (test : le formulaire de la page est renvoyé tel quel).

### 38.3 Notifications (N)

- Résumé en tête : principal et son état, secours (orange si aucun), file
  d'attente, heartbeat. Bandeau « Envoi des notifications » (mode).
- Une **carte par canal** : icône, état (« Actif · principal », « En
  panne », « Inactif »), une ligne utile, « Régler ▾ » (actif) ou
  « Configurer ▾ » (inactif) qui déplie ses champs, « Tester ».
- « Principal, secours, bascule » : vérifications et adresses privées
  repliées dans « Avancé ». Derniers tests et comparaison vmalert repliés.
- **Barre d'enregistrement collée en bas** (sur ordinateur) : « N
  changements non enregistrés », « Rétablir les valeurs par défaut » en
  simple lien, « Inverser », code 2FA, « Enregistrer ».

### 38.4 Accueil des Réglages (R)

- Chaque carte : icône et **état du moment** (pastille orange = à
  regarder) : canaux et mode ; place prise sur le plafond (jauge) ;
  dernière sauvegarde (orange si aucune ou plus de 2 jours) ; jours restants
  du certificat le plus proche de sa fin (orange sous 14 j) ; tailles des
  listes ; fuseau et adresses à renseigner ; dernier export (journal d'audit).
- « Ailleurs dans mirador » : une liste de liens (au lieu de 6 cartes),
  avec « 3 comptes » et « N points à regarder » (bilan de sécurité).

### 38.5 Utilisateurs (U)

- « + Nouveau compte » en haut ; formulaire de création sur une ligne.
- Résumé : comptes actifs, admins, sans 2FA, désactivés.
- Pastilles : rôle, 2FA (ou « à créer »), passkeys, « pas de codes de
  secours », état ; « vous » ; dernière connexion en « il y a… ».
- « Modifier ▾ » : un bouton par action (rôle, mot de passe, effacer la
  2FA, désactiver / réactiver, supprimer en rouge) au lieu d'une liste
  « Action » ; code 2FA toujours demandé, comme avant.

### 38.6 Sécurité (S)

- **Bilan** en tête : ✓ ce qui va bien, ! ce qui est à regarder (comptes
  sans 2FA, interface ouverte à toutes les adresses), avec un lien.
- Trois cartes : Sessions, Verrouillage, Accès. Les durées se saisissent
  dans l'**unité affichée** à côté du champ (« 30 » min, « 12 » h) ; une
  durée écrite (« 1h30m ») reste acceptée et s'affiche telle quelle.
- Barre d'enregistrement en bas, « Rétablir » en simple lien.
- Sessions : « cette session », heures en « il y a… », **« Fermer toutes
  les autres »** (journal d'audit : `sessions_fermees`).
- L'avertissement « Votre adresse… à confirmer sous 2 min » reste visible
  en mode « Sans aides ».

### 38.7 Corrigé au passage

- Conservation : colonne « Limites » coupée (formulaire trop étroit).
- Utilisateurs : plus de flèches de tri sur la colonne des actions.

### 38.8 Coût et menaces

- Affichage seulement : lectures en base à l'ouverture des pages (réglages,
  comptes, passkeys, une requête sur le journal d'audit). Rien de collecté,
  rien gardé en mémoire.
- Mêmes contrôles qu'avant : code 2FA (ou mode administration) pour les
  réglages, code 2FA à chaque action sur un compte ; le passage en mode
  actif reste refusé si le canal principal n'est pas configuré.
- « Fermer toutes les autres » : réservé aux admins, comme « Fermer », et
  ne ferme jamais la session qui le demande.

## 39. Site injoignable et page des coupures (demande du 16/11) **[Fait, en service, pas encore essayé]**

Contexte : le 16/11 à 10:31, le site de l'utilisateur a perdu internet.
Toutes ses machines se sont tues ; mirador (sur le VPS) envoyait une alerte
`AgentMuet` par machine.

### 39.1 Un seul message pour un site injoignable

- **Machines d'un site** : agents et collecteurs approuvés, avec un site,
  vus dans les dernières 24 h ; les équipements relevés par un collecteur
  ne comptent pas (ils suivent déjà leur collecteur par la dépendance).
  Au moins 2 machines, sinon rien ne change.
- **Site injoignable** : chacune de ses machines a une alerte de panne
  active (réglage « règles de panne » : `AgentMuet`, `ProxmoxMuet`…).
  Calculé par l'aiguillage des notifications toutes les 5 s, à partir des
  alertes actives : pas de règle de plus, pas de métrique de plus.
- **Attente** : la panne d'une machine qui partage son site est annoncée
  2 min après son début (`AttenteSite`), le temps que les autres machines
  coupées en même temps aient aussi leur alerte (`AgentMuet` évaluée chaque
  minute). Coût : une machine seule en panne est annoncée 2 min plus tard.
- **Regroupement** : les pannes des machines d'un site injoignable passent
  dans un groupe « site » : **un message** « 📡 Site X injoignable » (une
  ligne : machines muettes, depuis quand, lien vers la page des coupures),
  puis les rappels habituels (2 h pour une critique).
- **Retour** : les machines reviennent à quelques secondes d'écart ; le
  message de retour attend jusqu'à 3 min (`AttenteRetourSite`) qu'elles
  soient toutes revenues : **un message** « ✅ Site X de nouveau
  joignable », durée de la coupure, machines revenues.
- Les alertes restent une par machine (page Alertes, prise en charge,
  historique) : seul l'envoi est regroupé. Titre court pour le push, ntfy
  et l'e-mail (« Site X injoignable (N machines) »).
- **Bandeau** sur l'accueil et la page Alertes tant que le site est
  injoignable, avec un lien vers la coupure.

| Choix | Raison | Coût |
|---|---|---|
| Calcul dans l'aiguillage, pas une règle | une règle passerait par une métrique écrite chaque minute : 1 à 2 min de retard, donc des messages par machine avant celui du site | 57 µs toutes les 5 s pour 300 machines toutes en panne (banc), ~0,001 % d'un cœur ; une requête SQL de plus par minute |
| Toutes les machines du site, pas « la plupart » | pas de faux « site injoignable » quand une machine sur trois redémarre | une coupure partielle (une machine sur le 4G) donne des messages par machine, comme avant |
| Machines vues dans les 24 h | une machine éteinte depuis longtemps ne bloque pas la détection | — |

Menaces : rien de nouveau exposé (calcul interne, pas de réglage, pas de
saisie). Le seul risque est de retarder une alerte de panne de 2 min : on
le garde court et seulement pour les machines qui partagent un site.

### 39.2 Page « Coupures » (Alertes › Coupures) **[Vérifiée le 18/11]**

Vérifiée sur la vraie coupure (16/11 10:30 → 18/11 10:11, environ 47 h 40) :
la page affichait une fin au 17/11 10:30 (23 h 59), fausse à cause du
défaut d'AgentMuet corrigé au § 45. La règle importée
`ProxmoxMuet` n'existe pas chez lui : rien à désactiver.

Limite connue (vue le 18/11) : `AgentMuet` lit `lag(node_uname_info[1d])`.
Au-delà de 24 h sans aucune donnée, la série sort de la fenêtre, `lag()`
ne renvoie plus rien et l'alerte passe « résolue » à tort (message
« Résolu », fin de coupure fausse). Sans effet le 16/11 (retour à 23 h 59).
Corrigée le 18/11 : § 45.

- **Coupures retrouvées dans l'historique des alertes** (30 jours) : au
  moins 2 machines d'un même site en panne à moins de 10 min d'écart.
  Marche aussi pour une coupure d'avant cette version (celle du 16/11).
  Machines sans site : regroupées sous « (sans site) ».
- **Bilan par machine**, lu dans la base de métriques :
  - relevés reçus pour la coupure (`node_uname_info`), comparés à l'heure
    d'avant : 0 % tant que la machine est muette, ~100 % une fois rattrapée ;
  - taille maximale de la file d'attente de l'agent
    (`mirador_agent_queue_bytes`), en % du tampon par défaut (8 Mo) ;
  - lots jetés (file pleine) : `mirador_agent_queue_dropped_total` et
    `mirador_logs_queue_dropped_total` ;
  - autonomie du tampon : 8 Mo / débit envoyé dans l'heure d'avant
    (`mirador_agent_sent_bytes_total`), et l'heure où il déborderait ;
  - état : « gardées dans le tampon », « tampon sans doute plein »,
    « rattrapage en cours », « rattrapé », « trou : N lots jetés ».
- Mesure (banc, 2 machines, 5 h de relevés à 30 s) : 3 à 9 ms, 18 Ko de
  HTML ; 7 requêtes par machine, seulement à l'ouverture de la page ; rien
  en base, rien en mémoire entre deux pages.
- Limite : le tampon de 8 Mo est la valeur par défaut ; un agent réglé
  autrement (configuration distante) a une autre autonomie.

Menaces : page en lecture (comme Alertes) ; le site et la date viennent de
l'adresse et ne servent qu'à choisir parmi les coupures trouvées ; les noms
de machines sont vérifiés (`reValeurVariable`) avant d'entrer dans une
requête.

### 39.3 Écarts vus dans la comparaison vmalert pendant la coupure

- `ProxmoxMuet` manquante chez mirador : normal, la règle importée lit le
  metric server de Proxmox (`cpustat_cpu`), que mirador ne reçoit pas. La
  panne du nœud est couverte par `AgentMuet`. À désactiver dans Règles.
- `ServiceDuModeleAbsent` en trop (10:54 → 17:28) : défaut déjà corrigé
  le 16/11 (§ 34.6 : services attendus écrits seulement pour une machine
  qui répond) ; la fin à 17:28 correspond sans doute à la mise à jour du
  serveur (à confirmer).
- `AgentMuet` de `dhcp2` en trop 6 min (10:30 → 10:36) : mirador a vu la
  machine muette avant vmalert ; explication probable : les deux chaînes de
  données sont différentes (agent mirador d'un côté, Alloy de l'autre). Pas
  un défaut de mirador.

## 40. Étape 7 préparée : guide de bascule finale (demande du 16/11) **[Validé le 18/11]**

`docs/migration/bascule-finale.md` : arrêt de l'ancienne stack en 5 phases, chacune
réversible par une commande, **rien d'effacé avant la phase E** :

| Phase | Quoi | Retour arrière |
|---|---|---|
| 0 | liste de contrôle (agents partout avec leur site, 7 jours de comparaison, heartbeat HetrixTools dans mirador, sauvegarde, mesure 24 h) | — |
| A | arrêt d'Alertmanager (fin des alertes en double) | `docker start` |
| B | machines : arrêt d'Alloy, des scripts `obs-*`, de `smartctl_exporter`, du metric server Proxmox | `systemctl enable --now` |
| C | VPS : arrêt de VictoriaMetrics, VictoriaLogs, vmalert(-logs), Grafana ; nginx nettoyé (copie gardée) | `docker start`, copie de nginx |
| D | réseau Docker dédié `mirador` (reporté au § 18.27) | copie du compose et de `server.conf` |
| E | nettoyage, au moins 30 jours après, sur validation | aucun (définitif) |

| Choix | Raison | Coût |
|---|---|---|
| `docker stop` + `--restart=no`, pas `docker compose down` | retour arrière en une commande ; rien n'est effacé | les volumes de l'ancienne stack gardent leur place disque jusqu'à la phase E |
| Une machine à la fois, `srv-test` d'abord | une erreur ne touche qu'une machine | quelques jours de plus |
| Lignes nginx et noms des services confirmés par une sortie collée | je n'ai pas accès au VPS : pas de commande devinée qui modifie | un aller-retour de plus |

Gain attendu : ~770 Mio de RAM rendus (SPEC § 2.1), à mesurer après la
phase C.

Menaces :
- Perte des notifications pendant la bascule : Alertmanager arrêté
  seulement quand mirador est en mode actif, testé, avec le heartbeat
  externe (HetrixTools) qui prévient si mirador se tait.
- Perte de données : rien d'effacé avant 30 jours ; les agents gardent
  ~19 h de données pendant un changement de réseau.
- Phase D : `MIRADOR_PROXY` faux → adresses des machines mal lues
  (refusées) ; le serveur refuse déjà de démarrer sans proxy ni TLS sur une
  écoute ouverte ; corriger et relancer, rien n'est perdu. Réseau dédié :
  plus aucun autre conteneur ne joint mirador sans passer par nginx.
- Grafana : **non gardé (décision du 23/11)** ; l'API de lecture
  compatible Prometheus du brief (facultative) n'est pas faite. Grafana
  s'arrête avec l'ancienne stack en phase C ; ses tableaux sont remplacés
  par ceux de mirador (import Grafana déjà fait, § 18).

## 41. Derniers logs joints aux messages d'alerte (idée de Beszel, demande du 17/11) **[Validé le 18/11]**

Idée reprise de Beszel (qui joint les logs d'un conteneur « unhealthy ») ;
**aucun code repris**, réécrit pour mirador.

- Pour une alerte **nouvelle** d'un message d'alerte, le message contient
  « 📄 Derniers logs : » et les 5 dernières lignes, dans l'ordre :
  - étiquette `name` en `.service` (`ServiceSystemdEnEchec`,
    `ServiceRedemarreEnBoucle`…) : logs de cette unité sur la machine ;
  - étiquette `name` sans `.service` (règles des conteneurs Docker :
    `ConteneurNonSain`, `ConteneurRedemarreEnBoucle`, OOM d'un conteneur…) :
    logs de ce conteneur ;
  - `OomKiller` : lignes du noyau « Out of memory: Killed process … ».
- Période : depuis le début de la condition moins 10 min (24 h au plus).
- Pas d'extrait pour les rappels, les fins, ni le message d'un site
  injoignable. 3 alertes au plus par message, 160 caractères par ligne,
  caractères de contrôle retirés.
- Réglages › Notifications › Routage : case « Joindre les 5 dernières lignes
  de logs… », cochée par défaut.

| Choix | Raison | Coût |
|---|---|---|
| Recherche dans le stockage du serveur, pas une demande à l'agent | les logs y sont déjà ; l'agent n'ouvre aucun port et ne reçoit pas d'ordre | 1,5 ms et 1,5 Mo temporaires par recherche (banc : 24 h, 200 000 lignes, 10 machines) |
| Limites serrées (200 blocs, 2 s, 1 travailleur ; 3 s par message) | un message ne doit jamais attendre ; une recherche lente est abandonnée, le message part sans extrait | — |
| Choix d'après les étiquettes, pas une liste par règle | marche aussi pour une règle ajoutée plus tard avec la même étiquette | une règle dont `name` n'est ni un service ni un conteneur ne trouve rien : pas d'extrait |

Menaces :
- **Des logs quittent le serveur** (Telegram, e-mail, ntfy, push) : ils
  sont déjà masqués par l'agent (mots de passe, jetons, règles de masquage)
  avant d'arriver ; la case permet de tout couper.
- Texte des logs hostile (balises, retours à la ligne) : échappé en HTML,
  caractères de contrôle remplacés, longueur bornée ; le message entier
  reste coupé proprement à la limite du canal.
- Charge : une recherche par alerte nouvelle concernée, plafonnée (voir
  ci-dessus) ; une rafale d'alertes reste bornée à 3 recherches par message.

## 42. Conteneurs, Services, Paquets, détail au clic (idées de Beszel, demande du 17/11) **[Validé le 18/11]**

Idées reprises de Beszel après maquettes validées le 17/11 (captures) ;
**aucun code repris**.

### 42.1 Page « Conteneurs »

- Menu : « Conteneurs » sous « Machines », avec un compteur orange (non
  sains + arrêtés alors qu'ils devraient redémarrer, mêmes conditions que
  `ConteneurNonSain` et `ConteneurArrete`). Aussi dans « Aller à… » (Ctrl K)
  et en lien depuis « Les plus gourmands » de chaque machine.
- Quatre tuiles (en marche, non sains, arrêtés, redémarrés sur 24 h) ; un
  tableau, problèmes en premier : conteneur (et projet compose), machine,
  état, santé, processeur (part de toute la machine), mémoire (et limite),
  redémarrages sur 24 h, depuis quand, bouton « Logs » (page Logs filtrée).
- Filtres machine et état (dans l'adresse), tri par colonne et « Filtrer
  ce tableau » comme les autres tableaux.
- **Agent** : une série de plus par conteneur en marche,
  `node_docker_container_started_timestamp_seconds` (date lue dans la
  réponse déjà demandée à Docker, rien de plus). Agent ancien : « — ».

### 42.2 Bloc « Services » (page machine)

- Placé après les alertes, avant « En ce moment ». Replié, sauf si un
  service est en échec (ouvert d'office) ; sinon le choix est retenu par
  le navigateur. Flèche › / ⌄, désormais la même sur tous les blocs
  repliables de l'interface.
- Onglets Tous / À regarder (en échec + arrêtés) / Au démarrage /
  Surveillés ; tri, filtre, bouton « Logs » (page Logs filtrée sur l'unité).
- Rien de nouveau collecté : `node_systemd_unit_state`,
  `node_systemd_unit_enabled_active`, `node_systemd_service_restart_total`.
  L'agent n'envoie pas l'état « actif » de chaque unité (écarté le 09/11) :
  un service ni en échec ni lancé au démarrage est « À la demande ». Les
  services du système (systemd-*, getty, dbus…) sont cachés, sauf en échec.

### 42.3 Bloc « Paquets à mettre à jour » (page machine)

- Même place, même pliage ; ouvert d'office si l'alerte
  `MisesAJourSecuriteEnAttente` est en cours. Paquet, version installée,
  nouvelle version, sécurité ou non ; « Redémarrage nécessaire » ; la
  commande à lancer (mirador n'installe jamais rien).
- **Agent** : la simulation `apt-get --simulate dist-upgrade` (déjà lancée
  toutes les 6 h) est lue en entier : une série
  `apt_upgrade_package{package, from, to, security}` par paquet, **200 au
  plus** (le nombre total reste juste), champs bornés (128 / 64 caractères).
  Agent ancien : le nombre seulement, avec une phrase qui le dit.

### 42.4 Détail au clic

- Les tuiles « En ce moment » (CPU, mémoire, disque, swap, charge) et
  4 liens ouvrent un panneau à droite (plein écran sur téléphone) :
  processeur par cœur et répartition du temps (user, system, iowait…),
  mémoire détaillée et swap, disques (place par point de montage, lecture,
  écriture, occupation par disque), réseau par interface (reçu, envoyé,
  erreurs) ; conteneurs les plus gourmands. Onglets pour passer de l'un à
  l'autre ; fermeture par bouton, Échap ou clic à côté.
- `GET /machines/{nom}/detail/{cpu|memoire|disques|reseau}` : fragment pour
  la page, page complète sans JavaScript (ou dans un nouvel onglet).

### 42.5 Coût mesuré (banc : 10 machines, 200 conteneurs, 60 services par machine, 16 cœurs)

| Quoi | Temps | HTML | Mémoire allouée (libérée ensuite) |
|---|---|---|---|
| Page Conteneurs (200) | 86 ms (cache froid) | 126 Ko | 4,3 Mo |
| Page machine avec Services (60) et Paquets | 26 ms | 78 Ko | 3,5 Mo |
| Panneau CPU (16 cœurs) | 5 ms | 3 Ko | 0,4 Mo |
| Compteur du menu (chaque page) | 1 requête, gardée 20 s | — | — |

Séries en plus : 1 par conteneur en marche ; 1 par paquet en attente
(200 au plus par machine, quelques-unes en général). Rien en base, rien
gardé en mémoire entre deux pages.

### 42.6 Menaces

- Noms de paquets, de services et de conteneurs : valeurs envoyées par
  l'agent, affichées échappées (html/template) ; dans les liens, encodées
  (`url.Values`) ; un nom de machine n'entre dans une requête qu'après
  vérification (`reValeurVariable`).
- Panneau : fragment HTML du serveur (gabarit échappé) inséré dans la
  page, aucun script ; adresse refusée (404) si la machine ou la rubrique
  est inconnue. Lecture seule, mêmes droits que la page machine.
- L'agent ne lance rien de nouveau : la commande apt est la même qu'avant
  (chemin et arguments figés, sans root) ; seule sa sortie est lue en plus.
- `localStorage` : seulement l'état plié / déplié (aucune donnée).

## 43. Pages de connexion refaites (demandes du 17/11 : « plus classe », puis style « A ») **[Validé le 18/11]**

- Première version (présentation à gauche, formulaire à droite), puis
  4 maquettes présentées (A Nuit, B Console, C Topographie, D Aperçu) :
  **A choisi le 17/11**.
- Style « Nuit » : carte centrée, semi-transparente (flou d'arrière-plan),
  sur fond bleu nuit avec une grille de points et un halo bleu ; logo,
  « Connectez-vous pour voir votre parc. » (sans titre visible : « Bon
  retour » retiré le 17/11 ; titre caché pour les lecteurs d'écran), champs avec
  icône, bouton bleu clair « Continuer → », séparateur « ou » avant la
  passkey ; en bas : « Connexion chiffrée · 2FA obligatoire · mirador-stack,
  logiciel libre ».
- **Toujours sombre**, même quand le système est en mode clair : les
  couleurs de l'interface sont redéfinies pour ces pages seulement
  (champs, boutons, messages d'erreur, liens suivent).
- Même cadre pour toutes les pages hors connexion : code 2FA (champ large,
  chiffres espacés), code de secours, création de la 2FA (QR code sur fond
  blanc), premier administrateur. Téléphone : la même carte ; sur écran
  tactile, la passkey reste en premier (§ 34).
- Coût : quelques règles CSS et un SVG en ligne ; aucun script, aucune
  image, aucune police nouvelle.
- Menaces : **rien sur le parc n'est montré avant connexion** (ni nom de
  machine, ni chiffre). Noms des champs, formulaires, jeton CSRF, passkey
  et limites de tentatives inchangés ; connexion complète vérifiée dans
  Chromium (mot de passe faux, puis bon mot de passe et code 2FA).

## 44. « Réessayer la mise à jour » / « Mettre à jour maintenant » (demande du 18/11) **[Validé le 18/11]**

Constat : une machine affichait « Mise à jour en échec » (0.3.1) sans moyen
de relancer. L'agent note l'échec (`echec.json`) et ne retente jamais la
même version (choix de l'étape 2 : pas de boucle d'essais).

- Fiche de la machine, juste après les alertes : bloc **Mise à jour** quand
  une mise à jour a échoué (raison affichée) ou qu'une version assignée
  n'est pas encore installée ; bouton **Réessayer la mise à jour** ou
  **Mettre à jour maintenant** (admin, code 2FA ou mode administration,
  audit `maj_forcee`). La pastille « Mise à jour en échec » de la liste des
  machines mène à ce bloc.
- Effets (`flotte.ForcerMaj`) : la version reste celle assignée et signée ;
  - fenêtre horaire ignorée 24 h pour cette machine ;
  - l'agent est réveillé tout de suite (même canal que « Actualiser » ;
    les agents à jour vérifient la mise à jour dans la seconde, les anciens
    à leur rythme, 15 min au plus) ;
  - nouvelle capacité **`reessai`** : le serveur ajoute `reessai` (heure de
    la demande) à la réponse de mise à jour, **seulement** aux agents qui
    l'annoncent (les anciens refusent tout champ inconnu). L'agent oublie
    l'échec s'il est plus ancien que la demande et retente ; s'il échoue
    encore, il faut une nouvelle demande (pas de boucle).
- Agent trop ancien : le bloc donne la commande à lancer une fois
  (`sudo rm …/bin/echec.json`), puis le bouton.
- Corrigé au passage : l'agent n'efface plus jamais son message d'erreur de
  mise à jour ; il le garde maintenant seulement tant que l'erreur dure.

| Choix | Raison | Coût |
|---|---|---|
| Une demande datée, comparée à la date de l'échec | un clic = un essai ; jamais de boucle d'essais qui ferait redémarrer l'agent sans fin | une colonne (`maj_forcee_le`), une lecture en base par demande de mise à jour |
| Champ envoyé seulement aux agents qui annoncent `reessai` | les agents déjà installés refusent une réponse avec un champ inconnu : leurs mises à jour casseraient | — |
| Réveil par l'actualisation existante | aucun port ouvert sur l'agent, aucune nouvelle connexion | aucun |

Menaces :
- Rien de nouveau n'est installable : seule la version assignée, publiée et
  signée, vérifiée par l'agent (signature, empreinte, anti-retour arrière,
  self-test, retour automatique). Le bouton change seulement *quand*.
- Action réservée aux admins, code 2FA (ou mode administration), journal
  d'audit ; l'ancien agent relance aussi son assistant root (comme
  « Actualiser »), sans autre effet.
- La colonne « Santé » de la page Conteneurs affiche « — » (au lieu de « pas
  de test » répété) avec une légende (retour du 18/11).

## 45. AgentMuet ne se ferme plus seule après 24 h (défaut vu le 18/11) **[Validé le 18/11]**

### 45.1 Le défaut

- Règle reprise de vmalert : `min by (instance) (lag(node_uname_info[1d])) > 60`.
- `lag()` ne voit que les points des dernières 24 h. Après 24 h sans
  aucune donnée, la série sort de la fenêtre : plus de résultat, l'alerte
  passe « résolue » alors que la machine est toujours muette.
- Effets : faux message « Résolu », fin de coupure fausse (page Coupures),
  bilan lu trop tôt (relevés, file d'attente, lots jetés lus jusqu'à 1 h
  après une « fin » qui n'en est pas une).
- Coupure du 16/11 : les deux machines sont « revenues » exactement 24 h
  après leur dernière donnée, avec 0 % de relevés reçus et une file
  d'attente vide : c'est la signature de ce défaut.
- Même défaut dans vmalert (même expression), qui n'envoie plus rien depuis
  le mode actif de mirador.

### 45.2 La correction

- Le serveur note l'heure des dernières métriques reçues de chaque machine
  (en mémoire, à chaque envoi accepté) et l'écrit chaque minute dans une
  série interne : `mirador_machine_derniere_metrique_timestamp_seconds{instance}`.
  Avant toute réception depuis le démarrage : `vu_le` (en base).
  Pas pour les équipements relevés par un collecteur (pas de
  `node_uname_info`, AgentMuet ne les concerne pas).
- Nouvelle expression :
  ```
  min by (instance) (lag(node_uname_info[1d])) > 60
  or on (instance)
  max by (instance) (time() - mirador_machine_derniere_metrique_timestamp_seconds) > 82800
  ```
  - 1re partie inchangée : alerte en 1 à 2 min, comme avant.
  - 2e partie : prend le relais à partir de 23 h (1 h de recouvrement),
    mêmes étiquettes `{instance}`, donc la même alerte continue (pas de
    « Résolu » puis nouvelle alerte).
  - Machine qui répond : la 2e partie est fausse (dernière réception de
    moins de 2 min, même avec le retard d'une minute de la série interne).
- Appliquée seule :
  - au démarrage du serveur, aux règles en base dont l'expression est
    exactement l'ancienne (espaces mis à part) ; trace dans l'audit
    (« modifiée par mirador ») et note sur la règle ;
  - à l'import d'un fichier vmalert (classée « approchée » dans le rapport).
  - Une règle déjà modifiée par l'utilisateur n'est pas touchée.

### 45.3 Coût

- Une série par machine, un point par minute (quelques Ko par jour).
- Évaluation : 3,3 à 3,6 ms contre 3,8 à 4,0 ms avant (20 machines, 24 h
  de données, banc `BenchmarkAgentMuet`) : pas de surcoût.

### 45.4 À savoir

- Une machine arrêtée pour de bon reste en alerte tant qu'elle est dans le
  parc (avant, l'alerte se fermait seule au bout de 24 h). La supprimer,
  ou la mettre en sourdine, quand elle est retirée.
- Redémarrage du serveur : rien à faire, `vu_le` sert de point de départ.
- Vérifié sur le serveur le 18/11 : « règles d'alerte corrigées (SPEC § 45)
  nombre=1 » au démarrage, expression en deux parties, série présente pour
  dhcp-2 (17 s d'âge), règle évaluée sans erreur en 5 ms, aucune
  fausse alerte.

### 45.5 Menaces

- Rien de nouveau exposé : série écrite par le serveur lui-même, rien
  d'ouvert en plus.
- Une machine ne peut pas agir sur la série d'une autre : l'étiquette
  `instance` est imposée à l'ingestion.
- Une machine compromise pourrait envoyer cette série sous son propre nom
  et retarder sa propre alerte : elle le peut déjà en envoyant
  `node_uname_info`. Pas de risque nouveau.

## 46. Si les données disparaissent (idée de New Relic, demande du 18/11) **[Fait, validé le 25/11]**

Idée reprise de New Relic (« loss of signal ») : idée seulement, service
fermé, aucun code. Maquette validée le 18/11.

### 46.1 Le besoin

- Avant : quand une machine s'arrête, la série d'une alerte disparaît au
  bout de 5 min (fenêtre de PromQL) et l'alerte se **ferme** : faux
  « Résolu » (disque plein, mémoire…) alors que rien n'est réglé.
- Même défaut de fond que celui d'AgentMuet (§ 45), pour toutes les règles.

### 46.2 Le réglage (par règle)

- « Que faire » :
  - **Garder l'alerte ouverte** (défaut, choix du 18/11, pour toutes les
    règles, importées comprises) : tant que la machine n'envoie rien,
    l'alerte reste ouverte, marquée « Données absentes depuis… » ;
  - **Fermer l'alerte** : comportement d'avant ;
  - **Ouvrir une alerte « données absentes »** : une alerte part aussi pour
    une machine qui avait les métriques de la règle et n'envoie plus rien
    depuis le délai « au bout de » (10 min par défaut, 24 h au plus).
- Champs `absence` (vide = garder, `fermer`, `ouvrir`) et `absence_apres`
  dans la règle (base, export et import YAML mirador).

### 46.3 Fonctionnement

- « Machine muette » : plus aucune donnée depuis 90 s (deux relevés de
  30 s et une marge), pour la machine de l'étiquette `instance`.
- Heure des dernières données : tenue par l'ingestion à chaque envoi de
  métriques accepté (machine, collecteur et chaque équipement relevé) ;
  avant le premier envoi depuis le démarrage du serveur : `vu_le` en base
  (relu chaque minute).
- Alerte sans `instance`, ou machine supprimée du parc : jamais « muette »,
  l'alerte suit sa série comme avant.
- Retour de la machine : l'alerte est évaluée normalement (résolue si la
  condition est fausse, sinon elle continue).
- « Ouvrir » : une requête de plus pour ces règles seulement :
  `group by (instance) (present_over_time({__name__=~"métriques de la règle"}[délai + 30 min]))`.
  L'alerte ouverte porte `{instance}` et le résumé
  « <machine> : données absentes (règle …) ».
- Pas d'alerte pendant le délai de démarrage (3 min) : rien n'est ouvert
  pendant que les agents vident leur file.

### 46.4 Affichage et messages

- Listes d'alertes et page d'une alerte : pastille « Données absentes depuis
  26 h » (avec l'heure des dernières données sur la page de l'alerte).
- Message : ligne « 📡 Données absentes depuis 18/11 10:31 (26 h) : la
  machine n'envoie plus rien » quand l'alerte part déjà dans cet état.
- État tenu en mémoire par le moteur (recalculé à chaque évaluation, rien
  de plus en base).

### 46.5 Coût

- Par évaluation : une recherche en mémoire par alerte dont la série a
  disparu (rien sinon).
- « Ouvrir » : une requête de plus par évaluation de la règle (séries des
  métriques de la règle sur 40 min). À réserver à quelques règles.
- Mémoire : une entrée (nom, heure) par machine.

### 46.6 Menaces

- Rien de nouveau exposé. Une machine ne peut agir que sur son propre nom
  (nom imposé à l'ingestion) : elle peut retarder la fermeture de ses
  propres alertes en se taisant, pas celles d'une autre.
- Une alerte gardée ouverte ne renvoie pas de message (pas de répétition
  hors rappels réglés).

## 47. Suivi des changements (idée de New Relic, demande du 18/11) **[Fait, validé le 25/11]**

Idée reprise de New Relic (« change tracking ») : idée seulement, aucun
code. Maquette validée le 18/11.

### 47.1 Ce qui est repéré

| Type | Comment | Source |
|---|---|---|
| Paquets | lignes « upgrade » et « install » de `/var/log/dpkg.log`, lues au fil de l'eau par l'agent : `apt_package_installed{package, from, to}` = heure (48 h, 200 au plus) | agent (nouveau) |
| Redémarrage | nouvelle valeur de `node_boot_time_seconds` (le noyau changé y est cité) | métriques existantes |
| Noyau | `release` de `node_uname_info` changé sans redémarrage vu (rare) | métriques existantes |
| Agent | nouvelle version de `mirador_agent_info` | métriques existantes |
| Conteneur | heure de démarrage changée **sans** que le compteur de redémarrages automatiques bouge (redémarré à la main ou recréé) ; « recréé : image A → B » si l'image a changé (`node_docker_container_info{image}`, nouveau) | agent |
| Réglage | changements faits dans mirador pour la machine (audit, hors actions automatiques) | audit (existant) |

- Un plantage suivi d'un redémarrage automatique n'est **pas** un
  changement (déjà couvert par les alertes des conteneurs).
- Paquets installés à moins de 30 min les uns des autres : une seule ligne.
- Machine vue pour la première fois (ou tout premier tour) : rien n'est
  signalé, l'état est seulement noté.
- Après une installation, l'agent recalcule la liste « à mettre à jour »
  2 min plus tard au lieu d'attendre 6 h.

### 47.2 Fonctionnement

- Le serveur compare chaque minute (7 requêtes instantanées) avec la
  dernière valeur vue, gardée en base (`changements_etat`) : rien n'est
  répété après un redémarrage du serveur.
- Table `changements` (machine, heure, type, détail), gardée **90 jours**
  (migration 0027).

### 47.3 Affichage et messages

- Fiche machine : bloc repliable « Changements » (7 jours) : quand, type,
  détail, source ; ouvert d'office s'il y a eu un changement depuis 24 h.
- Courbes de la machine : traits pointillés existants (§ 31.1), avec en plus
  paquets, noyau et conteneurs (nom au survol).
- Message d'alerte : « 🔧 12m avant : 14 paquets mis à jour » quand la
  machine a changé dans l'heure qui précède le début de l'alerte.

### 47.4 Coût

- Agent : un `stat()` de dpkg.log par minute ; lecture des seules lignes
  nouvelles (4 Mio au plus au premier passage) ; quelques séries de plus
  (paquets des dernières 48 h, une série par conteneur pour l'image).
- Serveur : 7 requêtes instantanées par minute, quelques lignes en base
  par jour.

### 47.5 Menaces

- dpkg.log est lisible par tous sur Debian/Ubuntu : aucun droit de plus
  pour l'agent ; aucun programme lancé.
- Textes venus des machines (noms de paquets, images, versions) : bornés
  (128 et 200 caractères, détail 4 000 au plus), échappés à l'affichage
  (gabarits HTML, messages).
- Une machine ne peut écrire que sous son propre nom (nom imposé à
  l'ingestion).

## 48. Sondes de services (idée de New Relic, demande du 18/11) **[Fait, validé le 25/11]**

Idée reprise de New Relic (« synthetics ») : idée seulement, aucun code.
Maquette validée le 18/11.

### 48.1 Types d'essai

| Type | Essai | Réussi si |
|---|---|---|
| HTTP(S) | GET, 3 redirections au plus, corps lu jusqu'à 1 Mio | code attendu (200 à 399 par défaut), texte attendu présent ; certificat vérifié sauf case « ne pas vérifier » (LAN) |
| TCP | ouverture de connexion | connexion acceptée |
| Ping | un écho ICMP par le socket « ping » sans droits de Linux | réponse reçue |
| DNS | question A/AAAA posée au serveur choisi | au moins une adresse (ou l'adresse attendue) |

- Délai d'un essai : 10 s. Rythme : 60 s par défaut (30 s à 1 h).
  Seuil « lente » : 1 s par défaut (10 s au plus).
- 50 sondes au plus ; noms uniques.

### 48.2 Qui fait l'essai

- **Collecteur** (services du LAN) : la liste lui arrive dans sa
  configuration (`collecteur.services`), posée par le serveur. Un
  collecteur qui n'annonce pas la capacité `sondes` ne la reçoit pas (il
  refuserait toute la configuration).
- **Serveur** (vue de l'extérieur) : liste relue toutes les 30 s, une
  tâche par sonde. Adresses refusées après résolution : boucle locale,
  réseaux privés, lien local, multicast, adresse non spécifiée.
- Même code pour les deux (`internal/sondes`).

### 48.3 Données et alertes

- Séries (job="sondes", instance = collecteur ou `mirador-server`,
  étiquettes `sonde`, `type`, `cible`) : `mirador_sonde_succes`,
  `mirador_sonde_duree_secondes`, `mirador_sonde_lente`,
  `mirador_sonde_code_http`, et `mirador_sonde_erreur{erreur}` en cas
  d'échec (raison courte).
- Règles fournies : **SondeEnEchec** (critique, 1 min, soit deux essais),
  **SondeLente** (avertissement, 5 min).
- Liste gardée en base (réglage `sondes`), changements dans l'audit,
  collecteurs prévenus tout de suite (configuration en direct).

### 48.4 Interface

- Menu Supervision › **Sondes** (compteur des sondes en échec).
- Tuiles (total, OK, en échec, lentes, temps médian), tableau (problèmes
  en premier) : cible et ce qui est vérifié, depuis, état et raison,
  temps de réponse sur 1 h, disponibilité sur 24 h ; retrait.
- Ajout : administrateurs, code 2FA (ou mode administration).

### 48.5 Coût

- Collecteur et serveur : un essai par sonde et par minute (une requête
  réseau), 4 à 5 séries par sonde.
- Page : 6 requêtes à l'ouverture ; menu : une requête de plus par page.

### 48.6 Menaces

- Sondes du serveur : il ne peut viser ni lui-même ni le réseau Docker ou
  privé (refus après résolution du nom, à chaque connexion : un nom qui
  change d'adresse ne contourne pas le refus).
- Seuls les administrateurs (code 2FA) créent des sondes ; audit.
- Essais en lecture seule (GET, connexion, écho, question DNS), délai
  10 s, corps lu 1 Mio au plus : pas de charge sur les services visés.
- Certificat non vérifié seulement sur demande explicite (case cochée,
  montrée dans la liste).
- Textes venus des essais (raison de l'échec) : bornés à 160 caractères,
  échappés à l'affichage.

## 49. Disponibilité (idée de New Relic, demande du 18/11) **[Fait, en service, pas encore essayé]**

Idée reprise de New Relic (« service levels ») : idée seulement, aucun
code. Maquette validée le 18/11.

### 49.1 Ce qui est mesuré

- Par machine (agents, collecteurs, équipements) et par sonde : part du
  temps sans panne sur la période (30 jours, 90 jours, ce mois-ci).
- Panne d'une machine : alerte d'une « règle de panne » (Réglages ›
  Notifications : AgentMuet, ProxmoxMuet… les mêmes que pour les
  dépendances) portant son nom ; panne d'une sonde : SondeEnEchec.
- Maintenances ponctuelles déclarées pour la machine (`machine:NOM`) :
  retirées du temps d'arrêt. Les maintenances récurrentes et par sélecteur
  ne sont pas retirées (à faire si besoin).
- Une machine ajoutée pendant la période est comptée depuis son ajout.

### 49.2 Affichage

- Alertes › **Disponibilité** : objectif, taux atteint, un carré par jour
  (vert : aucun arrêt ; orange : moins d'une heure ; rouge : une heure ou
  plus ; gris : pas encore suivi ; détail au survol), arrêt / permis,
  marge restante (barre), « Dépassé de… ». Éléments sous l'objectif en
  premier.
- Objectif : 99,5 % par défaut, réglable par élément (administrateurs,
  code 2FA, entre 50 et 100 %), audit.

### 49.3 Coût

- Aucune nouvelle donnée : une requête SQL sur les alertes de la période
  et une sur les maintenances, calcul en mémoire à l'ouverture de la page.

### 49.4 Menaces

- Lecture seule pour tous les rôles ; objectifs réservés aux
  administrateurs (code 2FA), valeur bornée, audit.

## 50. Services (idée de New Relic, demande du 18/11) **[Fait, validé le 25/11]**

Idée reprise de New Relic (« workloads ») : idée seulement, aucun code.
Maquette validée le 18/11.

### 50.1 Principe

- Un service regroupe ce qui le fait marcher : machines, conteneurs
  (`machine/conteneur`), sondes (§ 48). Un élément peut être « clé ».
- État :
  - **en panne** : un élément clé a un problème (machine muette ou avec
    une alerte critique, conteneur arrêté ou non sain, sonde en échec, ou
    élément clé dont on ne reçoit rien) ;
  - **dégradé** : un autre élément a un problème, ou un élément clé n'a
    qu'un avertissement (sonde lente, alerte « warning ») ;
  - **OK** sinon.
- 30 services, 30 éléments par service au plus ; réglage `services_metier`
  en base, audit.

### 50.2 Alertes

- Le serveur calcule l'état chaque minute (même code que la page) et
  l'écrit dans `mirador_service_etat{service}` (0, 1, 2).
- Règles fournies : **ServiceEnPanne** (critique, 2 min), **ServiceDegrade**
  (avertissement, 10 min).
- Les alertes des éléments partent toujours (pas de masquage
  automatique) : à régler avec les inhibitions existantes si besoin.

### 50.3 Interface

- Supervision › **Services** : tuiles (en panne, dégradés, OK), une carte
  par service (problèmes en premier) : état, disponibilité sur 30 jours
  (pannes des éléments clés : machines et sondes, maintenances retirées),
  éléments avec leur état.
- Création, modification (nom, éléments : une ligne
  `[clé] machine|conteneur|sonde NOM`), suppression : administrateurs,
  code 2FA.

### 50.4 Coût

- Serveur : au plus 5 requêtes instantanées par minute (seulement s'il y a
  des services), une série par service.
- Page : les mêmes requêtes et deux requêtes SQL (disponibilité).

### 50.5 Menaces

- Lecture seule pour tous ; changements réservés aux administrateurs,
  validés (sortes connues, noms bornés), audit.
- Noms d'éléments affichés échappés (gabarits HTML).

## 51. Vue « ruche » (idée de New Relic, choix du 18/11 : onglet B) **[Fait, validé le 25/11]**

Idée reprise de New Relic (« Navigator ») : idée seulement, aucun code.
Emplacement choisi le 18/11 parmi 3 maquettes : **onglet de la vue
d'ensemble** (B).

- Vue d'ensemble : onglets **Résumé** / **Ruche** ; le choix est retenu
  par le navigateur (stockage local), la page s'ouvre ensuite sur lui.
- Ruche : une case hexagonale par élément, couleur = pire état en cours
  (vert OK, orange avertissement, rouge critique, gris muette ou inconnue,
  bleu maintenance) ; nom et petite info (CPU, état, temps de réponse) ;
  survol : le détail ; clic : la fiche.
- Filtres : Machines (par site), Conteneurs (par machine), Sondes (par
  origine), Tout. Problèmes en premier dans chaque groupe ; rangées
  décalées (nid d'abeille), plus petites sur téléphone.
- Rechargée toutes les 60 s comme le résumé (même fragment, avec la vue).
- Coût : rien de plus que les pages existantes (parc de la vue
  d'ensemble, page Conteneurs, page Sondes) ; une requête SQL pour les
  maintenances en cours.
- Menaces : lecture seule ; noms affichés échappés.

## 52. Motifs de logs (idée de New Relic, demande du 18/11) **[Fait, en service, pas encore essayé]**

Idée reprise de New Relic (« log patterns ») : idée seulement, aucun
code. Mesurée avant de décider (PROGRES, 18/11), validée ensuite :
amélioration de l'onglet existant « Messages regroupés » (§ 33).

### 52.1 Regroupement

- Étape 1 (comme avant) : parties variables remplacées (UUID, IP, HEX,
  N). Les expressions ne sont essayées que sur les mots qui contiennent un
  chiffre, et chacune seulement si un test rapide le permet (3 points pour
  une IPv4, « :: » pour une IPv6…).
- Étape 2 (nouveau, méthode « Drain ») : messages de même forme (même
  nombre de mots, même premier mot) qui ont au moins 60 % de mots en
  commun : les mots qui changent deviennent **MOT**
  (« Invalid user ‹MOT› from ‹IP› port ‹N› »).
- Même code pour la page et pour le registre (`internal/server/motifs`).

### 52.2 Registre des motifs

- Toutes les lignes reçues passent par le registre (à l'ingestion) :
  première et dernière fois vu, nombre de lignes ; 5 000 motifs au plus
  (les moins récemment vus sont oubliés) ; écrit en base toutes les
  5 minutes (table `motifs_logs`, migration 0028) et à l'arrêt.
- « **Nouveau** » : vu la première fois depuis moins de 24 h, et rien
  d'équivalent dans les 7 jours d'avant. Pendant les 7 premiers jours du
  registre (apprentissage), rien n'est « nouveau » (la page le dit).
- Série interne `mirador_logs_motifs` (nombre de motifs gardés).

### 52.3 Onglet « Messages regroupés »

- Colonnes en plus : **Évolution** (30 barres sur la période cherchée,
  rouges pour les erreurs) et **Vu la 1re fois** (avec la pastille
  « nouveau » et la ligne surlignée).
- Tri en plus : « Nouveaux d'abord ».
- « Ces lignes » : lignes du motif (même regroupement).

### 52.4 Coût (mesuré)

- Registre : **7 µs par ligne** sur des lignes réalistes chargées en
  chiffres (banc `BenchmarkRegistre`), soit ≈ 0,01 % d'un cœur au débit
  actuel (16 lignes/s), 0,35 % à 500 lignes/s ; 25 µs avant les deux
  optimisations.
- Mémoire : 4 Mo au plus (5 000 motifs) ; disque : quelques milliers de
  lignes en base.

### 52.5 Menaces

- Textes des logs bornés (2 000 caractères, 64 mots) avant regroupement ;
  affichés échappés. Une machine bavarde ne peut pas remplir la mémoire
  (plafond de 5 000 motifs, oubli des plus anciens).
- Une règle « nouveau motif d'erreur » reste possible plus tard (non
  faite).

## 53. Journal d'événements (idée de New Relic, demande du 18/11) **[Fait, validé le 25/11]**

- Un seul point d'entrée dans le code (`journalEvenements`) qui lit les
  historiques existants, sans rien garder de plus : alertes (début et
  fin ; sondes à part), changements (§ 47), maintenances, réglages
  (audit, réglages automatiques masqués par défaut), sauvegardes, notes
  d'incident (§ 54).
- Lu par : la page **Alertes › Événements** (filtres machine, type,
  période 24 h / 7 j / 30 j ; 500 au plus, regroupés par jour), la frise
  des incidents (§ 54) et les repères des courbes (§ 31.1 : réglages,
  changements, maintenances).
- Coût : 6 requêtes SQL bornées à l'ouverture.

## 54. Incidents (idée de New Relic « issues », demande du 18/11) **[Fait, en service, pas encore essayé]**

- Calculés à partir de l'historique des alertes (30 jours, critiques et
  avertissements) : une alerte rejoint un incident si elle commence au plus
  10 min après la fin (ou pendant) d'une de ses alertes, et touche la même
  machine, le même site ou un même service (§ 50).
- Numéro : celui de la première alerte ; titre : « Domotique en panne »,
  « Site maison injoignable (2 machines) », « vm-docker : AgentMuet »…
- Page **Alertes › Incidents** (en cours d'abord) et page d'un incident :
  frise (30 min avant le début pour voir ce qui a changé, jusqu'à 5 min
  après la fin ; 14 points au plus ; bande rouge = durée), alertes, logs
  d'erreur des machines (20 lignes), **notes** (administrateurs, gardées
  en base, migration 0029, visibles dans le journal), tout ce qui s'est
  passé. La page d'une alerte mène à son incident.
- Coût : une requête SQL sur les alertes de 30 jours (3 000 au plus) à
  l'ouverture ; recherche de logs d'erreur bornée.
- Menaces : notes réservées aux administrateurs, 1 000 caractères,
  affichées échappées.

## 55. Registre des éléments (idée de New Relic « entities », demande du 18/11) **[Fait, validé le 25/11]**

- Une seule construction dans le code (`elementsDuParc`) : machines,
  collecteurs, équipements, conteneurs, sondes, services, avec état
  (même code couleur que la ruche), groupe, fiche et **liens** (relevé
  par, sur la machine, faite depuis, fait partie de, comprend) et
  étiquettes (§ 59).
- Lue par la ruche (§ 51, qui ne refait plus sa liste), la page
  **Supervision › Éléments** (onglets par sorte, filtre par étiquette,
  problèmes en premier) et les fiches (§ 56).
- Coût : les requêtes de la vue d'ensemble, de la page Conteneurs et de la
  page Sondes, à l'ouverture.

## 56. Fiches identiques (idée de New Relic « entity overview », demande du 18/11) **[Fait, validé le 25/11]**

- Même fiche pour une sonde (`/sondes/NOM`), un service (`/services/NOM`)
  et un conteneur (`/conteneurs/MACHINE/NOM`) : en-tête (sorte, nom,
  état), raccourcis (logs, pages, disponibilité, événements), 4 tuiles,
  courbe sur 24 h, alertes en cours, liens, étiquettes, derniers
  événements (7 jours).
- Fiche machine : blocs **Liens** et **Étiquettes** en plus.
- Les noms des pages Sondes, Services, Conteneurs et Éléments mènent aux
  fiches.

## 59. Étiquettes libres (idée de New Relic « tags », demande du 18/11) **[Fait, validé le 25/11]**

- `clé=valeur` sur n'importe quel élément (16 au plus ; clé : minuscules,
  chiffres, `_` ; valeur : 64 caractères), en plus de site, type, groupe.
  Réglage `etiquettes_elements`, administrateurs, audit.
- Affichées sur les fiches et la page Éléments (clic : filtre).
- Règles : série interne `mirador_element_etiquette{instance|element,
  cle, valeur}` (chaque minute), par exemple
  `… and on (instance) mirador_element_etiquette{cle="critique", valeur="oui"}`.
- Pas encore dans les sélecteurs des silences ni des groupes de
  notification (les étiquettes ne sont pas sur les alertes) : à faire si
  besoin.

## 57. Période commune (idée de New Relic, demande du 18/11) **[Fait, validé le 25/11]**

- La période choisie sur une fiche machine, un tableau ou la page Logs
  est retenue par le navigateur et reprise par les autres pages
  (périodes communes : 1h, 6h, 24h, 7d, 30d). Un lien qui en donne une, un
  zoom (« de / a ») ou une recherche de motif passe avant.
- « Comparer avec la semaine dernière » (§ 31) : en plus du bouton « −7 j »
  de chaque courbe, une case pour toutes les courbes de la page, à côté du
  choix de la période, retenue par le navigateur.
- Rien côté serveur (stockage local du navigateur).
- **Mis à jour le 10/12 (§ 182)** : la période est retenue par le compte
  (plus par le navigateur) et n'est plus reprise par la page Logs, qui
  s'ouvre toujours sur 1 h.

## 58. Ctrl+K enrichi (idée de New Relic, demande du 18/11) **[Fait, validé le 25/11]**

- Recherche aussi dans les sondes, services et conteneurs (leurs fiches,
  § 56) et dans les nouvelles pages (Sondes, Services, Éléments,
  Incidents, Événements, Disponibilité, Coupures).
- Champ vide : **favoris** (☆ sur chaque ligne, 20 au plus) et **pages
  récentes** (5), retenus par le navigateur.
- **Actions** (administrateurs) : « Mettre pve1 en maintenance… » ouvre
  le formulaire de maintenance prérempli.
- Tout est inséré comme texte ; seuls les liens internes sont suivis.

## 60. Sondes depuis la page machine : ping et propositions (demande du 19/11) **[Fait, validé le 25/11]**

**Demande** : activer le ping d'une machine depuis un collecteur du même
site ; si la machine n'a pas de site, choisir le site ; proposer ou
détecter des sondes HTTPS et TCP.

**Agent** (collecteur `ecoutes`, tourne au rythme lent, relu toutes les 5 min) :
- `mirador_adresse_info{interface, adresse}` : adresses des interfaces
  actives (hors boucle locale, lien local, ponts Docker / libvirt / Proxmox),
  16 au plus. Sert d'adresse au ping (le serveur ne connaît que l'adresse
  publique vue depuis Internet).
- `mirador_port_ecoute{port, adresse, protocole}` : ports TCP en écoute lus
  dans `/proc/net/tcp` et `tcp6` (lisibles par tous, aucun programme
  lancé), hors ports réservés à 127.0.0.1 / ::1, 64 au plus.
- **Détection du protocole**, une seule fois par port (au démarrage de
  l'agent ou quand le port s'ouvre), dans une tâche à part (la collecte
  n'attend pas), en local :
  1. connexion et 0,5 s d'attente : un service qui parle le premier
     (SSH, SMTP, FTP) → `ssh` ou `tcp` ;
  2. poignée de main TLS (certificat non vérifié : seul le protocole
     compte), puis ALPN ou « HEAD / » → `https` (sinon `tls`) ;
  3. « HEAD / » en clair → `http`, sinon `tcp`.
  Aucune donnée envoyée hormis ces questions ; rien n'est écrit.
- Choix : la lecture de `/proc` plutôt qu'un balayage des ports depuis le
  collecteur (un balayage est bruyant, lent, et déclenche les détections
  d'intrusion) ; l'essai en local plutôt qu'une simple table « port →
  protocole » (5001 peut être HTTP ou HTTPS selon la machine).

**Serveur** : bloc « Sondes » de la page machine (administrateurs, code 2FA
ou mode administrateur) :
- **Depuis** : collecteur du site de la machine choisi d'office (premier
  par nom s'il y en a plusieurs) ; sinon le collecteur qui relève déjà la
  machine (§ 23.13) ; sinon « — choisir le site — » (liste « site · collecteur »
  de tous les collecteurs). Le serveur mirador reste possible pour une
  adresse publique ; une adresse privée depuis le serveur est refusée à
  l'ajout (et non au premier essai).
- **Ping** : adresse proposée = première adresse IPv4 privée de l'agent
  (liste des autres adresses en suggestion, saisie libre pour un agent
  ancien) ; sonde « *machine* ping ».
- **Sondes proposées** : un port par ligne, nom du service connu (SSH, DSM,
  Home Assistant, PostgreSQL…), cible et nom de sonde (« nas DSM 5001 »).
  Cochées d'office : HTTPS, HTTP, SSH. HTTPS par adresse IP : certificat non
  vérifié (il ne peut pas correspondre à une adresse ; la sonde se modifie
  pour viser le nom). Pas proposés : rpcbind (111), ports hauts sans nom
  (≥ 32768, souvent tirés au hasard). Un port déjà sondé (même cible) est
  marqué ✓ avec le nom de la sonde.
- Les sondes ainsi créées portent le champ `machine` : listées sur la page
  de la machine, lien depuis la page Sondes, et leurs alertes vont dans les
  incidents de la machine (§ 54) au lieu de ceux du collecteur. Ce champ
  n'est jamais envoyé au collecteur (un ancien collecteur refuse les clés
  inconnues).

**Coût mesuré** :
- Agent : relecture des ports 0,28 ms et 300 Kio passagers toutes les
  5 min pour 40 ports et 2 000 connexions (les connexions établies sont
  sautées sans découpage) ; détection : au plus 3 connexions locales par
  port, une fois ; 2 à 70 séries de plus par machine.
- Serveur : 2 requêtes instantanées de plus à l'ouverture de la page
  machine (séries de la machine seulement) ; rien en continu.

**Menaces** :
- La liste des ports ouverts et des adresses part au serveur : même niveau
  que le reste des métriques (canal TLS, token de la machine) ; elle ne
  sort pas du serveur.
- Détection : connexions vers la machine elle-même seulement, jamais vers
  une autre ; un service peut noter une connexion fermée tôt dans son
  journal, une fois par port.
- Les valeurs des cases cochées reviennent du navigateur : tout est
  revérifié par `EnregistrerSondes` (type, cible, nom, collecteur approuvé,
  50 sondes au plus) ; réservé aux administrateurs, audit.
- Aucune commande à distance : le collecteur reçoit seulement la liste des
  sondes, comme au § 48.

## 61. « Mise à jour échouée » sur une simple vérification ratée (19/11) **[Fait, validé le 25/11]**

**Vu le 19/11** : alerte « La mise à jour de l'agent a échoué sur
pbs1 (version version assignée : HTTP 502) », agent pourtant en
0.3.7, la dernière.

**Cause** : l'agent demande toutes les 15 min environ la version assignée.
Le serveur ne répondait pas (redémarrage, ou coupure courte) : le proxy
devant lui a répondu 502. L'agent signalait **toute** erreur de cette
question comme un échec de mise à jour, et la règle
MiseAJourAgentEchouee n'avait pas de durée « pendant » : alerte tout de
suite, fermée au prochain essai réussi (15 min plus tard). Rien n'avait été
téléchargé ni installé.

**Correction** :
- Agent : une vérification impossible (erreur réseau, HTTP 5xx, 429)
  n'est plus signalée comme un échec ; seulement notée dans le journal de
  l'agent. Si elle dure 6 h d'affilée, elle est signalée : « vérification
  impossible depuis 6h0m0s : … ». Un vrai échec (signature refusée,
  téléchargement, retour arrière) est signalé tout de suite, comme avant.
- Serveur : MiseAJourAgentEchouee « pendant 30 min ». Corrige aussi la
  règle déjà en base au démarrage (§ 45), si elle n'a toujours aucune
  durée (une durée choisie par l'utilisateur n'est pas touchée). Protège
  dès la mise à jour du serveur, avant celle des agents.
- Coût : aucun (un horodatage dans l'agent).

**Menaces** : aucune nouvelle. Une panne longue du serveur reste visible
(AgentMuet côté serveur ; message au bout de 6 h côté agent).

## 62. Adresses à pinguer données par l'agent, plusieurs pings, battement écrit tout de suite (19/11) **[Fait, validé le 25/11]**

**Retours du 19/11** :
1. « Adresse à pinguer » vide : il fallait la taper.
2. « Faire attention si plusieurs IP », « possibilité d'ajouter plusieurs
   adresses ».
3. Après « Mettre à jour maintenant », la page montrait encore l'ancienne
   version : « il faudrait que dès un démarrage il envoie un battement ».

**Causes** :
1. L'agent lisait ses adresses avec `net.Interfaces()`, qui passe par
   netlink ; le service systemd durci l'interdit
   (`RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX`) : aucune adresse.
   Les ports (lus dans `/proc`) arrivaient bien.
3. L'agent envoie déjà un battement dès son démarrage (09:33:48 sur
   pbs1, « mise à jour confirmée » juste après) ; c'est le serveur
   qui ne les écrivait en base qu'une fois par minute, tous ensemble.

**Corrections** :
- Agent : adresses lues dans `/proc` (aucun droit en plus, service inchangé) :
  - IPv4 : `/proc/net/fib_trie` (lignes « /32 host LOCAL »), interface tirée
    de `/proc/net/route` (route la plus précise) ;
  - IPv6 : `/proc/net/if_inet6`, portée globale, hors adresses temporaires
    et périmées ;
  - nouvelle étiquette `principale="1"` : interface de la route par défaut
    (d'ordinaire l'adresse du réseau local) ; mise en premier.
- Page machine › Sondes › **Ping** : chaque adresse de l'agent en case à
  cocher (interface, « route par défaut », ✓ « déjà pinguée »), la
  première cochée d'office si la machine n'a aucun ping ; champ « Autres
  adresses » (plusieurs, séparées par des virgules). Un ping par adresse :
  « nas ping » s'il n'y en a qu'un, sinon « nas ping 192.168.1.10 »
  (le deux-points est maintenant permis dans un nom de sonde, pour IPv6).
  Les sondes proposées visent l'adresse principale.
- Serveur : un battement qui change quelque chose (version, démarrage,
  essai ou échec de mise à jour, capacités) est écrit tout de suite ; les
  autres restent dans le lot de la minute. Coût : une écriture par
  redémarrage d'agent (et une par agent au démarrage du serveur).
- Message de « Mettre à jour maintenant » : « la nouvelle version
  s'affiche dès son premier battement ; recharger la page dans une minute ».

**Coût mesuré** : lecture de `fib_trie`, `route`, `if_inet6` toutes les
5 min (quelques Kio) ; négligeable à côté de `/proc/net/tcp`.

**Menaces** : rien de nouveau (mêmes données qu'au § 60 ; le service de
l'agent garde ses restrictions). Les adresses tapées à la main sont
vérifiées (adresse IP ou nom d'hôte simple) et revérifiées à
l'enregistrement.

## 63. Bloc « Changements » compact (retour du 19/11) **[Fait, validé le 25/11]**

« Changements prend trop de place » (20 lignes sur 7 jours, long texte) :
- une ligne d'explication, le détail dans l'aide (`aide.md#changements`) ;
- 5 lignes montrées, le reste replié (« N plus anciens ») ;
- changements identiques le même jour (même type, même détail) regroupés
  en une ligne « ×N » ;
- détail coupé à 90 caractères (liste de paquets), entier d'un clic ;
- plus de colonne « Source » (en survol de l'heure), plus de champ de
  filtre sur ce petit tableau.
Rien de plus côté serveur (même lecture, regroupement en mémoire).

## 64. Modifier et renommer une sonde (retour du 19/11) **[Fait, validé le 25/11]**

« Je ne peux pas modifier l'URL pour le HTTPS ; il faudrait pouvoir
renommer la sonde » : jusqu'ici une sonde s'ajoutait et se retirait
seulement (le texte d'aide renvoyait à tort vers la page Sondes).
- Fiche de la sonde (`/sondes/NOM#modifier`) : formulaire **Modifier la
  sonde** prérempli (nom, type, faite depuis, rythme, cible, code et
  contenu attendus, nom DNS, seuil « lente », certificat non vérifié).
  Liens « Modifier » sur la page Sondes et dans le bloc Sondes de la page
  machine. Administrateurs, code 2FA (ou mode administration), audit.
- Mêmes vérifications qu'à l'ajout (`flotte.EnregistrerSondes` : nom
  unique, cible, collecteur approuvé) ; la machine de rangement (§ 60) est
  gardée.
- Renommage : le nouveau nom suit dans les services (§ 50) et les
  étiquettes (§ 59). Les séries déjà enregistrées gardent l'ancien nom :
  l'historique des mesures repart sous le nouveau (dit à l'écran).
- Corrigé au passage : la fiche d'un élément plantait sans base de
  métriques (pointeur nul glissé dans une interface, tests seulement).
- Bloc Sondes de la machine (retour « je ne peux pas décocher une sonde
  cochée ») : une sonde ou un ping déjà créé **pour cette machine** est une
  case cochée ; la décocher puis « Enregistrer » la retire. Une sonde créée
  ailleurs (page Sondes, autre machine) garde la pastille ✓ et ne se retire
  pas d'ici. Le ping et les sondes proposées ont chacun leurs champs (un
  enregistrement ne touche pas l'autre partie).

## 65. « Services » renommés « Applications » (19/11) **[Fait, validé le 25/11]**

« Services » faisait penser aux services systemd vérifiés sur les machines.
Choix de l'utilisateur : **Applications**, règles renommées aussi.
- Interface : menu, page `/applications` (et `/applications/NOM`),
  fiches, Ctrl+K, page Éléments, incidents (« application Domotique »).
  Les anciennes adresses `/services…` redirigent (301).
- Règles : ServiceEnPanne → **ApplicationEnPanne**, ServiceDegrade →
  **ApplicationDegradee**. Au démarrage du serveur, avant la pose des
  règles par défaut (`alertes.RenommerRegles`) : la règle en base change de
  nom, réglages gardés (activation, durée, gravité, expression), résumé et
  description remplacés seulement s'ils sont d'origine ; une note le dit.
  Une règle supprimée sous l'ancien nom ne revient pas sous le nouveau.
  Alertes passées : ancien nom ; une alerte en cours est fermée et rouverte
  sous le nouveau nom au cycle suivant.
- Interne inchangé : série `mirador_service_etat{service}`, étiquette
  `service` des alertes, paquet `servicesmetier`, clé `v:` des étiquettes.
- État « Dégradée » (féminin).

## 66. Page d'une machine en onglets (retour du 19/11 : « tout est mélangé ») **[Fait, validé le 25/11]**

Choix de l'utilisateur : onglets. En haut, toujours visibles : nom, bandeau,
alertes (en cours, prises en charge, en attente), mise à jour à faire. Puis :

| Onglet | Contenu |
|---|---|
| Vue d'ensemble | En ce moment, Les plus gourmands, courbes (sommaire et période) |
| Collecte (collecteur seulement) | Équipements relevés, Syslog TLS et certificat, SNMP / UniFi / sondes de certificats |
| Activité | Changements, Paquets à mettre à jour, Services systemd, Volume des logs |
| Sondes et liens | Sondes (ping, proposées), Liens, Étiquettes, collecteur qui relève |
| Réglages | Surveillance et modèles, Détails, Modifier la machine |

- Pastilles sur les onglets : services en échec et paquets de sécurité
  (Activité), sondes en échec (Sondes et liens), à valider et modèles
  détectés (Réglages).
- Un seul panneau visible ; l'onglet est dans l'adresse (`#activite`) et
  retenu par le navigateur ; un lien vers un bloc (`#modeles`, `#sondes`…)
  ouvre son onglet. Un onglet sans contenu n'est pas montré (collecteur :
  Collecte, Activité, Réglages).
- Sans JavaScript : tous les panneaux restent visibles, l'un sous l'autre.
- Rien de plus côté serveur (mêmes données, rangées autrement) ; les
  courbes d'un onglet caché ne sont lues qu'à son ouverture.

## 67. Ping refusé sur le collecteur, code HTTP affiché (19/11) **[Fait, validé le 25/11]**

**Vu le 19/11** : « dhcp-2 ping · Échec : ping impossible sans droits
(réglage net.ipv4.ping_group_range) : socket: permission denied ».
- Cause : le collecteur (utilisateur `mirador-collector`, sans aucun droit)
  pingue par un socket ICMP « datagramme », que le noyau n'ouvre qu'aux
  groupes de `net.ipv4.ping_group_range`. Dans un conteneur LXC, systemd
  n'applique pas son réglage par défaut (`0 2147483647`) : la plage reste
  vide (`1 0`).
- Correction (script d'installation du collecteur) :
  - plage élargie au seul groupe du collecteur si besoin (jamais réduite),
    écrite dans `/etc/sysctl.d/60-mirador-collector-ping.conf` ;
  - réappliquée à chaque démarrage par l'unité
    (`ExecStartPre=-+/usr/sbin/sysctl -q -p …`) : un LXC n'applique pas
    `/etc/sysctl.d` au démarrage ;
  - fichier retiré à la désinstallation.
- Choix : pas de `CAP_NET_RAW` donné au collecteur (socket brut : il
  pourrait forger des paquets) ; le socket « datagramme » ne fait que de
  l'écho ICMP.
- Collecteur déjà installé : relancer le script d'installation (mêmes
  options), ou les 3 commandes de l'aide.

**Retour du 19/11** : « pour le HTTPS, rajouter le code retour » : l'état
d'une sonde HTTP(S) affiche le code reçu : « OK · 200 · 5 ms » (série
`mirador_sonde_code_http`, déjà envoyée ; une requête de plus à
l'ouverture de la page Sondes ou machine).

## 68. Liens des fiches filtrés sur l'élément (retour du 19/11) **[Fait, validé le 25/11]**

« Les onglets des éléments et des sondes pointent sur des pages directes et
non filtrées. » Les liens en haut d'une fiche mènent maintenant aux pages
filtrées sur l'élément, avec un bandeau « Filtré sur … · tout voir » :

| Fiche | Liens |
|---|---|
| Sonde | Page Sondes (`?sonde=`), Disponibilité (`?element=s:…`), Alertes (`?sonde=`), Incidents (`?sonde=`), Événements (`?element=`), Machine (bloc Sondes) |
| Application | Page Applications (`?nom=`), Incidents (`?application=`), Alertes (`?application=`), Événements (`?element=`) |
| Conteneur | Logs (déjà filtrés), Machine, Page Conteneurs (`?machine=`), Alertes (`?machine=&conteneur=`), Événements (`?machine=&element=`) |

- Alertes : filtre sur une étiquette exacte (`sonde`, `service`, `name`),
  clés fixes dans le code (jamais tirées de la requête), valeur en
  paramètre SQL ; gardé dans « Plus anciennes » et le formulaire.
- Événements : ceux dont le texte cite l'élément (comme le bloc de la fiche).
- Sondes, Applications, Disponibilité, Incidents : liste réduite à
  l'élément ; Sondes accepte aussi `?machine=` (sondes d'une machine).
- Coût : aucun (mêmes lectures, une condition de plus).

## 69. Ajouter une sonde depuis la page Sondes ; majuscules (retours du 19/11) **[Fait, validé le 25/11]**

- « En bas de la page des sondes, ce n'est pas pratique » : bouton (même style et même place que « + Ajouter une machine », à droite du titre)
  **+ Ajouter une sonde** en haut de la page, qui ouvre un panneau à deux
  onglets :
  - **Depuis une machine** : choix de la machine (liste des machines avec
    agent), puis le même bloc que la page machine (ping par adresse,
    sondes proposées d'après les ports) ; après l'enregistrement, retour
    sur la page Sondes, machine toujours choisie ;
  - **À la main** : l'ancien formulaire.
  Le bloc est un seul gabarit (`form-sondes-machine`) pour les deux pages.
- Majuscules oubliées : première lettre des pastilles (« Tout va bien »,
  « Jamais reçue », « Vous », « Cette session », « Sensible »…) et des
  sortes d'éléments (« Sonde HTTP », « Conteneur », « Machine ») sur les
  pages Éléments, Disponibilité et les fiches (affichage seulement : la
  valeur des filtres ne change pas).

## 70. Page Sondes en couleurs (retour du 19/11) **[Fait, validé le 25/11]**

Maquette montrée, puis tuiles « comme la page Alertes » (demande de
l'utilisateur) :
- Tuiles : trait de couleur à gauche, comme Alertes (Sondes bleu, OK vert,
  En échec rouge, Lentes orange ; temps médian sans trait).
- Type : pastille de couleur (HTTP(S) bleu, TCP violet, Ping vert d'eau,
  DNS orange).
- Ligne : trait à gauche selon l'état (vert OK, orange lente, rouge échec,
  fond rosé en échec).
- Disponibilité 24 h : chiffre coloré et petite jauge (vert ≥ 99,9 %,
  orange ≥ 99 %, rouge en dessous).
- Courbe du temps de réponse verte quand la sonde est OK ; état sur une
  ligne (« OK · 200 · 5 ms »).
- Couleurs tirées des variables du thème : lisibles en clair et en sombre.

## 71. Colonnes Site et Type dans le tableau du parc (19/11) **[Fait, validé le 25/11]**

- Vue d'ensemble › Machines : colonnes **Site** et **Type**, triables
  (A → Z, puis Z → A), dans le choix « Colonnes » (retenu par le navigateur).
- Montrées d'office seulement s'il y a au moins deux sites (ou deux types)
  dans le parc, une machine sans site comptant comme une valeur ; sinon
  cachées, réaffichables par « Colonnes ».
- Les deux montrées (écran large) : plus de petite ligne « site · type »
  sous le nom. Sur téléphone : colonnes cachées, petite ligne gardée.

## 72. Dernières alertes de chaque élément ; colonne « Mises à jour » masquable (19/11) **[Fait, validé le 25/11]**

- Demande : « sur chaque machine, sonde, etc., afficher les dernières
  alertes remontées avec le retour à la normale ». Bloc **Dernières
  alertes** : page d'une machine (onglet Activité, tous types : agent,
  collecteur, équipement) et fiches (sonde, application, conteneur).
  - Les 10 dernières alertes passées en alerte (pas les conditions restées
    en attente) : gravité, alerte (lien), résumé, début, **retour à la
    normale** (« ✓ date » ou « En cours »), durée, prise en charge.
  - « Tout l'historique » : page Alertes filtrée sur l'élément (§ 68).
  - Coût : une requête SQL de 10 lignes à l'ouverture de la page.
- Défaut corrigé : décocher « Mises à jour » dans « Colonnes » ne la
  cachait pas (règle CSS manquante). Un test vérifie maintenant que chaque
  colonne du choix a sa règle.
- Sondes HTTP(S) : le code de retour passe sous l'état, en petit
  (« OK · 6 ms » puis « Code 200 », aussi en infobulle), au lieu de
  « OK · 200 · 6 ms » (retour du 19/11).
- Code de retour en couleur (retour du 19/11) : 2xx vert, 3xx bleu,
  4xx orange, 5xx rouge.
- Téléphone (page Sondes en cartes, retour du 19/11) : le trait de
  couleur passe sur le bord gauche de la carte (il mordait sur le nom) ;
  carte allégée (ni le détail « code 200 à 399 · chaque minute… », ni la
  petite courbe : ils restent sur la fiche et sur ordinateur). Même trait
  pour une alerte en cours dans « Dernières alertes ».
- Code de retour dans la même bulle que l'état (« Code 200 » vert,
  dessous), état et code groupés, aussi sur téléphone (retour du 19/11).
- Corrigé : la classe `en-cartes` est posée aussi sur ordinateur ; les
  règles « carte allégée » du téléphone cachaient la ligne de réglages et
  la courbe sur ordinateur. Elles ne valent plus que sous 640 px.

## 73. Noms d'alertes lisibles ; CI plus rapide (19/11) **[Fait, validé le 25/11]**

- Retour : « le nom des alertes est perturbant » (`SondeEnEchec`,
  `MiseAJourAgentEchouee`…). La console affiche maintenant un **libellé
  lisible** : « Sonde en échec », « Mise à jour de l'agent échouée »,
  « OPNsense : CPU élevé ».
  - Affichage seulement : le nom technique reste l'identifiant (règles,
    filtres, liens, export YAML, notifications, étiquette `alertname`).
    Il s'affiche en infobulle (« Règle MiseAJourAgentEchouee »), sur la
    page d'une alerte (« Voir la règle `…` ») et sous le libellé dans la
    liste des règles. La recherche des listes trouve les deux.
  - Où : listes d'alertes (en cours, groupées, en attente, masquées,
    prises en charge, dernières alertes, historique, bruyantes), page
    d'une alerte, incidents (titres compris), fiches, événements, écran
    mural, frise.
  - Comment (`console/libelle_regle.go`) : libellés écrits à la main pour
    une vingtaine de règles ; sinon le nom est coupé aux majuscules et les
    mots connus reprennent accents, sigles et marques (« echouee » →
    « échouée », « cpu » → « CPU », « opnsense » → « OPNsense »). Une
    règle créée à la main donne donc aussi un libellé correct
    (`disque_plein_nas` → « Disque plein nas »).
  - Coût : un calcul de chaîne par ligne affichée (quelques µs), rien en
    base, rien de stocké.
  - Même idée pour l'état : « active » → « En cours », « en_attente » →
    « En attente » (historique, page d'une alerte).
  - Téléphone : historique et « Les plus bruyantes » en cartes (les noms
    étaient coupés en plein mot dans les colonnes étroites).
- CI : le fuzzing (16 cibles × 15 s dans une seule tâche, 6 min 15)
  était la tâche la plus longue. Coupé en deux tâches parallèles (agent /
  serveur, 8 cibles chacune, ~3 min 15) : la CI passe de ~6 min 45 à
  ~4 min (durée des tests). Prix : une tâche de plus, soit ~1 min de
  forfait en plus par passage. Même couverture (mêmes cibles, même durée).

## 74. Audit d'affichage de toute l'interface (19/11) **[Fait, validé le 25/11]**

- Demande : « corrige tous les bugs d'affichage, navigateur normal ou PWA ».
  Méthode : 60 pages × 5 affichages (ordinateur clair et sombre, tablette
  768 px, téléphone en PWA clair et sombre), soit 300 captures, plus des
  contrôles automatiques (page plus large que l'écran, erreurs JavaScript,
  blocages CSP, images cassées). Relecture des captures par page.
- Avant : 13 captures plus larges que l'écran (téléphone et tablette).
  Après : aucune ; aucune erreur JavaScript ni blocage CSP.
- Causes communes corrigées :
  - la règle « couper les mots n'importe où » (prévue pour le téléphone)
    valait jusqu'à 899 px : sur tablette, les tableaux se tassaient et
    coupaient les mots (« Applic/ation »). Elle ne vaut plus dans un tableau
    qui défile ; il défile dans son cadre ;
  - téléphone : tout tableau d'au moins 3 colonnes dans un cadre à
    défilement passe en cartes (avant : seulement ceux marqués) ; dans une
    carte, texte + pastille + lien restent ensemble à droite ;
  - boutons jamais coupés en plein mot ; un fieldset ou un champ large ne
    dépasse plus de l'écran.
- Corrections précises :
  - frise d'un incident : heure et titre de chaque point n'étaient jamais
    affichés (un commentaire Go les avalait) ; les textes se
    superposaient : ils sont maintenant rangés en lignes sans
    chevauchement, dans le cadre, la frise grandit si besoin ;
  - Silences : liste « machine en panne » en zone de texte (débordait) ;
  - Disponibilité : la bande des 31 jours prend la largeur de la carte ;
  - écran mural : une longue adresse revient à la ligne ;
  - collecteur : message quand il n'y a encore ni SNMP ni UniFi (titres
    vides) ; flux bloqués : « Aucun. » dans les cartes vides ;
  - menu : sur une fiche sonde, application ou conteneur, c'est Sondes,
    Applications ou Conteneurs qui est en surbrillance ;
  - Nouvelle règle : exemple de nom juste pour chaque sorte (avant
    « ex. serviceEleve ») ;
  - sombre : pastilles de niveau des logs, boutons « danger » et bandeau
    rouge lisibles ; légende « Aucun » de la carte du monde ; ronds
    d'étape à venir et fond des jauges de disponibilité visibles ;
  - libellés : durées en français dans les règles (« 3 j », « 1 sem. »),
    groupes « Hôte », « Matériel », parties d'export, types et canaux
    d'envoi, origine et statut des sauvegardes, « Expirés », majuscules.
- Faux défauts écartés : graphiques « vides » (dessinés seulement quand on
  les voit, la capture pleine page ne défilait pas) ; « Choose File » et
  heures « AM » (langue du navigateur de test, en français sur un appareil
  en français) ; barre « Enregistrer » au milieu des captures pleine page.
- Coût : CSS et un peu de JavaScript au chargement (étiquetage des
  tableaux, rangement de la frise : quelques ms) ; rien côté serveur.

## 75. Six améliorations d'affichage (19/11, demandées : « Tout ») **[Fait, validé le 25/11]**

1. **Courbe sans données** : cadre réduit en pointillés avec « Aucune donnée
   sur la période », au lieu d'un grand rectangle blanc.
2. **Onglets sur téléphone** : une seule ligne qui défile de côté (Alertes
   en avait 8 sur 3 lignes) ; l'onglet actif est amené dans l'écran.
3. **Longues aides sur téléphone** : aides et paragraphes d'introduction de
   plus de 140 caractères repliés sur 2 lignes, avec « Lire la suite ». Le
   bouton « Sans aides » du menu les cache toujours toutes.
4. **Audit et Réglages › Agents lisibles** : « machine:2 » → nom de la
   machine, « groupe:lan » → « groupe lan », « defaut » → « Par défaut » ;
   listes JSON → « cron.service, ssh.service » ou « 3 éléments » ; auteur
   « web:admin » → « admin ». Le détail brut reste dans « Détail ». Noms
   des masquages des logs en clair (« Clés API »…). L'identifiant stocké
   ne change pas (stable si la machine est renommée).
5. **Zones tactiles** : au doigt, petits boutons à 40 px, pastilles-liens à
   36 px, cases à cocher à 22 px (avant 22 à 28 px pour certains boutons).
6. **Tablette (641-899 px)** : menu à gauche replié en icônes, comme sur
   grand écran, au lieu de la barre du bas du téléphone (≤ 640 px
   seulement). Le choix « replié / déplié » du grand écran n'est pas
   touché.
- Contrôle : audit complet relancé (300 captures) : aucune page plus large
  que l'écran, aucune erreur JavaScript ni blocage CSP.
- Coût : CSS et quelques lignes de JavaScript au chargement ; côté
  serveur, une requête « id, nom des machines » par page Audit ou Agents.

## 76. Courbe d'une alerte et températures sur la page machine (retour du 19/11) **[Fait, validé le 25/11]**

- Page d'une alerte : la « valeur suivie sur 24 h » était un simple trait
  sans axe ni valeur, et le seuil manquait pour les règles des modèles.
  - Cause du seuil absent : le seuil d'un modèle est une série écrite par
    le serveur (`job="mirador"`), l'alerte vient de l'agent (`job="node"`) ;
    la recherche exigeait toutes les étiquettes égales. Elle suit
    maintenant le « on (instance) » de la règle.
  - La courbe est dessinée comme celles des tableaux (graphes.js) : axes,
    unité devinée (°C, %, octets, secondes), valeur au survol, zoom, seuil
    en pointillé. L'ancien trait reste en repli et pour les petites
    courbes des listes.
- Page machine : nouvelle rangée « Températures » dans le tableau « Serveurs
  Linux » (capteurs hwmon, disques SMART, zones thermiques), avec le seuil
  du modèle « Machine physique » en pointillé. Rien ne s'affiche pour une
  machine sans capteur (panneaux vides regroupés). Si le tableau a été
  modifié dans l'interface, la rangée n'est pas ajoutée (copie gardée).
- Coût : une requête de plus à l'ouverture de la page d'une alerte (288
  points) ; trois courbes de plus sur la page machine.

## 77. Logs plus lisibles (retour du 20/11, maquette validée) **[Fait, validé le 25/11]**

- **Niveau visible d'un coup d'œil** : trait rouge (erreur) ou orange
  (avertissement) à gauche de la ligne, pastille « Erreur » / « Avert. »
  (niveau d'origine en infobulle), message d'une erreur en rouge. Plus de
  pastille « info » sur chaque ligne normale.
- **Machine et origine dans une colonne** : machine en gras, service ou
  conteneur dessous en gris ; une colonne de moins pour le message.
- **Couleurs discrètes dans le message** : adresses IP (avec le port) en
  violet, mots d'échec (failed, error, denied, refused, timeout…) en rouge
  gras. Calcul côté serveur, sur les messages de moins de 4 Kio (comme le
  surlignage de la recherche) ; un mot cherché garde son surlignage.
- **Lignes semblables repliées** : 3 lignes ou plus qui se suivent, même
  origine, même message aux chiffres près, le même jour → la première
  reste, puis « ▸ N lignes semblables repliées, jusqu'à HH:MM:SS ·
  machines · tout voir ». Case « Replier les lignes semblables » (retenue
  par le navigateur). Sans JavaScript, tout reste affiché. Différent du
  réglage « Ne pas replier les répétitions » (même ligne exacte répétée).
- **Filtres d'un clic** : « Tout », « Avertissements et erreurs »,
  « Erreurs », avec leur nombre.
- **Téléphone** : chaque ligne sur deux lignes (heure, machine · origine,
  pastille ; puis le message).
- Mode « Direct » : les nouvelles lignes ont la même forme.
- Coût : une expression régulière par message affiché (300 lignes au plus
  par page) et une passe pour le repli : moins d'une milliseconde ; rien de
  stocké.

## 78. Appareils de confiance : connexion persistante en PWA (20/11) **[Fait, validé le 25/11]**

- Demande : « en PWA sur mobile, ce n'est pas pratique de se connecter tout
  le temps ». Causes trouvées : cookie sans date (iOS l'efface quand il
  ferme la PWA en arrière-plan), 30 min d'inactivité, 12 h au plus,
  sessions en mémoire seulement (chaque mise à jour du serveur déconnecte).
- Choix de l'utilisateur (20/11) : « appareil de confiance » ; 30 jours au
  plus, 7 jours sans usage ; mêmes droits qu'une session ordinaire.
- Fonctionnement :
  - case « Rester connecté sur cet appareil » sur la page de connexion
    (cochée d'office dans l'application installée, décochée dans un
    navigateur), valable aussi pour la passkey seule ;
  - connexion complète (mot de passe + 2FA, ou passkey) : cookie daté
    (Max-Age 30 j, toujours `__Host-`, `HttpOnly`, `Secure`,
    `SameSite=Strict`) et ligne `appareils_confiance` (migration 0030) avec
    l'**empreinte SHA-256** de l'identifiant seulement ;
  - cookie inconnu en mémoire (PWA rouverte, serveur redémarré) : session
    reprise depuis le disque si l'appareil est valide (durées, compte
    actif, même génération, 2FA présente), nouveau jeton CSRF ;
  - dernier usage écrit sur disque toutes les 10 min au plus ; appareils
    expirés retirés chaque heure ;
  - Réglages › Sécurité : permettre ou non, durées (1 à 90 j ; sans usage
    1 h à 30 j) ; liste « Appareils de confiance » avec « Oublier ».
- Modèle de menaces :
  | Menace | Parade |
  |---|---|
  | Téléphone perdu ou volé, déverrouillé | actions sensibles toujours avec le code 2FA ou la passkey ; « Oublier » à distance (page Sécurité) ; 7 j sans usage au plus, 30 j en tout ; changer le mot de passe oublie tous les appareils |
  | Vol du cookie | `HttpOnly` (pas lisible par un script, CSP stricte), `Secure`, `__Host-`, `SameSite=Strict` ; durée bornée |
  | Vol ou copie de la base | seule l'empreinte SHA-256 de l'identifiant (256 bits aléatoires) est gardée : aucun cookie utilisable |
  | Compte désactivé, 2FA retirée, mot de passe changé | refus à la reprise (génération, état du compte relus) et ligne oubliée |
  | Cookie rejoué après déconnexion | déconnexion = ligne effacée ; cookie effacé |
  | Remplissage de la base | une ligne par connexion réussie (mot de passe + 2FA) ; nettoyage horaire des expirées |
- Coût : une lecture SQL par réouverture de l'application (pas à chaque
  requête : la session revient en mémoire), une écriture toutes les
  10 min d'usage ; quelques octets par appareil.

## 79. Menu réorganisable, ordinateur et téléphone (20/11, maquette validée) **[Fait, validé le 25/11]**

- Demande : « pouvoir réorganiser le menu en mode navigateur et en mode
  PWA ». Choix : ordre et entrées masquées, 4 raccourcis de la barre du bas
  du téléphone ; bouton « Modifier le menu » dans le menu ; deux menus
  séparés (ordinateur, téléphone), gardés avec le compte. Groupes non
  modifiables (peu d'usage, beaucoup de travail).
- Fonctionnement :
  - « Modifier le menu » (en bas du menu ; dans « Plus » sur téléphone)
    passe en édition : ordinateur = glisser une entrée dans son groupe ;
    téléphone = flèches ↑ ↓ ; l'œil masque ; « Annuler », « Par défaut »,
    « Terminé » ;
  - téléphone : choix de 1 à 4 raccourcis pour la barre du bas, dans
    l'ordre des touches ;
  - Réglages et Sécurité ne peuvent pas être masqués (jamais bloqué) ; une
    page masquée reste accessible par Ctrl+K ;
  - le menu de l'ordinateur sert au-dessus de 640 px (tablette comprise),
    celui du téléphone en dessous.
- Réalisation : registre des entrées côté serveur (`console/menu.go`) ;
  les deux ordres sont rendus dans la page (classes `o-N` / `t-N`, CSS
  `order` selon la largeur) : aucun script nécessaire pour l'affichage ;
  colonne `utilisateurs.menu` (migration 0031, JSON de 4 Kio au plus),
  `POST /compte/menu` (jeton CSRF, clés vérifiées).
- Menaces : préférence d'affichage d'un compte (pas de droit en plus) ;
  clés vérifiées contre la liste connue, taille bornée ; les entrées
  réservées aux admins restent cachées aux comptes lecture quel que soit
  le menu.
- Coût : rien en plus par page (le compte est déjà lu) ; 120 règles CSS
  d'ordre (2 Ko).

## 80. Tâches planifiées (20/11, idée reprise de Checkmate, maquette validée) **[Fait, validé le 25/11]**

- Demande : suivre les sauvegardes, crons et timers : « la tâche a-t-elle
  tourné à temps, et a-t-elle réussi ? ». Choix de l'utilisateur : l'agent
  les voit lui-même quand c'est possible, un appel `curl` pour le reste ;
  sauvegardes Proxmox comprises dès la première version.
- Ce que l'agent voit seul (rien à installer, rien à configurer) :
  - **timers systemd** : D-Bus en lecture (`LastTriggerUSec`,
    `NextElapseUSecRealtime`, et le service lié : `Result`,
    `ExecMainStatus`, début et fin) ; 100 timers au plus, relus toutes les
    5 min ;
  - **conteneurs Docker ponctuels** : conteneur arrêté avec la politique de
    redémarrage `no` ou `on-failure` (`State.FinishedAt`, `ExitCode`) ;
  - **Proxmox VE et Proxmox Backup Server** : l'assistant root lit la fin
    (256 Kio) du journal des tâches (`/var/log/pve/tasks/index`,
    `/var/log/proxmox-backup/tasks/archive`) : vzdump ; backup,
    garbage_collection, verify, prune, sync. Format de l'assistant : 4
    (exigé seulement sur un nœud Proxmox).
  - Métriques envoyées : `mirador_tache_debut|fin|prochaine_timestamp_seconds`,
    `mirador_tache_code`, `mirador_tache_message` (étiquettes `source`,
    `tache`).
- Tâche signalée par `curl` (cron classique, NAS Synology, machine sans
  agent, service externe) : `/ping/<jeton>` (fin réussie), `/echec`,
  `/debut`, `/code/<n>`, `?duree=<s>&message=…`. L'adresse est affichée
  **une seule fois** ; « Nouvelle adresse » en crée une autre.
- Suivi : rien n'est suivi d'office (trop de timers système). Page
  « Tâches planifiées » (entrée du menu à part depuis le retour du 20/11,
  plus dans Sondes ; compteur des tâches en échec ou en retard) et bloc
  « Tâches planifiées » dans l'onglet Activité de chaque machine (ses
  tâches suivies et détectées). « Suivre » une tâche détectée, ou en créer une à
  signaler ; réglages : période attendue (ou « selon le timer »), marge,
  gravité. Les timers du système (apt, logrotate, fstrim…) sont repliés.
- Alertes (groupe « Tâches planifiées », 4 règles par défaut) :
  - échec : `mirador_tache_code != 0` sur une tâche suivie ;
  - retard : échéance dépassée = dernière fin (ou date de suivi) + période
    + marge ; sans période : prochain passage annoncé par le timer + marge.
  - Le serveur écrit chaque minute `mirador_tache_suivie` et
    `mirador_tache_echeance_timestamp_seconds` (et les séries des tâches
    `curl`), comme ses autres métriques internes : les règles restent des
    règles ordinaires (sourdine, maintenance, notifications).
- Pourquoi pas un `curl` partout (comme Checkmate) : il faut modifier
  chaque tâche, et une tâche qui ne se lance plus du tout ne dit rien ; le
  timer, lui, annonce son prochain passage.
- Modèle de menaces :
  | Menace | Parade |
  |---|---|
  | `/ping` public (servi avant la liste d'adresses autorisées, sans session) | il ne fait qu'une chose : noter « la tâche a tourné » ; aucune donnée renvoyée (texte « OK ») ; rien d'autre n'est joignable sans session |
  | Deviner un jeton | 144 bits aléatoires ; jeton inconnu = 404 identique |
  | Vol de la base | seule l'empreinte SHA-256 du jeton est gardée |
  | Fuite de l'adresse (script partagé, historique) | « Nouvelle adresse » invalide l'ancienne ; au pire, une fausse réussite ou un faux échec sur cette tâche seule |
  | Aperçu de lien (messagerie) qui appelle l'adresse | ne la coller que dans la tâche ; au pire, une fausse réussite sur cette tâche |
  | Inondation | 60 appels par minute et par adresse IP (429) ; message coupé à 200 octets, une ligne, sans caractère de contrôle ; corps lu sur 200 octets au plus |
  | Exécution à distance | aucune : l'agent lit seulement (D-Bus, API Docker en lecture, fichiers de journal) |
  | Journal Proxmox piégé | lu par l'assistant root en lecture seule, 256 Kio au plus, lignes mal formées ignorées ; seuls les types connus sont gardés |
- Coût mesuré :
  - assistant root : 1,3 ms pour 256 Kio de journal, toutes les 15 min ;
  - agent : 2 appels D-Bus par timer toutes les 5 min (une vingtaine de
    timers sur une Debian ordinaire), 5 séries par tâche ;
  - serveur : une lecture SQL et quelques séries par tâche suivie, chaque
    minute ; une ligne par tâche suivie (migration 0032).

## 81. Petits ajouts repris de Checkmate (20/11, maquette validée) **[Fait, en service, pas encore essayé]**

Idées seulement (Checkmate est sous AGPL-3.0 : aucun code repris).

### 81.1 Maintenance récurrente et par site
- « Répéter » : une seule fois, chaque jour, chaque semaine (jours
  cochés), chaque mois (jour 1 à 31 ; 31 = dernier jour des mois plus
  courts) ; heures « de » et « à » (« à » plus tôt : le lendemain).
- Liste : texte lisible (« le 1er de chaque mois à 03:00 pendant 2h »),
  prochaine fenêtre, « en cours jusqu'à … », « finie ».
- Nouvelle cible `site:NOM` (demande du 20/11) : machines du site, et
  équipements relevés par le collecteur du site, et alertes portant
  l'étiquette `site`. Le champ propose les sites, groupes et machines.
- Commande : `maintenance -jours tous` (chaque jour), `-jours mois:15`.
- Ancien format (jours de la semaine) relu tel quel : rien à migrer.
- Coût : une requête SQL de plus au rechargement de la sourdine (machine
  → site) ; calcul de la prochaine fenêtre à l'affichage seulement.

### 81.2 Sondes HTTP : champ JSON et certificat
- « Champ JSON » (chemin simple : `status`, `checks.db.status`,
  `items.0.etat`) et « Doit valoir » (vide : le champ doit exister).
  Nombres et booléens comparés comme écrits en JSON. Message clair :
  « champ JSON status = « degraded », attendu « ok » ».
- « Alerter N jours avant l'expiration du certificat du site » (HTTPS,
  14 j par défaut, 1 à 90) : la sonde remonte la fin du certificat ;
  règle `SondeCertificatBientotExpire` (avertissement, 1 h). Pas de
  doublon avec les certificats de l'agent (fichiers sur disque) : ici,
  le certificat vu depuis le réseau (site hébergé ailleurs, appareil).
- Fonctionne aussi avec « Ne pas vérifier le certificat » (la date est
  lue quand même).
- Sondes faites par un collecteur : il faut sa nouvelle version (sinon
  les deux réglages sont ignorés, sans erreur).
- Coût : corps lu (1 Mio au plus, déjà le cas pour « contenu attendu »)
  et décodé seulement si un champ JSON est demandé ; deux séries de plus
  par sonde avec alerte certificat.

### 81.3 Canal « Webhook »
- Formats : JSON mirador (type, gravité, titre, texte, alertes avec
  machine, état, valeur, lien, étiquettes), Discord, Gotify, Matrix,
  Slack / Mattermost. Canal principal, de secours, ou testé seul.
- En-tête secret facultatif : `Authorization: Bearer …` (JSON, Matrix),
  `X-Gotify-Key` (Gotify).
- Vérification sans message : connexion (et poignée de main TLS) au
  serveur ; pas d'adresse de santé commune à tous les webhooks.
- Modèle de menaces :
  | Menace | Parade |
  |---|---|
  | Fuite de l'adresse (le jeton Discord / Slack / Home Assistant y est) | adresse chiffrée en base, jamais montrée (ni à un admin), masquée dans l'audit et l'export |
  | Secret envoyé ailleurs après changement d'adresse | nouvelle adresse = en-tête secret à ressaisir (comme ntfy, e-mail, Olvid) |
  | SSRF (adresse interne) | refusée, sauf case « réseau local permis » ; vérifiée sur l'adresse réellement jointe ; redirections non suivies |
  | Alertes en clair sur le réseau | `http://` seulement avec « réseau local permis » ; sinon `https://`, TLS 1.2 au moins |
  | Serveur lent ou hostile | délais (15 s), réponse lue sur 64 Kio au plus |
- Coût : un appel HTTP par message, comme ntfy.

### 81.4 Tâches planifiées hors de Sondes (retour du 20/11)
- Voir § 80 : entrée de menu à part, bloc sur la page de la machine.

## 82. Modèles des messages (20/11, idée reprise de nyx-stack, maquette validée) **[Fait, en service, pas encore essayé]**

Idée seulement (nyx-stack : lecture seule, aucun code repris).

- Réglages › Notifications › « Modifier les modèles » : un modèle (titre +
  texte) par type de message (alerte, résolution, rappel, escalade, site
  injoignable), pour tous les canaux ou un seul (le canal passe avant).
  Sans modèle : mise en forme de mirador, inchangée.
- Variables : `.Nb`, `.Icone`, `.Alertes` (en cours puis résolues),
  `.Actives`, `.Resolues`, `.Site`, `.Lien` ; par alerte : `.Titre`
  (libellé lisible), `.Regle`, `.Machine`, `.Gravite`, `.Resume`,
  `.Description`, `.Valeur`, `.Depuis`, `.Duree`, `.Fin`, `.Lien`, `.Logs`,
  `.Changement`, `.Acquittee`, `.Resolue`.
- Titre : à part pour ntfy, e-mail (sujet), téléphone, Gotify, webhook
  JSON ; en première ligne ailleurs (en gras sur Telegram).
- Aperçu par canal sans enregistrer ; « Enregistrer et envoyer un essai »
  (alertes d'exemple sur le canal choisi) ; « Revenir au modèle par
  défaut ».
- Aussi : les messages par défaut montrent désormais le libellé lisible
  des règles (« CPU élevé » au lieu de « CpuEleve », § 73), comme
  l'interface ; le calcul des libellés est passé dans le paquet `alertes`.
- Non fait (maquette) : l'e-mail en HTML (l'e-mail reste en texte brut).
- Choix : syntaxe des modèles de Go (`text/template`, déjà dans la
  bibliothèque standard : aucune dépendance, rien en RAM tant qu'aucun
  modèle n'est réglé). Modèle analysé à chaque envoi : 27 µs
  et 17 Kio alloués par message mesurés (banc d'essai), un message par
  groupe d'alertes : négligeable.
- Modèle de menaces :
  | Menace | Parade |
  |---|---|
  | Injection HTML dans Telegram (valeurs d'alerte, texte du modèle) | sortie du modèle entièrement échappée ; seule balise ajoutée : `<b>` autour du titre échappé. Aperçu : balises vérifiées une à une (b, i, code, pre) |
  | Modèle qui ne s'arrête pas ou remplit la mémoire | `define`, `template`, `block` refusés (pas de récursion) ; boucles seulement sur les alertes du message ; sortie bornée à 32 Kio ; titre 300 et texte 4 000 caractères |
  | Modèle cassé qui fait perdre des alertes | validé à l'enregistrement (rendu d'essai) ; à l'envoi, une erreur ou un texte vide → mise en forme de mirador |
  | Modification discrète des messages | administrateurs seulement ; changement inscrit au journal d'audit (réglages des notifications) |
  | Fonctions dangereuses dans le modèle | aucune fonction ajoutée ; seules celles de base de Go (comparaison, `len`, `printf`) ; données en lecture seule |

## 83. Vue d'ensemble réorganisable (20/11, idée reprise de Checkmate, maquette validée) **[Fait, validé le 25/11]**

- Bouton « Modifier la vue » (onglet Résumé de la vue d'ensemble) : chaque
  tuile du haut (Machines, Alertes, Notifications, Stockage) et chaque
  bloc (tuiles, sites injoignables, alertes en cours, prises en charge,
  masquées, en attente, tableau des machines, parc sur 24 h, sauvegarde et
  canaux) peut être déplacé ou masqué. Ordinateur : glisser (les grands
  blocs par leur poignée ⋮⋮) ; téléphone : flèches ↑ ↓. « Annuler »,
  « Par défaut », « Terminé ».
- Deux dispositions (ordinateur, téléphone), gardées avec le compte, dans
  le même document que le menu (§ 79, colonne `utilisateurs.menu`,
  4 Kio au plus) : aucune migration.
- Affichage sans script : classes d'ordre `o-N` / `t-N` et `cache-o` /
  `cache-t` (CSS `order` selon la largeur), comme le menu ; le
  rafraîchissement automatique de la page garde la disposition et se met
  en pause pendant l'édition.
- Un bloc vide (ex. aucune alerte en cours) garde sa place mais n'est pas
  montré en édition.
- Menaces : préférence d'affichage d'un compte (aucun droit en plus) ;
  `POST /compte/accueil` avec jeton CSRF ; clés vérifiées contre la liste
  connue, sans doublon ; tout masquer est refusé ; taille bornée.
- Coût : une lecture JSON du compte déjà chargé par page ; 40 règles CSS
  d'ordre (3 Ko).

## 84. Page de statut publique (20/11, idée reprise de Checkmate, maquette validée) **[Fait, en service, pas encore essayé]**

Revient sur le § 12.2 (écartée) : acceptée le 20/11, avec les protections
ci-dessous.

- Réglages › Interface › Page de statut publique : activée ou non, titre,
  applications à montrer (cases), adresse `/statut/<jeton>` (Copier,
  Ouvrir, Nouvelle adresse).
- Page : bandeau (« Tous les services fonctionnent », « Un service
  perturbé : Nextcloud »…), pour chaque application : état actuel,
  disponibilité sur 90 jours en %, une barre par jour (vert, orange
  perturbé, rouge en panne, infobulle), puis incidents (en cours, terminés
  des 14 derniers jours, 10 au plus). Rechargée chaque minute (balise
  `meta refresh`), thème clair / sombre selon l'appareil.
- Calcul : état actuel = série `mirador_service_etat` (§ 50) ; historique
  = alertes `ApplicationEnPanne` / `ApplicationDegradee` en base (gardées
  plus longtemps que les métriques brutes). Une période « perturbée »
  compte comme disponible.
- Non fait (maquette) : note d'incident publiée à la main.
- Modèle de menaces :
  | Menace | Parade |
  |---|---|
  | Fuite d'informations du réseau | seuls les noms d'applications choisis paraissent ; ni machine, ni IP, ni message d'alerte, ni log ; étiquettes jamais affichées |
  | Accès sans compte, hors liste d'adresses | voulu (page à partager) ; seule l'adresse `/statut/<jeton>` (144 bits, comparée à temps constant) et la feuille de style passent ; tout le reste de l'interface reste derrière la liste et la connexion |
  | Adresse partagée trop largement | « Nouvelle adresse » coupe l'ancienne ; « Activée » décochée : 404 |
  | Indexation par un moteur de recherche | `X-Robots-Tag: noindex`, balise `robots`, `Referrer-Policy: no-referrer` |
  | Inondation | 60 lectures par minute et par adresse IP (429) ; page légère (une lecture SQL et une requête de métriques) |
  | Script ou cookie sur une page publique | aucun cookie, aucune session ; un seul script, `/status.js` (rechargement en fond, SPEC § 182), sans script en ligne ; CSP stricte de l'interface ; feuille de style à part, sans ressource externe |
  | Changement discret du réglage | administrateurs seulement ; inscrit au journal d'audit |
- Coût : rien tant que personne ne l'ouvre ; une lecture SQL des alertes
  d'applications sur 90 jours et une requête de métriques par affichage.

## 85. Téléphone et application installée : « Verre noir » (20/11, maquette validée) **[Fait, validé le 25/11]**

- Retour : « le menu noir et la barre noire en haut font vieux en PWA ».
  Trois maquettes (clair, verre, teinté), puis choix de l'utilisateur :
  garder le noir, avec la forme « verre ». L'ordinateur ne change pas.
- Téléphone (≤ 640 px) : en-tête noir plein (raccord avec la barre d'état,
  `theme-color` inchangé) qui reste visible au défilement ; barre du bas
  flottante (marges 12 px, coins arrondis, légère transparence et flou),
  page en cours sur fond bleu ; menu « Plus » jusqu'en bas, la barre
  flottante par-dessus, seul « Plus » en bleu quand il est ouvert.
- Libellés courts dans la barre du bas : « Accueil » (au lieu de « Vue
  d'ensemble », coupé sur deux lignes), « Tâches » ; libellé complet en
  infobulle et dans le menu.
- Coût : CSS seulement (le flou est fait par le navigateur, sur la barre
  du bas seulement).

## 86. Téléphone : barre du haut « à la iOS » (20/11, maquette validée) **[Fait, validé le 25/11]**

- Retour : le haut noir faisait encore « vieux » ; style iOS demandé
  (maquette « iOS fidèle » validée). Remplace l'en-tête noir du § 85 sur
  téléphone ; la barre du bas flottante noire du § 85 reste.
- En haut de page : barre de la couleur de la page (icône mirador, loupe
  ronde), grand titre de la page (32 px). Au défilement : verre dépoli
  (flou) avec le titre de la page centré et un trait fin.
- Barre d'état du téléphone (`theme-color`) : couleur de la page, claire
  ou sombre selon le thème (choisi, ou celui de l'appareil).
- Menu « Plus » ouvert : aux couleurs de la page.
- Réalisation : CSS (≤ 640 px) et quelques lignes de mirador.js
  (`IntersectionObserver` sur le titre : aucun calcul à chaque pixel de
  défilement, une classe posée au passage du titre). Sans script : barre
  de la couleur de la page, sans titre centré.
- Ordinateur inchangé (menu noir).

## 87. Sondes : machine liée visible et modifiable (20/11, retour) **[Fait, validé le 25/11]**

- Retour : « dans le détail de la sonde on ne voit pas à quelle machine
  c'est rattaché ; dans la vue des sondes ce n'est pas bien visible ».
- Liste des sondes : colonne « Machine » (pastille cliquable vers la page
  de la machine), après le nom.
- Fiche de la sonde : pastille « Machine » sous le titre (ou « aucune »,
  avec un lien pour en lier une) et la cible ; lien « sonde la machine »
  dans les liens.
- « Machine liée » (machines approuvées) à l'ajout manuel et dans
  « Modifier la sonde » : la machine se change ou se retire (jusqu'ici
  elle n'était posée que par l'ajout depuis une machine).
- Rangement seulement (§ 60) : jamais envoyé au collecteur.
- Ajout (même jour) : « Essai fait depuis » (serveur mirador ou
  collecteur) à côté de la machine liée, en haut de la fiche.

## 88. Tâches planifiées : description en clair, visibles sur la machine (20/11, retour) **[Fait, validé le 25/11]**

- Retour : « à quoi correspond cette tâche (vzdump) et que surveille-t-elle ? »
  et « les tâches planifiées n'apparaissent pas dans les machines ».
- Chaque tâche détectée ou suivie porte une description : vzdump sans
  numéro = travail de sauvegarde planifié de Proxmox VE (Datacenter ›
  Sauvegarde) lancé sur ce nœud ; vzdump N = sauvegarde de la VM ou du
  conteneur N ; tâches PBS (backup, garbage collection, verify, prune,
  sync) ; timer systemd = service lancé à heure fixe ; conteneur ponctuel.
- Page machine : résumé « Tâches planifiées » dans l'onglet Vue d'ensemble
  (le détail reste dans Activité), pastille rouge sur l'onglet Activité
  si une tâche suivie est en échec ou en retard. Le lien machine de la
  page Tâches mène au bloc de la machine.

## 89. Sondes : colonne « Cible » allégée ; tâches : nom affiché et détail des sauvegardes Proxmox (20/11, maquette validée) **[Fait, validé le 25/11]**

- Sondes : adresse sans « https:// » (cadenas), puis pastilles : seulement
  ce qui diffère des réglages par défaut (« chaque minute », « lente
  au-delà de 1 s » masqués) et les infos utiles : jours restants du
  certificat (toutes les sondes HTTPS ; orange sous 14 j ou sous le seuil
  d'alerte de la sonde, rouge si expiré), « nas.lan → 192.168.1.5 » (DNS).
  Détail complet en infobulle et dans la fiche. La sonde remonte désormais
  la fin du certificat même sans alerte demandée (une série de plus par
  sonde HTTPS).
- Tâches : « Nom affiché » (migration 0033, colonne `libelle`) ; le nom
  d'origine reste la clé et s'affiche dessous : renommer ne casse rien.
- Sauvegardes Proxmox VE (assistant root, format 5) : pour la dernière
  exécution de chaque sauvegarde vzdump, lecture seule de
  - son journal (`/var/log/pve/tasks/<x>/<UPID>`, 256 Kio au plus, retrouvé
    par l'UPID ; nom refusé s'il contient « / ») : stockage, chaque VM ou
    conteneur (OK ou échec, durée, taille, message d'erreur) ;
  - `/etc/pve/jobs.cfg` : planning, stockage, commentaire des travaux
    actifs ; prochaine exécution calculée pour les plannings simples
    (« HH:MM », « daily », « jours HH:MM », jours en liste ou plage).
  Séries : `mirador_tache_info`, `mirador_tache_vm`,
  `mirador_tache_vm_duree_secondes`, `mirador_tache_vm_octets`,
  `mirador_tache_vm_message`.
- Affichage : pastilles (« 5 VM/CT », « 1 en échec : 104 », taille, « vers
  pbs-maison », « planning Proxmox : 02:00 », commentaire), détail par VM
  repliable, état « Échec partiel · 1/5 ». Attendue : « selon le planning
  Proxmox » possible (retard d'après la prochaine exécution lue).
- Menaces : lecture seule de fichiers de Proxmox, chemins figés, journal
  borné, textes coupés (64 à 120 caractères) ; aucun programme lancé.
- Coût : un journal lu par sauvegarde vzdump à chaque passage de
  l'assistant (15 min), quelques millisecondes ; ~5 séries par VM.
- Non fait : détail des tâches Proxmox Backup Server (seule la dernière
  exécution est suivie, comme avant).

## 90. Tableaux : une requête annulée n'est plus gardée en cache (20/11, retour) **[Corrigé]**

- Symptôme : « Context canceled » / « Query was canceled in query
  execution » sur tous les panneaux du tableau Proxmox VE.
- Cause : le cache des requêtes (20 s, partagé) gardait aussi les erreurs ;
  une page quittée ou rechargée pendant le calcul annulait ses requêtes,
  et l'erreur était resservie aux pages suivantes.
- Correction : erreur due à l'annulation jamais gardée en cache (test).

## 91. Courbes : la page ne bouge plus au survol (20/11, retour) **[Corrigé]**

- Symptôme : « sur les graphiques débit de disque et réseau, la fenêtre
  remonte toute seule quand je passe la souris dessus ».
- Cause : toutes les courbes de la page suivent la souris ensemble ; les
  valeurs de leurs légendes changeaient de longueur, les pastilles passaient
  à la ligne ou non, et la ligne d'annotation apparaissait et disparaissait :
  ce qui est au-dessus changeait de hauteur (38 px mesurés).
- Correction : valeurs de légende de largeur fixe (chiffres de même
  largeur), ligne d'annotation de hauteur fixe, gardée même vide (0 px
  mesuré).

## 92. Tâches planifiées : prochaine exécution (20/11, retour) **[Fait, validé le 25/11]**

- Colonne « Prochaine » (tâches suivies et détectées, page de la machine,
  résumé de la Vue d'ensemble de la machine) : « dans 9 h » et la date.
- Source : annoncée par le timer systemd ou le planning Proxmox (lus par
  l'agent) ; sinon estimée, « vers … », d'après la dernière fin et la
  fréquence attendue (tâches curl, « chaque jour »…). Inconnue : « — »
  (conteneur ponctuel sans fréquence, tâche jamais vue).
- Coût : aucun (déjà lu).

## 93. Tâches planifiées : « Voir l'erreur » (20/11, maquette validée) **[Fait, validé le 25/11]**

- Bouton « ⚠ Voir l'erreur » sur chaque tâche en échec (suivie ou
  détectée, page Tâches et page de la machine) ; panneau latéral (même
  mécanisme que le détail d'une machine ; page entière sans script) :
  - timer systemd : dernières lignes (30 au plus) du journal du service
    (`<timer>.service`) de 2 min avant le début à 1 min après la fin, lignes
    d'erreur en rouge, lien « Ouvrir dans Logs » sur la même fenêtre ;
  - conteneur ponctuel : mêmes lignes, logs du conteneur ;
  - sauvegarde Proxmox VE : erreur de chaque VM en échec et lignes
    « ERROR » du journal (20 au plus, 160 caractères), lues par l'assistant
    root (format 6, série `mirador_tache_erreur{rang,message}`) ;
  - signal curl : le message envoyé avec `/echec` ou `/code`.
- Logs : ceux que mirador reçoit déjà (masqués par l'agent) ; recherche
  bornée (fenêtre ≤ 6 h, 30 lignes, file des recherches de la page Logs).
- Menaces : lecture seulement, compte connecté (rôle lecture suffit, comme
  la page Logs) ; aucun programme lancé sur les machines.

## 94. Éléments sur téléphone : corrections d'affichage (20/11) **[Fait, validé le 25/11]**
- Onglets de sortes : pastilles sur plusieurs lignes (avant : barre coupée au
  bord de l'écran, sans signe qu'elle défilait).
- Colonne Liens : un lien par ligne, aligné à gauche (avant : morceaux
  éparpillés à droite, « Nextcloud » seul sur sa ligne).
- Compteur des onglets : espace rétabli (« Tout 18 » au lieu de « Tout18 »,
  toutes les pages à onglets).
- Champ « Filtrer ce tableau » sur toute la largeur.
- Coût : CSS seulement (~1 Ko), aucun calcul en plus.
- Menaces : aucune nouvelle (affichage seul).

## 95. Tâches planifiées : historique, anomalies, VM oubliées, PBS, vue d'ensemble (20/11, « fais tout ») **[Fait, validé le 25/11]**

Sept idées proposées le 20/11, toutes demandées.

### 95.1 Historique des exécutions
- Table `taches_executions` (migration 0034) : une ligne par exécution
  terminée (clé, fin, début, code, taille totale, taille de chaque VM
  réussie en JSON). 60 lignes au plus par tâche.
- Notée par le serveur chaque minute (boucle interne), pour toutes les tâches
  vues (suivies ou non) : l'historique est déjà là le jour où on suit une tâche.
  Le serveur retient la dernière fin notée : une exécution déjà vue ne coûte
  aucune écriture.
- Choix : base SQLite plutôt que relire les séries dans la base de métriques
  (requêtes sur 60 jours, plus lourdes, et perdues au-delà de la rétention).
- Affichage : frise des 10 dernières exécutions (vert, rouge, orange =
  durée anormale ; détail au survol), « d'habitude 20 min » sous la durée.

### 95.2 Durée anormale, tâche qui tourne trop longtemps, taille en baisse
- Durée habituelle = médiane des 20 dernières exécutions réussies (3 au moins).
- « Durée anormale » : plus de 3 fois l'habitude ET au moins 5 min de plus.
- « Tourne trop longtemps » : en cours depuis plus de 3 fois l'habitude ET
  30 min de plus.
- « Taille en baisse » : une VM sauvegardée 2 fois plus petite que sa
  dernière sauvegarde réussie (VM de moins de 100 Mo ignorées).
- Une tâche OK avec une anomalie passe « à surveiller » (orange) ; un échec
  reste un échec, l'anomalie est affichée en plus.
- Règle `TacheAnormale` (avertissement) sur la série
  `mirador_tache_anomalie{instance,source,tache,quoi}`, écrite pour les tâches
  suivies. Le compteur du menu les compte aussi.

### 95.3 VM oubliées (assistant root, format 7)
- L'assistant lit `/etc/pve/jobs.cfg` (travaux « vzdump » : `all`, `exclude`,
  `vmid`, `pool`, `node`, `enabled`) et `/etc/pve/user.cfg` (membres des
  pools), et compare avec les invités du nœud.
- Série `mirador_pve_invite_sans_sauvegarde{id,type,nom}` ; règle
  `VMSansSauvegarde` (avertissement, après 2 h : le temps d'ajouter une VM
  toute neuve à un travail).
- Pas de fausse alerte : rien n'est dit si le nœud n'a aucun travail de
  sauvegarde actif (sauvegarde faite autrement), ni si un travail vise un
  pool introuvable.
- Encadré « VM et conteneurs sans sauvegarde planifiée » en haut de la page Tâches.

### 95.4 Détail des tâches Proxmox Backup Server
- Journal de la dernière exécution lu (256 Kio au plus) dans
  `/var/log/proxmox-backup/tasks/<XX>/<UPID>` (XX = « pstart & 255 » ; sinon
  les 256 sous-dossiers sont essayés, avec Lstat, sans suivre de lien).
- Nettoyage : place libérée, en attente, données d'origine, place sur le
  disque, déduplication. Vérification : archives vérifiées, erreurs, liste
  des instantanés en échec. Élagage : supprimées / gardées.
  Synchronisation : éléments synchronisés. Lignes `ERROR` / `TASK ERROR`.
- Série `mirador_tache_resume{source,tache,rang,nom,valeur}` (8 au plus par
  tâche), affichée en pastilles ; erreurs dans « Voir l'erreur ».
- Formes de lignes tirées des journaux de PBS 2 / 3 ; une ligne inconnue est
  ignorée. À confirmer sur le PBS de l'utilisateur (commande dans PROGRES).

### 95.5 Page Tâches : par machine, filtre « en problème »
- Tâches suivies regroupées par machine (machines en problème d'abord,
  « sans machine » à la fin), tâches en problème d'abord dans chaque groupe.
- Filtre « Toutes / En problème » (`/taches?filtre=probleme`), qui s'applique
  aussi aux tâches détectées (échecs seulement).
- Tuile « À regarder » (en retard, en échec ou inhabituelles).

### 95.6 Carte « Sauvegardes des dernières 24 h » (vue d'ensemble)
- Sauvegardes = vzdump, PBS backup / synchronisation, ou tâche dont le nom
  contient « sauvegarde » / « backup ». Réussies / total, VM/CT sauvegardées,
  taille totale, échecs (lien « Voir l'erreur »), 5 dernières réussies,
  sauvegardes suivies sans exécution depuis 24 h.
- Bloc déplaçable et masquable comme les autres (§ 83) ; absent s'il n'y a
  aucune sauvegarde connue.

### 95.7 Coût (mesuré)
- Serveur, chaque minute : lecture des tâches détectées (11 requêtes
  instantanées, déjà faites avant quand une tâche était suivie) + une requête
  d'historique + anomalies : **21 ms pour 50 tâches**. Écriture : 86 µs par
  nouvelle exécution (une par tâche et par exécution, pas par minute).
- Disque : 2 Mo pour 50 tâches × 60 exécutions avec 20 VM chacune (pire
  cas) ; quelques centaines de Ko en pratique.
- Agent (assistant root, toutes les 15 min) : 4 ms par journal PBS de 256 Kio
  (1 Mo de mémoire passagère) ; VM oubliées : 20 µs pour 200 invités.
- Page Tâches : une requête d'historique en plus ; vue d'ensemble : lecture
  des tâches (cache des requêtes de 20 s).

### 95.8 Modèle de menaces
- Fichiers lus par root : chemins figés, lecture seule, taille bornée, aucun
  lien suivi (Lstat, lecture sans lien), UPID vérifié (ni « / » ni octet nul).
  Aucun programme lancé, aucune commande reçue du serveur.
- Textes lus (noms de pools, résumés PBS) : bornés en longueur, envoyés
  comme étiquettes, échappés à l'affichage (html/template).
- Historique : clés et valeurs passées en paramètres SQL ; table bornée
  (60 lignes par tâche) : un agent qui inventerait des tâches ne remplit
  pas la base sans limite au-delà de ce que le quota de séries permet déjà.
- Rien de nouveau n'est exposé sans connexion.

## 96. Alertes sur téléphone : corrections d'affichage (20/11) **[Fait, validé le 25/11]**
- Onglets nombreux (Alertes, Silences et maintenances, Envois…) : d'abord
  mis en pastilles sur plusieurs lignes, puis (retour du 20/11 : « ça mange
  l'affichage pour rien ») une seule ligne qui défile de côté, avec un fondu
  sur le bord qui cache encore des onglets. Vaut pour toutes les pages à
  onglets (Éléments compris, qui remplace le § 94).
- Historique : une heure sur deux, sans retour à la ligne (avant : « 20:3 / 3 »).
- Bug trouvé en passant (ordinateur aussi) : l'historique des alertes et la
  frise de la page Incident avaient le même nom de classe `frise` ; le style
  de l'incident (hauteur fixe de 200 px, contenu coupé) s'appliquait aussi à
  l'historique, qui pouvait cacher des machines. Renommé `frise-alertes`.
- Toutes les alertes passées : la carte porte le nom de l'alerte (« Charge
  élevée n° 9 ») au lieu du seul numéro ; la colonne Alerte passe en tête.
- « En attente (1) » : le texte d'aide passe sous le titre, sans « · ».
- Alertes en cours (capture du 20/11) : titre de l'alerte en haut à gauche,
  gravité flottante à droite (avant : pastille seule sur sa ligne, titre
  poussé à droite) ; résumé sur toute la largeur ; dans un groupe (par
  machine, par règle), alertes séparées par un trait au lieu d'une carte
  dans la carte (plus de largeur utile).
- En-tête d'un groupe d'alertes : un point de la couleur de l'alerte la plus
  grave au lieu de la pastille de gravité, déjà affichée sur chaque alerte
  (« Avertissement est affiché 2 fois »).
- Coût : CSS et gabarits seulement. Menaces : aucune nouvelle.

## 97. « En direct » sur la page d'une machine, top des processus (20/11, maquette validée) **[Fait, validé le 25/11]**

Partie 1 des améliorations des agents et du temps réel (demande du 20/11 :
« tout », « 1 s », durée conseillée retenue).

### 97.1 Ce que voit l'utilisateur
- Bloc « ● En direct » en tête de la Vue d'ensemble d'une machine : CPU,
  mémoire, réseau, disques rafraîchis chaque seconde (courbes des 2
  dernières minutes), et les 10 processus les plus gourmands (comme `top`) :
  nom, pid, utilisateur, CPU, mémoire, VM / conteneur (d'après le cgroup).
- Actif tant que la page est ouverte et visible (onglet « Vue d'ensemble »
  affiché) ; arrêt 30 s après que la page est cachée ; bouton « Pause » ;
  coupé au bout de 15 min (« Continuer en direct »).
- Téléphone : 4 cases en 2 × 2, top sur 3 colonnes.
- Agent trop ancien : le bloc le dit (« à mettre à jour »).
- Correction au passage : la barre iOS montrait tout le texte du titre
  (« pve1 En ligne 3 à valider… ») ; elle ne garde que le titre, sans pastilles.

### 97.2 Comment (l'agent n'ouvre toujours aucun port)
| Étape | Détail |
|---|---|
| Page | flux `GET /machines/<nom>/direct` (EventSource, session obligatoire) |
| Serveur | demande posée 30 s ; réveille la demande de configuration gardée ouverte de l'agent (signal par machine, § 22) ; réponse avec `X-Mirador-Direct: <secondes>` |
| Agent | un relevé par seconde, `POST /api/agent/v1/direct` (JSON borné à 8 Ko) ; chaque réponse redonne les secondes restantes ; 0, 3 échecs ou 16 min : arrêt |
| Prolongation | chaque relevé prolonge de 30 s tant qu'une page regarde ; page partie : arrêt en 30 s au plus |
| Mémoire serveur | 300 relevés par machine (5 min), jamais écrits dans la base de métriques ; 50 pages en direct au plus |
| Ancien agent / ancien serveur | capacité `direct` annoncée ; sans elle, pas de flux (409) ; un ancien serveur ne répond pas l'en-tête : l'agent ne fait rien |

Choix : EventSource (SSE) plutôt que WebSocket : une seule direction,
HTTP simple, reprise automatique par le navigateur, rien à ajouter
côté serveur ; relevé par l'agent dans /proc plutôt que de lancer `top`
(aucune commande exécutée, règle du projet).

### 97.3 Relevé de l'agent (lecture seule, sans root)
- CPU : /proc/stat ; mémoire : MemTotal − MemAvailable ; charge : /proc/loadavg.
- Réseau : cartes qui ont un `device` dans /sys (physiques ou virtio) ;
  sinon toutes hors lo et virtuelles (pont vmbr, tap, veth, docker…) : le
  trafic n'est pas compté deux fois.
- Disques : disques entiers (`device` dans /sys/block, ou sdX, vdX, nvmeXnY) :
  ni partitions, ni LVM (dm-), ni loop.
- Processus : /proc/<pid>/stat (temps CPU, mémoire résidente), propriétaire
  de /proc/<pid>, groupe d'après /proc/<pid>/cgroup (« VM 102 », « CT 200 »,
  « docker 3f2a1b… »). Avec `hidepid`, seuls les processus visibles par
  l'agent apparaissent.

### 97.4 Coût (mesuré)
- Agent, pendant le direct seulement : ~1 ms par relevé avec 82 processus
  (~6 ms estimées pour 500 processus, soit 0,6 % d'un cœur) ; 345 Ko de
  mémoire passagère par relevé. Rien quand personne ne regarde.
- Réseau : ~850 octets par relevé (~1,2 Ko/s avec l'en-tête HTTP) par
  machine regardée, et autant vers le navigateur.
- Serveur : ~300 Ko de mémoire par machine regardée (5 min de relevés).

### 97.5 Modèle de menaces
- Flux réservé aux personnes connectées (rôle lecture) ; machine vérifiée.
- Relevé accepté seulement avec le token de la machine, et seulement
  pendant une demande (sinon ignoré, réponse « 0 ») ; taille, nombres et
  textes bornés (64 caractères, sans caractère de contrôle) ; affichés avec
  `textContent` (jamais comme du HTML).
- Un agent compromis peut seulement envoyer de faux chiffres pendant qu'on
  regarde sa machine ; il ne peut ni lancer le direct ni écrire dans la base.
- Aucune commande, aucun port ouvert ; 50 pages en direct au plus ; une
  page qui ne lit plus est coupée (délai d'écriture de 10 s).

## 98. Pannes vues tout de suite, cause probable (20/11, maquette validée) **[Fait, validé le 25/11]**

Partie 2 des améliorations des agents et du temps réel.

### 98.1 Pannes vues tout de suite
- **Agent** (paquet `veille`, aucun programme lancé, sans root) :
  - service systemd passé en échec : signal D-Bus de systemd
    (`PropertiesChanged`, `ActiveState = failed`, abonnement `Subscribe`
    permis à tout utilisateur) ; .service seulement, mêmes choix que le
    collecteur systemd (validation un par un), une fois par minute et par unité ;
  - processus tué faute de mémoire : compteur `oom_kill` de /proc/vmstat
    relu toutes les 2 s.
- À chaque panne, l'agent fait un relevé tout de suite (collecteurs rapides
  + systemd) et prévient le serveur (`POST /api/agent/v1/evenement`).
  Serveur trop ancien (404) : plus rien jusqu'au redémarrage.
- **Serveur** : panne notée (table `pannes`, migration 0035 ; 30 jours,
  500 lignes par machine, 30 par minute au plus), puis le moteur d'alertes
  évalue toutes les règles 2 s plus tard (le temps que les métriques
  arrivent ; au plus une fois toutes les 5 s).
- Ce que ça change : la condition apparaît en quelques secondes au lieu de
  30 à 90 s. Le « pour » de chaque règle reste appliqué (« service en échec » :
  5 min par défaut contre les redémarrages rapides, réglable dans Règles) ;
  l'alerte OOM (sans « pour ») part tout de suite.
- **Affichage** : type « Panne » dans le journal des événements (page
  Événements, frise des incidents) ; bloc « Vu tout de suite » sur la page
  d'une alerte (pannes de la machine 10 min avant ou après le début).

### 98.2 Cause probable
- Agent : collecteur `processus` (chaque minute) : les 5 processus les plus
  gourmands en CPU (sur la minute, ≥ 0,5 %) et en mémoire :
  `mirador_processus_cpu_pourcent{rang,nom,groupe}`,
  `mirador_processus_memoire_octets{rang,nom,groupe}` (nom seulement, pas
  le pid : peu de séries).
- Page d'une alerte de CPU, de charge ou de mémoire (d'après l'expression
  et le nom de la règle) : « Cause probable », les 3 premiers processus du
  relevé qui couvre la minute du début.

### 98.3 Coût (mesuré)
- Agent : relecture oom_kill 31 µs toutes les 2 s ; classement des
  processus 0,9 ms par minute (82 processus) ; une connexion D-Bus ouverte
  (aucun travail sans changement d'état) ; ~20 séries de plus par machine.
- Serveur : une écriture par panne ; une évaluation des règles en plus par panne.

### 98.4 Modèle de menaces
- Événement accepté seulement avec le token de la machine ; type connu,
  nom d'unité limité à `[A-Za-z0-9:_.@\-]` (128 caractères), texte borné ;
  30 par minute et par machine (un agent bavard ne remplit pas la base ni
  ne fait tourner le moteur en boucle : 5 s entre deux réveils).
- D-Bus : lecture seule (signaux, `Subscribe`) ; aucune méthode qui agit sur
  les unités n'est appelée.
- Noms de processus affichés échappés (html/template).

## 99. Logs en direct poussés par le serveur (20/11, maquette validée) **[Fait, validé le 25/11]**

Partie 3 des améliorations des agents et du temps réel.

- Avant : bouton « Direct » de la page Logs = le navigateur redemandait les
  nouvelles lignes toutes les 5 s (même s'il n'y en avait pas).
- Maintenant : flux `GET /logs/flux?<filtres de la page>` (EventSource). Le
  moteur de logs signale chaque écriture de lignes (canal fermé et remplacé,
  comme la configuration en temps réel, § 22) ; le flux cherche alors les
  lignes arrivées depuis la dernière envoyée (mêmes filtres que la page) et
  les pousse. Entre deux, rien ne tourne.
- Délai : celui de l'agent (lots de logs toutes les 2 s) + 1 s au plus.
- Page : nouvelles lignes en haut, surlignées un instant ; quand on lit plus
  bas, qu'on survole le tableau ou qu'une ligne est ouverte, elles attendent
  (bandeau « ↑ N nouvelles lignes : afficher », collé en haut, cliquable) et
  s'affichent en remontant. 2 000 lignes en attente au plus.
- Bornes : une recherche par seconde et par page au plus ; 30 min par flux ;
  20 pages en direct en même temps ; navigateur sans EventSource : l'ancien
  mode (5 s) reste.
- Coût : aucun quand rien n'arrive ; sinon une recherche sur quelques
  secondes (bloc en mémoire) par page et par seconde au plus.
- Menaces : flux réservé aux personnes connectées (rôle lecture), mêmes
  filtres et mêmes droits que la page ; lignes posées avec `textContent`.
- Lisibilité (retour du 20/11 : « on ne voit pas bien la séparation entre
  les lignes ») : trait normal entre les lignes au lieu du trait très pâle,
  un peu plus d'air, une ligne visible sur deux légèrement teintée
  (recalculée quand on replie, filtre ou reçoit des lignes en direct).
- Titres des colonnes (retour du 20/11 : « il manque les colonnes ») :
  Heure, Machine · origine, Niveau, Message (ordinateur ; sur téléphone,
  les lignes sont des blocs). Tableau exclu du tri, des cartes et du
  filtre automatiques (il a les siens).


## 100. Tampon disque et envoi allégé (20/11, maquette validée) **[Fait, validé le 25/11]**

Partie 4 des améliorations des agents et du temps réel.

### 100.1 Tampon disque (coupures réseau)
- Avant : file en mémoire (8 Mo métriques, 4 Mo logs) ; pleine pendant une
  coupure, les plus anciens lots étaient perdus.
- Maintenant : ce qui déborde de la mémoire est écrit dans
  `/var/lib/mirador-agent/tampon/{metriques,logs}` (un fichier par lot, 0600,
  dossier 0700), 20 Mo au plus (70 % métriques, 30 % logs) ; au-delà, les
  plus anciens du disque sont jetés (comptés). Au retour du réseau, le
  disque part en premier : l'ordre est gardé. À l'arrêt de l'agent sans
  réseau, la mémoire va sur disque et repart au démarrage suivant.
- Le serveur accepte des points jusqu'à 24 h en retard (`Retard`) : les
  lots d'une coupure de quelques heures sont acceptés.
- Réglages : `MIRADOR_TAMPON_DISQUE` (octets, 0 = désactivé, 256 Mio au
  plus), `MIRADOR_DOSSIER_TAMPON`. Activé par mirador-agent seulement (ni
  par mirador-collector, ni par les tests).
- Combien de temps ça couvre : ~1,2 Ko par lot de métriques compressé toutes
  les 30 s sur une petite machine → 14 Mo ≈ 4 jours ; nœud Proxmox chargé
  (~20 Ko par lot) ≈ 6 h ; plus la mémoire (8 Mo).
- Disque : rien d'écrit tant que les envois réussissent (règle § 6.3 gardée).
- Suivi : `mirador_agent_tampon_disque_octets{flux}`.

### 100.2 Envoi allégé
- Une jauge dont la valeur n'a pas changé n'est renvoyée qu'au plus toutes
  les 2 min (les requêtes regardent 5 min en arrière : courbes et alertes
  retrouvent toujours la valeur).
- Jamais allégés : compteurs (`_total`, `_count`, `_sum`, `_bucket` :
  `rate()` a besoin de deux points récents), `node_uname_info` (compté par
  l'analyse des coupures, § 18.27), métriques de l'agent.
- Limite à connaître : une règle personnalisée sur une jauge avec une
  fenêtre de moins de 2 min (`max_over_time(x[1m])`) ou `count_over_time`
  verra moins de points ; les règles fournies n'en ont pas (vérifié).
- Mesure sur la machine de test : −20 % d'octets envoyés (davantage
  attendu sur un nœud Proxmox, beaucoup de jauges fixes : à mesurer).
  Coût : ~60 ns par point, aucune allocation.
- Réglage : `MIRADOR_ENVOI_ALLEGE=non` pour le couper.
- Suivi : `mirador_agent_points_economises_total`.

### 100.3 Modèle de menaces
- Tampon disque : dossier de l'agent (déjà en écriture pour lui), droits
  0700/0600 ; seuls les fichiers `<numéro>.lot` sont relus, taille bornée ;
  le contenu est ce que l'agent aurait envoyé (mêmes données, rien de plus).
  Un fichier modifié par un tiers ne fait qu'envoyer de fausses mesures au
  serveur avec le token de la machine (même risque qu'avant : il faudrait
  déjà être root ou l'utilisateur de l'agent).
- Envoi allégé : aucun changement de sécurité.


## 101. CI revue et workflow de release (20/11) **[Fait, validé le 25/11]**

Demande du 20/11 : « revoir la CI », « majuscules au début des mots »,
« faire une CI de release ».

### 101.1 Revue de la CI
- Chaque tâche a maintenant une durée maximale (`timeout-minutes` : 15 à
  30 min) : une tâche bloquée ne mange plus le forfait (6 h par défaut).
- Noms des workflows, tâches et étapes avec majuscule (« CI », « Tests
  (accès concurrents compris) », « Formatage, Licences, Gosec, Govulncheck,
  Compilation », « Fuzzing court (Agent) »…).
- La CI ne tourne plus sur les tags ; la release ne la relance pas : elle
  vérifie son résultat sur le commit publié.
- Économie de minutes (20/11, mesuré : ~20 min facturées par push) :
  branches = contrôles (compilation amd64 seulement) + tests ; fuzzing,
  image Docker et compilation arm64 seulement sur main, au lancement à la
  main et le dimanche (fuzzing 1 min par cible au lieu de 15 s). Un push de
  branche passe de ~20 à ~8 min facturées ; main garde tout, et la release
  ne publie que si la CI complète de main a réussi. Sur main, un passage
  n'en annule jamais un autre (la release doit trouver une CI terminée).
- Vérifiés et gardés : un seul passage par commit, documentation seule
  ignorée, annulation du passage précédent sur une branche, outils figés,
  `persist-credentials: false`, droits minimaux par tâche, pas de cache
  Docker pour une version publiée, pas d'artefact (stockage limité).
- Vérification : actionlint 1.7.7 sans remarque.
- À savoir : si la branche `main` exige des contrôles par leur nom
  (*Settings* › *Branches*), les nouveaux noms sont à reprendre.
- Recommandations non faites (à décider) : épingler les actions par
  empreinte de commit plutôt que par version (`@v7`) ; attestations de
  provenance (dépôt public ou offre Enterprise).

### 101.2 Workflow « Release » (`release.yml`)
| Étape | Détail |
|---|---|
| Déclenchement | bouton (Actions › Release › Run workflow, version saisie, option brouillon) ou tag `v*` posé à la main |
| Préparation | version X.Y.Z (suffixe = préversion), plus récente que la dernière, depuis `main` ; le bouton pose le tag APRÈS la vérification de la CI (un échec ne laisse pas de tag ; jeton du workflow : ne relance aucun workflow) |
| Vérification de la CI | la CI n'est PAS relancée (retour du 20/11) : la release vérifie par l'API que la CI a réussi sur ce commit exact (attend jusqu'à 15 min si elle tourne) ; échouée, annulée ou absente (commit de doc seule) : rien n'est publié, message clair |
| Binaires | agent et collecteur signés (environnement `signature`), serveur linux amd64/arm64 (sans Docker), mirador-release Windows/Linux, `SHA256SUMS` |
| Release GitHub | notes : « Mettre à jour » + « Fichiers » + liste des pull requests depuis la version précédente (générée) ; Release déjà créée à la main : notes gardées, fichiers ajoutés |
| Image | `ghcr.io/prohand/mirador-server:X.Y.Z` et `:latest` (pas `latest` pour une préversion), sans cache |

- Coût : préparation, vérification, binaires et image ≈ 6 min de forfait
  par version (≈ 3 min d'attente) au lieu de ≈ 14 avec les tests relancés ; les fichiers d'une Release ne
  comptent pas dans le stockage Actions.
- Menaces : secrets de signature dans l'environnement `signature` (tags
  `v*` et branche `main` seulement) ; la version saisie est vérifiée
  (expression stricte) avant tout usage ; le tag n'est posé que sur le
  commit de `main` du lancement.

## 102. Retours du 20/11 : affichage, « En ce moment » en direct, mise à jour du serveur depuis l'interface **[Fait, validé le 21/11]**

### 102.1 Affichage
- Vue d'ensemble : carte « Sauvegardes des dernières 24 h » retirée (demande).
  Une disposition enregistrée qui la cite reste acceptée (clé ignorée).
  Coût : 2 requêtes de moins à chaque affichage de la vue d'ensemble.
- Dernières alertes (page machine › Activité) : trait et pastille « En cours »
  de la couleur de la gravité (un avertissement était en rouge).
- Traits « avertissement » en jaune ambré (`--attention-trait`) : le brun du
  texte « attention » paraissait rouge. Le texte garde `--attention` (contraste).
- Logs › Messages regroupés sur téléphone : une carte par message (9 colonnes
  écrasaient le message).
- Sondes : sur téléphone, la cible est à droite sur la ligne « Cible »,
  cadenas collé à l'adresse ; coupures après `/ . - ? & :` (`<wbr>`, texte
  échappé). Tri juste pour État (du plus grave au meilleur), Temps de
  réponse (dernier, ms) et Dispo.
- Tableaux en cartes (téléphone) : menu « Trier » (les titres de colonnes
  sont cachés), dès 3 lignes.

### 102.2 « En direct » et « En ce moment » réunis (maquette validée le 20/11)
- Un seul bloc « En ce moment » : valeurs enregistrées (moyenne 5 min)
  d'abord, remplacées chaque seconde par le direct quand l'agent le sait.
  Quatre cases cliquables (détail) : processeur, mémoire, réseau, disques ;
  puis disque le plus plein, charge par cœur, swap. « Démarrée depuis »
  retiré (déjà dans le bandeau).
- Courbes : 2 min placées selon l'heure du relevé (« −2 min … maintenant »),
  surface remplie, repères, seuil du modèle en pointillé, échelle ronde
  (Ko/Mo/Go), deux courbes pour réseau (reçu/envoyé) et disques (lu/écrit),
  valeur au survol ou au doigt (sans ouvrir le détail).
- Pas de redite (retour du 20/11) : la charge n'est plus dans la case
  Processeur (elle est sur la ligne du bas) ; réseau et disques : un repère
  de la couleur de la courbe devant chaque valeur, au lieu d'une légende.
- Réseau et disques enregistrés : cartes physiques et disques entiers (comme
  le direct), pour ne pas compter deux fois (ponts, VLAN, partitions).
- Coût mesuré : navigateur 1,4 ms de script par seconde de direct (20 s :
  28 ms), tas JS 1,4 Mo ; serveur : 5 requêtes instantanées de plus par
  affichage de la page machine (débits, cœurs, mémoire totale) ; page
  machine 185 ms (démo, 5 machines).

### 102.3 Mise à jour du serveur depuis l'interface (option B, demande du 20/11)
Le serveur tourne dans Docker, sans root ni accès à Docker. Lui donner le
socket Docker reviendrait à lui donner root sur le VPS : refusé. À la place :

| Partie | Rôle |
|---|---|
| Release (CI) | signe l'empreinte de l'image (`mirador-server-image-X.Y.Z.manifeste.json`, produit `mirador-server-image`, même clé que les agents) |
| Serveur (conteneur) | Réglages › Mise à jour du serveur : version installée, dernière publiée (redirection `releases/latest`, 1 requête HEAD par heure au plus, seulement page ouverte), bouton (administrateur, code 2FA frais même en mode administration, audit `maj_serveur_demandee`) ; dépose `demande.json` (version seule) ; écrit `serveur.json` (version, heure) à chaque démarrage |
| `mirador-maj-serveur` (VPS, root, oneshot lancé par une unité systemd .path) | lit la demande puis l'efface ; refuse format, version pas plus récente que celle qu'IL a notée, manifeste non signé ; `docker pull image@sha256:…` ; arrêt, copie de la base (3 gardées), `.env` (MIRADOR_IMAGE par empreinte, MIRADOR_VERSION), relance ; attend `serveur.json` de la nouvelle version 3 min ; sinon ancienne image + copie de la base (WAL d'avant, ou vide) + relance ; écrit `etat.json` (déroulé affiché) |

- Fichiers d'échange : `DOSSIER/maj` (65532, le serveur y écrit) et
  `DOSSIER/maj-etat` (root, monté en lecture seule dans le conteneur). Lus
  sans suivre les liens (O_NOFOLLOW), fichier ordinaire, 16 Kio au plus,
  champs inconnus refusés ; écrits par fichier temporaire au nom tiré au
  sort puis renommage.
- Au bouton seulement par défaut. Réglage « Mise à jour la nuit » (désactivé
  par défaut, code 2FA frais, audit `maj_serveur_nuit`) : pendant l'heure
  choisie (fuseau de l'interface), la console vérifie toutes les 10 min et
  dépose elle-même la demande de la dernière version (« nuit (automatique) »).
  Une version déjà demandée la nuit n'est pas redemandée : un échec attend
  le bouton. Mêmes vérifications côté VPS.
- Réglages du service (dossier du compose, service, image, dépôt, clés,
  délai) : écrits par le script d'installation (dossier = celui où il est
  lancé), rien à remplir à la main. Affichés dans l'interface (le service
  les publie dans `maj-etat/service.json`, avec les empreintes des clés et
  les problèmes trouvés par `verifier`), **jamais modifiables depuis
  l'interface** : ils pilotent un service root ; une interface piratée qui
  pourrait les changer (dossier du compose vers `maj/`, clé à elle) prendrait
  la main sur le VPS. Seuls le bouton et la mise à jour la nuit se règlent
  dans l'interface (retour du 20/11 : « gérer via l'interface web »).
- Première mise à jour vers 0.6.0 (qui contient le service) : à la main.
- Coût mesuré : binaire 6,9 Mio ; aucun processus au repos (systemd .path) ;
  un passage sans demande : 4 ms, 12,7 Mio de RSS au plus ; une mise à jour :
  temps du `docker pull` + 1 à 2 min de coupure.

### 102.4 Modèle de menaces (mise à jour du serveur)
| Menace | Parade |
|---|---|
| Interface ou compte administrateur piratés | seule une version **signée et plus récente** peut être demandée ; code 2FA frais ; audit ; aucune commande ne passe par la demande |
| Serveur (conteneur) piraté | il ne peut que déposer un numéro de version ; la version « installée » est celle notée par le service (fichier root), pas celle que dit le serveur : pas de retour forcé vers une version vulnérable ; un lien symbolique posé dans `maj/` est refusé (O_NOFOLLOW) et l'état est écrit dans un dossier où le conteneur ne peut pas écrire |
| Image piégée sur ghcr.io ou jeton GitHub volé | l'image est téléchargée par l'empreinte signée avec la clé hors de GitHub (environnement `signature`) ; une étiquette modifiée n'est jamais utilisée |
| Manifeste d'un autre produit (agent) présenté comme image | produit, architecture, taille et version vérifiés avant la signature |
| Nouvelle version qui ne démarre pas ou abîme la base | retour automatique à l'image et à la copie de la base ; 3 copies gardées ; état « échec » affiché |
| Service du VPS lui-même | root mais confiné par systemd (ProtectSystem=strict, écriture seulement dans le dossier du compose et le sien, NoNewPrivileges) ; commandes `docker` aux arguments fixés ; pas de port |
| Script d'installation | binaire vérifié par `SHA256SUMS` de la même Release (HTTPS) ; ne modifie pas le compose (il dit quoi changer) |

## 103. Conservation des données : page revue (21/11, maquette validée) **[Fait, validé le 25/11]**
- Place sur le disque : une barre (métriques brutes, agrégats, logs, base,
  autres fichiers, libre) ; « au plus X » avec les réglages (plafonds
  compris) ; pastille « Assez / Peu de place » (moins de 2 Go ou de 5 % du
  disque restants) ou « Pas assez de place ».
- Une carte par type (métriques brutes, agrégées, logs) : occupé, âge de la
  donnée la plus ancienne, volume par jour mesuré (agrégats mesurés dès un
  jour d'historique, sinon brut / 10), jauge du plafond ; durée dans une liste
  (« 7 jours », « 6 mois », « 1 an » ; une valeur hors liste reste proposée),
  plafond en Go (ancien formulaire en Mio toujours accepté).
- « Prévu » recalculé pendant la saisie (mirador.js, même calcul que le
  serveur), avec « limité par le plafond : ~N j gardés ». Le bouton
  « Estimer sans enregistrer » disparaît.
- Avertissement seulement si une durée ou un plafond baisse : liste de ce qui
  sera supprimé, case de confirmation (sans JavaScript, le bloc reste
  visible). Le serveur exige toujours confirmation et code pour une baisse,
  délai de 5 min annulable ; la réduction programmée est affichée en clair
  (« logs 60 j → 14 j »).
- Coût : une lecture de la taille de la base (stat de 2 fichiers) en plus à
  l'affichage de la page ; rien en tâche de fond. Menaces : inchangées (mêmes
  bornes, même délai, même audit).

## 104. Jeton de formulaire stable sur téléphone (21/11) **[Fait, validé le 25/11]**
- Constat : sur téléphone (appareil de confiance), « jeton de formulaire
  invalide » en validant le code 2FA. La PWA passe en arrière-plan le temps
  de lire le code ; le serveur retire la session de sa mémoire ; au retour,
  elle est reprise depuis le disque avec un **nouveau** jeton, et le
  formulaire déjà affiché est refusé.
- Correction : le jeton est tiré de l'identifiant secret de la session
  (SHA-256 de « mirador-csrf » + identifiant, cookie HttpOnly) : le même
  tant que l'identifiant ne change pas, donc aussi après une reprise. Un
  nouvel identifiant (changement de droits) donne un nouveau jeton.
- Jeton présent mais périmé, sur un formulaire : rien n'est fait, la page
  d'origine (même site seulement, sinon l'accueil) est rechargée avec
  « la page avait expiré… recommencer ». Sans jeton, ou appel de script :
  refus net (403), comme avant.
- Menaces : le jeton reste impossible à calculer sans le cookie (HttpOnly,
  Secure, SameSite=Strict) ; il ne révèle pas l'identifiant (hachage) ; la
  redirection ne quitte jamais le site. Coût : un SHA-256 à la création ou
  la reprise d'une session.

## 105. Réglages revus : Notifications, Sauvegardes, Certificats, Interface, Page de statut (21/11, maquettes validées) **[Fait, validé le 25/11]**
- **Notifications** : résumé en haut (mode, canal principal et s'il est
  actif, dernier envoi), canaux en liste, durées en clair (« 5 min »,
  « jamais ») au lieu de secondes.
- **Sauvegardes** : résumé (dernière, prochaine), destinations en cartes,
  heure saisie et affichée dans le fuseau de l'interface (enregistrée en
  UTC comme avant).
- **Certificats** : une ligne par collecteur, échéance en clair (« Valide ·
  expire dans 42 j »), couleur selon l'échéance.
- **Interface** : trois blocs.
  - *Général* : fuseau (liste), adresse de l'interface (lien des messages)
    et adresse d'ingestion, un seul « Enregistrer ». Le code 2FA (ou le mode
    administration) n'est demandé que si l'adresse d'ingestion change : elle
    est reprise dans la commande d'installation lancée en root.
  - *Apparence par défaut* : thème, position du menu, menu replié.
  - *GéoIP* détaillé : version de la base (mois), date du téléchargement,
    taille sur le disque, présence en mémoire, test d'une adresse (« Tester »,
    requête GET locale, rien n'est envoyé dehors), case « mettre à jour
    chaque mois » et « Télécharger maintenant ».
  - *Dépannage* replié (mode debug temporaire).
- **Page de statut** : onglet à part (`/reglages/statut`, demande du 21/11),
  même réglage qu'avant ; Interface n'en garde qu'un lien.
- Coût : aucun travail en tâche de fond ajouté. Interface : un `stat` du
  fichier GéoIP par affichage ; le test d'adresse est une recherche dans la
  base déjà chargée (ou chargée pour l'occasion, ~8 Mo libérés après
  10 min, comme pour les flux bloqués).
- Menaces : l'adresse testée est validée (`netip`), jamais enregistrée ni
  journalisée ; les formulaires gardent le jeton CSRF ; le changement
  d'ingestion garde le code 2FA (testé : refus sans code par le bloc
  Général) ; un fuseau inconnu est refusé avant toute écriture (lien
  compris).

## 106. Mise à jour du serveur : plus de page « serveur inaccessible » (21/11) **[Fait, validé le 25/11]**
- Constat : pendant la mise à jour, la page Réglages › Mise à jour du
  serveur se rechargeait toutes les 5 s ; un rechargement tombé pendant le
  redémarrage du conteneur laissait le navigateur sur sa page d'erreur, sans
  plus rien relancer.
- Correction (mirador.js, zones `[data-recharger]`) : la page est d'abord
  demandée en fond. Pas de réponse, erreur réseau ou code 502/503/504 : la
  page affichée reste, avec « Le serveur ne répond pas pour l'instant… sans
  réponse depuis N s », et on réessaie. Réponse : seul le bloc qui avance
  est remplacé ; quand il n'avance plus (mise à jour finie), rechargement
  complet. Session perdue (redirection) : on suit vers la connexion.
- Vaut aussi pour l'avancement des certificats du collecteur.
- Coût : une requête par période (5 ou 15 s) seulement sur ces pages, comme
  avant ; délai de 8 s au plus par essai. Menaces : requête vers la même
  origine seulement, avec les cookies de la session ; le HTML reçu vient du
  serveur lui-même (même gabarit qu'un rechargement normal).

## 107. Sites, types et groupes : renommer, fusionner, ranger (21/11, maquette v2 validée) **[Fait, validé le 25/11]**
- Un onglet par liste (Sites, Types de machine, Groupes de configuration),
  avec le nombre de valeurs. Par valeur : ses machines (4 en pastilles, puis
  « +N » vers la liste des machines filtrée), « Aussi utilisé par »
  (maintenances, collecteur du site, réglages d'agent et modèles du groupe,
  avec un lien).
- **Renommer** : panneau sous la ligne, avec ce qui change avant de
  valider : machines (et leurs prochaines données), jetons d'ajout pas
  encore utilisés, maintenances (`site:` / `groupe:`), réglages d'agent et
  modèles du groupe. Tout est changé dans **une seule transaction**, avec
  une ligne d'audit (`renommer_site`…). Les données déjà enregistrées
  gardent l'ancien nom (jamais réécrites) : c'est dit dans le panneau.
- **Fusion** : renommer vers un nom existant demande de cocher
  « Fusionner ». Groupe : en cas de doublon, les réglages d'agent et les
  modèles du groupe gardé l'emportent ; ceux de l'ancien sont retirés.
- **À vérifier** : les règles et tableaux qui écrivent `site="maison"` en
  dur sont listés (lien vers chacun), **pas modifiés** : réécrire une
  expression automatiquement pourrait en changer le sens sans qu'on le voie.
- **Machines…** : cases à cocher pour ranger plusieurs machines d'un coup ;
  décocher retire la valeur. Une ligne d'audit par machine (comme sa fiche).
- Après chaque changement : caches des étiquettes vidés (effet immédiat sur
  les prochaines données) et agents prévenus (réglages du groupe).
- Coût : rien en tâche de fond. Affichage : quelques `COUNT` sur de petites
  tables ; le panneau « Renommer » relit les règles et tableaux (quelques
  dizaines de lignes) seulement quand il est ouvert.
- Menaces : réservé aux administrateurs, jeton CSRF ; noms contrôlés
  (lettres, chiffres, . _ -) ; requêtes SQL écrites en entier (aucun nom de
  colonne assemblé) ; audit de chaque action.

## 108. Sondes : bouton « Vérifier maintenant » (21/11) **[Fait, validé le 25/11]**
- Bouton sur chaque ligne de la page Sondes et en haut de la fiche d'une
  sonde (administrateurs). L'essai part tout de suite, puis la sonde
  reprend son rythme. La page se met à jour seule pendant 30 s (zone
  `data-recharger`), puis se recharge une fois.
- **Sonde du serveur** : la demande passe à la boucle des sondes du
  serveur (canal en mémoire), essai dans la seconde.
- **Sonde d'un collecteur** : le serveur garde la demande en mémoire et la
  donne dans la réponse à la demande de configuration du collecteur, déjà
  ouverte en permanence (en-têtes `X-Mirador-Sonde` / `X-Mirador-Sonder`,
  réveil immédiat comme « Actualiser ») ; essai dans la seconde. Le
  collecteur annonce la capacité `sonder` ; plus ancien, le bouton est grisé
  (« collecteur à mettre à jour »).
- Retour du 21/11 (téléphone) : à la place du bouton grisé (raison visible
  seulement au survol de la souris), la raison est écrite en clair
  (« ↻ collecteur-lan à mettre à jour (0.6.4) », lien vers les mises à
  jour) ; après le clic, retour sur la ligne de la sonde (ancre) et non en
  haut de la page ; pendant la mise à jour seule de la page, la liste garde
  son affichage en cartes.
- Menaces : ce n'est **pas** une commande à distance : le collecteur ne fait
  qu'avancer l'essai d'une sonde déjà dans sa configuration (un nom inconnu
  est ignoré), avec les mêmes contrôles qu'à son rythme. Un essai par sonde
  toutes les 10 s au plus (refus au-delà) ; 100 noms au plus par en-tête,
  noms échappés ; demandes oubliées après 5 min ; un agent (mirador-agent)
  n'envoie pas l'en-tête et n'en reçoit jamais. Aucun port ouvert.
- Coût : nul hors usage (une petite table en mémoire, vide le plus souvent) ;
  un essai de plus par clic.

## 109. Mises à jour des agents : page revue (21/11, maquette validée) **[Fait, validé le 25/11]**
- **Tuiles** : version du parc, dernière publiée sur GitHub (importée ou
  « à importer »), machines à jour (barre verte / orange / rouge), fenêtre
  horaire.
- **Déployer en 3 étapes** : 1. importer depuis GitHub, 2. essayer sur une
  machine (version propre sur cette machine, retour seul en cas d'échec,
  comme avant), 3. déployer sur tout le parc (version du parc). L'étape en
  cours est en bleu, les étapes faites cochées ; l'état de la machine
  d'essai est affiché (en cours, réussi, échec avec « Réessayer »).
  Aucune nouvelle règle : mêmes actions qu'avant (cible, cible d'une
  machine, « Mettre à jour maintenant »), avec code 2FA.
- **Machines** : filtres Toutes / À jour / En retard / En échec ; échecs
  en premier, barre rouge (échec) ou orange (retard) ; version en
  pastille ; erreur sous la cible ; « Réessayer » / « Mettre à jour
  maintenant » sur la ligne. Équipements relevés par un collecteur (sans
  version) et machines en attente : non listés.
- **Versions sur le serveur** : une carte par version (architectures,
  agent et collecteur, retour autorisé, machines qui l'utilisent), celle du
  parc encadrée ; « Assigner au parc », « Supprimer » (si inutilisée).
- **Réglages repliés** : clé publique (ouverte d'office s'il n'y en a
  aucune), fenêtre horaire, versions gardées, publication à la main, dépôt.
- Coût : aucun calcul de plus côté serveur (mêmes lectures qu'avant, tri
  en mémoire de quelques dizaines de lignes). Menaces : inchangées (mêmes
  actions, code 2FA, signature vérifiée).

## 110. Mode administration : rouvrir facilement (21/11) **[Fait, validé le 25/11]**
- Constat : sur un appareil enregistré, une fois le mode administration
  expiré, il ne se rouvrait que depuis « Mon compte ». Et sur une page
  restée ouverte (PWA), le navigateur le croyait encore ouvert : il ne
  demandait pas le code et l'action était refusée.
- Correction :
  - bandeau discret « Mode administration fermé · **Ouvrir** » sur toutes
    les pages (administrateurs, mode activé dans Réglages › Sécurité) ;
    « Ouvrir » demande le code 2FA dans la fenêtre habituelle et revient
    sur la même page ;
  - la page connaît les secondes restantes : à la fin, le bandeau vert
    laisse place au bandeau « fermé » et le code est de nouveau demandé
    avant d'envoyer un formulaire (contrôle aussi au retour sur l'appli,
    minuteries gelées en arrière-plan sur téléphone).
- Menaces : inchangées. Le serveur reste seul juge (heure de fin dans la
  session) ; le navigateur ne fait que demander le code au bon moment.
  Ouvrir le mode exige toujours un code 2FA neuf (anti-rejeu, limite
  d'essais). Coût : nul.

## 111. Relecture de l'agent et du collecteur (21/11) **[Fait, validé le 25/11]**
Quatre relectures (collecte, envoi et configuration, mise à jour et
assistant root, collecteur). Chaque défaut a été vérifié (test qui échoue
avant la correction quand c'était possible) avant d'être corrigé.

**Sécurité (assistant root)**
- Certificats ajoutés dans l'interface : le chemin réel est contrôlé sur le
  fichier effectivement ouvert (ouverture `O_PATH`, contrôle, puis lecture
  par `/proc/self/fd`) : plus de course entre contrôle et ouverture, et un
  périphérique (ex. `/dev/watchdog`) n'est jamais réellement ouvert.
- Journaux de tâches Proxmox VE / PBS (dossiers de www-data et backup) :
  lus sans suivre de lien, ni tube, ni périphérique.
- Réseaux d'émetteurs syslog : tout le réseau doit être privé (avant,
  `10.0.0.0/0` devenait `0.0.0.0/0`).

**Collecteur**
- Syslog : plus de goroutine perdue par connexion ; ligne trop longue :
  début gardé, la fin jetée (elle pouvait passer pour un faux message) ;
  derniers lots envoyés avant un redémarrage.
- Sondes : pas de faux échec (ni `up=0` SNMP/UniFi) quand le collecteur
  s'arrête pendant un essai ; DNS : vraie question posée au serveur visé
  (avant, `/etc/hosts` du collecteur répondait) ; HTTP : un code 3xx
  attendu n'est plus suivi, certificat du site sondé.
- SNMP : marche des tables arrêtée à sa borne ; arrêt et durée (60 s)
  transmis à gosnmp.

**Mise à jour automatique**
- Délai d'essai compté depuis le début de l'essai (avant : remis à zéro à
  chaque redémarrage, une version qui plantait n'était jamais retirée).
- « Réessayer » : chaque demande du serveur ne sert qu'une fois (avant :
  boucle si l'horloge de l'agent retardait).
- États partiels (disque plein) : pas d'essai fantôme, échec non noté =
  pas de réinstallation en boucle ; self-test fait avant de renommer (la
  version « precedent » n'est plus supprimée).

**Envoi**
- File mémoire à sa vraie taille (lots copiés à leur taille : avant, 5 à
  6 fois la borne pendant une coupure).
- Horloge décalée : le serveur répond 409 (et non 400) : les lots sont
  gardés et renvoyés quand l'heure est bonne (avant, tout le tampon était
  jeté au démarrage d'une machine sans horloge matérielle).
- Tampon disque : un lot non envoyé n'est plus supprimé pendant une reprise ;
  fichiers à moitié écrits nettoyés ; à l'arrêt, sauvegarde après l'arrêt
  des envois (plus de double envoi).
- Reprise après une coupure : au plus 2 lots/s et `Retry-After` respecté
  (le quota de la machine reste pour la configuration, le direct…).
- Envoi allégé : une horloge qui recule ne bloque plus les jauges stables.

**Collecte**
- `statfs` toujours avec délai (2 s local, 5 s réseau) : un montage FUSE figé
  ne bloque plus toute la collecte ; montages lus dans `/proc/1/mountinfo`
  (comme node_exporter) : plus de disques en double venant du bac à sable
  systemd.
- Logs : `journalctl --all` (messages de plus de 4 Kio), limite de débit à
  l'horloge réelle, reprises Docker oubliées pour les conteneurs disparus
  (fuite mémoire).
- Adresse publique d'un VPS en /32 envoyée ; disques des VM Proxmox à 0
  (io.stat vide) : autres sources essayées ; tâches PBS au-delà de 60 :
  nettoyage, vérification… gardés ; systemd : un passage incomplet garde
  les valeurs d'avant.

**Laissé de côté (à décider)**
- Manifeste « retour autorisé » valable sans limite : ajouter une date
  d'expiration à la signature (changement du format signé).
- Sommes Proxmox par VM (cartes réseau ou disques retirés à chaud :
  pic sur les graphes) : une série par interface demanderait de revoir les
  tableaux.
- Logs Docker : stdout et stderr qui se croisent (rare) et lignes de plus de
  16 Kio des conteneurs TTY.
- Quota du serveur partagé entre données et contrôle (la pause de reprise
  suffit pour l'instant).

Coût : un `statfs` par montage passe par une goroutine (une vingtaine par
cycle de 10 s) ; une copie par lot mis en file (quelques Kio) ; rien
d'autre de mesurable. Menaces : réduites (voir « Sécurité »).

## 112. Suites de la relecture (21/11, décisions de l'utilisateur) **[Fait, validé le 25/11]**
- **Retour arrière limité dans le temps** : un manifeste « retour autorisé »
  porte une date de fin (7 jours après la signature), signée avec lui
  (`retour_jusqua`). L'agent refuse un retour sans date ou expiré. Les
  manifestes normaux ne changent pas (même message signé, mêmes fichiers).
  Les agents plus anciens refusent un manifeste « retour » au nouveau format
  (champ inconnu) : refus sans risque. Serveur : colonne
  `versions_binaires.retour_jusqua` (migration 0036). Menace couverte : un
  serveur piraté ne peut plus ramener le parc vers une vieille version à
  faille connue avec un manifeste « retour » signé des mois plus tôt.
- **Logs Docker (TTY)** : ligne plus longue que le tampon : début gardé
  (64 Kio, horodatage compris) au lieu de perdre toute la ligne.
- **Laissés tels quels** (décision du 21/11) : pics Proxmox lors d'un retrait
  à chaud (rare, cosmétique), croisement stdout/stderr Docker (très rare),
  quota du serveur partagé (à revoir seulement si des refus 429 apparaissent
  après une coupure).
- Coût : nul (une ligne de plus dans le message signé des manifestes
  « retour »).

## 113. Relecture de l'interface (21/11) **[Fait, validé le 25/11]**
Quatre relectures en parallèle (sécurité, machines, alertes/logs/réglages,
navigateur ordinateur et iPhone). Chaque point a été vérifié (test ou
navigateur) avant d'être corrigé ; un test Go par correction côté serveur.

**Sécurité**
- Import « agents » : un secret « *** » (UniFi, SNMP) n'est gardé que si
  l'adresse et l'empreinte TLS de l'équipement ne changent pas (même règle
  que le formulaire). Menace couverte : un fichier d'import modifié qui
  enverrait le mot de passe vers une autre machine du LAN ou d'Internet.
- Rôle : un rôle fixé par un autre admin efface le changement en attente
  de confirmation ; l'annulation automatique ne l'écrase plus.
- Déconnexion alors que la session n'est plus en mémoire, et 5 codes faux :
  l'appareil de confiance est oublié (le cookie volé ne revient plus).
- Lien des messages (adresse de l'interface) : code 2FA demandé aussi
  depuis Réglages › Interface.
- Audit : le chemin de l'adresse ntfy (le sujet, secret sans jeton) est
  masqué. Les lignes d'audit écrites avant le 21/11 le contiennent encore.

**Machines, sondes, événements**
- Renommer une machine emporte ses maintenances et ses sondes ; supprimer
  un collecteur qui porte des sondes est refusé.
- Réglages › Agents ne vide plus la partie « collecteur » d'une machine.
- Événements filtrés par machine dans la requête (avant la limite).
- Équipement créé seulement si le collecteur choisi en est un ; un réglage
  SNMP refusé n'écrit plus rien (`ModifierConfigSi`).
- Listes d'équipements relues après un détachement ou une suppression.
- Sites, types, groupes : machines refusées ou en attente non touchées ;
  lien « +N » vers une recherche exacte (`site:x`, `type:x`, `groupe:x`).
- Retrait d'une sonde absente : message d'erreur clair, pas d'audit vide.
- Nom de sonde proposé trop long : coupé proprement.

**Alertes, logs, réglages**
- « Voir autour » : deux lectures (avant / après) ; les lignes d'avant ne
  sont plus perdues sur une machine bavarde.
- Historique et incidents : les N alertes les plus récentes (pas les plus
  anciennes) ; filtre machine aussi sur `host` et `src_ip`.
- Règle : enregistrer une règle inconnue sans « Nouvelle règle » refusé.
- Tableaux : décimales bornées (6), durées négatives et très longues
  lisibles, import Grafana validé et période bornée à 31 j.
- Conservation : réduction en attente remplacée = dit à l'écran et dans
  l'audit ; jauge masquée si une partie est sans plafond ; saisie libre des
  décimales.
- Acquittement : heure de fin écrite dans le fuseau de l'interface.

**Navigateur**
- Modèles des messages : « Tous les canaux » fonctionne.
- Vue d'ensemble : le mode « Modifier la vue » n'est plus coupé par le
  rechargement automatique.
- Alertes en cours : tri et filtres gardés après chaque rechargement.
- Logs en direct : plus de lignes en double après une coupure réseau
  (`id:` / `Last-Event-ID`) ; flux fermé après 30 s d'onglet caché et repris
  au retour ; refus du serveur affiché.
- « Nouvelles depuis ta dernière visite » et « (N) » du titre : calculés
  sur le bloc des alertes (pas sur `<body>`).
- iPhone : titre long de la barre coupé avec « … » ; zoom de l'histogramme
  au doigt ; bouton « Rétablir les valeurs par défaut » de 44 px.
- Période commune : plus de requête inutile sur une page sans période.

**Fait ensuite (décision du 21/11)**
- Fiche d'un élément et « Événements › element= » : le nom cherché est
  filtré dans les requêtes (LIKE, avant la limite) puis sur le texte exact ;
  un événement ancien n'est plus caché par l'activité du reste du parc.
- Vue d'ensemble : le compte « à valider » reprend le cache de 60 s du menu
  et de la page Machines (avant : la configuration de chaque machine
  relue à chaque rechargement, toutes les 60 s par onglet ouvert).
- Fiches et page Éléments : parc « léger » (état + CPU) : 1 requête de
  métriques au lieu de 9, plus de prévision des disques ni de courbes.
- Vue d'ensemble : plafond et jauge du stockage masqués si une partie est
  sans plafond.

Coût : une à quatre lectures de logs de plus pour « voir autour » (petites
fenêtres) ; rien d'autre de mesurable. Menaces : réduites (voir « Sécurité »).

## 114. Mise à jour du serveur : étiquettes et ménage des images (21/11) **[Fait, validé le 25/11]**
Retour de l'utilisateur : Arcane annonçait « mirador-server:latest 0.6.0 →
0.6.6 » alors que le serveur tournait en 0.6.6.
- Cause : `mirador-maj-serveur` télécharge l'image par son empreinte signée
  (`image@sha256:…`, voulu) et ne touche pas aux étiquettes ; `:latest`
  restait sur la première image installée. Chaque version laissait aussi
  son image sur le disque (~30-50 Mo).
- Après une mise à jour réussie, il :
  1. pose `IMAGE:X.Y.Z` sur la nouvelle image et sur la précédente (gardée
     pour un retour à la main) ;
  2. retire l'étiquette `:latest` (seulement d'une image qui a reçu sa
     version : jamais de suppression par ce biais) ;
  3. supprime les autres images du dépôt `IMAGE` (par étiquette ou par
     empreinte), sans forcer : Docker refuse celles qu'un conteneur
     utilise.
- Rien de cela ne fait échouer la mise à jour : chaque souci est noté dans
  le journal. Sans l'identifiant de l'image en service, rien n'est supprimé.
- Commandes ajoutées : `docker image inspect`, `docker image ls`,
  `docker tag`, `docker image rm`. Arguments fixés par le programme ; les
  noms lus dans la sortie de Docker sont contrôlés (format d'identifiant,
  d'étiquette, d'empreinte) avant de servir.
- Menaces : aucune nouvelle entrée (la demande ne fournit toujours que la
  version, vérifiée). Risque traité : supprimer l'image du retour arrière
  (gardée et étiquetée) ou une image en service (Docker refuse).
- Coût : 4 à 10 commandes `docker` de plus après une mise à jour (quelques
  secondes) ; disque récupéré à chaque version.
- Sur le VPS actuel, la vieille `:latest` (0.6.0) partira à la prochaine
  mise à jour faite avec ce binaire ; on peut aussi la retirer à la main :
  `docker image rm ghcr.io/prohand/mirador-server:latest`.

## 115. Performances du serveur : mémoire des gabarits et des expressions (21/11) **[Fait, validé le 25/11]**
Mesure (test de charge, 50 agents, 2 h 30 d'historique) : CPU 3,7 à 10 %
d'un cœur (1,0 % le 10/11). Profil CPU : 83 % dans le ramasse-miettes,
car le tas vivant (~170 Mo) collait à `GOMEMLIMIT=200MiB`. Profil mémoire :
- gabarits HTML : ~40 Mo (morceaux.html, 58 Ko, relu pour chacune des ~70
  pages) ;
- 5 expressions régulières à classe Unicode répétée (`{0,200}`) : 1 à 4 Mo
  chacune, ~11 Mo ;
- échantillons arrivés en retard (rattrapage après coupure) : ~58 Mo, voulu
  et temporaire (libéré au rangement suivant).

Fait :
- un seul ensemble de gabarits : morceaux lus une fois, « contenu » renommé
  par page, nom défini deux fois refusé au chargement. 38,9 → 6,1 Mo ;
- paquet `motif` : expression simple + longueur vérifiée à part (même
  réponse, test de comparaison). ~11 → ~0,3 Mo.

Résultat (même test) : tas vivant 170 → 117 Mo, **CPU 3,75 → 1,27 %**. La
RSS reste ~190 Mo sous charge : Go garde la place permise par GOMEMLIMIT et
nettoie moins souvent (c'est le but). Au repos (1 machine, mesure longue
§ 116) : 76 Mo de RSS, 46 Mo de mémoire propre.

## 116. Fuites mémoire et CPU : agent et serveur (21/11) **[Fait, validé le 25/11]**
Deux relectures (agent + collecteur, serveur) ; chaque point prouvé par un
test (qui échoue sans la correction) avant d'être corrigé.

**Agent**
- journalctl qui donne une ligne puis échoue : relancé ~450 fois/s (curseur
  abandonné en boucle sans attente) → abandon une seule fois de suite.
- Configuration distante avec « recuperation » hors bornes : ~14 000
  demandes/s → rythme pris seulement entre 5 min et 1 h.
- Lot de logs : une rafale de longues lignes faisait un lot de ~8 Mio et
  10 Mio restaient gardés pour toujours → vidé dès qu'il est plein (signal),
  tampons agrandis rendus après l'envoi.
- `/proc/net/tcp` (100 000 connexions : 12 Mio, jusqu'à 60 Mio alloués),
  `fib_trie`, `route` : lus ligne à ligne, tampon fixe ; 10 000 routes au
  plus gardées.
- dpkg : ménage des installations de plus de 48 h à chaque passage ;
  apt-get : `WaitDelay` (un enfant qui garde la sortie ne bloque plus).

**Serveur**
- Notifications : « Grouper par » changé pendant une alerte → sa fin n'était
  jamais annoncée et un rappel partait toutes les 2 h jusqu'au redémarrage.
  La fin est retrouvée dans tous les groupes.
- Marques d'escalade et de rappel oubliées avec l'alerte.
- Suivi des changements : une clé par conteneur jetable (nom aléatoire)
  gardée pour toujours, en mémoire et en base → oubliée au ménage (6 h) si
  la machine est vivante et le conteneur n'est plus vu.
- Migration 0037 : index `alertes(active_le)` ; l'historique d'une période
  (Événements, Incidents, Disponibilité, page de statut) ne lit plus toute
  la table (15 ms à 100 000 alertes, coût qui grandissait avec l'âge).

**Mesure longue** (vrai serveur + vrai agent, intervalle 10 s, 45 min,
relevés toutes les 30 s) : serveur 76,3 → 76,6 Mo de RSS entre la 10ᵉ et
la 44ᵉ minute, agent 17,5 à 18,6 Mo sans tendance ; fils (10) et
descripteurs (13 et 25) constants ; CPU 0,14 % (serveur) et 0,06 % (agent).

**Fait ensuite (décision du 21/11 : « fais tout »)**
- Machines supprimées ou renommées : retirées de la mémoire de l'ingestion
  (décalage, réceptions, avertissements) et de la flotte (dernier état,
  « Actualiser » de plus d'un jour, essais de sondes périmés) toutes les
  heures ; le direct rend ses relevés (300 au plus) 10 min après la fin et
  fait son ménage à chaque minute (avant : seulement à l'ouverture d'une
  page en direct).
- Sondes retirées : dernier résultat et demandes d'essai oubliés.
- Tâches planifiées sans exécution depuis 180 jours : historique effacé
  (base et mémoire).
- Purge quotidienne par âge (conservation de l'historique, 180 j) :
  silences finis, maintenances ponctuelles finies, jetons d'installation
  expirés jamais utilisés, tokens révoqués, notes d'incident, écarts
  vmalert, historique des sauvegardes (la dernière réussie reste). Garde-fou :
  rien n'est effacé si la durée lue est nulle.
- Anciens noms des machines renommées : oubliés quand plus aucune donnée
  ne les porte (plus longue conservation des métriques et des logs) ; les
  graphiques ne les cherchent plus.
- Agent : le tampon de compression est gardé par l'encodeur et le résultat
  copié dans le tampon rendu par la file, qui sert enfin à nouveau (avant :
  une grande allocation par cycle) ; compteur de plantages d'un conteneur
  oublié après 24 h sans ligne de plantage (une règle sur ce compteur doit
  regarder moins de 24 h).

Coût des corrections : nul ou négatif (moins de mémoire, moins d'appels).
Menaces : un serveur ou un mandataire bogué ne peut plus faire tourner
l'agent en boucle ; un journal abîmé non plus.

## 117. Collecteur : relecture du code et épreuve réelle (21/11) **[Fait, validé le 25/11]**
Deux recherches : relecture du code (bugs, fuites) et épreuve du vrai
binaire 38 min (+ 9 min de profils) dans un réseau isolé : faux SNMP v3,
faux UniFi (normal, 401, 500, lent), sondes, syslog TLS 200 messages/s sur
20 connexions, messages mal formés ou énormes, connexions muettes,
30 000 connexions courtes, 73 000 refus, changements de configuration.

**Mesures (épreuve)** : RSS 16,9 à 23,4 Mo (objectif 30 Mio ✅), tas vivant
4,7 à 6 Mo, fils 9 à 11, descripteurs revenus à leur niveau après chaque
changement. CPU 0,18 % au calme ; 7,8 % sous 200 messages/s + connexions en
rafale (cas d'épreuve). **Aucune fuite.**

**Corrigé** (un test par point, qui échoue sans la correction)
- Syslog :
  - message BSD avec heure ISO (rsyslog RSYSLOG_ForwardFormat, syslog-ng
    iso) : « 2026-11-21T10 » pris pour le programme, un flux de logs de plus
    chaque heure, filtres par programme cassés ;
  - écoute impossible (adresse pas encore posée, DHCP lent, port pris) :
    plus jamais rouverte, et la mesure disait « écoute = 1 ». Nouvel essai
    toutes les 30 s, mesure juste, erreur écrite une fois ;
  - fin de message NUL acceptée (RFC 6587) ; lignes encore en file gardées
    à l'arrêt ; clé écrite avec Sync, recréée si le fichier est vide.
- UniFi : une connexion au compte par relevé, jamais fermée (1 440 sessions
  par jour sur le contrôleur) → session gardée, rouverte si elle expire,
  fermée à l'arrêt ; réponse lue élément par élément (avant ~4 fois sa
  taille en mémoire : 35 Mo pour 8,5 Mo).
- SNMP : colonnes utiles seulement (l'entrée entière était lue : ~5 fois trop
  de trafic, colonnes tronquées sur un grand switch) ; budget de 20 000
  réponses par relevé (un équipement bogué faisait ~68 Mo de pointe) ; tables
  coupées signalées (`mirador_snmp_tables_incompletes`) ; une même panne
  n'est plus écrite toutes les 30 s (port local dans le message).
- Sondes : échéance d'un certificat refusé gardée (l'alerte « certificat
  bientôt expiré » se résolvait au moment de l'expiration) ; messages
  d'erreur fixes (certificat, DNS trié, nombre JSON) : une étiquette de plus
  à chaque essai avant.
- **Redémarrage après un changement de configuration** (agent et
  collecteur) : passait par systemd (10 s sans syslog), et au 6ᵉ changement
  en 5 min (StartLimitBurst=5) le programme restait arrêté. Il se relance
  maintenant lui-même (execve, même PID, paquet `relance`) ; mise à jour et
  retour arrière passent toujours par systemd. Plus d'avertissement
  « context canceled » à chaque arrêt.

**Laissé tel quel**
- Coût par ligne syslog (~120 µs) : un appel système et un réveil par
  message ; à revoir seulement si un équipement envoie des centaines de
  lignes par seconde.
- Agent relancé sur place pendant qu'un enfant tourne (apt-get de la liste
  des mises à jour) : l'enfant finit en processus zombie jusqu'à l'arrêt
  suivant (rare, sans effet).

Coût des corrections : moins de trafic SNMP (colonnes) et de connexions
UniFi ; mémoire de pointe bornée. Menaces : inchangées (rien de nouveau
n'écoute ; la relance sur place exécute le même programme, mêmes
arguments).

## 118. Bascule du collecteur : retours du 22/11 **[Fait, validé le 25/11]**
- Page d'un équipement relevé par un collecteur : courbes de son tableau
  (Synology filtré sur lui, UniFi) au lieu des courbes Linux vides de
  l'agent. Choix par ses mesures (`systemStatus{job="snmp"}`,
  `up{job="unifi"}`) ; deux requêtes courtes à l'affichage de la page.
- Formulaire refusé (ex. sonde de certificat pour un équipement pas encore
  rattaché) : la page s'ouvre en haut, là où est le message ; les grands
  champs de texte (sondes, émetteurs syslog) sont réaffichés tels que
  saisis, une fois (gardés dans la session, jamais un secret ni un code) ;
  le message dit quoi faire (rattacher l'équipement d'abord).
- Écoute syslog : le collecteur envoie les adresses de ses interfaces
  (`mirador_adresse_info`, comme l'agent, réseaux de conteneurs exclus) ;
  l'interface propose ses adresses privées à cocher (route par défaut
  d'abord) et le port. Une seule écoute (une interface) ; adresse tapée à
  la main tant que le collecteur n'a pas envoyé ses adresses.
- Case « filterlog » affichée seulement quand elle sert : un émetteur a les
  mesures d'un pare-feu OPNsense (`pf_entries`), ou le collecteur a déjà
  jeté des lignes filterlog (7 jours), ou elle est cochée ; libellé
  « Pare-feu OPNsense : garder aussi son journal des paquets ».

Coût : une série par interface du collecteur (quelques-unes) toutes les
5 min. Menaces : inchangées (l'écoute reste limitée aux adresses privées,
vérifiée par le serveur et par le collecteur).

## 119. Page du collecteur : nouvelle présentation (22/11) **[Fait, validé le 25/11]**

Maquette validée le 22/11 (« Propose autre chose au niveau design »).

**Ce qui change (onglet « Collecte »)**
- 4 cases d'état en haut : équipements relevés, état du syslog (écoute,
  émetteurs, lignes/h), jours restants du certificat, refus du syslog sur 24 h
  (hors filterlog).
- Tableau « Ce que relève ce collecteur » : une ligne par équipement, une
  colonne par méthode (SNMP, UniFi, certificat HTTPS, syslog). Point vert,
  orange, rouge ou gris d'après les mesures reçues ; « + » pour ajouter une
  méthode (ouvre la carte, l'équipement déjà choisi : `?ajout=…&pour=…`).
  Sur téléphone : une carte par équipement.
- Une carte par méthode. Sondes de certificats et émetteurs syslog : une ligne
  chacun, avec ✕ pour la retirer et une ligne d'ajout. Plus de zone de texte
  (la 2e ligne qui disparaissait ne peut plus arriver).
- SNMP : « Modifier » préremplit le formulaire (mots de passe jamais réaffichés).
- Certificat du syslog : replié quand tout va bien, ouvert sinon.

**Actions ajoutées** (code 2FA ou mode administration, comme les autres) :
`sonde_ajouter`, `sonde_retirer`, `emetteur_ajouter`, `emetteur_retirer`.
Même adresse = remplacement, pas de doublon. Chaque changement passe les
mêmes contrôles que l'enregistrement complet (équipement rattaché, adresse
du LAN). L'enregistrement de l'écoute garde les émetteurs, le débit et la
rafale déjà réglés.

**Coût** : 6 requêtes instantanées au plus par affichage (`up` SNMP et UniFi,
échéance et succès des sondes, lignes et refus du syslog), filtrées sur les
équipements du collecteur et passées par le cache de requêtes de la console.
Rien de gardé en mémoire en plus ; rien de changé sur le collecteur.

**Menaces** : aucune surface nouvelle. Les noms d'équipements sont échappés
(`regexp.QuoteMeta` puis `strconv.Quote`) avant d'entrer dans une requête ;
les actions refusent un équipement non rattaché ou une adresse publique ; le
retrait ne touche que la ligne visée.

## 120. Page Machines et vue d'ensemble : nouvelle présentation (22/11) **[Fait, validé le 25/11]**

Maquettes validées le 22/11 (sans la case « Tâches de la nuit », jugée inutile).

**Page Machines**
- 4 cases en haut : en ligne (barre verte / rouge), muettes (noms), à regarder
  (mise à jour en échec, disque bientôt plein, alertes), paquets à mettre à jour
  (dont sécurité).
- Demande d'approbation : un bandeau d'une ligne (« nouvelle-vm demande à
  entrer »), le tableau d'approbation s'ouvre au clic (inchangé).
- Une tuile par machine, rangée par site (ou groupe, ou liste) : point de
  couleur, type et version, jauges CPU / mémoire / disque, pastilles de
  problème. Muette ou mise à jour en échec : fond rouge, en premier.
- Un collecteur montre ses équipements en pastilles dans sa tuile.
- Bouton « Tuiles / Tableau » : le tableau d'avant reste ; le choix est gardé
  par le navigateur (localStorage). Sans JavaScript : les tuiles.

**Vue d'ensemble**
- Bandeau du plus grave (machines muettes, alertes critiques…), sinon « Tout va
  bien ». Rien quand le bloc « Sites injoignables » le dit déjà.
- Cases : machines, alertes, sondes (réussies / total), certificat le plus
  proche de l'échéance, stockage. La case « Notifications » passe dans la
  ligne du bas.
- « À regarder », du plus grave au moins grave, avec un lien d'action : muettes,
  mises à jour en échec, sauvegarde du serveur, canal en panne, sondes en
  échec, tâches en échec, disques bientôt pleins, certificat sous 21 j,
  paquets de sécurité, redémarrages, éléments à valider, machines en attente,
  aucun canal.
- « Le parc d'un coup d'œil » : une pastille par machine, par site, et la carte
  de chaleur du processeur réduite aux 5 plus chargées.
- Ligne du bas : sauvegarde du serveur, canaux, mode ombre.
- Le tableau du parc et la carte de chaleur complète restent des blocs de
  « Modifier la vue », masqués par défaut tant que la disposition n'a pas été
  changée.

**Coût**
- Page Machines : les mesures de la vue d'ensemble (même fonction, 9 requêtes
  instantanées passées par le cache de la console). Rien en base.
- Vue d'ensemble : 3 requêtes instantanées en plus (sondes, deux échéances de
  certificats), en cache. Le reste vient des données déjà lues.
- JavaScript : une trentaine de lignes (bascule tuiles / tableau).

**Menaces** : aucune surface nouvelle (lecture seule, mêmes droits que les
pages d'avant). Les noms de machines et textes d'erreur passent par
l'échappement de `html/template`.

### 118.1 Mesures propres d'un collecteur renommé (22/11, après la 0.6.9)

- Constat : sur la page du collecteur, aucune interface proposée pour
  l'écoute syslog, alors que le collecteur 0.6.9 lisait bien ses adresses.
- Cause : le collecteur s'appelle `collecteur-lan` dans l'interface et
  `ancien-collecteur` sur sa machine. Ses mesures propres portent
  `instance="ancien-collecteur"` : le serveur les prenait pour celles d'un
  équipement non rattaché et les jetait (adresses, état de l'écoute syslog,
  échéance de son certificat, mesures internes).
- Correction (serveur) : une série avec `job="mirador-collector"` est
  toujours rangée sous le collecteur lui-même. Aucun relevé d'équipement ne
  porte ce job (snmp, unifi, certs) : un équipement non rattaché reste refusé.
- Coût : une comparaison de chaîne par série d'un collecteur.

### 120.1 Retours du 22/11 au soir (0.6.10 installée)

- **Doublon sur la vue d'ensemble** : le sous-titre répétait le bandeau
  (« 5 sur 5 répondent · aucune alerte active »). Il dit maintenant ce que le
  bandeau ne dit pas : « 5 machines · 1 site · mise à jour chaque minute ».
  Second retour (« Toujours doublon ») : « 5 machines » répétait encore la
  case Machines, et « 5 sur 5 répondent » aussi. Sous-titre : « 1 site · mise
  à jour chaque minute » ; bandeau vert : « rien à regarder pour
  l'instant » ou « N points à regarder plus bas, sans urgence ».
- **« Il manque des machines »** (page Machines, tuiles) : un équipement
  relevé par un collecteur n'était qu'une pastille dans la tuile du
  collecteur. Il a de nouveau sa tuile, juste après le collecteur ; la
  pastille reste. Icône d'après son type (stockage, pare-feu).
- **Métriques d'un OPNsense rattaché au collecteur** : Telegraf avec un
  token propre (bouton « Nouveau token » de sa page) ; le collecteur garde
  son syslog et sa sonde de certificat. La page d'un équipement sans agent
  montre le tableau OPNsense dès que `cpu_usage_idle` arrive, filtré sur
  l'étiquette `host` de Telegraf (une requête instantanée en plus, en cache).

- **Champs du code 2FA et gestionnaires de mots de passe** (vérification du
  22/11) : connexion et boîte « Action protégée » déjà bonnes. Corrigé :
  - les champs des actions protégées reçoivent un id `totp-N` (Bitwarden
    repère un champ TOTP par son id ou son nom) ;
  - la création de la 2FA à la première connexion a le compte caché
    (`username`) et le champ `id="totp"`, comme la page du code ;
  - Mise à jour du serveur : ses deux champs maison (sans mention TOTP,
    8 chiffres) remplacés par le champ commun.
  Un test parcourt tous les gabarits : chaque champ `name="code"` porte
  `autocomplete="one-time-code"`, la mention TOTP et la saisie numérique.
- **« Nouveau token » : le token apparaissait puis disparaissait.** Cause : la
  période des courbes retenue par le navigateur (§ 57) rechargeait la page
  machine aussitôt (`?periode=…`) ; le message, affiché une seule fois,
  était perdu au second chargement. Correction : pas de rechargement quand
  un message de retour est affiché (`data-message-unique`). Le bouton
  demande aussi le code 2FA dans la petite boîte (mode administration fermé).
- **État du token visible** (« on ne voit pas s'il y en a un de configuré »,
  OPNsense qui n'envoyait rien sans que la page le dise). Page machine, bloc
  Token et Détails : « Token actif, créé le … », dernier envoi reçu avec ce
  token, ou « Aucun token » (équipement : données par le collecteur). Le
  dernier envoi **refusé** d'une machine dont le token est reconnu (adresse
  non autorisée, token lié à une autre machine, lot invalide ou trop gros)
  s'affiche en rouge en haut de la page, avec l'adresse d'origine, tant
  qu'aucun envoi n'a réussi depuis. Coût : une entrée en mémoire par
  machine (perdue au redémarrage), une requête SQL de plus sur la page
  machine. Menace : le motif est un texte fixe (rien tiré de la requête),
  l'adresse est déjà montrée (« Dernière adresse vue »).
- **Jauges des équipements et du collecteur** (« collecteur-lan, fw et nas
  n'ont pas les mêmes infos »). Tuiles et tableau du parc : CPU, mémoire,
  disque aussi pour :
  - OPNsense (Telegraf) : `cpu_usage_idle{cpu="cpu-total"}`,
    `mem_used_percent`, `disk_used_percent` (hors devfs, tmpfs…) ;
  - SNMP (NAS) : `ssCpuIdle`, mémoire libre + tampons + cache sur
    `memTotalReal`, volume RAID le plus plein (Synology) ;
  - le collecteur : il envoie désormais les `node_*` de sa machine (CPU,
    charge, mémoire, débit disque, réseau, systèmes de fichiers ;
    collecteurs de l'agent réutilisés).
  Repli « or » dans les trois requêtes du parc : rien ne change pour une
  machine à agent. Page du collecteur : onglets « Collecte » (d'abord),
  puis « Machine » avec « En ce moment » et les rangées Ressources,
  Disques et Réseau du tableau Linux (« comme pour les linux »). Coût
  collecteur mesuré (4 CPU) : 101 séries (CPU 33, charge 3, mémoire 6,
  disques 21, réseau 18, montages 20), moins de 1 ms par cycle.
- **« En ce moment » en direct sur le collecteur** (0.6.13). Le collecteur
  annonce la capacité `direct` : sa page « Machine » reçoit un relevé par
  seconde tant qu'elle est ouverte, par la même boucle que l'agent
  (`distant.Lien`, 16 min au plus, arrêt sans page). Collecteur plus
  ancien : moyennes des 5 dernières minutes, sans message « agent trop
  ancien ». Coût : nul sans page ouverte ; sinon celui de l'agent (§ 97).
  Processus : voir le compagnon ci-dessous.
- **Compagnon des processus** (« voir tous les processus mais sécuriser »,
  0.6.13). Le collecteur garde `ProtectProc=invisible` (il écoute sur le
  LAN). Un second service, `mirador-collector-processus`, relève les
  processus :
  - même binaire, option `-processus`, mais copie posée par root dans
    `/usr/local/libexec` (le collecteur ne peut pas la remplacer : sinon un
    collecteur compromis prendrait la place du compagnon) ;
  - compte à part `mirador-processus` (le collecteur ne peut ni le tracer
    ni lui envoyer de signal) ;
  - aucun réseau (`RestrictAddressFamilies=AF_UNIX`, `IPAddressDeny=any` ;
    pas de `PrivateNetwork`, refusé dans certains conteneurs LXC), token et
    configuration du collecteur inaccessibles (`InaccessiblePaths`) ;
    `systemd-analyze security` : 1,1 (OK) ;
  - ne lit que `/proc/<pid>/stat`, le compte et le cgroup, jamais
    `cmdline` ni `environ`.
  Échanges par fichiers : repère vide `/run/mirador-collector/direct`
  touché par le collecteur pendant le direct (le compagnon n'en lit que la
  date) ; relevés `direct.json` (chaque seconde pendant le direct) et
  `minute.json` (5 plus gourmands en CPU et en mémoire, chaque minute) dans
  `/run/mirador-processus` (0644 : ce que `ps` montre déjà à tout compte).
  Le collecteur relit ces fichiers bornés (64 Kio, 10 ou 5 processus, noms
  de 64 octets, valeurs finies, moins de 5 s ou 3 min) et envoie les mêmes
  séries que l'agent (`mirador_processus_*`). Sans compagnon : direct avec
  ses seuls processus, pas de « cause probable » (plutôt qu'une liste
  trompeuse). Mise à jour : le compagnon suit le script d'installation, pas
  la mise à jour automatique du collecteur (format versionné, `v: 1`).
  Coût : un `stat` du repère par seconde ; un parcours de `/proc` par
  minute (et par seconde pendant le direct, comme l'agent) ; mémoire
  plafonnée à 12 Mio (`GOMEMLIMIT`), 40 Mio au plus (`MemoryMax`). Unité systemd inchangée (`/proc/stat` et
  `/proc/meminfo` restent lisibles avec `ProtectProc=invisible`, montages
  lus dans `/proc/self/mountinfo`).

## 121. Santé de mirador (22/11) **[Fait, validé le 25/11]**

Retour du 22/11 : « une page qui récapitule tous les services liés à
mirador ». Maquette validée : menu **Supervision**, tout en bas, nom
**Santé de mirador** (pastille : services à regarder) ; pas de carte
« ancienne pile », pas de bouton « copier le résumé » ; sur téléphone,
cartes repliées quand tout va bien.

- **Page `/sante-mirador`** (`/sante` reste le contrôle de vie du conteneur) (tout compte connecté, lecture seule) : bandeau (le
  plus grave, ou « tous les services vont bien »), quatre cases (Serveur,
  Collecteurs, Agents, Envois sans agent), filtres (Tous, À regarder, Root,
  Serveur, LAN), puis une carte par lieu :
  - **Serveur · mirador** (« Serveur · VPS » avant le retour du 23/11) : mirador-server (version, en marche depuis, mémoire,
    données), mirador-maj-serveur (**root**, dernier contrôle, version
    disponible), réception des données (points/min, rejetés, tokens
    refusés), stockage des métriques (état du disque de la page
    Conservation), logs (lignes/min, taille), règles et alertes (dernier
    tour réussi, règles en erreur), notifications (canaux en panne, envois
    et échecs 24 h, mode ombre), sauvegarde (dernière réussie, prochaine),
    certificats Let's Encrypt des collecteurs, sondes du serveur, page de
    statut ;
  - **une carte par collecteur** : le collecteur (dernier envoi, mémoire,
    CPU de sa machine), compagnon des processus (série
    `mirador_collecteur_compagnon`, 0.6.13), syslog TLS, SNMP, UniFi (vue de
    l'onglet Collecte), sondes du LAN ;
  - **Agents et envois** : une seule ligne pour l'agent et son **assistant
    root** (retour du 23/11 : « unifier ») : en ligne, à jour avec la
    version cible, assistants root à jour, plus ancien relevé root (séries
    `mirador_agent_root_*`) ; puis un « envoi direct »
    par machine sans agent qui a son token (Telegraf : dernier envoi, dernier
    refus).
  Chaque ligne : état (En marche, À regarder, En panne, Pas utilisé), une
  phrase, deux ou trois chiffres, lien vers son réglage.
- **Onglet Collecte** : colonne « Envoi direct » quand un équipement
  rattaché envoie lui-même au serveur avec son token (Telegraf d'OPNsense) :
  reçu il y a…, plus rien, refusé (motif) ou rien reçu (« on ne voit pas
  Telegraf ici »).
- **Onglet Collecte, colonne Syslog** : « reçu » aussi sur 24 h (« N lignes
  en 24 h ») pour un équipement discret ; avant, un NAS qui envoie quelques
  lignes par jour restait « rien reçu » alors que sa connexion TLS était
  ouverte (retour du 22/11). Une requête de plus par collecteur.
- **Pastille du menu** : dernier calcul, refait par la boucle de la console
  toutes les 2 min (jamais sur le chemin d'une autre page).
- **Services root** pris en compte : `mirador-maj-serveur` (VPS) et
  `mirador-agent-root` (machines à agent). Le collecteur n'en a aucun.

Coût : à l'ouverture de la page et toutes les 2 min, une vingtaine de
requêtes instantanées (cache de 20 s de la console), 6 de plus par
collecteur, quelques lectures en base ; la version publiée du serveur vient
du cache d'une heure de la page Mise à jour. Collecteur : une série de plus.
Menaces : lecture seule, aucune commande ; mêmes droits que les autres pages
de supervision (adresses autorisées et motifs de refus déjà visibles sur la
page de la machine).

## 122. Applications : nouvelle présentation (23/11) **[Fait, en service, pas encore essayé]**

Retour du 23/11 : « améliorer la partie Applications ». Maquette validée
(« fais tout » ; propositions Docker Compose dès 1 conteneur ; machine
hôte cochée d'office).

- **Page** : bandeau par application en panne (depuis quand, élément clé en
  cause), quatre cases (En panne, Dégradées, OK avec leurs noms,
  disponibilité moyenne sur 30 j), cartes avec « depuis », cause, frise des
  30 jours (un jour par barre : OK, dégradée, en panne ; survol : détail),
  état et détail de chaque élément (site · type, cible de la sonde, machine
  du conteneur), liens Incidents, Alertes, Modifier.
- **Applications proposées d'après Docker Compose** : un projet
  (`com.docker.compose.project`) sur une machine dont aucun conteneur n'est
  encore dans une application, dès 1 conteneur ; un clic ouvre le
  formulaire prérempli (conteneurs du projet, machine hôte, sonde liée à la
  machine qui porte le nom du projet, clé).
- **Éditeur sans syntaxe** : recherche, une case par élément (sondes,
  conteneurs, machines), bascule « clé », colonne « Éléments choisis »,
  machine hôte d'un conteneur cochée d'office (JavaScript ; sans lui la
  liste reste entière et le formulaire marche), case « Montrer sur la page
  de statut publique » (ajout, retrait, renommage, suppression suivis). Code
  2FA comme avant ; l'ancien format texte reste accepté.
- **Fiche** : bandeau « Pourquoi » (élément clé en cause, éléments qui
  répondent), frise des 30 jours, éléments avec leur état ; lien Modifier.
- Historique : alertes ApplicationEnPanne / ApplicationDegradee en base
  (même calcul que la page de statut, désormais partagé).

Coût : une requête de plus (conteneurs, `node_docker_container_running` sur
1 h) et une lecture des alertes d'applications sur 30 jours à l'ouverture
de la page ; rien en arrière-plan. Menaces : inchangées (administrateurs,
code 2FA, audit ; la page de statut ne montre que les noms choisis).

## 123. Conteneurs : nouvelle présentation (23/11) **[Fait, validé le 25/11]**

Retour du 23/11 : « améliorer la vue conteneur », « les graphiques doivent
être pareils que les machines ». Maquette validée (ajouts de l'agent : oui ;
vue d'office : par projet).

- **Agent** (collecteur Docker, aucune commande de plus vers Docker : tout
  vient de la liste et de l'inspection déjà lues) :
  - `node_docker_container_port{public,prive,proto}` : ports publiés, 20 au
    plus par conteneur, doublons IPv4 / IPv6 fusionnés ;
  - `node_docker_container_exit_code` : conteneurs arrêtés ;
  - `node_docker_container_health_failing_streak` et
    `node_docker_container_health_info{sortie,code}` (conteneur non sain
    seulement) : première ligne de la dernière sortie du test de santé,
    200 caractères, caractères de contrôle retirés, **secrets masqués** par
    le même masquage que les logs (`password=***`).
- **Page** : bandeau des conteneurs à regarder avec la raison en clair
  (sortie du test de santé, code de sortie expliqué : 137 = tué, politique
  de redémarrage), cinq cases (En marche x / y, Non sains, Arrêtés à tort,
  Redémarrés 24 h, Mémoire pleine), recherche (nom, image, projet, machine),
  filtres Tous / Problèmes / Arrêtés / Sans test de santé.
  - **Par projet** (d'office) : un groupe par machine et projet Compose,
    groupes à problème d'abord ; pastilles (non sains, arrêtés, « tout va
    bien »), application liée ou « + créer l'application » (admin) ; un
    groupe sain de plus de 3 conteneurs n'en montre que 2 (« voir »).
  - **Liste** : un seul tableau avec la machine et le projet. Choix retenu
    par le navigateur.
  - Ligne : image, « image changée il y a 2 j (A → B) » (changements des
    7 derniers jours), petite courbe du processeur sur 24 h et valeur,
    mémoire / limite avec jauge, redémarrages 24 h, démarré, Logs.
  - Processeur : **part d'un cœur** (comme `docker stats`), plus « part de la
    machine » : même unité que la fiche et les graphiques.
  - `?machine=` et `?etat=problemes|arretes` restent valables (liens des
    pages machine et du menu).
- **Fiche** : pastilles (image, projet, machine, politique, démarré, ports,
  application, image changée) ; bandeau « pourquoi » (test de santé en
  échec avec sa sortie, arrêté à tort avec le code de sortie, ou tué faute
  de mémoire) avec les **3 dernières erreurs de ses logs** sur 6 h (niveau
  lu, ou mot error / warn… dans le texte) ; quatre cases (santé ou état,
  processeur avec le maximum sur 24 h, mémoire en % de la limite,
  redémarrages 24 h et 7 j) ; **graphiques comme ceux d'une machine** :
  tableau `conteneur` (Processeur, Mémoire et limite, Redémarrages par
  heure, En marche et santé), même choix de période (1 h à 30 j), zoom,
  PNG, CSV, comparaison avec la semaine dernière ; conteneurs du même
  projet ; alertes, événements et étiquettes comme avant.

Coût (mesuré, 200 conteneurs sur 10 machines, banc de test) : page en
85 à 100 ms, 76 Mio alloués puis rendus (lecture de 24 h pour les petites
courbes, gardée 2 min), 583 Kio de HTML (les deux vues ; les pages ne sont pas compressées
par mirador, environ 5 fois moins pour 30 à 40 conteneurs). Fiche : 5 à 6 ms. 4 requêtes instantanées de plus (image, code de
sortie, test de santé, ports ; cache de 20 s), une lecture des changements
par machine. Agent : 3 séries de plus par conteneur au plus (souvent 0 ou 1),
mesure `TestDocker` inchangée en temps.

Menaces : la sortie du test de santé peut contenir un secret (URL avec mot
de passe) : masquée par l'agent avant l'envoi, coupée à 200 caractères,
affichée échappée. Les logs de la fiche passent par la recherche habituelle
(2 recherches à la fois au plus, 3 s maximum). Rien d'écrit, aucune
commande vers les agents.

## 124. Agent et assistant root : affichage plus clair (23/11) **[Fait, validé le 25/11]**

Retour du 23/11 : simplifier agent et assistant root avec un chroot ?
Réponse : non (un chroot n'est pas une barrière pour root, l'assistant
doit voir les disques, le pare-feu et les certificats de la vraie machine,
systemd l'isole déjà mieux) ; **on garde les deux morceaux** et on rend
l'affichage plus clair. Maquette validée (bloc dans l'onglet Réglages).

- **Santé de mirador**, carte « Agents des machines » :
  - les deux morceaux côte à côte : mirador-agent (« sans root » : envoie,
    se met à jour, aucun droit root ni port ouvert) et assistant root
    (« root · sans réseau » : pare-feu, SMART, certificats, commandes
    figées, aucun réseau) ;
  - deux lignes d'état séparées : Agents (en ligne, à jour) et Assistants
    root (à jour, relevé le plus ancien, problèmes : relevé ancien,
    erreurs, à mettre à jour) ;
  - tableau « Par machine » (repliable) : version de l'agent, de
    l'assistant (ou « non installé »), âge du relevé et ce qu'il lit ;
  - envois directs (Telegraf) dans leur propre carte.
- **Page machine › Réglages**, bloc « mirador sur cette machine » :
  - agent : version, utilisateur, réseau, dernier envoi, mise à jour ;
  - assistant root : version, quand, dernier et prochain relevé, ce qu'il
    lit (pare-feu, SMART et nombre de disques, nombre de certificats),
    erreurs ; « pas d'assistant root » expliqué s'il manque ;
  - bouton « Actualiser » déplacé dans ce bloc ;
  - **collecteur** : mirador-collector et compagnon des processus (sans
    root, sans réseau), avec la phrase « pas d'assistant root sur un
    collecteur » (seul le réglage du ping se fait en root, au démarrage).
- Pastille « root » partout en orange (au lieu de bleu).

Coût : 7 requêtes instantanées pour l'état des assistants (cache de 20 s),
sur la page Santé (calcul de fond toutes les 2 min) et sur la page d'une
machine. Rien de plus côté agent. Menaces : inchangées (lecture seule).

## 125. Agent dans un conteneur : matériel de l'hôte ignoré (24/11) **[Fait, validé le 25/11]**

Retour du 24/11 : pbs et pdm (conteneurs LXC) avaient le modèle « Machine
physique » coché tout seul. Dans un conteneur, `/sys` et `/proc` montrent le
matériel de l'**hôte** : capteurs de `/sys/class/hwmon`, ventilateurs, pools
ZFS (`/proc/spl`), grappes RAID (`/sys/block/md*`). L'agent les envoyait
comme les siens : fausse détection du modèle, températures de l'hôte en
double, et alertes de chauffe répétées sur chaque conteneur.

- **Détection** au démarrage (une seule fois) : `/run/systemd/container`
  (écrit par systemd dans un conteneur LXC, nspawn, podman… ; lisible par
  tous, contenu vérifié) ou `/.dockerenv` (Docker).
- **Dans un conteneur** : ni collecteur « matériel » (ventilateurs, ZFS,
  RAID, ni leurs séries `mirador_agent_detecte`), ni températures, même si un
  modèle les demande. C'est l'agent de l'hôte qui les surveille. SMART était
  déjà écarté par le script d'installation (`systemd-detect-virt`).
- Nouvelle série `mirador_agent_conteneur{genre}` (1 par conteneur).
- Page machine › Réglages › bloc « mirador sur cette machine » : ligne
  « Conteneur : LXC : capteurs, ventilateurs, ZFS et RAID de l'hôte ignorés ».

Coût : une lecture de fichier au démarrage ; moins de séries envoyées par
les conteneurs ; une requête instantanée de plus sur la page d'une machine.
Menaces : aucune nouvelle (lecture d'un fichier public, contenu filtré par
une expression stricte avant d'être une étiquette).

## 126. Relais Docker à adresse fixe (24/11) **[Fait, validé le 25/11]**

Retour du 24/11 : sur sup, mail et proxy (pare-feu avec sortie en DROP),
alerte « Docker : démon injoignable ». L'agent joint le relais par
`127.0.0.1:12375` ; Docker relaie vers le conteneur par le pont par défaut,
et cette sortie (`docker0`, `172.19.0.1` → `172.19.0.2:2375`) était jetée.
L'adresse du conteneur sur le pont par défaut n'est pas fixe (attribuée au
démarrage, `--ip` refusé sur ce pont) : il aurait fallu ouvrir toute la plage.

- Le script d'installation crée un réseau Docker dédié **`mirador-docker`**
  (pont nommé `br-mirador`, plage `172.31.254.0/29` par défaut, choix de
  l'utilisateur adapté : `172.254.254.0/29` n'est pas une plage privée ;
  conteneurs isolés entre eux) et y place le relais en **`172.31.254.2`**.
  Une seule règle de pare-feu, la même sur toutes les machines :
  `-o br-mirador -s 172.31.254.1 -d 172.31.254.2 -p tcp --dport 2375`.
- L'agent ne change pas : toujours `http://127.0.0.1:12375` (il refuse toute
  adresse non locale, le relais n'étant pas chiffré).
- `--docker-reseau PLAGE` : autre plage, **privée** seulement (10/8,
  172.16/12, 192.168/16), de /24 à /29, alignée ; sinon refus.
- Relancer le script : relais déjà au bon endroit → gardé ; ancien relais
  (pont par défaut) → recréé ; réseau existant avec une autre plage → arrêt
  avec la commande à relancer.
- Fin d'installation : test de `/_ping` par le chemin de l'agent ; s'il
  échoue, le script affiche la règle de pare-feu à ajouter (sans s'arrêter).
- Relancer le script ne perd plus la liste des services ignorés : sans
  `/etc/obs-systemd-ignore` (supprimé avec l'ancienne stack), celle
  d'`agent.conf` est gardée.
- Le script est embarqué dans le serveur : la nouvelle version arrive avec
  la mise à jour du serveur.

Coût : aucun (un petit réseau Docker de plus). Menaces : le relais reste en
lecture seule et joignable seulement par l'hôte ; la règle de sortie est
limitée à une adresse et un port ; la plage est vérifiée privée (pas de
masquage d'adresses publiques).

## 127. Vérifier maintenant, délais réduits, bandeau « Tout va bien », paquets (25/11, maquettes validées) **[Fait, validé le 25/11]**

Retours du 25/11 : forcer la vérification d'un service en échec ; le retour
à la normale d'un service prenait jusqu'à 2 min ; « Tout va bien » sur la
vue d'ensemble malgré des avertissements ; « la liste arrive avec la mise à
jour de l'agent » affiché à tort ; titre « Services » coupé sur téléphone.

**Délais**
- Agent (`veille`) : un service qui **sort de l'échec** (actif, ou arrêté
  proprement) est signalé comme la panne (événement `service-retour`, D-Bus,
  lecture seule ; unités déjà en échec au démarrage lues par
  `ListUnitsFiltered`). L'agent fait un relevé tout de suite et le serveur
  réévalue les alertes 2 s après : l'alerte se ferme en quelques secondes.
  Le journal des événements le montre (« nginx.service de nouveau actif »).
- Règles de modèle : champ `intervalle` (10 s à 1 h, défaut 1 min) ;
  `LinuxServiceEnEchec` évaluée toutes les **15 s** (agent ancien).

**« Vérifier maintenant »** (page d'une alerte d'une machine à agent ;
ligne en échec du bloc Services)
- Le serveur réveille l'agent par la demande de configuration gardée
  ouverte (en-têtes `X-Mirador-Verifie` / `X-Mirador-Verifier`, capacité
  `verifier` ; un ancien agent n'est jamais réveillé pour rien, le bouton
  est remplacé par « agent à mettre à jour »). L'agent fait un **relevé
  complet** (collecteurs lents compris) et relance l'assistant root (une
  fois par minute au plus). Aucune commande de plus que d'habitude : la
  règle « jamais d'exécution à distance » est respectée.
- Serveur : une demande par minute et par machine ; alertes réévaluées 6 s
  puis 25 s après. La page montre l'attente (rechargement toutes les 5 s),
  puis le résultat d'après la dernière réception de métriques (« Réparé :
  alerte fermée », « nginx.service toujours en échec », ou « pas de réponse
  de l'agent »). Admin seulement, sans code 2FA (rien n'est modifié).
- Pas de bouton sur un service OK : une panne est déjà signalée tout de suite.

**Paquets**
- Agent : nouveau calcul 2 min après de **nouvelles listes d'apt** (date de
  `/var/lib/apt/lists` et de `pkgcache.bin`, relue à chaque passage, un
  `stat`), 15 min après un **échec** (au lieu de 6 h) ; envoie
  `apt_upgrades_calcule_le` et `mirador_agent_mises_a_jour_echec{raison}`
  (motif borné à 100 caractères sûrs).
- Page machine : pastille « relevé il y a … » ; liste absente : motif de
  l'échec, « calcul en cours », ou « agent qui n'envoie que le nombre ».

**Nombre de paquets** (retour du 25/11 : « 573, ce chiffre est faux »)
- L'agent comptait toutes les lignes `Inst` de la simulation `dist-upgrade`,
  y compris les **nouveaux paquets** que la mise à jour installerait (noyau,
  dépendance) : 76 au lieu de 68 sur pbs1 (`apt list --upgradable`).
  Désormais `apt_upgrades_pending` (et la sécurité) ne compte que les
  paquets installés qui ont une nouvelle version ; les nouveaux vont dans
  `apt_upgrades_new_pending` et sont annoncés à part dans le bloc de la
  machine (« + 8 nouveaux paquets… installés par `apt full-upgrade` »).
- Page Machines : la case devient **« Machines à mettre à jour »** (nombre
  de machines en grand, « N paquets en tout, dont X de sécurité (…) »
  dessous) ; elle mène au filtre `?filtre=paquets` (et non plus à la vue
  d'ensemble).

**Vue d'ensemble** : « Tout va bien » seulement sans avertissement actif ni
pastille orange ou rouge. Ordre : machine muette → alerte critique → erreur
de « À regarder » → **avertissements** (« 2 avertissements en cours » et
lesquels) → **machine orange ou rouge** (« 1 machine à regarder », avec les
alertes prises en charge) → « Tout va bien », où points sans urgence et
simples infos sont comptés à part.

**Téléphone** : le titre d'un bloc repliable ne se laisse plus écraser par
ses pastilles (elles passent à la ligne).

Coût : agent, un `stat` de plus par minute et un signal D-Bus de plus par
retour de service ; serveur, une règle évaluée 4 fois plus souvent, 2
requêtes instantanées de plus sur la page d'une machine. Menaces : le bouton
ne fait que réveiller l'agent (pas de paramètre transmis) ; page de retour
limitée à `/alertes/…` et `/machines/…` ; motif d'échec filtré.

## 128. Sauvegarde téléchargeable, VM exclue de « sans sauvegarde planifiée » (25/11) **[Fait, validé le 25/11]**

Retours du 25/11 : garder une copie des sauvegardes hors du VPS sans
nouveau service (SFTP vers le NAS écarté) ; la VM 200 `pbs` (le Proxmox
Backup Server lui-même) déclenche « VM sans sauvegarde planifiée » à tort.

**Télécharger une sauvegarde**
- Réglages › Sauvegardes : lien « Télécharger » par archive, et
  « Télécharger la dernière (taille) » à côté de « Sauvegarder maintenant ».
- Route `GET /reglages/sauvegardes/telecharger/{nom}`, admin seulement ;
  le nom doit suivre le motif des archives (`mirador-AAAAMMJJ-HHMMSS.sauvegarde`),
  pas de chemin ; fichier lu dans le dossier des archives ; audit
  `sauvegarde_telechargee`.
- L'archive reste chiffrée (AES-256-GCM, clé `secrets/mirador_cle`) : la
  copie seule ne sert à rien sans la clé, à garder **ailleurs**.
- Coût : aucun hors du clic (lecture du fichier en flux, pas en mémoire).

**Ne pas surveiller une VM** (règle `VMSansSauvegarde`)
- Bouton « Ne pas surveiller » (motif facultatif) sur la page de l'alerte
  et sur chaque VM de la carte « sans sauvegarde planifiée » (Tâches
  planifiées). Liste « N VM exclue(s) · voir » avec « Surveiller à nouveau ».
- Stockage : réglage `taches.invites_exclus` (JSON, 500 au plus) ; audit
  `invite_exclu` / `invite_reintegre`. Rien ne change côté agent.
- Le serveur écrit chaque minute une série `mirador_pve_invite_exclue{instance, id}`
  par VM exclue ; la règle devient
  `mirador_pve_invite_sans_sauvegarde == 1 unless on (instance, id) mirador_pve_invite_exclue`.
  L'alerte se ferme seule à l'évaluation suivante (quelques minutes).
- Au démarrage, la règle posée avec l'ancienne expression reçoit la
  nouvelle ; une expression modifiée à la main est **laissée** (la remettre
  par défaut pour profiter des exclusions).
- Coût : une série par VM exclue (quelques octets), une lecture du réglage
  par minute.
- Menaces : machine et numéro contrôlés (`^[0-9]{1,9}$`), motif et nom
  bornés à une ligne ; admin + CSRF ; page de retour limitée à `/alertes/…`
  et `/machines/…`. Une exclusion masque une vraie VM oubliée : elle reste
  visible (liste, auteur, motif, audit).

## 129. Agent : connexion bloquée vers le serveur renouvelée, arrêt du direct journalisé (25/11) **[Fait, validé le 25/11]**

Retour du 25/11 : après la mise à jour du serveur (coupure de 10 s),
ansible n'arrivait plus à envoyer pendant plusieurs minutes (« context
deadline exceeded » toutes les 30 s), alors qu'un `curl` depuis ansible
répondait en 0,07 s et que les autres agents envoyaient. Le direct, qui
passe par le même chemin, s'arrêtait sans rien écrire : la page restait sur
« connexion à l'agent… ». Revenu tout seul.

Cause retenue : connexion HTTP/2 vers le VPS ouverte pendant la coupure et
restée muette ; Go la réutilise tant que TCP ne l'a pas déclarée morte
(plusieurs minutes), chaque requête attend son délai puis abandonne.

- **Ping HTTP/2** (`envoi.TransportServeur`, utilisé par les envois et par
  le lien de configuration, direct et mises à jour) : rien reçu pendant
  20 s → ping ; pas de réponse en 10 s → connexion fermée ; écriture
  bloquée 15 s → fermée.
- **Renouvellement** : après 2 délais dépassés d'affilée (envois,
  direct), les connexions au repos sont fermées ; l'envoi suivant en ouvre
  une neuve. Journal : « serveur sans réponse : connexion renouvelée ».
- **Direct** : l'arrêt après 3 échecs est écrit au journal avec la raison
  (HTTP 502, délai dépassé…).
- Coût : un ping de quelques dizaines d'octets par connexion silencieuse
  toutes les 20 s (la connexion d'attente de configuration surtout) ; rien
  en mémoire.
- Menaces : aucune nouvelle ; pas de nouveau port, mêmes vérifications TLS.

Ménage : playbook `effacer-echecs-ancienne-stack.yml`
(docs/deploiement-agents.md § 5.4) pour les services supprimés restés
« en échec » (`systemctl reset-failed`).

## 130. « À regarder » : raison et bons liens (26/11) **[Fait, à valider]**

Retours du 26/11 : le bandeau « 1 machine à regarder » ne disait pas
pourquoi ; « Voir » du disque bientôt plein menait à toutes les machines,
celui du certificat à la page Sondes (certificat lu par l'agent de
jellyfin) ; la case « À regarder 1 » de la page Machines donnait
« Problèmes (0) ».

- Bandeau : « sup : disque plein dans 13 j » (ou alerte en cours, prise en
  charge, mise à jour en échec, muette) ; une machine : le bouton mène à
  l'endroit qui le montre (graphiques Disques `#r-disques`, onglet Activité,
  bloc de mise à jour `#maj`).
- « À regarder » › disque : une machine → ses graphiques Disques ;
  plusieurs → filtre « Problèmes ».
- Certificat lu par un agent : tableau « Certificats TLS » filtré sur sa
  machine (`min by (instance, path)`) ; certificat d'une sonde : page
  Sondes. Même lien sur la case Certificats.
- Filtre « Problèmes » de la page Machines : compte aussi les points
  orange (alerte, disque bientôt plein, paquets de sécurité), comme la
  case « À regarder ».
- Coût : aucun (mêmes requêtes, une étiquette de plus dans un `min by`).
- Correctif (26/11, après 0.6.23) : le lien du disque visait `#disques`
  alors que la rangée s'appelle `r-disques` (comme dans le sommaire) ; la
  page rouvrait le dernier onglet (Activité). Lien construit avec `ancre`.

## 131. « Autoriser cette adresse » après un refus d'adresse (26/11) **[Fait, à valider]**

Retour du 26/11 : dns2 (VPS en double pile) refusé une minute en IPv4
(« adresse non autorisée ») : son jeton n'acceptait que son IPv6. Le refus
n'était visible que dans les logs du serveur, et disparaissait de la page
dès l'envoi réussi suivant (repassé en IPv6).

- Page machine : un refus « adresse non autorisée » reste affiché **24 h**,
  même si des envois ont réussi depuis (« la machine change sans doute
  d'adresse, IPv4 et IPv6 »), tant que l'adresse n'est pas autorisée.
- Bouton **« Autoriser cette adresse »** (admin, code 2FA comme la liste
  des adresses) : ajoute l'adresse du dernier refus à la liste existante
  (audit `ips_autorisees`).
- Menaces : seule l'adresse du dernier refus de cette machine est acceptée
  (une autre est refusée) ; jamais si la liste est vide (toutes déjà
  admises) ; 2FA et CSRF. Le refus est gardé en mémoire (perdu au
  redémarrage du serveur).
- Coût : aucun (refus déjà gardé en mémoire, une lecture de plus).

## 132. Courbes sur 7 et 30 jours jusqu'à maintenant ; prévision « disque plein » plus prudente (26/11) **[Fait, à valider]**

Retours du 26/11 :
- tableau OPNsense en « 7 j » : « dernière donnée il y a 24 h », alors que
  fw envoyait toutes les 30 s (page de fw correcte, en 6 h) ;
- sup « disque plein dans 15 j » le lendemain de 2,4 Go libérés.

**Courbes longues** : au-delà de la rétention brute (7 j), la lecture passe
par la base agrégée (un point par 5 min), qui ne couvre que les fenêtres
finies depuis plus de 24 h (retard accepté pour les points d'un agent).
Toutes les courbes en 7 j ou 30 j s'arrêtaient donc 24 h avant maintenant,
quelle que soit la machine. Correction : la lecture fusionne les agrégats
jusqu'à leur fin et la base brute ensuite (`storage.NewMergeQuerier`, sans
recouvrement). Coût : une seconde lecture sur au plus 24 h de données
brutes, pour les seules périodes longues.

**Prévision « plein dans N j »** : la pente sur 7 jours seule réagissait à
une hausse ponctuelle (journal, images Docker) et restait vraie plusieurs
jours après un ménage. Le disque doit maintenant perdre de la place sur 7
jours **et** sur le dernier jour ; on retient la plus lente des deux pentes.
Coût : une requête instantanée de plus, mise en cache 10 min comme l'autre.

## 133. Tableaux : nouvelle présentation (26/11, maquettes validées) **[Fait, à valider]**

Demande du 26/11 : « des Tableaux plus classe ». Maquettes envoyées le 26/11
(liste, tableau sur ordinateur et téléphone), validées le jour même.

**Liste des tableaux**
- Une carte par tableau installé : icône, ce qu'il couvre (le filtre qui a
  le plus de valeurs : « Machine : 26 »), nombre de panneaux, ses **trois
  premiers chiffres** (rouge ou orange s'ils sont à regarder ; choix du
  26/11 après la 0.6.25 : la petite courbe, étirée sur sa hauteur,
  grossissait le moindre écart et ne disait rien pour les certificats), état (« N points
  à regarder » si des chiffres sont en attention ou en erreur, « tout va
  bien » sinon), origine (fourni, modifié, créé ici).
- Étoile « favori » : en tête de la liste, retenue par le navigateur
  (`localStorage`, rien sur le serveur).
- Menu « ⋯ » (admin) : Modifier, Dupliquer, Exporter, Rétablir l'original,
  Supprimer (remplace le tableau « Gérer les tableaux »).
- « Importer » et « + Nouveau tableau » en boutons en haut (formulaires en
  menu déroulant).
- Proposés par mirador : seulement ceux dont des données arrivent ; les
  autres repliés sous « Sans données chez vous ».
- Coût : résumé calculé au plus une fois par 5 min et par tableau (une
  requête par filtre et les chiffres ; plus de courbe à calculer).

**Page d'un tableau**
- Barre de filtres compacte, collante en haut sur ordinateur : filtres en
  pastilles (envoi dès le choix), périodes en liens 1 h · 6 h · 24 h · 7 j
  · 30 j (filtres gardés), « Comparer avec la semaine dernière ».
- Sommaire des rangées ; une rangée qui a des chiffres en attention ou en
  erreur est en orange avec leur nombre.
- Chiffres en cases compactes sur une ligne (explication en infobulle),
  trait rouge ou orange pour un chiffre à regarder.
- Graphiques deux par ligne (une colonne sur téléphone), moyenne de la
  période en tête, légende plus discrète et toujours présente : au-delà de
  5 courbes, les 5 à la valeur la plus haute puis « + N autres » qui déplie
  le reste (choix du 26/11 ; avant, plus de légende du tout au-delà de 12
  courbes, soit le CPU d'un parc de 26 machines) ; graphiques sans données
  regroupés en une ligne avec « Afficher » (aussi sur la page machine).
- Pourcentages d'un tableau (CPU, mémoire, disque) : petite barre colorée.
  Sur téléphone, ces tableaux restent en lignes compactes (défilement de
  côté) au lieu d'une carte par ligne.
- Coût : rien de plus côté serveur (moyenne calculée dans le navigateur).
- Menaces : aucune nouvelle (mêmes requêtes, mêmes droits ; favoris dans le
  navigateur seulement).

## 134. Temps de calcul du serveur par partie, mémoire propre (26/11) **[Fait, à valider]**

Mesure du 26/11 sur le parc complet : 4,9 % d'un cœur (objectif < 5 %) et
252 Mio au plus (objectif < 256 Mio), sans savoir qui consomme.

**Mémoire** : relevé du 26/11 (`/proc/PID/status`, `memory.stat`) : 159 Mio
de mémoire propre (`anon`), le reste est le cache des fichiers de la base de
mesures, que le noyau reprend avant la limite du conteneur. `docker stats`
compte le cache actif (212 = 159 + 50 + 2 Mio) : l'objectif se juge sur la
mémoire propre (marge ~95 Mio). Nouvelle série `mirador_processus_anon_octets`,
affichée « mémoire propre » dans Santé de mirador.

**Temps de calcul** (paquet `charge`) : compteurs du temps passé par partie
(réception des mesures, des logs, interface hors flux en direct, tâches de
fond : agrégation et métriques internes ; les règles d'alerte reprennent la
durée déjà mesurée), temps CPU réel du processus (`getrusage`) et du
ramasse-miettes (`runtime/metrics`). Séries `mirador_serveur_cpu_secondes_total`,
`mirador_serveur_cpu_gc_secondes_total`, `mirador_serveur_temps_secondes_total{partie}`.
Santé de mirador : ligne « Temps de calcul » (15 min), total puis parties
triées ; en attention au-delà de 5 % d'un cœur.
- Pas d'outil de profilage exposé (aucune nouvelle surface d'attaque).
- Coût : deux lectures d'horloge par requête, 8 séries de plus par minute.

## 135. Flux bloqués : carte en direct, monde et « Mon réseau » (26/11, maquette validée) **[Fait, à valider]**

Demande du 26/11 : « une carte en temps réel des flux bloqués par les pare-feu ».
Choix : les deux vues (monde et réseau), tous les pare-feu (OPNsense et
iptables des machines), flux **entrants** seulement. Remplace l'ancienne page
« Flux entrants bloqués » (§ 6.6, § 18.20), qui relisait les logs à chaque
affichage (24 h au plus, 10 000 lignes).

**Sources**
- iptables : lignes du noyau `IN=x OUT= SRC=… DPT=…` reçues par l'ingestion
  des logs (envoyées par l'agent comme avant), comptées au passage et gardées
  dans les logs.
- OPNsense : le collecteur lit `filterlog` (CSV) avant la limite de débit du
  syslog, garde `block` + `in` + source publique, compte par 10 s
  (pare-feu, interface, adresse, protocole, port, règle) et envoie des lignes
  de comptage au format du noyau avec `N=` (ident `mirador-flux`), dans le
  même lot que le syslog. Le serveur les compte sans les ranger dans les logs.
  Avant : `filterlog` était jeté (plusieurs Go par jour).
- « Entrant depuis Internet » = source publique : ni privée, ni locale, ni
  100.64/10, ni plages de documentation ou réservées.

**Rangement** (paquet `fluxbloques`)
- Mémoire : 60 seaux d'une minute (vues Direct et 1 h, fil des 200 derniers
  blocages, « / min ») et le seau de l'heure en cours. Clés bornées par seau
  (minute : 300 adresses, 200 par autre compteur ; heure : 10 000 et 2 000) ;
  au-delà « autres », et « + de N adresses » à l'écran.
- `flux.db` (SQLite à part, hors sauvegardes) : résumé par heure — totaux
  par pare-feu, pays × pare-feu, pare-feu × port (150 premiers), pays × port
  (150 premiers), adresses (1 000 premières). Heure en cours réécrite toutes
  les 5 min et à l'arrêt ; reprise au redémarrage. Conservation 30 jours,
  adresses 7 jours.
- 7 j et 30 j : sommes faites par SQLite (pas de rechargement en mémoire),
  résultat gardé 1 min.

**Page** (Tableaux › Flux bloqués, maquette du 26/11)
- Périodes Direct (1 h + fil en direct), 1 h, 24 h, 7 j, 30 j ; 5 cases
  (par minute avec petite courbe, total et écart avec la période d'avant —
  seulement si la base couvre toute la période d'avant —, adresses, pays,
  port le plus visé).
- Onglet **Monde** : pays colorés (échelle logarithmique), en direct un
  point et un trait vers « vos pare-feu » (pays réglable, Réglages ›
  Interface, FR par défaut) pendant 10 s ; frise par minute ou par heure avec
  le pic expliqué (adresse et port dominants) ; fil des derniers blocages,
  bouton pause.
- Onglet **Mon réseau** : trois colonnes (pays → pare-feu → ports), 4 à 5
  plus gros + « autres », épaisseur = nombre ; un clic filtre la page sur
  le pays, le pare-feu ou le port ; en direct un point parcourt les liens.
  Avec un filtre pays ou port, le lien pare-feu ↔ port (ou pays) est estimé
  au prorata (dit à l'écran).
- Classements : pays, ports (avec nom du service), pare-feu, adresses les
  plus insistantes (pastille « N pare-feu » ; une phrase quand une adresse
  essaie plusieurs machines). Adresse → recherche dans les logs.
- Direct : `GET /flux-bloques/direct` (text/event-stream), au plus un envoi
  par seconde, 8 pages en même temps, 30 min puis arrêt ; texte posé avec
  `textContent`, CSP inchangée (pas de style en ligne : barres en classes
  `largeur-N` et SVG).

**Coût mesuré** (machine de développement)
- Collecteur : 0,6 µs et 1 allocation par ligne filterlog ; mémoire bornée
  à 5 000 clés par fenêtre de 10 s (au-delà, comptés « perdus », série
  `mirador_collecteur_flux_bloques_perdus_total`).
- Serveur : 8,8 µs par ligne iptables (expressions régulières), 34 ns pour
  une ligne ordinaire (aucune expression lancée sans « SRC= ») ; ex. 100
  blocages/min ≈ 0,002 % d'un cœur.
- Mémoire : pire cas mesuré 5,7 Mio (balayage de 300 000 blocages tous
  différents en une heure) ; GéoIP 6,3 Mio, gardée tant que des flux
  arrivent (avant : chargée seulement en ouvrant la page).
- Disque : simulation de 30 jours à 4 000 blocages/heure (8 pare-feu, un
  quart de balayages de ports) : `flux.db` 30 Mo, écriture de l'heure 6 ms.
- Page : 24 h 62 ms, 7 j 0,46 s, 30 j 0,77 s, 1 à 36 Mio alloués le temps du
  calcul (première version : 240 à 520 Mio, réécrite avant livraison).

**Menaces**
- Un agent peut fabriquer des lignes iptables (comme avant) : il fausse les
  comptes, borné par le quota de lignes par minute. Une ligne de comptage
  (`N=`) n'est crue que d'un collecteur ; venue d'un agent, elle compte 1 et
  reste dans les logs.
- Un collecteur compromis peut annoncer jusqu'à 1 000 000 par ligne : seuls
  les chiffres de la page sont faussés (mémoire et disque bornés).
- Balayage massif (adresses et ports tous différents) : clés bornées
  partout, écriture par heure bornée (≈ 2 500 lignes au plus).
- Contenu affiché : noms d'interface et de règle bornés et nettoyés
  (caractères de contrôle retirés), tout échappé par html/template ;
  le direct passe par `textContent`.
- Filtres de la page : expressions strictes (pays, port, nom de pare-feu),
  requêtes SQL paramétrées.
- Aucun port ouvert en plus, aucune commande, aucune adresse envoyée dehors
  (GéoIP locale).

**Retour du 26/11 (0.6.27 installée)** : la page n'avait aucun lien depuis
la liste des Tableaux (raccourci perdu avec la liste en cartes, § 133), et
« fw n'apparaît pas ». Ajouts :
- carte « Flux bloqués » en tête de Tableaux (bloqués sur 24 h, pays, port
  le plus visé ; calcul gardé 1 min) et entrée dans la recherche (Ctrl+K) ;
- encadré « Sources OPNsense » sur la page : pour chaque collecteur, écoute
  fermée, collecteur à mettre à jour, aucune ligne filterlog reçue
  (catégorie « Firewall » à ajouter dans OPNsense), lignes reçues mais aucun
  blocage entrant (journalisation des règles WAN), ou nombre de blocages
  comptés sur 1 h.

## 136. Pare-feu de chaque machine réglé depuis l'interface ; flux sortants (27/11, maquette validée) **[Fait, à valider]**

Demande du 27/11 : « pouvoir configurer depuis l'interface comment sont
récupérés les logs du pare-feu sur chaque machine », puis « rajoute le
sortant ». Choix : réglage machine par machine ; lignes brutes non gardées
par défaut ; détection du pare-feu par l'assistant root.

**Réglage par machine** (page machine › Réglages › bloc « Pare-feu »)
- Lecture : automatique (toute ligne du noyau `IN=… OUT=… SRC=…`), seulement
  certains préfixes (10 au plus, 40 caractères), ou ne pas lire (la machine
  sort de la carte, ses lignes restent des logs ordinaires).
- Sens : entrants (cochés par défaut), sortants.
- Garder aussi les lignes du pare-feu dans Logs (décoché par défaut : comptées
  seulement). Équipement OPNsense : « compter » et « garder les lignes
  filterlog » (réglage de son collecteur).
- Gardé en base (clé `parefeu`, audit), appliqué tout de suite à la
  réception ; action sensible (code 2FA ou mode administration) : couper la
  lecture masquerait des attaques. mirador ne modifie jamais le pare-feu : les
  règles proposées sont du texte à copier.

**Ce que le bloc affiche**
- Pare-feu détecté par l'assistant root (iptables, nftables, ufw, firewalld),
  politique d'INPUT, règles de journalisation (préfixes, sans limite de débit).
- Reçu par mirador : bloqués sur 24 h (deux sens), dernier, adresses, pays.
- Conseil : aucune règle de journalisation (et rien reçu) → règle à ajouter ;
  règles sans limite → la même avec limite (10/s, rafale 20), pour l'outil
  détecté d'abord (ufw : `ufw logging low` ; firewalld :
  `--set-log-denied=unicast` ; nftables ; iptables), les autres repliés.

**Assistant root** : `iptables -S` (toutes les chaînes, au lieu de `-S INPUT`)
et `nft list ruleset`, toujours en lecture seule, chemins figés. Nouvelles
séries : `node_firewall_log_rules{tool}`, `node_firewall_log_rules_unlimited{tool}`,
`node_firewall_log_prefix{prefix}` (10 au plus), `node_firewall_manager{name}`.
Série absente : assistant trop ancien (« à mettre à jour »).

**Sortants**
- Ligne du noyau : IN vide et OUT rempli (paquet émis par la machine) →
  sortant si la destination est publique ; IN et OUT remplis (paquet qui
  traverse) → entrant si la source est publique, sinon sortant si la
  destination l'est. filterlog : sens `out` → sortant ; sens `in` venu du LAN
  vers une adresse publique → sortant.
- Deuxième magasin et deuxième base (`flux-sortants.db`, mêmes durées) ;
  adresses locales qui essaient de sortir (genre `s`, 7 jours).
- Page Flux bloqués : choix Entrants / Sortants ; en sortant, carte « vers
  où » (trait de vos pare-feu vers le pays), Mon réseau « vers quel pays →
  qui bloque → quel port », destinations les plus visées, adresses locales.

**Tableau « Sources »** (bas de la page Flux bloqués) : une ligne par
machine (pare-feu relevé ou blocages reçus), journalisation (reçues, limitée,
sans limite, aucune règle, désactivée, inconnue), bloqués 24 h, dernier, lien
vers le réglage. L'encadré « Sources OPNsense » ne reste que pour un réglage
à faire.

**Coût mesuré** : ligne iptables 7,9 µs (réglage lu en mémoire, sans
verrou d'écriture) ; ligne ordinaire 40 ns ; filterlog 0,5 µs (sortants
compris). Mémoire : deuxième magasin, mêmes bornes (pire cas ≈ 6 Mio).
Disque : `flux-sortants.db`, en général bien plus petit que les entrants.
Lignes du pare-feu plus gardées par défaut : moins de logs rangés.

**Menaces**
- Couper la lecture d'une machine masque ses blocages : action sensible,
  notée dans l'audit, visible dans le tableau « Sources » (« lecture
  désactivée »).
- Préfixes saisis : bornés, comparés comme du texte (jamais une expression
  régulière), affichés échappés.
- Préfixes lus par l'assistant root : caractères de contrôle, guillemets et
  barres obliques inverses retirés, 40 caractères, 10 au plus (côté agent
  aussi).
- Rien n'est exécuté sur les machines ; l'assistant root lance les deux
  mêmes programmes qu'avant (arguments figés).

## 137. Vue carte des flux bloqués : nouveau dessin (27/11, maquettes validées) **[Fait, à valider]**

Demande du 27/11 : « améliore le design de la vue carte ». Deux maquettes
(A « nuit », B « clair ») ; choix : **A en thème sombre, B en thème clair**.
- Projection Equal Earth (pays aux bonnes proportions, bords arrondis, océan
  et quadrillage) : contours embarqués reprojetés une fois au démarrage
  (aucun fichier en plus, aucune ressource externe).
- Carte en pleine largeur ; bulles chiffrées sur les 5 pays les plus actifs ;
  classement « Top pays » et légende posés sur la carte (sur l'océan).
- Sous la carte, sur une ligne : frise (par minute ou par heure) et fil « En
  direct » compact (6 lignes : heure, drapeau, adresse, pare-feu, port).
- Couleurs en variables, redéfinies pour le thème sombre (fond nuit, traits
  lumineux) ; téléphone : classement et légende sous la carte.
- Coût : calcul de la projection au démarrage (≈ 30 000 points, quelques ms),
  page un peu plus légère (fil de 6 lignes au lieu de 12).
- Menaces : aucune nouvelle (même contenu, toujours échappé).


## 138. Vue « Mon réseau » des flux bloqués : nouveau dessin (27/11, maquette validée) **[Fait, à valider]**

Demande du 27/11 : « améliore aussi le mode réseau ». Maquette validée
(« Je valides ») : même cadre que la carte, couleurs du thème (nuit en
sombre, clair en clair).
- Trois colonnes (pays → pare-feu → ports) avec titres et nombres ; chaque
  bloc affiche son total et sa part (%). Pays colorés selon le volume
  (5 teintes), chaque pare-feu a sa couleur, ports en gris.
- Liens en dégradé (couleur du départ vers celle de l'arrivée) ; au survol
  d'un bloc ou d'un lien, ses chemins ressortent et les autres s'atténuent.
  Clic : filtre la page (inchangé).
- Pare-feu dans une pastille avec son outil (OPNsense, ufw, nftables…).
- Dessous : « Chemins les plus fréquents » (pays → pare-feu → port, 6 lignes
  avec barre) et l'encadré « même adresse sur plusieurs pare-feu ».
- Magasin : nouveau genre `c` (chemin pays + pare-feu + port) par minute et
  par heure, 100 chemins gardés par heure, 30 jours.
- Téléphone : schéma qui glisse de côté, chemins en liste sans barre.
- Coût : disque ≈ 100 lignes par heure (≈ 3 Mo sur 30 j) ; calcul de la
  page 30 j : 125 → 250 ms (base pleine), gardé 1 min en cache ; 24 h :
  négligeable. Mémoire : une carte de 100 chemins par heure au plus.
- Menaces : aucune nouvelle (noms et ports toujours échappés, pas de style
  en ligne : CSP inchangée).


## 139. Flux bloqués : bloc « Classements » et tous les pare-feu dans « Mon réseau » (27/11, maquette C validée) **[Fait, à valider]**

Retours du 27/11 après 0.6.29 : « on ne voit pas les 2 autres machines »
(schéma « Mon réseau ») et « améliore ceci » (les quatre classements).
Maquettes A (4 cartes) et B (un bloc en 4 colonnes) ; choix : **C, mélange
des deux** (« je valide c »).
- « Mon réseau » : jusqu'à 8 pare-feu affichés (couleurs pf0 à pf7) avant
  « N autres » ; même échelle pour les trois colonnes et les liens (les
  liens dépassaient d'un bloc quand une colonne avait plus de blocs).
- Un bloc « Classements » (période et total en tête), 4 colonnes : Pays,
  Ports visés, Bloqué par, Adresses insistantes ; 2 × 2 sur ordinateur,
  4 côte à côte au-delà de 1700 px, une colonne sur téléphone.
- Chaque ligne : rang (n° 1 en orange), barre en fond, nombre et part du
  total ; ports avec TCP / UDP / ICMP et le service ; pare-feu avec la
  couleur du schéma et l'outil ; adresses avec drapeau et « N pare-feu ».
- « + N autres … » (et leurs blocages) : déplie jusqu'à 20 lignes de plus,
  sans JavaScript (details).
- En bas (vue Monde) : l'adresse bloquée par plusieurs pare-feu ; en vue
  « Mon réseau » elle reste à côté des chemins.
- Noms des petits pays absents de la carte (Singapour, Hong Kong…).
- Coût : rien de plus à calculer (mêmes listes du bilan, 26 lignes par
  colonne au plus) ; page un peu plus longue en HTML (≈ 80 lignes cachées).
- Menaces : aucune nouvelle (noms et adresses échappés, pas de style en
  ligne : CSP inchangée).
- **Retour du 27/11 (après 0.6.30)** : le bloc et le tableau Sources étaient
  les mêmes dans les deux onglets. Désormais chaque vue a ses colonnes :
  Monde → « Adresses insistantes » et « Ports visés » ; Mon réseau →
  « Bloqué par » et « Pays », suivis du tableau Sources (et de l'encadré
  OPNsense). Monde garde une ligne « Réglage à faire » si une source est à
  régler, avec un lien vers Mon réseau › Sources. Coût : rien (mêmes
  calculs, deux colonnes rendues au lieu de quatre).

## 140. Flux bloqués : choisir une machine, grand parc par site ou groupe (27/11, maquette validée) **[Fait, à valider]**

Questions du 27/11 : « il n'est pas possible de voir plus et de filtrer sur
une machine ? », puis « s'il y a 500 machines c'est compliqué non ? ».
Choix B (maquette « grand parc » validée : « oui »).
- Barre au-dessus de « Mon réseau » : une pastille par pare-feu (couleur,
  outil, blocages) et « Tous » ; clic : page filtrée sur la machine.
  Couleurs d'après le rang sur la période, identiques filtré ou non.
- Plus de 8 pare-feu : « Les N dans le schéma » (?tous=1, jusqu'à 40) ;
  le bloc « N autres » y mène aussi. Une machine choisie : 8 pays et
  10 ports au lieu de 4 et 5.
- Grand parc (plus de 8) : recherche d'une machine (liste complétée au fil
  de la frappe, sans JavaScript), « Regrouper : Site | Groupe | Machine »,
  chemin parcouru (Tous › Paris › par-042).
- Plus de 20 pare-feu : regroupement par site d'office. Colonne du milieu
  = sites (« Paris · 182 machines ») ; clic : les machines du site (8 plus
  actives + « N autres ») ; clic : la machine. Machines hors inventaire :
  « Sans site » / « Sans groupe ». Site et groupe : ceux de l'inventaire.
- Vue d'un site : calculée sur le bilan de la période (liens pays ×
  pare-feu et pare-feu × port) ; adresses non suivies par site.
- Stockage : chaque pare-feu garde au moins ses 8 ports et 3 chemins
  principaux par heure, en plus des plus gros (avant : seuls les 150 plus
  gros couples pare-feu × port, les petites machines n'avaient que
  « Autres ports »).
- Coût mesuré (1 h écrite, `MESURE_PARC`) : 6 pare-feu, rien ne change
  (72 lignes « ports » et 72 « chemins », sous les anciennes limites) ;
  30 pare-feu : 270 et 105 lignes, 64 Ko ; 500 pare-feu : 2 500 et 1 131
  lignes, 208 Ko par heure, soit environ + 60 Mo sur 30 jours. Page
  filtrée : un 2e bilan (sans filtre) pour la liste des machines, gardé
  1 min en cache ; inventaire lu une fois par page.
- Limite connue : en mémoire, 2 000 clés par heure et 200 par minute ;
  au-delà (plusieurs centaines de pare-feu très actifs), le surplus passe
  dans « Autres » (totaux justes, détail réduit).
- Menaces : paramètres par, site, groupe lus comme texte, comparés aux
  noms de l'inventaire, toujours échappés ; rien de nouveau exposé.

## 141. Grand parc : jusqu'à 1 500 machines (27/11) **[Fait, à valider]**

Demande du 27/11 : « trouve d'autres améliorations pour un grand parc »,
puis « fais tout » ; cible : homelab de 40 machines, mirador déployable sur
~1 500. Inventaire (interface et serveur), chaque point vérifié dans le code
ou par un essai avant correction.
- **Taille du parc, automatique** (retour du 27/11 : « gérable dans
  l'interface, rien à régler pour un petit parc ») : machines approuvées
  + 20 %, ou taille prévue dans Réglages › Conservation des données ;
  appliquée à chaud toutes les 5 min (et dès l'enregistrement) : plafond
  de séries (40 000, puis 1 200 par machine), GOMEMLIMIT (200 Mio, puis
  80 Mio + 3,5 Mio par machine ; gardé s'il est donné au conteneur),
  places, requêtes par adresse, tampons de logs. Une trentaine de machines :
  plafonds de toujours. La page dit la mémoire du conteneur et le disque
  conseillés, et prévient si la limite du conteneur (cgroup) est trop juste.
- **Places séparées** pour les requêtes d'agents : décodage (métriques,
  logs), petites (config, battement, maj, direct, événement), binaires
  (les agents refusés réessaient : mise à jour du parc en vagues).
- **Un clic = une machine réveillée** (Actualiser, Vérifier, essai de
  sonde) ; avant, tout le parc relisait sa configuration.
- **Compteur « à valider »** du menu : valeur rendue tout de suite,
  recalcul en tâche de fond (avant : toutes les pages attendaient) ;
  durée 1 min + 1 par 250 machines, comme l'application auto des modèles.
- **Conteneurs** : images changées en une requête (avant : une par machine).
- **Tableaux** : au-delà de 60 barres / 50 courbes, les plus critiques
  (sens d'après les seuils) au lieu des premières par nom.
- **Prévision « plein dans »** : parc découpé en paquets de 1 500 disques
  (une requête rend au plus 2 000 séries) ; échec gardé en cache.
- **Logs** : tampons par machine (~48 par bloc) au-delà de 64 machines ;
  mesure 1 500 machines : 2 blocs lus au lieu de 60 pour une machine.
- **Tempête d'alertes** : sourdine calculée en une passe (2 000 alertes :
  0,04 s, résultat identique).
- **Vérifiés, non changés** : règle « machine muette » (1 500 machines ×
  24 h : 0,22 s, aucune erreur) et prévision brute sur 7 j (la limite de
  500 000 points ne joue pas : séries lues une à une).
- **Interface (maquettes validées le 27/11)** :
  - Machines : recherche, filtres site et groupe, sites repliés au-delà de
    50 machines, actions de masse (approuver tout, actualiser, étiquettes,
    version cible avec 2FA).
  - Vue d'ensemble : coup d'œil par site (8 au plus), blocs masqués non
    calculés.
  - Mises à jour par vagues : 30 min de santé par vague, un échec met en
    pause ; filtre par site, « réessayer les échecs ».
  - Alertes regroupées par site au-delà de 20 machines ; acquitter (4 h) ou
    faire taire (1 h) tout un groupe.
  - Listes : machine à taper (Logs, Événements) ; Conteneurs construit une
    seule vue ; Éléments : recherche + pages de 200 ; Sondes : recherche
    (nom, adresse, machine) + « En problème », courbe non calculée pour
    une ligne masquée ; Tâches : recherche (tâche ou machine).
  - Coût : pages plus légères (une vue au lieu de deux, 200 lignes au plus
    pour Éléments) ; rien de plus pour 40 machines.
- Coût : rien de plus pour 40 machines ; au-delà, mémoire et disque
  proportionnels (tableau de la doc), CPU ~×(machines/27) (à mesurer).
- Menaces : taille prévue réservée à l'administrateur, bornée (0 à 5 000),
  auditée ;
  plus de places = plus de mémoire au pire (16 Mo par requête décodée,
  dans le budget calculé) ; limites par adresse relevées avec le parc (les
  échecs d'authentification gardent leur propre limite).
## 142. Sept améliorations du 27/11 (maquettes validées le 27/11) **[Fait, à valider]**

Choix de l'utilisateur : SSH en alerte (avertissement), nouveau port en
événement + règle désactivée, liste de blocage appliquée sur les VPS par une
minuterie installée par lui (mirador ne modifie toujours aucun pare-feu,
§ 136), résumé désactivable, alerte « Que faire » discrète.

- **« Que faire ? » par règle** : champ `procedure` (2 000 caractères,
  texte brut échappé) ; page de l'alerte : une ligne grise repliée ;
  message : une seule ligne « 📝 Procédure : voir l'alerte ». Coût : nul.
- **Résumé de la semaine** : lundi 8 h par défaut, jour et heure réglables,
  désactivable (Réglages › Notifications, clé de réglage à part) ;
  alertes, disponibilité sous 100 %, disques bientôt pleins, tâches et
  sauvegardes en échec, mises à jour de sécurité et redémarrages, flux
  bloqués ; une ligne seulement s'il y a quelque chose à dire ; envoyé
  comme « info » sans son, noté avant l'envoi (jamais répété).
  « Envoyer maintenant » pour essayer. Coût : quelques requêtes par semaine.
- **Ports** : `mirador_port_ecoute` (déjà envoyé) comparé chaque minute par
  le suivi des changements : « Port ouvert : tcp/8080 (http) » / « Port
  fermé » ; rien pour une machine nouvelle ni une machine muette ; règle
  `NouveauPortEnEcoute` (info) **désactivée par défaut**. Le nom du
  programme n'est pas connu (il faudrait root) : le message dit d'utiliser
  `ss -ltnp`. Coût : une requête par minute.
- **SSH depuis une adresse nouvelle** : l'agent lit déjà le journal ; une
  ligne « Accepted … for U from A » devient un événement (une fois par
  adresse et utilisateur toutes les 10 min). Le serveur ignore LAN, boucle,
  lien local, CGNAT ; garde les adresses publiques par machine 90 jours ;
  adresse nouvelle → événement, série `mirador_ssh_adresse_nouvelle` 24 h,
  règle `SshAdresseNouvelle` (avertissement). « C'est moi » sur l'alerte :
  adresse connue partout (prise dans l'alerte, jamais dans le formulaire,
  auditée). Nécessite l'agent 0.6.32 et le journal activé.
- **Noms de domaine** : domaines principaux tirés des sondes (liste
  publique des suffixes, `golang.org/x/net/publicsuffix`, BSD) ; une ligne
  et une alerte par domaine ; RDAP par l'annuaire IANA (gardé 7 j), une
  lecture par jour, https seulement, 1 Mio au plus, la dernière date reste
  si le registre ne répond pas ; règles `DomaineExpireBientot` (30 j) et
  `DomaineExpireTresBientot` (7 j, critique). Réglages › Certificats.
  Coût : quelques requêtes HTTPS par jour.
- **Prévision étendue** : inodes (même calcul que la place libre) et volumes
  RAID du NAS (`raidFreeSize`, SNMP) ; ZFS déjà couvert par les systèmes
  de fichiers montés. Coût : 2 à 4 requêtes de plus toutes les 10 min.
- **Liste de blocage** : désactivée par défaut, code 2FA pour l'activer et
  pour créer l'adresse de lecture (jeton 144 bits, gardé haché, montré une
  fois). Adresses bloquées par N pare-feu (2) ou N fois (500) sur la période
  (7 j au plus : adresses gardées 7 jours). Jamais bloquées : LAN, adresses
  des machines, adresses autorisées de l'interface, adresses SSH connues,
  liste de l'utilisateur. 2 000 adresses au plus, gardée 10 min. Lue sans
  session (comme `/ping/`), 60 lectures par minute et par adresse.
  OPNsense : alias « URL Table (IPs) ». VPS : `mirador-blocage.sh` (lu et
  lancé par l'utilisateur) : sa propre table nftables `inet
  mirador_blocage`, minuterie 15 min, liste refusée si une ligne n'est pas
  une adresse, rien ne change si la liste est injoignable ; `--retirer`.
  Vérifié avec `nft -c` (liste pleine et vide).
- Menaces :
  - jeton de la liste volé : l'attaquant lit la liste des adresses bloquées
    (rien d'autre) ; « Nouvelle adresse » le change ;
  - serveur mirador compromis : il peut faire bloquer des adresses par les
    VPS. Limites : jamais les adresses autorisées, SSH connues, LAN, ni
    celles des machines, 2 000 au plus, table à part qui ne touche pas aux
    règles de l'utilisateur ; `--retirer` défait tout ;
  - événement SSH forgé par un agent : il ne peut ouvrir qu'une alerte sur
    sa propre machine (jeton de l'agent) ;
  - RDAP : réponse d'un registre lue comme donnée (date seulement), bornée.
- **Adresses SSH connues** (retour du 27/11, après 0.6.32) : liste dans
  Réglages › Sécurité, une adresse ou une plage (au moins /8 en IPv4, /16
  en IPv6), pour toutes les machines ou une seule, note, retrait (audités ;
  ajout avec code 2FA, retrait sans). Sur l'alerte : « C'est moi : toutes
  les machines » ou « Seulement sur <machine> ». Les adresses « C'est moi »
  de la 0.6.32 sont reprises (toutes les machines). 500 lignes au plus ;
  jamais dans la liste de blocage. L'alerte reste désactivable (Règles ›
  SshAdresseNouvelle) ; les connexions restent alors dans Événements.
- Retour à une version d'avant : les règles qui ont un « Que faire »
  deviennent illisibles pour l'ancien serveur (champ inconnu) : retirer le
  texte avant de revenir en arrière.
- **CI et documentation seule** (27/11) : le filtre « paths » ne lançait
  rien pour un push de documentation, et les 2 vérifications exigées par
  la protection de main restaient en attente (PR #109 bloquée). La CI
  démarre maintenant toujours ; une tâche « changements » regarde les
  fichiers (depuis le push précédent, ou depuis main pour une nouvelle
  branche) et les autres tâches sont sautées si seuls *.md, docs/ ou
  reference/ changent (THIRD-PARTY.md compte comme du code). Une tâche
  sautée compte comme réussie. Coût : ~1 min facturée par push de
  documentation (avant : 0, mais PR impossible à fusionner).

## 143. Revue du 27/11 : performance, bugs, interface **[Fait, à valider]**

Demande de l'utilisateur : améliorer les performances du serveur, des agents
et du collecteur ; chercher les bugs et les problèmes d'interface. Détail
des mesures : PROGRES.md, « Revue du 27/11 ».

**Performance (choix et coût)**
- **Liste des machines lue une fois par page** (`machines_memo.go`) : une
  page la lisait 2 à 4 fois. Gardée dans le contexte de la requête (GET
  seulement ; une action relit toujours la base). Coût : aucune mémoire
  en plus (même liste), rien de gardé entre deux requêtes.
- **Deux index SQLite** (migration 0041) : `tokens(machine_id, revoque_le)`
  et `jetons_enrolement(machine_id)`. Sans eux, la liste des machines
  relisait les deux tables pour chaque machine. Coût : ~30 octets par
  token ou jeton sur disque, rien en mémoire.
- **Règles couvertes par un modèle** : calculées seulement s'il y a des
  règles importées à comparer ; une seule photo des modèles.
- **Masquage des logs** (agent et collecteur) : l'expression « cartes »
  n'est essayée que sur une vraie suite de 13 chiffres ; mots-clés exacts ;
  minuscules dans un tampon réutilisé. Mêmes résultats (test différentiel
  sur 300 000 lignes). Le masqueur n'est utilisé que par un fil à la fois.
- **Tampons réutilisés** : trames syslog, découpage filterlog, relevé des
  processus, surveillance OOM, logs Docker et journal. Aucun tampon
  au-delà de 64 Kio n'est gardé.

**Bugs corrigés (les plus graves)** : serveur arrêté si un canal de
notification est retiré pendant un envoi ; sauvegarde SFTP bloquée pour
toujours (et l'arrêt du serveur avec) ; collecteur qui redémarrait sans fin
quand la liste des émetteurs syslog devenait vide ; retour arrière de la mise
à jour du serveur impossible après 25 min ; purge des silences et
maintenances jamais faite (millisecondes comparées à des secondes) ;
dépendances perdues au renommage d'une machine ; machine approuvée après
l'expiration du jeton jamais servie ; logs en direct qui sautaient des lignes.

**Interface** : export des logs et de l'audit qui perdait les filtres ;
lien `/machines/mirador-server` en 404 (renvoie vers la Santé) ; carte
« Agents » de la Santé vide ; fiche d'un équipement muet qui passait en vue
Linux ; couleurs fausses en thème forcé ; pied du menu caché à 768 px ;
filtres Site/Groupe incomplets ; écran mural (« 9 / 11 en ligne »).

**Filtre « bruit » des logs** : voie rapide sans changer le comportement.
Si le motif n'est qu'une liste de textes fixes où chaque lettre accepte ses
deux casses (motif par défaut), et si la ligne est en ASCII, une recherche de
texte sur la ligne en minuscules suffit ; sinon l'expression complète. Écarté :
retirer `(?i)` (2 fois plus rapide seulement, et le réglage aurait changé de
sens). Coût : un tampon de la taille d'une ligne (64 Kio au plus gardé).

**Ligne de journal trop longue** : début (256 Kio) et fin (8 Kio) gardés,
message recollé avec « … » ; si le JSON obtenu n'est pas valide, la ligne
reste illisible comme avant. Coût : 8 Kio de plus pendant la lecture d'une
telle ligne seulement.

**Modèle de menaces**
- Session admin volée, mode administration fermé : « C'est moi » sur
  l'alerte SSH exige maintenant le code 2FA, comme Réglages › Sécurité.
- Redirection vers un autre site par `/\autre.site` : refusée
  (`retourLocal` partout).
- Hôte SFTP qui accepte la connexion puis se tait : poignée de main bornée
  (20 s), contexte écouté, sauvegarde bornée à 2 h.
- Liens d'export en `template.URL` : sûrs car construits par
  `url.Values.Encode` (tout est encodé), jamais à partir de texte brut.
- Enrôlement : un jeton expiré reste refusé pour une première demande et
  après la remise du token ; seule une demande déjà en attente reste suivie.

## 144. Revue de sécurité du 28/11 **[Fait, validé le 04/12]**

Demande de l'utilisateur : « revue complète de sécurité », puis « fais tout
dans la même PR ». Cinq analyses en lecture seule (connexion et droits ;
XSS, SSRF, injection ; réception des données ; agent, assistant root,
signatures ; collecteur, chiffrement, déploiement, CI), plus `go vet`,
`gosec` et `govulncheck` (rien). 1 faille haute, 6 moyennes, 19 basses,
8 remarques ; aucune ne donne accès sans être déjà dans la place. Mesures :
PROGRES.md, « Revue de sécurité du 28/11 ».

**Haute**
- **H1. Noms de métriques réservés au serveur** (`ingestion/reserves.go`) :
  un token volé envoyait deux `mirador_modele_parametre` et mettait en
  erreur toutes les règles à seuil, pour tout le parc (PromQL refuse un
  doublon côté « un » de `group_left`), sans alerte. Parades : 14 préfixes
  et 13 noms refusés aux agents et collecteurs (un test les compare à tout
  ce que l'agent et le collecteur émettent) ; seuils des modèles en
  `max by (instance)`, `topk by (instance, id) (1, mirador_pve_invite_info)`,
  `max by (instance) (node_load5)` (même résultat sans doublon ; règles en
  base corrigées au démarrage) ; nouvelle règle `ReglesEnErreur`
  (`max(mirador_regles_en_erreur) > 0`, 10 min). Coût : 46 ns par série
  reçue, 0 allocation.

**Moyennes**
- **M1. Relais Docker** : HAProxy à liste blanche (GET `/_ping`,
  `/containers/json`, `/containers/<id>/json|stats|logs`), configuration
  écrite par le script et montée en lecture seule ; image épinglée par
  sha256 ; chaîne iptables `MIRADOR-RELAIS` (unité oneshot
  `mirador-agent-relais`) : seuls root et `mirador-agent` joignent le relais.
  Reste : un rechargement complet du pare-feu efface ces règles
  (`systemctl restart mirador-agent-relais`) ; les variables d'environnement
  restent visibles par root et l'agent. Coût : même HAProxy, moins de
  journaux, 6 règles.
- **M2. Installation signée** : le serveur envoie le manifeste Ed25519 avec
  le binaire (`X-Mirador-Manifeste`, `X-Mirador-Signe`). Si une clé est
  connue (`--cle-publique` ou `cles-publiques.txt` déjà posé), le script
  (agent et collecteur) vérifie signature (openssl ≥ 3), produit,
  architecture, SHA-256, taille, puis la version, et lance `-version` sous
  le compte du service, jamais en root. Refus : binaire embarqué non signé,
  version plus ancienne (`--accepter-version-ancienne`), openssl trop vieux
  (`--sans-verification-signature`, déconseillé). Reste : première
  installation sans `--cle-publique` non vérifiée.
- **M3. mirador-maj-serveur signé** : nouveau produit de release (format
  inchangé, pas de retour arrière) ; `installer-maj-serveur.sh` vérifie la
  signature avant d'installer, écrit lui-même les unités systemd (plus de
  téléchargement par tag). Releases ≤ 0.6.34 : `--sans-signature`.
- **M4. Rien de lu ne repart vers le serveur** : sondes sans recopie de la
  valeur reçue ; `contient` des checks une fois par heure au plus et
  refusable (`MIRADOR_CHECKS_CONTIENT=non`) ; lien local toujours refusé
  (checks, sondes) ; boucle locale refusée aux sondes du collecteur ;
  `MIRADOR_SONDES=non` sur le collecteur ; SNMP, UniFi et certificats
  vérifiés « adresse privée » à la connexion, même pour un nom DNS.
- **M5. Mentions injectées par les logs** : Discord `allowed_mentions`
  vide, Slack / Mattermost échappés (`& < >`, `@` coupé), Matrix
  `m.mentions` vide, extraits dans un bloc de code.
- **M6. Adresses SSH nouvelles** : 20 par machine, choix équitable
  (`ROW_NUMBER` par machine), 200 pour le parc.

**Basses (corrigées)**
- Session « appareil de confiance » plus purgée toutes les 5 s après 12 h
  (compteur des 5 codes faux, mode administration, ajout de passkey).
- Flux en direct revérifiés toutes les 10 s : coupés si la session est
  fermée ou le compte changé (« session fermée : recharger la page »).
- Code 2FA : tâches planifiées, page de statut ; toujours ressaisi pour
  « Fermer toutes les autres » et l'ajout d'une adresse SSH connue.
- « Effacer la 2FA » d'un compte : nouveau mot de passe obligatoire ;
  changement de mot de passe par un admin : passkeys et codes de secours
  effacés (case cochée d'office).
- Interface : avec `MIRADOR_PROXY` et sans TLS local, 403 pour toute
  connexion qui ne vient ni du proxy ni de la boucle locale (journal : une
  ligne par 10 s au plus). **Un `MIRADOR_PROXY` faux ferme l'interface.**
- Telegram : coupe jamais dans une balise, extraits ≤ 1 200 octets après
  échappement, renvoi en texte brut sur « can't parse entities ».
- Liste commune d'adresses interdites (`internal/adresses`) : notifications,
  push, sondes du serveur, RDAP (CGNAT, 0.0.0.0/8, 198.18.0.0/15,
  240.0.0.0/4, IPv6 qui contiennent une IPv4…), contrôlée à la connexion.
- `mirador-server` interdit comme nom de machine ; token relu après
  l'attente de la configuration ; cache des tokens à « génération » ;
  1 réveil du moteur d'alertes par minute et par machine ; points de plus
  de 24 h écartés (masquaient AgentMuet).
- Masquage : plancher local (mots de passe, tokens, clés d'API,
  Authorization / Cookie) que le serveur ne peut pas retirer
  (`MIRADOR_MASQUAGE_PLANCHER=non` pour le couper) ; nouvelles formes
  (JSON échappé, `--password x`, `-pX` de mysql, `scheme://u:p@h`,
  cookies, valeur entre guillemets). Plus rapide sur les lignes courantes.
- mirador-maj-serveur : présence effacée avant le démarrage, date future
  refusée, copie de la base limitée aux fichiers ordinaires
  (`O_EXCL|O_NOFOLLOW`).
- Assistant root : sortie bornée à 4 Mio pendant la lecture ; parcours des
  jokers de certificats borné (10 000 entrées, 30 s).
- Syslog : débit filterlog par adresse IP avant le comptage.
- Collecteur : `SocketBindDeny=udp:1-65535 tcp:1-1023` (pas `any` : le SNMP
  fait un bind sur le port 0) ; unités de retour arrière durcies.
- CI : release seulement depuis un commit de `main` ; actions épinglées par
  SHA ; sur une branche, « documentation seule » jugé par rapport à `main`
  et non au push précédent (un push de doc sautait les tests du code poussé
  juste avant, vu sur la PR #111) ; images Go et Olvid par sha256 ; Olvid `cap_drop: ALL` et refus
  d'une clé admin vide ; `cle-mirador*.json` dans `.gitignore`.
- Remarques : demande de rôle retirée avec le compte ; « serveur occupé »
  pas compté comme essai faux ; abonnement push repris seulement avec les
  mêmes clés ; erreur S3 réduite à une ligne courte.

**Pas fait (choix)**
- Réseau Docker dédié nginx ↔ mirador : risqué pour l'installation en
  place ; marche à suivre dans la PR. Le refus côté serveur couvre le cas.
- `read_only` du conteneur Olvid : pas vérifiable sans lancer l'image.
- TLS mutuel du syslog : demande une autorité pour les équipements ;
  proposé (`syslog_ca_clients`, vide par défaut).
- Repli de vérification par l'assistant root quand openssl < 3 (Debian 11,
  Ubuntu 20.04) : proposé (`-verifier-manifeste`).
- Règles vmalert importées ou écrites à la main : non réécrites ;
  `ReglesEnErreur` rend une panne visible.

**Modèle de menaces (ce qui reste)**
- Première installation sans clé connue : confiance au premier usage.
- GitHub compromis (clé de signature dans ses secrets) : root sur le parc
  si la mise à jour de l'assistant root est permise. Parades à régler par
  l'utilisateur : tags `v*` protégés, relecteur obligatoire sur
  l'environnement « signature » ; `MIRADOR_MAJ_RACINE=non` en local.
- Émetteur syslog identifié par son adresse IP seulement.

## 145. Revue du 29/11 : données perdues en silence, robustesse, heures calmes **[Fait, validé le 04/12]**

Demande de l'utilisateur : « trouve des améliorations », puis « fais tous »
(A, B et C) et « sans son » pour les heures calmes. Deux analyses en lecture
seule (stockage du serveur ; agent et collecteur) ; chaque constat a été
relu dans le code avant d'être retenu. Mesures : PROGRES.md, « Revue du
29/11 ».

**A. Données perdues en silence**
- **S1. Disque plein : logs perdus** (`journaux.go`). Le tampon d'une
  partition était vidé avant l'écriture : un échec perdait jusqu'à ~256 Kio
  de logs déjà acquittés (204). Maintenant vidé après une écriture réussie ;
  après un échec, `Ecrire` renvoie une erreur (503 aux agents, qui gardent
  leurs lots) jusqu'au prochain vidage réussi (essai toutes les 5 s) ;
  tampon borné à 4 blocs par partition, le reste compté
  (`mirador_logs_lignes_perdues_total`) ; une ligne de journal par minute.
  Coût : nul en marche normale ; ≤ 1 Mio par partition pendant une panne.
- **S2. Écriture partielle** : le segment est ramené à sa taille connue
  (`Truncate`) ; sinon il est abandonné et la suite va dans
  `AAAAMMJJHH-2.seg` (lecture, purge, sauvegarde, redémarrage le gèrent).
  Avant : index décalé, puis bons blocs effacés au redémarrage.
- **S3. Le serveur voit qu'il n'écrit plus** (`stockage/sante.go`) : heure
  de la dernière réussite et du premier échec par moteur (atomiques).
  Échecs sans interruption depuis 3 min → `/sante` en 503 avec la raison et
  **heartbeat suspendu** (le service externe prévient). Pas d'échec = pas de
  panne (un serveur qui ne reçoit rien n'est jamais en panne). Séries :
  `mirador_ecritures_echec_total{base}`, `mirador_ingestion_refus_503_total`,
  `mirador_logs_blocs_abimes_total`. Coût : 2 écritures atomiques par lot.
- **A1. Reprise après une longue coupure** (agent) : heure de mise en file
  gardée par lot (date du fichier sur disque) ; lots de métriques de plus
  de 23 h 50 jetés et comptés (`mirador_agent_queue_expired_total`) au lieu
  d'être envoyés pour rien (le serveur écarte les points de plus de 24 h) ;
  après un échec, le lot le plus récent part d'abord (la machine ne reste
  plus « muette » pendant le rattrapage). Page Coupures : autonomie calculée
  avec le tampon disque (quota envoyé :
  `mirador_agent_tampon_disque_max_octets{flux}`), plus la mémoire seule.
  Coût : 8 o par lot, un `chtimes` par lot écrit sur disque.
- **A2. Lot envoyé deux fois** (point laissé de côté le 27/11) : la file suit
  le lot en cours d'envoi, même déplacé sur disque ; à l'arrêt, l'agent et
  le collecteur attendent la fin des envois (5 s au plus) avant de sauver.
  Effet évité : lignes de logs en double. Coût : nul.
- **A3. Tampon disque du collecteur** : activé (`/var/lib/mirador-collector/
  tampon`, 20 Mio, 70 % métriques, 30 % syslog) ; le défaut pointait vers le
  dossier de l'agent, où le service ne peut pas écrire. File syslog : séries
  `mirador_logs_queue_*` et `mirador_logs_send_total` (comme l'agent).
  Coût : aucune écriture tant que le réseau marche.

**B. Robustesse**
- **S4. Arrêt propre** : contexte des requêtes HTTP annulé au début de
  l'arrêt (flux en direct coupés aussitôt), 3 s au plus pour le web,
  `stop_grace_period: 30s` dans le compose. Avant : SIGKILL de Docker avant
  la fermeture du moteur de logs (dernier bloc perdu).
- **S5. Copies « avant migration »** : les 3 plus récentes gardées.
- **S6. Sauvegarde locale** : place vérifiée avant (dernière archive × 1,2 +
  10 % du disque), rétention appliquée avant l'archive (jamais la dernière).
- **S7. Segment illisible au démarrage** : renommé `.seg.abime` (ou gardé en
  lecture seule si sa fin ne peut pas être coupée) ; le serveur démarre.
- **A4. Mesures écartées** : comptées par machine
  (`mirador_machine_points_ecartes_total{instance, raison="futur|ancien"}`),
  une ligne de journal par machine toutes les 5 min, règle `PointsEcartes`
  (info). Agent : saut d'horloge (écart heure murale / horloge monotone
  > 2 min) écrit au journal, une ligne par 10 min. Coût : ~64 o par machine
  concernée.
- **A5. Sondes de certificats du collecteur** : 8 en parallèle (pire cas
  ~2 min au lieu de ~17). Coût : 8 connexions TLS au plus pendant un passage.
- **A6. Token révoqué** : serveur, une ligne par IP toutes les 5 min ; un
  token **connu** mais révoqué (ou machine non approuvée) a son propre
  budget d'échecs par IP et ne bloque plus les agents valides derrière le
  même NAT ; les tokens inconnus consomment toujours le budget de l'IP
  (protection contre la force brute inchangée). Agent et collecteur : après
  1 h de refus, une erreur par heure (« ré-enrôler la machine »), envois et
  battement espacés à 5 min, plus d'écriture du tampon disque (usure des
  cartes SD).

**C. Petits plus**
- **S8.** Fichier `progression` des agrégats : `fsync` du fichier et du
  dossier ; valeur gardée en mémoire ; fichier vide au démarrage → reprise
  à la dernière fenêtre agrégée (plus 7 j recalculés). Coût : 2 `fsync` par
  fenêtre de 5 min.
- **A7.** Écriture du tampon disque en échec : comptée, une ligne par heure ;
  à l'arrêt, lots gardés sur disque et lots perdus écrits au journal.
- **SFTP** : taille du fichier distant comparée avant le renommage.
- **Heures calmes** : réglage `heures_calmes` (22:00 – 07:00, activé par
  défaut, choix du 29/11 : « sans son »). Avertissements et infos sans son
  pendant la plage, critiques toujours avec son ; rien n'est retardé.
  Réglages › Notifications › « Quand prévenir ». Coût : nul.
- **Nouvelles mesures de l'agent** (noms de node_exporter, `/proc`, sans
  root) : `node_disk_{reads,writes}_completed_total`,
  `node_disk_{read,write}_time_seconds_total` (latence par opération),
  `node_nf_conntrack_entries[_limit]` (rien si le module n'est pas chargé),
  `node_filefd_{allocated,maximum}` (pas dans un conteneur : chiffres de
  l'hôte, comme § 125). Règles `DisqueLent` (> 200 ms par opération,
  15 min), `ConntrackPresquePlein` (> 80 %), `DescripteursPresqueEpuises`
  (> 80 %), avertissements. Coût : ~20 µs par cycle, 4 séries par disque
  et 4 par machine.

**Écarté** : retirer les SDK AWS / Azure / Google / Kubernetes du binaire du
serveur (~150 paquets compilés). C'est `tsdb` de Prometheus qui importe
`prometheus/config` : rien à gagner sans réécrire la base (mesuré :
−8 Ko).

**Modèle de menaces**
- Agent malveillant qui envoie des points datés hors fenêtre : il ne fait
  que monter son propre compteur (une série par raison, une ligne de
  journal par 5 min).
- Budget séparé des tokens révoqués : il faut présenter un token qui existe
  en base ; un attaquant qui essaie des tokens au hasard reste limité comme
  avant. Table bornée (10 000 IP, nettoyée chaque minute).
- `/sante` en panne : raison courte, sans chemin de fichier.
- Heartbeat suspendu par une panne de stockage : voulu (c'est le seul moyen
  d'être prévenu quand le serveur ne peut plus rien enregistrer).
- Heures calmes : une alerte critique sonne toujours ; un attaquant qui
  change le réglage doit déjà être admin (code 2FA, audité comme le reste).

**Limites connues**
- Un lot de logs réparti sur plusieurs partitions (grand parc) pendant une
  panne de disque : la partie déjà écrite sera en double au renvoi.
- Suivi du token refusé en mémoire : après un redémarrage de l'agent, il
  faut de nouveau 1 h de refus avant d'arrêter le tampon disque.
- Une machine **supprimée** (et non révoquée) redevient « token inconnu » :
  derrière un NAT, son agent compte encore dans le budget de l'IP.
  Révoquer plutôt que supprimer.
- Retour à une version d'avant : retirer `heures_calmes` des réglages des
  notifications (champ inconnu refusé par l'ancien serveur).

**Suite (retour du 29/11 au soir, après installation de la 0.6.36)**
- **DisqueLent : disques entiers seulement.** L'agent mesure le disque et
  ses partitions (vu sur `web` : `sda`, `sda1` à `sda3`) : une partition
  lente faisait sonner la règle deux fois. Filtre
  `device!~"(sd|vd|xvd|hd)[a-z]+[0-9]+|(nvme[0-9]+n[0-9]+|mmcblk[0-9]+)p[0-9]+"`
  sur les quatre séries ; `md0`, `dm-0`, `nvme0n1`, `mmcblk0` restent
  surveillés. La règle déjà posée par la 0.6.36 est corrigée au démarrage
  (`correctionsExpr`), sauf si l'utilisateur l'a modifiée. L'agent n'est
  pas changé (les autres règles et les tableaux lisent aussi les
  partitions). Coût : nul.
- **`GOMEMLIMIT` 200 → 230 Mio** (décision du 30/11). Mesure du VPS en
  0.6.36 (21 h 35) : mémoire propre 177 Mio en moyenne, 212 Mio au plus,
  CPU 5,16 % (objectif < 5 %) ; la mémoire propre dépassait souvent le
  plafond souple de 200 Mio et le ramasse-miettes tournait sans arrêt
  (1,2 % d'un cœur contre 0,8 % le 26/11). Changé : compose d'exemple,
  défaut du binaire, minimum de `DimensionsPour` (jusqu'à 42 machines ;
  au-delà, le calcul par machine donne déjà plus), tests de mesure.
  Coût : jusqu'à ~30 Mio de mémoire propre en plus (≤ ~240 Mio prévus,
  objectif 256 Mio) ; `mem_limit: 300m` reste suffisant (alerte de la page
  Conservation seulement sous 1,25 × 230 = 288 Mio). Gain attendu sur le
  CPU : à confirmer par la mesure du VPS. À appliquer à la main sur le VPS
  (ligne `GOMEMLIMIT` du compose de l'utilisateur, puis
  `docker compose up -d`).

## 146. Bande passante : qui consomme le plus (30/11, maquettes validées) **[Fait, validation en cours]**

Demande de l'utilisateur : « voir qui consomme le plus la bande passante »,
puis les trois propositions (« fais les 3, tout dans la même PR »).

**1. Page « Bande passante »** (`/bande-passante`, menu après Tableaux)
- Période 1 h / 24 h / 7 j, débit moyen ou volume, filtre Site ; cartes
  « reçu / envoyé par tout le parc » (cartes physiques des machines
  seulement : additionner VM, LAN et conteneurs compterait le même trafic
  plusieurs fois) et « plus gros consommateur ».
- Classements (5 premiers, « Voir tout ») : machines (interfaces
  virtuelles écartées, même liste que « En ce moment » : `lo`, `veth`,
  `docker`, `br-`, `vmbr` — le pont Proxmox doublerait le trafic du
  nœud —, `bond`, VLAN, `wg`, `tun`…), VM et LXC Proxmox, appareils du
  LAN (UniFi ; « reçu » par l'appareil = `transmit` vu du point d'accès,
  **à vérifier** sur l'interface UniFi), conteneurs Docker.
- Requêtes par le lecteur restreint, 7 au plus par ouverture, résultat
  gardé 60 s par période. Coût : ~1 Mo de cache par période à 1 500
  machines.
- Temps à 1 500 machines simulées (2 h de relevés) : 1 h 0,23 à 0,52 s ;
  24 h 0,40 à 0,68 s ; 7 j 0,44 à 0,95 s à la 1re ouverture, < 0,15 s
  ensuite. **Objectif de 0,5 s pas tenu à la 1re ouverture en 24 h et
  7 j sur un très grand parc** (le parc actuel, ~30 machines, est loin de
  ce cas). Piste : précalcul par heure (~0,3 s par heure, ~6 Mo à 1 500
  machines). Pour 24 h et 7 j, un point lu toutes les 15 min / 1 h : un
  compteur remis à zéro peut perdre au plus 15 min / 1 h de trafic.

**2. Réseau par conteneur Docker** (agent)
- `node_docker_container_network_receive_bytes_total` et
  `…transmit_bytes_total` (`name`, `project`), somme des interfaces, lus
  dans les réponses `/stats` déjà demandées (aucune requête de plus).
  Rien pour un conteneur en réseau `host`, `none` ou `container:<autre>`
  (déjà compté chez l'autre). Coût : ~4 µs et ~400 o par conteneur au
  décodage, 2 points par conteneur et par relevé.
- Règle `ConteneurTresBavard` (> 50 Mbit/s pendant 30 min),
  avertissement, **désactivée par défaut**.

**3. Par adresse IP : NetFlow d'OPNsense** (collecteur → serveur)
- Collecteur : écoute UDP **2055** (port fixe : la règle systemd reste
  étroite, `SocketBindAllow=udp:2055`), adresse privée du LAN seulement,
  seulement les exportateurs déclarés (IP → équipement relevé), débit
  borné par adresse. Décodeur NetFlow v5 et v9 écrit ici (aucune
  dépendance) : modèles v9 bornés (32 par exportateur, 64 champs),
  paquet malformé ignoré et compté (fuzz : 1,7 million d'essais sans
  panique). Flux LAN↔LAN et public↔public ignorés.
- Chaque minute, un résumé (`protocole.TraficResume`, POST
  `/api/agent/v1/trafic`) : 50 lignes au plus par genre (adresses du LAN,
  adresses Internet avec l'adresse locale qui a le plus échangé, services).
  20 000 entrées suivies par minute au plus ; file de 10 résumés.
- Coût collecteur : ~0,5 µs par flux, 0 allocation au décodage ; 500
  flux/s ≈ 0,03 % d'un cœur ; ~3,5 Mio au pire.
- Serveur : token de collecteur, exportateur rattaché à CE collecteur
  (403 sinon), corps ≤ 64 Kio, fenêtre ≤ 24 h et ≤ 2 min d'avance, renvoi
  = remplacement. SQLite (migration 0042) : détail par minute gardé 26 h,
  agrégats par heure (100 lignes par genre) 30 jours. Au pire ~18 Mo par
  exportateur, dans `mirador.db` donc dans les sauvegardes. Lecture :
  40 ms (1 h) à 113 ms (7 j).
- Interface : page du collecteur › Collecte › carte « NetFlow » (écoute,
  exportateurs) ; refusée tant que le collecteur n'annonce pas la
  capacité « netflow ». Onglet « Par adresse » de la page Bande passante.
- Réglage OPNsense (par l'utilisateur) : Reporting › NetFlow, interfaces
  LAN et VLAN internes (pas le WAN), version 9, destination
  `IP-du-collecteur:2055`. Puis relancer le script d'installation du
  collecteur (nouvelle unité systemd).

**Modèle de menaces**
- NetFlow n'est ni chiffré ni authentifié : un poste du LAN peut écouter
  ou forger l'adresse du pare-feu. Effet borné (débit, entrées, octets
  plafonnés) à la page Bande passante. Parade conseillée : collecteur et
  pare-feu sur un segment d'administration (tunnel WireGuard possible ;
  marche à suivre non écrite, choix de l'utilisateur du 30/11).
- Collecteur volé : n'écrit que pour ses équipements, résumés bornés, un
  renvoi ne gonfle pas les chiffres.
- Vie privée : compteurs par adresse seulement (jamais le contenu),
  visibles par les comptes qui voient Flux bloqués, jamais dans les logs.
- Adresses IPv6 globales du LAN vues comme publiques : leurs flux sont
  ignorés (les adresses fd00::/8 fonctionnent).

**Limites connues**
- 1re ouverture en 24 h / 7 j au-delà de ~1 000 machines (voir plus haut).
- Nom des appareils UniFi par adresse IP : le collecteur UniFi n'envoie
  pas l'IP des clients.
- Retour à un collecteur plus ancien avec NetFlow réglé : il refuse sa
  nouvelle configuration et garde l'ancienne (le serveur ne retire pas
  encore la clé `netflow`, comme il le fait pour `services`). À faire.

## 147. Bande passante : « En direct » et période « 15 min » (30/11 au soir, maquettes validées) **[Fait, validé le 04/12]**

Demande de l'utilisateur : « faire du temps réel sur la bande passante » ;
maquettes du 30/11 validées après retouche (10 machines filtrables, courbe
en miroir à la place de la courbe et de la barre, coupure à 15 min).

**Période « 15 min »** : toutes les catégories sur les 15 dernières
minutes ; corps de la page rechargé toutes les 30 s par le mécanisme
`data-rafraichir` existant (`/fragments/bande-passante?…`), pas quand
l'onglet est caché ; cache serveur 25 s pour cette période (60 s pour les
autres). Encadré « retard de chaque source » (machines et VM ~30 s,
conteneurs et UniFi ~1 min, NetFlow 1 à 2 min). Coût : 7 requêtes toutes
les 30 s, seulement tant que la page est visible.

**« ● En direct »** (machines seulement ; les autres catégories grisées,
renvoyées à 15 min)
- Filtres Site, Type (VM, LXC, physique, sinon « autre » : invité Proxmox,
  nœud Proxmox, type de la fiche), nom ; épingles ☆ (10 au plus) ; filtres
  et épingles dans l'adresse. Les 10 premières machines qui passent le
  filtre (débit de la dernière minute) + les épinglées sont suivies (20 au
  plus). Filtres vérifiés côté serveur, jamais mis dans une requête PromQL.
- Courbe des 60 dernières secondes en miroir (reçu au-dessus, envoyé en
  dessous), même échelle pour toutes les lignes (racine carrée) ; colonne
  « Part ». Pause, coupure à 15 min, arrêt 30 s après la fermeture ou le
  masquage (comme § 97). Rien n'est écrit dans la base.
- Flux SSE unique `GET /bande-passante/direct?m=a,b,…` : liste revérifiée
  (machine connue, agent présent, capacité `direct`) ; message
  `{"t":…,"m":[["nom",reçu,envoyé],…]}` (~350 o par seconde pour 10
  machines) ; à l'ouverture, les 60 dernières secondes déjà en mémoire
  (~22 Ko). Le flux compte pour une seule place parmi les 50 pages en
  direct. Session revérifiée toutes les 10 s.
- **Agent : mode « réseau seulement »** (en-tête `X-Mirador-Direct-Mode:
  reseau`) : seul `/proc/net/dev` est lu (~20 µs, 8 Ko, 21 allocations,
  contre ~700 µs et 854 allocations pour le relevé complet avec les
  processus). Une page de la machine ouverte en même temps : le relevé
  complet gagne. Ancien serveur : pas d'en-tête, relevé complet ; ancien
  agent : relevé complet, la page n'en montre que le réseau ; agent sans
  direct : « agent à mettre à jour » et la moyenne de la minute.
- Coût serveur : ~43 µs par seconde pour 10 machines (~0,004 % d'un cœur,
  hors HTTP/TLS des 10 envois par seconde, comme § 97) ; ~614 Ko de
  mémoire pour 10 machines × 5 min.

**Modèle de menaces** : droits de la page Bande passante ; entrées bornées
et vérifiées ; 20 machines au plus par flux, 50 flux en direct en tout ;
agent compromis : faux débits pendant qu'on regarde, rien d'autre ; le mode
réseau ne fait que réduire ce que l'agent lit ; affichage par
`textContent`.

**Limites** : filtres validés par le formulaire (rechargement), pas à la
frappe ; une épingle retirée sur une machine hors du top reste suivie
jusqu'au prochain rechargement ; type « autre » pour une machine sans type
connu (à compléter dans sa fiche).

**Suite (30/11 au soir) : précalcul par heure** (reste du § 146, pages 24 h
et 7 j trop lentes sur un très grand parc)
- Tâche de fond, chaque heure (2 min après l'heure pleine) : volume reçu /
  envoyé de l'heure écoulée (`increase[1h]`, sans sous-requête) par
  machine, invité Proxmox, appareil UniFi et conteneur, mêmes expressions
  que la page. Au démarrage (après 1 min, le temps que les agents
  renvoient leur retard) : les 168 heures manquantes, la plus récente
  d'abord, une à la fois, pause de 2 × le calcul (un tiers de cœur au
  plus) ; lecteur PromQL à part (les pages ne sont pas ralenties). Purge
  au-delà de 8 jours.
- Page 24 h / 7 j : somme des heures précalculées (la première au
  prorata) + lecture courte de l'heure en cours ; heures encore manquantes
  complétées par la requête d'avant (chiffre juste, « calcul en cours : N
  heures » dans la légende). 15 min, 1 h et le direct inchangés.
- **Stockage en mémoire seule** (pas de migration) : SQLite donnait 0,79 s
  de lecture pour 7 j à 1 500 machines et ~24 Mo de plus dans la base et
  les sauvegardes ; en mémoire, quelques ms et ~6 Mo à 1 500 machines
  (12 o par élément et par heure ; quelques centaines de Ko pour le parc
  actuel). Prix : après un redémarrage, ~36 s de calcul (~1 min 50 s avec
  les pauses) pendant lesquelles la page reste aussi lente qu'avant.
  Dictionnaire plafonné à 100 000 éléments (conteneurs aux noms
  aléatoires).
- Mesures (`MESURE_GRAND=1500`, 7 j de relevés, 1re ouverture) : 24 h
  4,01 s → **0,39 s** ; 7 j 2,27 s → **0,24 s**. Une heure se calcule en
  ~0,2 s à 1 500 machines. Mêmes classements que la requête directe
  (écart < 0,0001 %) ; une remise à zéro de compteur est maintenant
  comptée (la lecture directe perdait jusqu'à 15 min).
- Menaces : aucune donnée nouvelle (même droit que la page), rien sur le
  disque ni dans les sauvegardes, mémoire et CPU bornés, aucune entrée
  d'utilisateur dans les requêtes.
- Limite : un point arrivé plus de 2 min après la fin de son heure (agent
  coupé du réseau qui renvoie plus tard) compte en 15 min et 1 h mais pas
  en 24 h / 7 j, jusqu'au prochain redémarrage du serveur. Correction
  possible : refaire chaque heure une seconde fois vers H + 1 h (~0,2 s de
  plus par heure).


## 148. Sonde supprimée : son alerte se ferme tout de suite (04/12, retour de l'utilisateur) **[Fait, validé le 04/12]**

Bug : quand on supprimait une sonde en alerte, l'alerte restait affichée
quelques minutes (page Alertes et vue d'ensemble).

- Cause : le moteur lit la dernière valeur d'une série jusqu'à 5 min en
  arrière (comme Prometheus). La sonde supprimée restait donc « en
  échec » jusqu'à 5 min ; l'alerte du certificat (règle évaluée toutes
  les 15 min) pouvait rester 15 min. La vue d'ensemble lisait aussi les
  10 dernières minutes (case « Sondes ») et la dernière heure (case
  « Certificat ») sans regarder si la sonde existait encore.
- Correction :
  - le moteur connaît la liste des sondes (réglage « sondes ») ; une série
    dont l'étiquette `sonde` n'y est plus est ignorée ;
  - après chaque enregistrement de la liste (page Sondes, sondes d'une
    machine), la console appelle `SondesChangees` : les alertes des sondes
    supprimées ou renommées se ferment **avant le retour à la page**
    (notification de fin, comme pour une règle retirée ; « en attente » :
    effacée sans bruit) ; « garder » et « si les données disparaissent »
    ne les retiennent pas (les données ne reviendront pas) ;
  - liste relue toutes les 10 s (avec les règles) : un changement venu
    d'ailleurs est vu en 10 s au plus ;
  - liste illisible : l'ancienne est gardée, rien n'est fermé à tort ;
  - vue d'ensemble : cases « Sondes » et « Certificat » limitées aux
    sondes qui existent.
- Coût mesuré : relecture de la liste (50 sondes, le maximum) ~75 µs et
  42 Ko alloués, toutes les 10 s : moins de 0,001 % d'un cœur. Vue
  d'ensemble : deux lectures de plus par affichage (~150 µs). Aucune
  écriture disque de plus, aucune migration.
- Menaces : rien de nouveau (lecture d'un réglage déjà en base ; aucune
  entrée d'utilisateur dans les requêtes). Une sonde ne peut pas faire
  taire l'alerte d'une autre : seules les alertes portant le nom d'une
  sonde **absente** de la liste sont fermées.
- Tests : `TestSondeSupprimeeFermeeToutDeSuite` (fin tout de suite, pas de
  retour à l'évaluation suivante alors que la valeur est encore lisible,
  état « résolue » en base ; échoue sans la correction),
  `TestSondesIllisiblesRienFerme`, `TestCasesSondesSansSondeSupprimee`.

## 149. Explorer : une requête PromQL libre, activable (04/12, demande de l'utilisateur) **[Fait, validé le 04/12]**

Besoin : regarder une série (ex. temps de calcul du serveur par partie)
sans créer de tableau.

- Page **Explorer** (`/explorer`) : champ requête, légende, unité (devinée
  d'après la requête si aucune n'est choisie), période 1 h à 30 j ; courbe
  (même dessin que les tableaux : zoom, PNG, CSV, comparer avec la semaine
  dernière), explication de la requête en français, tableau des valeurs
  du moment (les 50 plus hautes), liste des métriques reçues (un clic les
  trace), 3 exemples dont « Temps de calcul du serveur, par partie ».
- **Désactivée par défaut**. Case « Activer la page Explorer » dans
  Réglages › Interface (enregistrée avec audit, comme les autres réglages
  de l'interface) ; « Valeurs par défaut » de l'apparence ne la change pas.
  Décochée : page et données en 404, entrée du menu retirée.
- **Administrateurs seulement** (comme l'éditeur de panneaux, qui permet
  déjà d'écrire du PromQL) : un compte en lecture n'y a pas accès, même
  activée, et ne voit pas l'entrée du menu.
- Réutilise tout l'existant : lecteur PromQL restreint des tableaux
  (fonctions permises, 1 M de points au plus, délai borné, file unique),
  analyse et messages d'erreur de l'éditeur de panneau, cache des requêtes
  (20 s) et des noms de métriques (5 min). Rien n'est écrit : aucun état,
  aucune migration.
- Coût : nul tant que personne n'ouvre la page ; à l'ouverture, une
  requête instantanée et une requête sur la période (mêmes bornes qu'un
  panneau de tableau).
- Menaces : la page lit toutes les métriques, ce qu'un administrateur peut
  déjà faire avec un tableau ; requête dans l'adresse (GET) : pas de
  changement d'état, donc pas de CSRF ; champs bornés (4 096 / 200
  caractères), période et unité prises dans des listes fixes ; affichage
  échappé par html/template.
- Tests : `TestExplorer` (désactivée → 404 et pas de menu ; activée →
  courbe, valeurs triées, période ; requête fausse et fonction non
  permise → erreur ; compte en lecture refusé ; désactivée à nouveau →
  404). Vérifié dans Chrome sans tête sur la démo (1 366 px clair, 390 px
  sombre) : aucune erreur dans la console.

## 150. Tableaux : « tous » d'un filtre de machines = les machines de sa liste (04/12, retour de l'utilisateur) **[Fait, validé le 04/12]**

Bug : tableau Proxmox VE, filtre « Nœud » sur « tous » : les courbes CPU,
mémoire, réseau, disques… montraient toutes les machines du parc.

- Cause : « tous » devenait `instance=~".*"`. Les métriques `node_*` étant
  envoyées par toutes les machines, le tableau les prenait toutes, pas
  seulement les nœuds de la liste du filtre.
- Correction : comme « All » dans Grafana, « tous » devient la liste des
  valeurs du filtre (`instance=~"pve1|pve2"`, chaque nom pris tel quel :
  points et « + » échappés). Liste vide : aucune machine. Liste illisible
  (requête en échec) ou plus de 2 000 machines : ancien `=~".*"`.
- Limité aux filtres sur l'étiquette `instance` (la machine). Les autres
  filtres (site, environnement, interface, Wi-Fi…) restent sur `.*` : des
  séries sans l'étiquette disparaîtraient sinon.
- Effet sur les autres tableaux fournis : Conteneur (machines avec
  Docker), Certificats TLS, Synology (machines SNMP) et Serveurs Linux
  (sans les nœuds Proxmox et hyperviseurs, comme le dit déjà son filtre).
  Les tableaux importés suivent la même règle.
- Coût : la liste du filtre est déjà calculée pour l'afficher ; requête en
  cache 20 s, partagée par les courbes de la page. Rien de plus en mémoire
  ni sur le disque.
- Menaces : aucune entrée nouvelle ; les valeurs viennent des étiquettes
  reçues, déjà filtrées (`reValeurVariable`) puis échappées ; la clé
  interne n'est jamais reprise dans les adresses.
- Test : `TestTousFiltreMachines`.

## 151. Santé de mirador : case « Agents » vide (04/12, retour de l'utilisateur) **[Fait, validé le 04/12]**

- Bug : la case « Agents » du haut de la page restait vide (ni nombre, ni
  texte) dès qu'un équipement envoie sans agent (ex. `fw`, Telegraf).
- Cause : le résumé ne lisait que la **dernière** carte de la page ; avec
  un envoi direct, c'est la carte « Envois directs », et la ligne
  « Agents » est dans la carte d'avant.
- Correction : le résumé lit toutes les cartes des agents (agents, puis
  envois directs). Lien de la case « Agents » vers la carte des agents,
  celui de « Envois sans agent » vers la carte des envois.
- Coût : aucun. Test : `TestPageSante` (échoue sans la correction).

## 152. Temps de calcul jugé hors interface ; Dependabot (04/12, décisions de l'utilisateur) **[Fait, validé le 04/12]**

- **Objectif CPU sans la part « interface »** : la carte « Temps de
  calcul » (Santé de mirador) couvre 15 min ; la regarder fait monter la
  part « interface » (0,7 à 2 % en naviguant, 0 % sinon : courbe de 24 h
  dans l'Explorer). L'état « à regarder » se juge maintenant sur le total
  **moins** l'interface ; le total reste affiché tel quel. Texte : « au-
  dessus de l'objectif de 5 % d'un cœur hors interface (x %) ». Coût :
  aucun (la part est déjà lue). Test : `TestSanteTempsDeCalculHorsInterface`.
- **Dependabot** : #123 (aws-sdk-go-v2 1.48.0 → 1.48.2, CI verte)
  fusionnée. #122 fermée : elle changeait l'image par défaut de
  `mirador-server` dans le `docker-compose.yml`, notre propre image, qui
  change à chaque version et se met à jour depuis l'interface (`.env`,
  `mirador-maj-serveur`). Dependabot l'ignore désormais
  (`ignore: *mirador-server`) ; valeur de secours mise à 0.6.41 à la main.
  Aucune alerte de sécurité Dependabot ouverte.

## 153. Olvid : « daemon injoignable » sur le VPS (05/12, retour de l'utilisateur) **[Fait, à valider]**

- Constat : l'assistant affichait « daemon injoignable » (au bouton
  « Vérifier » et à la création du bot), la clé admin étant bonne.
- Cause : le `docker-compose.yml` du VPS était plus ancien que le service
  `mirador-olvid` ; `docker compose --profile olvid up -d` ne lançait donc
  rien. La mise à jour depuis l'interface ne change que le `.env`, jamais le
  compose. Réglé chez l'utilisateur en recopiant le service et ses volumes :
  bot créé, Olvid activé.
- Défauts corrigés dans mirador :
  - bouton « Vérifier que le daemon répond » : le Ping part sans clé, le
    daemon répond « pas de clé » (Unauthenticated, vu dans son journal).
    Ce refus compte désormais comme « le daemon répond » (avant : fausse
    erreur) ;
  - message : plus de texte en double (« daemon injoignable : daemon
    injoignable ») ; la cause est dite en clair (nom introuvable, port
    fermé, pas de route). Seul un motif connu est rendu, jamais le texte
    brut de gRPC ;
  - page « Installer Olvid », `docs/olvid.md` : contrôle
    `docker compose --profile olvid config --services` avant le lancement,
    quoi faire si `mirador-olvid` manque, attente d'environ une minute
    (Java), lignes sans gravité du journal du daemon ;
  - `docs/administration-serveur.md` : la mise à jour depuis l'interface ne
    change jamais le `docker-compose.yml`.
- Coût : aucun (quelques comparaisons de texte sur une erreur).
- Menaces : rien de nouveau. Le bouton « Vérifier » demande toujours le
  code 2FA (le serveur se connecte à l'adresse donnée, § 34) ; il dit
  seulement si un service gRPC répond, sans clé envoyée. Le message
  d'erreur ne reprend que l'une de trois causes fixes, pas le texte reçu.
- Tests : `TestPingOlvid` (refus « pas de clé » = réponse ; port fermé dit
  une seule fois), `TestCauseInjoignable`.

## 154. Fiche machine : « IPv4 » / « IPv6 » à côté de la dernière adresse vue (07/12, retour de l'utilisateur) **[Fait, à valider]**

- Constat : « Dernière adresse vue : 2001:db8:0:2:198:51:100:7 » se lit
  comme une IPv4 (198.51.100.7) écrite avec des « : ». C'est en fait une
  vraie IPv6 : l'hébergeur a choisi une fin qui ressemble à l'IPv4 (les
  groupes sont en hexadécimal, « 198 » vaut 408).
- Fait : la fiche machine (« Détails de la machine » et bloc « Adresses
  autorisées pour le token ») affiche « (IPv4) » ou « (IPv6) » après la
  dernière adresse vue. Une IPv4 écrite dans une IPv6 (« ::ffff:… »)
  compte comme IPv4. Rien n'est affiché si le texte n'est pas une adresse.
- Coût : aucun (une lecture d'adresse par affichage de la fiche).
- Menaces : rien de nouveau. Affichage seul ; le contrôle des adresses
  autorisées (`LireIPs`, `ipAutorisee`) ne change pas.
- Tests : `TestFamilleIP`.

## 155. Refus depuis une adresse privée : pas de bouton « Autoriser », vérifier MIRADOR_PROXY (07/12, retour de l'utilisateur) **[Fait, à valider]**

- Constat : fiche machine, « Envoi refusé … adresse non autorisée (depuis
  172.18.2.2) », avec le conseil d'ajouter cette adresse. 172.18.2.2 est une
  adresse du réseau Docker du VPS, pas celle de la machine : l'envoi n'est
  pas passé par un nginx déclaré dans `MIRADOR_PROXY` (nginx redémarré avec
  une autre adresse, par exemple). L'autoriser n'aurait rien réglé et aurait
  ouvert le token à tout conteneur de ce réseau.
- Fait : si l'adresse refusée est privée (10/8, 172.16/12, 192.168/16,
  fc00::/7), de boucle locale ou de lien local :
  - pas de bouton « Autoriser cette adresse » ; le message dit que c'est
    sans doute un conteneur du serveur et de vérifier `MIRADOR_PROXY` ;
  - l'ajout forcé par le formulaire (`ips_ajouter`) est refusé ;
  - l'ajout à la main dans « Adresses autorisées pour le token » reste
    possible (serveur et machine sur le même réseau local).
- Coût : aucun (une lecture d'adresse par affichage de la fiche).
- Menaces : réduites. Un clic sur « Autoriser » ne peut plus ouvrir un
  token à une adresse interne du serveur.
- Tests : `TestRefusAdressePrivee`, `TestIPPrivee`.

## 156. Machine supprimée ou renommée : ses alertes se ferment tout de suite (08/12, retour de l'utilisateur) **[Fait, à valider]**

Bug : des alertes restaient en cours depuis la veille au soir pour une
machine supprimée et pour l'ancien nom d'une machine renommée.

- Cause : la règle AgentMuet lit `lag(node_uname_info[1d])`, soit 24 h
  d'historique. La série de la machine supprimée (ou de l'ancien nom)
  reste dans cette fenêtre 24 h : la machine paraît « muette » et l'alerte
  reste ouverte jusqu'à 24 h. Même défaut possible pour toute règle qui lit
  une longue fenêtre (`[1d]`, `last_over_time`…).
- Correction (même méthode que les sondes, § 148) :
  - le moteur connaît les noms des machines du parc (tous statuts,
    équipements compris) plus `mirador-server` ; une série dont
    l'étiquette `instance` n'y est plus est ignorée ;
  - après « Supprimer », « Renommer » (et « Approuver », qui peut
    renommer), la console appelle `MachinesChangees` : les alertes se
    ferment **avant le retour à la page** (notification de fin ; « en
    attente » : effacée sans bruit) ; « garder » et « si les données
    disparaissent » ne les retiennent pas ;
  - liste relue toutes les 10 s (avec les règles et les sondes) : un
    changement venu d'ailleurs (commande, autre chemin) est vu en 10 s au
    plus ; une machine toute neuve est aussi vue en 10 s au plus ;
  - au démarrage, la liste est lue avant de relire les alertes en cours :
    les alertes déjà ouvertes (cas du 08/12) se ferment à la première
    évaluation après la mise à jour ;
  - liste illisible : l'ancienne est gardée, rien n'est fermé à tort ;
  - alerte sans `instance` (ex. ApplicationEnPanne) : jamais touchée.
- Sûr : l'ingestion impose `instance` = nom de la machine, ou d'un
  équipement rattaché (lui aussi une machine du parc). Aucune autre valeur
  n'arrive dans les séries, sauf `mirador-server` (séries du serveur).
- Historique : inchangé (l'ancien nom reste rattaché à la machine
  renommée, § 18.23).
- Coût mesuré : lecture des noms (500 machines) ~120 µs et 70 Ko alloués,
  toutes les 10 s : moins de 0,002 % d'un cœur. Aucune écriture disque de
  plus, aucune migration.
- Menaces : rien de nouveau (lecture d'une table déjà en base, aucune
  entrée d'utilisateur dans la requête). Seules les alertes portant un nom
  **absent** du parc sont fermées : une machine ne peut pas faire taire
  l'alerte d'une autre.
- Tests : `TestMachineSupprimeeOuRenommeeAlerteFermee` (fin tout de
  suite, pas de retour plusieurs heures après alors que la série reste
  lisible, état « résolue » en base),
  `TestMachineSupprimeeAlerteFermeeApresRedemarrage` (montre l'ancien
  défaut, puis la fermeture après mise à jour), `TestMachinesIllisiblesRienFerme`,
  `TestMachinesSansInstanceGardee`, `TestNomsMachinesPourLesAlertes`.

## 157. Temps de calcul à 6,3 % : analyse ; Explorer en échelle auto ; objectif jugé sur 1 h (08/12, retour de l'utilisateur) **[Validé le 08/12]**

Constat : carte « Temps de calcul » à 6,3 % (6,0 % hors interface,
objectif 5 %), dont 2,7 % pour le ramasse-miettes.

Analyse (courbes du VPS, 08/12) :
- total sur 7 jours : ~4 % d'un cœur en régime, pointes de 15 min vers
  5 à 6 % (02/12, 04/12, 07/12, 08/12). La carte a été vue pendant une
  pointe ;
- ramasse-miettes sur 7 jours : ~1 % en régime ;
- mémoire propre sur 24 h : ~205 Mio, chutes vers 110 Mio (mémoire
  réellement gardée). Le plafond `GOMEMLIMIT=230MiB` n'est pas atteint :
  le niveau de 205 Mio vient de `GOGC=50` (déchets permis : 50 % du tas
  vivant), comme prévu. `docker stats` (257 Mio) compte aussi le cache des
  fichiers de la base, repris par le noyau au besoin ;
- essai `GOGC` (test de charge, 30 agents, 12 min, 1 h de rattrapage) :
  `GOGC=50` → CPU 1,03 %, mémoire propre moyenne 91 Mo ; `GOGC=100` →
  0,94 %, 120 Mo. Gain trop faible pour 30 Mo de plus : **rien changé**
  (ni `GOGC`, ni `GOMEMLIMIT`).

Fait : **échelle automatique dans l'Explorer**. Une courbe en pourcentage
y était dessinée de 0 à 100 % : 4 % se lisait comme une ligne plate. Le
haut suit maintenant les valeurs (le bas reste à 0). Les tableaux et la
fiche machine gardent 0 à 100 % (comparaison d'un coup d'œil entre
machines). Attribut `data-echelle="auto"` sur la courbe de l'Explorer,
lu par `graphes.js`.
- Coût : nul (une lecture d'attribut au dessin).
- Menaces : rien de nouveau (affichage seul).
- Test : `TestExplorer` (attribut présent) ; rendu vérifié dans un
  navigateur (courbe de 4 % : axe de 0 à ~5 %).

Fait aussi (réponse de l'utilisateur : « le mieux ») : **objectif de la
carte jugé sur 1 h**. Le chiffre affiché et les parties restent ceux des
15 dernières minutes ; l'état « à regarder » se juge sur la moyenne d'une
heure, toujours hors interface. Une pointe de 15 min à 7 % dans une heure
à 4 % donne 4,75 % : la carte reste « ok » ; une hausse qui dure une heure
la fait passer en « à regarder ». Moins d'une heure de données (juste
après un démarrage) : les 15 min servent. Texte : « au-dessus de
l'objectif de 5 % d'un cœur sur 1 h, hors interface (x %) ».
- Coût : deux requêtes instantanées de plus à l'ouverture de la page
  Santé (une série chacune).
- Menaces : rien de nouveau (affichage seul).
- Test : `TestSanteTempsDeCalculSurUneHeure` (pointe de 15 min : « ok »,
  chiffre 7,0 % affiché ; hausse depuis 2 h : « à regarder »).

## 158. Adresses IP (IPAM) pour remplacer phpIPAM — étape 1 : serveur, interface, sources déjà reçues (08/12, demande de l'utilisateur) **[Validé le 08/12]**

Demande : remplacer phpIPAM. Réponses de l'utilisateur :
- **désactivable** ; **pas d'import** : tout est rempli tout seul, rien à
  saisir dans l'interface ;
- pas de SNMP d'OPNsense ;
- pas de NAT, VRF, équipements ni DNS pour l'instant ;
- doit **grandir avec le parc** (nombre de sous-réseaux et d'adresses) et
  servir **à d'autres** que son réseau ;
- **notes à la main** permises (seule saisie) ;
- comptes en lecture : **voient tout** ; administrateurs : règlent.

Maquette validée le 08/12 (« Ok »). Travail en deux étapes validées une à
une :
1. **(cette étape)** serveur, pages, sources déjà reçues : adresses des
   agents (avec préfixe et MAC), appareils UniFi (bornes, switchs,
   passerelles) ;
2. (ensuite) voisins vus par les agents et les collecteurs (table ARP /
   NDP, lue sans envoyer de trafic), clients et réseaux UniFi (VLAN, plage
   DHCP), MAC des VM Proxmox, scan ping en option (coupé par défaut),
   alerte « appareil inconnu » en option.

### Ce qui est fait

**Réglage** (Réglages › IPAM, administrateurs) : **désactivé par
défaut**. Désactivé : page et entrée de menu retirées (404), aucun relevé,
les agents n'envoient plus le préfixe ni la MAC. Sources cochables
(agents, UniFi) ; adresse « libre » si pas vue depuis 30 j (1 à 365) ;
« presque plein » à 90 % (50 à 100) ; historique gardé 90 j (7 à 730 ; les
notes restent). Enregistrement audité (`reglages_ipam`).

**Agent** : quand le serveur l'active (clé `ipam` de la config distante),
la série existante `mirador_adresse_info` reçoit deux étiquettes en plus :
`prefixe` (longueur du masque, lue dans `/proc/net/route` et
`/proc/net/if_inet6`) et `mac` (`/sys/class/net/<interface>/address`,
nom d'interface vérifié avant la lecture, MAC nulle ignorée). Un agent
ancien ne connaît pas la clé : le serveur la retire de sa config
(capacité `ipam`), il continue d'envoyer ses adresses sans préfixe.

**Relevé de fond** (toutes les 5 min, le premier 1 min après le
démarrage), lu dans les métriques déjà reçues (aucune connexion nouvelle) :
- adresses : celles des agents (vues dans les 15 dernières minutes) et des
  appareils UniFi (`unpoller_device_info`) ;
- **sous-réseaux trouvés tout seuls** à partir des préfixes des agents
  (IPv4 de /8 à /30, IPv6 de /32 à /64). Un réseau **privé** est toujours
  gardé ; un réseau **public** seulement s'il contient deux machines du
  parc ou une machine qui a aussi une adresse privée (IPv6 du LAN) : le
  réseau de l'hébergeur d'un VPS n'apparaît pas ;
- nom d'un sous-réseau : « eth0 de fw » (interface d'une machine) ; une
  note le remplace ;
- **conflit** : deux MAC vues pour la même adresse à moins d'une heure
  d'écart (un appareil qui reprend l'adresse d'un autre n'en est pas un) ;
- **inconnu** : ni machine du parc, ni nom trouvé (pour l'étape 2 : les
  voisins ARP) ;
- ménage : adresses pas vues depuis l'historique effacées.

**Pages** (menu « IPAM », tous les comptes ; nom choisi par l'utilisateur le 08/12, dans le menu et les réglages) :
- `/adresses` (titre « IPAM ») : chiffres (sous-réseaux, adresses vues, inconnus,
  conflits), liste des sous-réseaux (occupation, premières libres, site),
  « À regarder » (conflits, presque pleins, appareil qui a changé
  d'adresse), état des sources, recherche (IP, MAC, nom, machine, note),
  filtre par site, lien vers les adresses hors sous-réseau ;
- `/adresses/reseau?p=…` : plan du réseau (une case par adresse, jusqu'à
  /22 ; couleurs : machine du parc, appareil connu, inconnu, conflit,
  libre, réseau / diffusion ; clic → la ligne), liste paginée (200 par
  page), filtres (toutes, inconnues, conflits, pas vues depuis 7 j,
  libres) ; IPv6 : liste seulement ;
- **notes** (administrateurs) : une par adresse et une par sous-réseau,
  200 caractères, auditées (`ipam_note`).

### Grandir avec le parc

- Limites calculées sur le nombre de machines : 100 adresses par machine
  (5 000 au moins), 4 sous-réseaux par machine (200 au moins). Au-delà, les
  nouvelles ne sont plus ajoutées et la page le dit (« plafond »).
- Adresses rangées sur 16 octets (IPv4 et IPv6 dans la même colonne) :
  une page de sous-réseau lit une plage par l'index de la clé, sans tout
  parcourir.
- Pas de plan au-dessus de 1 024 adresses (/22) : la liste paginée suffit.

### Coût (mesuré)

Banc d'essai `internal/server/ipam/ipam_bench_test.go` : 500 machines × 4
adresses (30 sous-réseaux IPv4, 10 IPv6) + 200 appareils UniFi = 2 200
adresses, processeur du banc (Xeon 2,1 GHz) :

| Quoi | Temps | Mémoire passagère |
|---|---|---|
| Relevé (toutes les 5 min) | 112 ms | 6,4 Mo |
| Page « Adresses IP » | 7,6 ms | 3,9 Mo |
| Page d'un /24 | 0,29 ms | 0,1 Mo |

- Serveur : 112 ms toutes les 5 min = **0,04 % d'un cœur** pour 500
  machines ; pour un parc de 15 machines, négligeable. Aucune mémoire
  gardée entre deux relevés (lecture, écriture en base, fin).
- Base : ~150 octets par adresse ; 2 200 adresses ≈ 0,3 Mo.
- Métriques : aucune série en plus (deux étiquettes sur une série
  existante ; une adresse = une série, comme avant).
- Agent : relecture toutes les 5 min comme avant ; MAC lue une fois par
  interface : **0,94 ms avec, 0,96 ms sans** (`BenchmarkEcoutesIPAM`,
  écart dans le bruit), +5 Ko passagers.
- Désactivé : coût nul (le relevé lit le réglage et s'arrête).

### Menaces

- **Données sensibles** : la liste des adresses et des MAC décrit le
  réseau. Elle est derrière la connexion (2FA) ; les comptes en lecture la
  voient (choix de l'utilisateur) ; désactivable.
- **Agent ou appareil malveillant** qui envoie beaucoup d'adresses :
  limites liées au nombre de machines, plafond signalé ; préfixe, adresse
  et MAC vérifiés (forme et longueur), nom UniFi coupé à 64 caractères.
- **Lecture de fichier par l'agent** : nom d'interface vérifié (pas de
  `/`, pas de `..`) avant de lire `/sys/class/net/<nom>/address`.
  L'agent n'ouvre aucun port et n'envoie aucun trafic réseau pour l'IPAM.
- **Notes** : administrateurs seulement, jeton CSRF, auditées, 200
  caractères, caractères de contrôle refusés, affichées échappées. L'adresse
  de retour après une note doit commencer par `/ipam` (pas de
  redirection vers un autre site).
- **Désactivation** : les agents ne reçoivent plus la clé et cessent
  d'envoyer préfixe et MAC ; les données gardées restent jusqu'à leur
  ménage (historique) ; les notes restent.

### Tests

- Agent : `TestEcoutesIPAM`, `TestLireMAC`, `TestAdressesLocales`,
  `TestAdresseVPS32`, `TestAppliquerIpam`.
- Serveur : `TestTourSousReseauxEtAdresses`, `TestConflitEtChangement`,
  `TestDesactivePlafondMenage`, `TestReglages`, `TestNotes`,
  `TestPremieresLibres`, `TestIpamSelonCapacite` (clé retirée pour un agent
  ancien).
- Interface : `TestIpamInterface` (désactivé : 404 sans menu ; activation
  auditée ; valeur fausse refusée ; pages, plan, filtres, recherche ;
  notes auditées, retour vers un autre site refusé ; compte en lecture :
  voit tout, ne peut pas écrire ; désactivation : 404, notes gardées).
- Rendu vérifié dans un navigateur (démo, ordinateur et téléphone).

## 159. Interface en anglais et en français ; liens des pages en anglais (08/12, demande de l'utilisateur) **[Validé le 08/12]**

Demande : « Il faut que l'application soit disponible en anglais et en
français / Modifier les liens des pages par l'anglais ».

Choix de l'utilisateur :
- langue de l'interface **par compte** (par défaut : celle du navigateur,
  sinon le français) ;
- langue des **messages** (Telegram, Olvid, e-mails, ntfy, webhook, résumé
  de la semaine) et de la **page de statut publique** : un réglage à part,
  français par défaut ;
- anciens liens français : **aucune redirection** ;
- tout livré d'un coup.

### Liens

Toutes les pages passent en anglais (`/reglages` → `/settings`,
`/alertes` → `/alerts`, `/connexion` → `/login`, `/statut/<jeton>` →
`/status/<jeton>`, `/statique/` → `/static/`…). Table complète : `git
show 8ed34db`.

Ne changent pas (rien à faire sur les agents ni les collecteurs) :
- `/api/agent/v1/…` (agents et collecteurs, mises à jour comprises) ;
- `/sante`, `/ping/…`, la prise d'administration (`mirador-server
  …`) ;
- `mirador-maj-serveur` (passe par des fichiers).

À changer chez l'utilisateur, dans le proxy (Pangolin depuis peu,
nginx avant) : toute règle qui nomme un chemin français. Pour Pangolin,
les règles de la ressource mirador : `/statut/*` → `/status/*`,
`/statut.css` → `/status.css`, `/statique/*` → `/static/*`,
`/connexion*` → `/login*`, `/mises-a-jour/*` → `/updates/*`,
`/blocage/*` → `/blocklist/*`. (Avec nginx : `location =
/mises-a-jour/publier` → `/updates/publish`, `/connexion` → `/login`,
`/connexion/code` → `/login/code`.)

Les anciens liens (Telegram, favoris, page de statut) donnent une page
« introuvable ». Les liens `/coupures?` des modèles de messages gardés en
base sont corrigés par la migration 0044.

### Comment

- Le texte français reste dans le code et sert de clé ; l'anglais est
  dans `internal/i18n/en/*.json`, embarqué dans le binaire. Un texte sans
  traduction reste en français. Mode d'emploi et lexique :
  `docs/traduction.md`.
- Gabarits : `{{t "…"}}`, `{{tf "%d …" .N}}`, `{{accord .N "mot(s)"}}`.
  Code : `q.T`, `q.Tf`, `q.V`. Messages de retour et erreurs : traduits à
  la sortie (`i18n.Message`, valeurs comprises).
- Valeurs : dates, durées (« il y a 3 min » → « 3 min ago »), tailles
  (Go → GB), nombres (virgule → point) écrites à l'anglaise.
- Deux jeux de gabarits : français au démarrage, anglais construit à la
  première page anglaise (rien en plus si personne n'utilise l'anglais).
- Scripts : `T("…")`, catalogue `/static/i18n-en.js` chargé seulement en
  anglais.
- Langue du compte : colonne `utilisateurs.langue` (migration 0045) ;
  « Mon compte › Langue » ; avant connexion, cookie `mirador_langue` ou
  en-tête `Accept-Language`, lien « English / Français ».
- Langue des messages : « Réglages › Interface › Langue des messages »,
  recopiée dans les réglages des notifications.
- Journaux du serveur : en français (CrowdSec lit « console : échec de
  connexion »). Codes d'audit, noms des métriques, des règles techniques,
  des champs : inchangés.
- Restent en français (voulu) : noms techniques des règles
  (`DisquePresquePlein`, avec leur libellé traduit à côté), tout ce que
  l'utilisateur écrit, textes envoyés par les agents (raison d'un échec de
  mise à jour), titres des tableaux importés de Grafana, noms automatiques
  des réseaux IPAM déjà en base (« eth0 de fw », modifiables).
- Tests : `TestGabaritsSansTexteNonTraduit` (aucun texte visible sans
  `{{t}}`), `TestClesTraduites` (chaque clé a sa traduction, une même
  phrase n'a qu'une traduction), `TestPreTraduire`, rendus anglais par
  partie (`anglais_*_test.go`, messages : `notif/anglais_test.go`),
  diagnostic de tout le site en anglais (`I18N_RESTE=1`,
  `TestResteDuFrancais` : ne trouve plus que des données). Français
  inchangé : tous les tests existants passent. Rendu vérifié dans un
  navigateur (démo en anglais, aucune erreur de script).

### Coût (mesuré)

Mesuré avec `MESURE_LANGUE=1 go test -run TestMesureLangue
./internal/server/console/` et `go test -bench Message ./internal/i18n/`
(processeur du banc, Xeon 2,1 GHz) :

| Quoi | Mémoire gardée | Temps (une fois) | Quand |
|---|---|---|---|
| Gabarits français | 7,6 Mio (7,4 avant) | 35-50 ms | au démarrage, comme avant |
| Gabarits anglais | 7,6 Mio | 40-50 ms | à la 1re page anglaise |
| Catalogue (6 266 phrases) | 0,75 Mio | 7 ms | à la 1re page anglaise |
| Modèles de phrases (avec valeurs) | 0,3 Mio | 2 ms | au 1er message anglais |

- **Tout en français (cas de l'utilisateur)** : +0,3 Mio, rien d'autre
  (le catalogue n'est pas lu).
- **Un compte en anglais** : +8,6 Mio en tout, une fois.
- Les ~3 000 textes fixes des gabarits sont traduits à la lecture (pas à
  chaque page) : 9,9 → 7,6 Mio par langue, page aussi rapide qu'avant.
- Message de retour ou valeur traduite : 3 µs (modèle reconnu), 7 µs
  (phrase inconnue, reste en français). Première version avec des
  expressions régulières : 5,5 Mio et 235 µs, remplacée.
- Binaire : +0,9 Mo (catalogue embarqué, 0,5 Mo de JSON).
- Scripts : `/static/i18n-en.js` (~10 Ko) chargé seulement en anglais.
- Disque, réseau, agents : rien.

### Menaces

- **Injection par une traduction** : les traductions passent par
  `html/template` (échappées), jamais de HTML dans le catalogue ; le
  catalogue est embarqué dans le binaire (pas de fichier lu à chaud).
- **Langue venue du client** (cookie, `Accept-Language`, formulaire) :
  seules `fr` et `en` sont acceptées, tout le reste donne le français ;
  le choix du compte passe par un POST avec jeton CSRF.
- **Liens changés** : une règle du proxy qui nomme un ancien chemin ne
  s'applique plus (ex. page de statut publique laissée sans
  authentification Pangolin, limite de débit de la connexion avec
  nginx). Dit dans la PR et dans PROGRES.
- **Journaux** : restent en français, la détection CrowdSec n'est pas
  touchée.

## 160. Machine supprimée encore dans le tableau « Serveurs Linux » (08/12, retour de l'utilisateur) **[Validé le 08/12]**

Bug : une machine supprimée restait dans le tableau Linux (filtre
« Machine », comptes « Machines » et « Muettes », courbes).

- Cause : le tableau lit 24 h de données (`label_values` sur le dernier
  jour, `lag(node_uname_info[1d])`). Les séries de la machine supprimée
  restent sur le disque jusqu'à la fin de leur conservation : elle restait
  visible jusqu'à 24 h (et ses courbes sur toute la période affichée).
  Même défaut que les alertes (§ 156), côté interface.
- Correction : l'interface ne lit plus les séries dont l'étiquette
  `instance` n'est ni une machine du parc (tous statuts, équipements
  compris), ni l'ancien nom d'une machine renommée (historique, § 18.23),
  ni `mirador-server`. Le filtre est ajouté à la lecture
  (`instance!~"…"`) : les comptes, les listes et les courbes sont justes
  (tableaux, Explorer, fiche, accueil).
- Liste des noms du parc : celle du moteur d'alertes (relue toutes les
  10 s, et tout de suite après Supprimer / Renommer / Approuver). Liste
  des machines retirées refaite au plus toutes les 10 s, seulement quand
  une page lit des métriques ; oubliée après Supprimer (effet immédiat).
- Une machine qui vient d'arriver n'est pas encore dans la liste du
  moteur (10 s au plus) : elle ne doit pas être cachée. Un nom hors du
  parc n'est donc caché que s'il en est sorti depuis le démarrage du
  serveur (Supprimer, Renommer : effet immédiat), ou s'il n'a rien envoyé
  depuis 5 min (machine supprimée avant un redémarrage). Défaut vu par le
  test de bout en bout avant la fusion, corrigé.
- Rien n'est effacé : les données partent à la fin de leur conservation,
  comme avant. Liste illisible ou pas encore lue : rien n'est caché.
- Coût : sans machine supprimée, rien. Sinon, un filtre de plus par
  lecture et deux lectures des noms stockés (tout, et 5 dernières min)
  toutes les 10 s au plus.
- Menaces : rien de nouveau (aucune entrée d'utilisateur dans le filtre,
  noms échappés).
- **Correctif 0.6.49 (08/12, retour de l'utilisateur : interface figée
  après la mise à jour, port 9441 sans réponse, conteneur « healthy »)** :
  la liste du parc était lue sous le verrou du moteur d'alertes. Or le
  moteur garde ce verrou en attendant la base (écriture des alertes), et
  l'interface lit cette liste au milieu de ses lectures de métriques,
  parfois pendant que la base est occupée : chacun attendait l'autre, et
  toutes les pages se bloquaient (`/sante` répondait encore : il ne lit pas
  la base). La liste est maintenant publiée par le moteur à chaque
  changement (copie, `atomic.Pointer`) et lue sans aucun verrou. Test :
  `TestMachinesDuParcSansVerrou` (bloque sans le correctif).
- Tests : `TestHistoriqueNomsMetriques` (compte et liste sans la machine
  supprimée, avec et sans machine renommée), `TestMachinesParties`,
  `TestInterfaceDeBoutEnBout` (machine qui vient d'arriver visible).

## 161. Comparaison avec vmalert supprimée (08/12, demande de l'utilisateur) **[Validé le 08/12]**

La comparaison des alertes Mirador avec celles de vmalert (onglet
« Comparaison vmalert », § 18) servait pendant la bascule. Elle n'a plus
d'usage : elle est retirée.

- Retiré : l'onglet et les pages `/comparison` et `/comparison.csv`, le
  réglage de l'adresse vmalert (Réglages › Notifications), la boucle de
  comparaison toutes les 5 min, les commandes `vmalert-reglages` et
  `comparer-vmalert` (et l'option `-csv`), la route d'administration
  `GET /vmalert`, la purge de la table des écarts, 26 textes traduits.
- Gardé : l'import des fichiers de règles vmalert et la syntaxe des règles
  (« comme vmalert ») ; le libellé `reglages_vmalert` du journal d'audit
  (anciennes lignes) ; un export ancien avec une partie `vmalert:` s'importe
  toujours (partie ignorée).
- Migration `0046_sans_comparaison_vmalert.sql` : supprime la table
  `ecarts_vmalert`, son index et le réglage `comparaison_vmalert`.
- Gain : plus d'appel HTTP vers vmalert toutes les 5 min, plus d'écriture
  dans la table des écarts ; une adresse sortante de moins.
- Menaces : surface réduite (une adresse configurable et une route
  d'administration de moins). Rien à faire côté utilisateur : aucune
  variable ni entrée compose n'existait.
- Tests : export sans partie `vmalert:`, import d'un ancien export avec
  cette partie (`TestInterfaceDeBoutEnBout`).

## 162. Bilan de sécurité derrière un proxy qui filtre (Pangolin) ; heartbeat sur la page Santé (08/12, retour de l'utilisateur) **[Validé le 08/12]**

Retours : le bilan disait « Interface ouverte à toutes les adresses »
alors que Pangolin filtre déjà ; la page Santé disait « aucune sonde
depuis le VPS » alors que HetrixTools reçoit le heartbeat de Mirador.

- **Case « Adresses déjà filtrées par le proxy »** (Réglages › Sécurité,
  bloc « Accès ») : simple déclaration de l'administrateur. Si elle est
  cochée et qu'aucune liste d'adresses n'est remplie, le bilan affiche
  « Adresses filtrées par le proxy (déclaré dans « Accès ») » en vert au
  lieu de l'avertissement. Sinon, l'avertissement rappelle la case.
  - Elle ne change rien au filtrage : Mirador ne peut pas vérifier ce que
    fait le proxy. Elle ne sert qu'au bilan.
  - Changement tracé dans le journal d'audit, comme les autres réglages
    de sécurité.
- **Heartbeat ≠ sonde** : le heartbeat (Réglages › Notifications ›
  Heartbeat) est un appel sortant de Mirador vers un service externe pour
  dire « je suis vivant ». Une sonde, elle, vérifie une machine ou un site
  depuis le serveur. Ce sont deux choses différentes, la ligne « Sondes du
  serveur » reste donc « aucune ». Elle précise maintenant « le heartbeat
  vers HetrixTools n'est pas une sonde (Réglages › Notifications) », et la
  ligne « Notifications » affiche « heartbeat vers HetrixTools ».
  - Le nom suit le service choisi (HetrixTools, Healthchecks.io, Uptime
    Kuma, Better Stack, UptimeRobot, Cronitor). Service « autre » : nom du
    site de l'adresse (ex. `kuma.exemple.fr`), après déchiffrement ; jamais
    le chemin, qui porte le secret.
- Coût : une lecture des réglages de notification à l'affichage de la page
  Santé (déjà en cache SQLite) ; rien en tâche de fond.
- Menaces :
  - case cochée à tort : le bilan est faux, mais rien n'est ouvert de
    plus (déclaration seulement, réservée aux administrateurs, tracée) ;
  - fuite de l'adresse du heartbeat : seul le nom du site est affiché,
    jamais le chemin (test).
- Tests : `TestBilanFiltreProxy`, `TestSanteBattement`.

## 163. IPAM étape 2 : voisins, Leazone (DHCP), scan ping, alerte « appareil inconnu » (08/12, demande de l'utilisateur) **[À valider]**

Suite du § 158 (étape 1 validée le 08/12). Réponses de l'utilisateur :
1. voisins ARP / NDP : oui, sur toutes les machines par défaut, **avec
   le choix des machines** ;
2. UniFi (clients, réseaux) : pas encore configuré : plus tard ;
3. DHCP : cluster **Leazone** (`github.com/prohand/leazone`, projet de
   l'utilisateur) sur dhcp1 et dhcp2 : source des étendues (nom,
   VLAN, plage DHCP, exclusions) et des baux (IP, MAC, nom d'hôte) ;
4. scan ping : oui (coupé par défaut) ;
5. alerte « appareil inconnu » : oui (coupée par défaut).

### Contrat entre agent, collecteur et serveur

**Voisins (agents et collecteurs)**
- Clé de configuration `ipam_voisins` (booléen), posée par le serveur
  quand l'IPAM est actif, la source « voisins » cochée et la machine non
  exclue (Réglages › IPAM, liste des machines) ; jamais saisie à la main.
  Envoyée seulement aux agents qui annoncent la capacité `ipam_voisins`.
- Lecture locale, sans envoyer de trafic : `/proc/net/arp` (IPv4) et la
  table des voisins du noyau par netlink (`RTM_GETNEIGH`, IPv6 et IPv4).
  Gardés : états joignable, périmé, en vérification, permanent ; MAC
  valide (ni nulle ni diffusion) ; ni boucle locale, ni multidiffusion, ni
  lien local IPv6. Au plus 4 096 voisins par machine.
- Série `mirador_voisin_info{adresse, mac, interface}` = 1, au rythme des
  adresses (5 min).

**Leazone (collecteur)**
- Équipement rattaché au collecteur (comme UniFi), clé `leazone` du
  réglage `collecteur` : `machine`, `adresse` (https du LAN, contrôle
  LAN), `jeton` (jeton d'API Leazone, rôle « readonly » conseillé ;
  chiffré sur le serveur, déchiffré à l'envoi), `empreinte` (SHA-256 du
  certificat fait maison, facultatif), `intervalle` (1 à 30 min, défaut
  5 min).
- Lecture seule : `GET /api/v1/dhcp/scopes` et `GET /api/v1/dhcp/leases`
  (`Authorization: Bearer`), pas de proxy, pas de redirection, réponse
  limitée en taille.
- Séries sous `instance` = l'équipement :
  `mirador_dhcp_etendue_info{reseau, nom, vlan, debut, fin}` = 1,
  `mirador_dhcp_bail_info{adresse, mac, nom, etendue, vlan, reserve}` = 1
  (baux « bound » ou réservés, lus dans `/dhcp/leases` : une réservation
  sans bail actif n'y est pas ; `etendue` = réseau de l'étendue, ex.
  `192.168.20.0/24`, pour la joindre ; `reserve` = `true` / `false` ;
  nom coupé à 64 caractères),
  `up{job="leazone"}`.

**Scan ping (collecteur)**
- Clé `ipam_ping` du réglage `collecteur`, posée par le serveur (jamais
  saisie) : `reseaux` (IPv4 de /20 à /30, au plus 4 096 adresses en tout),
  `intervalle` (1 h à 24 h, défaut 1 h). Sous-réseaux cochés dans
  Réglages › IPAM ; envoyés aux collecteurs du même site (tous si le
  sous-réseau n'a pas de site).
- Ping sans droits (socket « ping », comme les sondes), 16 en même temps,
  1 s d'attente, refusé si `MIRADOR_SONDES=non` chez le collecteur.
- Série `mirador_ipam_ping_vu{adresse}` = 1 pour les adresses qui
  répondent, sous `instance` = le collecteur. Effet de bord voulu : les
  MAC des répondants entrent dans la table ARP du collecteur (voisins).

**Serveur (IPAM)**
- Nouvelles sources cochables : voisins, Leazone, ping.
- Étendues Leazone : nom et VLAN du sous-réseau, plage DHCP affichés
  sur sa page (les exclusions ne sont pas envoyées : pas affichées) ; un
  sous-réseau d'étendue est gardé même sans agent dedans.
- Adresse « inconnue » : ni machine du parc, ni nom (bail, UniFi, note).
- Alerte « appareil inconnu » (coupée par défaut) : une notification par
  adresse et MAC, après 10 min de présence, sur le canal habituel ; plus
  rien pour cette adresse tant qu'elle reste connue de l'IPAM.

### Ce qui a été fait (détails)

- **Voisins** : interfaces de conteneurs et de VM locales écartées par le
  serveur dès la requête (`docker*`, `br-*`, `veth*`, `cni*`, `virbr*`,
  `lxcbr*`, `podman*`, `cali*`, `flannel*`) : leurs voisins sont des
  conteneurs de la machine, pas des appareils du réseau. Lien local IPv4
  (169.254/16) écarté aussi. Seules les adresses privées ou dans un
  sous-réseau connu sont gardées (un VPS ne remplit pas l'IPAM avec la
  passerelle de son hébergeur).
- **Leazone** :
  - carte « Leazone (DHCP) » dans l'onglet Collecte du collecteur, comme
    UniFi ; code 2FA demandé ; jeton jamais réaffiché ni journalisé,
    masqué dans l'audit ; forme vérifiée (`lz_…_…`) ;
  - réponse de 8 Mio au plus, 500 étendues, 10 000 baux ; bail écarté si
    adresse ou MAC invalide, MAC nulle ou de diffusion, ou deuxième bail
    sur la même adresse ;
  - capacités `leazone` et `ipam_ping` annoncées par le collecteur : la
    carte refuse un collecteur qui ne les annonce pas, et le serveur retire
    ces clés pour un collecteur plus ancien (il refuserait sinon toute sa
    configuration, comme pour le NetFlow, § 146).
- **Scan ping** : adresses de réseau et de diffusion sautées ; refusés :
  boucle locale, lien local, multidiffusion, 0/8, 240/4. Série sous
  `job="ipam_ping"`. Une socket par ping en cours, rien de gardé entre
  deux scans.
- **Signal « changé »** (correctif du 08/12, avant l'étape 2) : deux
  adresses de VLAN de la même carte (même MAC) vues ensemble ne sont plus
  un changement d'adresse ; adresses publiques montrées à part des
  adresses privées hors sous-réseau.
- **Alerte** : `Postier.Signaler` (gravité « avertissement », mode ombre
  respecté) ; au plus 10 appareils nommés par message ; une adresse
  marquée `alerte_le` n'est plus signalée ; les appareils déjà inconnus
  au moment où l'alerte est cochée sont marqués sans message.

### Modèle de menaces

| Menace | Réponse |
|---|---|
| Jeton Leazone volé | Chiffré en base (même clé que les secrets SNMP / UniFi), en clair seulement dans la réponse au collecteur ; rôle « readonly » conseillé ; jamais dans une page, un journal ou l'audit |
| Faux serveur Leazone (homme du milieu) | HTTPS, empreinte SHA-256 du certificat si fait maison ; pas de proxy ni de redirection ; réponse bornée en taille et en nombre |
| Données Leazone piégées (noms, étiquettes) | Textes nettoyés et coupés à 64 caractères ; adresses et MAC vérifiées ; affichées échappées (gabarits) |
| Scan ping vers l'extérieur ou trop large | Sous-réseaux choisis par un administrateur parmi ceux connus, /20 à /30, 4 096 adresses au plus ; veto local `MIRADOR_SONDES=non` ; ping sans droits (pas de root) |
| Voisins : fuite d'informations | Lus localement, envoyés au seul serveur comme les autres mesures ; adresses publiques hors sous-réseau ignorées ; une machine peut être exclue |
| Faux voisins / baux pour polluer l'IPAM | Il faut déjà être un agent approuvé (jeton) ; limite de 4 096 voisins par machine et limite d'adresses gardées de l'IPAM (§ 158) |
| Tempête d'alertes | Une seule par adresse et MAC, 10 appareils au plus par message, coupée par défaut |
| Exécution à distance | Aucune : clés de configuration booléennes ou listes de réseaux vérifiées ; l'agent n'ouvre aucun port |

### Coût mesuré

| Partie | Mesure | Rythme |
|---|---|---|
| Agent / collecteur : voisins | ≈ 1 ms et ≈ 600 Ko passagers pour 1 000 voisins | toutes les 5 min |
| Collecteur : Leazone | 2,2 ms, 477 Ko passagers (500 baux + 30 étendues, JSON → séries) + 2 requêtes HTTPS | 5 min par défaut |
| Collecteur : scan ping | 4 096 adresses au plus, 16 à la fois, 1 s d'attente : 4 min 20 s au pire (calcul, pas mesuré sur un vrai réseau) | 1 h par défaut |
| Serveur : relevé IPAM | 2 200 adresses + 1 000 voisins + 600 baux + 500 ping : 280 ms et 11,5 Mo passagers (160 ms et 6,4 Mo sans l'étape 2) | toutes les 5 min (≈ 0,1 % d'un cœur) |

Aucune mémoire gardée en plus entre deux relevés (ni sur l'agent, ni sur le
collecteur, ni sur le serveur), sauf les lignes de l'IPAM en base.

### `AF_NETLINK` dans le service systemd (accord du 08/12)

- Ajouté à `RestrictAddressFamilies` de `mirador-agent` et de
  `mirador-collector` (scripts d'installation) : lecture des voisins IPv6
  (NDP). Sans lui, seul `/proc/net/arp` (IPv4) est lu, sans erreur.
- Risque : faible. `CapabilityBoundingSet` reste vide : sans
  `CAP_NET_ADMIN`, netlink ne sert qu'à lire (routes, interfaces,
  voisins : ce que `ip neigh` montre à tout utilisateur). Reste une
  surface d'attaque du noyau en plus, pour un agent déjà compromis.
- Machines déjà installées : effet seulement après avoir relancé le
  script d'installation (la mise à jour automatique ne réécrit pas le
  service), ou avec `systemctl edit` :
  `[Service]` / `RestrictAddressFamilies=AF_NETLINK` (s'ajoute à la liste).

### Retours du 08/12 après la 0.6.50 (proposé en 0.6.51)

- **Appareils inconnus pas nommés par UniFi** : l'IPAM ne lisait que les
  équipements UniFi (bornes, switchs, passerelles), et le collecteur
  n'envoyait pas l'IP des clients. Le collecteur envoie maintenant
  `mirador_unifi_client_info{name, mac, ip, site_name}` = 1 (un client
  connecté qui a une adresse, 1 000 au plus ; nom vide s'il n'en a pas) ;
  l'IPAM le lit avec la source « UniFi ». Coût : une série par client.
  Il faut mettre à jour le collecteur.
- **Page Santé** : la ligne « Contrôleur UniFi » montre le nombre
  d'équipements et de clients ; nouvelle ligne « Leazone (DHCP) »
  (étendues et baux lus).
- **Raison d'un échec Leazone** : le collecteur envoie
  `mirador_releve_erreur{motif}` (valeur : heure de l'échec) avec un motif
  d'une liste fermée (injoignable, refuse, dns, hors_lan,
  certificat_nom, certificat, empreinte, jeton, droits, http, reponse,
  secret, autre) ; jamais le texte de l'erreur ni le jeton. La carte
  affiche « Cause : … » en clair (cas du 08/12 : mauvais DNS → délai
  dépassé → « injoignable »).
- **Colonne « Envoi direct »** d'un équipement qui a son propre agent
  mirador (VM du contrôleur UniFi, serveur DHCP) : « agent » au lieu de
  « reçu » (ce sont les envois de l'agent, rien en double).
- **Page IPAM améliorée** (demande « améliorer la page de l'IPAM ») :
  - cartes cliquables : « Adresses vues », « Appareils inconnus » et
    « Conflits » ouvrent la liste de toutes les adresses, déjà filtrée ;
  - bloc « Sources » complet : agents, UniFi (équipements et clients),
    Leazone (étendues, baux, cause d'échec), voisins, scan ping, avec les
    chiffres ; « pas activé » / « pas réglé » sinon ;
  - tableau des sous-réseaux : colonnes VLAN, Plage DHCP et Inconnus (lien
    vers les inconnus du sous-réseau) ; regroupé par site quand il y en a
    plusieurs (« sans site » à la fin) ;
  - nouvelle vue `/ipam/subnet?p=toutes` : toutes les adresses gardées,
    tous sous-réseaux confondus, colonne « Réseau », filtres état
    (inconnues, conflits, pas vues), source et VLAN, avec pagination.
  - Coût : rien de plus en collecte ; la vue « toutes » relit les données
    déjà chargées pour la page (pas de requête SQL en plus par ligne). Le
    bloc Sources ajoute une requête VictoriaMetrics (Leazone).
  - **IP publiques faciles à trouver** (retour « on ne trouve pas
    facilement les IP publiques ») : 5e carte « Adresses publiques »
    (toutes, même dans un sous-réseau suivi), filtre « Type » (privées /
    publiques) dans la liste de toutes les adresses, étiquette « IP
    publique » dans la colonne Réseau (« hors sous-réseau » pour une
    adresse privée sans sous-réseau). Privée = RFC 1918, ULA, CGNAT ; le
    reste est public. L'ancienne page `p=publiques` reste valable.
  - Menaces : rien de nouveau ; mêmes droits (lecture pour tous les
    comptes, notes pour les administrateurs) ; filtres lus dans une liste
    fermée (source, type) ou comme nombre (VLAN).


## 164. IPAM : cluster Leazone (serveurs de secours), priorité des noms, nom saisi à la main (08/12, demande de l'utilisateur) **[À valider]**

Questions du 08/12 : « un nom présent dans UniFi et dans le DHCP, comment
cela se passe ? » et « comment est géré le cluster DHCP Leazone ? ».
Constat : le nom gardé était le dernier écrit (Leazone, lu après UniFi),
sans règle ; un seul serveur Leazone était lu (dhcp1), sans secours.
Réponses de l'utilisateur :
1. cluster : **liste de serveurs avec bascule** (choix B) ; pas
   d'adresse virtuelle ; même jeton sur les nœuds ;
2. nom : **alias saisi dans UniFi d'abord**, mais **réglable** ;
3. **nom saisi à la main** pour une adresse, **remplacé** si UniFi, le
   DHCP ou une autre source en donne un.

### Cluster Leazone : serveurs de secours

- Clé `leazone.secours` du réglage `collecteur` : liste de
  `{adresse, empreinte}` (3 au plus), mêmes contrôles que le principal
  (https, LAN seulement, empreinte SHA-256 facultative, pas de doublon).
  Même équipement (`instance`), même jeton, même intervalle.
- Chaque relevé : principal d'abord, puis les secours dans l'ordre ; le
  premier qui répond est gardé. Retour au principal tout seul, dès qu'il
  répond (pas d'état gardé entre deux relevés).
- Séries : `mirador_leazone_serveur` = rang du serveur lu (0 = principal,
  1 = premier secours) ; lu sur un secours, `mirador_releve_erreur{motif}`
  donne la cause de l'échec du principal (même liste fermée de motifs).
  Tous en échec : `up=0` et cause du principal, comme avant.
- Carte « Leazone (DHCP) » : champ « Serveurs de secours » (une ligne par
  serveur : adresse, puis empreinte si fait maison), proposé seulement si
  le collecteur annonce la capacité `leazone_secours`. Pastille « lu sur
  un secours » et message « Le principal ne répond pas … » avec la cause.
- Jeton redemandé si l'adresse, l'empreinte **ou la liste des secours**
  change (le jeton gardé ne part jamais vers une adresse nouvelle).
- Collecteur plus ancien : le serveur lui retire `leazone.secours` (il
  refuserait sinon toute sa configuration) ; il lit le principal seul.

### Priorité des noms

- Réglages › IPAM › « Noms » : `noms_priorite` = `unifi` (défaut) ou
  `dhcp`. Anciens réglages sans le champ : `unifi`.
- Le collecteur ajoute l'étiquette `alias` (`true` / `false`) à
  `mirador_unifi_client_info` : `true` si le nom est l'alias saisi dans le
  contrôleur, `false` si c'est le nom d'hôte vu par UniFi. Sans
  l'étiquette (collecteur plus ancien) : compté comme alias.
- Rang (le plus grand gagne), pour une même adresse **et** une même MAC :

| Origine du nom | `unifi` (défaut) | `dhcp` |
|---|---|---|
| Alias UniFi (client) ou nom d'un appareil UniFi | 3 | 2 |
| Nom du bail DHCP (Leazone) | 2 | 3 |
| Nom d'hôte vu par UniFi (client sans alias) | 1 | 1 |

- Calculé à chaque tour (5 min) : les noms déjà rangés changent au
  premier tour après la mise à jour. Adresse dont la source a disparu :
  elle garde son dernier nom.

### Nom saisi à la main

- Par adresse IP (comme les notes), rangé dans `ipam_notes` sous la clé
  `n:<adresse>` : pas de table ni de migration. 64 caractères au plus,
  une ligne, administrateurs seulement, audité (`ipam_nom`).
- Nom affiché : celui d'une source s'il y en a un, sinon le nom saisi.
  Remplacé, il reste rangé et s'affiche « (saisi : …) » à côté.
- Limite : le dernier nom trouvé reste en base même si la source n'en
  donne plus (comportement de l'IPAM depuis le § 158). Le nom saisi ne
  revient donc pas tout seul pour une adresse déjà nommée par une source ;
  il revient quand la ligne est effacée (historique).
- Un nom saisi rend l'appareil connu (pas d'alerte « appareil inconnu »).
- Interface : crayon « ✎ » dans la colonne Nom de la liste des adresses.
- Les **notes** ne changent pas : colonne à part, elles ne remplacent pas
  le nom. Un **sous-réseau** garde son nom saisi (la note du sous-réseau,
  qui passe devant le nom trouvé).

### Choix technique et coût

- Choix B plutôt qu'une lecture des deux nœuds (choix C) : les baux sont
  copiés entre les nœuds, lire les deux doublerait le coût pour rien.
- Bascule : aucun coût tant que le principal répond. Principal en panne :
  un essai de connexion perdu par relevé (10 s au plus d'attente si rien
  ne répond, aucune mémoire en plus), puis le relevé normal sur le
  secours.
- Choix du nom : une carte passagère par tour (adresse + MAC → meilleure
  vue), libérée à la fin du tour. Mesuré : 0,23 ms et 110 Ko passagers
  pour 3 600 vues ; relevé complet de l'étape 2 : 150 ms avant, 153 ms
  après (dans le bruit), toutes les 5 min.
- Étiquette `alias` : une étiquette de plus sur une série existante
  (1 000 clients au plus), aucune série en plus.
- Nom saisi : une jointure de plus (même table que les notes, clé
  primaire) à l'affichage et dans la recherche des inconnus. Mesuré :
  page principale 5,7 ms → 6,4 ms et 3,9 → 4,5 Mo passagers (grand parc,
  2 200 adresses), seulement quand la page est ouverte.

### Modèle de menaces

| Menace | Réponse |
|---|---|
| Jeton Leazone envoyé à un faux serveur de secours | Secours saisis par un administrateur (code 2FA) ; LAN seulement, https, empreinte possible par serveur ; jeton redemandé si la liste change ; pas de redirection ni de proxy |
| Bascule forcée vers un secours piégé (principal rendu injoignable) | Le secours est un serveur choisi par l'administrateur, mêmes contrôles TLS ; la bascule est visible (pastille, cause) |
| Nom saisi piégé (HTML, très long) | 64 caractères, une ligne, sans caractère de contrôle ; affiché échappé (gabarits) ; administrateurs seulement, audité |
| Nom UniFi ou DHCP piégé pour passer devant | Même règle qu'avant (texte nettoyé, 64 caractères) ; la priorité ne change que le nom affiché, aucun droit |
| Exécution à distance | Aucune : listes d'adresses vérifiées, aucune commande |

## 165. IPAM : sous-réseau (VLAN) créé à la main, et sa suppression (08/12, demande de l'utilisateur) **[À valider]**

Demande : « créer un VLAN pas détecté et pouvoir le supprimer ».

- Page IPAM, sous le tableau des sous-réseaux (administrateurs) :
  « + Ajouter un sous-réseau (VLAN) pas trouvé » : sous-réseau (CIDR,
  adresse du réseau), nom, VLAN (1 à 4094), site (facultatifs).
- Mêmes tailles qu'un sous-réseau trouvé : IPv4 /8 à /30, IPv6 /32 à
  /64 ; refusé s'il existe déjà (trouvé ou créé) ou si la limite de
  sous-réseaux est atteinte (`LimitesPour`, 4 par machine, 200 au moins).
- Rangé dans `ipam_reseaux` avec `manuel = 1` (migration 0048) : jamais
  effacé par le ménage de l'historique. Son nom est la **note du
  sous-réseau** (clé `r:`) : il passe devant le nom trouvé (agent ou
  étendue Leazone) ; le VLAN saisi est remplacé par celui d'une étendue
  Leazone s'il y en a une.
- Il se comporte comme les autres : adresses vues dedans comptées,
  voisins / baux / ping gardés (sous-réseau connu), il peut être coché
  pour le scan ping (utile pour un VLAN sans agent).
- Pastille « créé à la main » dans la liste et sur sa page ; bouton
  « Supprimer ce sous-réseau » sur sa page (confirmation). La suppression
  efface la ligne et son nom (note) ; les adresses vues restent (elles ont
  leur propre historique).
- Un sous-réseau **trouvé** par une source ne se supprime pas : il
  reviendrait au tour suivant. Un sous-réseau créé puis trouvé reste
  supprimable ; supprimé, il revient alors comme sous-réseau trouvé.
- Audit : `ipam_reseau_cree`, `ipam_reseau_supprime`.

### Coût

- Une ligne par sous-réseau créé ; rien de plus par tour (la colonne
  `manuel` n'est lue qu'à l'affichage et au ménage). Migration : une
  colonne ajoutée, instantanée.

### Modèle de menaces

| Menace | Réponse |
|---|---|
| Création en masse (remplir la base) | Administrateurs seulement (session + CSRF), limite `LimitesPour`, audité |
| Texte piégé (nom, site) | Une ligne, bornés (200 / 64 caractères), sans caractère de contrôle ; affichés échappés |
| Sous-réseau choisi pour lancer un scan ping hors du parc | Le scan garde ses propres règles : IPv4 /20 à /30, 4 096 adresses, refus des réseaux réservés, case à cocher par un administrateur, veto local `MIRADOR_SONDES=non` |
| Suppression d'un sous-réseau trouvé | Refusée (seulement `manuel = 1`) |
| Exécution à distance | Aucune |


## 166. IPAM : VLAN lus dans Leazone, même sans étendue DHCP (08/12, retour de l'utilisateur) **[À valider]**

Constat du 08/12 : les sous-réseaux 192.168.40/45/60/65/70 s'appelaient
« vlan40 de dhcp-2 », sans numéro de VLAN. Diagnostic (sortie de
l'API collée par l'utilisateur) : Leazone ne renvoie que 5 étendues DHCP
(15, 20, 25, 30, 50) ; les autres VLAN existent sur les interfaces du
serveur mais n'ont pas d'étendue. Choix de l'utilisateur : lire aussi les
VLAN de Leazone (option 3, plutôt qu'une saisie à la main).

### Contrat

- Source : `GET /api/v1/vlans` de Leazone (schéma `VlanOverview` de son
  `api/openapi.yaml`, lu en lecture seule le 08/12 ; aucun code copié) :
  numéro de VLAN, nom (étiquette, vide s'il n'en a pas) et interfaces du
  serveur qui le portent, avec leurs adresses en CIDR. Droit « read » :
  le jeton « readonly » actuel suffit.
- Collecteur : `mirador_dhcp_vlan_info{reseau, nom, vlan}` = 1, une série
  par VLAN et par réseau de ses interfaces (adresse ramenée au réseau :
  192.168.40.251/24 → 192.168.40.0/24). Écartés : lien local, boucle
  locale, adresse seule (/32, /128), VLAN hors 1 à 4094, réseau en double.
  Nom nettoyé, 64 caractères. Bornes : 4 094 VLAN, 32 adresses par
  interface. Un Leazone sans `/vlans` (404) : ignoré, étendues et baux
  toujours lus.
- Serveur (IPAM, source « Leazone ») :
  - l'**étendue DHCP passe devant** (nom, VLAN, plage) ; elle prend
    seulement le numéro du VLAN si elle n'en a pas ;
  - sinon, le sous-réseau prend le **numéro du VLAN** et son **nom** s'il
    en a un ; sans nom, le nom trouvé reste (« vlan40 de dhcp-2 ») ;
  - un VLAN sans agent dedans devient un sous-réseau (« VLAN 45 » s'il
    n'a pas de nom) ;
  - la note du sous-réseau passe toujours devant (comme avant).
- Bloc « Sources » de la page IPAM : « N réseau(x) de VLAN » sous la
  ligne Leazone.
- Il faut mettre à jour le **collecteur** (série nouvelle) et le serveur.
  Pour un nom, donner une étiquette au VLAN dans Leazone (page VLAN).

### Coût

- Collecteur : un GET de plus par relevé (5 min) ; analyse mesurée :
  0,19 ms et 68 Ko passagers pour 100 VLAN (étendues et baux : 1,4 ms).
  Une série par réseau de VLAN (une dizaine ici).
- Serveur : une requête VictoriaMetrics de plus par tour (5 min), une
  boucle sur quelques dizaines de lignes ; rien de gardé.

### Modèle de menaces

| Menace | Réponse |
|---|---|
| Faux serveur Leazone | Mêmes protections que les étendues (HTTPS, empreinte, LAN seulement, pas de redirection) |
| Réponse énorme ou piégée | Réponse limitée à 8 Mio, 4 094 VLAN, 32 adresses par interface ; réseaux relus et ramenés à leur forme canonique ; noms nettoyés, 64 caractères, affichés échappés |
| Faux VLAN pour remplir l'IPAM | Mêmes tailles qu'un sous-réseau trouvé (`ReseauGarde`), limite de sous-réseaux de l'IPAM ; il faut le jeton et le contrôle du serveur Leazone |
| Fuite du jeton | Inchangé : en-tête Authorization seulement, jamais dans une erreur, un motif ou un journal |

## 167. Application « impersonnelle » : défauts neutres, assistant, règles de base, installation simple, grands parcs (08/12, demande de l'utilisateur) **[À valider]**

But : que mirador serve au plus grand nombre, du homelab au parc
d'entreprise (~1 500 machines, une seule organisation, pas de
multi-clients), et plus seulement à l'installation d'origine.
Lots demandés : 1, 2, 3, 5, 6. Lot 4 (agent Windows, priorité de
l'utilisateur pour les plateformes) : étape à part, faite le 09/12 (§ 168).

### Lot 1 : valeurs par défaut neutres

- Fuseau par défaut = celui du serveur (`TZ`, sinon `/etc/localtime`,
  sinon UTC ; paquet `internal/heure`). Remplace « Europe/Paris » partout
  (interface, notifications, sourdines, fenêtre de mise à jour).
- Pays de la carte : vide (aucun pays mis en avant).
- Langue : français si le navigateur demande `fr`, anglais pour toute
  autre langue (avant : français par défaut).
- Exemples des scripts et du compose rendus génériques (`TZ: ${TZ:-UTC}`).
- **Installations existantes inchangées** : la migration 0049 fige les
  anciens défauts (fuseau Europe/Paris, pays FR, assistant déjà fait) si
  un compte existe déjà. Rien à faire chez l'utilisateur, sauf mettre
  `TZ=Europe/Paris` dans le `.env` pour les dates des journaux du serveur.

### Lot 2 : assistant de premier démarrage, modules masquables

- `/setup` (admin) : après la première connexion, tant qu'il n'est pas
  fait. Langue et fuseau, adresses (interface, agents), modules utilisés,
  IPAM, modèles d'alertes automatiques, suite (machine ou notifications).
  « Passer » le marque fait. Revoir : *Réglages › Interface*.
- Modules masquables (réglage `modules`, liste de ceux masqués) : Docker,
  bande passante, SNMP, UniFi, Leazone, Olvid. Masquer n'arrête rien et
  ne supprime rien : menus et sections cachés ; une section qui a déjà
  une configuration reste affichée.
- Mode **ombre** gardé par défaut (sûreté : pas d'envoi sans canal
  vérifié) ; l'assistant l'explique.

### Lot 3 : règles de base, webhooks, IPAM sans Leazone

- Règle « machine muette » posée pour toute installation (comme les autres
  règles mirador : une fois, sans écraser une règle du même nom).
- Webhooks prêts : **Microsoft Teams** (carte adaptative, Workflows) et
  **Pushover** (formulaire, priorité selon la gravité). Discord, Slack,
  Mattermost, Gotify, Matrix existaient.
- IPAM sans Leazone : l'agent lit les **baux DHCP** de la machine
  (dnsmasq, Pi-hole, ISC dhcpd, Kea), chemins fixes, et produit la même
  série que Leazone (`mirador_dhcp_bail_info`). Capacité `ipam_dhcp` :
  la clé est retirée pour les anciens agents. Activé avec l'IPAM et sa
  source DHCP.

### Lot 5 : installation simple, documentation, deux distributions

- **HTTPS intégré** (facultatif) : `MIRADOR_TLS_AUTO=nom[,nom]` obtient et
  renouvelle le certificat (ACME, défi TLS-ALPN-01 sur le port 443 ;
  Let's Encrypt par défaut, `MIRADOR_TLS_AUTO_ACME` pour une autorité
  interne d'entreprise, `MIRADOR_TLS_AUTO_EMAIL` en contact). Bibliothèque
  `golang.org/x/crypto/acme/autocert` (BSD, déjà dépendance via
  x/crypto : aucune dépendance nouvelle). Exclusif des fichiers
  `MIRADOR_TLS_CERTIFICAT`/`_CLE`. Comptes et certificats dans
  `MIRADOR_DONNEES/acme` (0700). Échec d'obtention : avertissement dans le
  journal (une fois par minute).
- Contrôle de santé (`-sante`) en HTTPS quand le TLS est fait par le
  serveur (avant : le healthcheck Docker échouait avec des certificats en
  fichiers).
- `deploy/demarrage-rapide/` : compose seul (HTTPS intégré, ports 443 et
  9440) et `avec-caddy/` (deux noms, aucun port publié par mirador).
  Mémoire et CPU réglables dans `.env` pour les grands parcs.
- Documentation : README anglais (par défaut) et français, démarrage
  rapide, proxy inverse (Caddy, Traefik, nginx, Pangolin), deux
  distributions. Guides propres à l'installation d'origine déplacés dans
  `docs/migration/` (installation en parallèle, bascules, essai Olvid).
- **Deux distributions** :
  1. officielle : image `ghcr.io/prohand/mirador-server`, binaires signés
     par la CI du projet ; la CI joint désormais la **clé publique**
     (`mirador-cle-publique.txt`) à chaque Release ; son empreinte est à
     publier dans le README par le mainteneur (canal indépendant) ;
  2. la sienne : fork avec ses propres secrets de signature (la CI publie
     sous son propre compte, `GITHUB_REPOSITORY_OWNER`), ou sans GitHub
     (`docker build`, `make agent`, `mirador-release signer`, publication à
     la main). Le dépôt des versions est déjà un réglage de l'interface.

### Lot 6 : grands parcs

- Mesures 200, 500 et 1 500 agents simulés (600 séries / 30 s + logs),
  0 erreur : RAM ~1,4 Mo par agent (2,2 Go à 1 500), CPU 32 % d'un cœur à
  1 500, ~39 Go écrits par jour à 1 500. Tableau : `PROGRES.md`.
- Le serveur ajustait déjà ses plafonds au parc (SPEC § 141). Ajout :
  tailles conseillées du conteneur par palier (README, `.env.exemple` ;
  mémoire, GOMEMLIMIT et CPU réglables dans `.env` du démarrage rapide).
- Test de charge : plafond mémoire réglable (`GOMEMLIMIT_SERVEUR`) et
  redémarrage du serveur après création des jetons (plafonds de N
  machines tout de suite, comme en production après 5 min).

### Coût (RAM / CPU / disque)

| Ajout | Coût |
|---|---|
| Fuseau du serveur, langue | aucun (lu au démarrage) |
| Assistant, modules | une ligne de réglage ; un `map` de 6 entrées par page |
| Règle machine muette | une règle de plus (évaluée toutes les 30 s, une série par machine) |
| Teams, Pushover | rien hors envoi |
| Baux DHCP (agent, si activé) | relu toutes les 5 min : 4 096 baux ISC = 7,7 ms et ~7 Mo passagers ; dnsmasq 2,2 ms ; rien gardé hors les séries |
| HTTPS intégré | certificats en mémoire (quelques Ko), renouvellement en tâche de fond ; poignée de main TLS 1.3 par connexion (les agents gardent leurs connexions) |

### Modèle de menaces

| Menace | Réponse |
|---|---|
| Installation neuve exposée avant le premier compte | Inchangé : jeton à usage unique dans le journal, 2FA obligatoire, assistant réservé aux admins |
| Assistant détourné pour changer l'adresse d'ingestion | Admin seulement, code 2FA demandé si l'adresse change, audit |
| Masquer un module pour cacher une activité | Masquer ne coupe ni la collecte ni les alertes ; changement audité |
| Fichier de baux piégé (agent) | Chemins fixes (aucun chemin reçu du serveur), 8 Mio lus au plus, 4 096 baux, adresses et MAC vérifiées, noms nettoyés (64 caractères) ; fuzzing |
| Webhook Teams/Pushover vers une autre adresse | Adresse vérifiée (HTTPS, chemin attendu pour Pushover), secret au format attendu, chiffré au repos ; protection SSRF existante des webhooks |
| Abus du TLS automatique (demandes de certificats pour n'importe quel nom) | Liste blanche des noms ; un nom inconnu est refusé sans demande à l'autorité ; 10 noms au plus |
| Annuaire ACME malveillant | Réglé seulement dans le fichier de démarrage (root sur l'hôte), HTTPS obligatoire, sans identifiants dans l'adresse |
| Vol des clés TLS | Dossier `acme` 0700 dans le volume des données (déjà sensible), utilisateur 65532 |
| Interface exposée sans proxy (HTTPS intégré) | Adresse du client = adresse de connexion (pas d'en-tête cru) ; verrouillage, CSP, 2FA inchangés |
| Contrôle de santé sans vérification du certificat | Boucle locale seulement, aucun secret envoyé, seul le code lu |
| Fausse clé publique « officielle » | Empreinte à vérifier par un canal indépendant (README) ; une installation ne croit que les clés collées dans son interface |

## 168. Agent Windows (09/12, demande de l'utilisateur : lot 4 de § 167) **[À valider]**

But : superviser aussi les machines Windows (serveurs et postes), avec le
même serveur, les mêmes tableaux et les mêmes règles. Même agent (un seul
code Go), compilé pour Windows ; les parties propres à Linux sont isolées
par des étiquettes de compilation (`//go:build linux`, fichiers `_windows.go`).

### Choix

| Sujet | Choix | Pourquoi (coût, sécurité) |
|---|---|---|
| Langage, dépendances | Go, `golang.org/x/sys/windows` (déjà présent, BSD) ; aucune nouvelle dépendance | Binaire statique (~8 Mo), pas de cgo, pas de WMI (WMI : COM, plus lent, ~10 Mo de RAM en plus) |
| Mesures | API Win32 en lecture : `NtQuerySystemInformation` (CPU), `GlobalMemoryStatusEx`, `GetDiskFreeSpaceEx` + `IOCTL_DISK_PERFORMANCE`, `GetIfTable2Ex`, `RtlGetVersion` + registre, `EnumServicesStatusEx` | Aucun compteur de performance (PDH) : pas de DLL lourde, pas de droits d'administrateur |
| Noms de métriques | Ceux de Linux (`node_*`), plus `windows_service_running` et `windows_memory_commit_*` | Tableaux, règles de base et alertes servent aux deux ; une seule série par service (pas une par état comme windows_exporter : ÷ 7 séries) |
| Services | 1 série par service (≤ 2 000), configuration relue toutes les heures ; services « par utilisateur » (`_1a2b3`) regroupés | Coût constant ; noms bornés (pas d'explosion de séries) |
| Journaux | *System* et *Application* via `wevtapi.dll` (EvtQuery toutes les 5 s, numéro d'événement mémorisé) ; niveaux 0-4 ; *Security* non lu | Pas de programme externe ; reprise après arrêt (12 h au plus, comme journald) ; même traitement (masquage, débit, bruit) que journald |
| Service | `golang.org/x/sys/windows/svc` ; compte virtuel `NT SERVICE\mirador-agent` ; démarrage automatique différé ; relance 10 s / 30 s / 60 s | Pas de mot de passe, pas de droit d'administrateur ; configuration changée : relance dans le même processus (pas d'`exec` sous Windows) |
| Fichiers | `C:\Program Files\mirador-agent` (binaire) ; `C:\ProgramData\mirador-agent` (configuration, service en lecture) et `\donnees` (token, état, tampon, `agent.log` 4 Mio × 2 ; service en modification) ; droits posés par l'agent (`-service installer`, SDDL, héritage coupé) | Le service ne peut changer ni son binaire ni sa configuration |
| Installation | `mirador-agent-install.ps1` (PowerShell 5.1, servi par le serveur, `/api/agent/v1/install/windows`) ; binaire `…/install/binary?arch=…&systeme=windows`, avec le jeton ; empreinte SHA-256 comparée, option `-Sha256` | Même parcours que Linux (une commande, jeton à usage unique dans un en-tête) |
| Binaires | Embarqués dans l'image du serveur (+16,5 Mo : amd64 + arm64) et joints aux Releases | Installation sans accès à GitHub |
| Mises à jour automatiques | **Pas en v1** (relancer le script) | Remplacer l'exécutable d'un service en marche + retour arrière : à faire à part |
| Capacités annoncées | `surveillance`, `checks`, `verifier` | Le serveur n'envoie pas les réglages sans objet (Proxmox, IPAM, direct, éléments) |
| Empreinte de la machine | `MachineGuid` (registre) au lieu de `/etc/machine-id` | Lien token ↔ machine conservé |
| Modèle de surveillance | `windows.json` (détection `node_uname_info{sysname="Windows"}`) ; `linux.json` limité à `sysname="Linux"` | Les règles Linux (systemd, swap, inodes…) ne s'appliquent plus aux machines Windows |

Pas sous Windows en v1 : charge, swap, températures, SMART, pare-feu,
certificats, Docker, processus, ports ouverts, Proxmox, IPAM, relevé en
direct, assistant root, veille (OOM, systemd), mises à jour automatiques.

### Modèle de menaces

| Menace | Parade |
|---|---|
| Binaire piégé servi par un serveur compromis | **Écart avec Linux** : pas de signature Ed25519 vérifiable par PowerShell 5.1, pas d'Authenticode. Empreinte SHA-256 du serveur (même connexion HTTPS) ; `-Binaire` + `-Sha256` avec `SHA256SUMS` de la Release pour un contrôle indépendant du serveur. Documenté (docs/windows.md) |
| Jeton intercepté ou visible | En-tête `Authorization`, jamais dans l'adresse ; `$env:MIRADOR_JETON` possible (hors historique) ; usage unique, expire |
| Élévation par le service | Compte virtuel sans droits d'administrateur ; binaire et `agent.conf` non modifiables par lui |
| Lecture du token par un utilisateur local | `donnees\` : SYSTEM, Administrateurs et le service seulement (DACL protégée) ; l'agent refuse un token lisible par Tout le monde / Utilisateurs / Utilisateurs authentifiés (lecture de la DACL : les droits Unix rendus par Go sont fictifs sous Windows) |
| Exécution d'ordres à distance | Inchangé : aucune commande, configuration distante typée ; `-service` est une action locale de l'administrateur |
| Journaux d'événements : données sensibles | Masquage identique à journald (mots de passe, tokens, clés, cartes) ; journal *Security* non lu |
| Explosion de séries ou de mémoire | Services ≤ 2 000, textes bornés (128 car.), message ≤ 16 Kio, 5 000 événements par journal et par tour, 256 sources gardées ouvertes |
| Faux serveur pendant l'installation | HTTPS obligatoire (`https://` exigé), validation du certificat par Windows ; aucune option pour la désactiver |

### Limites connues

- TLS 1.3 seul par défaut quand mirador gère lui-même le HTTPS : PowerShell
  sous Windows Server 2016/2019 et Windows 10 ne peut pas télécharger
  (l'agent lui-même, en Go, n'est pas concerné). Solutions : option
  `MIRADOR_TLS_12=oui` (ci-dessous), proxy inverse avec TLS 1.2, ou
  `-Binaire` + `-Sha256` (message clair du script).
- Un seul groupe de processeurs (≤ 64 processeurs logiques).
- Pas d'essai sur un vrai Windows dans l'environnement de développement :
  tests des calculs sous Linux, et tâche CI `windows` (runner Windows
  réel) : collecteurs, journaux d'événements, installation du service par
  le script, désinstallation, mesure RAM / CPU.

### Mesure (CI Windows Server 2025, 09/12)

- Agent au premier plan, 2 min 30 de collecte, serveur injoignable (envois
  en échec, mise en tampon) : RAM 17,2 Mo en moyenne, 18,1 Mo au pic ;
  CPU 0,04 % d'un cœur. Objectifs (< 30 Mio, < 1 %) tenus.
- Un tour de collecte : 2,2 ms, 26 Ko alloués (≈ 690 séries).

### Option `MIRADOR_TLS_12` (09/12, demande de l'utilisateur)

- `server.conf` : `MIRADOR_TLS_12=oui` (défaut : non) ; refusée si le TLS
  n'est pas fait par mirador (derrière un proxy, le proxy choisit).
- Effet : version minimale TLS 1.2 sur les deux écoutes ; suites TLS 1.2
  limitées à ECDHE (ECDSA ou RSA) + AES-GCM ou ChaCha20-Poly1305 ;
  TLS 1.3 négocié dès que le client le connaît (Go le préfère toujours).
  Celles de Windows Server 2016/2019 et Windows 10 y sont.
- Coût : nul (aucune mémoire ni calcul en plus ; poignée de main TLS 1.2
  à peine plus longue).
- Menaces : pas de suite sans confidentialité persistante, pas de CBC, pas
  de TLS 1.0/1.1 (testé : `TestOptionTLS12`, vraies poignées de main) ;
  risque restant : TLS 1.2 bien configuré, accepté par les référentiels
  actuels (ANSSI, NIST SP 800-52r2).

## 169. Application « impersonnelle », suite : toutes distributions, armv7, deux langues, autorité interne (09/12, demande de l'utilisateur) **[À valider]**

Demande : « Fait tout sauf 10 » (liste d'améliorations proposée le 09/12 ;
le point 10, connexion unique OIDC, est écarté). Le MSI Windows (point 9)
est au § 170.

### Choix

| Sujet | Choix | Pourquoi (coût, sécurité) |
|---|---|---|
| Distributions | Toute distribution Linux **avec systemd** (Debian, Ubuntu, RHEL, Rocky, Alma, Fedora, openSUSE…) ; le script vérifie systemd, `useradd`, `runuser`, `install`, `sha256sum`, pas le nom de la distribution | L'agent est un binaire statique : seul le service (systemd) dépend du système |
| Mises à jour en attente | `apt` (inchangé), `dnf` 4 et 5, `zypper`, choisis selon ce qui est installé ; lancés **sans root**, sur le cache local (`-C`, `--no-refresh`) ; mêmes séries `apt_*` | Aucun accès réseau ni verrou de paquets par l'agent ; dnf a besoin d'un `HOME` (dossier d'état `paquets/`) et d'un `/var/tmp` privé (`PrivateTmp=yes`) |
| Redémarrage requis (dnf/zypper) | Noyau le plus récent de `/lib/modules` ≠ noyau en marche | Lecture de dossiers, sans programme externe |
| Plafond mémoire | `MemoryMax=300M` si dnf 5 ou zypper est présent (sinon 150M inchangé) | dnf 5 : 149 Mo au pic, zypper : 160 Mo, toutes les 6 h, compté dans l'unité de l'agent |
| SELinux | Dossiers des binaires étiquetés `bin_t` (`semanage fcontext`, sinon `chcon`) ; retiré à la désinstallation | Sans cela, systemd refuse de lancer un binaire de `/var/lib` sous SELinux « enforcing » |
| Mode par défaut | `mirador-server` (jeton) ; l'ancien mode direct (nginx/Alloy, VictoriaMetrics) derrière `--direct` ; une installation directe existante le reste | L'utilisateur nouveau n'a que mirador-server |
| ARMv7 32 bits | `GOARCH=arm GOARM=7`, nom d'architecture `arm` partout (script, serveur, signature, Releases) ; agent et collecteur, Linux seulement | Raspberry Pi 2/3/4 en système 32 bits ; image du serveur +~14 Mo |
| Langue des scripts | Français si `LC_ALL` / `LC_MESSAGES` / `LANG` (Linux) ou la langue de Windows commence par `fr`, anglais sinon ; `--langue fr|en`, `-Langue` | Aucun coût ; fichiers écrits et valeurs d'option inchangés |
| Documentation anglaise | `docs/en/` complétée (aide, administration, sauvegarde, interface, traduction) | — |
| Fuseaux horaires | Liste IANA complète (418, de `zone.tab`), UTC en tête | Liste figée dans le code (pas de lecture de `/usr/share/zoneinfo`, absent de l'image) |
| Certificat syslog | Plus de fournisseur DNS par défaut (deSEC était celui de l'utilisateur) : à choisir ; une ancienne configuration avec un jeton deSEC le garde | Neutre pour tout le monde, sans rien casser |
| Autorité interne (`MIRADOR_CA`) | Fichier PEM (`--ca`, `-Ca`) copié dans `/etc/mirador-agent/ca.pem` ; ses autorités **s'ajoutent** à celles du système ; seuls des certificats d'autorité (CA) sont acceptés ; 1 Mio au plus | Serveur derrière une PKI d'entreprise sans toucher au magasin du système ; +208 Kio de RAM (copie du magasin) |

### Modèle de menaces

| Menace | Parade |
|---|---|
| dnf / zypper lancés par l'agent modifient le système | Sans root (utilisateur `mirador-agent`), en lecture du cache (`-C`, `--no-refresh`) ; bac à sable systemd inchangé (`ProtectSystem=strict`, aucune capacité) |
| Sortie de dnf / zypper piégée | Lecture bornée, noms et versions filtrés comme pour apt ; zypper en XML (`encoding/xml`, pas d'entité externe en Go) |
| Autorité interne malveillante ajoutée | Choisie par l'administrateur de la machine (fichier root, 0644) ; certificats non-CA refusés ; le magasin du système reste en place (pas de remplacement) |
| Étiquette SELinux trop large | `bin_t` sur les seuls dossiers des binaires de l'agent ; retirée à la désinstallation |
| Script lancé dans une langue inattendue | Seuls les messages changent ; contrôles, codes de sortie et fichiers identiques (tests Go des scripts inchangés) |

### Limites connues

- Systèmes sans systemd (Alpine/OpenRC, conteneurs) : refusés par le script.
- dnf 4 sur une machine sans cache local (jamais de `dnf makecache`) :
  aucune mise à jour connue, l'agent le signale (`apt_check_ok=0`).
- Essais réels faits ici (conteneurs avec systemd) : Rocky 9 (dnf 4),
  Fedora (dnf 5, collecte seulement), openSUSE Leap 16 (zypper), Debian 12 ;
  ARMv7 : tests de l'agent et du collecteur sous qemu. À valider chez
  l'utilisateur : RHEL/Rocky avec SELinux « enforcing », Raspberry Pi 32 bits.

### Mesures (09/12)

| Outil | Mémoire au pic | Durée | Fréquence |
|---|---|---|---|
| dnf 4 (Rocky 9) | 82 Mo | 0,3 s | toutes les 6 h |
| dnf 5 (Fedora) | 149 Mo | 0,7 s | toutes les 6 h |
| zypper (Leap 16) | 160 Mo | 1,9 s | toutes les 6 h |

Le reste du temps, l'agent est inchangé (pas de processus en plus).

## 170. Paquet MSI Windows et jeton de déploiement (09/12, demande de l'utilisateur : point 9 de § 169) **[À valider]**

But : installer l'agent Windows sur beaucoup de postes à la fois, par GPO,
Intune ou tout outil qui lance `msiexec`, sans script PowerShell ni jeton
différent par machine.

### Choix

| Sujet | Choix | Pourquoi (coût, sécurité) |
|---|---|---|
| Jeton de déploiement | Un jeton pour **N machines** (2 à 10 000), valable 30 jours au plus, agents seulement, sans nom imposé (chaque machine garde son nom d'hôte) ; *Machines › Ajouter*, option « Machines », ou `mirador-server jeton -machines N` | Une seule valeur à mettre dans la GPO ; chaque machine reste **en attente d'approbation** (approbation groupée possible) |
| En base | Colonnes `utilisations_max` et `parent_id` (migration 0050) ; chaque machine a sa ligne « fille » (empreinte de jeton + identifiant de l'installation), qui suit ensuite les règles d'un jeton à usage unique | Aucune nouvelle règle de sécurité à écrire : celles de l'usage unique s'appliquent ; une requête indexée de plus par demande |
| Identifiant de la demande | Gardé sur disque (`donnees\jeton.id`, `/var/lib/mirador-agent/jeton.id`), effacé une fois le token reçu | Un poste qui redémarre en attendant l'approbation reste reconnu (il était refusé avant : identifiant tiré à chaque démarrage) |
| Paquet | MSI x64 construit **sous Linux** par `wixl` + `msibuild` (msitools, LGPL) : `deploy/agent/mirador-agent.wxs`, `construire-msi.sh` ; dans l'image du serveur, les Releases, `make msi` | Pas de Windows ni de WiX pour construire ; +7,1 Mo dans l'image ; arm64 : non (wixl ne le fait pas : script PowerShell) |
| Ce que fait le MSI | Copie `mirador-agent.exe` dans `Program Files`, puis lance (en SYSTEM) `mirador-agent.exe -msi …` : même travail que le script PowerShell (dossiers et droits, service, `agent.conf`, jeton, vérification, démarrage) | Une seule logique, en Go, testée ; échec : installation annulée |
| Propriétés | `SERVEUR`, `JETON`, `NOM`, `SITE`, `ENV`, `CA`, `SANSLOGS=1`, `SANSMETRIQUES=1` | Intune et `msiexec /qn` |
| GPO | Sans propriété : réglages lus dans `mirador-deploiement.conf`, posé à côté du MSI (même partage) ; affiché par l'interface | Une GPO d'installation de logiciel ne passe pas de propriétés |
| Mise à jour, réparation | Nouvelle version du MSI sans propriété : configuration gardée ; même version : remplace l'ancienne (`AllowSameVersionUpgrades`) | Pas de produit en double dans « Programmes » |
| Retrait | Service arrêté et supprimé, programme retiré ; configuration et état gardés dans `ProgramData` | Comme `-Desinstaller` sans `-Purger` |
| Téléchargement | *Machines › Ajouter* (administrateurs, `/machines/msi`) ou `…/install/binary?arch=amd64&systeme=windows&format=msi` avec le jeton | Le MSI ne contient aucun secret |

### Modèle de menaces

| Menace | Parade |
|---|---|
| Jeton de déploiement volé (partage GPO lisible par les ordinateurs du domaine) | Chaque machine reste **en attente** : rien n'est envoyé ni reçu avant l'approbation ; nombre de machines et durée bornés ; jeton visible seulement dans l'interface, à sa création |
| Inondation de demandes avec un jeton volé | Places limitées (N) ; limites par adresse inchangées (1/s, rafale 20 ; 10 échecs) ; demandes refusées sans créer de place |
| Jeton dans les journaux | `MsiHiddenProperties=JETON` et action marquée `HideTarget` (ligne de commande jamais écrite dans le journal de msiexec) ; vérifié par la CI |
| Une installation suit la demande d'une autre | Ligne fille par identifiant aléatoire (128 bits) ; comparaison à temps constant inchangée |
| MSI piégé | **Non signé (Authenticode)**, comme l'exécutable : empreinte dans `SHA256SUMS` de la Release ; à télécharger depuis l'interface (HTTPS) ou la Release |
| Élévation par l'action du MSI | Action `-msi` locale, lancée par Windows Installer en SYSTEM ; mêmes contrôles que le script ; le service tourne ensuite sous son compte virtuel sans droits |
| Exécution d'ordres à distance | Inchangé : `-msi` n'est jamais demandé par le serveur |

### Limites connues

- MSI non signé : SmartScreen peut avertir à l'ouverture manuelle (pas
  avec GPO, Intune ou `msiexec /qn`).
- Grands parcs derrière une seule adresse (NAT) : 20 demandes d'affilée
  puis 1 par seconde ; l'agent réessaie (30 s à 5 min), aucune perte.
- Pas de mise à jour automatique sous Windows (§ 168) : déployer la
  nouvelle version du MSI.
- wixl place parfois une action « Before=InstallFinalize » hors de la
  transaction (erreur 2762 vue en CI) : `construire-msi.sh` fixe les numéros
  de séquence (Retirer 3450, Configurer 6500) et refuse un MSI mal ordonné.
- Sous MSYS2 (CI Windows), msibuild ne réécrit pas le MSI, sans erreur : le
  script y passe les mêmes requêtes SQL à Windows Installer (COM).

### Mesures (09/12)

- Construction du MSI : < 1 s ; taille 7,1 Mo (agent 12,8 Mo compressé).
- Serveur : une requête indexée de plus par demande d'enrôlement ; aucune
  mémoire en plus.
- Agent : inchangé (l'action `-msi` ne tourne qu'à l'installation).

## 171. « Accepter TLS 1.2 » réglable dans l'interface (09/12, demande de l'utilisateur) **[À valider]**

- **Où** : Sécurité › Accès › « Accepter TLS 1.2 (anciens Windows) ».
  Rangée avec les autres réglages de sécurité (`console.securite`, champ
  `tls12`), donc dans l'export / import de la configuration et l'audit
  (avant / après).
- **Appliqué sans redémarrage** : les deux écoutes HTTPS gardent une seule
  configuration TLS (TLS 1.2 minimum, suites de § 168 seulement) et
  décident à chaque connexion (`GetConfigForClient`) : si TLS 1.2 n'est pas
  permis, un client qui ne propose pas TLS 1.3 est refusé (même effet que
  « TLS 1.3 minimum »). Un client qui propose TLS 1.3 l'obtient toujours.
  Les certificats (fichiers ou ACME) ne changent pas.
- **Priorité** : `MIRADOR_TLS_12=oui` (server.conf) OU la case. Si
  server.conf l'impose, la case est cochée et grisée (la valeur enregistrée
  est gardée). Derrière un proxy inverse (TLS non fait par mirador), la
  case est grisée : c'est le proxy qui choisit.
- **Coût** : une lecture d'un pointeur atomique et un parcours d'une liste
  de 2 à 4 versions par poignée de main : nul en mémoire et en CPU.
- **Menaces** :
  - un administrateur peut ouvrir TLS 1.2 : action sensible, code 2FA
    demandé (comme tous les réglages de sécurité), tracée dans l'audit ;
    risque limité aux suites ECDHE + AEAD (aucun TLS 1.0/1.1, aucun CBC) ;
  - déclassement forcé par un attaquant réseau : impossible pour un client
    TLS 1.3 (sentinelle anti-déclassement de TLS 1.3, la négociation reste
    celle de Go) ; testé par vraies poignées de main
    (`TestReglageTLS12AChaud`, bascule dans les deux sens) ;
  - case changée en base par quelqu'un qui a déjà la base : il a déjà tout ;
    relue chaque minute comme les autres réglages de sécurité.

## 172. « Adresse utilisée » par chaque machine et bandeau « autre adresse » (09/12, demande de l'utilisateur) **[À valider]**

Besoin : après un changement d'adresse du serveur, savoir quelles machines
appellent encore l'ancienne (cas du 09/12 : un collecteur oublié restait
muet, sans que l'interface dise pourquoi).

- **Ce qui est noté** : à chaque requête acceptée d'un agent ou d'un
  collecteur, l'en-tête `Host` de la requête (adresse du serveur appelée,
  transmise telle quelle par le proxy), en minuscules, sans « :443 ».
  Gardé en mémoire avec l'heure et l'IP déjà notées, écrit en base une fois
  par minute dans la même requête `UPDATE` (colonne `machines.adresse_vue`,
  migration 0051). Une forme inattendue (caractère hors nom d'hôte, IPv6
  entre crochets et port) n'est pas gardée : la valeur précédente reste.
- **Affichage** : colonne « Adresse utilisée » (page Machines, présentation
  Tableau), ligne dans la fiche de la machine, colonne `ADRESSE APPELÉE` de
  `mirador-server machines`.
- **Comparaison** : si l'adresse d'ingestion est réglée (Réglages ›
  Interface), une machine qui appelle un autre nom porte la pastille
  « autre adresse » et un bandeau orange en haut de Machines la liste (10
  noms au plus, puis « et N autres »), avec un lien vers la procédure
  (docs/agents.md#changer-adresse). **Pas compté comme problème** ni comme
  alerte : un nom interne au réseau local (agents du LAN qui appellent
  `mirador.lan`) peut être voulu ; une notification à chaque passage serait
  du bruit. Une machine restée sur une adresse qui ne mène plus à mirador
  devient muette : l'alerte AgentMuet existante prévient, et la colonne
  montre alors la dernière adresse utilisée.
- **Coût** : mesuré 0,5 µs et 0 allocation par requête (lecture de l'en-tête
  et expression régulière) ; une colonne de plus dans l'écriture groupée
  d'une minute ; ~30 octets par machine en base. Nul en pratique.
- **Menaces** :
  - un agent (token valable) envoie un `Host` choisi : il ne change que sa
    propre ligne ; la forme est restreinte (lettres, chiffres, `.-:[]`,
    253 caractères au plus) : ni balise ni caractère de contrôle, et le
    gabarit échappe de toute façon ;
  - requête sans token valable : rien n'est noté (la notation suit la
    vérification du token) ;
  - fuite d'information : la colonne montre un nom que l'administrateur a
    lui-même configuré ; visible des comptes qui voient déjà les machines.

## 173. Revue de sécurité du 09/12 (demande de l'utilisateur) **[À valider]**

Relecture de tout ce qui a changé depuis 0.6.37 (0.7.0, 0.7.1, § 172) :
serveur d'un côté, agents et installeurs de l'autre. Constats vérifiés un à
un avant correction.

| Gravité | Constat | Correction |
|---|---|---|
| Élevée | MSI : une **réparation** (`msiexec /i {ProductCode} REINSTALL=ALL SERVEUR=…`), permise à un utilisateur sans droits d'administrateur, réécrivait `agent.conf` : l'agent (et son token) partait vers un autre serveur | action `Configurer` seulement à l'installation et aux mises à jour (`NOT Installed`), `ARPNOREPAIR=1` ; essai de réparation dans la CI Windows |
| Moyenne | Adresse d'ingestion : `url.Parse` accepte `$( ) ; ' "` dans un nom d'hôte ; l'adresse est recopiée dans les commandes d'installation collées **en root** (bash, PowerShell, msiexec) : un compte admin (ou un import de configuration) pouvait y glisser une commande | nom d'hôte limité à lettres, chiffres, `.`, `-`, port numérique (même règle que § 172) ; une ancienne valeur refusée est oubliée sans perdre les autres réglages |
| Moyenne | Jeton d'enrôlement (surtout de déploiement : 30 jours, jusqu'à 10 000 machines) **impossible à révoquer** | *Ajouter une machine › Jetons en cours › Révoquer* (code 2FA, audit), `mirador-server jetons` / `revoquer-jeton` |
| Moyenne | « Approuver les N » approuvait aussi les demandes arrivées **après** l'affichage ; rien ne montrait qu'une demande venait d'un jeton de déploiement | le formulaire porte le plus grand numéro affiché, seules celles-là sont approuvées ; mention « jeton de déploiement » sur chaque demande |
| Moyenne | Windows : `C:\ProgramData\mirador-agent` créé d'avance par un utilisateur : il en restait propriétaire (droit de changer les droits, donc de remplacer `agent.conf` ou lire le token) | à l'installation, un dossier ou un fichier dont le propriétaire n'est ni SYSTEM, ni Administrateurs, ni TrustedInstaller, ni le compte du service, ou un point de jonction, fait mettre le dossier de côté (`.suspect-…`) ; le journal du MSI ne crée plus ce dossier ; essai dans la CI Windows |
| Faible | Assistant de démarrage rejoué : coupait l'application automatique des alertes sans code 2FA (Règles › Modèles le demande) | code 2FA ou mode administration exigé, vérifié avant toute écriture |
| Faible | Scan ping de l'IPAM : un serveur compromis pouvait faire pinguer des adresses publiques depuis le LAN | réseaux privés et 100.64.0.0/10 seulement (collecteur), réseau public jamais envoyé (serveur) |
| Faible | Playbook : adresse vérifiée par `[^/?#]+` (espaces, `$`, `@` admis) | même règle stricte que les scripts |

**Pas corrigé (noté)** :
- Windows, mise à jour par le script PowerShell : le binaire téléchargé
  n'est vérifié que par l'empreinte envoyée par le même serveur (écart
  connu avec Linux, § 168). Piste : faire vérifier le manifeste signé par
  l'agent déjà installé.
- Playbook, partie Windows avec autorité interne : le certificat de la
  nouvelle adresse n'est pas validé par le contrôle préalable (l'agent, lui,
  le valide : au pire perte de supervision, jamais de fuite du token).
- Jeton visible dans la ligne de commande `msiexec` (audit 4688, EDR) ou
  la journalisation PowerShell : documenté, révocable désormais.
- Journal Application de Windows : tout utilisateur local peut y écrire
  (comme `logger` sous Linux).

**Vérifié sain** : course sur les jetons de déploiement (40 demandes
simultanées pour 3 places : 3 machines), points d'installation (aucune
donnée de la requête dans les scripts), TLS 1.2 à chaud, CSRF, gabarits,
configuration distante de l'agent (champs typés, ni chemin ni commande),
Leazone, écoutes du collecteur, service Windows (compte virtuel, DLL de
System32), script Linux (signature vérifiée avant lancement).

**Coût** : nul à l'exécution (contrôles faits à l'installation ou à
l'enregistrement d'un réglage ; une requête de plus sur la page Ajouter).

## 174. Proxy HTTP(S) sortant, réglable dans l'interface (09/12, demande de l'utilisateur) **[À valider]**

Besoin : des machines qui ne sortent vers Internet que par un proxy
d'entreprise ; et (demande du même jour) « le maximum de choses
configurable dans l'interface web ».

- **Agent et collecteur** : clé `MIRADOR_PROXY` du fichier local :
  `http://`, `https://` ou `socks5://hôte:port` (identifiant facultatif),
  `direct` (jamais de proxy), vide (variables `HTTPS_PROXY` / `NO_PROXY`,
  comme avant). Elle sert à **tous** les échanges avec mirador-server
  (enrôlement, envoi, configuration, mises à jour) : un seul transport
  (`envoi.TransportServeur`). Tunnel `CONNECT` : le TLS reste de bout en
  bout, le certificat du serveur est vérifié comme sans proxy (autorité
  interne comprise, § 169).
- **Interface** :
  - *Machines › Ajouter › Options › Proxy HTTP(S)* : ajouté aux quatre
    commandes (`--proxy`, `-Proxy`, `PROXY=`, `MIRADOR_PROXY=` de la GPO),
    téléchargement compris (`curl -x`, `Invoke-WebRequest -Proxy`). Forme
    stricte (`http(s)://hôte:port`, sans identifiant), vérifiée **avant** de
    créer le jeton ;
  - *Réglages › Configuration des agents › Proxy HTTP(S) vers ce serveur* :
    défaut, groupe ou machine (clé `proxy` de la configuration distante,
    capacité `proxy`).
- **Garde-fou du réglage distant** : un proxy choisi dans l'interface qui ne
  mène pas au serveur (aucun battement réussi en 5 min) est abandonné pour
  le réglage local, jusqu'au prochain démarrage de l'agent ; message dans le
  journal de l'agent. Une faute de frappe ne coupe donc jamais une machine
  (comme le retour arrière d'une mise à jour, § 22).
- **Pas de mot de passe dans l'interface** : la configuration distante est
  gardée en clair en base, dans l'audit et chez chaque agent. Un proxy avec
  identifiant se règle dans `agent.conf` seulement (0640 sous Linux, dossier
  fermé sous Windows), jamais affiché (`--afficher-config` le masque ;
  propriété MSI cachée du journal ; dans les fichiers de configuration de
  curl / wget, pas dans `ps`).
- **Capacités** : le serveur accepte désormais un en-tête de capacités de
  400 caractères (100 avant) ; les binaires restent sous 100 (94 pour
  l'agent) pour les serveurs plus anciens — vérifié par un test.
- **Non pris en charge** : proxys NTLM / Kerberos (bibliothèque standard de
  Go) ; proxy WinHTTP / de l'utilisateur sous Windows (le service ne les
  voit pas : c'est `MIRADOR_PROXY` qui compte) ; `socks5://` pour le
  téléchargement PowerShell (Invoke-WebRequest).
- **Coût** : binaire de l'agent +8 Kio ; à l'exécution, une fonction appelée
  à chaque nouvelle connexion (lecture d'un pointeur) ; une goroutine en
  attente seulement si le proxy vient de l'interface, 5 min au plus. RAM,
  CPU, disque : rien de mesurable.
- **Menaces** :
  - serveur (ou compte admin) malveillant qui règle un proxy à lui : il ne
    voit qu'un tunnel TLS vers le vrai serveur (certificat vérifié), pas les
    données ; au pire, il coupe la machine 5 min, puis retour au réglage
    local ;
  - même cas, proxy pointé vers une machine du LAN : l'agent ouvre une
    connexion TCP et envoie `CONNECT` (petite sonde de port, comme les
    sondes réseau que le serveur peut déjà demander au collecteur) ;
  - injection dans `agent.conf` ou dans les commandes root : forme stricte
    partout (pas de saut de ligne, d'espace, de `;`, de chemin) ; essais de
    `proxy\nMIRADOR_MAJ_AUTO=oui` refusés (MSI, agent) ;
  - mot de passe du proxy : jamais dans la base, les journaux, l'audit ou
    la ligne de commande (voir plus haut) ;
  - ancien agent : la clé ne lui est pas envoyée (sinon il refuserait toute
    sa configuration).

## 175. Agent FreeBSD (09/12, demande de l'utilisateur, « c sans macOS ») **[À valider]**

Besoin : surveiller des machines FreeBSD (serveurs, pare-feu, NAS) avec le
même agent. macOS écarté par l'utilisateur.

- **Collecte** sans programme externe ni root, par `sysctl` et
  `getfsstat` (paquet `golang.org/x/sys/unix`, déjà utilisé) : CPU
  (`kern.cp_times`), charge, démarrage, mémoire (`hw.physmem`, pages
  libres, inactives et *laundry*), swap (`vm.swap_info`), systèmes de
  fichiers, interfaces (`net.link.generic.ifdata`), `uname`. Mêmes noms de
  métriques que sous Linux (tableaux de bord et règles communs). Les
  structures C lues à la main (`xswdev`, `ifmibdata` / `if_data`,
  `loadavg`, `clockinfo`) ont leurs décalages testés sous Linux
  (`TestStructuresFreeBSD`) et **vérifiés en vrai** dans la CI (VM FreeBSD
  14.5 et 15.1 : valeurs comparées à `sysctl`, `df`, `swapinfo`,
  `netstat -ibn`).
- **Logs** : `/var/log/messages` (lisible par tous par défaut), lu toutes
  les 2 s, rotation et troncature suivies (inode + position), position
  gardée dans `journal.cursor` ; format syslog BSD, niveau deviné du texte.
  Même chaîne ensuite que journald (masquage, débit, bruit).
- **Ce qui est coupé** (`adapterSysteme`) : systemd, apt, températures,
  Docker, assistant root, pare-feu, SMART, certificats. Capacités annoncées
  = celles de Windows (`CapacitesFreeBSD`) : le serveur ne lui envoie ni
  Proxmox, ni IPAM, ni relevé en direct.
- **Pas de mise à jour automatique** : le serveur ne publie et ne signe que
  des binaires Linux (un agent FreeBSD recevrait un binaire Linux) ;
  l'installateur de mises à jour n'est créé que sous Linux. Mise à jour =
  relancer le script (le token de la machine suffit).
- **Installation** : `mirador-agent-install-freebsd.sh`, sh POSIX (FreeBSD
  n'a pas bash), servi par le serveur (`/api/agent/v1/install/freebsd`) ;
  binaire embarqué dans l'image (`…/install/binary?systeme=freebsd`, amd64
  et arm64, jeton exigé, non signé : `X-Mirador-Signe: non`). Compte
  `mirador-agent` (`pw`), binaire root dans `/usr/local/sbin`, configuration
  `/usr/local/etc/mirador-agent` (0640), état `/var/db/mirador-agent`
  (0700), service rc.d lancé par `daemon(8)` (relance après 10 s,
  messages dans syslog). Commande affichée dans *Machines › Ajouter* avec
  les options choisies (nom, envoi, proxy) ; `env MIRADOR_JETON=…` pour
  marcher aussi sous csh (shell de root jusqu'à FreeBSD 13).
- **Interface** : modèle de surveillance **FreeBSD** (CPU, charge, mémoire,
  disque, inodes UFS, disque bientôt plein, erreurs réseau, redémarrage,
  trafic ; seuils réglables par machine ou groupe), réglages d'agent
  habituels (*Configuration des agents* : exclusions, intervalle, logs,
  proxy…).
- **Choix écartés** : `fetch` (base) au lieu de curl — ne sait pas envoyer
  d'en-tête, le jeton irait dans l'adresse (journaux) ; lecture des logs
  par `syslogd` en réseau — ouvrirait un port ; binaire armv7 — rare,
  +8 Mo dans l'image ; action tierce pour la VM de la CI — image officielle
  et QEMU suffisent (empreinte de l'image figée dans `ci.yml`).
- **Coût** :
  - binaire : 8,7 Mo (amd64), 8,0 Mo (arm64) ; image du serveur : +16,7 Mo ;
    l'agent Linux ne change pas (fichiers FreeBSD étiquetés `freebsd`) ;
  - une ligne de syslog : 0,5 µs, 144 octets, 2 allocations ; fichier ouvert
    toutes les 2 s, seule la partie ajoutée est lue ;
  - RAM / CPU de l'agent : mesurés dans la VM de la CI (tâche `freebsd`,
    2 min 30), reportés dans PROGRES.md.
- **Menaces** :
  - binaire non signé : comparé à l'empreinte envoyée par le serveur dans
    la même connexion HTTPS, et à `--sha256` (SHA256SUMS de la version)
    s'il est donné ; même niveau que Windows (§ 168), documenté ;
  - jeton et mot de passe du proxy : dans le fichier de configuration de
    curl (dossier root 0700), jamais en argument (`ps`) ; mot de passe
    masqué par `--afficher-config` ;
  - lien symbolique posé par l'agent dans son dossier pour faire écrire
    root ailleurs : `install -S` (fichier temporaire puis renommage, aucun
    lien suivi) ; vérification de la configuration par `chroot -u -g`,
    sous le compte de l'agent ;
  - agent compromis : compte sans droits, binaire et service root, il ne
    peut ni se remplacer ni changer son service ; `/var/run/mirador-agent`
    (fichier pid de `daemon`) appartient à root ;
  - logs : `/var/log/messages` peut contenir des données sensibles ; mêmes
    règles de masquage que sous Linux ; envoi des logs coupé par
    `--sans-logs` ou dans l'interface ;
  - aucun port ouvert, aucune commande reçue du serveur (inchangé).

## 176. Comptes limités à un site ou à un groupe (09/12, demande de l'utilisateur, « e ») **[À valider]**

- **Besoin** : donner à une personne (prestataire, équipe d'un site) la vue
  de ses machines seulement, sans le reste du parc.
- **Réglage dans l'interface** : Utilisateurs › Modifier › **Accès** :
  sites OU groupes (20 au plus), rien = tout le parc. Code 2FA demandé,
  entrée « utilisateur_perimetre » dans le journal d'audit.
- **Pour qui** : comptes « lecture » seulement. Un admin peut tout changer,
  une limite n'aurait pas de sens ; passer un compte en admin efface sa
  limite (même requête SQL que le rôle).
- **Stockage** : colonne `utilisateurs.perimetre` (« site:a,b » ou
  « groupe:x »), migration 0052. Valeur illisible (base modifiée à la
  main) = aucune machine, jamais tout le parc.
- **Comment c'est appliqué** (sûr par défaut) :
  - le périmètre est calculé à chaque requête (machines dont le site ou le
    groupe ACTUEL est dans la liste) et posé dans le contexte de la requête ;
  - une route n'est ouverte à un compte limité que si elle est déclarée
    `c.limite(...)` : Machines (liste, fiche, détails, direct), Alertes
    (liste, frise, fiche), Logs (page, direct, flux, export), courbes
    (`/data/chart`), Mon compte. Toutes les autres : 403 (« / » renvoie
    vers /machines). Une nouvelle page est donc fermée tant qu'on ne l'a pas
    vérifiée ;
  - filtres posés aux points de passage uniques, pas page par page :
    - liste des machines (`c.machines`) ;
    - **métriques** : filtre `instance=~"noms du périmètre et leurs anciens
      noms"` ajouté à toute lecture de la source (Select, LabelValues,
      LabelNames) : aucune requête PromQL ne peut le contourner ;
    - **logs** : `chercherLogs` (seul appel au moteur) force `host` dans le
      périmètre ; une machine demandée hors périmètre = résultat vide ;
    - **alertes** : historique filtré en SQL (`IN`), alertes en cours,
      frise et sites injoignables filtrés, fiche d'une autre machine = 404 ;
  - caches partagés entre comptes : clé préfixée par le périmètre, ou
    calcul commun puis filtre par machine, ou pas de cache pour un compte
    limité (conteneurs) ;
  - menu réduit (Machines, Alertes, Logs), compteurs de son périmètre
    seulement, pas de bandeaux du serveur (mode ombre, actions à confirmer).
  - **notifications push** : un compte limité est exclu de l'envoi à tous
    (il recevrait les alertes de tout le parc) ; bloc masqué dans « Mon
    compte ». Les autres canaux (ntfy, e-mail, Olvid) sont réglés par
    l'admin, pas par compte.
- **Coût** : mesuré sur 1 500 machines, ~50 µs et ~23 Kio par page d'un
  compte limité (liste filtrée et filtre des métriques). Rien pour les
  autres comptes (pas de périmètre dans le contexte). Une colonne texte en
  base. Pas de nouveau processus ni de mémoire gardée.
- **Modèle de menaces** :
  - accès à une page non prévue en tapant l'adresse : refusé (liste
    blanche de routes) ;
  - requête PromQL ou recherche de logs écrite à la main (`/data/chart`,
    export) : filtrées à la source, pas dans la page ;
  - fuite par un cache rempli par un autre compte : clés séparées (testé :
    compte limité, puis admin, puis limité, puis périmètre vide) ;
  - noms d'autres sites : listes Sites/Groupes des filtres réduites à
    celles de ses machines ;
  - machine déplacée : périmètre recalculé à chaque requête ;
  - limites connues : les noms de règles d'alerte et les textes fixes de
    l'interface restent visibles (pas des données du parc) ; une machine
    sans site ni groupe n'est visible que des comptes sans limite.
- Tests : `perimetre_test.go` (routes, machines, alertes, logs, métriques,
  cache, formulaire), contrôle : les tests échouent si le filtre est retiré.

## 177. Connexion unique OpenID Connect (09/12, demande de l'utilisateur, « d ») **[À valider]**

- **Réglage dans l'interface** : Réglages › Connexion unique (admin, code
  2FA toujours demandé, audit « reglage_oidc », secret du client chiffré
  avec la clé des secrets, masqué à l'export et dans l'audit).
- **Choix technique** : client écrit avec la bibliothèque standard
  (`internal/server/oidc`, ~450 lignes), comme les passkeys. Écarté :
  `coreos/go-oidc` + `x/oauth2` + `go-jose` (trois dépendances pour
  quatre fonctions). Coût mesuré : binaire du serveur +130 Kio ; mémoire :
  une configuration et quelques clés gardées une heure, 500 connexions en
  cours au plus (~100 Kio au pire) ; rien quand c'est désactivé.
- **Parcours** : code d'autorisation + PKCE S256 + state + nonce ; cookie
  `mirador_oidc` (HttpOnly, Secure, SameSite=Lax, chemin /login/oidc, 10
  min) lié à la connexion en cours (code reçu dans un autre navigateur =
  refusé) ; une seule utilisation. Seul le jeton d'identité sert.
- **Jeton vérifié** : signature RS/PS 256-512, ES 256-512, EdDSA (jamais
  « none » ni HS256), clé RSA ≥ 2048 bits, point EC sur la courbe ; iss,
  aud, azp, exp, iat (2 min de tolérance), nonce. Clés du fournisseur
  relues au plus toutes les 30 s pour un kid inconnu (changement de clé).
  Fournisseur en https:// seulement ; émetteur annoncé = émetteur réglé.
- **Comptes** :
  - lien compte ↔ identité (« émetteur|sujet », colonne `oidc_sujet`,
    index unique, migration 0053) posé à la première connexion ;
  - nom tiré d'une revendication (preferred_username par défaut) ; e-mail
    accepté seulement du domaine réglé (et vérifié si la revendication est
    `email`) ;
  - compte existant **jamais lié par son nom s'il est admin** (sinon une
    identité « admin » créée chez le fournisseur prendrait le compte) ;
    liaison par « Mon compte » (lien GET avec le jeton CSRF : un formulaire
    serait bloqué par `form-action 'self'` à la redirection) ;
  - création en option, rôle lecture ou admin (groupe des admins, à la
    création seulement) ; groupe requis vérifié à chaque connexion.
- **2FA** : admins toujours (les actions sensibles demandent le code) ;
  lecture en option. Session ouverte sans 2FA marquée `ParOIDC` : acceptée
  seulement pour un compte lecture encore lié (lien retiré, compte passé
  admin = session fermée).
- **Modèle de menaces** :
  - jeton forgé ou rejoué : signature, nonce, state, cookie lié, PKCE ;
  - prise d'un compte par le nom : pas pour les admins, option pour les
    comptes lecture, lien unique ensuite ;
  - fournisseur compromis : il ouvre les comptes qu'il connaît, pas la 2FA
    des admins ; la connexion par mot de passe reste en secours ;
  - liaison forcée par une page tierce : jeton CSRF exigé ;
  - refus non comptés dans le verrouillage par adresse (rien n'est deviné,
    et un réglage faux bloquerait le bureau) ; journalisés.
- Tests : `oidc_test.go` (paquet : algorithmes, 15 refus, rotation de clé,
  découverte, client_secret_post), `console/oidc_test.go` (parcours
  complet avec un faux fournisseur local : création, reconnexion, refus,
  admin, groupes, liaison, compte désactivé).

## 178. Exporteurs Prometheus lus par le collecteur (09/12, demande de l'utilisateur, « f ») **[À valider]**

- **But** : lire la page `/metrics` d'un exporteur du LAN (node_exporter,
  NUT, imprimante, application…) sans installer d'agent, et ranger les
  séries sous le nom d'un équipement rattaché au collecteur.
- **Réglage dans l'interface** : page du collecteur › Collecte ›
  « Exporteurs Prometheus » (admin, code 2FA, audit « config_agent »).
  Par exporteur : équipement, nom (job), adresse, intervalle (15 s à
  10 min, 1 min par défaut), filtre « Garder » (expression régulière sur
  le nom), jeton facultatif (https seulement, chiffré avec la clé des
  secrets, jamais réaffiché, gardé à la modification si l'adresse et
  l'empreinte ne changent pas), empreinte du certificat. 20 exporteurs
  par collecteur.
- **Configuration** : clé `prom` de la configuration du collecteur ;
  capacité `prom` (retirée par le serveur pour un collecteur plus ancien,
  qui refuserait sinon toute sa configuration) ; exporteur d'un
  équipement détaché retiré ; jeton déchiffré à l'envoi au seul
  collecteur.
- **Choix technique** : lecteur du format texte écrit ici
  (`internal/collecteur/prom`, ~200 lignes) : `prometheus/common/expfmt`
  tirerait protobuf et une dizaine de paquets pour la même chose. Le
  format OpenMetrics se lit de la même façon (exemplaires, `# EOF`
  ignorés). Horodatages de la page ignorés (heure de la lecture).
- **Limites** (mémoire et quotas du serveur : 5 000 séries par machine) :
  2 000 séries par exporteur (le reste compté dans
  `mirador_exporteur_series_coupees`), 8 étiquettes par série (sinon
  coupée, jamais tronquée), noms de 200 caractères au plus, valeurs
  nettoyées (UTF-8, sans contrôle, 256 octets), page de 8 Mio, ligne de
  1 Mio, délai min(intervalle, 20 s).
- **Séries envoyées** : celles de la page, `instance` = équipement, `job`
  = nom ; plus `up`, `mirador_exporteur_series`,
  `mirador_exporteur_series_coupees`, `mirador_exporteur_duree_secondes`
  et, en échec, `mirador_releve_erreur{motif}` (liste fermée, comme
  Leazone ; jamais le texte de l'erreur). En échec, rien de la page
  n'est gardé (pas de lot partiel).
- **Coût mesuré** (pire cas : 20 exporteurs de 2 000 séries) :
  - lecture d'une page de 2 000 séries : 1,7 ms, 250 Kio alloués ;
  - 20 lectures : 64 ms de CPU par tour (0,1 % d'un cœur à 1 min) ;
  - mémoire gardée entre deux tours : ~2 Mio (le lot est lâché dès son
    envoi) ; départs étalés de 2 s pour ne pas lire les 20 en même temps
    (pic ~2,5 Mio au lieu de ~13 Mio) ;
  - remote write : 530 Kio par tour pour 40 000 séries ;
  - binaire du collecteur : +40 Kio ; rien sans exporteur réglé ;
  - console : 3 requêtes instantanées par affichage de la page du
    collecteur (4 si un exporteur est en échec), seulement s'il y en a.
- **Modèle de menaces** :
  - le serveur fait lire une adresse au collecteur (comme une sonde
    HTTP) : adresse privée du LAN seulement, contrôlée à la saisie puis
    à chaque connexion après résolution du nom (`ControleLAN`, comme
    SNMP, UniFi et Leazone : boucle locale, lien local et métadonnées des
    clouds refusés), pas de redirection, pas de proxy, GET seulement ; veto
    local `MIRADOR_SONDES=non` (fichier de root) : aucun exporteur lu ;
  - exporteur hostile : page bornée (taille, lignes, séries, étiquettes),
    ne peut pas écrire sous un autre équipement (`instance`, `job`,
    `site`, `env`, `groupe`, `collecteur` renommés `exported_…`), ni
    imiter nos séries (`up`, `mirador_…` ignorées), ni sortir de son
    filtre (« Garder » compilé seul puis ancré) ;
  - jeton : jamais en http (refusé), chiffré en base, absent de l'audit,
    des pages et des messages d'erreur ; certificat vérifié ou épinglé
    (SHA-256) ;
  - quotas du serveur inchangés (5 000 séries par machine, 2 000 par
    nom) : un exporteur trop bavard ne déborde pas sur les autres.
- Tests : `prom_test.go` (lecteur : échappements, valeurs spéciales,
  exemplaires, étiquettes internes et renommées, plafonds, 8 refus,
  jeton, empreinte, CA inconnue, port fermé, hors LAN, redirection, tour
  complet en succès et en échec), `config/exporteurs_test.go` (22
  refus, jeton jamais recopié), `flotte/exporteurs_test.go` (clé retirée,
  jeton déchiffré, équipement détaché), `console/exporteurs_test.go`
  (ajout, chiffrement, audit, modification sans jeton, « sans jeton »,
  adresse publique, nom réservé, retrait).

## 179. Prévision « disque plein » : 3 jours d'historique au minimum (09/12, retour de l'utilisateur) **[Fait, à valider]**

Retour du 09/12 : bandeau « music : disque plein dans 2 j » alors que
`/opt/music` a 59 Go libres. Cause : grosse copie récente sur un disque
suivi depuis moins d'un jour. La pente « 7 jours » et celle du dernier
jour (§ 132) lisaient alors les mêmes points : la copie passait pour une
tendance.

- **Règle** : pas de prévision tant que le disque n'a pas au moins
  **3 jours d'historique** (une mesure entre 3 et 4 jours en arrière ;
  une machine éteinte quelques heures garde sa prévision). Ensuite, règle
  inchangée (§ 31 et § 132 : pente la plus lente des deux, < 30 jours).
  Vaut aussi pour les inodes et les volumes RAID (même calcul).
- **Choix** : requête à part `last_over_time(…[24h] offset 72h)`, croisée
  en Go, plutôt qu'un `and` dans la requête de pente : le `and` lit les
  séries deux fois et dépassait la limite de 2 000 séries d'un paquet de
  1 500 disques (§ 141).
- **Coût** : une requête instantanée de plus par source et par paquet
  (base brute, une journée de points par disque), dans le calcul déjà
  gardé 10 minutes. Parc de 2 100 disques (test) : 0,26 s → 0,36 s par
  calcul, soit au plus ~0,02 % d'un cœur.
- **Modèle de menaces** : rien de neuf (lecture interne, même filtre de
  périmètre que les autres requêtes de la prévision).
- **Tests** : `TestPrevisionDisqueTropRecent` (même pente : suivi depuis
  20 h → pas de prévision ; depuis 80 h → prévision), tests existants
  adaptés (`TestPrevisionDeuxBases` : 4 jours en base brute).

## 180. CI plus rapide (09/12, demande de l'utilisateur) **[Fait, à valider]**

Mesure du 09/12 (CI de `main`, run 48416131531) : ~11 min par push, la
durée de la tâche la plus longue. Tests 10 min (dont 7 min 15 pour le seul
paquet `console`), FreeBSD 14.5 11 min, Windows 8 min, contrôles 7 min.

- **Tests en deux lots parallèles** : `console` d'un côté, le reste de
  l'autre. La tâche « Tests (accès concurrents compris) », exigée par la
  protection de `main`, ne fait plus que vérifier les deux lots (réussis,
  ou sautés pour de la documentation).
- **Tests de `console` moins coûteux** (profil : 343 tests, chacun avec
  son serveur complet) :
  - argon2 : 1 passe et 8 Mio au lieu de 2 passes et 19 Mio, **pendant
    les tests seulement** (`testing.Testing()`, toujours faux dans les
    binaires livrés ; le paquet `testing` y était déjà lié, aucun octet de
    plus). L'empreinte garde ses paramètres : la vérification ne change
    pas. Était ~25 % du temps ;
  - gabarits HTML lus une fois par langue et par processus, partagés par
    les consoles (en production : une seule console, rien ne change).
    Était ~16 % du temps ;
  - en local, sans `-race` : 53 s → 26 s.
- **Cache de compilation Go par tâche** (contrôles, chaque lot de tests),
  lu partout, enregistré sur `main` seulement (10 Go de cache par dépôt,
  à partager avec les images FreeBSD et Docker). Avant : une seule entrée
  de 116 Mo pour toutes les tâches, jamais renouvelée (clé = `go.sum`).
- **QEMU installé sans reconstruire l'index des pages man ni lancer
  needrestart** (3 min 20 le 09/12) ; durées d'apt affichées.
- **Mesures RAM / CPU des agents Windows et FreeBSD : 2 min 30 sur
  `main`, 20 s sur une branche** (l'agent doit seulement tenir). La
  mesure complète reste faite à chaque fusion qui touche l'agent.
- **Release** : sur un commit de fusion, si un parent a exactement les
  mêmes fichiers (même arbre git) et que sa CI a réussi, la release
  n'attend plus la 2ᵉ CI, celle de `main`. Elle tourne quand même ; arm64
  et l'image Docker, construits seulement sur `main` par la CI, le sont de
  toute façon par la release. Risque accepté : le fuzzing court (sur
  `main` seulement) peut finir après la publication.
- **Modèle de menaces** :
  - argon2 allégé : impossible à déclencher hors des tests
    (`testing.Testing()` ne dépend que de la façon dont le binaire est
    construit), et une empreinte allégée reste vérifiée normalement ;
  - cache : écrit seulement par `main` (une branche ne peut pas
    empoisonner le cache de `main` ; GitHub isole déjà les caches des
    branches) ;
  - release : la comparaison porte sur l'arbre git (empreinte de tous les
    fichiers), lu par l'API de GitHub ; pas de contenu différent possible
    avec le même arbre.
- **Coût** : ~1 min de forfait en plus par push pour la tâche de
  vérification des lots ; cache ~1 à 2 Go de plus.
- **Suite (09/12, 2ᵉ passe)** :
  - Windows : produits installés lus dans le registre (clés `Uninstall`)
    au lieu de `Win32_Product`, qui vérifie tous les MSI de la machine
    (~3 min sur la CI pour deux appels) ; service vérifié chaque seconde
    (10 s au plus, puis 3 s de plus) au lieu de 10 s fixes ;
  - tests de `console` en deux lots par nom de test (A–L, puis tout le
    reste, Fuzz et Example compris : liste vérifiée identique à celle du
    paquet) ;
  - base de test migrée une fois, puis copiée pour chaque banc (était
    ~9 % du temps du paquet ; 26 s → 22 s en local) ;
  - FreeBSD : user-data en cloud-config ; freebsd-update du premier
    démarrage désactivé (`/etc/rc.conf.d/firstboot_freebsd_update`, lu
    par son script rc ; ~3 min en 14.5), essai lancé par `runcmd` depuis
    le disque d'entrée.
- **3ᵉ passe (09/12)** : le lot « reste » (4 min 46) coupé en deux :
  `internal/server`, `flotte` et `notif` (124 s, 89 s et 42 s avec -race)
  d'un côté, tous les autres paquets de l'autre (liste vérifiée : chaque
  paquet dans un seul lot).

## 181. Revue de sécurité et de bugs du 10/12 (demande de l'utilisateur) **[Fait, à valider]**

Audit de tout le code (6 zones lues en parallèle : connexion, réception des
données, agent, collecteur, console, secrets et notifications), puis
correction de tous les points trouvés. Outils : `go vet`, gosec, staticcheck
propres (fausses alertes annotées) ; chaque correction a un test qui échoue
sur l'ancien code.

### 181.1 Scripts d'installation (risque root)

- **Menace** : un agent ou un collecteur compromis (compte sans droits)
  pose des liens symboliques dans son propre dossier (`/var/lib/mirador-*`)
  pour que le script, lancé en root par l'administrateur :
  - lui donne un dossier de root (`install -d -o agent bin` suivait le
    lien : `bin -> /etc/systemd/system` menait à root au démarrage de
    `mirador-agent-root.service` ; `bin -> /` passait `/` en 0750) ;
  - lise un fichier de root (`token -> /etc/shadow`, envoyé au serveur
    comme token) ;
  - lance son propre binaire hors du bac à sable (`bin/current -verifier`) ;
  - abaisse le seuil du refus de retour arrière (`readlink bin/current`).
- **Règle** : root ne suit jamais un chemin de ce dossier.
  - Liens refusés (`dossier_sans_lien`) ; `bin` créé et réglé sous
    l'identité du compte de service (`runuser`, `chroot -u` sous FreeBSD).
  - Token et jeton lus sous cette identité, 4 Kio au plus, forme
    `^[A-Za-z0-9_-]{20,256}$` exigée.
  - `-verifier` lancé depuis la copie root (`$ESSAI`), jamais depuis
    `bin/current`.
  - Version de référence lue depuis une copie root ; le compte de service
    peut seulement la relever (`plus_recente`).
  - Désinstallation : `rm -rf bin` (ne suit pas un lien).
  - FreeBSD : `-version` du binaire reçu (non signé) lancé sous le compte
    de l'agent, plus en root.
- **Risque restant** : sous SELinux, fenêtre entre le contrôle `-L` et
  `restorecon` ; le gain se limite à l'étiquette `bin_t`.
- CI : pas de cache Go dans l'environnement « signature » (+~1 min par
  release). Compose « avec Caddy » : image épinglée par empreinte
  (`caddy:2.11.9@sha256:05d7…ba41`), suivie par Dependabot.

### 181.2 Connexion, OIDC, sessions

- Session OIDC sans 2FA : refusée à chaque requête si le compte n'est plus
  « lecture » ou n'est plus lié ; jamais de mode administration. Avant : un
  compte lecture lié, promu admin, gardait sa session et ouvrait le mode
  administration sans code.
- Changement de rôle (y compris l'annulation automatique d'un changement
  non confirmé) : sessions du compte fermées (génération + 1).
- Lier son compte à OIDC : `POST /account/oidc` avec un code frais, valable
  5 min une fois, puis « Continuer chez le fournisseur » ; plus de jeton
  CSRF dans l'adresse ; message de sécurité à chaque lien créé.
- Connexions OIDC en cours : 10 par adresse (ou /64), la plus ancienne
  remplacée ; plus de refus global à 500.
- Sessions : 20 complètes par compte au plus ; magasin plein : on retire
  d'abord une session incomplète, puis une du compte qui en a le plus
  (l'admin n'est plus évincé par un autre compte).
- Fermer ou oublier la session d'un autre : code frais (son propre
  appareil reste libre).
- Effacer la 2FA (ou mot de passe avec « effacer les secours ») retire
  aussi le lien OIDC.
- `X-Forwarded-For` en plusieurs lignes : la dernière adresse (celle du
  proxy) fait foi.
- Bug : « Rester connecté » enregistré avec la bonne génération à la toute
  première connexion.

### 181.3 Réception des données (menace « token volé », § 11.2)

| Parade | Valeur | Raison |
|---|---|---|
| Valeur d'étiquette | 1 024 o (2 048 avant) | cible de sonde jusqu'à 500 o, sujet de certificat, image Docker avec empreinte |
| Étiquettes d'une série | 2 Kio | plus grosse série normale ~1,2 Kio |
| Étiquettes actives par machine | 3 Mio | agent ~150 Kio, collecteur chargé ~1 Mio |
| Places de décodage par machine | 1 (jusqu'à 15 places), puis 1/8, 3 au plus | un token ne bloque plus le parc ; 2ᵉ requête : attente ≤ 2 s sans place, puis 503 |
| Délai pour recevoir un corps | 20 s (30 avant) | 4 Mio demandent ~200 Ko/s |
| Téléchargements de binaires | places partagées, 1 par jeton ou machine | jeton de déploiement fuité |
| Table `changements` | 50 par tour, 5 000 par machine | inondation de la base |
| `X-Mirador-Heure` | ±10 ans, sinon 409 | débordement ; 409 : l'agent garde son lot |
| Valeurs vues des logs | éviction de 100 d'un coup | 4,06 → 0,41 µs par valeur nouvelle |
| Motifs | 200 par seau | 110 → 6,1 µs par ligne |

- Mesure : 2 000 séries × 60 étiquettes × 2 000 o : +262,5 Mo de tas
  avant, +0 après ; pire cas permis (5 000 séries de 2 Kio) : +19,8 Mo
  avant, +6,0 Mo après (quota atteint).
- Écoute des agents (9440) : avec `MIRADOR_PROXY` et sans TLS fait par
  mirador, seulement le proxy et la machine elle-même (403 sinon). Nouveau
  réglage `MIRADOR_AGENTS_SEULEMENT_PROXY=oui|non` (défaut `oui`) ;
  installations documentées vérifiées (nginx, Caddy, Traefik, Pangolin,
  TLS intégré).
- Installation : empreinte de machine contrôlée quand l'en-tête est
  présent (le script ne l'envoie pas : limite connue).
- Coût : ≤ ~6 Mo de tas par machine compromise ; 8 o par série suivie
  (~320 Ko pour 40 000) ; ~0,5 Mo de base par machine (changements).

### 181.4 Agent

- **Check « fichier »** : joker seulement dans le nom du fichier
  (`config.ValiderMotifFichier`, même règle côté serveur) ; parcours d'un
  seul dossier par paquets de 256 noms, 100 000 noms et 10 000 fichiers au
  plus, arrêt au délai du check ; mesure `mirador_check_fichier_incomplet`.
  Avant : `/*/*/*/*/*/*` = 308 Mio, au-delà de `MemoryMax`, et l'agent
  restait en échec (config rejouée au démarrage). Compatibilité : le
  nouveau serveur saute ces lignes ; seul un serveur ancien pourrait encore
  les envoyer (l'agent garde alors sa config locale).
- **Faux événements d'un compte local** :
  - D-Bus : seul l'émetteur `org.freedesktop.systemd1` (nom unique suivi
    par `NameOwnerChanged`) est cru ; événements vers le serveur limités à
    20 d'affilée, puis 1 toutes les 3 s ;
  - journald : noyau = `_TRANSPORT=kernel` ; sshd = `_UID=0` et
    (`_COMM` sshd, sshd-session, sshd-auth, ou unité `ssh*`). Avant,
    `logger -t sshd …` créait une fausse connexion SSH root et
    `logger -t kernel …` gonflait les compteurs OOM.
  - Risque restant : FreeBSD (`/var/log/messages`) n'a pas de champ sûr.
- **Checks http, tcp, ping** : refusés vers le relais Docker (port de
  `MIRADOR_DOCKER` en local, `172.31.254.0/29:2375`, plage du pont
  `br-mirador`) et les métadonnées des clouds (`fd00:ec2::254`,
  `100.100.100.200`, `192.0.0.192`, `168.63.129.16`, lien local). Avant :
  un serveur compromis lisait l'API Docker (variables des conteneurs) par
  « contient ».
- **Format du binaire** (ELF : OSABI, machine, classe ; PE pour Windows)
  vérifié avant le self-test et avant le remplacement de l'assistant
  root. Le message signé ne change pas : les versions signées restent
  valides.
- Coût : check fichier à mémoire constante ; ~50 µs par check vers une
  adresse privée (lecture du pont) ; 2 champs journald de plus par ligne.

### 181.5 Collecteur

- Nouveau paquet `collecteur/jsonborne` : liste JSON lue en flux, les
  éléments au-delà de la borne sont jetés sans allocation.
- UniFi : 50 sites, 300 appareils, 1 000 clients, 32 éléments de santé ;
  par appareil 64 ports, 16 températures, 8 radios ; 40 000 points par
  relevé ; sites traités un par un. 16 Mio de `{}` : 5 245 Mio alloués et
  838 Mio gardés avant, 0,7 Mio alloués après.
- Leazone : 16 interfaces et 32 adresses par VLAN, `/vlans` ≤ 2 Mio,
  4 096 séries VLAN. 8 Mio : 67 Mio gardés avant, rien après.
- Syslog :
  - un nom de programme `mirador-*` devient `x-mirador-*` (un émetteur ne
    peut plus se faire passer pour les comptages « Flux bloqués ») ;
    pas de contrôle côté serveur pour l'instant (anciens collecteurs) :
    quand tous seront à jour, `envoyerFlux` pourra poser un champ réservé
    exigé par le serveur ;
  - nom de programme limité à `[A-Za-z0-9._/-]`, 50 noms par équipement
    et par heure, puis `autre` (explosion des flux de logs) ;
  - équipement déclaré par une plage : seau de débit par adresse (un
    quart de celui de l'équipement, 1 024 adresses au plus), 16 des 32
    connexions au plus par équipement. Coût : 310 → 360 ns par ligne.
- Sondes du collecteur : motif de contenu, champ ou valeur JSON, réponse
  DNS attendue : un changement appliqué au plus une fois par heure (état
  dans `sondes-contenu.json`), comme les checks de l'agent ; « Vérifier
  maintenant » une fois par minute par sonde ;
  `MIRADOR_CHECKS_CONTIENT=non` les coupe. Avant : un serveur compromis
  devinait une page du LAN par préfixes.
- Sujet et émetteur des certificats sondés : 128 caractères nettoyés.
- Réponse JSON avec champ demandé : 64 Kio au plus (sondes du collecteur
  et du serveur) ; 1 Mio : 62 Mio alloués avant, 0,2 Mio après.
- `adresses.InterditeServeur` : refuse aussi `::/96` et `::ffff:0:0:0/96`.

### 181.6 Console, import, flotte

- Import : un secret chiffré ou `***` n'est repris que s'il est le secret
  actuel et va vers la même destination (adresse, empreinte, serveurs de
  secours). Vaut pour UniFi, SNMP, Leazone, exporteurs, et les
  notifications (jetons, mots de passe, clés ; une adresse chiffrée de
  heartbeat ou de webhook reste acceptée, rien d'autre n'est envoyé).
  Avant : export avec secrets chiffrés, adresse changée, réimport → le
  collecteur envoyait le mot de passe à l'hôte choisi. Conséquence : une
  migration de serveur par l'export demande de ressaisir ces secrets.
- Numéros de machine jamais réutilisés : migration `0054` (table
  `machines_ids` et déclencheurs ; la table `machines` n'est pas recréée,
  pour ne pas déclencher les `ON DELETE CASCADE`), migration `0055`
  (restes des machines déjà supprimées). `Supprimer` efface la config
  d'agent, les modèles attribués et les pannes de la machine. Avant : une
  nouvelle machine héritait de la config de l'ancienne, identifiants du
  collecteur compris.
- IPAM « plages libres » calculées sur les adresses prises : /8 en
  ~0,4 s avant, < 20 ms après (rôle lecture).
- Conservation appliquée sous verrou (course et double audit).
- `/ping/`, `/status/`, `/blocklist/` : limite comptée par /64 en IPv6.
- Export avec secrets et téléchargement d'une sauvegarde : refusés (500)
  si la ligne d'audit ne peut pas être écrite.
- Cibles de sonde montrées au rôle lecture sans identifiants ni requête.
- Textes coupés sans casser un caractère accentué ; code mort retiré.

### 181.7 Notifications

- Fabrication des canaux : rien ne reste ouvert en cas d'erreur
  (connexion Olvid ouverte en dernier) ; nouvel essai au changement des
  réglages ou après un délai de 5 s à 5 min ; erreur écrite une fois.
  Avant : 300 rechargements = 900 goroutines de plus, puis manque de
  mémoire en quelques jours.
- Validation et fabrication partagent le même contrôle par canal
  (webhook Pushover sans secret refusé à l'enregistrement). Un canal
  invalide ne bloque plus le démarrage du serveur : il est écarté, montré
  « en panne : réglage invalide » et signalé par les autres canaux.
- Canal lu sous verrou partout ; un canal remplacé n'est fermé qu'après
  son dernier envoi (course signalée par `-race`, doublons possibles).
- « Réseau local permis » : la machine du serveur (boucle locale,
  0.0.0.0) et le lien local (169.254.x, métadonnées) restent refusés.
- Olvid : adresse privée, locale ou nom de conteneur sans point
  seulement (la clé part en clair, gRPC sans TLS), contrôlée aussi après
  résolution DNS. L'assistant garde la cause détaillée (§ 153) : code 2FA
  demandé, adresse limitée au réseau privé.
- Motifs : modifications remises en attente si l'écriture en base échoue.
- Traductions : longs textes en quelques µs (147 ms pour 3 Ko avant).

### 181.8 Coût global

Rien n'augmente le budget : les bornes réduisent la mémoire maximale
(serveur, agent, collecteur). Coûts ajoutés mesurés ci-dessus : +50 ns par
ligne syslog, quelques comparaisons par session ou connexion, une ligne et
un déclencheur en base. À remesurer en vrai après installation
(PROGRES.md).

## 182. Revue de l'interface du 10/12 (demande de l'utilisateur) **[Fait, à valider]**

Parcours complet de la démo (360 pages) puis correction de tous les bugs
trouvés et des améliorations A1 à A12 acceptées. Branche
`claude/interface-web-1012` (part de la branche du § 181).

### 182.1 Bugs corrigés
- **Liens morts** : détail d'un collecteur (404) ; alerte dont la règle a
  été renommée ou supprimée (lien vers la règle, le modèle, ou « supprimée
  ou renommée depuis ») ; 404 de `/rules/edit/{nom}` avec des liens utiles
  (règles, historique filtré `?regle=`, alertes) ; IPAM : machine disparue
  marquée « (absente) », sans lien.
- **Ancres IPAM en double** : suffixes -2, -3… (`ancresUniques`).
- **Page Alertes** : formulaire, frise et pages gardent vue, période,
  filtres et ancre ; « ← Plus récentes · Plus anciennes → » (curseur
  `apres`, `Filtre.Apres`) ; le filtre texte reste après un rechargement.
- **Rechargement des zones** : rien n'est remplacé si le HTML est le même ;
  pas de rechargement si un menu est ouvert ; blocs repliables et focus
  gardés ; au retour sur l'onglet, rechargement seulement si le dernier
  date de plus d'un intervalle (aussi pour les courbes).
- **Flux bloqués en direct** : flux fermé quand l'onglet est caché,
  rouvert au retour.
- **Tri retenu par tableau** (clé tirée de l'id ou du titre, plus du
  numéro) ; les anciens tris retenus sont perdus une fois.
- **Échap en « Modifier le menu / la vue »** : ignoré si une boîte est
  ouverte, confirmation si quelque chose a changé.
- **Assistant de requête** : 401 → connexion, autre erreur → message.
- **Confirmations manquantes** : supprimer une maintenance, un
  utilisateur, une machine.
- **CSP** : `style=` de l'ajout de machine remplacé par une classe.
- **Mobile** : pastille longue des certificats sur plusieurs lignes.
- **Contraste de la ruche** : #15803D et #B45309.
- **Heures des courbes** : au fuseau de mirador (`data-fuseau`, `tzDate`
  de uPlot), plus celui du navigateur ; CSV en ISO 8601 avec décalage
  (`2026-12-10T11:12:00+01:00`), en-tête « Heure (Europe/Paris) ».
- **Ctrl+K « Récents »** : chemin sans période, pas de page 404 ; filtre
  des pages exclues corrigé (`/login`, `/first-admin`, `/fragments`,
  `/data`).

### 182.2 Améliorations (A1 à A12, numéros du rapport)
- **A1 rechargement des zones** : voir ci-dessus (contenu identique non
  remplacé, menus ouverts respectés, état et focus gardés).
- **A2 double envoi** : bouton désactivé pendant un POST (rendu au retour
  arrière ou après 10 s).
- **A3 choix retenus côté serveur** : période, Résumé/Ruche, vue des
  conteneurs et vue des alertes, en base (`0056_vues_utilisateur.sql`,
  quatre colonnes texte). Le serveur applique la vue directement : plus
  de redirection JS ni de double chargement. Reprise unique de l'ancien
  `localStorage` (`POST /account/views`, ne remplit que les valeurs
  vides). /logs garde 1 h (§ 57 mis à jour).
- **A4 scripts à la demande** : uPlot, `graphes.js`, `passkey.js`
  seulement sur les pages qui ont une courbe (`data-courbe`) ou une
  passkey. `push.js` reste partout (pastille, service worker).
  Avec, pour le poids des pages : **cache** des fichiers statiques avec
  `?v=` (polices comprises) en `immutable`, un an (avant, une réponse 304
  renvoyait `no-store`) ; **compression** gzip niveau 5 des pages HTML à
  partir de 1 Kio, compresseurs réutilisés (pool), jamais pour le flux
  SSE, HEAD, 204, 304, 206.
- **A5 quitter un formulaire modifié** : avertissement du navigateur.
- **A6 alertes plus pratiques** : tuiles de gravité qui filtrent
  (`gravite=`) ; vue retenue (A3) ; menu « Trier » sur téléphone pour les
  alertes en cours et le parc (titres cachés en cartes).
- **A7 impression** : bloc `@media print` (menus, boutons, filtres
  masqués, thème clair, tableaux en entier). Limite : courbes non
  affichées pas encore chargées.
- **A8 historique des envois** : 300 derniers, filtres canal et statut,
  pages ; le texte d'un message s'ouvre dans le panneau
  (`/deliveries/{id}`) au lieu d'être dans la page.
- **A9 raccourcis clavier** : « ⌘ K » affiché sur Mac, « / » vers le champ
  de filtre de la page, « ? » pour la liste des raccourcis ; jamais
  pendant une saisie ni avec Ctrl, Alt ou ⌘.
- **A10 écran mural et page de statut** : rechargement en fond
  (`recharge-page.js`, `/status.js`), la page reste si le serveur
  redémarre (nouvel essai sous 15 s), « mis à jour il y a N s » (orange
  après 2 min), bandeau si la session de l'écran mural expire. Sans
  JavaScript : `<meta refresh>` dans `<noscript>`.
- **A11 libellés** : « Filtrer » partout ; « Supprimer » quand on
  supprime vraiment ; « Effacer » pour vider un filtre ou la 2FA.
- **A12 manifeste en anglais** : `mirador.en.webmanifest`, tiré une fois
  au démarrage du manifeste français et du catalogue ; chaque page donne
  le manifeste de sa langue.

### 182.3 Coût (mesuré)
| | Avant | Après |
|---|---|---|
| `/logs` envoyé | 187 Kio | 14 Kio (gzip) |
| `/` envoyé | 37 Kio | 8 Kio |
| `/rules` envoyé | 119 Kio | 11 Kio |
| Requêtes par page, cache chaud | 5 (page + 4 polices) | 1 |
| Page sans courbe | uPlot + graphes + passkey | ~40 Kio gzip de moins |
| mirador.js (gzip) | 44,3 Kio | 47,5 Kio |
| mirador.css (gzip) | 52,1 Kio | 53,4 Kio |
| recharge-page.js (gzip) | – | 2,0 Kio |

- **CPU serveur** : gzip niveau 5 ≈ 0,5 ms pour 250 Kio (niveau 9 : 3,6 ms
  pour 22 % de moins, écarté) ; recherche des scripts ≈ 0,05 ms par page.
  Gain : plus de double construction de page quand une vue était retenue
  (redirection JS supprimée).
- **Mémoire serveur** : ≈ 800 Kio par compresseur, seulement pendant une
  réponse (pool) ; 34 Ko alloués par page compressée.
- **Base** : quatre colonnes texte, lues avec le compte (déjà en cache
  10 s) ; une écriture seulement quand le choix change.
- **Navigateur** : `formatToParts` pour une dizaine de graduations, rien
  de mesurable ; aucune bibliothèque ajoutée (`tzDate` est dans uPlot
  1.6.32).

### 182.4 Modèle de menaces
| Menace | Réponse |
|---|---|
| BREACH (compression + jeton CSRF dans la page) | cookie de session `SameSite=Strict` : une page ouverte depuis un autre site arrive sans session, donc sans jeton ; risque faible, noté |
| Fuite par le flux SSE compressé | SSE jamais compressé |
| Préférence changée par un lien externe | liste fermée de valeurs ; une période retenue ne touche aucune donnée ; `POST /account/views` exige le jeton CSRF |
| Noms de colonnes tirés de la requête | non : écrits dans le code |
| Texte d'un envoi lu par un compte limité | `/deliveries/{id}` : même droit que la page des envois (lecture, pas les comptes limités) ; le texte ne contient pas de secret |
| Script sur la page de statut publique | un seul fichier, `/status.js`, sans script en ligne ni cookie ; CSP inchangée (§ 84 mis à jour) |
| Contenu rechargé injecté dans la page | lu par `DOMParser`, scripts en ligne toujours bloqués par la CSP |

## 183. Retours du 10/12 : direct après un redémarrage du serveur, tuiles des sondes, seuils par machine, onglet Système, mises à jour de sécurité **[Publié en 0.7.7 à 0.7.9, à valider]**

### 183.1 Direct après un redémarrage du serveur

Constat : après la mise à jour du serveur (0.7.5), la page d'une machine
restait sur « connexion à l'agent… ». Reproduit en local avec des agents
0.7.3 et 0.7.5 : la cause n'est pas l'écart de versions mais le redémarrage.
- À l'arrêt, la demande de configuration gardée ouverte recevait « 200 »
  sans corps : l'agent notait une erreur et attendait 5 min ± 20 %.
- La page ouverte pendant ce temps posait une demande de direct de 30 s,
  prolongée seulement par les relevés : expirée au retour de l'agent, la
  page restait bloquée jusqu'à son rechargement.

Choix :
- Serveur : la demande de direct reste posée tant qu'une page regarde
  (direct.Hub). Les agents déjà installés reprennent seuls à leur retour.
- Serveur : à l'arrêt, 503 + Retry-After: 5 au lieu d'un 200 vide.
- Page : « serveur redémarré il y a peu : l'agent reprend le direct d'ici
  … au plus » (6 min après le démarrage du serveur) au lieu de
  « connexion à l'agent… ». Un agent ancien ne peut pas être réveillé plus
  tôt : rien de ce qu'il envoie entre-temps ne lit la demande de direct.
- Agent : après une erreur, si le serveur gardait la demande ouverte,
  nouvel essai à 5 s, 10 s, 20 s… jusqu'au rythme habituel (5 min), étalé
  ± 20 %. Sinon (ancien serveur, token refusé, arrêt) : comme avant.

Coût :
- Serveur : une comparaison de plus par Reste/Recevoir ; aucune mémoire en
  plus (la page tenait déjà sa place parmi les 50).
- Agent : pendant une coupure du serveur, ~6 demandes de plus dans les
  5 premières minutes (5+10+20+40+80+160 s), puis le rythme habituel ;
  aucune en marche normale. Mémoire : deux variables.
- Page : un champ de plus dans « debut », un test par seconde.

Modèle de menaces :
- Une page ouverte garde la demande de direct posée ; une page = une place
  sur 50 (inchangé), coupée à 15 min, session revérifiée (§ 97). Pas de
  nouvelle surface : il faut déjà être connecté.
- Un relevé n'est accepté que si une page regarde ou si une demande est en
  cours (inchangé dans le principe).
- Nouvel essai rapide de l'agent : borné (doublement jusqu'à 5 min, étalé),
  jamais quand le token est refusé ; les limites par machine et par
  adresse du serveur restent la protection (429 = erreur = attente qui
  double).
- Le décodeur strict de la configuration (champs inconnus refusés, § 5.2)
  n'est pas touché : il n'était pas en cause.

### 183.2 Tuiles de la page Sondes cliquables

- OK, En échec, Lentes : `/probes?filtre=ok|echec|lente` ne liste que les
  sondes dans cet état ; un 2e clic sur la tuile choisie enlève le filtre ;
  la recherche est gardée ; les compteurs ne changent pas. Même principe
  que les tuiles de la page Alertes (§ 182).
- Valeurs du filtre dans une liste fermée ; une valeur inconnue est
  ignorée (toutes les sondes).
- Coût : nul (même requête, une comparaison par sonde).

### 183.3 Seuils par machine

Retour : la page des seuils d'un modèle pour une machine (« Linux —
ansible ») commençait par « Socle de toute machine Linux… » : on croyait
régler toutes les machines Linux ; la page était cachée dans
« Surveillance et modèles » ; certains seuils étaient fixes.
- Page d'une machine : bouton « Seuils d'alerte » en haut (modèle du
  système — linux, freebsd, windows — sinon le premier modèle à seuils).
- Page des seuils : « Seuils de la machine X seulement : les autres
  machines gardent ceux du modèle ou de leur groupe », lien vers les
  valeurs du parc ou d'un groupe (`/templates#modele`).
- Modèle Linux, nouveaux seuils réglables par groupe ou par machine :
  trafic sortant d'une interface (nouvelle règle `LinuxTraficSortantEleve`,
  800 Mbit/s), erreurs réseau (1/s), échanges avec le swap (100 pages/s),
  disque occupé (I/O, 90 % du temps). Valeurs par défaut identiques aux
  anciens seuils fixes : rien ne change sans réglage.
- Coût : une règle de plus (évaluée chaque minute, même forme que le
  trafic entrant) ; trois séries `mirador_modele_parametre` de plus par
  machine Linux.
- Modèle de menaces : inchangé (seuils bornés par le modèle, enregistrés en
  mode administration ou avec le code 2FA, comme les autres).

### 183.4 Release 0.7.6 manquée (paquets introuvables)

- La release 0.7.6 (10/12) a échoué à la compilation : « Unable to locate
  package wixl ». L'image GitHub ubuntu-26.04 du 07/12 n'a plus de liste
  de paquets ; `apt-get install` sans `apt-get update` ne trouve rien.
- Correctif : `sudo apt-get update -qq` avant l'installation de wixl et
  msitools (~10 s de plus par release).
- Le tag v0.7.6 et l'image Docker 0.7.6 (non signée) restent, sans
  binaires ni release GitHub : ne pas les utiliser. Les tags ne peuvent
  pas être déplacés (règle du dépôt) : la version suivante est la 0.7.7.
- Modèle de menaces : inchangé (paquets du dépôt Ubuntu, signés par apt).

### 183.5 Titre de la page d'une machine (capture du 10/12)

- Le bouton « Seuils d'alerte » descendait seul sur une 2e ligne quand le
  bandeau (noyau, paquets, agent…) était long : la colonne du titre se
  réduit maintenant, le bandeau passe à la ligne dedans, le bouton reste en
  haut à droite (`.titre-machine`). Téléphone : inchangé (bouton pleine
  largeur sous le bandeau).
- « En attente (1) · » : le « · » restait seul en bout de ligne (le texte
  d'aide passe toujours à la ligne) ; retiré.
- Coût : quelques lignes de CSS. Modèle de menaces : inchangé.

### 183.6 Onglet « Système » sur la page d'une machine

Retour : Paquets et Services rangés dans « Activité » (« c'est normal ? »).
- Nouvel onglet **Système** (après Activité) : ce qui est installé et
  tourne sur la machine. Paquets à mettre à jour, Tâches planifiées
  (ajoutées à la demande de l'utilisateur : timers, conteneurs ponctuels,
  sauvegardes) et Services, avec leurs pastilles (tâches à regarder,
  services en échec, paquets de sécurité).
- **Activité** garde ce qui s'est passé : dernières alertes, changements,
  volume des logs. Le résumé des tâches reste dans Vue d'ensemble.
- Onglet affiché seulement si la machine envoie paquets, tâches ou
  services. Un lien vers `#paquets`, `#taches` ou `#services` (dont
  « Détail » du résumé des tâches) ouvre l'onglet Système (le script
  des onglets cherche le panneau de la cible). Ancre `#systeme` libre
  (aucun bloc de la page ne porte cet id, cf. retour du 30/11 sur `#reseau`).
- Coût : aucun (même HTML, rangé autrement). Modèle de menaces : inchangé.

### 183.7 Case « Mises à jour de sécurité » (page Machines)

Retour : « Machines à mettre à jour : 20 — 21 paquets en tout, dont 2 de
sécurité (proxy) » : un seul paquet normal sur presque toutes les machines
noyait ce qui demande d'agir. « Il faudrait mettre que les maj de sécu ».
- Case renommée **Mises à jour de sécurité** : le grand chiffre compte les
  machines qui ont au moins un paquet de sécurité ; dessous, ces machines
  avec leur nombre (« proxy (2 paquets) »), puis en petit « + 19 machines
  avec des mises à jour normales ». Rien en sécurité : « aucune » ; rien du
  tout : « tout est à jour ». Trait orange seulement s'il y a de la sécurité.
- Clic : filtre `securite` (machines à paquets de sécurité), avec un lien
  « Toutes les mises à jour » (filtre `paquets`, gardé). Sans sécurité, la
  case mène directement au filtre `paquets`.
- Coût : un entier de plus par machine dans la liste (déjà lu avec le
  nombre de paquets). Modèle de menaces : inchangé (lecture seule).

## 184. Page Alertes : « Vérifier » sur chaque ligne, résultat instantané, prochain contrôle (10/12, demande de l'utilisateur) **[Publié en 0.7.10, à valider]**

Demandes du 10/12 : « Vérifier maintenant directement sur la page
Alertes, et le rendre instantané si possible » ; « afficher également le
prochain check, quand il aura lieu ».

### 184.1 Bouton « ↻ Vérifier » sur chaque ligne

- Vues Par machine, Par règle et Par site : bouton à côté de « Graphique »
  pour toute alerte d'une machine à agent qui sait le faire (capacité
  `verifier`, agent 0.6.19 ou plus). Agent trop ancien, équipement,
  sonde, collecteur : pas de bouton (la raison reste sur la page de
  l'alerte ; un bouton grisé n'expliquait rien sur téléphone, retour du
  21/11). Admin seulement, sans code 2FA, une demande par minute et par
  machine : mêmes règles que le § 127, même action `verifier`.
- **Sans recharger la page** : le script envoie la demande (réponse JSON
  quand l'en-tête `X-Requested-With: mirador` est présent), le bouton
  devient « ↻ Vérification… », puis il lit l'état chaque seconde sur
  `GET /machines/{nom}/verify` (petit JSON : `attente`, `fait`,
  `sans-reponse`, 35 s au plus). Dès le résultat : la liste est rechargée
  une fois et un message s'affiche au-dessus (« gladys vérifiée (relevé
  reçu à 10:42:07) : plus aucune alerte en cours », ou « 1 alerte
  toujours en cours », ou « pas de réponse de l'agent »).
- Lire un petit JSON chaque seconde plutôt que la liste : la liste calcule
  jusqu'à 30 mini-courbes (requêtes de métriques) ; l'état ne lit que la
  mémoire.
- Sans script : formulaire classique, retour sur la page Alertes (la page
  de retour accepte désormais `/alerts?…`, en plus de `/alerts/…` et
  `/machines/…`).
- Liste rechargée pendant l'attente (30 s, autre onglet) : la ligne
  affiche « ↻ Vérification… » et le script reprend le suivi.

### 184.2 Résultat instantané

Avant (§ 127) : alertes réévaluées 6 s puis 25 s après le clic, résultat
montré au plus tôt 8 s après.

Maintenant :
- L'agent renvoie le numéro de la demande sur sa demande de configuration
  suivante (en-tête `X-Mirador-Verifie`, déjà envoyé) : c'est l'**accusé**,
  il a lancé son relevé complet. Le premier lot de métriques reçu **après**
  l'accusé est le relevé demandé (un envoi déjà en route avant ne compte
  pas).
- L'ingestion appelle `ApresMetriques` après chaque lot rangé ; pour ce
  relevé, le moteur d'alertes est réveillé **tout de suite** (évaluation
  de toutes les règles).
- Le résultat est montré dès que cette évaluation est finie (heure de fin
  gardée par le moteur, `EvalueLe`) : en pratique 1 à 3 s après le clic
  (temps du relevé complet de l'agent). Les réévaluations à 6 s et 25 s
  restent en secours (assistant root, agent sans accusé).
- Moteur : un réveil arrivé moins de 5 s après le précédent était
  **perdu** ; il est désormais repoussé à la fin des 5 s (un seul en
  attente). Toujours une évaluation complète toutes les 5 s au plus.
- Rien ne change côté agent : fonctionne avec les agents déjà installés
  (0.6.19 ou plus).

### 184.3 Prochain contrôle

- Sous « il y a 4 min » de chaque ligne : « prochain contrôle dans 42 s »,
  prochaine évaluation de la règle par le moteur (heure exacte, tenue par
  le moteur), décomptée chaque seconde par le script.
- Le serveur donne les secondes restantes (pas l'heure : aucun écart
  d'horloge avec le navigateur) et l'intervalle de la règle : à
  l'échéance, « contrôle en cours… » 2 s, puis l'échéance suivante, sans
  requête.
- Limite : la règle est évaluée sur les dernières données reçues. Les
  conteneurs Docker sont relevés par l'agent toutes les 60 s (collecteurs
  lents) : une réparation peut donc attendre ce relevé, d'où le bouton.

### Coût

- Par lot de métriques reçu : une lecture d'une table en mémoire sous
  verrou, **24 ns, 0 allocation** (`BenchmarkMetriquesRecues`).
- Par ligne de la page Alertes : prochain contrôle **30 ns, 0 allocation**
  (`BenchmarkProchainControle`) et état de la vérification (lectures en
  mémoire) ; la liste des machines est déjà lue par la page.
- Par clic : 35 lectures d'état au plus (0,45 ms chacune mesurée en test),
  une évaluation complète des règles de plus, une liste rechargée.
- Navigateur : un minuteur d'une seconde, aucune requête pour le compte à
  rebours. Agent : rien de plus qu'au § 127.

### Modèle de menaces

- Rien de nouveau envoyé à l'agent : le bouton ne fait toujours que le
  réveiller, sans paramètre (jamais d'exécution à distance).
- `GET /machines/{nom}/verify` : admin seulement (comme le bouton), ne
  renvoie que l'état et un message fixe (nom de la machine, heure) ;
  machine inconnue : 404. La réponse JSON du POST garde le contrôle CSRF
  (en-tête `X-CSRF`) et la limite d'une demande par minute.
- Un lot de métriques ne peut que déclencher une évaluation de plus, une
  fois par demande d'un admin et dans la minute qui suit ; le moteur reste
  limité à une évaluation complète toutes les 5 s.
- Page de retour : chemins du même site seulement (`/alerts?`, `/alerts/`,
  `/machines/`), sans `//`, `\`, retour à la ligne, 300 caractères au plus.

## 185. Conteneurs Docker vus en direct par l'agent (10/12, demande de l'utilisateur) **[Publié en 0.7.10, à valider]**

Demande du 10/12 : « rendre les choses plus instantanées » ; proposition
validée : l'agent écoute les événements Docker, comme il écoute systemd
(§ 98). Avant : un conteneur arrêté (ou relancé) n'était vu qu'au relevé
Docker suivant (collecteur lent, 60 s), puis à l'évaluation de la règle
(jusqu'à 1 min) : jusqu'à 2 min.

### 185.1 Agent : flux des événements

- `GET /events` par le proxy Docker en lecture seule (même adresse que les
  métriques et les logs), filtré par Docker lui-même :
  `type=container`, actions `start`, `die`, `kill`, `oom`, `health_status`.
  Connexion gardée ouverte, une goroutine ; coupée (relais redémarré,
  10 min sans événement : `timeout server` du relais), elle est rouverte
  avec `since` = heure de la coupure : rien de perdu entre-temps. Erreur :
  nouvel essai à 5 s, doublé jusqu'à 5 min.
- Seulement si Docker est configuré et ses métriques relevées.
- Lecture **ligne par ligne, tampon borné à 64 Kio** (format du flux
  Docker : une ligne JSON par événement) ; une ligne plus longue est
  sautée. Seuls le nom du conteneur et le code de sortie sont lus ; nom
  vérifié (`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`).
- Classement :
  - **panne** (`docker`, notée côté serveur) : arrêt avec un code non nul
    sans arrêt demandé juste avant, tué faute de mémoire, test de santé
    en échec ;
  - **simple changement** (`docker-etat`, non noté) : démarrage, arrêt avec
    le code 0, arrêt **demandé** (`docker stop`, `docker rm -f`,
    `compose down` ou recréation : un événement `kill` dans les 30 s
    avant), de nouveau sain.
  Ainsi les conteneurs ponctuels (sauvegardes, tâches) et les mises à jour
  ne remplissent pas le journal des événements.
- Seulement les **changements** (pas deux fois la même action d'affilée),
  6 par minute et par conteneur au plus (conteneur qui redémarre en
  boucle) ; état gardé pour 1 000 conteneurs au plus.
- Chaque changement : relevé urgent **avec Docker** (`ReveillerDocker`,
  d'habitude Docker est un collecteur lent) et événement envoyé au
  serveur. L'envoi part avant le relevé.
- Relevés urgents : un toutes les **5 s** au plus (avant : un par
  intervalle, 30 s). Un conteneur arrêté puis relancé 5 s plus tard est vu
  les deux fois. Une rafale reste bornée (5 s, et la limite par objet).
- Débit vers le serveur : les simples changements ont leur propre seau
  (20 d'un coup, puis un toutes les 3 s) : un `docker compose up` ne prive
  pas les vraies pannes de leur débit, et leur perte n'est pas signalée
  (le relevé suit). Serveur trop ancien (400) : message de débogage seulement.

### 185.2 Serveur

- Types `docker` et `docker-etat` acceptés (nom vérifié comme une unité
  systemd, texte borné). `docker` est noté comme une panne (journal des
  événements, « Vu tout de suite » sur la page de l'alerte : « Conteneur
  postgres arrêté, code de sortie 137 (vu par l'agent en direct) »,
  « … tué faute de mémoire », « … test de santé en échec »).
  `docker-etat` n'est pas noté.
- Dans les deux cas, les alertes sont réévaluées **dès le lot de métriques
  qui suit** (même mécanisme que « Vérifier maintenant », § 184), sans la
  limite d'un réveil par minute et par machine des pannes systemd. Si le
  relevé est arrivé avant l'événement, réévaluation tout de suite aussi.
  Le moteur reste limité à une évaluation complète toutes les 5 s.
- Résultat : alerte « conteneur arrêté » ouverte (après sa durée « pour »)
  ou fermée **en quelques secondes**.

### 185.3 Relais Docker (script d'installation)

- La liste blanche du relais HAProxy (§ 126, revue du 28/11) ajoute
  `/events` (GET seulement, avec ou sans préfixe de version). Test :
  `TestListeBlancheRelais` (chemins permis et refusés).
- **Machines déjà installées** : relancer le script d'installation de
  l'agent (il réécrit la configuration du relais ; l'empreinte change, le
  conteneur `mirador-docker-proxy` est recréé). Sans cela, l'agent reçoit
  403, l'écrit une fois au journal (« événements Docker refusés par le
  relais : relancer le script d'installation… ») et réessaie toutes les
  30 min ; tout le reste marche comme avant.
- Proxy tecnativa réglé par variables : `EVENTS=1` (valeur par défaut de
  l'image).

### Essais

- Unitaires : classement, limite par conteneur, ligne trop longue, reprise
  `since`, 403, relevé urgent avec Docker, événements côté serveur, textes.
- **Réel** (Docker 29 dans la session, relais HAProxy lancé avec la
  configuration exacte du script) : plantage d'un conteneur (`exit 3`) →
  panne « code 3 » ; `docker stop` → simple changement (« code 137 ») ;
  `docker start` juste après → vu ; `docker rm -f` → simple changement ;
  test de santé en échec → panne. Événements reçus moins de 50 ms après
  l'action ; `/images` refusé (403) par le relais, `/events` permis.
- Pas d'essai de bout en bout avec le serveur (couvert par morceaux).

### Coût

- Agent, au repos : une connexion ouverte et une goroutine, **≈ 70 Kio**
  (mesuré : +80 Kio avec le faux serveur de l'essai), 0 CPU.
- Par événement : **2,1 µs, 138 octets, 2 allocations**
  (`BenchmarkEvenementDocker`), plus un relevé urgent (collecteurs rapides
  et Docker) au plus toutes les 5 s.
- Serveur : rien de plus au repos ; par événement, une requête légère et
  au plus une évaluation complète des règles (5 s au plus entre deux).
- Relais : une connexion de plus par machine.

### Modèle de menaces

- L'agent n'envoie que `GET /events` (et les GET existants) ; rien n'est
  exécuté, rien n'est reçu du serveur. Toujours aucune commande à distance.
- `/events` montre aussi les actions sur les images, réseaux, volumes et
  les `exec` (avec leur commande) à qui le demanderait sans filtre : le
  relais reste réservé aux comptes root et `mirador-agent` (iptables,
  § 126) ; l'agent ne demande que les conteneurs et ne lit que le nom et
  le code de sortie (les étiquettes ne sont pas lues).
- Flux anormal (relais compromis) : tampon borné, nom vérifié, 6
  événements par minute et par conteneur, 1 000 conteneurs suivis au
  plus, débit borné vers le serveur ; côté serveur, 30 événements par
  minute et par machine (existant) et le moteur limité à une évaluation
  toutes les 5 s.

## 186. Alerte UniFi en double : ancienne règle sans machine non remplacée (11/12, retour de l'utilisateur) **[Fait, à valider]**

- Constat : deux alertes pour la même mise à jour de firmware
  (« Borne 1 ») : « UniFi : mise à jour disponible » (ancienne règle
  importée, colonne Machine vide) et « Réseau mise à jour disponible »
  (modèle UniFi, machine `unifi`), alors que le modèle déclare remplacer
  l'ancienne (`remplace`, § 24.2).
- Cause : l'ancienne règle regroupe par `name` seulement
  (`max by (name) (…)`) : ses séries n'ont pas d'étiquette `instance`.
  Le filtre du remplacement (`unless on (instance)
  mirador_machine_regle_remplacee{…}`) ne peut pas les rattacher à une
  machine et les laissait passer.
- Fait : un deuxième filtre, `unless on (instance) group(…)`.
  `group(…)` n'a aucune étiquette, donc il ne vise que les séries sans
  `instance` : elles sont retirées dès qu'au moins une machine porte le
  modèle qui remplace la règle. Les séries qui ont une `instance` suivent
  le premier filtre, comme avant (une machine sans le modèle garde son
  alerte). Une règle de modèle n'est jamais filtrée.
- Limite acceptée : une ancienne règle sans `instance` qui couvrait aussi
  des appareils non suivis par le modèle se tait pour eux ; le modèle les
  couvre normalement (ici : tous les appareils UniFi du collecteur).
- Coût : un `group()` sur une série par machine, seulement pour les
  règles remplacées ; négligeable.
- Menaces : rien de nouveau (texte de requête fixe, nom de règle déjà
  vérifié).
- Tests : `TestRemplaceeSansInstance` (échoue sans la correction : les deux
  alertes restent), `TestExprRemplacee`.
- Après la mise à jour du serveur : l'alerte « UniFi : mise à jour
  disponible » se termine au contrôle suivant ; « Réseau mise à jour
  disponible » reste tant que le firmware n'est pas installé.

## 187. IPAM : nom UniFi des appareils hors ligne (11/12, retour de l'utilisateur) **[Fait, à valider]**

- Constat : `192.168.20.10` (MAC `8c:51:09:…`) vue par ARP, sans nom, « inconnu »,
  alors qu'UniFi la connaît sous le nom « Aspirateur Robot ».
- Cause : le collecteur lit `stat/sta`, qui ne donne que les clients
  **connectés**. L'aspirateur est hors ligne dans UniFi : son nom n'est
  jamais arrivé à l'IPAM (l'ARP ne donne pas de nom).
- Fait :
  - collecteur : lecture de `rest/user` (clients connus du contrôleur,
    connectés ou non), sans garder ceux qui n'ont pas d'alias saisi ;
    relue au plus toutes les 10 min (liste gardée entre deux relevés) ;
    série `mirador_unifi_client_connu{name, mac, site_name}`, ajoutée en
    dernier dans le lot. Une erreur sur `rest/user` ne fait pas échouer le
    relevé (liste précédente gardée, vide au début) ;
  - serveur (IPAM) : une adresse sans nom prend le nom UniFi de sa MAC,
    au tour même (compté comme un alias : la priorité réglée des noms
    s'applique) et pour les lignes déjà rangées qui ne sont plus vues
    (appareil hors ligne). Un nom déjà trouvé n'est jamais remplacé par
    cette voie ;
  - page Adresses IP, bloc Sources : « N nom(s) d'appareils connus, même
    hors ligne ».
- Bornes : 20 000 clients décodés au plus par lecture, 2 000 nommés gardés
  (collecteur) ; 10 000 noms au plus côté serveur ; réponse de 16 Mio au plus
  (comme les autres lectures).
- Coût mesuré (`BenchmarkClientsConnus`, 5 000 clients connus, ≈ 1 Mio de
  JSON, 2 000 nommés) : 7 ms de CPU et ~360 Kio alloués par lecture, une
  fois toutes les 10 min ; mémoire gardée : la liste des nommés (~100 o
  chacun). Séries : une par client nommé (quelques dizaines chez soi).
  Serveur : une requête de plus par tour IPAM (toutes les 5 min) et une
  lecture des lignes sans nom.
- Menaces : lecture seule (GET), mêmes droits que les autres lectures
  (compte en lecture seule ou clé API). Noms : texte d'étiquette nettoyé
  et coupé à 64 caractères, affiché échappé. Un nom saisi dans UniFi peut
  être trompeur : c'est déjà le cas des alias de `stat/sta`.
- Tests : `TestClientsConnus` (nommés seulement, liste gardée, panne sans
  échec), `TestClientsConnusBornes`, `TestNomsConnusUniFi` (au tour, ligne
  ancienne, nom existant gardé, état).
- À faire chez l'utilisateur : mettre à jour le serveur **et** le
  collecteur (`collecteur-lan`) ; le nom apparaît au tour IPAM suivant.

## 188. Repères de changements sur les tableaux à plusieurs machines (11/12, idée de Datadog) **[Fait, à valider]**

Idée reprise des « change overlays » de Datadog : idée seulement, aucun code.

- Avant : les pointillés des changements (§ 31, § 47) n'existaient que sur
  les courbes de la fiche machine.
- Fait : sur les courbes des tableaux (tous les tableaux, toutes les
  machines ou une sélection), pointillés des changements repérés
  (paquets, noyau, conteneurs, redémarrages, agent) des **machines
  présentes dans la courbe** ; au survol « web1 — Paquets : 14 paquets mis
  à jour ». Courbe sans étiquette `instance` (somme par mode…) : la
  machine du filtre, s'il n'y en a qu'une.
- Pas les bandes d'alerte ni les réglages de l'interface : sur 20 machines,
  elles couvriraient la courbe. 20 repères au plus (les plus récents).
- La fiche machine garde ses annotations complètes (`annoter=1`).
- Coût : une requête SQL par courbe (table `changements`, index sur `le`,
  `machine IN (…)` de 50 noms au plus), gardée 30 s. Mesuré
  (`TestCoutAnnotationsParc`, `MIRADOR_MESURE=1`, 180 000 lignes, 2 000
  machines, 50 dans la courbe) : 0,16 ms (6 h) à 0,2 ms (30 jours) par
  courbe, 25 Kio alloués. Navigateur : rien de neuf (dessin existant).
- Menaces : seules les machines du périmètre du compte (§ 176) sont lues
  (séries déjà filtrées, puis `voit()`) ; noms vérifiés
  (`reValeurVariable`) ; requête paramétrée ; textes échappés à
  l'affichage (dessin canvas et `textContent`).
- Tests : `TestAnnotationsEtDisques` (machine de la courbe, autre machine
  exclue, hors période exclue, sans alerte, traduction anglaise).

## 189. Page d'une alerte : changements juste avant (11/12, idée de Datadog / New Relic) **[Fait, à valider]**

Idée reprise du lien « alerte ↔ déploiement » de Datadog et New Relic :
idée seulement, aucun code.

- Avant : le message d'alerte disait déjà « 🔧 12 min avant : 14 paquets
  mis à jour » (§ 47, dernier changement de l'heure), mais la page de
  l'alerte ne montrait rien.
- Fait, page d'une alerte d'une machine :
  - bloc « Changements avant l'alerte » : changements repérés et réglages
    faits dans l'interface pour la machine dans les **24 h avant** le
    début (et 10 min après : un changement est noté au relevé suivant de
    l'agent), 8 lignes au plus, regroupées comme sur la fiche machine,
    avec l'écart (« 12 min avant », « juste après ») et un lien vers tous
    les changements de la machine ; pas de bloc s'il n'y a rien ;
  - courbe « Valeur suivie sur 24 h » : mêmes repères que la fiche
    machine (alertes, redémarrages, versions, changements), sans la
    pastille d'âge.
- Coût : à l'ouverture de la page seulement : une requête SQL (index
  `machine, le`), une lecture de l'audit, et les annotations de la machine
  (déjà mesurées au § 31, gardées 30 s).
- Menaces : la page n'est montrée qu'aux comptes qui voient la machine
  (§ 176, déjà vérifié) ; textes venus des machines échappés par les
  gabarits ; lecture seule.
- Tests : `TestChangementsAvantAlerte` (écart, ordre, autre machine et
  changement trop ancien exclus, pas de bloc vide),
  `TestCourbeAlerteModele` (repères sans pastille d'âge).

## 190. « Inhabituel pour cette heure-ci » (11/12, idée de Datadog / New Relic) **[Fait, à valider]**

Idée reprise des « anomaly monitors » de Datadog et de la « baseline » de
New Relic : idée seulement, aucun code.

- Besoin : un seuil fixe (CPU > 90 %) ne voit pas un CPU à 60 % un
  après-midi sur une machine qui tourne d'habitude à 10 %, et crie chaque
  nuit pendant une sauvegarde normale.
- Mesures suivies, une valeur par machine (paquet `habitudes`) : CPU (%),
  mémoire utilisée (%), réseau (entrant + sortant, bit/s, interfaces
  virtuelles exclues comme la courbe « Trafic »), disque (lu + écrit, o/s).
- Habitude : pour chaque heure de la journée (fuseau de l'interface), les
  moyennes horaires des **14 derniers jours**, heure voisine comprise (3
  valeurs par jour) → 10 %, médiane, 90 %. Connue à partir de 15 valeurs
  (~5 jours). Moyenne horaire exacte sans sous-requête : `rate(…[1h])` des
  compteurs, `avg_over_time(…[1h])` de la mémoire, au pas d'une heure.
  Lecture dans la base brute et les agrégats (comme les courbes).
- Comparaison toutes les 5 min : moyenne des 15 dernières minutes.
  - inhabituel si au-dessus de « 90 % habituel + max(plancher, moitié de
    l'écart habituel) » ; planchers : CPU +20 points, mémoire +15 points,
    réseau +20 Mbit/s, disque +20 Mo/s (pas d'alerte pour 3 % de plus sur
    une machine calme) ;
  - réseau seulement : inhabituellement bas sous le quart du « 10 %
    habituel », si celui-ci dépasse 2 Mbit/s (service arrêté, lien coupé).
- Sorties :
  - séries écrites chaque minute par le serveur (instance de la machine) :
    `mirador_habitude_valeur`, `mirador_habitude_haut`,
    `mirador_habitude_bas` (réseau), étiquette `mesure` ;
  - règles **Inhabituel** et **InhabituelBas** (gravité info, « pour »
    30 min), réglables dans Règles ; la page de l'alerte trace la valeur et
    la limite (décomposition « valeur > limite » existante) et montre les
    changements juste avant (§ 189) ;
  - zone grise « habituel à cette heure-ci » sous les courbes CPU et
    Mémoire d'une seule machine (champ `habitude` d'un panneau de
    tableau, réutilisable).
- Limites connues : pas de différence semaine / week-end (14 valeurs par
  heure seulement ; à revoir avec plus d'historique) ; une habitude prise
  pendant un incident long le rend « normal » jusqu'à ce qu'il sorte des
  14 jours.
- Coût :
  - calcul de l'habitude **une fois par jour** (et au démarrage ; nouvel
    essai après 1 h en cas d'échec) : 4 requêtes par paquet de 20 machines.
    Mesuré (`TestCoutHabitudes`, `MIRADOR_MESURE=1`, 50 machines, 14 jours
    à un point par minute) : 0,5 s de CPU, ~100 Mio alloués au total
    (~8 Mio par requête, rendus aussitôt) ;
  - comparaison toutes les 5 min : 2,5 ms, 1,4 Mio alloués (50 machines) ;
  - mémoire gardée : 24 plages par machine et par mesure (~770 o) :
    150 Kio pour 50 machines, 6 Mio au plus (2 000 machines ; au-delà,
    rien n'est calculé) ;
  - séries : 2 à 3 par machine et par mesure, 12 au plus par machine
    (600 pour 50 machines, ~2 % de l'objectif de 25 000) ;
  - navigateur : une zone de plus sur deux courbes de la fiche machine.
- Menaces : aucune entrée nouvelle (lecture des métriques déjà reçues) ;
  noms de machines filtrés (`^[A-Za-z0-9 ._:/@+-]{1,128}$`) et échappés
  dans l'expression régulière PromQL ; requêtes bornées par le lecteur
  (séries, points, 10 s, 2 à la fois) ; un agent compromis peut fausser
  sa propre habitude (comme ses propres mesures), pas celle des autres ;
  les noms `mirador_habitude_*` sont réservés au serveur (refusés à
  l'ingestion : un agent ne peut ni lever ni cacher l'alerte d'une autre
  machine). Règles écrites avec `max by` / `min by` (instance, mesure) :
  une série en double ne les met pas en erreur.
- Tests : `TestHabitudes` (habitude par heure, sauvegarde de nuit apprise,
  CPU inhabituel l'après-midi, réseau coupé, pas d'habitude sous 5 jours,
  rythme, état périmé), `TestPaquets`, `TestLimites`,
  `TestHabitudeCourbe` (zone grise d'une seule machine).

## 191. Revue de l'interface du 11/12 (demande de l'utilisateur) **[Bugs corrigés ; améliorations faites au § 192, à valider]**

Parcours automatique de la démo (450 pages, bureau et téléphone :
statut, erreurs JavaScript, requêtes en échec, débordement horizontal,
identifiants en double, champs sans libellé), puis captures des pages
principales. Résultat : aucune erreur JavaScript, aucun débordement sur
téléphone, aucun identifiant en double (travail du § 182 tenu).

### 191.1 Bugs corrigés
- **Lien mort** : page Alertes, vue « par machine » : le groupe des alertes
  du serveur lui-même (`mirador-server`, ex. sonde vue de l'extérieur)
  menait à `/machines/mirador-server` (404) ; il mène à « Santé de
  mirador », comme ailleurs (`lienMachine`).
- **Réglages** : les cartes sans état (Mise à jour du serveur, Page de
  statut, IPAM, Connexion unique) montraient une jauge vide (état absent
  = jauge à 0) ; plus de jauge sans état.
- **Historique des alertes** : « Valeur max » écrite `1.797e+09` ; écrite
  maintenant `1,8 G` (3 chiffres et un multiple ; `valeurCourte`).
- **Tutoiement** : « Nouvelles depuis ta dernière visite », « sur ton
  poste » → « votre » (l'interface vouvoie partout ailleurs).
- Coût : nul (mise en forme d'un nombre, quelques entrées de map).
- Tests : `TestValeurCourte`, lien du serveur dans le test des groupes
  d'alertes, une seule jauge sur l'accueil des réglages (échoue sans la
  correction : 5 jauges).

## 192. Améliorations de l'interface après la revue du 11/12 (accord de l'utilisateur : « oui tout ») **[Fait, à valider]**

Les 4 améliorations proposées au § 191.

### 192.1 Page Alertes trop longue
- Sur téléphone, la page faisait ~37 000 px, surtout la liste des
  alertes passées (100 lignes en cartes).
- « Toutes les alertes passées » est un bloc repliable, **replié par
  défaut**, avec le nombre de lignes (« 100 et plus » si la page est
  pleine). Il s'ouvre d'office quand on arrive avec un filtre (règle,
  machine, sonde, application, conteneur) ou une page suivante : c'est
  ce qu'on est venu voir. Le seul filtre de gravité ne l'ouvre pas (il
  sert d'abord aux alertes en cours). Ouvert ou fermé est retenu par le
  navigateur (`data-memoire-ouvert`, comme les autres blocs).
- « Les plus bruyantes » (sous la frise) devient aussi repliable, avec
  son nombre.
- Résultat sur la démo : 1 000 px sur grand écran, 3 700 px sur
  téléphone (au lieu de ~37 000).

### 192.2 Page d'une machine : sections vides
- Constat : les courbes sans données étaient déjà regroupées (§ 29),
  mais pas les **tableaux** vides (Docker sur une machine sans Docker,
  pare-feu non suivi) ; et une section dont tout est vide (Températures
  et Docker sur un VPS) gardait son titre et sa ligne « Pas de données ».
- Un tableau vide est regroupé comme une courbe vide (classe
  `panneau-vide`), **sauf** ceux dont la liste vide veut dire « tout va
  bien » (Unités en échec, Actives au démarrage arrêtées) : nouveau champ
  `vide_ok` dans la définition du panneau, posé sur ces 3 tableaux
  (Serveurs Linux, Proxmox). Un tableau perso sans `vide_ok` vide est
  regroupé.
- Une section dont tous les panneaux sont vides est masquée ; une seule
  ligne en bas les nomme (« Sections sans données : Températures,
  Docker. ») avec le même bouton « Afficher » qui montre tout.
- Vaut aussi pour les pages de tableaux de bord (même code).

### 192.3 Réglages : état des 4 cartes qui n'en avaient pas
- Mise à jour du serveur : version en service ; « X disponible »
  (orange) ou « à jour » si la dernière version a déjà été lue (aucun
  appel réseau en plus : valeur gardée par la page de mise à jour) ;
  « dernière mise à jour en échec » (rouge) si le fichier d'état de
  `mirador-maj-serveur` le dit.
- Page de statut : « active » + nombre d'applications, ou « désactivée ».
- IPAM : « activé » / « désactivé ».
- Connexion unique : « active », « incomplète : bouton caché » (orange :
  activée mais pas tous les champs) ou « désactivée ».

### 192.4 Historique des alertes : « Valeur max »
- Une règle **oui/non** n'a plus de valeur affichée (la valeur était
  toujours 1 ou 0 : « Service en échec 1 »). Est oui/non une règle sans
  comparaison (absent(), « unless », plusieurs conditions en « or ») ou
  comparée par `==` à un nombre, ou à `time()` (échéance : la valeur est
  une date). `!= 0` garde sa valeur (code de sortie
  d'une tâche) ; `> 0` aussi (un nombre : OOM, paquets de sécurité).
- Les autres ont leur **unité**. Source sûre : une règle de modèle
  compare la valeur à `mirador_modele_parametre{modele, parametre}` ;
  l'unité de ce paramètre (%, °C, ms, Mbit/s, Mo, jours, heures) est
  celle de la valeur. Sinon, seulement les noms sans ambiguïté
  (`…_celsius`, `…temperature`, `…_percent`). Sinon rien : l'ancienne
  devinette (`uniteDeRegle`, gardée pour les courbes) donnait « s » pour
  la charge (à cause de `node_cpu_seconds_total` dans le diviseur), « % »
  pour le ping en ms, « octets » pour le trafic en Mbit/s ; une fausse
  unité est pire que pas d'unité.
- Vérifié sur les 141 règles livrées : 37 avec unité, 45 oui/non, aucune
  unité fausse relevée.

### Coût
- Alertes : une lecture des règles (déjà faite par la page pour les
  alertes en cours) et 7,6 µs par ligne d'historique (analyse PromQL),
  soit < 1 ms pour 100 lignes, à l'affichage seulement.
- Réglages : lecture d'un petit fichier d'état et de 3 réglages en base
  par affichage de la page.
- Machine : rien côté serveur ; une boucle sur les sections dans le
  navigateur après chaque courbe chargée (quelques dizaines d'éléments).
- Aucune donnée stockée en plus, aucune requête réseau en plus.

### Menaces
- Rien de nouveau exposé : mêmes pages, mêmes droits. L'unité vient du
  catalogue des modèles (texte fixe ou saisi par un administrateur),
  passée par l'échappement des gabarits. Les noms de sections affichés
  par le JavaScript passent par `textContent` (pas d'HTML).

### Tests
- `TestPageAlertesVue` (replié sans filtre, ouvert avec, pas par la
  gravité), `TestTableauxVidesRegroupes`, `TestValeurHistorique` (oui/non,
  unité par paramètre de modèle, pas d'unité devinée), états des cartes
  dans `TestReglagesUtilisateursSecurite`.
- Vérifié dans la démo (Playwright) : Températures et Docker masquées sur
  un VPS et nommées en bas, « Afficher » les remontre ; aucune erreur
  JavaScript.

## 193. Navigation : fil d'Ariane, Ctrl+K complet, titres lisibles (11/12, demande de l'utilisateur : « fais tout pour navigation ») **[Fait, à valider]**

Revue de la navigation (103 pages parcourues dans la démo, menu actif,
onglets, titre, lien de retour relevés sur chacune).

### 193.1 Constats
- Retour vers la page « au-dessus » irrégulier : « ← Machines », « ← Tâches
  planifiées », « ← Retour à web1 » sur 6 pages, rien sur les autres
  pages de détail (alerte, incident, conteneur, application, sonde,
  règle, tableau, adresses IPAM, installation d'Olvid, réglages).
- Ctrl+K ne connaissait ni Réglages et la plupart de ses pages, ni
  Modèles, Audit, IPAM, Écran mural, « Ajouter une machine », ni les
  règles une à une. Les pages récentes et les favoris y étaient déjà
  (§ 58) : rien à ajouter de ce côté (proposé à tort dans la revue).
- Page d'une règle et onglet du navigateur sur une alerte : nom technique
  (« Règle AgentMuet », « ServiceEnEchec — mirador »).
- Pages pleines « Voir l'erreur » (tâche) et détail d'une machine : pas de
  titre principal (h1) pour les lecteurs d'écran.

### 193.2 Fil d'Ariane
- En haut de chaque page de détail, petit et discret : « Alertes ›
  Incidents › », « Conteneurs › vm-docker › », « Réglages › Notifications
  › », « Machines › pve1 › ». Le titre de la page suit en dessous.
- Calculé d'après l'adresse (`filAriane`, `navigation.go`), au même endroit
  pour toutes les pages ; aucune lecture en base (le titre d'un tableau de
  bord est en mémoire). Pas de fil sur les pages du menu ni sur les pages
  qui sont des onglets d'une même rubrique (Nouvelle règle, Silences,
  Mises à jour des agents, Configuration des agents…).
- Compte limité à un site ou un groupe (§ 176) : seules les étapes qu'il
  peut ouvrir (Machines, une machine, Alertes) sont montrées.
- Les 6 liens « ← … » posés à la main sont retirés (le fil les remplace).
- Masqué à l'impression.

### 193.3 Ctrl+K complet
- Ajoutés : Réglages et chacune de ses pages (genre « Réglage » ; Olvid
  seulement s'il est activé, Olvid et Connexion unique pour les
  administrateurs), Modèles de surveillance, Journal d'audit, Écran
  mural, IPAM (s'il est activé), Explorer (s'il est activé, admin),
  « Ajouter une machine » (action, admin).
- Chaque règle d'alerte par son libellé, suivi du nom technique
  (« Agent muet · AgentMuet ») : on la trouve en tapant l'un ou l'autre.
- Les réglages lisibles en lecture seule (conservation, sauvegardes…)
  sont proposés à tous, comme les pages elles-mêmes.

### 193.4 Titres
- Page d'une règle : « Agent muet » en titre, nom technique en petit à
  côté ; onglet du navigateur « Agent muet — mirador ». Page d'une
  alerte : onglet au libellé de la règle.
- « Voir l'erreur » et détail d'une machine en pleine page : titre h1 (le
  panneau ouvert dans la page garde son h2).

### Coût
- Fil : découpage de l'adresse à chaque page, négligeable.
- Ctrl+K : la liste passe à 221 entrées sur la démo (22 Kio, 4 Kio
  compressés, 8 ms), lue une fois, seulement à l'ouverture de la
  recherche ; une lecture des règles en plus.

### Menaces
- Rien de nouveau exposé : le fil ne montre que des pages ouvertes au
  compte ; la liste de Ctrl+K suit les droits des pages (admin, compte
  limité refusé comme avant). Noms de machines, de conteneurs et de
  règles insérés comme texte (gabarits échappés, `textContent` côté
  navigateur).

### Tests
- `TestFilAriane` (22 adresses, compte limité), `TestNavigationPages`
  (fil affiché, ancien lien retiré, titre de règle, Ctrl+K complet,
  Olvid absent s'il n'est pas activé), `TestPanneauDetail` (fil et h1 en
  pleine page, h2 dans le panneau).
- Vérifié dans la démo (bureau et téléphone) : fil sur 8 pages de détail,
  Ctrl+K « muet » et « serveur », aucune erreur JavaScript.

## 194. `-diagnostic` : pourquoi une machine n'envoie plus (11/12, demande de l'utilisateur, revue des agents point 1) **[Fait, à valider]**

Avant : `-verifier` ne lisait que la configuration et le token, sans
contacter le serveur. Pour une machine muette, il fallait lire le journal
et deviner (DNS ? pare-feu ? certificat ? token révoqué ? heure ?).

### 194.1 Ce que fait `mirador-agent -diagnostic` (et `mirador-collector -diagnostic`)
Étapes dans l'ordre du chemin d'un envoi, avec les réglages du service
(configuration locale + dernière configuration distante, proxy, MIRADOR_CA,
empreinte de la machine) :
1. **Adresse** du serveur (MIRADOR_SERVEUR ; sinon la destination des
   métriques) ; `http://` signalé (token en clair).
2. **Proxy** utilisé (MIRADOR_PROXY, interface, HTTPS_PROXY), mot de passe
   masqué.
3. **DNS** du serveur (ou du proxy) : nom inconnu / DNS muet.
4. **TCP** : connexion refusée (rien n'écoute) / pas de réponse (pare-feu)
   / réseau injoignable.
5. **TLS** : autorité inconnue (→ MIRADOR_CA, ou proxy filtrant), nom
   absent du certificat (noms présents affichés), expiré ; attention si
   le certificat finit dans moins de 14 jours. À travers un proxy : vérifié
   avec la requête suivante.
6. **Token** : une requête authentifiée (GET de la version assignée,
   `/api/agent/v1/update`). Réponse lue avec les textes fixes du serveur :
   accepté ; token refusé ; adresse non autorisée ; lié à une autre
   machine ; limité (429) ; occupé (503). Et ce qui ne vient pas de
   mirador : 404 (reverse proxy qui ne transmet pas `/api/agent/`), 502
   / 504, redirection (non suivie : elle ferait perdre le token), 401/403
   sans le texte de mirador (équipement devant mirador qui bloque).
7. **Heure** : en-tête `Date` du serveur comparé à l'heure locale au
   milieu de la requête ; mêmes seuils que le serveur (≤ 30 s bon, ≤ 10 min
   corrigé, au-delà données refusées).
8. **Tampon** : lots en attente sur le disque (nombre, taille, plus ancien).

Après un échec réseau, les étapes suivantes sont sautées (même cause) ; le
tampon est toujours regardé. Sortie : une ligne par étape
(`[OK]`, `[ATTENTION]`, `[ÉCHEC]`, `[-]`), le conseil sous chaque problème,
puis un verdict (« l'envoi est bloqué à l'étape « TLS ». À faire : … »).
Code de sortie 1 si une étape bloque (utilisable dans un script).
Sous Windows, « connexion refusée » est reconnue à son texte (l'erreur
n'est pas `ECONNREFUSED`).

### Coût
- Binaire : +60 Kio (9,54 → 9,60 Mo). Rien quand le service tourne : le
  code n'est lancé qu'à la main.
- Une exécution : une résolution DNS, une connexion TCP, une poignée de
  main TLS, une requête HTTP (réponse < 1 Kio), lecture du dossier du
  tampon.

### Menaces
- **Lecture seule** : la seule requête authentifiée est la demande de
  version, qui ne modifie rien côté serveur (elle note seulement « vue à
  telle heure depuis telle adresse », comme le service). Pas de battement,
  pas de données, pas de téléchargement.
- Le token n'est jamais affiché (vérifié par les tests) ; le mot de passe
  du proxy est masqué (`Redacted`).
- Redirections refusées : le token n'est pas envoyé ailleurs.
- Textes venus du réseau ou d'erreurs nettoyés (caractères de contrôle
  retirés : pas de séquence d'échappement dans le terminal), 160
  caractères au plus ; réponse lue sur 512 octets au plus.
- Aucun port ouvert, aucune commande exécutée ; lancé par l'administrateur
  sur la machine, jamais par le serveur.

### Tests
- `internal/agent/diagnostic` : tout va bien (en-têtes du service,
  empreinte), 7 refus du serveur ou d'un équipement devant, 429, autorité
  inconnue (suite sautée), nom absent du certificat, DNS inconnu / muet,
  port fermé, heure (bonne, corrigée, refusée), token absent / enrôlement
  en attente, sans mirador-server, proxy qui refuse (mot de passe masqué),
  tampon (lots du collecteur compris), nettoyage des textes.
- `cmd/mirador-agent` : `-diagnostic` de bout en bout (code 1, token non
  affiché). Compilé pour Windows, FreeBSD, Linux arm64.
- Doc : « Problèmes courants » (agents, FR/EN), commandes utiles Windows
  et FreeBSD.

## 195. Coupures d'envoi : quand et pourquoi (11/12, demande de l'utilisateur, revue des agents point 2) **[Fait, à valider]**

Avant : après une coupure, la fiche machine montrait un trou dans les
courbes (et l'alerte « agent muet ») sans dire pourquoi ; la cause n'était
que dans le journal de la machine.

### 195.1 Agent et collecteur
- `envoi.Coupures` suit l'expéditeur des métriques : premier échec = début
  (heure, cause) ; échecs suivants comptés, cause nouvelle ajoutée (3 au
  plus, dans l'ordre : « délai dépassé, puis passerelle ») ; dernier code
  HTTP gardé ; premier envoi réussi = fin. Gardée si elle a duré au moins
  1 min ; 20 au plus.
- Cause : code fixe du protocole, pas de texte libre (`dns`, `refus`,
  `delai`, `injoignable`, `tls`, `proxy`, `token`, `adresse`, `horloge`,
  `limite`, `occupe`, `passerelle`, `http`, `reseau`). Un 503 avec le
  texte de mirador = « serveur occupé » ; un 502/504 ou un 503 en HTML =
  « reverse proxy sans réponse de mirador ». Un lot refusé pour toujours
  (400, 413) n'est pas une coupure (le serveur a répondu).
- Après chaque battement réussi, les coupures finies partent
  (`POST /api/agent/v1/coupures`) puis sont oubliées. 404 (serveur
  d'avant le § 195) : plus d'envoi jusqu'au redémarrage ; 400 : oubliées ;
  autre erreur : nouvel essai au battement suivant.
- Une ligne au journal local à la fin : « envoi rétabli après une
  coupure » (début, durée, causes, échecs).
- Rien sur le disque : une coupure en cours pendant un redémarrage de
  l'agent est perdue (le trou dans les courbes reste visible).

### 195.2 Serveur
- Table `coupures_envoi` (migration 0057) : une ligne par coupure,
  unique par (machine, début) : un renvoi après une réponse perdue n'est
  pas compté deux fois. 30 jours, 100 par machine ; oubliées avec la
  machine.
- Heures de l'agent ramenées à celles du serveur si son décalage
  d'horloge mesuré dépasse 30 s (comme ses données).
- Fiche machine, onglet **Activité** : bloc « Coupures d'envoi »
  (30 jours, 20 lignes : « 11/12 15:01 → 15:34 · 33 min · délai dépassé
  vers le serveur, puis reverse proxy sans réponse de mirador (HTTP 502)
  · 14 essais ratés »). Ouvert si la dernière date de moins de 24 h,
  pastille sur l'onglet Activité ; absent sans coupure. Textes traduits
  (EN).

### Coût
- Agent : un verrou et une petite structure à chaque échec d'envoi ; une
  requête de quelques centaines d'octets par coupure, au retour de la
  liaison. Aucune écriture disque.
- Serveur : une insertion par coupure ; une lecture indexée (machine,
  début) à l'affichage de la fiche. 100 lignes au plus par machine.

### Menaces
- Endpoint authentifié comme les autres (token, adresses autorisées,
  empreinte, limites par IP et par machine) ; JSON de 8 Kio au plus,
  champs inconnus refusés.
- Rien de libre venant de l'agent : causes dans une liste fixe
  (vérifiées à la réception et relues), nombres bornés (20 coupures, 3
  causes, dates dans les 30 jours, pas plus de 10 min dans le futur, code
  HTTP 100–599). Un agent volé ne peut écrire que des coupures fausses de
  sa propre machine, 100 lignes au plus.
- Affichage par gabarit échappé.

### Tests
- `envoi` : suivi (début, fin, causes, doublons, 1 min, 20 au plus,
  copie), 18 erreurs classées (dont le refus Windows), expéditeur (502
  puis 204 = coupure ; 400 = pas de coupure).
- `distant` : envoi après battement, 503 gardées, 204 oubliées, 404 plus
  rien.
- `flotte` : reçues, pas de doublon, 7 refus (cause inconnue, dates,
  trop vieille, futur, 4 causes, 0 échec, 21 coupures, champ inconnu,
  sans token), 100 par machine, suppression de la machine.
- `console` : bloc et pastille sur la fiche, absent sans coupure.
- Vérifié dans la démo (vps-web, onglet Activité).

## 196. Renouvellement automatique du token (11/12, demande de l'utilisateur, revue des agents point 3) **[Fait, à valider]**

Avant : le token d'une machine ne changeait jamais (sauf « Nouveau
token » à la main, qui exige de le recopier sur la machine). Un token
volé il y a un an marchait toujours.

### 196.1 Déroulé, sans risque de blocage
1. Une fois par jour (première demande 10 min à 1 h après le démarrage),
   l'agent demande `POST /api/agent/v1/token` avec son token actuel.
2. Le serveur décide : token de moins de **90 jours** → 204, rien.
   Sinon il crée un token neuf (`remplace_id` = l'ancien), le remet dans
   la réponse (`Cache-Control: no-store`) et l'écrit au journal d'audit
   (« Token de pc renouvelé automatiquement », sans le token). L'ancien
   reste valable.
3. L'agent écrit le neuf (fichier temporaire 0600 puis renommage : jamais
   de fichier à moitié écrit) puis redémarre **sur place** (même
   mécanisme que pour une configuration modifiée, Linux, FreeBSD,
   Windows).
4. Premier usage du neuf : le serveur pose une fin à l'ancien
   (`expire_le` = maintenant + **24 h** : lots en route, autre processus),
   puis le refuse comme un token révoqué. La purge le note révoqué puis
   l'efface.

Échec à une étape (réponse perdue, disque plein, agent arrêté) : l'ancien
marche toujours. À la demande suivante, le token remis mais jamais utilisé
est révoqué et un autre est remis.

### 196.2 Qui est concerné
- Seuls les agents et collecteurs récents qui le demandent. Un token
  donné à Telegraf ou à un script (« Nouveau token ») n'est jamais
  changé : rien ne le demande.
- Pas de demande si le dossier du token n'est pas modifiable par l'agent
  (token posé par l'administrateur, mode sans mirador-server), pendant
  l'essai d'une mise à jour, ni quand le token est refusé.
- Serveur d'avant le § 196 (404) : l'agent n'insiste pas.
- Fiche machine : toujours « 1 token actif » pendant un renouvellement
  (ni le neuf pas encore utilisé, ni l'ancien en délai de grâce ne sont
  comptés).

### Coût
- Agent : une petite requête par jour ; un redémarrage sur place tous les
  90 jours. Serveur : une ligne de plus dans `tokens` pendant 24 h ; la
  vérification d'un token lit deux colonnes de plus (même requête
  indexée) ; une écriture au premier usage d'un token renouvelé.
- Migration 0058 : deux colonnes (`expire_le`, `remplace_id`).

### Menaces
- Le neuf n'est remis qu'à une requête authentifiée par l'ancien (mêmes
  contrôles : adresses autorisées, empreinte de la machine, limites) ;
  rien de plus qu'avant n'est exposé.
- Token volé : il cesse de marcher au plus 90 jours + 24 h après sa
  création, au lieu de jamais. Si le voleur demande le renouvellement
  avant l'agent, l'agent légitime garde l'ancien 24 h puis est refusé :
  la fiche machine le montre (refus, coupure d'envoi « token refusé »),
  ce qui révèle le vol ; « Nouveau token » le règle.
- Token jamais écrit dans un journal ni un en-tête ; réponse non mise en
  cache ; en base, seulement son empreinte SHA-256.
- Fichier écrit de façon atomique, 0600, dans le dossier de l'agent
  (droits hérités sous Windows : SYSTEM, administrateurs, service).

### Tests
- `flotte` : récent → 204 ; vieux → 200 ; réponse « perdue » puis
  nouvelle demande (premier remis révoqué) ; ancien valable avant le
  premier usage du neuf, puis 23 h oui / 25 h non ; un seul token actif
  affiché ; pas de second renouvellement ; audit sans le token ; sans
  token 401.
- `distant` : 204, 3 réponses mal formées (ancien gardé), 200 (fichier
  0600, aucun reste, relance sur place), 404, dossier non modifiable.
- Doc : « Le principe » (agents, FR/EN).

## 197. Services trouvés sur le LAN, proposés en sondes (11/12, demande de l'utilisateur, revue des agents point 4) **[Fait, à valider]**

Avant : une sonde se créait à la main, ou depuis les ports d'une machine
**avec agent**. Le NAS, l'imprimante, Proxmox Backup Server sans agent
restaient à saisir un par un.

### 197.1 Ce qui est fait
- Réglages › IPAM › « Découverte des services » (coupé par défaut ; ne
  dépend pas de l'IPAM activé). Coché : le serveur pose la clé
  `collecteur.decouverte` = `{"intervalle":"24h"}` chez les collecteurs
  qui annoncent la capacité `decouverte` (retirée pour les autres, qui
  refuseraient toute leur configuration).
- Collecteur (`internal/collecteur/decouverte`), 10 min après le
  démarrage puis une fois par jour :
  - adresses : sa table ARP (`/proc/net/arp`, entrées complètes),
    IPv4 du LAN seulement (`config.PingLAN`), sans les siennes, triées,
    **1 024 au plus** ;
  - ports : **liste fixe** de 17 ports TCP dans le code (22, 53, 80, 443,
    445, 631, 1883, 3389, 5000, 5001, 8006, 8007, 8080, 8123, 8443, 9100,
    9443) ;
  - une ouverture de connexion TCP (1 s au plus), fermée tout de suite,
    rien d'envoyé ; **4 appareils à la fois**, ports d'un appareil l'un
    après l'autre, 100 ms entre deux appareils ;
  - envoie `mirador_decouverte_port{adresse, port} = 1` par port ouvert
    et `mirador_decouverte_essais` (appareils essayés), job `decouverte`,
    sous le nom du collecteur.
- Page Sondes (admin seulement) : bloc « Services trouvés sur le LAN »
  (vus dans les 2 derniers jours) :
  - nom de la sonde d'après la machine du parc ou le nom de l'IPAM
    (sinon l'adresse) : « nas DSM 5001 », « 192.168.1.30 Proxmox 8006 » ;
  - type proposé selon le port (HTTPS pour 443, 5001, 8006, 8007, 8443,
    9443 avec « certificat non vérifié », adresse IP oblige ; HTTP pour
    80, 5000, 8080, 8123 ; TCP sinon) ;
  - service déjà surveillé (même type et cible) : pas reproposé, compté ;
  - sonde faite depuis le collecteur qui l'a trouvé, rangée sous la
    machine du parc si l'adresse en est une ;
  - 200 lignes au plus ; réglage coupé et rien de trouvé : un lien vers
    le réglage.
- Au clic, le serveur **recalcule** la liste et n'ajoute que les clés
  cochées qui y figurent : cible, collecteur et machine viennent des
  mesures, pas du formulaire. Code 2FA demandé (comme tout ajout).

### Coût
- Collecteur : un passage par jour. Mesuré sur 64 adresses (ports
  fermés) : 1,6 s, 1,5 Mio alloués en tout puis rendus (~1,4 Kio par
  essai), 4 goroutines. Pire cas (1 024 appareils, tous les ports
  filtrés) : ~73 min de connexions en attente, 4 à la fois, sans charge.
  Réseau : au plus 17 408 SYN par jour (souvent ~30 appareils : ~500).
- Serveur : une série par port ouvert (un point par jour). Page Sondes
  (admin) : une requête instantanée sur 2 jours de cette seule métrique,
  plus une lecture des noms de l'IPAM par lot de 100 adresses.
- Binaire du collecteur : +50 Kio.

### Menaces
- Serveur compromis : il ne peut qu'allumer ou éteindre la découverte et
  choisir son rythme (6 h à 7 jours) ; **ni les ports ni les adresses**
  (champ inconnu refusé par la lecture stricte de la configuration). Il
  ne peut donc pas s'en servir pour scanner un réseau choisi.
- Veto local `MIRADOR_SONDES=non` : la découverte est refusée comme les
  sondes.
- Pas de scan de sous-réseau : seulement les appareils déjà vus par le
  collecteur ; adresses publiques, boucle locale, multicast exclues (et
  ignorées à l'affichage).
- Rien n'est envoyé aux appareils (pas de bannière lue, pas de requête
  HTTP) : pas de journal applicatif rempli, pas de compte bloqué. Un IDS
  du LAN peut voir 17 connexions par appareil et par jour (le réglage le
  dit : « une ouverture de connexion TCP sur 17 ports courants »).
- Formulaire : valeurs cochées recalculées côté serveur (une clé inventée
  est ignorée) ; sondes vérifiées ensuite par `EnregistrerSondes` comme à
  la main.

### Tests
- `decouverte` : table ARP (entrées incomplètes, doublons, IPv6, publique,
  sa propre adresse, ligne mal formée), plafond 1 024, passage (ordre,
  4 à la fois au plus, liste fixe seulement, arrêt), lot.
- `config` : bornes du rythme. `flotte` : clé posée si cochée (IPAM
  coupé), retirée pour un collecteur sans la capacité.
- `console` : propositions (noms IPAM et machine, déjà surveillé caché,
  adresse publique ignorée), ajout de 2 sondes (collecteur, machine liée,
  HTTPS non vérifié), clé inventée ignorée, pas d'ajout en double, lien
  vers le réglage. `cmd/mirador-collector` : capacités (108 caractères :
  un serveur d'avant la 0.7.2 ignore la liste, le collecteur marche sans
  ses options).
- Doc : aide (FR/EN) « Sondes : services trouvés sur le LAN »,
  administration (veto).

## 198. Proxmox Backup Server : datastores et dernière sauvegarde par groupe (11/12, demande de l'utilisateur, revue des agents point 5) **[Fait, à valider]**

Avant : sur le PBS, seules les tâches (nettoyage, vérification, élagage,
synchronisation : § 80, § 95) étaient suivies. Rien ne disait « la VM 105
n'a plus de sauvegarde depuis 3 jours », ni la place des datastores.

### 198.1 Ce qui est fait
- Assistant root (format **8**), sur le PBS seulement
  (`/etc/proxmox-backup/datastore.cfg` absent ailleurs : rien) :
  - liste des datastores (nom, chemin absolu ; 20 au plus) ;
  - place du système de fichiers (statfs : total, disponible) ;
  - groupes `vm|ct|host/<id>`, espaces de noms compris (`ns/<nom>`,
    imbriqués, 7 niveaux) ; **500 groupes au plus** en tout (« tronqué ») ;
  - par groupe : nombre d'instantanés (dossiers datés), date du dernier
    **complet** (manifeste `index.json.blob` présent : une sauvegarde en
    cours n'en a pas), 1re ligne du commentaire (`notes`, 60 caractères).
- Agent : `mirador_pbs_datastore_octets{datastore,type}`,
  `mirador_pbs_datastore_groupes`, `mirador_pbs_datastore_tronque`,
  `mirador_pbs_groupe_derniere_timestamp_seconds{datastore,ns,groupe}`,
  `mirador_pbs_groupe_instantanes`, `mirador_pbs_groupe_info{…,notes}`.
- Fiche du PBS › Système : bloc « Proxmox Backup Server » (jauge par
  datastore ; groupes en retard d'abord ; nom de la VM pris du
  commentaire, sinon de `mirador_pve_invite_info` si l'identifiant est
  unique dans le parc) ; pastille sur l'onglet.
- Règle **SauvegardePBSAncienne** (avertissement, 30 min) : dernier
  complet entre 36 h et 8 jours. Au-delà, groupe pris pour abandonné (VM
  supprimée) : plus d'alerte, il reste sur la fiche (« ancienne »).
- Pas d'API ni de token : rien à créer dans PBS. L'option « API en
  lecture seule (rôle Audit) » depuis un collecteur reste possible plus
  tard pour un PBS sans agent (boîtier, hébergé).

### Coût
- Assistant root (toutes les 15 min) : mesuré **1,9 ms et 715 Kio**
  (passagers) pour 50 groupes × 60 instantanés : des listes de dossiers
  et une vérification par groupe.
- Fichier root.json : ~150 octets par groupe (500 au plus : ~75 Kio,
  sous la limite de 1 Mio).
- Séries : 2 à 3 par groupe (typiquement 20 groupes : ~60 séries).
- Fiche : une requête instantanée de plus (séries de la machine), une
  sur les noms des invités s'il y a des groupes.

### Menaces
- Les dossiers des datastores appartiennent au compte `backup` (exposé au
  web par PBS) : l'assistant root ne suit **aucun lien** (`os.ReadDir`
  donne le type sans suivre ; seuls les vrais dossiers sont parcourus ;
  manifeste testé avec `Lstat` ; `notes` lu sans lien, 4 Kio au plus).
- Profondeur et nombre bornés (7 niveaux, 500 groupes, 20 datastores) :
  une arborescence piégée ne fait pas tourner l'assistant sans fin.
- Textes lus (noms, commentaires) : UTF-8 valide, sans caractère de
  contrôle, bornés ; affichés échappés.
- Aucun programme lancé, aucune connexion, rien écrit dans PBS.
- Chemin des datastores lu dans un fichier de root (`root:backup 0640`).
- Service root inchangé : lecture via `CAP_DAC_READ_SEARCH` (déjà là) ;
  un datastore sous `/home` n'est pas lu (`ProtectHome=yes`, gardé).

### Tests
- `racine` : configuration (chemin relatif refusé), datastore absent,
  groupes et espaces de noms imbriqués, instantané en cours ignoré, notes
  nettoyées, lien de groupe et de notes ignorés, place, plafond de 500,
  rien hors PBS.
- `collect` : séries. `console` : fiche (place en To, ordre des états,
  nom de l'invité, commentaire, espace de noms, pastille ; rien sur une
  autre machine), tri vm/9 < vm/100.
- À confirmer sur le PBS de l'utilisateur (commande dans PROGRES).

## 199. Cartes de gestion des serveurs : iDRAC, iLO, IPMI (11/12, demande de l'utilisateur, revue des agents point 5) **[Fait, à valider]**

Avant : rien sur le matériel des serveurs (ventilateur en panne, bloc
d'alimentation tombé, barrette signalée) tant que le système tourne.
L'utilisateur n'a pas de telle carte mais l'a demandé (« rajoute quand
même ») : la partie est testée sur simulations seulement.

### 199.1 Ce qui est fait
- Clé `bmc` de la configuration du collecteur (capacité `bmc` : un
  collecteur plus ancien ne la reçoit pas). 20 cartes au plus, une par
  équipement rattaché ; intervalle 2 min (1 à 15 min).
- Deux protocoles, **lecture seule** :
  - **Redfish** (HTTPS, cartes récentes : iDRAC 8/9, iDRAC 7 fw ≥ 2.40,
    iLO 4 fw ≥ 2.30, iLO 5/6/7, Supermicro X10+, XClarity, OpenBMC) :
    `Systems` (santé, alimentation, processeurs, mémoire), `Chassis` →
    `Thermal` (températures, ventilateurs) et `Power` (blocs,
    consommation), `Managers` (firmware). 4 membres par collection.
    Écrit à la main (`net/http`) : aucune dépendance.
  - **IPMI 2.0 lanplus** (UDP 623, cartes anciennes) : état du châssis et
    capteurs à seuils, par `github.com/bougou/go-ipmi` (Apache-2.0).
- Séries `job="bmc"`, `instance` = l'équipement : `up`,
  `mirador_bmc_info{protocole,fabricant,modele,firmware}`,
  `mirador_bmc_allume`, `mirador_bmc_sante{partie}` (0 OK, 1 avert., 2
  critique), `mirador_bmc_capteur_sante{type,capteur}`,
  `mirador_bmc_temperature_celsius`, `mirador_bmc_ventilateur{unite}`,
  `mirador_bmc_puissance_watts`, `mirador_bmc_certificat_info{empreinte}`,
  `mirador_releve_erreur{motif}`.
- Interface : page du collecteur › Collecte › bloc « Cartes de gestion »
  (ajout, modification, retrait, épinglage du certificat en un clic) ;
  fiche de l'équipement › bloc « Matériel » (parties, températures,
  ventilateurs, alimentations, consommation).
- Règles (groupe « materiel ») : **BmcSanteDegradee** (10 min),
  **BmcSanteCritique** et **BmcCapteurEnPanne** (critique, 5 min),
  **BmcInjoignable** (15 min).

### Coût
- Lecture Redfish mesurée : **0,9 ms et 71 Kio** alloués (serveur de test
  compris, connexion gardée), 7 requêtes, toutes les 2 min. Une vraie
  carte répond en 0,5 à 3 s : c'est l'attente, pas le processeur.
- Binaire du collecteur : **+568 Kio** (go-ipmi et ses dépendances
  `google/uuid`, `kr/pretty`, `kr/text`, `go-internal/fmtsort`). Écrire
  la session RMCP+ (RAKP, HMAC, AES-CBC) soi-même serait risqué : accepté.
  Agent et serveur : inchangés (go-ipmi n'est que dans le collecteur).
- Séries : ~20 à 40 par carte. Fiche : 2 requêtes instantanées de plus,
  seulement pour un équipement relevé par un collecteur.

### Menaces
- **Compte de la carte** : le formulaire demande un compte en lecture
  seule ; le collecteur n'envoie que des GET Redfish et des commandes
  IPMI de lecture (aucune commande de châssis, ni marche, ni arrêt).
- **Mot de passe** : chiffré sur le serveur (comme SNMP, § 23), déchiffré
  à l'envoi au seul collecteur ; jamais réaffiché, jamais dans l'audit
  ni dans un message d'erreur ; gardé à la modification seulement si
  adresse, protocole, utilisateur et empreinte ne changent pas (sinon il
  irait vers une autre machine).
- **Redfish** : adresse du LAN seulement (contrôle de l'adresse jointe,
  même après DNS : `ControleLAN`), pas de proxy, pas de redirection ;
  seuls les chemins relatifs `/redfish/v1…` sont suivis (un lien absolu
  vers ailleurs est ignoré) ; 2 Mio par réponse ; 45 s par lecture.
- **Certificat** : épinglage SHA-256 (TOFU) ; l'empreinte épinglée vient
  des séries du collecteur, pas du formulaire. Sans épinglage, le
  certificat n'est pas vérifié (dit sur la page) : le mot de passe
  pourrait être lu par une machine du LAN qui se fait passer pour la
  carte ; épingler l'empêche.
- **IPMI** : adresse IP du LAN seulement (pas de nom : la bibliothèque
  ouvre sa propre connexion UDP) ; le protocole IPMI 2.0 a des faiblesses
  connues (RAKP : l'empreinte du mot de passe peut être demandée par
  quiconque joint la carte) : c'est la carte qui est exposée, pas
  mirador ; conseillé : Redfish quand la carte le permet, carte sur un
  réseau d'administration. Une panique de la bibliothèque est rattrapée
  (`recover`) : le collecteur ne tombe pas.
- Textes lus (noms de capteurs, modèle) : bornés, nettoyés, affichés
  échappés.
- `MIRADOR_SONDES=non` (fichier local) : aucune carte lue.

### Tests
- `config` : adresses (http, chemin, identifiant dans l'URL, publique,
  nom en IPMI), protocole, empreinte, intervalle, doublon, mot de passe
  jamais recopié, port.
- `collecteur/bmc` : fausse carte Redfish en TLS (iDRAC 9) : santé,
  capteurs absents ignorés, ventilateur ancien format, unités,
  consommation, lien absolu ignoré, empreinte juste / fausse, mot de
  passe refusé, secret encore chiffré (rien envoyé), chemins refusés ;
  tour (up, motif, empreinte en échec) ; capteurs IPMI ; panique
  rattrapée ; noms en double.
- `flotte` : clé retirée pour un ancien collecteur, mot de passe
  déchiffré, carte d'un équipement détaché retirée.
- `console` : ajout, ancien collecteur refusé, mot de passe chiffré
  (base, audit, page), gardé ou redemandé, adresse publique refusée,
  épinglage depuis les séries, bloc Matériel, retrait ; traductions.
- `alertes` : les 4 règles.
- Pas de carte réelle chez l'utilisateur : Redfish et IPMI restent à
  confirmer sur un vrai serveur.

## 200. Pages plus rapides : préchargement au survol (R1) et courbes dans la page (R2) (11/12, revue « rapidité des pages ») **[Fait, à valider]**

### 200.1 R1 : préchargement au survol
- En-tête `Speculation-Rules` sur chaque page de l'interface → fichier
  `/static/precharge.json` (type `application/speculationrules+json`,
  gardé en cache comme les autres fichiers). Règle `prefetch`,
  « moderate » : Chrome et Edge vont chercher la page quand la souris
  reste ~200 ms sur un lien (ou au toucher) ; le clic l'affiche aussitôt.
  Firefox et Safari ignorent l'en-tête : rien ne change pour eux.
- Seulement le **préchargement** (HTML), pas le « prerender » (aucun
  script lancé en avance, aucun rafraîchissement en double).
- Exclus : connexion, déconnexion, premier compte, assistant, liaison
  SSO, `/data/*`, `/fragments/*`, flux en direct (`*/live*`,
  `/logs/stream`), exports et téléchargements (CSV, YAML, JSON,
  sauvegardes, MSI), `/explorer/data`, mur ; tout lien `download`,
  `target`, `rel=nofollow` ou `data-sans-prechargement` ; tout autre site.
- Un préchargement (`Sec-Purpose: prefetch`) ne prend pas le message
  « flash » : il reste pour la vraie visite.

### 200.2 R2 : courbes dans la page
- Page d'un tableau : les 4 premières courbes visibles (pas celles d'une
  rangée repliée) sont calculées pendant la page, **en parallèle, 300 ms
  au plus**, et posées dans `data-json` ; graphes.js les dessine sans
  seconde demande, puis rafraîchit comme avant. Une courbe en erreur, pas
  prête à temps ou de plus de 64 Kio est demandée à part (comme avant).
- Même calcul que `/data/chart` (fonction commune `calculerCourbe`) :
  mêmes données, même périmètre (comptes limités).
- Rien pour un préchargement (R1) : il reste léger.

### Coût
- R1 : un en-tête de ~50 octets par page ; serveur : une page de plus
  calculée par lien survolé puis non cliqué (borné par la règle
  « moderate » : survol volontaire).
- R2 : aucun calcul de plus (les mêmes 4 requêtes, faites plus tôt) ;
  page du tableau mesurée **+24 Kio** avant gzip (~+5 Kio après) pour 4
  courbes ; jusqu'à 300 ms d'attente de la page au plus, contre un aller-
  retour de plus et le démarrage des scripts avant.

### Menaces
- Préchargement : requêtes GET seulement, même origine, même session ;
  les pages GET ne changent rien (actions en POST avec CSRF) ; les
  adresses à effet (SSO, téléchargements) sont exclues. Aucun script
  en ligne : la CSP stricte ne change pas.
- Courbes dans la page : données du même compte, filtrées comme
  `/data/chart` ; JSON échappé par html/template dans l'attribut.

### Tests
- `console` : en-tête et type du fichier de règles, exclusions, flash
  gardé après un préchargement ; courbes dans la page identiques à la
  demande à part, 4 au plus, rien pour un préchargement.

## 201. Alerte d'office pour une sauvegarde Proxmox en échec (12/12, demande de l'utilisateur : « il y a pas moyen de faire plus simple ? ») **[Fait, à valider]**

Avant : un vzdump en échec ne donnait une alerte que si la tâche était
« suivie » (Tâches planifiées, rien suivi d'office, § 80). Sinon, seule
SauvegardePBSAncienne prévenait, 36 h plus tard. La règle existante
SauvegardeEnEchec (groupe mirador) ne concerne que la sauvegarde du
serveur mirador lui-même.

### 201.1 Ce qui est fait
- Règle **SauvegardeProxmoxEnEchec** (groupe « taches », **critique**,
  active d'office, posée aussi sur une installation existante au
  démarrage du serveur ; supprimée, elle ne revient pas) :
  - une alerte par VM / conteneur en échec dans la dernière sauvegarde
    (`mirador_tache_vm{source="pve"} == 0` : « … sur pve1 : 101 base ») ;
  - travail en échec sans détail par VM (stockage injoignable, PBS
    arrêté…) : une alerte pour le travail (`mirador_tache_code != 0`) ;
  - tâche déjà suivie : rien ici (TacheEnEchec* parle déjà, pas de
    doublon) ;
  - se ferme à la sauvegarde réussie suivante.
- Rien ne change sur les agents (séries déjà envoyées, § 89).
- Le **retard** (sauvegarde pas lancée) demande toujours de suivre la
  tâche : sans elle, mirador ne connaît pas l'heure attendue.

### Coût
- Une règle de plus, évaluée chaque minute sur quelques séries par nœud
  Proxmox : négligeable.

### Menaces
- Aucune nouvelle donnée ni entrée : séries déjà reçues ; textes des
  étiquettes (nom de VM) bornés à la réception, échappés à l'affichage.

### Tests
- `alertes` : VM en échec (une alerte), travail en échec sans détail
  (une alerte), réussie (rien), tâche suivie (rien), timer systemd
  (rien) ; texte du résumé dans les deux cas ; règle critique et active.
- Compteurs de règles mis à jour (`taches`, e2e).

## 202. Machines exclues d'une règle (« sauf pour ») (12/12, demande de l'utilisateur : « est-ce qu'une règle peut être désactivée pour un seul hôte ? ») **[Fait, à valider]**

Avant : rien de prévu. Il fallait un silence (90 j au plus), changer le
PromQL (`instance!="…"`, impossible pour une règle de modèle) ou un
seuil par machine (règles de modèle seulement).

### 202.1 Ce qui est fait
- Page **Machines exclues** d'une règle (`/rules/except/{nom}`), ouverte
  depuis :
  - la liste des règles (bouton « Exclure… ») ;
  - la page de la règle (carte « Machines exclues ») ;
  - la fiche d'une alerte (« Ne plus alerter pour X avec cette règle » :
    la case de la machine arrive cochée, rien n'est enregistré avant le
    bouton).
- Pensée pour un grand parc (retour du 12/12 : « avec un grand parc ce
  n'est pas pratique pour cocher les machines ») : pas une case par
  machine du parc.
  - Cases seulement pour les machines déjà exclues (décocher = retirer)
    et celles en alerte pour cette règle (cocher = exclure).
  - Champ « Ajouter » avec suggestions (machines du parc, en tapant le
    début du nom) ; plusieurs noms séparés par des espaces ou des
    virgules ; une étiquette `instance` hors parc (sonde, équipement,
    `ip:port`) s'y tape aussi.
- **Groupe ou site entier** (retour du 12/12) : « groupe:X » ou
  « site:X », proposés dans les suggestions avec leur nombre de machines.
  L'exclusion suit le parc : une machine ajoutée plus tard au groupe est
  exclue aussi ; une machine qui en sort est de nouveau surveillée (vu en
  10 s au plus). Affiché en clair : « Sauf : groupe sauvegarde, pbs ».
- Liste rangée à part (réglage `alertes.sauf` : règle → noms) : elle vaut
  pour les règles livrées, importées **et gérées par un modèle** (le
  modèle réécrit sa règle sans toucher à la liste). Le PromQL ne change
  pas ; pas de date de fin.
- Moteur : une série dont l'étiquette `instance` est exclue est ignorée ;
  l'alerte en cours de cette machine se ferme au tour suivant (message
  de fin normal). « Données absentes » : rien non plus pour elle.
- Liste vidée : la machine est de nouveau surveillée tout de suite.
- Code 2FA ou mode administration (exclure fait taire des alertes).
  Audit `regle_sauf` avec avant / après, visible dans Règles ›
  Modifications.
- Bornes : 200 noms par règle, 500 règles avec exclusions, nom de
  200 caractères sans espace ni caractère de contrôle.

### Coût
- Une lecture du réglage quand les règles changent ; puis une recherche
  dans une petite table par série et par évaluation : négligeable.
- Groupe ou site : lecture de (nom, site, groupe) des machines toutes les
  10 s, **seulement** si une règle exclut un groupe ou un site (petite
  table, quelques Kio en mémoire pour 1 000 machines).

### Menaces
- Cacher une panne : réservé aux admins, code 2FA, audit, liste visible
  sur la règle et dans le filtre « Avec machines exclues ».
- Entrée : noms bornés et vérifiés, échappés à l'affichage ; nom de
  règle vérifié (règle existante). Liste en base abîmée : journalisée,
  ignorée (les alertes continuent plutôt que de se taire).

### Tests
- `alertes` : nettoyage (espaces, doublons, tri), refus (espace,
  contrôle, trop long, trop de noms, règle invalide) ; moteur : l'alerte
  de la machine exclue se ferme, l'autre reste, liste vidée : revient ;
  pas d'audit si rien ne change.
- `alertes` (groupe et site) : machines du groupe et du site exclues ;
  machine ajoutée plus tard au groupe exclue sans changer la liste ;
  machine sortie du groupe de nouveau surveillée ; sans exclusion de
  groupe, la table n'est plus lue ; noms de groupe / site invalides
  refusés.
- `console` : page (aucune case par machine du parc, parc en
  suggestions, « ajouter » prérempli, exclues cochées et retirées des
  suggestions), refus sans code, noms
  invalides refusés, règle de modèle acceptée, liste affichée sur la
  règle et dans la liste, historique, liste vidée.

## 203. Page Règles plus simple (12/12, demande de l'utilisateur : « regarde pour simplifier la page règle ») **[Fait, à valider]**

Avant : 215 règles en groupes tous ouverts, 7 colonnes (dont « Active »
et « Dernière évaluation »), le bloc « Importer » en bas de la liste.

### 203.1 Ce qui est fait
- Groupes **repliés**, sauf ceux qui ont une alerte en cours ou une
  erreur ; leur titre dit « N en alerte », « N en erreur »,
  « N désactivée(s) ».
- **Recherche** (nom technique, nom lisible, groupe, expression) et
  **filtre** : Toutes, En alerte, Désactivées, En erreur, Avec machines
  exclues (avec leur nombre). Avec une recherche ou un filtre, les
  groupes trouvés sont ouverts. Sans JavaScript : bouton « Filtrer ».
- 4 colonnes : règle (nom lisible d'abord, nom technique en petit,
  « Modèle X », « Désactivée », « Sauf : … », erreur), gravité et délai
  (« après 5 min » / « tout de suite »), nombre en alerte (lien vers
  les alertes de la règle), boutons Désactiver / Activer et Exclure….
- Onglet **Import / export** (`/rules/import`) : export YAML et import
  (une erreur d'import revient sur cet onglet).

### Coût
- Page faite côté serveur comme avant ; moins de HTML envoyé (groupes
  repliés : mêmes lignes, moins de colonnes).

### Menaces
- Recherche : texte comparé en mémoire, jamais dans une requête SQL ;
  filtre limité à une liste fixe.

### Tests
- `console` : groupes repliés, lien « Exclure… », import absent de la
  liste et présent dans l'onglet, filtres désactivées / avec machines
  exclues, recherche dans l'expression, recherche sans résultat.

## 204. Grand parc : trois listes de machines plus pratiques (12/12, « fais tout ») **[Fait, à valider]**

- Sécurité › adresses SSH connues : au-delà de 30 machines, champ avec
  suggestions (un menu de tout le parc avant).
- Nouvelle règle, champ « Cible » : sites et groupes proposés une fois
  (ils étaient répétés une fois par machine : des milliers de lignes à
  1 500 machines).
- Dépendances : suggestions pour le champ « Parent ».
- Coût : pages plus légères. Menaces : aucune nouvelle entrée (le serveur
  vérifiait déjà la machine).
- Tests : `console` (35 machines : site et groupe proposés une fois,
  champ au lieu du menu, suggestions du parent).

## 205. Destinataires par site ou groupe (12/12, « fais tout ») **[Fait, à valider]**

Avant : tous les canaux recevaient toutes les alertes ; le réglage ne
dépendait que de la gravité. Sur un grand parc, une équipe veut
seulement les alertes de ses machines.

### 205.1 Ce qui est fait
- Réglages › Notifications › **Destinataires par site ou groupe** : pour
  `site:X` ou `groupe:X`, une destination **en plus** :
  - Telegram : autre conversation (même bot) ;
  - e-mail : 1 à 10 adresses (même serveur) ;
  - ntfy : autre sujet (même serveur, même jeton).
- Le message envoyé ne garde que les alertes des machines de la cible
  (gravité recalculée) ; sans alerte de la cible, rien. Messages de
  mirador lui-même (panne d'un canal…) : jamais.
- Le canal principal reçoit toujours tout (aucun risque de perdre une
  alerte par un destinataire mal réglé).
- Envoi au mieux : ni bascule ni file d'attente ; noté dans l'historique
  des envois (« telegram → site:lyon »), erreur comprise. Pas renvoyé
  quand la file d'attente du canal principal se vide (déjà reçu).
- Bouton « Tester » ; ajout et retrait avec code 2FA ; 100 destinataires
  au plus ; « Valeurs par défaut » les garde.
- Machine → site / groupe : table des machines, lue à l'envoi seulement
  si un destinataire existe.

### Coût
- Sans destinataire : rien. Avec : une lecture de la table des machines
  par message envoyé (petite table) et un envoi de plus par destinataire
  concerné.

### Menaces
- Les secrets (jeton du bot, mot de passe SMTP, jeton ntfy) ne partent
  jamais vers un autre serveur : seule la destination change (ntfy :
  le sujet seul est saisi, l'adresse du serveur reste celle réglée).
- Fuite d'alertes vers un tiers : ajout réservé aux admins, code 2FA,
  enregistré avec les réglages (audit des réglages des notifications).
- Rôle lecture : sujet ntfy masqué (le connaître suffit pour lire).
- Entrées vérifiées : cible (`site:`/`groupe:` + nom simple), conversation
  Telegram (`-100…` ou `@canal`), adresses e-mail (`net/mail`, 10 au
  plus), sujet ntfy (lettres, chiffres, `-`, `_`) ; pas de doublon.
- Bouton « Acquitter » de Telegram : jamais chez un destinataire (il
  reste lié au groupe principal).

### Tests
- `notif` : principal reçoit tout ; site lyon : ses deux machines, pas
  Paris ; groupe sauvegarde par ntfy : même serveur, autre sujet ; pas de
  bouton Acquitter ; historique noté ; alerte de Paris seule : aucun
  destinataire ; test d'un destinataire ; validation (cibles, adresses,
  canaux, doublons, canal pas réglé, message système).
- `console` : carte (suggestions, canaux réglés), ajout refusé sans code,
  accepté avec, jeton Telegram gardé chiffré, adresse invalide refusée,
  « Valeurs par défaut » garde la liste, retrait.

## 206. « Vérifier » de la page Alertes : 404 (retour du 12/12) **[Fait, à valider]**

Retour : en 0.7.13, « Vérifier » sur une ligne de la page Alertes
répondait « Réponse inattendue du serveur (HTTP 404 : Page introuvable) ».
En 0.7.12 : « Vérification impossible (connexion ?) », même cause.

### 206.1 Cause
- Le formulaire a un champ caché nommé `action` (`action=verifier`).
- Dans un navigateur, `form.action` renvoie alors **ce champ**, pas
  l'adresse du formulaire. Le script envoyait la demande vers
  « /alerts/[object HTMLInputElement] » : page introuvable.
- Le bouton de la page d'une alerte (sans script) n'était pas touché.

### 206.2 Correction
- Le script lit l'adresse avec `getAttribute("action")` (page Alertes,
  et aussi les boutons thème et aides, par sûreté).

### Coût
- Aucun.

### Menaces
- Rien de nouveau : même adresse, même jeton CSRF, même rôle admin.

### Tests
- `console` : `TestScriptSansFormAction` (aucun `form.action` dans
  `mirador.js`) ; il échoue sans la correction.
- Navigateur (Playwright, serveur de démo) : la demande part vers
  `/machines/nas` et « vérification demandée » s'affiche.

## 207. Point de couleur des groupes d'alertes (retour du 12/12) **[Fait, à valider]**

Retour : sur téléphone, en mode sombre, le point de couleur d'un groupe
(page Alertes, « Par machine ») n'avait pas la même couleur que la
pastille « Info » ni que la tuile « Infos ».

### 207.1 Cause et correction
- Le point avait des couleurs fixes (bleu, orange, rouge foncés), alors
  que la pastille et les tuiles suivent le thème.
- Il prend maintenant les couleurs du thème : `--info`, `--attention-trait`,
  `--erreur` (les mêmes que les tuiles du haut), en clair comme en sombre.
- Le point montre bien la gravité la plus haute du groupe : les alertes
  arrivent déjà triées (critique, puis avertissement, puis info).

### Coût
- Aucun (CSS seulement).

### Menaces
- Aucune.

### Tests
- `console` : `TestPointGraviteCouleursDuTheme` (aucune couleur fixe
  dans `.point-gravite`).
- Navigateur (Playwright, sombre et clair) : couleur calculée du point =
  pastille = bord de la tuile, pour les trois gravités.

## 208. Couleur du compteur « Alertes » du menu (retour du 12/12) **[Fait, à valider]**

Retour : avec une seule alerte de gravité info, le compteur du menu
(barre du bas sur téléphone, menu de gauche sur ordinateur) restait rouge.
Le § 207 avait corrigé le point des groupes, pas ce compteur.

### 208.1 Ce qui est fait
- Le compteur prend la couleur de l'alerte active la plus grave :
  rouge (critique), orange (avertissement), bleu (info seule).
- Mêmes alertes comptées qu'avant : actives seulement (pas « en
  attente »), dans le périmètre du compte.
- Couleurs fixes, comme les autres compteurs du menu (menu sombre dans
  tous les thèmes) : bleu = couleurs « info » du thème sombre.

### Coût
- Aucun : la même boucle sur les alertes en cours (en mémoire).

### Menaces
- Aucune ; un compte limité ne voit toujours que la couleur de ses
  machines (une critique hors périmètre ne colore pas son compteur).

### Tests
- `console` : `TestCompteurAlertesCouleur` (aucune, info seule, info +
  avertissement, critique avant ou après, critique en attente, critique
  hors périmètre ; le lien du menu reprend la couleur).

## 209. Nom par défaut des sondes proposées (retour du 12/12) **[Fait, à valider]**

Retour : modèle voulu « PING - dhcp-dns02 », « SSH - dhcp-dns02 » ; le
numéro de port seulement s'il n'est pas standard (« SSH 2222 - … »).

### 209.1 Ce qui est fait
- Nom : type d'abord, puis « - », puis la machine (avant : « nas SSH 22 »).
- Port écrit seulement s'il n'est pas le port habituel : SSH 22, HTTP 80,
  HTTPS 443. « HTTPS 8443 - nas », « HTTP 8080 - nas ». TCP et TLS n'ont
  pas de port habituel : « TCP 9999 - nas ».
- Service connu par son port : son nom (« Proxmox - pve1 », « MySQL - db »).
  Le port reste si le même nom va avec plusieurs ports (« SMB 445 - nas »,
  « DSM 5001 - nas ») pour que deux sondes n'aient pas le même nom.
- Ping : « PING - nas » ; plusieurs adresses : « PING 10.10.0.5 - nas ».
- Partout où un nom est proposé : bloc Sondes de la fiche machine, panneau
  « Depuis une machine » de la page Sondes, services trouvés sur le LAN
  (§ 197 ; sans machine connue : « Proxmox - 192.168.1.30 »).
- Les sondes déjà créées gardent leur nom (renommer : « Modifier »).
- Toujours 48 caractères au plus : la machine est raccourcie.

### Coût
- Aucun (texte calculé à l'affichage).

### Menaces
- Aucune : même liste de caractères permis, nom revérifié à
  l'enregistrement.

### Tests
- `console` : `TestProposerSonde` (12 cas : ports standard ou non,
  services connus, noms partagés), `TestNomSondeLong`, `TestSondesMachine`,
  `TestDecouverteSondes`.

## 210. Heures du dernier essai et du prochain, page Sondes (retour du 12/12) **[Fait, à valider]**

### 210.1 Ce qui est fait
- Sous l'état de chaque sonde : « Dernier essai 14:32:05 » et « Prochain
  vers 14:33:05 », au fuseau de la console.
- Dernier essai : horodatage du dernier point de `mirador_sonde_succes`
  (posé à la fin de l'essai par le collecteur ou le serveur).
- Prochain : dernier + intervalle de la sonde (comme `essais.Tourner`) ;
  « vers » car l'essai dure quelques ms à 10 s. Heure dépassée (essai en
  cours, collecteur en retard) : « Prochain imminent ».
- Rien d'écrit si la sonde n'a pas d'essai récent.

### Coût
- 1 requête instantanée de plus à l'ouverture de la page (une série par
  sonde, 50 au plus).

### Menaces
- Aucune : heures déjà connues des comptes qui voient la page.

### Tests
- `console` : `TestHeuresEssai` (intervalle de 5 min, heure dépassée,
  sans essai), `TestPageSondes`.

## 211. Page Sondes avec beaucoup de sondes (retour du 12/12) **[Fait, à valider]**

Demande : « adapte la page des sondes quand il y a beaucoup de sondes ».
Existant : recherche, « En problème », tuiles qui filtrent (§ 141).

### 211.1 Ce qui est fait
- Au-delà de 30 sondes montrées : rangées **par machine** ; une sonde sans
  machine est rangée sous l'adresse qu'elle vise (« 192.168.1.30 (sans
  machine) »).
- En-tête de chaque groupe : machine (lien vers sa fiche), nombre de
  sondes, « N en échec », « N lente(s) » ou « Tout va bien ».
- Groupes à problème ouverts et en tête ; groupes sans problème repliés,
  leurs lignes ne sont pas envoyées (page plus légère) : « Voir les N
  sondes » ouvre la page filtrée sur ce groupe.
- Dans un groupe : plus de colonne « Machine » (redondante) ni de
  « Filtrer ce tableau » répété.
- Bouton « Par machine / Liste » pour choisir ; 30 sondes ou moins (ou
  une recherche qui en garde peu) : liste comme avant.
- Nouveau filtre `?hote=ADRESSE` (sondes sans machine visant cette adresse).
- Démo (`TestDemoInterface`) : 42 sondes, dont une en échec.

### 211.2 Limite
- 50 sondes au plus à l'origine ; **1 000 depuis le 12/12** (§ 212).
- Vue « Liste » : 250 lignes au plus (sondes en problème en tête), le
  reste annoncé (« chercher, ou passer en vue par machine »).

### Coût (mesuré, 50 sondes dont 3 en échec, banc de test)
- Page « Liste » : 145 Kio, ~6 ms. Page « Par machine » : 59 Kio, ~5 ms.
- Aucune requête de plus : regroupement en mémoire sur les lignes déjà lues.

### Menaces
- `vue` et `hote` lus dans l'URL : valeurs comparées seulement (liste
  fermée pour `vue`), échappées par les gabarits.

### Tests
- `console` : `TestSondesParMachine` (groupes, ordre, repli sans lignes
  envoyées, vue liste gardée dans la recherche, filtre `hote`, peu de
  sondes en liste).
- Navigateur (Playwright, ordinateur et téléphone) sur la démo.

## 212. Jusqu'à 1 000 sondes (demande du 12/12) **[Fait, à valider]**

Demande : « monte à 1000 sondes » (avant : 50, `essais.MaxSondes`).

### 212.1 Ce qui bloquait, et ce qui est fait
- **Limite** : `essais.MaxSondes` = 1 000 (serveur et collecteur).
- **Config du collecteur** : un document de plus de 256 Kio était refusé ;
  1 000 sondes font ~110 Kio en pratique, ~1,4 Mio au pire (cible, contenu,
  question au maximum). Limite portée à 2 Mio (même valeur relue par
  l'assistant root de l'agent).
- **Quotas de séries** : un collecteur a droit à 5 000 séries, 2 000 par
  nom ; 1 000 sondes en ajoutent ~5 000. Les séries de sondes d'un
  collecteur (`job="sondes"`, noms `mirador_sonde_*`) sont comptées à part :
  8 000 pour tout le parc (8 par sonde), hors quota de la machine et du
  parc. Un agent n'y a pas droit (« job=sondes » envoyé par un agent compte
  comme une série ordinaire).
- **Mémoire du serveur** : plafond du ramasse-miettes (GOMEMLIMIT) et
  mémoire conseillée du conteneur augmentés de 24 Kio par sonde (~24 Mio
  pour 1 000), recalculés toutes les 5 min avec la taille du parc.
- **Départs étalés** : premier essai décalé sur l'intervalle (une minute au
  plus ; avant : 0 à 10 s, soit 100 essais par seconde avec 1 000 sondes).
- **64 essais en même temps au plus**, par processus (collecteur ou
  serveur) : un VLAN éteint (10 s par essai) retarde les essais au lieu
  d'ouvrir des centaines de connexions.
- **Dispo 24 h** (page Sondes) : 1 000 sondes × 1 440 points dépassaient
  la limite des requêtes (500 000 points), colonne vide. Au-delà de ~100
  sondes, moyenne sur un point toutes les N minutes (5 min pour 1 000).
  Une panne plus courte peut y être lissée ; la page Disponibilité reste
  exacte (historique des alertes).
- **Serveur** : une boucle comparait chaque sonde à toutes les autres
  toutes les 10 s (1 million de comparaisons pour 1 000) : remplacée par
  une table des noms.

### 212.2 Collecteurs à mettre à jour d'abord
- Un collecteur ancien refuse une config de plus de 50 sondes ou de plus
  de 256 Kio : il garde sa config actuelle (rien ne casse) et l'écrit dans
  son journal, mais n'applique plus aucun changement (SNMP compris) tant
  qu'il n'est pas à jour. Mettre à jour les collecteurs avant de dépasser
  50 sondes sur l'un d'eux.

### Coût (mesuré)
- Collecteur, 1 000 sondes (moitié TCP, moitié HTTP) **toutes les 30 s**
  (le pire) : ~34 essais/s, 10 Mio au pic (tas + piles, 1 004 tâches),
  1,5 % d'un cœur serveurs de test compris. Au rythme par défaut (1 min) :
  moitié moins. Plafond du collecteur (150 Mio) loin.
- Serveur, page Sondes avec 1 000 sondes (100 machines, 11 en échec) :
  vue par machine 321 Kio, ~50 ms ; vue liste (250 lignes) ; une machine
  44 Kio, ~30 ms. Avant la limite de 250 lignes, la liste complète faisait
  2,5 Mio.
- Enregistrement de 1 000 sondes : 4 ms ; relecture : 0,8 ms (toutes les
  10 s : < 0,01 % d'un cœur).
- Séries : ~5 000 de plus sur le serveur (~16 Mio).

### Menaces
- Plafond à part des séries de sondes réservé aux collecteurs (comptes
  approuvés) et borné (8 000) : un agent ne peut pas s'en servir pour
  dépasser son quota.
- Document de config jusqu'à 2 Mio : lu une fois par config reçue, borné
  à la lecture (`LimitReader`), refusé au-delà.

### Tests
- `ingestion` : `TestQuotasSondesCollecteur` (plafond à part, quota du
  collecteur tenu, agent sans droit, nettoyage).
- `sondes` : `TestDecalageEtale` (1 000 noms : départs étalés sur la
  minute, 40 au plus dans une seconde).
- `console` : `TestExprDispo24h`, `TestSondesListeLimitee`.
- `config` : `TestDimensionsAvecSondes`.

### Nom de la machine dans le nom de la sonde (question du 12/12)
- Gardé : le nom d'une sonde est son identifiant (unique dans tout le
  parc), utilisé dans les alertes et notifications (« Sonde SSH - nas en
  échec »), l'historique, les maintenances et les applications. Sans la
  machine, toutes les sondes SSH s'appelleraient « SSH ».
- Retirer la machine du nom (demande du 12/12, « si pas possible pas
  grave ») : il faudrait que l'identifiant devienne « machine + nom » dans
  les séries (étiquette `sonde`), les alertes, les liens `/probes/NOM`, les
  maintenances, les applications, les étiquettes et la config des
  collecteurs (une vingtaine d'endroits), avec reprise de l'historique.
  Pas fait : coût et risque trop élevés pour le gain.
- Fait à la place, **affichage seulement** : là où la machine est déjà
  écrite (vue par machine de la page Sondes, bloc Sondes de la fiche
  machine), le nom est montré sans « - machine » (« SSH ») ; nom complet
  au survol. Alertes et notifications gardent le nom complet.
  Test : `TestNomCourtSonde`, `TestSondesParMachine`.

## 213. `mirador.js` découpé en parties (demande du 12/12) **[Fait, à valider]**

Demande : l'interface va encore beaucoup évoluer ; `mirador.js` (3 673
lignes, un seul fichier) devenait dur à relire et à maintenir seul.
Écartés le 12/12 : Rust (objectifs déjà tenus en Go,
réécriture trop lourde) et htmx (6 % du JavaScript remplacé seulement).

### 213.1 Ce qui est fait
- `internal/server/console/statique/js/` : **28 parties**, une par sujet
  (`01-base.js`, `12-logs.js`, `21-live-now.js`…), de 34 à 286 lignes.
  Mode d'emploi : `statique/js/README.md`.
- Au démarrage, le serveur les recolle dans l'ordre de leur numéro et les
  sert sous le même nom qu'avant, `/static/mirador.js` : une requête, même
  cache, même ordre d'exécution. Les parties ne sont pas servies à part.
- **Aucune ligne de code changée** : le recollage sans les en-têtes ajoutés
  est identique, octet pour octet, à l'ancien fichier (vérifié).
- Chaque partie commence par `// ===== js/NN-name.js : sujet` : dans les
  outils du navigateur, cette ligne dit de quel fichier vient le code.
- Fonctions partagées : `T`, `mettre`, `echapLibre` (`01-base.js`),
  `miradorMenuTri` (`05-overview.js`). `28-double-submit.js` reste la
  dernière (son écouteur « submit » passe après les autres).

### 213.2 Pas fait (pour plus tard, si utile)
- Charger seulement les parties utiles à chaque page (comme uPlot, § 182) :
  gain faible (50 Kio compressés, gardés en cache un an), et risque qu'un
  bloc rechargé en fond ou un panneau de détail ait besoin d'une partie
  absente de la page d'origine.

### Coût (mesuré)
- Script servi : 183 742 → 191 524 octets (+7,8 Kio d'en-têtes) ;
  compressé : 50 712 → 51 345 octets (+0,6 Kio).
- Démarrage : recollage 0,1 ms (la compression gzip, ~9 ms, existait déjà).
- RAM : ~0,2 Mio gardés (le script recollé ; avant, il était lu
  directement dans le binaire).
- CPU en service : aucun changement.

### Menaces
- Aucune nouvelle : mêmes fichiers embarqués, même CSP, rien de servi en
  plus. Une partie mal formée casserait tout le script : la CI le voit
  (`node --check` dans le test).

### Tests
- `console` : `TestScriptMiradorParties` (numéros sans trou, en-têtes,
  double envoi en dernier, fichier servi = recollage, parties non servies,
  syntaxe avec `node --check`) ; `TestScriptSansFormAction` et
  `TestRaccourcisEtTriTelephone` lisent le script recollé.
- `go test ./...` réussi.
- Navigateur (Chromium) : 37 pages ouvertes sur le banc de test, script
  chargé partout, aucune erreur JavaScript ; Ctrl+K ouvre « Aller à ».

## 214. Schéma réseau (demande du 12/12, maquettes validées le 12/12) **[Lots 1 et 2 et onglet Débits faits et validés ; lot 3 fait et validé le 13/12 ; lot 4 fait et validé le 13/12 ; lot 5 (autres hyperviseurs) fait et validé le 13/12]**

Demande : « un module qui génère un schéma réseau en fonction de ce qu'il y a
sur l'application ». Réponses du 12/12 : vues logique **et** physique ;
switchs UniFi plus un d'une autre marque (il faut que ça marche avec
d'autres marques) ; placement **tout automatique** ; **tous** les exports ;
page à part. Maquettes validées : vues physique et logique, puis vue
« Hébergement » ; chiffre « Sans sauvegarde » gardé ; au-delà de 10 VM sur
un hôte, « + N autres ».

### 214.1 La page
- Menu : **Schéma réseau** (`/network-map`), après IPAM, dans Supervision.
  Module **désactivable** (Réglages › Interface › Modules), actif d'office
  (§ 214.5).
- Trois onglets (`?vue=`) :
  - **Logique** (IP, VLAN) : Internet → site → un cadre par sous-réseau de
    l'IPAM (nom, VLAN, préfixe, occupation) avec ses adresses (machine,
    nom, inconnu) ; un cadre « Adresses publiques » pour les VPS ;
  - **Hébergement** : hôte → VM et LXC → conteneurs ; hôtes Docker →
    conteneurs ; cadre « Sans VM ni conteneur » ;
  - **Physique** (câbles, ports) : Internet → routeur → switchs → appareils,
    avec ports et vitesses ; cadre « Branchement inconnu » (§ 214.6) ;
  - **Débits (direct)** : le même arbre, chaque lien coloré selon son
    occupation, rafraîchi toutes les 30 s (§ 214.7).
- Choix du **site** (`?site=`), un à la fois : un grand parc reste lisible.
- Clic sur un élément (`?sel=`) : **volet de détail** à droite (sous-réseau,
  machine, hôte, VM). Tout est calculé par le serveur : **aucun
  JavaScript** nécessaire, liens ordinaires.
- Couleurs : point vert / orange / rouge selon les **alertes actives**
  (pire gravité) ; une alerte qui porte `id` (invité Proxmox) ou `name`
  (conteneur) colore l'invité ou le conteneur, pas tout l'hôte.
- Grands ensembles repliés : 8 adresses par sous-réseau (les machines en
  alerte d'abord), 10 VM par hôte, 8 conteneurs par VM ou hôte, 15
  machines « sans VM ni conteneur », puis « + N autres » (lien vers l'IPAM
  ou « déplier » : `?deplier=hôte`).
- Chiffres du haut, selon la vue : sous-réseaux, adresses vues, inconnus,
  conflits (logique) ; hôtes, VM et LXC, conteneurs, sans sauvegarde
  (hébergement, lien vers Tâches planifiées).

### 214.2 Choix techniques (coût)
- **Dessin fait par le serveur** en SVG (gabarit Go) : placement en
  colonnes et en arbre, calculé en quelques microsecondes ; pas de
  bibliothèque de graphes côté navigateur (elkjs ~1,3 Mio, cytoscape
  ~400 Kio écartés), pas de Graphviz (programme externe, hors binaire
  statique). Couleurs par classes CSS : **CSP inchangée** (aucun style en
  ligne).
- **Aucune donnée nouvelle** pour les lots 1 : tout est déjà là
  - IPAM (`ipam.Charger` : 2 requêtes SQL, bornées par les limites de
    l'IPAM) ;
  - métriques Proxmox (`mirador_pve_invite_*`) et Docker
    (`node_docker_container_*`) : requêtes instantanées, gardées 20 s dans
    le cache des requêtes (les mêmes que les pages Conteneurs et Tâches) ;
  - alertes en cours (mémoire du moteur).
- **VM ↔ machine du parc** : par le **nom** (nom de l'invité Proxmox = nom
  de la machine, sans tenir compte des majuscules ni du domaine). Les
  conteneurs de la VM sont alors rangés sous elle, et la machine
  n'apparaît pas une seconde fois comme hôte. Pas d'adresse MAC des VM
  collectée pour l'instant (possible plus tard si les noms diffèrent).
- Rien en base, rien sur disque, aucune tâche de fond.

### 214.3 Lots (revus le 12/12 : « le plus générique possible »)
1. **Fait** : page, vues logique et hébergement, volet, sites, menu,
   anglais ; module désactivable ; hébergement par **sources** (§ 214.4).
2. **Fait** (13/12) : vue physique **par les normes**, toutes marques : LLDP-MIB, table des
   MAC (BRIDGE-MIB, Q-BRIDGE-MIB), IF-MIB (vitesse, état) relevés par
   le collecteur SNMP ; CDP pour le vieux Cisco ; UniFi (API) en plus,
   comme une source parmi d'autres. Liens « plus lents que prévu »
   (alerte validée le 12/12). Switch non géré déduit.
3. Autres hyperviseurs (sources d'invités) : **fait et validé** (13/12) :
   ESXi par l'API vSphere (collecteur), Hyper-V (agent Windows),
   instantanés et points de contrôle, tout adapté aux sites et au parc
   (§ 214.8). Puis (lot 5, validé le 13/12, § 214.10) : libvirt/KVM,
   Incus/LXD, LXC, systemd-nspawn, Podman. bhyve et jails : **remis à
   plus tard, sur demande** (décision du 13/12, voir fin du § 214.10).
4. **Fait et validé** (13/12, § 214.9) : exports (notés dans l'audit) : SVG, PNG, draw.io, GraphML, CSV et
   JSON ; zoom et plein écran. La couleur selon le débit est **faite**
   (13/12) dans l'onglet Débits (§ 214.7).

### 214.4 Générique : des sources, un seul dessin
Demande du 12/12 : « le plus générique possible et compatible avec le
plus de choses ». Principe : le dessin ne connaît **aucune marque**.
Chaque vue lit un modèle commun (nœuds, liens, invités) rempli par des
**sources** ; ajouter une marque ou un hyperviseur = ajouter une source,
sans toucher au dessin, aux couleurs ni au volet.

| Vue | Sources | Compatibilité |
|---|---|---|
| Logique | IPAM (ARP des agents, DHCP, UniFi, Leazone, ping du collecteur) | tout ce qui a une adresse IP |
| Hébergement | Proxmox, ESXi, Hyper-V (lot 3) ; libvirt/KVM, Incus, LXD, LXC, nspawn, Podman (lot 5) ; bhyve, jails (plus tard) | hyperviseurs et moteurs de conteneurs courants |
| Physique | LLDP-MIB (IEEE 802.1AB) ; table des MAC ; IF-MIB ; CDP ; UniFi (lot 2) | presque tous les switchs administrables : Cisco, HPE/Aruba, Juniper, Netgear, TP-Link (Omada), D-Link, Zyxel, MikroTik, UniFi, Synology/QNAP… |

- **Normes d'abord** : LLDP et les tables MAC sont standard (MIB de
  l'IETF et de l'IEEE) ; les API propres à une marque (UniFi) ne
  servent qu'en plus, jamais seules.
- **Machines sans LLDP** (PC, caméras, imprimantes) : placées sur leur
  port grâce à la table des MAC du switch ; les agents envoient déjà
  leurs MAC (`mirador_adresse_info{mac}`) : rien à changer sur les
  machines.
- **Switch non géré** : plusieurs MAC derrière un même port d'un switch
  géré → un switch « non géré (déduit) » dessiné en pointillés.
- **Rien d'inventé** : un lien déduit est en pointillés et dit d'où il
  vient (volet : « vu par LLDP », « table MAC de USW-Pro-24 port 5 »…).
- **Agents** : aucun nouveau droit. Pas d'écoute LLDP sur les machines
  (il faudrait un accès brut au réseau) ; la table MAC du switch suffit.
- Code (lot 1) : `sourcesInvites` (une fonction par plateforme, même
  format d'invité) ; genres communs `qemu`/`vm` → VM, `lxc`/`ct` →
  conteneur système, inconnu → affiché tel quel ; chiffres et sous-titres
  calculés par plateforme (« 1 Proxmox · 2 Docker », « 2 VM · 1 LXC »).
- Coût : aucun de plus au lot 1 (même requêtes). Lot 2 : 4 tables SNMP
  de plus par switch, relevées **seulement si le module est actif**,
  au plus toutes les 5 min (la topologie change peu).

### 214.5 Désactivable
Demande du 12/12 : « il faut que ce module soit désactivable ».
- Réglages › Interface › Modules, case « Schéma réseau ». Décochée :
  - la page répond **404** avec un message (lien vers les réglages) ;
  - l'entrée quitte le menu et la recherche « Aller à… » ;
  - **rien n'est lu ni calculé** (la vérification est faite avant toute
    requête ; liste des modules gardée en mémoire) ;
  - lots suivants : les relevés SNMP propres au schéma (LLDP, table MAC)
    s'arrêtent aussi.
- Seul ce module est « désactivé » au sens fort ; les autres modules
  décochés restent seulement masqués (§ 167).
- Test : `TestSchemaReseauDesactive`.

### 214.6 Vue physique et SNMP « compatible au maximum » (lot 2)
Réponse du 12/12 aux questions (marque du switch, hyperviseurs, ordre) :
« il faut rendre compatible avec le maximum, SNMPv3 et LLDP compris ».

**SNMP, toutes versions** (collecteur, page du collecteur) :
- v3 (défaut) aux trois niveaux : `authPriv` (défaut), `authNoPriv`,
  `noAuthNoPriv` ; authentification SHA-256 (défaut), SHA-512, SHA-384,
  SHA-224, SHA, MD5 ; chiffrement AES (128), AES-256, AES-192, AES-256C,
  AES-192C (variantes Cisco), DES.
- v2c et v1 (communauté) pour le vieux matériel. v1 : pas de compteurs
  64 bits (repli sur `ifInOctets`/`ifOutOctets`), pas de GETBULK (WALK
  simple), une erreur sur un OID ne fait plus échouer les autres.
- Essai réel (sandbox seulement) contre net-snmp 5.9 : les 13
  combinaisons passent (`MIRADOR_SNMPD=… go test ./internal/collecteur/snmp/`).
- Ancien collecteur (sans la capacité `snmp2`) : le serveur ne lui envoie
  que les cibles v3 `authPriv` aux protocoles qu'il connaît, et pas la
  topologie. **Mettre à jour le collecteur** pour le reste.

**Topologie relevée** (`topologie.go`), toutes les 5 min, seulement si le
module Schéma réseau est actif (`topologie: true` dans la config du
collecteur) :

| Source | MIB | Donne |
|---|---|---|
| Équipement | SNMPv2-MIB, LLDP-MIB (`lldpLocChassisId`) | nom, description, MAC |
| Ports | IF-MIB (`ifName`/`ifDescr`, `ifType`, `ifPhysAddress`, `ifAlias`, `ifHighSpeed`, `ifOperStatus`) | nom, vitesse, état |
| Voisins | LLDP-MIB, sinon LLDP-V2-MIB ; CDP (Cisco) | qui est au bout du câble, son port, ses capacités |
| Table des MAC | Q-BRIDGE-MIB, sinon BRIDGE-MIB (entrées apprises seulement) | MAC vues derrière chaque port |

- Séries : `mirador_topo_equipement_info`, `mirador_topo_port_info`,
  `mirador_topo_voisin_info` (valeur : capacités LLDP),
  `mirador_topo_port_macs`, `mirador_topo_mac_info`,
  `mirador_topo_incomplet`. Au plus 32 MAC détaillées par port (au-delà,
  le nombre seulement : port vers le reste du réseau).
- UniFi (en plus) : `mirador_unifi_lien_info` (uplink des équipements,
  port des clients filaires, borne des clients Wi-Fi).

**Placement** (`schema_physique.go`), dans cet ordre de confiance :
1. LLDP/CDP : lien sûr, ports des deux côtés ;
2. UniFi : équipements et clients ;
3. table des MAC : une MAC vue sur plusieurs ports va sur celui qui en
   voit le moins (le plus proche) ; les ports avec un voisin LLDP sont
   ignorés ; ≥ 2 appareils physiques sur un port → **switch non géré
   déduit** (pointillés) ; MAC virtuelles (Proxmox, QEMU, Hyper-V,
   VMware, VirtualBox, Xen, Parallels, adresses locales) rattachées à
   leur hôte, ou en pointillés si seules.
- Machine du parc reconnue par sa MAC (agents : `mirador_adresse_info`,
  IPAM), son nom ou son IP. Appareil inconnu : nom de l'IPAM, sinon MAC.
- Arbre : racine = routeur, sinon switch géré le plus relié ; Internet
  au-dessus du routeur ; au plus 12 appareils par switch puis
  « + N autre(s) » (`déplier`) ; « N client(s) Wi-Fi » sous une borne.
- Volet : état, branché sur (switch, port, vitesse), son port, vu par
  (LLDP, CDP, UniFi, table des MAC, déduit), adresse, MAC, appareils
  branchés dessus ou clients Wi-Fi.

**Alerte `LienPlusLent`** (validée le 12/12, avertissement, 15 min) :
`ifHighSpeed > 0 and ifHighSpeed < max_over_time(ifHighSpeed[7d]) and
on (instance, ifIndex) ifOperStatus == 1`, évaluée toutes les 5 min.
Câble abîmé, prise mal enfoncée, appareil retombé en 100 Mbit/s. Après
7 jours la nouvelle vitesse devient l'habitude : l'alerte s'arrête. Le
lien passe en orange dans le schéma ; chiffre « Liens lents » (lien vers
les alertes). Ports UniFi : pas encore (UniFi a déjà `UnifiErreursPort`).

### Menaces
- Le schéma est une **carte du réseau** : page réservée aux comptes
  connectés ; **refusée aux comptes limités à un site ou à un groupe**
  (§ 176), comme l'IPAM (elle montre toutes les adresses d'un site) ;
  jamais sur la page de statut publique.
- Paramètres `vue`, `site`, `sel`, `deplier` : valeurs connues seulement
  (une valeur inconnue est ignorée), longueur bornée ; noms des machines,
  VM, conteneurs et sous-réseaux **échappés** par le gabarit (texte SVG
  compris).
- Lecture seule : aucune action, aucun formulaire.
- **SNMP v1, v2c, MD5, DES, `noAuthNoPriv`** (lot 2) : faibles ou en
  clair. Proposés seulement pour le vieux matériel ; le défaut reste v3
  `authPriv` SHA-256/AES. Badge « non chiffré » ou « faible » dans la
  liste des cibles. Lecture seule toujours (aucun SET). Communauté
  chiffrée en base comme les mots de passe v3, jamais réaffichée,
  1 à 64 caractères sans espace ; les champs qui ne vont pas avec la
  version choisie sont refusés. Conseil : vue SNMP en lecture seule
  limitée à l'adresse du collecteur, sur le switch.
- **Données relevées** : MAC et noms des voisins ne sont que de
  l'affichage (échappés) ; un équipement ne peut placer que ses propres
  ports ; tailles bornées (32 MAC détaillées par port, 500 clients Wi-Fi
  par borne, 40 lignes dans le volet).
- **Module décoché** : le collecteur ne relève plus la topologie (moins
  de trafic SNMP, rien de nouveau sur le réseau).

### Coût (mesuré)
Banc `TestCoutSchemaReseau` (`MIRADOR_MESURE=1`) : 200 machines, IPAM de
20 sous-réseaux et 2 000 adresses, 5 hôtes Proxmox × 20 invités, 300
conteneurs.

| Page | Cache des requêtes | Temps / page | HTML | Mémoire passagère | Allocations |
|---|---|---|---|---|---|
| `/ipam` (référence) | — | 6,35 ms | — | 4 450 Kio | — |
| Vue logique | vidé | 15,8 ms | 75 Kio | 6,3 Mio | 58 123 |
| Vue logique | gardé | 10,9 ms | 75 Kio | 5,9 Mio | 54 494 |
| Vue hébergement | vidé | 35,0 ms | 130 Kio | 7,6 Mio | 111 624 |
| Vue hébergement | gardé | 14,8 ms | 130 Kio | 6,4 Mio | 100 123 |
| Vue physique (lot 2) | vidé | 64,7 ms | 347 Kio | 13,7 Mio | 235 905 |
| Vue physique (lot 2) | gardé | 27,1 ms | 347 Kio | 11,8 Mio | 217 085 |

Vue physique : même parc + 10 switchs SNMP de 48 ports chaînés en LLDP,
190 machines et 400 inconnus dans les tables MAC (200 switchs non gérés
déduits), 10 bornes UniFi × 30 clients Wi-Fi. Cas extrême : un réseau
domestique ou de PME est 10 à 50 fois plus petit.

Collecteur (`TestCoutTopologie`, `MIRADOR_MESURE=1`) : relevé de la
topologie d'un switch de 48 ports, 48 voisins LLDP, 1 000 MAC : **2,9 ms
de CPU, 2 Mio passagers, 1 137 séries**, toutes les 5 min seulement
(≈ 0,001 % d'un cœur). Réseau : quelques dizaines de requêtes GETBULK par switch toutes
les 5 min. Serveur : 1 137 séries de plus par switch (≈ 38 points/s pour
10 switchs).


- Mémoire passagère seulement (rendue après la page) : rien de gardé,
  aucune tâche de fond, rien sur disque. Le plafond `GOMEMLIMIT` du
  serveur n'est pas touché.
- Calcul fait seulement à l'ouverture de la page ; 2 à 3 fois le coût
  de `/ipam`, du même ordre que les autres pages du parc.

### Tests
- `TestSchemaReseauLogique`, `TestSchemaReseauHebergement`,
  `TestSchemaReseauDeplier`, `TestSchemaFonctions`,
  `TestSchemaReseauDesactive`, `TestSchemaHoteGenerique` ; page ajoutée aux
  tests des comptes limités (403) et de l'anglais.
- Lot 2 : `TestSchemaReseauPhysique` (LLDP, table des MAC, switch non
  géré, UniFi, Wi-Fi, volets, lien lent, filtre de site),
  `TestSchemaPhysiqueFonctions`, `TestLienPlusLent`, `TestTopologie*`,
  `TestReleveurTopologie`, `TestVersionsSNMPReel` (net-snmp réel),
  `TestV1OIDAbsent`, `TestSecuriteSNMP`, `TestAdapterSNMP`,
  `TestSNMPInterface` (v2c puis retour en v3).
- `go test ./...`, `make verif`, gosec réussis.
- Essai réel dans Chromium avec la CSP active (serveur de démo) : vues
  logique et hébergement, clair et sombre, sans erreur dans la console.

### 214.7 Onglet « Débits (direct) » (demande du 13/12, maquette validée le 13/12, validé le 13/12)
Demande : « Possible de rajouter une carte avec les débits en temps
réel ? ». Réponses : rafraîchi toutes les **30 s** ; seuils **vert
< 50 %, orange 50 à 80 %, rouge > 80 %** du lien ; débit WAN sur le
nuage Internet ; maquette d'abord. Maquette sur la vue physique, puis
« Montre sur un onglet à part » : validée (« Oui »).

**La page** (`/network-map?vue=debits`) :
- Même arbre que la vue physique (§ 214.6), mais chaque lien est coloré
  selon son occupation ; les feuilles montrent « ↓ 312 M ↑ 41 M » à la
  place du port (le port passe dans l'info-bulle) ; les liens des
  switchs portent « port · ↓ … ↑ … · NN % ». Un lien sans compteur
  reste gris (« débit inconnu »).
- Sens : **↓ vers l'appareil** (descend l'arbre), **↑ vers son parent**.
- Chiffres du haut : Internet (↓ ↑ du WAN, « NN % de 1 Gbit/s »),
  liens saturés (> 80 %), liens chargés (50 à 80 %), plus gros débit.
- Volet sans sélection : « Liens les plus chargés », triés par
  occupation puis débit, 15 au plus puis « + N autre(s) » ; bouton vers
  Bande passante.
- Volet d'un appareil : celui de la vue physique, plus une ligne
  « Débit » (pastille « NN % du lien ») et la **courbe de la dernière
  heure** (SVG du serveur, pas d'une minute, pointillés à 80 % du lien),
  bouton « Voir dans Bande passante ».
- **Direct** : pastille « Débits en direct », âge de la mesure, lien
  « Arrêter » (`direct=0`, gardé dans tous les liens de la page) et
  « Reprendre le direct ». Seule la zone du schéma (`#sr-direct`) est
  rechargée (`recharge-page.js`, nouveaux attributs `data-cible` et
  `data-duree-max`) : le menu et le défilement restent en place. Sans
  JavaScript : `<meta refresh>` dans `<noscript>`.
- **Arrêt au bout de 15 min** : chaque rechargement prolonge la session
  (comme Bande passante en direct, § 97) ; un écran oublié ne doit pas
  garder une session ouverte sans fin. Message « direct arrêté après
  15 min : recharger la page pour le reprendre ».

**D'où viennent les débits** (rien de nouveau à collecter) :

| Lien | Compteurs | Sens |
|---|---|---|
| Port d'un switch SNMP | `ifHCInOctets`/`ifHCOutOctets` (`ifInOctets`/`ifOutOctets` en v1) du port côté parent | ↓ = sortie du port |
| Port d'un équipement UniFi | `unpoller_device_port_transmit/receive_bytes_total` du port parent | ↓ = émis par le port |
| Lien LLDP vu du côté enfant seulement | compteurs du port de l'enfant | inversé : ↓ = entrée |
| Machine du parc sans compteur côté switch | carte **principale** de l'agent (`node_network_*` de l'interface de la route par défaut, `mirador_adresse_info{principale="1"}`) | inversé |
| WAN | carte principale du routeur racine, s'il a l'agent | ↓ = entrée |

- Débit = `8 × irate(compteur[5m])` (deux derniers points : vrai
  « instantané », 30 s avec le pas de collecte). Une requête par famille
  (SNMP entrée et sortie, UniFi entrée et sortie, cartes des agents),
  agrégée par port : **4 à 7 requêtes instantanées par page**, gardées
  20 s dans le cache des requêtes.
- Occupation = `max(↓, ↑) / vitesse du lien` (`ifHighSpeed`, UniFi,
  sinon `node_network_speed_bytes`). Vitesse inconnue : débit affiché,
  pas de couleur ni de pourcentage.
- Les cartes secondaires (docker0, ponts, VPN) ne comptent pas : seule la
  carte principale est lue.

**Choix (coût)** :
- Rendu par le serveur, comme les autres vues : pas de WebSocket ni de
  flux dédié, pas de bibliothèque de graphes ; le rechargement partiel
  réutilise `recharge-page.js` (déjà servi pour l'écran mural).
- Rien de nouveau collecté ni stocké, aucune tâche de fond : coût nul
  sans page ouverte.
- Courbe : 2 requêtes de plage (1 h, pas de 1 min, 60 points) seulement
  quand un appareil est choisi.
- Au plus 300 machines lues par leur carte (celles qui n'ont pas de
  compteur côté switch) : la requête reste de taille bornée ; au-delà,
  ces machines restent en « débit inconnu ».

### Menaces (onglet Débits)
- Lecture seule, mêmes droits que la page (comptes limités refusés).
- **Session gardée ouverte** par le rechargement : plafond de 15 min,
  puis arrêt côté navigateur ; « Arrêter » à tout moment.
- Requêtes PromQL : noms de machines et de ports passés par
  `strconv.Quote` et `regexp.QuoteMeta` ; jamais de texte de
  l'utilisateur dans une requête (seulement des noms connus du serveur).
- Courbe SVG construite à partir de nombres seulement ; noms et ports
  échappés par le gabarit. CSP inchangée (classes CSS, aucun style en
  ligne).
- Paramètre `direct` : seule la valeur `0` change quelque chose.

### Coût (mesuré, onglet Débits)
Même banc (`TestCoutSchemaReseau`), plus les compteurs d'octets des 480
ports SNMP et deux cartes (eth0, docker0) pour chacune des 200 machines :

| Page | Cache des requêtes | Temps / page | HTML | Mémoire passagère | Allocations |
|---|---|---|---|---|---|
| Vue physique (rappel) | vidé | 67,7 ms | 346 Kio | 13,8 Mio | 236 815 |
| Onglet Débits | vidé | 87,3 ms | 356 Kio | 16,7 Mio | 254 962 |
| Onglet Débits | gardé | 29,0 ms | 356 Kio | 12,6 Mio | 225 370 |
| Onglet Débits + courbe | vidé | 85,7 ms | — | 16,8 Mio | — |

- Toutes les 30 s, le cache de 20 s est le plus souvent expiré : ≈ 87 ms
  de CPU par écran ouvert toutes les 30 s, soit **≈ 0,3 % d'un cœur**
  dans ce cas extrême (≈ 0,01 % pour un réseau domestique). Mémoire
  passagère seulement.
- Réseau : la zone du schéma seulement, compressée en gzip (§ 182) ;
  quelques Kio toutes les 30 s.
- 15 min au plus par ouverture : au pire 30 rechargements.

### Tests (onglet Débits)
- `TestSchemaReseauDebits` : WAN du routeur, ports SNMP (côté parent et
  côté enfant inversé), port UniFi, carte principale d'un NAS (docker0
  écarté), étiquettes, classes `occ-*`, ordre du volet, courbe et ligne
  des 80 %, `direct=0` (pas de script, « Reprendre le direct », liens
  qui gardent `direct=0`), vue physique inchangée (aucun `occ-`, aucune
  flèche).
- `TestDebitsFonctions` : `debitCourt`, `fleches`, `niveauOcc`,
  `pastilleOcc`, `pctOcc`, `occupation`, `filtreInstances` (échappement).
- Essai réel dans Chromium avec la CSP (serveur de démo) : clair et
  sombre sans erreur ; rechargement partiel (seule `#sr-direct` change,
  menu gardé, âge « il y a 3 s ») ; arrêt au bout de la durée maximale.

### 214.8 Lot 3 : ESXi, Hyper-V, et tout s'adapte au parc (demandes du 13/12, validé le 13/12)

Demandes : « Sa tourne pas chez moi mais fais esxi et hyperv / Fais une
maquette », puis « Tout dois s'adapter en fonction des sites et des
machines présentes dans mirador ». Réponses du 13/12 : adaptation
validée (1. Oui) ; ESXi par **l'API** (2. API) ; points de contrôle
Hyper-V comptés avec alerte au-delà de 7 jours (3. Oui).

**Tout s'adapte au parc** (maquette validée) :
- Onglets : seulement les vues qui ont des données (logique : IPAM ;
  physique et débits : topologie SNMP ou UniFi ; hébergement : au moins
  un hôte d'invités ou de conteneurs). Vue par défaut : la première qui
  a des données (jamais Débits).
- Un cadre par site dans chaque vue (« SITE X · N HÔTES », « SANS SITE »,
  « HORS SITE » pour les adresses publiques) ; un nuage Internet par
  routeur de tête ; les chiffres du haut ne montrent que les sources
  présentes (« Sans sauvegarde » seulement si une plateforme les suit).

**ESXi (et vCenter) par l'API vSphere, lue par le collecteur** :
- Clé `vsphere` de la configuration du collecteur (capacité `vsphere`),
  réglée dans la page du collecteur (bloc « Hôtes VMware »), comme les
  cartes de gestion (§ 199) : équipement rattaché, adresse du LAN,
  compte **« Lecture seule »**, mot de passe chiffré sur le serveur,
  certificat épinglable, 20 hôtes au plus, 2 min par défaut.
- Client **SOAP vim25 écrit à la main** (`encoding/xml`) : un ESXi seul
  n'a que cette API (l'API REST `/api` n'existe que sur vCenter).
  Appels : RetrieveServiceContent, Login, CreateContainerView,
  RetrievePropertiesEx (+ Continue, pages de 500 objets), Logout.
  Session et vue gardées d'une lecture à l'autre (un seul Login),
  reprises une fois si l'hôte les a fermées.
- Lu : VM (nom, uuid, allumée, vCPU, mémoire, processeur et mémoire
  utilisés, système, VMware Tools, arbre des instantanés → nombre et date
  du plus ancien ; modèles écartés), hôtes (processeur, mémoire),
  banques de données (taille, libre, accessible).
- Séries des VM au **format commun** `mirador_invite_*`
  (`plateforme="esxi"`) : le schéma les lit sans code propre à ESXi.

**Hyper-V, lu par l'agent Windows** :
- WMI `root\virtualization\v2` par l'objet COM `SWbemLocator`
  (bibliothèque go-ole, MIT, déjà dans `go.sum`) ; 7 requêtes SELECT,
  jamais une méthode. Collecteur ajouté seulement si le service `vmms`
  existe ; rythme lent (1 min).
- Lu : VM (GUID, nom, état), vCPU et mémoire de démarrage (réglages de
  la VM, pas ceux des points de contrôle), charge des processeurs
  virtuels, pulsation (services d'intégration), système invité (KVP
  `OSName`), points de contrôle standards **et** de récupération
  (nombre, date du plus ancien). Pas encore : mémoire utilisée par VM.
- **Droits [validé le 13/12]** : Windows ne donne la
  lecture de cet espace qu'aux administrateurs et au groupe
  « Administrateurs Hyper-V » (aucun droit « lecture seule » depuis
  Windows Server 2012 R2). L'agent reste **sans droits** par défaut : il
  voit Hyper-V, n'a pas le droit de lire, l'envoie
  (`mirador_hyperv_releve_erreur{motif="droits"}`) et le volet de l'hôte
  le dit. L'administrateur choisit d'ajouter `NT SERVICE\mirador-agent`
  au groupe (commande dans l'aide, avec le retour en arrière).
  Rien n'est fait automatiquement par l'installation.

**Schéma** :
- Volet d'une VM : processeur utilisé ; « Instantanés » (ESXi) ou
  « Points de contrôle » (Hyper-V) : nombre, âge du plus ancien,
  « à supprimer » au-delà de 7 jours (point orange sur le dessin).
- Volet d'un hôte ESXi : processeur et mémoire de l'hôte, banques de
  données (les plus pleines d'abord, « presque pleine » à 90 %,
  « inaccessible »). Hôte Hyper-V non lu : ligne « VM non lues : droits à
  donner au compte de l'agent » avec lien vers l'aide.
- Sous-titre d'un hôte ESXi : « · vSphere » (au lieu de « · SNMP » de la
  maquette).

**Alerte** : `InstantaneAncien` (avertissement, groupe `hebergement`) :
`time() − plus ancien > 7 j`, jointe à `mirador_invite_info` (nom, type,
plateforme) ; l'alerte colore la VM dans le schéma.

### Menaces (lot 3)
| Menace | Parade |
|---|---|
| Mot de passe vSphere volé | chiffré sur le serveur, déchiffré seulement à l'envoi au collecteur qui annonce la capacité ; jamais réaffiché, jamais dans l'audit ni les journaux ; à ressaisir si l'adresse, l'utilisateur ou l'empreinte change |
| Faux hôte ESXi (homme du milieu sur le LAN) | certificat épinglable (SHA-256), relevé côté serveur, jamais pris du formulaire ; sans épinglage, choix affiché « certificat non vérifié » ; TLS 1.2 au moins |
| Serveur compromis qui vise autre chose | adresse du LAN seulement (contrôle à la connexion, `ControleLAN`), pas de proxy, pas de redirection ; veto local `MIRADOR_SONDES=non` |
| Injection XML par l'identifiant ou le mot de passe | tout texte envoyé passe par `xml.EscapeText` (test avec `<` et `&`) |
| Réponse énorme ou piégée | 16 Mio au plus par réponse, 5 000 objets, 1 000 instantanés par VM, textes bornés à 64 caractères sans caractère de contrôle ; panique rattrapée |
| Actions sur les VM | ESXi : compte « Lecture seule », aucun appel d'action ; Hyper-V : SELECT seulement |
| Agent Windows compromis + groupe Administrateurs Hyper-V | **risque réel** : ce groupe peut arrêter, modifier ou supprimer les VM et lire leurs disques. D'où : rien par défaut, choix de l'administrateur, aide qui le dit, commande de retour en arrière |
| Session ESXi laissée ouverte | Logout à l'arrêt du collecteur ; une seule session par hôte |

### Coût (mesuré)
- **Collecteur, une lecture vSphere** (simulateur vcsim de VMware, outil
  de test seulement) : 20 VM : **5,6 ms, 0,44 Mio alloués** (128 séries) ;
  600 VM (vCenter, 7 hôtes, 2 pages) : 111 ms, 11,6 Mio alloués
  (3 626 séries). Toutes les 2 min : ≈ 0,005 % d'un cœur pour 20 VM.
  Décodage XML au fil de l'eau : moitié moins d'allocations qu'avec une
  copie de la réponse (0,94 → 0,44 Mio pour 20 VM).
- **Binaire du collecteur** : +156 Kio (10,85 → 11,01 Mo) ; govmomi
  aurait ajouté plusieurs Mio.
- **Agent Windows** : +157 Kio (go-ole) ; 7 requêtes WMI par minute
  (le travail est fait par le service WMI de Windows) ; aucun coût sans
  Hyper-V (collecteur pas ajouté).
- **Serveur** : vue Hébergement : 3 requêtes instantanées de plus
  (processeur, instantanés, plus ancien), dans le cache de 20 s ; volet
  d'un hôte : 6 requêtes, seulement quand il est ouvert.
- Stockage : par VM, 7 à 9 séries toutes les 2 min (ESXi) ou 1 min
  (Hyper-V).

### Tests (lot 3)
- `internal/collecteur/vsphere` : faux hôte SOAP en TLS (forme relevée
  sur vcsim) : lecture complète en 2 pages, mot de passe échappé, modèles
  écartés, VM arrêtée sans mesure, session gardée (pas de 2e Login),
  reprise après session fermée, Logout ; mauvais mot de passe, secret non
  déchiffré (aucun Login), empreinte fausse puis juste, hors LAN ;
  genre des fautes SOAP ; plafond d'instantanés.
- Essais contre **vcsim** (ESXi seul, et vCenter de 600 VM avec
  identifiants imposés) : lecture, pagination, mauvais mot de passe,
  cookie périmé, instantanés créés avec `govc`.
- `TestValiderVSphere`, `TestVSphereCollecteur` (capacité, déchiffrement,
  équipement détaché), `TestVSphereInterface` (ajout, mot de passe jamais
  réaffiché, gardé seulement si rien ne change, épinglage, retrait).
- Hyper-V (sous Linux, la lecture WMI ne peut pas l'être) : `dateCIM`,
  `systemeKVP`, `assemblerHyperV` (casse des GUID, réglages des points de
  contrôle ignorés, pulsation, KVP), séries, erreur de droits ;
  compilation et `go vet` pour Windows.
- `TestSchemaAdapteSitesEtParc` complété : processeur, instantané de
  12 jours « à supprimer », volet hôte (processeur, mémoire, banque à
  95 % « presque pleine »), Hyper-V sans droits signalé.
- **Pas essayé sur un vrai ESXi ni un vrai Hyper-V** (aucun chez
  l'utilisateur) : commandes de vérification proposées dans `PROGRES.md`.

### 214.9 Lot 4 : exports, zoom, plein écran (maquette validée le 13/12, validé le 13/12)

**Choix validés** (« 1. Oui 2. Ok 3. Oui 4 oui 5. Oui ») :
1. Six formats : SVG, PNG, draw.io, GraphML, CSV, JSON.
2. PNG fait **dans le navigateur** à partir du SVG.
3. SVG et PNG = **ce qui est à l'écran** (groupes repliés compris).
   draw.io, GraphML, CSV, JSON = **le schéma complet**, rien de replié.
4. Plein écran : le volet s'ouvre **par-dessus, à droite**, au clic sur
   un élément ; × pour le fermer.
5. Droits : ceux de la page. Qui voit la page peut exporter. Les comptes
   limités n'ont pas la page, donc pas l'export (même contrôle
   `c.lecture`).

**Ce qui est fait**
- Barre au-dessus du dessin : − / % / + / Ajuster, Plein écran, menu
  « Exporter » (6 liens, « Chaque export est noté dans l'Audit »).
- Une seule adresse : `GET /network-map/export?format=…&vue=…&site=…`.
  Rien de nouveau à écrire côté serveur pour le PNG.
- Nom du fichier : `mirador-schema-<vue>[-<site>]-AAAAMMJJ-HHMM.<ext>`.
- **SVG** : le même gabarit que l'écran (`schema-svg`), sans liens ;
  styles clairs et seuls symboles utilisés copiés dans le fichier ; pied
  « mirador · Schéma réseau · vue · site · date ». S'ouvre seul dans un
  navigateur, Inkscape, LibreOffice.
- **PNG** : le JS lit le SVG, le dessine sur un canvas (×2 au plus,
  16 000 px et 64 Mpx au plus), puis le télécharge.
- **Graphe commun** (`schema_graphe.go`) : éléments (id, genre, nom,
  état, site, parent, IP, MAC, machine, infos) et liens (genre, ports,
  vitesse, origine, déduit, lent, débits) pour les trois vues.
- **draw.io** : boîtes placées (colonne de feuilles avec tronc à gauche,
  sous-arbres côte à côte sous une barre, retour à la ligne à 3 200 px),
  liens orthogonaux avec coudes ; couleur selon le genre et l'état ;
  toutes les données en attributs (`mirador_id`, `ip`…) visibles dans
  « Modifier les données ». Port et vitesse en 3e ligne de la boîte
  (pas d'étiquettes qui se chevauchent).
- **GraphML** : même placement (format yEd), données en clés.
- **CSV** : `;`, BOM UTF-8 (Excel), lignes « élément » puis « lien ».
- **JSON** : `{"format":"mirador-schema","version":1,…}`, pour un script.
- **Zoom** : 25 % à 400 %, boutons, Ctrl + molette (garde le point sous
  la souris), glisser à la souris pour se déplacer ; gardé au
  rafraîchissement de l'onglet Débits.
- **Plein écran** : API Fullscreen (repli : classe CSS, Échap) ; le clic
  sur un élément remplace le dessin et le volet **sans recharger la
  page** (fetch + pushState ; retour arrière géré). Sans JS : rien ne
  change, les exports restent des liens.

**Pourquoi ces choix (coût)**
- Rien en tâche de fond, rien gardé en mémoire : chaque export est
  calculé à la demande puis jeté. Seuls les styles et symboles du SVG
  (~10 Kio) sont tirés une fois.
- PNG dans le navigateur : pas de bibliothèque d'image ni de moteur de
  rendu sur le VPS (qui en aurait coûté plusieurs Mio et du CPU).
- `encoding/xml` et `encoding/csv` étaient déjà dans le binaire :
  +188 Kio seulement, aucune dépendance ajoutée.

### Menaces (lot 4)
| Menace | Parade |
|---|---|
| Fuite de la carte du réseau | mêmes droits que la page (`c.lecture`, comptes limités refusés : test) ; **chaque export noté dans l'audit** (format, vue, site) ; si l'audit échoue, l'export est **refusé** |
| Export lancé à l'insu (préchargement du navigateur) | requête de préchargement refusée (503) ; liens marqués `download` et `data-sans-prechargement` ; `/*/export*` déjà exclu des règles de préchargement |
| Nom de machine piégé (`<script>`, `&`, guillemets) | SVG par html/template ; draw.io et GraphML par `xml.EscapeText` ; test avec `=cmd\|"<b>&x</b>` ; fichiers vérifiés bien formés par le test |
| Script ou lien dans le SVG ouvert à part | aucun `<a>`, aucun `href="/…"`, aucun `<script>` (test) ; symboles en `xlink:href="#…"` internes seulement |
| HTML dans draw.io | `html=0` dans chaque style : le texte reste du texte |
| Attribut en double (fichier draw.io refusé) | noms réservés écartés des infos (`id`, `label`…), test qui cherche les doublons |
| Formule dans le CSV (`=cmd…` ouvert dans Excel) | `csvSur` : apostrophe devant `= + - @` tabulation et retour chariot (même règle que l'export de l'audit) |
| Fichier énorme / déni de service | même calcul que la page (cache de 20 s), plafonds de la page ; PNG borné dans le navigateur ; profondeur du placement bornée à 64 |
| Mauvais format ou vue | 400 ; module coupé : 404 |

### Coût (mesuré, `TestCoutSchemaReseau`, `MIRADOR_MESURE=1`)
Parc simulé : 200 machines, 2 000 adresses IPAM, 100 invités,
300 conteneurs, 10 switchs ; cache gardé. Référence `/ipam` : 6,4 ms,
4,4 Mio alloués.

| Vue | Format | Temps | Taille | Alloué (passager) |
|---|---|---|---|---|
| Logique | SVG | 9,5 ms | 51 Kio | 5,7 Mio |
| | draw.io | 19,2 ms | 1 780 Kio | 22,6 Mio |
| | GraphML | 18,1 ms | 1 925 Kio | 22,8 Mio |
| | CSV | 10,0 ms | 379 Kio | 9,9 Mio |
| | JSON | 12,2 ms | 809 Kio | 12,1 Mio |
| Hébergement | SVG | 13,6 ms | 104 Kio | 6,2 Mio |
| | draw.io | 7,8 ms | 383 Kio | 7,3 Mio |
| | GraphML | 7,7 ms | 435 Kio | 7,5 Mio |
| | CSV | 6,4 ms | 68 Kio | 4,3 Mio |
| | JSON | 6,9 ms | 154 Kio | 4,7 Mio |
| Physique | SVG | 26,7 ms | 283 Kio | 12,1 Mio |
| | draw.io | 14,7 ms | 997 Kio | 14,9 Mio |
| | GraphML | 14,6 ms | 1 121 Kio | 15,0 Mio |
| | CSV | 10,2 ms | 199 Kio | 7,7 Mio |
| | JSON | 11,4 ms | 418 Kio | 8,9 Mio |

- Un export coûte comme une page (10 à 30 ms), seulement au clic ;
  la mémoire est rendue juste après (GOMEMLIMIT inchangé).
- PNG : 0 sur le serveur (c'est le SVG) ; dans le navigateur, une image
  de quelques Mo pendant le calcul.
- Binaire du serveur : **+188 Kio** (57 446 407 → 57 638 918 octets).
- JS : 12,6 Ko (4,2 Ko compressé), ajouté au fichier unique `mirador.js`.

### Tests (lot 4)
- `TestSchemaExportHebergement` : barre et menu dans la page ; SVG comme
  à l'écran (« + 5 autres »), sans lien ni script, déplié si demandé ;
  JSON complet (14 VM) ; draw.io et GraphML bien formés, sans attribut en
  double, nom piégé échappé ; CSV (BOM, formule neutralisée) ; une ligne
  d'audit par export ; format inconnu 400 ; préchargement 503.
- `TestSchemaExportLogiquePhysique` : les deux autres vues, liens
  câble/Wi-Fi/WAN, ports et vitesses.
- `TestPlacerGraphe` : aucune boîte qui en chevauche une autre, liens
  faits de segments droits, sortie sous le parent, colonne et 3e ligne.
- `TestPerimetre` : export refusé (403) aux comptes limités.
- Navigateur (Playwright, simulation locale) : les 6 téléchargements,
  PNG de 307 Ko, zoom (boutons, Ctrl + molette, glisser), Ajuster, zoom
  gardé au rafraîchissement, plein écran + volet par-dessus sans
  rechargement, ×, sortie, retour arrière ; sans JS : zoom, plein écran
  et PNG cachés, autres exports présents ; aucune erreur dans la console.
- Fichiers draw.io ouverts et redessinés pour vérifier le placement
  (vues physique et hébergement).

### 214.10 Lot 5 : libvirt/KVM, Incus/LXD, nspawn, Podman (13/12, validé le 13/12)

Demande du 13/12 : « Fais tout comme tu le souhaites » (plan proposé :
libvirt, Incus/LXD, nspawn, Podman ; bhyve et jails plus tard ; pas de
maquette, le dessin ne change pas).

**Principe** : même format commun que ESXi et Hyper-V
(`mirador_invite_*`) : le serveur n'a presque rien à apprendre (noms des
plateformes). **Aucun droit nouveau pour l'agent.**

| Plateforme | Agent (sans droits, chaque minute) | Assistant root (toutes les 15 min, lecture seule) |
|---|---|---|
| libvirt/KVM | cgroup `machine.slice/machine-qemu\x2d<n>\x2d<nom>.scope` (ou `machine/…libvirt-qemu`) : CPU, mémoire | XML des VM (`/etc/libvirt/qemu`, `/run/libvirt/qemu` pour les VM transitoires) : vCPU, mémoire, système (libosinfo) ; instantanés (`/var/lib/libvirt/qemu/snapshot`, date de création). **Aucune connexion à libvirtd** |
| Incus / LXD | cgroup `lxc.payload.<nom>` (projet : `<projet>_<nom>`) | API locale par le socket Unix, `GET /1.0/instances?recursion=2&all-projects=true` : état, limites, système, instantanés, mémoire des VM |
| LXC seul | cgroup `lxc.payload.<nom>` (nommé « LXC ») | — |
| nspawn | cgroup `systemd-nspawn@<nom>.service` ou `machine-<nom>.scope` : CPU, mémoire, limites `cpu.max` et `memory.max` | noms des machines de `/var/lib/machines` (arrêtées comprises) |
| Podman | collecteur Docker par le même relais (API compatible) ; `GET /version` → « Podman Engine » : `mirador_conteneurs_moteur_info{moteur="podman"}`, le schéma écrit « Podman » | — |

- **Rapprochement** cgroup ↔ liste de l'assistant : par le nom ; pour
  libvirt, avec la règle de libvirt qui fabrique le nom donné à systemd
  (caractères retirés, 64 au plus : `machineLibvirt`, testée).
- **Processeur** : ratio = temps pris / temps écoulé / vCPU de l'invité
  (cœurs de l'hôte s'il n'a pas de limite) ; rien au premier passage.
- **Sans assistant** (ou liste de plus de 45 min) : seulement les invités
  en marche, avec le nom du cgroup, sans instantanés.
- **Identifiant** = nom (`projet/nom` pour un projet Incus) ; le schéma
  n'écrit plus « VM web » quand l'identifiant est le nom.
- **Instantanés** : affichés dès que la plateforme les compte (nouveau
  drapeau, plus de liste de plateformes) ; alerte *InstantaneAncien*
  inchangée, elle marche seule.
- **Assistant root** : format 9 ; exigé seulement si l'agent voit un de
  ces hyperviseurs (pas d'alerte « assistant trop ancien » ailleurs).
- **Relais Docker** : `/version` ajouté à la liste blanche (GET, chemin
  exact ; donne la version du moteur, rien d'autre).
- Détection au démarrage de l'agent (comme Proxmox) : rien n'est lancé
  sans libvirt, Incus, LXD, nspawn ni invité dans les cgroups ; jamais
  dans un conteneur.
- **Écartés** : client du protocole libvirt (go-libvirt : plusieurs Mio
  de code généré, et une connexion au démon) ; groupe `libvirt` ou
  `incus-admin` pour l'agent (valent root) ; lecture de
  `/etc/os-release` dans les machines nspawn (fichier de l'invité, liens
  possibles vers l'hôte) ; bhyve et jails (FreeBSD, plus tard).

### Menaces (lot 5)
| Menace | Parade |
|---|---|
| Agent compromis qui pilote les VM | l'agent n'a aucun droit nouveau : cgroups en lecture (ouverts à tous) ; aucun groupe `libvirt`, `incus-admin`, `kvm` |
| Assistant root détourné par un fichier piégé | chemins figés ; fichiers ouverts sans suivre de lien (`O_NOFOLLOW`, contrôle du type) ; taille bornée (1 Mio par VM, 64 Kio lus par instantané) ; 2 000 invités, 1 000 instantanés par VM ; noms filtrés (`[A-Za-z0-9_][A-Za-z0-9._+-]*`, test avec `<script>`) |
| API Incus (vaut root) mal employée | seul l'assistant root l'appelle ; **GET seulement**, adresse figée, sans proxy ni redirection (test) ; 20 s au plus ; réponse de 16 Mio au plus ; seuls nom, projet, type, état, limites, système, mémoire et dates d'instantanés gardés : pas de variable d'environnement (test) |
| Secret dans le XML d'une VM (mot de passe VNC) | seuls nom, mémoire, vCPU, identifiant libosinfo et dates sont décodés (test avec `passwd`) |
| Relais Docker élargi | un seul chemin ajouté, exact (`/version`), GET ; test de la liste blanche (permis et refusés) |
| Fichier root.json énorme | limite existante (1 Mio) ; une liste trop longue est coupée |

### Coût (mesuré)
- **Agent, un passage** (50 VM libvirt + 50 conteneurs Incus en marche,
  liste de l'assistant comprise) : **0,8 ms, 93 Kio alloués**, 500 points ;
  chemins gardés en cache comme pour Proxmox. Chaque minute : ≈ 0,001 %
  d'un cœur. Rien sans hyperviseur (collecteur pas lancé).
- **Assistant root, un passage** (100 VM libvirt avec 3 instantanés
  chacune + 100 instances Incus) : **12 ms, 5,6 Mio alloués**
  (passagers) toutes les 15 min. Un seul tampon de 64 Kio pour les
  instantanés (25 → 5,6 Mio).
- **Binaires** : agent +64 Kio (9 658 631 → 9 724 167 octets) ;
  serveur +4 Kio.
- **Séries** : 5 à 7 par invité (comme ESXi et Hyper-V) ; Podman : 1 de
  plus par hôte.
- **Serveur** : une requête de plus par vue Hébergement (Podman), dans le
  cache de 20 s.

### Tests (lot 5)
- `racine` : `TestLireLibvirtEtNspawn` (VM définie, transitoire, arrêtée,
  instantanés et le plus ancien, nom piégé, XML cassé, lien jamais suivi,
  image `.raw`, verrous ignorés) ; `TestLireIncus` (GET seul, chemin,
  projets, VM, limites `0-3` et `50%`, aucune variable d'environnement) ;
  `TestLireIncusAncienEtErreurs` (sans `all-projects`, réponse trop
  grosse, redirection refusée, démon arrêté noté sans bloquer le reste) ;
  `TestUnitesHV` ; `BenchmarkLireHyperviseurs`.
- `collect` : `TestMachineLibvirt` (règle de nommage de libvirt),
  `TestHyperviseurs` (rapprochement, projet Incus, VM Incus sans cgroup,
  limites nspawn, LXC seul, libvirt sans systemd, LXC de libvirt ignoré,
  ratio CPU au 2e passage, sans assistant) ; `TestPodman` (moteur lu une
  fois par heure) ; `BenchmarkHyperviseurs`.
- Serveur : `TestSchemaHyperviseursLinux` (« KVM + nspawn · 2 VM · 1 CT »,
  « Incus · 1 CT », « Podman · 1 conteneur », volets, instantané de 9 j
  « à supprimer », identifiant avec « / »).
- Relais : `TestListeBlancheRelais` complété (`/version` permis,
  `/versionx` refusé).
- **Pas essayé sur de vrais hôtes** (formats relevés dans la
  documentation et le code de libvirt, Incus et systemd) : commandes de
  vérification dans l'aide (`aide.md#hyperviseurs-linux`) et `PROGRES.md`.

**bhyve et jails (FreeBSD) : remis à plus tard** (13/12, l'utilisateur
m'a laissé choisir) :
- aucun chez l'utilisateur (seulement OPNsense), et pas de FreeBSD pour
  essayer ici ;
- l'agent FreeBSD n'a pas d'assistant root : il faudrait lire les
  structures brutes du noyau (`kern.proc.all`, `jail_get`) sans pouvoir
  vérifier leur forme : risque d'un résultat faux sans le voir ;
- à reprendre si quelqu'un le demande, avec un hôte pour essayer.

## 215. Silences et maintenances plus simples, modifiables après ajout (demande du 13/12) **[Fait, à valider]**

Demande : « rendre plus user-friendly l'ajout de silence et maintenance ;
pouvoir les modifier après ajout » (cas d'origine : alerte
« Inhabituel » sur le réseau du PBS pendant la vérification hebdomadaire
des sauvegardes). Accord : « fais tout », bouton Modifier aussi pour les
inhibitions et les dépendances.

### 215.1 Ce qui est fait
1. **Modifier** sur chaque silence (en cours ou à venir), maintenance,
   inhibition et dépendance (page Alertes › Silences et maintenances) :
   - lien `/mute?modifier=silence:12` : le même formulaire qu'à la
     création, rempli, ligne marquée dans le tableau ;
   - « Enregistrer les modifications » ou « Abandonner » ; un refus
     ramène au formulaire de modification ;
   - l'auteur d'origine est gardé ; l'audit note `silence_modifie`,
     `maintenance_modifiee`, `inhibition_modifiee`, `dependance_modifiee`
     avec la version d'avant et celle d'après ;
   - silence annulé ou fini : plus modifiable (message « élément
     introuvable ») ;
   - maintenance récurrente de 24 h ou plus (posée par la commande
     `maintenance`) : pas de bouton (le formulaire « de … à … » la
     raccourcirait) ; à modifier avec la commande.
2. **Cible sans PromQL** (silence et maintenance) : « Choisir dans les
   listes » (alerte, machines à choix multiple, une étiquette en plus,
   ex. `mesure` = `réseau`) ou « Avancé » (saisie libre, comme avant).
   - Le **serveur** fabrique le sélecteur :
     `{alertname="Inhabituel", instance=~"pbs|proxmoxbackup", mesure="réseau"}`
     (noms de machines protégés avec `regexp.QuoteMeta`) ; une machine
     seule pour une maintenance donne `machine:NOM` (comme avant) ;
   - une cible enregistrée est relue dans les listes si elle s'y écrit,
     sinon le formulaire s'ouvre en mode avancé (site:, groupe:, vraie
     expression, plusieurs étiquettes) ;
   - mêmes contrôles qu'avant (sélecteur qui vise tout refusé).
3. **Aperçu** sous la cible : « Touche 2 alertes en cours : … » (liens
   vers les alertes, 20 au plus), ou « aucune alerte en cours ne
   correspond ». Mis à jour pendant la saisie (400 ms après le dernier
   changement) par `GET /mute/preview` (admin, lecture seule, JSON) ; en
   mode listes, la cible fabriquée est recopiée dans le champ avancé.
4. **Depuis une alerte** : menu « Silence ▾ » de la page Alertes et page
   de l'alerte : « Autre durée… » et « Maintenance récurrente… » ouvrent
   le formulaire avec la cible de l'alerte (`/mute?alerte=ID&pour=…`) ;
   maintenance proposée « chaque semaine », règle en commentaire.
   Le sélecteur d'une alerte (silence en un clic compris) garde aussi
   l'étiquette `mesure` : un silence de « Inhabituel » sur le réseau ne
   coupe plus le CPU de la même machine.
5. **Durée plus simple** : boutons 1 h, 4 h, 24 h, 7 j, et « ou jusqu'à »
   (date de fin, prioritaire sur la durée). Le code 2FA d'un silence de
   plus de 24 h est demandé aussi quand c'est la date de fin qui le
   rallonge (script et serveur).

### 215.2 Choix
- Sans script, tout marche (mode des listes en CSS `:has`, cible
  fabriquée par le serveur) ; le script ajoute l'aperçu et les durées
  rapides (`js/29-mute-forms.js` ; le double envoi passe en
  `30-double-submit.js`, toujours dernier).
- Modification en place (`UPDATE`) plutôt que « annuler + recréer » :
  numéro gardé, historique clair dans l'audit.
- Machines en liste à choix multiple (comme le périmètre des comptes,
  page Utilisateurs) : rien à ajouter au script.

### Coût (mesuré)
- Page : une requête SQL de plus (liste des règles).
- Aperçu : seulement pendant la saisie d'un admin. `BenchmarkViser`
  (1 000 alertes en cours, cible par groupe, lecture des machines en base
  comprise) : 0,7 ms et 1,2 Mio passagers par appel. Cible par sélecteur :
  sans requête SQL.
- RAM gardée, CPU en service, disque : aucun changement.
- Script : +5 Kio (non compressé).

### Menaces
- Mêmes droits qu'avant : modifier demande le rôle admin et, pour une
  maintenance, une inhibition, une dépendance ou un silence de plus de
  24 h, le code 2FA (ou le mode administration), comme créer. Testé :
  maintenance et silence de 30 h refusés sans code.
- Aperçu : GET admin seulement, lecture seule ; cible vérifiée comme à
  l'enregistrement ; réponse JSON (pas de HTML) ; le script n'accepte
  que des liens `/alerts/NN` et écrit tout en `textContent`.
- Sélecteur fabriqué par le serveur : valeurs échappées (`"`, `\`,
  retour à la ligne) et noms de machines protégés dans l'expression
  régulière ; nom d'étiquette limité à `[a-zA-Z_][a-zA-Z0-9_]*`.
- Audit : avant / après gardés pour chaque modification.

### Tests
- `notif` : `TestModifierSourdine` (valeurs, auteur gardé, audit avant /
  après, refus sans changement, silence annulé ou fini, élément
  inconnu), `TestViser` (sélecteur, machine, groupe, silence refusant
  `machine:`), `BenchmarkViser`.
- `console` : `TestCibleSimple` (fabrication et relecture, échappement,
  mode avancé), `TestLireFenetre`, `TestSourdineModifier` (poser avec les
  listes, formulaires préremplis, code 2FA, retour au formulaire, aperçu,
  depuis une alerte), `TestMenuSilenceLiens`.
- `go test ./...`, `make verif`, gosec réussis.
- Navigateur (démo) : formulaires ouverts, aperçu affiché, aucune erreur
  JavaScript.

## 216. Choisir des machines sur un grand parc, Modifier partout, inhibitions sans PromQL (demande du 13/12) **[Fait, à valider]**

Demande : « d'autres pages pourraient être améliorées comme celle-ci ? Il
faut que ce soit possible sur un grand parc pour choisir les machines ».
Réponse : « 1 tout / 2 fais comme tu veux / 3 le mieux ».

### 216.1 Ce qui est fait
1. **Un seul sélecteur de machines**, le même partout (gabarit
   `choix-machines`, script `js/30-machine-picker.js`) :
   - la page n'envoie que les machines déjà choisies, en « puces »
     cochées (décocher = retirer) ;
   - recherche dans le parc au clavier (250 ms après la frappe), filtres
     site et groupe, 50 résultats au plus avec le total
     (« 312 trouvées sur 5 000, les 50 premières ») ; « Tout cocher » ;
   - raccourcis « + tout le site X », « + tout le groupe Y » sur les
     pages qui savent les suivre ;
   - sans script : un champ où coller des noms (virgules, espaces ou
     retours à la ligne) ; Entrée ne soumet pas le formulaire ;
   - recherche : `GET /data/machine-search?q=&site=&groupe=` (admin, JSON,
     lecture seule).
2. **Branché sur 6 pages** :
   | Page | Vide | Site / groupe |
   |---|---|---|
   | Silence (cible en listes) | toutes | dépliés en leurs machines du moment (un silence ne vise que des étiquettes) |
   | Maintenance (cible en listes) | toutes | seul : `site:X` / `groupe:Y`, suit le parc ; avec d'autres : machines du moment |
   | Dépendance : enfant ; parent (une seule machine) | refusé | comme la maintenance ; sélecteur PromQL toujours possible (« Avancé ») |
   | Réglages › Sites et groupes (machines d'une valeur) | aucune | — (noms inconnus refusés) |
   | Règles › Machines exclues | aucune | `groupe:` / `site:` gardés, suivent le parc ; machines en alerte proposées à part |
   | Sécurité › Adresses SSH connues | toutes | — (une ligne par machine choisie) |
   | Nouvelle règle (modèles) | toutes | un site seul ou plusieurs sites seuls : `site=~`, suit le parc ; sinon machines du moment |
   La taille d'un sélecteur passe de 1 Kio à 16 Kio (silence sur quelques
   centaines de machines) ; au-delà, le message conseille un site ou un
   groupe.
3. **Modifier** ajouté :
   - destinataires par site ou groupe (Réglages › Notifications),
     `?modifier_dest=N` ; audit par l'écriture des réglages (avant /
     après) ;
   - adresses SSH connues (Sécurité), `?modifier_ssh=ID` : plage,
     machine (une seule, ou toutes), note ; doublon refusé ; audit
     `ssh_adresse_modifiee` ;
   - recherches de logs enregistrées : ✎ à côté du raccourci ; le nom et
     les filtres affichés remplacent ceux enregistrés (préférence
     personnelle : sans audit, comme l'ajout).
4. **Inhibition sans PromQL** : « Quand cette alerte est en cours »,
   « taire » une alerte ou toutes les autres, gravités en cases, « seulement
   sur la même machine / le même site » + autres étiquettes ; aperçu
   (alertes source en cours, alertes qui seraient tues) ; mode avancé
   gardé ; une inhibition enregistrée se relit dans les listes si elle
   s'y écrit. « Toutes les autres » = `{alertname=~".+", alertname!="A"}`.
5. **Destinataires** : chaque ligne dit combien de machines elle vise
   aujourd'hui (« site lyon → 42 machines ») ; suggestions avec le nombre.

### 216.2 Choix
- Recherche côté serveur plutôt que la liste du parc dans chaque page : la
  page ne grossit plus avec le parc (voir les mesures).
- Lecture légère du parc pour le sélecteur (`nom, site, groupe`, 3
  colonnes) au lieu de la fiche complète des machines : appelée à chaque
  frappe.
- Compte limité (SPEC § 176) : la recherche ne voit que son périmètre
  (même filtre que le reste de l'interface).
- « Suit le parc » seulement là où le moteur sait relire un site ou un
  groupe (maintenance, dépendance, exclusion, `site=` d'une règle) ;
  ailleurs, dépliés au moment de l'enregistrement, et l'aide le dit.
- Le texte du bouton ne dit plus « (suit le parc) » : l'aide de chaque
  page dit ce qui est fait.

### Coût (mesuré, `TestCoutChoixMachines`, MIRADOR_MESURE=1)
5 000 machines (20 sites, 50 groupes), page entière, avant → après :
| Page | Taille | Temps | Alloué / requête |
|---|---|---|---|
| `/mute` | 560 → 37 Kio | 34 → 1,8 ms | 17 → 0,8 Mio |
| `/settings/sites` (machines d'un site) | 665 → 62 Kio | 29 → 17 ms | 17 → 10 Mio |
| `/rules/except/X` (200 exclues) | 164 → 43 Kio | 21 → 5 ms | 13 → 3 Mio |
| `/rules/new` | 192 → 34 Kio | 18 → 1,3 ms | 12 → 0,8 Mio |
| `/security` | 148 → 27 Kio | 17 → 1,4 ms | 12 → 0,3 Mio |
| `/data/machine-search` (nouveau) | 4,6 Kio | 3,5 ms | 2,3 Mio |
- À 2 000 machines : `/mute` 244 → 36 Kio, recherche 1,6 ms.
- Silence sur un site de 250 machines : 5 ms pour l'enregistrer.
- RAM gardée, CPU en service, disque : aucun changement ; la recherche ne
  sert que pendant qu'un admin choisit.
- Script : +7 Kio (non compressé).

### Menaces
- Recherche : admin seulement, lecture seule, JSON ; périmètre du compte
  appliqué ; noms écrits par le script en `textContent`.
- Valeurs envoyées revérifiées par le serveur : machines connues (sites,
  SSH), noms protégés dans les expressions régulières (`QuoteMeta`),
  valeurs échappées, sélecteur qui vise tout refusé, 5 000 valeurs lues
  au plus.
- Modifier demande les mêmes droits que créer (admin ; code 2FA pour les
  adresses SSH à chaque fois, et pour destinataires, dépendances,
  inhibitions comme avant) ; une recherche de logs d'un autre compte ne
  se modifie pas (testé).
- Inhibition fabriquée : jamais « tout taire » (filtre précis exigé),
  une alerte ne se fait pas taire elle-même.

### Tests
- `console` : `TestLireChoixValeurs`, `TestChoixMachines` (recherche,
  filtres, limite de 50, machine refusée cachée, dépliage, silence par
  site, maintenance par groupe, dépendances), `TestFiltreCibles`,
  `TestInhibSimple`, `TestInhibitionListesPage`, `TestSSHConnuesSecurite`
  (plusieurs machines, Modifier), `TestDestinatairesParSiteConsole`
  (Modifier, nombre de machines), `TestRecherchesLogsModifier`,
  `TestGrandParcListes1212` (aucune liste du parc dans les pages),
  `TestReglesSaufEtListe`, `TestSourdineModifier`.
- `flotte` : `AjouterSSHConnues`, `ModifierSSHConnue` (doublon, ligne
  inconnue). `notif` : `TestViserInhibition`.
- `go test ./...`, `make verif`, gosec ; démo dans Chromium.

## 217. Schéma réseau : VPS, VM sous leur hôte, débits, ponts internes (retour du 13/12) **[Fait, à valider]**

Retour de l'utilisateur, captures à l'appui :
- VPS marqués « HORS SITE » dans la vue logique, alors que la vue
  physique les range dans leur site ;
- deux machines en « Branchement inconnu » ; les machines en accès
  Internet direct (VPS) aussi, débit compris ;
- le débit d'un hôte Proxmox entier recopié sur chacune de ses VM ;
- un sous-réseau « lxdbr0 de z2m » (pont LXD interne à la machine z2m) ;
- un réseau nommé « ens18 de ansible » (nom d'une machine, pas du réseau).

### 217.1 Causes
- Vue logique : un site qui n'avait que des adresses publiques était
  titré « HORS SITE » même s'il avait un nom ; le site d'une adresse
  publique ne venait que de l'IPAM (pas de la machine).
- IPAM : les adresses des agents étaient lues sur toutes les interfaces,
  ponts internes compris ; un réseau trouvé par les agents était nommé
  « <interface> de <première machine> ».
- Vue physique : UniFi donne à chaque VM le port de son hôte. Chaque VM
  était un lien vers ce port, avec les compteurs du port (le débit de
  l'hôte). Une VM avec agent comptait comme un appareil physique.
- Une machine sans switch connu allait toujours en « Branchement
  inconnu », même un VPS.

### 217.2 Ce qui est fait
1. **Vue logique** : « HORS SITE » seulement pour les adresses sans site ;
   site d'une adresse publique = celui de l'adresse, sinon celui de sa
   machine. Réseau sans nom : le préfixe en titre, sans le répéter dessous.
2. **IPAM** :
   - adresses des agents sur les ponts internes ignorées dès la requête
     (`docker*`, `br-*`, `veth*`, `cni*`, `virbr*`, `lxcbr*`, `lxdbr*`,
     `incusbr*`, `podman*`, `cali*`, `flannel*` ; pas `vmbr*` : pont
     Proxmox qui porte l'adresse de l'hôte) ; même liste pour les voisins ;
   - ce que l'ancienne version avait enregistré sur ces ponts (adresses,
     réseau « lxdbr0 de z2m ») est retiré au tour suivant, sans attendre
     la fin de l'historique ; jamais un réseau créé à la main ;
   - plus de nom « interface de machine » : le nom vient d'une étendue
     DHCP (Leazone), d'un VLAN nommé ou d'une note ; les anciens noms
     sont effacés au tour suivant. Page IPAM : « sans nom : en donner un
     ci-dessous ».
3. **Vue physique** :
   - VM et conteneurs connus de la vue Hébergement (Proxmox, libvirt,
     Hyper-V, ESXi, Incus…) rangés sous leur hôte (lien « héberge ») ;
     l'hôte devient un nœud qui porte ses invités ; s'il n'était vu qu'à
     travers eux, il prend leur port ;
   - port qui porte plusieurs appareils : un hôte prend le port et les
     adresses de VM passent dessous (déduites) ; sinon un switch non géré
     déduit (appareils physiques), ou un « Hôte de VM (déduit) » (rien
     que des adresses de VM) ;
   - **Accès Internet direct** : machine sans switch connu dont l'adresse
     IPv4 de la route par défaut est publique ; zone à part dans son site,
     volet, export (Internet → machine, lien WAN).
4. **Débits** : le débit d'un port n'est dessiné qu'une fois ; une VM
   montre le débit de sa propre carte (agent), sinon rien ; un VPS, celui
   de sa carte (zone, volet avec la courbe, export).
5. **Pare-feu sans agent** (précision de l'utilisateur : `fw` est un
   OPNsense, passerelle de tous ses réseaux, qui envoie par Telegraf) :
   - une machine qui envoie `pf_entries` (OPNsense, pfSense) est un
     routeur : racine de l'arbre, Internet au-dessus ; sans branchement
     connu, dessinée seule (Internet → elle) au lieu de « Branchement
     inconnu », et son volet dit comment la relier ;
   - Telegraf n'envoie ni adresse ni MAC : une adresse de l'IPAM nommée
     comme une machine du parc (nom saisi, ou alias UniFi) donne sa MAC à
     cette machine, donc son port de switch ;
   - un pare-feu qui est une VM reste sous son hôte ;
   - WAN : pas de débit (Telegraf ne dit pas quelle carte est le WAN).
6. **Invités sans switch** : une VM ou un LXC du parc que le switch ne
   voit pas (LXC derrière un pont, cas possible de `collecteur-lan`) passe
   sous son hôte quand celui-ci est sur le schéma.
7. **LAG et table des MAC UniFi** (captures de l'utilisateur : `Fw`
   nommée dans l'IPAM, vue seulement par l'ARP des voisins ; dans UniFi,
   ports 12 et 13 agrégés « LAGG Firewall » avec la MAC de fw). Le
   contrôleur ne liste pas une passerelle d'un autre fabricant parmi ses
   clients :
   - collecteur : pour chaque port, `aggregated_by` (port maître du LAG)
     et la table des MAC (`mac_table`, sinon `last_connection`), lue en
     flux ; séries `mirador_unifi_port_lag_info`,
     `mirador_unifi_port_mac_info` (8 adresses au plus : au-delà, port de
     liaison, seul le nombre est envoyé) et `mirador_unifi_port_macs` ;
   - serveur : un LAG = un seul lien « Port 12+13 », vitesses et débits
     additionnés (courbe : somme des ports) ; une machine du parc vue
     seulement dans la table des MAC d'un port est placée sur ce port
     (pas les adresses inconnues : pas de puces de plus ; pas un port qui
     porte une borne ou un switch UniFi) ;
   - il faut le collecteur à jour (page du collecteur) pour ces séries.

### 217.3 Choix
- Hôte des VM pris dans les données de la vue Hébergement (déjà lues,
  20 s de cache) plutôt que deviné : exact, et générique (toute
  plateforme de cette vue). Repli sur les adresses MAC de VM (préfixes des
  hyperviseurs, adresses administrées localement) pour les VM sans agent
  et sans nom connu.
- Pas de nom automatique de réseau plutôt qu'un nom inventé : le préfixe
  est juste ; le nom saisi (note) reste prioritaire.
- Accès direct : adresse IPv4 publique de la route par défaut (série
  `mirador_adresse_info{principale="1"}`, déjà envoyée), pas la dernière
  adresse vue par le serveur (une machine du LAN derrière une box a
  aussi une adresse publique vue de l'extérieur).
- Ménage des ponts : une fois au tour IPAM, quelques lignes lues ; rien à
  faire chez l'utilisateur.
- Pare-feu Telegraf relié par le nom de son adresse plutôt que deviné
  (« .1 ou .254 du réseau ») : une passerelle n'a pas toujours ces
  adresses, et une erreur placerait un autre appareil en haut de l'arbre.

### Coût (mesuré, `TestCoutSchemaReseau`, MIRADOR_MESURE=1)
200 machines, 5 hôtes Proxmox de 20 invités, 10 switchs SNMP (cache des
requêtes gardé, avant → après) :
| Vue | Temps | Alloué / page |
|---|---|---|
| Physique | 28,5 → 28,9 ms | 12,3 → 13,0 Mio |
| Débits | 28,6 → 30,5 ms | 12,9 → 13,8 Mio |
- Une requête en plus (adresses de la route par défaut) et les invités
  (déjà dans le cache de la vue Hébergement). RAM gardée, disque, agent :
  aucun changement. IPAM : moins de séries lues (ponts ignorés).

### Menaces
- Aucune entrée nouvelle : seulement des métriques déjà relevées ; les
  noms (VM, UniFi) passent par l'échappement du dessin.
- Ménage IPAM : seulement les lignes non revues à ce tour, sur un nom ou
  une interface de pont interne connu ; jamais un réseau créé à la main.
- Un invité ne peut pas « voler » un port : il passe sous un hôte qui est
  une machine du parc approuvée, nommé par l'hyperviseur.

### Tests
- `ipam` : `TestPontsInternesEtNoms` (ménage, réseau manuel et vrai
  réseau gardés, nom vidé), `TestInterfacesVirtuelles` ; tests existants
  mis à jour (plus de nom « eth0 de nas »).
- `console` : `TestSchemaHotesEtPortsPartages` (cas des captures : hôte
  Proxmox et VM sur un port UniFi, VM sans agent, adresse de VM, deux
  appareils sur un port, VPS ; débit du port dessiné une seule fois ;
  volets ; export), `TestSchemaReseauLogique` (SITE OVH, HORS SITE sans
  site, réseau sans nom, page IPAM), `TestSchemaPareFeuTelegraf` (fw seul
  en routeur, puis relié par le nom de son adresse ; LXC sous son hôte).
- Coût après le point 5 : vue physique 28,0 ms, Débits 28,4 ms (une
  requête de plus, en cache).
- Point 7 : `TestPortsMacsEtLAG` (collecteur : LAG, table des MAC,
  port de liaison, `last_connection`) ; `TestSchemaPareFeuTelegraf` (cas
  réel : fw vu seulement dans la table des MAC des ports 12 et 13 en LAG,
  relié en 2 Gbit/s, débits additionnés). Collecteur : 2 à 10 séries de
  plus par port actif (borne du relevé inchangée : 40 000 points) ;
  serveur : 2 requêtes de plus, en cache.
- `go test ./...`, `make verif`, gosec ; rendu vérifié dans Chromium.

## 218. Switch UniFi sous un « Switch non géré », alertes prises en charge comptées (retour du 13/12) **[Fait, à valider]**

Retour de l'utilisateur :
- dans le schéma réseau, le switch UniFi apparaît comme un switch non géré ;
- une alerte prise en charge reste comptée sur l'icône « Alertes ».

### 218.1 Causes
- **Schéma** : UniFi peut donner une adresse de plus sur le port qui va
  vers fw (LAG ports 12+13) : adresse CARP, autre interface de fw,
  appareil vu à travers lui. Deux appareils sur un même port = mirador
  inventait un « Switch non géré » entre fw et le switch UniFi. Dessin
  obtenu : fw → Switch non géré → switch UniFi. En plus, fw n'était
  marqué routeur qu'après ce partage des ports.
- **Compteur** : le compteur « Alertes » du menu comptait toutes les
  alertes actives, prises en charge comprises. Ce même nombre sert à la
  pastille de l'icône de l'application installée et au titre de l'onglet.
  La page Alertes (« À traiter ») et les notifications push les
  enlevaient déjà : les nombres ne collaient pas.

### 218.2 Ce qui est fait
1. **Schéma, vue physique** (et onglet Débits, exports) :
   - un port qui porte un seul équipement d'infrastructure (routeur,
     switch, borne, voisin LLDP) : cet équipement garde le port ; les
     autres adresses vues sur ce port passent sous lui (lien déduit, en
     pointillés). Plus de switch non géré inventé ;
   - plusieurs équipements d'infrastructure sur un même port : le switch
     non géré déduit reste (il y en a sans doute un) ;
   - les pare-feux (OPNsense, pfSense par Telegraf) sont marqués routeurs
     avant ce partage.
2. **Compteur « Alertes »** (menu, pastille de l'icône, titre de
   l'onglet) : les alertes prises en charge ne comptent plus, ni pour le
   nombre ni pour la couleur. Quand la prise en charge finit (durée
   passée, « Reprendre »), l'alerte compte de nouveau.

### 218.3 Choix
- Équipement d'infrastructure seul sur le port = il garde le port : un
  lien vers un routeur ou un switch voit toujours plus d'une adresse ;
  c'est normal, pas le signe d'un switch caché.
- Prises en charge lues en base (une requête courte, index des alertes
  en cours) plutôt que gardées dans le moteur d'alertes : c'est la base
  qui sait (bouton, Telegram, fin de durée), même source que la page
  Alertes et que les push. Requête faite seulement s'il y a une alerte
  active.

### Coût (mesuré)
- Compteur : 0,08 ms par page avec 200 alertes actives (100 prises en
  charge) et 5 000 dans l'historique ; aucune requête sans alerte active.
- Schéma (`TestCoutSchemaReseau`, 200 machines) : vue physique 39,6 →
  37,4 ms, Débits 41,2 → 46,0 ms (bruit de la machine de mesure, même
  nombre d'allocations) ; mémoire allouée identique.
- RAM gardée, disque, agent, collecteur : aucun changement.

### Menaces
- Aucune entrée nouvelle. Compteur : même périmètre qu'avant (un compte
  limité ne compte que ses machines).

### Tests
- `console` : `TestSchemaPortVersRouteur` (cas du retour : adresse de
  plus sur le LAG vers fw ; switch UniFi branché sur fw, adresse sous fw,
  seul le switch non géré du port 9 reste), `TestRelaisUnique`,
  `TestCompteurAlertesCouleur` (critique prise en charge : pas comptée ;
  toutes prises en charge : zéro).
- `go test ./...`, `make verif`.

## 219. Trafic web en direct et historique : nginx, Traefik, Caddy, Apache, HAProxy, Nginx Proxy Manager (demande du 13/12) **[Lot 1 fait le 13/12, à essayer (§ 219.11) ; lot 2 fait le 14/12, à valider (§ 219.12) ; lot 3 fait le 14/12, à valider (§ 219.13) ; lot 4 fait le 14/12, à valider (§ 219.14) ; pages rangées le 14/12, à valider (§ 219.15) ; page Requêtes HTTP le 14/12, à valider (§ 219.16) ; huit améliorations le 14/12, à valider (§ 219.17)]**

Demande : « une vue en temps réel du trafic nginx, Traefik et autres ».
Réponses du 13/12 : le maximum de cas (hôte et Docker), **tous les
formats**, **tout voir** (requêtes/s par site, codes, temps de réponse, IP
et pays, chemins, défilé des requêtes), **avec historique**, serveurs :
nginx, Traefik, Caddy, Apache, HAProxy, Nginx Proxy Manager.

### 219.1 Ce que voit l'utilisateur (maquette)
- Page **Trafic web** (menu, sous « Bande passante ») ; période
  « ● En direct », 15 min, 1 h, 24 h, 7 j ; filtres machine, serveur,
  site, codes. Onglet « Trafic web » aussi sur la page d'une machine qui
  a un serveur web (même contenu, filtré).
- **En direct** (chaque seconde, comme § 97 et § 147) : requêtes/s,
  part des 5xx, temps de réponse p95 et médiane, débit sortant ; sites
  retriés chaque seconde (courbe des 60 s, barre des codes, p95, débit) ;
  chemins et clients les plus actifs (pays, logiciel, adresse qui ne
  reçoit que des 4xx marquée) ; codes, méthodes, logiciels clients ;
  **défilé des dernières requêtes** (pause, « erreurs seulement »).
- **Historique** : requêtes par minute empilées par famille de code,
  temps de réponse (médiane, p95, seuil d'alerte), sites sur la période,
  chemins et clients les plus actifs par heure.
- **Sources trouvées** : ce que les agents ont détecté (machine, serveur,
  journal lu, format reconnu ou « à compléter » avec la ligne à ajouter).
  Rien à déclarer à la main.

### 219.2 Source : les journaux d'accès, lus par l'agent
Seule source commune à tous les serveurs, et seule qui donne chemins,
adresses et durées. Les métriques intégrées (Traefik et Caddy
`/metrics`, nginx `stub_status`) n'ont ni chemins ni adresses, et
`stub_status` n'a pas les sites : gardées en **repli** (lot 4) quand le
journal d'accès est coupé.

| Serveur | Où l'agent lit | Formats reconnus |
|---|---|---|
| nginx (hôte) | `access_log` des fichiers de `/etc/nginx` (sinon `/var/log/nginx/*access*.log`) | combined, common, `$request_time` / `$upstream_response_time` / `$host` en plus, JSON (`escape=json`) |
| Traefik | sortie Docker (proxy Docker déjà utilisé) ou fichier `accessLog.filePath` (volume lu par les montages du conteneur) | JSON, format CLF de Traefik (combined + n°, routeur, service, durée) |
| Caddy | sortie Docker ou fichier `log { output file }` | JSON (`request.host`, `status`, `duration`, `size`…) |
| Apache | `CustomLog` de `/etc/apache2`, `/etc/httpd` | common, combined, vhost_combined, `%D` / `%T` en plus |
| HAProxy | journald ou syslog (déjà lus par l'agent) | `option httplog`, `option tcplog` (mode TCP : pas de code ni de chemin) |
| Nginx Proxy Manager | volume `/data/logs` du conteneur (`proxy-host-*_access.log`) | format de NPM |
| Autre / personnalisé | chemin donné dans la page de la machine | modèle saisi avec la syntaxe `log_format` de nginx ou `LogFormat` d'Apache |

- Format reconnu **tout seul** sur les premières lignes, puis surveillé
  (plus de 10 % de lignes illisibles : « à compléter » et alerte info).
- Détection : processus (`nginx`, `traefik`, `caddy`, `haproxy`,
  `apache2`/`httpd`) et conteneurs par image ; aucune commande lancée,
  aucun port ouvert (règles du projet).
- Lecture comme le syslog de FreeBSD (§ 175) : suivi chaque seconde,
  rotation (changement d'inode, troncature) gérée, ligne de 16 Kio au
  plus, fichiers ordinaires seulement (pas de lien symbolique suivi hors
  des dossiers de logs).
- Droits : l'agent reste non root. Moyens possibles (question du 13/12 :
  « il existe d'autres moyens ? ») — voir § 219.9, **à choisir**.

### 219.3 Ce que l'agent calcule et envoie
L'agent ne renvoie **pas** chaque ligne : il compte sur place.
- **Chaque minute, par site** (métriques ordinaires) :
  `mirador_web_requetes_total{site, serveur, classe}` (2xx…5xx),
  `mirador_web_octets_total{site, sens}`,
  `mirador_web_duree_secondes_bucket{site, le}` (12 seaux fixes : p50,
  p95, p99 calculés par le serveur, additionnables entre machines).
- **Chaque heure, par site** : 20 premiers chemins, adresses (pays par
  la base GeoIP de « Flux bloqués »), codes, logiciels clients ; calcul
  borné (algorithme « Space-Saving », 200 entrées par liste) ; envoyé
  en JSON (lot ≤ 64 Kio), gardé **30 jours** en base.
- **En direct** (seulement page ouverte, mécanisme du § 97) : un relevé
  par seconde (sites, classements des 10 dernières secondes) et
  **50 lignes au plus** pour le défilé (échantillon au-delà, dit à
  l'écran). En mémoire du serveur seulement, jamais écrit.
- **Site** = nom du routeur Traefik, `server_name` de nginx, sinon l'en-tête
  Host ; 50 sites par machine au plus (le reste dans « autres ») : un
  Host inventé par un robot ne crée pas de série.
- Chemins : partie après « ? » retirée ; identifiants longs (UUID,
  nombres, jetons de 16 caractères et plus) remplacés par « … » ; masquage
  des secrets des logs appliqué au défilé.

### 219.4 Alertes proposées (règles ordinaires, modifiables)
- `TraficWebErreurs` : plus de 5 % de 5xx sur un site pendant 5 min (au
  moins 1 req/s) ; `TraficWebLent` : p95 > 800 ms pendant 10 min ;
  `TraficWebSilence` : site d'habitude actif sans requête depuis 15 min ;
  `TraficWebScan` (info) : une adresse fait plus de 200 réponses 4xx en
  5 min ; `JournalAccesIllisible` (info).

### 219.5 Choix et coût (estimés, à mesurer à chaque lot)
| Choix | Pourquoi | Coût estimé |
|---|---|---|
| Lecture des journaux d'accès par l'agent | tous les serveurs, chemins et adresses, rien à exposer | 1 à 3 µs par ligne (JSON lu sans `encoding/json`, champs cherchés directement) : ~0,3 % d'un cœur à 1 000 req/s ; rien quand il n'y a pas de trafic |
| Compteurs et seaux de durée, pas de lignes | 18 séries par site, quel que soit le trafic | 10 sites ≈ 180 séries par machine ; 50 au plus ≈ 900 |
| Classements horaires bornés | « tout voir » dans l'historique sans exploser la base | ≈ 20 Kio par site et par heure, 30 jours ≈ 150 Mio pour 10 sites (à mesurer, compté dans le plafond de 8 Go) |
| Direct à la demande (§ 97) | aucun coût quand personne ne regarde | ≈ 3 à 6 Kio/s par serveur suivi, page ouverte seulement |
| Mémoire de l'agent | classements et tampons bornés | ≤ 2 Mio en tout |

### 219.6 Menaces
- Lignes hostiles (injection dans l'interface, UTF-8 invalide, lignes
  géantes) : longueur bornée, texte nettoyé, affiché par `textContent`.
- Host inventé, chemins aléatoires (explosion du nombre de séries) :
  50 sites, classements bornés, chemins seulement en classement horaire.
- Jetons dans les adresses : « ? » retiré, identifiants masqués, masquage
  des logs ; lignes brutes jamais gardées.
- Adresses IP (données personnelles) : visibles aux connectés selon
  leur périmètre ; réglage d'affichage et de conservation (§ 219.10).
- Lecture de fichiers : droits de l'agent seuls (non root, groupe `adm`
  ou ACL), fichiers ordinaires, pas de lien symbolique suivi ; un chemin
  donné par un conteneur (montage) doit être sous un dossier de logs ou un
  volume Docker.
- Rien n'est exécuté, aucun port ouvert, rien de modifié chez
  l'utilisateur : les lignes de config (JSON de Traefik, `%D` d'Apache…)
  sont données dans la page, il les applique lui-même.

### 219.7 Lots proposés
1. Agent : détection, formats, compteurs par minute ; page historique ;
   désactivation à tous les niveaux (§ 219.8).
2. Direct et défilé.
3. Classements horaires (chemins, clients, pays, logiciels) et alertes.
4. Formats personnalisés, repli sur les métriques Traefik / Caddy /
   `stub_status`, aide « à compléter ».

### 219.8 Désactivable (demande du 13/12 : « doit pouvoir être désactivé si besoin »)
Même principe que le schéma réseau (§ 214.5), avec en plus l'arrêt chez
les agents, pour que « désactivé » veuille dire **coût zéro** :
| Niveau | Où | Effet |
|---|---|---|
| Tout le module | Réglages › Interface › Modules, case « Trafic web » | page en **404** avec un lien vers les réglages ; entrée retirée du menu, de « Aller à… » et des pages des machines ; alertes `TraficWeb*` mises en pause ; **les agents arrêtent de lire les journaux** |
| Le détail seulement | Réglages › Trafic web, case « Chemins, adresses et requêtes » (avant : « … et défilé », § 219.16) | seuls les compteurs par minute restent (requêtes, codes, durées, volumes) ; plus de classements ni de défilé (utile pour la vie privée) |
| Une machine | page de la machine, onglet « Trafic web » | l'agent de cette machine arrête de lire |
| Une source | page Trafic web › Sources, bouton « Ne plus lire » | ce journal n'est plus lu (ex. un serveur de test, un format illisible) |

- Transmis aux agents par la configuration distante (§ 22) : arrêt en
  quelques secondes, sans redémarrer l'agent. Un agent trop ancien ne lit
  rien de toute façon.
- Désactivé : rien n'est lu, calculé ni envoyé (vérification faite avant
  toute lecture ; état gardé en mémoire côté serveur et côté agent).
- Données déjà reçues : **gardées** (supprimées par la conservation
  normale). Bouton à part « Effacer les données du trafic web »
  (administrateur, confirmation) pour tout supprimer tout de suite.
- Réactivé : la lecture reprend **à la fin** des journaux (pas de
  relecture du passé, pas de pic de charge).
- Par défaut (réponse du 13/12) : module **désactivé**, sur une
  installation neuve comme après une mise à jour. Une fois le module
  coché, le détail est activé (on peut le décocher) et toutes les sources
  trouvées sont suivies.
- Tant qu'il est désactivé, les agents ne lisent aucun journal d'accès.
  Seule aide : la page Applications, qui repère déjà nginx, Traefik,
  Caddy, Apache et HAProxy (§ 122), affiche une ligne « Serveur web
  détecté : activer Trafic web (Réglages › Interface › Modules) ».
  Aucun coût de plus : ce repérage existe déjà.
- Tests prévus : `TestTraficWebDesactive` (404, menu, rien lu côté
  serveur), test de l'agent (configuration reçue → lecteurs arrêtés,
  fichiers fermés), test par machine et par source.
- Coût de la désactivation : aucun ; un champ de plus dans la
  configuration envoyée aux agents (quelques octets).

Réponses du 13/12 : maquette **validée** ; classements horaires gardés
30 jours et les 5 alertes **validés** ; IP : **un réglage** (§ 219.10) ;
droits de lecture : « il existe d'autres moyens ? » (§ 219.9).

### 219.9 Droits de lecture des journaux : les moyens possibles
| Moyen | Ce qu'il faut faire | Pour | Contre |
|---|---|---|---|
| **Sortie Docker** (Traefik, Caddy, nginx en conteneur) | rien, ou journal d'accès vers la sortie standard | aucun droit en plus : passe par le proxy Docker déjà en place | seulement pour les conteneurs |
| **ACL ciblée** | le script d'installation pose `setfacl` en lecture sur les seuls dossiers des serveurs web (`/var/log/nginx`, `apache2`/`httpd`, logs de NPM), avec une ACL par défaut pour les fichiers créés par la rotation | l'agent ne lit que ces dossiers ; tient après `logrotate` ; tous les systèmes Linux | système de fichiers avec ACL (ext4, xfs, btrfs : oui ; ZFS : `acltype=posixacl`) ; à refaire si un nouveau serveur web est installé (relancer le script) |
| **Groupe `adm`** (Debian/Ubuntu) | une ligne `SupplementaryGroups` | le plus simple | ouvre **tout** `/var/log` (dont `auth.log`) : plus large que besoin |
| **Journal du système** (journald) | le serveur web écrit ses accès dans journald (nginx : `access_log syslog:server=unix:/dev/log` ; HAProxy le fait déjà) | aucun droit en plus : l'agent lit déjà journald | change la config du serveur web ; journald limite le débit (≈ 330 lignes/s par service par défaut : pertes au-delà) ; le journal se remplit plus vite, les autres logs partent plus tôt. Pour les petits sites |
| Assistant root (§ 6.4) | — | — | **écarté** : il tourne toutes les 15 min, pas en continu ; le faire tourner en permanence = un processus root qui lit des lignes venues d'Internet |
| Droit « tout lire » (`CAP_DAC_READ_SEARCH`) | — | — | **écarté** : l'agent pourrait lire tous les fichiers (clés, `/etc/shadow`) |
| Changer le propriétaire des fichiers (`logrotate create … mirador`) | — | — | **écarté** : fragile (écrasé par les mises à jour des paquets) |

**Proposition** : choisir **tout seul** selon le cas, du plus sûr au
moins sûr, et le dire dans la carte « Sources trouvées » :
1. conteneur → sortie Docker (rien à faire) ;
2. fichier sur l'hôte → **ACL ciblée**, posée par le script
   d'installation avec l'option `--trafic-web` (lancée par l'utilisateur,
   jamais par mirador) ;
3. ACL impossible (système de fichiers sans ACL) → la page propose le
   journal du système (ligne nginx à ajouter) ou, en dernier, le groupe
   `adm`, avec ses limites écrites.

### 219.10 Adresses IP : réglage (réponse du 13/12)
Réglages › Trafic web, « Adresses des clients » :
- **Entières** (par défaut) ;
- **Masquées** : IPv4 sans le dernier nombre (`203.0.113.x`), IPv6
  limitée au /48 ; les classements regroupent alors par bloc ;
- **Non gardées** : seulement le pays et le type de logiciel ; plus de
  classement « Clients », ni d'adresse dans le défilé.
- Le masquage est fait **par l'agent**, avant l'envoi : une adresse
  masquée ne quitte jamais la machine. Le pays est calculé par le
  serveur sur l'adresse reçue (entière ou bloc : le bon pays dans
  presque tous les cas).
- Changer le réglage ne réécrit pas l'historique : un bouton « Masquer
  aussi l'historique » (administrateur, confirmation) le fait.
- Coût : aucun (quelques octets de configuration, un calcul par ligne
  négligeable).

Droits de lecture (§ 219.9) : proposition **validée le 13/12** (« Oui »)
avec le départ du lot 1.

### 219.11 Lot 1 fait (13/12) : détection, formats, compteurs, page historique, désactivation
**Agent** (`internal/agent/webtrafic`, Linux) :
- Sources cherchées toutes les 30 s, lues chaque seconde, **à partir de
  la fin** (jamais de relecture du passé) :
  - fichiers de l'hôte : dossiers habituels (`/var/log/nginx`,
    `apache2`, `httpd`, `caddy`, `traefik`, `haproxy`), chemins
    `access_log` / `CustomLog` de la configuration de nginx et d'Apache
    (sous `/var/log/` seulement, sans variable) ; journaux d'erreurs,
    archives (`.gz`, `.1`) et fichiers de plus de 7 jours écartés ;
  - conteneurs (proxy Docker déjà en place) : sortie standard des
    conteneurs d'images connues (traefik, caddy, nginx, openresty, swag,
    httpd, haproxy, Nginx Proxy Manager), et leurs volumes de logs
    (NPM : `/data/logs/proxy-host-*_access.log`) ;
  - journal du système : programmes haproxy, nginx, apache2, httpd,
    caddy, traefik (entrées de plus de 2 min ignorées au démarrage).
- Fichiers : fichiers ordinaires seulement (lien symbolique refusé),
  rotation (renommé puis recréé) et troncature suivies, 4 Mio lus au plus
  par seconde et par fichier, lignes de plus de 16 Kio ignorées ; 60
  sources au plus.
- Formats reconnus seuls, ligne par ligne (changement de format suivi) :
  JSON (Traefik, Caddy, nginx `escape=json`), combined, common,
  vhost_combined, Traefik CLF, NPM, HAProxy HTTP et TCP.
- Envoyé chaque relevé (30 s), par (site, serveur) :
  `mirador_web_requetes_total{classe}` (2xx, 3xx, 4xx, 5xx, autre,
  tcp), `mirador_web_octets_total{sens}`, `mirador_web_duree_secondes`
  (9 seaux : 10 ms à 2,5 s et +Inf, somme, nombre ; seulement si le
  journal donne la durée), et l'état des sources
  (`mirador_web_source_info{etat=lu|attente|illisible|droits}`,
  `mirador_web_source_lignes_total`). **Aucune ligne, aucun chemin,
  aucune adresse n'est envoyé** dans ce lot.
- Site = nom demandé (Host, sans port, minuscules, filtré) ; sans nom :
  routeur Traefik / frontend HAProxy ; sinon « - ». 50 sites par machine ;
  un nom nouveau n'entre que si la réponse est 2xx, 3xx ou TCP (un Host
  inventé par un robot, en 4xx, va dans « autres ») ; un site sans
  requête depuis 24 h est oublié.
- Réglages reçus du serveur : `trafic_web` (oui / non) et
  `trafic_web_ignorer` (sources décochées : `fichier:/chemin`,
  `docker:nom`, `journal:programme`, contrôlées par l'agent ; servent
  seulement à comparer, rien n'est ouvert d'après elles). Capacité
  annoncée : `web` (nom court : l'en-tête reste sous 100 caractères).

**Serveur** :
- Module « Trafic web » dans Réglages › Interface › Modules, **décoché
  par défaut**, même sur une installation existante : nouvelle liste
  `actifs` des modules « à activer » (les autres restent dans la liste
  des modules masqués, comme avant). Décoché : page en 404 avec un lien
  vers les réglages, entrée retirée du menu, rien d'envoyé aux agents
  (`trafic_web` posé par le serveur seulement, jamais saisi à la main).
- Paquet `internal/server/traficweb` : réglage `trafic_web` (machines
  exclues, sources décochées par machine), audité, transmis tout de
  suite aux agents (`SignalerConfig`).
- Page `/web-traffic` (maquette validée, sans le direct ni les
  classements, lots 2 et 3) : périodes 15 min, 1 h, 24 h, 7 j ; filtres
  machine, serveur, site (un clic sur un site) ; 4 cartes (requêtes et
  pointe, 5xx et 4xx, p95 et médiane, volumes) ; courbe empilée des
  requêtes par minute ; médiane et p95 ; tableau des sites ; carte
  « Sources trouvées » (état et conseil par source : droits, format non
  reconnu…, « Ne plus lire » / « Lire », « Ne rien lire sur cette
  machine ») ; « Effacer les données du trafic web » (administrateur,
  case de confirmation, audit).
- Page de la machine : bloc « Trafic web » (sources lues, exclure /
  reprendre). Page Applications : « Serveur web détecté sur N machines :
  activer Trafic web » tant que le module est décoché (administrateur ;
  une requête, cache de 20 s).
- `histogram_quantile` ajouté aux fonctions permises du langage des
  règles (stable, ne lit rien de plus que les seaux ; servira aussi à
  l'alerte TraficWebLent du lot 3). Les quantiles de la page sont
  calculés en Go sur une seule lecture des seaux (`quantileSeaux`,
  mêmes valeurs que Prometheus, testé).
- Script d'installation de l'agent : `--trafic-web` (seul sur une
  machine déjà installée : pose les droits et s'arrête) et
  `--trafic-web-dossier DOSSIER` (répétable : chemin absolu contenant
  « log », pas dans `/var/lib/docker`, `/etc`, `/root`, `/home`). ACL
  `u:mirador-agent:rX` récursive **sans suivre les liens**, ACL par
  défaut pour les fichiers recréés par la rotation, traversée seule
  (`x`) sur les dossiers parents si besoin ; liste notée dans
  `/etc/mirador-agent/trafic-web.dossiers`, tout est retiré à la
  désinstallation. Sans `setfacl` ou sans ACL : message avec les autres
  moyens (journal du système, groupe `adm`).

**Mesures** (13/12) :
| Quoi | Mesure | Objectif / remarque |
|---|---|---|
| Agent, une ligne texte (nginx, HAProxy) | 0,65 µs, 112 o alloués | 1 % d'un cœur ≈ 15 000 requêtes/s |
| Agent, une ligne JSON (Traefik, Caddy) | 4,7 à 6,3 µs | 1 % d'un cœur ≈ 1 600 requêtes/s ; plus léger possible si besoin (lecture JSON sans table) |
| Agent, 1 million de lignes d'un fichier | 0,67 s | |
| Agent, mémoire (50 sites, 1 fichier) | ≈ 1,1 Mio | < 30 Mio : tenu |
| Agent, séries | 17 par site (sans durée : 6) ; 870 pour 50 sites | 12 seaux au départ → 9 après mesure |
| Disque serveur | ≈ 17 séries × 2 880 points par jour et par site, ≈ 60 Kio/jour/site | conservation normale |
| Page, 10 machines × 5 sites, 7 j de données | 15 min 14 ms · 1 h 18 ms · 24 h 189 ms · 7 j 1,0 s (99 Mo alloués) ; ensuite 3 à 4 ms (cache 60 s) | 7 j : 4,6 s et 1,8 Go avant (seaux relus 5 fois) |

- 24 h et 7 j : une lecture par famille, un point par pas (10 min, 1 h ;
  fenêtres qui ne se chevauchent pas : chaque point brut lu une fois) ;
  totaux = somme des pas, courbes = somme des sites. Le lecteur de
  l'interface lit 500 000 points au plus : `increase(...[7d])` en brut
  n'aurait tenu que pour 24 séries.
- Limites : plus de 2 000 séries par requête refusées par le lecteur
  (≈ 330 sites pour les requêtes, ≈ 180 avec durées : p95 alors « — ») ;
  7 j reste à ~1 s sur un grand parc. Solution prévue au lot 3 : les
  heures précalculées (comme la page Bande passante), qui servent aussi
  aux classements horaires.
- Fichier recréé par la rotation en `0600` : l'ACL par défaut est
  masquée (droits du groupe à 0) ; nginx et Apache recréent en `0640`
  (Debian) : lisible.

**Menaces (lot 1)** :
- Lignes venues d'Internet : lues comme du texte (pas d'expression
  régulière lancée sur elles, découpage borné à 40 morceaux, 16 Kio par
  ligne) ; noms de site filtrés (`[a-z0-9._-]`, 100 caractères) ; 50
  sites par machine : un robot ne peut pas créer de séries sans fin.
- L'agent ne lit que des fichiers ordinaires choisis par lui (jamais un
  chemin venu du serveur), sans suivre de lien ; droits : ACL ciblée en
  lecture, jamais tout `/var/log`, jamais root, jamais
  `CAP_DAC_READ_SEARCH`.
- Filtres de la page : valeurs échappées dans PromQL (essai avec
  guillemets et `or vector(1)`), 200 caractères. Actions (suivi, exclusion,
  effacement) : administrateur, jeton CSRF, audit ; retour seulement vers
  `/web-traffic` ou la page de la machine.

**Tests** : formats (12 lignes types, changement de format, Host),
compteurs (bornes, oubli après 24 h), lecteur (fichiers, rotation,
troncature, archives et erreurs écartées, configuration nginx, journal,
Docker, sources ignorées), volumes des conteneurs, configuration de
l'agent (`trafic_web`, sources invalides refusées), page
(`TestTraficWeb` : désactivé par défaut, 404, menu, aide Applications,
configuration des agents, source décochée, machine exclue, page de la
machine, effacement sans confirmation refusé, module décoché),
anglais, `quantileSeaux` contre Prometheus, mesures
(`MIRADOR_MESURE=1`). Script : essayé dans un conteneur de test (droits
posés, lien piège vers `/etc/shadow` refusé, fichier recréé lisible,
`/var/lib/docker` refusé, tout retiré ensuite).

### 219.12 Lot 2 fait (14/12) : direct et défilé

**Ce que voit l'utilisateur** : page Trafic web, période **« ● En
direct »** (avant 15 min). Bandeau comme Bande passante (pause, « s'arrête
dans », « Continuer en direct ») ; 4 chiffres sur les 10 dernières
secondes (requêtes/s et pointe sur 60 s, part des 5xx et des 4xx, p95 et
médiane, débit envoyé) ; barres empilées par famille de codes, une par
seconde sur 60 s ; tableau des sites (10 s) ; classements des 10
dernières secondes : chemins, clients (drapeau du pays si la GeoIP est
active, ⚠ pour une adresse qui ne reçoit que des 4xx : balayage
probable), logiciels, méthodes et codes ; **défilé** des requêtes (200
lignes, la plus récente en haut, case « Erreurs seulement »). Filtres
Machine, Serveur, Site gardés (les classements restent ceux de toute la
machine : l'agent ne les range pas par site, la page le dit).

**Comment** (aucun port ouvert chez l'agent, même chemin que le direct
des machines, § 97) :
- la page ouvre **un seul flux** (`GET /web-traffic/live`, SSE) ; le
  serveur choisit lui-même les machines (journal d'accès suivi, agent à
  jour, non exclue ; 20 au plus) et prend **une** place parmi les 50
  pages en direct (`AbonnerWeb`) ;
- l'agent reçoit le mode `web` (en-tête `X-Mirador-Direct-Mode`, avec
  `reseau` ou `complet` si une autre page regarde aussi) et ajoute à son
  relevé de la seconde un bloc `web` : sites (20 ; au-delà additionnés
  dans « autres », totaux justes), 5 classements de 10, et **50 lignes**
  au plus (tirées au hasard au-delà : la page dit « échantillon ») ;
- **hors direct, l'agent ne capte rien** : un seul test d'un booléen par
  requête. La capture démarre à la demande et s'arrête (mémoire rendue)
  dès que la page ferme ;
- le serveur garde **60 s** de relevés web par machine en mémoire
  (jamais dans la base), le détail (lignes, classements) seulement sur
  les **10 dernières secondes** ; chaque seconde il additionne les
  machines et pousse un message (quantiles calculés sur les seaux, comme
  l'historique).

**Mise en forme faite par l'agent, avant l'envoi** :
- chemin sans paramètres (`?…`, `#…`), morceaux qui changent à chaque
  requête remplacés par « … » (nombres, UUID, jetons de 16 caractères avec
  un chiffre) pour que les classements regroupent, puis masqué comme les
  logs (mots de passe, jetons), 200 caractères ;
- adresse selon le réglage (§ 219.10) : entière, masquée
  (`192.0.2.x`, IPv6 en /48) ou non gardée ;
- logiciel : **famille seulement** (« Firefox », « Chrome mobile »,
  « robot Googlebot », « curl ») ; le User-Agent complet n'est jamais
  envoyé.

**Réglage « Chemins, adresses et défilé »** (carte de la page,
administrateur, toutes périodes) : case décochée → l'agent n'envoie ni
chemins, ni adresses, ni lignes (le serveur les retire aussi d'un agent
fautif) ; liste « Adresses des clients ». Envoyés aux agents par la
configuration (`trafic_web_sans_detail`, `trafic_web_adresses`), audit
`reglages_trafic_web`. « Masquer aussi l'historique » : avec le lot 3
(il n'y a pas encore d'adresse gardée).

**Choix et coût** :
| Choix | Pourquoi | Coût mesuré (14/12) |
|---|---|---|
| Bloc `web` dans le relevé du direct existant | pas de nouvelle connexion, l'agent n'ouvre aucun port | relevé pire cas 24,5 Ko (limite 48 Kio) ; typique < 2 Ko |
| Capture seulement pendant le direct | coût zéro le reste du temps | 1 test atomique par requête hors direct ; **3,1 µs et 256 o par requête** en direct (0,3 % d'un cœur à 1 000 req/s) |
| 50 lignes tirées au hasard par seconde | défilé lisible, taille bornée | mémoire agent < 100 Kio pendant le direct |
| Hub : 60 s, détail sur 10 s | la page n'en montre pas plus | pire cas 20 machines pleines : **12 Mo** (73 Mo avec 120 s complètes, première version) |
| Cumul serveur chaque seconde | un seul message pour la page | pire cas 20 machines pleines : **2,6 ms et 2,2 Mo alloués par seconde** |

**Menaces** :
- Lignes venues d'Internet (chemin, Host, User-Agent) : nettoyées deux
  fois (agent puis `Valider` du serveur : une ligne, sans caractère de
  contrôle, bornée) ; envoyées en JSON, posées par la page avec
  `textContent` (jamais du HTML) ; test avec `/<script>`.
- Vie privée : rien n'est écrit dans la base ; réglage pour tout couper
  ou masquer les adresses, appliqué **avant l'envoi** ; mots de passe et
  jetons dans un chemin masqués comme les logs ; User-Agent réduit à une
  famille.
- Charge : 20 machines par flux, une place parmi les 50 pages en
  direct, arrêt 30 s après que la page est cachée, coupure à 15 min,
  session revérifiée toutes les 10 s ; relevé refusé au-delà de 48 Kio
  et hors bornes ; un bloc `web` reçu sans page Trafic web ouverte est
  jeté.
- Les machines du flux sont choisies par le serveur (droit de lecture,
  comptes limités à un site exclus comme la page), jamais par la page.

**Tests** : protocole (`TestValiderDirectWeb`, `TestLireModeDirect`),
agent (capture, sans détail, sans adresses, réservoir et « autres »,
chemins, adresses, familles de logiciels, pire cas de taille), hub
(`TestHubWeb` : modes, 60 s, détail sur 10 s, oubli), réception
(`TestDirectModeWeb` : heure des lignes, bloc jeté sans page, refus),
console (`TestSecondeTW`, `TestQuantilesTW`, `TestSelectionDirectTW`,
`TestTraficWebDirect` : page, flux, filtre, réglage, anglais), mesures
(`BenchmarkCaptureDirect`, `BenchmarkSecondeTW`, `TestMesureHubWebTW`).

### 219.13 Lot 3 fait (14/12) : classements horaires et alertes

**Ce que voit l'utilisateur** : page Trafic web, carte **« Classements »**
sous le tableau des sites (périodes 15 min à 7 j, pas en direct) :
chemins, clients (drapeau si la GeoIP est active, ⚠ pour une adresse qui
n'a reçu que des 4xx), pays, logiciels, codes ; 10 lignes chacun. 15 min
et 1 h : la **dernière heure complète** (le titre le dit) ; 24 h : les
24 dernières heures complètes ; 7 j : **7 derniers jours, aujourd'hui
compris**. Filtres Machine, Serveur, Site appliqués (rangés par site,
cette fois). Phrase sous la carte : sur plusieurs heures, les nombres
sont des **minimums** (une heure où une entrée n'était pas dans les 20
premières ne compte pas). Carte absente si « Chemins, adresses et
défilé » est décoché. 5 alertes nouvelles (groupe « web », Alertes ›
Règles, modifiables).

**Comment** :
- l'agent tient, pour l'heure en cours et par site, 4 listes
  « Space-Saving » (algorithme à mémoire fixe : 100 chemins, 100
  clients, 50 logiciels, 30 codes ; une entrée fréquente ne peut pas
  être perdue, les comptes sont au plus surestimés de la plus petite
  entrée remplacée) ; rangées en tas (la plus petite en tête) ;
- l'heure finie part au serveur **après un battement réussi** (comme les
  coupures, § 195), en envois de 10 sites (`POST /api/agent/v1/web/heures`,
  JSON, 128 Kio au plus) : 20 chemins, **50 clients** (le serveur en
  garde 20 ; les 50 servent au calcul des pays), 20 logiciels, 20 codes ;
  6 envois au plus par battement ;
- file d'attente bornée à **24 envois** (24 h pour 10 sites, 5 h pour
  50) : serveur injoignable plus longtemps → les plus vieux sont
  perdus ; 404 (serveur ancien) → plus d'envoi jusqu'au redémarrage ;
  400 / 413 → cet envoi est oublié ;
- le serveur vérifie (bornes, textes nettoyés, clients = adresses ou
  blocs), ramène l'heure à son horloge si celle de l'agent est décalée,
  refuse une heure pas finie ou de plus de 26 h ; module décoché,
  machine exclue ou détail coupé → **rien n'est gardé** (204, l'agent
  oublie) ; puis calcule les **pays** (GeoIP active, adresses privées
  écartées) et range dans SQLite (migration 0059), **30 jours** ;
- rangement : une ligne par site et par heure (requêtes comptées) ; les
  classements s'y rattachent par son identifiant (table sans rowid) ;
  plus un **cumul par jour** (minuit du fuseau de l'interface) tenu à
  jour à chaque heure reçue : la période 7 j le lit (7 lignes par entrée
  au lieu de 168). Une heure renvoyée (réponse perdue) remplace
  l'ancienne, cumul compris ;
- adresses (§ 219.10) : « masquées » → l'agent envoie `192.0.2.x` /
  `/48` ; « non gardées » → l'agent envoie les blocs masqués **pour les
  pays seulement** (`pays_seulement`), le serveur ne les garde pas (et
  ne garde aucune adresse si son réglage dit « non gardées », même d'un
  agent pas encore à jour de sa configuration) ;
- **« Masquer aussi l'historique »** (carte « Chemins, adresses et
  défilé », administrateur, case de confirmation, audit
  `masquer_historique_trafic_web`) : montré si les adresses sont
  masquées ou non gardées ; met les adresses déjà gardées au réglage
  (masquées, deux adresses du même bloc additionnées ; ou effacées),
  heures et cumuls ;
- « Effacer les données du trafic web » efface aussi les classements ;
  machine supprimée → ses classements partent avec elle.

**Alertes** (règles ordinaires, posées une fois, modifiables ; séries
envoyées seulement si le module est coché, donc rien quand il est
décoché, § 219.8) :
| Règle | Gravité | Condition |
|---|---|---|
| `TraficWebErreurs` | avertissement | plus de 5 % de 5xx sur 5 min, au moins 1 req/s (mode TCP exclu), pendant 5 min |
| `TraficWebLent` | avertissement | p95 > 800 ms sur 10 min, au moins 10 req/min, pendant 10 min (si le journal donne la durée) |
| `TraficWebSilence` | avertissement | aucune requête en 15 min alors qu'il y en avait plus de 15 sur le même quart d'heure la veille ; seulement si l'agent envoie encore l'état de ses sources (agent arrêté : `AgentMuet`) ; « autres » et « sans nom » exclus |
| `TraficWebScan` | info | une adresse a reçu plus de 200 réponses 4xx en 5 min (mesuré par l'agent : `mirador_web_4xx_adresse_max`, adresse selon le réglage, « - » si non gardée) |
| `JournalAccesIllisible` | info | plus de 10 % de lignes non reconnues pendant 30 min |

**Choix et coût** :
| Choix | Pourquoi | Coût mesuré (14/12) |
|---|---|---|
| Space-Saving en tas | mémoire fixe quel que soit le trafic ; pas de parcours des 100 entrées (première version : 3,0 µs par requête au pire cas) | **0,44 µs par requête** (trafic ordinaire), **0,61 µs** au pire cas (chemins et adresses tous différents) |
| Cache des familles de logiciels (512) | reconnaître un User-Agent coûtait 0,5 µs ; les mêmes reviennent | ≈ 100 Ko au plus |
| File de 24 envois | 120 envois prenaient 8,9 Mio au pire cas | agent, pire cas (50 sites, listes pleines, file pleine) : **2,5 Mio** |
| Envoi après le battement | pas de nouvelle connexion ni de minuterie | un envoi de 10 sites : ≈ 22 Ko (pire cas calculé 84 Ko, limite 128 Kio) |
| SQLite, pas la base des métriques | des milliers de chemins et d'adresses feraient des milliers de séries | **2,6 Ko par site et par heure** (9,7 Ko dans une première version avec le nom du site dans chaque ligne) → ≈ 1,9 Mo par site sur 30 jours |
| Cumul par jour | 7 j lus en 0,62 s heure par heure (10 machines × 5 sites) | 7 j : **27 ms** ; 24 h (par heures) : 63 ms ; un envoi rangé : 5,3 ms |
| Pays calculés à la réception | la base GeoIP est sur le serveur ; l'agent n'en a pas | 50 recherches par site et par heure |

**Menaces** :
- Contenu venu d'Internet (chemins, User-Agent) : nettoyé par l'agent puis
  par `Valider` (une ligne, sans caractère de contrôle, borné) ; clients
  acceptés seulement s'ils sont des adresses ou des blocs ; affiché par
  le gabarit (échappé), jamais en HTML ; rien de ce contenu dans le
  journal du serveur.
- Vie privée : rien n'est envoyé si le détail est coupé ; adresses
  masquées ou non gardées **avant l'envoi** ; le serveur applique aussi
  son réglage ; 30 jours puis effacé ; « Masquer aussi l'historique » et
  « Effacer » pour le passé ; User-Agent réduit à une famille.
- Agent menteur : bornes à la réception (10 sites, 20/50/20/20 entrées,
  128 Kio, heure finie de moins de 26 h) ; un agent ne peut écrire que
  pour sa machine (token) ; une heure renvoyée remplace, elle ne
  s'ajoute pas.
- Charge : 6 envois par battement au plus, après un battement réussi ;
  débit limité par l'accueil commun des agents.

**Tests** : protocole (`TestTraficWebHeureValider`, `TestAdresseClient`,
`TestMasquerClient`), agent (`TestListeSpaceSaving`,
`TestClassementsHeure`, `TestClassementsAdresses`,
`TestClassementsDecoupeEtFile`, `TestScan4xx`), envoi
(`TestEnvoyerHeuresWeb` : 503, 204, 6 par battement, 400, 404), base
(`TestEnregistrerLireHeures`, `TestPaysSeulement`,
`TestMasquerEffacerHeures`, `TestCumulJour`, `TestHeuresMachineSupprimee`),
réception (`TestRecevoirHeuresWeb`), page (`TestTraficWebClassements`),
règles (`TestReglesTraficWeb` : chaque règle ne voit que le site en
défaut), mesures (`BenchmarkClassements*`, `BenchmarkLireHeures7j`,
`BenchmarkLireJours7j`, `BenchmarkEnregistrerHeure`).

### 219.14 Lot 4 fait (14/12) : formats personnalisés, repli sur les métriques, aide « à compléter »

**Ce que voit l'utilisateur** (carte **« Sources trouvées »**) :
- sous une source illisible, au format refusé, ou dont le journal n'a
  ni durée ni nom du site : ce qui manque, et **les lignes à copier**
  dans la configuration du serveur (nginx, Apache, Traefik, Caddy,
  HAProxy ; formats reconnus d'office, rien à saisir ensuite) ; pour
  Traefik, Caddy et nginx, la page de métriques possible ;
- **« Format personnalisé »** sous chaque source nginx / Apache / HAProxy
  (administrateurs) : coller la ligne `log_format` ou `LogFormat` ;
  vérifiée tout de suite (message d'erreur clair), envoyée à l'agent,
  essayée avant les formats reconnus d'office ; vide = retirée ;
- **« Pages de métriques »** par machine (administrateurs) : serveur
  (Traefik, Caddy, nginx `stub_status`) et adresse ; l'état de chaque
  page (lue, pas lue car le journal est lu, injoignable, sans les
  métriques attendues, trop grande) ;
- aide : `docs/aide.md#trafic-web` (et `en/help.md`), lien « En savoir
  plus » sur la carte.

**Comment** :
- **format personnalisé** : compilé une fois en une liste « texte fixe /
  champ » (`$variable` de nginx, `%directive` d'Apache, `%{…}i`,
  `%{ms}T`, `%t` entre crochets, `\"` des fichiers de configuration).
  Lecture : un champ va jusqu'au texte fixe suivant ; la ligne doit être
  lue **en entier**, sinon elle passe aux formats reconnus d'office.
  Code de réponse obligatoire ; deux champs collés sans séparateur,
  plus de 40 champs ou plus de 1 000 caractères : refusé. Durée :
  `$request_time` avant `$upstream_response_time` (première valeur si
  plusieurs amonts). Format refusé par l'agent (vérifié aussi au
  serveur, donc seulement si les règles changent) → état « format » de
  la source ;
- **repli** : l'agent lit la page toutes les 30 s, **seulement si aucune
  source du même serveur n'a de ligne reconnue** (nginx et Nginx Proxy
  Manager comptent ensemble). Séries envoyées : les mêmes que depuis
  les journaux, avec l'étiquette `origine="metriques"` :
  - Traefik : par routeur (`traefik_router_*`, avec
    `addRoutersLabels`), sinon par service, sinon tout dans « - » (point
    d'entrée) ; requêtes par code, seaux de durée, octets ;
  - Caddy : par hôte (`per_host`) sinon par serveur (`srv0`) ; Caddy
    compte une requête dans **chaque** handler traversé : par site, le
    handler qui en a le plus est gardé (approximation, dite dans l'aide) ;
  - nginx `stub_status` : total des requêtes, classe « autre », site « - » ;
  - seaux du serveur web ramenés aux nôtres par interpolation linéaire
    (comme `histogram_quantile`) : une somme de compteurs à coefficients
    fixes, donc jamais décroissante ; au-delà de la plus grande borne du
    serveur web (5 s chez Traefik), comptée dans +Inf seulement ;
  - 50 sites au plus par page (le reste dans « autres »), état publié
    par `mirador_web_repli_info{serveur, adresse, etat}` ;
  - pas de classements horaires ni de défilé depuis une page de
    métriques (ni chemins ni adresses) ;
- **configuration** : deux clés de plus, `trafic_web_formats` (20 sources
  au plus) et `trafic_web_repli` (5 pages au plus), posées par le
  serveur avec les autres clés du module, sous la même capacité « web » :
  les lots 1 à 4 partent ensemble (aucun agent publié n'annonce encore
  « web » ; `protocole.Capacites` est à 98 caractères sur 100, pas de
  place pour une capacité de plus).

**Choix et coût** :
| Choix | Pourquoi | Coût mesuré (14/12) |
|---|---|---|
| Modèle compilé (texte fixe / champ), sans expression régulière | une expression régulière par ligne coûterait 2 à 5 µs, et une expression saisie peut être lente à dessein | **0,3 µs par ligne** (ligne nginx de 190 caractères, 1 allocation) ; la reconnaissance d'office coûte 0,5 µs |
| Modèle aussi vérifié au serveur | l'erreur est vue à la saisie, pas dans le journal de l'agent | une compilation par enregistrement |
| Lecteur du format Prometheus écrit à la main | pas de dépendance ; ne garde que les séries `traefik_*` / `caddy_http_*` utiles ; une seule table d'étiquettes réutilisée | page Traefik de 100 routeurs (320 Ko) : **1,3 ms toutes les 30 s** ; 440 Ko alloués puis rendus ; gardé entre deux lectures : ≈ 10 Ko (51 sites) |
| Page lue dans sa propre boucle | une page lente (3 s au plus) ne retarde ni le relevé ni la lecture des journaux | une goroutine si au moins une page est déclarée, aucune sinon |
| Lecture seulement sans journal lu | pas de double compte ; rien à lire dans le cas courant | zéro requête quand les journaux sont lus |

**Menaces** :
- **Adresse venue du serveur** (l'agent fait une requête vers elle) :
  validée deux fois (serveur et agent) : `http` seulement, **adresse IP
  littérale** de la boucle locale ou du LAN (jamais un nom, rien à
  résoudre ni à détourner), sans identifiant, `?` ni `#` ; contrôlée
  encore **au moment de la connexion** (`Dialer.Control`) ; pas de
  proxy, **pas de redirection**, 3 s, **4 Mio** au plus. Un serveur
  compromis peut seulement faire lire à l'agent une page http d'une
  adresse privée : la réponse n'est jamais renvoyée telle quelle, seuls
  des nombres de séries précises en sont tirés (rien si la page ne les a
  pas) ; l'état publié est un mot parmi six.
- **Format venu du serveur** : sert seulement à découper une ligne
  (aucune expression régulière, aucune commande, aucun fichier ouvert
  d'après lui) ; borné à 1 000 caractères et 40 champs ; une lecture
  linéaire de la ligne (pas de retour en arrière).
- **Page hostile** (serveur web compromis sur la machine) : lignes de
  64 Kio au plus, 20 étiquettes par ligne, 64 seaux par site, nombre de
  sites borné pendant la lecture, valeurs négatives ou NaN ignorées ;
  noms de site nettoyés comme ceux des journaux.
- Droits : rien de plus que les lots 1 à 3 ; l'agent n'ouvre toujours
  aucun port.

**Tests** : modèles (`TestModeleNginx`, `TestModeleApache`,
`TestModeleRefus`, `TestAnalyseurModele`), repli (`TestRepliTraefik`,
`TestRepliCaddy`, `TestRepliStubStatus`, `TestRepliRefus` : redirection,
page géante, adresse publique ; `TestRepliLecteur` : page ignorée dès
qu'un journal est lu ; `TestLigneProm`, `TestLecteurFormatRefuse`),
configuration (`TestAppliquerTraficWeb` : 9 valeurs refusées), page
(`TestTraficWebFormatsEtRepli`), mesures (`BenchmarkModele`,
`BenchmarkRepliTraefik`).

**À essayer chez l'utilisateur** (sorties à coller dans une nouvelle
session) : `curl -s http://127.0.0.1:8080/metrics | grep -c '^traefik_router_requests_total'`
(Traefik, routeurs activés) ; `curl -s http://127.0.0.1:2019/metrics | grep -c '^caddy_http'` ;
`curl -s http://127.0.0.1/nginx_status`.

### 219.15 Pages rangées (demande du 14/12 : « c'est le bazar »)

**Avant** : une seule page mêlait la surveillance (chiffres, courbes,
sites, classements), les sources (un tableau par machine, colonnes
décalées, « Format personnalisé » sous chaque source, « Pages de
métriques » sous chaque machine, aide glissée entre deux lignes), les
réglages et l'effacement. Bug : une ligne `log_format` longue élargissait
le tableau et poussait la colonne « Suivi » hors de l'écran.

**Choix de l'utilisateur** (maquettes du 14/12) : solution 1, deux pages
reliées par une barre d'onglets (comme Alertes ou Règles), réglages dans
Réglages, onglet sur la page d'une machine.

| Page | Contenu |
|---|---|
| `/web-traffic` (Trafic) | période, filtres, chiffres, courbes, sites, classements, direct ; **bandeau d'une ligne** si une source est à corriger ou un agent à mettre à jour (« Voir les sources › ») ; une seule légende des codes |
| `/web-traffic/sources` (Sources) | **un seul tableau** (machine, source, serveur, format, état, lignes, action, suivi), sources à corriger en haut ; cartes **« À corriger »** (ce qui manque, lignes à copier dans un cadre qui défile, format personnalisé) ; machines (exclure) ; pages de métriques (une carte, choix de la machine) ; filtre `?machine=` |
| `/settings/web-traffic` (Réglages › Trafic web) | chemins et adresses, masquer l'historique, ce qui est gardé, effacement, état du module |
| Machine, onglet **Trafic web** | dernière heure de la machine : 4 chiffres, ses sites, ses sources avec lien « Corriger › » vers la carte ; montré si la machine a des sources et n'est pas exclue ; « Ne rien lire sur cette machine » reste dans l'onglet Réglages |

- « À corriger » = état `illisible`, `droits` ou `format` (la source ne
  donne rien) ; « Compléter » = lue mais sans durée ou nom du site.
- Ancre d'une carte : identifiant de la machine et empreinte FNV du nom
  de la source (stable : le lien de la page machine tombe sur la carte).
- Retour des formulaires : seulement vers `/web-traffic…` ou
  `/settings/web-traffic` (sinon la page Sources).
- Corrigé au passage : « Masquer aussi l'historique » renvoyait vers une
  adresse cassée une fois l'ancre `#sources` retirée.

**Choix et coût** (mesuré le 14/12, `TestCoutTraficWeb`, 10 machines,
760 séries, 7 jours) :
| Page | 1re ouverture | 2e (cache 20 s) |
|---|---|---|
| Trafic 1 h / 7 j | 13 ms / 816 ms (inchangé) | 2 à 3 ms |
| Sources | 2 à 3 ms, 1,8 Mo passagers | 1 à 2 ms |
| Réglages › Trafic web | 1 ms, 0,4 Mo | 1 ms |
| Page d'une machine | 11 à 12 ms (avant : 9 ms), 6,2 Mo passagers (avant : 4,5) | 3 à 4 ms (avant : 3) |

- Aucune requête nouvelle : les mêmes lectures, rangées autrement.
  Ouvrir « Sources » ne relit plus les courbes ; ouvrir « Trafic » ne
  construit plus les formulaires des sources.
- Onglet machine : 5 lectures PromQL de plus (la page Trafic filtrée sur
  la machine, sans les classements), seulement si le module est coché et
  la machine a des sources ; mêmes caches de 20 s. Écarté : charger
  l'onglet à la demande (un aller-retour de plus pour 2 à 3 ms).
- Agent : rien ne change.

**Menaces** : rien de nouveau. Pages en lecture pour les connectés ;
formulaires (administrateur, CSRF) inchangés ; filtre `machine` borné et
gardé seulement s'il nomme une machine connue ; textes affichés par les
gabarits (échappés).

**Tests** : `TestTraficWeb` (bandeau, rien des sources ni des réglages
sur la page Trafic, page Sources, ordre « à corriger d'abord », Réglages,
404 de Sources module décoché), `TestTraficWebPagesRangees` (onglet
machine, ancre « Corriger › » retrouvée sur la page Sources filtrée,
filtre inconnu ignoré, lecture seule sans formulaire, retour étranger
refusé), `TestTraficWebFormatsEtRepli` (aide hors du tableau),
`TestTraficWebClassements`, `TestTraficWebDirect`, `TestTraficWebEnAnglais`
(trois pages).

### 219.16 Page « Requêtes HTTP » en direct (demande du 14/12 : « une page où l'on voit toutes les requêtes en temps réel avec filtre si besoin »)

**Choix de l'utilisateur** (maquette du 14/12) : un onglet de plus entre
Trafic et Sources ; le reste « au mieux » ; export CSV demandé.

| Élément | Choix |
|---|---|
| Page | `/web-traffic/requests`, onglet **« Requêtes HTTP »** (« Requêtes » seul est déjà traduit « Queries » pour les tableaux) |
| Filtres (dans l'adresse) | machine, site (exact), `codes` (2xx…5xx, `err` = 4xx et 5xx, ou code exact), méthode, chemin (contient, sans tenir compte des majuscules), client (exact, ou début s'il finit par `.`, `:` ou `*`), logiciel (navigateurs, robots, outils, ou une famille exacte), plus lent que (ms). Paramètre `codes` et non `code` : ce nom est réservé aux champs 2FA (`TestChampsCode2FAReconnus`) |
| Clic sur une valeur | lien vers la même page avec ce filtre en plus ; ✕ sur chaque puce |
| Navigateur | 1 000 lignes gardées ; **Pause** (l'écran se fige, le flux continue, 1 000 en attente au plus) ; **Vider l'écran** ; **Exporter (CSV)** des lignes gardées (côté navigateur, rien de nouveau sur le serveur) |
| Page Trafic | le **défilé** (200 lignes, « erreurs seulement ») est **retiré** : une ligne renvoie vers l'onglet ; le flux de la page n'envoie plus de lignes |
| Réglage | « Chemins, adresses et défilé » devient **« Chemins, adresses et requêtes »** ; coupé : la page le dit, pas de flux |

**Fonctionnement** (protocole compatible dans les deux sens) :
- Le hub (`AbonnerRequetes`) ajoute `requetes` au mode du direct
  (`web,requetes`) et l'en-tête **`X-Mirador-Direct-Filtre`** (forme
  d'une adresse, clés triées) : le filtre des pages Requêtes qui
  regardent la machine s'il est le même pour toutes, sinon aucun.
- L'agent applique le filtre **avant** de choisir les lignes : toutes
  celles qui passent partent, **200 par seconde au plus** (réservoir
  au-delà) au lieu de 50 au hasard parmi toutes. Les compteurs (sites,
  classements) comptent toujours tout. Le relevé dit `requetes`,
  `filtre` et `retenues` (requêtes qui passent) : le serveur affiche
  un compte exact. Le filtre change au début de la seconde suivante.
- Le filtre ne porte que sur ce que la ligne montre (adresse déjà
  masquée selon le réglage, chemin déjà nettoyé).
- Le serveur **refiltre toujours** : ancien agent (50 lignes au
  hasard : compte estimé, « ≈ »), deux pages aux filtres différents.
- Un ancien agent ignore `requetes` et l'en-tête ; un ancien serveur
  n'envoie ni l'un ni l'autre. Pas de capacité nouvelle (la chaîne des
  capacités est pleine).
- Flux `GET /web-traffic/requests/live` : un message par seconde, 400
  lignes au plus (au-delà, une sur n, dans l'ordre) ; à l'ouverture,
  les lignes des 10 dernières secondes gardées par le hub. Mêmes
  garde-fous que le direct (§ 97) : session revérifiée, 15 min, arrêt
  30 s après la fermeture, une place parmi les 50.

**Coût** (mesuré le 14/12) :
| Mesure | Valeur |
|---|---|
| Agent, par requête lue avec un filtre (`BenchmarkCaptureDirectFiltre`) | 1,2 µs, 133 o (sans filtre : 2,1 µs) ; seulement page ouverte |
| Relevé de l'agent, pire cas (200 lignes, chemins de 200 caractères, IPv6) | 84 Ko par seconde (limite 128 Kio, avant 48 Kio) ; trop gros : moitié moins de lignes, puis sans détail |
| Serveur, une seconde de flux, pire cas 20 machines × 200 lignes (`BenchmarkSecondeRQ`) | 1,8 ms de CPU, 6 Mo passagers |
| Message envoyé au navigateur, pire cas (400 lignes) | 130 Ko/s ; cas courant quelques Ko/s |
| Hub, pire cas (20 machines, 60 relevés, 10 derniers à 200 lignes) | 24 Mo (page Trafic seule : 12 Mo) ; rendu 10 min après la fermeture |
| Navigateur | 1 000 lignes au plus dans la page |

Écartés : filtrer seulement côté serveur (les 50 lignes tirées au hasard
rateraient presque toutes les requêtes recherchées sur un site chargé) ;
garder les lignes plus de 10 s côté serveur (mémoire) ; filtrer dans le
navigateur sans recharger (deux codes de filtre à tenir d'accord ; le
rechargement rend aussitôt les 10 dernières secondes filtrées).

**Menaces** :
- Lecture seulement (comptes de lecture, pas les comptes limités à un
  site, comme la page Trafic) ; machines choisies par le serveur, jamais
  par la page.
- Le filtre ne permet pas de retrouver une adresse cachée : il porte sur
  l'adresse déjà masquée (ou absente) par l'agent.
- Filtre borné partout : valeurs nettoyées (une ligne, sans caractère de
  contrôle, 64 ou 200 caractères), en-tête de 600 octets au plus (sinon
  ignoré), valeurs impossibles ignorées (filtre plus large, jamais
  d'erreur). Côté agent : comparaisons de textes seulement, aucune
  expression régulière, rien d'exécuté.
- Relevé reçu : 200 lignes seulement si le relevé le dit (`requetes`),
  sinon 50 ; 128 Kio lus au plus tant qu'une page Trafic web regarde,
  48 Kio sinon.
- Textes des journaux : JSON puis `textContent` (jamais du HTML) ;
  export CSV : une valeur qui commence par `=`, `+`, `-`, `@` est
  préfixée d'une apostrophe (pas de formule dans un tableur).

**Tests** : `TestLireFiltreDirect`, `TestFiltreDirectAccepte`,
`TestValiderDirectRequetes` (protocole), `TestCaptureDirectFiltre`,
`TestTailleReleveRequetes` (agent), `TestBoucleDirectRequetes` (mode et
filtre reçus, 200 lignes envoyées, plus de filtre à la fin),
`TestHubRequetes`, `TestDirectModeRequetes` (en-têtes, deux filtres
différents, relevé de 200 lignes accepté), `TestLecteurRQ` (comptes
exacts ou estimés, 400 lignes par message), `TestTraficWebRequetes`
(page, puces, échappement, flux filtré, réglage coupé, adresses non
gardées, anglais), `TestTraficWebDirect` (plus de défilé). Captures
navigateur (bureau et téléphone) : pas de débordement, pas d'erreur,
pause et export essayés.

### 219.17 Huit améliorations du trafic web (demande du 14/12 : « Fais tout »)

Proposées après la page « Requêtes HTTP » (§ 219.16) ; l'utilisateur a
répondu « Fais tout » (sans maquette ; nftables et iptables pour le
point 6).

| # | Quoi | Où |
|---|------|----|
| 1 | Boutons en haut d'une alerte web (TraficWebErreurs, Lent, Silence, Scan, JournalAccesIllisible) vers la page Requêtes HTTP déjà filtrée (machine, site, codes, lenteur, adresse) ou la page Trafic / Sources | page d'une alerte |
| 2 | Barre des filtres repliée sur téléphone (bouton « Filtres (n) ») ; toujours ouverte sur ordinateur | Requêtes HTTP |
| 3 | Filtre **Pays** (deux lettres) ; clic sur un drapeau du tableau | Requêtes HTTP (GeoIP active) |
| 4 | Changer un filtre **ne recharge pas la page** : barre remplacée, lignes à l'écran qui passent le nouveau filtre gardées, flux rouvert | Requêtes HTTP |
| 5 | Colonne **p95** par site en direct (orange au-delà de 0,8 s) | Trafic, direct |
| 6 | Carte **Bloquer** (filtre client = une adresse entière) : commandes nftables et iptables à copier ; bouton « Ajouter à la liste de blocage (7 jours) » | Requêtes HTTP, Flux bloqués |
| 7 | **Garder les erreurs 5xx 24 h** (réglage coupé par défaut) ; vue « Erreurs 5xx (24 h) » | Réglages › Trafic web, Requêtes HTTP |
| 8 | **Créer une alerte** d'après le filtre : formulaire complet pré-rempli, rien d'enregistré avant « Enregistrer » | Requêtes HTTP → Règles |

**Choix et coûts**

- *Pays* : filtré par le serveur seul (l'agent n'a pas la base GeoIP) ;
  pays en cache par flux (2 000 adresses, comme la page Trafic). Avec un
  pays, le compte « req/s » est exact si toutes les lignes de la seconde
  sont là, estimé (« ≈ ») sinon. Coût : une recherche GeoIP par adresse
  nouvelle.
- *Sans recharger* : `fetch` de la même page, remplacement de la barre,
  des puces et des onglets ; le filtre du navigateur reprend celui du
  serveur (`FiltreDirect.Accepte`, plus machine et pays) ; sur échec ou
  session finie, chargement normal. Aucune nouvelle route côté serveur.
  Le début du nouveau flux (10 dernières secondes) est fusionné sans
  doublon.
- *p95 par site* : les 9 seaux de durée déjà reçus, gardés par site dans
  le message de la seconde (`sx`, 9 entiers par site, 50 sites au plus :
  moins de 2 Ko par seconde) ; calcul dans le navigateur.
- *Bloquer* : mirador ne touche à aucun pare-feu (§ 136). nftables : une
  table à part `inet mirador_manuel` (ensembles v4/v6 avec durée,
  chaînes `input` et `forward` en priorité -10 : passe avant Docker),
  préparée une fois, puis `add element … timeout 7d`. iptables : `INPUT`
  et `DOCKER-USER` (ip6tables en IPv6), sans durée. Les deux sont perdus
  au redémarrage (dit sur la carte) ; « Débloquer » donne la commande
  inverse. Adresse relue par `netip` avant d'être écrite : aucun
  caractère de shell possible.
- *Liste de blocage* : `Ajouts` dans le réglage existant (500 au plus,
  7 jours chacun, compte qui l'a ajouté), ajoutés à la liste publiée
  sauf adresse « jamais bloquée » ; liste et « Retirer » dans la carte
  Liste de blocage (Flux bloqués › Mon réseau). Refusé : adresse locale,
  protégée, ou celle de l'administrateur qui clique. Coût : rien de
  plus que la liste (recalculée toutes les 10 min, oubliée à l'ajout).
- *Erreurs 5xx 24 h* : l'en-tête des capacités est plein (100
  caractères), pas de nouvelle capacité. L'agent **demande** au serveur
  (envoi vide, toutes les 10 min) s'il doit garder les 5xx ; la réponse
  (`X-Mirador-Web-Erreurs: 1|0`) décide. Coupé : l'agent ne garde rien
  en mémoire. Coché : après chaque battement (1 min), les 5xx vues
  depuis l'envoi d'avant partent (`POST /api/agent/v1/web/erreurs`),
  200 au plus (les premières de la série), le reste compté « non
  gardé ». Mêmes protections que le direct (chemin sans paramètres,
  identifiants remplacés, masquage des logs, adresse selon le réglage).
  Serveur : table SQLite `trafic_web_erreur` (migration 0060), 5 000
  lignes par machine sur 24 h au plus, au-delà comptées par heure ;
  lignes de plus de 24 h effacées à chaque envoi et par la purge.
  Un serveur ancien répond 404 : l'agent n'envoie plus rien jusqu'à son
  redémarrage.
- *Créer une alerte* : seuls machine, site, codes et lenteur sont dans
  les métriques ; les autres filtres ne sont pas repris (astérisque et
  info-bulle). Lenteur : `histogram_quantile(0.95, …) > seuil` sur
  10 min ; sinon requêtes par minute (moyenne 5 min) au-dessus de 30
  (codes) ou 600 (tout). Valeurs échappées (`echapperPromQL`).
- *Boutons des alertes* : d'après le nom de la règle et ses étiquettes
  (machine, site, adresse), aucune requête de plus. Les descriptions de
  TraficWebErreurs et JournalAccesIllisible renvoient maintenant à ces
  pages ; une installation existante garde l'ancienne description (les
  règles par défaut ne sont posées qu'une fois ; anciennes traductions
  gardées) mais a les boutons.

**Mesures** (PROGRES.md) : agent 0,96 µs et 502 o par 5xx gardée, 200
lignes en attente au plus (~60 Ko) ; serveur ~195 o par ligne en base
(5 000 par machine : ~1 Mo), lecture de la vue 24 h au pire (50 000
lignes parcourues) 62 ms ; réseau : une question de ~150 o toutes les
10 min par agent quand le réglage est coupé.

**Modèle de menaces**

- 5xx gardées : chemins et adresses sur le serveur pendant 24 h →
  coupé par défaut ; décocher efface tout de suite ; suit « Adresses des
  clients » (y compris « Masquer aussi l'historique ») et « Effacer les
  données du trafic web » ; jamais si le détail est coupé, si la machine
  est exclue ou le module coupé (le serveur refuse et répond « 0 »).
- Agent fautif ou volé : corps borné (128 Kio, 200 lignes), codes 500 à
  599 seulement, textes nettoyés, heures hors des 24 h ignorées, 5 000
  lignes par machine ; aucun contenu dans le journal du serveur.
- Vue 24 h : périmètre du compte respecté (machines permises, lignes et
  comptes « non gardées »), texte échappé par les gabarits.
- Ajout à la liste de blocage : administrateur, jeton CSRF, audité
  (`blocage_ajout`, `blocage_retrait`) ; adresses protégées refusées ;
  retour seulement vers `/web-traffic/requests…`.
- Créer une alerte : rien n'est enregistré par le lien (GET) ; règle
  validée comme une règle saisie.
- Sans recharger : la page est demandée au même serveur avec la
  session ; rien n'est lu comme du HTML hors de la page elle-même
  (lignes des journaux toujours en `textContent`).

**Tests** : `TestValiderTraficWebErreurs` (protocole), `TestErreurs5xx`
(agent : rien sans demande, seulement les 5xx, borne, coupure, détail
coupé), `TestEnvoyerErreursWeb` (question toutes les 10 min, envoi,
« 0 », serveur ancien), `TestRecevoirErreursWeb` (réglage, module,
adresses « aucune », refus), `TestErreurs24h` (borne, périmètre,
24 h, masquage, effacement), `TestLecteurRQPays`, `TestRegleDepuisRQ`
(expressions valides, valeur hostile échappée), `TestLiensAlerteWeb`,
`TestRequetesHTTPAmeliorations` (carte Bloquer v4/v6, règle
pré-remplie non enregistrée, ajout/refus/retrait dans la liste, vue
24 h, réglage décoché = effacé), `TestSecondeTW` (seaux par site).
Captures navigateur (bureau, téléphone) : filtre sans rechargement
(lignes gardées, adresse mise à jour), barre repliée, carte Bloquer,
vue 24 h, règle pré-remplie, p95 par site ; pas de débordement.

## 220. Conteneurs en boucle d'une même panne : une seule alerte, sur la cause (demande du 14/12) **[Fait le 14/12, à valider]**

Incident du 14/12 (hôte « mail », mailcow) : la LAPI CrowdSec distante ne
répondait plus ; `crowdsec` plantait au démarrage (« while initializing
LAPIClient … i/o timeout ») et redémarrait en boucle (15 fois), son bouncer
aussi (10 fois). Résultat : 2 alertes « conteneur en boucle » séparées, et
rien ne montrait la vraie cause. Demande : une panne = une alerte, sur la
cause racine, avec les conteneurs impactés, la dernière ligne d'erreur, et
jamais d'alerte perdue. Choix laissés à mon avis (« fais comme il te semble
le mieux ») : format ci-dessous, impactées visibles mais non envoyées,
impactées tues aussi si la cause est en silence, regroupement activé par
défaut.

### 220.1 Avant
- Règle `DockerConteneurEnBoucle` (modèle Docker) :
  `increase(node_docker_container_restart_count[30m]) > 3` (seuil
  réglable) : une alerte par conteneur, sans lien entre elles.
- Les dépendances de la sourdine (§ 4.7) ne marchent qu'entre machines.

### 220.2 Dépendances connues
- **Compose** : l'agent envoie, par conteneur Compose,
  `node_docker_container_compose_info{name, project, service, depends_on}`
  (label `com.docker.compose.depends_on`, services triés, 20 au plus ;
  `!` si le label est illisible). Une série de plus par conteneur.
- **À la main** : *Alertes › Silences et dépendances › Dépendances des
  conteneurs*, un texte, une règle par ligne (réglage
  `dependances_conteneurs`, audité, code 2FA ou mode administration) :
  ```text
  regroupement: oui
  mail/cs-firewall-bouncer -> mail/crowdsec
  mail/crowdsec -> sonde:LAPI CrowdSec
  ```
  Conteneur : nom complet ou service Compose ; cible : `machine/conteneur`,
  `conteneur` (même machine) ou `sonde:NOM` (une sonde de la page Sondes ;
  une API qui répond 401 quand tout va bien : code attendu 401, déjà
  possible). À l'enregistrement, chaque nom doit exister (machine connue,
  conteneur vu sur elle dans les 2 derniers jours, sonde connue) ; refus
  avec le numéro de ligne, texte saisi réaffiché.

### 220.3 Regroupement (aiguillage des notifications, chaque tour de 5 s)
- Panne : conteneur dont l'alerte « en boucle » est active ; sonde dont
  `SondeEnEchec` est en attente ou active.
- Pour chaque conteneur en boucle : on suit ses dépendances en panne
  jusqu'à la **cause racine** (panne dont aucune dépendance n'est en
  panne). S'il n'est pas lui-même la cause :
  - son alerte reste dans la liste, marquée « impactée par … », **sans
    notification** (raison de sourdine) ;
  - l'alerte de la cause dit « LAPI CrowdSec injoignable → crowdsec et
    cs-firewall-bouncer en boucle » (ou « crowdsec en boucle →
    cs-firewall-bouncer en boucle aussi »), dans le message, le modèle de
    message (`.Cause`, `.CauseLigne`) et la page de l'alerte
    (« Conteneurs impactés ») ;
  - avec la dernière ligne « fatal » ou « error » (la plus récente des
    deux, dernière heure) du conteneur racine (pour une sonde : le
    conteneur qui en dépend directement), une ligne, 160 caractères,
    déjà masquée par l'agent ; coupée avec les extraits de logs
    (`sans_extraits_logs`).
- **Jamais d'alerte perdue** : le conteneur garde sa propre alerte si
  une dépendance (de lui ou des pannes suivies) est inconnue (conteneur
  disparu, service Compose introuvable, sonde supprimée), si le label est
  illisible, si les dépendances tournent en rond, si la liste des
  conteneurs n'a pas pu être lue, ou avec `regroupement: non`.
- La cause doit avoir une alerte en cours : une sonde encore « en
  attente » (sa minute de confirmation) retient les conteneurs impactés
  **3 min au plus** ; ensuite, chacun a sa propre alerte.
- Cause en silence ou en maintenance : les impactés restent tus (même
  panne) ; la cause revenue à la normale : les conteneurs encore en boucle
  redeviennent leur propre cause (alerte envoyée).
- Fenêtre de temps : celle de la règle (30 min) : deux conteneurs liés en
  boucle en même temps sont dans la même panne.

### 220.4 Choix et coût (mesurés le 14/12)
| Quoi | Mesure | Remarque |
|---|---|---|
| Agent | une série de plus par conteneur Compose ; lecture d'un label déjà reçu | rien d'autre (aucune requête en plus au proxy Docker) |
| Serveur, lecture des conteneurs | 2 lectures PromQL d'une fenêtre de 10 min, une fois par minute | quelques ms |
| Serveur, graphe (2 000 conteneurs, 100 machines) | 2,9 ms, 2,8 Mo passagers, une fois par minute | |
| Serveur, un tour (200 conteneurs en boucle, chaînes de 2, une sonde) | 0,78 ms, 171 Ko passagers, toutes les 5 s | 0,016 % d'un cœur |
| Message | 2 recherches de logs (« fatal », « error ») par cause envoyée | bornées à 3 s comme les extraits (§ 41) |

Écarté : une règle PromQL qui joindrait les dépendances (illisible, et une
sonde n'a pas la même machine) ; une inhibition par conteneur à poser à la
main (on perd la cause dans le message).

### 220.5 Menaces
- Texte des dépendances : 16 Kio, 200 lignes, noms bornés et filtrés
  (machine sans espace ni `/`, conteneur `[A-Za-z0-9._-]`, sonde sans
  caractère de contrôle) ; administrateur, CSRF, code 2FA, audit.
- Un agent compromis peut envoyer un faux `depends_on` : au pire, une
  alerte d'un de ses conteneurs est tue tant qu'un autre de **ses**
  conteneurs (ou une sonde) est en panne et porte l'alerte ; jamais une
  alerte d'une autre machine (les noms Compose sont cherchés sur la même
  machine), et l'alerte reste visible dans la liste.
- La ligne d'erreur vient des logs déjà masqués par l'agent ; nettoyée
  (une ligne, sans caractère de contrôle), échappée selon le canal.
- Aucune adresse réelle dans le code ni les tests (`lapi.example.org`).

### 220.6 Tests
`TestIncidentLAPI` (a : LAPI en panne + 2 conteneurs → une alerte sur la
sonde, texte, ligne « fatal », impactées marquées, rien plus tard),
`TestIncidentLAPIAttenteSonde` (sonde pas encore confirmée : retenue,
puis une seule alerte ; sonde jamais confirmée : 2 alertes après 3 min),
`TestCrowdsecSeul` (b : Compose et à la main), `TestConteneursSansLien`
(c), `TestDependanceIllisible` (d : label illisible, service introuvable,
conteneur inconnu, sonde supprimée, conteneurs illisibles, regroupement
coupé, boucle de dépendances), format, base et audit, page
(`TestDependancesConteneurs` : refus des noms inconnus, code 2FA, texte
gardé), agent (`TestDependancesCompose`), `BenchmarkRegrouper`. Contrôle :
les tests a et b échouent si le regroupement est coupé.

## 221. Interface plus fluide, compteurs du menu à jour (demande du 15/12) **[Fait le 15/12, à valider]**

Demande : « optimiser des choses pour rendre plus rapide / fluide
mirador » ; « le menu de gauche ne se rafraîchit pas automatiquement
quand les valeurs ont changé ».

### 221.1 Mesures avant (serveur de démo, 50 machines, Chromium)
- **Serveur** (`TestMesureInterface`, liste étendue à 21 pages) : 2 à
  8 ms par page (médiane), tableau de bord ~40 ms (courbes calculées
  dans la page, § 200), courbe seule 10 à 20 ms.
- **Navigateur** : page affichée en 30 à 65 ms (DOMContentLoaded),
  ~13 ms de script, aucun saut de mise en page (CLS = 0 sur 18 pages,
  ordinateur et téléphone, menu replié ou non).
- **Préchargement au survol** (§ 182) : marche (`navigational-prefetch`,
  page reçue en 2 ms au clic).
- Conclusion : le serveur et les scripts ne sont pas le frein. Ce qui
  manquait : des compteurs du menu figés, et un changement de page sec.

### 221.2 Cause du menu figé
Les compteurs du menu (Machines, Conteneurs, Tâches, Sondes, Alertes,
Santé de mirador) n'étaient calculés qu'à l'affichage de la page. Seuls
trois blocs se rechargent en fond (vue d'ensemble, alertes, bande
passante) et jamais le menu : une page ouverte gardait ses chiffres.

### 221.3 Ce qui est fait
- **Compteurs à jour** : `GET /fragments/menu` rend un petit JSON
  (`{"alertes":{"n":2},"sante":{"n":1,"classe":"attention","aide":"…"},…}`).
  Mêmes calculs que la page (fonction `remplirCompteurs` partagée, puis
  `lienDe`). Le script (`js/03-auto-refresh.js`) le relit :
  - toutes les 30 s si l'onglet est visible ;
  - tout de suite au retour sur l'onglet (si la dernière lecture date de
    plus de 30 s) ;
  - après un bloc rechargé en fond (10 s d'écart au moins).
  Il crée, change ou retire les pastilles du menu de gauche et de la
  barre du bas du téléphone (attribut `data-cle-bas`), et la pastille de
  l'icône de l'application installée (`push.js`). Rien pendant
  « Modifier le menu ».
- **Changement de page en fondu** (CSS seule, `@view-transition`) :
  fondu de 120 ms du contenu, menu de gauche et barre du bas immobiles.
  Chrome, Edge, Safari 18.2 et plus ; ailleurs, rien ne change. Coupé si
  le système demande moins d'animations, et à l'impression.
- **Mesure chez soi** : en-tête `Server-Timing: page;desc="calcul";dur=…`
  sur chaque page (outils du navigateur › Réseau › Minutage). Sépare le
  temps du serveur de celui du réseau ou du proxy (Pangolin).

### 221.4 Choix
| Choix | Pourquoi |
|---|---|
| JSON relu toutes les 30 s | ~0,1 ms par lecture, 410 octets ; même rythme que la page Alertes |
| Pas de flux poussé (SSE) | une connexion ouverte par onglet pour 6 chiffres : plus de mémoire serveur pour rien |
| Ne compte pas comme une activité | sinon un onglet oublié garderait la session ouverte pour toujours ; après l'inactivité réglée, réponse 401 et le script s'arrête |
| Fondu CSS plutôt qu'une navigation en script | aucun code à maintenir, rien à charger, les liens restent des liens |
| Écarté : mise à jour fine des blocs (« morphing ») | entre en conflit avec le tri et les filtres faits par le script (lignes déplacées) |
| Écarté : pré-rendu des pages | exécute les scripts de pages jamais vues (heure de dernière visite des alertes, requêtes de courbes) |
| Écarté : cache « retour arrière » du navigateur | demande de retirer `no-store` des pages : une page lue après déconnexion resterait visible ; on garde la sécurité |

### 221.5 Coût (mesuré)
| | Valeur |
|---|---|
| `/fragments/menu` | **0,10 ms** par lecture (requête HTTPS complète du banc), 14 Ko alloués, 410 octets envoyés (`TestCoutCompteursMenu`, MIRADOR_MESURE=1) |
| Par onglet visible | 2 lectures par minute ; 10 onglets ouverts : ~0,002 % d'un cœur |
| Onglet caché | 0 requête |
| Fondu | 0 octet, 0 requête ; 120 ms d'animation |
| Server-Timing | une ligne d'en-tête (~35 octets) par page |
| Mémoire serveur | rien de gardé |

### 221.6 Menaces
| Menace | Réponse |
|---|---|
| Session gardée ouverte par les relectures | `/fragments/menu` ne met pas à jour l'heure d'activité (`protegerP`) ; testé : session finie à 40 min avec relectures, 30 min d'inactivité réglées |
| Compte limité à un site ou à un groupe | seulement le compteur « alertes » de son périmètre (même filtre que la page) |
| Fuite par Server-Timing | une durée seulement, pages connectées seulement |
| Contenu injecté par le JSON | `textContent`, `className` et `title` seulement, jamais de HTML |

### 221.7 Tests
`TestCompteursMenu` (compteur changé sans recharger, mêmes valeurs que la
page, en-têtes, `data-cle-bas`, session non prolongée),
`TestCompteursMenuPageProlonge` (contrôle : une vraie page prolonge),
`TestComptePerimetre` (compte limité : alertes seulement),
`TestServerTimingPage`, `TestTransitionPages`, `TestCoutCompteursMenu`.
Essai dans Chromium : pastille créée, changée, retirée après 30 s ;
aucune lecture onglet caché ; lecture au retour ; arrêt après 401 ;
fondu actif ; aucune erreur de script.

## 222. Règles d'alerte plus légères, coût de chaque règle (demande du 15/12) **[Fait le 15/12, à valider]**

Mesure du VPS (carte « Temps de calcul », 15/12) : **5,6 % d'un cœur**
(objectif 5 %), dont ramasse-miettes 2,5 %, règles d'alerte 2,2 %,
réception des logs 0,9 %, des mesures 0,6 %, tâches de fond 0,3 %,
interface 0,0 %. Les règles pèsent deux fois : leur calcul, et la mémoire
qu'elles allouent (50 Mo par tour sur le banc), que le ramasse-miettes
nettoie ensuite.

### 222.1 Banc (50 machines, 120 règles : les 72 importées + celles de mirador)
- Réparé : il échouait depuis l'ajout d'AgentMuet aux règles de mirador
  (« règle en double »).
- Avant : 0,51 % d'un cœur. Trois règles à longue fenêtre font 41 % du
  tour : CollecteCertificatsMuette (`[7d]`, 52 ms, chaque minute),
  DisqueSaturationPrevue (`[12h]`, 23 ms, toutes les 30 s),
  SecteursRealloues (`[24h]`, 15 ms).

### 222.2 Règles à longue fenêtre évaluées moins souvent
- Une règle qui lit **6 h ou plus** de données **et** attend **15 min ou
  plus** avant d'alerter (« pendant ») est évaluée au plus toutes les
  **5 min**, et jamais plus lentement qu'un sixième de son attente
  (attente 15 min : 2 min 30 s). Retard ajouté : au plus ~17 % de
  l'attente déjà prévue (1 h → 5 min de plus au pire).
- Pas touchées : les règles rapides à longue fenêtre (machine muette
  `lag(…[1d])`, pic comparé à la moyenne de 7 j sans attente), les
  fenêtres courtes, et un intervalle choisi plus long.
- Sur les règles du banc : 2 règles changent (CollecteCertificatsMuette
  1 min → 5 min, DisqueSaturationPrevue 30 s → 5 min).
- Le compte à rebours « prochain contrôle » de la page Alertes suit le
  rythme réel.

### 222.3 Coût de chaque règle (page Règles)
- Bloc « Règles les plus coûteuses » (replié) : les 10 plus lourdes,
  temps moyen d'une évaluation, rythme réel (pastille « allongé »), part
  d'un cœur estimée et part du total des règles. Le moteur mesurait déjà
  chaque évaluation ; il garde en plus leur somme (un nombre par règle).
- But : viser les vraies règles lourdes du VPS (2,2 % contre 0,5 % sur
  le banc : plus de séries ou des règles différentes).

### 222.4 Choix
| Choix | Pourquoi |
|---|---|
| Rythme allongé d'office plutôt que règle par règle | aucune règle à modifier ; seules les règles qui attendent déjà longtemps sont touchées |
| Seuils 6 h / 15 min / 5 min / un sixième | 6 h : en dessous, les fenêtres servent à des réactions rapides ; un sixième : retard négligeable devant l'attente |
| Écarté : `GOGC` plus haut | la mémoire propre est déjà près de `GOMEMLIMIT` (205 sur 230 Mio) : le ramasse-miettes repasserait aussi souvent |
| Écarté : cache des résultats entre règles | les expressions diffèrent ; gain incertain pour plus de mémoire |

### 222.5 Coût (mesuré, `BANC_ALERTES=1`)
| | Avant | Après |
|---|---|---|
| Règles, banc 50 machines | 0,51 % d'un cœur | **0,37 %** (−28 %) |
| Calcul par minute | 305 ms | 214 à 224 ms |
| Mémoire | — | un nombre de plus par règle |
| Page Règles | — | lecture de l'état du moteur, déjà en mémoire |

Chez l'utilisateur, attendu : baisse des règles et du ramasse-miettes du
même ordre si les mêmes règles dominent ; le bloc le dira.

### 222.6 Menaces
- Rien de nouveau exposé : temps de calcul des règles, aux comptes qui
  voient déjà la page Règles (pas aux comptes limités à un site).
- Une alerte à longue attente peut partir jusqu'à 5 min plus tard (borné
  à un sixième de son attente) ; les alertes rapides ne changent pas.

### 222.7 Tests
`TestIntervalleEffectif` (10 cas : 7 j, 12 h, attente 15 min, intervalle
choisi gardé, `lag(…[1d])`, pic sans attente, fenêtre courte,
sous-requêtes, offset), `TestIntervalleEffectifReglesReelles` (règles
importées et de mirador : AgentMuet et `lag(` jamais ralenties),
`TestCoutRegles` (calcul, tri, parts, anglais, petites valeurs),
`TestClesTraduites`, `TestBancAlertes`. Page vue dans Chromium : bloc
affiché, aucune erreur de script.

## 223. « Site web silencieux » sur un site peu visité (retour du 15/12) **[Fait le 15/12, à valider]**

Retour (capture Telegram du 15/12) : « Site web silencieux » pour
Pulseheberg-paris (proxy) à 17:39 puis 18:34, résolu 15 min et 5 min
après. « Hier à la même heure : 21.72 requêtes en 15 min ».

### 223.1 Cause
- La règle (§ 219.13) comparait seulement le **même quart d'heure
  d'hier** (> 15 requêtes) aux 15 dernières minutes (aucune), sans
  attente. Un site peu visité reçoit ses requêtes en rafales (une visite
  = la page et ses fichiers) : 15 min sans rien est normal pour lui, et
  la rafale suivante fermait l'alerte.
- « 21.72 » : `increase` extrapole ; le texte n'arrondissait pas.

### 223.2 Ce qui est fait
- Alerte seulement si, **hier, d'une heure avant à une heure après,
  aucun quart d'heure n'était vide** (trafic continu : un silence est
  alors anormal) : `min_over_time(…[2h:15m] offset 23h) > 0.5`.
- **Attente de 15 min** avant d'alerter : silence de 30 min au moins ;
  résumé « depuis 30 min ».
- Une seule requête suffit à dire « pas muet » (`> 0.5` au lieu de
  `>= 1` : une requête extrapolée peut valoir 0,9).
- Nombre arrondi (« 22 requêtes »), texte anglais au catalogue.
- Règle déjà en base : expression, attente et textes corrigés au
  démarrage **s'ils n'ont pas été modifiés** (corrections.go, nouvelle
  table `correctionsTextes` : textes changés seulement si l'expression
  est bien la nouvelle).

### 223.3 Choix
| Choix | Pourquoi |
|---|---|
| Trafic continu hier (±1 h) | distingue un site toujours visité (silence = panne) d'un site en rafales ; suit les heures creuses (la nuit, souvent des quarts d'heure vides : pas d'alerte) |
| Attente 15 min | une coupure courte ou un creux ne notifie plus ; une vraie panne du site est vue plus tôt par les sondes HTTP |
| Écarté : seuil plus haut (> 60) | un site très visité mais en rafales sonnerait encore ; un site régulier peu visité ne serait plus surveillé |
| Écarté : comparer au même jour de la semaine passée | une seule semaine de données suffirait à rendre la règle aveugle après une installation |

### 223.4 Coût
8 calculs de 15 min de plus par site toutes les 5 min (sous-requête de
2 h) : quelques séries par site, négligeable devant les règles du
§ 222. Règle non allongée (fenêtre de 2 h < 6 h).

### 223.5 Menaces
Aucune nouvelle entrée ; une vraie panne d'un site toujours visité est
signalée 15 min plus tard qu'avant.

### 223.6 Tests
`TestReglesTraficWeb` (site en rafales, 25 requêtes toutes les 50 min :
l'ancienne règle sonnait, la nouvelle non ; site muet depuis 40 min
toujours vu), `TestCorrectionTraficWebSilence` (règle de la 0.9.0
corrigée une fois ; description de l'utilisateur gardée ; expression de
l'utilisateur gardée avec ses textes ; « 22 requêtes »).
