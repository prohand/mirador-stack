# CLAUDE.md — règles de travail du projet mirador-stack

> À relire **à chaque session**, avec `docs/BRIEF.md` (référence complète :
> objectifs, contraintes, sécurité, performance, plan en 7 étapes).
> Puis lire `SPEC.md` (décisions) et `PROGRES.md` (où on en est).

## Langue et style
- Réponses en français, simples, sans longue introduction, en listes courtes.
- Code commenté en français, simple et lisible : l'utilisateur doit pouvoir le maintenir seul.
- Nom du projet partout : `mirador-stack` (module Go), binaires `mirador-agent`,
  `mirador-server`, `mirador-release`, `mirador-collector` (étape 6, collecteur LAN)
  et `mirador-maj-serveur` (VPS, mise à jour du serveur depuis l'interface, SPEC § 102 ;
  n'ouvre aucun port).
- `mirador-agent` n'ouvre jamais de port. Seul `mirador-collector` écoute, sur le LAN uniquement.
- Licence : GPL-3.0-or-later (`LICENSE`). En-tête `// SPDX-License-Identifier: GPL-3.0-or-later`
  dans chaque fichier Go ; dépendances compatibles GPL-3.0 uniquement.

## Ce que je n'ai pas le droit de faire
- Aucun accès à l'infrastructure de l'utilisateur, et ne jamais essayer.
- Ne rien déployer, installer ni modifier chez lui. J'analyse et je propose, il valide.
- Pour tester sur ses machines : lui écrire les commandes, il colle les sorties
  dans une nouvelle session. Pour mes tests : simulations (serveur local, fichiers d'exemple).
- Jamais de secret (token, clé, URL privée) dans le code, les tests, les logs ou les commits.
- La clé privée de signature n'existe jamais dans le dépôt ni dans mes sessions.
- nyx-stack (`github.com/prohand/nyx-stack`, GPL-3.0) : lecture seule, inspiration
  seulement (architecture, interface, fonctionnalités). Ne jamais copier de code ;
  demander avant de reprendre un passage tel quel. Ce qui est retenu / écarté est
  dans `SPEC.md` § 12.
- gladys-olvid (`github.com/prohand/gladys-olvid`, AGPL-3.0) : référence pour Olvid.
  **L'utilisateur en est l'auteur** : sa logique, ses choix et ses textes peuvent
  être repris librement (réécrits en Go, le code source est en Node.js). Indiquer
  la provenance dans les commentaires (« repris de gladys-olvid »).
  Ce qui en est tiré est dans `SPEC.md` § 10.
- Jamais d'exécution de commande à distance sur les agents (ni shell, ni script, ni
  commande dans la configuration).

## Méthode
- Une branche par étape (ex. `etape-1-cahier-des-charges`), commits clairs,
  pull request. **Jamais de push direct sur `main`.**
- Travailler étape par étape. Chaque étape fonctionne seule et est **validée par
  l'utilisateur avant la suivante**.
- Écrire des tests unitaires et les lancer avant de présenter le résultat.
- Une étape n'est pas finie tant que sa consommation RAM / CPU / I/O n'est pas
  mesurée et reportée dans `PROGRES.md` (comparée aux objectifs, avec solutions si dépassement).
- Chaque choix technique est justifié dans `SPEC.md` par rapport au coût RAM/CPU/disque.
- Chaque étape décrit son modèle de menaces dans `SPEC.md`.
- Questions à l'utilisateur : maximum 5, regroupées.
- Les 7 étapes sont validées (26/11/2026). Depuis, chaque demande est une section
  numérotée de `SPEC.md` (« [À valider] » jusqu'à l'accord de l'utilisateur), une
  entrée dans `PROGRES.md` et une pull request.
- Ne fusionner que si l'utilisateur le demande pour cette pull request, et
  seulement quand tous les tests GitHub sont verts.

## Interface web (`internal/server/console`)
- Une seule feuille de style (`statique/mirador.css`) ; scripts dans `statique/js/`,
  assemblés au démarrage du serveur. Pas de style ni de script dans le HTML (CSP stricte).
- Neuf apparences (Classique, Ardoise, Sobre, Éditorial, Boréal, Terminal, Prune, Encre, Leazone),
  chacune de jour et de nuit : tout changement est vérifié dans les neuf.
  Couleurs par variables CSS, jamais en dur dans une page.
- Titre d'un bloc : toujours une icône devant, `<h2>{{ic "disque"}}{{t "…"}}</h2>` (SPEC § 507).
- Titre de la page : icône posée par le serveur (`icones_pages.go`), ne rien écrire dans le `<h1>` ; la changer dans `iconesPages`. Onglets juste sous le titre,
  toujours à la même place d'une vue à l'autre : une phrase d'explication va dessous. Style des courbes de « Leazone » : `--courbe-bulle` (SPEC § 622).
- Adresse IP publique affichée : `{{avecFiches …}}` (lien vers sa fiche), ou `{{ficheDe …}}` à côté si le clic
  sert déjà. Direct : lien donné par le serveur, `ecrireAdresse` ou `iconeFiche` dans le script (SPEC § 562).
- Nom de machine ou de domaine affiché : `{{nomMachine …}}`, `{{motsMachines …}}` (liste), `{{nomDomaine …}}`, ou `{{ficheMachine …}}` à côté
  si le clic sert déjà ; un nom sans fiche redevient du texte. Page envoyée par `c.afficher`, sinon pas de lien (SPEC § 563).
- Auteur affiché : `{{quiLisible …}}` (« admin », jamais « web:admin ») ; « jusqu'au » est suivi d'une date (`dateS`), pas d'une durée (SPEC § 570).
- Compte « Lecture seule » : champs bloqués et liens fermés tout seuls à l'envoi de la page (`compte_lecture.go`). Nouvelle page `c.admin` en GET ou
  nouvel envoi `c.lecture` / `c.limite` : l'ajouter à ses listes, `TestPagesAdmin` le vérifie (SPEC § 571).
- Erreur montrée dans une page : `{{t .Erreur}}`, jamais `{{.Erreur}}` ; `TestErreursPasseesParLaTraduction` le vérifie (SPEC § 583).
- Formulaire qui remplace une fiche existante : `data-garde` sur `<form>` (modification à deux). Création ou action : le compter dans `sansGarde`,
  `TestFormulairesGardes` le vérifie (SPEC § 572).
- Touche Entrée : le premier bouton d'envoi d'un formulaire à champs est celui qui enregistre ; sinon `{{template "entree-enregistre"}}` juste après `csrf` (`TestEntreeEnregistre`, SPEC § 615).
- Page réunie sous une entrée du menu (Cybersécurité, Logs) : `menuParents` et `onglets-securite` / `onglets-logs`. Service qu'on allume et règle
  (Messagerie, Tunnels, CrowdSec) : interrupteur dans sa page de réglage (`interrupteur-service`), jamais dans Fonctions ni dans la liste (SPEC § 584).
- Chiffres en haut de page : bandeau commun (`kpis` ou `resume-alertes`), voyant par `kpi-ok` / `kpi-attention` / `kpi-erreur`, pastilles au téléphone. Deuxième rangée
  d'onglets : `segment pages-reglages` (texte souligné). Chevron des `<details>` : donné par la feuille de style, ne rien dessiner. Bouton répété sur chaque ligne : seulement là où il y a un problème (SPEC § 593).
  Filtre choisi : entouré, jamais en couleur pleine. « Relire maintenant » : `{{template "texte-relire"}}` dans un bouton `secondaire` (SPEC § 594).
  Octets : Ko, Mo, Go (1024), jamais Kio, Mio, Gio. Liste ou case d'un filtre : `data-envoi-auto`, « Filtrer » en `<noscript>` (SPEC § 595).
- Détail trop large pour une case : `<tr data-suite>` d'une seule case juste sous sa ligne, il la suit au tri et au filtre (SPEC § 626).
- Fiche d'un élément : chemin en haut donné par `filAriane` (`navigation.go`), jamais écrit dans la page ; son nom en titre (SPEC § 597).
- Élément inconnu : `c.introuvable` (page avec le menu et un retour), jamais `http.NotFound`. Export CSV : `csvTableur` (« ; », accents, titres traduits).
  `TestExportsTableur` vérifie les deux (SPEC § 573).
- Champ `data-envoi-frappe` : marquer `data-zone-recherche="nom"` ce qui dépend de la recherche, présent même vide (`TestZonesDeRecherche`).
  Filtres au milieu d'une page : `data-garder-place` sur leur bloc. `form.submit()` dans un script : `attentePage.partir()` avant (SPEC § 574).
- Échange de clés : ne jamais fixer `CurvePreferences` ni `KeyExchanges`, Go choisit le post-quantique. Nouvelle connexion de l'agent : `envoi.TransportServeur` (`TestRienNeRetireLePostQuantique`, SPEC § 575).
- Contraste : 4,5:1 pour les textes, 3:1 pour le bord des champs.
- Largeurs : téléphone jusqu'à 640 px (tableaux en cartes), tablette de 641 à
  1199 px (tableaux resserrés). Vérifier 390, 768, 1024 et 1400 px : aucune page
  ne déborde, la colonne d'état reste visible.
- Vérifier aussi l'impression (toujours en couleurs de jour), le clavier et le
  contraste élevé de Windows.
- Bloc qui suit les alertes, sondes, machines, conteneurs, événements ou CrowdSec : `data-vivant="alertes machines"` avec un `id` (aussi : `taches`, `tunnels`, `domaines`),
  il se met à jour seul au moment du changement (SPEC § 524). Rien ne doit bouger pendant une saisie.
- Textes : `{{t "…"}}` en français, avec la traduction dans `internal/i18n/en/*.json` : un fichier par sujet, `commun.json` si le
  texte sert à plusieurs, jamais un fichier par demande (SPEC § 586).
  « : » après un texte s'écrit `{{t " : "}}`.
- Un texte de page : 200 caractères au plus, le reste dans un volet « En savoir plus » (`aide-suite`). Mots : jeton, exporteur, mail,
  silence ; « supprimer » pour de bon, « retirer » d'une liste, « effacer » un filtre. Jamais de « SPEC § » à l'écran.
  « Mirador » avec sa majuscule pour le produit ; minuscules pour ce qui est technique (SPEC § 551).
  Actions d'une ligne : une seule visible au plus, le reste dans « ⋯ » (`menu-action menu-carte`) ; blocs repliés des alertes : `volet-alertes` ;
  ce qui se touche au téléphone : 24 px de haut au moins (SPEC § 536).
  Le test `TestTextesDesPages` le vérifie (SPEC § 535). « token refusé », réponse du serveur aux agents, ne change pas.
- Serveur de démonstration pour regarder l'interface (données inventées) :
  `DEMO_INTERFACE=127.0.0.1:18080 DEMO_DUREE=1h DEMO_TRAFIC_WEB=1 DEMO_SECRET=/tmp/secret go test ./internal/server/ -run 'TestDemoInterface$' -count=1 -timeout 2h`.
  Le relancer après un changement de page ou de script.
- Firefox et Safari : essayés par la CI (tâche « navigateurs », `.github/navigateurs/essai.js`, SPEC § 528).
  Une nouvelle page principale s'ajoute à sa liste `PAGES`. Le même essai suit les liens et passe axe-core (`controles.js`, SPEC § 561).

## Fichiers à tenir à jour à la racine
- `CLAUDE.md` : ces règles (ce fichier).
- `SPEC.md` : cahier des charges et décisions prises.
- `PROGRES.md` : état d'avancement, mesures, prochaine étape.
- `docs/archives/` : anciennes parties des deux (SPEC § 16 à 550), mot pour mot, avec la liste des titres.
  Y chercher avant de changer une fonction ancienne ; ne pas les modifier.
