# Parties de mirador.js (SPEC § 213)

Le script de l'interface est rangé ici, **un fichier par sujet**. Au
démarrage, le serveur les recolle dans l'ordre de leur numéro et les sert
sous un seul nom : `/static/mirador.js` (une requête, gardée en cache).

## Règles

- **L'ordre compte** : les parties s'exécutent l'une après l'autre, comme
  avant le découpage. `44-double-submit.js` doit rester la dernière (son
  écouteur « submit » passe après tous les autres).
- **Fonctions partagées** (définies une fois, utilisables partout après) :
  - `T`, `mettre`, `dureeTexte`, `dureePrecise`, `delaiFetch`, `ecrireAdresse`, `iconeFiche`, `versConnexion`, `copieFaite`, `echapLibre`, `fermerMenus`, `MENUS_OUVERTS`,
    `etatDetails`, `remettreDetails`, `saisieEnCours` : `01-base.js` ;
  - `miradorMenuTri` : `05-overview.js` ;
  - `filtreRequete`, `resumeRequetes`, `viserLigne` : `43-web-traffic-summary.js` (simples fonctions : utilisables aussi par `32-web-traffic-requests.js`, placé avant) ;
  - `saisieForm` (lire, remplir et reconnaître un formulaire, savoir si le serveur répond) : `37-refused-form.js` et `38-server-away.js` ;
  - `noterPlace` : `41-keep-place.js` ; `attentePage` : `42-waiting-bar.js` (à appeler avant un `form.submit()` fait par un script).
- Chaque partie commence par l'en-tête de licence et une ligne
  `// ===== js/NN-name.js : …` : dans les outils du navigateur, chercher
  cette ligne dans `mirador.js` pour savoir de quel fichier vient le code.
- Nouvelle partie : prendre le numéro qui la place au bon endroit (on peut
  renuméroter, rien d'autre ne dépend des noms).
- Mode strict : la ligne `"use strict";` en haut de `01-base.js` vaut pour tout.
- Tests : `go test ./internal/server/console -run TestScriptMiradorParties`
  vérifie l'ordre, les en-têtes et la syntaxe (avec `node --check` s'il
  est installé).
