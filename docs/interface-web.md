# Interface web de mirador-server

Référence : SPEC § 18. Rien ici n'est appliqué automatiquement : tu lances
les commandes toi-même.

## 1. Premier administrateur

- Aucun compte n'existe au départ. Au démarrage, le serveur écrit un
  **jeton à usage unique** dans son journal :

  ```bash
  docker logs mirador-server 2>&1 | grep mirador_premier_
  ```

- Ouvrir `https://CONSOLE/first-admin`, coller le jeton, choisir un nom
  et un mot de passe (12 caractères au moins).
- Se connecter : la **2FA est obligatoire** ; scanner le QR code avec une
  application (Aegis, FreeOTP…) et saisir un code.
- Le jeton ne sert qu'une fois ; il change à chaque redémarrage tant
  qu'aucun compte n'existe.

## 2. nginx (vhost de la console)

Un vhost **dédié** à l'interface (port 9441). Les agents restent sur le vhost
d'ingestion (`location /api/agent/` → 9440) : ne pas mettre `/api/agent/` ici.

`/etc/nginx/conf.d/02-mirador.conf` (contexte `http`) :

```nginx
limit_req_zone $binary_remote_addr zone=mirador_connexion:1m rate=10r/m;
```

`/etc/nginx/sites-available/CONSOLE` (remplacer CONSOLE par le nom choisi) :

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

- `Host $host` est **nécessaire** : sans lui, les formulaires peuvent être
  refusés (« requête refusée (origine) ») sur un vieux navigateur.
- `MIRADOR_PROXY` (fichier de démarrage) = passerelle du réseau `obs`
  (`docker network inspect obs --format '{{(index .IPAM.Config 0).Gateway}}'`) ;
  sinon tous les clients semblent venir de nginx (verrouillage commun à tous).
- Avec `MIRADOR_PROXY` (et sans TLS fait par mirador), l'interface ne répond
  qu'à nginx et à la machine elle-même (healthcheck) : un autre conteneur du
  réseau `obs` reçoit « 403 accès direct refusé ». Si toute l'interface
  répond 403, `MIRADOR_PROXY` est faux : le journal du serveur donne
  l'adresse vue (« connexion directe refusée », ip=…).

Vérification :

```bash
curl -sI https://CONSOLE/connexion | grep -iE '^HTTP|content-security|x-frame|strict-transport'
curl -s https://CONSOLE/sante     # {"etat":"ok"}
```

## 3. Rôles et actions sensibles

- **admin** : tout ; **lecture** : consultation seule.
- **Accès limité** (compte « lecture » seulement) : Utilisateurs ›
  « Modifier » › **Accès**, choisir un ou plusieurs **sites**, ou un ou
  plusieurs **groupes** (pas les deux). Aucun choix = tout le parc.
  - Le compte ne voit que **Machines**, **Alertes** et **Logs**, filtrés
    sur les machines de ces sites (ou groupes), et « Mon compte ».
  - Les courbes, alertes, logs et listes ne montrent rien d'autre, même
    en changeant l'adresse de la page à la main.
  - Les autres pages (vue d'ensemble, tableaux, réglages…) sont refusées ;
    l'accueil ouvre la page Machines.
  - Une machine changée de site sort de l'accès tout de suite.
  - Passer le compte en « admin » retire la limite.
- Le **code 2FA est redemandé** pour : comptes, sécurité, jetons et tokens,
  suppression de machines ou de règles, mises à jour des agents, réduction
  de la conservation, réglages des notifications et des sauvegardes, import
  de configuration.
  Depuis le 16/11, aussi pour : adresse d'ingestion, règles (modifier,
  désactiver, importer), maintenances, inhibitions, dépendances, silences
  de plus de 24 h, export avec les secrets chiffrés.
  Depuis le 28/11, aussi pour : tâches planifiées (créer une tâche à
  signaler, « Nouvelle adresse », « Ne plus suivre », « Ne pas surveiller »
  une VM), page de statut publique (l'activer ou l'enregistrer active,
  « Nouvelle adresse » ; la désactiver n'en demande pas).
  Depuis le 12/12, aussi pour : machines exclues d'une règle.
  Depuis le 24/12, aussi pour : approuver une machine, son site et son
  groupe, renommer un site, « Sauvegarder maintenant », allonger le délai
  d'une tâche, modèles des messages, trafic web (sources et réglages),
  désactiver un webhook entrant.
- **Toujours un code ressaisi**, même en mode administration : comptes
  (« Utilisateurs », mot de passe, 2FA, passkeys, codes de secours),
  réglages de sécurité, import de la partie « securite », « Fermer toutes
  les autres » sessions, ajout d'une adresse SSH connue (Réglages ›
  Sécurité ; « C'est moi » sur une alerte suit le mode administration).
- **Mode administration** : après un code juste, plus de code pendant
  quelques minutes (sauf la liste « toujours » ci-dessus). Si le mode est
  fermé, une boîte demande le code au moment d'envoyer ; on peut aussi
  l'ouvrir dans « Mon compte ».
- **Utilisateurs** (admin) : « Effacer la 2FA » demande aussi un nouveau
  mot de passe (provisoire, à transmettre à la personne), comme
  `utilisateur-secours`. « Changer le mot de passe » efface aussi les
  passkeys et codes de secours du compte (case cochée d'office).
- Changer l'adresse d'un canal (ntfy, e-mail, Olvid, UniFi, SNMP) demande de
  **ressaisir son secret**.
- Changer la **liste d'adresses** ou **son propre rôle** : à confirmer dans
  les 2 minutes (bandeau rouge en haut), sinon l'ancienne valeur revient.

## 4. CrowdSec

Chaque échec est écrit dans le journal du serveur, sous une forme fixe :

```json
{"level":"WARN","msg":"console : échec de connexion","ip":"203.0.113.9","utilisateur":"admin","raison":"mot de passe faux"}
```

Un texte saisi dans le champ « Nom » qui n'a pas la forme d'un nom de compte
est écrit `"utilisateur":"(invalide)"` (un mot de passe tapé au mauvais
endroit ne va pas dans le journal).

Messages de sécurité (canal de notification principal, 1 par heure et par
sujet au plus) :

- code 2FA faux après un mot de passe juste ;
- compte verrouillé ;
- connexion réussie depuis une nouvelle adresse (aussi à la première
  connexion après un redémarrage du serveur).

Verrou progressif : chaque nouveau verrou de la même adresse ou du même
compte dure deux fois plus longtemps (15 min, 30 min, 1 h… 24 h au plus).
Tout lever : `utilisateur-secours` (§ 5).

Fichiers prêts (à relire et adapter) : `deploy/crowdsec/mirador-logs.yaml`
(parseur) et `deploy/crowdsec/mirador-bf.yaml` (scénario). Acquisition :

```yaml
# /etc/crowdsec/acquis.d/mirador.yaml
source: docker
container_name:
  - mirador-server
labels:
  type: mirador
```

## 5. Secours (on ne peut plus entrer)

```bash
# 2FA perdue ou mot de passe oublié : mot de passe provisoire, 2FA effacée
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf utilisateur-secours admin
# liste d'adresses fausse
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf console-ips-vider
# comptes
docker exec mirador-server /mirador-server -config /etc/mirador/server.conf utilisateurs
```

Effet en 10 s au plus, sans redémarrage. Un redémarrage du serveur ferme
toutes les sessions (elles sont en mémoire).

## 6. Pages

| Page | Contenu |
|---|---|
| Vue d'ensemble | machines, muettes, alertes, canaux, sauvegarde, stockage, état du parc (rafraîchi chaque minute, en pause si l'onglet est caché) ; tableau des machines avec barres, tri, filtre, colonnes masquables, alertes et éléments « à valider » (§ 10) |
| Machines | jeton (nom facultatif, site, type, groupe), approbation (nom corrigeable), étiquettes, renommage (historique de l'ancien nom rattaché au nouveau dans les graphiques et les logs), adresses, token, version cible, suppression ; graphiques de la machine ; blocs repliables Paquets et Services (ouverts d'office s'il y a un problème) ; détail au clic sur les tuiles « En ce moment » (processeur par cœur, mémoire, disques, réseau) ; **notes libres** au-dessus des onglets ; **frise des 7 derniers jours** en tête de l'onglet Activité (alertes, pannes, coupures d'envoi, changements) ; onglet Système : tuiles de résumé, bloc Inventaire, colonne « Failles corrigées » des paquets de sécurité (si activée, [aide](aide.md#failles-cve)) ; fiche d'une sonde : « Chemin réseau » ([aide](aide.md#chemin-reseau)) |
| Mises à jour | versions publiées, version globale, fenêtre horaire, publication (manifeste signé + binaire) |
| Conteneurs | tous les conteneurs Docker du parc, problèmes en premier (compteur dans le menu) ; processeur et mémoire chaque seconde, page ouverte (SPEC § 526) ; filtres machine et état ; bouton « Logs » ; « Depuis » et la liste des paquets demandent un agent à jour (SPEC § 42) |
| Bases de données | PostgreSQL, MySQL, MariaDB, MongoDB, Redis et Valkey lus par leur exporteur : état, connexions, mémoire, copies, dernier export (SPEC § 430 et 431) ; courbes ; SQLite et DuckDB trouvés par l'agent : taille, progression, dernière écriture (SPEC § 427) ; aide pour suivre une base. Au menu dès qu'il y en a une (SPEC § 406, [aide](aide.md#bases-de-données)) |
| Consommation électrique | watts des onduleurs et des cartes de gestion, kWh et coût par mois, courbe sur 30 jours ; prix du kWh et puissance des onduleurs à régler. Au menu dès qu'un appareil donne sa consommation (SPEC § 433, [aide](aide.md#consommation)) |
| Sauvegardes | toutes les sauvegardes, à ce seul endroit (elles ne sont plus dans Tâches planifiées, SPEC § 452), quelle que soit la source : Proxmox VE et Backup Server, timers systemd et conteneurs (restic, borg, pg_dump…, reconnus par leur nom), signal par adresse (format Healthchecks.io et Uptime Kuma : `/start`, `/fail`, `/<code>`, taille `octets=` et `fichiers=`), fichiers contrôlés, Windows Server Backup et Veeam Agent (agent Windows). Filtre « En problème », par site, chronologie (une pastille par exécution sur 24 h, 7 ou 30 jours : réussies, échecs, retards, et celles des prochains jours ; SPEC § 417), sauvegardes détectées à suivre, machines sans aucune sauvegarde (« Ne pas surveiller »), place des datastores PBS (cache S3 reconnu) avec leur dernière vérification et leur dernier nettoyage, dernière copie par VM ou machine (quand, où, combien de copies), essais de restauration à noter avec rappel (SPEC § 279), rapport de la semaine désactivable, guide « Ajouter une sauvegarde » par outil. Réglage « Sauvegarde » (automatique / oui / non) de chaque tâche. Module désactivable (Réglages › Fonctions). mirador ne lance ni ne restaure rien (SPEC § 236) |
| Domaines | sous Sondes : « À faire » avec la ligne DNS à copier ; expiration, bureau d'enregistrement et verrou, certificat, serveurs DNS, mails de chaque nom ; changements sur 30 jours (DNS, registre, adresse des sites) ; certificats à vérifier (décoché par défaut) ; « Relire maintenant ». Une fiche par domaine (`/domains/<domaine>`) : sites et sous-domaines, SPF / DKIM / DMARC, chiffrement, autorités permises (CAA), notes (SPEC § 393 à 395, 403 et 470, [aide](aide.md#domaines)) |
| CrowdSec | administrateurs, dès qu'un CrowdSec est réglé : attaques vues, bannissements, alertes, recherche, mesures (SPEC § 504 et 505, [aide](aide.md#crowdsec)) |
| Tunnels | administrateurs, dès qu'un serveur Pangolin est réglé : état du tunnel de chaque site, version de Newt, trafic (SPEC § 411, [aide](aide.md#tunnels)) |
| CrowdSec | administrateurs, dès qu'il est réglé : alertes et bannissements de votre CrowdSec, bannir et débannir, listes blanches (SPEC § 504, [aide](aide.md#crowdsec)) |
| Messagerie | administrateurs, dès qu'un serveur mailcow ou Stalwart est réglé : messages (résumé, journal, antispam et sécurité de chacun), file d'attente, quarantaine, protection, boîtes, rapports DMARC, état ; jamais le contenu d'un mail (SPEC § 375 à 413, [aide](aide.md#messagerie)) |
| Cybersécurité | administrateurs ; « À traiter » par gravité, sujet ou machine, avec l'âge de chaque point et ce qui a été réglé ; Machines (bilan de sécurité, note sur 100), Accès (clés SSH, connexions), Personnes (qui ouvre quoi, départs), Attaques, Vu d'Internet, Chronologie, Rapport du mois à imprimer (SPEC § 396 à 405, 511 à 514, [aide](aide.md#cybersécurité)) |
| Alertes | en cours, ouvertes depuis 7 jours ou plus à part (SPEC § 281), historique, détail, accusé de réception, silence en un clic (ou « Autre durée… », « Maintenance récurrente… » préremplis) ; silences, maintenances, inhibitions, dépendances, modifiables après ajout, cible choisie dans des listes (alerte, machines, une étiquette) avec aperçu des alertes touchées, durée ou date de fin (SPEC § 215) ; envois ; coupures de site (bilan du rattrapage des données, SPEC § 39). Quand toutes les machines d'un site se taisent en même temps : un seul message « Site X injoignable » et un bandeau. Page Silences et maintenances : **calendrier du mois** (maintenances récurrentes dépliées, silences) |
| Règles | liste par groupe (repliés, sauf ceux qui ont une alerte ou une erreur), recherche et filtres (en alerte, désactivées, en erreur, avec machines exclues) ; modèles, formulaire, test sur 24 h ou 7 jours, comparé à la règle enregistrée (SPEC § 428) ; **machines exclues** d'une règle, ou un groupe / un site entier qui suit le parc (bouton « Exclure… », ou « Ne plus alerter pour cette machine » sur une alerte : pas de date de fin, aussi pour les règles des modèles) ; onglets Import / export YAML et Modifications (journal d'audit filtré sur les règles) |
| Logs | onglets de source (Tout · Système · Docker · Équipements ; filtre Unité ou Conteneur en évidence), pastille de source et programme sur chaque ligne, « stderr » des conteneurs (pas affiché sur une ligne info, notice ou debug), niveau des lignes Docker deviné d'après le message (level=error, [warn], ERROR…) ; recherche bornée (2 000 lignes les plus récentes), graphique compté sur toute la période, répétitions repliées, palmarès ; coloration (adresses, nombres, clés, codes HTTP, erreurs…), case « Coloration » pour le texte brut, message JSON mis en forme dans le détail ; flux bloqués |
| Tableaux | Serveurs Linux, Proxmox, OPNsense, Synology, UniFi, Certificats (convertis des tableaux Grafana), et ceux créés ici ; tous modifiables (§ 9) |
| Flux bloqués | au menu, dans Réseau (SPEC § 452) : flux bloqués par les pare-feu, en direct, sur une carte du monde et sur « Mon réseau » ; liste de blocage ([détail](administration-serveur.md)) |
| Écran mural | `/wall` (menu, sous Tableaux) : pour un écran au mur, même bandeau que la vue d'ensemble, machines à regarder en tête, jauges, texte des alertes dans les tuiles, bouton Plein écran ; tient à l'écran même avec des centaines de machines ; `/wall?site=…` pour un seul site (SPEC § 235) |
| Réglages | fonctions (tout ce qui s'active ou se coupe : modules, IPAM, GéoIP, failles des mises à jour, Explorer, page de statut, connexion unique, messagerie, tunnels, CrowdSec ; ce qui sort du serveur est écrit), notifications, (Olvid), conservation, sauvegarde de mirador, sites / types / groupes de configuration, accès (utilisateurs, sécurité, connexion unique, audit : SPEC § 452), interface (fuseau, langue, adresses, apparence), export / import ; mêmes noms et même ordre dans les onglets et les cartes. En bas, « Ailleurs dans mirador » : les réglages rangés avec ce qu'ils concernent (configuration et mises à jour des agents dans Machines, silences dans Alertes, éléments et étiquettes) |
| Configuration des agents | onglet de Machines : par défaut → groupe → machine |
| Mises à jour système | onglet de Machines : paquets en attente (apt, dnf, zypper), relevés par les agents ; vue par machine ou par paquet, « En attente depuis », commande à copier (mirador n'installe rien) ; pastille orange = machines avec des mises à jour de sécurité (SPEC § 233) |
| Inventaire | onglet de Machines : fabricant, modèle, type, BIOS, système, processeur et mise à l'heure (NTP, serveur utilisé, SPEC § 426) de chaque machine, recherche, export CSV ; garantie et fin de support, module désactivable (SPEC § 280) ([aide](aide.md#inventaire)) |
| Disques, Taille des VM, Échéances | onglets de Machines › Inventaire : santé de tous les disques, commandes `smartctl` à copier (SPEC § 491, [aide](aide.md#disques)) ; VM trop grandes ou trop petites (SPEC § 492, [aide](aide.md#taille-des-vm)) ; dates de fin de tout le parc (SPEC § 494, [aide](aide.md#echeances)) |
| Comparer, Hors du site, Carnet d'interventions | onglet de Machines › Inventaire : deux machines côte à côte (SPEC § 499, [aide](aide.md#comparer)) ; onglet de Sauvegardes : ce qui n'a pas de copie ailleurs (SPEC § 497, [aide](aide.md#hors-site)) ; page d'une machine › Activité : ce que vous avez fait dessus (SPEC § 498, [aide](aide.md#carnet)) |
| Contrats et licences, Si elle s'arrête, Reprise | bas de la page Échéances : ce que vous écrivez à la main, avec une alerte avant la date (SPEC § 500, [aide](aide.md#echeances)) ; bouton de la page d'une machine : ce qui tombe avec elle (SPEC § 501, [aide](aide.md#si-elle-s-arrete)) ; onglet de Machines › Inventaire, administrateurs : dans quel ordre tout rallumer, à télécharger d'avance (SPEC § 502, [aide](aide.md#dossier-de-reprise)) |
| Place à récupérer | onglet de Conteneurs : images et volumes Docker sans conteneur, cache de construction, commandes à copier (SPEC § 496, [aide](aide.md#place-docker)) |
| Connexion Internet, Rapport du mois | onglet de Sondes : pertes et mauvaises heures par site (SPEC § 493, [aide](aide.md#connexion-internet)) ; Alertes › Historique : le mois du parc, à imprimer (SPEC § 495, [aide](aide.md#rapport-du-mois)) |
| Utilisateurs, Sécurité, Audit | Réglages › Accès (SPEC § 452) : comptes, sessions, verrouillage, liste d'adresses, journal d'audit (compte « lecture » : boîtes, adresses IP et comptes venus des pages réservées aux administrateurs masqués par « ••• ») |
| Santé de mirador | ce qui fait tourner mirador : serveur, collecteurs, agents, et ce que le serveur va chercher dehors ; « à regarder » seulement si une panne dure (SPEC § 270, 335, 414 et 421) |

**Choisir des machines** (SPEC § 216) : partout le même sélecteur
(silences, maintenances, dépendances, Sites et groupes, Machines exclues,
Adresses SSH connues, Nouvelle règle). Taper une partie du nom, filtrer
par site ou groupe, cocher ; « Tout cocher » prend les résultats affichés
(50 au plus) ; « + tout le site X » / « + tout le groupe Y » prend le site
ou le groupe entier. Les machines choisies sont des cases cochées :
décocher pour retirer. Sans script, coller les noms dans le champ prévu.
**Modifier** existe aussi pour les destinataires par site ou groupe, les
adresses SSH connues et les recherches de logs enregistrées (✎).
Inhibitions : « quand cette alerte est en cours, taire … sur la même
machine », sans PromQL, avec un aperçu.

Couleurs et formes : dans **Mon compte**, la case « Couleurs et formes »
ajoute un signe aux couleurs d'état (✓ bon, ▲ attention, ✕ erreur, ● info),
utile si l'on distingue mal le rouge du vert. Retenue dans le compte.
Toutes les couleurs de texte ont un contraste d'au moins 4,5:1, en clair
comme en sombre.

Thème : **Jour / Nuit / Auto** en bas du menu (Auto suit l'ordinateur ou le
téléphone). Le choix est retenu dans le compte de chaque utilisateur ; le
thème de Réglages › Interface sert aux comptes qui n'ont rien choisi.

Aides : **Avec aides / Sans aides**, juste au-dessus (retenu dans le compte).
« Sans aides » masque les aides sous les champs ; les avertissements restent.
Le détail des aides est dans [`aide.md`](aide.md) (liens « En savoir plus »).

## 7. Olvid depuis l'interface

1. Réglages › Notifications › Olvid › **assistant d'installation**
   (docs/olvid.md § 0) : lancer le daemon (profil `olvid` du compose), coller
   sa clé admin ; mirador crée le bot et active Olvid. L'onglet « Olvid »
   n'apparaît qu'une fois Olvid activé.
2. Réglages › Olvid : dans l'application Olvid du téléphone, *ajouter un
   contact* et scanner le QR code du bot.
3. La demande apparaît dans « Invitations en cours » : **Accepter**, puis
   échanger les codes à 4 chiffres (celui affiché ici, à saisir sur le
   téléphone ; celui du téléphone, à saisir ici).
4. Choisir la discussion qui reçoit les alertes (code 2FA), puis « Tester
   Olvid » dans Réglages › Notifications.

## 8. GéoIP

- Automatique : le serveur télécharge la base DB-IP chaque mois (premier
  essai 5 min après le démarrage). Il doit pouvoir joindre
  `https://download.db-ip.com` en sortie.
- État et désactivation : Réglages › Fonctions.

## 9. Modifier les tableaux (admins)

- **Tableaux** › « Gérer les tableaux » : créer, dupliquer, exporter (JSON),
  importer (export Grafana ou tableau mirador), supprimer (code 2FA).
- Les 6 tableaux **fournis** sont proposés (en bas de la page Tableaux) :
  « Aperçu » puis « Installer ». Une fois installés, ils se modifient et se
  suppriment comme les autres ; « Rétablir l'original » remet la version
  livrée ; un tableau fourni supprimé est de nouveau proposé.
- Dans un tableau, « Modifier ce tableau » :
  - **glisser-déposer** les panneaux (d'une rangée à l'autre aussi) et les
    rangées par leur poignée ⠿ ; enregistré au lâcher ;
  - **largeur** de chaque panneau : auto, ¼, ⅓, ½, ⅔, ¾, pleine ;
  - rangées : ajouter, renommer, replier, supprimer ;
  - requêtes : **requête toute faite** (liste par thème, dont les
    températures), **assistant sans PromQL** (métrique, calcul, regroupement,
    filtre), et sous chaque requête une **vérification en direct** (erreur,
    explication en français, étiquettes cliquables pour la légende, unité
    proposée) ;
  - panneau : type (courbe, chiffre, barres, tableau), requêtes PromQL,
    unité, seuils de couleur, textes à la place des valeurs, colonnes ;
    bouton **Aperçu** avant d'enregistrer ;
  - propriétés : titre, description, période, filtres.
- Toute modification est vérifiée (langage PromQL restreint) et écrite dans
  l'audit. Deux onglets ouverts : la seconde modification est refusée
  (« le tableau a changé entre-temps »).
- Sur téléphone, le glisser-déposer n'est pas garanti : utiliser un
  ordinateur pour la disposition.

## 10. Choisir ce qui est surveillé sur chaque machine

Sur la page d'une machine, bloc « À surveiller sur cette machine »
(SPEC § 19).

- **Détecté, à valider** : ce que l'agent a trouvé et qui n'est pas encore
  surveillé (ventilateurs, pools ZFS, RAID logiciel, nouveaux services).
  Choisir « Surveiller », « Ignorer » ou laisser « Plus tard ».
- **Surveillé** : ce que la machine envoie. Un point rouge signale un
  problème. « Retirer » arrête l'envoi (et donc les alertes liées) ;
  l'historique reste.
- **Ignoré ou absent** : « Rétablir » remet la valeur par défaut.
- Taper le **code 2FA**, puis « Enregistrer les choix » (ou « Tout
  surveiller » / « Tout ignorer »). La machine applique le choix à sa
  prochaine demande (5 min au plus) ; l'agent redémarre seul.
- « Appliquer à : tout le groupe » enregistre le choix pour toutes les
  machines du groupe de configuration. Les services restent par machine.
- **Services systemd** : par défaut, tous les services démarrés au boot sont
  suivis automatiquement. Avec « Nouveaux services : me les proposer avant
  de les surveiller », ceux suivis aujourd'hui le restent, et chaque nouveau
  service apparaît dans « à valider ».
- Un agent trop ancien affiche un message : les réglages nouveaux sont
  grisés jusqu'à sa mise à jour ; le reste fonctionne.
- Retirer « Disques SMART », « Pare-feu » ou « Certificats » arrête l'envoi,
  pas l'assistant root de la machine. Pour l'arrêter aussi : `MIRADOR_SMART=non`
  (ou `MIRADOR_PAREFEU=non`) dans `/etc/mirador-agent/agent.conf`.
- **Élément par élément** (SPEC § 21, agent récent) :
  - « Système : disques, interfaces, montages » : garder ou retirer un
    disque, une interface réseau ou un point de montage précis ;
    « Rétablir » le remet ;
  - « Certificats » : la liste des certificats trouvés, avec les jours
    restants ; garder ou retirer chacun. « Ajouter des chemins » : un par
    ligne, par exemple `/etc/nginx/ssl/*.crt`. Règles : sous `/etc`,
    `/opt`, `/srv`, `/var/lib` ou `/usr/local`, nom en `.pem`, `.crt`,
    `.cer` ou `.cert`, jamais une clé privée, 3 jokers au plus, 20 chemins.
    Lu au prochain passage de l'assistant root (15 min au plus) ;
  - une machine peut refuser les chemins venus de l'interface :
    `MIRADOR_CERTIFICATS_DISTANTS=non` dans son fichier local.
- **Signal « à valider »** : compteur orange sur « Machines » dans le menu
  (nombre de machines concernées), colonne « À valider » dans la liste des
  machines et la vue d'ensemble, pastille à côté du nom de la machine.

Vue d'ensemble :

- un clic sur « Machine », « État », « CPU », « Mémoire », « Disque »,
  « Alertes », « À valider » ou « Vu » trie ; un deuxième inverse ; un
  troisième revient à l'ordre par gravité ;
- « Afficher » ne garde que les machines à regarder (critique, muette ou
  avertissement), une seule gravité, ou celles qui ont des éléments à
  valider ;
- « Filtre » cherche dans le nom, le site, le type et le groupe ;
- « Colonnes » masque des colonnes ; tri et colonnes sont retenus dans le
  navigateur.

## 11. Codes de secours et passkeys (« Mon compte »)

SPEC § 20.

**Codes de secours** (téléphone de la 2FA perdu) :

- « Mon compte » › « Codes de secours » › code 2FA › « Créer 10 nouveaux
  codes ». Ils ne sont affichés **qu'une fois** : les ranger dans le
  gestionnaire de mots de passe ou sur papier.
- À la connexion, après le mot de passe : « Téléphone perdu ? Utiliser un
  code de secours ». Un code ne sert qu'une fois.
- Une fois connecté : « Double authentification » › « Téléphone perdu » pour
  préparer une nouvelle 2FA avec un autre code de secours.
- Chaque usage envoie un message sur le canal de notification.
- Plus de code, plus de téléphone : `utilisateur-secours NOM` sur le serveur
  (`docs/administration-serveur.md`).

**Passkeys** :

- « Mon compte » › « Passkeys » › nom + code 2FA › « Continuer », puis
  « Créer la passkey sur cet appareil ».
- À la connexion, deux façons :
  - mot de passe, puis « Utiliser une passkey » à la place du code ;
  - « Se connecter avec une passkey », sans mot de passe : l'appareil
    demande alors son code PIN, l'empreinte ou le visage.
- Pour interdire la passkey seule : « Sécurité » › décocher « Autoriser la
  connexion par passkey seule ».
- Il faut ouvrir l'interface par son **nom de domaine en HTTPS** (pas par
  une adresse IP). nginx doit transmettre l'en-tête `Host` (déjà le cas avec
  la configuration du § 2).
- Une passkey ne marche que sous le domaine où elle a été créée : si le
  domaine de l'interface change, il faut la recréer.
- Le code 2FA reste demandé pour les actions sensibles.

## 12. Raccourcis et lien du token à la machine

- **Ctrl+K** (ou « Aller à… » dans le menu) : aller à une machine, un
  tableau ou une page en tapant quelques lettres.
- **Filtre des courbes** : sur un graphique de 6 courbes ou plus, le champ
  « Filtrer les courbes… » ne garde que celles dont le nom contient le texte.
- **Lier le token à la machine** (page de la machine › « Modifier la
  machine ») : le token est alors refusé s'il est copié sur une autre
  machine. À délier avant de réinstaller ou de cloner la machine, ou de
  revenir à un agent plus ancien. Si une machine liée devient muette après
  une réinstallation : « Délier », attendre une minute, « Lier ».


## 13. Sur téléphone, et comme application

Installer mirador sur l'écran d'accueil (rien à installer sur le serveur) :

- **iPhone / iPad** (Safari) : Partager › « Sur l'écran d'accueil ».
- **Android** (Chrome) : menu ⋮ › « Installer l'application ».

Un appui long sur l'icône propose Alertes, Machines et Logs (Android).

Sur téléphone :

- barre en bas : Accueil, Alertes, Machines, Logs, et « Plus » pour tout le
  menu ; la loupe en haut ouvre « Aller à… » ;
- les tableaux deviennent des cartes ; sur la page d'une machine, seule la
  première section est ouverte à la première visite (ce que l'on ouvre est
  retenu) ;
- toucher une courbe affiche les valeurs à cet instant ; la période se
  choisit avec les boutons 1 h, 6 h, 24 h… ; les exports PNG et CSV restent
  sur grand écran.

Connexion :

- la **passkey** est proposée en premier (un geste) ;
- un lien reçu par Telegram ou e-mail ouvre directement la bonne page ; si
  la session est finie, on y arrive après la connexion.

Les sessions restent courtes (30 min sans activité par défaut, Réglages ›
Sécurité). Il n'y a pas de mode hors ligne.

### Notifications et pastille de l'icône

1. Un administrateur active le canal dans Réglages › Notifications ›
   **Application** (case « Recevoir aussi les alertes en notification sur
   les appareils, en plus de Telegram » cochée : les appareils reçoivent
   aussi ce que Telegram reçoit).
2. Chacun, sur son téléphone : « Mon compte » › **Notifications sur cet
   appareil** › Activer, puis « Envoyer une notification d'essai ».

Sur iPhone : seulement depuis l'application installée sur l'écran
d'accueil. Toucher une notification ouvre l'alerte. Détail, pare-feu et
dépannage : `docs/aide.md` (« Notifications : application »).

## 14. Connexion unique (OpenID Connect)

Keycloak, Authentik, Entra ID, Google, Okta… remplacent le mot de passe.
Tout se règle dans **Réglages › Connexion unique** (code 2FA demandé).

1. Chez le fournisseur : créer un client « confidentiel » (code
   d'autorisation), avec l'**adresse de retour** affichée par la page
   (`https://VOTRE-CONSOLE/login/oidc/callback`).
2. Dans mirador : adresse du fournisseur (émetteur, ex.
   `https://idp.exemple.fr/realms/maison`), identifiant et secret du
   client, cocher « Activer ». L'adresse de l'interface se saisit une seule
   fois, dans Réglages › Interface (SPEC § 452) : la changer demande le code
   2FA et change l'adresse de retour à déclarer.
3. Un bouton apparaît sur la page de connexion.

Comptes :
- **Nom du compte** = revendication `preferred_username` (réglable). Une
  adresse e-mail n'est acceptée que du domaine indiqué ; le nom est la
  partie avant « @ ».
- Chaque compte est **lié à une identité** du fournisseur à la première
  connexion ; une autre identité ne peut plus l'ouvrir. Retirer le lien :
  Utilisateurs › Modifier › « Retirer le lien SSO ».
- **Compte repris en main** (`utilisateur-secours`, 2FA effacée, ou mot de
  passe changé avec la case « effacer aussi les passkeys et codes ») : le lien
  est retiré et cette identité ne revient pas toute seule. La personne se
  connecte par mot de passe, puis la lie de nouveau depuis « Mon compte ».
- **Compte existant** : chacun le lie depuis **Mon compte › Lier mon
  compte** (après une connexion par mot de passe). Option : lier tout seul
  un compte « lecture » du même nom. Jamais un compte admin tout seul.
- **Nouveau compte** (option « Créer le compte ») : rôle « lecture », ou
  « admin » si la personne est dans le **groupe des administrateurs**.
- **Groupe requis** (option) : seuls ses membres entrent.
- **2FA** : toujours celle de mirador pour les admins (actions sensibles) ;
  pour les comptes « lecture », seulement si l'option est cochée (sinon,
  activer la double authentification chez le fournisseur).
- La connexion par mot de passe reste possible (secours si le fournisseur
  est en panne).
