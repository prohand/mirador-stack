# Traduction (français / anglais)

Interface en français et en anglais (demande du 08/12, SPEC § 159).

## Qui choisit la langue

- **Interface** : chaque compte, dans « Mon compte › Langue ». Par défaut,
  la langue du navigateur (anglais si le navigateur préfère l'anglais au
  français), sinon le français. La page de connexion a un lien
  « English / Français » (gardé dans un cookie `mirador_langue`).
- **Messages envoyés** (Telegram, e-mails, ntfy…), résumé de la semaine et
  page de statut publique : un réglage à part, « Réglages › Interface ›
  Langue des messages » (français par défaut).
- Les **journaux du serveur** (logs) restent en français : CrowdSec lit
  « console : échec de connexion ».

## Principe

Le texte français reste écrit tel quel dans les gabarits et le code : il
sert de **clé**. Le catalogue anglais est dans `internal/i18n/en/*.json`
(`{"texte français": "English text"}`). Un texte sans traduction reste en
français (jamais de page vide).

## Écrire un texte

| Où | Comment |
|---|---|
| Gabarit, texte fixe | `{{t "Enregistrer"}}` |
| Gabarit, avec des valeurs | `{{tf "%d machine(s) muette(s)" .N}}` (accordé tout seul) |
| Gabarit, accord seul | `{{.N}} {{accord .N "alerte(s)"}}` (la clé `"alerte(s)"` est au catalogue) |
| Gabarit, texte venu du code | `{{t .Titre}}` (traduit si la phrase est au catalogue) |
| Gabarit, attribut | `title="{{t "Supprimer"}}"`, `placeholder="{{t "Chercher"}}"` |
| Code Go de l'interface | `q.T("texte")`, `q.Tf("%d règle(s)", n)` |
| Message de retour / erreur | rien à faire : `c.retour`, `c.flash` et les erreurs passent par `i18n.Message` ; il suffit que la phrase (ou son modèle avec `%d`, `%s`, `%q`) soit au catalogue |
| Code Go sans requête | `i18n.T(l, "texte")`, `i18n.Tf(l, …)` avec la langue passée en paramètre |
| Valeur mise en forme | `q.V(depuis(ms))` en Go ; dans les gabarits, `depuisMs`, `duree`, `taille`, `nombre`… écrivent déjà à l'anglaise |
| Script (`statique/*.js`) | `T("texte")`, traduction dans `internal/i18n/en/js.json` |

Les accords : `(s)`, `(es)`, `(x)` dans la clé française comme dans la
traduction anglaise (`"%d adresse(s)"` → `"%d address(es)"`). En anglais,
le pluriel commence à 0 (« 0 machines »).

Un modèle avec plusieurs valeurs peut changer leur ordre en anglais :
`"%s : %d adresse(s) sur %s"` → `"%[3]s: %[2]d address(es) of %[1]s"`.

## Ce qui ne se traduit pas

Noms des machines, des règles écrites par l'utilisateur, notes, lignes de
logs, noms de métriques et d'étiquettes, codes d'audit (`reglages_ipam`),
noms des champs de formulaire et des paramètres d'adresse, classes CSS,
valeurs en base, messages des journaux du serveur (`slog`).

## Vérifications

`go test ./internal/server/console/ -run 'TestGabaritsSansTexteNonTraduit|TestClesTraduites'` :
- aucun texte visible d'un gabarit sans `{{t}}` ;
- chaque clé utilisée (gabarits, `q.T`, `i18n.T`, messages de retour,
  erreurs, `T()` des scripts) a sa traduction ;
- une même phrase traduite de deux façons différentes est refusée.

Une ligne de Go dont le texte n'est jamais montré (erreur interne) peut
porter le commentaire `// i18n:non`.

Diagnostic de tout le site en anglais (données de démonstration, liste des
morceaux qui ressemblent à du français) :
`I18N_RESTE=1 go test -run TestResteDuFrancais -v ./internal/server/console/`.

## Bon à savoir

- Un mot français peut n'avoir qu'**une** traduction (« Tableau » =
  « Table » ; le tableau de bord du menu de recherche a sa clé à part
  dans `statique/js/06-aller-a.js`). Pour deux sens, écrire deux phrases
  françaises différentes.
- `{{t}}`, `{{tf}}`, `{{accord}}` rendent un texte prêt pour la page (seuls
  `&`, `<`, `>` échappés) : l'apostrophe reste telle quelle, comme avant.
  Une fonction de gabarit qui attend une chaîne et reçoit `(t "…")` doit
  passer par `texteBrut`.
- `{{t "texte fixe"}}` est remplacé par sa traduction à la lecture des
  gabarits (`preTraduire`) : même rendu, moins de mémoire.
- `{{message .X}}` / `{{valeur .X}}` : comme `t` / la mise en forme, mais
  rendent une simple chaîne (rien ne change en français).
- Une phrase avec des valeurs se traduit par modèle (`"%s : %d"`) : le
  modèle qui a le plus de texte fixe gagne. Éviter les modèles trop
  vagues (`"%s %s"`).

## Lexique (pour garder les mêmes mots partout)

| Français | Anglais |
|---|---|
| parc | fleet |
| machine | machine |
| agent / collecteur | agent / collector |
| sonde | probe |
| alerte / règle | alert / rule |
| gravité : critique, avertissement, info | severity: critical, warning, info |
| silence / sourdine | silence / mute |
| maintenance | maintenance |
| acquitter | acknowledge |
| à regarder | needs attention |
| tableau (de bord) / panneau | dashboard / panel |
| modèle | template |
| élément | item |
| tâche planifiée | scheduled task |
| réglages | settings |
| Mon compte | My account |
| Vue d'ensemble | Overview |
| Santé de mirador | mirador health |
| journal d'audit | audit log |
| sauvegarde | backup |
| conservation (des données) | (data) retention |
| mise à jour | update |
| flux bloqués | blocked flows |
| bande passante | bandwidth |
| coupure | outage |
| disponibilité | uptime |
| envoi (d'un message) | delivery |
| en attente (d'approbation) | pending (approval) |
| approuver | approve |
| jeton | token |
| mode administration | admin mode |
| mode ombre | shadow mode |
| écran mural | wall display |
| site / groupe / étiquette | site / group / label |
| sous-réseau | subnet |
| codes de secours | recovery codes |
| double authentification (2FA) | two-factor authentication (2FA) |
| muette (machine) | silent |
| en ligne / hors ligne | online / offline |
| Enregistrer / Annuler / Supprimer / Modifier / Ajouter | Save / Cancel / Delete / Edit / Add |

Style anglais : phrases courtes, majuscule au premier mot seulement
(« Scheduled tasks »), pas d'espace avant « : », guillemets droits " ".
