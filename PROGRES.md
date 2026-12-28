# PROGRES.md — état d'avancement de mirador-stack

## Où on en est

| Étape | État | Branche |
|---|---|---|
| 1. Cahier des charges | **Validée le 07/11/2026** — SPEC v1.0 (PR #1) | `etape-1-cahier-des-charges` |
| 2. Agent | **Validée et fusionnée le 09/11/2026** (PR #2 et #3) | `etape-2-agent` |
| 3. Serveur et stockage | **Validée le 10/11/2026** (PR #4, fusion à confirmer) | `etape-3-serveur` |
| 4. Alertes et notifications | **Validée le 10/11/2026** (PR à fusionner) | `claude/admiring-lamport-nqtigt` |
| 5. Interface web | **Validée le 13/11/2026** (parties 1 à 6 ; SPEC § 36 à 38 validés le 16/11) | `claude/admiring-wright-2n17eb` |
| 5 bis. Idées de Beszel : surveillance par machine, vue d'ensemble | **Validée le 12/11/2026** (SPEC § 19) | `claude/laughing-sagan-7w7xrm` |
| 5 ter. Codes de secours de la 2FA et passkeys | **Validée le 12/11/2026** (SPEC § 20) | `claude/laughing-sagan-7w7xrm` |
| 5 quater. Élément par élément, signal « à valider », Réglages rangés | **Validée le 12/11/2026** (SPEC § 21, retours corrigés : § 22) | `claude/affectionate-albattani-izl0lb` |
| 6. Équipements sans agent + `mirador-collector` | **Validée le 26/11/2026** : collecteur sur le LAN, agents sur tout le parc, mesures tenues | `claude/intelligent-cori-yh3n7c` |
| 7. Bascule | **Validée le 26/11/2026** : ancienne stack (Grafana, VictoriaMetrics, VictoriaLogs, vmalert, Alertmanager, Alloy) supprimée, mirador seul en service | `claude/intelligent-cori-yh3n7c` |

## Étape 1 — fait

- v0.1 : `CLAUDE.md`, `SPEC.md`, `PROGRES.md`, 5 questions.
- v0.2 : nouveaux fichiers de `reference/`, 8 dashboards inventoriés, réponses
  intégrées, section Nyx (lu en entier, rien copié).
- v0.3 (réponses et mesures du 07/11) :
  - collecteur LAN : Alloy reste jusqu'à l'étape 6, puis binaire séparé
    `mirador-collector` ; l'agent n'ouvre jamais de port ;
  - Olvid optionnel, Telegram principal, test du daemon au début de l'étape 4 ;
  - 5 règles de logs = ajouts possibles ; alerte OOM activée par défaut, basée sur
    le compteur noyau `oom_kill` (pas de recherche dans les logs) ;
  - mesures de la stack actuelle intégrées (SPEC § 2.1) ;
  - collecte limitée aux 42 métriques `node_*` réellement utilisées (à valider) ;
  - plafond de stockage mirador : 8 Go (22 Go libres mesurés).
- v0.3 + Olvid : conception basée sur `prohand/gladys-olvid` (écrit par l'utilisateur : reprise libre, réécrite en Go) :
  - profil Olvid particulier suffisant, sans Enterprise ;
  - daemon Java (`-Xmx512m` chez Gladys) → RAM à mesurer à l'étape 4, comptée à
    part du budget serveur ;
  - daemon lancé par son propre `docker compose`, client gRPC Go côté serveur
    seulement, délais et keepalive sur chaque appel ;
  - à vérifier : détecter que le bot est coupé des serveurs Olvid (pas seulement
    du daemon).
- Aucun code. Rien touché sur l'infrastructure.

## Étape 2 — avancement

Réponses du 07/11 : test sur **srv-test**, envoi sous le nom
`srv-test-mirador`, alertes en double laissées partir, une ligne de token en
plus dans nginx (SPEC § 15.1).

| Partie | État |
|---|---|
| 1. Squelette Go, configuration typée, CI, compilation amd64/arm64 | **fait** |
| 2. Collecteurs `/proc` et `/sys`, encodeur *remote write*, file bornée, envoi | **fait** (métriques système ; journald et Docker viennent ensuite) |
| 3. systemd (D-Bus), mises à jour en attente, Docker par proxy | **fait** (D-Bus réel à vérifier sur srv-test : pas de systemd ici) |
| 4. Assistant root (pare-feu, SMART, **certificats**) | **fait** (iptables testé en vrai ici ; SMART avec des sorties d'exemple, `smartctl` absent ici) |
| 5a. journald, filtres, masquage, compteurs (OOM…), envoi vers VictoriaLogs | **fait** (vrai journalctl et VictoriaLogs à vérifier sur srv-test) |
| 5b. Logs Docker par le proxy | **fait** (testé avec un faux Docker ; vrai proxy à vérifier sur srv-test) |
| 6. Config distante, enrôlement, protocole versionné, mise à jour signée (désactivés) | **fait** (testé, non branché tant que le serveur n'existe pas) |
| 7. Script d'installation, unités systemd, commandes pour srv-test | **fait** (`deploy/agent/`, `docs/installation-agent.md`) |
| 8. Mesures sur srv-test | **fait** : valeurs identiques à Alloy, 24 h mesurées, objectifs tenus |

Contenu actuel :

- `cmd/mirador-agent` : binaire (`-verifier`, `-une-fois`, `-self-test`, `-version`).
- `internal/agent/config` : configuration `CLE=valeur` validée, token dans un fichier à part.
- `internal/agent/collect` : CPU, charge, mémoire, vmstat (dont `oom_kill`), PSI,
  disques, réseau, systèmes de fichiers, uname/heure, températures.
- `internal/agent/remotewrite` : encodeur protobuf + snappy.
- `internal/agent/envoi` : file bornée en mémoire, envoi HTTPS avec reprise.
- `internal/agent` : boucle de collecte, métriques internes `mirador_agent_*`.
- CI (`.github/workflows/ci.yml`) : gofmt, go vet, tests `-race`, fuzzing court,
  gosec, govulncheck, licences, compilation.
- Tests : 7 paquets, tous verts (`go test -race ./...`). Fuzzing : config, analyseurs `/proc`.
- `gosec` : 0 alerte restante (12 traitées : faux positifs annotés, 2 erreurs
  d'écriture corrigées). `govulncheck` : aucune faille.
- Binaires statiques et reproductibles (mêmes empreintes après vidage du cache).

## Étape 3 — avancement

| Partie | État |
|---|---|
| 1. Bancs d'essai stockage et décision chiffrée (SPEC § 16.1) | **fait** : TSDB pour les métriques, segments zstd pour les logs |
| 2. Squelette serveur : fichier de démarrage, SQLite + migrations, deux écoutes, image Docker | **fait** (12,7 Mo au repos ; image non construite ici : pas de Docker) |
| 3. Ingestion : remote write + jsonline, tokens hachés, quotas, cardinalité, débit, décalage d'horloge | **fait** (SPEC § 16.4) : ~1 µs/série, ~4,4 µs/ligne, 11,5 Mo au repos, 64 Mo au pire sous charge |
| 4. Stockage : TSDB + agrégats 5 min / 30 j, logs zstd + recherche bornée, rétention à chaud | **fait** (SPEC § 16.6) : 119 Mo sous 30 000 séries, logs 37 Mo/jour, mot rare sur 24 h en 8 ms |
| 5. Enrôlement, config distante, battements, mises à jour signées + `mirador-release` ; branchement côté agent | **fait** (SPEC § 16.7) : cycle complet testé de bout en bout (enrôlement → approbation → battement → configuration → mise à jour → confirmation / retour arrière) ; commandes du serveur ; `mirador-release` Windows |
| 6. Sauvegarde / restauration (testée en CI), migrations sûres | **fait** (SPEC § 16.9) : archive chiffrée, local + SFTP + S3, planifiée et à la demande, restauration sur instance vide testée en CI ; ~280 Mo/s |
| 7. Test de charge 50 agents (rapport RAM/CPU/I/O), installation sur le VPS en parallèle | **fait** (SPEC § 16.10) : 0,55 % CPU, 122 Mo de RAM propre (RSS max 157 Mo), ~19 Ko/s écrits, 0 erreur ; image Docker en CI ; guide d'installation prêt (à faire par l'utilisateur) |

Décision du 09/11 (SPEC § 16.5) : nginx filtre seulement par IP ; tokens gérés
par mirador ; **token lié à des adresses** réglables dans l'interface (fait
côté serveur : migration 0002, 403 hors liste, dernière adresse gardée).

Mesures de la partie 3 (machine de développement, 4 cœurs) :

| Mesure | Résultat | Objectif |
|---|---|---|
| CPU, métriques | ~1 µs par série (0,76 ms pour un lot de 800) → ~0,04 % d'un cœur pour 25 agents | < 5 % |
| CPU, logs | ~4,4 µs par ligne → ~6 s par jour pour 1,4 M lignes | < 5 % |
| RAM au repos | 11,5 Mo (2,1 Mo propres) | < 256 Mio |
| RAM, suivi des quotas | 2,7 Mo pour 40 000 séries | — |
| RAM, pire cas des requêtes | ~16 Mo par requête, 4 en même temps → 64 Mo | < 256 Mio avec la TSDB (~100 Mo) |
| Disque | 1 écriture SQLite par minute (`vu_le`) | — |

Comparatif DuckDB (10/11, SPEC § 16.8) : **décidé, on garde la TSDB et le
moteur de logs** (DuckDB : disque ×2,6 et écritures ×3 pour les métriques,
+140 à 170 Mo de RAM pour les logs). Encodage XOR2 de la TSDB activé :
−9 % de disque, rien d'autre ne change.

**Bilan de l'étape 3 contre les objectifs** (50 agents, 30 000 séries, test
de charge de la partie 7) :

| Objectif (SPEC § 7.1) | Mesuré | Verdict |
|---|---|---|
| RAM < 256 Mio | 122 Mo propres en moyenne, RSS max 157 Mo (compaction comprise) | ✅ |
| CPU < 5 % d'un cœur | 0,55 % (pic 1,1 %) | ✅ |
| Écritures < 1 Mo/s | ~19 Ko/s (~1,6 Go/jour) | ✅ |
| Disque ≤ 8 Go | ~1,1 Go métriques brutes (7 j, XOR2) + agrégats + ~1,1 Go logs (30 j) | ✅ |

À confirmer : mesure de 24 h sur le VPS avec les vraies machines
(`docs/migration/installation-en-parallele.md` § 5).

Mesures de la partie 4 (SPEC § 16.6) :

| Mesure | Résultat | Objectif |
|---|---|---|
| RAM, serveur complet, 50 agents × 600 séries + logs (3 min) | ~119 Mo RSS, 96 Mo propres (générateur compris) | < 256 Mio |
| CPU, même charge | 0,43 % d'un cœur (générateur compris) | < 5 % |
| Logs, écriture | 2,3 µs/ligne ; 37 Mo/jour sur disque | — |
| Logs, recherche (1 jour) | mot rare 8 ms ; texte libre 0,66 s ; 500 dernières lignes 8 ms | — |
| Binaire du serveur | 24,6 Mo (12 Mo avant la TSDB) | — |
| I/O par jour sous charge réelle | à mesurer en partie 7 (24 h) | < 1 Mo/s |

Mesures de la partie 1 : voir SPEC § 16.1 (TSDB : ~100 Mo pour 30 000 séries
avec plafond Go, 0,04 % CPU ; logs zstd : 34 Mo/jour écrits contre 1,5 Go pour
SQLite FTS5).

Point à surveiller (vu en CI le 09/11) : sur une machine de la CI, un capteur
de `/sys/class/hwmon` répondait très lentement ; le test de fuite mémoire de
l'agent (3 300 cycles) dépassait 10 min. Corrigé côté test (`/sys` vide). Côté
agent : une lecture de capteur lente ralentit le cycle de collecte. À vérifier
sur une machine **physique** (srv-test est une VM, sans capteur) ; si besoin,
délai maximal sur les lectures de capteurs, comme pour les montages réseau.

## Étape 4 — avancement

| Partie | État |
|---|---|
| 1. Moteur (PromQL restreint), règles en base à chaud, historique, import des 70 règles, règles mirador, métriques internes, commandes | **fait** (SPEC § 17.1 à 17.5) |
| 2. Silences, inhibitions, dépendances, maintenance, accusés de réception, regroupement, rappels, mode ombre | **fait** (SPEC § 17.6) ; mode **ombre par défaut** ; coût négligeable (un tour / 5 s, aucune écriture hors envoi) |
| 3. Notifications : Telegram, ntfy, e-mail, bascule, file d'attente, historique, heartbeat HetrixTools | **fait** (SPEC § 17.7) : bascule testée de bout en bout avec pannes simulées (principal, puis secours, file d'attente, retour, inversion) ; e-mail non essayé contre un vrai serveur |
| 4. Olvid : test du daemon (par l'utilisateur), puis module | **fait** : tests concluants (10/11), module écrit (SPEC § 17.11) ; essai d'annulation à faire chez toi (`docs/olvid.md` § 4) |
| 5. Comparaison avec vmalert, test de charge avec alertes, bilan | **fait** (SPEC § 17.8, § 17.9) |

**Bilan de l'étape 4 contre les objectifs** (test de charge 50 agents + 75
règles, 12 min ; SPEC § 17.9) :

| Objectif (SPEC § 7.1) | Étape 3 | Étape 4 | Verdict |
|---|---|---|---|
| RAM < 256 Mio | 122 Mo propres, RSS max 157 Mo | **185 Mo** propres, **RSS max 218 Mo** (175 / 205 avec `GOGC=50`) | ✅ mais marge réduite (~38 Mo) |
| CPU < 5 % d'un cœur | 0,55 % | **1,00 %** | ✅ |
| Écritures < 1 Mo/s | ~19 Ko/s | ~23 Ko/s | ✅ |

⚠️ +60 Mo de RAM par rapport à l'étape 3. **Profil mémoire (10/11)** : le
moteur d'alertes n'y est pour rien (−3,5 Mo entre « avec » et « sans »
règles). La hausse vient de la voie « hors ordre » de la TSDB (~43 à 55 Mo) :
le rattrapage des agents arrive après les métriques internes, écrites dès le
démarrage. Cas réel après une coupure, mémoire rendue à la compaction.
Essai `OutOfOrderCapMax` 32 → 8 : RAM propre inchangée, écritures +29 % →
**on garde 32**. SPEC § 17.9.

Réponses du 10/11 (SPEC § 17.10) : PromQL **validé** ; accusé de réception
depuis Telegram **fait** ; collecteur = `miradorcollector` ; `GOGC=50`
**ajouté** au compose ; invitation Olvid à gérer dans l'interface web
(étape 5, décidé).

Olvid (tests du 10/11, SPEC § 17.10) : **concluant**. Tête-à-tête et
groupe ok avec `-Xmx128m` (~170 Mio, CPU ~0,15 %, 5 Mo de disque) ; pendant
une coupure, le daemon accepte le message, le garde et le livre 1 s après
le retour du réseau. Un envoi ne comptera comme réussi qu'avec la
confirmation `MessageUploaded`.

Réponses du 10/11 : licence AGPL **acceptée** ; message Olvid **annulé**
s'il n'est pas confirmé (l'alerte part par le secours).

Module Olvid : **fait** (SPEC § 17.11). Envoi confirmé par
`MessageUploaded` (30 s), sinon annulé dans le daemon et bascule ; testé
avec un faux daemon gRPC. Binaire 27,1 → 29,7 Mo.

Reporté (réponse du 10/11), à faire **lors de l'installation de
mirador-server sur le VPS** : brancher le daemon sur le réseau `obs`,
configurer le canal, `notif-tester olvid`, puis l'**essai d'annulation**
(`docs/olvid.md` § 2 et § 4). Non bloquant pour la validation de l'étape 4.

**Étape 4 validée le 10/11/2026.**

## Étape 5 — avancement

| Partie | État |
|---|---|
| 1. Socle sécurité (comptes Argon2id, 2FA TOTP, sessions, CSRF, verrouillage, CrowdSec, rôles, premier admin, liste d'adresses à confirmer) | **fait** (SPEC § 18.2) |
| 2. Vue d'ensemble, machines, enrôlement, mises à jour, tableaux (6 convertis de Grafana, 134 panneaux), courbes uPlot | **fait** |
| 3. Alertes, sourdine, envois, comparaison vmalert, règles (modèles, formulaire, test 24 h, YAML) | **fait** |
| 4. Logs, flux bloqués | **fait** (carte GéoIP comprise) |
| 5. Réglages : notifications, conservation, sauvegardes, agents, interface, audit, export / import | **fait** |
| 6. Mesures, documentation, CrowdSec | **fait** (charge complète à refaire, SPEC § 18.7) |

Mesures (SPEC § 18.4, 50 machines, machine de développement) :

| Mesure | Résultat | Objectif |
|---|---|---|
| Vue d'ensemble / tableau | 3 ms / 3 ms (max 7 ms) | — |
| Courbe 50 séries | 22 ms, JSON compressé | — |
| CPU, un tableau ouvert (rafraîchi chaque minute) | ~0,3 % d'un cœur | serveur < 5 % ✅ |
| Mémoire | tas +20 Mo en rafale, rendu ensuite ; Argon2id ≤ 38 Mio au pire | serveur < 256 Mio ⚠️ marge : étape 4 = 218 Mo au max → ~238 Mo |
| Binaire du serveur | 29,7 → 30,8 Mo | — |
| Écritures disque | aucune par requête (sessions en mémoire) | ✅ |

⚠️ Mémoire : la marge devient faible si quelqu'un regarde des courbes
pendant une compaction. Solutions, par ordre de coût : (1) cache des
requêtes 400 → 100 entrées ; (2) courbes limitées à 20 séries (au lieu de 50) ;
(3) `GOMEMLIMIT` déjà à 200 Mio (le ramasse-miettes passe plus tôt). À
trancher après la mesure complète.

Restes à faire (SPEC § 18.5) : vues personnalisables, carte du monde
(fond SVG).

### Mesure réelle du serveur (VPS, 12 → 13/11, 18 h 40)

`docker stats` chaque minute (1120 relevés, une nuit complète avec la
sauvegarde de 02:43), 1 machine avec agent, mode ombre, comparaison vmalert
active. Deux redémarrages pour mise à jour (vers 10:24, puis avant 14:41).

| Mesure | Résultat | Objectif |
|---|---|---|
| RAM | 60 à 75 Mio au calme, **113 Mio au plus** (pointes toutes les ~2 h : rangement des métriques, puis mémoire rendue) | < 256 Mio ✅ (stack actuelle ~770 Mio : ~7 fois moins) |
| CPU | **1,27 % d'un cœur en moyenne**, 9,2 % au plus (pointe courte) | < 5 % ✅ |
| Écritures disque | ~100 Mo en 14 h 40, dont l'archive de sauvegarde (51 Mo) ; ~5,7 Mo/h hors sauvegarde | ✅ |
| Lectures disque | ~140 Mo en 14 h 40, surtout la sauvegarde (relit les versions de l'agent) | ⚠️ voir dessous |
| Données | métriques 14 Mo, logs 5 Mo, base 3 Mo, GéoIP 5 Mo | ✅ |
| **Versions de l'agent** | **166 Mo** (toutes les versions importées, amd64 + arm64) | ⚠️ |
| Archives de sauvegarde | 8 Ko → 19 Mo → 51 Mo en 3 jours (elles contiennent les versions) | ⚠️ 14 jours gardés : jusqu'à ~1 Go |

⚠️ Solutions proposées (par ordre d'effet) : (1) garder seulement les
versions utiles (cible, versions en service, 2 dernières), purge automatique
et bouton « Supprimer » ; les autres se réimportent depuis GitHub (signées) ;
(2) n'importer que les architectures présentes dans le parc (amd64 ici) ;
(3) la sauvegarde ne contient alors que ces versions-là. Effet attendu :
versions ~30 Mo, archive ~15 Mo par jour.

**Fait en 0.2.21 (SPEC § 22.6), mesuré le 13/11** : au démarrage, 16
binaires supprimés (toutes les arm64, versions 0.2.9 à 0.2.13) ; dossier
`versions` 166 → 55 Mo. Le reste part au fil des jours (versions importées
depuis moins de 24 h gardées).

### Réponses du 10/11 et suites

| Question | Réponse | Conséquence |
|---|---|---|
| Page Olvid | **maintenant** | **faite** (SPEC § 18.9) ; essai réel sur le VPS |
| Plafonds de taille par défaut | question pas claire | reformulée ci-dessous |
| Routage par gravité | question pas claire | reformulée ci-dessous |
| GéoIP | **automatique** | **fait** : téléchargée chaque mois par le serveur, 6,3 Mo seulement pendant l'usage (SPEC § 18.8) ; carte du monde encore à faire |
| Tag `v0.2.0` | **on attend** | rien |

Réponses du 10/11 (suite) :

| Question | Réponse | Conséquence |
|---|---|---|
| Place maximale sur le disque | **10 Go** | défaut : 5 Gio (métriques détaillées) + 1 Gio (résumées) + 4 Gio (logs), modifiable dans l'interface |
| Où partent les alertes | **un seul canal, choisi, bascule sur l'autre en cas de problème** | « critique sur tous les canaux » retiré ; principal / secours seulement (SPEC § 18.10) ; pas de destinataire par règle |

Aucune question en attente pour l'étape 5.

**Design (10/11, SPEC § 18.11)** : maquettes comparées, choix **B2** (menu
à gauche repliable ou en haut, thèmes clair et sombre) avec les cartes de
chiffres de la piste B ; appliqué à toute l'interface. Défaut grave trouvé
et corrigé au passage : blocage de toute l'interface après « Réglages ›
Interface » (lecture de la base pendant une transaction).

Tag `v0.2.0` posé par l'utilisateur le 10/11 ; image publiée par la CI.

**Retours d'affichage (10/11, SPEC § 18.12)** : majuscules partout,
tailles « 20,5 Go », formulaire Conservation aligné, adresse d'ingestion
réglable (commande d'installation complète avec le jeton), onglet Olvid
seulement si activé, heartbeat multi-services avec bouton de test.

**Olvid et tableaux (10/11, SPEC § 18.13 et § 18.14)** : daemon Olvid en
option dans le compose (profil `olvid`) et assistant d'installation dans
l'interface (clé admin donnée une fois, jamais gardée). Tableaux
modifiables par les admins : créer, dupliquer, importer / exporter,
supprimer, rétablir les 6 tableaux fournis ; rangées, panneaux (avec
aperçu), largeur et glisser-déposer. Tests ajoutés (faux daemon admin,
éditeur de bout en bout), gosec 0.

**Depuis la v0.2.3 (10-11/11)** : site et type choisis dans l'interface (plus
de `--site`/`--env`), sites et types gérés dans les réglages, tableaux
fournis proposés (catalogue) et icônes, conservation de l'audit, aide aux
requêtes PromQL (≈ 40 modèles dont températures, assistant, vérification en
direct), **installation de l'agent par téléchargement HTTPS** (script et
binaire servis par le serveur avec le jeton, SPEC § 18.19).

**Test de charge complet (11/11, SPEC § 18.7)** : 50 agents + logs + un
navigateur sur l'interface pendant 6 min, réglages mémoire de production :
**pic 211 Mio** (< 256 Mio, marge ~45 Mio, générateur de charge compris),
CPU 2,3 % d'un cœur. Reste avant validation : essai sur le VPS.

**Groupe et nom (11/11, SPEC § 18.23)** : groupes de configuration gérés
en liste et imposés comme étiquette `groupe` ; nom choisi au jeton et
corrigeable à l'approbation ; **historique rattaché au nouveau nom après un
renommage** (graphiques, tableaux, logs). GéoIP : téléchargement à la
demande, effacée quand la case est décochée. Suite : tag `v0.2.7` puis
enrôlement de srv-test sur le VPS.

**Enrôlement de srv-test (11/11, v0.2.7)** : jeton créé dans l'interface,
script téléchargé en HTTPS depuis le vhost d'ingestion, machine approuvée
(token limité à son adresse) ; métriques et logs reçus, graphiques et
logs affichés : **fonctionne**. Deux corrections faites pendant l'essai
(v0.2.8) : nom identique à celui d'Alloy refusé à tort vers mirador-server ;
site et type désormais proposés par la machine (SPEC § 18.23). Alloy
continue en parallèle (comparaison). Reste : mesure de 24 h (RAM / CPU /
disque de l'agent et du serveur), import des règles et comparaison avec
vmalert, notifications en mode ombre, puis validation de l'étape 5.

**Dépôt public (11/11)** : nouveau dépôt public `prohand/mirador-stack`,
un seul premier commit (détails de l'infrastructure retirés) ; l'ancien
dépôt reste privé (`mirador-stack-archive`, historique et `reference/`).
`v0.2.8` publiée depuis le nouveau dépôt et installée sur le VPS.

**Règles et comparaison (11/11)** : 69 règles importées de vmalert (68
exactes, `SyslogMuet` désactivée en attendant l'étape 6 ; `Watchdog`
remplacée par le heartbeat) + 8 règles mirador = 77 règles, 76 actives.
`syslog.yml` (LogsQL) : rien à importer (import corrigé pour le dire au
lieu d'une erreur YAML). Comparaison avec vmalert active, vmalert joint,
aucun écart au premier passage. Mesure de 24 h en cours sur l'agent.

**Mises à jour signées (11/11, SPEC § 18.25 et § 18.26)** : clé publique
posée à l'installation (fichier root) ; versions signées par la CI de GitHub
(environnement `signature` limité aux tags) et importées depuis
l'interface. `v0.2.9` : agent signé publié, importé (« signature vérifiée :
amd64, arm64 ») ; la machine de test passée à la main en 0.2.9 avec la clé posée et
`--auto-update`. Prochaine étape : `v0.2.10` (script relançable sans jeton
avec le token de la machine) assignée à la machine de test → première mise à jour
automatique.

**Bug trouvé (11/11, machine de test, Debian récente)** : après un redémarrage de
l'agent, la reprise du journal système échouait (« Please specify only one
of --since=, --cursor=, and --after-cursor= ») : `--after-cursor` et
`--since` refusés ensemble par les systemd récents ; logs système plus
envoyés depuis la réinstallation (métriques intactes). Corrigé en 0.2.11 :
`--after-cursor` seul, lignes de plus de 12 h ignorées par l'agent ; si
journalctl refuse le curseur, reprise à la fin du journal.

**Première mise à jour automatique (11/11)** : `v0.2.10` signée par la CI,
importée, assignée ; la machine de test est passée seule de 0.2.9 à 0.2.10
(signature vérifiée, redémarrage propre, essai de 10 min, « mise à jour
confirmée »).
Deuxième (12/11) : 0.2.10 → 0.2.11 de la même façon ; plus d'erreur
journalctl après le redémarrage (bug de reprise du journal corrigé).

**Mesure de 24 h de l'agent avec mirador-server (11-12/11, `mesurer.sh 24`,
machine de test, 2 cœurs, Alloy en parallèle)**

| Processus | RSS moy / max | Mémoire propre moy. | CPU moyen | Écrit en 24 h |
|---|---|---|---|---|
| mirador-agent | 21,0 / 23,5 Mo | 13,6 Mo | ≈ 0,09 % d'un cœur (systemd : 8,7 s en 2 h 49) | 32 Ko |
| journalctl (enfant de l'agent) | 52,5 / 100,7 Mo | 1,0 Mo (le reste : cache des fichiers du journal, partagé) | ≈ 0 | 0 |
| proxy Docker | 15,2 / 18,8 Mo | 9,1 Mo | ≈ 0 | 0 |
| **Alloy** (référence) | 154,2 / 157,7 Mo | 77,8 Mo | 0,75 % | 165 Mo |

- Objectif agent < 30 Mio : **atteint** (21 Mo, ~7 fois moins qu'Alloy) ;
  total côté mirador (agent + journalctl propre + proxy) ≈ 31 à 37 Mo.
- CPU : le chiffre du script (0,002 %) est faussé par 3 redémarrages de
  l'agent pendant la mesure (réinstallation, deux mises à jour) ; valeur
  retenue : celle de systemd. À remesurer sur 24 h sans mise à jour si
  besoin d'un chiffre précis.
- Comparaison avec vmalert sur 24 h : aucun écart (aucune alerte des deux
  côtés).

**Installation sur le VPS (10/11)** : mirador-server 0.2.0 démarré, vhost
dédié à la console, **interface web fonctionnelle**. Points relevés et
corrigés dans la documentation : connexion à ghcr.io (token classic
`read:packages`), droits de `server.conf` (utilisateur 65532), vhost nginx
complet. Suite : `docs/migration/installation-en-parallele.md` § 3 à 5 (ingestion,
srv-test, mesure de 24 h), puis règles, Telegram en mode ombre, Olvid.

## Essai sur srv-test (08/11)

Alloy envoie sous `srvtest`, mirador sous `srv-test-mirador`.

| Contrôle | Alloy | mirador | Verdict |
|---|---|---|---|
| `node_memory_MemAvailable_bytes` | 1 230 635 008 | 1 230 069 760 | ✅ écart 0,05 % (relevés décalés) |
| CPU sur 5 min | 2,383 % | 2,382 % | ✅ |
| Métriques utilisées absentes chez mirador | — | aucune | ✅ |
| Logs journal (10 min) | 49 lignes | 49 lignes | ✅ |
| Logs Docker (10 min) | 133 lignes | 133 lignes | ✅ (jsonline + gzip acceptés par VictoriaLogs) |
| Séries actives | 1 053 | 870 | ⚠️ −17 % seulement (à analyser : états systemd ?) |

Consommation, essai de 12 min (`mesurer.sh 0.2`, 2 cœurs) :

| Processus | RAM moy. (max) | CPU moyen | Écrit disque | Objectif |
|---|---|---|---|---|
| mirador-agent | 20,8 Mo (21,7) | 0,075 % | 8 Ko (curseur du journal) | < 30 Mio, < 1 % ✅ |
| journalctl (enfant de l'agent) | 50,8 Mo | 0,003 % | 0 | ⚠️ voir ci-dessous |
| proxy Docker | 18,8 Mo | 0 % | 0 | — |
| Alloy (comparaison) | 123,6 Mo | 0,76 % | 1 260 Ko | — |
| assistant root | 35 ms de CPU cumulé | | | ✅ |

- Agent seul : ~6 fois moins de RAM et ~10 fois moins de CPU qu'Alloy.
- Agent + journalctl = 71,6 Mo : **au-dessus des 30 Mio visés**. Hypothèse : la
  RSS de journalctl est surtout faite des fichiers du journal projetés en
  mémoire (cache récupérable par le système). À vérifier (`RssAnon` / `RssFile`).
  - Si `RssAnon` est faible : compter seulement cette part dans le budget (à
    écrire dans SPEC).
  - Sinon : (a) lecteur du journal écrit en Go (gros travail), ou (b) transfert
    du journal par journald vers un socket local (modifie la configuration de
    journald).

### Mesure sur 24 h (09/11, `mesurer.sh 24`, 2 cœurs)

| Processus | RAM min / moy / max | Mémoire propre | CPU moyen | Écrit en 24 h |
|---|---|---|---|---|
| mirador-agent | 19,4 / 21,5 / 23,5 Mo | — | 0,066 % | 1 148 Ko (= 288 écritures du curseur, une toutes les 5 min) |
| journalctl | 48,6 / 50,3 / 101,7 Mo | **292 Ko** (`RssAnon`) ; 52 Mo de cache de fichiers (`RssFile`) | 0,003 % | 0 |
| proxy Docker | 12,6 / 14,9 / 18,8 Mo | — | 0 % | 0 |
| assistant root | ~32 ms de CPU par passage | | | |
| Alloy (comparaison) | 123,8 / 146,1 / 160,4 Mo | — | 0,745 % | 165 028 Ko |

**Verdict par rapport aux objectifs (SPEC § 6.1 et § 15.3 bis)** :

- RAM : agent 21,5 Mo + journalctl 0,3 Mo ≈ **22 Mio < 30 Mio** ✅ (Alloy : 146 Mo).
- CPU : **0,066 %** d'un cœur < 1 % ✅ (Alloy : 0,745 %, 11 fois plus).
- Disque : **1,1 Mo/jour**, uniquement le curseur du journal ✅ (Alloy : 165 Mo/jour,
  150 fois plus). Option si besoin : curseur toutes les 15 min (0,4 Mo/jour,
  au prix de quelques lignes renvoyées en double après un arrêt brutal).
- Pas de fuite : RAM stable sur 24 h ✅.
- Proxy Docker : 15 Mo en plus sur les machines avec Docker (déjà prévu, SPEC § 6.5).

### Séries par métrique (09/11, `topk`)

| Métrique | Alloy | mirador (avant correction) |
|---|---|---|
| `node_systemd_unit_state` | 382 | 438 |
| `node_systemd_service_restart_total` | 153 | 172 |
| `node_systemd_timer_last_trigger_seconds` | 20 | — (inutilisée) |
| `node_cpu_seconds_total` | 16 | 16 |

Corrections faites le 09/11 (SPEC § 15.3) : unités non chargées ignorées, une
seule série par unité (`state="failed"`). Attendu : ~600 séries pour
`srv-test-mirador` contre 1 053 pour Alloy. À confirmer après la
réinstallation de la nouvelle version (facultatif avant la validation).

## Mesures

### Étape 1 (mirador)

- Sans objet (pas de code).

### Étape 2, parties 1 et 2 (mesuré dans l'environnement de développement)

Benchmarks Go (`make bench`) :

| Mesure | Résultat | Objectif |
|---|---|---|
| Ajout de 500 points au lot | 0 allocation | 0 par point ✅ |
| Encodage + compression de 576 points | 0,17 ms, 0 allocation | 0 par point ✅ |
| Cycle complet (lecture `/proc` + `/sys`, 145 points, encodage) | 0,18 à 0,22 ms, 43 allocations (≈ 2 Ko) | 0 par point ✅ (les 43 viennent de l'ouverture des fichiers) |

Essai d'endurance : agent réel, collecte toutes les **10 s** (3 fois plus souvent
que le défaut), envoi vers un faux serveur local, relevés dans `/proc/<pid>` :

| Durée | RAM résidente | CPU moyen | Écritures disque |
|---|---|---|---|
| 3 min | 11,1 → 11,8 Mio | ≈ 0,01 % d'un cœur | 0 octet |
| 15 min | 10,5 → 13,1 Mio | ≈ 0,015 % d'un cœur | 0 octet |
| 5 min, avec la partie 3 (systemd, apt, Docker activés) | 11,6 → 13,5 Mio | ≈ 0,02 % d'un cœur | 0 octet |

Objectifs : RAM < 30 Mio ✅, CPU < 1 % ✅, pas d'écriture disque ✅.
Limite de l'essai partie 3 : ici, ni systemd ni Docker ne tournent (les appels
échouent vite) ; `apt-get --simulate` a bien tourné. Le coût réel de D-Bus et de
Docker sera mesuré sur srv-test.

La RAM résidente monte doucement (≈ +2,6 Mio en 15 min). Vérification d'une fuite
(`TestPasDeFuiteMemoire`, lancé par la CI) : après 3 000 cycles complets
(≈ 25 h à 30 s), la mémoire réellement utilisée par les données est de **489 Ko**,
contre 922 Ko au départ → **pas de fuite**. La montée vient de la mémoire libérée
que Go garde un moment avant de la rendre au système. `GOMEMLIMIT` (25 Mio) borne
ce comportement ; la mesure sur plusieurs jours sur srv-test (partie 8) le
confirmera.
À confirmer sur srv-test (partie 8), et avec journald + Docker (parties 3 et 5),
qui coûteront plus.

### Stack actuelle (référence, mesurée le 07/11 sur le VPS)

| Élément | Valeur |
|---|---|
| RAM stack obs (6 conteneurs) | ≈ 770 Mio (Grafana 291, VictoriaMetrics 248, VictoriaLogs 187, Alertmanager 24, vmalert 14 + 5) |
| Proxy de socket Docker | 17,6 Mio |
| Disque VictoriaMetrics (30 j) | 1,1 Go |
| Séries vues sur 30 j | 94 953 |
| Logs / jour | ≈ 1,40 million de lignes, ≈ 262 Mo de texte (Docker 61 %) |
| Disque du VPS | 38 Go, 17 utilisés, 22 libres |

Objectifs mirador en face : serveur < 256 Mio (≈ 3 fois moins), agent < 30 Mio
(Alloy : 80 à 150 Mo par machine).

## Mesures complémentaires (non bloquantes pour l'étape 2)

Utiles pour dimensionner l'étape 3. À lancer sur le VPS quand tu as le temps.

Taille de VictoriaLogs sur disque (`du` n'existe pas dans l'image, on mesure le
volume depuis l'hôte) :

```bash
sudo du -sh "$(docker volume inspect obs_vl-data --format '{{.Mountpoint}}')"
```

Séries **actives** (dernières données de moins de 5 min) :

```bash
curl -s http://172.30.0.10:8428/api/v1/query --data-urlencode 'query=count({__name__!=""})'
```

Les 15 métriques qui ont le plus de séries :

```bash
curl -s http://172.30.0.10:8428/api/v1/query --data-urlencode 'query=topk(15, count by (__name__) ({__name__!=""}))'
```

Séries actives par machine :

```bash
curl -s http://172.30.0.10:8428/api/v1/query --data-urlencode 'query=sort_desc(count by (instance) ({__name__!=""}))'
```

Les 15 conteneurs les plus bavards sur 24 h :

```bash
curl -s http://172.30.0.11:9428/select/logsql/query --data-urlencode 'query=_time:24h job:docker | stats by (host, container) count() as lignes, sum_len(_msg) as octets | sort by (lignes desc) | limit 15'
```

Si le volume ne s'appelle pas `obs_vl-data`, la liste des volumes :

```bash
docker volume ls
```

## Questions en attente (pour l'étape 2)

1. **Machine de test** : sur quelle machine tester `mirador-agent` en parallèle
   d'Alloy ? Idéalement une VM ou un VPS Debian/Ubuntu **avec Docker**, sans rôle
   critique.
2. **Noms en double** : si Alloy et mirador envoient les mêmes séries avec le même
   `instance`, VictoriaMetrics mélange les points (débits faux). Proposition : pendant
   le test, mirador envoie avec `instance` / `host` = `<nom>-mirador` (même `job`,
   `site`, `env`). Les dashboards le montrent comme une machine de plus, et la
   comparaison est directe. D'accord ?
2. **Alertes en double** pendant le test : les règles se déclencheront aussi pour
   `<nom>-mirador`. On les laisse partir (utile pour comparer), ou tu ajoutes une
   route Alertmanager qui les envoie nulle part (je te donne les lignes) ?
3. **Accès d'ingestion** : il faudra une ligne de token en plus dans la `map` nginx
   pour l'agent de test (comme pour une nouvelle machine). Je te donnerai la ligne
   et la commande de génération ; tu confirmes que ça te va ?

Rappel : tu vérifies les règles de logs qui tournent chez toi ; je mettrai la SPEC
à jour si tu en trouves.

## Deuxième revue de sécurité et d'architecture (11/11)

- Branche `claude/architecture-security-login-sont9e` ; détail : SPEC § 18.27.
- **Corrigé** : verrou de connexion contournable par une rafale de requêtes
  simultanées (40 mots de passe essayés au lieu de 5, mesuré). Un essai est
  maintenant réservé avant chaque vérification (mot de passe, code 2FA,
  actions sensibles). Tests : `rafale_test.go` ; `go vet` et
  `go test -race ./...` verts.
- Coût : une table en mémoire limitée aux requêtes en cours (quelques
  octets) ; pas de CPU ni d'I/O en plus.
- **Fait après validation** (SPEC § 18.28) : messages de sécurité à
  l'administrateur (code 2FA faux après un bon mot de passe, compte
  verrouillé, connexion depuis une nouvelle adresse ; 1 par heure et par
  sujet) ; nom filtré dans le journal. Tests : `prevenir_test.go`,
  `TestPrevenir`.
- **À essayer sur le VPS** : se connecter depuis une autre adresse, taper un
  code 2FA faux ; le message doit arriver sur le canal principal.
- **Reste fait le 12/11** (SPEC § 18.29) :
  - verrou progressif (15 min → 24 h), 3 sessions partielles par compte,
    mots de passe trop simples refusés ;
  - paquet `internal/server/auth` sorti de `console` (sans changement de
    comportement) ;
  - écoute ouverte refusée sans `MIRADOR_PROXY` ni TLS ; démarrage
    simplifié ; Dependabot (mensuel, regroupé).
- **Mesure** : boucle de la console = 52 µs par passage toutes les 5 s,
  18 Ko alloués, aucune écriture disque → relecture des réglages gardée
  telle quelle. Les autres changements n'ajoutent ni RAM, ni CPU, ni I/O
  mesurables (un entier par compteur de verrou).
- **Pas fait** : actions GitHub figées par empreinte (à faire à la main) ;
  réseau Docker dédié (étape 7).
- **À vérifier sur le VPS avant de mettre à jour** : `config/server.conf`
  contient bien `MIRADOR_PROXY=…` (sinon le serveur refuse de démarrer).
- Non lancé ici : `gosec` (pas installé) ; la CI le fera.

## Idées reprises de Beszel (12/11, SPEC § 19)

Demande : choisir ce qui est surveillé sur chaque machine (détection par
l'agent, proposition, validation ou non), et un design plus lisible.
Maquette validée, pas de vérification de port.

| Partie | État |
|---|---|
| Agent : réglages de surveillance, ventilateurs, ZFS, RAID logiciel, détection | **fait** (fichiers d'exemple ; aucun vrai capteur, pool ou grappe ici) |
| Serveur : choix dans la configuration typée, anciens agents protégés, 3 règles | **fait** |
| Page machine : bloc « À surveiller », bandeau | **fait** |
| Vue d'ensemble : barres, tri, filtre, colonnes, alertes, « à valider » | **fait** |
| Documentation (`docs/interface-web.md` § 10), SPEC § 19 | **fait** |

Mesures (machine de développement, 4 cœurs) :

| Mesure | Résultat | Objectif |
|---|---|---|
| Agent, détection seule | 0,13 µs par passage (60 s), 0 allocation | < 1 % d'un cœur ✅ |
| Agent, tout activé | 21 µs par passage, 20 allocations | idem ✅ |
| Agent, écritures disque | aucune | ✅ |
| Serveur, page machine et vue d'ensemble | 3 à 5 ms (5 machines) | — |
| Serveur, écritures disque | seulement à l'enregistrement d'un choix | ✅ |
| RAM de l'agent et du serveur | **non mesurée en conditions réelles** | à faire sur srv-test et le VPS |

Tests : `go vet` et `go test -race ./...` verts. `gosec` non lancé ici (pas
installé) : la CI le fera. Règles : 80 après import (77 avant, + 3).

À vérifier chez toi (commandes à coller, sorties à me renvoyer) :

```bash
# Sur un Proxmox : le fichier d'état des pools existe-t-il, lisible sans root ?
sudo -u mirador-agent sh -c 'for f in /proc/spl/kstat/zfs/*/state; do echo "$f : $(cat "$f")"; done'
# Ventilateurs et RAID logiciel vus par le noyau
ls /sys/class/hwmon/*/fan*_input 2>/dev/null; ls -d /sys/block/md*/md 2>/dev/null
```

Ajouté ensuite (12/11, SPEC § 19.8) : recherche rapide Ctrl+K, sous-titres
de 18 graphiques fournis, filtre des courbes, empreinte de la machine (token
lié à la machine, option éteinte par défaut, migration 0013). Essayé dans
Chromium sur le serveur de démonstration.

Ordre de mise à jour : **serveur d'abord**, puis les agents (un agent
récent marche avec un ancien serveur, mais sans ces réglages).

## Codes de secours et passkeys (12/11, SPEC § 20)

| Partie | État |
|---|---|
| Codes de secours : 10 codes à usage unique, connexion et nouvelle 2FA | **fait** |
| Passkeys : création, connexion (à la place du code 2FA), suppression | **fait** |
| Tests : unitaires, fuzzing, bout en bout, vrai navigateur (Chromium) | **fait** |
| Essai avec un vrai téléphone ou une vraie clé, derrière nginx | **à faire chez toi** |

- Aucune dépendance ajoutée ; migration 0012 ; `go vet` et
  `go test -race ./...` verts ; `gosec` à voir en CI.
- Coût : ~0,1 ms par connexion par passkey ; rien en mémoire hors un défi
  par session en cours.
- Réponse du 12/11 (« je veux les 2 ») : la passkey remplace le code 2FA
  après le mot de passe, **et** peut servir seule, sans mot de passe
  (l'appareil doit alors vérifier l'utilisateur ; réglage « Sécurité » pour
  l'interdire). Les deux essayés dans Chromium.
- À essayer sur le VPS : créer des codes de secours, créer une passkey
  depuis le téléphone, se déconnecter, se reconnecter des deux façons.

## Élément par élément, « à valider », Réglages (12/11, SPEC § 21)

| Partie | État |
|---|---|
| Agent : disques, interfaces, montages, certificats retirés un par un ; chemins de certificats depuis l'interface | **fait** |
| Assistant root : lecture des chemins venus du serveur, avec garde-fous (§ 21.3) | **fait, écart de sécurité validé le 12/11** (testé ici : lien, tube, clé privée, dossier interdit) |
| Serveur : capacité `elements`, anciens agents protégés | **fait** |
| Page machine : détail Système et Certificats | **fait** (vu dans Chromium, démonstration) |
| Signal « à valider » : menu, liste, en-tête | **fait** |
| Vue d'ensemble : tri État / À valider / Vu, filtre d'état | **fait** |
| Réglages : onglets et cartes depuis une seule liste | **fait** |

Mesures (SPEC § 21.4) : agent sans coût mesurable ; assistant root 0,3 ms
pour 20 certificats toutes les 15 min ; serveur 5,4 µs par machine pour le
bloc, compteur du menu calculé au plus une fois par minute. RAM réelle
toujours à mesurer sur srv-test et le VPS.

À vérifier chez toi après mise à jour (serveur d'abord, puis l'agent) :

```bash
# L'assistant root a-t-il lu les chemins ajoutés dans l'interface ? (erreurs éventuelles)
sudo cat /run/mirador-agent/root.json | python3 -m json.tool | grep -A3 -E '"erreurs"|"chemin"'
```

### Étape 6 : mesure de référence du collecteur actuel (13/11)

Alloy : 155 Mo résidents (179 Mo pour systemd), 0,86 % d'un cœur en
moyenne ; unpoller : 26 Mo. Référence ~180 Mo ; objectif de
`mirador-collector` : < 40 Mio (SPEC § 23.6).

Commandes utilisées (pour refaire la mesure plus tard) :

Sur le collecteur LAN (Alloy + unpoller), pour comparer avec
`mirador-collector` (SPEC § 23.3) :

```bash
systemctl show alloy -p MemoryCurrent -p CPUUsageNSec
ps -o rss=,etime=,cmd= -C alloy -C unpoller -C unifi-poller
free -m
```


## Modèles de surveillance (SPEC § 24, demande du 14/11, avant la suite de l'étape 6)

| Partie | État |
|---|---|
| A. Serveur, détection, interface (7 modèles fournis, machine et groupe, seuils par machine, règles importées remplacées, services attendus) | **fait**, testé (données simulées, interface) ; **validé le 16/11** |
| A bis. Plus simple (14/11) : mode administration 10 min, cases à cocher, application automatique, tableau modèles × groupes | **fait**, testé, captures du serveur de démonstration ; **validé le 16/11** |
| B. Catalogue de checks dans l'agent (HTTP, TCP, processus, fichier, dossier, DNS, ping) + 5 modèles (Serveur web, Sauvegarde, Ports TCP, Processus, Joignabilité) avec listes par groupe et par machine | **fait** (14/11), testé (serveurs et fichiers simulés, interface) ; **validé le 16/11** |
| C. Modèles personnels dans l'interface : créer, dupliquer un modèle livré, modifier, exporter / importer en JSON, supprimer (SPEC § 24.11) | **fait** (14/11), testé (base simulée, interface, rendu vérifié en capture) ; **validé le 16/11** |

Mesure partie C : 1 à 5 Ko par modèle personnel (200 au plus) gardés en
mémoire par le serveur, une requête de détection par minute et par modèle
qui en a une ; rien côté agent. Objectif serveur inchangé ✅.

Mesure partie B (banc d'essai, 40 checks) : 6,5 ms par passage toutes les
60 s (~0,01 % d'un cœur), 1,8 Mo de mémoire temporaire par passage, aucune
écriture disque. Objectif agent (< 30 Mio, < 1 % d'un cœur) : inchangé ✅.

## Design « A bis » et thème par utilisateur (SPEC § 25, 14/11)

| Partie | État |
|---|---|
| Maquettes : A épuré, B compact, C doux, D technique, A bis (menu noir) | faites ; choix : **A bis** |
| Thème Jour / Nuit / Auto par utilisateur, en bas du menu | **fait**, testé ; **validé le 16/11** |
| Design A bis (feuille de style, menu noir, pastille « mode ombre ») | **fait**, captures jour / nuit / menu replié ; **validé le 16/11** |

Mesure : une colonne en base, une requête par changement de thème, feuille
de style de même taille ; objectif serveur inchangé ✅.

## Aides allégées (SPEC § 26, 14/11, choix « A b d »)

| Partie | État |
|---|---|
| Maquettes A+B+D et C | faites ; choix : **A + B + D** |
| Bouton « Avec aides / Sans aides » par utilisateur | **fait**, testé ; **validé le 16/11** |
| 143 aides relues : 81 raccourcies (« En savoir plus » vers `docs/aide.md`), 3 retirées, avertissements gardés | **fait**, captures avant / après ; **validé le 16/11** |

Mesure : une colonne en base, une requête par clic ; objectif serveur
inchangé ✅.

## Retours du 14/11 au soir (SPEC § 27)

| Retour | État |
|---|---|
| Gestionnaire de mots de passe qui remplit « Mode administration » | **corrigé** (libellé et marques « à ignorer ») ; à vérifier chez toi |
| Mode administration perdu après déconnexion / reconnexion | **corrigé** : ouvert à la connexion |
| Modèles pas cochés sur les machines déjà en place | **corrigé** : cochés d'office (à enregistrer) + bouton « Les cocher sur ces machines » |
| Retirer un modèle doit aussi arrêter ses métriques | **fait** : décoché → alertes et relevés du modèle coupés pour la machine ; recoché → rallumés |
| Passkey Bitwarden sur iPhone | **confirmé** par toi le 15/11 ✅ |
| Règles manquantes dans les modèles | **fait** : 19 règles ajoutées (Docker, Linux, physique, certificats, ZFS, RAID), remplacent les règles importées sur les machines du modèle |
| Services suggérés absurdes (cochés d'office) | **corrigé** : actifs, propres au modèle, hors services de distribution, non cochés |
| Règles liées aux modèles (choix « 1. Oui, 2. auto ») | **fait** : règles sans seuil limitées au modèle ; Linux + pare-feu, trafic ; modèles NAS Synology, OPNsense, UniFi appliqués à la détection ; page Règles : retirer les règles importées qui ne servent plus |
| Règles de modèle gérées par le modèle seul | **fait** : remises à jour au démarrage (choix « désactivée » gardé) ; page Règles : désactiver seulement, modification et suppression renvoyées au modèle |
| Passkey Bitwarden sur iPhone : `NotAllowedError` | **corrigé** : demande « preferred », vérification de l'utilisateur contrôlée par le serveur |

## Pages Alertes et Audit (SPEC § 28, 15/11)

| Partie | État |
|---|---|
| Maquettes (recommandations) | validées (« Oui code ») |
| Alertes : tuiles, nouvelles, groupes, actions sur la ligne, mini-courbes, rechargement 30 s | **fait**, testé ; **validé le 16/11** |
| Audit : catégories, phrases, changements, jours, filtres, sensibles, CSV | **fait**, testé ; **validé le 16/11** |
| Historique : frise 24 h / 7 jours, règles les plus bruyantes | **fait**, testé ; **validé le 16/11** |
| Conditions « en attente » montrées comme des alertes | **corrigé** : bloc « En attente » à part, temps restant affiché |

Mesure : 30 requêtes de plage au plus par affichage de la page Alertes
(page ouverte seulement) ; objectif serveur inchangé ✅.

## Page d'une machine et graphiques (SPEC § 29, 15/11)

| Partie | État |
|---|---|
| Maquette (recommandations, ordre de la page) | validée |
| En ce moment, ordre, sommaire, périodes, 2 colonnes, vides regroupés, replis retenus | **fait**, testé ; **validé le 16/11** |
| Graphiques : légende française cliquable, aire, échelle, survol synchronisé, zoom, seuil du modèle | **fait** ; **validé le 16/11** |
| Accents des tableaux fournis | **fait** |

Mesure : 7 à 8 requêtes instantanées de plus par affichage d'une machine ;
objectif serveur inchangé ✅.

## Acquittement (SPEC § 30, 15/11)

| Partie | État |
|---|---|
| État « acquittée » lu en base (défaut : l'alerte semblait ne pas changer) | **corrigé** |
| Durée 4 h / 24 h / jusqu'à la fin, rappel à l'échéance | **fait**, testé ; **validé le 16/11** |
| Bloc « Prises en charge », par qui, Reprendre | **fait**, testé ; **validé le 16/11** |
| Escalade vers le canal de secours (coupée par défaut) | **fait**, testé (aiguillage) ; envoi réel à vérifier |

## Métriques et graphiques (SPEC § 31, 15/11)

| Partie | État |
|---|---|
| Livraison 1 : alertes et événements sur les courbes, âge des données, « plein dans X j » | **fait**, testé ; **validé le 16/11** |
| Livraison 2 : semaine dernière, plein écran, empilé, export, zoom dans l'adresse | **fait**, testé ; **validé le 16/11** |
| Livraison 3 : plus gourmands (conteneurs), carte de chaleur 24 h, écran mural | **fait**, testé ; **validé le 16/11** (processus non relevés par l'agent) |

Mesure (livraison 1) : prévision des disques **44 ms et 28 Mio passagers**
pour 50 systèmes de fichiers sur 7 jours, une fois par 10 min (cache) ;
annotations : 3 petites requêtes par page machine, gardées 30 s. Pas de
mémoire permanente notable (caches bornés à 500 et 100 entrées).
Livraison 2 : « −7 j » double la requête d'une courbe, seulement au clic ;
2 courbes empilées de plus par page machine ; le reste dans le navigateur.
Livraison 3 : carte de chaleur **46 ms et 26 Mio passagers** pour
50 machines, une fois par 5 min ; plus gourmands : 3 petites requêtes par
page machine.

## Certificats : réglage général et avancement (SPEC § 32, 15/11)

| Partie | État |
|---|---|
| Réglages › Certificats (compte DNS commun, liste des collecteurs, Renouveler) | **fait**, testé ; **validé le 16/11** |
| Avancement pas à pas (6 pas, étape Let's Encrypt en cours, écoute confirmée par les mesures) | **fait**, testé ; **validé le 16/11** |
| `--nom` dans la commande d'installation | **fait**, testé |

Coût : une écriture SQLite par étape (6 par certificat, tous les 60 jours).

## Page Logs refaite (SPEC § 33, 16/11)

| Partie | État |
|---|---|
| Filtres rangés, pastilles, niveau « et plus grave », exclusion (moteur) | **fait**, testé ; **validé le 16/11** |
| Histogramme + zoom, lignes compactes, surlignage, détail au clic | **fait**, testé ; **validé le 16/11** |
| Messages regroupés, contexte « Voir autour », mode direct, export, recherches enregistrées | **fait**, testé ; **validé le 16/11** |

Mesure : 44 ms et 4 Mio passagers pour analyser 2 000 lignes ; mode direct :
une petite recherche toutes les 5 s par onglet actif (30 min au plus).

## Audit du 16/11 : sécurité, graphique, téléphone, PWA (SPEC § 34)

Branche `claude/wonderful-goodall-aaqrgl`. Aucune faille critique ni haute.

| Partie | État |
|---|---|
| Connexion : verrou de compte (table des comptes à part), 10 défis passkey par adresse | **fait**, testé ; **validé le 16/11** |
| Console : codes 2FA manquants, import « securite », secrets liés à l'adresse, rôle avant le corps, masquage des secrets | **fait**, testé ; **validé le 16/11** |
| Machine muette : plus de `ServiceDuModeleAbsent`, alertes inhibées dans un bloc replié | **fait**, testé ; à vérifier sur le VPS |
| Graphique : logo de la connexion, 12 px au moins, accords, légende et aide des courbes | **fait**, vu dans Chromium ; **validé le 16/11** |
| Application installable : manifeste, icônes, encoche (sans service worker) | **fait** ; à essayer sur ton téléphone |
| Téléphone : barre du bas, en-tête compact, cartes, courbes à l'affichage | **fait**, vu en écran d'iPhone 13 simulé ; **validé le 16/11** |
| Connexion depuis un lien : page demandée gardée, page relais, passkey en premier | **fait**, vérifié dans Chromium ; **validé le 16/11** |
| Notifications push et pastille de l'icône (SPEC § 35, demande du 16/11) | **fait**, testé ; **validé le 16/11** |
| Option : page hors ligne | **non faite** (pas demandée) |

Mesures (Chromium, serveur de démonstration, machine de développement) :

| Mesure | Avant | Après | Objectif |
|---|---|---|---|
| Courbes demandées à l'ouverture d'une page machine (13 courbes), écran 1440 × 900 | 13 | **4** | moins de requêtes ✅ |
| Idem sur téléphone (avant défilement) | 13 | **0** | ✅ |
| Largeur de la page machine sur un écran de 390 px | 520 px (débord) | **390 px** | ✅ |
| Champs de saisie sur téléphone | 14 px, 36 px de haut | **16 px, 44 px** | ✅ |
| Mémoire du serveur | — | + 1 Mo au pire (table des noms inconnus, bornée) | < 256 Mio ✅ |
| Écritures disque | — | aucune en plus | ✅ |
| Binaire du serveur | — | + ~60 Ko (icônes, styles, scripts) | — |

Notifications push (SPEC § 35) : **0,15 ms et 17 Ko passagers par appareil
et par notification** (mesuré), une requête HTTPS sortante par appareil,
rien de permanent en mémoire, aucune dépendance ajoutée. Vérifié : vecteur
de la RFC 8291, déchiffrement par une autre bibliothèque, Chromium,
**envoi réel accepté par le service de push de Google**. Non vérifié ici :
l'arrivée sur un vrai téléphone et la pastille.

CI du 16/11 : `gosec` signalait une « redirection ouverte » sur le retour
à la page demandée (faux positif : chemin local vérifié) ; revérifié juste
avant la redirection et annoté. `gosec` relancé ici : 0 alerte.

RAM et CPU réels du serveur : **non remesurés** (rien n'est ajouté en
continu) ; à confirmer sur le VPS avec `docker stats` après la mise à jour.

Tests : `go vet`, `go test ./...` et `gosec` (0 alerte) verts ici.
`govulncheck` : la CI le fera.

À vérifier chez toi après la mise à jour du serveur :

- la page Alertes d'une machine muette ne montre plus que `AgentMuet` (les
  `ServiceDuModeleAbsent` en cours se ferment en ~5 min) ;
- installer l'application sur le téléphone, ouvrir un lien d'alerte reçu
  par Telegram ;
- désactiver une règle hors mode administration : la boîte demande le code.
- notifications : Réglages › Notifications › Application (Actif, Copie),
  puis « Mon compte » sur le téléphone › Activer › notification d'essai ;
  vérifier la pastille sur l'icône. Le serveur doit pouvoir sortir en HTTPS
  vers les services de push (`docs/aide.md`, « Notifications : application »).

Seconde passe (lecture ciblée, pas un audit complet) sur l'ingestion,
l'enrôlement, les mises à jour et l'assistant root : rien d'exploitable
trouvé ; un durcissement possible noté dans SPEC § 34.

## Page Machines plus claire (SPEC § 36, 16/11)

Branche `claude/vibrant-meitner-a0xe1m`. Choix : B (liste par site, filtres)
+ C (ajout guidé, page à part) + les deux pastilles.

| Partie | État |
|---|---|
| Liste par site / groupe / liste, filtres et recherche dans l'adresse, problèmes en premier, équipements sous leur collecteur | **fait**, testé ; **validé le 16/11** |
| « À approuver » : une ligne par machine, 5 puis « Voir les N autres », pastilles « nom à changer ? » et « adresse inconnue » | **fait**, testé ; **validé le 16/11** |
| Page `/machines/ajouter` en 4 étapes, bouton Copier, noms réservés | **fait**, testé ; **validé le 16/11** |
| Bug : `<body data-alertes>` cassait mirador.js (cartes téléphone, tri, Copier) | **corrigé**, test de non-régression |
| Vu dans Chromium (écran large et iPhone 13 simulé) | **fait** |

Mesures (banc de test, 200 machines sur 8 sites, 20 en attente, HTTPS
local compris) :

| Page | Temps | HTML | Mémoire allouée (libérée ensuite) |
|---|---|---|---|
| `/machines` (par site) | 8 ms | 65 Ko | 2,4 Mo |
| `/machines?vue=liste&filtre=problemes&q=m1` | 4 ms | 28 Ko | 1,1 Mo |
| `/machines/ajouter` | 4 ms | 18 Ko | 0,7 Mo |

Rien en base, rien en mémoire entre deux pages, une requête SQL en plus.
Négligeable devant les objectifs du serveur (SPEC § 2).

### Suite du 16/11 (SPEC § 37)

| Partie | État |
|---|---|
| « Le parc sur 24 h » : tri par pic, 10 lignes puis « Voir les N autres », 100 au plus avec « + N non affichées », suit les filtres du tableau | **fait**, testé, vu dans Chromium (30 machines) ; **validé le 16/11** |
| Import d'une version : liste des 5 dernières versions de GitHub (flux Atom, gardé 10 min), champ « ou autre » | **fait**, testé avec un faux GitHub ; à vérifier sur le VPS |
| Écran mural : bloc « Prises en charge », « Rien à traiter » au lieu de « Tout va bien » | **fait**, testé, vu dans Chromium ; **validé le 16/11** |

Coût : carte du parc, aucune requête en plus ; liste des versions, une
requête HTTPS vers github.com au plus toutes les 10 min (quelques dizaines
de Ko), seulement à l'ouverture de la page par un admin ; écran mural, rien
de plus (les alertes prises en charge étaient déjà lues).

### Réglages, Utilisateurs, Sécurité (SPEC § 38, 16/11)

| Partie | État |
|---|---|
| Raccourcis « Logs » et « Flux bloqués » retirés de Tableaux | **fait**, testé |
| Bloc « Général » rangé : mode en haut, adresse et fuseau dans Interface, dépendances dans Silences | **fait**, testé (formulaire renvoyé tel quel : rien n'est perdu) ; **validé le 16/11** |
| Notifications : cartes de canaux, résumé, barre d'enregistrement en bas | **fait**, testé, vu dans Chromium (écran large et téléphone) ; **validé le 16/11** |
| Accueil des Réglages : état du moment sur chaque carte | **fait**, testé, vu ; **validé le 16/11** |
| Utilisateurs : pastilles, boutons par action, création sur une ligne | **fait**, testé, vu ; **validé le 16/11** |
| Sécurité : bilan, 3 cartes, durées avec unité, « Fermer toutes les autres » | **fait**, testé, vu ; **validé le 16/11** |

Coût : affichage seulement (quelques lectures en base à l'ouverture des
pages) ; rien de collecté ni gardé en mémoire.

## Idées reprises de New Relic (18/11)

Demande du 18/11 : idées 1 à 6 à faire, maquettes validées ; idée 7
(motifs de logs) à mesurer avant de décider.

### Idée 1 — Si les données disparaissent (SPEC § 46) : fait, validé le 23/12

- Réglage par règle : garder (défaut), fermer, ouvrir ; pastille
  « Données absentes depuis… » ; ligne dans le message.
- Tests : `TestAbsenceDeDonnees` (garder 10 min à 3 h puis retour, fermer,
  machine supprimée, ouvrir après le délai sans doublon, machine qui
  répond sans alerte).
- Coût : aucune requête de plus sauf pour les règles « ouvrir ».

### Idée 2 — Suivi des changements (SPEC § 47) : fait, validé le 23/12

- Agent : paquets installés lus dans dpkg.log (`apt_package_installed`),
  image des conteneurs (`node_docker_container_info`) ; liste « à mettre
  à jour » recalculée 2 min après une installation. **Agent à mettre à
  jour** pour les paquets et les images.
- Serveur : comparaison chaque minute (paquets, redémarrage + noyau,
  agent, conteneur recréé ou redémarré à la main), table `changements`
  (90 jours, migration 0027).
- Fiche machine : bloc « Changements » (7 jours, audit compris) ; traits
  sur les courbes ; ligne « 🔧 12m avant : … » dans le message d'alerte.
- Tests : `TestJournalDpkg` (lecture, ajout, rotation, 48 h),
  `TestDetecteur` (premier tour muet, nuit de mises à jour complète,
  plantage ignoré, regroupement des paquets, redémarrage du serveur sans
  doublon), `TestChangementEtAbsenceDansLeMessage`.
- Coût : agent, un stat() par minute ; serveur, 7 requêtes instantanées
  par minute.

### Idée 3 — Sondes de services (SPEC § 48) : fait, validé le 23/12

- HTTP(S), TCP, ping, DNS ; depuis un collecteur (LAN) ou le serveur
  (extérieur, adresses privées refusées) ; page Supervision › Sondes ;
  règles SondeEnEchec et SondeLente.
- **Collecteur à mettre à jour** pour les sondes du LAN.
- Tests : `internal/sondes` (validation, HTTP code/contenu/lente/refus,
  TCP, DNS avec un faux serveur, ping sauté ici faute de droit),
  `TestSondesCollecteur` (liste, part du collecteur, collecteur ancien,
  audit), `TestLotSonde`, `TestPageSondes`.
- Coût : un essai par sonde et par minute ; 4 à 5 séries par sonde.

### Idée 4 — Disponibilité (SPEC § 49) : fait, validé le 23/12

- Alertes › Disponibilité : machines et sondes, 30 j / 90 j / ce mois-ci,
  objectifs réglables (99,5 % par défaut), maintenances retirées.
- Tests : `TestIntervallesDispo`, `TestPageDisponibilite` (panne de 2 h
  dont 1 h en maintenance, objectif 99,9 % dépassé de 16 min).
- Coût : aucune nouvelle donnée ; deux requêtes SQL à l'ouverture.

### Idée 6 — Services (SPEC § 50) : fait, validé le 23/12

- Supervision › Services : regroupements machines / conteneurs / sondes,
  éléments clés, état, disponibilité 30 j ; série
  `mirador_service_etat` et règles ServiceEnPanne / ServiceDegrade.
- Tests : `TestLignes`, `TestCalculer` (5 services : panne, dégradé, OK,
  élément inconnu), `TestPageServices` (création, état, renommage,
  refus, suppression). Le test a trouvé un défaut de format des
  pourcentages (« 100 » affiché « 10 ») : corrigé, aussi sur la page
  Disponibilité.
- Coût : 5 requêtes par minute au plus, une série par service.

### Idée 5 — Ruche (SPEC § 51) : fait, validé le 23/12

- Onglet Résumé / Ruche de la vue d'ensemble (choix B du 18/11), choix
  retenu par le navigateur ; filtres Machines, Conteneurs, Sondes, Tout.
- Tests : `TestRuche` (résumé par défaut, ruche des machines et des
  conteneurs, fragment « tout »), vérifié dans Chromium (ordinateur et
  téléphone, onglet retenu).

### Idée 7 — Motifs de logs (SPEC § 52) : fait, validé le 23/12

- Onglet « Messages regroupés » amélioré : mots qui changent fusionnés
  (MOT), colonnes Évolution et Vu la 1re fois, « nouveau », tri
  « Nouveaux d'abord » ; registre des motifs alimenté à l'ingestion.
- Mesure dans le serveur : 7 µs par ligne (25 µs avant optimisation),
  ≈ 0,01 % d'un cœur au débit actuel ; 4 Mo au plus.
- Tests : `TestRegroupeur`, `TestRegistre` (relu après redémarrage,
  nouveau, apprentissage), `TestRegistrePlafond`, `TestRegrouper`,
  `TestRegrouperMotifs`.
- Mesure d'avant la décision (prototype) :

- Regroupement façon Drain, écrit pour la mesure : nombres, adresses et
  identifiants remplacés par ‹n›, mots qui changent par ‹*›.
- Jeu réaliste d'une journée (1,4 million de lignes, profil du § 1 :
  traefik, Home Assistant, zigbee2mqtt, Nextcloud, journal, sshd, dnsmasq…) :
  - **1,2 µs par ligne** (1,7 s pour la journée entière) ;
  - 33 motifs, lisibles (« Invalid user ‹*› from ‹n› port ‹n› »,
    « DHCPACK(eth‹n›) ‹n› ‹n› ‹*› ») ;
  - pire cas (lignes toutes différentes, 5 000 motifs, éviction
    continue) : 0,8 à 3,9 µs par ligne.
- Au débit actuel (16 lignes/s) : **≈ 0,002 % d'un cœur** ; à 500 lignes/s :
  0,06 % (0,2 % au pire).
- Mémoire : **4,2 Mo** au plus (5 000 motifs, plafond), 192 octets
  passagers par ligne.
- Disque : compteurs par heure gardés en base toutes les 5 min (quelques
  centaines de lignes), négligeable.
- Conclusion : coût faible, **faisable**. Décision à prendre par
  l'utilisateur.

## Tâches : prochaine exécution et « Voir l'erreur » (SPEC § 92, § 93, 20/11) : fait, validé le 23/12

- Colonne « Prochaine » (annoncée ou estimée).
- Bouton « Voir l'erreur » : journal du service ou du conteneur autour de
  l'échec, erreurs des sauvegardes Proxmox, message des signaux curl.
- À faire chez l'utilisateur : agent à jour sur les nœuds Proxmox
  (assistant root format 6) pour les lignes « ERROR » des sauvegardes.

## Sondes allégées, tâches : nom affiché et détail Proxmox (SPEC § 89, 20/11) : fait, validé le 23/12

- Sondes : colonne « Cible » en pastilles, jours restants du certificat.
- Tâches : nom affiché ; sauvegardes vzdump : VM (OK / échec, durée,
  taille), stockage, planning Proxmox, « Échec partiel ».
- Mesures : un journal vzdump (256 Kio au plus) lu par passage de
  l'assistant root ; ~5 séries par VM sauvegardée.
- À faire chez l'utilisateur : mettre l'agent à jour sur les nœuds Proxmox
  (assistant root format 5).
- Corrigé aussi (§ 90) : « Context canceled » sur les tableaux.

## Tâches planifiées : description et page machine (SPEC § 88, 20/11) : fait, validé le 23/12

- Description en clair de chaque tâche (vzdump, PBS, timers…) ; résumé
  dans l'onglet Vue d'ensemble de la machine, pastille sur Activité.

## Sondes : machine liée visible (20/11, retour) : fait, validé le 23/12

- Colonne « Machine » dans la liste des sondes ; machine en haut de la
  fiche de la sonde et dans ses liens ; champ « Machine liée » à l'ajout
  manuel et dans « Modifier la sonde » (on peut la changer ou la retirer) ;
  « Essai fait depuis » (serveur ou collecteur) en haut de la fiche.

## Téléphone : barre du haut à la iOS (SPEC § 86, 20/11) : fait, validé le 23/12

- Grand titre en haut de page, verre dépoli et titre centré au défilement,
  barre d'état et menu « Plus » aux couleurs de la page ; ordinateur inchangé.

## Téléphone « Verre noir » (SPEC § 85, 20/11) : fait, validé le 23/12

- En-tête noir qui reste en haut, barre du bas flottante et arrondie,
  « Accueil » au lieu de « Vue d'ensemble » ; ordinateur inchangé.

## Page de statut publique (SPEC § 84, 20/11) : fait, validé le 23/12

- Réglages › Interface : adresse secrète `/statut/<jeton>`, applications
  choisies, 90 jours de disponibilité, incidents ; sans compte, sans
  script ni cookie ; jamais de machine, d'IP ni de log.
- Mesures : rien tant que la page n'est pas ouverte ; une lecture SQL et
  une requête de métriques par affichage.
- Non fait : note d'incident publiée à la main.

## Vue d'ensemble réorganisable (SPEC § 83, 20/11) : fait, validé le 23/12

- « Modifier la vue » : déplacer ou masquer les tuiles et les blocs ; une
  disposition pour l'ordinateur, une pour le téléphone, avec le compte.
- Mesures : rien de mesurable en plus (une lecture du compte déjà chargé).

## Modèles des messages (SPEC § 82, 20/11) : fait, validé le 23/12

- Réglages › Notifications › Modèles : titre et texte par type de message
  et par canal, aperçu par canal, essai, retour au défaut.
- Messages par défaut : libellés lisibles des règles (« CPU élevé »).
- Mesures : rien en plus sans modèle ; avec modèle, 27 µs et 17 Kio
  alloués par message envoyé (banc d'essai).
- Non fait : e-mail en HTML.

## Petits ajouts repris de Checkmate (SPEC § 81, 20/11) : fait, validé le 23/12

- Maintenances : chaque jour / semaine / mois, prochaine fenêtre affichée,
  cible `site:NOM` (tout un site, équipements du collecteur compris).
- Sondes HTTP : champ JSON attendu ; alerte N jours avant l'expiration du
  certificat du site.
- Canal Webhook : JSON mirador, Discord, Gotify, Matrix, Slack / Mattermost.
- Tâches planifiées : entrée de menu à part + bloc sur la page machine.
- Mesures : rien de mesurable en plus (une requête SQL au rechargement de
  la sourdine ; JSON décodé seulement si demandé ; un appel HTTP par
  message webhook).

## Tâches planifiées (SPEC § 80, 20/11) : fait, validé le 23/12

- Page Sondes › Tâches planifiées : l'agent voit seul les timers systemd,
  les conteneurs Docker ponctuels et les sauvegardes Proxmox VE / PBS ;
  le reste se signale par `curl` sur une adresse secrète.
- Alertes « en échec » et « en retard », avertissement ou critique.
- Mesures : 1,3 ms par lecture du journal Proxmox (toutes les 15 min) ;
  2 appels D-Bus par timer toutes les 5 min ; négligeable côté serveur.
- Sur Proxmox, l'assistant root passe au format 4 : il se met à jour avec
  l'agent (mises à jour automatiques) ou par la commande habituelle.

## Menu réorganisable (SPEC § 79, 20/11) : fait, validé le 23/12

- « Modifier le menu » : ordre, entrées masquées, 4 raccourcis du bas ;
  un menu pour l'ordinateur, un pour le téléphone, gardés avec le compte.

## Appareils de confiance (SPEC § 78, 20/11) : fait, validé le 23/12

- « Rester connecté sur cet appareil » (coché d'office en PWA) : 30 j au
  plus, 7 j sans usage, survit aux redémarrages ; liste et « Oublier » dans
  Sécurité ; actions sensibles toujours avec la 2FA.

## Logs plus lisibles (SPEC § 77, 20/11) : fait, validé le 23/12

- Trait et pastille pour erreurs et avertissements, machine + origine,
  IP et mots d'échec colorés, lignes semblables repliées, filtres d'un clic.

## Courbe d'une alerte et températures de la machine (SPEC § 76, 19/11) : fait, validé le 23/12

- Page d'une alerte : vraie courbe (axes, °C, seuil du modèle en pointillé).
- Page machine : rangée « Températures » (capteurs, disques SMART).

## Six améliorations d'affichage (SPEC § 75, 19/11) : fait, validé le 23/12

- Courbes vides, onglets sur une ligne, aides repliées, audit lisible,
  zones tactiles, menu en icônes sur tablette.

## Audit d'affichage de toute l'interface (SPEC § 74, 19/11) : fait, validé le 23/12

- 300 captures (ordinateur, tablette, téléphone PWA, clair et sombre) :
  13 pages plus larges que l'écran avant, aucune après.
- Tableaux sur tablette et téléphone, frise des incidents, thème sombre,
  libellés bruts : corrigés.

## Noms d'alertes lisibles ; CI plus rapide (SPEC § 73, 19/11) : fait, validé le 23/12

- « MiseAJourAgentEchouee » s'affiche « Mise à jour de l'agent échouée »
  (nom technique en infobulle). Coût : quelques µs par ligne affichée.
- CI : fuzzing en 2 tâches parallèles, ~6 min 45 → ~4 min.

## Dernières alertes de chaque élément (SPEC § 72, 19/11) : fait, validé le 23/12

- Machines (onglet Activité), sondes, applications, conteneurs : 10
  dernières alertes avec le retour à la normale.
- Colonne « Mises à jour » : se cache maintenant quand on la décoche.

## Colonnes Site et Type du parc (SPEC § 71, 19/11) : fait, validé le 23/12

- Triables, dans « Colonnes » ; montrées d'office s'il y a plusieurs sites
  ou plusieurs types.

## Ajouter une sonde depuis la page Sondes ; majuscules (SPEC § 69, 19/11) : fait, validé le 23/12

- « + Ajouter une sonde » en haut : « Depuis une machine » (même bloc que la
  page machine) ou « À la main ».
- Majuscules : pastilles et sortes d'éléments.
- Couleurs de la page Sondes (SPEC § 70) : tuiles comme la page Alertes,
  pastilles de type, trait par ligne, disponibilité colorée.

## Liens des fiches filtrés sur l'élément (SPEC § 68, 19/11) : fait, validé le 23/12

- Fiches sonde, application, conteneur : Alertes, Incidents, Événements,
  Disponibilité, page de la liste… filtrés sur l'élément, bandeau
  « Filtré sur … · tout voir ».

## Ping refusé sur le collecteur, code HTTP affiché (SPEC § 67, 19/11) : fait, validé le 23/12

- « ping impossible sans droits » : plage `net.ipv4.ping_group_range` vide
  sur le collecteur (LXC). Le script d'installation l'élargit au groupe du
  collecteur et l'unité la réapplique au démarrage. Collecteur déjà
  installé : commandes données à l'utilisateur.
- Sondes HTTP(S) : « OK · 200 · 5 ms ».

## Page d'une machine en onglets (SPEC § 66, 19/11) : fait, validé le 23/12

- Vue d'ensemble · Activité · Sondes et liens · Réglages (Collecte pour un
  collecteur) ; alertes toujours en haut ; pastilles sur les onglets ;
  onglet retenu et dans l'adresse. Vérifié dans Chromium (ordinateur et
  téléphone), sans erreur JS.

## « Services » renommés « Applications » (SPEC § 65, 19/11) : fait, validé le 23/12

- Menu, page, fiches, Ctrl+K, incidents ; anciennes adresses redirigées.
- Règles ApplicationEnPanne / ApplicationDegradee (renommées au démarrage du
  serveur, réglages gardés).
- À vérifier après mise à jour du serveur : Alertes › Règles, plus de
  ServiceEnPanne, ApplicationEnPanne avec la note « § 65 ».

## Modifier et renommer une sonde (SPEC § 64, 19/11) : fait, validé le 23/12

- Fiche de la sonde › « Modifier la sonde » (lien « Modifier » sur la page
  Sondes et dans le bloc Sondes de la machine) : cible HTTPS vers le nom du
  site, renommage (suivi par les services et les étiquettes).
- Bloc Sondes de la machine : décocher une sonde ou un ping déjà créé puis
  « Enregistrer » le retire.

## Code 2FA de la boîte « Action protégée » et Bitwarden (19/11) : corrigé, validé le 23/12

- Bitwarden ne proposait pas le code dans la boîte (champ sans nom ni id,
  contrairement à la page de connexion). Champ maintenant `id="totp-boite"`,
  `name="totp"`, `autocomplete="one-time-code"`, et compte `name="username"`.
- À vérifier : clic sur une action protégée, l'icône Bitwarden propose le
  code dans le champ.

## Bloc « Changements » compact (SPEC § 63, 19/11) : fait, validé le 23/12

- 5 lignes montrées, le reste replié ; identiques du même jour regroupés
  (×N) ; détail long coupé ; une ligne d'explication.

## « cet appareil » affiché sur tous les appareils (19/11) : corrigé, validé le 23/12

- Mon compte › Notifications : la pastille « cet appareil » s'affichait sur
  l'iPhone en étant sur le PC. Cause : `.pastille { display: inline-flex }`
  l'emportait sur l'attribut `hidden`. Correction : `[hidden] { display:
  none !important; }` pour toute la console (vérifié dans Chromium).

## Adresses à pinguer, plusieurs pings, battement immédiat (SPEC § 62, 19/11) : fait, validé le 23/12

- Adresse à pinguer vide : l'agent ne pouvait pas lire ses interfaces
  (netlink interdit par le service durci). Lues maintenant dans `/proc`.
- Page machine › Sondes › Ping : adresses de l'agent en cases à cocher
  (route par défaut en premier), « Autres adresses », un ping par adresse.
- La mise à jour forcée marchait (pbs1 en 0.3.8 en 10 s) ; la
  page tardait : le serveur écrit maintenant tout de suite un battement qui
  change quelque chose (nouvelle version, redémarrage).
- À faire chez l'utilisateur : nouvelle version de l'agent (tag) pour les
  adresses ; serveur pour le reste.

## Alerte « mise à jour échouée » sur un HTTP 502 (SPEC § 61, 19/11) : corrigé, validé le 23/12

- Vu sur pbs1 (déjà en 0.3.7) : la vérification de version a reçu
  un 502 du proxy (serveur indisponible un instant), signalée à tort comme
  un échec de mise à jour. L'alerte se ferme seule au prochain essai
  (15 min).
- Corrigé : l'agent ne signale une vérification impossible qu'après 6 h ;
  la règle attend 30 min (règle déjà en base corrigée au démarrage).
- Vérification : après mise à jour du serveur, page Alertes › Règles ›
  MiseAJourAgentEchouee : « pendant 30m » et la note « § 61 ».

## Sondes depuis la page machine (SPEC § 60, 19/11) : fait, validé le 23/12

- Agent : adresses IP et ports ouverts (lus dans `/proc/net/tcp`), protocole
  détecté une fois par port (HTTPS, HTTP, SSH, TCP).
- Page machine › **Sondes** : « Activer le ping » depuis le collecteur du
  site (ou le site choisi si la machine n'en a pas), sondes proposées
  cochées d'office (HTTPS, HTTP, SSH), ajoutées en un clic.
- Mesures : agent 0,28 ms et 300 Kio passagers toutes les 5 min (40 ports,
  2 000 connexions) ; serveur : 2 requêtes de plus à l'ouverture de la page
  machine. Objectifs tenus.
- À faire chez l'utilisateur : mettre à jour les agents (adresses et ports)
  et le serveur ; les collecteurs n'ont pas besoin de changer.
- Vérification proposée : page d'une machine du site du collecteur ›
  Sondes : le collecteur est choisi d'office, les ports apparaissent
  quelques minutes après la mise à jour de l'agent.

## Design et architecture repris de New Relic (18/11, SPEC § 53 à 59)

Demande du 18/11 : « fais tout ». Ordre : journal d'événements, incident,
registre des éléments, fiches, période commune, Ctrl+K, étiquettes.

- § 53 Journal d'événements : fait (`TestEvenements`).
- § 54 Incidents : fait (`TestIncidents` : regroupement par service et par
  site, alerte isolée, frise avec le changement d'avant, note, lien depuis
  l'alerte, note dans le journal).
- § 55 Registre des éléments, § 56 fiches, § 59 étiquettes : faits
  (`TestElementsFichesEtiquettes`, `TestRuche` qui passe par le registre).
- § 57 Période commune et § 58 Ctrl+K : faits, vérifiés dans Chromium
  (période reprise par Logs et une autre machine, case « Comparer »
  retenue, favori, récents, Entrée sur une sonde → sa fiche ; aucune
  erreur JavaScript).

## AgentMuet au-delà de 24 h (SPEC § 45, 18/11)

- Défaut : la règle se fermait seule après 24 h sans données (`lag(...[1d])`).
- Correction : série interne `mirador_machine_derniere_metrique_timestamp_seconds`
  et expression en deux parties ; règle en base corrigée au démarrage.
- Tests : `TestAgentMuetAuDelaDe24h` (2 min à 70 h de silence : alerte
  continue, mêmes étiquettes ; machine qui répond : rien),
  `TestCorrigerRegles`, contrôle de bout en bout. `go test ./internal/...` OK.
- Mesures :
  - évaluation 3,3 à 3,6 ms contre 3,8 à 4,0 ms avant (20 machines) ;
  - une série et un point par minute par machine ; RAM : une entrée de
    16 octets par machine.

## Coupure d'internet du site (16/11, SPEC § 39 et § 40)

Coupure d'internet chez l'utilisateur du **16/11 10:30 au 18/11 10:11**
(environ 47 h 40, heure du retour donnée par l'utilisateur le 18/11).
La page Coupures affiche une fin au 17/11 10:30 (23 h 59) : fausse, due au
défaut d'AgentMuet (fermée seule 24 h après la dernière donnée, SPEC § 45).
Le bilan (0 % de relevés reçus, file vide) a donc été lu trop tôt.
L'historique de cette coupure reste faux ; les suivantes seront justes.
`ProxmoxMuet` absent chez l'utilisateur : rien à désactiver.

| Partie | État |
|---|---|
| Un seul message « Site X injoignable » quand toutes les machines d'un site se taisent, un seul au retour ; bandeau sur l'accueil et Alertes | **fait**, testé (simulation : 3 machines, retour échelonné) ; validé le 23/12 |
| Page Alertes › Coupures : coupures retrouvées dans l'historique, bilan par machine (relevés rattrapés, file d'attente, lots jetés, autonomie du tampon) | **fait**, testé (métriques simulées) ; à valider sur la coupure du 16/11 |
| Guide de l'étape 7 (`docs/migration/bascule-finale.md`) | **écrit** ; validé le 23/12 |
| SPEC § 18.27 : titre remis à jour (propositions traitées) | **fait** |

Mesures (banc d'essai) :

| Quoi | Mesure | Objectif serveur (SPEC § 7.1) |
|---|---|---|
| Calcul « site injoignable » (toutes les 5 s) | 57 µs pour 300 machines toutes en panne, 53 Ko alloués puis libérés (~0,001 % d'un cœur) | négligeable ✅ |
| Page des coupures | 3 à 9 ms, 18 Ko de HTML (2 machines, 5 h de relevés) ; 7 requêtes par machine, seulement à l'ouverture | négligeable ✅ |
| Base, disque | rien de nouveau en base ni sur disque ; une requête SQL de plus par minute | ✅ |

Au retour d'internet (à coller dans une nouvelle session) :
- heure de retour ;
- copie (ou capture) de Alertes › Coupures après la mise à jour du
  serveur : la coupure du 16/11 y apparaît (si les machines ont leur site) ;
- si la coupure dépasse ~19 h, des lots auront été jetés : la page le dira.

Vu sur la capture de la comparaison vmalert (SPEC § 39.3) : `ProxmoxMuet`
manquante chez mirador est normale (mirador ne reçoit pas le metric
server) : à désactiver dans Règles.

## Réessayer / forcer une mise à jour (SPEC § 44, 18/11)

| Partie | État |
|---|---|
| Fiche machine : bloc « Mise à jour » (raison de l'échec, bouton Réessayer / Mettre à jour maintenant), lien depuis la liste | **fait**, testé, vu dans Chromium ; validé le 23/12 |
| Serveur : fenêtre ignorée 24 h, agent réveillé, `reessai` envoyé seulement aux agents qui le comprennent | **fait**, testé |
| Agent : capacité `reessai`, échec oublié si la demande est plus récente, vérification réveillée par l'actualisation | **fait**, testé ; validé le 23/12 |
| Conteneurs : « — » et légende au lieu de « pas de test » | **fait**, vu |

Pour pbs1 (agent 0.3.1, trop ancien pour `reessai`) : une fois
sur la machine `sudo rm /var/lib/mirador-agent/bin/echec.json`, puis
« Réessayer la mise à jour » sur sa fiche.

Coût : une colonne en base, une lecture par demande de mise à jour de
l'agent (toutes les 15 min par machine) ; rien d'autre.

## Pages de connexion refaites (SPEC § 43, 17/11)

| Partie | État |
|---|---|
| Style « Nuit » (choix A parmi 4 maquettes) : carte centrée sur fond bleu nuit, toujours sombre | **fait**, vu dans Chromium (écran large, iPhone 13) ; validé le 23/12 |
| Code 2FA, code de secours, création de la 2FA, premier administrateur : même cadre | **fait**, connexion complète testée (mot de passe faux, puis bon mot de passe et code) ; validé le 23/12 |

Coût : CSS et SVG en ligne seulement, aucun script ni image.

## Conteneurs, Services, Paquets, détail au clic (SPEC § 42, 17/11)

Idées de Beszel, maquettes validées le 17/11 ; « fais tout et le détail au clic ».

| Partie | État |
|---|---|
| Page Conteneurs (menu, compteur, Ctrl K, lien depuis la machine, filtres, tri, Logs) | **fait**, testé, vu dans Chromium (écran large et téléphone) ; validé le 23/12 |
| Bloc Services (replié, ouvert d'office si échec, onglets, Logs) | **fait**, testé, vu ; validé le 23/12 |
| Bloc Paquets (agent : liste de 200 au plus ; serveur : bloc replié) | **fait**, testé, vu ; validé le 23/12 |
| Panneau de détail (CPU par cœur, mémoire, disques, réseau) | **fait**, testé, vu (Échap, onglets, téléphone) ; validé le 23/12 |
| Même flèche › / ⌄ sur tous les blocs repliables | **fait** |

Mesures (banc, 10 machines, 200 conteneurs) : page Conteneurs 86 ms et
4,3 Mo temporaires ; page machine 26 ms ; panneau CPU 5 ms. Agent : une
série de plus par conteneur en marche, une par paquet en attente (200 au
plus). Négligeable devant les objectifs ✅.

À faire de ton côté : mettre à jour serveur **et agents** (liste des
paquets, « Depuis » des conteneurs).

## Derniers logs dans les messages (SPEC § 41, 17/11)

Idée reprise de Beszel (idée seulement). Choix du 17/11 : « fais le 1 uniquement ».

| Partie | État |
|---|---|
| Service en échec, conteneur, OOM du noyau : 5 dernières lignes de logs dans le message (alertes nouvelles) | **fait**, testé (faux stockage et vrai stockage des logs) ; validé le 23/12 |
| Case dans Réglages › Notifications (cochée par défaut) | **fait**, testé |

Mesure (banc, 24 h de logs, 200 000 lignes, 10 machines) : **1,5 ms** et
1,5 Mo de mémoire temporaire par recherche ; au plus 3 recherches par
message, abandonnées après 3 s. Rien en base. Négligeable devant les
objectifs du serveur ✅.

## Étape 6 — avancement (SPEC § 23)

Étape 5 **validée le 13/11**.

| Partie | État |
|---|---|
| 1a. Proxmox dans l'agent : invités lus dans les cgroups, liste et noms par l'assistant root ; disques des VM (volumes ZFS/LVM, ou assistant root au rythme réglé pour les qcow2) | **fait**, chemins vérifiés sur un nœud Proxmox 9.2 ; agent à installer sur le nœud |
| 1b. Tableau « Proxmox VE » et 3 règles fournies | **fait** ; 13/11 : agent 0.2.23 sur un nœud Proxmox 9.2, assistant au format 3, invités nommés dans le tableau ; disque des VM qcow2 et mesure 24 h à confirmer |
| 2. Entrée InfluxDB (OPNsense) | **fait** (14/11), testé + fuzzing ; à brancher sur OPNsense (`docs/administration-serveur.md`) |
| 3. `mirador-collector` : squelette, enrôlement (type au jeton), configuration, mise à jour signée par produit, équipements rattachés et contrôlés à l'arrivée, script d'installation | **fait** (14/11), testé (simulations, interface) ; à installer sur le LAN |
| 4. Syslog TLS (adresse privée, émetteurs filtrés avant le TLS, RFC 5425/5424/3164, fuzzing) + certificat ACME (Let's Encrypt, défi DNS fait par le serveur chez deSEC, Cloudflare, OVHcloud, Gandi, Infomaniak ou CSC, renouvellement, « Renouveler maintenant ») | **fait** (14/11), testé (TLS réel, faux ACME et faux fournisseurs DNS, interface) ; à brancher sur le LAN |
| 5. SNMP v3 (authPriv, OID figés, noms de snmp_exporter) et sondes de certificats ; mots de passe chiffrés en base | **fait** (14/11), testé (NAS simulé, TLS réel, interface) ; OID à vérifier sur le NAS |
| 6. Client UniFi natif (compte local ou clé API, certificat vérifié ou épinglé, noms d'unpoller) | **fait** (14/11), testé (contrôleur simulé : UniFi OS, logiciel, clé API) ; à brancher |
| 7. Mesures sur le LAN, comparaison avec Alloy, retrait d'Alloy et d'unpoller **sur validation** | à faire avec toi (`docs/migration/bascule-collecteur.md`) |

Première mesure sur le nœud Proxmox (13/11, 37 min après le démarrage, à
refaire sur 24 h) : agent **21 Mo** résidents (14 Mo de mémoire propre ; les
137 Mo de plus vus par systemd sont du cache de fichiers du journal, rendu
au besoin). Sur ce nœud, Alloy + smartctl_exporter : ~161 Mo (~7 fois plus).
Disques des VM qcow2 : lecture de /proc/<pid>/io refusée (groupe de
l'assistant) → 0.2.24 (groupe root) pas suffisant : QEMU protégé par le
noyau ; 0.2.25 : `CAP_SYS_PTRACE` pour l'assistant (choix du 13/11), script
relancé : **disques des VM qcow2 mesurés** (vérifié le 13/11).

Mesure partie 6 : 16 µs par site UniFi lu (hors réseau), 5 requêtes HTTPS
par minute ; unpoller (26 Mo) pourra être retiré.

Mesure partie 5 : 16 µs par relevé Synology (hors réseau), binaire du
collecteur 8,8 Mo.

À vérifier sur le NAS (lecture seule, depuis le collecteur, utilisateur SNMP
v3 créé dans DSM) : `snmpwalk -v3 -l authPriv -u UTILISATEUR -a SHA -A
'MOTDEPASSE' -x AES -X 'CLE' ADRESSE-NAS 1.3.6.1.4.1.6574.1` (les lignes
`…6574.1.7.1.0` et `…6574.1.7.2.0` = CPU et mémoire ; coller la sortie).

Mesure partie 4 (banc d'essai) : 7 µs par ligne syslog (lecture, masquage,
mise en lot) ; ~0,0005 % d'un cœur au rythme actuel, 0,35 % à 500 lignes/s ;
mémoire bornée (file de 1 000 lignes, lots de 512 Kio, envoi 4 Mio).

Mesure partie 3 (binaire réel, au repos, 40 s) : collecteur **12,5 Mo**
résidents (4,5 Mo de mémoire propre), < 10 ms de CPU, binaire 7,7 Mo.
Objectif collecteur (< 40 Mio, < 1 % d'un cœur) ✅ ; référence Alloy +
unpoller ≈ 180 Mo.

Mesure partie 1a (banc d'essai, 30 invités) : 0,83 ms par cycle de 30 s
(~0,003 % d'un cœur), ~68 Ko de mémoire temporaire par cycle, aucune
écriture disque. Objectif agent (< 30 Mio, < 1 % d'un cœur) : inchangé ✅.

## Éléments sur téléphone (SPEC § 94, 20/11)
- Onglets en pastilles, liens un par ligne, espace du compteur, filtre pleine largeur.
- Vérifié iPhone 13 (clair et sombre) : aucun débord à droite, aucune erreur JS.
- Coût : CSS seulement.

## Tâches planifiées : historique, anomalies, VM oubliées, PBS (SPEC § 95, 20/11)
- Historique des exécutions (frise des 10 dernières, durée habituelle).
- Anomalies : durée anormale, tourne trop longtemps, taille de sauvegarde en
  baisse ; règle `TacheAnormale`.
- VM et conteneurs sans sauvegarde planifiée (assistant root, format 7) ;
  règle `VMSansSauvegarde`.
- Détail des tâches Proxmox Backup Server (nettoyage, vérification, élagage,
  synchronisation).
- Page Tâches par machine, filtre « En problème » ; carte « Sauvegardes des
  dernières 24 h » sur la vue d'ensemble.
- Mesures : serveur 21 ms/min pour 50 tâches, 2 Mo de base au pire ; agent
  4 ms par journal PBS (toutes les 15 min). Objectifs tenus.
- Tests : historique, anomalies, journaux PBS, VM oubliées, bout en bout
  (règles : 178, dont 177 actives). Captures ordinateur et iPhone 13 vérifiées.
- À faire chez l'utilisateur : mettre à jour le serveur, puis l'agent des
  nœuds Proxmox et du PBS (assistant root format 7). Pour confirmer les
  formes de journaux PBS, coller la sortie de :
  `ls /var/log/proxmox-backup/tasks | head` et
  `tail -n 3 /var/log/proxmox-backup/tasks/archive`.

## Alertes sur téléphone (SPEC § 96, 20/11)
- Onglets sur une ligne avec fondu au bord (les pastilles prenaient trop de place), heures de l'historique lisibles, cartes titrées par
  le nom de l'alerte, « En attente » sans « · ».
- Bug corrigé : historique des alertes coupé par le style de la frise des incidents.
- Alertes en cours : titre à gauche, gravité à droite, plus de carte dans la carte.
- Vérifié iPhone 13 clair et sombre (Alertes, Envois, Incident, Règles) :
  aucun débord, aucune erreur JS.

## Agents et temps réel, partie 1 : « En direct » (SPEC § 97, 20/11)
- Page machine : CPU, mémoire, réseau, disques chaque seconde, top 10 des
  processus ; pause, arrêt 30 s après fermeture, 15 min au plus.
- Agent : relevé /proc (sans root, sans commande), envoyé seulement quand on
  regarde ; serveur : relevés en mémoire (5 min), jamais stockés.
- Barre iOS : titre sans pastilles (« pve1 »).
- Mesures : agent ~1 ms par relevé (82 processus), ~1,2 Ko/s par machine
  regardée ; serveur ~300 Ko par machine regardée. Rien hors direct.
- Tests : hub, protocole, relevé /proc simulé, boucle agent, réveil de
  l'agent et relevés côté serveur, flux de la page ; captures ordinateur et
  iPhone (démo). Bug trouvé par les tests : l'agent en attente pouvait ne
  pas être réveillé (état oublié) — corrigé.
- À faire chez l'utilisateur : mettre à jour serveur puis agents (capacité
  « direct »).
- Suite : partie 2 (pannes vues tout de suite, cause probable), partie 3
  (logs en direct), partie 4 (tampon disque, envoi allégé).

## Agents et temps réel, partie 2 : pannes vues tout de suite, cause probable (SPEC § 98, 20/11)
- Agent : signal systemd (service en échec) et compteur OOM toutes les 2 s :
  relevé immédiat et serveur prévenu ; processus les plus gourmands chaque minute.
- Serveur : pannes notées (journal des événements, « Vu tout de suite » sur
  l'alerte), règles évaluées 2 s après ; « Cause probable » sur les alertes
  de CPU, charge, mémoire.
- Mesures : 31 µs / 2 s (OOM), 0,9 ms / min (processus). Objectifs tenus.
- Tests : veilleur (signaux, OOM), pannes côté serveur (limite, réveil),
  cause probable, page d'alerte, journal ; démo vérifiée.

## Agents et temps réel, partie 3 : logs en direct poussés (SPEC § 99, 20/11)
- Page Logs : « Direct » reçoit les lignes dès leur arrivée (1 à 2 s) au lieu
  de redemander toutes les 5 s ; lignes en attente quand on lit plus bas.
- Serveur : signal à chaque écriture de logs, aucune recherche sans nouvelle ligne.
- Tests : flux (lignes déjà là, nouvelle ligne poussée, filtres) ; démo
  vérifiée (ordinateur, iPhone).

## Agents et temps réel, partie 4 : tampon disque, envoi allégé (SPEC § 100, 20/11)
- Tampon disque 20 Mo pendant les coupures (ordre gardé, repris après
  redémarrage) ; rien écrit tant que le réseau marche.
- Envoi allégé : jauges inchangées renvoyées toutes les 2 min seulement ;
  −20 % d'octets mesurés sur la machine de test, 60 ns par point.
- Tests : tampon (débordement, ordre, quota, reprise, arrêt), allégement
  (garde, changement, compteurs jamais allégés).
- À mesurer chez l'utilisateur : gain réel sur un nœud Proxmox
  (`mirador_agent_points_economises_total`).

## CI revue et workflow de release (SPEC § 101, 20/11)
- CI : durée maximale par tâche, noms en majuscules, plus de passage sur les tags.
- Release : bouton (version saisie) ou tag ; contrôles et tests, puis
  binaires signés + serveur + outil + SHA256SUMS, notes générées, image
  `:X.Y.Z` et `:latest`.
- Release : la CI n'est plus relancée, son résultat est vérifié (~8 min de
  moins par version) ; tag posé seulement après la vérification.
- Branches : fuzzing, image et arm64 seulement sur main (et le dimanche) :
  ~20 → ~8 min facturées par push de branche.
- actionlint sans remarque.
- À faire une fois chez l'utilisateur : environnement « signature » :
  autoriser la branche `main` (pour le bouton).

## Retours du 20/11 et mise à jour du serveur depuis l'interface (SPEC § 102)

- Affichage : carte « Sauvegardes 24 h » retirée de la vue d'ensemble ;
  avertissements en jaune (trait `--attention-trait`) ; messages regroupés
  des logs en cartes sur téléphone ; cible des sondes à droite avec le
  cadenas ; tri des sondes (et menu « Trier » des tableaux en cartes).
- Page machine : « En direct » et « En ce moment » réunis, courbes lisibles
  (maquette validée).
- Mise à jour du serveur depuis l'interface (option B) : image signée par la
  release, `mirador-maj-serveur` sur le VPS (vérifie, sauvegarde, bascule,
  retour automatique), page Réglages › Mise à jour du serveur.

| Mesure | Valeur | Objectif |
|---|---|---|
| Direct, navigateur (script) | 1,4 ms par seconde, tas 1,4 Mo | négligeable |
| Page machine (démo) | 185 ms, 5 requêtes de plus | < 500 ms |
| `mirador-maj-serveur` au repos | 0 (pas de processus, unité .path) | 0 |
| `mirador-maj-serveur` sans demande | 4 ms, 12,7 Mio RSS | — |
| Binaire `mirador-maj-serveur` | 6,9 Mio | — |
| Serveur : lecture de la dernière version | 1 HEAD par heure au plus, page ouverte | — |

Tests : `internal/majserveur` (Docker simulé : réussite, refus, retour
arrière avec base remise, lien symbolique), `internal/release` (image
signée), console (page, code 2FA, audit), configuration, présence.
actionlint 1.7.7 sans remarque.

Validé le 21/11 : release 0.6.0 publiée ; serveur passé en 0.6.0 (dernière
fois à la main), `mirador-maj-serveur` installé sur le VPS (« Tout est
prêt ») ; agents en 0.6.0 ; « En ce moment » en direct vérifié sur les
machines. Premier essai du bouton : à la prochaine version (0.6.1).

## Conservation des données : page revue (SPEC § 103, 21/11)

Maquette validée le 21/11 : barre du disque, une carte par type, durées en
clair, plafonds en Go, prévision pendant la saisie, avertissement seulement
en cas de baisse, téléphone corrigé (plafonds visibles). Coût : 2 `stat` de
plus par affichage de la page. Tests : page, hausse, baisse refusée sans
confirmation puis programmée, prévision et plafond.

## Réglages revus (SPEC § 105, 21/11)

Notifications, Sauvegardes, Certificats et Interface refaits d'après les
maquettes validées ; Page de statut dans son propre onglet. Interface :
blocs Général / Apparence / GéoIP détaillé (version, tailles, test d'une
adresse) / Dépannage replié. Coût : un `stat` de plus par affichage
d'Interface, rien en tâche de fond. Tests : bloc Général (fuseau, lien,
ingestion sans code si inchangée, refus sans code si elle change, fuseau
inconnu refusé), page de statut dans son onglet, certificats.

## Mise à jour du serveur : page sans erreur pendant le redémarrage (SPEC § 106, 21/11)

Rechargement en fond : la page reste affichée avec un message tant que le
serveur ne répond pas, puis reprend toute seule. Vérifié dans Chromium
(simulation) : 502 du proxy, connexion refusée, retour du serveur (bloc
remplacé, aucune navigation), fin (un seul rechargement complet). Coût :
inchangé (une requête par période sur ces pages seulement).

## Sites, types et groupes : renommer, fusionner, ranger (SPEC § 107, 21/11)

Maquette v2 validée le 21/11 : onglets, machines en pastilles, « Aussi
utilisé par », renommer avec ce qui change (une transaction, audit), fusion
confirmée, règles/tableaux à vérifier listés, « Machines… ». Coût : rien en
tâche de fond ; quelques COUNT à l'affichage. Tests : renommage (machines,
maintenance, liste, audit), fusion refusée sans confirmation puis faite,
fusion de groupes (réglages et modèles gardés), nom invalide, « Machines… ».

## Sondes : « Vérifier maintenant » (SPEC § 108, 21/11)

Bouton sur la page Sondes et la fiche : essai tout de suite (serveur ou
collecteur, via la demande de configuration déjà ouverte ; capacité
`sonder`, collecteur à mettre à jour). Limite : un essai par sonde toutes
les 10 s. Coût : nul hors usage. Tests : protocole (aller-retour des noms,
valeurs mal formées), serveur (réveil immédiat, rien pour un agent,
oubli après 5 min), sondes (essai sur signal), collecteur (nom inconnu
ignoré), lien (en-tête envoyé et lu), console (bouton grisé, limite 10 s,
rechargement 30 s).

## Mises à jour des agents : page revue (SPEC § 109, 21/11)

Maquette validée : tuiles, déploiement en 3 étapes (importer, essayer sur
une machine, déployer), machines par état avec filtres, cartes de
versions, réglages repliés. Audit : lignes séparées comme les logs.
Coût : nul (mêmes lectures). Tests : états, étapes 1 à 4, cartes, filtre.

## Mode administration : rouvrir facilement (SPEC § 110, 21/11)

Bandeau « fermé · Ouvrir » sur toutes les pages ; fin du mode suivie par le
navigateur (page restée ouverte). Vérifié sur iPhone simulé (horloge avancée
de 11 min, bandeau qui bascule, réouverture avec le code). Test Go :
bandeaux ouvert / fermé / désactivé, retour sur la page.

## Relecture de l'agent et du collecteur (SPEC § 111, 21/11)

Quatre relectures en parallèle, ~35 points signalés, 30 vérifiés et
corrigés (sécurité de l'assistant root, syslog, sondes, mise à jour,
tampon d'envoi, collecte). 4 laissés de côté, à décider (§ 111). Tests
ajoutés pour chaque correction (la plupart échouent sans elle) ;
`go test -race` sans alerte ; gosec sans alerte. Coût : négligeable.

## Suites de la relecture (SPEC § 112, 21/11)

Retour arrière signé valable 7 jours (date dans la signature, migration
0036) ; longues lignes des conteneurs TTY gardées (début). Le reste laissé
tel quel, sur décision. Tests : retour expiré / sans date refusé, date
modifiée = signature cassée, ligne TTY longue.

## Relecture de l'interface (SPEC § 113, 21/11)

Quatre relectures (sécurité, machines, alertes/logs/réglages, navigateur
ordinateur + iPhone, 524 pages visitées). ~45 points vérifiés et corrigés,
2 laissés de côté (§ 113). Tests Go ajoutés (la plupart échouent sans la
correction) ; corrections du navigateur revérifiées dans la démo (modèles,
édition de la vue, tri des alertes). `go vet`, tests et gosec sans alerte.
Coût : négligeable.

## Suites : fiches, vue d'ensemble, images du serveur (SPEC § 113, § 114, 21/11)

Fiche d'un élément : événements cherchés dans les requêtes (test : un
événement d'il y a 3 jours retrouvé malgré 400 plus récents). Vue
d'ensemble : compte « à valider » en cache 60 s ; fiches et page Éléments :
1 requête de métriques au lieu de 9. `mirador-maj-serveur` : étiquettes de
version et ménage des images après succès (test avec un Docker simulé :
`latest` et anciennes images retirées, précédente gardée, image utilisée
jamais supprimée). Tests, vet et gosec sans alerte.

## Performances et fuites (SPEC § 115, § 116, 21/11)

| Mesure | Avant | Après | Objectif |
|---|---|---|---|
| CPU, 50 agents + 2 h 30 d'historique | 3,75 % | **1,27 %** | < 5 % ✅ |
| Tas vivant sous charge | 170 Mo | **117 Mo** | — |
| RSS max sous charge | 223 Mo | 221 Mo (Go garde la place permise) | < 256 Mio ✅ |
| Gabarits HTML | 38,9 Mo | 6,1 Mo | — |
| Serveur au repos (1 agent, 45 min) | — | 76 Mo RSS, plat ; 0,14 % CPU | ✅ |
| Agent (intervalle 10 s, 45 min) | — | 17,5-18,6 Mo, plat ; 0,06 % CPU | < 30 Mio ✅ |

Fuites corrigées (chacune prouvée par un test) : agent 5 (journalctl en
boucle, configuration en boucle, lot de logs, /proc/net/tcp, dpkg/apt-get),
serveur 4 (fin d'alerte perdue, marques d'escalade, conteneurs jetables,
index de l'historique). Points faibles faits ensuite (§ 116) : ménage des
machines, sondes et tâches disparues, purge par âge de 8 tables, anciens
noms oubliés, tampons d'envoi réutilisés, compteur de plantages borné dans
le temps.

## Collecteur : relecture et épreuve réelle (SPEC § 117, 21/11)

Épreuve du vrai binaire (38 min, syslog TLS 200/s, SNMP v3, UniFi, sondes,
pannes simulées) : RSS max 23,4 Mo (< 30 Mio ✅), aucune fuite. 12 points de
relecture corrigés (syslog ISO, écoute jamais rouverte, sessions UniFi,
SNMP colonne par colonne, certificats des sondes…) + relance sur place après
un changement de configuration (agent et collecteur : plus de blocage au
6ᵉ changement en 5 min). Coût réel du syslog corrigé dans § 23.14 (~120 µs
par ligne, pas 7).

## Page du collecteur, nouvelle présentation (22/11)

- Maquette validée, codée (SPEC § 119) : cases d'état, tableau équipement × méthode, cartes par méthode, ajout et retrait ligne par ligne.
- Tests : `TestOngletCollecte`, `TestSaisieGardeeApresRefus` (réécrit), suite console complète verte avec `-race`.
- Coût : 6 requêtes instantanées au plus par affichage de la page, en cache ; aucun changement côté collecteur.
- Captures ordinateur et téléphone vérifiées (aucun débordement).

## Page Machines et vue d'ensemble, nouvelle présentation (22/11)

- Maquettes validées (sans « Tâches de la nuit »), codées (SPEC § 120).
- Machines : cases d'état, bandeau d'approbation, tuiles par site, bascule tuiles / tableau gardée par le navigateur.
- Vue d'ensemble : bandeau, 5 cases, « À regarder », « Le parc d'un coup d'œil », ligne du bas.
- Tests : `TestAccueilARegarder` (nouveau), `TestPageMachines`, `TestPostAccueil`, `TestRuche` mis à jour ; suite console complète verte avec `-race`.
- Coût : 3 requêtes instantanées en plus sur la vue d'ensemble (en cache) ; la page Machines réutilise les mesures de la vue d'ensemble.
- Captures ordinateur et téléphone vérifiées (aucun débordement).

## Mesures du collecteur contre Alloy + unpoller (ancien-collecteur, 23/11)

Relevé du 23/11 vers 1 h 15, collecteur 0.6.13 démarré depuis 6 min
(**provisoire** : à refaire après 24 h ; le CPU du démarrage pèse lourd).

| Service | Mémoire (cgroup) | CPU moyen | Durée |
|---|---|---|---|
| mirador-collector 0.6.13 | 11,9 Mio | 0,17 % | 0,1 h |
| mirador-collector-processus | 8,1 Mio | 0,18 % | 0,1 h |
| **mirador (total)** | **20,0 Mio** | 0,35 % (démarrage) | |
| Alloy | 176,7 Mio (RSS 154,6) | 0,83 % | 9 j 19 h |
| unpoller | 24,0 Mio (RSS 21,6) | 0,07 % | 28 j 22 h |
| **ancienne pile (total)** | **200,7 Mio** | 0,90 % | |

Deuxième relevé, 23/11 vers 12 h (collecteur 0.6.16 redémarré par sa mise
à jour 15 min avant ; compagnon en marche depuis 11,9 h) :

| Service | Mémoire (cgroup) | RSS | CPU moyen | Durée |
|---|---|---|---|---|
| mirador-collector 0.6.16 | 13,7 Mio | 20,8 Mio | 0,09 % | 0,2 h |
| mirador-collector-processus | 11,3 Mio | 9,5 Mio | **0,02 %** | 11,9 h |
| **mirador (total)** | **25,0 Mio** | | | |
| Alloy | 159,2 Mio | 159,2 Mio | 0,83 % | 246,7 h |
| unpoller | 25,6 Mio | 24,8 Mio | 0,07 % | 706,3 h |
| **ancienne pile (total)** | **184,8 Mio** | | 0,90 % | |

Machine : 961 Mio de mémoire, 402 Mio disponibles, 206 Mio de swap utilisés ;
arrêter Alloy et unpoller rendrait environ 185 Mio.

Relevé de référence, 24/11 (collecteur 0.6.16 en marche depuis 28,4 h) :

| Service | Mémoire (cgroup) | RSS | CPU moyen | Durée |
|---|---|---|---|---|
| mirador-collector 0.6.16 | 19,6 Mio | 18,4 Mio | **0,08 %** | 28,4 h |
| mirador-collector-processus | 11,2 Mio | 9,2 Mio | **0,02 %** | 40,1 h |
| **mirador (total)** | **30,8 Mio** | | **0,10 %** | |
| Alloy | 142,8 Mio | 132,9 Mio | 0,83 % | 274,8 h |
| unpoller | 28,4 Mio | 26,1 Mio | 0,07 % | 734,5 h |
| **ancienne pile (total)** | **171,2 Mio** | | **0,90 %** | |

**Objectifs tenus** (< 40 Mio, < 1 % d'un cœur) : 5,6 fois moins de mémoire
et 9 fois moins de CPU que l'ancienne pile.

Objectif du collecteur : < 40 Mio (SPEC § 23.3) : tenu (20 à 31 Mio avec le
compagnon). Compagnon : 0,02 % de CPU sur 12 h. Le CPU du collecteur sur 24 h
reste à mesurer : chaque mise à jour automatique le redémarre et remet le
compteur à zéro (relevé à refaire 24 h après la dernière mise à jour). Mémoire : 10 fois moins que l'ancienne pile. CPU : à juger sur
24 h (le compagnon scanne /proc chaque seconde seulement pendant le direct).

## Conteneurs, nouvelle présentation (SPEC § 123, 23/11)

- Maquette validée (ajouts de l'agent : oui ; vue d'office : par projet), codée.
- Agent : ports publiés, code de sortie, sortie du test de santé (masquée comme les logs).
- Page : bandeau avec la raison, 5 cases, recherche et filtres, vue Par projet / Liste, petite courbe du processeur sur 24 h, image changée.
- Fiche : pastilles, bandeau « pourquoi » avec les 3 dernières erreurs des logs, graphiques du tableau `conteneur` comme ceux d'une machine.
- Tests : `TestPageConteneurs` (réécrit), `TestFicheConteneur`, `TestRaisonConteneur`, `TestDocker` complété ; suites `internal/...` vertes, go vet et gosec propres.
- Mesures (banc, 200 conteneurs sur 10 machines) :

| Mesure | Valeur | Objectif |
|---|---|---|
| Page Conteneurs | 85 à 100 ms | < 300 ms |
| Mémoire allouée par affichage | 76 Mio, rendus aussitôt (courbes 24 h gardées 2 min) | pas de hausse durable |
| HTML | 583 Kio (deux vues), non compressé | — |
| Fiche d'un conteneur | 5 à 6 ms | < 300 ms |

  Pour un parc réel de 30 à 40 conteneurs : environ 5 fois moins. Si la page pèse trop un jour : ne rendre la vue Liste qu'à la demande.
- Captures ordinateur et téléphone vérifiées (aucun débordement).

## Agent et assistant root, affichage plus clair (SPEC § 124, 23/11)

- Chroot écarté (pas une barrière pour root, plus complexe) ; deux morceaux gardés.
- Santé : les deux morceaux expliqués côte à côte, lignes Agents / Assistants root séparées, tableau par machine, carte Envois directs.
- Page machine › Réglages : bloc « mirador sur cette machine » (agent + assistant root ; collecteur + compagnon).
- Tests : `TestBlocMirador` (nouveau), `TestPageSante` mis à jour ; suites `internal/server/...` vertes.
- Coût : 7 requêtes instantanées en cache (20 s) ; aucun changement de l'agent.
- Captures ordinateur et téléphone vérifiées.

## Agent dans un conteneur LXC (SPEC § 125, 24/11)

- Cause : dans un LXC, `/sys/class/hwmon` montre les capteurs de l'hôte ;
  pbs et pdm envoyaient les températures du nœud (modèle « Machine
  physique » détecté).
- Correction : l'agent repère le conteneur (`/run/systemd/container`,
  `/.dockerenv`) et ne lit plus capteurs, ventilateurs, ZFS ni RAID ; ligne
  « Conteneur » sur la page machine. Tests : détection (5 cas), bloc de la
  page machine ; tous les tests et gosec au vert.
- Après la mise à jour : décocher « Machine physique » sur les conteneurs
  où il reste coché (requête `count by (instance) (node_hwmon_temp_celsius)`).

## Relais Docker à adresse fixe (SPEC § 126, 24/11)

- Cause : sup, mail, proxy ont la sortie en DROP ; Docker relaie
  `127.0.0.1:12375` vers le relais par `docker0` (`172.19.0.1` →
  `172.19.0.2:2375`), jeté (journal `DROP_OUT_v4`). Adresse non fixe sur ce pont.
- Correction (script d'installation, arrive avec le serveur) : réseau
  `mirador-docker`, pont `br-mirador`, `172.31.254.0/29`, relais en
  `172.31.254.2` ; une seule règle de sortie partout ; test du relais en fin
  d'installation ; liste des services ignorés gardée en relançant le script.
  Testé : calcul et refus des plages (9 cas), test du relais (joignable /
  absent), placement du relais avec un faux docker (neuf, ancien, déjà bon,
  autre plage), playbook Semaphore en local.
- **Appliqué le 24/11 au soir** (0.6.18) : serveur à jour, règle `br-mirador`
  sur sup, mail, proxy, playbook `relais-docker-mirador.yml` passé ; alertes
  « Docker : démon injoignable » levées.

## Vérifier maintenant, délais, bandeau, paquets (SPEC § 127, 25/11)

- **0.6.19 publiée et installée le 25/11** (serveur, puis agents) : essais
  validés par l'utilisateur (« c'est ok »).

- Maquettes validées le 25/11 (alerte, bloc Services, bandeau, bloc Paquets).
- Retour à la normale d'un service : signalé par l'agent (D-Bus) comme la
  panne, alerte fermée en quelques secondes au lieu de 2 min au plus ;
  règle « service en échec » évaluée toutes les 15 s (agents anciens).
- « Vérifier maintenant » : page d'une alerte et lignes en échec du bloc
  Services ; relevé complet + assistant root, une fois par minute ; attente
  puis résultat affichés. Agent 0.6.19 requis (sinon « agent à mettre à jour »).
- Paquets : nouveau calcul après un apt update, 15 min après un échec,
  motif et âge du calcul affichés (le message « agent trop ancien » était
  faux ; pbs1 : simulation correcte dans les limites du service,
  62 Mo au plus, pas de séries refusées : liste revenue seule).
- Nombre de paquets faux (573 sur la page Machines) : l'agent comptait
  aussi les nouveaux paquets de `dist-upgrade` (76 au lieu de 68 sur
  pbs1, vérifié avec `apt list --upgradable`). Corrigé : seules
  les mises à jour comptent, nouveaux paquets à part ; case « Machines à
  mettre à jour » (nombre de machines, total dessous, filtre).
- Bandeau : « Tout va bien » seulement sans avertissement ni pastille
  orange ou rouge ; points sans urgence et infos comptés à part.
- Téléphone : titre « Services » plus coupé (64 px de large, une ligne).
- Tests : veille (retour, déjà en échec), canal agent ↔ serveur (deux
  côtés), calcul des paquets (échec, réessai 15 min, listes apt), page
  machine (bouton, une par minute, attente, agent ancien), résultats,
  bandeau (avertissements, machine à regarder, infos) ; `go test ./...`,
  `go vet`, gosec au vert. Captures sur la démo conformes aux maquettes.

## Bilan mémoire après la suppression de l'ancienne stack (25/11)

| Machine | Avant | Après |
|---|---|---|
| VPS (sup, 3,8 Go) | ancienne stack ≈ 770 Mio (07/11 : Grafana 291, VictoriaMetrics 248, VictoriaLogs 187, Alertmanager 24, vmalert 19) | **mirador-server 187 Mio** (limite 300, objectif < 256 tenu) + relais Docker 30 Mio ; 2 512 Mio disponibles |
| ancien-collecteur (961 Mio) | 402 Mio disponibles, 206 Mio de swap (Alloy 143 + unpoller 28) | **459 Mio disponibles, 157 Mio de swap** (collecteur 20 + compagnon 11) |

- Gain sur le VPS : environ **580 Mio** (770 de l'ancienne stack contre 187
  pour mirador). Restent sur le VPS, hors mirador : uptime-kuma (279 + 181
  Mio), arcane (139 + 30 Mio).
- Relais Docker de mirador : 29,8 Mio utilisés pour une limite de 32 Mio
  (jamais tué faute de mémoire). Limite passée à **64 Mio** (0.6.20,
  publiée et appliquée le 25/11 par le playbook ; vérifié sur gladys-dev :
  67108864 octets).

## Sauvegarde téléchargeable, VM exclue (SPEC § 128, 25/11)

- Réglages › Sauvegardes : bouton « Télécharger » (archive chiffrée, admin, audit).
- « VM sans sauvegarde planifiée » : bouton « Ne pas surveiller » (page de
  l'alerte et Tâches planifiées), retour en arrière possible.
- Mesures : rien de mesurable (une série par VM exclue, une lecture de
  réglage par minute ; le téléchargement lit le fichier en flux).
- Tests : `TestTelechargerSauvegarde`, `TestInvitesExclus`,
  `TestMettreAJourVMSansSauvegarde`, `TestVMExclueSansAlerte` (vraie règle
  PromQL), `TestExclureVM` (interface).
- Livré en 0.6.21 (serveur seul) ; validé le 25/11 : alerte de la VM 200 pbs
  fermée après « Ne pas surveiller », téléchargement d'une sauvegarde fait.

## Connexion bloquée renouvelée, direct journalisé (SPEC § 129, 25/11)

- Agent : ping HTTP/2 (20 s / 10 s), connexions fermées après 2 délais
  dépassés d'affilée, arrêt du direct écrit au journal.
- Tests : `TestRenouveleur`, `TestExpediteurRenouvelleConnexion` (serveur
  qui ne répond plus puis revient), `TestTransportServeurPing`,
  `TestBoucleDirectArretJournal`.
- Mesures : rien de mesurable (un ping par connexion silencieuse toutes
  les 20 s).
- Playbook `effacer-echecs-ancienne-stack.yml` (alloy.service en échec sur
  le parc), essayé ici avec un faux systemctl (avec et sans échec).
- Playbook passé sur le parc le 25/11 (alloy.service effacé).
- 0.6.22 publiée, installée sur le parc et validée le 25/11.

## « À regarder » : raison et bons liens (SPEC § 130, 26/11)

- Bandeau avec la raison, liens « Voir » vers le disque, le certificat de
  la machine, l'onglet Activité ; filtre « Problèmes » aligné sur la case
  « À regarder ».
- Tests : `TestBandeauAvertissements` (disque), `TestCaseCertificatLien`,
  `TestProblemeAvecPointOrange`.
- Mesures : rien de mesurable (mêmes requêtes).
- 0.6.23 installée le 25/11 au soir : bandeau, certificat, page machine OK ;
  « Voir » du disque ouvrait l'onglet Activité (ancre `r-disques`),
  corrigé (vu dans le navigateur sur le serveur de démonstration).
- 0.6.24 installée et validée le 25/11 au soir (« Voir » du disque OK).
- dns2 (26/11, minuit) : mise à jour d'agent en échec « HTTP 403 ». Cause :
  jeton limité à son adresse IPv6 ; une minute en IPv4 (185.x) refusée par
  mirador (« adresse non autorisée », pas nginx). Les deux adresses ajoutées
  par l'utilisateur. À vérifier sur les autres VPS en double pile (mail,
  proxy, dns1, sup) : fait, tout est OK.
- Bouton « Autoriser cette adresse » sur la page machine (SPEC § 131),
  `TestAutoriserAdresseRefusee`, `TestAdresseAutorisee` ; à livrer avec la
  prochaine version (après la mesure de 24 h).
- sup (26/11) : journal local 2,9 Go → 461 Mo (limite 500 Mo) ; le bruit
  venait des paquets bloqués journalisés par le pare-feu (voisinage IPv6
  bloqué, règles ICMPv6 ajoutées par l'utilisateur). Playbook
  `limiter-journal.yml` (docs/deploiement-agents.md § 5.5) pour le parc,
  essayé ici avec de faux journalctl / systemctl (2 passages et --check).
- Playbook passé sur le parc le 26/11 (26 machines, aucun échec) : environ
  70 Go de journaux locaux avant, 12 Go après, **≈ 58 Go libérés**.

## Courbes longues jusqu'à maintenant, prévision disque (SPEC § 132, 26/11)

- 7 j / 30 j : agrégats + base brute pour les dernières 24 h (avant : courbes
  arrêtées 24 h plus tôt, vu sur le tableau OPNsense).
- « Plein dans N j » : perte de place sur 7 j et sur le dernier jour.
- Tests : `TestLectureLongueJusquaMaintenant` (échoue sans la correction :
  dernier point il y a 24 h 55), `TestPrevisionDisqueLibereHier`.
- Tableaux : maquettes validées le 26/11, codées (SPEC § 133) ;
  `TestResumeTableau`, `TestPageTableauPresentation`, captures sur la
  démonstration (ordinateur et téléphone).
- À livrer dans la prochaine version (après la mesure de 24 h).

## Mesure du serveur sur le parc complet (VPS, 26/11)

Serveur 0.6.24, 26 agents + collecteur + fw (Telegraf), relevé `docker stats`
chaque minute du 26/11 00:06 au 26/11 16:41 (978 points, **16 h 35** au lieu
de 24 h : nuit complète comprise, arrêtée pour installer la 0.6.25 ; aucun
redémarrage, aucun OOM).

| Mesure | Résultat | Objectif |
|---|---|---|
| RAM (`docker stats`, cache de fichiers actif compris) | **213 Mio en moyenne, 252 Mio au plus** (145 Mio au départ) | < 256 Mio ✅ **de justesse** (limite du conteneur 300 Mio) |
| CPU | **4,86 % d'un cœur en moyenne**, 9,9 % au plus | < 5 % ✅ **de justesse** |
| Écritures disque | 679 Mo en 16 h 35 (~41 Mo/h, sauvegarde de la nuit comprise) | ✅ |
| Volume des données | 774 Mo (métriques, logs, archives de sauvegarde, versions) | plafonds : métriques 5 Go + 1 Go, logs 4 Go |
| VPS | 2,3 Go disponibles sur 3,8 Go | ✅ |

Les deux objectifs sont tenus mais sans marge, alors que le parc a été
multiplié par 13 depuis la mesure du 14/11 (1,27 % CPU, 113 Mio).
**Mémoire, relevé du 26/11 au soir** : 159 Mio de mémoire propre (`anon`) ;
le reste est du cache de fichiers (50 Mio comptés par `docker stats`, 54 Mio
non comptés) que le noyau reprend. Objectif jugé sur la mémoire propre :
**marge ~95 Mio**, rien à changer. **CPU** : compteurs par partie ajoutés
(SPEC § 134). **Relevé du 26/11 à 19 h 37** (0.6.26, en marche depuis
1 h 43, 15 dernières minutes) : **3,8 % d'un cœur** au total ; règles
d'alerte 0,8 %, ramasse-miettes 0,8 %, réception des logs 0,5 %, réception
des mesures 0,3 %, tâches de fond 0,2 %, interface 0,0 % ; reste ≈ 1,2 %
non attribué (base des mesures, TLS, direct). Rien ne domine : **rien à
changer** (choix de l'utilisateur, 26/11). Mémoire propre 169,8 Mio.

Pistes si ça dépasse :
- RAM : `docker stats` compte le cache des fichiers de la base de mesures
  que le noyau reprend en cas de besoin ; mesurer la part réelle
  (`memory.stat` : anon contre file). Si c'est le tas Go : `GOMEMLIMIT` à
  180 Mio (le ramasse-miettes rend la mémoire plus tôt), moins de requêtes
  en même temps pour les pages lourdes.
- CPU : profil de 30 s pour savoir qui consomme (logs, règles, ingestion) ;
  ensuite, au choix : règles du modèle Linux évaluées toutes les minutes au
  lieu de 15 s, journaux des agents filtrés à la source (niveau info et
  plus), regroupement des envois de logs.

## Flux bloqués : carte en direct (26/11, SPEC § 135)

Maquette validée le 26/11 (monde + « Mon réseau », tous les pare-feu, flux
entrants). Codé : comptage filterlog dans le collecteur, magasin
`fluxbloques` (mémoire + `flux.db`), page avec direct, réglage « Pays de vos
pare-feu ». Tests unitaires et de bout en bout, `-race`, gosec : OK.
Captures sur la démonstration (ordinateur, téléphone) conformes à la maquette.

| Mesure | Résultat |
|---|---|
| Collecteur, une ligne filterlog | 0,6 µs, 1 allocation |
| Serveur, une ligne iptables | 8,8 µs (ligne ordinaire : 34 ns) |
| Mémoire, pire cas (300 000 blocages tous différents en 1 h) | 5,7 Mio (+ GéoIP 6,3 Mio gardée en mémoire) |
| Disque, 30 jours à 4 000 blocages/heure | `flux.db` 30 Mo |
| Page 24 h / 7 j / 30 j | 62 ms / 0,46 s / 0,77 s, ≤ 36 Mio passagers |

À faire chez l'utilisateur : vérifier qu'OPNsense envoie la catégorie
« Firewall » en syslog et journalise les blocages WAN
(docs/administration-serveur.md, « Flux bloqués »), mettre à jour le
serveur et le collecteur, puis regarder la page.

**0.6.27 installée (26/11 au soir)** : serveur et collecteur. `fw`
n'apparaissait pas : la destination syslog d'OPNsense n'envoyait que
l'application « firewall » au niveau « notice » et plus ; les blocages
(`filterlog`, niveau info) ne partaient pas. Corrigé le 27/11 (application
filterlog + niveau info) : compteur `mirador_collecteur_flux_bloques_total`
qui monte. Diagnostic par `voir-metriques` (compteurs du collecteur) et une
vraie trame (test ajouté). 0.6.28 : carte « Flux bloqués » dans Tableaux
(le lien avait disparu avec la liste en cartes), encadré « Sources
OPNsense » qui dit où ça coince.

## Pare-feu par machine et flux sortants (27/11, SPEC § 136)

Maquettes validées le 27/11 (bloc « Pare-feu » de la page machine, tableau
« Sources »), sortants ajoutés le même jour. Codé : réglage par machine
(lecture, préfixes, sens, lignes gardées), détection de la journalisation par
l'assistant root, sens sortant (agent, collecteur, serveur, page). Tests
unitaires et de bout en bout, `-race`, gosec : OK. Captures sur la démo.

| Mesure | Résultat |
|---|---|
| Serveur, une ligne iptables (réglage compris) | 7,9 µs |
| Serveur, une ligne ordinaire | 40 ns |
| Collecteur, une ligne filterlog | 0,5 µs |

À installer : serveur, collecteur (sortants d'OPNsense) et agents (assistant
root : détection de la journalisation). Changement de comportement : les
lignes du pare-feu ne sont plus gardées dans Logs par défaut (case « garder »
par machine).

**Vue carte redessinée (27/11, SPEC § 137)** : maquettes A/B validées (A en
thème sombre, B en thème clair) ; projection Equal Earth, bulles, classement
et légende sur la carte, frise et fil compact dessous. Captures clair, sombre
et téléphone sur la démo.

**Vue « Mon réseau » redessinée (27/11, SPEC § 138)** : maquette validée ;
blocs avec totaux et %, liens en dégradé, survol qui fait ressortir les
chemins, pastille pare-feu + outil, « Chemins les plus fréquents ». Mesure
(base pleine 30 j, 100 chemins/h) : calcul 30 j 125 → 250 ms, en cache 1 min ;
disque + 3 Mo environ. Captures clair, sombre et téléphone sur la démo.

**Après 0.6.29 (27/11, SPEC § 139)** : tous les pare-feu dans « Mon réseau »
(jusqu'à 8, liens qui ne débordent plus) ; bloc « Classements » (maquette C
validée) : rang, part, protocole, outil, « N pare-feu », lignes en plus
repliées. Aucun calcul en plus (mêmes listes du bilan).

**Grand parc (27/11, SPEC § 140)** : barre de choix d'une machine,
recherche, regroupement par site ou groupe au-delà de 20 pare-feu, chemin
parcouru ; chaque pare-feu garde ses 8 ports et 3 chemins par heure.
Mesure (1 h) : 6 pare-feu inchangé ; 500 pare-feu 208 Ko/h (≈ + 60 Mo sur
30 j). Démo : `DEMO_PAREFEU=30` (machines sur trois sites).

**Grand parc, côté serveur (27/11, SPEC § 141)** : taille du parc
automatique (machines + 20 %, réglable dans Réglages › Conservation),
places séparées, signal par machine, compteur « à valider » sans attente,
tableaux « les plus critiques », prévision par paquets, logs par machine
(2 blocs lus au lieu de 60), sourdine en une passe (2 000 alertes en
0,04 s). Vérifiés sans changement : règle « machine muette » (1 500 ×
24 h : 0,22 s) et prévision brute 7 j. Interface (maquettes validées) :
Machines (recherche, sites, actions de masse), coup d'œil par site, mises
à jour par vagues, alertes regroupées, listes avec recherche (Éléments en
pages de 200, Sondes, Tâches, Logs, Événements), Conteneurs en une vue.

## Revue du 27/11 : performance, bugs, interface (SPEC § 143)

Branche `claude/elegant-bell-rij5ee`. Six analyses : performance agent et
collecteur, performance serveur, bugs (agent, cœur serveur, console),
interface (217 pages parcourues, 1366 et 390 px, clair et sombre).

**Serveur, 1 500 machines simulées** (`MESURE_GRAND=1500`, même machine,
avant = 0.6.33, médiane) :

| Page | Avant | Après |
|---|---|---|
| `/` (vue d'ensemble) | 1,83 s | 51 ms |
| `/fragments/accueil` (rafraîchi chaque minute) | 1,67 s | 64 ms |
| `/machines` | 1,75 s | 71 ms |
| `/mur` (rechargé toutes les 30 s) | 2,15 s | 54 ms |
| `/regles` | 1,40 s | 19 ms |
| `/sante-mirador` | 0,70 s | 99 ms |
| `/disponibilite` | 1,21 s | 0,48 s |

Objectif tenu : plus aucune page courante au-dessus de 0,5 s sur le grand
parc (avant : 1 à 2 s, un cœur occupé à chaque rafraîchissement).

**Agent et collecteur** (benchmarks Go, médianes) :

| Mesure | Avant | Après |
|---|---|---|
| Masquage, ligne syslog (collecteur) | 10,7 µs | 2,05 µs |
| Masquage, 6 lignes (agent) | 38 µs, 26 allocations | 4,5 µs, 0 |
| Filterlog, une ligne | 744 ns, 484 o | 480 ns, 4 o |
| Lecture syslog, 1 000 messages | 300 µs, 226 Kio | 163 µs, 16 Kio |
| Cycle de collecte de l'agent | 1,48 ms, 372 Kio | 1,04 ms, 75 Kio |
| Surveillance OOM (toutes les 2 s) | 31 µs, 20 Kio | 16 µs, 120 o |
| Journal, 1 000 lignes | 310 µs, 545 Kio | 60 µs, 66 Kio |

Ordre de grandeur : le collecteur à 1 000 messages syslog/s passe d'environ
1,1 % d'un cœur à 0,25 %. Mémoire : rien de plus gardé (tampons bornés à
64 Kio).

**Bugs** : 18 corrigés, chacun avec un test (SPEC § 143). **Interface** :
15 problèmes corrigés, vérifiés dans le navigateur.

**Suite (« fais tout », 27/11)**
- Filtre « bruit » des logs : voie rapide, même comportement (choix
  recommandé : pas de changement de casse). Ligne : 12,7 µs → 0,18 µs ;
  traitement complet d'une ligne du journal : 8,4 µs → 3,7 µs (−56 %).
- Ligne de journal de plus de 256 Kio : coupée au milieu (« … »), plus perdue.
- Restes `.telechargement-*` (arrêt brutal pendant une mise à jour) retirés.
- 28 lectures de la console : une lecture coupée est notée dans le journal du
  serveur ; l'export de configuration refuse au lieu d'être incomplet.
- Filtre « machine » des alertes : étiquette vide = absente (comme ailleurs).
- Tailles : plus de « 1024,0 Mo » ; unités Grafana `decbytes` et `Bps` en
  base 1000 ; même arrondi du % de flux bloqués (résumé et page).
- Flux bloqués : un comptage sans nom d'interface n'est plus perdu.

**Laissé de côté (faible effet, plus risqué à toucher)** : un lot d'envoi de
l'agent peut partir deux fois s'il est déplacé sur disque pendant son envoi ;
tampon des logs du serveur vidé avant une écriture qui échoue (disque plein) ;
corps des réponses en erreur UniFi / Docker non vidés (pas de fuite).

À mesurer sur le VPS après installation : RAM et CPU du serveur (comparer
au 26/11 : 252 Mio au plus).

## Revue de sécurité du 28/11 (SPEC § 144)

Branche `claude/epic-brahmagupta-odxs3q`. Cinq analyses en lecture seule,
puis six chantiers de correction (« fais tout dans la même PR »).

**Outils** : `go vet` rien ; `gosec v2.30.0` 0 alerte (204 `#nosec`, tous
justifiés) ; `govulncheck v1.9.0` 0 faille atteignable.

**Constats** : 1 haute (H1), 6 moyennes (M1 à M6), 19 basses, 8 remarques.
Tous corrigés sauf 5 points laissés par choix (SPEC § 144, « Pas fait »).

**Mesure du serveur** (`MESURE_COMPLETE=1 DUREE=3m`, même machine,
50 agents simulés + interface, réglages mémoire de production) :

| Mesure | Avant (0.6.34) | Après |
|---|---|---|
| RSS max | 206 Mo | 205 Mo |
| Tas Go max | 123 Mo | 130 Mo |
| CPU (serveur + charge + navigateur) | 3,8 % d'un cœur | 3,9 % d'un cœur |

Objectif (< 256 Mo) tenu ; pas d'écart mesurable.

**Agent et collecteur** (benchmarks Go) :

| Mesure | Avant | Après |
|---|---|---|
| Masquage, 6 lignes courantes | 4,2 µs, 0 alloc | 2,6 µs, 0 alloc |
| Masquage, 6 lignes à masquer | 20 µs | 25 µs (2 lignes de plus vraiment masquées) |
| Contrôle « nom réservé » à l'ingestion | – | 46 ns par série, 0 alloc |
| Contrôle d'adresse à la connexion | – | ~90 ns, 0 alloc |
| Débit filterlog par adresse IP | – | ~50 ns par ligne, 0 alloc |

Mémoire en plus : au plus ~100 Kio (seaux syslog), 16 o par machine
(réveils d'alertes), 4 Mio de sortie de l'assistant root (déjà le cas,
maintenant garanti). Relais Docker : même HAProxy, moins de journaux.

Tests : `go test ./...` et `go vet ./...` passent ; un test par correction.

**À vérifier par l'utilisateur après installation** (commandes dans la PR)
- `MIRADOR_PROXY` = adresse réelle de nginx, sinon l'interface répond 403.
- `openssl version` en 3.x sur les machines qu'on réinstalle avec une clé.
- Relais Docker : page Docker des machines toujours remplie ; `/export`
  refusé ; un autre compte que root ne joint plus le relais.
- Collecteur : SNMP, sondes et syslog toujours en service. Une sonde vers
  127.0.0.1 ne marche plus (refus voulu).
- RAM et CPU du serveur sur le VPS (comparer au 26/11 : 252 Mio au plus).

## Revue du 29/11 : données perdues en silence, robustesse, heures calmes (SPEC § 145)

Branche `claude/happy-sagan-oa62g0`. Deux analyses en lecture seule
(stockage du serveur ; agent et collecteur), constats relus dans le code,
puis « fais tous » : 19 améliorations, chacune avec son test.

**Ce qui change pour toi**
- Disque du VPS plein ou en lecture seule : plus de logs perdus en silence
  (503 aux agents, qui gardent leurs données) ; après 3 min, `/sante` en
  503 et heartbeat coupé : HetrixTools prévient.
- Agent revenu après plusieurs jours : l'état présent arrive tout de suite
  (le plus récent d'abord), plus de lots de plus de 24 h envoyés pour rien ;
  plus de lignes de logs en double.
- Collecteur : tampon disque (20 Mio) comme l'agent, sondes 8 par 8.
- Heures calmes : 22 h – 7 h, avertissements et infos sans son (Réglages ›
  Notifications › « Quand prévenir »).
- Nouvelles mesures : latence des disques, table conntrack, fichiers
  ouverts ; 4 règles (`DisqueLent`, `ConntrackPresquePlein`,
  `DescripteursPresqueEpuises`, `PointsEcartes`).
- Agents révoqués derrière un même NAT : ne bloquent plus les agents valides.

**Mesure du serveur** (`MESURE_COMPLETE=1 DUREE=3m`, même machine, les deux
versions l'une après l'autre, réglages mémoire de production) :

| Mesure | Avant (0.6.35) | Après |
|---|---|---|
| RSS max | 176 Mo | 179 Mo |
| Tas Go max | 127 Mo | 130 Mo |
| CPU (serveur + charge + navigateur) | 4,0 % d'un cœur | 4,0 % d'un cœur |

Objectif (< 256 Mo) tenu ; écart dans le bruit.

**Benchmarks** (médianes, machine partagée) :

| Mesure | Avant | Après |
|---|---|---|
| Logs du serveur, `BenchmarkEcrire` | 1 939 ns/ligne | 1 963 ns/ligne (bruit) |
| Ingestion, `BenchmarkIngestionMetriques` | ~1,44 ms, 7 254 alloc. | ~1,49 ms, 7 254 alloc. (bruit) |
| Cycle de l'agent, `BenchmarkCycle` | 1,13 à 1,44 ms, 159 points | 1,10 à 1,42 ms, 193 points |
| Nouveau collecteur « noyau » de l'agent | – | ~20 µs, 9 alloc. par cycle |

Disque : aucune écriture de plus en marche normale ; 2 `fsync` par fenêtre
d'agrégation de 5 min (fichier `progression`).

Tests : `go test ./...` et `go vet ./...` passent ; `-race` sur l'agent, le
collecteur, le stockage, l'ingestion, les notifications, le web et la
sauvegarde.

**À vérifier par l'utilisateur après installation**
- Réglages › Notifications : case « Heures calmes » cochée, 22:00 – 07:00.
- `docker compose up -d` une fois (nouveau `stop_grace_period: 30s`).
- Une machine avec l'agent 0.6.36 : séries `node_disk_read_time_seconds_total`,
  `node_filefd_allocated` dans Explorer.
- Collecteur 0.6.36 : dossier `/var/lib/mirador-collector/tampon` créé.
- RAM et CPU du serveur sur le VPS (comparer au 26/11 : 252 Mio au plus).

**Installé le 29/11 au soir** : serveur, agents et collecteur en 0.6.36
(tampon disque du collecteur créé, nouvelles mesures reçues de `web`).
Réglages GitHub faits par l'utilisateur (relecteur sur « signature »,
tags `v*` protégés) : à confirmer à la prochaine release.

**Mesure du VPS du 27/11 15 h 13 au 29/11 19 h 12** (51 h, 3 065 relevés
`docker stats`, serveur 0.6.31 à 0.6.35, 3 redémarrages pour les mises à
jour) :

| Mesure | Résultat | Objectif |
|---|---|---|
| RAM (`docker stats`, cache compris) | 213 Mio en moyenne, 271 Mio au plus (un seul relevé, le 28/11 vers 9 h 29) | < 256 Mio : dépassé 3 min sur 51 h |
| Répartition | 200 à 239 Mio 69 % du temps, 240 à 259 Mio 7 % | — |
| CPU | 5,00 % d'un cœur en moyenne | < 5 % : à la limite |

Le pic de 9 h 29 vient d'un travail de quelques minutes (CPU 17 à 38 %),
sans doute une requête de l'interface ; le CPU « max » de `docker stats`
(94 %) est un instantané d'une seconde, pas une moyenne. Temps de calcul
(Santé de mirador, 0.6.36, juste après le redémarrage) : 4,3 % au total,
dont ramasse-miettes 1,2 % (0,8 % le 26/11), règles 0,8 %, logs 0,4 %,
mesures 0,3 %, fond 0,2 %, interface 0,1 %. 

**Mesure du VPS en 0.6.36, du 29/11 19 h 18 au 30/11 16 h 09** (21 h 35,
1 295 relevés, nuit comprise ; arrêtée par l'utilisateur), avec la mémoire
propre (`anon` du cgroup) :

| Mesure | Résultat | Objectif |
|---|---|---|
| Mémoire propre | **177 Mio en moyenne, 212 Mio au plus** (30/11 8 h 33) | < 256 Mio ✅ (marge 44 Mio) |
| RAM `docker stats` (cache compris) | 225 Mio en moyenne, 263 Mio au plus | — (cache moyen 80 Mio, repris par le noyau) |
| CPU | **5,16 % d'un cœur en moyenne** | < 5 % ⚠️ légèrement dépassé |

La RAM n'est pas un problème : les pics de 263 à 271 Mio sont du cache. Le
CPU monte doucement (4,86 % le 26/11, 5,00 % jusqu'au 29/11, 5,16 %) ; la
plus grosse hausse est le ramasse-miettes : la mémoire propre dépasse
souvent `GOMEMLIMIT` (200 Mio), et Go nettoie alors sans arrêt. Décision du 30/11 :
`GOMEMLIMIT` à 230 Mio (SPEC § 145, suite) ; à remesurer sur le VPS après
le changement. Mesure locale (`MESURE_COMPLETE=1 DUREE=3m`, 50 agents
simulés) : 200 Mio → CPU 4,2 %, RSS max 182 Mo ; 230 Mio → CPU 4,3 %,
RSS max 182 Mo. Aucun écart : en simulation le tas ne dépasse pas 132 Mo,
le plafond n'est jamais atteint. Le gain ne se voit qu'avec les données
du VPS.

**DisqueLent** (même jour) : disques entiers seulement (SPEC § 145, suite).

## Bande passante (30/11, SPEC § 146)

Maquettes validées le 30/11 (page, conteneurs Docker, NetFlow), « fais les
3 dans la même PR » (PR #116, avec DisqueLent et GOMEMLIMIT 230 Mio).

| Mesure | Résultat |
|---|---|
| Page, 1 500 machines simulées, 1re ouverture | 1 h 0,23–0,52 s ; 24 h 0,40–0,68 s ; 7 j 0,44–0,95 s (objectif 0,5 s dépassé en 24 h / 7 j) |
| Page, ouverture suivante (cache 60 s) | 22–140 ms |
| Cache de la page | ~1 Mo par période à 1 500 machines |
| Agent, réseau Docker | +4 µs, +400 o par conteneur au décodage ; 2 points de plus par conteneur |
| Collecteur, NetFlow | ~0,5 µs par flux, 0 alloc ; 500 flux/s ≈ 0,03 % d'un cœur ; ≤ 3,5 Mio |
| Serveur, NetFlow | ~12 ms par résumé reçu (1/min) ; ≤ 18 Mo par exportateur en base |

Tests : `go test ./...`, `go vet`, gosec (0 alerte), licences ; fuzz du
décodeur NetFlow 60 s.

**À faire par l'utilisateur après installation (0.6.37)**
- Agents en 0.6.37 (réseau Docker) ; collecteur en 0.6.37 **puis relancer
  son script d'installation** (port UDP 2055 autorisé par systemd).
- OPNsense › Reporting › NetFlow : interfaces LAN/VLAN, v9, destination
  `IP-du-collecteur:2055`. Interface mirador : page du collecteur ›
  Collecte › NetFlow (écoute, exportateur = adresse d'OPNsense → « fw »).
- Vérifier le sens UniFi : « Reçu » d'un appareil = colonne « Download »
  de l'interface UniFi.

## Bande passante en direct et période 15 min (30/11 au soir, SPEC § 147)

| Mesure | Résultat |
|---|---|
| Relevé direct de l'agent, complet (81 processus) | ~700 µs, 106 Ko, 854 allocations |
| Relevé direct de l'agent, réseau seulement | ~20 µs, 8 Ko, 21 allocations (~35 fois moins) |
| Serveur, une seconde de direct pour 10 machines | ~43 µs, 3,8 Ko (~0,004 % d'un cœur, hors HTTP/TLS) |
| Mémoire du direct, 10 machines × 5 min | ~614 Ko |
| Message SSE, 10 machines | 345 o par seconde ; ~22 Ko à l'ouverture (60 s d'historique) |
| Période 15 min | 7 requêtes toutes les 30 s, page visible seulement |

Vérifié dans Chrome sans tête sur la démo : clair, sombre, 390 px, Pause,
épingle dans l'adresse, rechargement 15 min. **À vérifier par
l'utilisateur** : rendu sur ses machines ; type déduit (« autre » si la
fiche n'a pas de type).

## Bande passante : précalcul par heure (30/11 au soir, SPEC § 147 suite)

| Page (`MESURE_GRAND=1500`, 7 j de relevés) | Avant | Après |
|---|---|---|
| 24 h, 1re ouverture | 4,01 s | **0,39 s** |
| 7 j, 1re ouverture | 2,27 s | **0,24 s** |
| 1 h (inchangée) | 0,21 s | 0,36 s (bruit) |
| Ouvertures suivantes | < 0,08 s | < 0,06 s |

Coût : ~0,2 s de CPU par heure à 1 500 machines ; ~6 Mo de mémoire à 1 500
machines (quelques centaines de Ko pour le parc actuel) ; remplissage de
7 jours au démarrage ~1 min 50 s, en fond.

## Sonde supprimée : alerte fermée tout de suite (04/12, SPEC § 148)

Retour de l'utilisateur (0.6.39) : l'alerte d'une sonde supprimée restait
quelques minutes, vue d'ensemble comprise. Corrigé : fin immédiate à la
suppression, plus de retour pendant les 5 min où la dernière valeur reste
lisible ; cases « Sondes » et « Certificat » de la vue d'ensemble limitées
aux sondes qui existent.

| Mesure | Résultat |
|---|---|
| Relecture de la liste (50 sondes), toutes les 10 s | ~75 µs, 42 Ko : < 0,001 % d'un cœur |
| Vue d'ensemble | 2 lectures de plus par affichage (~150 µs) |
| Disque | rien de plus |

Tests : `go test ./internal/server/...`, `-race` sur alertes et console,
`go vet`, gofmt.

**Temps de calcul vu le 04/12 (0.6.39, carte « Santé de mirador », 15 min)** :
5,5 % au total, dont interface 2,0 % (0,1 % le 29/11), ramasse-miettes
1,4 %, règles 1,0 %, logs 0,5 %, mesures 0,4 %, fond 0,2 %. La hausse vient
de l'interface : la carte couvre 15 min, l'utilisateur naviguait à ce
moment-là. Pas de nouvelle mesure (choix de l'utilisateur) ; à relire sur
la carte à un moment où personne n'utilise l'interface.

## Explorer (04/12, SPEC § 149)

Demande de l'utilisateur : page de requête PromQL libre, activable dans
Réglages › Interface (désactivée par défaut, administrateurs seulement).
Réutilise le lecteur et les aides de l'éditeur de panneau ; aucun coût
tant que la page n'est pas ouverte, aucune écriture. Tests : `TestExplorer`,
`go test ./internal/server/...` vert. Captures sur la démo : ordinateur
(clair) et téléphone (sombre), aucune erreur dans la console.

Journal nginx du VPS (04/12) : en dehors du navigateur de l'utilisateur,
personne n'appelle l'interface de mirador (les `/api/push/…` sont pour
Uptime Kuma). Le « 2 % interface » de la carte (15 min) est donc surtout
le coût des pages ouvertes pour la regarder ; à confirmer avec l'exemple
« Temps de calcul du serveur, par partie » de l'Explorer, sur 24 h.

## Tableaux : « tous » d'un filtre de machines (04/12, SPEC § 150)

Retour de l'utilisateur : le tableau Proxmox VE montrait toutes les
machines. Corrigé : « tous » = les machines de la liste du filtre (comme
Grafana), pour les filtres sur `instance` seulement. Aucun coût nouveau
(liste déjà calculée, en cache). Tests : `TestTousFiltreMachines`,
`go test ./internal/server/...` vert.

## Santé de mirador : case « Agents » vide (04/12, SPEC § 151)

Retour de l'utilisateur : la case « Agents » n'affichait rien. Le résumé
ne lisait que la dernière carte (celle des envois directs, à cause de
`fw`). Corrigé ; test `TestPageSante`.

Temps de calcul vu le 04/12 en 0.6.41, en naviguant : 5,4 % (ramasse-
miettes 1,2, règles 0,9, interface 0,7, logs 0,6, mesures 0,3, fond 0,2 ;
~1,5 % non attribué). Courbe 24 h de l'Explorer : interface à 0 % hors
visites. Sans navigation : ~4,7 %, sous l'objectif mais de peu.

## Temps de calcul hors interface ; Dependabot (04/12, SPEC § 152)

- Carte « Temps de calcul » : objectif jugé sans la part « interface »
  (oui de l'utilisateur), total toujours affiché.
- Dependabot : #123 fusionnée (aws-sdk-go-v2), #122 fermée (notre image,
  désormais ignorée par Dependabot ; secours du compose à 0.6.41).

## Santé de mirador : « Sondes du serveur · aucune sonde » (04/12)

Retour de l'utilisateur : la ligne disait « aucune sonde » alors que la
page Sondes en listait deux. Normal (elles sont faites par le collecteur,
ligne « Sondes du LAN » de sa carte) mais trompeur. La ligne dit
maintenant « aucune sonde depuis le VPS · N sondes faites par les
collecteurs (voir leur carte) ». Aucun coût (compte en mémoire, liste déjà
lue). Test `TestSanteSondesDuServeurSurCollecteur`.

## Application « impersonnelle » (08/12, SPEC § 167) **[Validé le 23/12]**

Demande : lots 1, 2, 3, 5 et 6 (lot 4, agent Windows : plus tard).

| Lot | Fait | État |
|---|---|---|
| 1. Défauts neutres | fuseau du serveur (TZ), pas de pays, anglais hors fr/en ; migration 0049 qui garde les anciens défauts des installations existantes | tests OK |
| 2. Assistant, modules | `/setup` après la première connexion ; 6 modules masquables (Réglages › Interface › Modules affichés) | tests OK, captures |
| 3. Règles, webhooks, IPAM | règle « machine muette » pour tous ; Teams et Pushover ; baux DHCP lus par l'agent (dnsmasq, Pi-hole, ISC, Kea) | tests + fuzz OK |
| 5. Installation, docs | HTTPS intégré (`MIRADOR_TLS_AUTO`) ; `deploy/demarrage-rapide/` (seul, avec Caddy) ; README EN + FR ; démarrage rapide, proxy inverse, deux distributions ; guides de bascule dans `docs/migration/` ; clé publique jointe aux Releases | tests OK ; compose validés (`docker compose config`) ; pas de Docker ici pour un essai réel |
| 6. Grands parcs | mesures 200 / 500 / 1 500 agents ci-dessous ; tailles conseillées dans le README et `.env.exemple` | 0 erreur aux trois tailles |

**Mesures du lot 6** (agents simulés : 600 séries / 30 s + ~10 lignes de
logs / 30 s chacun, 68 règles importées + règles mirador ; serveur seul,
même machine que le générateur, 4 cœurs ; plafond `GOMEMLIMIT` = celui que
le serveur calcule pour cette taille, SPEC § 141 ; 30 min d'historique
envoyées d'un coup, puis 20 min de mesure) :

| Agents | Séries actives | Requêtes (20 min) | Erreurs | RAM propre moy. / max | RSS max | CPU moyen | Écrit | Disque après 50 min |
|---|---|---|---|---|---|---|---|---|
| 50 (mesure du 11/11, 2 h) | 30 000 | — | 0 | 122 Mo moy. | 157 Mo (compaction comprise) | 0,55 % | ~1,6 Go/jour | — |
| 200 | 120 000 | 20 798 | 0 | 307 / 344 Mo | 397 Mo | 3,9 % | 81 Ko/s (~6,8 Go/jour) | 167 Mo |
| 500 | 300 000 | 51 998 | 0 | 699 / 776 Mo | 838 Mo | 11,3 % | 152 Ko/s (~12,8 Go/jour) | 383 Mo |
| 1 500 | 900 000 | 155 998 | 0 | 1 966 / 2 180 Mo | 2 214 Mo | 32,3 % | 459 Ko/s (~38,7 Go/jour) | 1 063 Mo |

Historique de 30 min (60 lots par agent) absorbé en ~2 min aux trois
tailles. RAM : ~1,4 Mo par agent (600 séries), linéaire ; le modèle du
serveur (3,5 Mio par machine, SPEC § 141) garde de la marge.

**Contre les objectifs** :
- Objectif d'origine (< 256 Mio, < 5 % CPU) : tenu jusqu'à ~50 machines
  avec 600 séries chacune (mesuré), ~100 au plus. **Dépassé au-delà, comme
  prévu** : la RAM suit le nombre de séries.
- Solutions retenues : tailles conseillées par palier (README, `.env.exemple` :
  768m / 1536m / 4g, et 2 CPU à 1 500) ; les autres plafonds (séries,
  requêtes simultanées, débit par adresse) s'ajustent seuls au nombre de
  machines approuvées (SPEC § 141).
- Écritures disque : ~39 Go/jour à 1 500 (journal d'écriture de la base de
  métriques + logs) : SSD conseillé pour un grand parc. Pistes si besoin :
  moins de séries par agent (exclusions, modèles), intervalle de 60 s
  (÷ 2 sur RAM, CPU et écritures).
- Non mesuré ici : pic de la compaction (toutes les 2 h ; à 50 agents,
  RSS max 157 Mo pour 122 Mo en moyenne), interface sous charge à 1 500 machines (pages mesurées à part :
  `MESURE_GRAND`, SPEC § 141), vraies machines (séries différentes).

**Rien ne change chez l'utilisateur** (installation existante) : anciens
défauts figés par la migration 0049 (fuseau, pays, assistant marqué
fait). Seul conseil : `TZ=Europe/Paris` dans le `.env` du VPS, pour l'heure
des journaux du serveur (le compose passe à `TZ: ${TZ:-UTC}`).

## Agent Windows (09/12, SPEC § 168) **[Validé le 23/12]**

Demande : « Fais l'agent Windows » (lot 4 de § 167).

| Partie | Fait | Essais |
|---|---|---|
| Collecte | CPU, mémoire (et mémoire engagée), volumes, activité disque, réseau, version, services ; noms `node_*` comme sous Linux | calculs testés sous Linux ; collecte réelle : CI Windows |
| Journaux | *System* et *Application* (wevtapi), même chaîne que journald (masquage, débit) | formats testés sous Linux ; lecture réelle d'un événement écrit : CI Windows |
| Service | compte virtuel `NT SERVICE\mirador-agent`, relance, droits des dossiers (SDDL), `agent.log` tournant | CI Windows : installation par le script, service en marche sous son compte, retrait |
| Installation | `mirador-agent-install.ps1` (une commande, affichée dans *Machines › Ajouter*), `-Binaire`, `-Sha256`, `-Desinstaller` | contrôles statiques (Go) ; vraie installation : CI Windows |
| Serveur | binaires Windows dans l'image et les Releases, routes `install/windows` et `systeme=windows`, modèle « Windows », modèle « Linux » limité à Linux | tests Go |
| Linux | inchangé (fichiers propres à Linux étiquetés `linux`) | suite complète |
| Option `MIRADOR_TLS_12=oui` | serveur : TLS 1.2 accepté en plus de 1.3 (ECDHE + AES-GCM / ChaCha20 seulement), pour installer sur Windows Server 2016/2019 et Windows 10 ; désactivée par défaut | vraies poignées de main : 1.2 refusé par défaut, accepté avec l'option, 1.3 préféré, suite faible et TLS 1.1 refusés |

**Mesures** (objectif agent : < 30 Mio de RAM, < 1 % CPU) :
- binaire : 8,7 Mo (amd64), 7,9 Mo (arm64) ; image du serveur : +16,5 Mo ;
- RAM / CPU sous Windows (tâche CI `windows`, Windows Server 2025,
  2 min 30 de collecte, serveur injoignable) : RAM 17,2 Mo en moyenne,
  18,1 Mo au pic ; CPU 0,04 % d'un cœur ✅ ;
- un tour de collecte : 2,2 ms, 26 Ko alloués (≈ 690 séries).

**À valider par l'utilisateur** (sur une machine Windows de test) :
0. Windows Server 2016/2019 ou Windows 10 : ajouter `MIRADOR_TLS_12=oui`
   dans le `server.conf` du VPS, puis redémarrer le serveur (seulement si
   mirador fait lui-même le HTTPS ; derrière nginx, rien à faire ici).
1. *Machines › Ajouter* : copier la commande Windows, la coller dans
   PowerShell en administrateur ; approuver la machine.
2. Me coller la sortie de :
   `Get-Service mirador-agent; Get-Content C:\ProgramData\mirador-agent\donnees\agent.log -Tail 20`
3. Vérifier dans l'interface : page de la machine (CPU, mémoire, disques),
   logs (`ident:System`), modèle « Windows » proposé.

## Application « impersonnelle », suite (09/12, SPEC § 169 et § 170) **[Validé le 23/12]**

Demande : « Fait tout sauf 10 » (pas de connexion unique OIDC).

| Point | Fait | Essais |
|---|---|---|
| 1. Toutes distributions systemd | script générique ; mises à jour par dnf 4/5 et zypper (sans root, cache local) ; SELinux ; 300M si dnf 5 / zypper | conteneurs systemd : Rocky 9, openSUSE Leap 16, Debian 12 (installation, mesure dans le bac à sable du service, retrait) ; Fedora : collecte |
| 2. mirador-server par défaut | `--direct` pour l'ancien mode ; installation directe existante gardée | tests Go des scripts, conteneurs |
| 3. ARMv7 32 bits | agent et collecteur `arm` (script, serveur, signature, Releases, image) | tests sous qemu armv7 |
| 4. Scripts bilingues | français / anglais selon le système, `--langue`, `-Langue` | conteneur : les deux langues, installation et retrait ; PowerShell : CI Windows |
| 5. Docs anglaises | `docs/en/` complétée | — |
| 6. Fuseaux IANA | 418 fuseaux, UTC en tête | tests Go |
| 7. Syslog sans deSEC par défaut | fournisseur DNS à choisir ; ancienne config deSEC gardée | tests Go |
| 8. Autorité interne | `--ca` / `-Ca` / `MIRADOR_CA` (agent et collecteur) | vrai serveur TLS signé par une CA de test ; conteneur Debian |
| 9. MSI Windows | jeton de déploiement (N machines), MSI (Intune, msiexec, GPO avec `mirador-deploiement.conf`), identifiant de demande gardé sur disque | tests Go ; CI Windows : installation silencieuse, mise à jour, GPO, retrait, jeton absent du journal |

**Mesures** (objectif agent : < 30 Mio de RAM, < 1 % CPU) :
- agent : inchangé hors mises à jour ; `MIRADOR_CA` : +208 Kio ;
- mises à jour en attente, toutes les 6 h : dnf 4 82 Mo / 0,3 s, dnf 5
  149 Mo / 0,7 s, zypper 160 Mo / 1,9 s (processus à part, quelques
  secondes) → plafond de l'unité 300M sur ces distributions ;
- image du serveur : +~14 Mo (ARMv7) et +7,1 Mo (MSI) ;
- serveur : une requête indexée de plus par demande d'enrôlement.

**À valider par l'utilisateur**
- SPEC § 219.17 : **huit améliorations du trafic web** (14/12, « Fais
  tout ») : boutons « Voir les requêtes… » en haut des alertes web ;
  filtres repliés sur téléphone ; filtre **Pays** (GeoIP) et clic sur
  un drapeau ; filtrer **sans recharger** la page (lignes gardées) ;
  **p95 par site** en direct ; carte **Bloquer** une adresse (commandes
  nftables et iptables à copier, jamais lancées par mirador) et ajout à
  la **liste de blocage** pour 7 jours ; **Garder les erreurs 5xx 24 h**
  (Réglages › Trafic web, **coupé par défaut**, vue « Erreurs 5xx
  (24 h) ») ; **Créer une alerte** d'après le filtre (formulaire
  pré-rempli). Mesures : agent 0,96 µs par 5xx gardée, 60 Ko au plus en
  attente, une petite question au serveur toutes les 10 min quand le
  réglage est coupé ; serveur ~195 o par 5xx en base (1 Mo au plus par
  machine), vue 24 h lue en 62 ms au pire ; p95 par site : < 2 Ko/s de
  plus page ouverte ; filtrer sans recharger : une page demandée par
  changement. Migration 0060 (deux tables). Il faut le nouvel agent pour
  les 5xx gardées (un ancien agent marche, sans elles). À essayer :
  ouvrir une alerte « TraficWebErreurs » ; sur Requêtes HTTP, cliquer
  une adresse puis « Bloquer » ; cocher « Garder les erreurs 5xx 24 h »
  et regarder la vue le lendemain ; « Créer une alerte » sur un filtre
  site + 5xx.
- SPEC § 219.16 : **Trafic web › Requêtes HTTP** (14/12, demande « voir
  toutes les requêtes en temps réel avec filtre »). Nouvel onglet entre
  Trafic et Sources : requêtes une à une en direct, filtres (machine,
  site, codes, méthode, chemin, client, logiciel, plus lent que), clic
  sur une valeur pour filtrer, pause, vider, export CSV, 1 000 lignes
  gardées. Le filtre part aux agents : toutes les requêtes qui passent
  sont envoyées (200/s par machine au plus, au lieu de 50 au hasard).
  Le défilé de la page Trafic est retiré (lien vers l'onglet). Mesures :
  agent 1,2 µs par requête filtrée, relevé de 84 Ko/s au pire (limite
  128 Kio) ; serveur 1,8 ms de CPU par seconde au pire (20 machines ×
  200 lignes), hub 24 Mo au pire page ouverte ; navigateur 130 Ko/s au
  pire. Rien de tout cela quand la page est fermée. Il faut le
  nouvel agent pour le filtre côté agent (un ancien agent marche, en
  échantillon). À essayer : ouvrir l'onglet, filtrer « Erreurs »,
  cliquer une adresse, exporter.
- SPEC § 219.15 : **Trafic web rangé en trois pages** (14/12, demande
  « c'est le bazar », solution 1 choisie sur maquettes). Page
  **Trafic** : surveillance seule, bandeau d'une ligne si une source est
  à corriger. Page **Sources** (onglet à côté) : un seul tableau, à
  corriger en haut, cartes « À corriger » avec les lignes à copier,
  machines, pages de métriques. **Réglages › Trafic web** : chemins et
  adresses, ce qui est gardé, effacement. Page d'une machine : onglet
  **Trafic web** (dernière heure, sites, sources). Corrigé : la colonne
  « Suivi » qui sortait de l'écran avec une longue ligne `log_format`.
  Mesures (10 machines, 7 jours) : Sources 2 à 3 ms, Réglages 1 ms,
  page Trafic inchangée ; page d'une machine 11 à 12 ms au lieu de 9 ms
  à la 1re ouverture (+1,7 Mo passagers), 3 à 4 ms ensuite ; agent
  inchangé. À regarder après la mise à jour : les trois pages et
  l'onglet d'une machine qui a un serveur web.
- SPEC § 219.14 : **Trafic web, lot 4 : formats personnalisés, repli
  sur les métriques, aide « à compléter »** (14/12). Carte « Sources
  trouvées » : sous une source illisible ou incomplète, ce qui manque et
  les lignes à copier (nginx, Apache, Traefik, Caddy, HAProxy) ;
  « Format personnalisé » par source (log_format / LogFormat collé tel
  quel, vérifié à la saisie) ; « Pages de métriques » par machine
  (Traefik, Caddy, `stub_status` de nginx ; IP de la machine ou du LAN,
  http, sans redirection), lues seulement si aucun journal du même
  serveur n'est lu. Aide : `docs/aide.md#trafic-web`. Les lots 1 à 4
  partent ensemble (même capacité « web »).
  Mesures : modèle **0,3 µs par ligne** (reconnaissance d'office :
  0,5 µs) ; page Traefik de 100 routeurs (320 Ko) **1,3 ms toutes les
  30 s**, 440 Ko alloués puis rendus, ≈ 10 Ko gardés ; rien quand les
  journaux sont lus. À essayer après la mise à jour : si une source
  reste « format non reconnu », coller son log_format dans « Format
  personnalisé » ; sinon, sur une machine Traefik, me coller la sortie
  de `curl -s http://127.0.0.1:8080/metrics | grep -c '^traefik_router_requests_total'`.
- SPEC § 219.13 : **Trafic web, lot 3 : classements horaires et
  alertes** (14/12). Carte « Classements » de la page (chemins,
  clients avec pays et ⚠, pays, logiciels, codes ; dernière heure
  complète, 24 h, 7 jours), gardés 30 jours ; bouton « Masquer aussi
  l'historique » ; 5 alertes (groupe « web ») : TraficWebErreurs,
  TraficWebLent, TraficWebSilence, TraficWebScan, JournalAccesIllisible.
  Mesures : agent **0,44 µs par requête** (0,61 µs au pire cas ;
  3,0 µs dans une première version), **2,5 Mio** au pire cas (50 sites,
  file pleine ; 8,9 Mio avec une file de 120 envois) ; envoi ≈ 22 Ko par
  heure et par 10 sites ; serveur **2,6 Ko par site et par heure** en
  base (≈ 1,9 Mo par site sur 30 jours ; 9,7 Ko dans une première
  version), page 7 j **27 ms** (0,62 s sans le cumul par jour), 24 h
  63 ms (10 machines × 5 sites). À essayer après la mise à jour du
  serveur et des agents : attendre une heure pleine, ouvrir Trafic web,
  période « 1 h », me dire si la carte « Classements » se remplit ; dans
  Alertes › Règles, le groupe « web » a 5 règles.
- SPEC § 219.12 : **Trafic web, lot 2 : direct et défilé** (14/12).
  Page Trafic web, période « ● En direct » : chiffres et barres par
  seconde, sites, classements des 10 dernières secondes (chemins,
  clients avec pays, logiciels, méthodes, codes), défilé des requêtes
  (« Erreurs seulement »). Carte « Chemins, adresses et défilé »
  (administrateur) : tout couper, ou adresses masquées / non gardées,
  appliqué par l'agent avant l'envoi. Rien n'est gardé en base.
  Mesures : agent **3,1 µs par requête pendant le direct**, rien hors
  direct ; relevé pire cas 24,5 Ko ; serveur pire cas (20 machines
  pleines) 2,6 ms par seconde et **12 Mo** (73 Mo dans une première
  version : réduit à 60 s gardées et le détail sur 10 s). À essayer
  après le lot 1 (même mise à jour du serveur et des agents) : ouvrir
  « ● En direct », faire quelques requêtes sur un site, me dire si elles
  apparaissent dans le défilé en 1 à 2 s.
- SPEC § 220 : **conteneurs en boucle d'une même panne = une seule
  alerte, sur la cause** (demande du 14/12, incident LAPI CrowdSec sur
  « mail »). Dépendances Compose lues par l'agent, et à la main dans
  Alertes › Silences et dépendances › Dépendances des conteneurs :
  `mail/crowdsec -> sonde:LAPI CrowdSec` (régler le code attendu de la
  sonde à 401). Impactés marqués, non envoyés ; « LAPI CrowdSec
  injoignable → crowdsec et cs-firewall-bouncer en boucle » + dernière
  ligne « fatal » / « error ». Dépendance inconnue : une alerte par
  conteneur. Mesures : graphe 2,9 ms par minute (2 000 conteneurs), tour
  0,78 ms toutes les 5 s (200 conteneurs en boucle). À essayer après la
  mise à jour du serveur et de l'agent de « mail » : écrire la ligne,
  puis me dire si le compteur « Dépendances Compose lues » est > 0.
- SPEC § 219.11 : **Trafic web, lot 1** (détection, formats, compteurs
  par minute, page historique, désactivation). À essayer après la mise à
  jour du serveur et des agents :
  1. Réglages › Interface › Modules : cocher « Trafic web » (décoché par
     défaut) ; menu « Trafic web » ;
  2. sur une machine avec nginx / Apache sur l'hôte, en root :
     `bash mirador-agent-install.sh --trafic-web` (droits de lecture,
     rien d'autre ; NPM : ajouter `--trafic-web-dossier /chemin/data/logs`) ;
  3. me coller la carte « Sources trouvées » (ou une capture) et, si
     une source reste « format non reconnu », 3 lignes de ce journal
     (adresses masquées si tu veux).
  Mesures : agent 0,65 µs par ligne texte, 5 à 6 µs en JSON, ≈ 1,1 Mio ;
  page 7 j 1,0 s la première fois (10 machines × 5 sites), puis 4 ms.
  Lots suivants : 2 direct et défilé et 3 classements horaires et
  alertes (faits le 14/12, ci-dessus), 4 formats personnalisés.
  **Cas Pangolin (proxy, 13/12, essai reporté par l'utilisateur)** :
  Traefik en Docker, volume `/opt/pangolin/config/traefik/logs` →
  `/var/log/traefik`, `access.log` en 0644, rotation chaque nuit
  (`.1`, puis `.gz`) ; `traefik.log` = journal général. Détection prévue
  par le volume (destination avec « log », fichier `*access*`) ; à faire :
  `--trafic-web-dossier /opt/pangolin/config/traefik/logs`, suivi Docker
  actif sur l'agent, me coller `sed -n '1,30p'` de `traefik_config.yml`
  (format CLF ou JSON) et `ls -ld` des dossiers parents. Conseil donné :
  `Cookie: drop` et `Set-Cookie: drop` dans `accessLog.fields.headers`
  (en-têtes gardés, fichier lisible par tous).
- SPEC § 218 (retour du 13/12) : après la mise à jour du serveur,
  vue physique du schéma réseau : le switch UniFi est branché
  directement sous fw (Port 12+13), sans « Switch non géré » entre les
  deux ; prendre une alerte en charge : le compteur « Alertes » du menu
  et la pastille de l'icône baissent de 1 (mesuré : 0,08 ms par page).
1. RHEL / Rocky / Alma avec SELinux « enforcing » : installer l'agent, puis
   me coller `systemctl status mirador-agent --no-pager; ls -Z /var/lib/mirador-agent/bin`.
2. Raspberry Pi en système 32 bits : installer l'agent (commande habituelle).
3. Windows : *Machines › Ajouter*, « Machines » = 5, « 30 jours » ;
   télécharger le MSI, puis sur un poste de test, en administrateur :
   `msiexec /i mirador-agent-windows-amd64.msi /qn SERVEUR=… JETON=…`
   (commande affichée) ; approuver le poste ; me coller
   `Get-Service mirador-agent; Get-Content C:\ProgramData\mirador-agent\donnees\agent.log -Tail 20`.
4. GPO (si utile) : MSI + `mirador-deploiement.conf` sur un partage,
   GPO d'installation de logiciel sur une OU de test.

### « Accepter TLS 1.2 » dans l'interface (09/12, demande de l'utilisateur)

Sécurité › Accès : case « Accepter TLS 1.2 (anciens Windows) », appliquée à
chaque connexion sans redémarrage (SPEC § 171). `MIRADOR_TLS_12=oui` reste
possible et l'emporte (case cochée et grisée) ; derrière un proxy, case
grisée. Tests : poignées de main réelles avant / après bascule
(`TestReglageTLS12AChaud`), page et enregistrement (`TestReglageTLS12`).
Consommation : inchangée (une lecture atomique par poignée de main).

### Changer l'adresse du serveur : playbook Ansible / Semaphore (09/12)

`deploy/ansible/mirador-changer-serveur.yml` : change `MIRADOR_SERVEUR` sur
les agents (Linux, Windows) et collecteurs, sans réenrôlement. Vérifie
depuis chaque machine que la nouvelle adresse répond (401) avant d'écrire.
Procédure dans docs/agents.md (FR/EN). Essayé en local (Linux) : mode
vérification sans écriture, bascule, relance sans changement, adresse
injoignable et certificat inconnu refusés (fichier intact), adresse mal
écrite refusée ; ansible-lint profil production : OK. Partie Windows :
lint seulement, **à essayer sur une machine** (mode vérification d'abord).

### « Adresse utilisée » et bandeau « autre adresse » (09/12, demande de l'utilisateur)

Machines : colonne « Adresse utilisée » (nom appelé par chaque machine),
pastille « autre adresse » et bandeau quand ce nom diffère de l'adresse
d'ingestion réglée (SPEC § 172). Tests : `TestAdresseVue`,
`TestHoteAppele` (ingestion), `TestAdresseUtilisee` (page et fiche).
Consommation mesurée : 0,5 µs et 0 allocation par requête, une colonne de
plus dans l'écriture d'une minute ; mémoire et disque inchangés en
pratique. La colonne se remplit à la première requête de chaque machine
après la mise à jour du serveur.

### Revue de sécurité du 09/12 (demande de l'utilisateur)

SPEC § 173 : 1 point élevé (réparation du MSI), 4 moyens (adresse
d'ingestion dans les commandes root, jetons non révocables, « Approuver les
N », dossier ProgramData créé d'avance), 3 faibles, corrigés avec tests
(`TestNormaliserIngestion`, `TestIngestionPiegeeOubliee`,
`TestRevoquerJeton`, `TestMachinesMasse`, `TestAssistantEtModules`,
`TestPingIPAMSeulementLAN`, `TestCommandes`) et deux essais dans la CI
Windows (réparation avec `SERVEUR=`, dossier piégé). **À essayer sur un vrai
poste Windows** : réparation lancée par un compte standard. Consommation :
inchangée (contrôles à l'installation ou à l'enregistrement).

### Proxy HTTP(S) sortant (09/12, demande de l'utilisateur)

SPEC § 174 : `MIRADOR_PROXY` (agent, collecteur), options `--proxy`,
`-Proxy`, `PROXY=` (MSI), réglable dans *Machines › Ajouter* (commandes) et
dans *Configuration des agents* (défaut, groupe, machine), avec retour seul
au réglage local après 5 min sans contact. Tests : `TestLireProxy`,
`TestProxyImpose` (vrai tunnel CONNECT avec identifiant, « direct », proxy
injoignable), `TestAppliquerProxy`, `TestProxyRetourLocal` (échoue si le
retour au réglage local est retiré), `TestProxySelonCapacite`,
`TestPageAjouter`, `TestPreparerMSI` ; CI Windows : `-Proxy` écrit dans
`agent.conf`. Consommation mesurée : binaire de l'agent +8 Kio (9 187 488 →
9 195 680 octets) ; RAM, CPU, disque : rien de mesurable (une goroutine en
attente 5 min au plus quand le proxy vient de l'interface). **À essayer
chez l'utilisateur** s'il a un proxy : une machine installée avec
`--proxy`.

### Agent FreeBSD (09/12, demande de l'utilisateur) **[Validé le 23/12]**

SPEC § 175 : collecte par `sysctl` / `getfsstat` (CPU, charge, mémoire,
swap, systèmes de fichiers, réseau, version), logs de `/var/log/messages`,
script `mirador-agent-install-freebsd.sh` (sh POSIX, service rc.d par
`daemon`), binaires amd64 / arm64 dans l'image et les Releases, commande
dans *Machines › Ajouter*, modèle de surveillance « FreeBSD ». Pas de mise
à jour automatique (binaires Linux seuls signés).

| Partie | Essais |
|---|---|
| Structures C lues à la main | `TestStructuresFreeBSD` (décalages) ; en vrai : CI `freebsd` (VM 14.5 et 15.1), valeurs comparées à `sysctl`, `df`, `swapinfo`, `netstat -ibn` |
| Logs (syslog BSD, rotation, troncature, reprise) | `TestAnalyserSyslog`, `TestSuiviFichier` |
| Script d'installation | `TestScriptFreeBSD` (sh POSIX, pas de bashisme, jeton hors ligne de commande) ; essai local sous `dash` avec commandes FreeBSD simulées (installation, second passage, affichage masqué, désinstallation) ; en vrai : CI `freebsd` |
| Serveur | `TestInstallationFreeBSD` (script public, binaire avec jeton, non signé, ni arm ni collecteur), `TestPageAjouter` (commande et options), modèle (`TestModelesFournis`, e2e : 206 règles) |
| Linux, Windows | inchangés (suite complète ; `GOOS=freebsd` et `windows` vérifiés par `make verif`) |

**Mesures** (objectif agent : < 30 Mio de RAM, < 1 % CPU) :
- binaire : 8,7 Mo (amd64), 8,0 Mo (arm64) ; image du serveur : +16,7 Mo ;
- une ligne de syslog : 0,5 µs, 144 octets alloués ;
- sous FreeBSD (VM de la CI, 2 min 30 de collecte toutes les 15 s,
  serveur injoignable, lots gardés en mémoire) : **15,6 Mio** de RAM
  (RSS) et **0,05 s** de CPU (0,03 %) en 14.5 ; 15,5 Mio et 0,04 s en
  15.1. Objectifs tenus (< 30 Mio, < 1 %) ;
- 1er passage de la CI dans une VM (fe8b144) : mémoire, CPU, disques,
  swap et réseau égaux aux commandes du système ; deux erreurs du script
  d'essai corrigées (heure de démarrage lue sur `usec` au lieu de `sec`,
  agent de mesure pas encore arrêté au contrôle final).
- image FreeBSD de la CI gardée en cache (clé : version + empreinte,
  enregistrée dès le téléchargement) : le miroir de FreeBSD, parfois très
  lent, avait fait échouer deux fois la tâche 15.1 sur main le 09/12.
- CI plus rapide (SPEC § 180) : tests en deux lots (console à part),
  argon2 allégé et gabarits partagés pendant les tests (console : 53 s →
  26 s en local, 253 s avec -race), cache Go par tâche, apt sans man-db
  ni needrestart, mesures courtes sur les branches, release sans attendre
  la 2ᵉ CI après une fusion. Mesuré sur la branche (run 48424916822) :
  **7 min 08 au lieu de ~11 min** ; Windows 7 min (dont MSI 4 min 40),
  FreeBSD 14.5 5 min 45, tests console 5 min, reste 4 min 55, contrôles
  4 min 25 (cache pas encore rempli), apt 9 à 13 s au lieu de 3 min 20.
  2ᵉ passe : Win32_Product remplacé (registre), attentes de 10 s
  raccourcies, console en deux lots, base de test copiée, freebsd-update
  du premier démarrage désactivé en 14.5. Mesuré (run 48428309309) :
  **5 min 02** ; tests « reste » 4 min 46, Windows 4 min 19 (au lieu de
  7 min), contrôles 3 min 48, FreeBSD 15.1 2 min 47, console 2 min 44 et
  2 min 17, FreeBSD 14.5 2 min 01 (au lieu de 5 min 45).
  3ᵉ passe : lot « reste » coupé en deux (serveur, flotte, notif / le
  reste).
- prévision « disque plein » : pas de prévision avant 3 jours
  d'historique (SPEC § 179) ; retour du 09/12, music:/opt/music « plein
  dans 2 j » avec 59 Go libres, juste après une grosse copie.

**À essayer chez l'utilisateur** s'il a une machine FreeBSD : la commande
de *Machines › Ajouter*, puis `service mirador_agent status`.

### Exporteurs Prometheus lus par le collecteur (09/12, demande de l'utilisateur) **[Validé le 23/12]**

SPEC § 178 : page du collecteur › Collecte › « Exporteurs Prometheus ».
Par exporteur : équipement, nom (job), adresse du LAN, intervalle, filtre
« Garder », jeton (https, chiffré), empreinte. Séries rangées sous
l'équipement ; `up` et la cause d'un échec affichées sur la carte.

| Partie | Essais |
|---|---|
| Lecteur (format texte, OpenMetrics) | `TestAnalyser`, `TestAnalyserGarderEtLimites`, `TestAnalyserRefuse` (8 lignes abîmées, page trop grande) |
| Lecture HTTP | `TestLire` (jeton, jeton encore chiffré, empreinte, CA inconnue, 404, port fermé), `TestHorsLAN`, `TestRedirection`, `TestTourner` (succès, échec sans lot partiel) |
| Configuration | `TestExporteursValider` (22 refus, jeton jamais recopié), `TestExporteursJSON` |
| Serveur | `TestExporteursCollecteur` (clé retirée à un ancien collecteur, jeton déchiffré pour lui seul, équipement détaché) |
| Console | `TestExporteursInterface` (ancien collecteur refusé, chiffrement, audit sans jeton, modification sans jeton, « sans jeton », adresse publique, nom réservé, retrait), `TestTexteMotifExporteur` |

**Mesures** (pire cas : 20 exporteurs × 2 000 séries, `TestMesure` avec
`MIRADOR_MESURE=1`, `BenchmarkAnalyser`) :
- page de 2 000 séries : 1,7 ms, 250 Kio alloués ;
- 20 lectures : 64 ms de CPU par minute (0,1 % d'un cœur) ;
- mémoire gardée entre deux tours ~2 Mio ; départs étalés de 2 s (pic
  ~2,5 Mio, ~13 Mio si les 20 lisaient ensemble) ;
- binaire du collecteur +40 Kio (9 691 296 → 9 732 256 octets) ; rien
  sans exporteur réglé.

Objectifs tenus. **À essayer chez l'utilisateur** : mettre à jour le
serveur et le collecteur, puis lire un node_exporter ou l'exporteur NUT
d'un équipement rattaché.

### Connexion unique OpenID Connect (09/12, demande de l'utilisateur) **[Validé le 23/12]**

SPEC § 177 : réglée dans *Réglages › Connexion unique* (Keycloak,
Authentik, Entra ID, Google…). Client OIDC écrit avec la bibliothèque
standard (code + PKCE, jeton d'identité vérifié). Comptes liés à une
identité ; création et rôle admin par groupe en option ; « Lier mon
compte » dans *Mon compte* ; 2FA de mirador gardée pour les admins.

| Partie | Essais |
|---|---|
| Client OIDC | `TestParcoursOIDC` (RS256, PS256, ES256, EdDSA ; 15 refus : none, HS256, audience, azp, émetteur, dates, nonce, clés), changement de clé, `TestDecouverteEtSecretPost` |
| Console | `TestConnexionUnique` : faux fournisseur local, bouton, création, reconnexion, admin refusé par le nom, domaine, state, autre navigateur, groupe admin → 2FA, liaison avec jeton CSRF, identité déjà liée, groupe requis, compte désactivé |
| Réglages | adresse sans HTTPS refusée, code 2FA, traductions |

**Mesures** : binaire du serveur +130 Kio ; mémoire et CPU : rien quand
désactivée, une connexion = 2 requêtes au fournisseur (+1 par heure pour
la découverte et les clés). **À essayer chez l'utilisateur** s'il a un
fournisseur d'identité.

### Comptes limités à un site ou à un groupe (09/12, demande de l'utilisateur) **[Validé le 23/12]**

SPEC § 176 : réglé dans *Utilisateurs › Modifier › Accès* (sites ou
groupes, comptes « lecture »). Le compte ne voit que Machines, Alertes et
Logs de son périmètre ; autres pages refusées (liste blanche de routes).
Filtres aux points de passage uniques : liste des machines, source des
métriques (toute requête PromQL), recherche de logs, alertes en SQL.

| Partie | Essais |
|---|---|
| Routes, menu, accueil | `TestComptePerimetre` : 10 pages refusées (403), « / » → /machines, menu réduit |
| Machines, alertes, logs | même test : liste, fiche hors périmètre (404), historique, filtre forcé, export des logs, machine déplacée |
| Métriques et cache commun | `TestPerimetreMetriques` : 3 requêtes PromQL × 4 comptes dans un ordre qui piège le cache, valeurs d'étiquette |
| Formulaire et lecture | `TestPerimetreDuFormulaire` (sites ou groupes, 20 au plus, valeur abîmée = aucune machine) |
| Contrôle | les tests échouent si le filtre est retiré |

**Mesures** : ~50 µs et ~23 Kio par page d'un compte limité (1 500
machines, `BenchmarkPerimetre`) ; rien pour les autres comptes ; une
colonne en base. **À essayer chez l'utilisateur** : créer un compte
lecture limité à un site, s'y connecter.

### Site de présentation (09/12, demande de l'utilisateur)

Dépôt `prohand/mirador-stack.github.io`, branche `claude/dreamy-edison-kpz8z6` :
site statique en anglais (`index.html`, `docs/`) et en français (`fr/`,
`fr/docs/`), sans script ni ressource externe. Accueil sombre généré par
`outils/construire-accueil.py`, documentation générée depuis `docs/` par
`outils/construire-docs.py` (claire ou sombre selon l'appareil). Aucun
débordement à 390 px (24 pages vérifiées). Captures prises sur une démo locale
(serveur + 4 agents Debian, Rocky, Leap en conteneurs, installés avec un jeton
de déploiement et une autorité interne `--ca`), jeton masqué. Rien n'est
publié tant que la branche n'est pas fusionnée dans `main` et Pages activé.

### Revue de sécurité et de bugs du 10/12 (SPEC § 181) **[Publiée en 0.7.5, validée le 23/12]**

Audit complet (6 zones), puis correction de tous les points : 4 élevés
(script d'installation menant un agent compromis à root, session OIDC
gardée après une promotion admin, mémoire du serveur saturée par un token,
mémoire du collecteur saturée par une réponse UniFi), une vingtaine de
moyens et de faibles. Chaque correction a un test qui échoue sur l'ancien
code. `go vet`, gosec (0 alerte), staticcheck, `go test -race ./...`
passent ; compilation Linux amd64/arm64/arm, FreeBSD, Windows vérifiée.

**Mesures (bancs et tests, sur ce conteneur)**

| Cas | Avant | Après |
|---|---|---|
| Serveur : 2 000 séries à étiquettes géantes | +262,5 Mo de tas | +0 (ignorées) |
| Serveur : pire cas permis par machine | +19,8 Mo | +6,0 Mo (quota) |
| Agent : check fichier `/*/*/*/*/*/*` | 308 Mio | mémoire constante |
| Collecteur : réponse UniFi de 16 Mio | 838 Mio gardés | 0,7 Mio alloués |
| Collecteur : `/vlans` Leazone de 8 Mio | 67 Mio gardés | 0 |
| Notifications : 300 rechargements ratés | +900 goroutines | 0 |
| IPAM « libres » d'un /8 | ~0,4 s de CPU | < 20 ms |
| Syslog : une ligne | 310 ns | 360 ns |
| Logs : valeur nouvelle (liste pleine) | 4,06 µs | 0,41 µs |
| Motifs : une ligne (seau plein) | 110 µs | 6,1 µs |

Objectifs de consommation : rien n'augmente en usage normal, les maxima
baissent. **À remesurer chez l'utilisateur après installation** (RAM et
CPU du serveur sur le VPS, agent de srv-test, collecteur).

**Changements visibles**
- Script d'installation : refus si le dossier de l'agent ou `bin` est un
  lien ; la désinstallation supprime tout `bin`.
- Changement de rôle : la personne visée est déconnectée.
- « Lier mon compte » (OIDC), « Fermer » et « Oublier » une session d'un
  autre (page Sécurité) : code 2FA demandé.
- Écoute des agents (9440) derrière un proxy : seulement le proxy
  (`MIRADOR_AGENTS_SEULEMENT_PROXY=non` pour l'ancien comportement).
- Check « fichier » : joker seulement dans le nom du fichier.
- Import : les secrets chiffrés (collecteur, notifications) sont à
  ressaisir si la destination change ou s'ils viennent d'un ancien export.
- Olvid : adresse privée ou nom de conteneur sans point seulement.
- Serveur qui démarre même avec un canal mal réglé (« en panne : réglage
  invalide »).

**Commandes à lancer sur une machine de test, après mise à jour de l'agent**
(résultats à coller dans une nouvelle session) :

```bash
# 1. Faux signal systemd envoyé par un compte ordinaire : rien ne doit
#    apparaître (ni dans le journal de l'agent, ni dans l'interface).
gdbus emit --system --object-path /org/freedesktop/systemd1/unit/nginx_2eservice \
  --signal org.freedesktop.DBus.Properties.PropertiesChanged \
  org.freedesktop.systemd1.Unit "{'ActiveState': <'failed'>}" "@as []"
journalctl -u mirador-agent --since "-2 min" --no-pager | tail -5

# 2. Faux SSH et faux noyau (compte ordinaire) : aucun événement SSH,
#    compteur OOM inchangé.
logger -t sshd "Accepted password for root from 203.0.113.9 port 4242 ssh2"
logger -t kernel "Out of memory: Killed process 1 (essai)"
journalctl -o json --output-fields=_UID,_COMM,SYSLOG_IDENTIFIER -n 2 --no-pager

# 3. Champs lus pour le vrai sshd : _UID = "0", _COMM = sshd ou sshd-session.
journalctl -u ssh -u sshd -o json --output-fields=_UID,_COMM -n 3 --no-pager
```

### Revue de l'interface du 10/12 (SPEC § 182) **[Publiée en 0.7.5, validée le 23/12]**

Parcours de la démo (360 pages) puis correction de tous les bugs trouvés
et des améliorations A1 à A12. Branche `claude/interface-web-1012`, qui
part de la branche de sécurité (§ 181). `go vet`, gofmt, `go test -race
./...`, `node --check` passent ; essai en vrai sur la démo avec un
navigateur (pages principales, fiche machine, téléphone 390 px, aucune
erreur console).

**Mesures (démo, sur ce conteneur)**

| Cas | Avant | Après |
|---|---|---|
| `/logs` envoyé | 187 Kio | 14 Kio (gzip) |
| `/rules` envoyé | 119 Kio | 11 Kio |
| `/` envoyé | 37 Kio | 8 Kio |
| Requêtes par page, cache chaud | 5 | 1 |
| Page sans courbe | uPlot + graphes + passkey | ~40 Kio gzip de moins |
| CPU gzip niveau 5, page de 250 Kio | – | ~0,5 ms |
| Mémoire par compression en cours | – | ~800 Kio (pool) |
| Vue retenue (fiche, accueil Ruche…) | page construite 2 fois | 1 fois |
| mirador.js + mirador.css (gzip) | 96,4 Kio | 100,9 Kio |

Objectifs de consommation : le serveur fait moins de travail (plus de
double construction de page, moins de requêtes) ; la compression coûte
moins d'une milliseconde par page. **À remesurer chez l'utilisateur
après installation** (CPU du serveur sur le VPS).

**Changements visibles**
- Courbes à l'heure réglée dans mirador ; CSV en `2026-12-10T11:12:00+01:00`.
- Période, Résumé/Ruche, vue des conteneurs et vue des alertes suivent le
  compte (tous les appareils). /logs s'ouvre toujours sur 1 h.
- Plus de liens morts (collecteur, règle renommée, machine IPAM absente).
- Alertes : filtres gardés en changeant de page, tuiles qui filtrent,
  « Plus récentes / Plus anciennes ».
- Confirmation avant de supprimer une maintenance, un utilisateur, une
  machine ; boutons grisés pendant un envoi ; avertissement en quittant
  un formulaire modifié.
- Écran mural et page de statut : « mis à jour il y a N s », restent
  affichés si le serveur redémarre.
- Page des envois paginée, avec filtres et « Voir ».
- Raccourcis : « / » (filtre), « ? » (liste), « ⌘ K » sur Mac.
- Menu « Trier » sur téléphone pour les alertes et le parc.
- Impression propre ; libellés harmonisés ; application installée en
  anglais pour un compte en anglais.
- Les tris de tableaux déjà retenus sont perdus une fois (nouvelle clé).

### Retours du 10/12 : direct, sondes, seuils, onglet Système, mises à jour de sécurité (SPEC § 183) **[Publiés en 0.7.7 à 0.7.9, validés le 23/12]**

- **Direct** : « la vue en direct ne marche plus » après la mise à jour en
  0.7.5. Reproduit en local (serveur 0.7.5, agents 0.7.3 et 0.7.5,
  Playwright) : direct OK avec les deux agents ; après un redémarrage du
  serveur, page bloquée sur « connexion à l'agent… », 300 s sans relevé.
  Cause : 200 vide à l'arrêt, attente de 5 min de l'agent, demande de 30 s
  expirée. Pas lié aux versions. Corrigé : demande posée tant que la page
  regarde ; 503 à l'arrêt ; message de reprise sur la page ; nouvel essai
  rapide de l'agent. Vérifié de bout en bout : agent 0.7.3 → reprise seule
  5 min 33 après la coupure, sans recharger ; agent corrigé → 10 s.
- **Sondes** : tuiles OK, En échec, Lentes cliquables (filtre).
- **Seuils par machine** : bouton « Seuils d'alerte » sur la page de la
  machine, texte clair (cette machine seulement), 4 seuils Linux de plus
  (trafic sortant, erreurs réseau, swap, I/O disque).
- Contrôles : gofmt, `go vet ./...`, `go test -race ./...` OK.
- Mesures : rien ne change en marche normale (une règle de plus par
  minute, quelques demandes de plus de l'agent pendant une coupure du
  serveur seulement).
- **À essayer chez l'utilisateur après la prochaine version** : mettre à
  jour le serveur, ouvrir la page d'une machine tout de suite : message de
  reprise, puis courbes en 6 min au plus sans recharger (quelques secondes
  avec un agent à jour).

### Page Alertes : « Vérifier » sur chaque ligne, prochain contrôle (SPEC § 184) **[Publié en 0.7.10, validé le 23/12]**

- **0.7.10** (10/12, PR #161, avec la mise à jour Dependabot #152 :
  golang.org/x/crypto 0.60.0, golang.org/x/sys 0.51.0) : binaires et image
  signés. Serveur puis agents ; relancer le script d'installation de
  l'agent sur les machines Docker (relais avec `/events`, SPEC § 185).
- Bouton « ↻ Vérifier » sur chaque alerte d'une machine à agent (page
  Alertes, vues par machine, règle et site), sans recharger la page.
- Résultat **instantané** : alertes réévaluées dès l'arrivée du relevé
  demandé (accusé de l'agent puis premier lot reçu), et non plus 6 s
  après ; message au-dessus de la liste. Rien à changer sur les agents.
- « prochain contrôle dans 42 s » sous chaque alerte (compte à rebours).
- Moteur : un réveil trop rapproché est repoussé au lieu d'être perdu.
- Contrôles : `make verif` OK, `go test -race ./internal/server/...` OK,
  nouveaux tests (moteur, flotte, console), essai du script dans
  Chromium (bouton, suivi, message, compte à rebours).
- Mesures : +24 ns par lot de métriques reçu (0 allocation), +30 ns par
  ligne de la page Alertes ; par clic, 35 lectures d'état au plus
  (0,45 ms chacune). Objectifs inchangés, tenus.
- **À essayer chez l'utilisateur après la prochaine version (serveur
  seulement)** : arrêter un conteneur de test sur une machine, attendre
  l'alerte, le relancer, cliquer « ↻ Vérifier » sur la page Alertes : la
  ligne doit disparaître en quelques secondes avec « … vérifiée : plus
  aucune alerte en cours ».

### Conteneurs Docker vus en direct par l'agent (SPEC § 185) **[Publié en 0.7.10, validé le 23/12]**

- L'agent suit `GET /events` de Docker (par le relais en lecture seule) :
  conteneur arrêté, démarré, tué faute de mémoire, malade → relevé tout
  de suite (Docker compris) et serveur prévenu ; alertes réévaluées dès
  ce relevé. Avant : jusqu'à 2 min ; maintenant : quelques secondes.
- Pannes notées (code non nul sans arrêt demandé, OOM, santé) ; arrêts
  demandés (`docker stop`, `rm -f`, compose), démarrages et conteneurs
  ponctuels : non notés. Relevés urgents possibles toutes les 5 s (au
  lieu d'un par 30 s).
- Relais du script d'installation : `/events` ajouté à la liste blanche.
- Contrôles : `make verif`, `go test -race` (agent, serveur, script) OK ;
  essai **réel** avec Docker 29 et le relais HAProxy du script : plantage
  → panne « code 3 », stop/relance/rm -f → changements, événements vus en
  moins de 50 ms.
- Mesures : agent ≈ 70 Kio au repos (flux ouvert), 0 CPU ; 2,1 µs et 2
  allocations par événement. Objectifs tenus.
- **À faire chez l'utilisateur après la prochaine version** : mettre à
  jour le serveur **puis** les agents ; sur chaque machine Docker,
  **relancer le script d'installation de l'agent** (relais recréé avec
  `/events`). Vérifier : `journalctl -u mirador-agent | grep -i "événements Docker"`
  ne doit rien montrer ; arrêter puis relancer un conteneur de test :
  l'alerte s'ouvre puis se ferme en quelques secondes.

## Dépôt public sans infos personnelles (11/12)

- Domaine, adresse du VPS, hébergeur et noms de machines propres au parc
  remplacés par des exemples (`exemple.org`, plages de documentation,
  `pbs1`, `ancien-collecteur`, `dhcp1/2/3`), code, tests et docs compris.
- `docs/migration/` supprimé (propre à l'ancienne stack). Le vhost nginx
  des agents est maintenant dans `docs/proxy-inverse.md`. Les renvois à
  `docs/migration/` dans SPEC et PROGRES sont de l'historique.
- Historique Git réécrit (`git filter-repo`) : ces infos et `docs/migration/`
  n'y sont plus. Les copies gardées par GitHub dans les pull requests
  fermées ne s'effacent qu'à la demande du propriétaire (support GitHub).
- Tests : `go test ./...` réussi. Coût RAM / CPU : aucun (textes seulement).
- 11/12 : CI rouge après la réécriture. `gofmt` (alignement de deux tests
  après le changement d'IPv6) ; failles Go publiées le jour même
  (GO-2026-7037 à 7052) : Go 1.27.5 et `golang.org/x/net` v0.64.0.
  `make verif`, `govulncheck` et `go test ./...` réussis.

## Alerte UniFi en double (11/12, SPEC § 186) **[Validé le 23/12]**

- L'ancienne règle `UnifiMiseAJourDisponible` (regroupée par `name`, sans
  machine) n'était pas coupée par le modèle UniFi qui la remplace : deux
  alertes pour le même firmware. Corrigé dans le moteur d'alertes.
- Tests : `go test ./...` et `make verif` réussis. Coût RAM / CPU :
  négligeable (un `group()` par règle remplacée).

## IPAM : nom UniFi des appareils hors ligne (11/12, SPEC § 187) **[Validé le 23/12]**

- Le collecteur lit aussi les clients connus d'UniFi (`rest/user`, noms
  saisis), l'IPAM nomme par MAC les adresses sans nom, même hors ligne
  (ex. l'aspirateur vu par ARP).
- Mesure : 7 ms de CPU et ~360 Kio alloués par lecture de 5 000 clients,
  une fois toutes les 10 min (objectifs tenus).
- Tests : `go test ./...`, `make verif` réussis.

## Repères de changements : tableaux et page d'alerte (11/12, SPEC § 188, § 189) **[Validé le 23/12]**

- Tableaux : pointillés des changements (paquets, noyau, conteneurs…) des
  machines de chaque courbe, nom de la machine au survol.
- Page d'une alerte : bloc « Changements avant l'alerte » (24 h) et
  repères sur la courbe.
- Mesure : 0,2 ms et 25 Kio par courbe de tableau (180 000 changements en
  base, 50 machines dans la courbe), gardé 30 s (objectifs tenus).
- Tests : `go test ./...`, `make verif`, gosec réussis.

## « Inhabituel pour cette heure-ci » (11/12, SPEC § 190) **[Validé le 23/12]**

- Habitude du CPU, de la mémoire, du réseau et du disque de chaque
  machine pour chaque heure de la journée (14 derniers jours) ; alertes
  Inhabituel / InhabituelBas (info, 30 min) ; zone grise sur les courbes
  CPU et Mémoire de la fiche machine.
- Mesure (50 machines, 14 jours) : 0,5 s de CPU une fois par jour, 2,5 ms
  toutes les 5 min, 150 Kio gardés, 12 séries au plus par machine
  (objectifs tenus).
- Tests : `go test ./...`, `make verif`, gosec réussis.

## Revue de l'interface du 11/12 (SPEC § 191) **[Validé le 23/12]**

- 450 pages parcourues (bureau et téléphone) : aucune erreur JavaScript,
  aucun débordement. 4 bugs corrigés (lien mort vers le serveur, jauges
  vides des Réglages, « 1.797e+09 », tutoiement). Améliorations proposées
  à l'utilisateur.
- Tests : `go test ./...`, `make verif` réussis.

## Améliorations de l'interface (SPEC § 192) **[Validé le 23/12]**

- Alertes : alertes passées repliées (ouvertes avec un filtre) ; page
  téléphone de ~37 000 px à 3 700 px.
- Machine : tableaux vides regroupés (sauf « liste vide = tout va bien »),
  sections entièrement vides masquées et nommées en bas.
- Réglages : état sur Mise à jour du serveur, Page de statut, IPAM, SSO.
- Historique des alertes : pas de valeur pour les règles oui/non, unité
  tirée du paramètre du modèle.
- Coût : < 1 ms par affichage de la page Alertes (100 lignes) ; rien
  d'autre côté serveur.
- Tests : `go test ./...`, `make verif`, gosec réussis.

## Navigation (SPEC § 193) **[Validé le 23/12]**

- Fil d'Ariane en haut de chaque page de détail (remplace 6 « ← … »).
- Ctrl+K complet : réglages, modèles, audit, IPAM, règles par libellé,
  « Ajouter une machine ». Pages récentes et favoris : existaient déjà.
- Titres lisibles (règle, alerte) ; h1 sur les pages de détail pleines.
- Coût : négligeable (liste Ctrl+K 4 Kio compressés, à l'ouverture).
- Tests : `go test ./...`, `make verif`, gosec réussis.

## Diagnostic de l'agent (SPEC § 194) **[Validé le 23/12]**

- `mirador-agent -diagnostic` et `mirador-collector -diagnostic` :
  adresse, proxy, DNS, TCP, TLS, token, heure, tampon ; verdict et
  « à faire » en français ; code 1 si bloqué.
- Une seule requête au serveur, en lecture ; token jamais affiché.
- Coût : +60 Kio de binaire ; rien quand le service tourne.
- Tests : `go test ./...`, `make verif`, gosec réussis.

## Coupures d'envoi (SPEC § 195) **[Validé le 23/12]**

- L'agent note ses coupures d'envoi (début, fin, cause) et les envoie au
  retour de la liaison ; fiche machine › Activité : « 11/12 15:01 →
  15:34 · 33 min · délai dépassé vers le serveur ».
- Migration 0057 (table `coupures_envoi`, 30 jours, 100 par machine).
- Coût : rien tant que l'envoi marche ; une petite requête par coupure.
- Tests : `go test ./...`, `make verif`, gosec réussis.

## Renouvellement du token (SPEC § 196) **[Validé le 23/12]**

- Token d'agent changé tout seul tous les 90 jours ; l'ancien reste
  valable jusqu'au premier usage du nouveau, puis 24 h. Jamais de blocage.
- Migration 0058 (`tokens.expire_le`, `tokens.remplace_id`).
- Coût : une petite requête par jour et par agent.
- Tests : `go test ./...`, `make verif`, gosec réussis.

## Services trouvés sur le LAN (SPEC § 197) **[Validé le 23/12]**

- Les collecteurs essaient une fois par jour 17 ports courants sur les
  appareils de leur table ARP ; la page Sondes propose d'en faire des
  sondes en un clic. Coupé par défaut (Réglages › IPAM).
- Ports et adresses jamais choisis par le serveur.
- Coût mesuré : 1,6 s et 1,5 Mio (rendus) pour 64 appareils ; une série
  par port ouvert, un point par jour.
- Tests : `go test ./...`, `make verif`, gosec réussis.

## Proxmox Backup Server (SPEC § 198) **[Validé le 23/12]**

- Fiche du PBS › Système : place de chaque datastore, dernière sauvegarde
  complète et nombre d'instantanés par VM / CT ; alerte
  SauvegardePBSAncienne (36 h). Lu par l'assistant root, sans API.
- Coût mesuré : 1,9 ms et 715 Kio par passage (50 groupes × 60).
- À vérifier sur ton PBS après la mise à jour de l'agent (15 min après) :

  ```
  sudo systemctl start mirador-agent-root.service
  sudo python3 -c "import json; d=json.load(open('/run/mirador-agent/root.json')); print(d.get('format'), json.dumps(d.get('pbs'), indent=1)[:3000])"
  ```

  Attendu : `8`, puis tes datastores et groupes (vm/…, ct/…).
- Tests : `go test ./...`, `make verif`, gosec réussis.

## Cartes de gestion iDRAC / iLO / IPMI (SPEC § 199) **[Validé le 23/12]**

- Page du collecteur › Collecte › « Cartes de gestion » : santé,
  températures, ventilateurs, alimentations, consommation des serveurs,
  en Redfish (cartes récentes) ou IPMI (anciennes). Lecture seule.
- Fiche de l'équipement : bloc « Matériel » ; 4 alertes.
- Nouvelle dépendance `github.com/bougou/go-ipmi` (Apache-2.0) :
  collecteur **+568 Kio**. govulncheck : voir ci-dessous.
- Coût mesuré : 0,9 ms et 71 Kio par lecture Redfish (toutes les 2 min).
- Testé sur simulations seulement (pas de carte chez toi).
- Tests : `go test ./...`, `make verif`, gosec réussis.

## Pages plus rapides : R1 et R2 (SPEC § 200) **[Validé le 23/12]**

- R1 : Chrome / Edge préchargent une page quand la souris reste sur son
  lien ; le clic l'affiche aussitôt. Exports, téléchargements, flux en
  direct et connexion exclus.
- R2 : les 4 premières courbes d'un tableau arrivent avec la page (une
  demande de moins par courbe). +24 Kio avant gzip pour 4 courbes.
- Tests : `go test ./...`, `make verif`, gosec réussis.

## Sauvegarde Proxmox en échec : alerte d'office (SPEC § 201) **[Validé le 23/12]**

- Règle **SauvegardeProxmoxEnEchec** (critique), active sans rien cocher :
  une alerte par VM en échec, ou par travail si l'échec arrive avant les
  VM. Se ferme à la sauvegarde réussie suivante. Serveur seulement.
- Coût : une règle de plus, négligeable.
- Tests : `go test ./...`, `make verif`, gosec réussis.

## Machines exclues d'une règle (SPEC § 202) **[Validé le 23/12]**

- Règles › « Exclure… » (ou sur une alerte : « Ne plus alerter pour X
  avec cette règle ») : cocher les machines. Pas de date de fin, aussi
  pour les règles des modèles. L'alerte en cours de la machine se ferme.
- Grand parc : un champ avec suggestions (pas une case par machine) ;
  un groupe ou un site entier s'exclut aussi (« groupe:X », « site:X ») et
  suit le parc (machine ajoutée plus tard au groupe : exclue aussi).
- Code 2FA (ou mode administration), audit dans Règles › Modifications.
- Coût : négligeable (petite table lue quand les règles changent).
- Tests : `go test ./...`, `make verif`, gosec réussis.

## Page Règles plus simple (SPEC § 203) **[Validé le 23/12]**

- Groupes repliés sauf alerte ou erreur ; recherche et filtres ;
  4 colonnes ; import / export dans son onglet.
- Tests : `go test ./...`, `make verif`, gosec réussis.

## Grand parc : listes de machines (SPEC § 204) **[Validé le 23/12]**

- Sécurité (adresses SSH connues), Nouvelle règle (cible), Dépendances
  (parent) : champs avec suggestions, sans doublon.
- Tests : `go test ./...`, `make verif`, gosec réussis.

## Destinataires par site ou groupe (SPEC § 205) **[Validé le 23/12]**

- Réglages › Notifications : pour un site ou un groupe, une conversation
  Telegram, des adresses e-mail ou un sujet ntfy **en plus**. Seules les
  alertes de leurs machines leur sont envoyées ; le canal principal
  reçoit toujours tout.
- Coût : rien sans destinataire ; sinon une lecture de la table des
  machines par message.
- Tests : `go test ./...`, `make verif`, gosec réussis.

## « Vérifier » de la page Alertes : 404 corrigé (SPEC § 206) **[Validé le 23/12]**

- Cause : le champ caché « action » du formulaire cachait son adresse
  pour le script ; la demande partait vers une page introuvable.
- Coût : aucun.
- Tests : `go test ./...`, `make verif`, gosec réussis ; essai réel
  dans un navigateur (serveur de démo).

## Point de couleur des groupes d'alertes (SPEC § 207) **[Validé le 23/12]**

- Le point suit maintenant les couleurs du thème (comme la pastille et
  les tuiles), en mode clair comme en sombre.
- Coût : aucun.
- Tests : `go test` (console), `make verif` réussis ; couleurs comparées
  dans un navigateur.

## Couleur du compteur « Alertes » du menu (SPEC § 208) **[Validé le 23/12]**

- Le compteur suit l'alerte la plus grave : rouge, orange ou bleu (info
  seule). Avant : toujours rouge.
- Coût : aucun.
- Tests : `go test ./...`, `make verif`, gosec réussis.

## `mirador.js` découpé en 28 parties (SPEC § 213) **[Validé le 23/12]**

- `statique/js/NN-name.js`, une partie par sujet ; recollées au démarrage
  en un seul `/static/mirador.js` (rien ne change pour le navigateur).
- Code identique octet pour octet (hors en-têtes ajoutés).
- Coût : +0,6 Kio compressé, ~0,2 Mio de RAM, 0,1 ms au démarrage.
- Tests : `go test ./...`, `TestScriptMiradorParties` (avec `node
  --check`), 37 pages ouvertes dans Chromium sans erreur.

## Schéma réseau, lot 1 (SPEC § 214) **[Validé]**

- Nouvelle page **Schéma réseau** (`/network-map`), dans le menu après
  IPAM, dessinée toute seule :
  - **Logique** : Internet → site → un cadre par sous-réseau de l'IPAM
    avec ses adresses ; inconnus en orange, machines en alerte en rouge ;
  - **Hébergement** : hôte Proxmox → VM et LXC → conteneurs ; hôtes
    Docker → conteneurs ; « + N autres » au-delà de 10 VM.
- Clic sur un élément : volet de détail à droite. Aucun JavaScript
  nécessaire.
- VM reliée à sa machine du parc par le **nom** (sans majuscules ni
  domaine).
- Refusée aux comptes limités à un site ou un groupe (comme l'IPAM).
- Coût (200 machines, 2 000 adresses, 100 invités, 300 conteneurs) :
  11 à 35 ms par page, 6 à 8 Mio de mémoire passagère, rien de gardé.
- Tests : `go test ./...`, `make verif`, gosec réussis ; essai réel dans
  Chromium (clair et sombre), sans erreur.
- Retours du 12/12 :
  - module **désactivable** : décoché, la page répond 404 et rien n'est
    calculé (SPEC § 214.5) ;
  - **générique** : hébergement par sources (une par plateforme), plan
    revu pour toutes les marques (SPEC § 214.4).

## Schéma réseau, lot 2 : vue physique (SPEC § 214.6) **[Validé le 13/12]**

- **SNMP compatible au maximum** (collecteur) : v1, v2c (communauté) et
  v3 aux trois niveaux ; SHA-256/512/384/224, SHA, MD5 ; AES, AES-192,
  AES-256 (et variantes Cisco), DES. Défaut inchangé : v3 `authPriv`.
  Badges « non chiffré » / « faible » dans la liste. Essai réel contre
  net-snmp 5.9 (sandbox) : 13 combinaisons sur 13.
- **Topologie par les normes** (toutes marques), relevée toutes les
  5 min si le module est actif : LLDP (et LLDP-V2), CDP, table des MAC
  (Q-BRIDGE, BRIDGE), IF-MIB (nom, vitesse, état).
- **UniFi** en plus : uplink des équipements, port des clients filaires,
  borne des clients Wi-Fi.
- **Onglet Physique** (câbles, ports) : Internet → routeur → switchs →
  appareils, ports et vitesses ; switch non géré déduit (pointillés) ;
  VM sans agent rattachées par leur MAC virtuelle ; « N clients Wi-Fi » ;
  cadre « Branchement inconnu » ; volet (branché sur, port, vu par…).
- **Alerte `LienPlusLent`** (avertissement) : port branché sous sa
  vitesse des 7 derniers jours depuis 15 min ; lien en orange.
- **Le collecteur doit être mis à jour** (capacité `snmp2`) : un ancien
  collecteur garde seulement ses cibles v3 `authPriv`, sans topologie.
- Coût mesuré :
  - serveur, cas extrême (10 switchs de 48 ports, ~600 appareils,
    200 switchs non gérés) : 27 ms par page (cache gardé), 65 ms (vidé),
    12 à 14 Mio passagers, rien de gardé ;
  - collecteur : 2,9 ms de CPU et 2 Mio passagers par switch de
    48 ports toutes les 5 min (≈ 0,001 % d'un cœur) ;
  - stockage : ~1 100 séries de plus par switch de 48 ports.
  - Objectifs RAM/CPU respectés (rien de permanent ajouté).
- Tests : `go test ./...` réussi ; essai réel dans Chromium (clair et
  sombre, CSP active), sans erreur dans la console.
- Reste : lot 3 (autres hyperviseurs), lot 4 (exports, zoom).

## Schéma réseau : onglet « Débits (direct) » (SPEC § 214.7) **[Validé le 13/12]**

- Nouvel onglet **Débits (direct)** (maquette validée le 13/12) : le
  schéma physique avec le débit de chaque lien (↓ vers l'appareil,
  ↑ vers son parent).
  - Couleur selon l'occupation : vert < 50 %, orange 50 à 80 %,
    rouge > 80 % ; gris si inconnu.
  - Débit WAN sur le nuage Internet (routeur avec agent).
  - Chiffres : Internet, liens saturés, liens chargés, plus gros débit.
  - Volet : liens les plus chargés ; clic sur un appareil : débit et
    courbe de la dernière heure.
- Mise à jour toutes les **30 s**, seule la zone du schéma est
  rechargée ; arrêt tout seul au bout de **15 min** (la session n'est
  pas gardée ouverte sans fin), lien « Arrêter ».
- Rien de nouveau à collecter : compteurs SNMP (IF-MIB), UniFi et
  carte principale des agents, déjà relevés.
- Coût mesuré (cas extrême : 10 switchs de 48 ports, 200 machines) :
  87 ms par page (cache vidé), 29 ms (gardé), 13 à 17 Mio passagers,
  rien de gardé ; ≈ 0,3 % d'un cœur par écran ouvert. Coût nul sans
  page ouverte. Objectifs RAM/CPU respectés.
- Tests : `go test ./...`, `make verif` réussis ; essai réel dans
  Chromium (clair et sombre, CSP active), rechargement partiel et arrêt
  au bout de 15 min vérifiés, sans erreur.

## Schéma réseau, lot 3 : ESXi, Hyper-V, adapté au parc (SPEC § 214.8) **[Validé le 13/12]**

- **Tout s'adapte aux sites et au parc** (maquette validée le 13/12) :
  seulement les onglets qui ont des données, un cadre par site, un nuage
  Internet par routeur, chiffres du haut selon les sources présentes.
- **ESXi / vCenter par l'API vSphere**, lu par le collecteur : bloc
  « Hôtes VMware » de la page du collecteur (compte « Lecture seule »,
  mot de passe chiffré, certificat épinglable). VM, hôte, banques de
  données, instantanés. Client SOAP écrit à la main (pas govmomi).
- **Hyper-V par l'agent Windows** (WMI, SELECT seulement) : VM, vCPU,
  mémoire de démarrage, charge, système, services d'intégration,
  **points de contrôle**.
  - **Droits** : l'agent reste sans droits par défaut ; Hyper-V est alors
    signalé « VM non lues : droits à donner ». Pour lire les VM, ajouter
    `NT SERVICE\mirador-agent` au groupe « Administrateurs Hyper-V »
    (commande dans l'aide). Ce groupe peut aussi agir sur les VM :
    choix validé le 13/12 (rien par défaut, ajout à la main).
- **Alerte** *InstantaneAncien* : instantané ou point de contrôle de plus
  de 7 jours (217 règles, 214 actives).
- **Mesures** :
  - collecteur, une lecture vSphere : 20 VM → 5,6 ms et 0,44 Mio
    alloués ; 600 VM → 111 ms et 11,6 Mio (passagers) ; ≈ 0,005 % d'un
    cœur pour 20 VM toutes les 2 min ;
  - binaires : collecteur +156 Kio, agent Windows +157 Kio ;
  - serveur : 3 requêtes de plus par vue Hébergement (cache de 20 s),
    6 à l'ouverture du volet d'un hôte ; rien sans ESXi ni Hyper-V.
  - Objectifs RAM/CPU/I/O respectés.
- **Tests** : `go test ./...` réussi ; client vSphere essayé contre le
  simulateur officiel vcsim (ESXi seul, vCenter de 600 VM, mauvais mot de
  passe, session expirée, instantanés). Lecture WMI : compilée et
  vérifiée pour Windows, calculs testés sous Linux.
- **Pas essayé sur du vrai matériel** (ni ESXi ni Hyper-V chez
  l'utilisateur). Si un jour il y en a un, à coller dans une nouvelle
  session :
  - ESXi : la page du collecteur (état du bloc « Hôtes VMware ») et le
    volet de l'hôte dans Schéma réseau › Hébergement ;
  - Hyper-V, en PowerShell administrateur sur l'hôte :
    `Get-CimInstance -Namespace root\virtualization\v2 -ClassName Msvm_ComputerSystem -Filter "Caption='Virtual Machine'" | Select Name, ElementName, EnabledState`
    puis
    `Get-CimInstance -Namespace root\virtualization\v2 -ClassName Msvm_VirtualSystemSettingData | Select VirtualSystemIdentifier, VirtualSystemType, CreationTime`.

## Schéma réseau, lot 4 : exports, zoom, plein écran (SPEC § 214.9) **[Validé le 13/12]**

- **Maquette validée le 13/12** (« 1. Oui 2. Ok 3. Oui 4 oui 5. Oui »).
- **Exports** (menu « Exporter » au-dessus du dessin) :
  - SVG et PNG : ce qui est à l'écran ; le PNG est fait dans le
    navigateur à partir du SVG ;
  - draw.io, GraphML, CSV, JSON : le schéma complet, rien de replié ;
    draw.io et GraphML déjà placés (boîtes et liens qui ne se croisent
    pas), données de chaque élément dans les attributs ;
  - chaque export est **noté dans l'audit** (format, vue, site) ; si
    l'audit échoue, l'export est refusé ;
  - mêmes droits que la page (comptes limités refusés).
- **Zoom** : − / + / Ajuster, Ctrl + molette, glisser pour se déplacer ;
  gardé au rafraîchissement de l'onglet Débits.
- **Plein écran** : le volet s'ouvre par-dessus, à droite, sans
  recharger la page ; × pour le fermer.
- **Mesures** (200 machines, 2 000 adresses, 100 invités, 300 conteneurs,
  10 switchs) :
  - un export : 6 à 27 ms, comme une page, seulement au clic ;
  - le plus gros : draw.io/GraphML de la vue Logique, 1,8 à 1,9 Mo,
    ≈ 23 Mio alloués le temps du calcul, rendus juste après ;
  - PNG : rien sur le serveur ;
  - binaire du serveur : +188 Kio ; JS : 4,2 Ko compressé ;
  - rien en tâche de fond, rien gardé en mémoire (sauf ~10 Kio de
    styles pour le SVG). Objectifs RAM/CPU/I/O respectés.
- **Tests** : `go test ./...` réussi ; essais dans un navigateur
  (simulation locale) : 6 téléchargements, zoom, plein écran, volet,
  retour arrière, page sans JS.

## Schéma réseau, lot 5 : libvirt/KVM, Incus/LXD, nspawn, Podman (SPEC § 214.10) **[Validé le 13/12, pas de vrai hôte pour essayer]**

- **Demande** : « Fais tout comme tu le souhaites » (13/12).
- **Ce qui marche tout seul**, dans Schéma réseau › Hébergement :
  - libvirt/KVM, Incus, LXD, LXC seul, nspawn : VM et conteneurs, en
    marche ou arrêtés, vCPU, mémoire, processeur, système, instantanés ;
  - Podman : reconnu derrière le relais Docker, écrit « Podman ».
- **Aucun droit en plus pour l'agent** : cgroups (lisibles par tous)
  chaque minute ; le reste par l'assistant root toutes les 15 min
  (fichiers XML de libvirt, API Incus en GET, `/var/lib/machines`).
- Alerte *InstantaneAncien* : marche aussi pour libvirt et Incus.
- Relais Docker : `/version` ajouté à la liste blanche (relais recréé à
  la prochaine installation).
- **Mesures** :
  - agent : 0,8 ms par minute pour 100 invités en marche (93 Kio
    passagers) ; rien sans hyperviseur ;
  - assistant root : 12 ms toutes les 15 min pour 200 invités (5,6 Mio
    passagers) ;
  - binaires : agent +64 Kio, serveur +4 Kio.
  - Objectifs RAM/CPU/I/O respectés.
- **Tests** : `go test ./...` réussi (faux cgroups, faux fichiers
  libvirt, fausse API Incus sur un socket Unix, faux Podman).
- **Pas essayé sur de vrais hôtes**. Si tu en as un, à coller dans une
  nouvelle session :
  - `ls /sys/fs/cgroup/machine.slice /sys/fs/cgroup | grep -E 'machine-|nspawn|lxc.payload'`
  - `sudo ls /etc/libvirt/qemu /var/lib/libvirt/qemu/snapshot`
  - `sudo head -c 2000 /run/mirador-agent/root.json`
  - Podman : `sudo curl -s --unix-socket /run/podman/podman.sock http://d/version | head -c 300`
- **bhyve et jails (FreeBSD)** : remis à plus tard, sur demande (aucun
  chez l'utilisateur, rien pour les essayer ; SPEC § 214.10).

## Silences et maintenances modifiables, cible sans PromQL (SPEC § 215) **[Validé le 23/12]**

- **Demande** (13/12) : ajout plus simple, modification après ajout ;
  « fais tout », Modifier aussi pour inhibitions et dépendances.
- Bouton **Modifier** sur les silences, maintenances, inhibitions et
  dépendances (formulaire prérempli, audit avant / après).
- **Cible choisie dans des listes** (alerte, machines, une étiquette en
  plus) ; mode « Avancé » pour le PromQL.
- **Aperçu** : alertes en cours touchées, pendant la saisie.
- **Depuis une alerte** : « Autre durée… », « Maintenance récurrente… »
  préremplis (étiquette `mesure` gardée pour « Inhabituel »).
- **Durée** : boutons 1 h, 4 h, 24 h, 7 j, ou « jusqu'à » une date.
- Mesures : aperçu 0,7 ms pour 1 000 alertes en cours (seulement pendant
  la saisie) ; rien en plus en service. Objectifs respectés.
- Tests : `go test ./...`, `make verif`, gosec réussis ; démo ouverte
  dans Chromium sans erreur.
- À essayer après la mise à jour : ouvrir la maintenance du PBS, cliquer
  « Modifier », vérifier qu'elle se relit dans les listes.

## Choisir des machines sur un grand parc, Modifier partout (SPEC § 216) **[Validé le 23/12]**

- **Demande** (13/12) : d'autres pages comme les silences, utilisables
  sur un grand parc pour choisir les machines ; « 1 tout / 2 fais comme
  tu veux / 3 le mieux ».
- **Un seul sélecteur de machines** (recherche, filtres site et groupe,
  « Tout cocher », « + tout le site / groupe », coller une liste) sur :
  silences, maintenances, dépendances, Sites et groupes, Machines
  exclues, Adresses SSH connues, Nouvelle règle.
- **Modifier** : destinataires par site/groupe, adresses SSH connues,
  recherches de logs enregistrées.
- **Inhibitions sans PromQL** (listes + aperçu) ; destinataires :
  « site lyon → 42 machines ».
- **Mesures** (5 000 machines) : `/mute` 560 → 37 Kio et 34 → 1,8 ms ;
  `/rules/new` 192 → 34 Kio ; `/security` 148 → 27 Kio ; recherche
  3,5 ms et 4,6 Kio par frappe. Rien en plus en service. Objectifs
  respectés.
- Reste lent : `/settings/sites` à 5 000 machines (17 ms, 10 Mio par
  requête : décompte de chaque valeur, code antérieur) ; acceptable pour
  une page de réglage, à revoir si besoin.
- Tests : `go test ./...`, `make verif`, gosec ; démo dans Chromium.
- À essayer après la mise à jour : Alertes › Silences et maintenances,
  « Nouveau silence », chercher une machine, filtrer par site, cliquer
  « + tout le site » ; ouvrir une inhibition existante avec « Modifier ».

## Schéma réseau : VPS, VM sous leur hôte, débits (SPEC § 217) **[Validé le 23/12]**

- **Demande** (13/12, captures) : VPS « hors site », branchements
  inconnus, débit d'un hôte recopié sur ses VM, « lxdbr0 de z2m »,
  réseau « ens18 de ansible ».
- **Vue logique** : les VPS gardent leur site ; « HORS SITE » seulement
  sans site ; réseau sans nom : son préfixe.
- **IPAM** : ponts internes (Docker, LXD, Incus…) ignorés, l'ancien
  « lxdbr0 de z2m » retiré au tour suivant ; plus de nom « interface de
  machine ».
- **Vue physique** : VM rangées sous leur hôte ; un port partagé n'a
  qu'un débit (l'hôte, ou un switch non géré déduit) ; zone « Accès
  Internet direct » pour les VPS, avec leur débit.
- **Mesures** : vue physique 28,5 → 28,9 ms, Débits 28,6 → 30,5 ms
  (200 machines, cache gardé). Objectifs respectés.
- Tests : `go test ./...`, `make verif`, gosec ; rendu vérifié.
- **fw (OPNsense par Telegraf)** : reconnu comme routeur (mesures
  `pf_*`), en haut avec Internet au-dessus ; relié au switch quand son
  adresse LAN porte son nom (IPAM ou alias UniFi). VM et LXC que le
  switch ne voit pas : sous leur hôte (cas possible de `collecteur-lan`).
- **LAG et table des MAC UniFi** : fw (ports 12 et 13 agrégés) est
  retrouvé par la table des MAC du switch ; un seul lien « Port 12+13 »,
  débits des deux ports additionnés. Le collecteur doit être mis à jour.
- Chez l'utilisateur : l'adresse LAN de fw est déjà nommée « Fw » dans
  l'IPAM : rien d'autre à faire que mettre à jour serveur et collecteur.

## Design général et alertes : seize améliorations (SPEC § 224) **[Validé le 23/12]**

Fait le 16/12 sur `claude/gallant-dirac-o9vlbl`. Serveur seul à mettre à jour.

| Mesure | Avant | Après | Objectif |
|---|---|---|---|
| Moteur, banc `BenchmarkEvaluerTout` | 55 à 59 ms par tour | 55 à 58 ms | pas de hausse ✅ |
| Requêtes en plus | — | marge : seulement si alerte ouverte ; « déjà vue » : 1 par alerte nouvelle ou finie (3 max) ; condensé : 1 par jour ; vue d'ensemble : 1 (silences) | négligeable ✅ |
| Mémoire en plus | — | heures de début de la dernière heure par alerte (instables) | quelques Ko ✅ |
| Disque en plus | — | une ligne `notif.condense.dernier` | ✅ |

Tests : `go test ./internal/...` et `-race` (notif, alertes, modeles,
console) passent ; `make verif` OK ; captures ordinateur et téléphone.

## Design : douze retouches (SPEC § 226) **[Validé le 23/12]**

Fait le 16/12 sur `claude/gallant-dirac-o9vlbl`. Serveur seul à mettre à jour.

| Mesure | Avant | Après | Objectif |
|---|---|---|---|
| CSS (compressé) | 61 025 o | 63 062 o | +2 Ko, mis en cache ✅ |
| JS | — | +35 lignes (repli du menu) | ✅ |
| Serveur (RAM, CPU, requêtes) | — | rien en plus (un champ de réglage) | ✅ |
| Menu à 1366×768 | défilait | tient (Réseau et Configuration repliés) | ✅ |

Tests : `go test ./internal/...` passent ; `make verif` OK ; captures
ordinateur, téléphone, sombre et compact.

## Navigation, cohérence et suppression d'une machine (SPEC § 227, § 228) **[Validé le 23/12]**

Fait le 16/12 sur `claude/gallant-dirac-o9vlbl`. Serveur seul à mettre à jour.

| Mesure | Avant | Après | Objectif |
|---|---|---|---|
| Retour arrière sur la fiche machine (défilé à 1 200 px) | 1 649 px | 1 204 px | pas de saut ✅ |
| CSS (compressé) | 63 549 o | 64 480 o | +0,9 Ko, mis en cache ✅ |
| JS | — | +70 lignes (filtres dans l'adresse, raccourcis) | ✅ |
| Règles / Logs (transfert, analyse) | 14 / 15–19 Ko, 31–55 ms | inchangé | chargement à la demande inutile ✅ |
| Effacer les logs d'une machine, 1 jour (1,4 M lignes) | — | 2,4 s, 2,2 s CPU, en fond | une fois, sans bloquer ✅ |
| Cacher les logs | — | une entrée par machine | ✅ |
| Serveur (RAM, requêtes) | — | rien en plus | ✅ |

À valider : liens « Voir aussi », titres alignés, ‹ › et touches J/K,
« g » + lettre, onglets en pastilles / segments, dates au survol ;
formulaire de suppression (métriques cochées, logs « cacher » d'office).

Tests : `go test ./internal/...` passent ; `make verif` OK ; démo :
retour arrière, filtres dans l'adresse, raccourcis, captures.

## IPv6 globale d'une machine du LAN (SPEC § 229) **[Validé le 23/12]**

Fait le 16/12 sur `claude/gallant-dirac-o9vlbl`. Serveur **et agent**
(assistant root : lecture d'ip6tables) à mettre à jour ; migration 0061.

| Mesure | Avant | Après | Objectif |
|---|---|---|---|
| Page IPAM (`Charger`, 2 200 adresses) | 7,9 ms, 4,48 Mo | 8,5 ms, 4,80 Mo | < 50 ms ✅ |
| Page d'un /64 IPv6 globale (50 machines) | — | 0,82 ms | ✅ |
| Bloc IPv6 de la page machine | — | 3 requêtes instantanées + 1 SQL (19 µs sur banc) | ✅ |
| Assistant root | iptables + nft | + `ip6tables -S` (quelques ms / 15 min), nft lu une fois | ✅ |
| Métriques | — | +1 série par machine | ✅ |
| CSS (compressé) | 64 492 o | 64 595 o | ✅ |

À valider : « IPv6 globale » au lieu de « IP publique » pour les IPv6 du
LAN, filtre « IPv6 globales du LAN », choix du type de réseau ; bloc
« IPv6 globale » et pastille « IPv6 joignable ? » sur la page machine.

À tester chez toi (après mise à jour de l'agent de Gladys), sur la
machine : `sudo ip6tables -S INPUT` ; depuis le téléphone en 4G :
`nc -6 -zv -w 3 <IPv6 de Gladys> 22`. Coller les sorties dans une
nouvelle session.

Tests : `go test ./internal/...` passent ; `make verif` OK ; démo :
captures IPAM et page machine (ordinateur, téléphone).

## Revue des bugs du 16/12, lot 1 : bugs graves (SPEC § 230.1) **[Validé le 23/12]**

Fait le 17/12 sur `claude/gallant-dirac-o9vlbl`. Serveur, agent et
`mirador-maj-serveur` à mettre à jour ; pas de migration.

- Effacement des logs : un à la fois, segment de l'heure en cours traité,
  sauvegarde jamais coupée par un remplacement, écriture atomique.
- Agent : masquage des logs sans course entre lecteurs.
- Notifications : une alerte retenue n'est plus perdue.
- Retour en arrière de la mise à jour : la base reste au serveur
  (`docker cp -a`).
- Filtre de tableau dans l'adresse : `?ft=` (plus de conflit).
- Renommer un site / groupe : périmètres, exclusions et destinataires
  suivent.

| Mesure | Avant | Après | Objectif |
|---|---|---|---|
| Passe d'effacement, machine absente (20 000 lignes) | 1,19 ms · 755 Ko | 0,61 ms · 435 Ko | ✅ |
| Masqueur de l'agent | — | un verrou par ligne masquée | ✅ (négligeable) |
| Sauvegarde | — | `masques.json` gardé en mémoire pendant la copie (quelques Ko) | ✅ |

À tester chez toi après mise à jour (VPS) : `docker exec mirador-server
ls -ln /var/lib/mirador/` → les fichiers `mirador.db*` doivent être à
`65532`. Coller la sortie dans une nouvelle session.

Tests : `go test ./internal/...` passent ; `-race` sur logs, journaux,
notif ; `make verif` OK.

## Revue des bugs du 16/12, lot 2 : bugs moyens (SPEC § 230.2) **[Validé le 23/12]**

Fait le 17/12 sur `claude/gallant-dirac-o9vlbl`. Serveur, agent et
collecteur à mettre à jour ; pas de migration.

- Supprimer une machine : maintenances, dépendances, anciens noms, état
  du suivi des changements ; caches vidés même si le ménage échoue.
- IPAM : type de réseau retiré avec le sous-réseau.
- Alerte en sourdine au redémarrage du serveur : plus perdue.
- Trafic web : « adresses masquées » appliqué aussi par le serveur.
- Agent : checks arrêtés proprement, logs Docker sans trous, aucune
  redirection suivie, un motif « contient » par heure, ports `0.0.0.0`
  marqués IPv4 seulement.
- Collecteur : IPMI en lecture seule, vSphere sans sessions en trop.

| Mesure | Avant | Après | Objectif |
|---|---|---|---|
| Logs Docker | — | une comparaison de plus par ligne | ✅ |
| Ports en écoute | — | une étiquette de plus sur ≤ 64 ports / 5 min | ✅ |
| vCenter, 5 erreurs de suite | 5 sessions ouvertes | 1 | ✅ |

À valider : ajouter plusieurs motifs « contient » prend maintenant une
heure par motif (sauf à l'installation de l'agent).

Tests : `go test ./internal/...` passent ; `-race` sur les paquets
touchés ; `make verif` OK.

## Revue des bugs du 16/12, lot 3 : petits bugs (SPEC § 230.3) **[Validé le 23/12]**

Fait le 17/12 sur `claude/gallant-dirac-o9vlbl`. Serveur, agent et
collecteur à mettre à jour ; pas de migration.

- Serveur : file des notifications, condensé des infos, IPAM (adresses
  libres, réseau public gardé, lien « publiques », saisie gardée), GéoIP
  (mois précédent, chargement hors verrou), import d'une version d'agent
  (base d'abord), ping « sans droits » seulement pour un vrai refus,
  raison d'échec des sondes sans port local.
- Agent : rotation des logs FreeBSD sans perte, position des logs
  réessayée après un échec, journaux Windows (erreur en cours de tour,
  textes longs), mémoire FreeBSD illisible non envoyée, tampon d'envoi
  réutilisé seulement une fois libre, accusés de réception par identité.
- Collecteur : minute NetFlow close gardée, file NetFlow par exportateur,
  lignes syslog vides ou refusées comptées dans le débit, arrêt propre.

| Mesure | Avant | Après | Objectif |
|---|---|---|---|
| IPAM, premières libres d'un /8 presque vide | 310 ms | 1 µs | ✅ |
| Syslog, ligne ordinaire | ~424 ns, 68 o, 2 allocs | ~453 ns (bruit), mêmes allocs | ✅ |
| NetFlow, panne du serveur, 8 exportateurs | ~250 Kio | ≤ ~2 Mio | ✅ (collecteur ≤ 120 Mio) |
| Agent, envoi | — | ~3 petites allocs de plus / requête (1 / 10 s) | ✅ |
| Agent, position des logs | 0 fsync | 2 fsync au plus / 5 min | ✅ |
| Arrêt du collecteur | immédiat | ≤ 5 s d'attente | ✅ |

Tests : `go test ./...` passent ; `-race` sur les paquets touchés ;
`make verif` OK. Tests Windows et FreeBSD compilés seulement.

## Revue des bugs du 16/12, lot 4 : améliorations du code (SPEC § 230.4) **[Validé le 23/12]**

Fait le 17/12 sur `claude/gallant-dirac-o9vlbl`. Serveur, agent et
collecteur à mettre à jour ; pas de migration.

- Écriture atomique commune (avec fsync) partout ; une seule liste des
  références à une machine ; `dansTx` dans la console.
- Collecteur : épinglage TLS commun ; Redfish et vSphere retiennent le
  premier certificat vu ; seau à jetons commun ; Leazone par `jsonborne`.
- IPAM : sous-réseau de chaque adresse calculé une fois.
- Agent : relevé commun, rôles du trafic web trouvés une fois, code mort.
- staticcheck : dépréciations et remarques corrigées (écarts justifiés).

| Mesure | Avant | Après | Objectif |
|---|---|---|---|
| IPAM, exposition de 2 200 adresses | 0,96 ms | 0,23 ms | ✅ |
| IPAM, `Charger` | ~4,8 Mo alloués | ~5,1 Mo | ✅ |
| Agent, lot mis sur disque | 0,03 ms | 0,42 ms (1 / 10 s en panne) | ✅ |

À valider : un certificat de carte de gestion ou de vCenter changé sans
empreinte réglée est refusé jusqu'au redémarrage du collecteur (ou
jusqu'à l'épinglage de la nouvelle empreinte).

Tests : `go test ./...` passent ; `-race` sur les paquets touchés ;
`make verif` OK.

## Retours du 17/12 : prochain contrôle, temps de calcul (SPEC § 231) **[Validé le 23/12]**

- « Prochain contrôle dans 13 s » après « Vérifier » : le prochain
  contrôle est repoussé d'au moins une demi-période après le réveil.
- « 5,2 % sur 1 h » 18 min après une mise à jour : jugé sur 15 min la
  première heure, pas jugé les 20 premières minutes.
- Mesure : moins de calcul (une évaluation de règle et 1 à 2 requêtes
  évitées) ; rien à mesurer de plus sur le VPS.

## Revue des bugs du 17/12, toutes les parties (SPEC § 232) **[Validé le 23/12]**

- Relecture complète en six parties ; 30 bugs corrigés (+ la retouche du § 231), aucun critique.
- Les plus importants : fin d'alerte instable perdue, fausse fin au
  changement de gravité d'une règle, recherche de logs bloquée pendant
  une sauvegarde, règles de modèles personnels supprimées, NetFlow sans
  2FA, token NetFlow qui suivait les redirections, direct coupé en
  connexion unique.
- Chaque correction a son test ; toute la suite passe (`go vet`, `go test`).
- Mesure : pas de coût mesurable (boucles sur quelques dizaines
  d'éléments, une lecture de l'historique au démarrage). À vérifier sur
  le VPS après déploiement : carte « Temps de calcul » inchangée.

## Onglet « Mises à jour système » sous Machines (SPEC § 233) **[Validé le 23/12]**

- Nouvel onglet entre « Machines » et « Mises à jour des agents », pastille
  orange = machines avec des mises à jour de sécurité. Maquettes validées
  le 17/12 (par machine, par paquet, téléphone).
- « En attente depuis » : dates gardées par le serveur (tour toutes les
  10 min ; au premier démarrage, tirées des 7 jours d'historique,
  « 7 j ou plus » au-delà).
- Lecture seule : rien n'est envoyé aux agents, la commande est à copier.
- Bug trouvé par la mesure et corrigé avant livraison : plus de 2 000
  paquets en tout (ex. 50 machines × 50 paquets) → lecture refusée. Lu
  par lots de 10 machines.
- Mesure (50 machines × 50 paquets) : tour 8,4 ms toutes les 10 min
  (**0,0014 % d'un cœur**), 120 Kio en base, page 12 à 19 ms (Machines :
  13 ms). 300 machines : 63 ms par tour (0,01 %). Objectif serveur
  (< 256 Mio, < 5 %) : tenu.
- Tests : suite complète verte (`go vet`, `go test ./...`).

À vérifier chez toi après la mise à jour :
1. Machines › **Mises à jour système** : l'onglet, sa pastille, les
   quatre cases.
2. Juste après la mise à jour, les dates viennent de l'historique :
   « 7 j ou plus » pour ce qui attend depuis longtemps (normal).
3. « Voir les paquets » sur une machine, puis « Copier » : la commande
   (apt, ou dnf / zypper sur une machine RPM).
4. Vue **Par paquet** : un paquet ouvert, « Copier les noms des machines ».
5. Sur téléphone : les cartes de la liste ouverte.
6. Une machine Rocky / openSUSE éventuelle : la commande proposée doit
   être `dnf` / `zypper` (deviné d'après les versions : dis-moi si c'est
   faux).

## Coloration des logs (SPEC § 234) **[Validé le 23/12]**

- Palette « vive » (B) choisie sur maquette le 17/12 : adresses, nombres,
  textes, clés, dates, chemins, méthodes, codes HTTP en pastilles, mots
  d'erreur / d'avertissement / de succès. Plus de message entier en rouge.
- Case « Coloration » pour revenir au texte brut ; message JSON mis en
  forme dans le détail d'une ligne ; mode direct coloré aussi.
- Trafic web › Requêtes : méthode, chemin et client aux mêmes couleurs
  (CSS seulement, aucun coût serveur).
- Mesure : 61 µs par ligne (500 lignes : 30 ms, une fois à l'ouverture ;
  direct : 12 ms au pire par envoi), 2,5 Mio alloués et libérés.
  Objectif serveur (< 256 Mio, < 5 % d'un cœur) : tenu.
- Tests : suite complète verte (`go vet`, `go test ./...`, `make verif`).

À vérifier chez toi après la mise à jour :
1. Logs : une ligne nginx, une ligne Traefik, une ligne JSON → couleurs
   comme sur la maquette B.
2. Ouvrir une ligne JSON : bloc « Message JSON, mis en forme ».
3. Décocher « Coloration » : texte brut ; recharger la page : le choix
   est gardé.
4. Mode Direct : les nouvelles lignes arrivent colorées.
5. Trafic web › Requêtes : méthode, chemin et client en couleur.
6. Si un format est mal coloré, colle-moi la ligne (sans secret).

## Temps de calcul : ramasse-miettes mesuré, règles relues moins souvent (SPEC § 237) **[Validé le 23/12]**

- Vu le 18/12 : 5,5 % sur 1 h hors interface ; ramasse-miettes 2,8 %,
  devenu la première part. Mémoire propre 212,9 Mio pour un plafond de
  230 Mio : ~17 Mio de marge, donc des nettoyages très fréquents.
- Page Santé : nouvelle ligne « Ramasse-miettes » (passages par minute,
  mémoire allouée par minute, mémoire vivante, marge, plafond) ; elle dit
  si le plafond `GOMEMLIMIT` réduit la marge.
- Règles qui attendent 5 min ou plus : relues au plus chaque minute (2 min
  au plus lent). Retard ajouté : 1 min 30 au pire.
- Mesure (banc 50 machines) : règles 0,45 → **0,25 %** d'un cœur, mémoire
  allouée 50 → **28 Mo/min**. RAM : 6 séries de plus.
- Essai en cours chez l'utilisateur : `GOMEMLIMIT: 260MiB` (18/12).
- Tests : suite complète verte.

À vérifier chez toi après la mise à jour (attendre 1 h 05) :
1. Santé › « Temps de calcul » : chiffre « hors interface » sous 5 % ?
   Me copier la ligne.
2. Santé › « Ramasse-miettes » : me copier les 5 chiffres et la phrase.

## Sauvegardes : S3, CT supprimé, sauvegardes manuelles (SPEC § 238) **[Validé le 23/12]**

- S3 : Vérification et Nettoyage à « — » car PBS écrit `s3\x2doffsite`
  (tiret codé) dans l'identifiant des tâches. Décodé côté serveur : pas de
  mise à jour d'agent. Entretien absent (« aucune vue ») ou ancien
  (vérification > 35 j, nettoyage > 8 j) signalé, aussi dans le rapport.
- CT 107 : sauvegarde d'une VM ou d'un CT supprimé masquée d'office (plus
  dans Proxmox, dernière > 36 h) ; bouton « Ignorer » sur les détectées.
- fw, nas : bouton « Sauvegarde manuelle » (quoi, rappel tous les N
  jours), bloc « Sauvegardes manuelles » avec « Sauvegardé aujourd'hui » ;
  à refaire : dans le rapport de la semaine.
- Coût : une requête de plus à l'affichage de la page ; agent inchangé.
- Tests : suite complète verte.

À vérifier chez toi après la mise à jour du serveur :
1. Stockage : s3-offsite et next-offsite ont un « Nettoyage » OK ; la
   « Vérification » apparaît après le samedi (ou « aucune vue » si elle
   n'a jamais tourné).
2. « backup NasOullins:ct-107 » n'est plus proposée ; phrase « Masquées,
   VM ou CT supprimés : 1 ».
3. fw et nas : « Sauvegarde manuelle », puis « Sauvegardé aujourd'hui ».

## Serveur tué avec GOMEMLIMIT à 260 Mio ; garde-fou (SPEC § 239) **[Validé le 23/12]**

- 18/12, 13:01 : le noyau a tué mirador-server (Go 257 Mio + fichiers de
  la base 52 Mio > 300m). L'essai à 260 Mio que j'avais conseillé était
  trop près de la limite. Retour à 230 Mio par l'utilisateur à 13:28.
- Garde-fou : la page Santé avertit si `GOMEMLIMIT` laisse moins de
  64 Mio sous la limite du conteneur (valeur conseillée affichée) ; le
  plafond calculé par mirador ne la dépasse jamais. Doc mise à jour.
- Alerte OomKiller : « 1 processus » au lieu de « 1.315 processus ».
- Coût : une lecture de fichier par minute, une série.
- Tests : suite complète verte.

À vérifier chez toi après la mise à jour du serveur :
1. Santé › « Ramasse-miettes » : chiffre « limite du conteneur » à
   300,0 Mo, ligne non orange avec 230 Mio.
2. Temps de calcul de la 0.16.0 avec 230 Mio : toujours à me copier
   (1 h 05 après le démarrage).

## Temps de calcul mesuré sur la 0.16.1 ; phrase du ramasse-miettes (SPEC § 240) **[Validé le 23/12]**

- Mesure du 18/12, 1 h 10 après le démarrage de la 0.16.1 (230 Mio,
  GOGC 50, 300m) : **3,8 %** (objectif < 5 % tenu ; 5,4 % en 0.15.0).
  Ramasse-miettes 1,4 % (2,8 avant), règles 0,7 % (1,5 avant), mesures
  0,5 %, logs 0,5 %, fond 0,2 %, interface 0,1 %.
- Ramasse-miettes : 3,2 passages/min, 124 Mo alloués/min, vivant 150 Mo,
  marge 35,3 Mo. Mémoire propre 224,7 Mio (212,9 en 0.15.0).
- Phrase corrigée : avec un plafond déjà au maximum sûr pour la limite du
  conteneur, la ligne dit « le relever demande d'augmenter aussi
  mem_limit » au lieu de « le relever espacerait les passages ».
- Coût : nul. Tests : suite complète verte.
- Pas de version publiée pour ça : part avec la prochaine.

À vérifier chez toi après la prochaine mise à jour du serveur :
1. Santé › « Ramasse-miettes » : la phrase parle de `mem_limit`.

## Schéma physique : VM reliée à son hôte par sa MAC (SPEC § 241) **[Validé le 23/12]**

- Retour du 18/12 : « Switch non géré » inventé sur p2 et p9 du USW-24-G2.
  Cause : VM nommée autrement dans Proxmox (« dhcp-dns01 ») que sa
  machine (« dhcpdns01 »), liaison par le nom seulement.
- Correction : l'assistant root (format 10) lit les MAC des cartes des
  invités ; l'agent les envoie (`mirador_pve_invite_mac`) ; le serveur
  relie la VM à sa machine par la MAC (schéma physique et Hébergement).
- Mesures : assistant 8 µs par configuration (toutes les 15 min) ; serveur
  0,27 ms pour 500 invités. Objectifs inchangés (coût négligeable).
- À faire chez l'utilisateur après la mise à jour : sur les nœuds Proxmox
  sans mise à jour automatique, relancer le script d'installation de
  l'agent (assistant root au format 10). Les switchs non gérés de p2 et p9
  doivent disparaître dans les 15 min.

## Trafic web : carte du monde des requêtes par pays, historique et direct (SPEC § 242) **[Validé le 23/12]**

- Historique (15 min à 7 j) : pays colorés en bleu, bulles et traits des
  5 premiers vers « vos serveurs », clic sur un pays → ses requêtes en
  direct (onglet Requêtes HTTP).
- En direct : carte recolorée chaque seconde (60 dernières secondes),
  traits animés depuis les pays actifs, liste « Pays · 60 s ».
- Mesures : lecture SQLite inchangée ; page +49 Ko compressés ; direct
  +5 % d'un cœur dans le navigateur (mesuré à 2,5 messages/s sans carte
  graphique), pas de fuite. Rien côté agent.
- Il faut la GeoIP active (Réglages › Interface) ; point « vos serveurs » :
  pays de la carte des flux bloqués (même réglage).

## Page Sondes : tableau qui dépassait de la carte (SPEC § 243) **[Validé le 23/12]**

- Boutons sur deux lignes, nom de la sonde lisible, « collecteur-lan » plus
  coupé ; courbe d'une heure masquée si la carte fait moins de 1 300 px.
- Mesure : à 1 424 px de fenêtre, tableau 1 440 → 1 110 px (tient dans la
  carte). Coût : CSS seulement, rien côté serveur ni agent.

## Sondes : relecture du 19/12, bugs et améliorations (SPEC § 244) **[Validé le 23/12]**

- Bugs : sondes réglées à plus de 5 min (état, alertes qui sonnaient et se
  fermaient, alerte certificat muette) ; « deux échecs de suite » vrai à tout
  rythme ; « Sans nouvelles » si le collecteur se tait ; raison la plus
  récente ; adresse IPv6 attendue (DNS).
- Améliorations : ping à 3 échos (perte affichée), repli IPv4/IPv6, texte
  interdit (HTTP), pause, « En retard » au lieu de « Prochain imminent »,
  tuile « La plus lente ».
- Mesures (1 000 sondes) : lectures de la page +3 ms ; règle SondeEnEchec
  11 ms toutes les 30 s (0,04 % d'un cœur) ; +1 à 2 séries par sonde.
- À faire : mettre à jour le serveur puis le collecteur.

## Revue du 19/12 hors sondes : Agent muet, intervalle, « Ouvrir », sauvegarde (SPEC § 245) **[Validé le 23/12]**

- Collecteur et agent « logs seulement » : envoient `node_uname_info`
  (« Agent muet » alertait après 23 h, ou à tort pendant 24 h).
- Intervalle de collecte borné à 1 min (anciens réglages ramenés à 1 min
  au démarrage) ; « Agent muet » attend deux relevés (60 s au moins) ;
  CPU des modèles en `rate[2m]`.
- Option « Ouvrir » : filtres de la règle gardés, échec de la requête
  annexe sans bloquer la règle.
- Redémarrage : « Que faire » et sens du seuil gardés ; heure de sauvegarde
  gardée dans son fuseau ; « données absentes » et résumés traduits dans
  les notifications en anglais.
- Mesures : « Agent muet » 3,6 → 4,7 ms (20 machines, toutes les 30 s,
  < 0,02 % d'un cœur) ; agent +1 série, collecteur +3. Objectifs
  inchangés.
- Chez l'utilisateur : mettre à jour agents et collecteurs ; réenregistrer
  l'heure des sauvegardes une fois.

## Trafic web en direct : mémoire allouée chaque seconde (SPEC § 246) **[Validé le 23/12]**

- Retour du 19/12 : 5,2 % d'un cœur hors interface avec la page Trafic
  web en direct ouverte ; ramasse-miettes 3,8 %, 184 Mo alloués par minute.
- Cause : les pages en direct reconstruisaient tout chaque seconde.
- Mesures (banc, 20 machines pleines) : Requêtes HTTP 3,3 Mo/s → 2 Ko/s ;
  carte 443 Ko/s → 7,6 Ko/s ; calcul de la seconde aussi plus rapide.
- À vérifier chez l'utilisateur : page en direct ouverte 1 h, puis page
  Santé (attendu : ~125 Mo alloués par minute, ramasse-miettes ~1,5 %).

## Logs : mieux voir Docker et le système (SPEC § 247) **[Validé le 23/12]**

- Onglets Tout · Système · Docker · Équipements ; filtre Unité ou
  Conteneur en évidence selon l'onglet.
- Pastille de source et programme (ident) sur chaque ligne ; « stderr »
  des conteneurs ; mode direct et export pareils.
- Niveau des lignes Docker deviné à la réception (level=error, [warn],
  ERROR, klog, pino…), règles prudentes ; marche avec les agents actuels.
- Mesures : 0,5 µs et 100 octets par ligne Docker ; rien sur disque ni
  côté agent.

## Huit améliorations visuelles et fonctionnelles (SPEC § 248) **[Validé le 23/12]**

- Notes libres par machine ; onglet Système avec tuiles de résumé ;
  inventaire matériel (page Machines › Inventaire, export CSV) ; frise de
  7 jours sur la page d'une machine ; calendrier des maintenances et
  silences (page Sourdine) ; choix « Couleurs et formes » et contrastes
  vérifiés ; failles (CVE) corrigées par les mises à jour de sécurité
  (OSV.dev, désactivé par défaut) ; chemin réseau (traceroute) d'une sonde
  qui tombe en échec.
- Agent et collecteur 0.19 : inventaire, paquet source des mises à jour de
  sécurité, traces faites par le collecteur.
- Mesures :
  - agent : inventaire 0,13 à 0,17 µs par passage (lecture horaire
    ~52 µs, 14 Ko) ; base dpkg lue en 0,6 ms et 66 Ko (1 Mo, 3 000
    paquets), seulement après un calcul avec mises à jour de sécurité ;
  - pages : frise 1,1 ms / 0,5 Mo, calendrier 1,2 ms / 186 Ko, failles
    1,5 ms / 1 Mo par ouverture (bancs chargés) ;
  - CVE : tour réel 50 s avec un noyau Linux (une fois par jour), 108 Kio
    de base pour 1 500 failles ;
  - trace : 30 échos au plus, 45 s au plus, deux à la fois ; essayée sur
    un chemin à 3 routeurs (bac à sable).
- À vérifier chez l'utilisateur :
  - Réglages › Interface : cocher « Demander les failles à OSV.dev »,
    attendre une heure, ouvrir une machine Debian avec mises à jour de
    sécurité (colonne « Failles corrigées ») ;
  - fiche d'une sonde du serveur : « Tracer le chemin » ;
  - sur le serveur, si la trace dit « ping impossible sans droits » :
    `sysctl net.ipv4.ping_group_range` (doit couvrir le groupe du service,
    comme pour les sondes ping).

## Design : douze retouches (SPEC § 249) **[Validé le 23/12]**

- Téléphone : barre « Admin jusqu'à » sur une ligne, titre 24 px, boutons
  d'en-tête derrière « ⋯ », bandeau de la vue d'ensemble compact, en-tête
  de la fiche machine rangé (nom + état, puis ligne « à faire »).
- Ordinateur : « En attente » replié en une ligne, cases à zéro neutres,
  filtres des Machines sur une barre + recherche dès la frappe, tuiles en
  problème avec trait coloré, boutons des sondes, liens de données sans
  soulignement.
- Sondes pas encore essayées : case à part, plus de « Tout va bien » sur
  un groupe jamais essayé.
- Mesures : CSS +1,2 Ko compressé (71,9 Ko), JS +2,5 Ko ; serveur : rien
  en mémoire, aucune requête en plus. Objectifs inchangés ✅.
- À vérifier chez l'utilisateur : téléphone (vue d'ensemble, « ⋯ », fiche
  machine) ; page Machines : taper un nom, la liste se filtre seule.

## Design : huit retouches de plus + « à valider » (SPEC § 250) **[Validé le 23/12]**

- Tableaux : compteur juste ; Sauvegardes : trait coloré au lieu du fond
  rose ; Audit : catégories en gris ; Logs : filtres en segments.
- Éléments : une recherche (nom, état, machine liée…), noms sur une
  ligne, colonne Étiquettes seulement si utile.
- Règles : trois parties (À regarder, Mes règles, Modèles fournis),
  groupes repliés en liste.
- Recherche dès la frappe aussi sur Règles, Éléments, Audit.
- « À valider » : plus compté sur un collecteur (rien à valider sur sa
  fiche) ; la pastille ouvre « Surveillance et modèles ».
- Mesures : CSS +0,4 Ko compressé (72,3 Ko), JS +0,5 Ko ; serveur : rien
  en mémoire, aucune requête en plus. Objectifs inchangés ✅.
- À vérifier chez l'utilisateur : la tuile du collecteur n'affiche plus
  « 1 à valider » après mise à jour du serveur.

## Design : neuf retouches, 3e série (SPEC § 251) **[Validé le 23/12]**

- Fiche d'un collecteur : « Collecteur 0.3.0 » au lieu de « Agent ».
- Tâches planifiées : trait coloré au lieu du fond rose, cases à 0
  neutres, lignes moins hautes (repères en une ligne de texte).
- Applications : liens comme ailleurs ; Sécurité : réglages aérés.
- Téléphone : points gris à 0, « ⋯ » sur les Logs, recherches et choix
  « Toutes / En problème » pleine largeur.
- Mesures : CSS +0,9 Ko compressé (73,2 Ko), JS +48 octets ; serveur :
  rien de plus. Objectifs inchangés ✅.
- À vérifier chez l'utilisateur : Tâches planifiées (ordinateur), Logs
  et Sondes au téléphone.

## Design : huit retouches, 4e série (SPEC § 252) **[Validé le 23/12]**

- Téléphone : cases en pastilles sur toutes les pages (Machines,
  Conteneurs, Applications, IPAM, Schéma, vue d'ensemble).
- Conteneurs : bandeau plus court au téléphone ; fiche machine :
  « 3 paquets », « À redémarrer », « partition / ».
- IPAM : une seule recherche (à la frappe) ; IPAM et Schéma : trait
  coloré au lieu du chiffre coloré.
- Modèles : « 3 détectées » ; Compte : bouton « Changer » court.
- Mesures : CSS +0,5 Ko compressé (73,7 Ko), JS inchangé ; serveur :
  rien de plus. Objectifs inchangés ✅.
- À vérifier chez l'utilisateur : Machines et Conteneurs au téléphone,
  recherche de l'IPAM.

## Apparences au choix : Ardoise, Sobre, Éditorial (SPEC § 253) **[Validé le 23/12]**

- « Mon compte › Apparence » : Classique (par défaut), Ardoise, Sobre ou
  Éditorial ; chacune a sa version de nuit (Jour / Nuit / Auto inchangés).
- Migration 0067 : colonne `apparence` des comptes.
- Contrastes vérifiés par test (4,5:1) pour chaque apparence, jour et nuit.
- Mesures : CSS +5,0 Ko compressé (78,7 Ko, mis en cache), JS inchangé ;
  serveur : une colonne par compte, aucune requête en plus. Objectifs
  inchangés ✅.
- À vérifier chez l'utilisateur : choisir chaque apparence dans Mon compte,
  en jour et en nuit, sur ordinateur et téléphone.

## Schéma réseau plus lisible (SPEC § 254) **[Validé le 23/12]**

- Couleur de chaque VLAN choisie toute seule (6 couleurs), cadres teintés,
  panneau « Réseaux » sous le schéma (part avec les exports).
- Câbles : épaisseur selon la vitesse, couleur du VLAN du port, trunk en
  gris ; machine sans nouvelles en rouge pointillé.
- Boîtes : onglet de titre, IP en chasse fixe, barres CPU et mémoire ;
  façade du switch dans son volet ; fond quadrillé.
- `mirador-collector` : VLAN des ports par Q-BRIDGE (+84 séries pour un
  switch de 48 ports, +0,55 ms par relevé).
- Mesures : pages du schéma 2 à 3 ms sur la démo, CSS +1,2 Ko compressé,
  JS inchangé. Objectifs inchangés ✅.
- À vérifier chez l'utilisateur : la couleur des câbles a besoin du
  collecteur mis à jour et d'un switch qui répond à Q-BRIDGE ; regarder
  les vues Physique, Logique et Hébergement, et le volet d'un switch.

## Schéma réseau : dix retouches de lisibilité (SPEC § 255) **[Validé le 23/12]**

- Même IP partout (IPAM d'abord) ; VLAN natif des trunks écarté des
  couleurs ; site d'un sous-réseau déduit de ses machines ; textes coupés
  par morceaux entiers.
- Collecteur muet : ses équipements en gris et un seul avis ; nombre
  d'alertes en pastille sur les boîtes ; lien « nommer dans l'IPAM » pour
  un VLAN sans nom ; façade cliquable.
- Exports draw.io, GraphML, CSV, JSON : VLAN, trunk, couleur, épaisseur.
- Démo : mesures écrites en continu.
- Mesures : CSS +0,2 Ko compressé, JS inchangé ; requêtes en plus
  seulement s'il y a des machines muettes. Objectifs inchangés ✅.

## Intégrations et webhooks entrants (SPEC § 256) **[Validé le 23/12]**

- Page « Intégrations » (admin) : tout ce que mirador relève ou prévient,
  par famille (hyperviseurs et sauvegardes séparés), état, chiffre, lien
  vers le réglage ; recherche, filtres, cartes à cacher.
- Webhooks entrants `/hook/<jeton>` : Uptime Kuma, Alertmanager,
  HetrixTools, JSON simple ; ouvrent ou ferment des alertes, rien d'autre.
- Règle IntegrationEnErreur (15 min) pour les intégrations sans règle.
- Mesures : 124 µs par message reçu, 0,35 ms par calcul de la page
  (toutes les 2 min) ; CSS +1,1 Ko compressé, JS inchangé. Objectifs
  inchangés ✅.

## Veeam et Commvault lus par leur API (SPEC § 257) **[Validé le 23/12]**

- Collecteur : API REST de Veeam B&R (v12+, port 9419) et de Commvault,
  lecture seule, compte chiffré, certificat épinglé.
- Chaque travail devient une tâche : page Sauvegardes, suivi, règles
  d'échec et de retard ; dépôts et pools dans « Stockage ».
- 3 règles : serveur illisible, dépôt presque plein, dépôt hors ligne.
- Mesures : une lecture 0,2 à 0,3 ms et ~110 Ko alloués toutes les 5 min ;
  collecteur +76 Ko. Objectifs inchangés ✅.
- À confirmer sur de vrais serveurs (forme des réponses tirée de la doc).

## Thèmes et page Intégrations améliorés (SPEC § 258) **[Validé le 23/12]**

- Thèmes : tirets plus élargis dans les noms (« nas-backup ») ; Éditorial
  à onglets soulignés, double trait d'alerte visible, icônes alignées ;
  cartes d'intégration adaptées à Ardoise, Sobre et Éditorial.
- Intégrations : plus d'italique gris sur les cartes à configurer ;
  erreurs en premier ; cartes à configurer en tuiles courtes à part ;
  comptes par famille et par onglet ; recherche à droite.
- Mesures : CSS +1,7 Ko compressé (83,0 Ko, mis en cache), JS inchangé ;
  serveur : un tri à l'affichage, aucune requête en plus. Objectifs
  inchangés ✅.
- À vérifier chez l'utilisateur : page Intégrations dans chaque
  apparence (Mon compte › Apparence), en jour et en nuit, sur ordinateur
  et téléphone.
- 2e série (§ 258.7) : recherche instantanée, sommaire des familles,
  cartes entières cliquables, avis « aucun canal de notification »,
  « Remontrer » carte par carte. CSS +0,6 Ko et JS +0,9 Ko compressés ;
  rien de plus côté serveur. Objectifs inchangés ✅.

## Intégrations : fonctions en plus (SPEC § 259) **[Validé le 23/12]**

- « Qui prévient ? » sur chaque carte, ou « Rien ne prévient ».
- Bouton « Tester » : canaux, battement de vie, webhooks entrants (fausse
  alerte fermée seule en 3 min).
- « Repéré sur vos machines » : logiciels vus par les agents (ports),
  carte pas encore réglée.
- Cartes cachées propres à chaque compte (migration 0069).
- Résumé de la semaine : ligne « Intégrations en erreur ».
- Mesures : CSS +0,3 Ko et JS +0,1 Ko compressés ; page 3,8–5 ms (pas
  d'écart mesurable) ; résumé 19 µs. Objectifs inchangés ✅.
- À vérifier chez l'utilisateur : « Tester » sur un canal et sur un
  webhook entrant (le message arrive bien sur le téléphone).

## Bande passante : navigation simplifiée (SPEC § 260) **[Validé le 21/12]**

- Deux lignes fixes : « Quoi » (une source par onglet, avec son nombre)
  et « Quand » (En direct, 15 min, 1 h, 24 h, 7 j) ; site en haut à droite.
- Un seul tableau, 10 lignes ; débit en 15 min / 1 h, volume en 24 h / 7 j
  (bouton retiré) ; aide dans un bloc replié « Comment c'est mesuré ».
- En direct : grisé hors de l'onglet Machines ; une recherche et
  « épinglées » à la place des 4 filtres.
- Aide NetFlow corrigée (« NAT interfaces » vide).
- Mesures : page 1,2 à 5 ms ; CSS +0,2 Ko compressé ; une lecture SQLite
  de plus par minute au plus (nombre d'adresses). Objectifs inchangés ✅.

## Fiche machine simplifiée (SPEC § 261) **[Validé le 21/12]**

- Onglets juste sous le titre, collants (ordinateur) ; un seul chiffre par
  onglet, avec une bulle qui dit ce qu'il compte. Ligne « À faire » retirée.
- Vue d'ensemble : mise à jour sur une ligne, tuiles (alertes, paquets,
  tâches, à valider) qui mènent au bon bloc, processus repliés ; résumé
  des tâches en double retiré. Alertes en tête de « Activité ».
- Nouvel onglet « Graphiques » : « Quoi » (une section à la fois, ou
  tout) et « Quand » (période, comparer).
- Réglages : blocs repliés avec leur état, ouverts d'office quand il y a
  à faire ; modèles inutilisés repliés.
- Mesures (démo) : Vue d'ensemble 5 641 → 1 120 px, Réglages 3 812 →
  2 292 px ; page 10 à 14 ms ; seules les courbes de la section affichée
  sont demandées ; CSS + JS +0,8 Ko compressés ; aucune mémoire en plus.
  Objectifs inchangés ✅.

## Notifications simplifiée (SPEC § 262) **[Validé le 21/12]**

- État : principal et secours choisis dans les tuiles ; guide « Pour
  commencer » (régler, tester, activer) tant que l'envoi n'est pas actif ;
  bascule repliée.
- Canaux réglés d'abord, les autres en cartes « Ajouter un canal » ;
  lien « Modèles des messages » dans l'en-tête ; heartbeat à part.
- « Quand prévenir » : 3 réglages par gravité, le reste dans « Avancé »
  (ouvert seul s'il est changé) ; résumé de la semaine au même endroit.
- Un seul bouton « Enregistrer » ; Destinataires replié (garde ses boutons).
- Mesures (démo) : hauteur 2 629 → 1 968 px ; page 4 à 6 ms ; CSS + JS
  +1,1 Ko compressés ; aucune mémoire en plus. Objectifs inchangés ✅.

## Sauvegardes simplifiée (SPEC § 263) **[Validé le 21/12]**

- 4 tuiles au lieu de 7 ; onglets Sauvegardes · Couverture · Copies par
  VM · Stockage · Réglages, un chiffre chacun.
- Détectées en bandeau repliable ; couverture en tableau avec « Que
  faire ▾ » ; rapport, mots et recherche des machines dans Réglages.
- Réglages › Sauvegardes : planification sur une ligne, barre
  « Enregistrer » en bas, « Sauvegarder maintenant » = contenu planifié.
- Mesures (démo) : hauteur 2 524 → 948 px ; page 5 à 8 ms ; CSS +0,3 Ko
  compressé ; aucune mémoire en plus. Objectifs inchangés ✅.

## Ajouter une sonde, comme Ajouter une machine (SPEC § 264) **[Validé le 21/12]**

- Page à part, même plan que « Ajouter une machine » : étapes, cartes
  « Quoi ? » (Depuis une machine · Page web · Port TCP · Ping · DNS),
  réglages en carte, options repliées.
- Seuls les champs du type choisi ; nom rempli d'après la cible ; après
  une erreur, le formulaire revient rempli ; fiche de la sonde après l'ajout.
- « Modifier la sonde » : mêmes champs, type en boutons. Correction du
  passage HTTP → TCP refusé.
- Mesures (démo) : 905 px de haut, page 3 à 4 ms ; CSS +0,5 Ko et JS
  +0,7 Ko compressés ; aucune mémoire en plus. Objectifs inchangés ✅.

## Page Machines simplifiée (SPEC § 265) **[Validé le 21/12]**

- Trois cases (muettes dans « En ligne ») ; ligne sous le titre retirée.
- Une seule barre : recherche, état, menus « Site, groupe ▾ » et
  « Affichage ▾ ».
- Petites tuiles pour les machines sans mesures ; deux pastilles au plus
  par tuile, le reste derrière « +N ».
- Tableau : barre d'actions seulement quand une machine est cochée ;
  colonne d'adresse cachée si vide.
- Mesures (démo) : hauteur 1 619 → 1 313 px ; page 7 ms ; CSS +0,4 Ko et
  JS +0,15 Ko compressés ; aucune mémoire en plus. Objectifs inchangés ✅.

## Page Tâches planifiées simplifiée (SPEC § 266) **[Validé le 21/12]**

- Introduction en une ligne ; trois cases (À regarder, À l'heure N / total,
  Détectées pas suivies avec les échecs).
- Tableau en 5 colonnes ; détails repliés ; « Modifier » et « Suivre » en
  boîte flottante, plus coupés.
- Détectées en bandeau replié, échecs d'abord.
- Page « Ajouter une tâche » à part, comme machine et sonde (étapes,
  cartes « Détectée » / « Signal par curl », options repliées, adresse à
  coller en étape 3).
- Mesures (démo) : hauteur 1 708 → 959 px ; page 5 à 7 ms ; CSS +0,5 Ko et
  JS +0,2 Ko compressés ; aucune mémoire en plus. Objectifs inchangés ✅.

## Page Logs simplifiée (SPEC § 267) **[Validé le 21/12]**

- Une seule barre : recherche d'abord ; source et niveau (avec les
  nombres) dessous ; liste « Niveau » rangée dans « Plus de filtres ».
- Menus « ★ Recherches ▾ » (raccourcis, recherches enregistrées,
  enregistrer) et « Affichage ▾ » (cases et lignes affichées).
- Histogramme deux fois moins haut ; une ligne de log par ligne d'écran.
- Mesures (démo) : ligne 53 → 35 px ; tableau 225 px plus haut ; pour 100
  lignes, page ≈ 5 980 → 3 920 px ; page 14 à 15 ms comme avant ; CSS
  +0,5 Ko compressé ; aucune mémoire en plus. Objectifs inchangés ✅.

## Page Règles d'alerte simplifiée (SPEC § 268) **[Validé le 21/12]**

- Filtres en boutons avec leur nombre ; phrase de résumé retirée.
- « À regarder » : seules les règles en alerte, les autres sous « + N
  autres règles du groupe ».
- Un menu « ⋯ » par règle au lieu de deux boutons ; nom technique en
  info-bulle ; pastille « Modèle » seulement hors de son groupe.
- Coût des règles sur une ligne, en bas.
- Mesures (démo) : hauteur 3 687 → 2 405 px ; boutons 399 → 229 ; page
  9 à 10 ms ; CSS +0,9 Ko compressé ; aucune mémoire en plus. Objectifs
  inchangés ✅.

## Page Alertes simplifiée (SPEC § 269) **[Validé le 21/12]**

- Filtres de gravité en boutons avec leur nombre (avant : 4 tuiles) ;
  « nouvelles » seulement s'il y en a.
- Un seul bloc : titres des colonnes une fois, un bandeau par groupe.
- « Acquitter ▾ » + menu « ⋯ » (silence, graphique, vérifier).
- Gravité en trait de couleur à gauche de la ligne.
- Historique et alertes passées : un seul bloc replié.
- Mesures (démo, ancienne version en parallèle) : 1 812 px (6 alertes) →
  1 134 px (7) ; téléphone 2 772 → 1 990 px ; boutons visibles 33 → 21 ;
  page 10 à 11 ms ; CSS +1,2 Ko compressé ; JS +0,3 Ko ; aucune mémoire
  en plus. Objectifs inchangés ✅.

## Page Santé de mirador simplifiée (SPEC § 270) **[Validé le 21/12]**

- Haut de page court ; bandeau « à regarder » en liste, chaque ligne mène
  au service (filtre remis sur « Tous » si besoin).
- Quatre cases retirées : résumé dans l'en-tête de chaque carte.
- Pastille « En marche » retirée ; services pas utilisés regroupés sur
  une ligne repliée ; schéma des agents replié.
- Mesures (démo, ancienne version en parallèle) : 3 065 → 2 413 px ;
  téléphone 2 883 → 2 389 px ; HTML 43,0 → 42,2 Ko ; page 8 à 16 ms ;
  CSS +0,3 Ko, JS +0,4 Ko compressés ; aucune mémoire en plus. Objectifs
  inchangés ✅.

## Page Intégrations simplifiée (SPEC § 271) **[Validé le 21/12]**

- Phrase et quatre cases retirées : info-bulle du titre, nombres dans les
  onglets (point de couleur sur « À regarder »).
- Propositions repliées par famille (« + 2 à ajouter : … »), ouvertes
  avec « À configurer » ou une recherche.
- « Prévenu par N règles ▾ » sur une ligne ; « Cacher » devient une × ;
  chaque carte prend sa hauteur.
- Mesures (démo, ancienne version en parallèle) : 3 513 → 2 612 px ;
  téléphone 6 058 → 4 367 px ; cliquables visibles 163 → 81 ; HTML 70,4
  → 71,9 Ko ; page 16 à 26 ms ; CSS +0,2 Ko, JS +0,1 Ko compressés ;
  aucune mémoire en plus. Objectifs inchangés ✅.

## Page Éléments simplifiée (SPEC § 272) **[Validé le 21/12]**

- Phrase en info-bulle du titre ; champs « Chercher » et « Étiquette » sur
  une ligne.
- Lignes groupées par état : « À regarder » ouvert, « Au repos » et
  « Tout va bien » repliés (ouverts avec un onglet, une recherche ou une
  étiquette).
- Sorte à côté du nom ; lignes compactes sur téléphone ; pastille pour les
  problèmes seulement.
- Mesures (démo, ancienne version en parallèle) : « Tout » 3 316 → ~900 px,
  téléphone 12 546 → 1 041 px ; onglet Sondes 2 208 → 2 113 px (téléphone
  8 714 → 3 862 px) ; HTML 47,6 → 50,3 Ko ; page 10 à 30 ms ; CSS +0,6 Ko
  compressé, JS inchangé ; aucune mémoire en plus. Objectifs inchangés ✅.

## Harmonisation des autres pages (SPEC § 273) **[Validé le 21/12]**

- 24 pages mesurées ; 6 alignées sur les règles des pages simplifiées.
- Phrase en info-bulle du titre : Sondes, Applications, Conteneurs,
  Schéma réseau.
- Compteurs en pastilles sur tous les écrans : Conteneurs, Sondes,
  Applications, IPAM, Schéma.
- Lignes compactes sur téléphone : Conteneurs (2 305 → 1 783 px), Journal
  d'audit (3 388 → 2 226 px), IPAM (2 932 → 2 379 px).
- CSS +1,0 Ko compressé, JS inchangé, aucune mémoire en plus. Objectifs
  inchangés ✅.

## Revue générale du 21/12 (SPEC § 274) **[Validé le 21/12]**

- Sécurité : noms de machines cachés aux comptes limités, mémoire du
  collecteur bornée (réponse de 14 Mio : 6,3 Mio alloués, avant plus de
  2 Gio), liens non suivis par root sur un PBS, webhooks bornés.
- Bugs : fausses « résolutions » de sondes, relevés espacés, renommage
  d'une machine, vagues de mise à jour, applications en pause, scripts
  d'installation relancés.
- Interface : menus, recherche, tri, téléphone, anglais.
- Mesures : un lot de plus toutes les 2 min par équipement lu à 4 min ou
  plus ; Veeam 0,9 ms et Commvault 0,4 ms par lecture ; aucune dépendance,
  aucun port. Consommation sur le vrai parc : pas mesurée, à regarder après
  la mise à jour (Santé de mirador).
- Publié en **0.22.1** le 21/12, tout le parc est à jour.
  `installer-maj-serveur.sh` ne sera pas relancé (choix de l'utilisateur).
- **Reste à vérifier** : une iDRAC et une tâche Veeam ou Commvault ; regarder une
  fiche avec un compte limité.

## Bande passante, règles sans mesure, Sondes (SPEC § 275 à 277) **[Validé le 21/12]**

- **Bande passante** : volume (Mo, Go) sur toutes les périodes, débit
  (Mbit/s) en direct seulement.
- **Règles sans mesure** (1re amélioration conseillée) : une règle qui ne
  reçoit plus ses mesures est signalée (page Règles, « À regarder »).
  Mesuré : 17 ms et 7,4 Mo passagers, au plus toutes les 10 min
  (50 machines, 127 règles).
- **Sondes sur téléphone** : deux lignes par sonde, 4 345 → 1 618 px.
- CSS +0,7 Ko compressé, JS inchangé. Objectifs inchangés ✅.

## Aperçu avant de renommer ou supprimer une machine (SPEC § 278) **[Validé le 22/12]**

- 2e amélioration conseillée : une page montre ce qui suit, ce qui part et ce
  qui est à corriger à la main, avant de confirmer.
- Bug corrigé : l'historique des changements suit une machine renommée.
- Mesuré : 5 ms par page sur la démo, rien en mémoire ni sur disque.
  Objectifs inchangés ✅.

## Essais de restauration (SPEC § 279) **[Validé le 22/12]**

- 3e amélioration conseillée : onglet « Essais » de la page Sauvegardes, où
  l'on note ses essais de restauration ; mirador rappelle le prochain.
- Mesuré : page Sauvegardes en 4 à 5 ms sur la démo, aucune requête de
  plus, rien côté agent. Objectifs inchangés ✅.

## Garantie et fin de support (SPEC § 280) **[Validé le 22/12]**

- 4e amélioration conseillée : fin de support du système trouvée toute seule,
  garantie saisie, rappels avant la date. Module désactivable.
- Mesuré : 5 à 6 ms par page sur la démo, 2 requêtes gardées en cache, rien
  côté agent. Objectifs inchangés ✅.
- À chaque version : relire les dates de `internal/server/finsupport`.

## Alertes ouvertes depuis longtemps (SPEC § 281) **[Validé le 22/12]**

- 5e amélioration conseillée : alertes de 7 jours ou plus montrées à part,
  avec les liens pour en finir ; vue d'ensemble et résumé de la semaine.
- Mesuré : 5 à 6 ms par page sur la démo, aucune requête de métriques en
  plus, rien côté agent. Objectifs inchangés ✅.

## Âge des données (SPEC § 282) **[Validé le 22/12]**

- 1er point visuel : machine muette, page restée ouverte, serveur coupé ou
  session terminée : la page dit de quand date ce qu'elle montre.
- Mesuré sur la démo : Conteneurs 1 à 5 ms, Inventaire 2 à 3 ms. Une requête
  de plus seulement s'il y a une machine muette, rien côté agent. Objectifs
  inchangés ✅.

## Réglages › Fonctions (SPEC § 283) **[Validé le 22/12]**

- Demandé le 22/12 : tout ce qui s'active ou se coupe est sur une seule
  page, avec ce qui sort du serveur écrit sur chaque ligne. Choix en place
  gardés, rien à migrer.
- Mesuré sur la démo : 1 ms par page, rien côté agent. Objectifs inchangés ✅.

## Graphiques vides expliqués (SPEC § 284) **[Validé le 22/12]**

- Sous « Aucune donnée », une phrase dit pourquoi : machine muette, période
  trop courte, matériel absent, ou rien à signaler.
- Mesuré : 20 à 40 µs par graphique vide, rien pour les autres, rien côté
  agent. Objectifs inchangés ✅.

## Revue complète du code (SPEC § 285) **[Validé le 22/12]**

- 42 corrections : alertes et notifications, agent et collecteurs, interface,
  navigateur et téléphone.
- Mesuré : mémoire vivante de la base 42 → 22 Mo (essai à 24 000 séries),
  réception d'un lot 1,13 → 0,80 ms. Serveur entier avec 50 agents : CPU
  1,28 → 1,20 %, mémoire 217 → 214 Mo. Agent inchangé. Objectifs tenus ✅.
- À regarder sur le VPS après la prochaine version : ligne « Ramasse-miettes »
  de la page Santé, avant et après, serveur en marche depuis plus de 24 h.
- Pas publié : la version en service reste la 0.22.1.
- PR 204 fusionnée le 22/12.

## Une seule écriture des durées (SPEC § 286) **[Validé le 22/12]**

- « 40 s », « 12 min », « 2 h 05 », « 3 j » partout : pages, messages,
  courbes, comptes à rebours, boutons de période.
- Mesuré : moins de 0,5 µs par durée, rien côté agent. Objectifs inchangés ✅.
- PR 205 fusionnée le 22/12.

## Tableaux sur téléphone : cartes serrées (SPEC § 287) **[Validé le 22/12]**

- Nom et état sur la première ligne, valeurs à la suite, cases vides cachées.
- Mesuré : page Disponibilité 16 069 → 9 284 px ; une carte d'envoi
  262 → 89 px. 2 ms dans le navigateur pour 173 lignes, rien côté serveur ni
  agent. Objectifs inchangés ✅.
- **Ensuite** : plus de point visuel prévu, laisser le design se poser.

## Téléphone : carte de chaleur et fiche machine (SPEC § 288) **[Validé le 23/12]**

- Corrigé : cases de la carte de chaleur disparues, pastilles trop grosses,
  boutons ‹ › décalés, « HP HP », commit de 40 caractères en bas de page.
- Mesuré : carte de chaleur 322 → 120 px de haut, pastille 38 → 31 px. Rien
  côté serveur ni agent. Objectifs inchangés ✅.

## Lisibilité des quatre apparences (SPEC § 289) **[Validé le 23/12]**

- Contrôle de 37 pages dans les 4 apparences (jour, nuit, téléphone) :
  contrastes réels et débordements corrigés, sans changer les styles.
- Coût : CSS seulement (+0,1 Ko compressé) ; RAM, CPU et disque inchangés.

## Apparences Boréal, Terminal et Prune (SPEC § 290) **[Validé le 23/12]**

- Trois apparences de plus dans Mon compte, chacune avec sa nuit et sa
  version téléphone ; 7 apparences contrôlées sur 37 pages.
- Mesuré : feuille de style 94,0 → 97,3 Ko compressés (en cache dans le
  navigateur) ; aucun calcul de plus par page, rien côté agent.
- À essayer : Mon compte › Apparence.

## Finitions de toutes les apparences (SPEC § 291) **[Validé le 23/12]**

- 5 bugs et 6 améliorations : compteurs, filtres des Sondes, champs de
  saisie mieux visibles, tableaux entiers dès 1 280 px, boutons plus grands
  sur téléphone.
- Mesuré : feuille de style 97,5 → 98,5 Ko compressés ; RAM, CPU et
  disque inchangés, rien côté agent.

## Derniers défauts de l'interface (SPEC § 292) **[Validé le 23/12]**

- 4 bugs et 3 améliorations : historique des règles, saisie d'un nom IPAM,
  Flux bloqués, téléphones de 320 px, menu, page introuvable, anglais.
- Mesuré : feuille de style 98,5 → 98,8 Ko compressés ; RAM, CPU et
  disque inchangés, rien côté agent.

## Impression, noms longs, clavier (SPEC § 293) **[Validé le 23/12]**

- Impression et PDF : couleurs de jour depuis tous les thèmes, barres et
  objectifs visibles, tableaux entiers. Noms de machine longs sur téléphone.
- Mesuré : feuille de style 98,8 → 99,7 Ko compressés ; RAM, CPU et
  disque inchangés, rien côté agent.

## Tablette, téléphone couché, contraste élevé (SPEC § 294) **[Validé le 23/12]**

- Tableaux entiers sur tablette, ruche régulière à toutes les largeurs, menu
  utilisable téléphone couché, couleurs utiles gardées en contraste élevé.
- `CLAUDE.md` mis à jour : règles de l'interface, essais, fusion.
- Mesuré : feuille de style 99,7 → 101,3 Ko compressés ; RAM, CPU et
  disque inchangés, rien côté agent.

## Documentation, page de statut, sondes en anglais (SPEC § 295) **[Validé le 23/12]**

- Exemples des agents avec le port 9440, `nano .env` dans le démarrage rapide,
  titre de l'administration du serveur à jour (français et anglais).
- Logo de la page de statut dessiné ; sondes : « Faite depuis », en anglais
  « Run from » (avant : « Since »).
- Mesuré : +0,2 Ko sur la page de statut ; RAM, CPU et disque inchangés.

## « Disque chaud » sur un NVMe (SPEC § 296) **[Validé le 23/12]**

- Température d'un NVMe lue en direct chaque minute, au lieu de la valeur SMART
  répétée 30 min : un pic ne déclenche plus l'alerte à lui seul.
- Mesuré : 6 µs et 296 octets par disque et par minute (fichier d'essai) ; RAM
  et disque inchangés. Vu sur une vraie machine Proxmox (0.24.1).

## Équipement avec un agent (SPEC § 297) **[Validé le 23/12]**

- Page de `unifi` : graphiques Linux puis UniFi, au lieu d'UniFi seulement.
- Mesuré : rien côté agent ; un tableau de plus à calculer à l'ouverture de ces
  pages seulement. Demande un nouveau serveur.

## Prochain passage des timers à délai (SPEC § 298) **[Validé le 23/12]**

- « Prochaine » remplie pour les timers du genre « toutes les 15 min », dont
  `mirador-agent-root`.
- Coût (calculé, pas mesuré) : une série de plus par timer à délai, aucun appel
  de plus. Demande un nouvel agent.

## Sondes : « 0,3 ms » au lieu de « 0 ms » (SPEC § 299) **[Validé le 23/12]**

- Une décimale sous 10 ms, comme sur les courbes. La mesure était déjà juste.
- RAM, CPU et disque inchangés, rien côté agent. Demande un nouveau serveur.

## Sondes et tâches : étiquettes alignées (SPEC § 300) **[Validé le 23/12]**

- Colonne « État » des sondes et frise des tâches alignées à gauche sur
  ordinateur et tablette ; téléphone inchangé.
- RAM, CPU et disque inchangés, rien côté agent. Demande un nouveau serveur.

## Fiche d'une sonde : courbe interactive (SPEC § 301) **[Validé le 23/12]**

- Valeur au survol, axes et zoom sur « Temps de réponse — 24 h » ; échelle
  adaptée aux mesures, seuil « lente » réel de la sonde.
- Une seule lecture, comme avant ; rien côté agent. Demande un nouveau serveur.

## Entrées des agents mieux bornées (SPEC § 302) **[Validé le 23/12]**

- 12 corrections du serveur, une par commit : alertes, notifications, flux
  bloqués, trafic, liste de blocage, commandes à copier, InfluxDB, quotas,
  tâches et sauvegardes, changements, logs.
- Usage normal inchangé. Aucune migration de la base, aucun réglage nouveau.
- RAM, CPU et disque : à mesurer sur le vrai serveur après la mise à jour
  (carte « Santé de mirador »), à comparer aux chiffres d'avant.
- Demande un nouveau serveur ; mise à jour des agents pas obligatoire.

## Budgets par machine et liste de blocage confirmée (SPEC § 303) **[Validé le 23/12]**

- Logs, points de métriques, sites web et alertes de webhook : un budget large
  par machine ou par webhook. Une machine qui déborde est freinée, pas les autres.
- Liste de blocage : les adresses sont proposées, un administrateur confirme.
  **Après la mise à jour, si elle est déjà publiée : confirmer les adresses** (Flux
  bloqués › Mon réseau), ou cocher « Publier sans confirmation ».
- Aucune migration de la base. RAM, CPU et disque : à mesurer sur le vrai serveur.
- Demande un nouveau serveur ; mise à jour des agents pas obligatoire.

## Adresses des sondes montrées sans secret (SPEC § 304) **[Validé le 24/12]**

- Identifiants et jetons retirés de l'adresse dans les alertes, les messages,
  l'historique des envois et le journal d'audit. L'adresse entière reste sur la
  page Sondes, pour les administrateurs.
- Textes déjà gardés nettoyés au premier démarrage. Aucune migration de la base.
- RAM, CPU et disque : à mesurer sur le vrai serveur après la mise à jour.
- Demande un nouveau serveur ; mise à jour des agents pas obligatoire.

## Logs et essai du masquage : mémoire bornée (SPEC § 305) **[Validé le 24/12]**

- Recherche, export et mode direct bornés en octets, pas seulement en lignes.
  Les lignes les plus récentes sont gardées ; un export coupé le dit.
- Pages de logs : 4 à la fois par compte ; export : 1 par compte, 3 en tout.
- RAM, CPU et disque : à mesurer sur le vrai serveur après la mise à jour.
- Demande un nouveau serveur. L'agent est un peu changé aussi (masquage), sa mise
  à jour n'est pas pressée.

## Lignes de pare-feu mieux reconnues (SPEC § 306) **[Validé le 24/12]**

- Une ligne n'est comptée comme pare-feu, et retirée des logs, que si elle vient du
  noyau (ou de `ulogd`) et en a toute la forme. Sinon elle reste dans les logs.
- Demande un nouveau serveur ; les agents ne changent pas.

## Tâches et applications : chaque machine a sa place (SPEC § 307) **[Validé le 24/12]**

- Historique des tâches : 2 000 tâches et 20 Mio au plus par machine qui envoie.
- Applications : une lecture en échec garde le dernier état au lieu de le changer.
- Migration 0071 (une colonne). Demande un nouveau serveur, pas de nouvel agent.
- RAM, CPU et disque : à mesurer sur le vrai serveur après la mise à jour.

## Alertes : nombre borné par machine (SPEC § 308) **[Validé le 24/12]**

- 500 alertes en même temps et 2 000 dans l'historique, par règle et par machine.
- Migration 0072 (un index). Demande un nouveau serveur, pas de nouvel agent.

## Entrée InfluxDB : mémoire bornée (SPEC § 309) **[Validé le 24/12]**

- Requêtes traitées par lots de 4 Mio. 1,8 ms pour 900 points (1,2 ms avant).
- Demande un nouveau serveur. Rien à changer dans Telegraf.

## Compte repris en main : connexion unique retirée (SPEC § 310) **[Validé le 24/12]**

- `utilisateur-secours` retire aussi le lien de connexion unique. L'identité
  retirée ne revient que si la personne la lie de nouveau (« Mon compte »).
- Migration 0073 (une table). Demande un nouveau serveur, pas de nouvel agent.

## Textes des règles et des messages : travail borné (SPEC § 311) **[Validé le 24/12]**

- Même syntaxe, même résultat ; un texte démesuré est remplacé par le texte de
  secours au lieu d'occuper le serveur.

## Requêtes : étiquettes bornées (SPEC § 312) **[Validé le 24/12]**

- Limites sur `label_replace`, `label_join`, `absent`, `count_values`, les légendes
  et les résultats gardés en mémoire. Règles et tableaux livrés : inchangés.
- RAM, CPU et disque : à mesurer sur le vrai serveur après la mise à jour.

## Petites corrections de la revue (SPEC § 313 à § 320) **[Validé le 24/12]**

- **129 points de gravité basse** repris un par un, en 8 groupes : secrets, comptes
  et sessions, codes 2FA, comptes limités, places par compte, une machine n'arrête
  pas le parc, une machine ne parle que pour elle, fichiers et connexions.
- Migrations 0074 et 0075 (une table, deux colonnes). Demande un nouveau serveur ;
  les agents ne changent pas.
- **À savoir après la mise à jour** :
  - le code 2FA est demandé à plus d'endroits (SPEC § 315) ;
  - une adresse publique qu'une machine dit avoir passe « à confirmer » dans la
    liste de blocage ; l'ajouter à « jamais bloquées » si besoin ;
  - connexion unique, S3, SFTP et certificats ne joignent plus la machine du
    serveur par `127.0.0.1` : mettre son adresse du réseau ;
  - `docker-compose.yml` a une taille de journal en plus : à recopier.
- RAM, CPU et disque : à mesurer sur le vrai serveur après la mise à jour.

## Liste de blocage : ports publiés par Docker (SPEC § 321) **[Validé le 24/12]**

- Le script des VPS bloque aussi les adresses vers les conteneurs Docker.
- Demande un nouveau serveur, puis de relancer le script sur les VPS qui l'ont déjà.
- RAM, CPU et disque du serveur : inchangés (script lancé sur les VPS seulement).

## Listes d'adresses : une par ligne (SPEC § 322) **[Validé le 24/12]**

- « Jamais bloquées » accepte une adresse par ligne, comme l'écran le dit.
- Demande un nouveau serveur. RAM, CPU et disque : inchangés.

## « Liste de blocage » : son onglet, plus simple (SPEC § 323) **[Validé le 24/12]**

- Onglet à part, à côté de « Mon réseau ». Mise en place guidée, « C'est à moi », qui lit la liste, adresses publiées et
  déjà protégées, erreurs ligne par ligne.
- Demande un nouveau serveur ; le script des VPS ne change pas.
- RAM : 50 petites entrées au plus. Disque : rien de plus. CPU : à l'ouverture de
  la page seulement (pas mesuré sur le vrai serveur).

## Liste de blocage : par l'adresse des agents, et plages (SPEC § 324, § 325) **[Validé le 24/12]**

- La liste passe par l'adresse des agents : plus de 401 derrière une page de connexion.
- Plages `/24` et `/64` proposées dès 3 adresses insistantes, toujours à confirmer.
- Demande un nouveau serveur, puis de relancer le script sur les VPS (l'ancien
  marche encore : `/24` adresse par adresse, sans les `/64`).
- RAM, CPU et disque : rien de mesurable en plus (pas mesuré sur le vrai serveur).

## Liste de blocage : alerte, durées, hébergeurs, bilan (SPEC § 326) **[Validé le 24/12]**

- Alerte si un VPS ne lit plus, durée au choix, nombre à confirmer sur l'onglet et
  dans le résumé, hébergeur de chaque adresse, paquets bloqués par VPS.
- Demande un nouveau serveur, puis de relancer le script sur les VPS (nom et bilan).
- Mesuré : base des réseaux 7 Mo de disque, 0,2 s par recherche, rien gardé en RAM
  à part les réponses. Pas mesuré sur le vrai serveur.

## Hébergeurs : téléchargement plus tôt, état écrit (SPEC § 327) **[Validé le 24/12]**

- Base demandée 1 min après le démarrage au lieu de 5 à 6, et la page dit pourquoi
  les noms manquent. Pas de coût de plus.

## Liste de blocage : recherche, hébergeurs, SSH, scripts, courbe (SPEC § 328) **[Validé le 24/12]**

- Recherche d'une adresse, adresses rangées par hébergeur, connexions SSH ratées
  proposées, scripts trop vieux signalés, paquets bloqués par jour sur 30 jours.
- Seul le serveur est à mettre à jour (script de la 0.26.0 : rien à relancer).
- Pas mesuré sur le vrai serveur : RAM et CPU.

## Liste de blocage : sondes HetrixTools jamais bloquées (SPEC § 329) **[Validé le 24/12]**

- Case dans les réglages de la liste. Leur liste officielle est relue chaque jour ;
  la dernière bonne est gardée si le téléchargement rate.
- Seul le serveur est à mettre à jour. Sortie HTTPS vers hetrixtools.com.
- Pas mesuré sur le vrai serveur : RAM et CPU.

## Logs : « stderr » pas affiché sur une ligne sans gravité (SPEC § 330) **[Validé le 24/12]**

- Marque « stderr » retirée des lignes info, notice et debug, dans la page Logs et
  en mode direct. Le détail garde le champ « stream ».
- Documentation : exclure l'API des agents de l'AppSec de CrowdSec, dans le proxy
  (Traefik / Pangolin, nginx).
- Seul le serveur est à mettre à jour. Coût : une comparaison par ligne affichée,
  pas de mesure à faire.

## Page Tableaux : ouverture sans attendre les calculs (SPEC § 331) **[Validé le 24/12]**

- Chiffres des cartes calculés en fond ; la page attend 0,5 s au plus, montre les
  derniers connus, puis se recharge seule.
- Mesure sur une base ralentie (50 ms par lecture, 62 lectures) : ouverture en
  **0,66 s** au lieu de **3,2 s** ; pages suivantes 6 ms, comme avant.
- Seul le serveur est à mettre à jour. À confirmer sur le VPS : la page s'ouvre
  en moins d'une seconde.

## Tableau Synology : onduleur du NAS (SPEC § 332) **[Validé le 24/12]**

- Autonomie : orange sous 5 min (avant : 15), rouge sous 2 min. État en clair
  (« Sur secteur »…). Les deux charges sont maintenant lues.
- Serveur **et** collecteur à mettre à jour. Coût : deux séries de plus par NAS.
- Pas essayé sur un vrai NAS : à confirmer après la mise à jour du collecteur.

## Page d'une alerte : le conteneur en cause (SPEC § 333) **[Validé le 24/12]**

- Nom du conteneur dans le titre. Alerte de mémoire : sa mémoire et sa limite à la
  place des plus gros processus de la machine (Docker et LXC de Proxmox).
- Seul le serveur est à mettre à jour. Coût : six petites lectures au plus à
  l'ouverture de la page.
- Relevé du 24/12 (`docker stats`), à l'origine de l'alerte : mirador-server à
  **292,6 Mio sur 300** (97,5 %, objectif < 256 Mio **dépassé**), 41,1 Go lus sur
  le disque. Piste : plus assez de place pour les fichiers de la base de mesures,
  relus sans cesse. Essai conseillé : `mem_limit` à 512m, `GOMEMLIMIT` inchangé.
  Quelques minutes après le changement : CPU de 19 % à **~1 %**, lectures disque
  presque arrêtées (3,01 puis 3,03 Go), mémoire 420 Mio dont une part de fichiers
  que le noyau peut reprendre. À mesurer après un jour avant de changer les valeurs
  conseillées.

## Logs : histogramme de toute la période (SPEC § 334) **[Validé le 24/12]**

- Le graphique ne comptait que les 2 000 lignes les plus récentes. Toute la période
  est maintenant comptée, une fois la page affichée.
- Mesure (`MESURE=1 go test -run TestMesureJournee`) : 1,38 million de lignes en
  0,45 s, 9,6 Mo passagers. Arrêt à 3 s.
- Seul le serveur est à mettre à jour.

## Santé de mirador : services manquants (SPEC § 335) **[Validé le 24/12]**

- 8 lignes ajoutées pour le serveur, 5 par collecteur. Pannes d'écriture et heartbeat en
  échec signalés.
- Mesure (démonstration) : page servie en 12 à 31 ms ; trois séries internes de plus.
- Seul le serveur est à mettre à jour.
- Pas vérifié sur un vrai conteneur : la ligne « Mémoire du conteneur » (essais avec des
  fichiers simulés). Seuil de relecture (1 Go en 1 h) à revoir avec des mesures réelles.

## Santé de mirador : script de blocage et lecture des flux bloqués (SPEC § 336) **[Validé le 24/12]**

- Ligne « mirador-blocage » : le script qui met à jour la liste sur chaque VPS, avec ceux
  qui ne lisent plus ou qui sont trop vieux.
- Lecture des flux bloqués : agents (iptables, nftables) et collecteur (OPNsense). Un
  pare-feu régulier qui n'envoie plus rien depuis 24 h est signalé.
- Mesure : 6 ms pour 100 pare-feu et 500 000 lignes ; aucune mesure de plus.
- Seul le serveur est à mettre à jour.

## Logs sur téléphone : lignes coupées, texte trop gros (SPEC § 337) **[Validé le 25/12]**

- À 390 px, avec un nom de conteneur long : 105 px coupés avant, 0 après.
- Taille du texte : à confirmer sur un vrai iPhone (l'agrandissement de Safari ne se
  reproduit pas dans les essais).
- Aucun coût ; seul le serveur est à mettre à jour.

## Fiche d'une sonde sur téléphone : plus compacte (SPEC § 338) **[Validé le 25/12]**

- « Voir aussi » sur une ligne, état non répété, courbes sans vide ni cadre.
- 252 vues contrôlées (sept apparences, jour et nuit, 360 à 1400 px) : aucun débordement.
- Aucun coût ; seul le serveur est à mettre à jour.

## Page Sondes : barre des 24 h et filtres (SPEC § 339) **[Validé le 25/12]**

- Barre d'une case par heure, filtres sur une rangée, filtre par étiquette, temps de
  réponse en grand sur téléphone.
- Mesuré : 15 ms de plus à l'ouverture de la page pour 52 sondes, 264 ms pour 1 000.
- Seul le serveur est à mettre à jour.

## Fiche d'une sonde : la courbe dès le premier écran (SPEC § 340) **[Validé le 25/12]**

- Haut de page resserré sur téléphone, formulaires repliés : page deux fois plus courte
  (3 366 → 1 582 px à 390 px de large).
- Aucun coût ; seul le serveur est à mettre à jour.

## Logs : exclure des mots, des textes, des messages (SPEC § 341) **[Validé le 25/12]**

- Champ « Exclure », `-mot` dans la recherche, bouton « Exclure ce message » ; les
  exclusions ne sont plus perdues en relançant « Chercher ».
- Mesure : 30 ns par ligne sans exclusion, 1,1 µs avec cinq. Seul le serveur est à mettre à jour.

## Téléphone : haut des pages plus court (SPEC § 342) **[Validé le 25/12]**

- Bouton « + Ajouter » à droite du titre, pastilles sur une ligne, filtres et cartes déjà
  réglées repliés : 100 à 750 px de moins selon la page (à 390 px de large).
- Aucun coût ; seul le serveur est à mettre à jour.

## Cybersécurité (SPEC § 343 à 351) **[Validé le 25/12]**

- Alertes : SSH réussi après beaucoup d'échecs, faille déjà exploitée à corriger, compte ou
  droits modifiés, sudo refusé, fichier sensible modifié.
- Pages : « Cybersécurité » (points à traiter d'abord) et page d'une adresse IP.
- Mesures : 0,13 µs par ligne de log sur le serveur ; assistant root 0,3 ms et 76 Ko toutes les
  15 min ; pages ouvertes en 7 à 8 ms ; une dizaine de séries de plus par machine.
- À mettre à jour : serveur et agents. Pour suivre les clés SSH : relancer la commande
  d'installation de l'agent sur chaque machine Linux.
- Ajouts (§ 350 et 351) : tableau par machine, bouton « Bloquer », dernières connexions SSH, ports
  ouverts, connexions ratées à mirador, courbes de 7 jours, pastille du menu, ligne dans le résumé
  de la semaine, conteneurs Docker risqués. Totaux SSH et flux corrigés. Page : 4 à 8 ms ; agent :
  aucune requête Docker de plus, moins de 1 µs par conteneur.

## Cybersécurité : idées de SIEM (SPEC § 352 à 360) **[Validé le 25/12]**

- Chronologie d'une machine ou d'une adresse, suites d'actions suspectes, alertes sur les logs,
  attaques web, listes publiques d'adresses malveillantes, sorties suspectes, heures
  inhabituelles, journal de sécurité de Windows, suivi des incidents.
- Mesures, serveur : listes 1,4 Mo de RAM et 0,7 Mo de disque (45 550 adresses), 0,4 µs par
  recherche ; alertes sur les logs 0,16 µs par ligne et par alerte ; pages en 4 à 6 ms ; événements
  7 Mo de disque pour un parc très attaqué (3 300 lignes par jour), écrits une fois par minute.
- Mesures, agent : 1,9 µs par requête web lue ; rien de plus si « Trafic web » est coupé.
- Dans les objectifs : aucune solution à chercher.
- À mettre à jour : serveur et agents. Windows : relancer la commande d'installation de l'agent
  (droit de lire le journal de sécurité). Listes : à activer dans Réglages › Fonctions.

## Téléphone : mode administration dans la barre du haut (SPEC § 361) **[Validé le 25/12]**

- À côté de la loupe au lieu d'une ligne de plus : 48 px gagnés en haut de chaque page.
- Aucun coût ; seul le serveur est à mettre à jour.

## Téléphone : plus de place sur toutes les pages (SPEC § 362) **[Validé le 25/12]**

- 11 points : aide derrière « ? », filtres repliés, réglages sur une ligne, pastilles, listes courtes.
- Mises à jour des agents : 783 → 234 px avant les données ; Disponibilité : page de 9 235 → 5 381 px.
- Aucun coût sur le serveur ; seul le serveur est à mettre à jour.

## Cybersécurité : « C'est voulu » et barres (SPEC § 363 à 365) **[Validé le 25/12]**

- « C'est voulu partout » : un clic par conteneur, pour toutes les machines.
- « C'est voulu » marche sur les conteneurs ; les clics déjà faits comptent après la mise à jour.
- Adresses : une phrase (total, hier, écart) à la place des barres sans jour ni chiffre.
- Aucun coût ; seul le serveur est à mettre à jour.

## Cybersécurité : cinq ajouts (SPEC § 366 à 370) **[Validé le 25/12]**

- Tâches et services ajoutés, ports vus d'Internet, sudo sans mot de passe, fin de support et
  redémarrages, HTTPS trop ancien.
- **Mesures** : assistant root 0,4 ms et 100 Ko toutes les 15 min ; test des ports 13 s au plus et 2 ms
  de calcul par adresse et par jour ; page « À traiter » 8 ms, « Vu d'Internet » 6 ms.
- À mettre à jour : serveur, puis agents (tâches et sudo) et collecteur (HTTPS des sondes qu'il fait).
- À faire par l'utilisateur : écrire ses adresses publiques dans « Vu d'Internet ».

## Cybersécurité : comptes oubliés, listes noires, faux mails, HSTS (SPEC § 371 à 374) **[Validé le 25/12]**

- Quatre contrôles de plus dans « À traiter » ; détail des listes et des domaines dans « Vu d'Internet ».
- **Mesures** : une vingtaine de questions DNS par adresse ou domaine et par jour ; rien de mesurable
  sur les agents (même lecture que le § 366).
- À mettre à jour : serveur, agents (comptes) et collecteur (HSTS des sondes qu'il fait).
- À faire par l'utilisateur : écrire ses domaines dans « Vu d'Internet ».

## Messagerie : serveur mailcow (SPEC § 375) **[Validé le 25/12]**

- Messages, file d'attente, quarantaine, blocages, boîtes, quatre alertes. Lecture seule, par l'API.
- Messages en trois colonnes (demande du 25/12) : nombres à côté des filtres, bandeau d'état,
  lignes de journal, dossier d'arrivée, sens interne, alias d'origine, export CSV.
- **Mesures** : 4 ms et 0,5 Mo par minute ; première lecture 0,6 s ; 131 Mo de disque au plafond
  (200 000 messages, 300 000 lignes) ; page en 12 ms d'ordinaire, 0,3 s au plafond.
- Dans les objectifs : aucune solution à chercher.
- Essayé sur un vrai mailcow 2026-12a installé pour l'occasion.
- À faire par l'utilisateur : clé d'API en lecture seule dans mailcow, puis Messagerie › Réglages.

## Apparence « Encre » (SPEC § 376) **[Validé le 25/12]**

- Huitième apparence, dans l'allure de mailcow Logs Viewer. Aucun coût ; serveur seulement.

## Relecture de tout ce qui précède (SPEC § 363 à 376) **[Validé le 25/12]**

- Demande du 25/12 : corriger les bugs des derniers ajouts. Une trentaine corrigée avant publication.
- Les plus gênants : une adresse mail trop longue arrêtait toute la lecture de mailcow ; analyses du
  filtre antispam perdues ou échangées ; panne de DNS ou de réseau prise pour « tout va bien » ;
  dernière connexion mal lue sur Raspberry Pi ; compte bloqué toujours montré.
- **Mesures** : lecture de mailcow 4 ms au lieu de 3,5 ; agents inchangés (0,4 ms par relevé).

### Interrupteurs et cases à cocher (25/12, SPEC § 377) **[Validé le 25/12]**
- Réglages oui / non : interrupteurs. Listes et tableaux : cases. Dessinés dans la couleur et la forme de chaque apparence.
- Vérifié : huit apparences, jour et nuit ; 1 780 cases dans 161 pages, à 1400 et 390 px, aucune déformée.

## Messagerie : de quoi arrêter mailcow Logs Viewer, et Stalwart (SPEC § 378 à 381) **[Validé le 25/12]**

- mailcow, Stalwart, ou les deux (cinq serveurs au plus), choisis en haut de la page.
- Lecture : statistiques par boîte et alias, mots de passe volés, pics d'envoi, blocages, DNS complet, rapports
  DMARC et TLS, téléphones, limites. Quatre alertes de plus (257 règles en tout).
- Actions, éteintes au départ : quarantaine, file, blocage d'une adresse, envoi d'une boîte coupé.
- **Mesures** : deux serveurs lus en 25 ms et 7 Mo passagers, au plus une fois par minute ; mémoire gardée
  stable ; un envoi de Stalwart 0,35 ms ; 210 rapports 80 Ko ; pages en 5 à 8 ms ; programme + 0,8 Mo.
  Dans les objectifs.
- **Essayé** sur un vrai mailcow 2026-12a et un vrai Stalwart 1.3.2 installés pour l'occasion.
  Pas essayé : téléphones ActiveSync, vraie boîte de rapports chez un hébergeur, DNS publics de l'utilisateur.
- À mettre à jour : serveur seulement.
- À faire par l'utilisateur : clé de lecture (et clé d'écriture s'il veut les actions), boîte des rapports ;
  garder l'ancien outil une à deux semaines pour comparer, puis l'arrêter.

## Alerte « Attaques web » : les requêtes faites (SPEC § 382) **[Validé le 25/12]**

- La page de l'alerte montre les pages demandées, ce qui est cherché, la réponse du site et le nombre de fois.
- Marche sur les alertes déjà là. Serveur seulement ; rien de plus sur les agents ni sur le disque.

## Relecture de la messagerie (SPEC § 383) **[Validé le 25/12]**

- Deux relectures indépendantes, 26 défauts corrigés avant publication, chacun avec son essai.
- **Mesures** : piège de 100 Ko dans la boîte des rapports : 47 Mo passagers au lieu de 3,5 Go ; base des rapports
  bornée à 200 Mo.

## Revue de bugs de toute la stack (SPEC § 384 à 390) **[Validé le 26/12]**

- **Demande du 25/12** : chercher les bugs partout (serveur, interface, agent, collecteur), les montrer, puis tout corriger.
- **99 points corrigés** (10 hauts, 42 moyens, 47 bas), avec leurs tests ; deux questions tranchées : audit masqué pour
  un compte « lecture », PC éteint chaque nuit enfin signalé pour ses mises à jour de sécurité.
- **Publié** : version 0.35.1, le 26/12 (PR #237).
- **À mettre à jour** : serveur, agents (Linux, Windows, FreeBSD) et collecteurs.
- **À faire après la mise à jour** :
  - VPS : relancer une fois `installer-maj-serveur.sh` (reprise après une coupure) ;
  - « C'est voulu » : à recliquer pour les machines déjà renommées ;
  - deux appareils UniFi du même nom : en renommer un, sinon leurs débits ne sont pas dessinés ;
  - copies de modèles déjà faites : marges, rythmes et étiquettes à remplir, ou copie à refaire ;
  - GPO : pour rallumer les logs, écrire `MIRADOR_JOURNAL=oui` (enlever la ligne ne suffit plus).
- **Normal après la mise à jour** : la courbe du swap s'arrête pour les LXC ; une alerte « manque de mémoire » peut
  sonner une fois ; les compteurs SSH montent environ deux fois moins vite (chaque essai compte une fois).
- **Mesures, serveur** (1 500 machines, avant → après) :
  - travail de fond : environ 17 % d'un cœur dans les deux cas (3 essais chacun, de 15,3 à 18,8 %) ; pages : mêmes temps, au bruit près ;
  - bande passante : 0,14 s par heure recalculée, quatre passages, donc environ 0,6 s de CPU par heure ;
  - connexions SSH récentes : 1 Mo au plus (estimé) ; binaire 46,6 → 46,9 Mo.
- **Mesures, agent** : assistant root 0,3 ms, page de Traefik 1,2 ms, checks 3,4 → 3,5 ms par passage ; mémoire
  inchangée ; binaire 10,15 → 10,22 Mo. Collecteur : 11,26 → 11,30 Mo.
- **Contrôles** : 98 paquets avec détection des accès concurrents ; navigateur : environ 2 700 mesures (8 apparences, jour
  et nuit, 390 à 1400 px), impression, anglais, contraste forcé. Deux débordements plus anciens trouvés et corrigés :
  « prochain contrôle » (Terminal, téléphone) et le tableau « État du parc » imprimé.
- **Pas essayé en vrai** : Windows, Hyper-V, FreeBSD, Proxmox, LXC, vCenter, iLO, vrais canaux de notification, Firefox,
  Safari.

## Les quatre bugs restants de la revue (SPEC § 391) **[Validé le 26/12]**

- **Corrigés** : pastille du téléphone (même nombre que le menu), charge d'un LXC qui était celle de l'hôte, bloc Paquets
  qui parlait toujours d'`apt`, alerte sans arrêt sur un certificat syslog court.
- **Publié** : version 0.35.2, le 26/12 (PR #238).
- **À mettre à jour** : serveur, agents et collecteurs (la charge est lue par eux).
- **Normal après la mise à jour** : la courbe de charge s'arrête pour les LXC qui montrent celle du Proxmox, et leurs
  alertes de charge se ferment. Pour garder une courbe : `lxcfs -l` sur le Proxmox (`docs/agents.md`).
- **Mesures** : agent, environ 11 µs de plus par passage dans un conteneur, 352 octets passagers ; rien hors conteneur.
  Serveur : une série de plus par collecteur avec certificat ; mémoire et disque inchangés.
- **Contrôles** : chaque test échoue sans sa correction ; page d'une machine : 64 mesures (8 apparences, jour et nuit,
  390 à 1400 px), sans débordement ni texte trop pâle ; essais avec des données au hasard sur 24 décodeurs : aucun défaut.
- **Tests dans le désordre** : cinq tests échouent s'ils sont mélangés ou lancés deux fois, car ils partagent une mémoire.
  Défaut des tests, pas de mirador ; corrigé ensuite (SPEC § 392).
- **Pas essayé en vrai** : LXC, Rocky, openSUSE, autorité de certificats interne.

## Onglets en anglais et tests indépendants (SPEC § 392) **[Validé le 26/12]**

- **Corrigés** : onglets « Rapports » et « Connexions » traduits ; tests de la flotte et de l'interface indépendants.
- **À mettre à jour** : le serveur seulement, à la prochaine version. Rien d'urgent.
- **Contrôles** : tests mélangés et lancés deux fois, plusieurs ordres : verts. Mémoire, processeur et disque inchangés.

## Domaines, sept contrôles de plus, Cybersécurité mieux rangée (SPEC § 393 à 401) **[Validé le 26/12]**

- **Fait** : page Domaines ; serveurs DNS changés ; certificats créés sans vous ; âge des points et points réglés ;
  sauvegardes ; clés SSH ; antivirus et disque de Windows ; images Docker plus récentes ; page Cybersécurité rangée par
  gravité, sujet ou machine.
- **À mettre à jour** : le serveur, puis les agents (clés SSH, Windows, images). Pour les clés SSH, l'assistant root aussi.
- **À activer si voulu** (Réglages › Fonctions) : certificats créés pour vos domaines, images Docker plus récentes.
- **Mesures serveur**, 100 machines, 500 clés, 1 000 conteneurs, 600 points : liste des points 7 ms à froid et 4 ms ensuite ;
  suivi des âges 12 ms toutes les 10 min, 2 Mo passagers ; 92 Ko en base. Aucune mémoire gardée notable.
- **Mesures agent** : clés SSH 0,24 ms toutes les 15 min pour 100 clés. Objectifs tenus.
- **Contrôles** : 8 apparences de jour et de nuit, 390 à 1400 px, impression, clavier, contraste élevé : aucun débordement,
  aucun texte visible sous 4,5:1. Agent compilé pour Windows, FreeBSD et ARM.
- **Essayé en vrai** : lecture des registres publics Docker Hub, ghcr.io, quay.io, lscr.io, gcr.io, GitLab et Microsoft.
- **Pas essayé en vrai** : un vrai Windows, vos domaines, vos registres.

## Personnes, rapport du mois, bases de données, CAA, clés ailleurs (SPEC § 402 à 407) **[Validé le 26/12]**

- **Fait** : clés SSH rangées ailleurs ; autorités permises (CAA) dans Domaines ; onglet « Personnes » et départs ;
  onglet « Rapport du mois » à imprimer ; page « Bases de données » (PostgreSQL, MySQL, MariaDB) ; titre du téléphone.
- **À mettre à jour** : le serveur, puis les agents avec leur assistant root (clés ailleurs, Personnes).
- **À faire pour suivre une base** : installer son exporteur ; tout est écrit sur la page (`/databases`).
- **Mesures serveur**, 100 machines, 1 000 comptes, 50 personnes : onglet Personnes 21 ms et 10 Mio passagers ; départs
  9 ms toutes les 10 min ; rapport 0,1 ms par heure ; 100 bases 1,3 ms. Programme 47,2 → 47,5 Mo.
- **Mesures agent** : relevé de sécurité complet 0,8 ms toutes les 15 min, 390 Ko passagers ; programme 10,23 → 10,25 Mo.
  Collecteur inchangé. Objectifs tenus.
- **Contrôles** : tests complets, accès concurrents, données au hasard (clés, CAA), gosec sur les paquets touchés ;
  8 apparences de jour et de nuit, 390 à 1400 px, impression, clavier, anglais. Agent compilé pour Windows, FreeBSD et ARM.
- **Essayé en vrai** : exporteurs sur PostgreSQL 16 et MariaDB 10.11 de test, avec copie arrêtée et base coupée.
- **Test instable corrigé** : `TestRevueSanteStockage` lançait un second passage en même temps que la tâche de fond ; la
  mémoire des rapports DMARC appartient maintenant à cette tâche. Sans effet en service.
- **Pas essayé en vrai** : vos machines, vos domaines, MySQL d'Oracle, un vrai téléphone.

## Cluster Proxmox, DHCP, heure des machines, tunnels Pangolin (SPEC § 408 à 411) **[Validé le 26/12]**

- **Fait** : quorum, nœuds et réplications Proxmox ; plages DHCP pleines et serveur DHCP inconnu ; mise à l'heure arrêtée ;
  page « Tunnels » pour plusieurs serveurs Pangolin. Neuf alertes de plus.
- **À mettre à jour** : le serveur, puis les agents (sur Proxmox, l'assistant root aussi) et le collecteur.
- **À faire si voulu** : relancer l'installation du collecteur avec `--dhcp` ; créer une clé « List Sites » dans chaque
  Pangolin et la saisir dans Tunnels.
- **Mesures agent** : cluster 15 µs et 8 Ko passagers toutes les 5 min ; heure : une question toutes les 15 min. Programme
  10,25 → 10,28 Mo.
- **Mesures collecteur** : recherche DHCP, 8 s d'attente, 17 ms de calcul et 15 Mo passagers toutes les 15 min, seulement si
  elle est allumée. Programme 11,30 → 11,35 Mo.
- **Mesures serveur** : Pangolin 0,1 ms et 16 Ko passagers par minute pour 20 sites. Programme 47,5 → 47,8 Mo. Objectifs tenus.
- **Contrôles** : tests complets, accès concurrents, données au hasard, gosec sur les paquets touchés ; 8 apparences de jour et
  de nuit, 390 à 1400 px, impression, clavier, contraste élevé, anglais. Agent compilé pour Windows, FreeBSD et ARM.
- **Essayé en vrai** : recherche DHCP entre réseaux isolés ; question sur l'heure avec un vrai D-Bus.
- **Pas essayé en vrai** : un vrai cluster Proxmox, un vrai Pangolin, vos réseaux.

## Messagerie : quatre onglets par message, liste qui se met à jour seule (SPEC § 412) **[Validé le 26/12]**

- **Fait** : Résumé, Journal, Antispam, Sécurité ; toutes les règles de l'antispam expliquées ; liste actualisée toutes les
  15 secondes.
- **À mettre à jour** : le serveur seulement. Les messages récents sont complétés à la première lecture.
- **Mesures** : 0,7 Ko par message pendant 7 jours (35 Mo au plus) ; lecture de mailcow 3,3 ms et 0,55 Mo passagers, toutes les
  15 s quand la page est ouverte, chaque minute sinon. Programme 47,8 → 47,9 Mo. Objectifs tenus.
- **Contrôles** : tests complets, données au hasard, gosec ; 8 apparences de jour et de nuit, 390 à 1400 px, impression, clavier,
  contraste élevé, anglais ; actualisation regardée dans un vrai navigateur.
- **Pas essayé en vrai** : votre mailcow. Les réponses d'essai suivent le format de Rspamd.

## Pleine largeur, messagerie, Santé de mirador (SPEC § 413 et 414) **[Validé le 26/12]**

- **Fait** : toutes les pages en pleine largeur, huit services de plus dans « Santé de mirador » (deux colonnes sur grand écran),
  taille des bases de messagerie comptée en entier, plus de vide sous les tableaux sans les aides, étiquette « spam », adresses cliquables,
  « suite inconnue » à la place d'un « en cours » sans fin, DNSSEC lu derrière systemd-resolved.
- **À mettre à jour** : le serveur seulement.
- **Mesures** : Santé de mirador servie en 7 ms ; un index partiel et une requête par lecture pour la messagerie ; RAM et
  disque inchangés.
- **Vérifié** : 55 pages à 390, 768, 1024, 1400, 1920 et 2560 px, aucun débordement ; huit apparences de jour et de nuit
  (Santé, Vue d'ensemble, Réglages IPAM, Messagerie), clavier, impression.
- **Confirmé chez l'utilisateur** : systemd-resolved refuse les questions DNSSEC, et son pare-feu filtre le port 53 vers le
  registre. Les DNS de son hébergeur répondent, conteneurs compris : `dns:` à ajouter chez lui.
- **Pas essayé en vrai** : la question au registre (faux serveur DNS seulement).

## Santé de mirador : comptes « lecture », documentation (SPEC § 415) **[Validé le 26/12]**

- **Fait** : détail des pannes réservé aux administrateurs ; tableau des pages complété, en français et en anglais.
- **À mettre à jour** : le serveur seulement. **Mesures** : rien ne change.

## Retours sur la 0.36.0 : Santé, menu, ports vus d'Internet, carte mailcow (SPEC § 416) **[Validé le 26/12]**

- **Fait** : page Santé lisible à toutes les largeurs ; « Domaines » sous « Sondes » ; plus de fausse panne après un premier
  silence d'une adresse ; cartes mailcow et Bases de données : la bonne alerte est affichée ;
  Réglages › Fonctions : un interrupteur aussi pour la page de statut, la connexion unique, la messagerie et les tunnels.
- **À mettre à jour** : le serveur seulement. **Mesures** : rien ne change en mémoire, calcul ou disque.

## Chronologie des sauvegardes, conservation de la messagerie, boîte DMARC (SPEC § 417 à 419) **[Validé le 26/12]**

- **Fait** : onglet « Chronologie » de la page Sauvegardes (24 h, 7 ou 30 jours), avec les prochains jours ; durée de garde
  des messages dans Réglages › Conservation, serveur par serveur ; boîte des rapports DMARC : fréquence, messages par
  lecture, lecture au démarrage, marquer comme lus ou effacer.
- **À mettre à jour** : le serveur seulement.
- **Mesures** : rien de plus en mémoire ni sur le disque ; chronologie : 16 ms au pire à l'ouverture (50 sauvegardes de 60
  exécutions), 4 ms dans la démonstration. Vu aux largeurs 390, 768, 1024, 1400 et 1920, dans les huit apparences de
  jour et de nuit, et à l'impression.
- **Pas essayé** : marquer et effacer sur un vrai serveur mail ; seulement sur le faux serveur IMAP des essais.

## Conservation : la messagerie avec le reste (SPEC § 420) **[Validé le 26/12]**

- **Fait** : une seule grille et un seul bouton dans Réglages › Conservation ; confirmation aussi pour les messages.
- **À mettre à jour** : le serveur seulement. **Mesures** : rien ne change en mémoire, calcul ou disque.

## Proxmox Backup Server, bases de données et Sondes (SPEC § 421) **[Validé le 26/12]**

- **Fait** : PBS et bases de données dans Santé de mirador ; noms des tâches PBS lisibles, aussi dans les alertes ; Sondes
  repliables, dans le menu et sur la page.
- **À mettre à jour** : le serveur seulement. **Mesures** : aucun nouveau relevé ; trois lectures de plus à l'ouverture de Santé de
  mirador.

## Menu sur téléphone : flèche des sous-menus (SPEC § 422) **[Validé le 26/12]**

- **Fait** : zone d'appui plus grande, sous-entrées en retrait.
- **À mettre à jour** : le serveur seulement. **Mesures** : rien ne change.

## Bases de données sous Docker (SPEC § 423) **[Validé le 26/12]**

- **Fait** : bases trouvées par l'agent, un seul bloc à coller, lecture sans port ni collecteur ; versions sans correctifs,
  machines sans sauvegarde, tailles et progression, liens avec le conteneur, alerte « Base qui grossit vite ».
- **À mettre à jour** : le serveur, puis l'agent des machines Docker.
- **Mesures** : 0,3 ms et 0,1 Mo passager par base et par minute dans l'agent ; exporteur 6 Mo ; 20 à 60 séries par base.

## Menu de gauche en groupes à déplier (SPEC § 424) **[Validé le 26/12]**

- **Fait** : quatre accès directs, quatre groupes, total des compteurs sur un groupe fermé, page en cours en pleine couleur.
- **À mettre à jour** : le serveur seulement. **Mesures** : rien ne change.

## Alerte : lien vers les logs d'origine (SPEC § 425) **[Validé le 26/12]**

- **Fait** : bouton vers les lignes qui ont déclenché l'alerte ; mention claire si elles ne sont pas gardées.
- **À mettre à jour** : le serveur seulement. **Mesures** : une recherche d'une ligne par page d'alerte, 0,7 s au plus.

## Mise à l'heure (NTP), SQLite et DuckDB (SPEC § 426 et 427) **[Validé le 26/12]**

- **NTP** : colonne et filtre dans l'Inventaire, serveur de temps utilisé, Windows compris (alerte aussi).
- **SQLite et DuckDB** : trouvées seules par l'agent, conteneurs compris ; taille, progression, journal, dernière écriture ; deux alertes.
- **Validé en particulier** : l'assistant root lit la liste des fichiers ouverts (droit déjà présent, usage nouveau).
- **À mettre à jour** : le serveur et les agents, assistant root compris.
- **Mesures** : agent : 0,03 ms par question à chrony ; assistant : 45 ms et 13 Mo passagers toutes les 15 min pour 24 000 fichiers
  ouverts ; rien sur disque.

## Six améliorations, et bases manquantes (SPEC § 428 à 434) **[Validé le 26/12]**

- **Règles** : test sur 7 jours, comparé à la règle enregistrée.
- **Cybersécurité** : quel programme écrit des mots de passe dans ses logs. Le secret ne quitte jamais la machine.
- **Bases de données** : Redis, Valkey, MongoDB ; dernier export de chaque base, et le script pour en faire un ; machines où SQLite et
  DuckDB ne sont pas cherchés, avec la raison (retour sur Gladys Assistant).
- **Inventaire** : matériel des machines Windows.
- **Consommation électrique** : watts, kWh et coût, par onduleur et par serveur.
- **À mettre à jour** : le serveur, les agents, et le collecteur pour les watts des onduleurs Synology.
- **Mesures** : test de règle sur 7 jours 140 ms ; page MongoDB 14 ms et 1,5 Mo passagers par minute dans l'agent ; page Consommation
  33 ms pour un mois et 10 appareils ; rien sur disque.

## Revue de sécurité du 26/12 (SPEC § 435) **[Validé le 26/12]**

- **Pages sans connexion** : aucune faille ; un test essaie maintenant toutes les adresses sans session.
- **Corrigé** : installation Windows par MSI (dossier créé d'avance), masquage des mots de passe, mémoire du collecteur, script
  d'installation relancé, deux informations trop visibles pour des comptes limités ou en lecture.
- **À mettre à jour** : le serveur, les agents, le collecteur. **Mesures** : rien ne change.

## Coupure de courant : une seule alerte par site (SPEC § 436) **[Validé le 26/12]**

- Onduleur sur batterie : les machines du site qui se taisent rejoignent son alerte ; un message au retour du courant.
- NAS éteint, batterie vide : pas de faux « courant revenu ».
- **Mesures** : 24 µs toutes les 5 s pour 300 alertes. **À mettre à jour** : le serveur seulement.

## Onduleurs réseau, bases, trafic web, sécurité avant connexion (SPEC § 437 à 444) **[Validé le 27/12]**

- **Onduleurs** : carte réseau relevée en SNMP par le collecteur, sept alertes, consommation, coupure de courant.
- **Bases de données** : chiffres et « À faire » en haut, courbes interactives (§ 443), cartes orange seulement pour un vrai problème.
- **Trafic web** : « À regarder », écart avec la veille, courbes interactives (§ 442), mise à jour toute seule ; affichage réparé sur téléphone.
- **Avant connexion** : aucun moyen d'entrer ; une attaque par la mémoire et trois petites gênes corrigées.
- **README** : clé publique du projet et son empreinte.
- **Fausse alerte** : la page de connexion de Pangolin n'est plus prise pour un fichier `.env` (§ 444).
- **À mettre à jour** : le serveur ; le collecteur pour les onduleurs ; l'agent des machines qui ont un proxy web.
- **Mesures** : attaque de la page de connexion : 620 Mo au plus avant, 221 Mo après (programme d'attaque compris) ; Trafic web 23 ms sur 1 h,
  1,2 s sur 7 jours à la première ouverture ; onduleur : 12 séries, rien sur disque.

## Trafic web : temps de réponse, mailcow ; numéro de VLAN ; alertes de l'installation (SPEC § 445 à 448) **[Validé le 27/12]**

- **Temps de réponse** : « > 2,5 s » au lieu d'un faux 2500 ms, mesure jusqu'à 30 s, WebSocket écartés, pointillé quand il n'y a aucune requête.
- **mailcow** : commandes à copier pour avoir la durée et le site ; la page dit que mirador ne change pas nginx.
- **VLAN** : numéro à saisir sur la page du sous-réseau quand Leazone ne le connaît pas ; repris par le schéma.
- **Installation relancée** : plus d'alerte « Tâche ou service modifié » pour les services de mirador, s'ils sont identiques à l'original.
- **Vérifié** : tous les tests ; 4 pages dans les 8 apparences, jour et nuit, 4 largeurs, sans débordement ; modèles de mailcow avec un vrai nginx
  puis sur le mailcow de l'utilisateur.
- **Mesures** (agent) : une ligne de journal 1,2 µs et le direct 2,1 µs, comme avant ; page de métriques Traefik 1,2 → 1,4 ms par lecture ;
  3 séries de plus par site ; page Trafic web, 1re ouverture : 17 → 18 ms sur 1 h, 0,85 → 1,1 s sur 7 jours.
- **À mettre à jour** : le serveur, puis les agents.

## Vue d'ensemble : alertes acquittées (SPEC § 449) **[Validé le 27/12]**

- Une machine dont toutes les alertes sont acquittées n'est plus « à regarder », sauf alerte critique.
- **Mesures** : rien ne change. **À mettre à jour** : le serveur seulement.

## Revue du 27/12 : fonctionnement, téléphone, grand écran (SPEC § 450) **[Validé le 27/12]**

- 2 bugs de fonctionnement (période « 7j » des liens vers les logs, tri des nombres « 12 k ») et 7 défauts d'affichage sur téléphone corrigés.
- Grand écran, de 1200 à 3840 px : rien trouvé.
- **Mesures** : rien ne change. **À mettre à jour** : le serveur seulement.

## Performances du 27/12 : agent, serveur, collecteur, interface (SPEC § 451) **[Validé le 27/12]**

- Courbes ouvertes sur 24 h ou 7 j : 5 fois moins de demandes au serveur. Première visite : 224 → 157 Ko (style et scripts).
- Serveur : −23 % de mémoire allouée par l'interface ; CPU inchangé à navigation égale (7,2 %, test complet) ; 210 Mo au plus (< 256).
- Agent : −20 % de calcul par cycle (0,68 ms toutes les 30 s). Collecteur : déjà léger, rien changé.
- **À mettre à jour** : le serveur, puis les agents (gain faible sur les agents, pas urgent).

## Navigation et options en double (SPEC § 452) **[Validé le 27/12]**

- Options : une seule adresse de l'interface, une seule case « adresses privées », cases SNMP / UniFi / Leazone retirées de Fonctions.
- Menu : 29 → 26 entrées ; Flux bloqués ajouté ; Utilisateurs, Sécurité et Audit dans Réglages › Accès ; Alertes : 4 onglets au lieu de 7.
- Une sauvegarde est montrée et comptée seulement dans Sauvegardes ; Règles › Modifications ouvre l'audit filtré ; chemins cités par les alertes corrigés.
- **Mesures** : rien ne change (ni relevé ni calcul nouveau). **À mettre à jour** : le serveur seulement.

## Nettoyage du code (SPEC § 453) **[Validé le 27/12]**

- Code, styles et paramètres jamais utilisés retirés, copies identiques réunies. Aucun changement visible.
- **Mesures** : rien de mesurable. **À mettre à jour** : le serveur seulement (l'agent marche pareil).

## Contrôle de stabilité (SPEC § 454) **[Validé le 27/12]**

- Mise à jour depuis la 0.42.1 et retour en arrière, arrêts brutaux, disque plein, charge : aucune mesure perdue, bases intactes.
- Corrigé : message de connexion quand le disque du serveur est plein ; phrase fausse de la page Connexion unique.
- **Mesures** : serveur de 134 à 149 Mio sous charge, 132 au repos ensuite (objectif : moins de 256). **À mettre à jour** : le serveur.

## Liste de blocage plus soignée (SPEC § 455) **[Validé le 27/12]**

- État, recherche et chiffres en haut, une carte par sujet, barres, tuiles des lecteurs, boutons qui suivent la page, le reste replié.
- **Mesures** : page 4,8 → 5,4 ms, 75 → 102 Kio avant compression ; aucune lecture de plus. **À mettre à jour** : le serveur seulement.

## Trafic web : courbe des temps de réponse (SPEC § 456) **[Validé le 27/12]**

- Zones grises « aucune requête » au lieu des diagonales, surface médiane-p95, valeur la plus haute écrite, requêtes par minute au survol.
- **Mesures** : aucune lecture de plus, moins de 1 Kio par page. **À mettre à jour** : le serveur seulement.

## Même style soigné sur toutes les pages (SPEC § 457) **[Validé le 27/12]**

- Un seul bandeau de chiffres avec voyants (avant : cinq styles), repère droit sur les cartes, courbe en tête de la liste de blocage, plus d'émojis dans les onglets.
- **Mesures** : aucune lecture de plus ; style 115 → 116 Kio compressé. **À mettre à jour** : le serveur seulement.

## « Disque plein » : cache S3 du PBS ignoré (SPEC § 458) **[Validé le 27/12]**

- Plus de « plein dans X j » pour le cache d'un datastore PBS sur S3 (PBS le vide lui-même) ; le bandeau nomme le disque concerné.
- **Mesures** : une lecture de plus toutes les 10 min, quatre de plus avec un PBS sur S3. **À mettre à jour** : le serveur seulement.

## Alertes prises en charge : la machine repasse en vert (SPEC § 459) **[Validé le 27/12]**

- Vue d'ensemble, page Machines, ruche, écran mural, schéma réseau : une alerte prise en charge ne colore plus la machine, sauf une critique.
- **Mesures** : une requête de plus sur le schéma réseau, rien ailleurs. **À mettre à jour** : le serveur seulement.

## Trafic web : requêtes sans durée dites comme telles (SPEC § 460) **[Validé le 27/12]**

- « requêtes sans durée » au lieu de « aucune requête » ; part connue et machines concernées sous la courbe. « req/min » corrigé sur 24 h et 7 j.
- **Mesures** : une lecture de plus au zoom sur cette courbe. **À mettre à jour** : le serveur seulement.

## Lieu de la machine pris pour le site web (SPEC § 461) **[Validé le 27/12]**

- Trafic web : chaque site est compté à part, même si la machine a un lieu. Proxmox Backup : chaque groupe de sauvegardes aussi, même si la
  machine a un groupe. mailcow : ses serveurs internes ont aussi la durée.
- **Mesures** : agent inchangé ; une série par site, comme prévu au § 219. **À mettre à jour** : le serveur seulement.

## Aide mailcow : réglage gardé après une mise à jour (SPEC § 462) **[Validé le 27/12]**

- Script `post_update_hook.sh` prêt à copier, dans l'aide en français et en anglais. **Mesures** : aucune, texte seulement.

## Trafic web : attente des agents et ancien faux site (SPEC § 463) **[Validé le 27/12]**

- L'attente de configuration des agents mirador (40 s, voulue) n'est plus prise pour de la lenteur. L'ancien faux site n'est plus comparé.
- **Mesures** : une comparaison de texte par ligne lue. **À mettre à jour** : le serveur, et les agents des proxys devant mirador.

## Conteneur relancé, prochain contrôle visible (SPEC § 464) **[Validé le 27/12]**

- L'alerte « conteneur arrêté » se ferme dès le premier relevé après le redémarrage (avant : jusqu'à 5 min). « Prochain contrôle » toujours visible.
- **Mesures** (200 conteneurs) : règle 0,2 → 0,6 ms par minute, soit 0,001 % d'un cœur ; page Conteneurs + 1 ms. Agent : un point par conteneur et par minute.
- **À mettre à jour** : le serveur, et les agents des machines Docker.

## Messagerie : « envoi coupé » à tort (SPEC § 465) **[Validé le 27/12]**

- Le droit lu ne vaut que pour le mot de passe principal. La page et l'action « Couper l'envoi » le disent maintenant.
- **Mesures** : rien de plus n'est lu. **À mettre à jour** : le serveur.

## Messagerie : protocoles de chaque boîte mailcow (SPEC § 466) **[Validé le 27/12]**

- IMAP, POP3, SMTP, Sieve (barré : fermé) et TLS exigé, sous chaque adresse.
- **Mesures** : aucune lecture de plus. **À mettre à jour** : le serveur.

## Affichage téléphone, tablette, grand écran (SPEC § 467) **[Validé le 28/12]**

- 435 pages mesurées de 360 à 3840 px : plus aucune ne déborde. Bas du menu, tableaux de tablette, colonnes du grand écran, impression de nuit.
- **Mesures** : style + 2,7 ko compressés ; serveur inchangé. **Pas essayé** : vrai iPhone, vraie tablette, Safari et Firefox.
- **À mettre à jour** : le serveur.

## Chasse aux bugs (SPEC § 468) **[Validé le 28/12]**

- 31 défauts trouvés et corrigés : mise à jour du serveur, import de la configuration, alertes (coupure de courant, messagerie muette), tunnels, consommation, IPAM, heure (chrony), clés SSH,
  bases en fichier et sous Docker, secrets dans les logs, courbes, Ctrl+K, Trafic web, fiche d'un mail.
- **Mesures** : agent : une question à chrony, comme avant ; aucune lecture réseau de plus ; une ligne en base pour les tunnels, une par messagerie.
- **Pas essayé** : vrai chrony, vrai Leazone, vrai onduleur, vrai Docker pour la mise à jour, Safari et Firefox. **À mettre à jour** : le
  serveur, les agents, le collecteur, `mirador-maj-serveur` sur le VPS.

## Moins d'appels à mirador (SPEC § 469) **[Validé le 28/12]**

- Logs toutes les 10 s (2 s pour une erreur ou une page « en direct »), journal et Docker ensemble ; relevés du collecteur groupés ; une seule
  connexion par agent ; connexions UniFi et Leazone gardées.
- **Mesures** : agent avec Docker 3 860 → 620 requêtes par heure au plus ; collecteur (50 sondes, 20 équipements) 4 200 → 720. Traitement :
  10 s de logs 3,6 → 0,6 ms, une minute de 50 sondes 13 → 0,7 ms.
  Serveur sous charge : 210 Mo au plus (216 avant), 7,6 % d'un cœur (7,3 avant : pareil, ce test n'envoie pas de petits lots).
- **Pas essayé** : vrai proxy d'entreprise, vrai UniFi, vrai Leazone. **À mettre à jour** : le serveur, puis les agents et le collecteur.

## Page Domaines : à faire, registre, sites, fiche, notes (SPEC § 470) **[Validé le 28/12]**

- « À faire » avec la ligne DNS à copier ; bureau d'enregistrement et verrou de transfert ; adresse des sites et alias perdus ; une fiche par
  domaine ; « Relire maintenant » ; notes (prix, renouvellement, qui s'en occupe). Deux alertes de plus : *DomaineRegistre*, *DomaineAdresse*.
- **Mesures** : trois questions DNS par nom et par jour, aucune demande de plus aux registres. 5 domaines et 40 noms : 6 Ko en base, 0,07 ms par
  minute. Pire cas (50 domaines, 2 000 noms) : 254 Ko, 4,8 ms par minute, 1,2 Mo le temps de la lecture, page en 11 ms.
- **Pas essayé** : vos domaines, un vrai transfert, un vrai détournement. **À mettre à jour** : le serveur seulement.

## Domaines : certificats à vérifier, dits clairement (SPEC § 471) **[À valider]**

- « Certificats à vérifier » partout ; carte vide expliquée ; la fiche d'un domaine ne montre plus la lecture ni l'erreur d'un autre.
- **Mesures** : aucune lecture de plus, RAM, CPU et disque inchangés. **À mettre à jour** : le serveur seulement.

## Prochaine étape

Mise à jour le 10/12. Les 7 étapes du plan sont validées (26/11).

**Versions publiées**
- **0.6.34** (27/11) : revue performance, bugs, interface (SPEC § 143).
- **0.6.35** (28/11) : revue de sécurité (SPEC § 144).
- **0.6.36** (29/11) : données perdues en silence, robustesse, heures
  calmes, nouvelles mesures de l'agent (SPEC § 145).
- **0.6.37** (30/11) : page Bande passante, réseau par conteneur Docker,
  NetFlow d'OPNsense ; DisqueLent sur les disques entiers ; GOMEMLIMIT
  230 Mio (SPEC § 145 suite, § 146).
- **0.7.0** (09/12, PR #139 et #140) : mirador pour tous (valeurs neutres,
  assistant), agent Windows et MSI, Linux toutes distributions, ARMv7,
  docs EN/FR. Premier essai de release refusé : image Docker cassée sur
  main (script PowerShell et fichiers du MSI absents de `.dockerignore`) ;
  corrigé, test qui le vérifie, image construite sur une branche dès que
  `deploy/` ou `.dockerignore` changent.
- **0.7.1** (09/12, PR #141 et #142) : « Accepter TLS 1.2 » réglable dans
  l'interface (SPEC § 171), playbook de changement d'adresse du serveur.
- **0.7.2** (09/12, PR #143 et #144) : adresse utilisée par chaque
  machine, revue de sécurité du 09/12 (SPEC § 172, 173), proxy sortant
  (§ 174), agent FreeBSD (§ 175), comptes limités à un site ou un groupe
  (§ 176), connexion unique OIDC (§ 177), exporteurs Prometheus lus par
  le collecteur (§ 178).
- **0.7.3** (09/12, PR #145) : prévision « disque plein » seulement après
  3 jours d'historique (SPEC § 179 ; fausse alerte music:/opt/music) ;
  image FreeBSD gardée en cache dans la CI.
- **0.7.4** (09/12, PR #146 à #148) : CI plus rapide (~11 min → ~4 min,
  SPEC § 180) ; rien ne change à l'usage. Première release vérifiée sur
  la CI de la branche fusionnée (même arbre), sans attendre celle de main.
- **0.7.5** (10/12, PR #150 et #151) : revue de sécurité et de bugs du
  10/12 (SPEC § 181), revue de l'interface du 10/12 (SPEC § 182). Binaires
  et image signés.
- **0.7.6** (10/12) : **manquée**, ne pas installer. Tag et image Docker
  non signée publiés, mais compilation des binaires en échec (paquets
  introuvables sur la nouvelle image GitHub, SPEC § 183.4).
- **0.7.7** (10/12, PR #154 et #155) : retours du 10/12 (SPEC § 183 :
  direct après un redémarrage du serveur, tuiles des sondes, seuils par
  machine) et correctif de la release. Binaires et image signés ;
  remplace la 0.7.6 sur `:latest`.
- **0.7.8** (10/12, PR #157) : page d'une machine, onglet « Système »
  (paquets, tâches planifiées, services), bouton « Seuils d'alerte » en
  haut à droite (SPEC § 183.5 et § 183.6). Serveur seulement ; binaires et
  image signés.
- **0.7.9** (10/12, PR #159) : page Machines, case « Mises à jour de
  sécurité » (machines à paquets de sécurité seulement, les autres en petit
  dessous ; filtre `securite`, SPEC § 183.7). Serveur seulement ; binaires
  et image signés.
- (0.7.10 à 0.7.17 : voir plus haut, sections du 10 au 12/12.)
- **0.8.0** (13/12, PR #172) : **Schéma réseau** (SPEC § 214) : vues
  logique, hébergement (Proxmox, ESXi, Hyper-V, libvirt/KVM, Incus, LXD,
  LXC, nspawn, Docker, Podman), physique (LLDP, CDP, table MAC, UniFi),
  débits en direct, exports (SVG, PNG, draw.io, GraphML, CSV, JSON).
  Serveur, collecteur (SNMP v1/v2c, topologie, vSphere) et agents à
  mettre à jour. Binaires et image signés (28 fichiers, tag sur `main`).
- **0.8.1** (13/12, PR #174) : silences et maintenances modifiables
  (SPEC § 215) ; sélecteur de machines pour grand parc, Modifier partout,
  inhibitions sans PromQL (SPEC § 216) ; schéma réseau corrigé : VPS dans
  leur site, VM sous leur hôte, un seul débit par port, accès Internet
  direct, ponts internes ignorés, OPNsense (Telegraf) en routeur, LAG et
  table des MAC UniFi (SPEC § 217). Serveur et collecteur à mettre à jour.
- **0.9.0** (14/12) : **Trafic web** (SPEC § 219, module à activer,
  décoché par défaut) : journaux d'accès de nginx, Apache, Traefik,
  Caddy, HAProxy, Nginx Proxy Manager lus par l'agent ; compteurs par
  minute, page historique, direct et défilé, classements horaires
  (30 jours), 5 alertes, formats personnalisés, repli sur les pages de
  métriques, aide « à compléter » ; script `--trafic-web`. Conteneurs en
  boucle d'une même panne : une seule alerte, sur la cause (SPEC § 220).
  Schéma : plus de switch non géré inventé (SPEC § 218). Serveur et
  agents à mettre à jour.
- **0.10.0** (14/12) : **Trafic web** rangé en trois pages (Trafic,
  Sources, Réglages, SPEC § 219.15) ; onglet **Requêtes HTTP** en direct
  avec filtres (§ 219.16) ; huit améliorations (§ 219.17) : filtres sans
  rechargement et repliables sur téléphone, filtre par pays, p95 par
  site, « Créer une alerte » depuis un filtre, commandes nft / iptables
  et ajout à la liste de blocage, erreurs 5xx gardées 24 h (option),
  descriptions d'alertes plus claires. Serveur et agents à mettre à jour.
- **0.10.1** (15/12) : interface plus fluide (SPEC § 221) : compteurs du
  menu de gauche et de la barre du bas mis à jour sans recharger la page
  (toutes les 30 s, onglet visible, sans prolonger la session) ;
  changement de page en fondu court, menu immobile ; en-tête
  `Server-Timing` pour mesurer le temps du serveur. Mesuré : 0,1 ms et
  410 octets par relecture. Règles plus légères (SPEC § 222) : règles à
  longue fenêtre et longue attente évaluées au plus toutes les 5 min
  (banc : 0,51 → 0,37 % d'un cœur) ; bloc « Règles les plus coûteuses »
  sur la page Règles. « Site web silencieux » corrigé pour les sites peu
  visités (SPEC § 223). Serveur seul à mettre à jour.
- (0.11.0 et 0.11.1, 16 et 17/12 : voir les notes des Releases GitHub.)
- **0.12.0** (17/12, PR #180) : onglet **Mises à jour système** sous
  Machines (SPEC § 233) : paquets en attente par machine ou par paquet,
  « En attente depuis », commande à copier, pastille des mises à jour de
  sécurité. Serveur seul à mettre à jour.
- **0.13.0** (17/12, PR #181) : **coloration des logs** (SPEC § 234) :
  palette vive, case « Coloration », message JSON mis en forme dans le
  détail, mode direct coloré ; mêmes couleurs dans Trafic web ›
  Requêtes. Serveur seul à mettre à jour.
- **0.14.0** (17/12, PR #182) : bandeau du mode administration,
  **écran mural** dans le menu et amélioré (§ 235), page
  **Sauvegardes** (§ 236). Détail des trois points ci-dessous. Serveur
  et agents Windows à mettre à jour.
- **Correctif (17/12, après 0.13.0)** : bandeau « Mode administration
  fermé » de la barre du haut : fond gris en trop (règle CSS plus tardive
  qui l'emportait), il est maintenant une ligne de texte comme le mode
  ouvert. CSS seul ; serveur seul à mettre à jour.
- **Correctif (17/12)** : **Écran mural** remis dans le menu (sous
  Tableaux, « Mural » dans la barre du bas). Son seul lien était dans le
  bloc « Machines » de la vue d'ensemble, masqué par défaut depuis le
  22/11. Serveur seul à mettre à jour.
- **Écran mural amélioré (17/12, SPEC § 235, validé le 23/12)** : même bandeau
  que la vue d'ensemble (plus de « Tout va bien » avec des muettes),
  cases Sondes et Certificat, machines à regarder en tête, muettes sans
  mesures périmées, jauges, page qui tient à l'écran (étiquettes si
  besoin), bouton Plein écran. Mesuré : page 5,0 → 8,1 Ko toutes les
  30 s, temps de calcul inchangé (≈ 6 ms), aucune requête de plus.
  Serveur seul à mettre à jour.
  Grand parc essayé (§ 235.7) : 158 et 408 machines, saines puis toutes
  muettes, en 1920 et 1280 : jamais de défilement (étiquettes, puis
  « … N de plus »), tri naturel des noms ; page 31 Ko / 11 ms pour 158
  machines, 75 Ko / 16 ms pour 408.
  Par site et alertes (§ 235.8, § 235.9) : `/wall?site=…` (un écran par
  site, boutons en haut), tous les sites rangés en blocs par site, texte
  des alertes dans les tuiles. Corrigé : barre pleine pour une mesure
  absente (mur et page Machines). Site : + 0,4 ms par page.
- **Page « Sauvegardes » (17/12, SPEC § 236, fait, validé le 23/12)** : menu
  « Sauvegardes » (`/backups`) : toutes les sauvegardes (Proxmox, PBS,
  timers, Docker, signal curl, fichiers, Windows), par site, couverture
  des machines, stockage PBS, mots modifiables. Case « c'est une
  sauvegarde » (auto / oui / non). Signal compatible Healthchecks.io et
  Uptime Kuma, taille et fichiers. Agent Windows : Windows Server Backup
  et Veeam Agent lus dans leur journal (**numéros d'événements à
  confirmer**). Mesure démo : page 55 Ko, 5,2 ms ; agent Windows : 2
  lectures de journal / 5 min. Migration 0063. Serveur + agents Windows
  à mettre à jour.
- **Sauvegardes, retours du 17/12 (SPEC § 236.9, validé le 23/12)** : module
  désactivable (comme Trafic web, agents Windows compris) ; bloc des VM
  sans sauvegarde retiré de Tâches planifiées ; datastores PBS sur S3
  (cache) sans « plein dans » ; tuile « Serveur mirador » traduite ;
  « Réussies (24 h) » corrigé. Coût : + 1 requête PromQL par page, agent
  inchangé. Serveur, agents Linux des PBS et agents Windows à mettre à
  jour.
- **Sauvegardes, améliorations du 17/12 (SPEC § 236.10, validé le 23/12)** :
  vérification et nettoyage PBS rangés dans Stockage (plus proposés comme
  sauvegardes) ; section « Dernière copie par VM ou machine » (groupes
  PBS + vzdump : quand, où, combien de copies) ; rapport de la semaine
  des sauvegardes, désactivable (case sur la page, jour, heure, coupé avec
  le module). Mesure 1 000 VM × 2 datastores : page 62 ms (dont 54 ms la
  nouvelle section), 114 Kio ; rapport 54 ms une fois par semaine ; agent
  inchangé. Serveur seul à mettre à jour.

**Installé chez l'utilisateur** : serveur, agents et collecteur en
**0.7.3** (09/12 au soir, confirmé par l'utilisateur).

**À installer par l'utilisateur (0.6.37)**
- Serveur (Réglages › Mise à jour du serveur). `GOMEMLIMIT: 230MiB`
  déjà mis dans le compose du VPS (30/11, fait par l'utilisateur).
- Agents (machine d'essai d'abord) : réseau par conteneur Docker.
- Collecteur, **puis relancer son script d'installation** (port UDP 2055
  autorisé par systemd).
- NetFlow, facultatif : OPNsense › Reporting › NetFlow (LAN et VLAN, v9,
  `IP-du-collecteur:2055`) ; mirador : page du collecteur › Collecte ›
  NetFlow.
- Vérifier le sens UniFi sur la page Bande passante (« Reçu » = colonne
  « Download » de l'interface UniFi).
- Après quelques jours : remesurer le serveur sur le VPS (CPU attendu
  sous 5 % avec GOMEMLIMIT 230 Mio ; mémoire propre au plus 212 Mio en
  0.6.36).

**Réglages GitHub (30/11)**
- Règle `v*` sur les tags : **création permise** (« Restrict creations »
  décoché le 30/11), modification et suppression toujours refusées (une
  version publiée ne peut pas être déplacée ni effacée). Raison : la
  release par le bouton crée le tag avec le jeton du workflow, refusé par
  la règle (1er essai de la 0.6.37, HTTP 422). Ajouter « GitHub Actions »
  aux exceptions n'est pas possible (refusé par GitHub, 422). Effet de ce
  1er essai : image Docker 0.6.37 publiée sans signature ni release
  (`mirador-maj-serveur` la refusait), remplacée par la publication
  complète au 2e essai.
- Relecteur obligatoire sur l'environnement « signature » : réglé
  (vérifié à la 0.6.42).

**Corrigé le 30/11 au soir (retour de l'utilisateur)** : le lien
« Courbe › » de la page Bande passante ouvrait la page générale de la
machine (tableau Linux complet). Il ouvre maintenant la rangée de courbes
**Réseau** de la machine (`/machines/<nom>?periode=…#reseau`) ; VM : rangée
« Machines virtuelles et conteneurs » du tableau Proxmox ; UniFi : rangée
« Trafic » ; conteneur : nouvelle rangée « Réseau » (reçu / envoyé) du
tableau Conteneur. L'onglet « Sondes et liens » de la page machine
s'appelait aussi `#reseau` : renommé `#liens` (sinon l'ancre ouvrait cet
onglet au lieu des courbes ; même défaut avec le lien « Réseau » du
sommaire de la page).

**Restes proposés (prochaine version)**
- Faits depuis (PR #118, #119, #121) : tag posé avant toute publication,
  clé `netflow` retirée aux anciens collecteurs, précalcul par heure de la
  page Bande passante. Installé chez l'utilisateur : **0.6.39** (04/12).
- **0.6.40** (04/12) : SPEC § 148 (alerte d'une sonde supprimée).
- **0.6.41** (04/12) : SPEC § 149 (Explorer).
- **0.6.42** (04/12) : SPEC § 150 (« tous » des filtres de machines),
  § 151 (case « Agents »), § 152 (temps de calcul hors interface,
  Dependabot). **Installée et vérifiée par l'utilisateur le 04/12**
  (« c'est bon »).
- Relecteur obligatoire sur l'environnement « Signature » : **réglé et
  vérifié** (0.6.42 : deux approbations demandées, binaires puis image).
- **0.6.43** (04/12) : `modernc.org/sqlite` 1.64.0 et aws-sdk-go-v2
  1.49.0 (Dependabot #127, #128).
- **0.6.44** (04/12) : ligne « Sondes du serveur » de la page Santé (dit
  combien de sondes sont faites par les collecteurs).

- **0.6.45** (05/12, proposée) : SPEC § 153 (Olvid : bouton « Vérifier »
  sans fausse erreur, cause dite en clair, contrôle du compose dans
  l'assistant). Olvid **installé sur le VPS le 05/12** (service recopié
  dans le compose, bot « mirador » créé, Olvid activé) ; reste à inviter
  le bot et choisir la discussion. Mesure RAM du daemon à reporter
  (`docker stats --no-stream mirador-olvid`, ~170 Mio attendus).
- **0.6.46** (07/12) : SPEC § 154, § 155.
- **0.6.47** (08/12) : SPEC § 156 (alertes d'une machine supprimée ou
  renommée fermées tout de suite).
- **0.6.48** (08/12) : SPEC § 157 (Explorer : échelle auto ; temps
  de calcul jugé sur 1 h). Mesure
  du VPS du 08/12 : CPU ~4 % d'un cœur en régime (objectif < 5 % tenu),
  pointes de 15 min à 5-6 % ; ramasse-miettes ~1 % ; mémoire propre
  ~205 Mio sous `GOMEMLIMIT=230MiB`. Aucun réglage changé.
  Et SPEC § 158 étape 1 (Adresses IP, pour remplacer phpIPAM ;
  désactivé par défaut). Coût mesuré (banc de 500 machines, 2 200
  adresses) : relevé de 112 ms toutes les 5 min (0,04 % d'un cœur),
  rien de gardé en mémoire entre deux relevés, page principale 7,6 ms,
  page d'un /24 0,3 ms ; agent : écart dans le bruit (0,94 / 0,96 ms
  toutes les 5 min) ; aucune série de métriques en plus.
  Et SPEC § 159 (interface en anglais et en français, liens en
  anglais). Coût : rien de plus en français (+0,3 Mio) ; +8,6 Mio une
  fois si un compte passe en anglais ; binaire +0,9 Mo.
  Et SPEC § 160 (machine supprimée hors des tableaux), § 161
  (comparaison vmalert supprimée : une boucle de 5 min et un appel HTTP
  en moins), § 162 (case « filtré par le proxy », heartbeat sur la page
  Santé). Coût : rien de mesurable (un filtre de lecture, une lecture de
  réglage à l'affichage de la page Santé).

- **0.6.49** (08/12) : correctif. Interface figée en 0.6.48 (pages sans
  réponse, `/sante` et agents OK) : blocage entre le moteur d'alertes et
  le filtre des machines supprimées (SPEC § 160, correctif). Mettre à
  jour depuis 0.6.48 sans attendre.

- **0.6.50** (08/12) : SPEC § 163, IPAM étape 2
  (voisins ARP par machine, Leazone pour les étendues et baux DHCP, scan
  ping, alerte « appareil inconnu » ; tout coupé ou sans effet tant que
  l'IPAM est désactivé). Et le correctif du 08/12 : adresses publiques à
  part, deux adresses VLAN de la même carte ne sont plus « changé ».
  Coût mesuré : relevé du serveur 280 ms toutes les 5 min (160 ms avant)
  pour 2 200 adresses + 1 000 voisins + 600 baux + 500 ping, 11,5 Mo
  passagers, rien de gardé ; agent 1 ms pour 1 000 voisins toutes les
  5 min ; collecteur 2,2 ms par relevé Leazone ; scan ping 4 min 20 s au
  pire par heure (calcul). Objectifs tenus. `AF_NETLINK` ajouté aux
  services agent et collecteur (voisins IPv6) : à relancer le script
  d'installation pour en profiter sur les machines existantes.

- **0.6.51** (proposée) : retours du 08/12 sur la 0.6.50 (SPEC § 163) :
  clients UniFi lus par l'IPAM (nom des appareils), chiffres UniFi et
  ligne Leazone sur la page Santé ; cause d'un échec Leazone affichée ;
  « agent » dans la colonne « Envoi direct » d'un équipement avec agent ;
  page IPAM améliorée (cartes cliquables, bloc Sources complet, VLAN /
  plage DHCP / inconnus par sous-réseau, groupes par site, liste de
  toutes les adresses filtrable, IP publiques : carte et filtre).

- **0.6.52** (proposée) : SPEC § 164. Cluster Leazone : serveurs de
  secours sur la carte du collecteur (principal d'abord à chaque relevé,
  bascule visible sur la carte). IPAM : priorité des noms réglable
  (alias UniFi d'abord par défaut, ou nom du bail DHCP d'abord) ; nom
  saisi à la main par adresse (crayon dans la colonne Nom), remplacé par
  celui d'une source. Et SPEC § 165 : sous-réseau (VLAN) créé à la main
  dans l'IPAM, supprimable (migration 0048). Coût mesuré : relevé IPAM
  150 → 153 ms toutes les 5 min (dans le bruit ; choix du nom 0,23 ms et
  110 Ko passagers pour 3 600 vues) ; page IPAM 5,7 → 6,4 ms à
  l'affichage ; collecteur : rien tant que le principal Leazone répond,
  un essai de connexion perdu par relevé (10 s au plus) s'il est en
  panne ; une étiquette de plus sur la série des clients UniFi. Rien de
  gardé en mémoire. Objectifs tenus. Et SPEC § 166 : VLAN lus dans
  Leazone (`/vlans`) : numéro et nom des VLAN même sans étendue DHCP.
  Coût : un GET de plus par relevé, 0,19 ms pour 100 VLAN.

**Validé le 04/12** : SPEC § 144, 145, 147, 148, 149, 150, 151, 152.

**Validé le 08/12** : SPEC § 157, 158 étape 1 (IPAM), 159, 160, 161, 162 ; 0.6.49 en service (console de nouveau accessible).

**Optimisations (15/12)** : VPS mesuré par l'utilisateur : 5,6 % d'un
cœur (ramasse-miettes 2,5 %, règles 2,2 %, logs 0,9 %, mesures 0,6 %,
fond 0,3 %). Fait : SPEC § 222 (règles). Agent (21 Mio, 0,08 %) et
collecteur (10 à 31 Mio) : sous les objectifs, rien d'utile à gagner.
Serveur seul (charge simulée, 3 min) : réception 0,6 % d'un cœur, RSS
max 201 Mo.

**À valider par l'utilisateur**
- SPEC § 226 (après la mise à jour du serveur) : vue d'ensemble sans
  doublons, « À regarder » cliquable, « Tout va bien », menu avec groupe
  Réseau repliable (clic sur le titre) et sous-entrées de Machines
  repliables (flèche à droite de « Machines »), bouton « replier le
  menu » avec une icône « panneau latéral »,
  « Vérifier maintenant » en haut de la page d'une alerte, couleurs des
  courbes, densité compacte dans Réglages › Interface › Apparence.
- SPEC § 225 (après la mise à jour du serveur) : ombres légères sur les cartes,
  cases, boutons et menus ; thème sombre inchangé à l'œil (bords et fin reflet).
  CSS +0,6 Ko compressé.
- SPEC § 224 (après la mise à jour du serveur) : barre du haut unique ;
  page Alertes (compte à rebours au survol, rien au téléphone) ;
  Réglages en 4 groupes ; page d'une alerte. Telegram : boutons
  « Silence 1 h » et « Ouvrir » sous une alerte (si « Ouvrir » manque :
  l'adresse de l'interface n'est pas réglée ou Telegram la refuse).
  Facultatif : cocher « Infos réunies en un message par jour ». Une
  règle CPU qui oscille autour de 90 % ne doit plus envoyer
  « début / fin » en boucle (marge de 5).
- SPEC § 223 (après la mise à jour) : plus d'alerte « Site web
  silencieux » pour Pulseheberg-paris tant que son trafic est en
  rafales ; page Règles › TraficWebSilence : note « règle corrigée par
  mirador (retour du 15/12) », attente 15 min.
- SPEC § 222 (après la mise à jour) : au bout d'une heure, Santé de
  mirador › Temps de calcul : « règles d'alerte » et « ramasse-miettes »
  doivent baisser (2,2 % et 2,5 % le 15/12). Page Règles › « Règles les
  plus coûteuses » : me copier les 5 premières lignes.
- SPEC § 221 (après la mise à jour du serveur) : laisser une page
  ouverte, la pastille du menu (ex. Alertes) doit changer en 30 s au
  plus sans recharger ; changer de page : fondu court, menu immobile.
  Si une page paraît lente : outils du navigateur (F12) › Réseau ›
  cliquer la page › Minutage : la ligne « calcul » est le temps du
  serveur, le reste est le réseau ou le proxy. Me dire quelles pages
  et les deux chiffres.
- SPEC § 209 à 211 (retours du 12/12, après la mise à jour du serveur) :
  noms proposés « SSH - machine » (port si non standard) ; « Dernier
  essai » et « Prochain vers » sous l'état des sondes ; page Sondes
  rangée par machine au-delà de 30 sondes (mesure : 145 → 59 Kio pour 50
  sondes).
- SPEC § 212 : jusqu'à 1 000 sondes. **Mettre à jour les collecteurs
  avant de dépasser 50 sondes sur l'un d'eux** (un ancien garde sa config
  et n'applique plus les changements). Mesuré : collecteur 10 Mio, 1,5 %
  d'un cœur pour 1 000 sondes toutes les 30 s ; page par machine 321 Kio.
- SPEC § 167 (application impersonnelle, lots 1, 2, 3, 5, 6) : relire
  README (anglais par défaut) et `docs/demarrage-rapide.md` ; essayer
  l'assistant sur une installation neuve (`deploy/demarrage-rapide/`) ;
  publier l'empreinte de la clé officielle dans `docs/distribution.md` ;
  rendre public le paquet `ghcr.io/prohand/mirador-server` si le dépôt
  devient public. Ensuite : lot 4 (agent Windows).
- SPEC § 164 : après la mise à jour du serveur **et du collecteur** :
  ajouter dhcp2 dans « Serveurs de secours » de la carte Leazone
  (le jeton est redemandé) ; choisir la priorité des noms (Réglages ›
  IPAM › Noms) ; essayer le crayon « ✎ » sur une adresse. Essai de
  bascule : couper Leazone sur dhcp1, attendre un relevé, la carte
  doit dire « lu sur un secours ».
- SPEC § 166 : après la mise à jour du serveur et du collecteur, les
  sous-réseaux 40, 45, 60, 65 et 70 doivent afficher leur numéro de VLAN
  (et leur nom si une étiquette est donnée dans Leazone, page VLAN) en
  10 min au plus.
- SPEC § 165 : créer un VLAN pas trouvé (page IPAM, sous le tableau),
  le cocher pour le scan ping si voulu, puis le supprimer depuis sa page.
- SPEC § 163 : IPAM étape 2. Après la mise à jour : déclarer Leazone sur
  le collecteur (Collecte › « Leazone (DHCP) », jeton d'un compte
  « readonly »), cocher les sources et, si voulu, le scan ping et
  l'alerte (Réglages › IPAM). Vérifier le ping réel sur un collecteur.
- SPEC § 154 : « (IPv4) » / « (IPv6) » après la dernière adresse vue
  (fiche machine).
- SPEC § 156 : machine supprimée ou renommée : ses alertes (ex. AgentMuet
  de l'ancien nom) se ferment tout de suite. Les alertes ouvertes depuis
  le 07/12 au soir se fermeront à la mise à jour.
- SPEC § 155 : refus depuis une adresse privée (ex. 172.18.2.2) : pas de
  bouton « Autoriser », la page dit de vérifier `MIRADOR_PROXY`.
- SPEC § 146 : bande passante (page, Docker, NetFlow) — **en cours**.
- SPEC § 136 à 142 : pare-feu par machine et flux sortants, carte et
  « Mon réseau », classements, choix d'un pare-feu, grand parc, et les
  améliorations du 27/11 (§ 142, dont adresses SSH connues).
- Après la mise à jour : « Envoyer maintenant » du résumé de la semaine
  (Réglages › Notifications) ; bloc « Noms de domaine » (Réglages ›
  Certificats) ; ajouter la box dans « Adresses SSH connues ».
- 8 fonctions « en service, pas encore essayées », au fil de l'eau :
  § 39 site injoignable, § 49 disponibilité, § 52 motifs de logs, § 54
  incidents, § 81 maintenance récurrente et webhook, § 82 modèles des
  messages, § 84 page de statut publique, § 122 applications d'après
  Docker Compose.

**Facultatif**
- Liste de blocage (désactivée par défaut) : alias OPNsense, script sur
  les VPS.
- Essai réel d'Olvid (`docs/olvid.md`) : daemon lancé et bot créé le 05/12 ;
  reste l'invitation, la discussion et l'essai d'annulation.

**07/12 : mirador derrière Pangolin** (`docs/pangolin.md`, valeurs fictives) :
réseau dédié, `MIRADOR_PROXY` = Newt, Olvid isolé sur un réseau privé
(vérifié par nom et par adresse), canal Olvid revenu. En cours : les agents
n'envoient plus depuis le passage à Pangolin (diagnostic demandé).

Historique : mode **actif** (Telegram) depuis le 13/11 ; ancienne stack
supprimée le 24/11 ; archives effacées le 26/11. L'ancien texte de cette
section est dans l'historique Git.
