# Interface web de mirador-server

L'interface web est l'endroit où vous suivez vos machines et réglez Mirador au quotidien. Cette page explique comment
l'ouvrir la première fois, la protéger, retrouver l'accès si vous l'avez perdu, et ce que contient chaque page du
menu.

<a id="1-premier-administrateur"></a>
## Premier administrateur

Au départ, aucun compte n'existe. Au démarrage, le serveur écrit dans son journal un jeton à usage unique, qui sert à
créer le premier administrateur.

1. Lisez le jeton dans le journal :

   ```bash
   docker logs mirador-server 2>&1 | grep mirador_premier_
   ```

2. Ouvrez `https://CONSOLE/first-admin`, collez le jeton, puis choisissez un nom et un mot de passe de 12 caractères
   au moins.
3. Connectez-vous. La double authentification (2FA) est obligatoire : scannez le QR code avec une application comme
   Aegis ou FreeOTP, puis saisissez le code affiché.

Le jeton ne sert qu'une fois. Tant qu'aucun compte n'existe, il change à chaque redémarrage du serveur.

<a id="2-nginx-vhost-de-la-console"></a>
## Configurer nginx

L'interface écoute sur le port 9441 et a besoin de son propre vhost. Les agents gardent le leur, celui d'ingestion
(`location /api/agent/` → 9440) : ne mettez pas `/api/agent/` dans le vhost de l'interface.

Commencez par la limite de tentatives de connexion, dans `/etc/nginx/conf.d/02-mirador.conf` (contexte `http`) :

```nginx
limit_req_zone $binary_remote_addr zone=mirador_connexion:1m rate=10r/m;
```

Créez ensuite `/etc/nginx/sites-available/CONSOLE`, en remplaçant CONSOLE par le nom choisi :

```nginx
server {
  listen 80;
  listen [::]:80;
  server_name CONSOLE;
  location /.well-known/acme-challenge/ { root /var/www/html; }
  location / { return 301 https://$host$request_uri; }
}

server {
  listen 443 ssl;
  listen [::]:443 ssl;
  http2 on;
  server_name CONSOLE;

  ssl_certificate     /etc/letsencrypt/live/CONSOLE/fullchain.pem;
  ssl_certificate_key /etc/letsencrypt/live/CONSOLE/privkey.pem;
  ssl_protocols TLSv1.2 TLSv1.3;
  ssl_session_cache shared:TLSmirador:2m;

  server_tokens off;
  # mirador pose déjà CSP, X-Frame-Options, nosniff, Referrer-Policy.
  add_header Strict-Transport-Security "max-age=31536000; includeSubDomains" always;
  add_header X-Robots-Tag "noindex, nofollow, noarchive" always;

  # Filtrage par adresses (à adapter) : allow / deny, geo, etc.

  client_max_body_size 2m;
  proxy_http_version 1.1;
  proxy_set_header   Host $host;                   # contrôle d'origine (CSRF)
  proxy_set_header   X-Forwarded-For $remote_addr;  # vraie adresse du client
  proxy_set_header   X-Forwarded-Proto $scheme;
  proxy_set_header   Connection "";

  location = /login      { limit_req zone=mirador_connexion burst=5 nodelay; proxy_pass http://172.30.0.20:9441; }
  location = /login/code { limit_req zone=mirador_connexion burst=5 nodelay; proxy_pass http://172.30.0.20:9441; }
  location = /updates/publish { client_max_body_size 32m; proxy_pass http://172.30.0.20:9441; }
  location / { proxy_pass http://172.30.0.20:9441; }
}
```

Deux réglages méritent votre attention :

- **L'en-tête `Host $host` est nécessaire.** Sans lui, un vieux navigateur peut voir ses formulaires refusés, avec le
  message « requête refusée (origine) ».
- **`MIRADOR_PROXY`**, dans le fichier de démarrage, doit contenir la passerelle du réseau `obs`. Cette commande la
  donne : `docker network inspect obs --format '{{(index .IPAM.Config 0).Gateway}}'`. Sans ce réglage, tous les
  clients semblent venir de nginx, et le verrouillage d'un seul bloque tout le monde.

Quand `MIRADOR_PROXY` est réglé et que Mirador ne fait pas le TLS lui-même, l'interface ne répond qu'à nginx et à la
machine elle-même (pour le healthcheck). Un autre conteneur du réseau `obs` reçoit « 403 accès direct refusé ». Si
toute l'interface répond 403, la valeur de `MIRADOR_PROXY` est fausse : cherchez « connexion directe refusée » dans le
journal du serveur, le champ `ip=` donne l'adresse vue.

Pour vérifier le résultat :

```bash
curl -sI https://CONSOLE/login | grep -iE '^HTTP|content-security|x-frame|strict-transport'
curl -s https://CONSOLE/sante     # {"etat":"ok"}
```

<a id="3-rôles-et-actions-sensibles"></a>
## Rôles et actions sensibles

Un compte a l'un de ces deux rôles : **admin**, qui peut tout faire, ou **lecture**, qui consulte sans rien changer.
Même un administrateur doit redonner un code 2FA pour les actions qui touchent à la sécurité.

### Limiter un compte à une partie du parc

Un compte « lecture » peut ne voir que certaines machines. Dans Utilisateurs, ouvrez « Modifier », puis sous « Accès »
choisissez un ou plusieurs sites, ou bien un ou plusieurs groupes (l'un ou l'autre, pas les deux). Sans aucun choix,
le compte voit tout le parc.

- Le compte n'a que les pages **Machines**, **Alertes** et **Logs**, filtrées sur ces machines, et « Mon compte ».
  L'accueil ouvre la page Machines.
- Les autres pages (vue d'ensemble, tableaux, réglages…) lui sont refusées. Les courbes, alertes, logs et listes ne
  montrent rien d'autre, même s'il change l'adresse de la page à la main.
- Une machine qui change de site sort de son accès tout de suite.
- Si vous passez le compte en « admin », la limite disparaît.

### Actions qui redemandent le code 2FA

| Sujet | Actions concernées |
|---|---|
| Comptes et sécurité | Comptes, réglages de sécurité, jetons d'installation et de machine |
| Machines | Approuver, supprimer, changer le site ou le groupe, renommer un site |
| Agents | Mises à jour, adresse d'ingestion |
| Règles d'alerte | Modifier, désactiver, supprimer, importer, exclure des machines |
| Silences et maintenances | Maintenances, inhibitions, dépendances, silences de plus de 24 h |
| Notifications | Réglages, modèles des messages, désactiver un webhook entrant |
| Tâches planifiées | Créer une tâche à signaler, « Nouvelle adresse », « Ne plus suivre », allonger le délai d'une tâche, « Ne pas surveiller » une VM |
| Données de Mirador | Réduire la conservation, réglages des sauvegardes, « Sauvegarder maintenant », importer une configuration, exporter avec les secrets chiffrés |
| Page de statut publique | L'activer, l'enregistrer quand elle est active, « Nouvelle adresse » (la désactiver ne demande pas de code) |
| Trafic web | Sources et réglages |

### Mode administration

Après un code juste, le **mode administration** s'ouvre : vous n'avez plus à ressaisir le code pendant quelques
minutes ([durée et réglage](aide.md#securite-mode-admin)). S'il est fermé, une boîte demande le code au moment
d'envoyer. Vous pouvez aussi l'ouvrir vous-même dans « Mon compte ».

Quelques actions demandent toujours un code, même dans ce mode :

- Les comptes : page Utilisateurs, mot de passe, 2FA, passkeys, codes de secours ;
- Les réglages de sécurité, et l'import de la partie « securite » ;
- « Fermer toutes les autres » sessions ;
- L'ajout d'une adresse SSH connue dans Réglages › Sécurité. Le bouton « C'est moi » d'une alerte, lui, suit le mode
  administration.

### Autres protections

- **Supprimer la 2FA d'un compte** : l'action « Supprimer la 2FA » de la page Utilisateurs demande aussi un nouveau
  mot de passe, provisoire, que vous transmettez à la personne. La commande `utilisateur-secours` fait la même chose.
- **Changer le mot de passe d'un compte** : ses passkeys et ses codes de secours sont supprimés en même temps, sauf si
  vous décochez la case.
- **Changer l'adresse d'un canal** (ntfy, mail, Olvid, UniFi, SNMP) : il faut ressaisir son secret.
- **Changer la liste d'adresses autorisées ou votre propre rôle** : confirmez dans les 2 minutes, dans le bandeau
  rouge en haut de page. Sinon, l'ancienne valeur revient. Vous ne pouvez donc pas vous enfermer dehors par erreur.

<a id="4-crowdsec"></a>
## Bloquer les échecs de connexion avec CrowdSec

Mirador écrit chaque échec de connexion à l'interface dans le journal du serveur, toujours sous la même forme.
CrowdSec peut donc le lire et bannir les adresses qui insistent :

```json
{"level":"WARN","msg":"console : échec de connexion","ip":"203.0.113.9","utilisateur":"admin","raison":"mot de passe faux"}
```

Si le texte saisi dans le champ « Nom » n'a pas la forme d'un nom de compte, le journal contient
`"utilisateur":"(invalide)"`. Un mot de passe tapé au mauvais endroit n'y apparaît donc pas.

Les fichiers à donner à CrowdSec sont prêts, à relire et à adapter : le parseur `deploy/crowdsec/mirador-logs.yaml` et
le scénario `deploy/crowdsec/mirador-bf.yaml`. Il reste à déclarer la source :

```yaml
# /etc/crowdsec/acquis.d/mirador.yaml
source: docker
container_name:
  - mirador-server
labels:
  type: mirador
```

### Messages de sécurité

Mirador vous prévient aussi lui-même, sur le canal de notification principal, une fois par heure et par sujet au
plus :

- Un code 2FA faux après un mot de passe juste ;
- Un compte verrouillé ;
- Une connexion réussie depuis une nouvelle adresse. La première connexion après un redémarrage du serveur compte
  comme telle.

### Verrouillage

Après trop d'échecs, l'adresse ou le compte est verrouillé, 15 minutes par défaut. Chaque nouveau verrou de la même
adresse ou du même compte dure deux fois plus longtemps : 30 minutes, 1 heure, et ainsi de suite jusqu'à 24 heures.
Pour tout lever, utilisez `utilisateur-secours`, décrit [ci-dessous](#retrouver-laccès).

<a id="5-secours-on-ne-peut-plus-entrer"></a>
## Retrouver l'accès

Ces commandes, lancées sur le serveur, vous font rentrer quand la 2FA est perdue, le mot de passe oublié ou la liste
d'adresses fausse :

```bash
# 2FA perdue ou mot de passe oublié : mot de passe provisoire, 2FA effacée
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf utilisateur-secours admin
# liste d'adresses fausse
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf console-ips-vider
# comptes
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf utilisateurs
```

Elles prennent effet en 10 secondes au plus, sans redémarrage. Redémarrer le serveur ferme toutes les sessions, sauf
celles des appareils de confiance.

<a id="6-pages"></a>
## Les pages du menu

Les pages sont présentées ici dans l'ordre du menu : cinq toujours visibles, puis trois groupes à déplier.
Certaines n'apparaissent que si vous avez activé la fonction ou réglé le serveur concerné, et d'autres sont réservées
aux administrateurs ; c'est alors précisé. Chacun peut [réordonner son menu](aide.md#menu-de-gauche).

### Toujours visibles

#### Vue d'ensemble

C'est la page d'accueil : machines, machines muettes, alertes en cours, canaux de notification, sauvegarde, stockage
et état du parc. Elle se rafraîchit chaque minute, et se met en pause quand l'onglet est caché.

Le tableau des machines s'adapte à ce que vous cherchez :

- **Trier** : cliquez sur un titre de colonne. Un deuxième clic inverse l'ordre, un troisième revient à l'ordre par
  gravité.
- **« Afficher »** ne garde que les machines à regarder (critiques, muettes ou en avertissement), une seule gravité,
  ou celles qui ont des éléments [à valider](#choisir-ce-qui-est-surveillé-sur-chaque-machine).
- **« Filtre »** cherche dans le nom, le site, le type et le groupe.
- **« Colonnes »** masque des colonnes.

Le tri et les colonnes sont retenus dans le navigateur.

#### Alertes

La page montre les alertes en cours, avec à part celles qui sont ouvertes depuis 7 jours ou plus. Le menu « ⋯ » d'une
alerte permet de l'acquitter pour dire que vous vous en occupez, de poser un silence en un clic, ou d'ouvrir le
formulaire déjà rempli pour une autre durée ou une maintenance récurrente. Sur sa page, « Régler » change son seuil, pour la machine,
son groupe ou tout le parc.

L'onglet **Silences et maintenances** regroupe les silences, les maintenances, les inhibitions et les dépendances.
Vous choisissez la cible dans des listes (alerte, machines, étiquette), pour une durée ou jusqu'à une date, et un
aperçu montre les alertes touchées. Tout se modifie après coup. Un calendrier affiche les silences et les maintenances
du mois. Une inhibition s'écrit sans PromQL : « quand cette alerte est en cours, taire … sur la même machine ».

L'onglet **Envois** liste les messages partis. L'onglet **Historique** réunit les événements, les incidents, la
disponibilité, le [rapport du mois](aide.md#rapport-du-mois) à imprimer et les coupures de site, avec le bilan des
données rattrapées ensuite. Quand toutes les machines d'un site se taisent en même temps, vous recevez un seul
message, « Site X injoignable », et un bandeau s'affiche.

#### Logs

Vous cherchez ici dans les logs de tout le parc. Les onglets séparent les sources (« Tout », « Système », « Docker »,
« Équipements »), et le filtre « Unité » ou « Conteneur » est mis en avant selon l'onglet. Chaque ligne porte sa
source et son programme.

- **Recherche** : elle rend les 2 000 lignes les plus récentes. Le graphique, lui, compte sur toute la période.
- **Lecture** : les répétitions sont repliées, un palmarès montre les messages les plus fréquents, et un message JSON
  est mis en forme dans le détail. Adresses, nombres, clés, codes HTTP et erreurs sont colorés ; décochez
  « Coloration » pour le texte brut.
- **Docker** : le niveau d'une ligne est deviné d'après le message (`level=error`, `[warn]`, `ERROR`…). La mention
  « stderr » n'apparaît pas sur une ligne info, notice ou debug.
- **« Explorer les mesures »** : pour les administrateurs, quand la fonction est activée, cet onglet trace une requête
  PromQL libre sans créer de tableau. Sur une courbe d'un tableau, le menu « ⋯ » l'ouvre avec la requête déjà remplie.

#### Cybersécurité

Cette entrée a trois onglets : Points de sécurité, Flux bloqués et CrowdSec. Un compte « Lecture seule » n'y voit que
Flux bloqués.

**Points de sécurité** commence par « À traiter » : ce qui demande une action, rangé par gravité, sujet ou machine,
avec l'âge de chaque point et ce qui a été réglé. Les autres parties donnent le bilan de sécurité de chaque machine
avec sa note sur 100, les clés SSH et les connexions, qui a accès à quoi et les départs, les attaques, ce qui se voit
d'Internet, la chronologie, et un rapport du mois à imprimer. [Aide](aide.md#cybersécurité)

##### Flux bloqués

Ce sont les paquets arrêtés par vos pare-feu : en direct, sur une carte du monde, et sur « Mon réseau », qui montre
d'où ils viennent, qui les bloque et ce qu'ils visent. La [liste de blocage](administration-serveur.md) se gère au
même endroit.

##### CrowdSec

Dès que votre CrowdSec est réglé, les administrateurs voient ses attaques, ses alertes, ses bannissements, ses mesures
et ses listes blanches, avec une recherche. Vous pouvez aussi bannir et débannir une adresse depuis cette page.
[Aide](aide.md#crowdsec)

#### Tableaux

Les graphiques sont rangés par sujet, et chaque tableau se filtre par site, par machine et par période. Mirador en
fournit pour les serveurs Linux, Proxmox, OPNsense, Synology, UniFi, les certificats, les bases de données, les
conteneurs et les onduleurs. Vous pouvez [les modifier et créer les vôtres](#modifier-les-tableaux).

##### Écran mural

Le bouton « Écran mural » de la page Tableaux, ou l'adresse `/wall`, ouvre une page faite pour un écran au mur : le
bandeau de la vue d'ensemble, les machines à regarder en tête, des jauges, et le texte des alertes dans les tuiles.
Tout tient à l'écran, même avec des centaines de machines. Un bouton passe en plein écran, et `/wall?site=…` se limite
à un site. Après une mise à jour du serveur, l'écran se recharge tout seul.

### Infrastructure

#### Machines

C'est la liste de vos machines, et l'endroit où vous en ajoutez. La commande d'installation contient un jeton, auquel
vous pouvez associer un nom, un site, un type et un groupe. La nouvelle machine attend ensuite
[votre approbation](aide.md#machines-en-attente) ; vous pouvez corriger son nom à ce moment-là.

La fiche d'une machine rassemble tout ce que Mirador sait d'elle :

- **En ce moment** : cliquez sur une tuile pour le détail (processeur par cœur, mémoire, disques, réseau). Vos
  [notes libres](aide.md#notes-machine) s'affichent au-dessus des onglets.
- **Paquets et Services** : ces blocs repliables s'ouvrent d'eux-mêmes s'il y a un problème.
- **Onglet Activité** : une frise des 7 derniers jours montre alertes, pannes, coupures d'envoi et changements. Plus
  bas, le [carnet d'interventions](aide.md#carnet) garde ce que vous avez fait dessus.
- **Onglet Système** : résumé, inventaire, et [failles corrigées](aide.md#failles-cve) par chaque paquet de sécurité
  si vous avez activé cette fonction.
- **Réglages de la machine** : étiquettes, adresses, jeton, version d'agent visée, suppression. Si vous la renommez,
  l'historique de l'ancien nom la suit dans les graphiques et les logs.
- **« Si elle s'arrête »** : ce bouton montre [ce qui tomberait avec elle](aide.md#si-elle-s-arrete).

Les autres onglets de la page Machines portent sur tout le parc.

**Mises à jour système** montre les paquets en attente (apt, dnf, zypper) relevés par les agents, par machine ou par
paquet, et depuis quand. La pastille orange compte les machines qui ont des mises à jour de sécurité. Mirador
n'installe rien : il donne la commande à copier.

**Inventaire** s'ouvre sur « Matériel et système » : fabricant, modèle, type, BIOS, système, processeur et mise à
l'heure (NTP) de chaque machine, avec recherche et export CSV. La garantie et la fin de support y figurent aussi, sauf
si vous coupez cette fonction. [Aide](aide.md#inventaire)

| Page de l'inventaire | Ce qu'elle montre |
|---|---|
| Disques | La santé de tous les disques, et les commandes `smartctl` à copier. [Aide](aide.md#disques) |
| Taille des VM | Les VM trop grandes ou trop petites. [Aide](aide.md#taille-des-vm) |
| Échéances | Toutes les dates de fin du parc. En bas, vos contrats, licences et abonnements, avec une alerte avant la date. [Aide](aide.md#echeances) |
| Comparer | Deux machines côte à côte. [Aide](aide.md#comparer) |
| Reprise | Pour les administrateurs, l'ordre dans lequel tout rallumer, à télécharger d'avance. [Aide](aide.md#dossier-de-reprise) |

**Agents** règle les agents eux-mêmes. « Mises à jour des agents » liste les versions publiées et fixe la version du
parc et la fenêtre horaire ; vous pouvez aussi y publier une version (manifeste signé et binaire). « Configuration des
agents » s'applique en cascade : les valeurs par défaut, puis celles du groupe, puis celles de la machine.

#### Conteneurs

Tous les conteneurs du parc sont là, ceux qui ont un problème en premier ; le menu en affiche le nombre. Processeur et
mémoire se mettent à jour chaque seconde tant que la page est ouverte. Vous filtrez par machine et par état, et le
bouton « Logs » ouvre ceux du conteneur. La colonne « Depuis » et la liste des paquets demandent un agent à jour.

Dans un grand parc (plus de 300 conteneurs, tâches ou éléments de la page Disponibilité), la page s'ouvre avec les 200
premières lignes et toutes celles à regarder ; « Tout afficher » donne la liste entière. Les comptes, la recherche, le
tri, les filtres et l'impression portent toujours sur toute la liste.

L'onglet **Place à récupérer** montre les images et les volumes Docker sans conteneur et le cache de construction,
avec les commandes à copier. [Aide](aide.md#place-docker)

#### Applications

Une application regroupe ce qui fait marcher un même service : machines, conteneurs, sondes. Vous voyez son état d'un
coup d'œil : en panne si un élément marqué « clé » a un problème, dégradée si c'en est un autre. Mirador en propose à
partir de vos conteneurs ; vous pouvez aussi composer les vôtres. Une machine supprimée de Mirador rend l'application
dégradée tant que vous ne l'en retirez pas, avec « Modifier ».

#### Bases de données

La page apparaît dès que Mirador suit une base. PostgreSQL, MySQL, MariaDB, MongoDB, Redis et Valkey sont lus par leur
exporteur : état, connexions, mémoire, copies, dernier export et courbes. L'agent trouve lui-même les fichiers SQLite
et DuckDB, et donne leur taille, leur progression et leur dernière écriture. [Aide](aide.md#bases-de-données)

#### Tâches planifiées

Crons, timers et conteneurs planifiés : la page vérifie que chaque tâche tourne à l'heure et réussit. Vous suivez
celles que les agents ont détectées, ou vous en ajoutez une, qui prévient Mirador à chaque exécution par une adresse à
appeler. Les sauvegardes ont leur propre page.

#### Sauvegardes

Toutes les sauvegardes sont réunies ici, quel que soit l'outil. Mirador les lit ou les reçoit ; il n'en lance et n'en
restaure aucune. Il connaît ces sources :

- Proxmox VE et Proxmox Backup Server ;
- Les timers systemd et les conteneurs dont le nom désigne une sauvegarde (restic, borg, pg_dump…) ;
- Un signal envoyé à une adresse, au format Healthchecks.io ou Uptime Kuma : `/start`, `/fail`, `/<code>`, avec la
  taille (`octets=`) et le nombre de fichiers (`fichiers=`) ;
- Un fichier ou un dossier de sauvegarde, dont Mirador contrôle la date et la taille ;
- Windows Server Backup et Veeam Agent, lus par l'agent Windows ;
- Veeam, Commvault et un NAS Synology (Hyper Backup, Active Backup), lus par le collecteur.

Le bouton « Ajouter une sauvegarde » guide outil par outil. Si une tâche est mal reconnue, son réglage « Sauvegarde »
(automatique, oui ou non) permet de le corriger.

La liste se filtre par site ou sur « En problème ». Les onglets donnent ensuite :

- **Chronologie** : une pastille par exécution sur 24 heures, 7 ou 30 jours (réussies, échecs, retards), et celles des
  prochains jours.
- **Couverture** : les machines sans aucune sauvegarde. « Ne pas surveiller » écarte celles qui n'en ont pas besoin.
- **Copies par VM** : la dernière copie de chaque VM ou machine, où elle est, et combien il y en a.
- **Hors du site** : ce qui n'a pas de copie ailleurs. [Aide](aide.md#hors-site)
- **Stockage** : la place des datastores Proxmox Backup Server, leur dernière vérification, leur dernier élagage et leur
  dernier nettoyage (garbage collector) ; dessous, **Entretien des datastores** donne le résultat de chaque travail.
  Un cache S3 est reconnu.
- **Essais** : les restaurations que vous avez testées, avec un rappel pour recommencer.

Un rapport part chaque semaine, et vous pouvez le désactiver. Pour couper toute la page : Réglages › Fonctions.

#### Consommation

La page apparaît dès qu'un onduleur ou une carte de gestion donne ses watts. Elle montre la puissance, les kWh et le
coût par mois, et une courbe sur 30 jours. Donnez-lui le prix du kWh et, si besoin, la puissance de l'onduleur.
[Aide](aide.md#consommation)

### Réseau

#### Sondes

Une sonde essaie régulièrement un service, comme le ferait un utilisateur : page web, port, ping ou DNS. Vous
choisissez si l'essai part du serveur ou d'un collecteur sur votre réseau. En cas d'échec, la fiche de la sonde montre
le [chemin réseau](aide.md#chemin-reseau) jusqu'à la cible. [Aide](aide.md#sondes)

L'onglet **Connexion Internet** donne, site par site, les pertes et les heures où la ligne va mal.
[Aide](aide.md#connexion-internet)

#### Domaines

Pour chacun de vos noms de domaine, la page suit l'expiration, le bureau d'enregistrement et son verrou, le
certificat, les serveurs DNS et la protection des mails. « À faire » liste ce qui manque, avec la ligne DNS à copier.
Plus bas viennent les changements des 30 derniers jours (DNS, registre, adresse des sites). « Relire maintenant »
évite d'attendre la lecture du lendemain.

Chaque domaine a sa fiche (`/domains/<domaine>`) : sites et sous-domaines, SPF, DKIM et DMARC, chiffrement, autorités
permises (CAA) et vos notes. La fonction « Certificats à vérifier » est décochée par défaut. [Aide](aide.md#domaines)

#### Messagerie

Cette page est pour les administrateurs, dès qu'un serveur mailcow ou Stalwart est réglé. Vous y suivez le trajet de
chaque message (résumé, journal, antispam, sécurité), la file d'attente, la quarantaine, la protection, les boîtes,
les rapports DMARC et l'état du serveur. Mirador ne lit jamais le contenu d'un mail. [Aide](aide.md#messagerie)

#### Tunnels

Dès qu'un serveur Pangolin est réglé, les administrateurs voient ici l'état du tunnel de chaque site, la version de
Newt et le trafic. [Aide](aide.md#tunnels)

#### Bande passante

La page montre quelles machines consomment le plus de réseau en ce moment, avec une valeur par seconde en direct, ou
sur une période passée. Marquez une machine d'une étoile pour la suivre même quand elle n'est pas parmi les premières.

#### Trafic web

Cette page demande d'activer la fonction dans Réglages › Fonctions. L'agent lit alors les journaux d'accès de vos
serveurs web, et vous voyez par site les requêtes, les erreurs, les temps de réponse et les volumes.
[Aide](aide.md#trafic-web)

#### IPAM

Une fois l'IPAM activé, vos sous-réseaux et leurs adresses se remplissent tout seuls à partir des agents et des
sources choisies dans Réglages › IPAM. La page signale les appareils inconnus, les conflits et les sous-réseaux
presque pleins. [Aide](aide.md#ipam)

#### Schéma réseau

Mirador dessine votre réseau avec ce qu'il connaît déjà : sous-réseaux, machines, hyperviseurs, conteneurs et ports de
switch. Cliquez sur un élément pour son détail. [Aide](aide.md#schema-reseau)

### Configuration

#### Règles

Les règles décident quand une alerte se déclenche. Elles sont rangées par groupe ; seuls les groupes qui ont une
alerte ou une erreur sont ouverts. La recherche et les filtres retrouvent celles qui sont en alerte, désactivées, en
erreur ou avec des machines exclues.

- **Écrire une règle** : partez d'un modèle ou du formulaire, puis essayez-la sur 24 heures ou 7 jours. Le résultat
  est comparé à la règle enregistrée.
- **Exclure des machines** : la règle ne sonne plus pour elles, sans date de fin. Vous pouvez aussi exclure un groupe
  ou un site entier, qui suit alors les changements du parc. Utilisez « Exclure des machines… » sur la règle, ou « Ne
  plus alerter pour… » sur une alerte. Cela marche aussi pour les règles des modèles.
- **Onglets** : « Import / export » en YAML, et « Modifications », le journal d'audit filtré sur les règles.

#### Intégrations

Les administrateurs trouvent ici tout ce que Mirador relève et tous les canaux par lesquels il prévient. Une
intégration en erreur passe en rouge. C'est aussi un bon point de départ pour ajouter un appareil ou un service.

La messagerie, les tunnels et CrowdSec s'allument, se règlent et s'éteignent ici : « Ouvrir » mène à la page, « Régler »
à ses réglages et à l'interrupteur. Un service éteint garde ses réglages et propose « Allumer ».

#### Réglages

La page tient en six cartes, avec une ligne par page et l'essentiel de son état.

- **Fonctions** : ce qui s'active ou se coupe (pages facultatives, IPAM, trafic web). Ce qui sort du serveur est écrit
  pour chaque fonction.
- **Alertes et envois** : notifications, page de statut, domotique, silences et maintenances, et Olvid s'il est activé.
- **Données** : conservation, sauvegarde de Mirador, [export et import de la configuration](aide.md#export-configuration).
- **Serveur** : mise à jour du serveur, certificats, et l'interface elle-même (fuseau horaire, langue, adresses,
  apparence).
- **Accès** : utilisateurs, sécurité (sessions, verrouillage, liste d'adresses), connexion unique, journal d'audit.
  Pour un compte « lecture », l'audit remplace par « ••• » les boîtes, adresses IP et comptes venus des pages
  réservées aux administrateurs. De vos expressions de masquage des logs, il ne voit que le nombre.
- **Inventaire** : sites, types et groupes, éléments et étiquettes, configuration et mises à jour des agents.

#### Santé de Mirador

Cette page surveille Mirador lui-même : le serveur, les collecteurs, les agents, et ce que le serveur va chercher
dehors. Un service n'y est marqué à regarder que si la panne dure. « Par machine » dit aussi si la liaison de chaque
agent est [post-quantique](aide.md#post-quantique).

### Choisir des machines dans un formulaire

Silences, maintenances, dépendances, sites et groupes, machines exclues, adresses SSH connues, nouvelle règle :
partout, le même sélecteur sert à choisir des machines. Tapez une partie du nom, filtrez par site ou par groupe, puis
cochez.

- « Tout cocher » prend les résultats affichés, 50 au plus.
- « + tout le site X » et « + tout le groupe Y » prennent le site ou le groupe entier.
- Les machines choisies restent affichées sous forme de cases cochées : décochez pour en retirer une.
- Si JavaScript est coupé dans le navigateur, collez les noms dans le champ prévu.

Les destinataires par site ou groupe, les adresses SSH connues et les recherches de logs enregistrées (✎) se modifient
aussi après coup.

### Thème, couleurs et aides

Ces choix sont retenus dans votre compte et vous suivent d'un appareil à l'autre.

- **« Jour », « Nuit » ou « Auto »** : cliquez sur votre nom, en bas du menu. « Auto » suit l'ordinateur ou le téléphone. Le thème de
  Réglages › Interface sert aux comptes qui n'ont rien choisi.
- **« Avec aides » ou « Sans aides »**, juste au-dessus. « Sans aides » masque les textes sous les champs, mais les
  avertissements restent. Le détail est dans l'[aide de l'interface](aide.md), où mènent les liens « En savoir plus ».
- **Thèmes** : cliquez sur votre nom en bas du menu, puis sur « Apparence ». Neuf thèmes au choix, pour votre compte
  seulement. Jour, Nuit et Auto se choisissent dans le même menu. « Aller à… » (Ctrl+K) trouve aussi le mot « thème ».
- **« Couleurs et formes »**, dans « Mon compte », ajoute un signe aux couleurs d'état (✓ bon, ▲ attention, ✕ erreur,
  ● info). C'est utile si vous distinguez mal le rouge du vert.

Toutes les couleurs de texte ont un contraste d'au moins 4,5:1, de jour comme de nuit.

<a id="7-olvid-depuis-linterface"></a>
## Installer Olvid depuis l'interface

Olvid est une messagerie chiffrée où Mirador peut envoyer vos alertes, par un bot. L'installation se fait depuis
l'interface, sauf une étape : lancer le daemon sur le serveur. Le détail est dans [olvid.md](olvid.md).

1. Dans Réglages › Notifications › Olvid, ouvrez l'assistant d'installation. Lancez le daemon (profil `olvid` du
   compose), puis collez sa clé admin. Mirador crée le bot et active Olvid ; l'onglet « Olvid » n'apparaît dans les
   réglages qu'à ce moment-là.
2. Ouvrez Réglages › Olvid. Sur votre téléphone, dans l'application Olvid, choisissez *ajouter un contact* et scannez
   le QR code du bot.
3. La demande apparaît dans « Invitations en cours ». Cliquez sur « Accepter », puis échangez les codes à 4 chiffres :
   celui de la page se saisit sur le téléphone, celui du téléphone se saisit sur la page.
4. Choisissez la discussion qui reçoit les alertes (un code 2FA est demandé), puis cliquez sur « Tester Olvid » dans
   Réglages › Notifications.

<a id="8-géoip"></a>
## Pays des adresses (GéoIP)

Mirador peut afficher le pays d'une adresse IP. Il télécharge pour cela la base DB-IP chaque mois, avec un premier
essai 5 minutes après le démarrage. Le serveur doit pouvoir joindre `https://download.db-ip.com` en sortie.

Vous voyez l'état de la base et vous pouvez couper la fonction dans Réglages › Fonctions.

<a id="9-modifier-les-tableaux-admins"></a>
## Modifier les tableaux

Les administrateurs peuvent changer tous les tableaux, y compris ceux fournis avec Mirador, et en créer.

La page **Tableaux** sert à créer, dupliquer, exporter en JSON, importer et supprimer un tableau (la suppression
demande un code 2FA). L'import accepte un export Grafana ou un tableau de Mirador.

Les tableaux fournis sont proposés en bas de cette page : cliquez sur « Aperçu », puis « Installer ». Une fois
installés, ils se modifient et se suppriment comme les autres. « Rétablir l'original » remet la version livrée, et un
tableau fourni que vous avez supprimé est de nouveau proposé.

### Changer la disposition

Ouvrez un tableau, puis « Modifier ». Vous pouvez alors :

- Glisser-déposer les panneaux, même d'une rangée à l'autre, et les rangées par leur poignée ⠿. C'est enregistré au
  lâcher.
- Choisir la largeur de chaque panneau : auto, ¼, ⅓, ½, ⅔, ¾ ou pleine.
- Ajouter, renommer, replier ou supprimer une rangée.
- Changer les propriétés du tableau : titre, description, période et filtres.

Utilisez un ordinateur pour la disposition : le glisser-déposer n'est pas garanti sur téléphone.

### Modifier un panneau

Un panneau peut être une courbe, un chiffre, des barres ou un tableau. Vous réglez ses requêtes PromQL, son unité, ses
seuils de couleur, les textes à montrer à la place des valeurs et ses colonnes. Le bouton « Aperçu » montre le
résultat avant d'enregistrer.

Vous n'avez pas besoin de connaître PromQL. « Requête toute faite » en propose par thème, dont les températures. Un
assistant en construit une à partir d'une métrique, d'un calcul, d'un regroupement et d'un filtre. Sous chaque
requête, une vérification en direct donne l'erreur éventuelle, une explication en français, des étiquettes cliquables
pour la légende et une unité.

Chaque modification est vérifiée (seule une partie du langage PromQL est permise) et notée dans l'audit. Si le même
tableau est ouvert dans deux onglets, la seconde modification est refusée : « le tableau a changé entre-temps ».

<a id="10-choisir-ce-qui-est-surveillé-sur-chaque-machine"></a>
## Choisir ce qui est surveillé sur chaque machine

L'agent découvre ce que contient une machine, et vous décidez de ce qui mérite une surveillance. Tout se passe sur la
page de la machine, dans le bloc « À surveiller sur cette machine ».

- **« Détecté, à valider »** : ce que l'agent a trouvé et qui n'est pas encore surveillé, comme des ventilateurs, des
  pools ZFS, un RAID logiciel ou de nouveaux services. Choisissez « Surveiller », « Ignorer » ou « Plus tard ».
- **« Surveillé »** : ce que la machine envoie. Un point rouge signale un problème. « Retirer » arrête l'envoi, donc
  aussi les alertes liées ; l'historique reste.
- **« Ignoré ou absent »** : « Rétablir » remet la valeur par défaut.

Pour finir, tapez votre code 2FA et cliquez sur « Enregistrer les choix » (ou « Tout surveiller », ou « Tout
ignorer »). La machine applique le choix à sa prochaine demande, 5 minutes plus tard au plus, et l'agent redémarre
seul.

Un chiffre orange sur « Machines », dans le menu, compte les machines qui ont quelque chose à valider. Vous les
retrouvez dans la colonne « À valider » de la liste des machines et de la vue d'ensemble, et par une pastille à côté
de leur nom.

### Appliquer à tout un groupe

Avec « Appliquer à », choisissez tout le groupe : le choix vaut alors pour toutes les machines du groupe de
configuration. Les services font exception, ils se règlent machine par machine.

### Services systemd

Par défaut, tous les services lancés au démarrage de la machine sont suivis automatiquement. Pour garder la main,
réglez « Nouveaux services » sur « Me les proposer avant de les surveiller ». Ceux qui sont déjà suivis le restent, et
chaque nouveau service passe d'abord par « à valider ».

### Disques, interfaces et montages

Sous « Système : disques, interfaces, montages », vous gardez ou retirez un disque, une interface réseau ou un point
de montage précis. « Rétablir » le remet.

### Certificats

Sous « Certificats », la liste montre les certificats trouvés et les jours restants ; vous gardez ou retirez chacun.
Pour en chercher ailleurs, utilisez « Ajouter des chemins », un par ligne, par exemple `/etc/nginx/ssl/*.crt`. Un
chemin doit respecter ces règles :

- Il est sous `/etc`, `/opt`, `/srv`, `/var/lib` ou `/usr/local` ;
- Le nom finit par `.pem`, `.crt`, `.cer` ou `.cert`, et ne désigne jamais une clé privée ;
- Il contient 3 jokers au plus, et la machine a 20 chemins au plus.

Les nouveaux chemins sont lus au prochain passage de l'assistant root, dans les 15 minutes. Une machine peut refuser
ceux qui viennent de l'interface, avec `MIRADOR_CERTIFICATS_DISTANTS=non` dans son fichier local.

### Agent trop ancien, assistant root

Si l'agent est trop ancien, un message le dit et les réglages qu'il ne connaît pas sont grisés jusqu'à sa mise à jour.
Le reste fonctionne.

Retirer « Disques SMART », « Pare-feu » ou « Certificats » arrête l'envoi, mais l'assistant root de la machine
continue ses relevés. Pour l'arrêter aussi, mettez `MIRADOR_SMART=non` (ou `MIRADOR_PAREFEU=non`) dans
`/etc/mirador-agent/agent.conf`.

<a id="11-codes-de-secours-et-passkeys--mon-compte-"></a>
## Codes de secours et passkeys

Un code de secours vous fait entrer quand le téléphone de la 2FA est perdu. Une passkey remplace le code 2FA, ou même
le mot de passe, par l'empreinte, le visage ou le code PIN d'un appareil. Les deux se créent dans « Mon compte ».

### Codes de secours

Préparez-les avant d'en avoir besoin : « Mon compte » › « Codes de secours », saisissez un code 2FA, puis « Créer 10
nouveaux codes ». Ils ne s'affichent qu'une fois. Rangez-les dans votre gestionnaire de mots de passe ou sur papier.

Le jour où le téléphone est perdu :

1. Connectez-vous avec votre mot de passe, puis cliquez sur « Téléphone perdu ? Utiliser un code de secours ». Un code
   ne sert qu'une fois.
2. Dans « Double authentification », ouvrez « Téléphone perdu » et préparez une nouvelle 2FA avec un autre code de
   secours.

Chaque usage envoie un message sur le canal de notification. Si vous n'avez plus ni code ni téléphone, lancez
`utilisateur-secours NOM` sur le serveur ([administration du serveur](administration-serveur.md)).

### Passkeys

Pour en créer une, allez dans « Mon compte » › « Passkeys », donnez un nom et un code 2FA, cliquez sur « Continuer »,
puis sur « Créer la passkey sur cet appareil ».

À la connexion, vous avez deux façons de l'utiliser :

- Saisissez votre mot de passe, puis « Utiliser une passkey » à la place du code ;
- Ou cliquez sur « Se connecter avec une passkey », sans mot de passe. L'appareil demande alors son code PIN,
  l'empreinte ou le visage. Pour interdire cette seconde façon, décochez « Connexion par passkey seule (sans mot de
  passe) » dans Réglages › Sécurité.

Quelques limites à connaître :

- Ouvrez l'interface par son nom de domaine en HTTPS, pas par une adresse IP. nginx doit transmettre l'en-tête `Host`,
  ce que fait déjà [la configuration ci-dessus](#configurer-nginx).
- Une passkey ne marche que sous le domaine où elle a été créée. Si l'interface change de domaine, recréez-la.
- Le code 2FA reste demandé pour les actions sensibles.

<a id="12-raccourcis-et-lien-du-token-à-la-machine"></a>
## Raccourcis, et jeton lié à la machine

**Ctrl+K**, ou « Aller à… » dans le menu, vous emmène vers une machine, un tableau ou une page en quelques lettres.

Sur un graphique de 6 courbes ou plus, le champ « Filtrer les courbes… » ne garde que celles dont le nom contient
votre texte.

### Lier le jeton à la machine

Un jeton lié à sa machine est refusé s'il est copié sur une autre. Cochez cette protection sur la page de la machine,
dans « Modifier la machine ».

Déliez le jeton avant de réinstaller ou de cloner la machine, ou de revenir à un agent plus ancien. Si une machine
liée devient muette après une réinstallation, cliquez sur « Délier », attendez une minute, puis « Lier ».

<a id="13-sur-téléphone-et-comme-application"></a>
## Sur téléphone, et comme application

L'interface s'adapte au téléphone, et vous pouvez l'installer sur l'écran d'accueil comme une application. Il n'y a
rien à installer sur le serveur.

- **iPhone et iPad** (Safari) : Partager › « Sur l'écran d'accueil ».
- **Android** (Chrome) : menu ⋮ › « Installer l'application ». Un appui long sur l'icône propose ensuite Alertes,
  Machines et Logs.

### Ce qui change sur un petit écran

- La barre du bas donne Accueil, Alertes, Machines, Logs, et « Plus » pour tout le menu. La loupe, en haut, ouvre
  « Aller à… ».
- Les tableaux deviennent des cartes. Sur la page d'une machine, seule la première section est ouverte à la première
  visite ; ce que vous ouvrez ensuite est retenu.
- Touchez une courbe pour lire les valeurs à cet instant. La période se choisit avec les boutons 1 h, 6 h, 24 h… Les
  exports PNG et CSV restent sur grand écran.

### Se connecter

La passkey est proposée en premier : un geste suffit. Un lien reçu par Telegram ou par mail ouvre directement la bonne
page, après la connexion si votre session est finie.

Par défaut, une session se ferme après 30 minutes sans activité (Réglages › Sécurité). Pour ne pas vous reconnecter à
chaque ouverture, cochez « Rester connecté sur cet appareil ». Il n'y a pas de mode hors ligne.

<a id="notifications-et-pastille-de-licône"></a>
### Notifications et pastille de l'icône

L'application peut afficher les alertes en notification, et leur nombre sur son icône.

1. Un administrateur active le canal **Application** dans Réglages › Notifications. S'il coche « Recevoir aussi les
   alertes en notification sur les appareils, en plus… », les appareils reçoivent aussi ce que reçoit le canal
   principal, Telegram par exemple.
2. Chacun, sur son téléphone, va dans « Mon compte » › « Notifications sur cet appareil » et active les notifications,
   puis clique sur « Envoyer une notification d'essai ».

Sur iPhone, cela ne marche que depuis l'application installée sur l'écran d'accueil. Toucher une notification ouvre
l'alerte. Pour le détail, le pare-feu et le dépannage, voyez l'[aide des notifications](aide.md#application).

<a id="14-connexion-unique-openid-connect"></a>
## Connexion unique (OpenID Connect)

Vos utilisateurs peuvent se connecter avec leur compte Keycloak, Authentik, Entra ID, Google ou Okta à la place du mot
de passe de Mirador. Tout se règle dans **Réglages › Connexion unique**, avec un code 2FA. La connexion par mot de
passe reste possible, pour le jour où le fournisseur est en panne.

### Mise en place

1. Chez le fournisseur, créez un client « confidentiel » (code d'autorisation) avec l'adresse de retour affichée par
   la page (`https://VOTRE-CONSOLE/login/oidc/callback`).
2. Dans Mirador, saisissez l'adresse du fournisseur (l'émetteur, par exemple `https://idp.exemple.fr/realms/maison`),
   l'identifiant et le secret du client, puis cochez la case qui active la connexion unique.
3. Un bouton apparaît sur la page de connexion.

L'adresse de retour vient de l'adresse de l'interface, qui se saisit une seule fois dans Réglages › Interface. Si vous
la changez, un code 2FA est demandé et il faut déclarer la nouvelle adresse de retour chez le fournisseur.

### Lien entre un compte et une identité

Le nom du compte Mirador vient de la revendication `preferred_username`, que vous pouvez changer. Si c'est une adresse
mail, seul le domaine que vous indiquez est accepté, et le nom est la partie avant « @ ».

À la première connexion, le compte est lié à une identité du fournisseur, et aucune autre ne peut plus l'ouvrir. Pour
défaire ce lien : Utilisateurs › « Modifier » › « Retirer le lien SSO ».

- **Compte existant** : chacun le lie depuis « Mon compte » › « Lier mon compte », après une connexion par mot de
  passe. Une option lie automatiquement un compte « lecture » du même nom, mais jamais un compte admin.
- **Nouveau compte** : avec l'option « Créer le compte à la première connexion », la personne reçoit le rôle
  « lecture », ou « admin » si elle est dans le groupe des administrateurs.
- **Compte repris en main** : après `utilisateur-secours`, une suppression de la 2FA, ou un mot de passe changé avec
  la case qui supprime les passkeys et les codes de secours, le lien est retiré et l'identité ne revient pas toute
  seule. La personne se connecte par mot de passe, puis lie de nouveau son compte.

### Qui peut entrer, et la 2FA

Avec l'option « Groupe requis », seuls les membres de ce groupe du fournisseur entrent.

La 2FA de Mirador est toujours demandée aux administrateurs, pour les actions sensibles. Aux comptes « lecture », elle
n'est demandée que si vous cochez l'option. Sinon, activez la double authentification chez le fournisseur.

Les sessions déjà ouvertes par la connexion unique sont fermées quand vous la coupez ou que vous changez de
fournisseur, de client ou de groupe requis. Cocher l'option de la 2FA ferme celles ouvertes sans code. Votre propre
session reste ouverte.
