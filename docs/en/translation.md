# Translation (French / English)

Mirador's interface comes in French and in English. This page is for people who change the code or the texts: it
explains how to write a text that can be translated, how to check it, and which words to use.

## Who chooses the language

There are two separate settings, one for the screen and one for the messages Mirador sends.

- **The interface**: everyone picks their own language in “My account › Language”. By default, Mirador uses the
  browser's language: English if the browser prefers it to French, French otherwise. The login page also has an
  “English / Français” link, and remembers the choice in a `mirador_langue` cookie.
- **The messages it sends** (Telegram, email, ntfy…), the weekly summary and the public status page follow “Settings ›
  Interface › Message language”. This is French by default.

The **server log** always stays in French, because CrowdSec looks for the phrase “console : échec de connexion” in it.

<a id="principle"></a>
## How it works

The French text is written as it is in the templates and in the code, and it is the **key** used to find its
translation. The English catalog is in `internal/i18n/en/*.json`, in the form `{"texte français": "English text"}`. A
text that has no translation is shown in French, so a page is never empty.

There is one file per subject: `alertes.json`, `machines.json`, `messagerie.json`… A text used in several places goes in
`commun.json`. Each text is written in one file only, except those of the scripts (`js.json`).

## Writing a text

How you write it depends on where it is:

| Where | How |
|---|---|
| Template, fixed text | `{{t "Enregistrer"}}` |
| Template, with values | `{{tf "%d machine(s) muette(s)" .N}}`, the plural is handled for you |
| Template, plural only | `{{.N}} {{accord .N "alerte(s)"}}`, with the key `"alerte(s)"` in the catalog |
| Template, text coming from the code | `{{t .Titre}}`, translated if the sentence is in the catalog |
| Template, attribute | `title="{{t "Supprimer"}}"`, `placeholder="{{t "Chercher"}}"` |
| Go code of the interface | `q.T("texte")`, `q.Tf("%d règle(s)", n)` |
| Feedback or error message | Nothing to do in the code: `c.retour`, `c.flash` and errors go through `i18n.Message`. The sentence, or its pattern with `%d`, `%s`, `%q`, only needs to be in the catalog |
| Go code without a request | `i18n.T(l, "texte")`, `i18n.Tf(l, …)`, with the language passed as a parameter |
| Formatted value | `q.V(depuis(ms))` in Go. In templates, `depuisMs`, `duree`, `taille`, `nombre`… already write the English way |
| Script (`statique/*.js`) | `T("texte")`, with the translation in `internal/i18n/en/js.json` |

For plurals, write `(s)`, `(es)` or `(x)` in the French key and in the translation: `"%d adresse(s)"` →
`"%d address(es)"`. In English, zero is plural ("0 machines").

When a pattern has several values, English can put them in a different order: `"%s : %d adresse(s) sur %s"` →
`"%[3]s: %[2]d address(es) of %[1]s"`.

## What is not translated

Anything that comes from users or machines stays as it is: machine names, rules and notes written by the user, log
lines, metric and label names.

The same goes for what only the code uses: audit codes (`reglages_ipam`), names of form fields and URL parameters, CSS
classes, values in the database, server log messages (`slog`).

## Checks

Run these tests after you change a text:
`go test ./internal/server/console/ -run 'TestGabaritsSansTexteNonTraduit|TestClesTraduites'`. They check three
things:

- No visible text in a template is written without `{{t}}`.
- Every key in use has its translation, wherever it comes from: templates, `q.T`, `i18n.T`, feedback messages, errors,
  or `T()` in scripts.
- The same sentence isn't translated in two different ways.

If a line of Go contains a text that is never shown, such as an internal error, add the comment `// i18n:non` to it.

To look for leftover French across the whole site, run
`I18N_RESTE=1 go test -run TestResteDuFrancais -v ./internal/server/console/`. This test displays the pages in English
with demo data, and lists the fragments that look like French.

## Good to know

- A given French text can have only **one** translation. “Tableau” becomes “Table”, for example. If a word has two
  meanings, write two different French sentences. The dashboard entry in the search menu has its own key for this
  reason, in `statique/js/06-go-to.js`.
- `{{t}}`, `{{tf}}` and `{{accord}}` return a text that is ready for the page. Only `&`, `<` and `>` are escaped, and
  the apostrophe stays as it is. So a template function that expects a string and receives `(t "…")` must go through
  `texteBrut`.
- `{{t "texte fixe"}}` is replaced by its translation as soon as the templates are read, by `preTraduire`. The output
  is the same and it uses less memory.
- `{{message .X}}` and `{{valeur .X}}` work like `t` and like formatting, but return a plain string. They change
  nothing in French.
- A sentence with values is translated through its pattern (`"%s : %d"`). If several patterns match, the one with the
  most fixed text wins. So avoid patterns that are too vague, such as `"%s %s"`.

<a id="glossary-to-keep-the-same-words-everywhere"></a>
## Glossary

Use these words everywhere, so that one thing always has the same name.

| French | English |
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

In English, keep sentences short. Capitalize only the first word ("Scheduled tasks"), put no space before ":", and use
straight quotes " ".
