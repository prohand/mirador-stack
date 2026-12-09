# Translation (French / English)

Interface in French and in English (request of 8 Dec, SPEC § 159).

## Who chooses the language

- **Interface**: each account, in "My account › Language". By default,
  the browser's language (English if the browser prefers English to
  French), otherwise French. The login page has an
  "English / Français" link (kept in a `mirador_langue` cookie).
- **Sent messages** (Telegram, e-mails, ntfy…), weekly summary and public
  status page: a separate setting, "Settings › Interface › Message
  language" (French by default).
- The **server logs** stay in French: CrowdSec reads
  "console : échec de connexion".

## Principle

The French text stays written as it is in the templates and the code: it
is used as the **key**. The English catalog is in
`internal/i18n/en/*.json` (`{"texte français": "English text"}`). A text
without a translation stays in French (never an empty page).

## Writing a text

| Where | How |
|---|---|
| Template, fixed text | `{{t "Enregistrer"}}` |
| Template, with values | `{{tf "%d machine(s) muette(s)" .N}}` (agreement handled automatically) |
| Template, agreement only | `{{.N}} {{accord .N "alerte(s)"}}` (the key `"alerte(s)"` is in the catalog) |
| Template, text coming from the code | `{{t .Titre}}` (translated if the sentence is in the catalog) |
| Template, attribute | `title="{{t "Supprimer"}}"`, `placeholder="{{t "Chercher"}}"` |
| Go code of the interface | `q.T("texte")`, `q.Tf("%d règle(s)", n)` |
| Feedback / error message | nothing to do: `c.retour`, `c.flash` and errors go through `i18n.Message`; the sentence (or its pattern with `%d`, `%s`, `%q`) only needs to be in the catalog |
| Go code without a request | `i18n.T(l, "texte")`, `i18n.Tf(l, …)` with the language passed as a parameter |
| Formatted value | `q.V(depuis(ms))` in Go; in templates, `depuisMs`, `duree`, `taille`, `nombre`… already write the English way |
| Script (`statique/*.js`) | `T("texte")`, translation in `internal/i18n/en/js.json` |

Agreement: `(s)`, `(es)`, `(x)` in the French key as in the English
translation (`"%d adresse(s)"` → `"%d address(es)"`). In English, the
plural starts at 0 ("0 machines").

A pattern with several values can change their order in English:
`"%s : %d adresse(s) sur %s"` → `"%[3]s: %[2]d address(es) of %[1]s"`.

## What is not translated

Names of machines, rules written by the user, notes, log lines, metric
and label names, audit codes (`reglages_ipam`), names of form fields and
URL parameters, CSS classes, values in the database, server log messages
(`slog`).

## Checks

`go test ./internal/server/console/ -run 'TestGabaritsSansTexteNonTraduit|TestClesTraduites'`:
- no visible text in a template without `{{t}}`;
- each key used (templates, `q.T`, `i18n.T`, feedback messages, errors,
  `T()` in scripts) has its translation;
- the same sentence translated in two different ways is refused.

A Go line whose text is never shown (internal error) can carry the
comment `// i18n:non`.

Diagnostic of the whole site in English (demo data, list of fragments
that look like French):
`I18N_RESTE=1 go test -run TestResteDuFrancais -v ./internal/server/console/`.

## Good to know

- A French word can have only **one** translation ("Tableau" =
  "Table"; the dashboard in the search menu has its own key in
  `mirador.js`). For two meanings, write two different French sentences.
- `{{t}}`, `{{tf}}`, `{{accord}}` return a text ready for the page (only
  `&`, `<`, `>` escaped): the apostrophe stays as it is, as before.
  A template function that expects a string and receives `(t "…")` must
  go through `texteBrut`.
- `{{t "texte fixe"}}` is replaced by its translation when the templates
  are read (`preTraduire`): same output, less memory.
- `{{message .X}}` / `{{valeur .X}}`: like `t` / formatting, but return a
  plain string (nothing changes in French).
- A sentence with values is translated by pattern (`"%s : %d"`): the
  pattern with the most fixed text wins. Avoid patterns that are too
  vague (`"%s %s"`).

## Glossary (to keep the same words everywhere)

| French | English |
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

English style: short sentences, capital letter on the first word only
("Scheduled tasks"), no space before ":", straight quotes " ".
