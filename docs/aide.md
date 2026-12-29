# Aide détaillée de l'interface

Les aides de l'interface tiennent en une ligne (SPEC § 26). Le détail est
ici : chaque lien « En savoir plus › » de l'interface pointe vers une
section de cette page.

<a id="securite-mode-admin"></a>
## Sécurité : mode administration

- Après un code 2FA juste, le code n'est plus demandé pendant la durée
  réglée (1 min à 1 h, défaut 10 min).
- `0` désactive le mode : le code est demandé à chaque action sensible.
- La sécurité des comptes (mots de passe, 2FA, passkeys, utilisateurs)
  demande **toujours** le code, même en mode administration.
- Demandent aussi **toujours** le code : « Fermer toutes les autres »
  sessions et l'ajout à la main d'une adresse SSH connue.
- Il s'ouvre aussi à la connexion (le second facteur vient d'être donné).
- Un bandeau en haut de page indique l'heure de fin ; « Quitter » le coupe
  tout de suite.

<a id="securite-adresses"></a>
## Sécurité : adresses autorisées

- Vide = toutes les adresses. Sinon : adresses ou préfixes séparés par des
  virgules (ex. `192.168.1.0/24, 2001:db8::/32`).
- Un changement doit être **confirmé dans les 2 minutes** (bandeau en haut
  de page), sinon l'ancienne liste revient : on ne peut pas s'enfermer
  dehors par erreur.

<a id="conservation-plafonds"></a>
## Menu de gauche

- **Toujours visibles** : Vue d'ensemble, Alertes, Logs, Cybersécurité.
- **Groupes à déplier** : Infrastructure, Réseau, Analyse, Configuration. Un clic sur la ligne ouvre ou ferme ; le choix est
  gardé dans ce navigateur. Le groupe de la page en cours s'ouvre seul.
- **Pastille d'un groupe fermé** : total des compteurs de ses pages (détail au survol).
- **« Modifier le menu »** : changer l'ordre dans un groupe, masquer une page. « Par défaut » remet l'ordre d'origine.

## Conservation des données

- Durées : `7d`, `30d`, `720h`, `1y`…
- Plafond atteint : les données les plus anciennes partent en premier
  (blocs ou fichiers entiers, par une tâche de fond).
- Journal d'audit et historique des alertes : dans la base, purgés une
  fois par jour, sans plafond de taille (quelques Mio par an).
- Une seule durée par type de données : une durée par groupe, par machine
  ou par type de log n'est pas possible avec les moteurs de stockage
  actuels (une rétention par base, SPEC § 18.6).
- **Bases** : la place des lignes supprimées est rendue au disque la nuit, à 4 h (fuseau des sauvegardes), quand un quart de la base est
  vide. Une fois par semaine au plus ; les pages peuvent attendre quelques secondes.
- **Messagerie** (administrateurs) : la trace des messages se garde de 1 à 30 jours, serveur par serveur. C'est le
  même réglage que sur la page Messagerie. Le baisser supprime les plus anciens dans l'heure, sans annulation (confirmation et
  code 2FA demandés). « Valeurs par défaut » n'y touche pas.

<a id="place-disque"></a>
## Ce qui remplit les disques

- **Où** : page d'une machine, onglet Système. Le bouton « Ce qui remplit le disque » y mène depuis une alerte de disque plein.
- **Quand** : une lecture par nuit, entre 2 h et 5 h (heure de la machine). Relu plus tôt, toutes les 2 h au plus, si le disque prend
  d'un coup au moins 1 Go et 5 % de sa taille.
- **Première fois** : environ une demi-heure après la mise à jour de l'agent. « Depuis hier » se remplit le lendemain.
- **Montré** : dossiers et fichiers d'au moins 100 Mo et 1 % de la place prise, cinq niveaux de dossiers au plus.
- **Vie privée** : dans `/home`, un seul niveau sous le dossier de chaque personne, et aucun nom de fichier. Ailleurs, un fichier
  n'est nommé que s'il est technique (log, archive, base, disque de VM…). Aucun contenu n'est lu.
- **Pas lus** : partages réseau, disques en mémoire. Linux seulement.
- **« Pris sans qu'on les retrouve »** : souvent un log supprimé qu'un programme garde ouvert. `sudo lsof +L1` donne son nom.
- **Lecture arrêtée en route** : pas de nouvel essai avant la nuit suivante.
- **Couper** : `MIRADOR_PLACE_DISQUE=non` dans `/etc/mirador-agent/agent.conf`.

<a id="installation-agent"></a>
## Disque du serveur mirador plein

- Les agents gardent leurs mesures et les renvoient dès qu'il y a de la place. Rien à redémarrer.
- La page de connexion est refusée : mirador doit noter le code 2FA utilisé. Une page déjà ouverte marche encore.
- Libérer de la place sur la machine (vieilles images Docker, journaux), puis raccourcir la conservation des
  données dans Réglages.

## Installer un agent

- Adresse utilisée par le script : celle d'**ingestion** (vhost des
  agents, réglée dans Réglages › Interface), pas celle de l'interface.
- Le script télécharge le binaire de l'agent (amd64 ou arm64, détecté) avec
  le jeton et vérifie son empreinte.
- Le jeton ne sert qu'une fois et expire. Passé par la variable
  `MIRADOR_JETON`, il n'apparaît pas dans la liste des processus ; l'espace
  en début de ligne le garde hors de l'historique bash.
- La machine doit être autorisée dans le vhost d'ingestion (nginx).
- Sans curl : `wget -O mirador-agent-install.sh …`. Hors ligne :
  `--binaire FICHIER`.
- Mises à jour automatiques : option `--auto-update` (gardée sur la
  machine) ; sans elle, relancer le script pour changer de version.
- Métriques et logs se règlent ensuite par machine, par groupe ou pour
  toutes : Machines › Configuration des agents (« Métriques de la
  machine », « Logs du journal », « Logs Docker »).

<a id="machines-en-attente"></a>
## Machines : les problèmes

- **Un problème** : machine muette, alerte en cours, disque bientôt plein, ou mise à jour de l'agent en échec. Même nombre dans la case
  « À regarder », le filtre « Problèmes » et à côté de chaque site.
- **Lequel** : écrit sur la machine. Un clic sur une alerte l'ouvre.
- **« À mettre à jour »** : paquets de sécurité à installer, comptés à part.
- **« À valider »** (le chiffre orange du menu) : machines où l'agent a trouvé quelque chose de nouveau à surveiller. Ce n'est pas une panne.

## Machines en attente d'approbation

- Une ligne par machine, la plus ancienne demande d'abord. Nom, site, type
  et groupe se corrigent sur la ligne avant **Approuver**.
- Approuver donne un jeton à la machine : toujours **une par une**.
- Au-delà de 5 demandes : lien « Voir les N autres ».
- Deux pastilles orange, de simples **indices** (rien n'est bloqué) :
  - **nom à changer ?** : le nom vient de la machine et il est trop
    courant (`debian`, `ubuntu`, `localhost`, `raspberrypi`, `pve`,
    `vps-…`, `ip-…`…). Une alerte « debian ne répond plus » ne dirait pas
    de quelle machine il s'agit, et un second `debian` serait refusé.
  - **adresse inconnue** : aucune machine approuvée n'a été vue sur ce
    réseau (même /24 en IPv4, même /64 en IPv6). Normal pour un nouvel
    hébergeur ; si vous n'attendiez pas de machine, refusez (le jeton a
    peut-être fuité). Rien n'est signalé pour la toute première machine.

<a id="cle-publique"></a>
## Mises à jour : clé publique de signature

- Clé **publique** affichée par `mirador-release cle` sur ton poste ; la
  clé privée n'en sort jamais.
- Le script d'installation la récupère sur le serveur et l'écrit sur la
  machine dans un fichier root (`/etc/mirador-agent/cles-publiques.txt`)
  que l'agent ne peut pas modifier.
- La changer dans l'interface ne touche **pas** les machines déjà
  installées : pour elles, relancer le script avec `--cle-publique`.
- Deux clés au plus : l'actuelle et la suivante (pour changer de clé).

<a id="collecte-machine"></a>
## Machine : ce qui est relevé

- Processeur et mémoire sont toujours envoyés avec « Système ».
- Jamais listés : disques virtuels (loop, ram, dm-…), interfaces internes
  (docker, veth, lo…) et montages système. Réglage : Machines ›
  Configuration des agents.
- Les choix partent dans la configuration typée de l'agent, appliquée à sa
  prochaine demande (5 min au plus) ; aucune commande n'est envoyée.
- « Retirer » arrête l'envoi et donc les alertes liées ; l'historique reste.
  Chaque changement est inscrit dans le journal d'audit.
- **Intervalle de collecte** : 10 s à 1 min (30 s par défaut). Au-delà,
  les courbes et les alertes se trompent : un ancien réglage plus long
  est ramené à 1 min. « Agent muet » attend deux relevés manqués (1 min
  au moins) avant d'alerter.

<a id="certificats-agent"></a>
## Machine : certificats surveillés

- Toujours cherchés (fichiers locaux de la machine) :
  `/etc/letsencrypt/live/*/cert.pem`, `/etc/ssl/local/*.crt`,
  `/etc/ssl/local/*.pem`, `/etc/pve/local/pveproxy-ssl.pem`,
  `/etc/proxmox-backup/proxy.pem`.
- Chemins ajoutés : sous `/etc`, `/opt`, `/srv`, `/var/lib` ou
  `/usr/local` ; nom en `.pem`, `.crt`, `.cer` ou `.cert` ; jamais une clé
  privée ; 3 jokers `*` au plus ; 20 chemins.
- Lus au prochain passage de l'assistant root (15 min au plus).
- Une machine peut refuser ces chemins avec
  `MIRADOR_CERTIFICATS_DISTANTS=non` dans son fichier local.

<a id="notes-machine"></a>
## Machine : notes

- Texte libre (rôle, emplacement, contact, où trouver la clé du local…),
  4 000 caractères au plus. Montrées au-dessus des onglets de la machine
  et sur la page d'une alerte de cette machine. Vides : champ dans
  l'onglet Réglages (administrateurs).
- **Pas de mot de passe ici** : les notes sont lisibles par tous les
  comptes qui voient la machine, et copiées dans les sauvegardes et
  l'export de la configuration.
- Le journal d'audit note qui les a changées, pas leur texte.

<a id="inventaire"></a>
## Machine : inventaire

- Lu par l'agent (0.19 ou plus) une fois par heure, sans rien lancer :
  fabricant, modèle, type de châssis, carte mère et BIOS (`/sys/class/dmi`),
  système (`/etc/os-release`), modèle du processeur (`/proc/cpuinfo`).
  Pas de numéro de série.
- Valeurs vides ou de remplissage (« To Be Filled By O.E.M. ») retirées.
  Une VM affiche ce que son hyperviseur annonce (« QEMU », « VMware »…).
- Page **Machines › Inventaire** : tout le parc, recherche (modèle,
  système, BIOS, serveur de temps…), [mise à l'heure](#heure) de chaque
  machine, export CSV.
- **Windows** : les mêmes informations, lues dans le registre (agent 0.40 ou plus).
- **Garantie et fin de support** (fiche machine, onglet Système) : la fin de
  support est trouvée d'après le système (Debian, Ubuntu, Red Hat et
  dérivés, Proxmox, Windows…) ; une date saisie passe devant. La garantie se
  saisit à la main. Pour tout couper : Réglages › Fonctions.

<a id="failles-cve"></a>
## Mises à jour : failles corrigées (CVE)

- Pour chaque mise à jour de sécurité en attente (Debian et Ubuntu), la
  liste des failles qu'elle corrige et leur gravité, dans le bloc Paquets
  de la machine. Lien vers la fiche Debian ou Ubuntu de chaque CVE.
- **Désactivé par défaut** : Réglages › Fonctions › « Failles corrigées
  par les mises à jour (CVE) ». Activé, le serveur envoie à `api.osv.dev` le nom
  et la version des paquets à mettre à jour, et la distribution ; jamais
  le nom ni l'adresse d'une machine. Décocher supprime tout ce qui a été lu.
- Une mise à jour est vérifiée une fois par jour ; la première liste
  arrive dans l'heure. Le noyau Linux corrige souvent des centaines de
  failles : sa gravité se complète sur plusieurs heures.
- Gravité : priorité d'Ubuntu, sinon note CVSS 3, sinon urgence de
  Debian ; « gravité inconnue » si rien n'est encore évalué.
- **Déjà exploitée** : la faille est dans la liste publique de la CISA (failles
  réellement utilisées par des attaquants), téléchargée une fois par jour ; rien
  n'est envoyé. Alerte « FailleExploiteeACorriger » : à installer en premier.
- Le serveur doit pouvoir joindre `https://api.osv.dev` et
  `https://www.cisa.gov` en sortie.
  Indicatif : la mise à jour reste à faire.

<a id="mailcow"></a>
<a id="messagerie"></a>
## Messagerie (mailcow, Stalwart)

- **Un ou plusieurs serveurs** (cinq au plus) : Messagerie › Réglages › « Ajouter un autre serveur ». Le choix du
  serveur est en haut de la page.
- **mailcow** : Système › Configuration › Accès › API, bloc « Accès en lecture seule ». Écrire l'adresse IP
  publique du serveur mirador dans les IP autorisées, activer, copier la clé dans mirador.
- **Stalwart** : deux commandes à copier depuis la page de réglages, l'une pour la clé, l'autre pour recevoir ses
  événements. Votre serveur web doit laisser passer `/hook/` depuis Stalwart. Il ne garde pas d'historique : les
  messages arrivent à partir de ce moment.
- **Clé refusée** : clé bien copiée ? Adresse du serveur mirador autorisée (IPv4 et IPv6 si le serveur a les deux) ?
- **Messages en double ou sans sujet (mailcow)** : ils n'ont pas de Message-ID. Dans mailcow,
  `always_add_missing_headers = yes` dans `data/conf/postfix/extra.cf`, puis redémarrer Postfix.
- **Un message, quatre onglets** : Résumé (ce qui s'est passé, dans l'ordre), Journal, Antispam (chaque règle, ce
  qu'elle a compté et pourquoi), Sécurité (SPF, DKIM, DMARC, pays, listes noires, essais ratés depuis cette adresse).
- **« Suite inconnue »** : passé par l'antispam, puis plus rien depuis une heure. Le plus souvent, un mail d'avant la
  première lecture : mailcow n'avait déjà plus ses lignes de journal.
- **La liste se met à jour seule** toutes les 15 secondes. Un mail de mailcow apparaît en 30 secondes au plus quand la
  page est ouverte ; mirador lit une fois par minute le reste du temps.
- **Gardé** : adresses, sujet (mailcow, facultatif), taille, score, réponses ; 7 jours, 30 au plus. Lignes de
  journal et détail de l'antispam : 7 jours. Jamais le contenu.
- **Actions** : éteintes au départ. Pour libérer un message, relancer la file, bloquer une adresse ou couper
  l'envoi d'une boîte : Réglages › Actions, avec une clé d'écriture. Celle de mailcow donne presque tous les
  droits : ne l'allumer que si besoin. Un code 2FA à chaque fois, tout est noté dans l'audit.
- **Boîte piratée** (mailcow) : « Couper l'envoi » ne bloque que son mot de passe principal. Retirer aussi ses mots
  de passe d'application dans mailcow : ils ont leurs propres droits.
- **IMAP, POP3, SMTP, Sieve** sous une boîte mailcow : point vert, ouvert ; barré, fermé pour le mot de passe
  principal. « TLS exigé » : un échange sans chiffrement est refusé.
- **Mot de passe peut-être volé** : plusieurs essais ratés, puis une ouverture réussie depuis un réseau jamais vu.
  Demander à la personne ; sinon changer le mot de passe et vérifier ses règles de transfert.
- **Rapports DMARC et TLS** : créer une boîte qui ne sert qu'à ça, l'écrire dans le DNS (`rua=mailto:…`), puis
  Rapports › « Lire une boîte mail ». Elle est ouverte en lecture seule. Ou envoyer les fichiers à la main.
  Boîte réglée : « À faire » donne, pour chaque domaine, la ligne DNS qui manque, avec votre adresse. Boîte sur un autre
  domaine : il faut aussi une ligne d'accord chez lui (`DOMAINE._report._dmarc.…`), sinon rien n'arrive. Premier rapport :
  un à deux jours après.
- **« Ne plus compter »** (Rapports) : pour une liste de diffusion ou un transfert connus, que vous ne pouvez pas
  corriger. L'adresse reste visible à part. Elle n'est pas autorisée pour autant : avec « quarantine » ou « reject »,
  ses messages qui échouent sont mis de côté ou refusés.
- **Vu d'Internet** (onglet État) : nom inverse de vos adresses, et certificat servi par les ports 25, 465, 587 et 993. Lu une
  fois par jour. Tout de suite : page Domaines, « Relire maintenant ».
- **Nom inverse (PTR)** : se règle chez l'hébergeur de l'adresse, pas dans votre DNS. Sans lui, Gmail et d'autres refusent
  vos mails. En IPv6 aussi.
- **Certificat déjà renouvelé, mais l'ancien est encore servi** : relancer Postfix et Dovecot.
- **« Pas de réponse » sur le port 25** : souvent fermé en sortie chez l'hébergeur de mirador. Pas une panne, pas d'alerte.
- **Règles de tri** : sur la page d'un message, « transféré à », « jeté », « refusé », « réponse d'absence ». Lu dans les
  journaux de Dovecot, gardés 7 jours. Un transfert que la personne ne connaît pas : boîte peut-être piratée.
- **Graphiques** : messages, indésirables et refusés, mots de passe refusés, délai de livraison, file d'attente, boîtes les
  plus pleines, principaux correspondants. Sur 24 heures, 7 ou 30 jours. Les refus faits avant l'analyse antispam n'y sont pas.
  Sous « Mots de passe refusés » : les cinq adresses les plus insistantes, avec « Bloquer ».
- **Bloquer plusieurs adresses** : onglet Protection, cocher les lignes, puis « Bloquer dans mailcow ». Vos adresses
  n'ont pas de case : « à vous ». Si l'une des adresses choisies est à vous, rien n'est bloqué.
- **Portée du blocage** : il est fait par mailcow ou Stalwart, pour ce serveur de messagerie seulement, sans date de fin. Vos autres machines ne
  bloquent pas l'adresse.
- **Pays** : drapeau devant l'adresse, si « Pays des adresses (GéoIP) » est allumé (Réglages › Fonctions).
- **Boîtes les plus visées** (Protection) : les dix premières sur 7 jours, avec le nombre d'adresses IP. « N'existe pas » : ni boîte ni
  alias (mailcow), l'inconnu devine des noms. Une seule adresse IP : souvent un appareil resté avec l'ancien mot de passe.
- **« Bloquer dans mirador »** (Protection, « Mots de passe refusés ») : met les adresses cochées dans la liste de blocage, lue par
  vos pare-feu et vos VPS. 7 jours, puis 30 et 90 si elles reviennent. Pas besoin de la clé d'écriture de mailcow, mais la liste
  doit être allumée (Flux bloqués › Liste de blocage). Pour débloquer : même page.
- **« Réseau d'un utilisateur »** : une boîte a déjà été ouverte avec succès depuis ce réseau (/24, ou /64 en IPv6). mirador refuse alors de
  bloquer l'adresse partout. Il faut une semaine de connexions vues avant le premier blocage. Un utilisateur jamais vu, en
  voyage par exemple, reste possible : regarder l'hébergeur et les boîtes visées avant de bloquer.
- **Transferts vers l'extérieur** (Protection, mailcow) : chaque règle de tri qui envoie les mails d'une boîte dehors.
  Première semaine : mirador apprend, sans alerte. Ensuite, il prévient à chaque adresse jamais vue. Une redirection faite par un
  alias de mailcow n'est pas une règle de tri : elle n'apparaît pas ici.
- **Adresses qui envoient vos mails** (État) : celles à vous que les rapports DMARC ont vues. Leur nom inverse est vérifié aussi.
  Il faut des rapports DMARC.
- **Réglage automatique des logiciels** (État) : `autoconfig` et `autodiscover` de chaque domaine, avec la ligne DNS à
  copier. Facultatif. Le certificat du serveur doit aussi contenir ces noms.
- **Quarantaine** : recherche, domaine et tri par score. « Tout cocher » ne prend que les lignes affichées.
- **Réglages de cette boîte** : fréquence (15 min à 24 h), messages par lecture, lecture au démarrage, et quoi faire
  après : rien, marquer comme lus, ou supprimer. Supprimer est définitif (code 2FA) et ne touche que les messages dont
  tous les rapports sont dans mirador.
- **« Interne »** : d'une de vos boîtes à une autre.
- **Exporter (CSV)** : les messages avec les filtres choisis, 10 000 au plus.
- **Alerte « Attaque sur la messagerie »** : 50 mots de passe refusés ou plus en une heure, et trois fois l'habitude. Une par jour au plus.
- **Alertes** : envois inhabituels, mot de passe volé, mails en attente, boîte pleine, DNS changé, mails recalés
  par DMARC, nouveau transfert vers l'extérieur, nom inverse absent, certificat bientôt expiré, serveur muet.

<a id="pages-a-jour"></a>
## Pages à jour toutes seules

- **Vue d'ensemble, Alertes, Machines, Sondes, Conteneurs, Événements, Tunnels, Tâches, Sauvegardes, écran mural** : ce qui change
  apparaît en quelques secondes. Rien à recharger.
- **Fiche d'une alerte ou d'un incident** : la garder ouverte pendant la panne. État, courbe et prise en charge suivent.
- **Fiches d'une machine, d'une sonde, d'un conteneur, d'une application** : état, alertes et valeurs suivent aussi. De même pour Applications,
  Certificats, Échéances, Disques, Consommation, Coupures et Domaines.
- Pendant une saisie, une sélection de texte ou une case cochée, rien ne bouge : la mise à jour attend.
- **Conteneurs** : processeur et mémoire chaque seconde. Bouton « En direct » : pause. Pas de bouton ? L'agent de la machine est plus ancien que 0.52.0.
- **Rien ne bouge tout seul ?** Votre proxy retient sans doute les réponses (réglage souvent nommé « buffering ») : le couper pour mirador. La page
  se recharge quand même régulièrement.

<a id="tunnels"></a>
## Tunnels (Pangolin)

- **Éteindre** sans perdre les réglages : Réglages › Fonctions, comme la messagerie. Plus rien n'est lu, aucune alerte
  ne part, la page quitte le menu.
- **Page** : menu › Réseau › Tunnels, dès qu'un serveur est réglé. Pour le premier : Réglages › Fonctions, ou Intégrations. Cinq
  serveurs au plus, une ligne par site : ouvert, coupé, version de Newt, trafic.
- **Pangolin chez vous** : dans `config.yml`, `flags: enable_integration_api: true`, puis une adresse en https vers le
  port 3003 (exemple Traefik dans la documentation de Pangolin, « Integration API »). Cette adresse n'a besoin d'être
  ouverte qu'à l'adresse IP publique du serveur mirador.
- **Clé** : dans l'organisation, « API Keys », avec le seul droit « List Sites ». mirador n'en utilise pas d'autre.
- **Adresse à saisir** : celle de l'API (`https://api.example.org`), pas celle du tableau de bord.
- **Alertes** : *TunnelCoupe* (5 min, critique) et *PangolinIllisible* (15 min). Un site jamais connecté ou à approuver
  n'alerte pas.
- **mirador est lui-même derrière ce Pangolin ?** Si le serveur entier tombe, mirador prévient toujours (il sort sans
  passer par lui), mais sa page n'est plus joignable de l'extérieur.

<a id="crowdsec"></a>
## CrowdSec

- **Page** : menu › Réseau › CrowdSec (administrateurs), dès qu'il est réglé. Pour commencer : Réglages › Fonctions, ou Intégrations.
  Remplace CrowdSec Web UI : vue d'ensemble, bannissements, alertes avec leur détail, listes blanches, exports CSV.
- **Compte**, sur le serveur CrowdSec, avec un long mot de passe à vous :

```bash
cscli machines add mirador --password 'VOTRE-MOT-DE-PASSE' -f /dev/null
```

- CrowdSec dans un conteneur : même commande après `docker exec crowdsec`. Garder `-f /dev/null` : sans lui, la commande
  écrase les identifiants du CrowdSec local. Une clé de bouncer ne suffit pas, elle ne lit pas les alertes.
- **Adresse** : celle de l'API locale (port 8080 d'habitude). Même machine en Docker : mettre les deux conteneurs sur un même
  réseau Docker, écrire `http://crowdsec:8080` et cocher « Réseau privé ». Autre machine : par le réseau local ou un VPN, avec la
  même case, ou en https. Ne pas ouvrir cette API sur Internet.
- **Plusieurs CrowdSec** : Réglages de la page › « Suivre un autre CrowdSec », dix au plus. « Tous » ou un seul, en haut de la page.
  Un CrowdSec en panne ne gêne pas les autres.
- **À jour** : lu toutes les 15 s tant que la page est ouverte, chaque minute sinon.
- **Bannir** : une adresse, un /24 ou un /64, avec le code 2FA, dans tous les CrowdSec ou un seul. Durée de la liste, ou « autre… » : `12h`, `3j`,
  `2 semaines`, d'une minute à un an. « Demander un captcha » au lieu de bannir : seulement si votre bouncer sait en montrer un. Aussi depuis la page d'une adresse IP.
  Refusé pour vos machines, votre adresse, les adresses « jamais bloquées » et les listes blanches de CrowdSec.
- **Débannir** : une ou plusieurs adresses cochées. Si elle recommence, CrowdSec la bannit de nouveau : pour l'éviter, l'ajouter
  à une liste blanche.
- **Chercher** (alertes et bannissements) : `ssh lyon` (les deux mots), `pays:FR`, `scenario=crowdsecurity/ssh-bf` (exactement), `-machine:mail`
  ou `SAUF mail`, `pays:(FR OU DE)`, `ip:203.0.113.0/24`, `date>=2026-12-24`, `evenements>50`. La liste des champs est sous « Comment chercher ».
- **Recherches enregistrées** : bouton « ★ Recherches ». Chacun les siennes, 30 au plus. Même nom : la nouvelle remplace l'ancienne.
- **Supprimer des alertes** : cases à cocher dans « Une par une », ou bouton sur la page de l'alerte. Supprimées aussi dans CrowdSec, sans retour. Refusé
  tant que l'adresse est bannie. CrowdSec ne l'accepte que depuis ses adresses de confiance, dans son `config.yaml` (puis le redémarrer) :

```yaml
api:
  server:
    trusted_ips:
      - 127.0.0.1
      - ::1
      - ADRESSE-DU-SERVEUR-MIRADOR
```

- **Mesures** : ce que CrowdSec lit, comprend et transmet. « rien compris » : ce log est lu pour rien, il manque sans doute une collection.
  « plus rien lu » : fichier déplacé, ou service arrêté. CrowdSec ne montre cette page qu'à sa propre machine ; pour l'ouvrir au réseau privé
  (jamais à Internet), dans `config.yaml` :

```yaml
prometheus:
  enabled: true
  level: full
  listen_addr: ADRESSE-PRIVÉE-DE-CETTE-MACHINE
  listen_port: 6060
```

  Puis, dans Réglages, une adresse par ligne (`http://10.0.0.5:6060/metrics`), une pour chaque machine qui lit des logs, 20 au plus en tout.
- **Listes blanches** : à lire seulement. Pour en changer, sur le serveur CrowdSec : `cscli allowlists add NOM ADRESSE`.
- **Pas montré** : les listes communautaires. Elles bloquent, mais ce sont des dizaines de milliers d'adresses.
- **Ailleurs dans mirador** : page d'une adresse IP, Cybersécurité (Attaques, Chronologie), Flux bloqués, Santé de mirador.
- **Alertes** : *CrowdsecIllisible* (15 min sans réponse), *CrowdsecSansAlerte* (plus rien depuis un jour, alors qu'il y en a
  d'habitude dix), *CrowdsecPic* (plus de 30 alertes en une heure et cinq fois la moyenne).
- **Désactiver** : onglet Réglages de la page › « Désactiver CrowdSec », ou Réglages › Fonctions. Plus rien n'est lu, la page quitte le menu, aucune
  alerte ne part. Connexion et historique restent. CrowdSec lui-même continue. Pour la remettre : Réglages › Fonctions.
- **Gardé** : 90 jours (détail : 30 jours) dans `crowdsec.db`, pas dans les sauvegardes : mirador relit ce que CrowdSec a encore.
- **Retirer CrowdSec Web UI** : quand la page de mirador vous convient, arrêter son conteneur, puis supprimer son compte.
  Son nom est dans `cscli machines list` :

```bash
cscli machines delete NOM-DU-COMPTE
```

## Domaines

- **Page** : menu › Réseau › Domaines. En haut, les chiffres, puis « À faire », rangé par domaine, du plus grave au moins grave.
  « Que faire » donne la ligne à écrire dans le DNS quand mirador la connaît (à vérifier avant de la copier). Ensuite les fins de
  domaine des 12 prochains mois (« ↻ » : renouvelé tout seul), et une ligne par nom : expiration, bureau d'enregistrement,
  certificat, serveurs DNS, mails.
- **Fiche** : cliquer sur un nom. Registre, sites et sous-domaines (vers quelle adresse et quelle machine), faux mails,
  chiffrement, autorités permises, certificats, changements, et vos notes (prix, renouvellement, qui s'en occupe ; « Modifier » pour les changer).
- **« Relire maintenant »** : relit tout de suite au lieu d'attendre le lendemain. Registres et certificats : dix minutes au
  moins entre deux lectures.
- **Domaine peut-être transféré** (alerte critique) : le bureau d'enregistrement a changé, le verrou a été retiré, un transfert
  est en cours ou le domaine est suspendu. Si ce n'est pas vous : se connecter chez le bureau d'enregistrement, refuser le
  transfert, changer le mot de passe, remettre le verrou. Le verrou n'est pas lisible pour les extensions de pays (`.fr`…).
- **Adresse d'un site changée** (avertissement) : un site mène à une adresse qui n'est à aucune de vos machines. Nouvel
  hébergeur ou CDN : « C'est voulu » dans Cybersécurité. Vos autres adresses s'écrivent dans Cybersécurité › Vu d'Internet.
- **Sous-domaine qui mène à un nom disparu** : retirer l'alias (CNAME) du DNS, quelqu'un d'autre pourrait reprendre ce nom.
- **« C'est voulu »** : dans « ⋯ », sur un point de « À faire » ; il n'est plus montré, ici et dans Cybersécurité. Le remettre :
  Cybersécurité, « points acceptés ».
- **Date d'expiration inconnue** : certaines extensions (`.eu`, `.de`, `.io`, `.be`…) ne la donnent pas. L'écrire dans les
  notes du domaine, champ « Expire le » : mêmes alertes, 30 jours puis 7 jours avant. À changer après chaque renouvellement.
- **Déménager** : Réglages › Export / import, partie « Domaines » : la liste et les notes.
- **D'où viennent les noms** : des sondes, des serveurs de messagerie, et de la liste en bas de page.
- **Serveurs DNS changés** : alerte critique. Si ce n'est pas vous, le domaine est peut-être volé : se connecter chez le
  bureau d'enregistrement, remettre les bons serveurs, changer le mot de passe, activer la double authentification.
- **Certificats à vérifier** : Réglages › Fonctions (décoché). Lit les journaux publics par
  `api.certspotter.com`, qui reçoit le nom de vos domaines. Prévient si une autorité jamais vue en crée un.
  Pas signalé : un certificat de votre autorité habituelle pour un nom déjà connu.
- **Autorités permises (CAA)** : enregistrement DNS qui dit qui a le droit de créer un certificat. Sans lui, toutes les
  autorités peuvent. La ligne à ajouter est proposée d'après votre certificat actuel. Si plusieurs autorités servent
  (sous-domaines compris), les mettre toutes : une autorité oubliée ne pourra plus renouveler.
- **DNSSEC « pas de réponse du DNS »** : le DNS du serveur refuse sans doute la question (`systemd-resolved`, réglé ainsi sur
  Ubuntu). mirador essaie alors le registre de l'extension, si le port 53 est ouvert en sortie. S'il est filtré, donner à
  mirador les DNS de l'hébergeur, dans son `docker-compose.yml`, sous `mirador-server:` :
  `dns: [192.0.2.1, 192.0.2.2]` (adresses d'exemple), puis `docker compose up -d mirador-server`. Vérifier avant qu'un
  conteneur les joint : `docker run --rm --network RESEAU alpine nslookup example.org 192.0.2.1`.

## Cybersécurité

- **Page** : menu › Cybersécurité (administrateurs), en huit onglets. « À traiter » : le plus
  grave d'abord, avec quoi faire ; filtre par sujet, ou rangé par machine.
- **Âge** : « depuis 12 j » sur chaque point. « Depuis plus de… » : déjà là quand mirador a commencé à compter.
- **Réglés depuis 30 jours** : ce qui a disparu depuis une heure et demie. Une machine muette ne règle rien.
- **Attaques** : les adresses les plus insistantes depuis hier : SSH, messagerie, connexions à mirador, attaques web, paquets
  bloqués. Moins de 5 mots de passe faux (messagerie et mirador) : une faute de frappe, pas montrée.
- **Un chiffre du tableau s'ouvre** : la fiche de l'adresse, sur la même période. Pour les blocages : quel pare-feu, quel port (ou protocole, comme ICMP), quelle règle.
  Ports gardés 7 jours, pour les 100 adresses les plus bloquées de chaque heure ; le reste est compté dans « protocole et port pas notés ». Pareil dans
  Flux bloqués, Messagerie, CrowdSec et les classements de Trafic web.
- **Carte des attaques** (en haut d'Attaques) : un rond par pays, plus grand s'il y a plus d'adresses ; l'Europe a son zoom. Deux cartes
  au choix : les adresses qui ont passé le pare-feu, ou celles qu'il a arrêtées. Depuis hier, ou sur 7 jours.
- **Un clic sur un pays** : les réseaux d'où ça vient, les machines visées, et le tableau du bas ne montre plus que ce pays.
- **Bloquer un réseau** : clic sur un pays, puis « Bloquer » à côté du réseau. Ses adresses déjà vues sont montrées, à cocher ou non ; rien
  ne part sans votre clic. Le reste du réseau n'est pas bloqué. Il faut la liste de blocage active.
- **Ports les plus visés** (côté arrêtées) : en paquets, pas en adresses. Un clic ouvre Flux bloqués sur ce port.
- **Alerte « Attaque sur SSH »** (Linux, FreeBSD) : 100 connexions ratées ou plus en une heure sur une machine, et trois fois la plus grosse heure de la semaine
  d'avant. Elle reste 24 h, puis se ferme. Rien les deux premiers jours après la mise à jour.
- **Alerte « Attaque lente sur SSH »** : 100 adresses différentes ou plus en un jour sur une machine, avec peu d'essais chacune, et trois fois
  le plus gros jour de la semaine d'avant. Elle se ferme à la fin du lendemain. Bloquer ne suffit pas : passez SSH en clé seulement.
- **Réseaux bloqués : la suite** (sous la carte) : après un blocage depuis la carte, dit dès le lendemain si ce réseau est revenu. « Plus rien » : le
  blocage a servi. « Pas bloquées » : d'autres adresses du même réseau, à bloquer aussi. « Bloquées, passent encore » : la machine citée ne lit
  sans doute pas la liste de blocage. Suivi 30 jours ; « Ne plus suivre » ne débloque rien.
- **▲ 5** : 5 adresses de plus hier qu'avant-hier. **Nouveau** : rien de ce pays les cinq jours d'avant. Absent les premiers jours (il
  faut de quoi comparer) et sur 7 jours. Jours comptés à l'heure universelle : un jour va de 1 h à 1 h en France l'hiver, de 2 h à 2 h l'été.
- **Attaques en direct** (bouton « En direct ») : au téléphone, ou à laisser sur un écran mural. Ronds : adresses passées depuis hier. Trait bleu : arrêtée au pare-feu ; trait
  orange : arrivée jusqu'à un service. Messagerie, CrowdSec et sites web : jusqu'à une minute de retard. « Masquer les adresses » si des
  visiteurs voient l'écran. Échap pour quitter. Il faut un compte administrateur ; à la fin de la session, l'écran demande de recharger la page.
- **Clés SSH** (onglet Accès) : quelle clé ouvre quelles machines. Lui donner un nom pour la reconnaître. Il faut
  l'agent et son assistant root à jour. Les fichiers choisis par `AuthorizedKeysFile` sont lus aussi. Une machine où
  d'autres clés peuvent ouvrir (programme, certificats SSH, `Match`) est dite sous le tableau.
- **Personnes** : rattacher à chacun ses comptes, ses clés, ses boîtes mail et son compte de mirador. « Noter son départ » : tout ce qui
  reste ouvert, la commande pour fermer, et un point grave jusqu'à ce que ce soit fait. mirador ne ferme rien lui-même.
  Machine muette ou assistant arrêté : l'accès reste « ouvert, pas revérifié ». Boîte mail : relue chaque heure ; fermée
  si elle est désactivée, sans connexion permise (mailcow) ou supprimée.
- **Départ prévu** : mettre son dernier jour à côté de « Noter son départ ». Un point et un message sept jours avant, puis un
  message le lendemain avec ce qui reste ouvert. Rien n'est signalé à fermer avant.
- **Ses mails** (sur sa fiche) : les copies envoyées dehors par une règle de tri (mailcow), et les autres adresses livrées dans
  sa boîte, à donner à quelqu'un d'autre.
- **Transferts de mails** (mailcow) : un point par boîte qui envoie des copies dehors, jusqu'à « C'est voulu », ou 30 jours après la
  dernière copie. Les alias qui livrent chez un autre hébergeur sont dits aussi (« dehors » dans Messagerie › Boîtes).
- **Compte de mirador sans 2FA** : signalé après une semaine. Le premier qui a le mot de passe la crée à sa place.
- **mailcow pas à jour** : pour information, à traiter dès deux mois de retard. Stalwart ne dit pas sa version.
- **Rapport du mois** : points réglés, apparus, ouverts depuis plus de 30 jours, chiffres du mois. Bouton « Imprimer »
  (ou PDF). Un mois fini ne change plus ; gardé deux ans. En petit : le mois
  d'avant (mois en cours : les mêmes jours). Un message part le 1er, avec les chiffres et le lien : Réglages ›
  Notifications, sous « Résumé de la semaine » (coché). « Envoyer maintenant » pour le voir tout de suite.
  « D'où viennent les attaques » : les cinq premiers pays et réseaux. Une adresse compte une fois par jour. Comparé au mois d'avant
  quand les deux mois ont été comptés depuis le 1er.
- **Mots de passe dans les logs** : quel programme en écrit, et de quel genre. mirador ne connaît jamais le secret :
  l'agent le masque et compte. Le point part deux jours après la dernière ligne.
- **Sauvegardes** : machines sans sauvegarde, en retard, ou avec une seule copie. Mêmes données que la page Sauvegardes.
- **Windows** : antivirus arrêté ou pas à jour, disque pas chiffré.
- **Images Docker** : Réglages › Fonctions › « Images Docker plus récentes » (décoché). mirador demande au registre, une
  fois par jour, si l'étiquette a un contenu plus récent. Pas comparé : image d'un registre privé, construite chez vous,
  ou fixée par `@sha256`.
- **« C'est voulu »** (bouton « ⋯ » de la ligne) : cache un point ; il reste dans « points acceptés » en bas de la carte.
  Plusieurs d'un coup : les cocher, puis choisir en bas de l'écran.
  « C'est voulu partout » : le même point sur toutes les machines.
- **« Redire dans 30 jours »** : cache le point, puis il revient tout seul. « Remettre » pour le revoir avant.
- **Vu d'Internet** : écrire vos adresses publiques ; le serveur essaie leurs ports une fois par
  jour (TCP). Ne pas bloquer l'adresse du serveur mirador sur ces pare-feu.
  « Aucune réponse » : souvent, tout est fermé. Un second essai, une heure après, le confirme.
- **Tâches et services** : cron, services systemd posés dans `/etc`, `rc.local`, `ld.so.preload`.
  Un logiciel installé en pose parfois : alerte pour information.
- **sudo sans mot de passe** : règles `NOPASSWD`. Seul le nom du compte est envoyé.
- **HTTPS trop ancien** : sites des sondes qui acceptent encore TLS 1.0 ou 1.1, testés une fois
  par jour.
- **Comptes oubliés** : comptes administrateurs sans connexion depuis 90 jours. Pour en bloquer un :
  `sudo usermod -L -e 1 COMPTE` ; pour revenir : `sudo usermod -U -e "" COMPTE`.
  Aussi : les comptes de mirador, et les boîtes mail ouvertes (mailcow seulement, Stalwart ne donne pas la date).
- **Listes noires** : vos adresses publiques sont cherchées une fois par jour dans six listes du
  mail. Une liste « qui ne répond pas » : le DNS du serveur est public ou partagé, il en faut un local.
- **Faux mails (SPF, DKIM, DMARC)** : page [Domaines](#domaines).
- **HSTS** : ajouter `Strict-Transport-Security: max-age=31536000` une fois tout le site en HTTPS.
- **Comptes et droits** : lus dans les logs de la machine (`useradd`, `usermod`, `passwd`,
  `sudo`). Il faut que le journal soit envoyé à mirador.
- **Fichiers sensibles** : comptes, clés SSH autorisées, `sudoers`, SSH, PAM, et [vos dossiers au choix](#traces-et-bilan). Seule
  une empreinte est envoyée, jamais le contenu. Relevé toutes les 15 min.
- **Clés SSH pas suivies** : relancer la commande d'installation de l'agent sur la machine
  (le service root n'avait pas le droit de lire les dossiers personnels).
- **Ne pas suivre ces fichiers** : `MIRADOR_SECURITE=non` dans `/etc/mirador-agent/agent.conf`.
- **Pastille du menu** : nombre de points graves (en rouge sur la page).
- **[Bilan, traces de piratage, fichiers surveillés](#traces-et-bilan)**.
- **Tableau par machine** : la plus exposée d'abord ; « – » : rien, ou pas mesuré.
- **Conteneurs avec trop de droits** : mode privilégié, socket Docker, dossier de la machine en
  écriture. Il faut un agent à jour. Un conteneur qui en a besoin : « C'est voulu ».
- **Ports de conteneurs** : Docker les ouvre sans passer par ufw ni firewalld. Pour garder un port
  local : `127.0.0.1:5432:5432`.
- **Connexions ratées à mirador** : par adresse, 7 jours. Le nom tapé n'est pas gardé.
- **Page d'une adresse** : pays, hébergeur, blocages, connexions SSH et requêtes en erreur sur
  7 jours, bouton « Bloquer ».
- **Chronologie** : tout ce qui s'est passé sur une machine ou pour une adresse, 30 jours. Aussi
  depuis une alerte de sécurité, la fiche d'une machine et la page d'une adresse.
- **« Suite d'actions suspecte »** : connexion SSH anormale (adresse nouvelle, après beaucoup
  d'essais, heure inhabituelle, adresse malveillante), puis changement sensible dans l'heure.
  C'était vous : « C'est moi » sur l'alerte.
- **Heure inhabituelle** : jugée après 10 jours de connexions du compte sur la machine.
- **Attaques web** : il faut que le « Trafic web » soit activé (Réglages › Fonctions) et l'agent
  à jour. Seul le chemin est envoyé, jamais les paramètres. La page de l'alerte montre les pages
  demandées et la réponse du site ; « à regarder » : une page a répondu.
- **Adresses malveillantes connues** : à activer dans Réglages › Fonctions. Le serveur télécharge
  des listes publiques une fois par jour ; il n'envoie aucune adresse. À autoriser en sortie :
  `www.spamhaus.org`, `feodotracker.abuse.ch`, `lists.blocklist.de`, `cinsscore.com`,
  `rules.emergingthreats.net`.
- **Connexion vers une adresse malveillante** : il faut en plus un pare-feu qui journalise les
  sorties (page Flux bloqués).
- **Windows** : connexions ratées, comptes verrouillés ou créés, bureau à distance, journal
  supprimé. Relancer la commande d'installation de l'agent une fois : elle ajoute le droit de lire
  le journal de sécurité.

<a id="traces-et-bilan"></a>
## Cybersécurité : bilan, traces de piratage, fichiers surveillés

Pour les machines Linux avec l'agent à jour et son assistant root. Relevé toutes les 15 minutes. mirador ne change rien sur la machine.

**Bilan de sécurité** (Cybersécurité › Machines, puis la note)
- Une note sur 100 par machine : SSH, comptes, mises à jour, pare-feu, droits des fichiers, Docker, partages, noyau. 38 contrôles au plus.
- Un contrôle qui n'a pas de sens (pas de Samba, conteneur LXC…) ne compte pas.
- Un point **grave** : la note reste à 59 au plus tant qu'il est là.
- « C'est voulu » : ne compte plus. « Voulu partout » : pour toutes les machines. À remettre dans « À traiter », « points acceptés ».
- La note aide à trier. 100 ne veut pas dire que la machine est imprenable.

**Traces de piratage** (À traiter, avec une alerte)
- Programme lancé depuis `/tmp`, `/var/tmp` ou `/dev/shm`, ou qui n'existe qu'en mémoire.
- Programme en marche dont le fichier a été supprimé. Souvent une simple mise à jour : redémarrer le service.
- Autre compte avec les droits de root, bibliothèque forcée dans tous les programmes (`/etc/ld.so.preload`).
- Nouveau fichier qui donne les droits de root (SUID). `/home`, `/opt`, `/srv`… : relus toutes les 6 heures seulement.
  Plus de 300 000 fichiers ou disque trop lent : pas cherché, et c'est écrit dans « À traiter ».
- Un programme qui ne vit que quelques secondes entre deux relevés n'est pas vu.
- Un pirate déjà root peut mentir à l'agent : c'est une aide, pas une garantie.

**Que faire si ce n'est pas vous** : ne pas éteindre tout de suite. Couper le réseau de la machine, noter ce qui tourne (`ps auxf`, `ss -tnp`),
puis repartir d'une sauvegarde saine et changer les mots de passe et les clés.

**Fichiers surveillés** (fiche de la machine › Réglages › Surveillance)
- Sans rien faire : comptes (`/etc/passwd`, `group`, `shadow`), sudo, SSH, PAM, cron, services, démarrage des sessions.
- En plus, au choix : 20 fichiers ou dossiers, sous `/etc`, `/opt`, `/srv`, `/usr/local`, `/var/lib` ou `/var/www`.
- 200 fichiers par dossier, 400 par machine. Plus gros : laissé de côté, et c'est écrit sur la fiche. Un partage réseau n'est pas lu.
- Fichier ajouté, modifié ou supprimé : une alerte. Plus de 10 d'un coup dans un dossier : une seule alerte, avec le nombre.
- Un lien n'est pas suivi, mais s'il est ajouté ou mène ailleurs, c'est dit.
- Seule une empreinte quitte la machine, jamais le contenu. Le nom des fichiers, lui, est envoyé.
- Refuser les choix de l'interface sur une machine : `MIRADOR_FICHIERS_DISTANTS=non` dans `/etc/mirador-agent/agent.conf`.

**« Ressemble à »** (alertes, notifications, chronologie)
- À quelle étape d'une attaque l'événement correspond (entrée, installation durable, vol de mots de passe…), avec le numéro du classement public MITRE ATT&CK®.
- C'est une ressemblance, pas une preuve : une clé SSH ajoutée par vous y ressemble aussi.

## Alerte : voir les logs d'origine

- **« Logs qui ont déclenché l'alerte »** sur la page d'une alerte : attaques web, connexions SSH et Windows, mot de passe de
  messagerie volé, et vos alertes sur les logs. La machine, l'adresse (ou votre recherche) et l'heure sont déjà choisies.
- **Conteneur** : « Logs du conteneur à ce moment », de 15 min avant l'alerte à 1 h après.
- **« Lignes d'origine absentes »** : le journal est lu et compté sur la machine sans être envoyé (fichier d'un serveur web),
  ou les lignes sont déjà supprimées (Réglages › Conservation).

## Alerte « Processeur pris par l'hébergeur »

- **Ce que c'est** : l'hyperviseur ne laisse pas le processeur à votre machine (« steal »). Vos programmes n'y sont pour rien.
- **Quand** : plus de 10 % pendant 5 min ; fin sous 5 %. Réglable dans Configuration › Règles.
- **« CPU élevé » et charge** : le message et la page de l'alerte disent la part prise par l'hébergeur, dès 5 %.
- **Que faire** : envoyer le chiffre et l'heure à l'hébergeur (`sar -u`, colonne `%steal`), demander une autre machine physique.
- **VM chez vous** : trop de processeurs virtuels sur l'hyperviseur.

<a id="rapport-du-mois"></a>
## Rapport du mois

- **Où** : Alertes › Historique › **Rapport du mois**. Le mois de tout le parc sur une page, à imprimer ou à garder en PDF.
- **Dedans** : disponibilité, coupures, alertes, tâches et sauvegardes en échec, disques, mises à jour, connexion Internet, échéances des 3 mois suivants.
- **Mois en cours** : calculé à l'ouverture.
- **Mois fini** : écrit une seule fois, le 1er du mois suivant, puis ne change plus. 24 mois gardés.
- **Premier rapport** : le mois d'avant l'installation de cette version est écrit s'il reste ses mesures. Les suivants viennent tout seuls.
- **Départs** : pas dans ce rapport, tous les comptes peuvent le lire.
- **Aucun message envoyé** : la page se lit ou s'imprime.

## Alertes sur les logs

- Page Logs : faire une recherche, puis « Alerter » › « Alerter sur cette recherche ».
- Choisir un nombre de lignes et une durée (« 10 lignes en 5 min »). Compté par machine.
- Les lignes sont comptées à leur arrivée : une alerte neuve ne regarde pas les anciennes.
- 30 alertes au plus. Pause, modification, suppression : page « Alertes sur les logs ».

## Suivi des incidents

- Page d'un incident : « Je m'en occupe », « Clore », « Rouvrir », avec une note si besoin.
- Une nouvelle alerte dans un incident clos le rouvre.
- Clore un incident n'arrête pas l'alerte : si elle dure, elle reste dans la page Alertes.

<a id="unifi"></a>
## Collecteur : contrôleur UniFi

- Compte local en **lecture seule** : UniFi › Admins › ajouter, rôle
  « View Only », accès local seulement. Ou une clé API (UniFi OS).
- Empreinte du certificat (certificat fait maison), depuis le collecteur :

  ```bash
  openssl s_client -connect IP:443 </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256
  ```

  Les « : » sont retirés tout seuls.
- Mots de passe et clé API : chiffrés sur le serveur, jamais réaffichés.

<a id="exporteurs"></a>
## Bases de données

- **En haut** : bases suivies, taille totale, exports, puis « À faire » : ce qui manque, une seule fois, avec les bases concernées.
- **Courbes** : choisir la mesure (activité, connexions, mémoire, taille) et la période (1 h à 30 jours) pour toutes les bases. Glisser
  pour zoomer : toutes les bases montrent le même moment. Double-clic pour revenir. Trait rouge : la limite, quand la base s'en approche.
- **Bord rouge ou orange** : la base elle-même a un problème. Une sauvegarde ou une version ancienne reste dans « À faire ».

PostgreSQL, MySQL, MariaDB, MongoDB, Redis, Valkey, SQLite et DuckDB : page **Bases de données** (menu, dès qu'une base est connue ; sinon `/databases`).

- **Sous Docker** : rien à régler. L'agent de la machine trouve les bases, et la page donne **un seul bloc à coller**
  (« Trouvées sous Docker »). Il crée un compte qui ne voit que l'état de la base et lance un petit conteneur, l'exporteur.
  Ni port ouvert, ni collecteur ; marche aussi sur un VPS.
  - Rien n'apparaît ? Agent trop ancien, ou Docker pas lu (page Conteneurs vide).
  - « Access denied » avec MySQL ou MariaDB : le mot de passe root a changé depuis la création du conteneur. Créer le compte à la main.
  - Exporteur lancé à la main : ajouter l'étiquette `mirador.base=NOM_DU_CONTENEUR`. `mirador.base=non` : l'agent ne le lit pas.
  - Ne plus suivre une base : `docker rm -f mirador-NOM`, puis supprimer le compte `mirador` dans la base.
- **Hors Docker, il faut** : un collecteur sur le même réseau local, et l'exporteur de la base (`postgres_exporter`,
  `mysqld_exporter`, `mongodb_exporter` ou `redis_exporter`). Les commandes et le filtre « Garder » à coller sont sur la page, « Suivre une base ».
- **Montré** : connexions prises, transactions ou requêtes par seconde, requêtes lentes, part lue en mémoire,
  interblocages, taille de chaque base et sa progression en 7 jours (PostgreSQL), retard des copies, version qui ne
  reçoit plus de correctifs, machine sans sauvegarde connue.
- **Alertes prêtes** : base injoignable, connexions à 85 %, copie arrêtée, copie en retard de plus de 5 min, transaction
  oubliée depuis plus de 30 min, base PostgreSQL qui prend plus de la moitié de sa taille (et 2 Go) en un jour.
- **MongoDB** : connexions, opérations, cache, taille, membres du groupe de copies et leur retard. Alertes : membre perdu,
  copie en retard de plus de 5 min.
- **Redis et Valkey** : mémoire et sa limite, clés chassées faute de place, dernière écriture sur le disque, copie. Alertes :
  mémoire à 90 % quand Redis n'a pas le droit de supprimer des clés, écriture ratée, copie coupée. Pas encore suivis : rangés
  à part, repliés. C'est souvent un simple cache.
- **Export de la base** : une sauvegarde faite pour la base elle-même (`pg_dump`, `mysqldump`, `mongodump`…), reconnue parmi
  celles que mirador suit déjà. « Aucun connu » n'est pas une alerte : la copie de la machine reste une sauvegarde. Sous
  Docker, « Faire un export chaque nuit » donne le script. mirador n'exporte rien lui-même.
- **« injoignable »** : l'exporteur répond, pas la base. **« plus de relevé »** : l'exporteur, le collecteur ou l'agent ne répond plus.
- **Copie PostgreSQL** : si la base principale s'arrête alors que rien n'était en attente, la copie se dit « à jour ».
  C'est « base injoignable » qui prévient, sur la principale.
- **Pas possible** : PostgreSQL ou MySQL sur un VPS sans collecteur et hors Docker.

**SQLite et DuckDB** (Linux) : de simples fichiers, sans serveur à interroger.

- **Rien à régler** : l'agent trouve celles qu'un programme garde ouvertes, conteneurs compris, toutes les 15 minutes.
- **Montré** : taille, progression en 7 jours, journal, dernière écriture, programme ou conteneur, machine sans sauvegarde connue.
- **Jamais lu** : les données. Seuls la taille et les 16 premiers octets (le type du fichier) sont regardés.
- **Il en manque une ?** Elle n'est ouverte que de temps en temps : donner son chemin dans `/etc/mirador-agent/agent.conf`,
  par exemple `MIRADOR_BASES_CHEMINS=/srv/app/ventes.duckdb` (plusieurs : séparés par des virgules, `*` accepté).
- **Aucune, ou il manque celle d'un conteneur ?** Voir « Pas cherchées, ou pas partout » sous le tableau : les machines sans
  assistant root, ou dont l'assistant est trop ancien ou n'a pas tous ses droits, et la commande à relancer.
- **Alertes** : base qui prend plus de la moitié de sa taille (et 2 Go) en un jour ; journal de plus de 1 Go jamais vidé
  depuis 6 h. Dans ce cas, redémarrer l'application ; ne jamais supprimer le fichier `-wal` ou `.wal`, il contient des données.
- **Ne pas les chercher** : `MIRADOR_BASES_FICHIERS=non` dans le même fichier.
- **Conteneurs LXC, Incus** : installer un agent dedans, celui de l'hôte ne regarde pas à l'intérieur.
- **Pas trouvées** : bases chiffrées, navigateurs (exprès), 30 bases par machine au plus (les plus grosses).

<a id="consommation"></a>
## Consommation électrique

Menu › **Consommation**, dès qu'un appareil donne ses watts (sinon `/energy`).

- **Sources** : onduleur branché sur un NAS Synology relevé en SNMP ; onduleur avec carte réseau relevé en SNMP ; carte de gestion d'un serveur (iDRAC, iLO…) ;
  onduleur suivi par NUT, avec `nut_exporter` lu par le collecteur.
- **Montré** : watts en ce moment, moyenne sur 24 h, kWh et coût par mois et par an, courbe sur 30 jours.
- **Coût** : donner le prix du kWh dans les réglages de la page.
- **« Puissance à donner »** : l'onduleur ne dit que sa charge en %. Donner sa puissance maximale en **watts** (pas en VA).
- **Même onduleur vu deux fois** (USB sur le NAS et carte réseau) : il est compté deux fois. En mettre un sur « non » dans les réglages.
- **Total** : dès qu'un onduleur est là, les cartes de gestion ne sont pas ajoutées, pour ne pas compter deux fois un
  serveur branché derrière. À changer par appareil.
- **Couper la page** : Réglages › Fonctions › « Consommation électrique ». Rien n'est alors calculé ; les réglages sont gardés.
- **Précision** : un onduleur se trompe souvent de 5 à 10 %. Ce n'est pas un compteur.

<a id="place-docker"></a>
## Docker : place à récupérer

- **Où** : Conteneurs › **Place à récupérer**. Images et volumes sans aucun conteneur, même arrêté, et cache de construction.
- **À faire une fois** : relancer le script d'installation de l'agent sur la machine (la page donne la commande). Il met l'agent à
  jour et ouvre trois lectures de plus au relais Docker, qui reste en lecture seule. Réglages et clé gardés.
- **Relevé** : une fois par heure. Après un ménage, attendre le relevé suivant.
- **mirador ne supprime rien** : il donne les commandes à copier, avec chaque nom écrit.
- **Images** : sans risque si elles viennent d'un registre, Docker les télécharge à nouveau. Une image faite sur place serait à refaire.
- **Volumes** : ils contiennent des données. La suppression est définitive : regarder dedans et sauvegarder avant.
- **Taille des volumes** : pas relevée, Docker devrait lire tous leurs fichiers. Une commande à copier la donne.
- **Relais à vous** (`--docker-proxy`) : permettre en plus `GET /images/json`, `/volumes` et `/system/df`
  (relais tecnativa : `IMAGES=1`, `VOLUMES=1`, `SYSTEM=1`).
- **Podman** : même page, commandes `podman`. Pas de cache de construction.

<a id="hors-site"></a>
## Copie hors du site

- **Où** : Sauvegardes › **Hors du site**. Chaque VM ou machine a-t-elle une copie ailleurs, et de quand date-t-elle ?
- **Tout seul** : un endroit est « ailleurs » si le serveur PBS qui le garde est sur un autre site que la machine (site réglé sur la page de chaque machine).
- **À dire vous-même** : stockage S3, partage réseau, restic ou borg vers un autre lieu. Choisir « ailleurs » dans le tableau du bas.
- **En orange** : aucune copie ailleurs, ou une copie de plus de 8 jours.
- **Rien n'est compté** tant qu'aucun endroit n'est ailleurs : la page le dit, sans pastille.
- **Rapport des sauvegardes** : une ligne avec ce qui n'a pas de copie récente dehors. Pas d'alerte.
- **Limite** : mirador sait qu'une copie existe, pas qu'elle se restaure. Voir l'onglet Essais.

<a id="disques"></a>
## Disques

- **Où** : Machines › Inventaire › **Disques**. Tous les disques du parc, les plus abîmés en tête.
- **D'où ça vient** : l'assistant root de l'agent (SMART, avec `smartmontools`) sur les machines physiques ; les NAS Synology relevés en SNMP.
- **« À remplacer »** : des secteurs que le disque n'arrive plus à lire, une hausse des secteurs remplacés sur 28 jours, ou une réserve de SSD presque finie.
- **« À surveiller »** : quelques secteurs remplacés mais stables, un disque chaud, ou des erreurs de câble en hausse (changer d'abord le câble).
- **Commandes** : `smartctl -t long` lance un test de plusieurs heures, sans danger ; `smartctl -a` montre le résultat. mirador ne les lance pas.
- **Alertes** (modèle « Physique ») : secteurs illisibles, nouvelles erreurs non corrigées, réserve NVMe sous 20 % (réglable).
- **Disque en veille** : il n'est pas réveillé pour être lu. La page montre ses dernières valeurs connues, pendant 7 jours.
- **Derrière une carte RAID** : la carte cache souvent les disques. Regarder alors la page de la carte de gestion (iDRAC, iLO…).
- **Limite** : un disque peut lâcher sans aucun signe. Garder des sauvegardes.

<a id="taille-des-vm"></a>
## Taille des VM

- **Où** : Machines › Inventaire › **Taille des VM**.
- **Ce que c'est** : ce que chaque VM ou conteneur a reçu, comparé à sa demi-heure la plus chargée sur 30 jours.
- **Sources** : Proxmox (agent et assistant root sur le nœud), ESXi, Hyper-V, libvirt.
- **Mémoire d'une VM** : lue par l'agent installé dedans. Sans agent, elle n'est pas jugée : l'hôte compte aussi le cache, le chiffre serait trop haut.
- **« Trop tôt »** : il faut 7 jours de mesures à la taille d'aujourd'hui. Après un changement de taille, on recommence à compter. Mieux : attendre 30 jours.
- **Commandes** : à copier, pour Proxmox seulement. Une VM demande un arrêt complet puis un démarrage. mirador ne change rien.
- **Avant de réduire** : penser aux travaux rares (clôture de l'année, grosse mise à jour).
- **Calcul** : gardé une heure.

<a id="comparer"></a>
## Comparer deux machines

- **Où** : Machines › Inventaire › **Comparer**, ou le bouton « Comparer » de la page d'une machine.
- **À quoi ça sert** : deux machines devraient être pareilles, et l'une va moins bien.
- **Comparé** : système, noyau, matériel, agent, mises à jour, services lancés au démarrage, conteneurs et leur image. Pour les administrateurs : ports ouverts à tout le réseau et réglages de l'agent.
- **Usage** (7 jours) : montré à côté, jamais compté comme une différence.
- **Pas comparé** : la liste de tous les paquets installés (l'agent ne l'envoie pas), et les réglages qui peuvent contenir un secret : sondes des modèles, collecteur, masquage des logs.
- **Il faut un agent** sur les deux machines.

<a id="echeances"></a>
## Échéances

- **Où** : Machines › Inventaire › **Échéances**. Tout ce qui a une date de fin, de la plus proche à la plus lointaine.
- **Dedans** : certificats (sondes HTTPS et fichiers lus par l'agent), domaines, fins de support, garanties, versions de bases de données, départs prévus.
- **Départs** : montrés aux administrateurs seulement. À régler dans Cybersécurité › Personnes.
- **Garantie** : à écrire sur la page de la machine. Finie depuis plus de 30 jours, elle n'est plus montrée.
- **Couleurs** : rouge à moins de 7 jours ou dépassé, orange à moins de 30 jours (14 pour un certificat, souvent renouvelé tout seul).
- **« Renouvelé tout seul »** : ce que vous avez noté sur la page du domaine.
- **Une date fausse** : la corriger sur la page d'origine (lien dans la ligne).

### Contrats, licences, abonnements

- **Où** : en bas de la page Échéances, « Ajouter un contrat, une licence, un abonnement » (administrateurs).
- **Alerte** : 7 à 90 jours avant, au choix (30 par défaut), ou aucune. Elle passe par vos notifications (règle `EcheanceProche`, avertissement).
- **« Se renouvelle tout seul »** : l'alerte part quand même, pour pouvoir résilier à temps.
- **« + 1 an »** : renouvelée, même jour l'année suivante. L'alerte se ferme toute seule.
- **Jamais renouvelée** : l'alerte s'arrête 7 jours après la date. La ligne reste en rouge sur la page.
- **À ne pas y mettre** : mot de passe, clé de licence. Tous les comptes qui voient la page lisent ces lignes.

<a id="si-elle-s-arrete"></a>
## Si cette machine s'arrête

- **Où** : page d'une machine › **Si elle s'arrête**. À regarder avant une maintenance.
- **Dedans** : machines et VM qui tombent avec elle, applications, conteneurs, sondes, copies de sauvegarde hors d'accès, sauvegardes prévues dans les 24 heures.
- **D'où ça vient** : hôtes des VM, schéma réseau, dossiers partagés montés (NFS, SMB), dépendances écrites dans Silences.
- **Applications** : « en panne » si un élément clé tombe, « dégradée » sinon.
- **Limites** : un second câble, un cluster qui déplace les VM ou un second DNS ne sont pas connus. La page montre donc le pire cas.
- **Il manque un lien** : l'écrire dans Silences › Dépendances.
- Rien n'est arrêté ni commandé : mirador lit seulement.

<a id="dossier-de-reprise"></a>
## Dossier de reprise

- **Où** : Machines › Inventaire › **Reprise** (administrateurs).
- **À quoi ça sert** : tout est éteint, mirador aussi. Ce papier dit dans quel ordre rallumer, avec les adresses, les copies et vos notes.
- **À faire** : le télécharger ou l'imprimer, et le garder ailleurs. mirador montre la date du dernier téléchargement, en orange après 90 jours.
- **Ordre** : onduleurs et réseau, stockage, hôtes des VM, DNS et annuaire, bases de données, le reste. Une machine n'est jamais avant ce dont elle a besoin.
- **Changer l'étape d'une machine** : le choix sur sa ligne. Ce choix passe avant ce que mirador a trouvé.
- **Consignes** : votre texte, écrit en tête (où sont les clés, qui appeler). Pas de mot de passe.
- **Papier sensible** : il contient les adresses et les notes de toutes les machines. Chaque téléchargement est noté dans l'audit.

## Collecteur : exporteurs Prometheus

Page du collecteur › onglet Collecte › **Exporteurs Prometheus** › « + Lire
un exporteur ».

- **Équipement** : la machine sous laquelle les séries sont rangées (le
  rattacher au collecteur d'abord).
- **Nom (job)** : ex. `node`, `nut`, `app`. Réservés : `snmp`, `unifi`,
  `leazone`, `sondes`, `certificats`, `netflow`, `syslog`,
  `mirador-agent`, `mirador-collector`.
- **Adresse** : du LAN seulement, `http://` ou `https://`, avec le chemin
  (souvent `/metrics`). Pas de redirection, pas de proxy.
- **Intervalle** : 15 s à 10 min (1 min par défaut).
- **Garder** : expression régulière sur le nom des séries, pour n'en
  garder qu'une partie (ex. `node_(cpu|memory|filesystem)_.*`).
- **Jeton** : envoyé en `Authorization: Bearer`, en https seulement.
  Chiffré sur le serveur, jamais réaffiché.
- **Empreinte** : certificat fait maison (même commande que pour UniFi).

Limites : 20 exporteurs par collecteur, 2 000 séries par exporteur (le
reste est « coupé »), 8 étiquettes par série, page de 8 Mio au plus.
Les séries `up` et `mirador_…` de l'exporteur sont ignorées ; ses
étiquettes `instance`, `job`, `site`… deviennent `exported_…`.

Séries ajoutées : `up` (1 lu, 0 échec), `mirador_exporteur_series`,
`mirador_exporteur_series_coupees`, `mirador_exporteur_duree_secondes`,
`mirador_releve_erreur{motif}` en cas d'échec.

Un collecteur avec `MIRADOR_SONDES=non` dans son fichier local ne lit
aucun exporteur (même règle que les sondes).

<a id="modele-listes"></a>
## Modèles personnels : listes à tester

- Chaque liste se remplit ensuite par groupe ou par machine, une valeur par
  ligne.
- Chaque ligne devient un test de l'agent, étiqueté `modele="<nom>"`.
- Plusieurs champs sur une ligne : les séparer par « | ».

<a id="modele-regles"></a>
## Modèles personnels : règles

- Expression PromQL (même lecteur que la page « Règles »).
- Mesures des tests : `mirador_check_ok`, `mirador_check_duree_secondes`,
  `mirador_check_http_code`… avec l'étiquette `modele="…"`.
- « Remplace » : nom d'une règle importée qui se tait sur les machines du
  modèle (évite les alertes en double).
- « Marge de retour » : dans l'unité du seuil ; l'alerte ne se ferme qu'une
  fois la valeur revenue de cette marge (évite les alertes qui clignotent).
- « Rythme » : la règle est évaluée à cet intervalle (vide : 1 min).

<a id="onduleur-reseau"></a>
## Onduleur avec carte réseau

- **Ajouter** : page du collecteur, relevé SNMP, préréglage « onduleur » ; adresse de la carte et communauté en lecture (v3 si possible).
- **Marche avec** les cartes qui suivent la norme des onduleurs (UPS-MIB, RFC 1628, la plupart) et les cartes APC.
- **Lu** : secteur ou batterie, charge et autonomie de la batterie, température, charge, watts, tensions, alarmes. Lecture seule :
  mirador ne peut ni couper ni redémarrer une prise.
- **Rien ne remonte ?** Activer SNMP sur la carte et y autoriser l'adresse du collecteur.
- **Alertes et courbes** fournies ; l'onduleur compte aussi dans « Consommation » et « Coupure de courant ».
- **Collecteur** à mettre à jour d'abord : un ancien refuse ce préréglage.

<a id="coupure-courant"></a>
## Coupure de courant

- **Une seule alerte par site** : quand un onduleur passe sur batterie, les machines du même site qui se taisent sont ajoutées à son
  alerte « Coupure de courant », au lieu d'un message chacune. Un message au retour, avec celles encore éteintes.
- **Il faut** : un onduleur relevé en SNMP (sa carte réseau, ou le NAS Synology sur lequel il est branché), et le même **site** réglé
  sur l'onduleur ou le NAS (ou son collecteur) et
  sur les machines. Sans site, rien n'est regroupé.
- **NAS éteint, batterie vide** : mirador ne dit pas « courant revenu ». Il attend que l'onduleur réponde de nouveau, 24 h au plus.
- **Machines éteintes l'une après l'autre** : un message toutes les 15 min au plus.
- **Autre onduleur** (NUT…) : créer la règle, par exemple `network_ups_tools_ups_status{flag="OB"} == 1`, puis ajouter son nom dans
  Alertes › Silences et maintenances › Dépendances, « Règles qui veulent dire « onduleur sur batterie » ».
- **Voir** : Alertes › Coupures.

<a id="heartbeat"></a>
## Notifications : heartbeat

- Un simple GET vers l'adresse réglée, à chaque intervalle.
- Indépendant des canaux : il s'arrête si le serveur ne peut plus évaluer
  ses règles, et le service externe te prévient alors.
- Service sur ton réseau local (Uptime Kuma…) : cocher « Autoriser les
  adresses privées » en haut de la page (une seule case pour tous les canaux).

<a id="panneau-requetes"></a>
## Tableaux : requêtes d'un panneau

- Une ligne vide est ignorée ; enregistrer ajoute deux lignes libres
  (12 requêtes au plus).
- Variables : `$__rate_interval`, et les filtres du tableau
  (`instance=~"$instance"`).
- Légende : `{{instance}}`, `{{device}}`…

<a id="application"></a>
## Notifications : application (push)

- **Ce que c'est** : les alertes arrivent en notification sur le téléphone
  ou le navigateur, et l'icône de l'application porte le nombre d'alertes
  en cours (pastille).
- **Deux réglages** (Réglages › Notifications › Application) :
  - *Actif* : le canal existe ; il peut être choisi comme canal principal
    ou de secours ;
  - *Recevoir aussi les alertes en notification sur les appareils, en plus
    de Telegram* (le nom du canal principal s'affiche) : quand un autre
    canal porte le message, les appareils le reçoivent aussi. Ces
    notifications en plus ne comptent pas pour la bascule.
- **Chaque personne abonne ses appareils** dans « Mon compte » ›
  Notifications sur cet appareil (code 2FA ou mode administration). Dix
  appareils au plus par compte.
- **iPhone, iPad** : installer d'abord mirador sur l'écran d'accueil
  (Partager › Sur l'écran d'accueil), puis activer depuis l'application
  (iOS 16.4 ou plus récent).
- **Par où passe le message** : par le service de push du navigateur
  (Google, Apple, Mozilla, Microsoft). Il est chiffré pour l'appareil : ce
  service ne peut pas le lire. Il connaît l'adresse de l'interface et
  l'heure des envois.
- **Le serveur doit pouvoir sortir en HTTPS** vers `fcm.googleapis.com`,
  `*.push.apple.com`, `*.push.services.mozilla.com` et
  `*.notify.windows.com` (pare-feu du serveur).
- **Pastille** : mise à jour à chaque notification, et à chaque ouverture
  de l'application. Sans notification (mode ombre, case « Recevoir aussi les alertes… » décochée), elle
  ne bouge qu'à l'ouverture.
- **Un appareil ne reçoit plus rien** : « Envoyer une notification
  d'essai » ; sinon le retirer et le réabonner. Un abonnement refusé par le
  service (application désinstallée) est supprimé tout seul.
- **Serveur restauré sans sa base, ou clé des secrets changée** : la clé
  des notifications change, tous les appareils doivent être réabonnés.

<a id="destinataires"></a>
## Notifications : destinataires par site ou groupe

- **Où** : Réglages › Notifications › « Destinataires par site ou groupe ».
- **À quoi ça sert** : prévenir une équipe seulement pour ses machines
  (ex. l'équipe de Lyon pour le site lyon, l'équipe sauvegarde pour le
  groupe sauvegarde).
- **En plus** : le canal principal reçoit toujours tout. Rien ne se perd
  si un destinataire est mal réglé ou injoignable.
- **Même canal, autre destination** : même bot Telegram (autre
  conversation : `-100…` ou `@canal`, le bot doit y être ajouté), même
  serveur de mail (autres adresses), même serveur ntfy (autre sujet).
- **Le message** ne contient que les alertes des machines du site ou du
  groupe. Un message de mirador lui-même (canal en panne…) n'y part pas.
- **« Tester »** envoie un message d'essai au destinataire.
- **Historique des envois** : « telegram → site:lyon ». Pas de bascule ni
  de file d'attente pour un destinataire (le canal principal les a).
- **Mode ombre** : rien n'est envoyé aux destinataires non plus.

<a id="modeles"></a>
## Notifications : modèles des messages

- **Où** : Réglages › Notifications › « Modifier les modèles ».
- **Un modèle par type** : alerte, résolution, rappel, escalade, site
  injoignable ; pour tous les canaux ou pour un seul (le modèle du canal
  passe avant celui de « tous »).
- **Syntaxe** : celle des modèles de Go. `{{.Nb}}` affiche une valeur ;
  `{{range .Alertes}}…{{end}}` répète pour chaque alerte ;
  `{{if .Machine}}…{{end}}` n'affiche que si la valeur existe.
- **Titre** : à part pour ntfy, le mail (sujet), le téléphone, Gotify et
  le JSON du webhook ; en première ligne (en gras sur Telegram) ailleurs.
- **Texte simple** : pas de balise HTML ; les émojis se tapent tels quels.
- **Aperçu** : montre le message d'exemple sans rien enregistrer.
  « Enregistrer et envoyer un essai » envoie les alertes d'exemple sur le
  canal choisi.
- **En cas d'erreur** : un modèle illisible est refusé à l'enregistrement ;
  s'il échoue quand même à l'envoi, le message part avec la mise en forme
  de mirador (aucune alerte perdue).
<a id="statut"></a>
## Page de statut publique

- **Où** : Réglages › Page de statut.
- **Ce qu'elle montre** : le titre choisi, l'état actuel de chaque
  application cochée (Fonctionne, Perturbé, En panne), sa disponibilité
  sur 90 jours (une barre par jour) et les incidents des 14 derniers jours.
- **Ce qu'elle ne montre jamais** : noms de machines, adresses IP,
  messages d'alerte, logs.
- **Accès** : l'adresse secrète `/status/<jeton>` suffit (pas de compte),
  même hors de la liste d'adresses autorisées. « Nouvelle adresse » rend
  l'ancienne inutilisable. Décocher « Activée » coupe la page.
- **Disponibilité** : calculée depuis l'historique des alertes
  « Application en panne » (une période « perturbée » compte comme
  disponible, mais colore le jour en orange).

<a id="carnet"></a>
## Carnet d'interventions

- **Où** : page d'une machine › Activité › **Carnet d'interventions**.
- **À noter** : ce que mirador ne voit pas seul : disque changé, câble déplacé, réglage du pare-feu.
- **Où ça se voit** : en pointillés sur les courbes de la machine, et dans « Changements avant l'alerte » (24 h avant).
- **Date** : maintenant par défaut, ou une date passée (« noté plus tard » est alors écrit).
- **Qui** : les administrateurs écrivent et retirent. Tous les comptes qui voient la machine lisent : pas de mot de passe dedans.
- **Limites** : 500 caractères par ligne, 2 000 lignes par machine.
- **Gardé** : jusqu'à la suppression de la machine. Dans la sauvegarde du serveur, pas dans l'export de configuration.

<a id="changements"></a>
## Changements

- **Ce que c'est** : bloc de la page d'une machine (SPEC § 47) : ce qui a
  changé sur 7 jours :
  - paquets installés ou mis à jour (lus dans `/var/log/dpkg.log` par
    l'agent) ;
  - redémarrages et noyau ;
  - version de l'agent ;
  - conteneurs recréés ou redémarrés à la main ;
  - réglages faits dans mirador pour la machine.
- **Affichage** : les 5 plus récents ; les autres repliés (« N plus
  anciens »). Les changements identiques du même jour sont regroupés (×N).
  Un détail long (liste de paquets) se déplie d'un clic.
- **Sur les courbes** : traits pointillés (survol pour le nom), sur la
  page de la machine et sur les tableaux (« web1 — Paquets : … » quand la
  courbe montre plusieurs machines).
- **Page d'une alerte** : bloc « Changements avant l'alerte » (24 h avant
  son début) et pointillés sur sa courbe.
- Ouvert d'office s'il y a eu un changement depuis 24 h.

<a id="habitudes"></a>
## Inhabituel pour cette heure-ci

- **Ce que c'est** : mirador apprend ce qui est habituel à chaque heure de
  la journée pour le CPU, la mémoire, le réseau et le disque de chaque
  machine, d'après les 14 derniers jours (SPEC § 190). Une sauvegarde qui
  charge le disque chaque nuit est normale la nuit, pas l'après-midi.
- **Courbes CPU et Mémoire** (une seule machine) : zone grise = habituel
  à cette heure-ci.
- **Alertes** (gravité « info ») :
  - *Inhabituel* : moyenne des 15 dernières minutes bien au-dessus de
    l'habitude pendant 30 min (au moins +20 points de CPU, +15 points de
    mémoire, +20 Mbit/s de réseau, +20 Mo/s de disque) ;
  - *InhabituelBas* : trafic réseau sous le quart de son niveau habituel
    (machine habituellement active seulement).
- **Démarrage** : rien tant qu'il n'y a pas ~5 jours d'historique.
  Réglables (délai, gravité, désactivation) dans Règles.

<a id="schema-reseau"></a>
## Schéma réseau

- **Ce que c'est** : page *Schéma réseau*, dessinée toute seule à partir
  de ce que mirador connaît déjà (SPEC § 214). Désactivable dans
  Réglages › Fonctions : décochée, rien n'est calculé ni relevé.
- **Logique** : sous-réseaux de l'IPAM et leurs adresses. Un sous-réseau
  sans nom montre son préfixe (nom à donner dans l'IPAM). Les ponts
  internes des machines (Docker, LXD, Incus, libvirt…) sont ignorés.
- **Hébergement** : hôtes, VM, LXC et conteneurs. Sources : Proxmox,
  ESXi, Hyper-V, libvirt/KVM, Incus, LXD, LXC, nspawn, Docker et Podman
  (voir [hyperviseurs Linux](aide.md#hyperviseurs-linux)).
- **Physique** (câbles, ports) : qui est branché sur quel port de quel
  switch. Sources, toutes marques :
  - relevé SNMP des switchs sur la page du collecteur (v1, v2c ou v3) :
    LLDP, CDP (vieux Cisco) et table des MAC sont lus tout seuls, toutes
    les 5 min ;
  - contrôleur UniFi (bornes, switchs, clients filaires et Wi-Fi).
  - Trait plein : câble vu ; pointillés : déduit (switch non géré quand
    plusieurs appareils sont derrière un même port, VM sans agent).
  - Les VM Proxmox sont reliées à leur hôte par l'adresse MAC de leurs
    cartes, même si leur nom dans Proxmox n'est pas celui de la machine
    (assistant root au format 10 ou plus).
  - VM et conteneurs connus (onglet Hébergement) : rangés sous leur hôte,
    pas sur le port du switch ; le débit du port est celui de l'hôte.
  - **Accès Internet direct** : machines sans switch connu dont la route
    par défaut sort sur une adresse publique (VPS) ; *Branchement
    inconnu* : les autres machines dont le câble n'est pas connu.
  - **Pare-feu sans agent** (OPNsense ou pfSense par Telegraf) : reconnu
    comme routeur, en haut avec Internet au-dessus. Pour le relier à son
    switch, donner son nom (ex. `fw`) à son adresse côté LAN dans l'IPAM,
    ou en alias dans UniFi. UniFi : la table des MAC des ports suffit (le
    contrôleur ne liste pas une passerelle d'un autre fabricant).
  - **LAG** (ports agrégés UniFi) : un seul lien « Port 12+13 », vitesses
    et débits additionnés.
  - **Téléphone IP** (vu par LLDP) : le poste branché sur sa prise est
    dessiné derrière lui.
  - **Même nom sur deux appareils** (deux `raspberrypi`…) : chacun est
    dessiné, reconnu par son adresse MAC. Deux équipements UniFi de même
    nom : le contrôleur ne dit pas duquel viennent les mesures des ports,
    donc ni vitesse ni débit ; leur donner des noms différents dans UniFi.
- **Alerte** *LienPlusLent* (avertissement) : port branché dont la
  vitesse est plus basse que d'habitude (plus haute des 7 derniers
  jours) depuis 15 min, souvent un câble abîmé ou une prise mal
  enfoncée. Le lien passe en orange sur le schéma.
- **Débits (direct)** : le schéma physique avec le débit de chaque lien,
  mis à jour toutes les 30 s pendant 15 min (lien « Arrêter » pour
  couper avant).
  - Couleur selon l'occupation du lien : vert moins de 50 %, orange 50
    à 80 %, rouge plus de 80 % ; gris : débit inconnu.
  - ↓ vers l'appareil, ↑ vers son parent (bit/s).
  - Débits lus sur les ports des switchs (SNMP, UniFi), sinon sur la
    carte principale de la machine (agent). Le WAN s'affiche si le
    routeur a l'agent. VM : débit de leur propre carte (agent), sinon
    rien ; VPS : débit de leur carte.
  - Clic sur un appareil : son débit et la courbe de la dernière heure.

<a id="schema-export"></a>
### Numéro de VLAN absent

Le numéro vient de Leazone. S'il manque : IPAM › le sous-réseau › « Numéro de VLAN » (administrateur). Le numéro saisi passe devant
Leazone ; vide : retour à l'automatique.

## Schéma réseau : zoom, plein écran, exports

- **Zoom** : boutons − et + au-dessus du dessin, ou Ctrl + molette ;
  « Ajuster » revient à la largeur de la carte (en plein écran : tout le
  dessin visible). Dessin agrandi : le glisser à la souris pour le
  déplacer.
- **Plein écran** : bouton « Plein écran », Échap pour sortir. Un clic
  sur un élément ouvre son détail par-dessus, à droite (× pour fermer).
- **Exporter** (menu au-dessus du dessin) : la vue et le site affichés.
  - **Image SVG** : le dessin comme à l'écran (mêmes groupes repliés ou
    dépliés), net à toute taille. Fichier autonome, sans lien.
  - **Image PNG** : la même image, faite par le navigateur (demande
    JavaScript).
  - **draw.io** : à ouvrir dans diagrams.net (draw.io), boîtes et liens
    modifiables. Le schéma **complet** : rien n'est replié (« + N
    autres » dépliés), placé tout seul.
  - **GraphML** : le schéma complet pour yEd (boîtes placées) ou Gephi.
  - **CSV** : une ligne par élément, puis une par lien, pour un tableur
    (séparateur « ; »).
  - **JSON** : tout le détail, pour un script : `elements` (id, genre,
    nom, état, site, parent, ip, mac, machine, infos) et `liens`
    (source, cible, genre, ports, vitesse, débits dans l'onglet Débits).
- Chaque export est noté dans l'**Audit** (« Schéma réseau exporté »).
- Mêmes droits que la page : tout compte qui la voit peut exporter.

<a id="sondes"></a>
## Sondes

- **Ce que c'est** : un essai régulier d'un service, comme le ferait un
  utilisateur (SPEC § 48) :
  - *HTTP(S)* : la page répond-elle avec le bon code (200 à 399 par défaut),
    contient-elle le texte attendu, et pas le texte interdit (« Ne doit pas
    contenir », ex. « maintenance ») ;
  - *TCP* : le port est-il ouvert (SSH, base de données…) ;
  - *Ping* : la machine répond-elle (3 échos par essai : OK si au moins
    un revient ; la perte est affichée, « perte 33 % » ; temps = aller-retour
    moyen). Un nom avec une adresse IPv4 et une IPv6 : la seconde est
    essayée si la première ne répond pas ;
  - *DNS* : le serveur DNS répond-il pour un nom (et avec la bonne adresse).
- **Faite depuis** :
  - un *collecteur* : services du LAN (Home Assistant, NAS, box…) ;
  - le *serveur mirador* : vue de l'extérieur (Nextcloud, site public…).
    Adresses locales et privées refusées.
- **Alertes fournies** : *SondeEnEchec* (deux essais ratés de suite ; le second
  est fait 20 s après le premier, quel que soit le rythme de la sonde), *SondeLente* (plus lente que le seuil
  pendant 5 min). La raison d'un échec est sur la page Sondes. Une sonde
  peut être réglée jusqu'à 1 h entre deux essais : son dernier essai reste
  affiché et suivi par les alertes jusqu'au suivant (SPEC § 244).
- **Pause** : bouton « ⏸ Pause » sur la fiche de la sonde (travaux) : plus
  d'essai ni d'alerte, la sonde est gardée ; « ▶ Reprendre » pour la
  relancer (aussi dans la page Sondes).
- **Sans nouvelles** : aucun essai reçu depuis deux intervalles et 2 min
  (collecteur arrêté, coupure réseau) : la sonde n'est plus « OK » ni
  « en échec » ; voir l'état du collecteur.
- **Ping depuis un collecteur** : le collecteur, sans droits, pingue grâce
  au réglage `net.ipv4.ping_group_range`, qui doit contenir son groupe.
  Le script d'installation le règle (fichier
  `/etc/sysctl.d/60-mirador-collector-ping.conf`, réappliqué à chaque
  démarrage du collecteur : un conteneur LXC ne l'applique pas tout seul).
  Erreur « ping impossible sans droits » sur un collecteur déjà installé :
  relancer le script d'installation, ou en root sur le collecteur :
  `G=$(id -g mirador-collector)`, puis
  `echo "net.ipv4.ping_group_range = $G $G" > /etc/sysctl.d/60-mirador-collector-ping.conf`,
  puis `sysctl -p /etc/sysctl.d/60-mirador-collector-ping.conf` (si
  `sysctl net.ipv4.ping_group_range` affiche `1 0`, plage vide).
- **Noms proposés** : le type, puis la machine : « PING - nas »,
  « SSH - nas », « HTTPS - nas ». Le port n'est écrit que s'il n'est pas
  le port habituel (SSH 22, HTTP 80, HTTPS 443) : « SSH 2222 - nas »,
  « HTTPS 8443 - nas » ; toujours pour TCP (« TCP 9999 - nas »). Un service
  connu garde son nom (« Proxmox - pve1 », « SMB 445 - nas »). Le nom
  complet sert dans les alertes ; là où la machine est déjà écrite (vue
  par machine, fiche de la machine), seul « SSH » est affiché.
- **Dernier et prochain essai** : sous l'état de chaque sonde, « Dernier
  essai 14:32:05 » et « Prochain vers 14:33:05 » (dernier essai +
  intervalle) ; « En retard (prévu vers …) » si l'essai n'est pas arrivé
  30 s après l'heure prévue (le résultat met quelques secondes à arriver).
- **Courbe « Temps de réponse »** (fiche de la sonde) : survoler pour lire
  une valeur, glisser pour zoomer, double-clic pour revenir. Le seuil
  « lente » est écrit sous le titre, et tracé en rouge s'il est proche des
  mesures.
- **Beaucoup de sondes** (1 000 au plus) : au-delà de 30, la page Sondes
  les range par machine (une sonde sans machine : sous l'adresse visée) ;
  les groupes en problème sont ouverts et en tête, les autres repliés
  (« Voir les N sondes »). Bouton « Par machine / Liste » ; la liste
  s'arrête à 250 lignes (sondes en problème en tête). Au-delà de ~100
  sondes, la « Dispo 24 h » est calculée sur un point toutes les quelques
  minutes (la page Disponibilité reste exacte).
- **Plus de 50 sondes sur un collecteur** : le mettre à jour d'abord
  (0.7.16 ou plus récent). Un collecteur plus ancien garde sa
  configuration actuelle et n'applique plus aucun changement.
- **Modifier, renommer** : lien « Modifier » (page Sondes, bloc Sondes de
  la machine) ou fiche de la sonde. Le nouveau nom suit dans les applications et
  les étiquettes ; l'historique des mesures repart sous le nouveau nom.
- **Collecteur ancien** : il ne connaît pas les sondes ; elles lui sont
  retirées de sa configuration jusqu'à sa mise à jour.
  Collecteur sans le « texte interdit » : la sonde est faite sans ce
  contrôle, la page le signale (« texte interdit pas vérifié »).
- **Depuis la page d'une machine** (bloc *Sondes*, SPEC § 60) :
  - *Activer le ping* : fait depuis le collecteur du site de la machine,
    choisi d'office ; si la machine n'a pas de site, choisir le site (le
    collecteur) dans la liste ; cocher une ou plusieurs adresses données par
    l'agent (celle de la route par défaut en premier), ou en taper d'autres
    (séparées par des virgules) : un ping par adresse ;
  - *Sondes proposées* : l'agent liste les ports ouverts et essaie chacun
    une fois, en local, pour savoir s'il parle HTTPS, HTTP ou SSH ; cocher
    et *Enregistrer les sondes* ; décocher une sonde déjà créée pour la
    machine la retire (même chose pour un ping) ;
  - HTTPS par adresse IP : certificat non vérifié (il ne peut pas
    correspondre à une adresse) ; pour vérifier le certificat : « Modifier »
    (fiche de la sonde), viser le nom du site et décocher « Ne pas
    vérifier » ;
  - un agent ancien (avant 0.3.9) ne donne pas ses adresses : le ping
    reste possible en tapant l'adresse.

<a id="connexion-internet"></a>
## Connexion Internet

- **Où** : Sondes › **Connexion Internet**. Une carte par site.
- **À faire une fois** : deux sondes ping par site, faites par le collecteur du site, vers deux opérateurs différents (par exemple `1.1.1.1` et `9.9.9.9`).
- **Deux cibles** : à chaque heure, la meilleure compte. Une cible en panne n'accuse donc pas la connexion.
- **Paquets perdus** : moins de 0,5 %, bon ; 2 % ou plus, mauvais. Un essai sans réponse compte comme tout perdu.
- **« Les mauvaises heures »** : une case par heure de la semaine. Une bande chaque soir : ligne pleine à ce moment-là, chez vous ou chez l'opérateur.
- **Avant d'appeler l'opérateur** : comparer avec une sonde ping vers la box. Si la box perd aussi, le souci est chez vous (câble, Wi-Fi).
- **Dossier à envoyer** : choisir 30 jours, puis « Imprimer ».
- **Pas mesuré** : le débit. Un test régulier remplirait la ligne et gênerait les utilisateurs.

<a id="chemin-reseau"></a>
## Sondes : chemin réseau

- Quand une sonde tombe en échec (deux essais ratés de suite), le serveur
  ou le collecteur qui la fait trace le chemin vers sa cible, comme
  « traceroute » : la liste des routeurs traversés. Une fois par quart
  d'heure au plus. Jamais fait par l'agent.
- Fiche de la sonde, bloc « Chemin réseau » : dernière trace (7 jours).
  Le dernier routeur qui répond montre où ça coince (box, opérateur,
  hébergeur). « * » : routeur qui ne répond pas, souvent normal.
- Sondes du serveur : bouton « Tracer le chemin » à tout moment.
- Un écho ICMP par saut, 30 sauts au plus, sans droits root. Même réglage
  que les sondes ping : `net.ipv4.ping_group_range` doit couvrir le groupe
  du service (sinon : « ping impossible sans droits »). Collecteur 0.19
  ou plus.

<a id="decouverte"></a>
## Sondes : services trouvés sur le LAN

- **Ce que c'est** : les collecteurs cherchent, une fois par jour, les
  services ouverts du LAN (SSH, web, DNS, Proxmox VE et Backup Server,
  Synology, Home Assistant, imprimantes…) et la page Sondes propose d'en
  faire des sondes en un clic (SPEC § 197).
- **Activer** : Réglages › IPAM › « Découverte des services » (coupé par
  défaut ; ne demande pas que l'IPAM soit activé).
- **Doucement** :
  - seulement vers les appareils déjà dans la table ARP du collecteur
    (cocher aussi le scan ping de l'IPAM en trouve davantage) ;
  - une liste fixe de 17 ports TCP, dans le collecteur : le serveur ne
    peut choisir ni les ports ni les adresses ;
  - une simple ouverture de connexion, fermée aussitôt, sans rien
    envoyer ; 4 appareils à la fois, 1 024 au plus.
- **Propositions** : nom de l'IPAM (ou machine du parc) dans le nom de
  la sonde ; un service déjà surveillé n'est pas reproposé ; la sonde est
  faite depuis le collecteur qui l'a trouvé.
- Refusé par un collecteur qui a `MIRADOR_SONDES=non`.

<a id="ipam"></a>
## IPAM : serveurs DHCP et plages

- **Plage presque pleine** : alerte à 90 %, puis à 100 %. Il faut Leazone lu par le collecteur. Les adresses exclues dans
  Leazone ne sont pas connues : une plage avec des exclusions peut être pleine un peu avant 100 %.
- **Serveur DHCP inconnu** : le collecteur demande, toutes les 15 min, qui distribue des adresses. Il n'en prend jamais.
  À allumer en relançant son installation avec `--dhcp` (`--sans-dhcp` pour arrêter).
- **La première fois** : votre propre serveur est « inconnu », sauf si c'est Leazone. Page IPAM, « C'est le mien ».
- **Aucune réponse** : le pare-feu de la machine du collecteur doit laisser entrer le port UDP 68.
- **Limites** : seulement les réseaux où le collecteur a une carte (un VLAN sans lui n'est pas vu). Un faux serveur qui
  copie l'adresse du vrai n'est pas distingué.

<a id="cluster-proxmox"></a>
## Cluster Proxmox

- **Où** : fiche d'un nœud, « Cluster Proxmox ». Nœuds en ligne, quorum, réplications.
- **Comment** : l'assistant root de l'agent lit les fichiers de Proxmox toutes les 5 min. Aucune commande lancée. Il doit
  être à jour (format 14).
- **Alertes** : quorum perdu (2 min, critique), nœud sorti (10 min), réplication ratée deux fois de suite.
- **Cluster de deux nœuds** : un seul nœud arrêté fait perdre le quorum. Un « QDevice » sur une troisième machine l'évite.

<a id="heure"></a>
<a id="heure"></a>
## Mise à l'heure des machines (NTP)

- **Où** : page **Machines › Inventaire**, colonne « Heure (NTP) », avec un filtre ; et fiche machine, onglet Système.
- **Montré** : à l'heure ou non, serveur de temps utilisé, service (chrony, systemd-timesyncd, ntpd, Windows), écart à partir d'une seconde.
- **« arrêtée »** : le système ne se met plus à l'heure. **« décalée »** : plus d'une minute d'écart avec mirador. **« pas lue »** : agent trop ancien, ou rien à lire.
- **Serveur absent** : chrony ou ntpd refuse les questions venues de la machine elle-même (`cmdport 0`, `restrict` sans `127.0.0.1`). L'état reste lu.
- **Windows** : d'après les réglages et le journal du service de temps, relu chaque heure.

- **Alerte** *HeureNonSynchronisee* : le système ne se met plus à l'heure. Elle part avant que l'heure soit fausse :
  Linux le dit environ 9 h après la dernière mise à l'heure.
- **Que faire** : `timedatectl`, puis le service (chrony, systemd-timesyncd, ntpd) et le port UDP 123 en sortie.
- **Pas concernés** : conteneurs (ils ont l'heure de leur hôte), FreeBSD, Linux sans systemd.

<a id="pbs"></a>
## Proxmox Backup Server

- **Ce que c'est** : sur la fiche du PBS (onglet Système), chaque
  datastore avec sa place, et chaque groupe de sauvegarde (vm/100,
  ct/105, host/…, espaces de noms compris) avec la date de sa dernière
  sauvegarde complète et son nombre d'instantanés (SPEC § 198).
- **Comment** : l'agent installé sur le PBS ; son assistant root lit
  `/etc/proxmox-backup/datastore.cfg` et les dossiers des datastores
  toutes les 15 min. Pas d'API, pas de jeton, rien à régler.
- **Nom** : commentaire du groupe dans PBS, sinon le nom de la VM si un
  nœud Proxmox VE du parc la connaît.
- **Alerte** *SauvegardePBSAncienne* : pas de sauvegarde complète depuis
  36 h. Au-delà de 8 jours, le groupe est pris pour abandonné (VM
  supprimée) : plus d'alerte. Sauvegarde hebdomadaire : allonger le seuil
  dans Règles.
- Les tâches de PBS (nettoyage, vérification, élagage, synchronisation)
  sont déjà sur la page Tâches planifiées. « syncjob A → B » : copie entre
  deux datastores du même PBS ; « serveur/A ↔ B » : avec un autre PBS.

<a id="bmc"></a>
## Collecteur : cartes de gestion (iDRAC, iLO, IPMI)

Page du collecteur › onglet Collecte › **Cartes de gestion** › « + Lire
une carte de gestion » (SPEC § 199).

- **Ce qui est lu** : santé globale (système, processeurs, mémoire),
  sous tension ou non, températures, ventilateurs, blocs
  d'alimentation, consommation en watts. Affiché sur la fiche de
  l'équipement (bloc « Matériel »). **Lecture seule** : jamais de marche,
  d'arrêt, ni de console.
- **Compte** : en créer un **en lecture seule** sur la carte :
  - iDRAC : rôle « Read Only » ;
  - iLO : seulement le droit « Login » ;
  - IPMI : privilège « User ».
- **Protocole** :
  - **Redfish** (HTTPS) : cartes récentes (iDRAC 8 et 9, iDRAC 7 au
    firmware 2.40 ou plus ; iLO 5, 6, 7, iLO 4 au firmware 2.30 ou plus ;
    Supermicro X10 et plus ; Lenovo XClarity ; OpenBMC). Adresse :
    `192.168.1.50` ou `https://192.168.1.50:8443`.
  - **IPMI 2.0** (UDP 623) : cartes plus anciennes. Adresse IP seulement
    (pas de nom). « IPMI over LAN » doit être activé sur la carte.
    Mot de passe de 20 caractères au plus.
- **Certificat** (Redfish) : celui de la carte est souvent fait maison.
  Sans empreinte, il n'est pas vérifié ; une fois la carte lue, le bouton
  « Épingler ce certificat » le fixe : un autre sera refusé.
- **Mot de passe** : chiffré sur le serveur, jamais réaffiché. Changer
  l'adresse, le protocole ou l'utilisateur demande de le ressaisir.
- **Intervalle** : 2 min par défaut (1 à 15 min). 20 cartes au plus.
- **Alertes** : *BmcSanteDegradee* (avertissement 10 min),
  *BmcSanteCritique* et *BmcCapteurEnPanne* (critique 5 min),
  *BmcInjoignable* (carte non lue depuis 15 min).
- Un collecteur avec `MIRADOR_SONDES=non` ne lit aucune carte.

Séries : `up`, `mirador_bmc_info`, `mirador_bmc_allume`,
`mirador_bmc_sante{partie}`, `mirador_bmc_capteur_sante{type,capteur}`,
`mirador_bmc_temperature_celsius`, `mirador_bmc_ventilateur`,
`mirador_bmc_puissance_watts`, `mirador_bmc_certificat_info`,
`mirador_releve_erreur{motif}` en cas d'échec.

<a id="vsphere"></a>
## Collecteur : hôtes VMware (ESXi, vCenter)

Page du collecteur › onglet Collecte › **Hôtes VMware** › « + Lire un
hôte VMware » (SPEC § 214.8). L'hôte doit d'abord être un équipement
rattaché au collecteur (bloc « Équipements relevés »).

- **Ce qui est lu**, par l'API vSphere (SOAP, la seule d'un ESXi seul) :
  - chaque VM : allumée ou non, processeurs, mémoire, processeur
    utilisé, système, état des VMware Tools, **instantanés** (nombre et
    date du plus ancien) ;
  - l'hôte : processeur et mémoire utilisés ;
  - les banques de données : taille, place libre, montée ou non.

  Les VM apparaissent dans **Schéma réseau › Hébergement**. Les modèles
  (templates) sont écartés. **Lecture seule** : jamais d'action sur les VM.
- **Compte** : sur l'ESXi (Hôte › Actions › Autorisations), créer un
  utilisateur local et lui donner le rôle **« Lecture seule »**
  (Read-only) à la racine. Sur un vCenter : même rôle, au niveau du
  vCenter, avec « Propager aux enfants ».
- **Adresse** : `192.168.1.30` ou `https://192.168.1.30:443`.
- **Certificat** : celui d'un ESXi est souvent fait maison. Sans
  empreinte, il n'est pas vérifié ; une fois l'hôte lu, le bouton
  « Épingler ce certificat » le fixe : un autre sera refusé.
- **Mot de passe** : chiffré sur le serveur, jamais réaffiché. Changer
  l'adresse ou l'utilisateur demande de le ressaisir.
- **Session** : ouverte une fois, gardée entre deux lectures (pas une
  connexion toutes les 2 min dans les journaux de l'hôte), fermée à l'arrêt.
- **Intervalle** : 2 min par défaut (1 à 15 min). 20 hôtes au plus.
- **Alerte** : *InstantaneAncien* (avertissement) : un instantané (ESXi)
  ou point de contrôle (Hyper-V) de plus de 7 jours. Un instantané qui
  dure grossit sans fin et ralentit la VM.
- Un collecteur avec `MIRADOR_SONDES=non` ne lit aucun hôte.

Séries (job `vsphere`) : `up`, `mirador_vsphere_info`,
`mirador_vsphere_hote_cpu_ratio`, `mirador_vsphere_hote_memoire_octets`,
`mirador_vsphere_banque_octets`, `mirador_vsphere_banque_libre_octets`,
`mirador_vsphere_banque_accessible`, `mirador_vsphere_certificat_info`,
`mirador_invite_*` (format commun des invités),
`mirador_releve_erreur{motif}` en cas d'échec.

<a id="sauvegardes-api"></a>
## Collecteur : serveurs de sauvegarde (Veeam, Commvault)

Page du collecteur › onglet Collecte › **Serveurs de sauvegarde** ›
« + Lire un serveur de sauvegarde » (SPEC § 257). Le serveur doit
d'abord être un équipement rattaché au collecteur.

- **Ce qui est lu**, par l'API REST, en **lecture seule** :
  - chaque travail : dernier résultat, heure de début et de fin,
    prochaine heure prévue, message d'échec, dépôt ;
  - les dépôts (Veeam) ou pools de stockage (Commvault) : taille, place
    libre, en ligne ou non.

  Les travaux arrivent dans **Sauvegardes** (comme Proxmox Backup
  Server) : les suivre pour être prévenu d'un échec ou d'un retard. Les
  dépôts sont dans le bloc « Stockage des sauvegardes ». Jamais d'action :
  ni lancement, ni arrêt, ni réglage.
- **Veeam Backup & Replication** (version 12 ou plus) : adresse du
  serveur de sauvegarde, port **9419** (ajouté si absent). Compte : rôle
  **« Veeam Backup Viewer »** (Menu › Utilisateurs et rôles).
- **Commvault** : adresse du serveur web (Command Center), en `https`.
  mirador essaie `/commandcenter/api`, puis `/webconsole/api`. Compte :
  rôle **« View »** sur les clients à suivre.
- **Résultats** : Veeam « Warning » compte comme réussi (message gardé) ;
  Commvault « Completed w/ one or more errors » compte comme en échec
  (code 2 : des fichiers manquent).
- **Certificat** : sans empreinte, le premier vu est gardé ; « Épingler
  ce certificat » le fixe.
- **Mot de passe** : chiffré sur le serveur, jamais réaffiché.
- **Intervalle** : 5 min par défaut (2 à 60 min). 10 serveurs au plus.
- **Alertes** : *SauvegardeAPIIllisible* (30 min sans lecture),
  *DepotSauvegardePlein* (moins de 10 % libres), *DepotSauvegardeHorsLigne* ;
  et les règles des tâches suivies (en échec, en retard).
- Un collecteur avec `MIRADOR_SONDES=non` ne lit aucun serveur.

Pour tester l'accès depuis la machine du collecteur (remplacer adresse et
compte ; le mot de passe est demandé, il ne reste pas dans l'historique) :

```bash
curl -sk -H 'x-api-version: 1.1-rev0' --data-urlencode grant_type=password --data-urlencode username=LECTURE --data-urlencode "password=$(read -rsp 'Mot de passe : ' p; echo "$p")" https://192.168.1.40:9419/api/oauth2/token | head -c 200
```

Séries (job `sauvegardes_api`, étiquette `logiciel`) : `up`,
`mirador_sauvapi_info`, `mirador_sauvapi_travaux`,
`mirador_sauvapi_certificat_info`, `mirador_depot_octets`,
`mirador_depot_en_ligne`, `mirador_tache_*` (format commun des tâches),
`mirador_releve_erreur{motif}` en cas d'échec.

<a id="hyperv"></a>
## Agent Windows : machines virtuelles Hyper-V

Sur un hôte Windows avec le rôle Hyper-V, l'agent lit les VM dans WMI
(SPEC § 214.8) : état, processeurs, mémoire de démarrage, processeur
utilisé, système invité, services d'intégration (pulsation), **points
de contrôle** (nombre et date du plus ancien). Les VM apparaissent dans
**Schéma réseau › Hébergement**. Seulement des lectures : l'agent
n'appelle jamais une action WMI (ni démarrage, ni arrêt, ni point de
contrôle).

**Droits** : Windows ne laisse lire les VM qu'aux administrateurs et au
groupe local **« Administrateurs Hyper-V »**. L'agent tourne sans droits
(compte `NT SERVICE\mirador-agent`) : par défaut, il voit Hyper-V mais ne
lit rien, et le volet de l'hôte dit « VM non lues : droits à donner au
compte de l'agent ». Pour lire les VM, sur l'hôte, en PowerShell
administrateur :

```powershell
# Groupe « Administrateurs Hyper-V » (S-1-5-32-578, même nom dans toutes les langues)
Add-LocalGroupMember -SID S-1-5-32-578 -Member "NT SERVICE\mirador-agent"
Restart-Service mirador-agent
```

Pour revenir en arrière :

```powershell
Remove-LocalGroupMember -SID S-1-5-32-578 -Member "NT SERVICE\mirador-agent"
Restart-Service mirador-agent
```

- **Ce que ce groupe permet** : il n'existe pas de droit « lecture
  seule » pour Hyper-V. Ce groupe peut aussi démarrer, arrêter, modifier
  ou supprimer les VM. L'agent ne s'en sert pas, mais un agent compromis
  le pourrait : à ne faire que si les VM de cet hôte doivent apparaître.
- **Rythme** : au rythme lent de l'agent (1 min), 7 requêtes WMI.
- **Alerte** : *InstantaneAncien* : un point de contrôle de plus de
  7 jours (y compris un point de contrôle de « récupération » laissé
  par un logiciel de sauvegarde).
- **Pas encore** : la mémoire utilisée par chaque VM (seulement la
  mémoire de démarrage).

Séries : `mirador_hyperv_vms`, `mirador_hyperv_releve_erreur{motif}`
(`droits` ou `wmi`), `mirador_invite_*` (plateforme `hyperv`).

<a id="hyperviseurs-linux"></a>
## Agent Linux : libvirt/KVM, Incus, LXD, nspawn, Podman

L'agent Linux trouve seul les VM et conteneurs de ces hyperviseurs
(SPEC § 214.10). Ils apparaissent dans **Schéma réseau › Hébergement**,
comme ceux de Proxmox. Rien à régler, aucun droit à donner.

- **En marche** : lus par l'agent dans les cgroups du noyau, chaque
  minute : processeur et mémoire utilisés, limites.
- **Liste complète** (VM arrêtées, vCPU, mémoire prévue, système,
  instantanés) : lue par l'assistant root, toutes les 15 min, en lecture
  seule :
  - libvirt/KVM : fichiers XML des VM (`/etc/libvirt/qemu`) et des
    instantanés. Aucune connexion à libvirtd ;
  - Incus / LXD : API locale, par son socket Unix, en GET seulement
    (tous les projets) ;
  - nspawn : machines rangées dans `/var/lib/machines`.
- **Sans assistant root** : seuls les invités en marche, sans instantanés.
- **LXC seul** (sans Incus ni LXD) : conteneurs en marche, nommés « LXC ».
- **Podman** : même relais en lecture seule que Docker (API compatible),
  reconnu tout seul (« Podman » au lieu de « Docker » dans le schéma).
  Le script d'installation monte le socket de Docker : avec Podman, le
  paquet `podman-docker` fournit ce socket, ou donner l'adresse d'un
  relais avec `--docker-proxy` (pas encore essayé sur un vrai Podman).
- **Alerte** *InstantaneAncien* : instantané libvirt ou Incus de plus de
  7 jours.
- **Pas encore** : bhyve et jails (FreeBSD), VM de libvirt en mode
  session (non root), LXC de libvirt.

Vérifier sur l'hôte (sorties à coller dans une nouvelle session si
quelque chose manque) :

```sh
ls /sys/fs/cgroup/machine.slice /sys/fs/cgroup | grep -E 'machine-|nspawn|lxc.payload'
sudo ls /etc/libvirt/qemu /var/lib/libvirt/qemu/snapshot
sudo head -c 2000 /run/mirador-agent/root.json
```

Séries : `mirador_invite_*` (plateformes `libvirt`, `incus`, `lxd`,
`lxc`, `nspawn`), `mirador_conteneurs_moteur_info{moteur,version}`.

<a id="trafic-web"></a>
## Trafic web : journaux d'accès

Module « à activer » (**Réglages › Fonctions**, SPEC § 219).
Coché, l'agent lit les journaux d'accès des serveurs web de la machine
(nginx, Apache, Traefik, Caddy, HAProxy, Nginx Proxy Manager), sur l'hôte
ou dans la sortie des conteneurs. Il compte chaque minute, par site :
requêtes par famille de codes, temps de réponse, volumes. Les lignes
brutes ne quittent jamais la machine.

**Droits** : fichiers sur l'hôte, relancer le script d'installation de
l'agent avec `--trafic-web` (droit de lecture sur les seuls dossiers des
serveurs web). Conteneurs : rien à faire si le journal va vers la sortie
standard.

### Où trouver quoi

| Page | Contenu |
|---|---|
| **Trafic web › Trafic** | chiffres, courbes, sites, carte du monde des requêtes par pays (GeoIP, clic : requêtes du pays ; en direct : chaque seconde), classements, direct ; une ligne orange si une source est à corriger |
| **Trafic web › Requêtes HTTP** | chaque requête, une à une, en direct, avec des filtres ; pause, export CSV |
| **Trafic web › Sources** | tous les journaux trouvés (un tableau, ceux à corriger en haut), cartes « À corriger », machines (exclure), pages de métriques |
| **Réglages › Trafic web** | chemins et adresses des clients, ce qui est gardé, suppression des données |
| **Machine › onglet Trafic web** | dernière heure de la machine : chiffres, sites, sources (si elle en a) |

### À regarder, et comparaison avec la veille

- **Comparé à** : la même heure hier (15 min, 1 h), les 24 h d'avant, les 7 jours d'avant. Rien n'est écrit si le site était inconnu
  ou presque sans visite.
- **« À regarder »** : site qui ne reçoit plus rien (son journal étant toujours lu), plus de 5 % d'erreurs 5xx, trois fois plus ou trois
  fois moins de requêtes, réponses lentes. Ce ne sont pas des alertes : aucun message n'est envoyé.
- **« Masquer »** (administrateurs) : cache cette ligne, pour ce site et cette raison. Site muet ou trafic inhabituel : 14 jours ; erreurs ou
  lenteur : jusqu'à « Remettre », dans « Masqués ». Utile pour un site qui garde ses connexions ouvertes et paraît lent. Les alertes ne changent pas.
- **Courbes** : passer la souris (ou toucher) pour lire les valeurs ; glisser pour zoomer, double-clic pour revenir ; cliquer un code
  (2xx, 5xx…) pour le masquer et voir les autres en grand. Un zoom sur 24 h ou 7 jours montre plus de points. Le lien de la page garde
  le zoom. Plein écran en haut à droite ; semaine d'avant, PNG et CSV dans « ⋯ ».
- **15 min et 1 h** : chiffres, courbes et sites rechargés chaque minute.
- **Temps de réponse** : « > 30 s » = plus long que la plus grande tranche mesurée (« > 2,5 s » tant que l'agent n'est pas à jour).
  Zone grise (ou pointillé, si c'est court) : aucune requête à ce moment, ou des requêtes sans durée (c'est écrit dessus) : leur journal ne
  la donne pas. Une phrase sous la courbe dit pour quelles machines. Trou : rien n'a été relevé. Surface colorée : entre la médiane et
  le p95 ; la valeur écrite est la plus haute. À côté de l'heure : requêtes par minute (un p95 sur trois requêtes ne vaut pas grand-chose). La durée des WebSocket n'est pas comptée, ni celle des agents mirador
  qui attendent leur configuration (40 s, voulu), ni celle des pages de mirador qui se mettent à jour toutes seules.

### Voir chaque requête en direct

Onglet **Requêtes HTTP** : les requêtes arrivent une à une, la plus
récente en haut (les 1 000 dernières restent à l'écran).

- **Filtres** : machine, site, codes (2xx… ou « Erreurs » = 4xx et 5xx),
  méthode, chemin (contient), client (adresse exacte, ou son début
  finissant par « . » : `203.0.113.`), logiciel (navigateurs, robots,
  outils), plus lent que (ms).
- **Cliquer une valeur** du tableau (machine, site, chemin, code,
  client…) l'ajoute aux filtres ; le ✕ d'une puce la retire.
- Le filtre part aux agents : ils envoient **toutes** les requêtes qui
  y passent (200 par seconde et par machine au plus). Sans filtre, sur
  un site très chargé, un échantillon est montré (message orange).
- **Pause** fige l'écran (les requêtes reçues s'affichent à la reprise),
  **Vider l'écran**, **Exporter (CSV)** les lignes à l'écran.
- Arrêt tout seul après 15 min ou 30 s après avoir quitté la page. Rien
  n'est gardé. Chemins sans paramètres, identifiants remplacés par
  « … », adresses selon le réglage (Réglages › Trafic web).
- Changer un filtre ne recharge pas la page : les lignes à l'écran qui
  y passent restent. Sur téléphone, la barre est repliée : bouton
  **Filtres (n)**.
- **Pays** (si la GeoIP est active) : code en deux lettres (`FR`), ou
  clic sur un drapeau.
- **Bloquer** (filtre client = une adresse entière) : commandes
  nftables et iptables à copier et lancer vous-même (mirador ne touche
  à aucun pare-feu), ou **Ajouter à la liste de blocage** si
  la liste est publiée (Flux bloqués › Liste de blocage, où l'on
  peut la retirer).
- **Liste de blocage** (Flux bloqués › Liste de blocage) : mirador propose les
  adresses insistantes, un administrateur coche celles à bloquer.
  **Publier sans confirmation** les bloque toutes seules : déconseillé, une
  adresse source peut être inventée. L'adresse d'où une machine parle au
  serveur n'est jamais bloquée ; celle qu'une machine dit seulement avoir
  reste à confirmer, avec le nom de la machine.
  **Plages** : dès 3 adresses insistantes du même réseau, le `/24` (IPv4) ou
  le `/64` (IPv6) est proposé. Une plage bloque aussi les voisins : toujours à
  confirmer, et jamais proposée si une adresse protégée est dedans.
  **Messagerie** : une adresse avec 20 mots de passe refusés ou plus est proposée aussi (nombre au choix dans les réglages, 0 : non).
  Toujours à confirmer.
  **Réseau d'un utilisateur** : une boîte a été ouverte de là avec succès dans les 30 derniers jours, ou quelqu'un se sert de mirador de là
  (session ouverte, appareil resté connecté). Jamais publiée toute seule ; déjà publiée : dit en haut de « Adresses publiées », avec « Retirer » ;
  bloquer à la main demande de cocher « Bloquer même le réseau d'un utilisateur ».
  **Durée** : 1, 7, 30 jours, toujours, ou auto (7 jours, puis 30 et 90 si
  l'adresse revient). L'**hébergeur** est écrit à côté de chaque adresse.
  Chiffres en haut de la page, barre sous chaque nombre : part du plus bloqué de la liste.
  **Carte** : un rond chiffré pour les pays les plus actifs, l'Europe agrandie dans un coin ; un clic sur un rond filtre la page.
  **Paquets bloqués grâce à la liste** : ceux que vos VPS ont jetés parce que l'adresse est dans la liste. OPNsense lit la liste mais ne
  donne pas ce chiffre. **Blocages des pare-feu** (adresses et plages à confirmer) : tous les blocages de vos pare-feu.
  **Script des VPS** : relit la liste toutes les 15 min. mirador ne répond pas : cinq essais en deux minutes environ, puis le service
  `mirador-blocage` se dit en échec. L'ancienne liste reste en place.
  Même nom dans Cybersécurité (tuile, Attaques, Rapport du mois). Les paquets jetés par la liste sur vos VPS n'y sont pas comptés.
  **Qui lit la liste** : dernière lecture et paquets bloqués par chaque VPS ;
  une alerte part quand un lecteur habituel ne lit plus.
  **Cette adresse est-elle bloquée ?** : taper l'adresse, la page dit si elle
  l'est, par quelle plage et jusqu'à quand. Les adresses qui **ratent souvent
  la connexion SSH** (20 fois, réglable) sont proposées aussi. « Ancien
  script » : à remettre à jour sur ce VPS.
  Supervision par **HetrixTools** : cocher « Ne jamais bloquer les sondes
  HetrixTools » dans les réglages de la liste ; leurs adresses sont relues
  chaque jour (sortie HTTPS vers hetrixtools.com).
  Les VPS lisent la liste sur l'**adresse des agents** (Réglages › Interface,
  adresse d'ingestion) : rien à ouvrir sur l'interface.
- **Créer une alerte** : ouvre une règle pré-remplie (machine, site,
  codes, lenteur) ; régler le seuil, tester, puis enregistrer.
- **Erreurs 5xx (24 h)** : si la case « Garder les erreurs 5xx 24 h »
  est cochée (Réglages › Trafic web, coupée par défaut), les réponses
  5xx sont gardées une par une pendant 24 h (5 000 par machine au plus)
  et se filtrent de même. Décocher les supprime tout de suite.
- Depuis une alerte web (erreurs, lenteur, balayage), un bouton ouvre
  cette page déjà filtrée.

### Compléter un journal

Sur la page **Sources**, chaque source à corriger ou à compléter a sa
carte « À corriger » (lien « Corriger ↓ » dans le tableau) : ce qui
manque et les lignes à copier. Réglages conseillés, reconnus d'office :

- **nginx** (dans `http { }`) :
  ```nginx
  log_format mirador '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time $host';
  access_log /var/log/nginx/access.log mirador;
  ```
- **Apache** :
  ```apache
  LogFormat "%h %l %u %t \"%r\" %>s %O \"%{Referer}i\" \"%{User-Agent}i\" %D %v" mirador
  CustomLog ${APACHE_LOG_DIR}/access.log mirador
  ```
- **Traefik** (configuration statique) :
  ```yaml
  accessLog:
    format: json
    fields:
      headers:
        names:
          User-Agent: keep
  ```
- **Caddy** (dans le bloc du site) : `log { output stdout format json }`.
- **HAProxy** (dans le `frontend`) : `option httplog` et
  `http-request capture req.hdr(Host) len 64` (nom du site).

### nginx de mailcow

Son journal est réglé dans chaque site : ajouter un fichier `site.*.custom` compterait chaque requête deux fois. Il faut changer ses deux
modèles, sur la machine de mailcow :

```bash
cd /opt/mailcow-dockerized/data/conf/nginx/templates
grep -q 'log_format mirador' nginx.conf.j2 || sed -i '/^http {/r /dev/stdin' nginx.conf.j2 <<'FIN'
    log_format mirador '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time $host';
FIN
sed -i -E 's#access_log +/var/log/nginx/access.log( +main)?;#access_log /var/log/nginx/access.log mirador;#' nginx.conf.j2 sites-default.conf.j2
cd /opt/mailcow-dockerized && docker compose restart nginx-mailcow
docker compose exec nginx-mailcow nginx -t
```

- Revenir en arrière : `git checkout data/conf/nginx/templates` (supprime aussi vos autres changements dans ce dossier), puis redémarrer
  `nginx-mailcow`. Après une mise à jour de mailcow, elle a enregistré vos changements : écrire alors
  `git checkout origin/master -- data/conf/nginx/templates`. Supprimer aussi `post_update_hook.sh`, s'il ne sert qu'à cela.
- Déjà fait avant le 28/12 : relancer ces commandes. Les serveurs internes de mailcow (ports 8081, 9081, 9082) restaient sans durée.
- Vider ensuite le format personnalisé dans mirador : ce format est reconnu d'office.

**Garder ce réglage après une mise à jour de mailcow.** `update.sh` garde vos changements, sauf si mailcow a modifié les mêmes lignes. Pour
ce cas, mailcow lance `post_update_hook.sh` à la fin de chaque mise à jour, si ce fichier existe. Regarder d'abord s'il existe déjà : la
commande suivante le remplacerait (ajouter alors son contenu à la main).

```bash
ls -l /opt/mailcow-dockerized/post_update_hook.sh
```

```bash
cat > /opt/mailcow-dockerized/post_update_hook.sh <<'HOOK'
#!/bin/bash
# Remet la durée des requêtes dans le journal de nginx (pour mirador).
cd "$(dirname "$0")/data/conf/nginx/templates" || exit 0
avant=$(cat nginx.conf.j2 sites-default.conf.j2 | sha256sum)
grep -q 'log_format mirador' nginx.conf.j2 || sed -i '/^http {/r /dev/stdin' nginx.conf.j2 <<'FIN'
    log_format mirador '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time $host';
FIN
# Format absent : ne rien changer, sinon nginx ne démarrerait plus.
grep -q 'log_format mirador' nginx.conf.j2 || exit 0
sed -i -E 's#access_log +/var/log/nginx/access.log( +main)?;#access_log /var/log/nginx/access.log mirador;#' nginx.conf.j2 sites-default.conf.j2
apres=$(cat nginx.conf.j2 sites-default.conf.j2 | sha256sum)
[ "$avant" = "$apres" ] || { cd ../../../.. && docker compose restart nginx-mailcow; }
HOOK
```

- L'essayer : `bash /opt/mailcow-dockerized/post_update_hook.sh`. Rien ne s'affiche si le réglage est déjà en place.
- Il ne redémarre nginx que s'il a changé quelque chose, et ne touche à rien si mailcow a trop changé ses modèles.

### Format personnalisé

Ce champ dit à mirador comment lire le journal : il ne change pas la configuration du serveur web.

Un journal nginx ou Apache à un format maison : coller sa ligne
`log_format` ou `LogFormat` (entière, ou la partie entre guillemets) dans
« Ou saisir son format », dans la carte « À corriger » de la source
(page Sources, administrateurs). Le format est
vérifié tout de suite, puis envoyé à l'agent, qui l'essaie avant les
formats reconnus d'office.

- Obligatoire : le code de réponse (`$status`, `%>s`).
- Pris s'ils y sont : adresse, nom du site (`$host`, `%v`), requête,
  durée (`$request_time`, `%D`, `%T`), volumes, logiciel.
- Refusé : deux champs collés sans séparateur, plus de 40 champs, plus de
  1 000 caractères. Le format ne sert qu'à découper la ligne : aucune
  expression régulière, aucune commande.

### Pages de métriques (repli)

Quand aucun journal d'un serveur n'est lisible, l'agent peut lire sa
page de métriques (carte **Pages de métriques** de la page Sources :
choisir la machine, le serveur, l'adresse) :

| Serveur | À activer | Adresse type | Ce qui est compté |
|---|---|---|---|
| Traefik | `--metrics.prometheus=true`, `--metrics.prometheus.addRoutersLabels=true` | `http://127.0.0.1:8080/metrics` | par routeur : codes, durées, volumes |
| Caddy | page d'administration (port 2019), `metrics { per_host }` | `http://127.0.0.1:2019/metrics` | par hôte (ou par serveur) : codes, durées, volumes |
| nginx | `stub_status` dans un `location` | `http://127.0.0.1/nginx_status` | total des requêtes seulement |

- Adresse IP littérale de la machine (`127.0.0.1`) ou du LAN, en `http`,
  sans nom, sans redirection : refusé sinon.
- Lue toutes les 30 s, **seulement** si aucun journal du même serveur
  n'est lu ; l'état est montré à côté (« lue », « pas lue : le journal
  est lu », « injoignable »…).
- Séries marquées `origine="metriques"`. Pas de classements horaires ni
  de requêtes une à une depuis une page de métriques (pas de chemins ni d'adresses).

Vérifier depuis la machine (sortie à coller dans une nouvelle session) :

```sh
curl -s http://127.0.0.1:8080/metrics | grep -c '^traefik_router_requests_total'
curl -s http://127.0.0.1:2019/metrics | grep -c '^caddy_http_request_duration_seconds_count'
curl -s http://127.0.0.1/nginx_status
```
