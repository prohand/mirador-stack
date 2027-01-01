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

## Domaines : certificats à vérifier, dits clairement (SPEC § 471) **[Validé le 28/12]**

- « Certificats à vérifier » partout ; carte vide expliquée ; la fiche d'un domaine ne montre plus la lecture ni l'erreur d'un autre.
- **Mesures** : aucune lecture de plus, RAM, CPU et disque inchangés. **À mettre à jour** : le serveur seulement.

## Domaines, onglet Rapports, archives (SPEC § 472 à 474) **[Validé le 28/12]**

- Date d'expiration à la main, « C'est voulu » point par point, export de la liste et des notes.
- Onglet Rapports : chiffres, « À faire » avec les lignes DNS, messages par jour, tableau par domaine.
- **Mesures** (démonstration) : page Rapports 3,2 → 4,1 ms, page Domaines 2,0 ms inchangée ; une question DNS de plus par jour pour un
  domaine dont la boîte de rapports est ailleurs ; RAM, disque et agents inchangés.
- **Vérifié** : 8 apparences, jour et nuit, 390 à 1400 px, clavier, impression. **Pas essayé** : une vraie boîte de rapports.
- **À mettre à jour** : le serveur seulement (migration 0083, faite au démarrage).

## Messagerie : vue d'Internet, adresses à part, règles de tri, quarantaine (SPEC § 475 à 478) **[Validé le 28/12]**

- Nom inverse et certificat des ports 25, 465 et 993, avec deux alertes ; « Ne plus compter » dans les rapports ; « transféré », « jeté »,
  « refusé » sur la page d'un message ; recherche, domaine et tri dans la quarantaine.
- **Mesures** (démonstration) : État 1,0 → 1,2 ms, Quarantaine 0,7 → 0,8 ms, Rapports 2,8 → 3,4 ms, un message 1,7 → 1,9 ms. Par jour et par
  serveur : trois connexions et quelques questions DNS. Agents : rien ne change.
- **Vérifié** : 8 apparences, jour et nuit, 390 à 1400 px, clavier, impression. **Pas essayé** : vrai serveur de messagerie, vraies règles de tri.
- **À mettre à jour** : le serveur seulement.

## Messagerie : transferts, port 587, adresse d'envoi, réglage automatique, graphiques (SPEC § 479 à 482) **[Validé le 28/12]**

- Alerte quand une boîte se met à transférer dehors ; certificat du port 587 ; nom inverse de l'adresse qui envoie vraiment ; `autoconfig` et
  `autodiscover` avec la ligne DNS ; onglet « Graphiques ».
- **Mesures** (démonstration) : Graphiques 3,1 à 4,9 ms (pire cas, 200 000 messages sur 30 jours : 0,5 s), État 1,1 ms, Protection 2,5 ms. Une
  petite table de plus ; une connexion par serveur et 2 à 3 questions DNS par domaine, par jour. Agents : rien ne change.
- **Vérifié** : 8 apparences, jour et nuit, 390 à 1400 px, clavier, impression, couleurs. **Pas essayé** : vraie règle de transfert, vrai port 587,
  Outlook et Thunderbird, Safari et Firefox.
- **À mettre à jour** : le serveur seulement.

## Messagerie : bloquer depuis le graphique, plusieurs à la fois, et dans mirador (SPEC § 483 et 484) **[Validé le 28/12]**

- Les cinq adresses les plus insistantes sous le graphique, avec « Bloquer » ; cases à cocher dans Protection ; « à vous » sur vos adresses.
- « Bloquer dans mirador » : liste lue par les pare-feu et les VPS ; refusé pour un utilisateur connu.
- **Mesures** (démonstration) : Graphiques 3,1 à 4,9 → 4,1 à 6,0 ms, Protection 2,5 → 3,2 ms (pire cas : + 0,07 s). RAM : rien de gardé. Agents : rien ne change.
- **Vérifié** : 8 apparences, jour et nuit, 390 à 1400 px, clavier, impression. **Pas essayé** : un vrai mailcow, un vrai Stalwart.
- **À mettre à jour** : le serveur seulement.

## Messagerie et liste de blocage : même protection partout, adresses proposées, pays, boîtes visées (SPEC § 485) **[Validé le 28/12]**

- Le réseau d'un utilisateur est protégé sur toutes les pages qui bloquent ; les adresses qui insistent sur la messagerie sont proposées dans
  « À confirmer » ; drapeau du pays ; tableau des boîtes visées.
- **Mesures** (démonstration) : Protection 2,9 ms, Liste de blocage 1,4, page d'une adresse 5,9, Cybersécurité 18,7. Pire cas : + 0,05 s par
  lecture, toutes les 10 minutes. RAM : rien de gardé. Agents : rien ne change.
- **Vérifié** : 8 apparences, jour et nuit, 390 à 1400 px. **Pas essayé** : un vrai pare-feu, un vrai mailcow.
- **À mettre à jour** : le serveur seulement.

## Messagerie : cinq ajouts sur le blocage et l'alerte (SPEC § 486) **[Validé le 28/12]**

- Blocage de mailcow dit « sans date de fin » ; comptes de mirador protégés ; adresses publiées par erreur montrées ; alerte « Attaque sur la
  messagerie » ; mots de passe refusés dans le résumé de la semaine.
- **Mesures** (démonstration) : Protection 4 ms, Liste de blocage 1,5, page d'une adresse 6,1. Alerte : 0,014 s par minute au pire. RAM : rien de
  gardé. Agents : rien ne change.
- **Vérifié** : 8 apparences, jour et nuit, 390 à 1400 px. **Pas essayé** : un vrai mailcow, un vrai pare-feu, une vraie attaque.
- **À mettre à jour** : le serveur seulement.

## Cybersécurité : attaques de partout, boîtes mail des personnes, « Redire dans 30 jours », rapport comparé (SPEC § 487) **[Validé le 28/12]**

- Attaques : messagerie, mirador et sites web en plus de SSH et du pare-feu ; boîte mail d'une personne partie signalée ; point reporté de
  30 jours ; rapport avec la messagerie et le mois d'avant ; mots de passe de messagerie dans la chronologie d'une adresse.
- **Mesures** (démonstration) : Attaques 20,1 → 19,6 ms, Personnes 1,6, Rapport 3,3, Chronologie 2,8. Pire cas : + 0,02 s. RAM : rien de gardé.
  Agents : rien ne change.
- **Vérifié** : 8 apparences, jour et nuit, 390 à 1400 px. **Pas essayé** : un vrai mailcow, un vrai Stalwart, un vrai départ.
- **À mettre à jour** : le serveur seulement.

## Cybersécurité : attaques web d'une adresse, oubliés, départ prévu, message du mois (SPEC § 488) **[Validé le 28/12]**

- La page d'une adresse montre ses attaques web ; boîtes mail et comptes de mirador sans connexion depuis trois mois ; dernier jour d'une
  personne noté à l'avance, avec un rappel ; un message le 1er du mois.
- **Mesures** (démonstration) : À traiter 4,5 → 4,6 ms, page d'une adresse 6,1 → 5,7, Personnes 1,2. RAM : rien de gardé. Agents : rien ne change.
- **Vérifié** : 8 apparences, jour et nuit, 390 à 1400 px. **Pas essayé** : un vrai mailcow, un vrai envoi, un vrai changement de mois.
- **À mettre à jour** : le serveur seulement.

## Cybersécurité : comptes sans 2FA, transferts de mails, mailcow pas à jour, essai du rapport (SPEC § 489) **[Validé le 28/12]**

- Compte de mirador sans 2FA depuis une semaine ; transferts de mails jusqu'à « C'est voulu » ; transferts et alias sur la fiche d'une personne ;
  mailcow en retard ; « Envoyer maintenant » pour le rapport du mois.
- **Mesures** (démonstration) : À traiter 4,6 → 5,7 ms, fiche d'une personne 1,7. RAM : rien de gardé. Agents : rien ne change.
- **Vérifié** : 8 apparences, jour et nuit, 390 à 1400 px. **Pas essayé** : un vrai mailcow, un vrai envoi.
- **À mettre à jour** : le serveur seulement.

## Cybersécurité : alias qui envoient les mails dehors (SPEC § 490) **[Validé le 28/12]**

- Un point par alias et par adresse d'ailleurs (mailcow), jusqu'à « C'est voulu » ; pastille « dehors » dans Messagerie › Boîtes.
- **Mesures** : tout est déjà en mémoire. À traiter 4,0 à 4,6 ms, avec ou sans ce point. Agents : rien ne change.
- **Pas essayé** : un vrai mailcow. **À mettre à jour** : le serveur seulement.

## Cinq pages : disques, taille des VM, connexion Internet, échéances, rapport du mois (SPEC § 491 à 495) **[À valider]**

- Santé de tous les disques et trois alertes de plus ; VM trop grandes ou trop petites, commandes Proxmox à copier ; pertes et mauvaises heures
  de la connexion par site ; toutes les dates de fin sur une page ; le mois du parc à imprimer. Onglets de Machines en deux niveaux.
- **Mesures** (démonstration, 40 lectures) : Disques 3,4 ms, Taille des VM 3,6, Connexion Internet 8,6 (30 jours : 23,8), Échéances 4,1,
  Rapport 21,9. Premier calcul des VM : 2,8 s pour 60 VM, puis gardé une heure, + 7 Mo pendant ce calcul. Agents : rien ne change.
- **Vérifié** : 8 apparences, jour et nuit, 390, 768, 1024 et 1400 px, impression. **Pas essayé** : un vrai disque malade, un vrai changement de mois,
  un vrai hôte ESXi, Hyper-V ou libvirt.
- **À mettre à jour** : le serveur seulement.

## Docker : place à récupérer (SPEC § 496) **[À valider]**

- Nouvel onglet de Conteneurs : images et volumes qui ne servent plus, cache de construction, commandes à copier. mirador n'efface rien.
- Agent : une lecture par heure, 33 à 52 ms avec 4 images ; 300 images et 100 volumes : 1,8 ms de calcul, 0,6 Mo. Rien sur le disque. Page : 3,7 ms. Rien en base.
- Essayé sur un vrai Docker 29 et un vrai HAProxy, dans un conteneur de test. 128 vues contrôlées (8 apparences, jour et nuit, 4 largeurs).
- **À mettre à jour** : le serveur, puis relancer le script d'installation des agents avec Docker (nouvelle liste du relais).

## Copie hors du site, carnet d'interventions, comparer deux machines (SPEC § 497 à 499) **[À valider]**

- Sauvegardes : ce qui n'a pas de copie récente ailleurs. Page d'une machine : ce que l'administrateur a fait, aussi sur les courbes et avant une
  alerte. Inventaire : deux machines côte à côte, différences marquées.
- **Mesures** (démonstration, 40 lectures) : Comparer 5,6 ms ; Sauvegardes 8,4 ms (7,8 avant) ; page d'une machine 15,8 ms (14,3 avant). Mémoire du
  serveur : pas de hausse visible. Disque : une ligne par intervention, un réglage. Agents : rien ne change.
- **Vérifié** : 192 vues (8 apparences, jour et nuit, 390, 768, 1024 et 1400 px), comptes limités, machine renommée ou supprimée.
- **Pas essayé** : deux vrais serveurs de sauvegarde sur deux sites.
- **À mettre à jour** : le serveur seulement.

## Échéances à la main, « Si cette machine s'arrête », dossier de reprise (SPEC § 500 à 502) **[À valider]**

- Contrats, licences et abonnements avec une alerte avant la date ; ce qui tombe avec une machine, à voir avant une maintenance ; dans quel ordre
  tout rallumer, à imprimer d'avance.
- **Mesures** (démonstration, 40 lectures) : Échéances 4,8 ms (4,1 avant), Si elle s'arrête 6,3, Dossier de reprise 7,8, page d'une machine 15,1
  (15,8 avant). Mémoire du serveur : pas de hausse pendant les lectures. Disque : une ligne par échéance. Agents : rien ne change.
- **Vérifié** : 8 apparences, jour et nuit, 390, 768, 1024 et 1400 px, impression, comptes limités.
- **Pas essayé** : une vraie coupure de courant, un vrai partage NFS ou SMB.
- **À mettre à jour** : le serveur seulement.

## Recherche de bugs depuis la 0.46.0 (SPEC § 503) **[À valider]**

- 13 défauts corrigés, chacun avec un test qui échoue sans la correction. Les plus gênants : rapport du mois faux possible après une lecture ratée,
  image Docker montrée deux fois sous le même nom, disque en veille qui disparaît, second stockage Proxmox pas compté comme copie ailleurs.
- **Mesures** (démonstration, 40 lectures) : Disques 4,6 ms (3,4 avant), Taille des VM 4,8 (3,6), Place Docker 4,2 (3,7), Rapport 25,1 (21,9),
  Reprise 9,2 (7,8), page d'une machine 16,3 (15,1). Mémoire : même niveau, + 15 Mo pendant 40 rapports du mois d'affilée. Disque : rien de plus.
  Agent : mêmes lectures ; la collecte attend Docker 2 s au plus, au lieu de 20.
- **Vérifié** : 1 631 pages parcourues sans erreur ; 192 vues (8 apparences, jour et nuit, 390, 768, 1024 et 1400 px).
- **Pas essayé** : un vrai disque en veille, un vrai Docker très lent, un vrai Proxmox avec deux stockages.
- **À mettre à jour** : le serveur ; les agents des machines avec Docker (image refaite, Docker lent).

## CrowdSec dans mirador (SPEC § 504) **[À valider]**

- Page CrowdSec : alertes, bannissements, listes blanches, bannir et débannir. Remplace CrowdSec Web UI. Trois alertes, et des liens avec les pages
  Adresse IP, Attaques, Chronologie et Flux bloqués.
- **Mesures** (9 000 alertes en 7 jours, 1 800 bannissements) : lecture d'une minute 30 ms (0,05 % d'un cœur), première lecture 1,7 s ;
  vrai CrowdSec, 3 223 bannissements : 69 ms par minute, 3,3 s la première fois. Mémoire gardée : environ 1 Mio. Disque : 38 Mio (4 Kio par alerte).
  Pages : vue d'ensemble 13 ms (59 sur 30 et 90 jours), bannissements 4, alertes 13, adresse 3.
- **Vérifié** : 390, 768, 1024 et 1400 px, huit apparences jour et nuit (contraste 4,5:1 au moins), impression, contraste élevé.
- **À faire par l'utilisateur** : créer le compte (`cscli machines add`), régler la page, comparer quelques jours, puis retirer CrowdSec Web UI
  (`docs/aide.md`, « CrowdSec »).
- **À mettre à jour** : le serveur seulement.

## CrowdSec : ce qui manquait de CrowdSec Web UI (SPEC § 505) **[À valider]**

- Nouvelle présentation, plusieurs CrowdSec, recherche écrite et enregistrée, effacer des alertes, captcha, durée libre, mesures de CrowdSec.
- **Mesures** : recherche dans 100 000 alertes : 70 à 150 ms. Vrai CrowdSec, 5 965 bannissements : 82 ms par minute, 7 s la première fois.
  Pages de mesures : 20 pages, 9 à 24 ms toutes les 5 min ; mémoire 2 Mio, 7 au pire. Disque : rien de plus.
  Pages (compressées) : vue d'ensemble 40 Kio (carte comprise), alertes et bannissements 10, mesures et réglages 7.
- **Vérifié** : 390, 768, 1024 et 1400 px, huit apparences jour et nuit, français et anglais, suite complète des tests.
- **À faire par l'utilisateur** : pour effacer, `trusted_ips` ; pour les mesures, `prometheus: listen_addr` (`docs/aide.md`, « CrowdSec »).
- **À mettre à jour** : le serveur seulement.

## Fausse alerte « le disque du serveur se remplit vite » (SPEC § 506) **[À valider]**

- Une seule grosse écriture (environ 1 Go) la déclenchait pour 6 h, avec 17 Go libres. Maintenant, le disque doit se remplir pendant toutes les 6 h.
- Règle corrigée seule au démarrage. **Mesures** : rien ne change. **À mettre à jour** : le serveur seulement.

## Désactiver CrowdSec depuis sa page (SPEC § 508) **[À valider]**

- Bouton dans l'onglet Réglages de la page CrowdSec. Désactivé : plus aucune demande, ni menu, ni alerte ; connexion et historique gardés.
- **Mesures** : rien de plus en marche ; désactivé, aucune lecture par minute. **À mettre à jour** : le serveur seulement.

## Une icône sur chaque bloc (SPEC § 507) **[À valider]**

- Toutes les pages ; un test refuse un bloc sans icône.
- **Mesures** : 0,3 à 0,5 Ko de plus par page compressée (fiche machine, 41 icônes : 22,9 → 23,4 Ko). Aucune requête de plus ; RAM et disque du serveur : rien de
  mesurable. **À mettre à jour** : le serveur seulement.
- **Vérifié** : 230 pages à 390, 768, 1024 et 1400 px sans débordement ; huit apparences jour et nuit (contraste des icônes 4,8 au moins) ; français et
  anglais ; impression ; contraste élevé.

## Liste de blocage plus claire, oublis en anglais (SPEC § 509) **[À valider]**

- « Paquets bloqués grâce à la liste » (comptés par les VPS) et « Blocages des pare-feu » (compte général). Trafic web et CrowdSec en anglais corrigés.
- Relecture de tout le français : « Blocages des pare-feu » dans Cybersécurité, périodes des tuiles, états des envois, accents des règles livrées.
- **Mesures** : des textes seulement ; RAM, CPU et disque inchangés. **À mettre à jour** : le serveur seulement.

## Carte des attaques et grand écran en direct (SPEC § 510) **[À valider]**

- Carte en haut de Cybersécurité › Attaques (par pays et par genre, clic pour filtrer) ; page « Attaques en direct » pour un grand écran.
- **Mesures** (démo, 1 200 adresses) : page Attaques 24 ms et 38 Ko compressée ; grand écran 34 Ko à l'ouverture, script de 9 Ko, puis 0,5 Ko/s ; CPU du
  serveur avec un écran ouvert : moins de 1 %, pas de différence avec aucun. RAM : moins de 100 Ko en permanence. Disque : aucune écriture.
- **Pire cas** (48 000 adresses bloquées depuis hier) : 70 ms et 10 Mo rendus aussitôt, à l'ouverture de la page, et toutes les 5 min si un grand écran est ouvert.
- **Agents** : rien ne change. **À mettre à jour** : le serveur seulement.
- **Vérifié** : huit apparences jour et nuit (contraste 4,5 au moins), 390 à 1920 px, anglais, clavier, impression, animations réduites, coupure et fin de session.

## Bilan, traces de piratage, fichiers surveillés, type d'attaque (SPEC § 511 à 514) **[À valider]**

- Bilan : une note sur 100 par machine, 38 contrôles, quoi corriger. Traces : programmes suspects, compte root en plus, fichiers SUID. Dossiers au choix.
- « Ressemble à » (MITRE ATT&CK) sur les alertes, les notifications et la chronologie.
- **Mesures, machine** (assistant root, conteneur 4 cœurs, 2,1 GHz) : 0,03 s de processeur par passage de 15 min au lieu de 0,025 ; 0,7 s toutes les 6 h
  pour chercher les fichiers SUID partout. Mémoire au plus haut : 17 Mo, comme avant (limite 100) ; 19 Mo et 2,3 s
  avec un million de fichiers dans un dossier. Aucune commande lancée. L'agent lui-même : rien de mesurable.
- **Mesures, serveur** : environ 75 séries de plus par machine (plus une par fichier choisi). Bilan de 50 machines : 16 ms à l'ouverture de la page, gardé 20 s.
- **Relecture** : 13 défauts corrigés avant la publication (alertes manquées si un pirate crée beaucoup de fichiers ou de noms, dossier effacé non signalé,
  liens, partages NFS ouverts à tous, points SSH cachés l'un par l'autre). `TestSeriesMail` échouait sur une machine lente : données du test corrigées.
- **À mettre à jour** : le serveur et les agents. Pas de commande d'installation à relancer.
- **Vérifié** : huit apparences jour et nuit (contraste 4,5 au moins), 390 à 1400 px, anglais, impression, contraste élevé.

## Carte des attaques plus lisible (SPEC § 515) **[À valider]**

- Un rond par pays, zoom sur l'Europe, une carte pour les adresses passées et une pour les arrêtées, détail d'un pays, comparaison avec la veille, 7 jours au choix.
- **Mesures** (démo, 1 350 adresses) : page Attaques 28 à 34 ms (avant : 24), 41 à 43 Ko compressée (avant : 38). Aucun script, aucune écriture sur le disque,
  rien gardé en mémoire de plus.
- **Pires cas** : 1 000 adresses nouvelles par heure, 58 ms depuis hier ; sur 7 jours, 0,33 s et 31 Mo rendus aussitôt ; comparaison sur 48 000 lignes, 53 ms et 16 Mo rendus aussitôt.
- **Vérifié** : huit apparences jour et nuit, 320 à 1400 px, anglais, clavier, impression, contraste élevé, carte vide, choix faux dans l'adresse.
- **Agents** : rien ne change. **À mettre à jour** : le serveur seulement.

## Attaques : réseau à bloquer, ports visés, alerte SSH, rapport, grand écran (SPEC § 516) **[À valider]**

- Six points : vos serveurs en vert, ports les plus visés, bloquer les adresses vues d'un réseau, alerte « Attaque sur SSH », origines dans le rapport du mois,
  mêmes ronds sur le grand écran.
- **Mesures** (démo, 1 350 adresses) : page Attaques 23 à 27 ms, 41 à 43 Ko compressée, comme avant. Rien gardé en mémoire de plus, à part les ronds du grand écran (quelques Ko).
- **Pires cas** : ports sur 7 jours (67 000 lignes), 41 ms ; alerte SSH avec 200 machines attaquées à chaque heure, 19 ms par minute ; rapport avec 48 000 lignes,
  56 ms et 19 Mo rendus aussitôt, une fois par heure.
- **Disque** : une ligne par heure et par machine visée, gardée 9 jours (10 machines : moins de 100 Ko). Rapport : 2 Ko de plus par jour au plus.
- **Agents** : rien ne change. **À mettre à jour** : le serveur seulement.
- **Vérifié** : huit apparences jour et nuit, 320 à 1400 px, grand écran de 390 à 1920 px, anglais, clavier, impression, contraste élevé.

## Attaques : attaque SSH lente, suite d'un blocage, nettoyage du code (SPEC § 517) **[À valider]**

- Alerte « Attaque lente sur SSH » (beaucoup d'adresses, peu d'essais chacune), bloc « Réseaux bloqués : la suite », `golangci-lint` à 0.
- **Mesures** : alerte lente, 40 000 lignes (le plus gardé) : 27 ms et 3 Ko par minute, soit 0,05 % d'un cœur. Suite des blocages : une fois par heure, et rien s'il n'y a
  pas de réseau suivi.
- **Disque** : rien de plus pour l'alerte ; suivi : 40 Ko au plus. **Agents** : rien ne change. **À mettre à jour** : le serveur seulement.

## Moins de place sur le disque (SPEC § 518) **[À valider]**

- **Mesures** :
  - sauvegardes : 18 à 34 Mo de moins par archive ;
  - logs : 37,3 → 35,0 Mo pour une journée simulée (6 %) ; 12 % sur des logs plus répétitifs. 4,7 µs par ligne au lieu de 2,8, soit 3 s de calcul de plus par jour ;
    3 Mo de mémoire en plus ; recherches aussi rapides ;
  - base de 195 Mo, vide aux trois quarts : 146 Mo rendus en 0,3 s, 15 Mo de mémoire en tout (264 Mo si la copie restait en mémoire).
- **Agents** : rien ne change. **À mettre à jour** : le serveur seulement.

## Disques, sauvegardes et alertes SSH (SPEC § 519 à 521) **[À valider]**

- **Mesures** :
  - lecture des disques : 410 000 fichiers en 1,4 s et 17 Mo de mémoire (disque rapide, fichiers déjà en cache). Un disque dur sera plus lent : deux minutes au plus, une fois par nuit ;
  - métriques : 53 séries au plus par partition, une cinquantaine pour une machine courante ;
  - relecture d'une sauvegarde : 300 Mo en 0,43 s (700 Mo/s, disque compris si déjà en cache), une fois par semaine. Seule la base est écrite, le temps du contrôle.
    Le déchiffrement ne redemande plus de mémoire à chaque bloc : 9 Mo en tout au lieu de 324, restauration comprise.
- **À mettre à jour** : le serveur ; les agents Linux pour « Ce qui remplit les disques ».

## Lien vers un bloc : titre visible (SPEC § 522) **[À valider]**

- Une règle de style : aucun coût mesurable. **À mettre à jour** : le serveur seulement.

## Pannes annoncées plus vite, pages à jour toutes seules, mirador plus léger (SPEC § 523 à 526) **[À valider]**

- Panne d'une sonde : message en 90 s environ au pire, au lieu de 170 (sonde à 60 s).
- Vue d'ensemble, Alertes, Machines, Sondes, Conteneurs, Événements et écran mural : à jour en 2 s environ. CrowdSec : 15 s, page ouverte.
- Conteneurs : processeur et mémoire chaque seconde, page ouverte.
- **Mesures, serveur** (50 agents simulés, 40 min rattrapées, puis 5 min, les deux versions en même temps) :

| | avant | bibliothèques à jour |
|---|---|---|
| mémoire du serveur, au plus | 146,3 Mio | 149,6 Mio |
| dont mémoire propre, au plus | 101,6 Mio | 104,2 Mio |
| processeur (hors rangement) | 1,1 à 1,2 % d'un cœur | 1,1 à 1,2 % |
| écrit sur le disque en 5 min | 9,7 Mo | 9,7 Mo |

  2 à 3 Mio de plus, sous l'objectif. Un premier essai de 3 min montrait deux fois plus d'écritures : le rangement
  des données tombait juste avant la fin d'un côté, juste après de l'autre. Refait plus long : égal.
- **Mesures, pages relues en fond** : fiche d'une machine 11 à 14 ms, les autres 3 à 9 ms, une fois par minute et par page ouverte. Rien sans page ouverte.
- **Copies distantes** : 1 Mio de mémoire en plus pendant la lecture, un téléchargement par mois et par destination.
- **Taille** : serveur 52,7 Mo (+1,4 %), agent 10,8 Mo (+0,3 %).
- **Vérifié** : rien ne bouge à l'écran avec ou sans les blocs à jour (19 pages, 390, 768 et 1400 px), aucune erreur de script. Corrigé au passage :
  « Lire la suite » se refermait sur téléphone, le filtre des services se perdait, un clic pouvait se perdre si le bloc
  changeait entre l'appui et le relâché, et une part était écrite en octets (« Redis presque plein : 0,9 o »).
- **Essai Firefox et Safari** : l'étape « courbes » prend maintenant une alerte qui a une courbe (une règle « oui ou non » n'en a pas).
- **À mettre à jour** : le serveur seulement.

## Domaines, textes des pages, images Docker à jour (SPEC § 534 et 535) **[À valider]**

- **Domaines** : « À faire » par domaine, chiffres en tête, fins de domaine sur 12 mois, protections en une liste, notes en lecture, page à jour toute seule.
- **Textes** : 83 textes trop longs raccourcis, 196 textes avec les mêmes mots partout, « SPEC § » retiré des notes de règles, deux fautes corrigées, un test qui le garde.
- **Images de construction** : Caddy et Go 1.27.5 (propositions de Dependabot 286 et 287, fusionnées).
- **Mesures** : page Domaines 3,9 ms, fiche 3,2 ms, relues seulement page ouverte et quand quelque chose change. Rien de plus en mémoire ni sur le disque.
- **Vérifié** : suite complète, accès concurrents, Gosec, huit apparences de jour et de nuit, 390 à 1400 px, impression, clavier, contraste élevé.
- **À mettre à jour** : le serveur seulement.

## Interface plus simple (SPEC § 536) **[À valider]**

- 13 points : actions rangées dans « ⋯ », plusieurs points de Cybersécurité traités d'un coup, menu de gauche plus court, blocs et couleurs pareils partout, zones à toucher de 24 px.
- **Mesures** : Cybersécurité 16 ms, Sondes 16 ms, Alertes 17 ms, fiche machine 19 ms (réponse complète, démonstration). Rien de plus en mémoire ni sur le disque.
- **Vérifié** : suite complète, accès concurrents, Gosec, golangci-lint, huit apparences de jour et de nuit (menus ouverts), 390 à 1400 px, impression, clavier, contraste élevé, menu replié et menu en haut.
- **À mettre à jour** : le serveur seulement.

## Plantage du serveur corrigé (SPEC § 537) **[À valider]**

- `fatal error: fault` du 29/12 : noms de machines supprimées gardés après l'effacement du fichier d'où ils venaient. Ils sont maintenant copiés.
- **Mesures** : un nom copié par machine toutes les 10 s au plus ; rien de plus sur le disque.
- **À mettre à jour** : le serveur seulement.

## Liste de blocage : plusieurs essais (SPEC § 538) **[À valider]**

- Le script des serveurs fait cinq essais en deux minutes environ avant de se dire en échec, aussi quand le proxy rend une page web à la place de la liste : plus d'alerte pour une mise à jour de mirador.
- **Mesures** : rien de plus quand le premier essai réussit.
- **À mettre à jour** : le serveur, puis le script une fois sur chaque serveur (Flux bloqués › Liste de blocage).

## Cartes Flux bloqués et Trafic web lisibles (SPEC § 539) **[À valider]**

- Ronds pleins, zoom sur l'Europe, plus de chevauchement, Canada à sa place.
- **Mesures** : page de Flux bloqués 151 Ko au lieu de 146 (43 Ko compressée, 42 avant), rendue en 19 ms (25 avant) sur la démonstration.
- **À mettre à jour** : le serveur seulement.

## Alerte « Processeur pris par l'hébergeur » (SPEC § 540) **[À valider]**

- Nouvelle alerte (steal au-dessus de 10 % pendant 5 min) ; « CPU élevé » et la charge disent la part prise par l'hébergeur.
- **Mesures** : une lecture de quelques compteurs par minute : 0,4 ms pour 40 machines ; la raison, 0,2 ms par message ou page ouverte. Rien de plus sur le disque ni sur les agents.
- **À mettre à jour** : le serveur seulement.

## Agent arrêté par sa limite de mémoire (SPEC § 541) **[À valider]**

- Machines avec beaucoup de fichiers (serveur de mails) : la recherche de ce qui remplit le disque n'arrête plus l'assistant root. Même défaut corrigé dans la recherche des fichiers SUID et dans la sonde « dossier ».
- **Mesures** (machine virtuelle, noyau 6.8.0-163, 260 000 fichiers) : avant, assistant arrêté à chaque essai, et sonde arrêtée dans trois machines sur trois en six passages au plus ; après, aucun arrêt, douze passages de sonde.
  Lecture du disque aussi longue qu'avec `MemoryHigh` (34 et 35 s). La mémoire demandée est rendue aussitôt : 33 Mio au plus pour l'assistant, 46 pour l'agent, seulement près de la limite.
- **À mettre à jour** : les agents. Pas de script à relancer ; l'assistant se remplace seul. Retirer `MIRADOR_PLACE_DISQUE=non` là où il a été mis pour attendre.

## Trafic web : fausses lenteurs, « Masquer » (SPEC § 542) **[À valider]**

- Les pages de mirador gardées ouvertes ne comptent plus comme lentes. « Masquer » sur les lignes de « À regarder ».
- **Mesures** : une comparaison de texte par requête web lue, une lecture de réglage par page. Rien de plus sur le disque.
- **À mettre à jour** : le serveur, puis les agents qui lisent les journaux web.

## Un chiffre ouvre ce qu'il compte (SPEC § 543) **[À valider]**

- Attaques, Flux bloqués, Messagerie, CrowdSec, Trafic web. Nouveau : ports et règles qui ont bloqué une adresse.
- **Mesures** (7 jours, 3 000 adresses et 20 000 blocages par heure, bien plus qu'un parc ordinaire) : `flux.db` 13,2 Mo au lieu de 7,9 ; 0,9 µs de plus par blocage ; 33 ms au lieu de 22 pour écrire une heure ; lecture des ports d'une adresse 6 ms. Mémoire : 10 000 détails au plus.
- **À mettre à jour** : le serveur seulement. Les ports sont notés à partir de la mise à jour.

## Chercher une adresse dans les logs (SPEC § 544) **[À valider]**

- **Mesures** (1 382 400 lignes, 980 blocs, 24 h) : une adresse absente 21 ms, 21 blocs lus ; avant, un morceau de texte lisait les 980 blocs en 972 ms. Morceau de phrase : 972 → 38 ms. Logs écrits avant la mise à jour : 371 ms.
  Écriture : 3,9 µs par ligne au lieu de 3,7. Disque : 35,8 Mo au lieu de 35,0.
- **À mettre à jour** : le serveur seulement. Plein effet un jour après.

## « En direct » au téléphone (SPEC § 545) **[À valider]**

- Bouton montré aussi au téléphone. **Mesures** : rien. **À mettre à jour** : le serveur seulement.

## Machines : un seul compte des problèmes (SPEC § 546) **[À valider]**

- Case, filtre et blocs donnent le même nombre ; chaque machine dit son problème ; paquets de sécurité comptés à part ; filtre « À valider ».
- **Mesures** : aucune lecture de plus. **À mettre à jour** : le serveur seulement.

## Fiche d'une adresse : protocole sans port (SPEC § 547) **[À valider]**

- « ICMP » ou « GRE » quand il n'y a pas de port ; paquets d'avant la 0.55.0 dits comme tels, avec la bonne heure.
- **Mesures** : une petite lecture par la clé, seulement s'il reste des paquets sans détail. **À mettre à jour** : le serveur seulement.

## « Mon réseau » au téléphone et « Sources » en clair (SPEC § 548 et 549) **[À valider]**

- Les trois colonnes du schéma tiennent dans la largeur du téléphone. Le bloc « Sources » dit ce qui est reçu et ce qui est compté.
- **Mesures** : rien de plus côté serveur (dessin resserré par le navigateur). **À mettre à jour** : le serveur seulement.

## Documentation réécrite, aide rangée par sujet (SPEC § 550) **[À valider]**

- Vingt-deux pages (français et anglais) en phrases simples ; l'aide en dix sujets ; toutes les anciennes ancres gardées.
- **Mesures** : rien (textes seulement). **À mettre à jour** : rien, les liens « En savoir plus » lisent la version de `main`.

## « Mirador » avec sa majuscule, deux textes corrigés (SPEC § 551) **[À valider]**

- Le nom du produit prend sa majuscule partout à l'écran, dans les notifications et les mails. Les noms techniques ne changent pas.
- Règles d'alerte déjà en base : textes mis à niveau une fois au démarrage, sans toucher aux textes ni aux réglages de l'utilisateur.
- Aide des machines en attente et nom anglais du réglage GéoIP corrigés.
- **Mesures** : rien ne change (ni relevé ni calcul nouveau). **À mettre à jour** : le serveur ; les agents quand vous voulez.

## Stabilité, domotique, accessibilité (SPEC § 552 à 556) **[À valider]**

- Une erreur dans une tâche ne coupe plus tout Mirador : cette tâche repart seule, un message le dit.
- Arrêt imprévu : heure, durée et cause au redémarrage, historique dans Santé de Mirador.
- Réponses d'Internet essayées avec des données abîmées : un défaut trouvé et corrigé (ligne trop longue dans une liste d'adresses) ; un lot de plus dans la CI.
- Réglages › Domotique : l'état de Mirador en JSON pour Home Assistant, Gladys ou un script, lecture seule, coupé par défaut.
- Clavier et lecteurs d'écran : 14 sortes de défauts relevées, 11 corrigées, 3 laissées volontairement.
- **Mesures** (démonstration, 18 machines) : domotique, 5 ms par calcul, une fois toutes les 10 s au plus, 2 ms sinon (réponse de 273 octets) ; soit moins de 0,01 % d'un cœur à une lecture par minute. Suivi des arrêts : une date de fichier changée par minute. Gardien : rien tant qu'aucune tâche ne tombe. Mémoire : quelques Kio.
- **À mettre à jour** : le serveur seulement.

## Agent et collecteur plus solides, liens contrôlés (SPEC § 557 à 561) **[À valider]**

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

## Page Règles plus claire (SPEC § 564) **[À valider]**

- Quatre parties selon l'origine des règles ; en bas, repliés, les groupes qui n'ont rien à surveiller ici.
- Chaque groupe fermé montre ses premières règles et ses alertes de la semaine ; colonne « 7 jours » avec un lien vers ces alertes.
- Page d'une règle : état, origine, dernières alertes et bouton Désactiver au-dessus du formulaire.
- Une soixantaine de noms de règles corrigés, en français et en anglais.
- **Mesures** : 1 ms de lecture à l'ouverture de la page (20 000 alertes en base). Mémoire et disque : rien. Feuille de style : +0,4 Ko une fois compressée.
- **À mettre à jour** : le serveur seulement.

## Nouvelle règle, journal d'audit, noms en double, modèles (SPEC § 565) **[À valider]**

- Nouvelle règle : on choisit le type, puis un seul formulaire s'ouvre.
- Journal d'audit en clair : noms affichés, champs et valeurs en français, plus de `\u003c`.
- Trois noms de règles précisés ; une règle remplacée par un modèle le dit, avec le nombre de machines.
- Modèles de surveillance : ceux qui servent d'abord, détail sur deux colonnes.
- **Mesures** : page Règles, 4 à 5 ms de lecture en plus avec 500 machines. Mémoire et disque : rien. Feuille de style : +0,4 Ko une fois compressée.
- **À mettre à jour** : le serveur seulement.

## Silences, audit, disponibilité, santé et reprise plus clairs (SPEC § 566) **[À valider]**

- Silences et règles de silence en phrases ; journal d'audit : une phrase par action, noms et champs en clair.
- Disponibilité et Santé de Mirador : ce qui va bien est replié avec son nombre. Reprise : l'étape se change par « ⋯ ».
- **Mesures** : hauteur des pages, Disponibilité 5 047 → 900 px, Santé 3 939 → 1 611 px (données de démonstration). Journal d'audit : 2 à 4 µs par ligne. Mémoire et disque : rien. Feuille de style : +0,15 Ko une fois compressée.
- **À mettre à jour** : le serveur seulement.

## Alerte, événements, bases, conteneur, domaine et mises à jour des agents plus clairs (SPEC § 567) **[À valider]**

- Alerte : « Acquitter » et « Silence » une seule fois, avec commentaire. Événements : les réglages qui se suivent sont réunis.
- Bases et mises à jour des agents : ce qui va bien est replié. Conteneur : changements de sa machine à part. Domaine : nom non répété.
- **Mesures** : hauteur des pages au téléphone, Événements 5 480 → 3 960 px, Bases 6 657 → 4 950 px, Mises à jour des agents 4 738 → 3 235 px, alerte 2 634 → 1 724 px (données de démonstration). Mémoire et disque : rien. Feuille de style : +0,75 Ko une fois compressée.
- **À mettre à jour** : le serveur seulement.

## IPAM, configuration des agents, incident, conteneurs, cybersécurité, échéances et consommation plus clairs (SPEC § 568) **[À valider]**

- IPAM : plus de textes superposés. Configuration des agents : rangée par sujet, avec la valeur utilisée dans chaque champ vide ; tampons en Mio enfin acceptés.
- Incident de plus d'un jour : liste au lieu de la frise. Conteneurs : un projet qui va bien sur une ligne. Cybersécurité : explications sous « Que faire ».
- Échéances : un seul bouton par ligne. Consommation : réglages repliés quand il ne manque rien.
- **Mesures** : hauteur des pages à 1400 px, avant puis après : configuration des agents 3046 → 1619 px, conteneurs 2000 → 1292, incident 2356 → 1780, cybersécurité 3617 → 3297, échéances 1998 → 1810 ; au téléphone, configuration des agents 3717 → 2338, conteneurs 3179 → 2157 (données de démonstration). Mémoire : moins de 10 Ko ; disque : rien. Feuille de style : +0,8 Ko une fois compressée.
- **À mettre à jour** : le serveur seulement.

## Sauvegardes, rapports, règles « machine en panne », formulaires refusés, applications, cartes (SPEC § 569) **[À valider]**

- Défauts corrigés : « Modifier » depuis la page Sauvegardes ; sauvegardes en échec oubliées par le rapport du mois et le résumé de la semaine.
- Un nom de règle inconnu est refusé, avec une proposition. Une valeur refusée ne fait plus retaper le formulaire. Les messages nomment le champ comme à l'écran.
- Application dont la sonde n'a pas encore d'essai : « État inconnu ». Carte CrowdSec et corrections du trafic web lisibles.
- **Mesures** : processeur, mémoire et disque du serveur : rien de plus. Script : +1,8 Ko, feuille de style : +0,3 Ko une fois compressés.
- **À mettre à jour** : le serveur seulement.

## Auteurs, dates, connexion Internet, schéma au téléphone, sites en double (SPEC § 570) **[À valider]**

- « admin » au lieu de « web:admin », dates de fin de bannissement, « pas mesuré » au lieu de « aucune réponse » à tort, noms de machine gardés tels quels dans les messages.
- Schéma réseau entier au téléphone, plus de site en double à une majuscule près, messages précis au lieu de « Fait », page « Si une machine s'arrête » en listes avec liens.
- **Mesures** : la liste des machines lue une fois de plus par action, rien de gardé en mémoire ni sur le disque ; style et script + moins de 0,5 Ko compressés. **À mettre à jour** : le serveur seulement.

## Session expirée, comptes « Lecture seule », notes du journal d'audit (SPEC § 571) **[À valider]**

- Session finie pendant une saisie : connexion, puis même page avec la saisie remise. Page refusée : une vraie page, avec le menu.
- Compte « Lecture seule » : plus de lien vers un refus, plus de « Mode administration », champs bloqués avec la mention « Lecture seule ». Journal d'audit sans renvoi interne.
- **Mesures** : administrateur, rien de plus ; autre compte, environ 0,2 ms par page. Rien de gardé en mémoire ni sur le disque ; style et script +0,3 Ko compressés. **À mettre à jour** : le serveur seulement.

## Fiche modifiée à deux, tableaux sans données, compte limité (SPEC § 572) **[À valider]**

- Même fiche ouverte deux fois : le second enregistrement est arrêté, la saisie reste, les valeurs actuelles sont montrées et on choisit. Vaut pour 85 formulaires.
- Tableaux : « données reçues » seulement si c'est vrai ; « — » au lieu d'une case blanche. Compte limité : menu, vue d'ensemble et recherches enregistrables. Serveur sans machine : plus de phrase rassurante à tort.
- **Mesures** : une page relue à chaque enregistrement (4 à 15 ms, 8 à 26 Ko). Rien de gardé en mémoire ni sur le disque ; style et script +3,1 Ko compressés. **À mettre à jour** : le serveur seulement.

## Machine supprimée dans une application, exports, pages introuvables, serveur coupé (SPEC § 573) **[À valider]**

- Application « Dégradée » avec « Machine supprimée » au lieu de « OK » à tort. Quatre exports CSV lisibles dans un tableur en français. Vraie page « introuvable ».
- Mirador coupé à l'enregistrement : la page et la saisie restent, avec « Réessayer ». Confirmation avant les valeurs par défaut de l'IPAM.
- **Mesures** : une demande de moins de 1 ms par envoi ; rien de gardé en mémoire ni sur le disque ; script +0,8 Ko compressé. **À mettre à jour** : le serveur seulement.

## Fluidité : même endroit après une action, barre d'attente, recherche sans recharger (SPEC § 574) **[À valider]**

- Après une action ou un filtre, la page reste où elle était, volets ouverts compris ; le résultat s'affiche en bas de l'écran. Avant : retour en haut pour 40 actions sur 53.
- Fine barre en haut si la page suivante met plus de 0,2 s. Recherche de six pages sans recharger : aucune lettre perdue.
- **Mesures** : aucune demande de plus au serveur ; rien de gardé en mémoire ni sur le disque ; scripts +1,7 Ko compressés. **À mettre à jour** : le serveur seulement.

## Chiffrement post-quantique : état visible et test (SPEC § 575) **[À valider]**

- « Post-quantique : oui » ou « non » pour chaque site suivi en HTTPS, et pour la liaison de chaque agent (fiche de la machine, Santé de Mirador).
- Un test échoue si un changement retire cette protection, entre l'agent et le serveur ou vers une sauvegarde SSH.
- **Mesures** : aucune connexion de plus pour les sondes ; un en-tête d'environ 35 octets par minute et par agent ; une série par sonde HTTPS ; une quinzaine d'octets par machine en base. **À mettre à jour** : le serveur, puis les agents et les collecteurs.

## Clés de 384 bits (SPEC § 576) et plan de la double signature (§ 577) **[À valider]**

- Clé du certificat syslog et clé du compte ACME en P-384 ; les installations existantes y passent seules, sans coupure.
- Cybersécurité : « Clés SSH à remplacer avant fin 2027 », une ligne par clé. Conseils SSH en ECDSA P-384.
- Double signature des mises à jour : plan écrit, rien n'est codé.
- **Mesures** : un certificat de plus par collecteur, une seule fois ; aucune mémoire de plus. **À mettre à jour** : le serveur et les collecteurs.

## Double signature des mises à jour, étape 1 (SPEC § 578) **[À valider]**

- `mirador-release` sait créer la nouvelle clé (P-384 et ML-DSA) et signer avec. Serveur, agents, collecteurs et `mirador-maj-serveur` savent lire ces signatures.
- Rien ne change en service : versions toujours signées avec la clé actuelle, aucune machine n'a encore la nouvelle clé.
- **Mesures** : vérification 0,64 ms et 10 Ko, une fois par mise à jour ; agent +20 Ko sur le disque ; aucune mémoire en marche normale. **À mettre à jour** : le serveur, puis les agents et les collecteurs, avec `mirador-maj-serveur`.

## Double signature des mises à jour, étape 2 (SPEC § 579) **[À valider]**

- La clé actuelle signe un document qui annonce la nouvelle ; on le colle dans Mises à jour des agents. Chaque machine le vérifie et prend la clé avec la première version signée des deux façons.
- Aucune commande à lancer sur les agents ni sur les collecteurs. Rien ne change tant que les versions ne sont pas signées des deux façons (étape 3).
- **Mesures** : 2,9 Ko en base et par mise à jour, moins de 1 ms de vérification, rien en marche normale. **À mettre à jour** : le serveur, puis les agents et les collecteurs.

## Double signature des mises à jour, étape 3 (SPEC § 580) **[À valider]**

- GitHub signe chaque version des deux façons dès que les deux nouveaux secrets sont là. Les scripts d'installation et `installer-maj-serveur.sh` vérifient la nouvelle signature et posent la nouvelle clé.
- « Publier une version à la main » accepte aussi le fichier `.signatures.json`.
- **Mesures** : une requête et 7,5 Ko par lancement du script, 4,7 Ko par fichier signé dans la Release, rien en marche normale. **À mettre à jour** : le serveur, puis les agents et les collecteurs.
- **À faire par l'utilisateur** : créer la clé sur son poste, déposer les deux secrets, coller `mirador-nouvelle-cle.json`, relancer `installer-maj-serveur.sh` une fois.

## Double signature des mises à jour, étape 4 (SPEC § 581) **[À valider]**

- Mises à jour des agents › Clé publique de signature : combien de machines ont la nouvelle clé, et les autres rangées par raison, avec ce qu'il faut faire. Le service de mise à jour du serveur est compris.
- Chaque agent et collecteur annonce avec son battement la nouvelle clé qu'il a.
- **Mesures** : 40 octets par minute et par agent, 16 octets par machine en base, rien d'autre en marche normale. **À mettre à jour** : le serveur, puis les agents et les collecteurs.
- **Suite, à demander** : étape 5 (arrêt d'Ed25519, automne 2027, une fois toutes les machines passées).

## Verrou de connexion et raison en anglais (SPEC § 582) **[À valider]**

- Des requêtes de connexion envoyées en même temps ne passent plus juste au moment où le blocage se pose (mot de passe, code 2FA, passkey).
- Mises à jour des agents et mises à jour système, en anglais : la raison d'un échec est traduite.
- **Mesures** : deux lectures en mémoire par essai de connexion ; RAM, CPU et disque inchangés. **À mettre à jour** : le serveur seulement.

## Test qui échouait au hasard et erreurs traduites (SPEC § 583) **[À valider]**

- `TestNouvellesSignatures` ne dépend plus de l'ordre d'une table Go : il échouait 15 fois sur 100, sans défaut dans Mirador.
- Interface en anglais : les messages d'erreur qui restaient en français sont traduits, et un test empêche l'oubli.
- **Mesures** : RAM, CPU et disque inchangés. **À mettre à jour** : le serveur seulement.

## Menu, Réglages et Intégrations plus simples (SPEC § 584) **[À valider]**

- Menu : 24 entrées au lieu de 28. Cybersécurité réunit Flux bloqués et CrowdSec ; Logs réunit Explorer ; l'écran mural est un bouton de Tableaux.
- Réglages : 6 cartes au lieu de 17, tout reste à un clic. Messagerie, Tunnels et CrowdSec se règlent dans Intégrations seulement.
- Une courbe d'un tableau s'ouvre dans Explorer avec sa requête.
- **Mesures** : RAM, CPU et disque inchangés. Vérifié sur 8 pages, dans les huit apparences de jour et de nuit, à 390, 768, 1024 et 1400 px : aucun débordement, contrastes bons. **À mettre à jour** : le serveur seulement.

## Régler le seuil depuis l'alerte (SPEC § 585) **[À valider]**

- Bouton « Régler » sur la page d'une alerte : le seuil, pour la machine, son groupe ou tout le parc.
- Seuils de tout le parc : nouveaux, visibles et modifiables aussi dans la page Modèles.
- **Mesures** : une lecture de la base au lieu de deux par machine et par minute ; RAM et disque inchangés. Vérifié dans les huit apparences de jour et de nuit, à 390, 768, 1024 et 1400 px. **À mettre à jour** : le serveur seulement.

## Prochaine étape

Mise à jour le 31/12. Les 7 étapes du plan sont validées (26/11) ; depuis, chaque demande est une section de `SPEC.md`.

- **Publiée** : 0.48.0 (28/12, SPEC § 504 à 508) ; ensuite 0.49.0 (SPEC § 509 à 514), 0.50.0 (SPEC § 515 à 518), 0.51.0 (SPEC § 519 à 521), 0.52.0 (29/12, SPEC § 522 à 533), 0.53.0 (29/12, SPEC § 534 à 537), 0.54.0 (29/12, SPEC § 538 à 541), 0.55.0 (29/12, SPEC § 542 à 545), 0.55.1 (29/12, SPEC § 546 à 549), 0.55.2 (30/12, SPEC § 550 et 551), 0.56.0 (30/12, SPEC § 552 à 561), 0.57.0 (30/12, SPEC § 562 et 563), 0.58.0 (30/12, SPEC § 564 à 566) et 0.59.0 (31/12, SPEC § 567 à 581). Le détail des versions est dans les Releases GitHub.
- **À publier** : SPEC § 582 à 585.
- **À valider** : SPEC § 491 à 561, 564 à 576, 578 à 585.
- **En service, pas encore essayées par l'utilisateur** : § 39 site injoignable, § 49 disponibilité, § 52 motifs de logs,
  § 54 incidents, § 81 maintenance récurrente et webhook, § 82 modèles des messages, § 84 page de statut publique,
  § 122 applications d'après Docker Compose, § 555 domotique.
- **Jamais essayé** : un vrai iPhone (Firefox et le moteur de Safari le sont sur GitHub, SPEC § 528).
- Avancement et mesures d'avant le § 451 : `docs/archives/PROGRES-2026.md`.
