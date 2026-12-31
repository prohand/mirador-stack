# Traduction (français / anglais)

L'interface de Mirador existe en français et en anglais. Cette page s'adresse à ceux qui modifient le code ou les
textes : elle explique comment écrire un texte traduisible, comment vérifier qu'il l'est, et quels mots employer.

## Qui choisit la langue

Il y a deux réglages séparés, un pour l'écran et un pour les messages envoyés.

- **L'interface** : chacun choisit sa langue dans « Mon compte › Langue ». Par défaut, Mirador prend celle du
  navigateur : l'anglais si le navigateur le préfère au français, le français sinon. La page de connexion a aussi un
  lien « English / Français », dont le choix est gardé dans un cookie `mirador_langue`.
- **Les messages envoyés** (Telegram, mail, ntfy…), le résumé de la semaine et la page de statut publique suivent
  « Réglages › Interface › Langue des messages ». C'est le français par défaut.

Le **journal du serveur** reste toujours en français, parce que CrowdSec y cherche la phrase « console : échec de
connexion ».

## Principe

Le texte français est écrit tel quel dans les gabarits et dans le code, et il sert de **clé** pour trouver sa
traduction. Le catalogue anglais est dans `internal/i18n/en/*.json`, sous la forme
`{"texte français": "English text"}`. Un texte qui n'a pas de traduction s'affiche en français : la page n'est jamais
vide.

Il y a un fichier par sujet : `alertes.json`, `machines.json`, `messagerie.json`… Un texte utilisé à plusieurs endroits va
dans `commun.json`. Chaque texte n'est écrit que dans un seul fichier, sauf ceux des scripts (`js.json`).

## Écrire un texte

La façon d'écrire dépend de l'endroit :

| Où | Comment |
|---|---|
| Gabarit, texte fixe | `{{t "Enregistrer"}}` |
| Gabarit, avec des valeurs | `{{tf "%d machine(s) muette(s)" .N}}`, accordé tout seul |
| Gabarit, accord seul | `{{.N}} {{accord .N "alerte(s)"}}`, avec la clé `"alerte(s)"` au catalogue |
| Gabarit, texte venu du code | `{{t .Titre}}`, traduit si la phrase est au catalogue |
| Gabarit, attribut | `title="{{t "Supprimer"}}"`, `placeholder="{{t "Chercher"}}"` |
| Code Go de l'interface | `q.T("texte")`, `q.Tf("%d règle(s)", n)` |
| Message de retour ou d'erreur | Rien à faire dans le code : `c.retour`, `c.flash` et les erreurs passent par `i18n.Message`. Il suffit que la phrase, ou son modèle avec `%d`, `%s`, `%q`, soit au catalogue |
| Code Go sans requête | `i18n.T(l, "texte")`, `i18n.Tf(l, …)`, avec la langue passée en paramètre |
| Valeur mise en forme | `q.V(depuis(ms))` en Go. Dans les gabarits, `depuisMs`, `duree`, `taille`, `nombre`… écrivent déjà à l'anglaise |
| Script (`statique/*.js`) | `T("texte")`, avec la traduction dans `internal/i18n/en/js.json` |

Pour les accords, écrivez `(s)`, `(es)` ou `(x)` dans la clé française comme dans la traduction : `"%d adresse(s)"` →
`"%d address(es)"`. En anglais, zéro est au pluriel (« 0 machines »).

Quand un modèle contient plusieurs valeurs, l'anglais peut les mettre dans un autre ordre :
`"%s : %d adresse(s) sur %s"` → `"%[3]s: %[2]d address(es) of %[1]s"`.

## Ce qui ne se traduit pas

Tout ce qui vient des utilisateurs ou des machines reste tel quel : noms des machines, règles et notes écrites par
l'utilisateur, lignes de logs, noms de métriques et d'étiquettes.

C'est pareil pour ce qui ne sert qu'au code : codes d'audit (`reglages_ipam`), noms des champs de formulaire et des
paramètres d'adresse, classes CSS, valeurs en base, messages du journal du serveur (`slog`).

## Vérifications

Lancez ces tests après avoir touché à un texte :
`go test ./internal/server/console/ -run 'TestGabaritsSansTexteNonTraduit|TestClesTraduites'`. Ils contrôlent trois
choses :

- Aucun texte visible d'un gabarit n'est écrit sans `{{t}}`.
- Chaque clé utilisée a sa traduction, qu'elle vienne des gabarits, de `q.T`, de `i18n.T`, des messages de retour, des
  erreurs ou des `T()` des scripts.
- Une même phrase n'est pas traduite de deux façons différentes.

Si une ligne de Go contient un texte qui n'est jamais montré, une erreur interne par exemple, ajoutez-lui le
commentaire `// i18n:non`.

Pour chercher ce qui reste en français sur tout le site, lancez
`I18N_RESTE=1 go test -run TestResteDuFrancais -v ./internal/server/console/`. Ce test affiche les pages en anglais
avec des données de démonstration, et liste les morceaux qui ressemblent à du français.

## Bon à savoir

- Un même texte français ne peut avoir qu'**une** traduction. « Tableau » donne « Table », par exemple. Si un mot a
  deux sens, écrivez deux phrases françaises différentes. Le tableau de bord du menu de recherche a ainsi sa propre
  clé, dans `statique/js/06-go-to.js`.
- `{{t}}`, `{{tf}}` et `{{accord}}` rendent un texte prêt pour la page. Seuls `&`, `<` et `>` sont échappés,
  l'apostrophe reste telle quelle. Une fonction de gabarit qui attend une chaîne et reçoit `(t "…")` doit donc passer
  par `texteBrut`.
- `{{t "texte fixe"}}` est remplacé par sa traduction dès la lecture des gabarits, par `preTraduire`. Le rendu est le
  même et prend moins de mémoire.
- `{{message .X}}` et `{{valeur .X}}` font comme `t` et comme la mise en forme, mais rendent une simple chaîne. En
  français, elles ne changent rien.
- Une phrase avec des valeurs se traduit par son modèle (`"%s : %d"`). Si plusieurs modèles conviennent, celui qui a
  le plus de texte fixe l'emporte. Évitez donc les modèles trop vagues comme `"%s %s"`.

<a id="lexique-pour-garder-les-mêmes-mots-partout"></a>
## Lexique

Employez ces mots partout, pour qu'une même chose porte toujours le même nom.

| Français | Anglais |
|---|---|
| Parc | Fleet |
| Machine | Machine |
| Agent / collecteur | Agent / collector |
| Sonde | Probe |
| Alerte / règle | Alert / rule |
| Gravité : critique, avertissement, info | Severity: critical, warning, info |
| Silence / sourdine | Silence / mute |
| Maintenance | Maintenance |
| Acquitter | Acknowledge |
| À regarder | Needs attention |
| Tableau (de bord) / panneau | Dashboard / panel |
| Modèle | Template |
| Élément | Item |
| Tâche planifiée | Scheduled task |
| Réglages | Settings |
| Mon compte | My account |
| Vue d'ensemble | Overview |
| Santé de mirador | mirador health |
| Journal d'audit | Audit log |
| Sauvegarde | Backup |
| Conservation (des données) | (Data) retention |
| Mise à jour | Update |
| Flux bloqués | Blocked flows |
| Bande passante | Bandwidth |
| Coupure | Outage |
| Disponibilité | Uptime |
| Envoi (d'un message) | Delivery |
| En attente (d'approbation) | Pending (approval) |
| Approuver | Approve |
| Jeton | Token |
| Mode administration | Admin mode |
| Mode ombre | Shadow mode |
| Écran mural | Wall display |
| Site / groupe / étiquette | Site / group / label |
| Sous-réseau | Subnet |
| Codes de secours | Recovery codes |
| Double authentification (2FA) | Two-factor authentication (2FA) |
| Muette (machine) | Silent |
| En ligne / hors ligne | Online / offline |
| Enregistrer / Annuler / Supprimer / Modifier / Ajouter | Save / Cancel / Delete / Edit / Add |

En anglais, faites des phrases courtes. Mettez une majuscule au premier mot seulement (« Scheduled tasks »), pas
d'espace avant « : », et des guillemets droits " ".
