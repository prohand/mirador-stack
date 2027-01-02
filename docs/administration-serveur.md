# Administration de mirador-server en ligne de commande

Cette page sert de référence pour les commandes du serveur, et pour les réglages qui demandent un passage par le
terminal : collecteur, OPNsense, clé de signature, mises à jour. L'interface web fait presque tout le reste.

Il n'y a rien à installer. Les commandes se lancent dans le conteneur, et `aide` en donne la liste complète :

```bash
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf aide
```

Dans la suite, `MS` remplace `docker exec mirador-server /mirador-server -config /etc/mirador/server.conf`.
Placez toujours les options **avant** le nom de la machine. Chaque action est notée dans le journal d'audit, sans jamais
y écrire un jeton.

<a id="taille-du-parc-specmd--141"></a>
## Taille du parc

Mirador s'adapte seul au nombre de machines. Il compte les machines approuvées, ajoute 20 % de marge et ajuste ses
plafonds toutes les 5 minutes, sans redémarrage. Pour une trentaine de machines, vous n'avez rien à régler.

La page Réglages › Conservation des données, bloc « Taille du parc », montre le nombre de machines vues, la taille
retenue, les plafonds, ainsi que la mémoire et le disque conseillés. Elle vous avertit si la limite mémoire du conteneur
est trop juste. Avant une grosse arrivée de machines, remplissez « Prévoir plus de machines » ; laissé vide, le calcul
reste automatique.

Voici ce que Mirador retient selon la taille, marge comprise :

| Machines | Séries au plus | Mémoire visée (GOMEMLIMIT) | Requêtes décodées / petites / binaires | Tampons de logs |
|---|---|---|---|---|
| Jusqu'à 33 | 40 000 | 230 Mio | 4 / 16 / 2 | 1 |
| 50 | 60 000 | 255 Mio | 4 / 16 / 2 | 1 |
| 200 | 240 000 | 780 Mio | 4 / 20 / 2 | 5 |
| 500 | 600 000 | 1,8 Gio | 10 / 50 / 2 | 11 |
| 1 500 | 1 800 000 | 5,2 Gio | 30 / 150 / 5 | 32 |

### Mémoire du conteneur

Donnez au conteneur **1,5 fois** la mémoire visée. C'est la limite dure de Docker, `mem_limit` dans le fichier compose.
Cela fait environ 345 Mio pour un petit parc, 380 Mio pour 50 machines et 8 Go pour 1 500. Un petit parc se contente de
300 Mio : l'avertissement n'apparaît que sous 1,25 fois la mémoire visée.

Si `GOMEMLIMIT` est donné au conteneur, Mirador garde votre valeur. C'est le cas du compose fourni (230 Mio, sous une
limite de 300 Mio) : quand le parc grandit, relevez les deux.

**Gardez au moins 64 Mio entre `mem_limit` et `GOMEMLIMIT`.** Docker compte les fichiers de la base de mesures chargés en
mémoire (environ 50 Mio), Go ne les compte pas. Sans cette place, le noyau finit par tuer le serveur. Avec une limite de
`300m`, ne dépassez donc pas 230 Mio pour `GOMEMLIMIT`. Si l'écart est trop faible, la page Santé le signale à la ligne
« Ramasse-miettes ». Quand c'est Mirador qui choisit son plafond, il respecte toujours cet écart.

### Espace disque

Comptez environ 73 Mo par machine avec les durées de conservation par défaut, soit à peu près 4 Go pour 50 machines,
37 Go pour 500 et 110 Go pour 1 500. Ce sont des estimations : vérifiez-les avec l'occupation réelle. Les plafonds de
taille se relèvent sur la même page.

## Machines

Ces commandes couvrent la vie d'une machine, de son enrôlement à la coupure de son accès. Une machine utilise deux sortes
de jetons : le jeton d'enrôlement, qui sert une fois à se présenter, puis son propre jeton, avec lequel elle envoie ses
données.

| Besoin | Commande |
|---|---|
| Voir les machines (statut, version, dernière réception, adresses) | `MS machines` |
| Créer un jeton d'enrôlement (usage unique, valable 24 h par défaut) | `MS jeton` ou `MS jeton -duree 2h` |
| Voir les jetons d'enrôlement encore utilisables, puis révoquer un jeton fuité | `MS jetons` puis `MS revoquer-jeton NUMÉRO` |
| Approuver une machine en attente | `MS approuver NOM` (son jeton ne marche que depuis l'adresse de la demande) ou `MS approuver -sans-ip NOM` |
| Refuser une machine | `MS refuser NOM` |
| Couper l'accès d'une machine | `MS revoquer NOM` (effet en 60 s au plus) |
| Créer le jeton d'une machine sans enrôlement (installation manuelle) | `MS token NOM` (affiché une seule fois ; les anciens sont révoqués) |
| Choisir les adresses autorisées pour ce jeton | `MS ips NOM "203.0.113.7, 2001:db8:1:2::/64"` ; `MS ips NOM ""` les autorise toutes |
| Changer le site, l'environnement ou le groupe | `MS etiquettes -site bureau -env vm -groupe dns NOM` |

Une machine qui change d'adresse reçoit des erreurs 403. Elle ne perd rien : elle garde ses données et réessaie. Lisez sa
nouvelle adresse dans la colonne « DERNIÈRE IP » de `MS machines`, puis corrigez la liste avec `MS ips`.

## Collecteur du LAN (mirador-collector)

Le collecteur s'installe sur une machine de votre réseau local et relève les équipements qui n'ont pas d'agent :
Synology, UniFi, imprimante, pare-feu… Un conteneur LXC lui suffit.

### Installer le collecteur

1. Ouvrez Machines › « + Ajouter une machine » › « Collecteur du LAN ». Donnez-lui un nom, par exemple
   `collecteur-lan`, puis cliquez sur « Créer la commande d'installation ».
2. Sur une machine Debian ou Ubuntu du LAN, en root, collez la commande affichée. Elle télécharge le script
   (`…/install/collecteur`), puis lance `MIRADOR_JETON=… bash mirador-collector-install.sh --serveur …`.
3. Approuvez le collecteur dans la page Machines. Il porte ensuite la pastille « Collecteur ».
4. Sur la page du collecteur, bloc « Ce que relève ce collecteur », rattachez vos équipements. S'ils n'existent pas
   encore, créez-les depuis Machines › « + Ajouter une machine » › « Équipement sans agent », en choisissant le
   collecteur dans « Relevé par ».

Le collecteur ne peut envoyer des données que pour les équipements qui lui sont rattachés.

Pour suivre ce qu'il fait, lancez `journalctl -u mirador-collector -f` sur sa machine. Pour le désinstaller, lancez
`bash mirador-collector-install.sh --desinstaller`.

### Si le serveur ne répond plus

Comme l'agent, le collecteur garde ses données et les renvoie plus tard, syslog compris. Ce qui ne tient plus en mémoire
va sur disque, dans `/var/lib/mirador-collector/tampon`, et survit à un redémarrage. Ce tampon est limité à 20 Mio ;
`MIRADOR_TAMPON_DISQUE` change cette taille.

### Recevoir le syslog en TLS

Le collecteur peut recevoir les journaux de vos équipements, chiffrés. Il lui faut pour cela un certificat, que le
serveur demande à Let's Encrypt en passant par votre DNS.

**1. Réglez le compte DNS**, une seule fois pour tous les collecteurs, dans Réglages › Certificats, bloc « Compte DNS et
Let's Encrypt ». Donnez le fournisseur, la zone (par exemple `exemple.org`) et des identifiants d'API limités au plus
juste :

| Fournisseur | Droits à donner |
|---|---|
| deSEC | Un jeton avec une règle sur `_acme-challenge.<nom du certificat>` |
| Cloudflare | Un jeton « Zone › DNS › Modifier », sur cette zone seulement |
| OVHcloud | Des clés créées sur la page `createToken` de l'API, avec les droits GET, POST et DELETE sur `/domain/zone/<zone>/*` |
| Gandi | Un jeton d'accès personnel limité au domaine |
| Infomaniak | Un jeton `domain:read` et `dns:write` |
| CSC (Domain Manager) | Une clé d'API et un jeton Bearer, avec les droits GET `/zones` et POST `/zones/edits` sur la zone, sans approbation manuelle des modifications. La publication est lente : comptez jusqu'à 20 min |

Faites le premier essai avec l'annuaire *staging* de Let's Encrypt. Le serveur vérifie lui-même que l'enregistrement est
publié, en interrogeant les serveurs DNS de la zone (port 53 en sortie). Il n'attend que le temps nécessaire : « Attente
maximale de la publication DNS » est seulement un maximum.

**2. Ouvrez l'écoute** sur la page du collecteur, bloc « Syslog TLS ». Choisissez l'adresse privée et le port d'écoute
(par exemple `192.168.1.10:6514`), puis le nom du certificat (par exemple `syslog.lan.exemple.org`). Ce nom doit mener à
cette adresse, par le DNS du LAN ou un enregistrement A.

Le collecteur envoie sa demande, le serveur obtient le certificat en 1 à 5 min, puis l'écoute s'ouvre. L'avancement
s'affiche étape par étape sur la page du collecteur et dans Réglages › Certificats. La page se recharge seule tant
qu'une étape avance.

**3. Ajoutez les émetteurs** dans le même bloc : l'adresse de chacun, et l'équipement auquel elle correspond. Tout autre
émetteur est refusé.

**4. Réglez chaque équipement** pour qu'il envoie son syslog en TCP + TLS, vers le nom du certificat et le port choisi.

### Relever en SNMP et surveiller les certificats

Sur la page du collecteur, bloc « SNMP », choisissez un équipement rattaché, son adresse, le préréglage qui lui convient
(*synology*, *onduleur* ou *standard*), puis l'utilisateur SNMP v3 et ses deux mots de passe. Sur un Synology, activez
d'abord SNMP v3 dans DSM : Panneau de configuration › Terminal et SNMP › SNMP v3, avec une authentification SHA et un
chiffrement AES.

Le bloc « Sondes de certificats » surveille l'échéance des certificats HTTPS du LAN. Ajoutez une sonde par service : son
`adresse:port` et l'équipement concerné. Les sondes passent 8 par 8 ; un réseau éteint ne bloque donc pas les autres.

### Vérification de la signature

Quand vous relancez le script sur une machine qui connaît déjà une clé publique, il contrôle le binaire **avant de le
lancer**. La clé vient de `--cle-publique` ou de l'installation précédente
(`/etc/mirador-collector/cles-publiques.txt`). Avec `openssl` 3, il vérifie le manifeste signé : signature, produit,
architecture, empreinte et taille. Il lance ensuite `-version` sous le compte `mirador-collector`, jamais en root.

L'installation est refusée dans ces cas :

- La signature est fausse.
- Le binaire est celui embarqué dans le serveur, qui n'est pas signé. Publiez d'abord la version signée du collecteur.
- `openssl` est absent, ou plus ancien que la version 3.0.
- La version est plus ancienne que celle en place, sauf avec `--accepter-version-ancienne`.

L'option `--sans-verification-signature` passe outre. Elle est déconseillée.

### Ports ouverts sur le LAN

Contrairement à l'agent, le collecteur écoute sur le réseau. systemd limite ce qu'il peut ouvrir : en TCP, un port de 1024
à 65535 (celui du syslog, choisi dans l'interface) ; en UDP, le seul port 2055, pour NetFlow. Le noyau refuse le reste. Cette
protection (`SocketBindDeny`) demande systemd 249 ou plus récent ; les versions plus anciennes l'ignorent.

Pour la vérifier : `systemctl show mirador-collector -p SocketBindDeny`.

### Processus de la machine du collecteur

Un service à part, `mirador-collector-processus`, relève les processus de la machine du collecteur : nom, CPU, mémoire et
compte, jamais les lignes de commande. Ces mesures alimentent la page de la machine et la « cause probable » des alertes.

Ce service n'a aucun accès au réseau et tourne sous son propre compte, `mirador-processus`. Son programme,
`/usr/local/libexec/mirador-collector-processus`, appartient à root : le collecteur, exposé au LAN, ne peut ni le
remplacer ni le piloter. Seul le script d'installation le pose et le met à jour. Relancez donc le script une fois si votre
collecteur date d'avant la version 0.6.13.

Pour vérifier son état : `systemctl status mirador-collector-processus`.

### Chercher les serveurs DHCP inconnus

Cette recherche est facultative. Pour l'activer, relancez le script d'installation du collecteur avec `--dhcp` ; pour
l'arrêter, avec `--sans-dhcp`.

Un service à part, `mirador-collector-dhcp`, tourne alors quelques secondes toutes les 15 min. Il utilise le compte
`mirador-dhcp`, dont le seul droit est d'écouter sur le port UDP 68 ; le collecteur lui-même ne gagne aucun droit. Le
pare-feu de la machine doit laisser entrer ce port. Ce service aussi est mis à jour par le script d'installation.

Pour vérifier qu'il est programmé : `systemctl list-timers mirador-collector-dhcp.timer`.

## OPNsense (Telegraf) vers Mirador

OPNsense n'a pas d'agent. Il envoie ses métriques lui-même, avec Telegraf (plugin `os-telegraf`), au format InfluxDB v2.
Mirador les reçoit directement et garde les noms de Telegraf (`cpu_usage_idle`, `pf_entries`…, étiquette `host`). Le
tableau « OPNsense » et vos règles importées marchent donc tels quels.

1. Créez l'équipement et son jeton, qui ne s'affiche qu'une seule fois. Dans l'interface, ouvrez Machines › « + Ajouter
   une machine » › « Équipement sans agent », puis donnez le nom, le site, le type, le groupe et l'adresse autorisée. La
   page affiche ensuite le jeton et les réglages de Telegraf. En ligne de commande :

   ```bash
   MS token opnsense
   MS ips opnsense "ADRESSE-PUBLIQUE-DU-PARE-FEU"
   MS etiquettes -site bureau -env firewall opnsense
   ```

   Si l'équipement existe déjà, par exemple parce qu'un collecteur reçoit son syslog, ouvrez l'onglet Réglages de sa page,
   puis « Modifier la machine », et cliquez sur « Nouveau jeton ». Les deux marchent ensemble : Telegraf envoie avec ce
   jeton, et le collecteur garde le syslog et la sonde de certificat.

2. Dans OPNsense, ouvrez Services › Telegraf › Output et remplissez la sortie **InfluxDB v2** :
   - URL : `https://ADRESSE-INGESTION/api/agent/v1/influx` (Telegraf ajoute lui-même `/api/v2/write`).
   - Token : le jeton de l'étape 1.
   - Organisation et Bucket : ce que vous voulez, Mirador les ignore.

3. Vérifiez la dernière réception de `opnsense` avec `MS machines`, puis ouvrez le tableau « OPNsense ». La page de la
   machine montre le même tableau, limité à ce pare-feu.

L'interface d'OPNsense n'accepte qu'une seule sortie InfluxDB v2. Si vous envoyiez déjà vos métriques ailleurs, par exemple
vers VictoriaMetrics, cet envoi s'arrête.

Le nom de la machine (`instance`) est imposé par le jeton, et l'étiquette `host` de Telegraf est gardée. Les envois
compressés (gzip) sont acceptés, jusqu'à 4 Mio après décompression. Les lignes invalides sont ignorées et comptées.

<a id="flux-bloqués--carte-en-direct-specmd--135"></a>
## Flux bloqués : carte en direct

La page Cybersécurité › Flux bloqués montre en direct ce que vos pare-feu bloquent en provenance d'Internet. Vous y trouvez une
carte du monde et le schéma « Mon réseau » (pays, pare-feu, ports), sur une période de 1 h à 30 jours.

Deux sources l'alimentent, sans rien installer de plus :

- **Les machines, avec iptables.** L'agent lit déjà les lignes du noyau (`IN=… OUT= SRC=… DPT=…`) dans le journal. Il suffit
  que la règle de blocage journalise, avec la cible `LOG` et un préfixe, par exemple `DROP_IN: `.
- **OPNsense.** Le collecteur lit les lignes `filterlog` reçues en syslog. Il ne retient que les blocages entrants venus
  d'une adresse publique et envoie des comptages toutes les 10 s. Les lignes elles-mêmes ne sont pas gardées, sauf si vous
  le demandez dans le bloc « Syslog TLS » du collecteur.

### Préparer OPNsense

À faire une fois :

1. Dans Système › Paramètres › Journalisation › **Distant**, réglez la destination syslog vers le collecteur, faites Save,
   puis **Apply**. Les deux réglages suivants comptent ; sans eux, aucune ligne `filterlog` n'arrive :
   - **Applications** : choisissez l'entrée de `filterlog` (« filter »). L'entrée « firewall » n'envoie que le journal du
     service (alias, rechargements).
   - **Levels** : incluez **info**, le niveau des blocages. À partir de « notice », rien n'arrive.
2. Dans Pare-feu › Règles › WAN, cochez la **journalisation** de la règle de blocage. Pour le blocage par défaut, la case se
   trouve dans Pare-feu › Paramètres › Journalisation : « Journaliser les paquets bloqués par la règle par défaut ».
3. Attendez une minute, puis ouvrez la page Flux bloqués : « Bloqué par » doit montrer votre pare-feu. Sur la page du
   collecteur, la série `mirador_collecteur_flux_bloques_total` augmente.

### Régler chaque machine

Sur la page d'une machine, onglet Réglages, le bloc « Pare-feu » décide de ce que l'agent lit : toutes les lignes de
blocage, seulement certains préfixes, ou rien. Vous choisissez aussi le sens (entrant, sortant) et si les lignes sont
gardées dans Logs, ce qui n'est pas le cas par défaut.

Le bloc montre ce que l'assistant root a trouvé : iptables, nftables, ufw ou firewalld, les règles de journalisation et
leur limite de débit. S'il manque une règle, il donne la commande à copier. Mirador ne modifie jamais le pare-feu.

Le tableau « Sources », en bas de la page Flux bloqués, résume toutes les machines.

### Pays et conservation

Les pays viennent de la base GéoIP, à activer dans Réglages › Fonctions. Au même endroit, « Pays de vos pare-feu » (FR par
défaut) fixe le point d'arrivée des traits sur la carte.

Les comptages sont gardés 30 jours, et les adresses 7 jours. Ils sont dans `flux.db`, à côté de la base principale. Ce
fichier n'est pas sauvegardé, car il ne contient que des compteurs.

## Modèles de surveillance

Un modèle applique d'un coup ce qu'il faut surveiller, avec les alertes et leurs seuils. Il en existe pour Linux, Machine
physique, Docker, Proxmox VE, Certificats, ZFS, RAID logiciel, Serveur web, Sauvegarde, Ports TCP, Processus et
Joignabilité, entre autres.

### Choisir les modèles

Sur la page d'une machine, bloc « Modèles de surveillance », cochez les modèles voulus puis enregistrez. Ceux que l'agent a
reconnus sont déjà cochés et portent la pastille « ★ Détecté · à enregistrer ». Le lien « Réglages… » change les seuils pour cette machine ; un champ vide
reprend la valeur du groupe ou du modèle.

Pour plusieurs machines à la fois, ouvrez Machines › Modèles. Le tableau croise les modèles et les groupes. Toutes les
machines d'un groupe reçoivent ses modèles. Vous y réglez aussi les services attendus et les seuils par groupe, ainsi que
l'application automatique des modèles détectés, désactivée par défaut.

Un réglage fait à la main l'emporte toujours sur un modèle, qu'il vienne de la « Configuration des agents » ou du bloc
« À surveiller sur cette machine ». Quand un modèle contient l'équivalent d'une règle importée (par exemple
`LinuxDisqueFaible` et `DisqueFaible`), la règle importée se tait pour les machines du modèle et continue pour les autres.

### Listes à tester

Les modèles Serveur web, Sauvegarde, Ports TCP, Processus et Joignabilité ont besoin d'une liste : une valeur par ligne
(adresse, hôte:port, fichier, nom…). L'agent de la machine teste chaque valeur toutes les minutes. La pastille
« À remplir » indique une liste vide.

La liste se remplit par groupe dans Machines › Modèles, ou par machine dans « Réglages… ». Celle de la machine remplace
celle du groupe.

Après une adresse, vous pouvez ajouter deux options :

- `non-verifie` accepte un certificat fait maison.
- `contient=texte` vérifie que la page contient ce texte. Un `contient=` nouveau ou modifié n'est pris en compte qu'une fois
  par heure au plus ; l'ancien sert en attendant.

Ne mettez pas de secret dans ces listes : elles apparaissent dans les mesures.

### Ce qu'une machine peut refuser

Ces réglages se font sur la machine. Le serveur ne peut pas les changer.

| Réglage | Fichier | Effet |
|---|---|---|
| `MIRADOR_CHECKS=non` | `/etc/mirador-agent/agent.conf` | L'agent refuse tous les tests des listes |
| `MIRADOR_CHECKS_CONTIENT=non` | `/etc/mirador-agent/agent.conf` | L'agent refuse seulement les `contient=` |
| `MIRADOR_MASQUAGE_PLANCHER=non` | `/etc/mirador-agent/agent.conf` | Les masquages de base des logs deviennent facultatifs |
| `MIRADOR_SONDES=non` | `/etc/mirador-collector/collector.conf` | Le collecteur refuse toutes les sondes demandées par le serveur, y compris la découverte des services du LAN |

Certaines protections s'appliquent sans réglage :

- L'agent refuse toujours les adresses de lien local (169.254.x.x, fe80::), où se trouvent les métadonnées des hébergeurs.
- Dans les logs, le masquage des mots de passe, des jetons, des clés d'API et des en-têtes Authorization et Cookie reste
  actif, même si le serveur envoie une liste vide.
- Les sondes du collecteur ne visent ni sa propre machine (127.0.0.1, ::1), ni le lien local. Ses relevés SNMP, UniFi et de
  certificats ne joignent que des adresses privées. Ce contrôle se fait à la connexion, même pour un nom DNS.

### Modèles personnels

Dans Machines › Modèles, bloc « Modèles personnels », le bouton « Nouveau modèle » part de zéro. Un modèle livré ne se
modifie pas, mais « Dupliquer » en fait une copie à vous, dont les règles prennent un nom en « …Perso ». Ne mettez pas un
modèle et sa copie sur les mêmes machines : vous recevriez chaque alerte en double.

« Exporter en JSON » et « Importer » font passer un modèle d'un serveur à l'autre. Pour supprimer un modèle personnel,
retirez-le d'abord de toutes les machines et de tous les groupes.

### Mode administration

Ces changements demandent un code 2FA. Après un code juste, le mode administration s'ouvre et l'interface n'en demande plus
pendant 10 min (durée par défaut), sauf pour la sécurité des comptes. Un bandeau le rappelle en haut de la page ;
« Quitter » le ferme.

## Configuration des agents

Vous pouvez changer les réglages des agents depuis le serveur, sans toucher aux machines. Écrivez un document JSON avec
seulement les réglages à changer, puis donnez sa portée : `defaut` pour tout le parc, `groupe:NOM` ou `machine:NOM`. La
portée la plus précise l'emporte, réglage par réglage. Un document vide (`{}`) efface les réglages de cette portée.

```bash
echo '{"intervalle":"60s","logs_debit":100}' | docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf config defaut -
MS voir-config srv-test-mirador
echo '{}' | docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf config defaut -
```

Le serveur refuse tout de suite un réglage inconnu ou hors bornes. Les agents relisent leur configuration toutes les 5 min
et redémarrent proprement pour l'appliquer.

## Mises à jour signées de l'agent

Chaque version de l'agent est signée, et le serveur vérifie cette signature avant de la proposer aux machines. Il n'a
jamais la clé privée.

Avec les versions officielles, la clé existe déjà : la page [Version officielle ou votre propre version](distribution.md)
dit où la prendre. Les sections sur la clé et la publication vous concernent si vous publiez vos propres versions. La CI
de GitHub les signe alors à chaque tag `vX.Y.Z`.

### Une seule fois : la clé

1. Sur un poste de confiance, par exemple un PC Windows, lancez `mirador-release-windows-amd64.exe cle`. La commande crée
   `cle-mirador.json`, chiffré par une phrase de passe, et affiche la clé **publique** avec son empreinte. Gardez une copie
   du fichier et de la phrase ailleurs que sur ce poste : une clé perdue ne se retrouve pas.
2. Sur GitHub, dans votre dépôt, ouvrez **Settings › Environments › New environment** et créez l'environnement
   `signature` :
   - Dans **Deployment branches and tags**, choisissez *Selected branches and tags*, puis **Add deployment branch or tag
     rule**, *Tag*, `v*`.
   - Dans **Environment secrets**, créez `MIRADOR_CLE_SIGNATURE` avec tout le contenu de `cle-mirador.json`, et
     `MIRADOR_PHRASE` avec la phrase de passe.
3. Dans Mirador, ouvrez Machines › Mises à jour des agents, puis « Clé publique de signature ». Collez la clé publique et
   comparez l'empreinte affichée avec celle de l'étape 1.

Les machines installées ensuite reçoivent la clé, dans un fichier qui appartient à root
(`/etc/mirador-agent/cles-publiques.txt`). Sur celles installées **avant**, relancez une fois le script. Il garde tout le
reste :

```bash
sudo bash mirador-agent-install.sh --serveur https://VOTRE-VHOST-INGESTION --mirador \
  --cle-publique CLE_PUBLIQUE --auto-update
```

### À chaque version

**1. Publiez la version**, de l'une de ces deux façons :

- **Avec le bouton.** Sur GitHub, ouvrez *Actions* › *Release* › *Run workflow*, branche `main`, et saisissez la version
  (par exemple `0.6.0`). Le workflow vérifie qu'elle est plus récente que la dernière et pose le tag `v0.6.0`. La première
  fois, ajoutez la branche `main` dans *Settings* › *Environments* › *signature* › *Deployment branches and tags*, en plus
  des tags `v*`. Sans cela, la signature est refusée.
- **Avec un tag.** Posez le tag `vX.Y.Z` sur `main` (GitHub › Releases › Draft a new release).

Le workflow *Release* contrôle que la CI a réussi sur ce commit, sans la relancer. Si le commit ne change que la
documentation, lancez d'abord *Actions* › *CI* › *Run workflow* sur `main`. Il publie ensuite :

- L'image du serveur, sous `:X.Y.Z` et `:latest`.
- La Release GitHub : l'agent et le collecteur signés (`.manifeste.json`), le serveur sans Docker, l'outil de signature,
  `SHA256SUMS` et des notes tirées des pull requests.

**2. Importez-la** dans Machines › Mises à jour des agents, étape « Importer depuis GitHub » : choisissez la version et
cliquez sur « Importer ». Le serveur la télécharge et vérifie sa signature et son empreinte avant de la garder.

**3. Assignez-la**, d'abord à une machine d'essai, puis à toutes. La section « Assigner une version » donne les détails.

Si vous travaillez sur un fork, réglez votre dépôt (« Dépôt GitHub », sur la même page) et votre propre clé. Sans les
secrets, sa CI publie un agent non signé.

### Sans GitHub (à la main)

1. Signez le binaire sur votre poste :

   ```bash
   mirador-release-windows-amd64.exe signer -cle cle-mirador.json -version 1.2.0 -arch amd64 mirador-agent-linux-amd64
   ```

2. Publiez le binaire et son manifeste dans l'interface, avec « Publier une version à la main », ou depuis le VPS :

   ```bash
   docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf \
     publier "$(cat mirador-agent-linux-amd64.manifeste.json)" - < mirador-agent-linux-amd64
   ```

   Avec la nouvelle clé, ajoutez le fichier `.signatures.json` : dans l'interface, son propre champ ; dans la commande,
   `"$(cat mirador-agent-linux-amd64.signatures.json)"` après le tiret.

### Assistant root

L'assistant root lit ce que l'agent ne peut pas lire lui-même : certificats, SMART, pare-feu. Quand les mises à jour
automatiques sont activées, il se met à jour seul à partir de la version signée et confirmée de l'agent. Il revérifie
lui-même la signature avec la clé de `/etc/mirador-agent/cles-publiques.txt`.

Pour l'interdire sur une machine, mettez `MIRADOR_MAJ_RACINE=non` dans `/etc/mirador-agent/agent.conf`, ou installez avec
`--sans-maj-racine`. Il ne change alors que si vous relancez le script d'installation.

Si le script `mirador-blocage` est installé sur la machine, l'assistant root pose aussi sa nouvelle version dans
`/usr/local/lib/mirador-agent`. Le script la prend à sa lecture suivante. `MIRADOR_MAJ_RACINE=non` l'interdit aussi.

### Changer de clé

1. Réglez les **deux** clés dans l'interface, l'actuelle et la nouvelle.
2. Relancez le script sur chaque machine avec `--cle-publique ANCIENNE,NOUVELLE`.
3. Remplacez les secrets GitHub par la nouvelle clé.
4. Retirez l'ancienne clé de l'interface.

Une clé posée sur une machine ne change jamais sans cette option. Même un serveur piraté ne peut pas y mettre la sienne.

### Assigner une version

Commencez par une machine d'essai, puis passez à tout le parc. Dans l'interface, ce sont les étapes « Essayer sur une
machine » et « Déployer sur tout le parc » de la page Mises à jour des agents. En ligne de commande :

```bash
MS cible -machine srv-test-mirador 1.2.0
MS cible 1.2.0
```

Seuls les agents installés avec `--auto-update` se mettent à jour. Chacun vérifie la signature et l'empreinte, puis teste la
nouvelle version (`-self-test`) avant de basculer. S'il ne joint pas le serveur dans les 10 minutes, il revient à
l'ancienne et ne retente pas celle-ci. `MS machines` affiche l'échec.

Un agent refuse une version plus ancienne que la sienne, sauf si son manifeste est signé avec `-retour-autorise`. Cette
autorisation dure 7 jours après la signature ; passé ce délai, signez de nouveau.

### Relancer une mise à jour

Le bloc « Mise à jour » de la page d'une machine propose « Réessayer la mise à jour » après un échec, ou « Mettre à jour
maintenant » si la version assignée n'est pas encore installée. L'agent s'en occupe tout de suite, avec les mêmes contrôles
et le même retour automatique. La fenêtre horaire est ignorée pendant 24 h pour cette machine. L'action demande un code 2FA
ou le mode administration, et elle est notée dans l'audit.

Les agents très anciens ne retentent pas une version en échec, même avec ce bouton. Sur la machine, lancez une fois
`sudo rm /var/lib/mirador-agent/bin/echec.json` (pour un collecteur, `/var/lib/mirador-collector/bin/echec.json`), puis
cliquez de nouveau.

### Versions gardées sur le serveur

Une version pèse environ 10 Mo par architecture. Le serveur garde, pour les architectures du parc seulement :

- La version cible.
- Les versions installées ou à l'essai sur une machine.
- Les 2 plus récentes. Le réglage « Versions récentes gardées » va de 1 à 10.
- Celles importées depuis moins de 24 h.

Il supprime les autres au démarrage, puis chaque jour, et l'écrit dans son journal (« versions de l'agent supprimées »).
Une version venue de GitHub se réimporte à tout moment ; elle n'est donc pas dans les sauvegardes. Le bouton « Supprimer »
refuse une version en service.

L'import ne prend que les architectures du parc. Cochez « toutes les architectures » pour avoir le reste.

## Mise à jour du serveur depuis l'interface

La page Réglages › Mise à jour du serveur met à jour Mirador lui-même. Le serveur ne change pas sa propre image : il dépose
une demande, traitée par `mirador-maj-serveur`, un petit service installé sur le VPS. Ce service tourne en root, hors de
Docker, et n'ouvre aucun port.

L'interface est coupée une à deux minutes, et le déroulé s'affiche sur la page. Un code 2FA est toujours demandé, même en
mode administration, et la demande est notée dans l'audit.

Voici ce que fait le service :

1. Il refuse une version mal formée, ou qui n'est pas plus récente que celle installée.
2. Il vérifie la signature de l'image, avec la même clé que les agents, et la télécharge par son empreinte signée.
3. Il arrête le serveur, copie sa base dans `/var/lib/mirador-maj-serveur/` (3 copies gardées), change l'image dans le
   `.env` du compose, puis relance.
4. Si la nouvelle version n'a pas démarré en 3 minutes, il remet l'ancienne image et la copie de la base.
5. Si tout va bien, il range les images. La nouvelle et la précédente portent leur étiquette `:X.Y.Z`, la précédente restant
   là pour un retour à la main. L'étiquette `:latest` et les images plus anciennes sont retirées, sauf celles qu'un
   conteneur utilise. Un outil qui surveille les images (Arcane, Watchtower…) voit ainsi la vraie version.

La mise à jour ne touche **jamais** au `docker-compose.yml`. Si un service s'ajoute au compose de référence
(`deploy/serveur/docker-compose.yml`), comme `mirador-olvid`, recopiez-le à la main dans celui du VPS. Pour contrôler :
`docker compose --profile olvid config --services`.

### Mise à jour la nuit

Par défaut, rien ne part sans votre clic. Le bloc « Mise à jour la nuit » permet au serveur de demander lui-même la dernière
version, pendant l'heure que vous choisissez (fuseau de l'interface). Une version déjà essayée la nuit n'est pas redemandée :
si elle a échoué, elle attend le bouton.

### Installation (une fois)

Il vous faut un serveur en version 0.6.0 ou plus récente. Travaillez sur le VPS, dans le dossier du `docker-compose.yml`. Ce
dossier ne doit pas être dans `/home`, `/root` ni `/tmp`, que le service ne voit pas ; le script le refuse. `/opt/mirador`
convient.

1. Dans `docker-compose.yml`, vérifiez que le service `mirador-server` contient la ligne `image: ${MIRADOR_IMAGE}` et les
   deux volumes `./maj:/var/lib/mirador-maj` et `./maj-etat:/var/lib/mirador-maj-etat:ro`. Le fichier
   `deploy/serveur/docker-compose.yml` sert de modèle.
2. Téléchargez le script et lisez-le : il est court. L'adresse ci-dessous utilise le tag de la version, et un tag peut être
   déplacé. Les notes de la Release donnent l'adresse exacte, épinglée sur le commit
   (`…/mirador-stack/<commit>/deploy/…`).

   ```bash
   curl -fsSLO https://raw.githubusercontent.com/prohand/mirador-stack/v0.6.0/deploy/serveur/installer-maj-serveur.sh
   ```

   Lancez-le avec la version en service et la clé publique (Mises à jour des agents › « Clé publique de signature ») :

   ```bash
   sudo sh installer-maj-serveur.sh --version 0.6.0 --cle-publique 'CLE_PUBLIQUE'
   ```

3. Relancez le serveur pour qu'il voie les nouveaux dossiers :

   ```bash
   docker compose up -d
   ```

4. Contrôlez l'installation. Refaites ce contrôle après chaque changement :

   ```bash
   sudo mirador-maj-serveur verifier -config /etc/mirador-maj-serveur.conf
   ```

Le script vérifie l'empreinte du binaire **et sa signature** avant de l'installer. Il lit pour cela le manifeste
`mirador-maj-serveur-X.Y.Z-linux-ARCH.manifeste.json` de la Release, avec la clé donnée par `--cle-publique`. OpenSSL 3 est
nécessaire (Debian 12, Ubuntu 22.04 ou plus récents). Ensuite, il :

- Crée `maj/` (écrit par le serveur, propriétaire 65532) et `maj-etat/` (à root).
- Écrit `/etc/mirador-maj-serveur.conf` et ajoute `MIRADOR_VERSION` et `MIRADOR_IMAGE` au `.env`. Relancé depuis un
  autre dossier, il garde ce fichier et y change seulement le dossier du compose.
- Écrit lui-même les unités systemd, sans rien télécharger pour elles, et active `mirador-maj-serveur.path`.
- Contrôle le tout.

Si la signature est absente ou fausse, rien n'est installé. Les versions les plus anciennes n'ont pas de manifeste pour ce
service : mettez alors d'abord le serveur à jour à la main (`docker pull`, puis redémarrage). L'option `--sans-signature`
existe, mais elle est déconseillée, car seule l'empreinte, prise dans la même Release, est alors vérifiée.

### Réglages, pannes et arrêt du service

Les réglages du service (dossier, image, dépôt, empreinte de la clé) et les points à corriger s'affichent dans Réglages ›
Mise à jour du serveur. Ils ne se changent que sur le VPS, dans `/etc/mirador-maj-serveur.conf`. C'est voulu : ils pilotent
un service root, qu'une interface piratée ne doit pas pouvoir détourner.

Si une mise à jour se passe mal, `journalctl -u mirador-maj-serveur` donne le déroulé complet. La base d'avant chaque mise à
jour reste dans `/var/lib/mirador-maj-serveur/avant-VERSION-DATE/`.

Si le VPS redémarre en pleine mise à jour, le service la reprend au démarrage. Il garde la nouvelle version si elle démarre,
sinon il revient à l'ancienne. Si votre service est trop ancien pour cela, relancez `installer-maj-serveur.sh` une fois.

Quand une version est signée avec la [nouvelle clé](aide.md#nouvelle-cle), relancez `installer-maj-serveur.sh` une fois,
avec la version en service et la clé publique actuelle. Le script trouve la nouvelle clé dans la version, vérifie que la
clé actuelle l'annonce, puis l'ajoute à `/etc/mirador-maj-serveur.conf`. Les mises à jour suivantes du serveur devront
être signées avec elle.

Pour désactiver cette fonction, mettez `MIRADOR_MAJ_DEMANDE=non` dans `server.conf`, ou lancez
`systemctl disable --now mirador-maj-serveur.path`.

## Sauvegardes

Les réglages, les copies distantes (SFTP, S3) et la restauration ont leur page :
[Sauvegarde et restauration](sauvegarde-restauration.md).

<a id="comparaison-avec-vmalert"></a>
## Alertes

Les règles d'alerte sont dans la base. Au premier démarrage, Mirador pose les siennes (mémoire saturée, sauvegardes,
horloge, disque du serveur…). Vous pouvez y ajouter les vôtres, par exemple celles d'un vmalert existant. Une modification
est prise en compte en 10 s au plus.

Le langage est PromQL, comme dans vmalert, avec `lag()` en plus.

Certaines commandes lisent un fichier sur l'entrée standard et ont besoin de `-i`. Dans la suite, `MSI` remplace
`docker exec -i mirador-server /mirador-server -config /etc/mirador/server.conf`.

### Importer des règles vmalert

Commencez par un essai, qui affiche le rapport sans rien enregistrer :

```bash
MSI regles-importer -essai - < /opt/obs/rules/system.yml
MSI regles-importer - < /opt/obs/rules/system.yml
MSI regles-importer - < /opt/obs/rules/equipements.yml
```

Le rapport classe chaque règle :

| Résultat | Ce que ça veut dire |
|---|---|
| `exact` | La règle garde la même expression |
| `approché` | La règle a été adaptée ; lisez la note |
| `impossible` | La règle n'est pas importée, ou elle l'est mais désactivée |

Avec `-desactivees`, toutes les règles arrivent désactivées.

### Consulter les règles et les alertes

```bash
MS regles                  # liste, gravité, active ou non
MS etat-regles             # durée, résultats et erreurs de chaque règle
MS alertes-en-cours        # actives et en attente
MS alertes -limite 100     # historique
```

### Modifier des règles

Exportez-les, modifiez le YAML, puis réimportez-le. Seules les règles changées sont enregistrées, avec une ligne d'audit.

```bash
MS regles-exporter > regles.yml
MSI regles-importer - < regles.yml
MS regle-desactiver TemperatureElevee
MS regle-activer TemperatureElevee
MS regle-supprimer TemperatureElevee
```

Si vous supprimez une règle posée par Mirador, elle ne revient pas au redémarrage.

## Sourdine et notifications

Au départ, Mirador est en **mode ombre**. Il calcule tout et note dans l'historique ce qu'il aurait envoyé, sans rien
envoyer. Regardez d'abord ce qui serait parti, puis passez en mode actif une fois un canal réglé :

```bash
MS envois                       # ce qui est parti (ou serait parti en mode ombre)
MS mode actif                   # envoyer pour de bon (canaux de notification)
MS mode ombre
```

### Silences

Un silence coupe les notifications des alertes qui correspondent à un sélecteur d'étiquettes, écrit comme dans les règles :

```bash
MS silence -pendant 3h -commentaire "migration" '{instance="pve1"}'
MS silence -debut "2026-11-12 22:00" -pendant 1h '{alertname="CpuEleve"}'
MS silences
MS silence-annuler 4
```

### Maintenances

Une maintenance vise une machine, un groupe ou un sélecteur. Elle a lieu une fois ou se répète :

```bash
MS maintenance -debut "2026-11-12 22:00" -pendant 2h machine:pve1
MS maintenance -jours dim -heure 03:00 -pendant 2h groupe:proxmox
MS maintenances
MS maintenance-supprimer 2
```

### Inhibitions et dépendances

Elles évitent de recevoir plusieurs alertes pour une même panne. Mirador en pose déjà quelques-unes. Par exemple, les
équipements relevés par un collecteur (`via=collecteur`) dépendent de `miradorcollector`. Pour les voir et en ajouter :

```bash
MS inhibitions
MS dependances
MS dependance groupe:vms pve1                 # les VM dépendent de Proxmox
MS dependance-supprimer 1
```

Deux machines ne peuvent pas dépendre l'une de l'autre, même par l'intermédiaire d'une troisième : Mirador refuse. Et si
des règles plus anciennes faisaient taire deux alertes l'une par l'autre, les deux partent.

### Conteneurs en boucle d'une même panne

Quand plusieurs conteneurs redémarrent en boucle pour la même raison, vous recevez une seule alerte, sur la cause. Mirador
lit seul les dépendances Compose (`depends_on`). Écrivez les autres dans Alertes › Silences et dépendances, bloc
« Dépendances des conteneurs », une par ligne :

```text
regroupement: oui
mail/cs-firewall-bouncer -> mail/crowdsec
mail/crowdsec -> sonde:LAPI CrowdSec
```

Un conteneur se désigne par son nom complet ou son service Compose, une sonde par son nom sur la page Sondes. Si une API
répond 401 quand tout va bien, réglez à 401 le code attendu de sa sonde.

Les conteneurs touchés restent dans la liste des alertes, marqués « impactée par … », sans notification. Le message de la
cause les nomme, par exemple « LAPI CrowdSec injoignable → crowdsec et cs-firewall-bouncer en boucle », avec la dernière
ligne « fatal » ou « error » du conteneur.

Si une dépendance est inconnue ou illisible, vous recevez une alerte par conteneur. `regroupement: non` désactive tout.

### Prendre en charge une alerte

Acquitter une alerte arrête ses rappels. Son numéro est donné par `MS alertes` :

```bash
MS acquitter -commentaire "je regarde" 12
```

### Réglages des notifications

Regroupement, attentes, rappels, lien vers l'interface, fuseau : tout tient dans un fichier JSON, à exporter, modifier et
renvoyer :

```bash
MS notif > notif.json                         # modifier puis :
MSI notif-reglages - < notif.json
```

### Heures calmes

De 22 h à 7 h par défaut, les avertissements et les infos partent **sans son**. Les alertes critiques sonnent toujours, et
rien n'est retardé. Sur ntfy, Gotify et Pushover, où la priorité décide du son, Mirador la baisse pendant ces heures, y
compris pour la fin d'une alerte critique.

Changez les heures dans Réglages › Notifications, bloc « Quand prévenir », ou dans le JSON, à l'heure du fuseau des
messages : `"heures_calmes": {"actif": true, "debut": "22:00", "fin": "07:00"}`.

Si vous revenez à un serveur antérieur à la version 0.6.36, retirez d'abord cette clé : il refuse un champ qu'il ne connaît
pas.

### Si le disque du serveur ne répond plus

Un disque plein ou un système de fichiers passé en lecture seule empêche Mirador d'enregistrer. Quand les écritures des
métriques ou des logs échouent sans interruption depuis 3 min, `/sante` répond 503 avec la raison et le **heartbeat
s'arrête**. Le service externe qui l'attend (HetrixTools ou autre) vous prévient alors.

Les agents reçoivent eux aussi un 503. Ils gardent leurs données et les renvoient après la réparation. Trois séries suivent
ces pannes : `mirador_ecritures_echec_total{base}`, `mirador_logs_lignes_perdues_total` et
`mirador_logs_blocs_abimes_total`.

**Disque plein au redémarrage** : Mirador démarre quand même avec les règles déjà enregistrées, et les alertes partent. Rien
n'est enregistré tant que la place manque. Libérez de la place, puis redémarrez le conteneur.

### Si l'heure du serveur est fausse

Un bond de plus d'une heure en avant est tenu pour douteux. Mirador garde l'heure d'avant, ne supprime rien et vous envoie
un message. Il prend la nouvelle heure quand au moins deux machines du parc la donnent, ou quand aucune ne donne l'ancienne
pendant 30 min.

- Regardez l'heure du serveur avec `timedatectl`, puis remettez la synchronisation en marche.
- Si tout le parc suit le même serveur de temps faux, l'heure fausse peut être acceptée. Rien n'est supprimé pendant 24 h,
  et un message vous prévient si des mesures sont datées du futur : restaurez alors la dernière sauvegarde d'avant.

## Canaux de notification

Un canal est l'endroit où partent les messages : Telegram, ntfy, mail… Tout se règle dans Réglages › Notifications. En
ligne de commande, l'exemple ci-dessous met en place Telegram et le heartbeat.

1. Enregistrez les réglages actuels dans un fichier :

   ```bash
   MS notif > notif.json
   ```

   Dans `"canaux"`, ajoutez le jeton de votre bot et le `chat`, c'est-à-dire l'identifiant numérique du groupe Telegram
   (`-100…`). Pour le heartbeat, créez un moniteur réservé à Mirador dans HetrixTools ou un service équivalent.

   ```json
   "telegram": {"actif": true, "jeton": "123456789:ABC…", "chat": "-100…",
                "acquitter": true, "acquitteurs": []},
   "heartbeat": {"actif": true, "url": "https://…hetrixtools…", "intervalle": "1m"}
   ```

2. Renvoyez le fichier, puis supprimez-le :

   ```bash
   MSI notif-reglages - < notif.json
   rm notif.json        # il contenait les secrets en clair
   ```

   Les secrets sont chiffrés sur le serveur. Ensuite, `notif` affiche `***` à leur place ; laissez `***` dans le fichier
   pour garder un secret tel quel.

3. Envoyez un message de test, puis regardez l'état :

   ```bash
   MS notif-tester telegram
   MS notif-etat           # canaux, panne ou non, file d'attente, heartbeat
   MS envois               # historique
   ```

Rien ne part tant que vous n'avez pas lancé `MS mode actif`. Cette commande est refusée si le canal principal n'est pas
configuré.

### Le bouton « Acquitter » de Telegram

Avec `"acquitter": true`, chaque alerte Telegram porte un bouton. Un appui arrête les rappels et laisse « telegram:ID » dans
l'historique. `"acquitteurs": [123456789]` réserve le bouton à ces comptes Telegram ; une liste vide l'ouvre à tout le
groupe. Le bot ne lit que les appuis sur ses boutons, jamais les messages du groupe.

### Canal de secours

`"principal": "telegram", "secours": "ntfy"` fait partir les alertes sur ntfy quand Telegram est en panne. Pour inverser,
échangez les deux valeurs et renvoyez le fichier. `"tous": ["critical"]` envoie les alertes critiques sur tous les canaux
actifs.

### Serveur ntfy ou SMTP local

Un ntfy ou un serveur SMTP de votre réseau local demande `"reseau_prive": true`. Même avec ce réglage, Mirador refuse la
machine du serveur (127.0.0.1, ::1) et le lien local (169.254.x, où se trouvent les métadonnées du cloud).

## Interface web (secours)

L'interface remplace la plupart de ces commandes ; elle est décrite dans [Interface web](interface-web.md). Si vous ne
pouvez plus y entrer, passez par ces commandes, toujours après `MS` :

| Commande | Effet |
|---|---|
| `utilisateurs` | Affiche la liste des comptes |
| `utilisateur-secours NOM` | Donne un mot de passe provisoire (affiché une fois), efface la 2FA et le lien de connexion unique, réactive le compte et ferme ses sessions |
| `console-ips-vider` | Vide la liste d'adresses autorisées de l'interface |
