# Administration de mirador-server en ligne de commande

Toutes les commandes se lancent dans le conteneur (rien à installer) :

```bash
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf aide
```

Dans la suite, `MS` remplace `docker exec mirador-server /mirador-server -config /etc/mirador/server.conf`.
Les options se placent **avant** le nom de la machine. Chaque action est notée
dans le journal d'audit (jamais les tokens ni les jetons).

## Taille du parc (SPEC.md § 141)

Rien à régler : mirador compte les machines approuvées, prend 20 % de marge
et ajuste seul ses plafonds, sans redémarrage (toutes les 5 minutes). Pour
une trentaine de machines, ce sont les plafonds de toujours.

- **Réglages › Conservation des données › Taille du parc** : nombre de
  machines vues, taille retenue, plafonds, mémoire du conteneur et disque
  conseillés (avertissement si la limite mémoire du conteneur est trop
  juste). Champ facultatif « Prévoir plus de machines » avant une grosse
  arrivée (vide = automatique).
- Ce qui en découle :

| Machines | Séries au plus | Mémoire visée (GOMEMLIMIT) | Requêtes décodées / petites / binaires | Tampons de logs |
|---|---|---|---|---|
| jusqu'à 33 | 40 000 | 230 Mio | 4 / 16 / 2 | 1 |
| 50 | 60 000 | 255 Mio | 4 / 16 / 2 | 1 |
| 200 | 240 000 | 780 Mio | 4 / 20 / 2 | 5 |
| 500 | 600 000 | 1,8 Gio | 10 / 50 / 2 | 11 |
| 1 500 | 1 800 000 | 5,2 Gio | 30 / 150 / 5 | 32 |

- Mémoire du conteneur : **1,5 fois** la mémoire visée (limite dure de
  Docker, `mem_limit` du compose), soit ~345 Mio conseillés pour un petit parc (300 Mio suffisent : alerte
  seulement sous 1,25 fois la mémoire visée), ~380 Mio
  pour 50 machines, ~8 Go
  pour 1 500. Si `GOMEMLIMIT` est donné au conteneur, mirador le garde.
- **Garder au moins 64 Mio entre `mem_limit` et `GOMEMLIMIT`** : Go ne
  compte pas les fichiers de la base de mesures chargés en mémoire (~50 Mio
  vus), Docker si. Sans cette place, le noyau tue le serveur (vu avec
  260 Mio sous 300m). Avec 300m : `GOMEMLIMIT` à 230 Mio au plus. La page
  Santé avertit sinon (ligne « Ramasse-miettes »), et mirador ne règle
  jamais lui-même son plafond plus haut.
- Disque (estimation, à vérifier par la mesure) : ~73 Mo par machine avec
  les durées par défaut. 50 machines ≈ 4 Go ; 500 ≈ 37 Go ; 1 500 ≈ 110 Go.
  Relever les plafonds de taille sur la même page.

## Machines

| Besoin | Commande |
|---|---|
| Voir les machines (statut, version, dernière réception, adresses) | `MS machines` |
| Jeton d'enrôlement (usage unique, 24 h par défaut) | `MS jeton` ou `MS jeton -duree 2h` |
| Jetons encore utilisables, révoquer un jeton fuité | `MS jetons` puis `MS revoquer-jeton NUMÉRO` |
| Approuver une machine en attente | `MS approuver NOM` (token limité à l'adresse de la demande) ou `MS approuver -sans-ip NOM` |
| Refuser une machine | `MS refuser NOM` |
| Couper l'accès d'une machine | `MS revoquer NOM` (effet en 60 s au plus) |
| Token sans enrôlement (installation manuelle) | `MS token NOM` (affiché une seule fois ; les anciens sont révoqués) |
| Adresses autorisées pour le token | `MS ips NOM "203.0.113.7, 2001:db8:1:2::/64"` ; `MS ips NOM ""` = toutes |
| Site, environnement, groupe | `MS etiquettes -site bureau -env vm -groupe dns NOM` |

Une machine qui change d'adresse reçoit des 403 : elle garde ses données et
réessaie. `MS machines` montre sa nouvelle adresse (« DERNIÈRE IP ») ; il
suffit de corriger la liste avec `MS ips`.

## Collecteur du LAN (mirador-collector)

Le collecteur relève les équipements sans agent (Synology, UniFi,
imprimante…) depuis le LAN (SPEC.md § 23.13). Partie 3 de l'étape 6 : il
s'installe, s'enrôle, reçoit sa configuration et ses mises à jour ; les
relevés (syslog, SNMP, sondes, UniFi) arrivent avec les parties 4 à 6.

1. Machines › **+ Ajouter une machine** › **Collecteur du LAN**, nom
   (ex. `collecteur-lan`), « Créer la commande d'installation ».
2. Sur une machine Debian/Ubuntu du LAN (un LXC suffit), en root : coller
   la commande affichée (`…/install/collecteur`, puis
   `MIRADOR_JETON=… bash mirador-collector-install.sh --serveur …`).
3. L'approuver dans Machines › À approuver (badge « Collecteur » ensuite).
4. Page du collecteur › **Équipements relevés** : rattacher les
   équipements, ou les créer depuis Machines › + Ajouter une machine ›
   Équipement sans agent › *Relevé par*. Le collecteur n'a le droit d'envoyer que pour eux.

Serveur injoignable (0.6.36) : comme l'agent, le collecteur garde ce qui ne
tient plus en mémoire sur disque (`/var/lib/mirador-collector/tampon`,
20 Mio au plus, `MIRADOR_TAMPON_DISQUE` pour changer), y compris le syslog,
et le renvoie après un redémarrage. Les sondes de certificats passent 8 par
8 (un réseau éteint ne retarde plus les autres).

Syslog TLS (partie 4) :

1. **Réglages › Certificats** › *Compte DNS et Let's Encrypt* (une fois
   pour tous les collecteurs) :
   fournisseur DNS (deSEC, Cloudflare, OVHcloud, Gandi, Infomaniak ou CSC), zone
   (ex. `exemple.org`) et identifiants de l'API, limités au plus juste :
   - deSEC : jeton avec une règle sur `_acme-challenge.<nom du certificat>` ;
   - Cloudflare : jeton « Zone › DNS › Modifier » sur cette zone seulement ;
   - OVHcloud : clés créées sur la page `createToken` de l'API, droits
     GET/POST/DELETE sur `/domain/zone/<zone>/*` ;
   - Gandi : jeton d'accès personnel limité au domaine ;
   - Infomaniak : jeton `domain:read` et `dns:write` ;
   - CSC (Domain Manager) : clé d'API et jeton Bearer, droits GET `/zones`
     et POST `/zones/edits` sur la zone ; sans approbation manuelle des
     modifications. Publication lente : compter jusqu'à 20 min.
   Premier essai conseillé avec l'annuaire *staging* de Let's Encrypt.
   *Attente maximale de la publication DNS* : le serveur vérifie lui-même
   que l'enregistrement est publié (serveurs DNS de la zone, port 53
   sortant) et n'attend que le temps nécessaire ; ce réglage n'est qu'un
   maximum.
2. Page du collecteur › *Syslog TLS* : adresse privée d'écoute du collecteur (ex.
   `192.168.1.10:6514`), nom du certificat (ex. `syslog.lan.exemple.org`,
   qui doit pointer vers cette adresse : DNS du LAN ou enregistrement A),
   émetteurs « adresse équipement ».
3. Le collecteur envoie sa demande, le serveur obtient le certificat (1 à
   5 min), le collecteur ouvre l'écoute. L'**avancement pas à pas** (compte
   DNS, demande reçue, étape Let's Encrypt en cours, certificat obtenu,
   écoute ouverte) s'affiche sur la page du collecteur et dans Réglages ›
   Certificats ; la page se recharge seule tant qu'une étape avance. Sur chaque équipement : syslog en
   TCP + TLS vers le nom du certificat et le port choisi.

SNMP v3 et sondes (partie 5), sur la page du collecteur : choisir
l'équipement (rattaché), son adresse, le préréglage (*synology* ou
*standard*), l'utilisateur SNMP v3 et ses deux mots de passe (DSM :
Panneau de configuration › Terminal et SNMP › SNMP v3, authentification
SHA et chiffrement AES). Sondes : une ligne « adresse:port équipement »
par service HTTPS du LAN.

Suivi sur le collecteur : `journalctl -u mirador-collector -f`.
Désinstallation : `bash mirador-collector-install.sh --desinstaller`.

Signature vérifiée à la réinstallation (revue du 28/11) : si une clé
publique est déjà connue (`--cle-publique`, ou
`/etc/mirador-collector/cles-publiques.txt` d'une installation précédente),
le script vérifie avec `openssl` 3, **avant de lancer le binaire**, le
manifeste signé envoyé avec lui (signature, produit, architecture,
empreinte, taille), puis lance `-version` sous le compte
`mirador-collector` (jamais en root). Refus si : signature fausse, binaire
« embarqué » non signé (publier la version signée du collecteur d'abord),
openssl absent ou < 3.0, version plus ancienne que celle en place (sauf
`--accepter-version-ancienne`). `--sans-verification-signature` passe
outre (déconseillé).

Écoute réseau limitée par systemd (revue du 28/11) : le collecteur ne peut
écouter qu'en TCP sur un port de 1024 à 65535 (le port syslog choisi dans
l'interface) ; toute écoute UDP ou sur un port < 1024 est refusée par le
noyau (`SocketBindDeny`, systemd 249 ou plus ; ignoré sinon). Vérifier :
`systemctl show mirador-collector -p SocketBindDeny`.

Compagnon des processus (0.6.13 et suivantes) : le service
`mirador-collector-processus` relève les processus de la machine du
collecteur (nom, CPU, mémoire, compte ; jamais les lignes de commande) pour
la page « Machine » et la « cause probable » des alertes. Il n'a aucun
réseau, tourne sous le compte `mirador-processus` et s'exécute depuis
`/usr/local/libexec/mirador-collector-processus`, posé par root : le
collecteur, qui écoute sur le LAN, ne peut ni le remplacer ni le piloter.
Il est installé (et remis à jour) par le script d'installation : le
relancer une fois après la mise à jour du collecteur en 0.6.13.
Vérifier : `systemctl status mirador-collector-processus`.

Recherche de serveurs DHCP (facultative) : relancer le script d'installation du
collecteur avec `--dhcp`. Un service à part, `mirador-collector-dhcp`, tourne
quelques secondes toutes les 15 min sous le compte `mirador-dhcp`, avec le seul
droit d'écouter sur le port UDP 68. Le collecteur lui-même n'y gagne aucun
droit. Le pare-feu de la machine doit laisser entrer ce port. Pour l'arrêter :
relancer avec `--sans-dhcp`. Il est mis à jour par le script d'installation.
Vérifier : `systemctl list-timers mirador-collector-dhcp.timer`.

## OPNsense (Telegraf) vers mirador

OPNsense n'a pas d'agent : il envoie ses métriques avec Telegraf (plugin
`os-telegraf`), au format InfluxDB v2. mirador les reçoit directement
(SPEC.md § 23.9), sous les mêmes noms qu'aujourd'hui (`cpu_usage_idle`,
`pf_entries`…, étiquette `host`) : le tableau « OPNsense » et les règles
importées marchent tels quels.

1. Une machine et son token (affiché une seule fois). Dans l'interface :
   Machines › + Ajouter une machine › « Équipement sans agent » (nom, site,
   type, groupe, adresse autorisée, code 2FA) ; la page affiche ensuite le
   token et les réglages de Telegraf. Ou en ligne de commande :

   ```bash
   MS token opnsense
   MS ips opnsense "ADRESSE-PUBLIQUE-DU-PARE-FEU"
   MS etiquettes -site bureau -env firewall opnsense
   ```

   Équipement déjà créé (par exemple rattaché à un collecteur pour son
   syslog et son certificat) : page de la machine › Réglages › *Modifier la
   machine* › *Token* › **Nouveau token** (affiché une seule fois). Les deux
   marchent ensemble : Telegraf envoie avec ce token, le collecteur garde le
   syslog et la sonde de certificat.

2. Dans OPNsense, Services › Telegraf › Output, sortie **InfluxDB v2** :
   - URL : `https://ADRESSE-INGESTION/api/agent/v1/influx` (Telegraf ajoute
     lui-même `/api/v2/write`) ;
   - Token : celui de l'étape 1 ;
   - Organisation et Bucket : au choix (ignorés par mirador).

3. Vérifier : `MS machines` (dernière réception de `opnsense`), puis le
   tableau « OPNsense ». La page de la machine montre aussi ce tableau,
   filtré sur l'étiquette `host` envoyée par Telegraf (0.6.11 et suivantes).

Le nom de la machine (`instance`) est imposé par le token ; l'étiquette `host`
envoyée par Telegraf est gardée. Lignes invalides ignorées et comptées ;
corps compressé (gzip) accepté ; 4 Mio au plus après décompression.
Pendant la période en parallèle, une seule sortie InfluxDB v2 est possible
dans l'interface d'OPNsense : basculer vers mirador coupe l'envoi vers
VictoriaMetrics (règle `OpnsenseMuet` de l'ancienne pile).

## Flux bloqués : carte en direct (SPEC.md § 135)

Menu Réseau › *Flux bloqués* : flux entrants venus d'Internet et bloqués
par les pare-feu, en direct, sur une carte du monde et sur « Mon réseau »
(pays → pare-feu → ports), sur 1 h à 30 jours.

Deux sources, rien à installer de plus :

- **iptables des machines** : lignes du noyau (`IN=… OUT= SRC=… DPT=…`)
  déjà lues par l'agent dans le journal. Il suffit que la règle de blocage
  journalise (cible `LOG` avec un préfixe, ex. `DROP_IN: `). Gardées aussi
  dans les logs.
- **OPNsense** : le collecteur lit les lignes `filterlog` reçues en syslog,
  garde seulement les blocages entrants venus d'une adresse publique et
  envoie des comptages toutes les 10 s. Les lignes elles-mêmes ne sont pas
  gardées (sauf « Garder filterlog » coché dans le réglage syslog).

À vérifier dans OPNsense (une fois) :

1. Système › Paramètres › Journalisation › **Distant**, destination syslog
   vers le collecteur :
   - **Applications** : l'entrée de `filterlog` (« filter ») ; « firewall »
     seul n'envoie que le journal du service (alias, rechargements) ;
   - **Levels** : avec **info** (les blocages sont au niveau info ; à partir
     de « notice », rien n'arrive) ;
   - Save, puis **Apply**.
   Relevé du 27/11 : sans ces deux réglages, aucune ligne `filterlog`
   n'arrivait (compteur `refus` « filterlog » à 0).
2. Pare-feu › Règles › WAN : la règle de blocage (ou le blocage par défaut :
   Pare-feu › Paramètres › Journalisation, « Journaliser les paquets bloqués
   par la règle par défaut ») a la **journalisation cochée**.
3. Après 1 minute : page Flux bloqués, « Bloqué par » doit montrer
   l'équipement du pare-feu. Sur la page du collecteur, la série
   `mirador_collecteur_flux_bloques_total` augmente.

Réglage de chaque machine (SPEC.md § 136) : page de la machine › Réglages ›
**Pare-feu** : lecture automatique ou seulement certains préfixes (ou pas de
lecture), entrants et sortants, lignes gardées ou non dans Logs (non par
défaut). Le bloc montre ce que l'assistant root a trouvé (iptables, nftables,
ufw, firewalld ; règles de journalisation et leur limite de débit) et, s'il
manque une règle, la commande à copier. mirador ne modifie jamais le
pare-feu. Vue d'ensemble : tableau « Sources » en bas de la page Flux bloqués.

Pays : base GéoIP (Réglages › Fonctions). « Pays de vos pare-feu » (même
endroit, FR par défaut) place le point d'arrivée des traits sur la carte.
Conservation : 30 jours (adresses : 7 jours), dans `flux.db` à côté de la
base principale (pas dans les sauvegardes : ce ne sont que des compteurs).

## Modèles de surveillance

Un modèle (Linux, Machine physique, Docker, Proxmox VE, Certificats, ZFS,
RAID logiciel, Serveur web, Sauvegarde, Ports TCP, Processus, Joignabilité) applique d'un coup ce qu'il faut surveiller, avec ses alertes
et ses seuils (SPEC.md § 24).

- Page d'une machine, bloc « Modèles de surveillance » : une case par
  modèle (« ★ détecté » = trouvé par l'agent), un seul « Enregistrer » ;
  « Réglages… » règle les seuils de cette machine (champ vide = valeur du
  groupe ou du modèle) et ses listes.
- Listes (Serveur web, Sauvegarde, Ports TCP, Processus, Joignabilité) :
  une valeur par ligne (adresse, hôte:port, fichier, nom…), chacune testée
  par l'agent de la machine chaque minute. Par groupe dans Machines ›
  Modèles, par machine dans « Réglages… » (la liste de la machine remplace
  celle du groupe). Pastille « à remplir » si rien n'est à tester. Pour une
  adresse : `non-verifie` (certificat maison) et `contient=texte` après
  l'adresse. Pas de secret dans les listes : elles apparaissent dans les
  mesures. Refus sur une machine : `MIRADOR_CHECKS=non` dans
  `/etc/mirador-agent/agent.conf`. Refus des seuls `contient=` :
  `MIRADOR_CHECKS_CONTIENT=non`. Un `contient=` nouveau ou changé n'est pris
  qu'une fois par heure au plus (l'ancien reste en service en attendant).
  Les adresses de lien local (169.254.x.x, fe80::, métadonnées d'hébergeur)
  sont toujours refusées.
- Masquage des secrets dans les logs : « mots de passe », « tokens »,
  « clés d'API » et « Authorization / Cookie » restent toujours actifs, même
  si le serveur envoie une liste vide. Seul `MIRADOR_MASQUAGE_PLANCHER=non`
  dans `agent.conf` les rend facultatifs.
- Collecteur : `MIRADOR_SONDES=non` dans `/etc/mirador-collector/collector.conf`
  refuse toutes les sondes demandées par le serveur (découverte des services
  du LAN comprise). La boucle locale
  (127.0.0.1, ::1) et le lien local sont refusés aux sondes du collecteur ;
  SNMP, UniFi et certificats ne joignent que des adresses privées (vérifié
  à la connexion, même pour un nom DNS).
- Machines › Modèles : tableau modèles × groupes (toutes les machines d'un
  groupe reçoivent ses modèles), application automatique des modèles
  détectés (désactivée par défaut), services attendus et seuils par groupe.
- Mode administration : après un code 2FA juste, plus de code pendant
  10 min (bandeau en haut, « Quitter » pour le fermer), sauf pour la
  sécurité des comptes.
- Quand un modèle a une règle équivalente à une règle importée (ex.
  `LinuxDisqueFaible` et `DisqueFaible`), la règle importée se tait pour les
  machines qui portent le modèle et continue pour les autres.
- Un réglage fait à la main (Configuration des agents, ou « À surveiller »
  sur la machine) l'emporte toujours sur un modèle.
- Modèles personnels (Machines › Modèles, « Modèles personnels ») :
  « Nouveau modèle », « Dupliquer » un modèle livré (règles renommées
  « …Perso »), « Exporter en JSON » / « Importer » pour passer un modèle
  d'un serveur à l'autre. Un modèle livré ne se modifie pas : le dupliquer.
  Ne pas porter un modèle et sa copie sur les mêmes machines (alertes en
  double). Suppression possible une fois retiré de toutes les machines et
  de tous les groupes.

## Configuration des agents

Document JSON avec seulement les réglages à changer (mêmes noms que la
configuration distante de l'agent, SPEC § 6.7). Portées : `defaut`,
`groupe:NOM`, `machine:NOM` ; la plus précise l'emporte, réglage par réglage.

```bash
echo '{"intervalle":"60s","logs_debit":100}' | docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf config defaut -
MS voir-config srv-test-mirador
echo '{}' | docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf config defaut -
```

Un réglage inconnu ou hors bornes est refusé tout de suite. L'agent récupère
sa configuration toutes les 5 min et redémarre proprement pour l'appliquer.

## Mises à jour signées de l'agent

Les versions sont **signées par la CI de GitHub** à chaque tag `vX.Y.Z`
(SPEC § 18.26) et importées depuis l'interface. Le serveur n'a jamais la
clé privée : il vérifie seulement la signature.

### Une seule fois : la clé

1. Sur le PC Windows (ou tout poste de confiance) :
   `mirador-release-windows-amd64.exe cle` → crée `cle-mirador.json`
   (chiffré par une phrase de passe) et affiche la clé **publique** et son
   empreinte. Garder une copie de `cle-mirador.json` et de la phrase hors du
   PC : une clé perdue ne se retrouve pas.
2. GitHub, dépôt › **Settings › Environments › New environment** :
   `signature`.
   - **Deployment branches and tags** → *Selected branches and tags* →
     **Add deployment branch or tag rule** → *Tag* → `v*`.
   - **Environment secrets** :
     - `MIRADOR_CLE_SIGNATURE` = tout le contenu de `cle-mirador.json` ;
     - `MIRADOR_PHRASE` = la phrase de passe.
3. Interface : **Mises à jour des agents › Clé publique de signature** :
   coller la clé publique (code 2FA) ; vérifier l'empreinte.

Les machines installées ensuite reçoivent la clé (fichier root
`/etc/mirador-agent/cles-publiques.txt`). Celles installées **avant** :
relancer le script une fois (il reprend tout le reste) :

```bash
sudo bash mirador-agent-install.sh --serveur https://VOTRE-VHOST-INGESTION --mirador \
  --cle-publique CLE_PUBLIQUE --auto-update
```

### À chaque version

1. Publier la version, au choix :
   - **bouton** : GitHub › *Actions* › *Release* › *Run workflow* (branche
     `main`), saisir la version (ex. `0.6.0`) ; le workflow vérifie qu'elle
     est plus récente que la dernière et pose le tag `v0.6.0` ;
   - **tag** : poser le tag `vX.Y.Z` sur `main` (GitHub › Releases › Draft a
     new release).

   Le workflow *Release* vérifie que la CI a réussi sur ce commit (sans la
   relancer ; commit de documentation seule : lancer d'abord *Actions* ›
   *CI* › *Run workflow* sur `main`), puis publie l'image
   du serveur (`:X.Y.Z` et `:latest`) **et** la Release GitHub : agent et
   collecteur signés (`.manifeste.json`), serveur sans Docker, outil de
   signature, `SHA256SUMS`, et des notes rédigées depuis les pull requests.

   Une fois, pour le bouton : *Settings* › *Environments* › *signature* ›
   *Deployment branches and tags* : ajouter la branche `main` (en plus des
   tags `v*`), sinon la signature est refusée quand la release part du bouton.
2. Interface : **Mises à jour des agents › Importer une version signée
   depuis GitHub** : saisir `vX.Y.Z`, code 2FA, **Importer**. Le serveur
   télécharge, vérifie la signature et l'empreinte, puis publie.
3. Assigner la version, d'abord à une machine pour essayer, puis à toutes
   (voir ci-dessous).

Fork : régler son propre dépôt (« Changer de dépôt ») et sa propre clé ;
sans les secrets, sa CI publie l'agent sans signature.

### Sans GitHub (à la main)

1. Signer sur le PC :

   ```bash
   mirador-release-windows-amd64.exe signer -cle cle-mirador.json -version 1.2.0 -arch amd64 mirador-agent-linux-amd64
   ```

2. Publier le binaire et son manifeste dans l'interface (Publier une version
   à la main), ou sur le VPS :

   ```bash
   docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf \
     publier "$(cat mirador-agent-linux-amd64.manifeste.json)" - < mirador-agent-linux-amd64
   ```

### Assistant root

L'assistant root (certificats, SMART, pare-feu) se met à jour **tout seul**
depuis la version signée et confirmée de l'agent, quand les mises à jour
automatiques sont activées : il revérifie lui-même la signature avec la clé
de `/etc/mirador-agent/cles-publiques.txt` (SPEC § 22.5). Pour l'interdire
sur une machine : `MIRADOR_MAJ_RACINE=non` dans `/etc/mirador-agent/agent.conf`
(ou `--sans-maj-racine` à l'installation) ; il ne change alors qu'en
relançant le script d'installation.

### Changer de clé

Régler les **deux** clés dans l'interface (l'actuelle et la nouvelle),
relancer le script avec `--cle-publique ANCIENNE,NOUVELLE` sur chaque
machine, remplacer les secrets GitHub par la nouvelle clé, puis retirer
l'ancienne. Une clé posée sur une machine ne change jamais sans cette
option : même un serveur piraté ne peut pas y mettre la sienne.

### Assigner une version

D'abord à une machine pour essayer (fiche de la machine › Version de
l'agent), puis à toutes (Mises à jour des agents › Version de toutes les
machines). En ligne de commande :

```bash
MS cible -machine srv-test-mirador 1.2.0
MS cible 1.2.0
```

Seuls les agents installés avec `--auto-update` se mettent à jour. Chacun
vérifie la signature, l'empreinte, et refuse une version plus ancienne (sauf
manifeste signé avec `-retour-autorise`, valable 7 jours après la signature :
passé ce délai, le signer de nouveau). Il teste la nouvelle version
(`-self-test`) avant de basculer. S'il ne joint pas le serveur dans les
10 minutes, il revient à l'ancienne version et ne retente pas celle-ci ;
`MS machines` affiche l'échec.

Fiche de la machine › bloc « Mise à jour » (SPEC § 44) :
- **Réessayer la mise à jour** (après un échec) ou **Mettre à jour
  maintenant** (version assignée pas encore installée) : l'agent vérifie
  tout de suite, sans attendre la fenêtre horaire (ignorée 24 h pour cette
  machine), avec les mêmes contrôles (signature, self-test, retour
  automatique). Code 2FA ou mode administration ; noté dans l'audit.
- Un agent plus ancien que cette fonction ne retente pas seul une version en
  échec : une fois, sur la machine, `sudo rm /var/lib/mirador-agent/bin/echec.json`
  (collecteur : `/var/lib/mirador-collector/bin/echec.json`), puis le bouton.

Versions gardées sur le serveur (chaque version pèse ~10 Mo par
architecture ; celles de GitHub ne sont pas dans les sauvegardes) : la cible, les versions
installées ou à l'essai sur une machine, les 2 plus récentes (réglage
« Versions récentes gardées », 1 à 10) et celles
importées depuis moins de 24 h, pour les architectures du parc seulement.
Les autres sont supprimées au démarrage puis chaque jour (journal :
« versions de l'agent supprimées ») ; elles se réimportent depuis GitHub.
L'import ne prend que les architectures du parc (case « toutes les
architectures » pour le reste). Bouton « Supprimer » : refusé pour une
version en service.

## Mise à jour du serveur depuis l'interface

*Réglages › Mise à jour du serveur* (SPEC § 102). Le serveur ne change pas
sa propre image : il dépose une demande que traite `mirador-maj-serveur`, un
petit service du VPS (root, hors Docker, sans port ouvert). Celui-ci :

- refuse une version mal formée ou pas plus récente que celle installée ;
- vérifie la signature de l'image (même clé que les agents) et la
  télécharge par son empreinte signée ;
- arrête le serveur, copie sa base dans `/var/lib/mirador-maj-serveur/`
  (3 copies gardées), change l'image dans le `.env` du compose, relance ;
- revient tout seul à l'ancienne image et à la copie de la base si la
  nouvelle version n'a pas démarré en 3 minutes ;
- après un succès, range les images : étiquette `:X.Y.Z` sur la nouvelle
  image et sur la précédente (gardée pour un retour à la main), retrait de
  l'étiquette `:latest` et des images plus anciennes (jamais une image
  utilisée par un conteneur). Un outil qui surveille les images (Arcane,
  Watchtower…) voit alors la vraie version au lieu d'annoncer une mise à
  jour déjà faite.

Ce que la mise à jour ne change **jamais** : le `docker-compose.yml`.
Un service ajouté plus tard au compose de référence
(`deploy/serveur/docker-compose.yml`, par exemple `mirador-olvid`) est à
recopier à la main dans celui du VPS ; le contrôle :
`docker compose --profile olvid config --services`.

L'interface est coupée une à deux minutes. Le déroulé s'affiche sur la page
(et la demande est notée dans l'audit). Code 2FA demandé, même en mode
administration.

Par défaut, au bouton seulement. Bloc « Mise à jour la nuit » : à activer
si on veut, avec l'heure (fuseau de l'interface). Le serveur demande alors
lui-même la dernière version pendant cette heure ; une version déjà essayée
la nuit n'est pas redemandée (en cas d'échec, elle attend le bouton).

### Installation (une fois)

La toute première version qui contient ce service (0.6.0) s'installe encore
à la main (`docker pull` puis redémarrage). Ensuite, sur le VPS, dans le
dossier du `docker-compose.yml` (pas dans `/home`, `/root` ni `/tmp`, cachés
au service : le script le refuse ; `/opt/mirador` par exemple) :

1. Dans `docker-compose.yml`, service `mirador-server` : la ligne
   `image: ${MIRADOR_IMAGE}` et les deux volumes
   `./maj:/var/lib/mirador-maj` et `./maj-etat:/var/lib/mirador-maj-etat:ro`
   (voir `deploy/serveur/docker-compose.yml`).
2. Le script, avec la version en service et la clé publique (*Mises à jour
   des agents › Clé publique*). L'adresse exacte du script, épinglée sur le
   commit de la version (`…/mirador-stack/<commit>/deploy/…`), est dans les
   notes de la Release ; l'adresse par tag ci-dessous marche aussi, mais un
   tag peut être déplacé. Le script est court : le lire avant de le lancer.

   ```bash
   curl -fsSLO https://raw.githubusercontent.com/prohand/mirador-stack/v0.6.0/deploy/serveur/installer-maj-serveur.sh
   ```

   ```bash
   sudo sh installer-maj-serveur.sh --version 0.6.0 --cle-publique 'CLE_PUBLIQUE'
   ```

   Il installe le binaire après avoir vérifié son empreinte **et sa
   signature** (manifeste `mirador-maj-serveur-X.Y.Z-linux-ARCH.manifeste.json` de la
   Release, clé `--cle-publique`, OpenSSL 3 requis : Debian 12, Ubuntu
   22.04 ou plus récents), crée `maj/` (pour le serveur, propriétaire
   65532) et `maj-etat/` (root), écrit `/etc/mirador-maj-serveur.conf`,
   ajoute `MIRADOR_VERSION` et `MIRADOR_IMAGE` au `.env`, écrit lui-même
   les unités systemd (rien n'est téléchargé pour elles), active
   `mirador-maj-serveur.path`, puis contrôle tout.

   Signature absente ou fausse : rien n'est installé. Les versions publiées
   avant la signature de mirador-maj-serveur n'ont pas de manifeste : mettre
   d'abord le serveur à jour à la main (`docker pull`), ou ajouter
   `--sans-signature` (déconseillé : seule l'empreinte, prise dans la même
   Release, est alors vérifiée).
3. Relancer le serveur pour qu'il voie les dossiers :

   ```bash
   docker compose up -d
   ```

4. Contrôle (à refaire après un changement) :

   ```bash
   sudo mirador-maj-serveur verifier -config /etc/mirador-maj-serveur.conf
   ```

Les réglages du service (dossier, image, dépôt, empreinte de la clé) et les
points à corriger s'affichent dans *Réglages › Mise à jour du serveur*. Ils
ne se changent que sur le VPS (`/etc/mirador-maj-serveur.conf`, écrit par
le script), volontairement : ils pilotent un service root.

En cas de souci : `journalctl -u mirador-maj-serveur` (déroulé complet) ;
la base d'avant chaque mise à jour reste dans
`/var/lib/mirador-maj-serveur/avant-VERSION-DATE/`.

VPS redémarré pendant une mise à jour : elle est reprise au démarrage (la
nouvelle version est gardée si elle démarre, sinon retour à l'ancienne).
Service installé avant cette fonction : relancer `installer-maj-serveur.sh`
une fois.

Désactiver : `MIRADOR_MAJ_DEMANDE=non` dans `server.conf`, ou
`systemctl disable --now mirador-maj-serveur.path`.

## Sauvegardes

Voir `docs/sauvegarde-restauration.md` (réglages, SFTP, S3, restauration).

## Alertes

Les règles sont en base et relues par le serveur en 10 s au plus après une
modification. Les règles mirador (OOM, sauvegardes, horloge, disque du
serveur…) sont posées au premier démarrage.

1. Importer les règles actuelles de vmalert, par l'entrée standard
   (`MSI` = `docker exec -i mirador-server /mirador-server -config
   /etc/mirador/server.conf`, avec `-i`) — essai d'abord :

   ```bash
   MSI regles-importer -essai - < /opt/obs/rules/system.yml
   MSI regles-importer - < /opt/obs/rules/system.yml
   MSI regles-importer - < /opt/obs/rules/equipements.yml
   ```

   Le rapport classe chaque règle : `exact` (même expression), `approché`
   (adaptée, voir la note), `impossible` (non importée, ou importée
   désactivée). `-desactivees` importe tout en désactivé.

2. Consulter :

   ```bash
   MS regles                  # liste, gravité, active ou non
   MS etat-regles             # durée, résultats et erreurs de chaque règle
   MS alertes-en-cours        # actives et en attente
   MS alertes -limite 100     # historique
   ```

3. Modifier : exporter, éditer le YAML, réimporter (seules les règles
   changées sont enregistrées, avec une ligne d'audit) :

   ```bash
   MS regles-exporter > regles.yml
   MSI regles-importer - < regles.yml
   MS regle-desactiver TemperatureElevee
   MS regle-activer TemperatureElevee
   MS regle-supprimer TemperatureElevee
   ```

Une règle supprimée qui était une règle mirador ne revient pas au
redémarrage. Le langage est PromQL (celui de vmalert), avec `lag()` en plus ;
détails et limites : SPEC.md § 17.1.

## Sourdine et notifications

Par défaut, mirador est en **mode ombre** : il calcule tout et note dans
l'historique ce qu'il aurait envoyé, sans rien envoyer.

```bash
MS envois                       # ce qui est parti (ou serait parti en mode ombre)
MS mode actif                   # envoyer pour de bon (canaux : partie 3)
MS mode ombre
```

Silences (sélecteur d'étiquettes, comme dans les règles) :

```bash
MS silence -pendant 3h -commentaire "migration" '{instance="pve1"}'
MS silence -debut "2026-11-12 22:00" -pendant 1h '{alertname="CpuEleve"}'
MS silences
MS silence-annuler 4
```

Maintenances (machine, groupe ou sélecteur ; ponctuelles ou récurrentes) :

```bash
MS maintenance -debut "2026-11-12 22:00" -pendant 2h machine:pve1
MS maintenance -jours dim -heure 03:00 -pendant 2h groupe:proxmox
MS maintenances
MS maintenance-supprimer 2
```

Inhibitions et dépendances (déjà posées : celles d'alertmanager.yml, et
« équipements via=collecteur → miradorcollector ») :

```bash
MS inhibitions
MS dependances
MS dependance groupe:vms pve1                 # les VM dépendent de Proxmox
MS dependance-supprimer 1
```

Conteneurs en boucle d'une même panne (SPEC § 220) : une seule alerte, sur
la cause. Les dépendances Compose (`depends_on`) sont lues toutes seules ;
les autres s'écrivent dans *Alertes › Silences et dépendances ›
Dépendances des conteneurs*, une par ligne :

```text
regroupement: oui
mail/cs-firewall-bouncer -> mail/crowdsec
mail/crowdsec -> sonde:LAPI CrowdSec
```

- Conteneur : nom complet ou service Compose ; sonde : nom de la page
  Sondes (pour une API qui répond 401 quand tout va bien, régler son code
  attendu à 401).
- Les conteneurs impactés restent dans la liste des alertes, marqués
  « impactée par … », sans notification. Le message de la cause dit par
  exemple « LAPI CrowdSec injoignable → crowdsec et cs-firewall-bouncer en
  boucle », avec la dernière ligne « fatal » ou « error » du conteneur.
- Une dépendance inconnue ou illisible : une alerte par conteneur, comme
  avant. `regroupement: non` coupe tout.

Accusé de réception (arrête les rappels ; le numéro est dans `MS alertes`) :

```bash
MS acquitter -commentaire "je regarde" 12
```

Réglages (regroupement, attentes, rappels, lien vers l'interface, fuseau) :

```bash
MS notif > notif.json                         # modifier puis :
MSI notif-reglages - < notif.json
```

**Heures calmes** (0.6.36) : de 22 h à 7 h par défaut, les avertissements
et les infos partent **sans son** ; les critiques sonnent toujours. Rien
n'est retardé. Sur ntfy, Gotify et Pushover, où la priorité décide du son,
elle est baissée pendant ces heures (la fin d'une alerte critique aussi).
Réglages › Notifications › « Quand prévenir », ou dans le JSON : `"heures_calmes": {"actif": true, "debut": "22:00", "fin": "07:00"}`
(heure du fuseau des messages). Revenir à une version plus ancienne du
serveur : retirer d'abord cette clé (l'ancien serveur refuse un champ
qu'il ne connaît pas).

**Disque du serveur en panne** (0.6.36) : si les écritures des métriques ou
des logs échouent sans interruption depuis 3 min (disque plein, système de
fichiers en lecture seule…), `/sante` répond 503 avec la raison et le
**heartbeat s'arrête** : le service externe (HetrixTools…) prévient alors.
Les agents gardent leurs données (réponse 503) et les renvoient après la
réparation. Séries : `mirador_ecritures_echec_total{base}`,
`mirador_logs_lignes_perdues_total`, `mirador_logs_blocs_abimes_total`.

## Canaux de notification

1. Afficher les réglages, les enregistrer dans un fichier, ajouter le canal :

   ```bash
   MS notif > notif.json
   ```

   Dans `"canaux"`, ajouter par exemple (le jeton est celui du bot actuel,
   le `chat` celui du groupe Telegram) :

   ```json
   "telegram": {"actif": true, "jeton": "123456789:ABC…", "chat": "-100…",
                "acquitter": true, "acquitteurs": []},
   "heartbeat": {"actif": true, "url": "https://…hetrixtools…", "intervalle": "1m"}
   ```

   Pour le heartbeat, créer un **nouveau** moniteur HetrixTools pour mirador
   (celui d'Alertmanager reste pour l'ancienne stack).

2. Enregistrer (les secrets sont chiffrés ; ensuite `notif` affiche `***`,
   et on peut renvoyer le fichier avec `***` pour garder un secret) :

   ```bash
   MSI notif-reglages - < notif.json
   rm notif.json        # il contenait les secrets en clair
   ```

3. Tester, puis consulter l'état :

   ```bash
   MS notif-tester telegram
   MS notif-etat           # canaux, panne ou non, file d'attente, heartbeat
   MS envois               # historique
   ```

Bouton « Acquitter » : avec `"acquitter": true`, chaque alerte Telegram
porte un bouton ; un appui arrête les rappels (noté « telegram:ID » dans
l'historique). `"acquitteurs": [123456789]` limite le bouton à ces comptes
Telegram (vide = tout membre du groupe). Le bot ne lit que les appuis sur
ses boutons, jamais les messages du groupe. Le chat doit être l'identifiant
numérique du groupe (`-100…`).

Secours et inversion : `"principal": "telegram", "secours": "ntfy"` ;
pour inverser, échanger les deux valeurs et renvoyer le fichier.
`"tous": ["critical"]` envoie les critiques sur tous les canaux actifs.
Un ntfy ou un serveur SMTP du réseau local demande `"reseau_prive": true`.
Même ainsi, la machine du serveur (127.0.0.1, ::1) et le lien local
(169.254.x, dont les métadonnées du cloud) restent refusés (SPEC § 181).

Le mode reste **ombre** tant que `MS mode actif` n'a pas été lancé (refusé
si le canal principal n'est pas configuré).

## Comparaison avec vmalert

Supprimée le 08/12 (SPEC § 161) : l'ancienne supervision est arrêtée depuis
le 24/11. Les commandes `vmalert-reglages` et `comparer-vmalert` n'existent
plus ; la table des écarts et le réglage sont effacés à la mise à jour.

## Interface web (secours)

L'interface remplace la plupart de ces commandes (`docs/interface-web.md`).
Si on ne peut plus y entrer :

- `utilisateurs` : liste des comptes ;
- `utilisateur-secours NOM` : mot de passe provisoire (affiché une fois), 2FA
  et lien de connexion unique effacés, compte réactivé ;
- `console-ips-vider` : vide la liste d'adresses autorisées de l'interface.
