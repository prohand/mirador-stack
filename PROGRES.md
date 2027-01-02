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

## « Mirador » avec sa majuscule, deux textes corrigés (SPEC § 551) **[Validé le 31/12]**

- Le nom du produit prend sa majuscule partout à l'écran, dans les notifications et les mails. Les noms techniques ne changent pas.
- Règles d'alerte déjà en base : textes mis à niveau une fois au démarrage, sans toucher aux textes ni aux réglages de l'utilisateur.
- Aide des machines en attente et nom anglais du réglage GéoIP corrigés.
- **Mesures** : rien ne change (ni relevé ni calcul nouveau). **À mettre à jour** : le serveur ; les agents quand vous voulez.

## Stabilité, domotique, accessibilité (SPEC § 552 à 556) **[Validé le 31/12]**

- Une erreur dans une tâche ne coupe plus tout Mirador : cette tâche repart seule, un message le dit.
- Arrêt imprévu : heure, durée et cause au redémarrage, historique dans Santé de Mirador.
- Réponses d'Internet essayées avec des données abîmées : un défaut trouvé et corrigé (ligne trop longue dans une liste d'adresses) ; un lot de plus dans la CI.
- Réglages › Domotique : l'état de Mirador en JSON pour Home Assistant, Gladys ou un script, lecture seule, coupé par défaut.
- Clavier et lecteurs d'écran : 14 sortes de défauts relevées, 11 corrigées, 3 laissées volontairement.
- **Mesures** (démonstration, 18 machines) : domotique, 5 ms par calcul, une fois toutes les 10 s au plus, 2 ms sinon (réponse de 273 octets) ; soit moins de 0,01 % d'un cœur à une lecture par minute. Suivi des arrêts : une date de fichier changée par minute. Gardien : rien tant qu'aucune tâche ne tombe. Mémoire : quelques Kio.
- **À mettre à jour** : le serveur seulement.

## Agent et collecteur plus solides, liens contrôlés (SPEC § 557 à 561) **[Validé le 31/12]**

- Une erreur dans un relevé (UniFi, SNMP, NetFlow, un disque…) n'arrête plus que lui, sur l'agent comme sur le collecteur.
- Trois plantages en 5 minutes : pause de 5 minutes puis reprise, au lieu de rester arrêté. Pas besoin de relancer le script d'installation.
- Fiche d'une machine : bloc « Erreurs de l'agent » avec la cause ; alerte à trois arrêts imprévus en une heure.
- Conteneur supprimé : la page dit quand il a été vu, au lieu de « Page introuvable ».
- GitHub suit les liens et contrôle l'accessibilité à chaque changement d'interface : cinq sortes de liens mal placés trouvées et corrigées.
- **Mesures** (agent, 70 s côte à côte avec la version d'avant) : 22,4 Mio contre 21,8 (objectif : moins de 30 Mio), même calcul (moins de 0,05 % d'un cœur), aucune écriture sur le disque entre deux démarrages. Binaire : +87 Ko. Serveur : une petite lecture de plus par passage des mesures internes.
- **À mettre à jour** : le serveur, puis les agents et le collecteur.

## Toute adresse IP publique mène à sa fiche (SPEC § 562) **[Validé le 30/12]**

- Une adresse d'Internet écrite dans une page s'ouvre d'un clic ; une icône « Fiche » là où le clic sert déjà à autre chose.
- Comptes en lecture : rien ne change, la fiche reste réservée aux administrateurs.
- GitHub signale toute nouvelle adresse écrite sans lien.
- **Mesures** : 1,5 µs par ligne de log avec une adresse, 0,5 µs sans, à l'ouverture d'une page seulement. Mémoire et disque : rien. Feuille de style : +0,3 Ko une fois compressée.
- **À mettre à jour** : le serveur seulement.

## Noms de machines et de domaines cliquables (SPEC § 563) **[Validé le 30/12]**

- Le nom d'une machine ou d'un domaine s'ouvre d'un clic partout où il était écrit sans lien ; une icône là où le clic sert déjà.
- Compte limité : seules ses machines ont un lien.
- GitHub signale tout nom connu écrit sans lien.
- **Mesures** : 0,2 µs par nom, à l'ouverture d'une page seulement (0,1 ms pour 500 noms). Mémoire gardée et disque : rien.
- **À mettre à jour** : le serveur seulement.

## Page Règles plus claire (SPEC § 564) **[Validé le 31/12]**

- Quatre parties selon l'origine des règles ; en bas, repliés, les groupes qui n'ont rien à surveiller ici.
- Chaque groupe fermé montre ses premières règles et ses alertes de la semaine ; colonne « 7 jours » avec un lien vers ces alertes.
- Page d'une règle : état, origine, dernières alertes et bouton Désactiver au-dessus du formulaire.
- Une soixantaine de noms de règles corrigés, en français et en anglais.
- **Mesures** : 1 ms de lecture à l'ouverture de la page (20 000 alertes en base). Mémoire et disque : rien. Feuille de style : +0,4 Ko une fois compressée.
- **À mettre à jour** : le serveur seulement.

## Nouvelle règle, journal d'audit, noms en double, modèles (SPEC § 565) **[Validé le 31/12]**

- Nouvelle règle : on choisit le type, puis un seul formulaire s'ouvre.
- Journal d'audit en clair : noms affichés, champs et valeurs en français, plus de `\u003c`.
- Trois noms de règles précisés ; une règle remplacée par un modèle le dit, avec le nombre de machines.
- Modèles de surveillance : ceux qui servent d'abord, détail sur deux colonnes.
- **Mesures** : page Règles, 4 à 5 ms de lecture en plus avec 500 machines. Mémoire et disque : rien. Feuille de style : +0,4 Ko une fois compressée.
- **À mettre à jour** : le serveur seulement.

## Silences, audit, disponibilité, santé et reprise plus clairs (SPEC § 566) **[Validé le 31/12]**

- Silences et règles de silence en phrases ; journal d'audit : une phrase par action, noms et champs en clair.
- Disponibilité et Santé de Mirador : ce qui va bien est replié avec son nombre. Reprise : l'étape se change par « ⋯ ».
- **Mesures** : hauteur des pages, Disponibilité 5 047 → 900 px, Santé 3 939 → 1 611 px (données de démonstration). Journal d'audit : 2 à 4 µs par ligne. Mémoire et disque : rien. Feuille de style : +0,15 Ko une fois compressée.
- **À mettre à jour** : le serveur seulement.

## Alerte, événements, bases, conteneur, domaine et mises à jour des agents plus clairs (SPEC § 567) **[Validé le 31/12]**

- Alerte : « Acquitter » et « Silence » une seule fois, avec commentaire. Événements : les réglages qui se suivent sont réunis.
- Bases et mises à jour des agents : ce qui va bien est replié. Conteneur : changements de sa machine à part. Domaine : nom non répété.
- **Mesures** : hauteur des pages au téléphone, Événements 5 480 → 3 960 px, Bases 6 657 → 4 950 px, Mises à jour des agents 4 738 → 3 235 px, alerte 2 634 → 1 724 px (données de démonstration). Mémoire et disque : rien. Feuille de style : +0,75 Ko une fois compressée.
- **À mettre à jour** : le serveur seulement.

## IPAM, configuration des agents, incident, conteneurs, cybersécurité, échéances et consommation plus clairs (SPEC § 568) **[Validé le 31/12]**

- IPAM : plus de textes superposés. Configuration des agents : rangée par sujet, avec la valeur utilisée dans chaque champ vide ; tampons en Mio enfin acceptés.
- Incident de plus d'un jour : liste au lieu de la frise. Conteneurs : un projet qui va bien sur une ligne. Cybersécurité : explications sous « Que faire ».
- Échéances : un seul bouton par ligne. Consommation : réglages repliés quand il ne manque rien.
- **Mesures** : hauteur des pages à 1400 px, avant puis après : configuration des agents 3046 → 1619 px, conteneurs 2000 → 1292, incident 2356 → 1780, cybersécurité 3617 → 3297, échéances 1998 → 1810 ; au téléphone, configuration des agents 3717 → 2338, conteneurs 3179 → 2157 (données de démonstration). Mémoire : moins de 10 Ko ; disque : rien. Feuille de style : +0,8 Ko une fois compressée.
- **À mettre à jour** : le serveur seulement.

## Sauvegardes, rapports, règles « machine en panne », formulaires refusés, applications, cartes (SPEC § 569) **[Validé le 31/12]**

- Défauts corrigés : « Modifier » depuis la page Sauvegardes ; sauvegardes en échec oubliées par le rapport du mois et le résumé de la semaine.
- Un nom de règle inconnu est refusé, avec une proposition. Une valeur refusée ne fait plus retaper le formulaire. Les messages nomment le champ comme à l'écran.
- Application dont la sonde n'a pas encore d'essai : « État inconnu ». Carte CrowdSec et corrections du trafic web lisibles.
- **Mesures** : processeur, mémoire et disque du serveur : rien de plus. Script : +1,8 Ko, feuille de style : +0,3 Ko une fois compressés.
- **À mettre à jour** : le serveur seulement.

## Auteurs, dates, connexion Internet, schéma au téléphone, sites en double (SPEC § 570) **[Validé le 31/12]**

- « admin » au lieu de « web:admin », dates de fin de bannissement, « pas mesuré » au lieu de « aucune réponse » à tort, noms de machine gardés tels quels dans les messages.
- Schéma réseau entier au téléphone, plus de site en double à une majuscule près, messages précis au lieu de « Fait », page « Si une machine s'arrête » en listes avec liens.
- **Mesures** : la liste des machines lue une fois de plus par action, rien de gardé en mémoire ni sur le disque ; style et script + moins de 0,5 Ko compressés. **À mettre à jour** : le serveur seulement.

## Session expirée, comptes « Lecture seule », notes du journal d'audit (SPEC § 571) **[Validé le 31/12]**

- Session finie pendant une saisie : connexion, puis même page avec la saisie remise. Page refusée : une vraie page, avec le menu.
- Compte « Lecture seule » : plus de lien vers un refus, plus de « Mode administration », champs bloqués avec la mention « Lecture seule ». Journal d'audit sans renvoi interne.
- **Mesures** : administrateur, rien de plus ; autre compte, environ 0,2 ms par page. Rien de gardé en mémoire ni sur le disque ; style et script +0,3 Ko compressés. **À mettre à jour** : le serveur seulement.

## Fiche modifiée à deux, tableaux sans données, compte limité (SPEC § 572) **[Validé le 31/12]**

- Même fiche ouverte deux fois : le second enregistrement est arrêté, la saisie reste, les valeurs actuelles sont montrées et on choisit. Vaut pour 85 formulaires.
- Tableaux : « données reçues » seulement si c'est vrai ; « — » au lieu d'une case blanche. Compte limité : menu, vue d'ensemble et recherches enregistrables. Serveur sans machine : plus de phrase rassurante à tort.
- **Mesures** : une page relue à chaque enregistrement (4 à 15 ms, 8 à 26 Ko). Rien de gardé en mémoire ni sur le disque ; style et script +3,1 Ko compressés. **À mettre à jour** : le serveur seulement.

## Machine supprimée dans une application, exports, pages introuvables, serveur coupé (SPEC § 573) **[Validé le 31/12]**

- Application « Dégradée » avec « Machine supprimée » au lieu de « OK » à tort. Quatre exports CSV lisibles dans un tableur en français. Vraie page « introuvable ».
- Mirador coupé à l'enregistrement : la page et la saisie restent, avec « Réessayer ». Confirmation avant les valeurs par défaut de l'IPAM.
- **Mesures** : une demande de moins de 1 ms par envoi ; rien de gardé en mémoire ni sur le disque ; script +0,8 Ko compressé. **À mettre à jour** : le serveur seulement.

## Fluidité : même endroit après une action, barre d'attente, recherche sans recharger (SPEC § 574) **[Validé le 31/12]**

- Après une action ou un filtre, la page reste où elle était, volets ouverts compris ; le résultat s'affiche en bas de l'écran. Avant : retour en haut pour 40 actions sur 53.
- Fine barre en haut si la page suivante met plus de 0,2 s. Recherche de six pages sans recharger : aucune lettre perdue.
- **Mesures** : aucune demande de plus au serveur ; rien de gardé en mémoire ni sur le disque ; scripts +1,7 Ko compressés. **À mettre à jour** : le serveur seulement.

## Chiffrement post-quantique : état visible et test (SPEC § 575) **[Validé le 31/12]**

- « Post-quantique : oui » ou « non » pour chaque site suivi en HTTPS, et pour la liaison de chaque agent (fiche de la machine, Santé de Mirador).
- Un test échoue si un changement retire cette protection, entre l'agent et le serveur ou vers une sauvegarde SSH.
- **Mesures** : aucune connexion de plus pour les sondes ; un en-tête d'environ 35 octets par minute et par agent ; une série par sonde HTTPS ; une quinzaine d'octets par machine en base. **À mettre à jour** : le serveur, puis les agents et les collecteurs.

## Clés de 384 bits (SPEC § 576) et plan de la double signature (§ 577) **[Validé le 31/12]**

- Clé du certificat syslog et clé du compte ACME en P-384 ; les installations existantes y passent seules, sans coupure.
- Cybersécurité : « Clés SSH à remplacer avant fin 2027 », une ligne par clé. Conseils SSH en ECDSA P-384.
- Double signature des mises à jour : plan écrit, rien n'est codé.
- **Mesures** : un certificat de plus par collecteur, une seule fois ; aucune mémoire de plus. **À mettre à jour** : le serveur et les collecteurs.

## Double signature des mises à jour, étape 1 (SPEC § 578) **[Validé le 31/12]**

- `mirador-release` sait créer la nouvelle clé (P-384 et ML-DSA) et signer avec. Serveur, agents, collecteurs et `mirador-maj-serveur` savent lire ces signatures.
- Rien ne change en service : versions toujours signées avec la clé actuelle, aucune machine n'a encore la nouvelle clé.
- **Mesures** : vérification 0,64 ms et 10 Ko, une fois par mise à jour ; agent +20 Ko sur le disque ; aucune mémoire en marche normale. **À mettre à jour** : le serveur, puis les agents et les collecteurs, avec `mirador-maj-serveur`.

## Double signature des mises à jour, étape 2 (SPEC § 579) **[Validé le 31/12]**

- La clé actuelle signe un document qui annonce la nouvelle ; on le colle dans Mises à jour des agents. Chaque machine le vérifie et prend la clé avec la première version signée des deux façons.
- Aucune commande à lancer sur les agents ni sur les collecteurs. Rien ne change tant que les versions ne sont pas signées des deux façons (étape 3).
- **Mesures** : 2,9 Ko en base et par mise à jour, moins de 1 ms de vérification, rien en marche normale. **À mettre à jour** : le serveur, puis les agents et les collecteurs.

## Double signature des mises à jour, étape 3 (SPEC § 580) **[Validé le 31/12]**

- GitHub signe chaque version des deux façons dès que les deux nouveaux secrets sont là. Les scripts d'installation et `installer-maj-serveur.sh` vérifient la nouvelle signature et posent la nouvelle clé.
- « Publier une version à la main » accepte aussi le fichier `.signatures.json`.
- **Mesures** : une requête et 7,5 Ko par lancement du script, 4,7 Ko par fichier signé dans la Release, rien en marche normale. **À mettre à jour** : le serveur, puis les agents et les collecteurs.
- **À faire par l'utilisateur** : créer la clé sur son poste, déposer les deux secrets, coller `mirador-nouvelle-cle.json`, relancer `installer-maj-serveur.sh` une fois.

## Double signature des mises à jour, étape 4 (SPEC § 581) **[Validé le 31/12]**

- Mises à jour des agents › Clé publique de signature : combien de machines ont la nouvelle clé, et les autres rangées par raison, avec ce qu'il faut faire. Le service de mise à jour du serveur est compris.
- Chaque agent et collecteur annonce avec son battement la nouvelle clé qu'il a.
- **Mesures** : 40 octets par minute et par agent, 16 octets par machine en base, rien d'autre en marche normale. **À mettre à jour** : le serveur, puis les agents et les collecteurs.
- **Suite, à demander** : étape 5 (arrêt d'Ed25519, automne 2027, une fois toutes les machines passées).

## Verrou de connexion et raison en anglais (SPEC § 582) **[Validé le 02/01]**

- Des requêtes de connexion envoyées en même temps ne passent plus juste au moment où le blocage se pose (mot de passe, code 2FA, passkey).
- Mises à jour des agents et mises à jour système, en anglais : la raison d'un échec est traduite.
- **Mesures** : deux lectures en mémoire par essai de connexion ; RAM, CPU et disque inchangés. **À mettre à jour** : le serveur seulement.

## Test qui échouait au hasard et erreurs traduites (SPEC § 583) **[Validé le 02/01]**

- `TestNouvellesSignatures` ne dépend plus de l'ordre d'une table Go : il échouait 15 fois sur 100, sans défaut dans Mirador.
- Interface en anglais : les messages d'erreur qui restaient en français sont traduits, et un test empêche l'oubli.
- **Mesures** : RAM, CPU et disque inchangés. **À mettre à jour** : le serveur seulement.

## Menu, Réglages et Intégrations plus simples (SPEC § 584) **[Validé le 02/01]**

- Menu : 24 entrées au lieu de 28. Cybersécurité réunit Flux bloqués et CrowdSec ; Logs réunit Explorer ; l'écran mural est un bouton de Tableaux.
- Réglages : 6 cartes au lieu de 17, tout reste à un clic. Messagerie, Tunnels et CrowdSec se règlent dans Intégrations seulement.
- Une courbe d'un tableau s'ouvre dans Explorer avec sa requête.
- **Mesures** : RAM, CPU et disque inchangés. Vérifié sur 8 pages, dans les huit apparences de jour et de nuit, à 390, 768, 1024 et 1400 px : aucun débordement, contrastes bons. **À mettre à jour** : le serveur seulement.

## Régler le seuil depuis l'alerte (SPEC § 585) **[Validé le 02/01]**

- Bouton « Régler » sur la page d'une alerte : le seuil, pour la machine, son groupe ou tout le parc.
- Seuils de tout le parc : nouveaux, visibles et modifiables aussi dans la page Modèles.
- **Mesures** : une lecture de la base au lieu de deux par machine et par minute ; RAM et disque inchangés. Vérifié dans les huit apparences de jour et de nuit, à 390, 768, 1024 et 1400 px. **À mettre à jour** : le serveur seulement.

## Traductions par sujet et documents rangés (SPEC § 586) **[Validé le 02/01]**

- Traductions anglaises : 125 → 20 fichiers, mêmes textes. SPEC § 491 à 581 validés, § 451 à 550 aux archives.
- **Mesures** : RAM, CPU et disque inchangés. **À mettre à jour** : rien d'urgent, aucun changement visible.

## Seuils réglables pour OPNsense, le NAS et UniFi (SPEC § 587) **[Validé le 02/01]**

- 16 règles de plus se règlent depuis l'alerte ou la page Modèles, pour une machine, un groupe ou tout le parc. Valeurs d'origine inchangées.
- La taille de la table d'états d'OPNsense se règle aussi (605 600 au départ).
- Une alerte en cours ne se ferme plus pour se rouvrir après un arrêt du serveur de plus de 5 minutes.
- **Mesures** : 10 séries de plus par OPNsense, 4 par NAS, 3 par équipement UniFi suivi, un point par minute. Rien de mesurable sur la mémoire ni le processeur.
- **À mettre à jour** : le serveur seulement.

## Documentation et export des modèles (SPEC § 588 et 589) **[Validé le 02/01]**

- « Interface web » et l'aide en anglais décrivent le nouveau menu et Intégrations.
- L'export de la configuration contient les modèles appliqués, leurs seuils, les services attendus et les modèles personnels ; l'import les remet, sans rien doubler.
- La page dit ce qui n'est pas dans le fichier et renvoie vers la sauvegarde.
- **Mesures** : rien en dehors du moment de l'export. **À mettre à jour** : le serveur seulement.

## Jeton dans l'export, et « Régler » partout (SPEC § 590 et 591) **[Validé le 02/01]**

- **Défaut corrigé** : le jeton d'une adresse testée par un agent sortait dans l'export, même « sans les secrets ».
- 36 alertes fournies par Mirador ont la case « seuil » sur leur page, pour tout le parc. Leurs textes ne citent plus un seuil qui peut changer.
- **Mesures** : aucune série ni requête de plus. **À mettre à jour** : le serveur seulement.

## Jeton d'une adresse testée, cinq endroits de plus (SPEC § 592) **[Validé le 02/01]**

- **Défaut corrigé** : le jeton restait visible dans le fichier d'un modèle personnel, les pages des modèles, les tableaux créés à la main, le journal du collecteur et le journal d'audit.
- Les anciennes lignes du journal d'audit sont nettoyées au premier démarrage.
- Une alerte garde le nom que vous avez donné au test.
- **Mesures** : RAM, CPU et disque inchangés (une recherche de texte par étiquette affichée). **À mettre à jour** : le serveur, puis le collecteur.

## Huit retouches de présentation (SPEC § 593) **[Validé le 02/01]**

- Conteneurs au téléphone alignés ; chiffres de Cybersécurité sur une ligne, « graves » écrit ; sondes qui vont bien sur une ligne ; « Installer » en blanc ; petits sites côte à côte ; deuxième rangée d'onglets soulignée ; même bandeau de chiffres partout ; même chevron partout.
- Vérifié sur 11 pages, dans les huit apparences de jour et de nuit, à 390, 768, 1024 et 1400 px : aucun débordement, aucun défaut de contraste. Impression et contraste élevé regardés.
- **Mesures** : RAM, CPU et disque inchangés ; feuille de style : +1,4 Ko une fois compressée, deux images de 200 octets. **À mettre à jour** : le serveur seulement.

## Six retouches de présentation, suite (SPEC § 594) **[Validé le 02/01]**

- Bases de données et Bande passante ont les mêmes chiffres que les autres pages ; « Relire maintenant » identique partout ; recherche pendant la saisie sur Inventaire et Mises à jour système ; filtre choisi entouré ; « + Ajouter un serveur » en haut de Tunnels ; textes d'aide raccourcis.
- Vérifié sur 8 pages, dans les huit apparences de jour et de nuit, à 390, 768, 1024 et 1400 px : aucun débordement, aucun défaut de contraste.
- **Mesures** : RAM, CPU et disque inchangés ; feuille de style : même taille. **À mettre à jour** : le serveur seulement.

## Sept points : unités, chiffres et filtres (SPEC § 595) **[Validé le 02/01]**

- Ko, Mo, Go partout (1024) et axes ronds ; place prévue plus juste ; « alertes en cours » dans les Règles ; frise d'incident entière ; bandeau commun sur Disques, Taille des VM et Place à récupérer ; filtres qui agissent au choix ; chemin sur la fiche d'un domaine.
- **À savoir** : la page Bande passante comptait en 1000, ses volumes s'affichent 2 à 9 % plus petits. La mesure est la même.
- Vérifié sur 9 pages, dans les huit apparences de jour et de nuit, à 390, 768, 1024 et 1400 px, à l'impression et en contraste élevé : aucun défaut.
- **Mesures** : RAM, CPU et disque inchangés ; `graphes.js` : + 0,4 Ko compressé. **À mettre à jour** : le serveur seulement.

## Problèmes cachés et retouches (SPEC § 596) **[Validé le 02/01]**

- Conflits IPv6 comptés dans le Schéma réseau ; pastille de l'onglet État de Messagerie ; « en échec » sur le bloc Sondes ; quarantaine qui suit le choix ; onglet Système sur une rangée au téléphone ; petits textes.
- Trouvé en plus : débordement du Schéma réseau au téléphone dans l'apparence Sobre, corrigé.
- Vérifié sur 6 pages, dans les huit apparences de jour et de nuit, à 390, 768, 1024 et 1400 px, puis 23 pages au téléphone dans les huit apparences ; impression et contraste élevé.
- **Mesures** : Messagerie s'ouvre en 2,5 ms ; RAM et disque inchangés. **À mettre à jour** : le serveur seulement.

## Six points, et bibliothèques à jour (SPEC § 597) **[Validé le 02/01]**

- Seul administrateur sans code de secours : signalé en orange ; même chemin en haut pour les webhooks, et pour une machine ou une personne de Cybersécurité ; « Un carré par jour » ; rapports et Échéances plus courts au téléphone ; colonnes vides des Coupures cachées.
- Bibliothèques Go et outils de contrôle de la CI à leur dernière version ; aucune faille connue ; licences inchangées.
- Vérifié sur 7 pages, dans les huit apparences de jour et de nuit, à 390, 768, 1024 et 1400 px.
- **Mesures** (serveur vide, 50 s, avant et après) : calcul 0,4 s et écritures 3,1 Mo dans les deux cas, mémoire 90 puis 86 Mo ; programme du serveur 0,2 Mo plus petit. **À mettre à jour** : le serveur seulement.

## Bouton « Régler » en anglais et chiffres des Sondes (SPEC § 598) **[Validé le 02/01]**

- En anglais, le bouton « Régler » d'une alerte s'appelle « Set up », comme dans l'aide ; les six chiffres de la page Sondes tiennent sur une ligne.
- Vérifié sur la page Sondes, en français et en anglais, dans les huit apparences de jour et de nuit, à 390, 768, 1024, 1200, 1240 et 1400 px.
- Site mis à jour pour la 0.60.0 (nouveautés, documentation, captures).
- **Mesures** : un mot et deux règles de style changés, RAM, calcul et disque inchangés. **À mettre à jour** : le serveur seulement.

## Trafic web : application ou proxy, filtres et 30 jours (SPEC § 599 à 605) **[Validé le 01/01]**

- Mirador dit si une lenteur ou une panne vient de l'application ou du proxy (Traefik, nginx, HAProxy ; Nginx Proxy Manager sans le temps).
- Les chiffres du haut ouvrent leurs requêtes.
- Requêtes HTTP : résumé, nuage de points, « tout sauf », recherches enregistrées.
- Trafic web sur 30 jours.
- Requêtes HTTP se figeait dans le moteur de Safari : la règle de préchargement des liens y coûtait 1,3 ms par lien. Réécrite, mêmes exclusions (SPEC § 604).
- Relecture avant la fusion : quatre défauts corrigés (part de l'application inconnue, longue liste « tout sauf », résumé en retard, nginx avec deux serveurs essayés) (SPEC § 605).
- **Mesures, serveur** (10 machines, 50 sites, 7 jours de points, avant puis après) : première ouverture 240 puis 304 ms sur 24 h, 1 067 puis 1 483 ms sur 7 j, et 118 puis 146 Mo alloués, pour 27 % de séries en plus. 2e ouverture : 5 ms. 30 jours : 2,2 s, puis 5 ms.
- **Mesures, agent** : 0,1 à 0,3 µs de plus par ligne de journal (1,2 à 1,3 µs pour nginx, 4,3 à 4,6 µs pour Traefik en JSON) ; 5 compteurs de plus par site ; rien de plus sur le disque.
- **À mettre à jour** : le serveur, puis les agents des serveurs web. Pour nginx, ajouter les deux champs à son journal (aide, « Trafic web »).

## Alertes d'un événement passé (SPEC § 606) **[Validé le 01/01]**

- « C'est moi » ferme d'un clic l'alerte d'un compte, de droits, d'un fichier sensible ou d'une tâche, et garde le nom.
- « Clore » un incident ferme aussi ces alertes ; une vraie panne reste affichée.
- Ces alertes disent quand elles se fermeront seules. Si cela se reproduit, une nouvelle alerte part.
- **Mesures** : 2,3 ms de lecture à l'affichage d'une telle alerte (base de 450 000 changements), 10 à 20 ms par clic. Mémoire : rien de gardé au-delà de 6 min. Disque : une colonne presque toujours vide.
- **À mettre à jour** : le serveur seulement.

## Autorités P-256, publication, nouvelle clé et menu « ⋯ » (SPEC § 607 et 608) **[Validé le 01/01]**

- Les sondes HTTPS signalent les sites que Chrome refusera le 15 mars 2027, à cause de leur autorité de certification.
- Publication : message clair si le mauvais fichier est dans le secret de la nouvelle clé.
- Aide et page : coller la nouvelle clé avant de mettre les agents à jour.
- Liste des alertes : « Acquitter » dans le menu « ⋯ », un seul bouton par ligne.
- **Mesures** : 25 ns par essai d'une sonde HTTPS, aucune mémoire allouée ; une série de plus par site concerné, aucune pour les autres. Disque : rien pour un parc sans site concerné.
- **À mettre à jour** : le serveur, puis les collecteurs (pour les sondes faites depuis eux).

## Alerte d'une adresse bloquée, titres de la page Règles (SPEC § 609) **[Validé le 01/01]**

- Bloquer une adresse ferme ses alertes « Attaques web » et « Connexions Windows ratées ».
- Si elle arrive encore 20 min après, une alerte à part le dit : « Adresse bloquée qui passe encore ».
- Page Règles : « Générales » et « Par type de machine » remplacent les deux anciens titres.
- **Mesures** : 1,5 ms par minute avec 500 adresses bloquées et 100 attaquants, rien sans attaque ; 0,2 ms par attaquant avec 20 000 bannissements CrowdSec. Mémoire : une date par adresse publiée (2 000 au plus). Disque : quelques octets par blocage.
- **À mettre à jour** : le serveur seulement.

## Erreur 503 derrière Pangolin, liaison avec Olvid (SPEC § 610) **[Validé le 02/01]**

- Guide Pangolin : contrôle de santé à régler pour qu'une mise à jour ne coupe plus la console, et quoi faire si le 503 reste.
- Olvid : vérifications de connexion espacées, le message « too_many_pings » ne revient plus.
- **Mesures** : deux petits paquets de moins par minute vers Olvid, RAM et disque inchangés. Daemon disparu : repéré en 10,6 s, comme avant.
- **À mettre à jour** : le serveur seulement.

## Thèmes plus faciles à trouver (SPEC § 611) **[Validé le 02/01]**

- Menu sous votre nom : lien « Apparence », qui mène aux huit thèmes.
- « Aller à… » trouve « Apparence (thème) », avec ou sans accent ; Réglages › Interface y renvoie.
- **Mesures** : rien de plus au serveur (un lien et une ligne de texte) ; RAM, CPU et disque inchangés.
- **À mettre à jour** : le serveur seulement.

## Revue de bugs du 02/01 : les 3 graves (SPEC § 612) **[Validé le 02/01]**

- Un redémarrage n'efface plus les mesures gardées plus de 7 et 30 jours, ni les logs quand le réglage ne peut pas être lu.
- `--desinstaller` (agent Linux) va au bout.
- **Mesures** : une lecture en base au démarrage ; RAM, CPU et disque inchangés.
- **À mettre à jour** : le serveur. Le script d'installation de l'agent suit la version publiée.

## Thème « Leazone » (SPEC § 613) **[Validé le 02/01]**

- Neuvième thème : menu bleu nuit, fond gris-bleu pâle, police Atkinson. Dans Mon compte › Apparence.
- Graphiques aux couleurs de Leazone, avec son dégradé sous une courbe seule.
- **Mesures** : 33 Ko de police, seulement avec ce thème ; RAM du serveur : deux fois cette taille au plus. CPU et disque inchangés.
- **À mettre à jour** : le serveur seulement.

## Revue de bugs du 02/01 : les 72 autres (SPEC § 614) **[Validé le 02/01]**

- Agent, scripts, alertes, réglages, sauvegardes, logs et pages corrigés ; chaque correction a son essai.
- **Mesures** : versions d'avant et d'après côte à côte. Agent, 200 s : 18,6 Mo contre 19,1 Mo, CPU 0,03 %, écritures égales. Serveur vide, 50 s : 18 Mo de mémoire utile dans les deux cas (88 à 93 Mo au total, 1 à 5 Mo d'écart selon le ramasse-miettes), CPU et écritures égaux. Binaires : agent + 16 Ko, serveur + 0,2 Mo. Objectifs tenus.
- **À mettre à jour** : le serveur, puis les agents et les collecteurs. `mirador-blocage` : réinstaller son script pour garder la liste quand un proxy répond vide.

## Seconde relecture (SPEC § 615) **[Validé le 02/01]**

- 36 défauts de plus dans les pages, CrowdSec, le schéma réseau, le journal, la CI et le diagnostic, puis 8 trouvés en relisant les corrections : tous corrigés.
- **Mesures** : rien de plus pour l'agent ni pour le serveur (mesurés avec le § 614).
- **À mettre à jour** : le serveur ; les agents pour le diagnostic.

## Le script `mirador-blocage` se met à jour seul (SPEC § 616) **[Validé le 02/01]**

- À partir de la version 6, le script arrive avec l'agent signé ; l'assistant root le pose, le script l'essaie puis se remplace. S'il échoue, l'ancien reste.
- La version du script est écrite dans « Qui lit la liste ». Aide en anglais complétée (thèmes, « État inconnu », sonde renommée).
- **Mesures** : agent, 10 Ko de plus sur 16 Mo ; assistant root, 10 Ko lus toutes les 15 min, 10 Ko écrits par nouvelle version ; script, 50 ms par lecture au lieu de 40 (hors réseau). Serveur : rien de plus.
- **À mettre à jour** : le serveur, les agents, puis le script une dernière fois à la main sur chaque VPS (« Comment l'utiliser »).

## Supprimer un groupe avec ce qui ne sert qu'à lui (SPEC § 617) **[Validé le 02/01]**

- Maintenances, dépendances, réglages d'agent et modèles du groupe partent avec lui ; la confirmation en donne la liste, le journal garde leur contenu.
- Comptes limités, règles, tableaux et destinataires : gardés et signalés. Refusé si une machine est, ou va entrer, dans le groupe.
- **Mesures** : rien de plus en continu (quelques lectures à la suppression). **À mettre à jour** : le serveur.

## Pages rapides sur un gros parc (SPEC § 618) **[Validé le 02/01]**

- Les fichiers de mesures sont regroupés (ils restaient par morceaux de 2 h), et les pages lourdes lisent moins.
- **Mesures** (300 machines, 400 VM, 30 jours) : Taille des VM 25 s → 1,7 s ; Disques 2,6 s → 0,13 s ; Rapport du mois 3,2 s → 0,1 s ; Vue d'ensemble inchangée (0,8 s). Mémoire prise pour ouvrir toutes les pages : 20 Go → 2,1 Go. Disque : 1,3 Go → 0,8 Go. Une fois, au premier démarrage : 40 s de travail en fond, 171 Mo de mémoire au plus fort.
- **À mettre à jour** : le serveur seulement.

## Fiche d'une adresse IP au téléphone (SPEC § 619) **[Validé le 02/01]**

- Boutons rangés, durée lisible, date de fin toujours visible, champs CrowdSec sur toute la largeur.
- **Mesures** : rien de plus. **À mettre à jour** : le serveur seulement.

## Page d'une alerte : boutons rangés (SPEC § 620) **[Validé le 02/01]**

- Deux rangées de boutons au lieu de quatre, chaque lien une seule fois, une phrase juste quand les pages ne sont pas gardées.
- Quatre informations cachées avec les textes d'aide restent visibles (IPAM, CrowdSec, domaines, flux bloqués).
- Serveur seulement, aucun calcul en plus.

## Listes plus hautes au téléphone, légendes (SPEC § 621) **[Validé le 02/01]**

- Requêtes HTTP (filtres repliés), CrowdSec (exports dans « ⋯ »), flux bloqués (une rangée de moins).
- Légendes des tableaux : le nom du conteneur ou de la machine partout.
- Serveur seulement, aucun calcul en plus.

## Thème Leazone au plus près, icônes de titre, onglets fixes (SPEC § 622) **[À valider]**

- Thème « Leazone » : menu, boutons, tableaux, étiquettes et graphiques dessinés comme dans Leazone (bulle au survol, valeurs en tableau).
- Une icône devant le titre de chaque page, dans les neuf thèmes.
- Onglets à la même place d'une vue à l'autre ; bases du système rangées à part.
- **Mesures** : 0,04 ms par page pour l'icône ; +4,4 Ko de script et de style compressés, gardés par le navigateur ; police de 17 Ko avec ce thème seulement. Mémoire gardée et disque : rien.
- **À mettre à jour** : le serveur seulement.

## Thème « Leazone » : titres par-dessus les alertes (SPEC § 623) **[À valider]**

- Alertes : les titres de colonnes ne s'écrivent plus en double derrière le nom de la machine.
- Tableaux de bord : une seule icône devant le titre.
- Affichage seulement, aucune mesure à refaire. **À mettre à jour** : le serveur seulement.

## Cinq petits défauts d'affichage (SPEC § 624) **[À valider]**

- Téléphone : le bouton « ⋯ » d'un graphique a la même hauteur que son voisin. Tableaux de bord : icône au milieu de son titre.
- Thème « Leazone » : la bulle écrit « pas de mesure ». Schéma réseau : onglets juste sous le titre.
- En anglais, « none » est accepté dans les dépendances, « aucune » aussi.
- Affichage seulement, aucune mesure à refaire. **À mettre à jour** : le serveur seulement.

## Revue complète : stabilité, performances, sécurité (SPEC § 625) **[À valider]**

- 40 défauts corrigés (3 graves : disque plein au redémarrage, mail piégé, historique des tâches), plus ceux trouvés en vérifiant le reste (arrêt brutal pendant une migration, rapport de cybersécurité).
- **Mesures, gros parc** (200 machines, 4 000 tâches, 3 000 conteneurs, 1 million de lignes d'audit ; avant → après) :

| Page | Temps | Mémoire demandée | Taille |
|---|---|---|---|
| Fiche d'une machine | 2,2 → 0,5 s | 172 → 36 Mo | 157 Ko |
| Tâches | 1,9 → 0,6 s | 440 → 175 Mo | 13,7 Mo → 708 Ko |
| Reprise | 2,2 → 0,1 s | 128 → 41 Mo | 263 Ko |
| Réglages | 2,0 s → 9 ms | 20 → 2 Mo | 27 Ko |
| Conteneurs | 0,9 → 0,7 s | 63 → 33 Mo | 3,1 Mo → 358 Ko |
| Disponibilité, 90 jours | 0,35 → 0,13 s | 101 → 51 Mo | 6,1 → 2,0 Mo |

- **Mail piégé** : pic de 998 à 71 Mo. **Navigateur** : Alertes, 60 mises à jour, 37 358 → 5 530 éléments ; Requêtes HTTP en direct, 95 → 23 % de processeur.
- **Arrêts brutaux** : 80 pendant une migration (5 refus de démarrer sur 30 avant, aucun après), 27 pendant une sauvegarde, 14 en marche : aucune base ni archive abîmée.
- **Requêtes en rafale** : 2,4 millions de demandes refusées en 5 min en plus des pages ouvertes, mémoire de 195 à 203 Mo, aucune erreur du serveur.
- **Marche continue** : 30 min de pages ouvertes sans arrêt (19 823 réponses, 15 535 demandes en trop refusées). Mémoire de 180 à 202 Mo sans monter, 8 fils, 152 à 170 fichiers ouverts, aucune erreur. Prévue pour 70 min, coupée par un redémarrage de la machine d'essai.
- **20 onglets ouverts sur 200 machines** : avec 300 Mo et un cœur, pages abandonnées au bout de 60 s avant, 23 à 35 s maintenant ; avec 600 Mo, 22 à 43 s avant, 6,6 à 17 s maintenant. Pour 200 machines, compter 768 Mo pour le conteneur et `GOMEMLIMIT=600MiB`.
- **À mettre à jour** : le serveur, les agents et le collecteur. `mirador-blocage` suit l'agent s'il est déjà en version 6, sinon le relancer à la main. Recharger une fois les écrans muraux et les pages de statut déjà ouverts.

## Page Sauvegardes : doublons, VM supprimées, tailles justes, suivi groupé (SPEC § 626) **[À valider]**

- Les sept points demandés, plus les VM supprimées encore proposées et `proxmox-backup-daily-update` prise pour une sauvegarde.
- **Mesures** : tri des doublons, 17 ms et 10 Mo demandés pour 2 000 VM sur 20 nœuds avec 30 nuits d'historique. Agent : deux séries de plus par VM sauvegardée, aucune lecture de plus. Disque : rien.
- **Vérifié** : neuf apparences de jour et de nuit, à 390, 768, 1024 et 1400 px, historique ouvert compris ; impression.
- **À mettre à jour** : le serveur ; les agents des nœuds Proxmox VE pour voir « envoyé / total » (sans cela, la taille reste comme avant).

## Sauvegardes : vérification et élagage des datastores PBS (SPEC § 627) **[Validé le 02/01]**

- Colonne « Élagage (prune) », bloc « Entretien des datastores » avec le résultat de chaque travail, VM dont la copie est abîmée, « Suivre ».
- **Mesures** : 5,6 ms et 0,7 Mo demandés pour 8 000 VM élaguées une par une sur 4 PBS. Aucune lecture de plus sur l'agent, le serveur ou le disque.
- **Vérifié** : neuf apparences de jour et de nuit, à 390, 768, 1024 et 1400 px ; impression.
- **À mettre à jour** : le serveur seulement.

## Sauvegardes d'un NAS Synology, panne de Cert Spotter (SPEC § 628 et 629) **[À valider]**

- Hyper Backup et Active Backup for Business lus par le collecteur ; message clair quand Cert Spotter est en panne.
- **Mesures** (collecteur, par relevé) : Synology 1,0 ms et 188 Ko demandés ; Veeam 0,56 ms et 124 Ko ; Commvault 0,34 ms et 105 Ko. Un relevé toutes les 5 minutes : rien de visible. Aucune écriture sur le disque du collecteur.
- **Vérifié** : neuf apparences de jour et de nuit, à 390, 768, 1024 et 1400 px ; impression ; 375 000 réponses au hasard sans défaut.
- **Pas essayé** sur un vrai NAS.
- **À mettre à jour** : le serveur, puis le collecteur.

## Prochaine étape

Mise à jour le 02/01. Les 7 étapes du plan sont validées (26/11) ; depuis, chaque demande est une section de `SPEC.md`.

- **Publiée** : 0.48.0 (28/12, SPEC § 504 à 508) ; ensuite 0.49.0 (SPEC § 509 à 514), 0.50.0 (SPEC § 515 à 518), 0.51.0 (SPEC § 519 à 521), 0.52.0 (29/12, SPEC § 522 à 533), 0.53.0 (29/12, SPEC § 534 à 537), 0.54.0 (29/12, SPEC § 538 à 541), 0.55.0 (29/12, SPEC § 542 à 545), 0.55.1 (29/12, SPEC § 546 à 549), 0.55.2 (30/12, SPEC § 550 et 551), 0.56.0 (30/12, SPEC § 552 à 561), 0.57.0 (30/12, SPEC § 562 et 563), 0.58.0 (30/12, SPEC § 564 à 566), 0.59.0 (31/12, SPEC § 567 à 581), 0.60.0 (01/01, SPEC § 582 à 597), 0.60.1 (01/01, SPEC § 598), 0.61.0 (01/01, SPEC § 599 à 605), 0.62.0 (01/01, SPEC § 606), 0.63.0 (01/01, SPEC § 607 et 608), 0.64.0 (01/01, SPEC § 609), 0.65.0 (02/01, SPEC § 610 à 615), 0.66.0 (02/01, SPEC § 616 à 621), 0.67.0 (02/01, SPEC § 622), 0.67.1 (02/01, SPEC § 623 et 624) et 0.68.0 (02/01, SPEC § 625 et 626). Le détail des versions est dans les Releases GitHub.
- **Nouvelle clé de signature** : les 25 machines du parc ont la nouvelle clé (01/01). La première clé reste en service jusqu'à l'étape 5 du § 577 (automne 2027), pas encore demandée.
- **À publier** : SPEC § 627 à 629.
- **À valider** : SPEC § 622 à 626, § 628 et 629. § 491 à 581 sont validés le 31/12, § 599 à 609 le 01/01, § 582 à 598, § 610 à 621 et § 627 le 02/01.
- **En service, pas encore essayées par l'utilisateur** : § 39 site injoignable, § 49 disponibilité, § 52 motifs de logs,
  § 54 incidents, § 81 maintenance récurrente et webhook, § 82 modèles des messages, § 84 page de statut publique,
  § 122 applications d'après Docker Compose, § 555 domotique.
- **Jamais essayé** : un vrai iPhone (Firefox et le moteur de Safari le sont sur GitHub, SPEC § 528).
- Avancement et mesures d'avant le § 551 : `docs/archives/PROGRES-2026.md` et `docs/archives/PROGRES-451-550.md`.
