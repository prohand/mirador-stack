# Aide détaillée de l'interface

Les aides de l'interface tiennent en une ligne. Le détail est ici, rangé par sujet : chaque lien
« En savoir plus › » de l'interface ouvre une section de cette page.

## L'interface et les réglages

Ce chapitre explique comment l'interface se comporte au quotidien, et ce que font les réglages de Mirador lui-même :
sécurité, durée de conservation, clé de signature, page de statut.

### Menu de gauche

Cinq pages restent toujours visibles : Vue d'ensemble, Alertes, Logs, Cybersécurité et Tableaux. Les autres sont rangées dans
trois groupes à déplier : Infrastructure, Réseau et Configuration.

Certaines pages sont des onglets d'une autre :

- **Cybersécurité** réunit les points de sécurité, les flux bloqués et CrowdSec.
- **Logs** contient aussi « Explorer les mesures », si vous avez activé Explorer dans Réglages › Fonctions.
- **Tableaux** a un bouton « Écran mural ». Sur une courbe d'un tableau, le menu « ⋯ » propose « Ouvrir dans Explorer ».

Un clic sur le nom d'un groupe l'ouvre ou le ferme, et ce choix est gardé dans votre navigateur. Le groupe de la page
que vous regardez s'ouvre tout seul. Quand un groupe est fermé, sa pastille additionne les compteurs de ses pages ;
survolez-la pour voir le détail.

« Modifier le menu » permet de changer l'ordre des pages dans un groupe ou d'en masquer. « Par défaut » remet l'ordre
d'origine.

<a id="pages-a-jour"></a>
### Pages à jour toutes seules

Vous n'avez pas besoin de recharger les pages : ce qui change apparaît en quelques secondes. C'est le cas de la Vue
d'ensemble, des Alertes, Machines, Sondes, Conteneurs, Événements, Tunnels, Tâches et Sauvegardes, de l'écran mural,
ainsi que des pages Applications, Certificats, Échéances, Disques, Consommation, Coupures et Domaines.

Les fiches suivent aussi. Pendant une panne, vous pouvez garder ouverte la fiche de l'alerte ou de l'incident : son
état, sa courbe et sa prise en charge restent à jour. Il en va de même pour l'état, les alertes et les valeurs d'une
machine, d'une sonde, d'un conteneur ou d'une application.

Tant que vous êtes en train de saisir, de sélectionner du texte, de donner un code 2FA ou qu'une case est cochée, rien
ne bouge : la mise à jour attend.

Sur la page Conteneurs, le processeur et la mémoire changent chaque seconde. Le bouton « En direct » met l'affichage
en pause. S'il n'apparaît pas, l'agent de la machine est plus ancien que la version 0.52.0.

Si rien ne bouge tout seul, votre proxy retient probablement les réponses. Coupez pour Mirador le
réglage souvent nommé « buffering ». En attendant, la page se recharge quand même régulièrement.

<a id="securite-mode-admin"></a><a id="sécurité--mode-administration"></a>
### Mode administration

Le mode administration évite de retaper le code 2FA à chaque action sensible. Une fois un code juste donné, Mirador ne
le redemande plus pendant la durée réglée : de 1 min à 1 h, 10 min par défaut. Mettez `0` pour couper ce mode ; le
code est alors demandé à chaque action sensible.

Il s'ouvre aussi à la connexion, puisque vous venez de donner votre second facteur. Un bandeau en haut de la page
indique l'heure de fin, et « Quitter » y met fin tout de suite.

Certaines actions demandent toujours le code, même en mode administration :

- Tout ce qui touche à la sécurité des comptes : mots de passe, 2FA, passkeys, utilisateurs.
- « Fermer toutes les autres », qui ferme vos autres sessions.
- L'ajout à la main d'une adresse SSH connue.

<a id="securite-adresses"></a><a id="sécurité--adresses-autorisées"></a>
### Adresses autorisées

Ce réglage limite les adresses depuis lesquelles on peut ouvrir l'interface. Si vous le laissez vide, toutes les
adresses passent. Sinon, écrivez des adresses ou des préfixes séparés par des virgules, par exemple
`192.168.1.0/24, 2001:db8::/32`.

Après un changement, un bandeau en haut de la page vous demande de le **confirmer dans les 2 minutes**. Sans
confirmation, l'ancienne liste revient : une erreur de saisie ne peut donc pas vous enfermer dehors.

<a id="export-configuration"></a>
### Exporter et importer la configuration

Réglages › Export / import donne un fichier YAML avec vos réglages : règles, notifications, conservation, sécurité,
sauvegarde, configuration des agents, machines, modèles et seuils, silences, domaines et interface. Il sert à garder une
trace, à comparer, ou à reprendre une partie sur un autre serveur.

À l'import, vous cochez les parties à appliquer. Mirador donne ensuite le résultat ligne par ligne. Importer deux fois le
même fichier ne double rien.

**Modèles et seuils.** Cette partie contient les modèles appliqués à chaque machine et à chaque groupe, les seuils, les
services attendus et vos modèles personnels. Ceux du fichier remplacent ceux du serveur ; les autres restent. Une machine
que le serveur ne connaît pas est signalée et laissée de côté.

**Mots de passe et clés.** « Exporter sans les secrets » les remplace par `***`. Une adresse à tester qui contient un
jeton est toujours coupée avant le jeton. À l'import sur le même serveur, elle reprend son jeton. Sur un autre serveur,
elle est signalée : saisissez-la dans l'interface. Un fichier exporté avec la version 0.59.0 ou avant peut encore contenir
ce jeton dans la partie « config_agents ».

**Ce qui n'est pas dedans** : comptes, sondes, tableaux, applications, IPAM, schéma réseau et intégrations. Pour changer
de serveur, utilisez une [sauvegarde](sauvegarde-restauration.md), qui contient tout cela.

<a id="conservation-plafonds"></a>
### Conservation des données

Vous choisissez ici combien de temps Mirador garde chaque type de données. Une durée s'écrit `7d`, `30d`, `720h` ou
`1y`. Elle vaut pour tout le parc : on ne peut pas en choisir une différente par groupe, par machine ou par type de
log.

Quand un plafond de taille est atteint, une tâche de fond supprime les données les plus anciennes, par blocs ou
fichiers entiers.

Le journal d'audit et l'historique des alertes sont dans la base. Ils sont purgés une fois par jour et n'ont pas de
plafond de taille ; comptez quelques Mio par an.

**Place des bases.** Supprimer des lignes ne libère pas le disque tout de suite. La place est rendue la nuit, à 4 h
(dans le fuseau des sauvegardes), quand un quart de la base est vide. Cela arrive une fois par semaine au plus, et les
pages peuvent attendre quelques secondes pendant ce temps.

**Messagerie.** Les administrateurs règlent la trace des messages serveur par serveur, de 1 à 30 jours. C'est le même
réglage que sur la page Messagerie. Attention si vous baissez cette durée : les traces les plus anciennes sont
supprimées dans l'heure, sans retour possible. Mirador demande donc une confirmation et le code 2FA. Le bouton
« Valeurs par défaut » ne touche pas à ce réglage.

### Disque du serveur Mirador plein

Les agents gardent leurs mesures et les renvoient dès qu'il y a de la place. Il n'y a rien à redémarrer.

En revanche, on ne peut plus se connecter, car Mirador doit noter le code 2FA utilisé et n'a plus la place de
l'écrire. Une page déjà ouverte continue de marcher.

1. Libérez de la place sur la machine : vieilles images Docker, journaux du système.
2. Raccourcissez ensuite la conservation des données dans Réglages.

<a id="cle-publique"></a><a id="mises-à-jour--clé-publique-de-signature"></a>
### Clé publique de signature

Cette clé sert aux machines à vérifier la signature des mises à jour de l'agent. La commande `mirador-release cle`,
lancée sur votre poste, affiche la clé **publique** à coller ici. La clé privée ne quitte jamais votre poste.

À l'installation d'un agent, le script récupère la clé publique sur le serveur et l'écrit dans
`/etc/mirador-agent/cles-publiques.txt`. Ce fichier appartient à root et l'agent ne peut pas le modifier.

Changer la clé dans l'interface **ne change donc rien** sur les machines déjà installées. Pour elles, relancez le
script avec `--cle-publique`. Vous pouvez enregistrer deux clés au plus, l'actuelle et la suivante, ce qui permet de
passer de l'une à l'autre.

<a id="nouvelle-cle"></a>
### Nouvelle clé de signature

La clé actuelle (Ed25519) sera remplacée courant 2027 par une clé double, ECDSA P-384 et ML-DSA. Les machines y passent
seules, sans relancer le script :

1. Prenez le fichier `mirador-nouvelle-cle.json` dans la version sur GitHub. Il y est dès que cette version est signée des
   deux façons, et ce n'est pas un secret. Si vous signez vous-même vos versions, la page
   [Version officielle ou votre propre version](distribution.md#nouvelle-cle) dit comment le créer.
2. Collez son contenu ici, **avant de mettre les agents à jour**. Le serveur vérifie qu'il est signé par la clé actuelle,
   et ne peut pas en fabriquer un.
3. Mettez les agents à jour. Chaque machine prend la nouvelle clé en même temps que la version.

Agents déjà à jour quand vous collez le document : ils restent « En attente » et prennent la clé **à la version
suivante**. Il n'y a rien à refaire, et rien ne presse : l'ancienne clé marche encore.

Rien ne change avant la première version signée des deux façons. Chaque machine prend alors la nouvelle clé avec cette
version. Ensuite, elle exige les deux nouvelles signatures et refuse une version signée avec l'ancienne clé seulement.

Le script d'installation suit les mêmes règles : relancé sur une machine sans mise à jour automatique, il pose la nouvelle
clé. Il vérifie la signature P-384 ; il lui faut OpenSSL 3.5 pour vérifier aussi ML-DSA.

La page montre combien de machines ont la nouvelle clé. Les autres sont rangées par raison :

| Raison | Que faire |
|---|---|
| Mise à jour en échec | Lisez la raison dans la liste des machines, corrigez, puis « Réessayer ». |
| Autre nouvelle clé | Relancez le script d'installation sur la machine avec `--cle-publique`. |
| Sans contact depuis plus de 24 h | Remettez la machine en marche : la clé arrive ensuite avec une mise à jour. |
| Mises à jour automatiques coupées | Relancez le script d'installation sur la machine. |
| Agent trop ancien | Rien, s'il se met à jour seul : il prend la clé à la version suivante. Sinon, relancez le script. |
| En attente | Rien : la clé arrive avec la prochaine version signée par elle, même si l'agent est déjà à jour. |
| Mise à jour du serveur | Relancez `installer-maj-serveur.sh` sur le serveur, une fois une version signée par la nouvelle clé publiée. |

Les agents Windows et FreeBSD ne sont pas concernés : leurs versions ne sont pas signées.

« Retirer » arrête la transmission. Les machines qui ont déjà la nouvelle clé la gardent. Pour qu'une machine l'oublie,
retirez d'abord la clé ici, puis relancez le script sur la machine avec `--cle-publique`.

<a id="panneau-requetes"></a><a id="tableaux--requêtes-dun-panneau"></a>
### Requêtes d'un panneau

Un panneau de tableau de bord accepte 12 requêtes au plus. Les lignes vides sont ignorées, et chaque enregistrement
ajoute deux lignes libres.

- Dans une requête, vous pouvez utiliser la variable `$__rate_interval` et les filtres du tableau, par exemple
  `instance=~"$instance"`.
- Dans une légende, écrivez le nom d'une étiquette entre accolades : `{{instance}}`, `{{device}}`…

<a id="statut"></a>
### Page de statut publique

Cette page montre à vos utilisateurs si vos applications fonctionnent, sans leur donner de compte. Elle se règle dans
Réglages › Page de statut, où vous choisissez son titre et cochez les applications à montrer.

Pour chaque application, on y voit :

- Son état du moment : « Fonctionne », « Perturbé » ou « En panne » ; « État inconnu » si Mirador n'a aucune mesure
  depuis 15 minutes et aucune alerte en cours pour elle.
- Sa disponibilité sur 90 jours, avec une barre par jour.
- Les incidents des 14 derniers jours.

Elle ne montre jamais les noms des machines, les adresses IP, les messages d'alerte ni les logs.

**Accès.** L'adresse secrète `/status/<jeton>` suffit pour la lire, même depuis une adresse absente de la liste des
adresses autorisées. Si elle a trop circulé, « Nouvelle adresse » en crée une autre et l'ancienne ne marche plus. Pour
couper la page, décochez « Activée ».

**Calcul de la disponibilité.** Il se fait à partir de l'historique des alertes « Application en panne ». Une période
perturbée compte comme disponible, mais le jour apparaît en orange.

<a id="domotique"></a>
### Domotique : lire l'état de Mirador

Home Assistant, Gladys ou un script peuvent demander à Mirador combien d'alertes sont en cours, combien de machines
sont hors ligne, et si une sonde ou une sauvegarde est en échec. C'est de la lecture seule : rien ne peut être changé
par cet accès. Il est coupé au départ.

1. Ouvrez Réglages › Domotique, puis « Créer un jeton et activer ». Le code 2FA est demandé.
2. Copiez le jeton tout de suite : il n'est montré qu'une fois. Mirador n'en garde qu'une empreinte.
3. La page donne les exemples à coller, déjà remplis avec votre adresse.

La réponse contient des nombres. Pour avoir aussi les noms des machines et des alertes, cochez « Donner aussi les noms
des machines et des alertes » : ne le faites que si vous faites confiance à l'appareil qui lit.

| Champ | Ce que c'est |
|---|---|
| `status` | `ok`, `warning` (un avertissement en cours) ou `critical` (une alerte critique en cours) |
| `alerts.total` | Alertes à traiter. Les prises en charge sont à part, dans `alerts.acknowledged` |
| `machines.online`, `machines.offline` | Machines qui répondent, machines muettes |
| `probes.failing`, `containers.failing` | Sondes en échec, conteneurs en problème |
| `tasks.failing`, `backups.failing` | Tâches et sauvegardes en problème |

**Qui peut lire.** Il faut le jeton **et** une adresse autorisée dans Réglages › Sécurité, si vous y avez mis une liste.
Ajoutez-y l'adresse de votre box domotique si besoin.

**À quel rythme.** Une lecture par minute suffit. Mirador garde sa réponse 10 secondes et refuse au-delà de 60 lectures
par minute depuis la même adresse.

**Ce que répondent les refus.** 404 : l'accès est coupé. 401 : mauvais jeton. 403 : adresse pas autorisée. 429 : trop
de lectures. 503 : Mirador n'a pas pu faire le compte ; il le dit plutôt que d'annoncer que tout va bien.

**Avec Gladys.** Dans une scène, ajoutez l'action « Faire une requête HTTP » en GET, avec l'en-tête `Authorization`. Lancez
un essai : les champs de la réponse sont ensuite proposés dans les actions suivantes.

<a id="arrets"></a>
### Si Mirador s'arrête ou rencontre une erreur

**Une partie de Mirador tombe en erreur.** Elle repart toute seule, le reste continue. La page Santé de Mirador le
montre pendant un jour, et un message part sur vos canaux (un par heure au plus pour la même partie).

**Mirador s'arrête tout seul.** À son retour, il vous prévient : l'heure, la durée sans surveillance et la cause.
La page Santé de Mirador garde les derniers arrêts, dans « Arrêts de Mirador » :

- **Mise à jour**, **arrêt demandé** : rien à faire.
- **Erreur du programme** : le nom de la fonction est écrit à côté. Le détail complet est dans le fichier
  `plantage-dernier.txt` du dossier des données ; joignez-le à votre signalement.
- **La machine a redémarré brutalement** : coupure de courant, ou redémarrage forcé.
- **Arrêté net** : souvent un manque de mémoire, ou un `docker kill`.

L'heure d'un arrêt imprévu est juste à une minute près.

**Un agent ou le collecteur rencontre une erreur.** Seul le relevé en cause s'arrête, puis il reprend. Si le programme
entier s'arrête trois fois en 5 minutes, il attend 5 minutes avant de reprendre. Tout est écrit sur la fiche de la
machine, onglet Activité, dans « Erreurs de l'agent ». Une alerte part après trois arrêts imprévus en une heure.

## Les machines

Ce chapitre suit la vie d'une machine dans Mirador : installer l'agent, l'accepter, savoir ce qu'il relève, puis lire
ses pages (disques, inventaire, changements, échéances).

<a id="installation-agent"></a>
### Installer un agent

La page Machines › Ajouter une machine vous donne une commande à coller sur la machine. Le script reconnaît le
processeur (amd64 ou arm64), télécharge l'agent depuis votre serveur et vérifie son empreinte.

Il passe par l'adresse d'**ingestion**, celle qui est réservée aux agents, et non par l'adresse de l'interface. Elle
se règle dans Réglages › Interface. Si un nginx protège cette adresse, la machine doit y être autorisée.

Le jeton de la commande ne sert qu'une fois et finit par expirer. Il passe par la variable `MIRADOR_JETON`, donc il
n'apparaît pas dans la liste des processus. Gardez aussi l'espace au début de la ligne : il évite que la commande
reste dans l'historique de bash.

| Votre cas | Ce qu'il faut faire |
|---|---|
| La machine n'a pas curl | Téléchargez le script avec `wget -O mirador-agent-install.sh …` |
| La machine n'a pas accès au serveur pour télécharger | Copiez le binaire dessus, puis ajoutez `--binaire FICHIER` |
| Vous voulez des mises à jour automatiques | Ajoutez `--auto-update` ; ce choix est gardé sur la machine |
| Vous préférez mettre à jour vous-même | Relancez le script pour changer de version |

Les mesures et les logs se règlent ensuite pour une machine, un groupe ou tout le parc, dans Machines › Agents ›
Configuration des agents. « Métriques de la machine » est dans « Ce qui est relevé », « Logs du journal » et « Logs
Docker » sont dans « Logs ». Un champ vide montre en gris la valeur utilisée et, dessous, d'où elle vient.

<a id="machines-en-attente"></a>
### Machines en attente d'approbation

Une nouvelle machine ne peut rien envoyer tant que vous ne l'avez pas approuvée. Les demandes sont en haut de la page
Machines, une par ligne, de la plus ancienne à la plus récente. Au-delà de 5, un lien « Voir les N autres » affiche le
reste.

Avant de cliquer sur « Approuver », corrigez au besoin le nom, le site, le type et le groupe directement sur la ligne.
Approuver donne un jeton à la machine : mieux vaut donc regarder les demandes une par une. S'il y en a plusieurs et
que vous les reconnaissez toutes, un bouton en bas de la liste les approuve d'un coup. Chacune garde alors le site, le
type et le groupe qu'elle a déjà.

Deux pastilles orange peuvent attirer votre attention. Ce sont de simples indices : rien n'est bloqué.

- **« Nom à changer ? »** : la machine s'est présentée avec un nom trop courant (`debian`, `ubuntu`, `localhost`,
  `raspberrypi`, `pve`, `vps-…`, `ip-…`…). Une alerte « debian ne répond plus » ne vous dirait pas de quelle machine
  il s'agit, et un second `debian` serait refusé.
- **« Adresse inconnue »** : aucune machine approuvée n'a été vue sur ce réseau (même /24 en IPv4, même /64 en IPv6).
  C'est normal chez un nouvel hébergeur. Si vous n'attendiez pas de machine, refusez-la : le jeton a peut-être fuité.
  La toute première machine n'est jamais signalée.

<a id="machines--les-problèmes"></a>
### Machines à regarder

Une machine est « à regarder » quand elle est muette, qu'elle a une alerte en cours, que son disque est bientôt plein
ou que la mise à jour de son agent a échoué. Vous retrouvez le même nombre dans la case « À regarder », dans le filtre
« Problèmes » et à côté de chaque site. La raison est écrite sur la machine ; si c'est une alerte, un clic l'ouvre.

Deux autres compteurs ne signalent pas une panne :

- **« À mettre à jour »** : des paquets de sécurité sont à installer. Ces machines sont comptées à part.
- **« À valider »** : l'agent a trouvé quelque chose de nouveau à surveiller. C'est le chiffre orange du menu.

<a id="collecte-machine"></a><a id="machine--ce-qui-est-relevé"></a>
### Ce qui est relevé sur une machine

Vous choisissez ce que l'agent envoie. « Système » comprend toujours le processeur et la mémoire. Les disques virtuels
(loop, ram, dm-…), les interfaces internes (docker, veth, lo…) et les montages système n'apparaissent pas dans la
liste ; ces exclusions se règlent dans Machines › Agents › Configuration des agents, « Disques et réseau laissés de côté ».

« Retirer » arrête l'envoi d'une mesure, et donc les alertes qui en dépendent. L'historique déjà reçu reste.

L'agent applique vos choix à sa prochaine demande, dans les 5 min. Il reçoit seulement une liste de réglages, jamais
une commande à exécuter. Chaque changement est inscrit dans le journal d'audit.

**Intervalle de collecte.** Il va de 10 s à 1 min, 30 s par défaut. Un intervalle plus long fausserait les courbes et
les alertes : un ancien réglage au-delà de 1 min est ramené à 1 min. L'alerte « Agent muet » attend que deux relevés
manquent, et au moins 1 min, avant de partir.

<a id="place-disque"></a>
### Ce qui remplit les disques

Quand un disque se remplit, Mirador vous montre les dossiers et les fichiers qui prennent la place. C'est dans
l'onglet Système de la page d'une machine ; depuis une alerte de disque plein, le bouton « Ce qui remplit le disque »
y mène directement. Cela ne marche que sous Linux.

L'agent lit les disques une fois par nuit, entre 2 h et 5 h (heure de la machine). Si un disque prend d'un coup au
moins 1 Go et 5 % de sa taille, il est relu sans attendre la nuit, toutes les 2 h au plus. Une lecture arrêtée en
route n'est retentée que la nuit suivante. La première fois, comptez environ une demi-heure après la mise à jour de
l'agent. La colonne « Depuis hier » se remplit le lendemain.

Vous voyez les dossiers et les fichiers d'au moins 100 Mo qui pèsent au moins 1 % de la place prise, sur cinq niveaux
de dossiers au plus. Les partages réseau et les disques en mémoire ne sont pas lus.

**Vie privée.** Aucun contenu n'est lu. Dans `/home`, la liste s'arrête un niveau sous le dossier de chaque personne
et ne donne aucun nom de fichier. Ailleurs, un fichier n'est nommé que s'il est technique : log, archive, base, disque
de VM…

**De la place prise sans qu'on la retrouve.** Il s'agit souvent d'un log supprimé qu'un programme garde ouvert.
`sudo lsof +L1` vous donne son nom ; la place revient quand ce programme redémarre.

**Couper cette lecture.** Écrivez `MIRADOR_PLACE_DISQUE=non` dans `/etc/mirador-agent/agent.conf`.

<a id="disques"></a>
### Disques

La page Machines › Inventaire › Disques réunit tous les disques du parc, les plus abîmés en tête. Elle vous aide à en
changer un avant qu'il lâche. Gardez quand même des sauvegardes : un disque peut tomber en panne sans aucun signe.

Les valeurs viennent de SMART. Sur une machine physique, c'est l'assistant root de l'agent qui les lit, avec
`smartmontools`. Celles des NAS Synology arrivent par SNMP.

| État | Ce que Mirador a vu | Que faire |
|---|---|---|
| « À remplacer » | Des secteurs illisibles, des secteurs remplacés en hausse sur 28 jours, ou une réserve de SSD presque finie | Changer le disque |
| « À surveiller » | Quelques secteurs remplacés mais stables, un disque chaud, ou des erreurs de câble en hausse | Garder un œil dessus ; pour des erreurs de câble, changer d'abord le câble |

En cas de doute, lancez `smartctl -t long` sur la machine : ce test dure plusieurs heures et ne présente pas de
danger. `smartctl -a` montre ensuite le résultat. Mirador ne lance pas ces commandes lui-même.

Le modèle « Physique » vous alerte en cas de secteurs illisibles, de nouvelles erreurs non corrigées, ou quand la
réserve d'un disque NVMe passe sous 20 % (seuil réglable).

- **Disque en veille** : Mirador ne le réveille pas pour le lire. La page montre ses dernières valeurs connues pendant
  7 jours.
- **Disque derrière une carte RAID** : la carte cache souvent les disques. Regardez alors la page de la carte de
  gestion (iDRAC, iLO…).

<a id="comparer"></a>
### Comparer deux machines

Servez-vous de cette page quand deux machines devraient être identiques et que l'une va moins bien que l'autre. Ouvrez
Machines › Inventaire › Comparer, ou cliquez sur « Comparer » depuis la page d'une machine. Les deux doivent avoir un
agent.

Mirador compare le système, le noyau, le matériel, l'agent, les mises à jour, les services lancés au démarrage, les
conteneurs et leur image. Les administrateurs voient en plus les ports ouverts à tout le réseau et les réglages de
l'agent. L'usage des 7 derniers jours est affiché à côté, mais n'est jamais compté comme une différence.

Deux choses ne sont pas comparées :

- La liste de tous les paquets installés, parce que l'agent ne l'envoie pas.
- Les réglages qui peuvent contenir un secret : sondes des modèles, collecteur, masquage des logs.

<a id="inventaire"></a><a id="machine--inventaire"></a>
### Inventaire

La page Machines › Inventaire liste le matériel et le système de tout le parc. Vous pouvez y chercher un modèle, un
système, un BIOS ou un serveur de temps, voir la [mise à l'heure](#heure) de chaque machine, et tout exporter en CSV.

L'agent lit ces informations une fois par heure, sans lancer de programme. Il trouve le fabricant, le modèle, le type
de châssis, la carte mère et le BIOS dans `/sys/class/dmi`, le système dans `/etc/os-release` et le processeur dans
`/proc/cpuinfo`. Sous Windows, tout vient du registre. Il faut un agent 0.19 ou plus récent, 0.40 sous Windows.

Le numéro de série n'est pas relevé. Les valeurs vides ou de remplissage (« To Be Filled By O.E.M. ») sont retirées.
Une VM affiche ce que son hyperviseur annonce : « QEMU », « VMware »…

**Garantie et fin de support.** Elles sont sur la fiche de la machine, dans l'onglet Système. Mirador trouve la fin de
support d'après le système (Debian, Ubuntu, Red Hat et dérivés, Proxmox, Windows…). Si vous saisissez une date, c'est
elle qui compte. La garantie se saisit toujours à la main. Pour tout couper, allez dans Réglages › Fonctions.

<a id="notes-machine"></a><a id="machine--notes"></a>
### Notes d'une machine

Notez ici ce qu'il est bon de savoir le jour d'une panne : le rôle de la machine, son emplacement, qui appeler, où
trouver la clé du local. Les notes s'affichent au-dessus des onglets de la machine et sur la page de ses alertes.

Les administrateurs les écrivent, en texte libre de 4 000 caractères au plus. Tant qu'il n'y en a pas, le champ se
trouve dans l'onglet Réglages. Le journal d'audit retient qui les a changées, pas ce qui a été écrit.

**N'y mettez pas de mot de passe.** Tous les comptes qui voient la machine lisent ses notes, et elles sont copiées
dans les sauvegardes et dans l'export de la configuration.

<a id="certificats-agent"></a><a id="machine--certificats-surveillés"></a>
### Certificats surveillés sur une machine

L'agent surveille la date de fin des certificats rangés dans les fichiers de la machine. Il cherche toujours à ces
endroits :

- `/etc/letsencrypt/live/*/cert.pem`
- `/etc/ssl/local/*.crt` et `/etc/ssl/local/*.pem`
- `/etc/pve/local/pveproxy-ssl.pem`
- `/etc/proxmox-backup/proxy.pem`

Vous pouvez ajouter jusqu'à 20 chemins. Chacun doit :

- Se trouver sous `/etc`, `/opt`, `/srv`, `/var/lib` ou `/usr/local`.
- Finir par `.pem`, `.crt`, `.cer` ou `.cert`.
- Contenir 3 jokers `*` au plus.
- Ne jamais désigner une clé privée.

L'assistant root les lit à son prochain passage, dans les 15 min. Une machine peut refuser les chemins ajoutés depuis
l'interface : écrivez `MIRADOR_CERTIFICATS_DISTANTS=non` dans son fichier local.

<a id="heure"></a>
### Mise à l'heure des machines (NTP)

Mirador vérifie que chaque machine se met bien à l'heure. Regardez la colonne « Heure (NTP) » de la page Machines ›
Inventaire, qui a son filtre, ou l'onglet Système de la fiche d'une machine.

Vous y voyez le serveur de temps utilisé, le service (chrony, systemd-timesyncd, ntpd ou celui de Windows) et l'écart,
à partir d'une seconde.

| État | Ce que ça veut dire |
|---|---|
| « arrêtée » | Le système ne se met plus à l'heure |
| « décalée » | L'écart avec Mirador dépasse une minute |
| « pas lue » | L'agent est trop ancien, ou il n'y a rien à lire |

Si l'état est connu mais que le serveur de temps manque, chrony ou ntpd refuse les questions venues de la machine
elle-même (`cmdport 0`, ou `restrict` sans `127.0.0.1`).

L'alerte *HeureNonSynchronisee* part quand le système ne se met plus à l'heure, avant que l'heure soit fausse : Linux
le signale environ 9 h après la dernière mise à l'heure. Si vous la recevez :

1. Lancez `timedatectl` sur la machine.
2. Vérifiez le service de temps : chrony, systemd-timesyncd ou ntpd.
3. Vérifiez que le port UDP 123 est ouvert en sortie.

Sous Windows, l'état vient des réglages et du journal du service de temps, relus chaque heure. Les conteneurs, FreeBSD
et les Linux sans systemd ne sont pas concernés ; un conteneur a l'heure de son hôte.

<a id="failles-cve"></a><a id="mises-à-jour--failles-corrigées-cve"></a>
### Failles corrigées par les mises à jour (CVE)

Mirador peut vous dire quelles failles corrige chaque mise à jour de sécurité en attente, et si elles sont graves. La
liste est dans le bloc Paquets de la machine, avec un lien vers la fiche Debian ou Ubuntu de chaque CVE. Seuls Debian
et Ubuntu sont couverts. Installer la mise à jour reste à votre charge.

C'est **désactivé par défaut**, car le serveur doit interroger un service extérieur. Pour l'activer, cochez « Failles
corrigées par les mises à jour (CVE) » dans Réglages › Fonctions. Le serveur envoie alors à `api.osv.dev` le nom et la
version des paquets à mettre à jour, ainsi que la distribution. Il n'envoie jamais le nom ni l'adresse d'une machine.
Si vous décochez la case, tout ce qui a été lu est supprimé.

Le serveur doit pouvoir joindre `https://api.osv.dev` et `https://www.cisa.gov` en sortie. La première liste arrive
dans l'heure, puis chaque mise à jour est vérifiée une fois par jour. Le noyau Linux corrige souvent des centaines de
failles : sa gravité se complète sur plusieurs heures.

La gravité est la priorité donnée par Ubuntu, à défaut la note CVSS 3, à défaut l'urgence donnée par Debian. Si rien
n'est encore évalué, vous lisez « gravité inconnue ».

**Failles déjà exploitées.** Commencez par celles-là. Elles figurent dans la liste publique de la CISA, qui recense
les failles réellement utilisées par des attaquants. Mirador télécharge cette liste une fois par jour sans rien
envoyer, et l'alerte « FailleExploiteeACorriger » vous prévient.

<a id="changements"></a>
### Changements

Le bloc Changements de la page d'une machine liste ce qui a changé sur les 7 derniers jours :

- Les paquets installés ou mis à jour, que l'agent lit dans `/var/log/dpkg.log`.
- Les redémarrages et les changements de noyau.
- La version de l'agent.
- Les conteneurs recréés ou redémarrés à la main.
- Les réglages faits dans Mirador pour cette machine.

Les 5 plus récents sont affichés, les autres sont repliés. Les changements identiques du même jour sont regroupés
(×N), et un détail long, comme une liste de paquets, se déplie d'un clic. Le bloc est ouvert d'office s'il y a eu un
changement depuis 24 h.

Vous retrouvez ces changements à deux autres endroits :

- **Sur les courbes** de la machine et des tableaux de bord, en traits pointillés. Survolez un trait pour lire son
  nom ; il commence par celui de la machine quand la courbe en montre plusieurs (« web1 — Paquets : … »).
- **Sur la page d'une alerte**, dans le bloc « Changements avant l'alerte », qui couvre les 24 h avant son début. Ils
  sont aussi en pointillés sur sa courbe.

<a id="habitudes"></a>
### Inhabituel pour cette heure-ci

Une sauvegarde qui charge le disque chaque nuit est normale la nuit, mais pas l'après-midi. Mirador apprend donc ce
qui est habituel à chaque heure de la journée pour le processeur, la mémoire, le réseau et le disque de chaque
machine, d'après les 14 derniers jours. Il lui faut environ 5 jours d'historique pour commencer.

Sur les courbes CPU et Mémoire d'une seule machine, la zone grise montre ce qui est habituel à cette heure-ci.

Deux alertes, de gravité « info », s'en servent :

- *Inhabituel* : la moyenne des 15 dernières minutes reste bien au-dessus de l'habitude pendant 30 min. L'écart doit
  être d'au moins 20 points de CPU, 15 points de mémoire, 20 Mbit/s de réseau ou 20 Mo/s de disque.
- *InhabituelBas* : le trafic réseau reste sous le quart de son niveau habituel. Seules les machines habituellement
  actives sont suivies.

Leur délai et leur gravité se changent dans Configuration › Règles, où vous pouvez aussi les couper.

<a id="carnet"></a>
### Carnet d'interventions

Le carnet sert à noter ce que Mirador ne peut pas voir seul : un disque changé, un câble déplacé, un réglage du
pare-feu. Il est sur la page d'une machine, dans Activité › Carnet d'interventions.

Chaque ligne apparaît ensuite en pointillés sur les courbes de la machine, et dans « Changements avant l'alerte » si
elle date des 24 h précédentes. La date proposée est celle du moment ; vous pouvez en mettre une passée, et la mention
« noté plus tard » s'ajoute.

Les administrateurs écrivent et retirent les lignes. Tous les comptes qui voient la machine peuvent les lire : n'y
mettez pas de mot de passe.

Une ligne fait 500 caractères au plus, et une machine peut en avoir 2 000. Elles sont gardées jusqu'à la suppression
de la machine. Elles font partie de la sauvegarde du serveur, mais pas de l'export de la configuration.

<a id="echeances"></a>
### Échéances

La page Machines › Inventaire › Échéances réunit tout ce qui a une date de fin, de la plus proche à la plus
lointaine : certificats (vus par les sondes HTTPS ou lus par l'agent), domaines, fins de support, garanties, versions
de bases de données et départs prévus.

Une ligne est rouge à moins de 7 jours ou une fois la date passée, orange à moins de 30 jours. Pour un certificat,
l'orange n'arrive qu'à 14 jours, parce que beaucoup se renouvellent tout seuls.

- **Garantie** : écrivez-la sur la page de la machine. Elle disparaît de la liste 30 jours après sa fin.
- **Départs** : ils se règlent dans Cybersécurité › Personnes, et seuls les administrateurs les voient ici.
- **« renouvelé tout seul »** : c'est ce que vous avez noté sur la page du domaine.
- **Date fausse** : corrigez-la sur sa page d'origine, en suivant le lien de la ligne.

#### Contrats, licences, abonnements

Les administrateurs peuvent ajouter leurs propres dates, en bas de la page Échéances, avec « Ajouter un contrat, une
licence, un abonnement ».

Pour chacune, choisissez quand être prévenu : de 7 à 90 jours avant (30 par défaut), ou jamais. L'alerte est un
avertissement, de la règle `EcheanceProche`, et passe par vos notifications habituelles. Si vous cochez « se
renouvelle tout seul », elle part quand même, pour que vous puissiez résilier à temps.

Une fois le contrat renouvelé, cliquez sur « + 1 an » : la date passe au même jour de l'année suivante et l'alerte se
ferme. Sans renouvellement, l'alerte s'arrête 7 jours après la date, et la ligne reste en rouge sur la page.

**N'y écrivez ni mot de passe ni clé de licence** : tous les comptes qui voient la page lisent ces lignes.

## Les alertes et les notifications

Ce chapitre a deux parties. La première aide à comprendre une alerte et à la suivre ; la seconde règle qui reçoit les
messages, par quel canal et avec quel texte.

<a id="page-regles"></a>
### Page Règles

Configuration › Règles range vos règles d'alerte en plusieurs parties.

| Partie | Ce qu'elle contient |
|---|---|
| À regarder | Les groupes avec une alerte en cours, une erreur, ou une règle qui ne reçoit plus ses mesures |
| Mes règles | Celles que vous avez créées ou importées |
| Générales | Celles de Mirador pour tout le parc, par exemple « Attaques web ». Elles se règlent dans la règle |
| Par type de machine | Celles des modèles de surveillance (Linux, Windows, Docker, NAS…), pour les machines qui portent le modèle. Elles se règlent dans le modèle |
| Rien à surveiller chez vous pour l'instant | Les groupes sans aucune mesure, par exemple les onduleurs si vous n'en avez pas |

**Colonne « 7 jours ».** Elle compte les alertes des 7 derniers jours, celles encore en cours comprises. Cliquez sur le
chiffre pour les voir. Une règle qui sonne souvent a sans doute un seuil trop bas.

**« Mesure introuvable ».** Une de vos règles attend une mesure que Mirador ne reçoit pas : elle ne sonnera jamais. Le nom
est peut-être mal écrit, ou la règle vient d'une ancienne supervision. Corrigez-la ou supprimez-la.

**Page d'une règle.** Le haut de la page dit si elle sonne en ce moment, d'où elle vient et ses dernières alertes. C'est
aussi là qu'on la désactive. Une règle posée par un modèle se règle dans ce modèle.

**Changer un seuil depuis l'alerte.** Sur la page d'une alerte en cours, cliquez sur « Régler ». Entrez le nouveau seuil,
puis choisissez pour qui : la machine, son groupe ou tout le parc. Les machines et les groupes qui ont déjà leur propre
valeur la gardent. « Revenir à la valeur d'origine » annule votre réglage. Le changement est pris en compte sous une
minute. Les seuils de tout le parc se retrouvent dans la page Modèles.

Cela marche aussi pour OPNsense, le NAS Synology et les équipements UniFi : processeur, mémoire, disque, températures,
pertes de paquets…

Une alerte fournie par Mirador sans modèle (file d'attente des mails, sauvegarde trop ancienne, domaine qui expire…) a la
même case. Son seuil vaut alors pour tout le parc. Si vous avez réécrit l'expression de la règle, « Régler » ouvre la
règle.

**Taille de la table d'états d'OPNsense.** L'alerte « table d'états presque pleine » compare avec 605 600 états. Votre
pare-feu a peut-être une autre taille. Lancez cette commande sur OPNsense et lisez la ligne « states » :

```bash
pfctl -sm
```

Si le nombre est différent, écrivez-le dans la page Modèles › OPNsense, à « Taille de la table d'états ».

**« Remplacée par le modèle ZFS (2 machines) ».** Le modèle a sa propre règle pour le même problème. Sur ces machines, seule
celle du modèle sonne ; ailleurs, la règle fournie sert encore. Vous n'êtes donc pas alerté deux fois.

**Nouvelle règle.** Choisissez d'abord ce que vous voulez surveiller (CPU, mémoire, disque, service…), puis remplissez le
formulaire. « Personnalisée » ouvre le formulaire complet, avec l'expression PromQL.

**Modifications.** Cet onglet ouvre le journal d'audit sur les règles : qui a créé, modifié ou désactivé quoi, avec
l'ancienne et la nouvelle valeur. La recherche accepte le nom affiché et le nom technique.

<a id="alerte--voir-les-logs-dorigine"></a>
### Retrouver les logs d'une alerte

Quand une alerte vient des logs, sa page a un lien « Logs qui ont déclenché l'alerte ». Il ouvre la page Logs avec la
machine, l'adresse (ou votre recherche) et l'heure déjà choisies. Vous le trouvez sur les attaques web, les connexions
SSH et Windows, les mots de passe de messagerie volés et vos propres alertes sur les logs.

Pour un conteneur, le lien s'appelle « Logs du conteneur à ce moment ». Il couvre les 15 min avant l'alerte et l'heure
qui suit.

Si la page indique « Lignes d'origine absentes », il y a deux explications possibles :

- Le journal est lu et compté sur la machine sans être envoyé. C'est le cas du fichier d'un serveur web.
- Les lignes ont déjà été supprimées. Leur durée se règle dans Réglages › Conservation.

### Alerte « Processeur pris par l'hébergeur »

Cette alerte vous dit que l'hyperviseur ne laisse pas assez de processeur à votre machine. Ce temps perdu s'appelle le
« steal », et vos programmes n'y sont pour rien.

Elle part quand il dépasse 10 % pendant 5 min, et se ferme quand il repasse sous 5 %. Ces valeurs se changent dans
Configuration › Règles. Les alertes « CPU élevé » et celles sur la charge indiquent aussi la part prise par
l'hébergeur, à partir de 5 %.

- **Chez un hébergeur** : envoyez-lui le chiffre et l'heure, et demandez une autre machine physique. `sar -u` donne la
  valeur, dans la colonne `%steal`.
- **Sur votre propre hyperviseur** : il porte trop de processeurs virtuels.

### Alertes sur les logs

Mirador peut vous prévenir quand trop de lignes correspondent à une recherche, par exemple « 10 lignes en 5 min ».

1. Dans la page Logs, faites votre recherche.
2. Ouvrez « Alerter », puis « Alerter sur cette recherche ».
3. Choisissez le nombre de lignes et la durée.

Le compte se fait machine par machine, au moment où les lignes arrivent. Une nouvelle alerte ne regarde donc pas les
anciennes.

La page « Alertes sur les logs » sert à les mettre en pause, les modifier ou les supprimer. Vous pouvez en avoir 30 au
plus.

### Suivi des incidents

La page d'un incident permet de dire où vous en êtes : « Je m'en occupe », « Clore » ou « Rouvrir », avec une note si
besoin.

Clore un incident ferme ses alertes d'un événement passé : compte, droits, fichier sensible, tâche système. Une panne
encore là garde son alerte dans la page Alertes. Et si une nouvelle alerte arrive dans un incident clos, il se rouvre.

### Alerte d'un événement passé

Un compte créé ou un fichier sensible modifié n'est pas une panne. L'alerte reste un jour pour que vous la voyiez, puis
se ferme seule : la page dit à quelle heure.

Si c'était vous, cliquez sur « C'est moi ». L'alerte se ferme tout de suite et votre nom est gardé. Dans la liste, ce
bouton est dans le menu « ⋯ ». Si la même chose se reproduit, une nouvelle alerte part.

Ce bouton existe pour un compte modifié, des droits d'administration donnés, un fichier sensible modifié, une tâche
système modifiée et un nouveau fichier avec les droits root.

Au-delà d'un jour, la frise devient une liste : ses premiers événements, puis ses derniers. Le reste est plus bas, dans
« Tout ce qui s'est passé ».

<a id="application"></a><a id="notifications--application-push"></a>
### Notifications sur téléphone et navigateur

Mirador peut envoyer les alertes en notification sur vos téléphones et vos navigateurs. L'icône de l'application porte
alors une pastille avec le nombre d'alertes en cours.

Un administrateur ouvre d'abord le canal dans Réglages › Notifications › Application :

- « Actif » crée le canal. Vous pouvez ensuite le choisir comme canal principal ou de secours.
- « Recevoir aussi les alertes en notification sur les appareils, en plus de Telegram » (vous y lisez le nom de votre
  canal principal) envoie une copie aux appareils quand un autre canal porte le message. Ces copies ne comptent pas
  pour la bascule vers le canal de secours.

Chaque personne abonne ensuite ses appareils dans « Mon compte », bloc « Notifications sur cet appareil ». Il faut un
code 2FA ou le mode administration, et un compte peut avoir dix appareils au plus.

Toucher une notification montre la fenêtre déjà ouverte sur cette alerte, sinon en ouvre une. Vos autres fenêtres et
l'écran mural ne changent pas.

**iPhone et iPad.** Installez d'abord Mirador sur l'écran d'accueil (Partager › Sur l'écran d'accueil), puis activez
les notifications depuis l'application. Il faut iOS 16.4 ou plus récent.

**Chemin du message.** Il passe par le service de notification du navigateur : Google, Apple, Mozilla ou Microsoft. Il
est chiffré pour l'appareil, donc ce service ne peut pas le lire. Il connaît en revanche l'adresse de votre interface
et l'heure des envois.

Le pare-feu du serveur doit laisser sortir le HTTPS vers :

- `fcm.googleapis.com`
- `*.push.apple.com`
- `*.push.services.mozilla.com`
- `*.notify.windows.com`

**Mise à jour de la pastille.** Elle change à chaque notification et à chaque ouverture de l'application. Si vous ne
recevez pas de notification (mode ombre, ou case « Recevoir aussi les alertes… » décochée), elle ne change qu'à
l'ouverture.

**Un appareil ne reçoit plus rien.** Essayez « Envoyer une notification d'essai ». Si rien n'arrive, retirez
l'appareil et abonnez-le de nouveau. Quand le service refuse un abonnement, par exemple parce que l'application a été
désinstallée, Mirador le supprime tout seul.

**Après une restauration.** Si le serveur est restauré sans sa base, ou si la clé des secrets a changé, la clé des
notifications change aussi. Tous les appareils doivent alors être abonnés de nouveau.

<a id="destinataires"></a><a id="notifications--destinataires-par-site-ou-groupe"></a>
### Destinataires par site ou groupe

Vous pouvez prévenir une équipe seulement pour ses machines : l'équipe de Lyon pour le site lyon, l'équipe sauvegarde
pour le groupe sauvegarde. Cela se règle dans Réglages › Notifications › « Destinataires par site ou groupe ».

Le canal principal continue de tout recevoir. Si un destinataire est mal réglé ou injoignable, vous ne perdez donc
rien.

Un destinataire utilise un canal que vous avez déjà réglé, avec une autre destination :

| Canal | Ce qui change |
|---|---|
| Telegram | Une autre conversation, `-100…` ou `@canal`, où le même bot a été ajouté |
| Mail | D'autres adresses, avec le même serveur de mail |
| ntfy | Un autre sujet, sur le même serveur |

Le message ne contient que les alertes des machines du site ou du groupe. Ceux qui concernent Mirador lui-même, comme
un canal en panne, n'y partent pas.

« Tester » envoie un message d'essai au destinataire. Dans l'historique des envois, ses messages apparaissent sous la
forme « telegram → site:lyon ». Un destinataire n'a ni canal de secours ni file d'attente : seul le canal principal en
a. En mode ombre, il ne reçoit rien non plus.

<a id="modeles"></a><a id="notifications--modèles-des-messages"></a>
### Modèles des messages

Si le texte des messages ne vous convient pas, réécrivez-le dans Réglages › Notifications › « Modifier les modèles ».

Il y a un modèle par type de message : alerte, résolution, rappel, escalade et site injoignable. Chacun vaut pour tous
les canaux ou pour un seul ; le modèle propre à un canal passe avant celui de tous les canaux.

La syntaxe est celle des modèles de Go :

| Écriture | Effet |
|---|---|
| `{{.Nb}}` | Affiche une valeur |
| `{{range .Alertes}}…{{end}}` | Répète le texte pour chaque alerte |
| `{{if .Machine}}…{{end}}` | N'affiche le texte que si la valeur existe |

Écrivez du texte simple, sans balise HTML. Les émojis se tapent tels quels. Le titre est envoyé à part pour ntfy, le
mail (c'est le sujet), le téléphone, Gotify et le JSON du webhook. Ailleurs, il devient la première ligne, en gras sur
Telegram.

« Aperçu » montre le résultat sur des alertes d'exemple, sans rien enregistrer. « Enregistrer et envoyer un essai »
envoie ces mêmes alertes sur le canal choisi.

Une erreur dans un modèle ne vous fait perdre aucune alerte. Un modèle illisible est refusé à l'enregistrement, et
s'il échoue quand même à l'envoi, le message part avec la mise en forme de Mirador.

<a id="heartbeat"></a><a id="notifications--heartbeat"></a>
### Heartbeat

Le heartbeat vous prévient quand Mirador lui-même s'arrête. À chaque intervalle, le serveur fait un simple GET vers
l'adresse d'un service extérieur. S'il ne peut plus évaluer ses règles, les appels cessent et ce service vous alerte.
Il ne dépend d'aucun autre canal de notification.

Si le service est sur votre réseau local (Uptime Kuma…), cochez « Autoriser les adresses privées » en haut de la page.
La même case vaut pour tous les canaux.

<a id="modele-listes"></a><a id="modèles-personnels--listes-à-tester"></a>
### Modèles personnels : les listes

Une liste contient ce que l'agent doit tester. Vous la créez dans le modèle, puis vous la remplissez pour chaque
groupe ou chaque machine, avec une valeur par ligne.

Chaque ligne devient un test de l'agent, avec l'étiquette `modele="<nom>"`. Si une ligne a plusieurs champs,
séparez-les par « | ».

<a id="modele-regles"></a><a id="modèles-personnels--règles"></a>
### Modèles personnels : les règles

Une règle déclenche une alerte à partir du résultat de ces tests. Elle s'écrit en PromQL, comme dans la page Règles.
Les mesures des tests s'appellent `mirador_check_ok`, `mirador_check_duree_secondes`, `mirador_check_http_code`… et
portent l'étiquette `modele="…"`.

| Champ | À quoi il sert |
|---|---|
| « Remplace » | Le nom d'une règle importée à faire taire sur les machines du modèle, pour éviter les alertes en double |
| « Marge de retour » | L'écart à repasser de l'autre côté du seuil avant que l'alerte se ferme, dans l'unité du seuil. Une valeur qui oscille autour du seuil ne fait alors plus clignoter l'alerte |
| « Rythme » | L'intervalle entre deux évaluations de la règle. Vide, il vaut 1 min |

## La cybersécurité

Ce chapitre explique comment Mirador repère ce qui est risqué sur vos machines, montre qui vous attaque et vous
aide à réagir. Il couvre aussi le bilan de sécurité, le rapport du mois et le branchement de CrowdSec.

### Cybersécurité

La page Cybersécurité rassemble ce qui mérite votre attention côté sécurité, et dit quoi faire à chaque fois. Elle est
dans le menu, pour les administrateurs seulement, avec huit onglets : À traiter, Machines, Accès, Personnes, Attaques,
Vu d'Internet, Chronologie et Rapport du mois.

#### Traiter les points signalés

L'onglet « À traiter » liste les points du plus grave au moins grave. Vous pouvez filtrer par sujet, ou ranger par
machine. Le nombre affiché dans le menu est celui des points graves, en rouge sur la page.

Chaque point porte son âge, par exemple « depuis 12 j ». « Depuis plus de… » veut dire que le problème était déjà là
quand Mirador a commencé à compter.

Un point disparaît tout seul quand le problème est réglé. Il passe alors dans « Réglés depuis 30 jours », environ une
heure et demie après. Une machine muette ne règle rien : ses points restent ouverts.

Si un point ne vous concerne pas, ouvrez le bouton « ⋯ » de sa ligne :

- « C'est voulu » cache le point. Vous le retrouvez dans « points acceptés », en bas de la carte.
- « C'est voulu partout » cache le même point sur toutes les machines.
- « Redire dans 30 jours » cache le point, puis il revient tout seul. « Remettre » le fait revenir plus tôt.

Pour en traiter plusieurs d'un coup, cochez-les, puis choisissez l'action en bas de l'écran.

L'onglet Machines montre les mêmes informations machine par machine, la plus exposée d'abord. Un « – » veut dire qu'il
n'y a rien, ou que ce n'est pas mesuré. Un clic sur la note ouvre [le bilan de sécurité](#traces-et-bilan).

#### Voir qui vous attaque

L'onglet Attaques liste les adresses les plus insistantes depuis hier : SSH, messagerie, connexions à Mirador, attaques
web et paquets bloqués par vos pare-feu. En dessous de 5 mots de passe faux sur la messagerie ou sur Mirador, c'est
sans doute une faute de frappe, et l'adresse n'est pas montrée.

Cliquez sur un chiffre du tableau pour ouvrir la fiche de l'adresse sur la même période. Pour un blocage, elle dit quel
pare-feu l'a arrêtée, sur quel port (ou quel protocole, comme ICMP) et par quelle règle. Les chiffres s'ouvrent aussi
dans Flux bloqués, Messagerie, CrowdSec et les classements de Trafic web.

Partout ailleurs, une adresse d'Internet soulignée en pointillé s'ouvre aussi : logs, alertes, chronologie, audit… Quand
le clic sert déjà à filtrer, une petite icône à côté de l'adresse ouvre la fiche. Il faut un compte administrateur.

Les noms de machines et de domaines s'ouvrent de la même façon, avec tous les comptes.

Mirador garde les ports 7 jours, pour les 100 adresses les plus bloquées de chaque heure. Le reste est compté dans
« protocole et port pas notés ».

#### Lire la carte des attaques

En haut de l'onglet Attaques, la carte montre un rond par pays, plus grand quand il y a plus d'adresses. L'Europe a son
propre zoom. Vous choisissez entre deux cartes, depuis hier ou sur 7 jours : les adresses qui ont passé le pare-feu, et
celles qu'il a arrêtées.

Cliquez sur un pays pour voir les réseaux d'où ça vient et les machines visées. Le tableau du bas ne montre alors plus
que ce pays.

- **▲ 5** : il y a eu 5 adresses de plus hier qu'avant-hier.
- **Nouveau** : rien n'était venu de ce pays les cinq jours d'avant.

Ces deux repères n'apparaissent pas les premiers jours, faute de comparaison, ni sur la vue de 7 jours. Les jours sont
comptés à l'heure universelle : en France, un jour va de 1 h à 1 h l'hiver, et de 2 h à 2 h l'été.

Du côté des adresses arrêtées, « Ports les plus visés » compte des paquets et non des adresses. Un clic ouvre Flux
bloqués sur ce port.

#### Bloquer un réseau depuis la carte

Il faut que la liste de blocage soit active.

1. Cliquez sur un pays de la carte.
2. Cliquez sur « Bloquer » à côté du réseau. Mirador montre les adresses de ce réseau qu'il a déjà vues.
3. Cochez celles à bloquer, puis confirmez. Rien ne part sans votre clic.

Le reste du réseau n'est pas bloqué. Dès le lendemain, le bloc « Réseaux bloqués : la suite », sous la carte, dit si ce
réseau est revenu :

| Résultat | Ce que ça veut dire |
|---|---|
| « Plus rien » | Le blocage a servi. |
| « Pas bloquées » | D'autres adresses du même réseau essaient. Bloquez-les aussi. |
| « Bloquées, passent encore » | La machine citée ne lit sans doute pas la liste de blocage. |

Le suivi dure 30 jours. « Ne plus suivre » l'arrête, sans rien débloquer.

#### Afficher les attaques en direct

Le bouton « En direct » ouvre une carte animée, à regarder au téléphone ou à laisser sur un écran mural. Les ronds sont
les adresses passées depuis hier. Un trait bleu est une adresse arrêtée au pare-feu, un trait orange une adresse arrivée
jusqu'à un service. La messagerie, CrowdSec et les sites web ont jusqu'à une minute de retard.

Si des visiteurs voient l'écran, activez « Masquer les adresses ». La touche Échap permet de quitter. Il faut un compte
administrateur, et à la fin de la session, l'écran demande de recharger la page.

#### Être alerté d'une attaque ou d'une connexion suspecte

**« Attaque sur SSH »** (Linux et FreeBSD) se déclenche à partir de 100 connexions ratées en une heure sur une machine,
si c'est aussi au moins trois fois la plus grosse heure de la semaine d'avant. Elle reste affichée 24 h, puis se ferme.
Elle ne se déclenche pas les deux premiers jours, le temps de connaître l'habitude.

**« Attaque lente sur SSH »** repère les attaques réparties : au moins 100 adresses différentes en un jour sur une
machine, avec peu d'essais chacune, et trois fois le plus gros jour de la semaine d'avant. Elle se ferme à la fin du
lendemain. Bloquer les adresses ne suffit pas dans ce cas : passez SSH en clé seulement.

**« Suite d'actions suspecte »** signale une connexion SSH anormale suivie, dans l'heure, d'un changement sensible. Une
connexion est anormale si l'adresse est nouvelle ou malveillante, si elle réussit après beaucoup d'essais, ou si l'heure
est inhabituelle pour ce compte sur cette machine. Pour juger l'heure, Mirador attend 10 jours de connexions. Si c'était
vous, cliquez sur « C'est moi » sur l'alerte.

Sur Windows, Mirador suit les connexions ratées, les comptes verrouillés ou créés, le bureau à distance et la
suppression du journal. Relancez une fois la commande d'installation de l'agent : elle lui donne le droit de lire le
journal de sécurité.

#### Repérer les attaques web et les adresses malveillantes

Pour les **attaques web**, il faut activer « Trafic web » (Réglages › Fonctions) et avoir un agent à jour. Seul le chemin
demandé est envoyé à Mirador, jamais les paramètres. La page de l'alerte montre les pages demandées et la réponse du
site. « À regarder » veut dire qu'une page a répondu.

**Adresse bloquée.** Dès qu'une adresse est bloquée, par la liste de blocage ou par CrowdSec, ses alertes « Attaques web »
et « Connexions Windows ratées » se ferment. Mirador ne compte plus ce qu'elle a fait avant.

Si elle arrive encore 20 min après, une autre alerte part : « Adresse bloquée qui passe encore ». Regardez alors :

- si la machine lit la liste de blocage (Flux bloqués › Liste de blocage), ou si CrowdSec y a un « bouncer » ;
- si le site est derrière Cloudflare ou un tunnel. Le pare-feu ne voit pas la vraie adresse : bloquez-la là-bas.

Les **adresses malveillantes connues** s'activent dans Réglages › Fonctions. Le serveur télécharge alors des listes
publiques une fois par jour. Il n'envoie aucune adresse. Autorisez-le à joindre :

- `www.spamhaus.org`
- `feodotracker.abuse.ch`
- `lists.blocklist.de`
- `cinsscore.com`
- `rules.emergingthreats.net`

Pour être prévenu aussi quand une de vos machines se connecte à une adresse malveillante, il faut en plus un pare-feu
qui journalise les sorties (page Flux bloqués).

#### Enquêter sur une adresse ou une machine

La **page d'une adresse** donne son pays, son hébergeur, ses blocages, ses connexions SSH et ses requêtes en erreur sur
7 jours. Le bouton « Bloquer » y est aussi.

La **chronologie** reprend dans l'ordre tout ce qui s'est passé sur une machine, ou pour une adresse, pendant 30 jours.
Vous pouvez aussi l'ouvrir depuis une alerte de sécurité, la fiche d'une machine ou la page d'une adresse.

Les **connexions ratées à Mirador** sont rangées par adresse, sur 7 jours. Le nom tapé n'est pas gardé.

#### Surveiller les comptes et les clés SSH

Dans l'onglet Accès, un tableau montre quelle **clé SSH** ouvre quelles machines. Donnez un nom à chaque clé pour la
reconnaître. « À remplacer avant fin 2027 » : clé Ed25519 ou ECDSA de 256 bits, que le
[NIST](https://csrc.nist.gov/projects/crypto-transitions) demande de ne plus utiliser après cette date. Pour une clé
neuve : `ssh-keygen -t ecdsa -b 384`. Il faut l'agent et son assistant root à jour. Mirador lit aussi les fichiers choisis par
`AuthorizedKeysFile`. Si d'autres clés peuvent ouvrir une machine (programme, certificats SSH, `Match`), elle est citée
sous le tableau.

Si les clés d'une machine ne sont pas suivies, le service root n'a pas le droit de lire les dossiers personnels.
Relancez la commande d'installation de l'agent sur cette machine.

Mirador signale aussi :

- **Les changements de comptes et de droits.** Ils sont lus dans les logs de la machine (`useradd`, `usermod`, `passwd`,
  `sudo`), donc son journal doit être envoyé à Mirador.
- **Les règles sudo sans mot de passe** (`NOPASSWD`). Seul le nom du compte est envoyé.
- **Les comptes oubliés** : les administrateurs qui ne se sont pas connectés depuis 90 jours, les comptes de Mirador, et
  les boîtes mail encore ouvertes (mailcow seulement, car Stalwart ne donne pas la date).
- **Les comptes de Mirador sans 2FA**, après une semaine. Tant que la 2FA n'est pas créée, quelqu'un qui a volé le mot de
  passe peut la créer à la place de la personne.

Pour bloquer un compte oublié : `sudo usermod -L -e 1 COMPTE`. Pour le rouvrir : `sudo usermod -U -e "" COMPTE`.

#### Préparer et suivre un départ

Dans l'onglet Personnes, rattachez à chacun ses comptes, ses clés, ses boîtes mail et son compte de Mirador. Le jour où
la personne part, cliquez sur « Noter son départ ». Mirador montre tout ce qui reste ouvert, avec la commande pour le
fermer, et garde un point grave jusqu'à ce que ce soit fait. Il ne ferme rien lui-même.

Si vous connaissez la date à l'avance, notez son dernier jour à côté de « Noter son départ ». Un point et un message
arrivent sept jours avant, puis un message le lendemain du départ, avec ce qui reste ouvert. Avant cette date, rien n'est
signalé comme à fermer.

Si la machine est muette ou l'assistant arrêté, l'accès reste « ouvert », avec la mention « pas revérifié ». Les boîtes
mail sont relues chaque heure. Une boîte compte comme fermée si elle est désactivée, supprimée, ou si la
connexion y est interdite (mailcow).

Sur la fiche de la personne, « Ses mails » montre les copies envoyées dehors par une règle de tri (mailcow), et les
autres adresses livrées dans sa boîte, à donner à quelqu'un d'autre.

#### Surveiller les transferts de mails

Avec mailcow, chaque boîte qui envoie des copies à l'extérieur donne un point. Il reste jusqu'à ce que vous choisissiez
« C'est voulu », ou jusqu'à 30 jours après la dernière copie. Mirador signale aussi les alias qui livrent chez un autre
hébergeur, marqués « dehors » dans Messagerie › Boîtes.

#### Vérifier les machines, les logiciels et les conteneurs

- **Sauvegardes** : machines sans sauvegarde, en retard, ou avec une seule copie. Ce sont les données de la page
  Sauvegardes.
- **Windows** : antivirus arrêté ou pas à jour, disque pas chiffré.
- **Tâches et services** : ajouts dans cron, services systemd posés dans `/etc`, `rc.local` et `ld.so.preload`.
  L'installation d'un logiciel en ajoute parfois, donc l'alerte est pour information.
- **Fichiers sensibles** : comptes, clés SSH autorisées, `sudoers`, SSH, PAM et
  [les dossiers que vous choisissez](#traces-et-bilan). Le relevé se fait toutes les 15 minutes. Seule une empreinte est
  envoyée, jamais le contenu. Pour ne pas suivre ces fichiers sur une machine, écrivez `MIRADOR_SECURITE=non` dans
  `/etc/mirador-agent/agent.conf`.
- **Mots de passe dans les logs** : quel programme en écrit, et de quel genre. L'agent masque le secret et ne fait que
  compter, donc Mirador ne le connaît jamais. Le point part deux jours après la dernière ligne.
- **mailcow pas à jour** : pour information d'abord, à traiter dès deux mois de retard. Stalwart ne dit pas sa version.
- **Conteneurs avec trop de droits** : mode privilégié, socket Docker, dossier de la machine en écriture. Il faut un
  agent à jour. Si le conteneur en a vraiment besoin, choisissez « C'est voulu ».
- **Ports de conteneurs** : Docker les ouvre sans passer par ufw ni firewalld. Pour garder un port local, écrivez
  `127.0.0.1:5432:5432`.
- **Images Docker** : à activer dans Réglages › Fonctions, « Images Docker plus récentes » (décoché au départ). Une fois
  par jour, Mirador demande au registre si l'étiquette a un contenu plus récent. Il ne compare pas les images d'un
  registre privé, celles construites chez vous, ni celles fixées par `@sha256`.

#### Voir ce qui est ouvert depuis Internet

Dans l'onglet Vu d'Internet, écrivez vos adresses publiques. Le serveur essaie leurs ports une fois par jour, en TCP. Ne
bloquez pas l'adresse du serveur Mirador sur ces pare-feu, sinon le résultat sera faux. « Aucune réponse » veut souvent
dire que tout est fermé. Un second essai le confirme une heure après.

Les mêmes adresses sont cherchées une fois par jour dans six **listes noires** du mail. Si une liste ne répond pas,
c'est que le DNS du serveur est public ou partagé : il lui en faut un local.

Pour vos sites, Mirador signale aussi :

- **HTTPS trop ancien** : les sites suivis par vos sondes qui acceptent encore TLS 1.0 ou 1.1, testés une fois par jour.
- **Refusé par Chrome dès le 15 mars 2027** : sites dont l'[autorité a une clé P-256](#autorite-p256).
- **HSTS absent** : ajoutez `Strict-Transport-Security: max-age=31536000` une fois tout le site en HTTPS.

Les protections contre les faux mails (SPF, DKIM, DMARC) sont sur la page [Domaines](#domaines).

#### Lire le rapport de sécurité

L'onglet Rapport du mois compte les points réglés, ceux qui sont apparus, ceux ouverts depuis plus de 30 jours, et les
chiffres du mois. En petit figure le mois d'avant ou, pour le mois en cours, les mêmes jours du mois d'avant. Le bouton
« Imprimer » permet aussi d'en faire un PDF. Un mois fini ne change plus, et le rapport est gardé deux ans.

« D'où viennent les attaques » donne les cinq premiers pays et réseaux. Une adresse y compte une fois par jour. La
comparaison avec le mois d'avant apparaît quand les deux mois ont été comptés depuis le 1er.

Un message part le 1er du mois avec les chiffres et le lien. Il se règle dans Réglages › Notifications, sous « Résumé de
la semaine », et il est coché au départ. Cliquez sur « Envoyer maintenant » pour le voir tout de suite.

<a id="traces-et-bilan"></a>
### Cybersécurité : bilan, traces de piratage, fichiers surveillés

Sur chaque machine Linux, Mirador vérifie les réglages de sécurité, cherche des traces de piratage et surveille les
fichiers importants. Il faut l'agent à jour et son assistant root. Le relevé se fait toutes les 15 minutes, et Mirador ne
change rien sur la machine.

#### Lire le bilan de sécurité

Ouvrez Cybersécurité › Machines, puis cliquez sur la note. Chaque machine a une note sur 100, calculée sur 38 contrôles
au plus : SSH, comptes, mises à jour, pare-feu, droits des fichiers, Docker, partages, noyau. Un contrôle qui n'a pas de
sens sur la machine (pas de Samba, conteneur LXC…) ne compte pas.

Tant qu'il reste un point **grave**, la note ne dépasse pas 59.

« C'est voulu » retire un contrôle du calcul, et « Voulu partout » le retire pour toutes les machines. Pour le remettre,
allez dans « À traiter », puis « points acceptés ».

La note sert à savoir par quelle machine commencer. Même à 100, une machine peut être piratée.

#### Reconnaître les traces de piratage

Ces traces apparaissent dans « À traiter », avec une alerte :

- Un programme lancé depuis `/tmp`, `/var/tmp` ou `/dev/shm`, ou qui n'existe qu'en mémoire.
- Un programme en marche dont le fichier a été supprimé. C'est souvent une simple mise à jour : redémarrez le service.
- Un autre compte avec les droits de root, ou une bibliothèque forcée dans tous les programmes (`/etc/ld.so.preload`).
- Un nouveau fichier qui donne les droits de root (SUID). `/home`, `/opt`, `/srv` et les dossiers du même genre ne sont
  relus que toutes les 6 heures. Avec plus de 300 000 fichiers, ou un disque trop lent, la recherche n'est pas faite, et
  « À traiter » le dit.

Cette recherche a ses limites. Un programme qui ne vit que quelques secondes entre deux relevés n'est pas vu, et un
pirate déjà root peut mentir à l'agent.

**Si ce n'est pas vous**, n'éteignez pas la machine tout de suite :

1. Coupez son réseau.
2. Notez ce qui tourne, avec `ps auxf` et `ss -tnp`.
3. Repartez d'une sauvegarde saine.
4. Changez les mots de passe et les clés.

#### Choisir les fichiers surveillés

Mirador suit d'office les comptes (`/etc/passwd`, `group`, `shadow`), sudo, SSH, PAM, cron, les services et les fichiers
de démarrage des sessions. Vous recevez une alerte quand un fichier est ajouté, modifié ou supprimé. Au-delà de 10
fichiers d'un coup dans un dossier, une seule alerte donne le nombre.

Pour en suivre d'autres, ouvrez la fiche de la machine › Réglages › Surveillance. Vous pouvez choisir 20 fichiers ou
dossiers, sous `/etc`, `/opt`, `/srv`, `/usr/local`, `/var/lib` ou `/var/www`. La limite est de 200 fichiers par dossier
et de 400 par machine. Un dossier plus gros est laissé de côté, et la fiche le dit.

Les partages réseau ne sont pas lus. Un lien n'est pas suivi, mais Mirador vous prévient s'il est ajouté ou s'il mène
ailleurs.

Le contenu ne quitte jamais la machine, seulement une empreinte et le nom du fichier. Pour qu'une machine refuse les
choix faits dans l'interface, écrivez `MIRADOR_FICHIERS_DISTANTS=non` dans `/etc/mirador-agent/agent.conf`.

#### Comprendre « Ressemble à »

Les alertes, les notifications et la chronologie disent à quelle étape d'une attaque un événement ressemble : entrée,
installation durable, vol de mots de passe… Le numéro est celui du classement public MITRE ATT&CK®. Cela ne prouve rien :
une clé SSH que vous avez ajoutée vous-même y ressemble aussi.

<a id="rapport-du-mois"></a>
### Rapport du mois

Ce rapport résume le mois de tout le parc sur une page, à lire, à imprimer ou à garder en PDF. Ouvrez Alertes ›
Historique › **Rapport du mois**.

Vous y trouvez la disponibilité, les coupures, les alertes, les tâches et sauvegardes en échec, les disques, les mises à
jour, la connexion Internet et les échéances des 3 mois suivants. Tous les comptes peuvent le lire, c'est pourquoi les
départs de personnes n'y figurent pas.

Le mois en cours est calculé quand vous ouvrez la page. Un mois fini est écrit une seule fois, le 1er du mois suivant,
et ne change plus. Mirador garde 24 mois. Le tout premier rapport porte sur le mois précédant l'installation, si ses
mesures sont encore là.

Mirador n'envoie aucun message pour ce rapport.

<a id="crowdsec"></a>
### CrowdSec

Si vous utilisez CrowdSec, Mirador affiche ses alertes et ses bannissements, et vous laisse bannir ou débannir une
adresse. La page remplace CrowdSec Web UI : vue d'ensemble, bannissements, détail des alertes, listes blanches et
exports CSV. Une fois le branchement fait, elle est dans Cybersécurité › CrowdSec, pour les administrateurs.

Les données sont relues toutes les 15 s tant que la page est ouverte, et chaque minute le reste du temps. Vous retrouvez
CrowdSec sur la page d'une adresse IP, dans Cybersécurité (Attaques et Chronologie), dans Flux bloqués et dans la page
« Santé de Mirador ».

#### Brancher CrowdSec

Sur le serveur CrowdSec, créez un compte pour Mirador avec un long mot de passe à vous :

```bash
cscli machines add mirador --password 'VOTRE-MOT-DE-PASSE' -f /dev/null
```

Gardez bien `-f /dev/null` : sans lui, la commande écrase les identifiants du CrowdSec local. Si CrowdSec est dans un
conteneur, mettez `docker exec crowdsec` devant la même commande. Une clé de bouncer ne suffit pas, car elle ne lit pas
les alertes.

Ouvrez ensuite Intégrations › CrowdSec et écrivez l'adresse de l'API locale de CrowdSec (port 8080
d'habitude) :

- **Même machine, avec Docker** : mettez les deux conteneurs sur un même réseau Docker, écrivez `http://crowdsec:8080` et
  cochez « Réseau privé ».
- **Autre machine** : passez par le réseau local ou un VPN et cochez la même case, ou utilisez https.

N'ouvrez pas cette API sur Internet.

Pour en suivre d'autres, allez dans l'onglet Réglages de la page › « Suivre un autre CrowdSec ». Vous pouvez en brancher
dix au plus, et choisir en haut de la page « Tous » ou un seul. Si l'un tombe en panne, les autres continuent.

#### Bannir et débannir une adresse

Vous pouvez bannir une adresse, un /24 ou un /64, dans tous les CrowdSec ou dans un seul. Choisissez une durée dans la
liste, ou « autre… » pour écrire la vôtre, d'une minute à un an : `12h`, `3j`, `2 semaines`. Le code 2FA est demandé.
Vous pouvez aussi le faire depuis la page d'une adresse IP.

« Demander un captcha » remplace le bannissement, si votre bouncer sait en montrer un.

Mirador refuse de bannir vos machines, votre adresse, les adresses « jamais bloquées » et celles des listes blanches de
CrowdSec.

Pour débannir, cochez une ou plusieurs adresses. Si l'une recommence, CrowdSec la bannit de nouveau. Pour l'éviter,
ajoutez-la à une liste blanche.

#### Chercher dans les alertes et les bannissements

| Ce que vous tapez | Ce que Mirador cherche |
|---|---|
| `ssh lyon` | Les deux mots |
| `pays:FR` | Un pays |
| `scenario=crowdsecurity/ssh-bf` | Exactement cette valeur |
| `-machine:mail` ou `SAUF mail` | Tout sauf ce qui correspond |
| `pays:(FR OU DE)` | L'une ou l'autre valeur |
| `ip:203.0.113.0/24` | Les adresses d'un réseau |
| `date>=2026-12-24` | À partir de cette date |
| `evenements>50` | Plus de 50 événements |

La liste des champs est sous « Comment chercher ».

Le bouton « ★ Recherches » garde vos recherches, 30 au plus. Chaque utilisateur a les siennes. Si vous reprenez un nom
déjà pris, la nouvelle remplace l'ancienne.

#### Supprimer des alertes

Cochez les alertes dans « Une par une », ou utilisez le bouton de la page de l'alerte. Elles sont supprimées aussi dans
CrowdSec, sans retour possible. Mirador refuse tant que l'adresse est bannie.

CrowdSec n'accepte la suppression que depuis ses adresses de confiance. Ajoutez celle du serveur Mirador dans son
`config.yaml`, puis redémarrez CrowdSec :

```yaml
api:
  server:
    trusted_ips:
      - 127.0.0.1
      - ::1
      - ADRESSE-DU-SERVEUR-MIRADOR
```

#### Vérifier que CrowdSec lit bien vos logs

L'onglet Mesures montre ce que CrowdSec lit, comprend et transmet :

- « rien compris » : ce log est lu pour rien, il manque sans doute une collection.
- « plus rien lu » : le fichier a été déplacé, ou le service est arrêté.

CrowdSec ne montre ces mesures qu'à sa propre machine. Pour les ouvrir au réseau privé, et jamais à Internet, modifiez
`config.yaml` :

```yaml
prometheus:
  enabled: true
  level: full
  listen_addr: ADRESSE-PRIVÉE-DE-CETTE-MACHINE
  listen_port: 6060
```

Écrivez ensuite, dans l'onglet Réglages de la page, une adresse par ligne (`http://10.0.0.5:6060/metrics`). Il en faut
une pour chaque machine qui lit des logs, 20 au plus en tout.

#### Listes blanches et listes communautaires

Mirador affiche les listes blanches, sans pouvoir les changer. Pour y ajouter une adresse, lancez sur le serveur
CrowdSec : `cscli allowlists add NOM ADRESSE`.

Les listes communautaires ne sont pas montrées. Elles bloquent bien, mais elles comptent des dizaines de milliers
d'adresses.

#### Les alertes sur CrowdSec

| Alerte | Quand elle se déclenche |
|---|---|
| *CrowdsecIllisible* | CrowdSec ne répond pas depuis 15 min. |
| *CrowdsecSansAlerte* | Plus rien depuis un jour, alors qu'il y a d'habitude au moins dix alertes. |
| *CrowdsecPic* | Plus de 30 alertes en une heure, et cinq fois la moyenne. |

#### Historique et arrêt

Mirador garde les alertes 90 jours, et leur détail 30 jours, dans `crowdsec.db`. Ce fichier n'est pas dans les
sauvegardes : après une restauration, Mirador relit ce que CrowdSec a encore.

Pour ne plus suivre CrowdSec, cliquez sur « Éteindre » dans l'onglet Réglages de la page (Intégrations › CrowdSec ›
« Régler »). Mirador ne lit plus rien, n'envoie plus d'alerte, et l'onglet disparaît. La connexion et l'historique sont
gardés, et CrowdSec lui-même continue de tourner. Pour le rallumer, cliquez sur « Allumer » dans Intégrations.

#### Retirer CrowdSec Web UI

Quand la page de Mirador vous convient, arrêtez le conteneur de CrowdSec Web UI, puis supprimez son compte. Son nom est
dans `cscli machines list` :

```bash
cscli machines delete NOM-DU-COMPTE
```

## La messagerie et les domaines

Ce chapitre explique comment suivre vos serveurs de messagerie mailcow et Stalwart, retrouver un mail, repérer une boîte
piratée, et surveiller vos noms de domaine.

<a id="mailcow"></a>
<a id="messagerie"></a>
### Messagerie (mailcow, Stalwart)

La page Messagerie montre ce que devient chaque mail, qui essaie de deviner les mots de passe de vos boîtes, et si vos
mails ont des chances d'être refusés ailleurs. Mirador peut suivre cinq serveurs au plus. Au départ, il ne fait que lire.

#### Brancher un serveur

**mailcow.** Dans mailcow, ouvrez Système › Configuration › Accès › API, bloc « Accès en lecture seule ».

1. Écrivez l'adresse IP publique du serveur Mirador dans les IP autorisées.
2. Activez l'accès.
3. Copiez la clé dans Mirador.

**Stalwart.** La page de réglages donne deux commandes à copier : l'une pour la clé, l'autre pour recevoir ses événements.
Votre serveur web doit laisser passer `/hook/` depuis Stalwart. Comme Stalwart ne garde pas d'historique, les messages
n'arrivent qu'à partir de ce moment.

**Un autre serveur.** Allez dans Messagerie › Réglages › « Ajouter un autre serveur ». Vous choisissez ensuite le serveur
en haut de la page.

Si la clé est refusée, vérifiez que vous l'avez copiée en entier et que l'adresse du serveur Mirador est autorisée, en
IPv4 et en IPv6 si le serveur a les deux.

#### Retrouver un message

La liste se met à jour toute seule toutes les 15 secondes. Tant que la page est ouverte, un mail de mailcow y apparaît en
30 secondes au plus. Le reste du temps, Mirador lit une fois par minute.

Cliquez sur un message pour ouvrir ses quatre onglets :

| Onglet | Ce qu'il montre |
|---|---|
| Résumé | Ce qui s'est passé, dans l'ordre |
| Journal | Les lignes de log du message |
| Antispam | Chaque règle, ce qu'elle a compté et pourquoi |
| Sécurité | SPF, DKIM, DMARC, pays, listes noires, essais ratés depuis cette adresse |

« Interne » désigne un message d'une de vos boîtes à une autre. Si une règle de tri de la boîte s'en est mêlée, la page
du message dit « transféré à », « jeté », « refusé » ou « réponse d'absence ». Mirador le lit dans les journaux de
Dovecot, gardés 7 jours.

« Suite inconnue » veut dire que le message est passé par l'antispam, puis plus rien depuis une heure. C'est le plus
souvent un mail d'avant la première lecture : mailcow n'avait déjà plus ses lignes de journal.

Avec mailcow, des messages en double ou sans sujet n'ont pas de Message-ID. Dans mailcow, écrivez
`always_add_missing_headers = yes` dans `data/conf/postfix/extra.cf`, puis redémarrez Postfix.

« Exporter (CSV) » donne les messages avec les filtres choisis, 10 000 au plus (séparateur « ; »).

#### Lire les graphiques

Sur 24 heures, 7 ou 30 jours, les graphiques montrent les messages, les indésirables et refusés, les mots de passe
refusés, le délai de livraison, la file d'attente, les boîtes les plus pleines et vos principaux correspondants. Les
messages refusés avant l'analyse antispam n'y sont pas. Sous « Mots de passe refusés » figurent les cinq adresses les plus
insistantes, avec un bouton « Bloquer ».

Un drapeau apparaît devant chaque adresse si « Pays des adresses (GéoIP) » est allumé (Réglages › Fonctions).

#### Voir qui essaie d'entrer

L'onglet Protection liste les mots de passe refusés et les dix boîtes les plus visées sur 7 jours, avec le nombre
d'adresses IP qui essaient. Une seule adresse, c'est souvent un appareil resté avec l'ancien mot de passe. « N'existe
pas » veut dire qu'il n'y a ni boîte ni alias à ce nom (mailcow) : un inconnu devine des noms.

#### Bloquer des adresses

Dans l'onglet Protection, cochez les lignes, puis choisissez où bloquer.

| | « Bloquer dans mailcow » | « Bloquer dans mirador » |
|---|---|---|
| Qui bloque | Ce serveur de messagerie seulement (mailcow ou Stalwart) | Tous vos pare-feu et VPS qui lisent la liste de blocage |
| Durée | Sans date de fin | 7 jours, puis 30 et 90 si l'adresse revient |
| Ce qu'il faut | Les actions allumées, avec une clé d'écriture | La liste de blocage allumée (Flux bloqués › Liste de blocage) |
| Pour débloquer | Onglet Protection | Flux bloqués › Liste de blocage |

Vos propres adresses n'ont pas de case : elles sont marquées « à vous ». Si l'une des adresses choisies est quand même à
vous, rien n'est bloqué.

« Réseau d'un utilisateur » signale qu'une boîte a déjà été ouverte avec succès depuis ce réseau (/24, ou /64 en IPv6).
Mirador refuse alors de bloquer l'adresse partout. Pour apprendre ces réseaux, il lui faut une semaine de connexions
avant le premier blocage. Un utilisateur jamais vu, en voyage par exemple, peut encore lui échapper : regardez
l'hébergeur et les boîtes visées avant de bloquer.

#### Réagir à une boîte piratée

Mirador signale un **mot de passe peut-être volé** quand plusieurs essais ratés sont suivis d'une ouverture réussie depuis
un réseau jamais vu. Demandez à la personne si c'était elle. Sinon, changez son mot de passe et vérifiez ses règles de
transfert.

Un transfert que la personne ne connaît pas est un autre signe. Pour mailcow, l'onglet Protection liste chaque règle de
tri qui envoie les mails d'une boîte dehors. La première semaine, Mirador apprend sans alerter. Ensuite, il prévient à
chaque adresse jamais vue. Une redirection faite par un alias de mailcow n'est pas une règle de tri et n'apparaît pas ici.

« Couper l'envoi » (mailcow) ne bloque que le mot de passe principal de la boîte. Retirez aussi ses mots de passe
d'application dans mailcow, car ils ont leurs propres droits.

Sous chaque boîte mailcow, un point vert devant IMAP, POP3, SMTP ou Sieve veut dire que l'accès est ouvert. Un nom barré
est fermé pour le mot de passe principal. « TLS exigé » veut dire qu'un échange sans chiffrement est refusé.

#### Agir depuis Mirador

Les actions sont éteintes au départ. Allumez-les dans Messagerie › Réglages › Actions, avec une clé d'écriture, si vous
voulez libérer un message, relancer la file d'attente, bloquer une adresse dans le serveur de messagerie ou couper
l'envoi d'une boîte.

La clé d'écriture de mailcow donne presque tous les droits : ne l'ajoutez que si vous en avez besoin. Mirador demande un
code 2FA à chaque action et note tout dans l'audit.

Dans la quarantaine, vous pouvez chercher, choisir un domaine et trier par score. « Tout cocher » ne prend que les lignes
affichées.

#### Recevoir les rapports DMARC et TLS

Google, Microsoft et d'autres peuvent vous dire chaque jour qui envoie des mails avec votre nom de domaine.

1. Créez une boîte qui ne sert qu'à recevoir ces rapports.
2. Écrivez son adresse dans le DNS de chaque domaine (`rua=mailto:…`).
3. Dans Rapports, ouvrez « Lire une boîte mail » et branchez-la. Mirador l'ouvre en lecture seule.

Une fois la boîte réglée, « À faire » donne, pour chaque domaine, la ligne DNS qui manque, avec votre adresse. Si la boîte
est sur un autre domaine, il faut aussi une ligne d'accord dans le DNS de celui-ci (`DOMAINE._report._dmarc.…`), sinon
rien n'arrive. Comptez un à deux jours avant le premier rapport. Vous pouvez aussi envoyer les fichiers à la main.

Les réglages de cette boîte permettent de choisir la fréquence (de 15 min à 24 h), le nombre de messages par lecture, la
lecture au démarrage, et quoi faire après : rien, marquer comme lus, ou supprimer. La suppression est définitive, demande
le code 2FA et ne touche que les messages dont tous les rapports sont dans Mirador.

« Ne plus compter » sert pour une liste de diffusion ou un transfert connus, que vous ne pouvez pas corriger. L'adresse
reste visible à part, mais elle n'est pas autorisée pour autant : avec « quarantine » ou « reject », ses messages qui
échouent sont toujours mis de côté ou refusés.

#### Vérifier que vos mails sont bien reçus ailleurs

Dans l'onglet État, le bloc « Vu d'Internet » vérifie le nom inverse de vos adresses, et le certificat servi par les ports
25, 465, 587 et 993. Mirador le relit une fois par jour. Pour le relire tout de suite, cliquez sur « Relire maintenant »
dans la page Domaines.

- **Nom inverse (PTR) absent** : réglez-le chez l'hébergeur de l'adresse, car il n'est pas dans votre DNS. Sans lui, Gmail
  et d'autres refusent vos mails, en IPv6 aussi.
- **Ancien certificat encore servi alors qu'il est renouvelé** : relancez Postfix et Dovecot.
- **« Pas de réponse » sur le port 25** : ce port est souvent fermé en sortie chez l'hébergeur de Mirador. Ce n'est pas une
  panne, et il n'y a pas d'alerte.

« Adresses qui envoient vos mails » liste celles de vos adresses que les rapports DMARC ont vues. Leur nom inverse est
vérifié aussi. Il faut donc recevoir des rapports DMARC.

« Réglage automatique des logiciels » vérifie `autoconfig` et `autodiscover` pour chaque domaine, et donne la ligne DNS à
copier. C'est facultatif. Le certificat du serveur doit aussi contenir ces noms.

#### Les alertes de la messagerie

« Attaque sur la messagerie » se déclenche à partir de 50 mots de passe refusés en une heure, si c'est aussi au moins trois
fois l'habitude. Vous en recevez une par jour au plus.

Mirador prévient aussi pour :

- Des envois inhabituels, un mot de passe volé, un nouveau transfert vers l'extérieur.
- Des mails en attente, une boîte pleine, un serveur muet.
- Un DNS changé, des mails recalés par DMARC, un nom inverse absent, un certificat bientôt expiré.

#### Ce que Mirador garde de vos mails

Mirador ne garde jamais le contenu. Il garde les adresses, le sujet (mailcow, facultatif), la taille, le score et les
réponses pendant 7 jours, ou jusqu'à 30 si vous le réglez ainsi. Les lignes de journal et le détail de l'antispam sont
gardés 7 jours.

### Domaines

La page Domaines vous prévient avant qu'un nom expire, quand son DNS change ou quand il risque d'être volé. Elle vérifie
aussi les protections contre les faux mails. Ouvrez le menu › Réseau › Domaines.

#### Lire la page

Sous les chiffres du haut, « À faire » range les points par domaine, du plus grave au moins grave. « Que faire » donne la
ligne à écrire dans le DNS quand Mirador la connaît. Vérifiez-la avant de la copier. Pour cacher un point, ouvrez « ⋯ »
puis « C'est voulu » : il disparaît ici et dans Cybersécurité. Pour le remettre, allez dans Cybersécurité, « points
acceptés ».

Viennent ensuite les domaines qui finissent dans les 12 prochains mois (« ↻ » : renouvelé tout seul), puis une ligne par
nom, avec l'expiration, le bureau d'enregistrement, le certificat, les serveurs DNS et les mails.

Cliquez sur un nom pour ouvrir sa fiche. Vous y trouvez le registre, les sites et sous-domaines (vers quelle adresse et
quelle machine), les faux mails, le chiffrement, les autorités permises, les certificats, les changements et vos notes.
« Modifier » permet d'y noter le prix, le renouvellement et qui s'en occupe.

Les domaines sont relus chaque jour. « Relire maintenant » n'attend pas le lendemain. Pour les registres et les
certificats, il faut au moins dix minutes entre deux lectures.

#### D'où viennent les noms

Mirador trouve les noms dans vos sondes et vos serveurs de messagerie. Ajoutez les autres dans la liste en bas de page.
Pour emporter la liste et les notes sur un autre serveur, utilisez Réglages › Export / import, partie « Domaines ».

#### Suivre la date d'expiration

Mirador vous alerte 30 jours, puis 7 jours avant la fin d'un domaine. Certaines extensions (`.eu`, `.de`, `.io`, `.be`…)
ne donnent pas la date. Écrivez-la dans les notes du domaine, champ « Expire le », pour avoir les mêmes alertes, et
changez-la après chaque renouvellement.

#### Réagir si un domaine est peut-être volé

Ces deux alertes sont critiques :

- **Domaine peut-être transféré** : le bureau d'enregistrement a changé, le verrou a été retiré, un transfert est en cours
  ou le domaine est suspendu. Pour les extensions de pays (`.fr`…), Mirador ne peut pas lire le verrou.
- **Serveurs DNS changés** : quelqu'un a peut-être pris la main sur le domaine.

Si ce n'est pas vous, connectez-vous chez le bureau d'enregistrement, puis :

1. Refusez le transfert, s'il y en a un.
2. Changez le mot de passe et activez la double authentification.
3. Remettez les bons serveurs DNS et le verrou.

#### Vérifier où mènent vos sites

**Adresse d'un site changée** (avertissement) : un site mène à une adresse qui n'est à aucune de vos machines. Si c'est un
nouvel hébergeur ou un CDN, choisissez « C'est voulu » dans Cybersécurité. Si l'adresse est à vous, ajoutez-la dans
Cybersécurité › Vu d'Internet.

**Sous-domaine qui mène à un nom disparu** : retirez l'alias (CNAME) du DNS, car quelqu'un d'autre pourrait reprendre ce
nom.

#### Surveiller les certificats

« Certificats à vérifier » s'active dans Réglages › Fonctions (décoché au départ). Mirador lit alors les journaux publics
par `api.certspotter.com`, qui reçoit le nom de vos domaines. Il vous prévient si une autorité jamais vue crée un
certificat pour l'un d'eux. Il ne signale pas un certificat de votre autorité habituelle pour un nom déjà connu.

« Cert Spotter est en panne » veut dire que ce service ne répond pas ; vos certificats n'y sont pour rien. Mirador garde les
derniers résultats et réessaie tout seul, d'abord au bout de 30 minutes. Le message passe en orange après deux jours.

L'enregistrement DNS **CAA** dit quelles autorités ont le droit de créer un certificat. Sans lui, toutes le peuvent.
Mirador propose la ligne à ajouter d'après votre certificat actuel. Si vous utilisez plusieurs autorités, sous-domaines
compris, mettez-les toutes : une autorité oubliée ne pourra plus renouveler.

#### Régler « pas de réponse du DNS » pour DNSSEC

Le DNS du serveur refuse sans doute la question, ce que fait `systemd-resolved` tel qu'il est réglé sur Ubuntu. Mirador
essaie alors le registre de l'extension, si le port 53 est ouvert en sortie. S'il est filtré, donnez à Mirador les DNS de
votre hébergeur. Les adresses ci-dessous sont des exemples.

1. Vérifiez qu'un conteneur peut joindre ces DNS :
   `docker run --rm --network RESEAU alpine nslookup example.org 192.0.2.1`.
2. Dans le `docker-compose.yml` de Mirador, sous `mirador-server:`, ajoutez `dns: [192.0.2.1, 192.0.2.2]`.
3. Lancez `docker compose up -d mirador-server`.

## Les VM, les conteneurs et les bases de données

Ce chapitre explique comment Mirador trouve vos machines virtuelles, vos conteneurs et vos bases de données, et ce que
vous devez régler pour chacun. Il aide aussi à repérer ce qui est mal dimensionné ou inutilement gardé.

<a id="taille-des-vm"></a>
### Taille des VM

Cette page compare ce que vous avez donné à chaque VM ou conteneur avec ce qui lui a vraiment servi : sa demi-heure la
plus chargée sur les 30 derniers jours. Ouvrez-la depuis Machines › Inventaire › **Taille des VM**. Mirador ne change
rien, il propose.

Les hôtes Proxmox (avec l'agent et son assistant root sur chaque nœud), ESXi, Hyper-V et libvirt y figurent.

La mémoire d'une VM est lue par l'agent installé dedans. Sans agent, elle n'est pas jugée : l'hôte compte aussi le cache,
et le chiffre serait trop haut.

L'avis « trop tôt » veut dire qu'il n'y a pas encore 7 jours de mesures à la taille actuelle. Le compte repart de zéro à
chaque changement de taille. Pour décider, mieux vaut attendre 30 jours.

Pour Proxmox seulement, la page donne les commandes à copier. Une VM prend sa nouvelle taille après un arrêt complet puis
un démarrage. Avant de réduire, pensez aux travaux rares, comme la clôture de l'année ou une grosse mise à jour.

Le calcul est gardé une heure : une mesure toute récente peut donc ne pas y être encore.

<a id="cluster-proxmox"></a>
### Cluster Proxmox

La fiche d'un nœud contient un bloc « Cluster Proxmox », avec les nœuds en ligne, le quorum et les réplications.

C'est l'assistant root de l'agent qui lit les fichiers de Proxmox, toutes les 5 minutes et sans lancer de commande. Si le
bloc manque, mettez l'assistant à jour : il lui faut le format 14 ou plus.

Mirador vous alerte dans trois cas :

| Problème | Au bout de |
|---|---|
| Le quorum est perdu (critique) | 2 min |
| Un nœud est sorti du cluster | 10 min |
| Une réplication a raté | 2 essais de suite |

Dans un cluster de deux nœuds, il suffit que l'un s'arrête pour perdre le quorum. Un « QDevice » sur une troisième machine
l'évite.

<a id="hyperviseurs-linux"></a><a id="agent-linux--libvirtkvm-incus-lxd-nspawn-podman"></a>
### Libvirt/KVM, Incus, LXD, nspawn et Podman

L'agent Linux trouve seul les VM et les conteneurs de ces hyperviseurs. Vous n'avez rien à régler et aucun droit à donner.
Ils apparaissent dans **Schéma réseau › Hébergement**, comme ceux de Proxmox.

Les informations viennent de deux endroits :

- L'agent lit chaque minute les invités en marche dans les cgroups du noyau : processeur, mémoire utilisée et limites.
- L'assistant root lit toutes les 15 minutes la liste complète : VM arrêtées, vCPU, mémoire prévue, système, instantanés.

L'assistant ne fait que lire, et sa source dépend de l'hyperviseur :

- **Libvirt/KVM** : les fichiers XML des VM (`/etc/libvirt/qemu`) et ceux des instantanés. Il ne se connecte pas à libvirtd.
- **Incus et LXD** : l'API locale, par son socket Unix et en GET seulement, pour tous les projets.
- **Nspawn** : les machines rangées dans `/var/lib/machines`.

Sans assistant root, vous ne voyez que les invités en marche, sans leurs instantanés. Avec LXC seul, sans Incus ni LXD,
les conteneurs en marche apparaissent sous le nom « LXC ».

Podman est lu par le même relais en lecture seule que Docker, car son API est compatible. Le schéma affiche alors
« Podman ». Le script d'installation monte le socket de Docker, que le paquet `podman-docker` fournit. Vous pouvez aussi
donner l'adresse d'un relais avec `--docker-proxy`, ce qui n'a pas encore été essayé sur un vrai Podman.

Un instantané libvirt ou Incus de plus de 7 jours déclenche l'alerte *InstantaneAncien*.

Mirador ne lit pas encore bhyve et les jails (FreeBSD), les VM de libvirt en mode session (non root) ni les LXC de libvirt.

S'il manque une VM ou un conteneur, ces commandes montrent sur l'hôte ce que l'agent et son assistant peuvent voir :

```sh
ls /sys/fs/cgroup/machine.slice /sys/fs/cgroup | grep -E 'machine-|nspawn|lxc.payload'
sudo ls /etc/libvirt/qemu /var/lib/libvirt/qemu/snapshot
sudo head -c 2000 /run/mirador-agent/root.json
```

Pour vos tableaux et vos règles, les séries sont `mirador_invite_*` (plateformes `libvirt`, `incus`, `lxd`, `lxc` et
`nspawn`) et `mirador_conteneurs_moteur_info{moteur,version}`.

<a id="hyperv"></a><a id="agent-windows--machines-virtuelles-hyper-v"></a>
### Machines virtuelles Hyper-V

Sur un hôte Windows avec le rôle Hyper-V, l'agent lit les VM dans WMI et les montre dans **Schéma réseau › Hébergement**.
Pour chacune, vous avez l'état, les processeurs et leur utilisation, la mémoire de démarrage, le système invité, les
services d'intégration (pulsation) et les **points de contrôle**, avec leur nombre et la date du plus ancien. La mémoire
utilisée par chaque VM n'est pas encore lue.

#### Donner le droit de lire les VM

Windows ne laisse lire les VM qu'aux administrateurs et au groupe local **« Administrateurs Hyper-V »**. L'agent tourne
sans droits, avec le compte `NT SERVICE\mirador-agent` : par défaut, il voit Hyper-V mais aucune VM. Le volet de l'hôte
affiche alors « VM non lues : droits à donner au compte de l'agent ».

> **Avant d'ajouter l'agent à ce groupe**
>
> Hyper-V n'a pas de droit « lecture seule ». Ce groupe peut aussi démarrer, arrêter, modifier ou supprimer les VM. L'agent
> n'appelle jamais ces actions, mais un agent compromis le pourrait. Ne le faites que si vous tenez à voir les VM de cet hôte.

Sur l'hôte, dans un PowerShell administrateur :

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

#### Lecture, alerte et séries

L'agent lit Hyper-V une fois par minute, avec 7 requêtes WMI.

Un point de contrôle de plus de 7 jours déclenche l'alerte *InstantaneAncien*. Ceux de « récupération », que laissent
parfois les logiciels de sauvegarde, comptent aussi.

Les séries sont `mirador_hyperv_vms`, `mirador_hyperv_releve_erreur{motif}` (`droits` ou `wmi`) et `mirador_invite_*`
(plateforme `hyperv`).

<a id="vsphere"></a><a id="collecteur--hôtes-vmware-esxi-vcenter"></a>
### Hôtes VMware (ESXi, vCenter)

Un collecteur peut lire vos hôtes ESXi et vos vCenter par l'API vSphere (en SOAP, la seule d'un ESXi seul). Il ne fait que
lire et n'agit jamais sur les VM. Celles-ci apparaissent dans **Schéma réseau › Hébergement**, sauf les modèles
(templates), qui sont écartés.

Vous y trouvez :

- Pour chaque VM : allumée ou non, processeurs et leur utilisation, mémoire, système, état des VMware Tools, nombre
  d'**instantanés** et date du plus ancien.
- Pour l'hôte : processeur et mémoire utilisés.
- Pour les banques de données : taille, place libre, montée ou non.

#### Ajouter un hôte

1. Rattachez d'abord l'hôte au collecteur : il doit figurer dans son bloc « Équipements relevés ».
2. Créez un compte de lecture. Sur un ESXi (Hôte › Actions › Autorisations), créez un utilisateur local et donnez-lui le
   rôle **« Lecture seule »** (Read-only) à la racine. Sur un vCenter, donnez ce rôle au niveau du vCenter et cochez
   « Propager aux enfants ».
3. Ouvrez la page du collecteur, onglet Collecte, bloc **Hôtes VMware**, puis « + Lire un hôte VMware ».
4. Donnez l'adresse, sous la forme `192.168.1.30` ou `https://192.168.1.30:443`, puis le compte.
5. Une fois l'hôte lu, cliquez sur « Retenir ce certificat ». Tout autre certificat sera ensuite refusé.

Le certificat d'un ESXi est souvent fait maison. Tant que vous ne l'avez pas retenu, ou que vous n'avez pas donné son
empreinte, il n'est pas vérifié.

#### À savoir

- Le mot de passe est chiffré sur le serveur et jamais réaffiché. Si vous changez l'adresse ou l'utilisateur, il faut le
  ressaisir.
- L'hôte est lu toutes les 2 minutes, réglable de 1 à 15 minutes, avec 20 hôtes au plus.
- La session reste ouverte entre deux lectures, pour ne pas remplir les journaux de l'hôte de connexions. Elle est fermée
  à l'arrêt.
- Un collecteur avec `MIRADOR_SONDES=non` ne lit aucun hôte.

Un instantané de plus de 7 jours déclenche l'alerte *InstantaneAncien* (avertissement), car il grossit sans fin et
ralentit la VM.

Les séries portent le job `vsphere` : `up`, `mirador_vsphere_info`, `mirador_vsphere_hote_cpu_ratio`,
`mirador_vsphere_hote_memoire_octets`, `mirador_vsphere_banque_octets`, `mirador_vsphere_banque_libre_octets`,
`mirador_vsphere_banque_accessible`, `mirador_vsphere_certificat_info` et `mirador_invite_*`, le format commun à tous les
invités. En cas d'échec, `mirador_releve_erreur{motif}` donne la raison.

<a id="place-docker"></a><a id="docker--place-à-récupérer"></a>
### Place à récupérer avec Docker

Cette page montre ce qui occupe le disque sans servir : les images et les volumes qu'aucun conteneur n'utilise, même
arrêté, et le cache de construction. Ouvrez-la depuis Conteneurs › **Place à récupérer**.

Mirador ne supprime rien. Il vous donne les commandes à copier, avec chaque nom écrit.

- **Images** : vous pouvez les supprimer sans risque si elles viennent d'un registre, Docker les télécharge à nouveau. Une
  image faite sur place serait à refaire.
- **Volumes** : ils contiennent des données et leur suppression est définitive. Regardez dedans et sauvegardez avant.

#### Ouvrir la lecture, une seule fois

Relancez le script d'installation de l'agent sur la machine, avec la commande que donne la page. Il met l'agent à jour et
ouvre trois lectures de plus au relais Docker, qui reste en lecture seule. Vos réglages et la clé sont gardés.

Si vous utilisez votre propre relais (`--docker-proxy`), autorisez-y en plus `GET /images/json`, `/volumes` et
`/system/df`. Avec le relais tecnativa, ce sont `IMAGES=1`, `VOLUMES=1` et `SYSTEM=1`.

#### À savoir

- Le relevé a lieu une fois par heure. Après un ménage, attendez le suivant.
- La taille des volumes n'est pas relevée, parce que Docker devrait lire tous leurs fichiers. Une commande à copier la donne.
- Avec Podman, la page est la même et les commandes sont en `podman`. Il n'y a pas de cache de construction.

<a id="exporteurs"></a>
### Bases de données

La page **Bases de données** réunit vos bases PostgreSQL, MySQL, MariaDB, MongoDB, Redis, Valkey, SQLite et DuckDB. Elle
apparaît dans le menu dès qu'une base est connue. Avant cela, ouvrez l'adresse `/databases`.

#### Lire la page

En haut, vous voyez le nombre de bases suivies, leur taille totale et celles qui ont un export. Le bloc « À faire » réunit
ensuite ce qui manque, dit une seule fois, avec les bases concernées.

Pour les courbes, choisissez la mesure (activité, connexions, mémoire ou taille) et la période, de 1 heure à 30 jours. Ce
choix vaut pour toutes les bases. Glissez pour zoomer : toutes les courbes passent au même moment. Un double-clic revient en
arrière. Un trait rouge marque la limite quand une base s'en approche.

Les bases à regarder ont une grande carte. Au-dessus de deux, celles qui vont bien tiennent en une ligne chacune : touchez
la ligne pour voir sa courbe et ses chiffres.

Un bord rouge ou orange signale un problème de la base elle-même. Une sauvegarde manquante ou une version ancienne reste
dans « À faire ».

Deux états se ressemblent :

- **« injoignable »** : l'exporteur répond, mais il n'arrive pas à lire la base.
- **« plus de relevé »** : l'exporteur, le collecteur ou l'agent ne répond plus.

#### Suivre une base sous Docker

L'agent de la machine trouve les bases tout seul. Sous « Trouvées sous Docker, pas encore suivies », la page vous donne
**un seul bloc à coller** sur la machine. Ce bloc crée un compte qui ne voit que l'état de la base et lance un petit
conteneur, l'exporteur. Il n'y a ni port à ouvrir ni collecteur à installer, et cela marche aussi sur un VPS.

Si quelque chose ne va pas :

- **Aucune base n'apparaît** : l'agent est trop ancien, ou il ne lit pas Docker. Dans ce cas, la page Conteneurs est vide.
- **« Access denied » avec MySQL ou MariaDB** : le mot de passe root a changé depuis la création du conteneur. Créez le
  compte à la main.
- **Vous avez lancé l'exporteur vous-même** : ajoutez-lui l'étiquette `mirador.base=NOM_DU_CONTENEUR`. Avec
  `mirador.base=non`, l'agent ne le lit pas.

Pour ne plus suivre une base, lancez `docker rm -f mirador-NOM`, puis supprimez le compte `mirador` dans la base.

#### Suivre une base sans Docker

Il vous faut un collecteur sur le même réseau local et l'exporteur qui correspond à la base : `postgres_exporter`,
`mysqld_exporter`, `mongodb_exporter` ou `redis_exporter`. Le bloc « Suivre une base » de la page donne les commandes et le
filtre à coller dans « Garder ».

Une base PostgreSQL ou MySQL installée sans Docker sur un VPS ne peut donc pas être suivie s'il n'y a pas de collecteur.

#### Alertes communes à tous les moteurs

Deux alertes sont prêtes quel que soit l'exporteur : la base est injoignable, ou 85 % de ses connexions sont prises.

#### PostgreSQL, MySQL et MariaDB

La page montre les connexions prises, les transactions ou requêtes par seconde, les requêtes lentes, la part lue en
mémoire, les interblocages et le retard des copies. Pour PostgreSQL, elle donne aussi la taille de chaque base et sa
progression en 7 jours. Elle signale une version qui ne reçoit plus de correctifs et une machine sans sauvegarde connue.

Vous êtes prévenu dans ces cas :

- Une copie est arrêtée, ou en retard de plus de 5 minutes.
- Une transaction est oubliée depuis plus de 30 minutes.
- Une base PostgreSQL a grossi en un jour de plus de la moitié de sa taille et de plus de 2 Go.

Une copie PostgreSQL peut se dire « à jour » alors que la base principale est arrêtée, si rien n'était en attente. C'est
l'alerte « base injoignable » sur la principale qui vous prévient.

#### MongoDB

La page montre les connexions, les opérations, le cache, la taille, les membres du groupe de copies et leur retard. Une
alerte part si un membre est perdu ou si une copie a plus de 5 minutes de retard.

#### Redis et Valkey

La page montre la mémoire et sa limite, les clés chassées faute de place, la dernière écriture sur le disque et la copie.
Une alerte part dans ces cas :

- La mémoire est prise à 90 % et Redis n'a pas le droit de supprimer des clés.
- Une écriture sur le disque a raté.
- Une copie ne joint plus la base principale.

Les Redis et Valkey que vous ne suivez pas sont rangés à part, dans un volet replié : c'est souvent un simple cache.

#### Exports

Un export est une sauvegarde faite pour la base elle-même, avec `pg_dump`, `mysqldump`, `mongodump`… Mirador le reconnaît
parmi les sauvegardes qu'il suit déjà et n'exporte rien lui-même. Sous Docker, « Faire un export chaque nuit » vous donne
le script.

« aucun connu » n'est pas une alerte : la copie de la machine reste une sauvegarde.

#### SQLite et DuckDB

Ces bases sont de simples fichiers, sans serveur à interroger. Sous Linux, l'agent trouve toutes les 15 minutes celles
qu'un programme garde ouvertes, conteneurs compris. Vous n'avez rien à régler.

La page donne la taille, la progression en 7 jours, le journal, la dernière écriture, le programme ou le conteneur, et
signale une machine sans sauvegarde connue. Mirador ne lit jamais les données : il ne regarde que la taille et les 16
premiers octets, qui donnent le type du fichier.

Si une base manque :

- **Elle n'est ouverte que de temps en temps** : donnez son chemin dans `/etc/mirador-agent/agent.conf`, par exemple
  `MIRADOR_BASES_CHEMINS=/srv/app/ventes.duckdb`. Séparez plusieurs chemins par des virgules ; `*` est accepté.
- **Aucune n'apparaît, ou il manque celle d'un conteneur** : ouvrez « Pas cherchées, ou pas partout » sous le tableau. Vous
  y trouvez les machines sans assistant root, celles dont l'assistant est trop ancien ou n'a pas tous ses droits, et la
  commande à relancer.
- **Elle est dans un conteneur LXC ou Incus** : installez un agent dedans, car celui de l'hôte ne regarde pas à l'intérieur.

Les petites bases posées par le système (micrologiciels, paquets…) sont rangées à part, dans « Bases du système » sous le
tableau : une ligne par fichier, avec le nombre de machines.

Les bases chiffrées ne sont pas trouvées, et celles des navigateurs sont écartées exprès. Seules les 30 plus grosses bases
de chaque machine sont gardées.

Deux alertes sont prêtes :

- La base a grossi en un jour de plus de la moitié de sa taille et de plus de 2 Go.
- Le journal dépasse 1 Go et n'a pas été vidé depuis 6 heures. Redémarrez alors l'application.

> **Ne supprimez jamais le fichier `-wal` ou `.wal`**
>
> Ce journal contient des données de la base.

Pour ne pas chercher ces bases, ajoutez `MIRADOR_BASES_FICHIERS=non` dans le même fichier `agent.conf`.

## Les sauvegardes et la reprise

Ce chapitre explique d'où viennent les sauvegardes que Mirador affiche et comment savoir si une copie existe ailleurs. Il
vous aide aussi à préparer l'arrêt d'une machine, ou celui de tout le site.

<a id="sauvegardes-detectees"></a>
### Suivre les sauvegardes détectées

Mirador reconnaît vos sauvegardes tout seul et les propose en bas de la page Sauvegardes. Tant que vous ne les suivez pas,
elles ne préviennent de rien. « Suivre » règle la fréquence attendue et la marge. Pour aller plus vite, cochez-en plusieurs
puis « Suivre la sélection » : elles sont alors attendues chaque jour, avec 2 heures de marge. « Ignorer » est dans « ⋯ ».

- **Déjà couvertes** : une sauvegarde Proxmox vers votre PBS est vue deux fois, par Proxmox VE et par PBS. Si vous suivez celle
  de Proxmox VE, les copies reçues par PBS pendant ce temps sont rangées à part. Une copie PBS en échec reste proposée si
  Proxmox la dit réussie.
- **VM supprimées** : une VM absente de Proxmox, sans sauvegarde depuis 36 heures, n'est plus proposée.

La colonne Taille montre ce qui a été envoyé, puis la taille totale des VM : « 8,7 Go / 69,6 Go ». Il faut pour cela un agent à
jour sur vos nœuds Proxmox VE. Cliquez sur les petits carrés pour voir la date, la durée et la raison de chacun : orange veut
dire bien plus long que d'habitude.

<a id="hors-site"></a>
### Copie hors du site

L'onglet Sauvegardes › **Hors du site** dit, pour chaque VM ou machine, si une copie existe ailleurs et de quand elle date.
Une machine passe en orange si elle n'a aucune copie ailleurs, ou si cette copie a plus de 8 jours.

Avec Proxmox Backup Server, Mirador le sait tout seul : une copie est ailleurs si le serveur PBS qui la garde est sur un
autre site que la machine. Le site se règle sur la page de chaque machine.

Pour un stockage S3, un partage réseau, ou restic et borg vers un autre lieu, c'est à vous de le dire : choisissez
« ailleurs » dans le tableau du bas. Tant qu'aucun endroit n'est ailleurs, rien n'est compté. La page l'indique, sans pastille.

Ce contrôle n'envoie pas d'alerte. Le rapport des sauvegardes contient une ligne avec ce qui n'a pas de copie récente
dehors.

Mirador sait qu'une copie existe, mais il ne sait pas si elle se restaure. Pour cela, servez-vous de l'onglet Essais.

<a id="pbs"></a>
### Proxmox Backup Server

Installez l'agent sur votre serveur PBS : vous n'avez ni API ni jeton à régler. Sa fiche, onglet Système, montre alors chaque
datastore avec sa place, et chaque groupe de sauvegarde (vm/100, ct/105, host/…), espaces de noms compris. Pour chaque
groupe, vous avez la date de la dernière sauvegarde complète et le nombre d'instantanés.

C'est l'assistant root de l'agent qui lit `/etc/proxmox-backup/datastore.cfg` et les dossiers des datastores, toutes les
15 minutes. Un groupe porte le commentaire que vous lui avez donné dans PBS. Sans commentaire, il prend le nom de la VM, si
un nœud Proxmox VE du parc la connaît.

L'alerte *SauvegardePBSAncienne* part quand un groupe n'a pas de sauvegarde complète depuis 36 heures. Si vous sauvegardez
une fois par semaine, mettez 180 heures avec « Régler », sur la page de l'alerte. Au-delà de 8 jours, le groupe est considéré comme abandonné (VM
supprimée, par exemple) et l'alerte s'arrête.

La vérification, l'élagage (prune) et le nettoyage (garbage collector) sont dans **Sauvegardes › Stockage**, bloc **Entretien des datastores** : dernier
passage, copies vérifiées, supprimées et gardées, place libérée. Si une vérification échoue, les VM dont la copie est abîmée
sont nommées. « Suivre » envoie une alerte si un travail échoue ou ne tourne plus. Les élagages lancés par Proxmox VE, VM par
VM, tiennent en une ligne par datastore.

Toutes les tâches de PBS, synchronisation comprise, restent aussi sur la page Tâches planifiées. « syncjob A → B »
est une copie entre deux datastores du même PBS, et « serveur/A ↔ B » une copie avec un autre PBS.

<a id="sauvegardes-api"></a><a id="collecteur--serveurs-de-sauvegarde-veeam-commvault"></a><a id="veeam-et-commvault"></a>
### Veeam, Commvault et NAS Synology

Un collecteur peut lire votre serveur Veeam ou Commvault, ou votre NAS Synology (Hyper Backup et Active Backup for Business). Il ne fait que lire : il ne lance rien, n'arrête
rien et ne change aucun réglage.

- **Les travaux** arrivent dans **Sauvegardes**, comme ceux de Proxmox Backup Server. Chacun montre son dernier résultat, ses
  heures de début et de fin, sa prochaine heure prévue, son message d'échec et son dépôt. Suivez-les pour être prévenu
  d'un échec ou d'un retard.
- **Un NAS Synology** donne en plus le nombre de versions gardées (Hyper Backup), les machines réussies, les erreurs et la
  taille envoyée (Active Backup).
- **Les dépôts** (Veeam) ou pools de stockage (Commvault) sont dans le bloc « Stockage des sauvegardes », avec leur taille, leur
  place libre et leur état, en ligne ou non. La place d'un NAS Synology se lit en SNMP.

#### Ajouter un serveur

1. Rattachez d'abord le serveur au collecteur, comme équipement.
2. Créez un compte de lecture sur le serveur de sauvegarde, avec le rôle indiqué plus bas.
3. Ouvrez la page du collecteur, onglet Collecte, bloc **Serveurs de sauvegarde**, puis « + Lire un serveur de sauvegarde ».
4. Donnez l'adresse et le compte.
5. Une fois le serveur lu, cliquez sur « Retenir ce certificat ». Sans empreinte, c'est le premier certificat vu qui est gardé.

| | Veeam Backup & Replication | Commvault | NAS Synology |
|---|---|---|---|
| Version | 12 ou plus | | DSM 7 |
| Adresse | Celle du serveur de sauvegarde, port **9419** (ajouté s'il manque) | Celle du serveur web (Command Center), en `https` | Celle du NAS, port **5001** (ajouté s'il manque) |
| Rôle du compte | **« Veeam Backup Viewer »** (Menu › Utilisateurs et rôles) | **« View »** sur les clients à suivre | Groupe **« administrators »** (voir plus bas) |

Avec Commvault, Mirador essaie `/commandcenter/api`, puis `/webconsole/api`.

Pour vérifier un accès Veeam depuis la machine du collecteur, lancez cette commande avec votre adresse et votre compte. Le
mot de passe est demandé, il ne reste pas dans l'historique.

```bash
curl -sk -H 'x-api-version: 1.1-rev0' --data-urlencode grant_type=password --data-urlencode username=LECTURE --data-urlencode "password=$(read -rsp 'Mot de passe : ' p; echo "$p")" https://192.168.1.40:9419/api/oauth2/token | head -c 200
```

#### Préparer un NAS Synology

Synology n'a pas de rôle « lecture seule » pour ces deux outils : DSM ne les montre qu'au groupe « administrators ». Créez
donc un compte qui ne sert qu'à Mirador, et fermez-lui tout le reste :

1. Dans DSM, ouvrez **Panneau de configuration › Utilisateur et groupe**, puis créez un compte avec un mot de passe long.
2. Mettez-le dans le groupe **administrators**.
3. Donnez-lui « Aucun accès » à tous les dossiers partagés, et « Refuser » à toutes les applications, sauf DSM.
4. Si la double authentification est obligatoire pour les administrateurs, activez-la sur ce compte et copiez sa clé
   secrète dans « Clé 2FA du compte ». Mirador calcule alors le code lui-même.
5. Dans **Sécurité › Protection**, autorisez l'adresse du collecteur si le blocage automatique est actif.

Si une sauvegarde n'apparaît pas, autorisez aussi Hyper Backup ou Active Backup for Business à ce compte. Après deux
connexions refusées de suite, Mirador attend 30 minutes pour ne pas faire bloquer son adresse par le NAS.

Hyper Backup et Active Backup n'ont pas d'API documentée par Synology : une mise à jour du NAS peut demander une mise à jour
de Mirador. Si un seul des deux outils ne répond plus, l'autre reste lu.

#### Résultats et alertes

Les logiciels ne traitent pas une réussite partielle de la même façon. Un « Warning » de Veeam compte comme réussi, et
son message est gardé. Un « Completed w/ one or more errors » de Commvault compte comme un échec (code 2), parce que des
fichiers manquent. Une sauvegarde faite en partie par un NAS Synology s'affiche « Échec partiel ».

En plus des alertes sur les tâches que vous suivez (en échec ou en retard), trois alertes surveillent le serveur :

| Alerte | Quand |
|---|---|
| *SauvegardeAPIIllisible* | Le serveur n'a pas pu être lu depuis 30 min |
| *DepotSauvegardePlein* | Un dépôt a moins de 10 % de place libre |
| *DepotSauvegardeHorsLigne* | Un dépôt est hors ligne |

#### À savoir

- Le mot de passe et la clé 2FA sont chiffrés sur le serveur et jamais réaffichés.
- Le serveur est lu toutes les 5 minutes, réglable de 2 à 60 minutes, avec 10 serveurs au plus.
- Un collecteur avec `MIRADOR_SONDES=non` ne lit aucun serveur.

Les séries portent le job `sauvegardes_api` et l'étiquette `logiciel` : `up`, `mirador_sauvapi_info`,
`mirador_sauvapi_travaux`, `mirador_sauvapi_certificat_info`, `mirador_depot_octets`, `mirador_depot_en_ligne` et
`mirador_tache_*`, le format commun à toutes les tâches. En cas d'échec, `mirador_releve_erreur{motif}` donne la raison.

<a id="si-elle-s-arrete"></a>
### Si cette machine s'arrête

Avant une maintenance, cette page vous dit ce qui tombera avec la machine. Ouvrez-la depuis la page de la machine, bouton
**Si elle s'arrête**. Mirador ne fait que lire : il n'arrête et ne commande rien.

Vous y voyez :

- Les machines et les VM qui tombent avec elle.
- Les applications : « en panne » si un élément clé tombe, « dégradée » sinon.
- Les conteneurs et les sondes touchés.
- Les copies de sauvegarde hors d'accès, et les sauvegardes prévues dans les 24 heures.

Mirador s'appuie sur les hôtes des VM, le schéma réseau, les dossiers partagés montés (NFS, SMB) et les dépendances écrites
dans Silences. S'il manque un lien, ajoutez-le dans Silences › Dépendances.

La page montre le pire cas. Mirador ne sait pas qu'un second câble existe, qu'un cluster déplacera les VM ou qu'un second
DNS prendra le relais.

<a id="dossier-de-reprise"></a>
### Dossier de reprise

Le jour où tout est éteint, Mirador l'est aussi. Ce document vous dit alors dans quel ordre rallumer, avec les adresses, les
copies et vos notes. Les administrateurs le trouvent dans Machines › Inventaire › **Reprise**.

Téléchargez-le ou imprimez-le, et gardez-le ailleurs que dans Mirador. La page montre la date du dernier téléchargement, en
orange après 90 jours.

> **C'est un papier sensible**
>
> Il contient les adresses et les notes de toutes les machines. Chaque téléchargement est noté dans l'audit.

L'ordre proposé est le suivant, et une machine n'est jamais placée avant ce dont elle a besoin :

1. Les onduleurs et le réseau.
2. Le stockage.
3. Les hôtes des VM.
4. Le DNS et l'annuaire.
5. Les bases de données.
6. Le reste.

Pour changer l'étape d'une machine, touchez « ⋯ » sur sa ligne et choisissez-en une autre. Votre choix passe avant ce que Mirador a trouvé.

Vous pouvez aussi écrire vos consignes, qui sont placées en tête : où sont les clés, qui appeler. N'y mettez pas de mot de
passe.

## Le réseau et les sondes

Ce chapitre explique comment vérifier que vos services et votre connexion Internet répondent, et comment voir à quoi
ressemble votre réseau. Il couvre aussi les serveurs DHCP et les tunnels Pangolin.

<a id="sondes"></a>
### Sondes

Une sonde essaie un service à intervalle régulier, comme le ferait un utilisateur, et vous prévient quand il ne
répond plus. Il en existe quatre types :

| Type | Ce que la sonde vérifie |
|---|---|
| HTTP(S) | La page répond avec le bon code (200 à 399 par défaut), contient le texte attendu et ne contient pas le texte interdit (« Ne doit pas contenir », par exemple « maintenance ») |
| TCP | Le port est ouvert (SSH, base de données…) |
| Ping | La machine répond |
| DNS | Le serveur DNS répond pour un nom, et avec la bonne adresse |

Une sonde ping envoie 3 échos par essai. Un seul retour suffit pour qu'elle soit OK. La perte est affichée (« perte
33 % ») et le temps est l'aller-retour moyen. Si le nom a une adresse IPv4 et une IPv6, Mirador essaie la seconde
quand la première ne répond pas.

#### Choisir d'où part la sonde

- **Depuis un collecteur** : pour les services du LAN, comme Home Assistant, un NAS ou la box.
- **Depuis le serveur Mirador** : pour voir de l'extérieur un Nextcloud ou un site public. Les adresses locales et
  privées sont refusées.

#### Créer des sondes depuis une machine

Ouvrez la page de la machine, bloc « Sondes ». Mirador y propose ce que l'agent a trouvé.

**Pour un ping**, cochez une ou plusieurs des adresses données par l'agent, puis « Enregistrer le ping ». Celle de
la route par défaut vient en premier. Vous pouvez en taper d'autres, séparées par des virgules. Chaque adresse a son
propre ping. Il part du collecteur du site de la machine, choisi d'office. Si la machine n'a pas de site,
choisissez-le dans la liste.

**Pour les services**, l'agent liste les ports ouverts et essaie chacun une fois, en local, pour savoir s'il parle
HTTPS, HTTP ou SSH. Cochez ce qui vous intéresse sous « Sondes proposées », puis « Enregistrer les sondes ».

Décocher un ping ou une sonde déjà créés pour la machine les retire.

Une sonde HTTPS qui vise une adresse IP ne vérifie pas le certificat, car il ne peut pas correspondre à une adresse.
Pour le vérifier, cliquez sur « Modifier » dans la fiche de la sonde, visez le nom du site et décochez « Ne pas
vérifier ».

Un agent antérieur à la version 0.3.9 ne donne pas ses adresses. Le ping reste possible si vous tapez l'adresse.

#### Comprendre les noms proposés

Mirador propose le type suivi de la machine : « PING - nas », « SSH - nas », « HTTPS - nas ».

- Le port est ajouté quand il n'est pas le port habituel (SSH 22, HTTP 80, HTTPS 443) : « SSH 2222 - nas », « HTTPS
  8443 - nas ». Pour TCP, il est toujours écrit : « TCP 9999 - nas ».
- Un service connu garde son nom : « Proxmox - pve1 », « SMB 445 - nas ».

Les alertes utilisent le nom complet. Là où la machine est déjà écrite (vue par machine, fiche de la machine), vous
ne lisez que « SSH ».

#### Modifier, renommer, mettre en pause

Le lien « Modifier » se trouve sur la page Sondes, dans le bloc « Sondes » de la machine et sur la fiche de la
sonde. Si vous renommez une sonde, le nouveau nom suit dans les applications, les étiquettes, les silences, les
maintenances et son objectif de disponibilité, mais l'historique des mesures repart de zéro sous ce nom.

Avant des travaux, cliquez sur « ⏸ Pause » dans la fiche de la sonde ou sur la page Sondes. La sonde est gardée,
sans essai ni alerte, jusqu'à ce que vous cliquiez sur « ▶ Reprendre ».

#### Être prévenu

Deux alertes sont fournies :

- *SondeEnEchec* part après deux essais ratés de suite. Le second est fait 20 s après le premier, quel que soit le
  rythme de la sonde. La raison de l'échec est écrite sur la page Sondes.
- *SondeLente* part quand la réponse dépasse le seuil pendant 5 min.

Vous pouvez espacer les essais jusqu'à 1 h. Le dernier essai reste alors affiché, et suivi par les alertes, jusqu'au
suivant.

#### Lire l'état et la courbe

Sous l'état de chaque sonde, vous lisez l'heure du dernier essai (« Dernier essai 14:32:05 ») et celle du prochain
(« Prochain vers 14:33:05 »). Un résultat met quelques secondes à arriver. S'il manque encore 30 s après l'heure
prévue, la page écrit « En retard (prévu vers …) ».

Une sonde est « sans nouvelles » quand aucun essai n'est arrivé depuis deux intervalles et 2 min. Elle n'est alors
ni OK ni en échec. Regardez l'état du collecteur : il est peut-être arrêté, ou coupé du réseau.

Sur la courbe « Temps de réponse » de la fiche, survolez pour lire une valeur, glissez pour zoomer, double-cliquez
pour revenir. Le seuil de lenteur est écrit sous le titre, et tracé en rouge s'il est proche des mesures.

<a id="post-quantique"></a>
#### Liaison post-quantique : oui ou non

Quelqu'un peut enregistrer aujourd'hui un échange chiffré, et le lire dans plusieurs années avec un ordinateur
quantique. Un échange de clés **post-quantique** (`X25519MLKEM768`) l'empêche. Mirador dit où il est en place :

- **sites suivis par une sonde HTTPS** : « post-quantique : oui » ou « non », page Sondes et fiche de la sonde ;
- **agents et collecteurs** : fiche de la machine, « Détails de la machine » ;
- **tous les agents d'un coup** : page Santé de Mirador, compteur « post-quantique » et colonne « Liaison ».

Rien n'est à activer dans Mirador : l'agent et le serveur le choisissent d'eux-mêmes. « Classique » ou « non » n'est
pas une panne, l'échange reste chiffré. Cela veut dire que le serveur web ou le proxy en face est trop ancien, ou que
sa liste d'échanges de clés a été réduite à la main. « Inconnue » : l'agent est à mettre à jour.

À corriger avant fin 2027 : le [NIST](https://csrc.nist.gov/projects/crypto-transitions) demande de quitter d'ici là les
courbes elliptiques de moins de 384 bits, celles de la plupart des échanges classiques.

<a id="autorite-p256"></a>
#### Sites que Chrome refusera le 15 mars 2027

Ce jour-là, Chrome et Edge cessent d'accepter les autorités de certification qui ont une clé **P-256**
([annonce de Google](https://blog.google/security/keeping-https-connections-safe-in-chrome/)). Le visiteur voit alors une
erreur, même si le certificat du site est encore valable. Mirador le lit à chaque essai d'une sonde HTTPS :

- **le certificat sert encore ce jour-là** : « refusé par Chrome dès le 15 mars 2027 », page Sondes, fiche de la sonde et
  page Cybersécurité ;
- **il finit avant** : simple information, page Cybersécurité. Regardez d'où vient le suivant.

Pour corriger, refaites le certificat chez une autorité en P-384 ou RSA, comme Let's Encrypt. La ligne part dans l'heure.
La clé du site lui-même n'est pas visée, ni les autorités privées (`step-ca`, autorité d'entreprise). Une sonde réglée
sur « certificat non vérifié » ne dit rien.

#### Suivre beaucoup de sondes

Mirador accepte 1 000 sondes au plus. Au-delà de 30, la page Sondes les range par machine, ou par adresse visée pour
celles qui n'ont pas de machine. Les groupes en problème sont ouverts et en tête, les autres sont repliés (« Voir
les N sondes »).

Le bouton « Par machine / Liste » change de vue. La liste s'arrête à 250 lignes, sondes en problème en tête. Au-delà
d'une centaine de sondes, la « Dispo 24 h » est calculée sur un point toutes les quelques minutes. La page
Disponibilité reste exacte.

#### Autoriser le ping sur un collecteur

Le collecteur tourne sans droits particuliers. Pour pinguer, il lui faut le réglage `net.ipv4.ping_group_range`, qui
doit contenir son groupe. Le script d'installation s'en charge, dans le fichier
`/etc/sysctl.d/60-mirador-collector-ping.conf`. Ce fichier est réappliqué à chaque démarrage du collecteur, parce
qu'un conteneur LXC ne le fait pas tout seul.

Si vous lisez « ping impossible sans droits » sur un collecteur déjà installé, relancez le script d'installation.
Vous pouvez aussi taper ces commandes sur le collecteur, en root :

```sh
G=$(id -g mirador-collector)
echo "net.ipv4.ping_group_range = $G $G" > /etc/sysctl.d/60-mirador-collector-ping.conf
sysctl -p /etc/sysctl.d/60-mirador-collector-ping.conf
```

Pour voir le réglage actuel : `sysctl net.ipv4.ping_group_range`. La réponse `1 0` veut dire que la plage est vide
et que personne ne peut pinguer.

#### Mettre à jour un ancien collecteur

- Au-delà de 50 sondes sur un même collecteur, il lui faut la version 0.7.16 ou plus récente. Mettez-le à jour avant
  d'ajouter les sondes : un collecteur plus ancien garde sa configuration du moment et n'applique plus aucun
  changement.
- Un collecteur trop ancien pour connaître les sondes n'en reçoit aucune tant qu'il n'est pas à jour.
- Un collecteur qui ne connaît pas le texte interdit fait la sonde sans ce contrôle. La page le signale : « texte
  interdit pas vérifié ».

<a id="decouverte"></a>
### Sondes : services trouvés sur le LAN

Une fois par jour, les collecteurs peuvent chercher les services ouverts du LAN : SSH, web, DNS, Proxmox VE et
Backup Server, Synology, Home Assistant, imprimantes… La page Sondes vous propose ensuite d'en faire des sondes en
un clic.

La recherche est coupée par défaut. Allumez-la dans **Réglages › IPAM**, « Découverte des services ». L'IPAM
lui-même n'a pas besoin d'être activé.

Chaque proposition reprend le nom connu de l'IPAM, ou celui de la machine du parc. Un service déjà surveillé n'est
pas proposé de nouveau. La sonde est faite depuis le collecteur qui a trouvé le service.

La recherche reste discrète :

- Le collecteur n'essaie que les appareils déjà dans sa table ARP. Le scan ping de l'IPAM, si vous le cochez aussi,
  en trouve davantage.
- La liste des 17 ports TCP est fixée dans le collecteur. Le serveur ne peut choisir ni les ports ni les adresses.
- Chaque essai ouvre une connexion et la referme aussitôt, sans rien envoyer. Le collecteur essaie
  4 appareils à la fois, 1 024 au plus.

Un collecteur réglé avec `MIRADOR_SONDES=non` refuse cette recherche.

<a id="chemin-reseau"></a>
### Sondes : chemin réseau

Quand une sonde tombe en échec (deux essais ratés de suite), Mirador trace le chemin vers sa cible, comme le fait
« traceroute ». Vous obtenez la liste des routeurs traversés, dans le bloc « Chemin réseau » de la fiche de la
sonde. La dernière trace reste visible 7 jours.

Le dernier routeur qui répond montre où ça coince : la box, l'opérateur ou l'hébergeur. Une étoile (« * ») désigne
un routeur qui ne répond pas, ce qui est souvent normal.

La trace est faite par le serveur ou le collecteur qui porte la sonde, jamais par un agent, et une fois par quart
d'heure au plus. Pour les sondes du serveur, le bouton « Tracer le chemin » en lance une à tout moment.

Chaque saut reçoit un écho ICMP, dans la limite de 30 sauts, sans droits root. Il faut le même réglage que pour les
sondes ping : `net.ipv4.ping_group_range` doit couvrir le groupe du service, sinon vous lisez « ping impossible sans
droits ». Il faut aussi un collecteur en version 0.19 ou plus.

<a id="connexion-internet"></a>
### Connexion Internet

La page **Sondes › Connexion Internet** montre la qualité de votre ligne, avec une carte par site. Elle sert surtout
à savoir si un problème vient de chez vous ou de l'opérateur.

#### Préparer les mesures

Ajoutez deux sondes ping par site, faites par le collecteur du site, vers deux opérateurs différents (par exemple
`1.1.1.1` et `9.9.9.9`). À chaque heure, Mirador retient la meilleure des deux. Une cible en panne ne fait donc pas
accuser votre connexion.

Le débit n'est pas mesuré : un test régulier remplirait la ligne et gênerait les utilisateurs.

#### Lire la page

Moins de 0,5 % de paquets perdus, la ligne est bonne. À partir de 2 %, elle est mauvaise. Un essai sans aucune
réponse compte comme une perte totale.

« Les mauvaises heures » affiche une case par heure de la semaine. Une bande qui revient chaque soir indique une
ligne pleine à ce moment-là, chez vous ou chez l'opérateur.

#### Avant d'appeler l'opérateur

1. Comparez avec une sonde ping vers la box. Si la box perd aussi des paquets, le souci est chez vous : câble ou
   Wi-Fi.
2. Si la box va bien, choisissez « 30 jours », puis « Imprimer ». Vous avez un dossier à envoyer.

<a id="schema-reseau"></a>
### Schéma réseau

Mirador dessine votre réseau tout seul, à partir de ce qu'il connaît déjà. Si la page ne vous sert pas, décochez-la
dans **Réglages › Fonctions** : plus rien n'est calculé ni relevé.

#### Vue logique

Elle montre les sous-réseaux de l'IPAM et leurs adresses. Un sous-réseau sans nom affiche son préfixe ; donnez-lui
un nom dans l'IPAM. Les ponts internes des machines (Docker, LXD, Incus, libvirt…) sont ignorés.

#### Hébergement

Elle range les VM, les LXC et les conteneurs sous leur hôte. Les informations viennent de Proxmox, ESXi, Hyper-V,
libvirt/KVM, Incus, LXD, LXC, nspawn, Docker et Podman (voir [hyperviseurs Linux](aide.md#hyperviseurs-linux)).

#### Vue physique

Elle montre quel appareil est branché sur quel port de quel switch. Deux sources la remplissent :

- **Les switchs lus en SNMP** (v1, v2c ou v3), de toutes marques, à déclarer sur la page du collecteur. LLDP, CDP
  (vieux Cisco) et la table des MAC sont lus tout seuls, toutes les 5 min.
- **Le contrôleur UniFi** : bornes, switchs, clients filaires et Wi-Fi.

Un trait plein est un câble vu. Des pointillés signalent un lien déduit : un switch non géré quand plusieurs
appareils sont derrière un même port, ou une VM sans agent.

Les VM et les conteneurs connus sont rangés sous leur hôte et non sur le port du switch, dont le débit est celui de
l'hôte. Une VM Proxmox est reliée à son hôte par l'adresse MAC de ses cartes, même si son nom dans Proxmox diffère
de celui de la machine. Il faut pour cela l'assistant root au format 10 ou plus.

Les machines sans switch connu ont leur propre groupe :

- **Accès Internet direct** : leur route par défaut sort sur une adresse publique, comme un VPS.
- **Branchement inconnu** : toutes les autres machines dont le câble n'est pas connu.

#### Pare-feu, ports agrégés et autres cas

**Pare-feu sans agent.** OPNsense et pfSense suivis par Telegraf sont reconnus comme routeurs, placés en haut avec
Internet au-dessus. Pour relier le vôtre à son switch, donnez son nom (par exemple `fw`) à son adresse côté LAN dans
l'IPAM, ou en alias dans UniFi. Le contrôleur UniFi ne liste pas une passerelle d'un autre fabricant, mais la table
des MAC de ses ports suffit.

**Ports agrégés (LAG) UniFi.** Ils forment un seul lien, « Port 12+13 », avec les vitesses et les débits
additionnés.

**Téléphone IP.** S'il est vu par LLDP, le poste branché sur sa prise est dessiné derrière lui.

**Deux appareils du même nom.** Deux `raspberrypi` sont dessinés séparément, chacun reconnu par son adresse MAC.
Pour deux équipements UniFi, le contrôleur ne dit pas duquel viennent les mesures des ports : ni vitesse ni débit ne
s'affichent. Donnez-leur des noms différents dans UniFi.

#### Lien plus lent que d'habitude

L'alerte *LienPlusLent* (avertissement) signale un port branché dont la vitesse est, depuis 15 min, plus basse que
la plus haute des 7 derniers jours. C'est souvent un câble abîmé ou une prise mal enfoncée. Le lien passe en orange
sur le schéma.

#### Débits en direct

La vue « Débits (direct) » ajoute au schéma physique le débit de chaque lien. Elle se met à jour toutes les 30 s
pendant 15 min ; le lien « Arrêter » coupe avant. Cliquez sur un appareil pour voir son débit et la courbe de la
dernière heure.

La couleur donne l'occupation du lien :

| Couleur | Occupation |
|---|---|
| Vert | Moins de 50 % |
| Orange | 50 à 80 % |
| Rouge | Plus de 80 % |
| Gris | Débit inconnu |

La flèche ↓ va vers l'appareil, ↑ vers son parent, en bit/s.

Les débits sont lus sur les ports des switchs (SNMP, UniFi). À défaut, Mirador prend celui de la carte principale de
la machine, donné par l'agent. Le WAN s'affiche si le routeur a l'agent. Pour une VM, c'est le débit de sa propre
carte si elle a l'agent, sinon rien. Pour un VPS, c'est celui de sa carte.

#### Numéro de VLAN absent

Le numéro vient de Leazone. S'il manque, un administrateur peut le saisir : ouvrez le sous-réseau dans l'IPAM et
remplissez « Numéro de VLAN ». Votre valeur passe devant celle de Leazone. Videz le champ pour revenir à
l'automatique.

<a id="schema-export"></a>
### Schéma réseau : zoom, plein écran, exports

Au-dessus du dessin, des boutons permettent de l'agrandir ou de l'exporter.

#### Zoom et plein écran

Zoomez avec les boutons − et +, ou avec Ctrl + molette. Une fois le dessin agrandi, glissez-le à la souris pour le
déplacer. « Ajuster » revient à la largeur de la carte ou, en plein écran, à tout le dessin.

« Plein écran » occupe toute la fenêtre, et Échap en sort. Un clic sur un élément ouvre son détail par-dessus, à
droite ; le × le ferme.

#### Exporter le schéma

Le menu « Exporter » prend la vue et le site affichés. Tout compte qui voit la page peut exporter, et chaque export
est noté dans l'Audit (« Schéma réseau exporté »).

| Format | Ce que vous obtenez |
|---|---|
| **Image SVG** | Le dessin comme à l'écran, avec les mêmes groupes repliés ou dépliés, net à toute taille. Le fichier est autonome, sans lien |
| **Image PNG** | La même image, faite par le navigateur (il faut JavaScript) |
| **draw.io** | Des boîtes et des liens modifiables, à ouvrir dans diagrams.net (draw.io). Le schéma est complet, « + N autres » dépliés, et placé tout seul |
| **GraphML** | Le schéma complet, pour yEd (boîtes placées) ou Gephi |
| **CSV** | Une ligne par élément, puis une par lien, pour un tableur (séparateur « ; ») |
| **JSON** | Tout le détail, pour un script |

Le JSON contient deux listes. `elements` donne pour chaque élément l'identifiant, le genre, le nom, l'état, le site,
le parent, l'IP, la MAC, la machine et les autres infos. `liens` donne la source, la cible, le genre, les ports et
la vitesse, plus les débits si vous exportez depuis la vue des débits.

<a id="ipam"></a>
### IPAM : serveurs DHCP et plages

Mirador vous prévient quand une plage DHCP se remplit, et quand un serveur DHCP inconnu apparaît sur le réseau.

#### Plage presque pleine

L'alerte part à 90 %, puis à 100 %. Il faut que le collecteur lise Leazone. Mirador ne connaît pas les adresses que
vous avez exclues dans Leazone : une plage avec des exclusions peut donc être pleine un peu avant 100 %.

#### Serveur DHCP inconnu

Toutes les 15 min, le collecteur demande sur le réseau qui distribue des adresses. Il n'en prend jamais.

1. Relancez l'installation du collecteur avec `--dhcp` (`--sans-dhcp` arrête la recherche).
2. Si la machine du collecteur a un pare-feu, laissez entrer le port UDP 68. Sans cela, aucune réponse n'arrive.
3. La première fois, votre propre serveur est signalé comme inconnu, sauf si c'est Leazone. Sur la page IPAM,
   cliquez sur « C'est le mien ».

Le collecteur ne voit que les réseaux où il a une carte. Un VLAN où il n'est pas présent échappe à la recherche. Un
faux serveur qui copie l'adresse du vrai n'en est pas distingué.

<a id="tunnels"></a>
### Tunnels (Pangolin)

Mirador peut suivre vos serveurs Pangolin et vous prévenir quand le tunnel vers un site est coupé. La page **Réseau
› Tunnels** affiche une ligne par site : ouvert ou coupé, version de Newt, trafic. Vous pouvez suivre cinq serveurs
au plus.

#### Ajouter un serveur

La page n'apparaît dans le menu qu'une fois un serveur réglé. Pour le premier, passez par
**Intégrations › Pangolin**.

1. Si Pangolin est hébergé chez vous, allumez son API d'intégration dans `config.yml` :
   `flags: enable_integration_api: true`.
2. Donnez à cette API une adresse en https qui mène au port 3003. La documentation de Pangolin donne un exemple pour
   Traefik (« Integration API »). Cette adresse n'a besoin d'être ouverte qu'à l'adresse IP publique du serveur
   Mirador.
3. Dans l'organisation Pangolin, ouvrez « API Keys » et créez une clé avec le seul droit « List Sites ». Mirador
   n'en utilise pas d'autre.
4. Dans Mirador, saisissez l'adresse de l'API (`https://api.example.org`), pas celle du tableau de bord de Pangolin.

#### Alertes et limites

*TunnelCoupe* (critique) part après 5 min de coupure. *PangolinIllisible* part quand Mirador ne peut plus lire l'API
depuis 15 min. Un site jamais connecté, ou à approuver, ne déclenche rien.

Si Mirador est lui-même derrière ce Pangolin et que le serveur entier tombe, il vous prévient toujours, car ses
messages sortent sans passer par Pangolin. En revanche, sa page n'est plus joignable de l'extérieur.

#### Éteindre la fonction

Cliquez sur « Éteindre » en bas de la page. Plus rien n'est lu, aucune alerte ne part et la page quitte le menu. Vos
réglages sont gardés. Pour la rallumer, cliquez sur « Allumer » dans **Intégrations**. La messagerie s'éteint de la même
façon, dans Messagerie › Réglages.

## Les équipements sans agent et le courant

Certains équipements n'acceptent pas d'agent : contrôleur Wi-Fi, carte de gestion d'un serveur, onduleur. Ce chapitre
explique comment les faire lire par un collecteur, et comment Mirador suit les coupures de courant et la consommation.

<a id="unifi"></a><a id="collecteur--contrôleur-unifi"></a>
### Contrôleur UniFi

Un collecteur peut lire votre contrôleur UniFi : ses bornes, ses switchs et ses clients filaires et Wi-Fi.

Créez pour cela un compte local en **lecture seule** : dans UniFi › Admins, ajoutez un compte avec le rôle « View Only » et
l'accès local seulement. Avec UniFi OS, une clé API convient aussi.

Si le certificat du contrôleur est fait maison, donnez son empreinte. Lancez cette commande depuis le collecteur :

```bash
openssl s_client -connect IP:443 </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256
```

Vous pouvez coller le résultat tel quel, les « : » sont retirés tout seuls.

Le mot de passe et la clé API sont chiffrés sur le serveur et jamais réaffichés.

<a id="bmc"></a><a id="collecteur--cartes-de-gestion-idrac-ilo-ipmi"></a>
### Cartes de gestion (iDRAC, iLO, IPMI)

La carte de gestion d'un serveur connaît l'état de son matériel, même quand le système ne répond plus. Un collecteur peut y
lire la santé globale (système, processeurs, mémoire), si le serveur est sous tension, les températures, les ventilateurs,
les blocs d'alimentation et la consommation en watts. Le tout s'affiche sur la fiche de l'équipement, bloc « Matériel ».

Mirador ne fait que lire. Il n'allume et n'éteint jamais le serveur, et n'ouvre pas sa console.

#### Ajouter une carte

1. Créez sur la carte un compte **en lecture seule** : rôle « Read Only » sur iDRAC, seulement le droit « Login » sur iLO,
   privilège « User » en IPMI.
2. Ouvrez la page du collecteur, onglet Collecte, bloc **Cartes de gestion**, puis « + Lire une carte de gestion ».
3. Choisissez le protocole d'après le tableau, puis donnez l'adresse et le compte.
4. En Redfish, une fois la carte lue, cliquez sur « Retenir ce certificat ». Tout autre certificat sera ensuite refusé.

| Protocole | Pour quelles cartes | Adresse |
|---|---|---|
| **Redfish** (HTTPS) | iDRAC 8 et 9, iDRAC 7 au firmware 2.40 ou plus ; iLO 5, 6 et 7, iLO 4 au firmware 2.30 ou plus ; Supermicro X10 et plus ; Lenovo XClarity ; OpenBMC | `192.168.1.50` ou `https://192.168.1.50:8443` |
| **IPMI 2.0** (UDP 623) | Les cartes plus anciennes | L'adresse IP seulement, pas de nom |

Le certificat d'une carte est souvent fait maison. Tant que vous ne l'avez pas retenu, ou que vous n'avez pas donné son
empreinte, il n'est pas vérifié.

En IPMI, activez « IPMI over LAN » sur la carte. Le mot de passe est limité à 20 caractères.

#### Alertes

| Alerte | Gravité | Quand |
|---|---|---|
| *BmcSanteDegradee* | Avertissement | La carte signale une santé dégradée depuis 10 min |
| *BmcSanteCritique* | Critique | La carte signale une santé critique depuis 5 min |
| *BmcCapteurEnPanne* | Critique | Un capteur est en panne depuis 5 min |
| *BmcInjoignable* | Avertissement | La carte n'a pas pu être lue depuis 15 min |

#### À savoir

- Le mot de passe est chiffré sur le serveur et jamais réaffiché. Si vous changez l'adresse, le protocole ou l'utilisateur,
  il faut le ressaisir.
- La carte est lue toutes les 2 minutes, réglable de 1 à 15 minutes, avec 20 cartes au plus.
- Un collecteur avec `MIRADOR_SONDES=non` ne lit aucune carte.

Les séries sont `up`, `mirador_bmc_info`, `mirador_bmc_allume`, `mirador_bmc_sante{partie}`,
`mirador_bmc_capteur_sante{type,capteur}`, `mirador_bmc_temperature_celsius`, `mirador_bmc_ventilateur`,
`mirador_bmc_puissance_watts` et `mirador_bmc_certificat_info`. En cas d'échec, `mirador_releve_erreur{motif}` donne la
raison.

<a id="collecteur--exporteurs-prometheus"></a>
### Exporteurs Prometheus

Si une application ou un appareil de votre réseau a déjà un exporteur Prometheus, un collecteur peut le lire. Rattachez
d'abord l'équipement au collecteur. Ouvrez ensuite la page du collecteur, onglet Collecte, bloc **Exporteurs Prometheus**, puis
« + Lire un exporteur ».

| Champ | Ce qu'il faut mettre |
|---|---|
| Équipement | La machine sous laquelle les séries sont rangées |
| Nom (job) | Par exemple `node`, `nut` ou `app` |
| Adresse | Une adresse du LAN, en `http://` ou `https://`, avec le chemin (souvent `/metrics`). Ni redirection, ni proxy |
| Intervalle | De 15 s à 10 min, 1 min par défaut |
| Garder | Une expression régulière sur le nom des séries, pour n'en garder qu'une partie |
| Jeton | Envoyé en `Authorization: Bearer`, en https seulement. Il est chiffré sur le serveur et jamais réaffiché |
| Empreinte | Pour un certificat fait maison, avec la même commande que pour [UniFi](#unifi) |

Par exemple, `node_(cpu|memory|filesystem)_.*` dans « Garder » ne laisse passer que le processeur, la mémoire et les
systèmes de fichiers de `node_exporter`.

Ces noms de job sont réservés : `snmp`, `unifi`, `leazone`, `sondes`, `certificats`, `netflow`, `syslog`, `mirador-agent` et
`mirador-collector`.

Un collecteur lit 20 exporteurs au plus. Pour chacun, il garde 2 000 séries et coupe le reste, avec 8 étiquettes par série
et une page de 8 Mio au maximum.

Les séries `up` et `mirador_…` de l'exporteur sont ignorées. Ses étiquettes `instance`, `job`, `site`… deviennent
`exported_…`.

Mirador ajoute ses propres séries : `up` (1 si l'exporteur a été lu, 0 en cas d'échec), `mirador_exporteur_series`,
`mirador_exporteur_series_coupees` et `mirador_exporteur_duree_secondes`. En cas d'échec, `mirador_releve_erreur{motif}`
donne la raison.

Comme pour les sondes, un collecteur avec `MIRADOR_SONDES=non` dans son fichier local ne lit aucun exporteur.

<a id="onduleur-reseau"></a>
### Onduleur avec carte réseau

Un onduleur qui a sa propre carte réseau peut être lu en SNMP par un collecteur. Mirador lit l'alimentation (secteur ou
batterie), la charge et l'autonomie de la batterie, la température, la charge de l'onduleur, les watts, les tensions et les
alarmes. Il ne fait que lire et ne peut ni couper ni redémarrer une prise.

Cela marche avec les cartes APC et avec celles qui suivent la norme des onduleurs (UPS-MIB, RFC 1628), c'est-à-dire la
plupart.

1. Mettez le collecteur à jour. Un ancien collecteur refuse le préréglage « onduleur ».
2. Sur la page du collecteur, ajoutez un relevé SNMP avec le préréglage « onduleur ».
3. Donnez l'adresse de la carte et une communauté en lecture. Préférez SNMP v3 si la carte le permet.

Si rien ne remonte, vérifiez que SNMP est activé sur la carte et qu'elle autorise l'adresse du collecteur.

Les alertes et les courbes sont fournies. L'onduleur compte aussi pour les [coupures de courant](#coupure-courant) et la
[consommation](#consommation).

<a id="coupure-courant"></a>
### Coupure de courant

Quand un onduleur passe sur batterie, vous recevez une seule alerte « Coupure de courant » pour tout le site. Les machines
du même site qui se taisent y sont ajoutées, au lieu d'envoyer chacune leur message. Au retour du courant, un message vous
dit lesquelles sont encore éteintes.

#### Ce qu'il faut

- Un onduleur relevé en SNMP, par sa carte réseau ou par le NAS Synology sur lequel il est branché.
- Le même **site** réglé sur les machines et sur l'onduleur ou le NAS (ou son collecteur). Sans site, rien n'est regroupé.

Pour un autre onduleur, suivi par NUT par exemple :

1. Créez une règle, comme `network_ups_tools_ups_status{flag="OB"} == 1`.
2. Ouvrez Alertes › Silences et maintenances › Dépendances.
3. Ajoutez le nom de votre règle dans le champ « Règles qui veulent dire « onduleur sur batterie » ».

#### Pendant la coupure

Si les machines s'éteignent l'une après l'autre, vous recevez un message toutes les 15 minutes au plus.

Si le NAS s'éteint parce que la batterie est vide, Mirador n'annonce pas le retour du courant. Il attend que l'onduleur
réponde de nouveau, pendant 24 heures au plus.

Les coupures passées sont dans Alertes › Coupures.

<a id="consommation"></a>
### Consommation électrique

La page **Consommation** vous dit combien vos équipements consomment et ce qu'ils vous coûtent. Elle montre les watts en ce
moment, la moyenne sur 24 heures, les kWh et le coût par mois et par an, et une courbe sur 30 jours. Elle apparaît dans le menu
dès qu'un appareil donne ses watts. Avant cela, ouvrez l'adresse `/energy`.

Les watts peuvent venir de ces appareils :

- Un onduleur branché sur un NAS Synology relevé en SNMP.
- Un onduleur avec carte réseau, relevé en SNMP.
- La carte de gestion d'un serveur (iDRAC, iLO…).
- Un onduleur suivi par NUT, avec `nut_exporter` lu par le collecteur.

#### Régler la page

Pour voir le coût, donnez le prix du kWh dans les réglages de la page.

« puissance à donner » veut dire que l'onduleur ne donne que sa charge en %. Entrez sa puissance maximale en **watts**, pas en
VA.

#### Ne pas compter deux fois

Dès qu'un onduleur est présent, les cartes de gestion ne sont pas ajoutées au total : le serveur est sans doute branché
derrière. Vous pouvez changer cela pour chaque appareil.

Un onduleur vu à la fois par le NAS (en USB) et par sa carte réseau est compté deux fois. Mettez l'un des deux sur « non » dans
les réglages.

#### À savoir

Un onduleur se trompe souvent de 5 à 10 %. Ne prenez pas ces chiffres pour ceux d'un compteur.

Pour couper la page, ouvrez Réglages › Fonctions › « Consommation électrique ». Plus rien n'est alors calculé, et vos réglages
sont gardés.

## Le trafic web

Ce chapitre explique comment suivre ce que reçoivent vos serveurs web : combien de requêtes, combien d'erreurs, en
combien de temps, et de la part de qui. Vous y trouverez aussi comment bloquer une adresse et comment compléter un
journal d'accès.

<a id="trafic-web"></a>
### Trafic web : journaux d'accès

L'agent lit les journaux d'accès des serveurs web de la machine : nginx, Apache, Traefik, Caddy, HAProxy et Nginx
Proxy Manager. Il les trouve sur l'hôte ou dans la sortie des conteneurs. Chaque minute, il compte par site les
requêtes par famille de codes, les temps de réponse et les volumes. Les lignes brutes ne quittent jamais la machine.

La fonction est éteinte au départ. Activez-la dans **Réglages › Fonctions**, puis donnez à l'agent le droit de
lire :

- **Fichiers sur l'hôte** : relancez le script d'installation de l'agent avec `--trafic-web`. Il n'ouvre la lecture
  que sur les dossiers des serveurs web.
- **Conteneurs** : rien à faire si le journal va vers la sortie standard.

#### Où trouver quoi

| Page | Ce que vous y trouvez |
|---|---|
| **Trafic web › Trafic** | Les chiffres, les courbes, les sites, les classements et le direct. La carte du monde montre les requêtes par pays (avec la GeoIP) ; un clic ouvre celles du pays, et en direct elle bouge chaque seconde. Une ligne orange apparaît si une source est à corriger |
| **Trafic web › Requêtes HTTP** | Chaque requête, une à une, en direct, avec des filtres, une pause et un export CSV |
| **Trafic web › Sources** | Tous les journaux trouvés, ceux à corriger en haut, les cartes « À corriger », les machines (pour en exclure) et les pages de métriques |
| **Réglages › Trafic web** | Les chemins et adresses des clients, ce qui est gardé, la suppression des données |
| **Machine › onglet Trafic web** | La dernière heure de la machine : chiffres, sites, sources, si elle en a |

<a id="à-regarder-et-comparaison-avec-la-veille"></a>
#### Repérer ce qui change

Chaque chiffre est comparé à une période semblable : la même heure hier pour 15 min et 1 h, les 24 h d'avant, ou les
7 jours d'avant. Rien n'est écrit si le site était inconnu ou presque sans visite.

« À regarder » liste les sites qui méritent un coup d'œil :

- Un site qui ne reçoit plus rien, alors que son journal est toujours lu.
- Plus de 5 % d'erreurs 5xx.
- Trois fois plus ou trois fois moins de requêtes.
- Des réponses lentes.

Ce ne sont pas des alertes : aucun message n'est envoyé.

Un administrateur peut cliquer sur « Masquer » pour cacher une ligne, pour ce site et cette raison. C'est utile pour
un site qui garde ses connexions ouvertes et paraît lent. Un site muet ou un trafic inhabituel reste caché 14 jours.
Des erreurs ou de la lenteur restent cachées jusqu'à ce que vous cliquiez sur « Remettre », dans « Masqués ». Les
alertes ne changent pas.

#### Lire les courbes

- Passez la souris (ou touchez) pour lire les valeurs.
- Glissez pour zoomer, double-cliquez pour revenir. Sur 24 h ou 7 jours, un zoom montre plus de points. Le lien de
  la page garde le zoom.
- Cliquez sur un code (2xx, 5xx…) pour le masquer et voir les autres en grand.
- Le plein écran est en haut à droite. La semaine d'avant et les exports PNG et CSV sont dans « ⋯ ».

Sur 15 min et 1 h, les chiffres, les courbes et les sites se rechargent chaque minute.

#### Comprendre les temps de réponse

La surface colorée va de la médiane au p95, et la valeur écrite est la plus haute. À côté de l'heure, vous lisez le
nombre de requêtes par minute : un p95 calculé sur trois requêtes ne vaut pas grand-chose.

- **Valeur « > 30 s »** : la réponse est plus longue que la plus grande tranche mesurée. Vous lisez « > 2,5 s » tant
  que l'agent n'est pas à jour.
- **Zone grise, ou pointillé si c'est court** : il n'y a eu aucune requête, ou leur journal ne donne pas la durée.
  C'est écrit dessus, et une phrase sous la courbe nomme les machines concernées.
- **Trou dans la courbe** : rien n'a été relevé à ce moment-là.

Certaines durées ne sont pas comptées, car elles sont longues par nature : celle des WebSocket, celle des agents
Mirador qui attendent leur configuration (40 s) et celle des pages de Mirador qui se mettent à jour toutes seules.

#### Savoir si c'est l'application ou le proxy

Quand le journal le permet, Mirador dit d'où vient une lenteur ou une panne :

- **Sous le temps de réponse**, la part du temps passée dans l'application. Elle est haute : chercher du côté de
  l'application. Elle est basse : regarder le proxy ou la connexion du visiteur.
- **Sous les erreurs 5xx**, combien n'ont eu aucune réponse de l'application : elle est arrêtée, ou trop longue.
- **Dans Requêtes HTTP**, la colonne « Réponse de » : application, proxy seul, ou pas de réponse.

| Serveur | Ce qu'il dit |
|---|---|
| Traefik en JSON | Tout, sans rien régler |
| nginx | Tout, avec les deux champs `app` et `entete` du réglage conseillé plus bas |
| HAProxy avec `option httplog` | Tout, sans rien régler |
| Nginx Proxy Manager | Qui a répondu, sans le temps |
| Apache, Caddy | Rien : leur journal ne le contient pas |

Traefik compte la réponse jusqu'à son dernier octet. Un visiteur avec une connexion lente, ou un gros fichier, fait donc
monter la part de l'application.

**30 jours.** Cette période montre les courbes et les classements du mois. Elle n'est pas comparée au mois d'avant, qui
n'est plus gardé.

#### Voir chaque requête en direct

L'onglet **Requêtes HTTP** montre les requêtes une à une, la plus récente en haut. Les 1 000 dernières restent à
l'écran. Le direct s'arrête tout seul après 15 min, ou 30 s après avoir quitté la page, et rien n'est gardé.

**Filtrer.** Vous pouvez choisir :

- La machine, le site et la méthode.
- Les codes (2xx…, ou « Erreurs » pour 4xx et 5xx).
- Une partie du chemin.
- Le client, par son adresse exacte ou par son début finissant par « . » (`203.0.113.`).
- Le logiciel : navigateurs, robots ou outils.
- Une durée minimale, avec « Plus lent que (ms) ».
- Le pays, si la GeoIP est active : un code en deux lettres (`FR`), ou un clic sur un drapeau.

Cliquer sur une valeur du tableau l'ajoute aux filtres, et le ✕ d'une puce la retire. La page n'est pas rechargée :
les lignes déjà à l'écran qui passent le filtre restent. Sur téléphone, la barre est repliée sous le bouton
**Filtres (n)**. Les chiffres en haut de **Trafic** ouvrent aussi cette page, déjà filtrée.

**Tout sauf.** Le bouton ⇄ d'une puce inverse le filtre : tout sauf cette valeur. Deux raccourcis sont prêts : « Sans
les robots » et « Sans mon adresse ». Vous pouvez écarter 10 valeurs par champ.

**Garder une recherche.** Dans le menu « ★ Recherches », donnez un nom au filtre affiché. Il vous est propre, et vous
pouvez en garder 30.

**Le résumé.** Au-dessus du tableau, un bloc résume les lignes affichées : erreurs, temps de réponse, et un point par
requête selon l'heure et la durée. Cliquez sur un point pour voir sa ligne. En dessous, les sites, chemins et codes les
plus présents servent à filtrer, ou à écarter avec ≠.

Le filtre part aux agents, qui envoient toutes les requêtes correspondantes, dans la limite de 200 par seconde et
par machine. Sur un site très chargé et sans filtre, vous ne voyez qu'un échantillon ; un message orange le dit.

**Garder ou vider l'écran.** « Pause » fige l'affichage, et les requêtes reçues entre-temps apparaissent à la
reprise. « Vider l'écran » efface les lignes, « Exporter (CSV) » les enregistre.

**Données sensibles.** Les chemins sont montrés sans leurs paramètres et les identifiants sont remplacés par « … ».
Les adresses suivent le choix fait dans **Réglages › Trafic web**.

**Créer une alerte.** Ce bouton ouvre une règle déjà remplie avec la machine, le site, les codes et la lenteur.
Réglez le seuil, testez, puis enregistrez. Dans l'autre sens, une alerte web (erreurs, lenteur, balayage) a un
bouton qui ouvre cette page déjà filtrée.

#### Garder les erreurs 5xx pendant 24 h

Pour retrouver une erreur passée, cochez « Garder les erreurs 5xx 24 h » dans **Réglages › Trafic web**. La case est
décochée par défaut. Les réponses 5xx sont alors gardées une par une pendant 24 h, 5 000 par machine au plus. Vous
les retrouvez dans « Erreurs 5xx (24 h) », avec les mêmes filtres. Décocher la case les supprime tout de suite.

#### Bloquer une adresse

Sur la page **Requêtes HTTP**, filtrez sur une adresse entière. « Bloquer » vous propose alors deux moyens :

- Des commandes nftables et iptables, à copier et à lancer vous-même. Mirador ne touche à aucun pare-feu.
- **Ajouter à la liste de blocage**, si la liste est publiée. Vous retirez l'adresse plus tard dans **Flux bloqués ›
  Liste de blocage**.

Pour savoir si une adresse est déjà bloquée, tapez-la dans « Cette adresse est-elle bloquée ? », sur la page de la
liste. Vous voyez si elle l'est, par quelle plage et jusqu'à quand.

#### Gérer la liste de blocage

La page **Flux bloqués › Liste de blocage** réunit les adresses que vos pare-feu et vos VPS doivent refuser. Mirador
propose les adresses insistantes, et un administrateur coche celles à bloquer. L'hébergeur est écrit à côté de
chacune.

**Ce qui est proposé :**

- Les adresses souvent bloquées par vos pare-feu.
- Celles qui ratent souvent la connexion SSH : 20 fois, réglable.
- Celles qui ont 20 mots de passe de messagerie refusés ou plus. Ce nombre se change dans les réglages, 0 pour ne
  pas en tenir compte. Elles sont toujours à confirmer.
- Une plage, dès que 3 adresses insistantes sont dans le même réseau : le `/24` en IPv4, le `/64` en IPv6. Bloquer
  une plage bloque aussi les voisins, donc elle est toujours à confirmer. Elle n'est jamais proposée si elle
  contient une adresse protégée.

**La durée** se choisit : 1, 7 ou 30 jours, toujours, ou auto. En auto, le blocage dure 7 jours, puis 30 et 90 si
l'adresse revient.

**« Publier sans confirmation »** bloque les adresses toutes seules. C'est déconseillé : une adresse source peut
être inventée.

#### Éviter de bloquer quelqu'un par erreur

L'adresse d'où une machine parle au serveur n'est jamais bloquée. Celle qu'une machine dit seulement avoir reste à
confirmer, avec le nom de la machine.

Mirador ne se bloque pas lui-même. Il cherche dans le DNS l'adresse de son interface et son adresse d'ingestion
(**Réglages › Interface**), puis refuse ces adresses et les plages qui les contiennent. Si elles étaient déjà dans la
liste, elles en sortent. Si le DNS ne répond pas, ajoutez-les à « Jamais bloquées ».

Le réseau d'un utilisateur est protégé lui aussi. Mirador reconnaît un réseau d'où une boîte a été ouverte avec
succès dans les 30 derniers jours, ou d'où quelqu'un se sert de Mirador (session ouverte, appareil resté connecté).
Une telle adresse n'est jamais publiée toute seule. Si elle l'est déjà, un message le dit en haut de « Adresses
publiées », avec un bouton « Retirer ». Pour la bloquer à la main, il faut cocher « Bloquer même le réseau d'un
utilisateur ».

Si vous utilisez HetrixTools pour votre supervision, cochez « Ne jamais bloquer les sondes HetrixTools » dans les
réglages de la liste. Leurs adresses sont relues chaque jour, par une sortie HTTPS vers hetrixtools.com.

#### Suivre les VPS qui lisent la liste

Un script installé sur chaque VPS relit la liste toutes les 15 min, sur l'adresse des agents (**Réglages ›
Interface**, adresse d'ingestion). Vous n'avez rien à ouvrir sur l'interface.

Si Mirador ne répond pas, le script fait cinq essais en deux minutes environ, puis le service `mirador-blocage` se
met en échec. L'ancienne liste reste en place. C'est pareil si un proxy répond à la place de Mirador : page de
connexion, redirection ou réponse vide. Un script venu de Mirador 0.64.0 ou plus ancien prend encore une réponse
vide pour une liste vide : réinstallez-le si un proxy peut répondre ainsi.

**Mise à jour du script.** À partir de la version 6, il se met à jour seul sur les VPS où l'agent est installé :

- La nouvelle version arrive avec l'agent, dont la signature a été vérifiée. Elle ne vient jamais du serveur.
- Le script l'essaie avant de se remplacer. Si l'essai échoue, il garde sa version et continue à bloquer.
- Comptez une heure au plus après la mise à jour de l'agent.

**Ce que le script coupe.** Une adresse bloquée ne peut plus ouvrir de connexion vers le VPS, ni vers ses conteneurs.
Les connexions qu'elle avait déjà sont coupées. À partir de la version 7, les réponses à ce que le VPS demande
lui-même passent. Avant, une adresse de Mirador mise dans la liste par erreur empêchait le VPS de lire la liste
corrigée.

Un script plus ancien est à réinstaller une dernière fois : **Comment l'utiliser**, en bas de la page. Sans agent, ou
si les mises à jour automatiques de l'agent ou de l'assistant root sont coupées sur ce VPS, il reste à réinstaller à la main.

« Qui lit la liste » donne la dernière lecture et le nombre de paquets bloqués par chaque VPS. Le
numéro de version du script y est aussi. Une alerte part quand un lecteur habituel ne lit plus. La mention « ancien script » vous dit de le mettre à jour sur ce VPS.

#### Lire les chiffres de la liste

- **Paquets bloqués grâce à la liste** : ceux que vos VPS ont jetés parce que l'adresse est dans la liste. OPNsense
  lit la liste mais ne donne pas ce chiffre.
- **Blocages des pare-feu** : tous les blocages de vos pare-feu, pour les adresses et les plages à confirmer. La
  page Cybersécurité utilise le même nom (tuile, Attaques, Rapport du mois). Les paquets jetés par la liste sur vos
  VPS n'y sont pas comptés.
- **Barre sous chaque nombre** : la part par rapport au plus bloqué de la liste.
- **Carte** : un rond chiffré par pays, pour les plus actifs, avec l'Europe agrandie dans un coin. Un clic sur un
  rond filtre la page.

#### Compléter un journal

Un journal peut ne pas donner la durée des requêtes ou le nom du site. Sur la page **Sources**, chaque source
concernée a sa carte « À corriger », que le lien « Corriger ↓ » du tableau ouvre. Elle dit ce qui manque et donne
les lignes à copier.

Voici les réglages conseillés. Mirador les reconnaît sans rien régler de plus.

- **nginx**, dans `http { }` :

  ```nginx
  log_format mirador '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time $host app="$upstream_response_time" entete="$upstream_header_time"';
  access_log /var/log/nginx/access.log mirador;
  ```

  Les deux derniers champs disent qui a répondu : l'application ou nginx seul. Un journal déjà réglé sans eux reste
  compris, il ne donne simplement pas cette information.

- **Apache** :

  ```apache
  LogFormat "%h %l %u %t \"%r\" %>s %O \"%{Referer}i\" \"%{User-Agent}i\" %D %v" mirador
  CustomLog ${APACHE_LOG_DIR}/access.log mirador
  ```

- **Traefik**, dans la configuration statique :

  ```yaml
  accessLog:
    format: json
    fields:
      headers:
        names:
          User-Agent: keep
  ```

- **Caddy**, dans le bloc du site : `log { output stdout format json }`.
- **HAProxy**, dans le `frontend` : `option httplog`, et `http-request capture req.hdr(Host) len 64` pour le nom du
  site.

<a id="nginx-de-mailcow"></a>
#### Le nginx de mailcow

mailcow règle son journal dans chaque site. Un fichier `site.*.custom` en plus compterait donc chaque requête deux
fois. Il faut changer ses deux modèles, sur la machine de mailcow :

```bash
cd /opt/mailcow-dockerized/data/conf/nginx/templates
grep -q 'log_format mirador' nginx.conf.j2 || sed -i '/^http {/r /dev/stdin' nginx.conf.j2 <<'FIN'
    log_format mirador '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time $host app="$upstream_response_time" entete="$upstream_header_time"';
FIN
sed -i -E 's#access_log +/var/log/nginx/access.log( +main)?;#access_log /var/log/nginx/access.log mirador;#' nginx.conf.j2 sites-default.conf.j2
cd /opt/mailcow-dockerized && docker compose restart nginx-mailcow
docker compose exec nginx-mailcow nginx -t
```

Videz ensuite le format personnalisé dans Mirador, si vous en aviez saisi un : ce format est reconnu d'office.

Les serveurs internes de mailcow (ports 8081, 9081, 9082) sont compris. S'ils restent sans durée après un réglage
plus ancien, relancez ces commandes.

Réglage fait avant la version 0.61 ? Il continue de marcher. Pour savoir en plus qui a répondu, l'application ou nginx,
ajoutez-lui les deux derniers champs :

```bash
cd /opt/mailcow-dockerized/data/conf/nginx/templates
sed -i "s#request_time \$host';#request_time \$host app=\"\$upstream_response_time\" entete=\"\$upstream_header_time\"';#" nginx.conf.j2
cd /opt/mailcow-dockerized && docker compose restart nginx-mailcow
```

**Garder ce réglage après une mise à jour de mailcow.** `update.sh` garde vos changements, sauf si mailcow a modifié
les mêmes lignes. Pour ce cas, mailcow lance `post_update_hook.sh` à la fin de chaque mise à jour, si ce fichier
existe.

Regardez d'abord s'il existe déjà :

```bash
ls -l /opt/mailcow-dockerized/post_update_hook.sh
```

S'il n'existe pas, lancez la commande ci-dessous. S'il existe, elle le remplacerait : ajoutez-y plutôt les mêmes lignes
à la main.

```bash
cat > /opt/mailcow-dockerized/post_update_hook.sh <<'HOOK'
#!/bin/bash
# Remet la durée des requêtes dans le journal de nginx (pour mirador).
cd "$(dirname "$0")/data/conf/nginx/templates" || exit 0
avant=$(cat nginx.conf.j2 sites-default.conf.j2 | sha256sum)
grep -q 'log_format mirador' nginx.conf.j2 || sed -i '/^http {/r /dev/stdin' nginx.conf.j2 <<'FIN'
    log_format mirador '$remote_addr - $remote_user [$time_local] "$request" $status $body_bytes_sent "$http_referer" "$http_user_agent" $request_time $host app="$upstream_response_time" entete="$upstream_header_time"';
FIN
# Format absent : ne rien changer, sinon nginx ne démarrerait plus.
grep -q 'log_format mirador' nginx.conf.j2 || exit 0
sed -i -E 's#access_log +/var/log/nginx/access.log( +main)?;#access_log /var/log/nginx/access.log mirador;#' nginx.conf.j2 sites-default.conf.j2
apres=$(cat nginx.conf.j2 sites-default.conf.j2 | sha256sum)
[ "$avant" = "$apres" ] || { cd ../../../.. && docker compose restart nginx-mailcow; }
HOOK
```

Essayez-le avec `bash /opt/mailcow-dockerized/post_update_hook.sh`. Rien ne s'affiche si le réglage est déjà en
place. Le script ne redémarre nginx que s'il a changé quelque chose, et ne touche à rien si mailcow a trop changé
ses modèles.

**Revenir en arrière.** Dans le dossier de mailcow, lancez `git checkout data/conf/nginx/templates`, puis redémarrez
`nginx-mailcow`. Attention, cela supprime aussi vos autres changements dans ce dossier. Si mailcow a été mis à jour
entre-temps, il a enregistré vos changements : utilisez alors
`git checkout origin/master -- data/conf/nginx/templates`. Supprimez aussi `post_update_hook.sh`, s'il ne sert qu'à
cela.

#### Format personnalisé

Si votre journal nginx ou Apache a un format à vous, dites à Mirador comment le lire. Cela ne change pas la
configuration du serveur web.

1. Sur la page **Sources**, ouvrez la carte « À corriger » de la source (administrateurs seulement).
2. Dans « Ou saisir son format », collez votre ligne `log_format` ou `LogFormat`, entière ou réduite à la partie
   entre guillemets.
3. Enregistrez. Le format est vérifié tout de suite, puis envoyé à l'agent, qui l'essaie avant ceux qu'il reconnaît
   d'office.

Seul le code de réponse est obligatoire (`$status`, `%>s`). Mirador prend aussi, s'ils y sont, l'adresse, le nom du
site (`$host`, `%v`), la requête, la durée (`$request_time`, `%D`, `%T`), les volumes et le logiciel.

Un format est refusé si deux champs sont collés sans séparateur, s'il a plus de 40 champs ou plus de 1 000
caractères. Il ne sert qu'à découper la ligne : il ne peut contenir ni expression régulière ni commande.

#### Pages de métriques (repli)

Quand aucun journal d'un serveur n'est lisible, l'agent peut lire sa page de métriques. Vous perdez les classements
horaires et les requêtes une à une, car ces pages ne donnent ni chemins ni adresses.

Déclarez-la dans la carte **Pages de métriques** de la page Sources : choisissez la machine, le serveur et
l'adresse.

| Serveur | À activer | Adresse type | Ce qui est compté |
|---|---|---|---|
| Traefik | `--metrics.prometheus=true`, `--metrics.prometheus.addRoutersLabels=true` | `http://127.0.0.1:8080/metrics` | Codes, durées et volumes, par routeur |
| Caddy | Page d'administration (port 2019), `metrics { per_host }` | `http://127.0.0.1:2019/metrics` | Codes, durées et volumes, par hôte (ou par serveur) |
| nginx | `stub_status` dans un `location` | `http://127.0.0.1/nginx_status` | Le total des requêtes seulement |

L'adresse doit être une adresse IP, celle de la machine (`127.0.0.1`) ou une du LAN, en `http`, sans nom ni
redirection. Tout le reste est refusé.

La page est lue toutes les 30 s, et seulement si aucun journal du même serveur n'est lu. L'état est montré à côté :
lue, pas lue parce que le journal l'est, injoignable… Les séries qui en viennent portent l'étiquette
`origine="metriques"`.

Pour vérifier depuis la machine que la page répond :

```sh
curl -s http://127.0.0.1:8080/metrics | grep -c '^traefik_router_requests_total'
curl -s http://127.0.0.1:2019/metrics | grep -c '^caddy_http_request_duration_seconds_count'
curl -s http://127.0.0.1/nginx_status
```
