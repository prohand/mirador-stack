// SPDX-License-Identifier: GPL-3.0-or-later

// Package i18n : interface en français et en anglais (demande du 08/12,
// SPEC § 159).
//
// Principe : le texte français reste écrit tel quel dans les gabarits et le
// code (lisible, maintenu par l'utilisateur) ; il sert de clé. Le catalogue
// anglais (fichiers en/*.json, embarqués) donne la traduction. Un texte sans
// traduction reste en français (jamais de page vide) et un test liste les
// manquants.
//
// Coût : le catalogue n'est lu qu'au premier besoin de l'anglais (rien en
// mémoire tant que tout le monde est en français) ; une traduction = une
// lecture de table.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"sync"
)

// Langue : « fr » ou « en ».
type Langue string

const (
	FR Langue = "fr"
	EN Langue = "en"
)

// Langues : langues proposées, dans l'ordre des menus.
var Langues = []Langue{FR, EN}

// Nom : nom de la langue dans sa propre langue (sélecteur).
func (l Langue) Nom() string {
	if l == EN {
		return "English"
	}
	return "Français"
}

// Valide : langue connue.
func Valide(s string) bool { return s == string(FR) || s == string(EN) }

// Lire : langue d'un texte enregistré (« » ou inconnu : français).
func Lire(s string) Langue {
	if s == string(EN) {
		return EN
	}
	return FR
}

//go:embed en/*.json
var fichiers embed.FS

var (
	charger sync.Once
	anglais map[string]string
	erreur  error
)

// catalogue : traductions anglaises (lues une fois).
func catalogue() map[string]string {
	charger.Do(func() { anglais, erreur = lireCatalogue(fichiers) })
	return anglais
}

// lireCatalogue : fusion des fichiers en/*.json. Une même clé traduite de
// deux façons différentes est refusée (le test le signale).
func lireCatalogue(f fs.FS) (map[string]string, error) {
	m := map[string]string{}
	noms, err := fs.Glob(f, "en/*.json")
	if err != nil {
		return m, err
	}
	sort.Strings(noms)
	var conflits []string
	for _, nom := range noms {
		b, err := fs.ReadFile(f, nom)
		if err != nil {
			return m, err
		}
		var lot map[string]string
		if err := json.Unmarshal(b, &lot); err != nil {
			return m, fmt.Errorf("%s : %w", nom, err)
		}
		for k, v := range lot {
			if ancien, ok := m[k]; ok && ancien != v {
				conflits = append(conflits, fmt.Sprintf("%s : %q traduit %q et %q", nom, k, ancien, v))
				continue
			}
			m[k] = v
		}
	}
	if len(conflits) > 0 {
		return m, fmt.Errorf("traductions en double : %s", strings.Join(conflits, " ; "))
	}
	return m, nil
}

// Erreur : problème de lecture du catalogue (pour les tests).
func Erreur() error {
	catalogue()
	return erreur
}

// T : texte dans la langue demandée (le français tel quel ; sans
// traduction, le français).
func T(l Langue, s string) string {
	if l != EN || s == "" {
		return s
	}
	if v, ok := catalogue()[s]; ok {
		return v
	}
	return s
}

// Tf : comme T, puis fmt.Sprintf avec les valeurs (le format traduit
// garde les mêmes %d, %s… dans le même ordre).
func Tf(l Langue, format string, args ...any) string {
	return fmt.Sprintf(T(l, format), args...)
}

// Connu : le texte a une traduction anglaise (tests).
func Connu(s string) bool {
	_, ok := catalogue()[s]
	return ok
}

// Cles : toutes les clés du catalogue (tests).
func Cles() []string {
	c := catalogue()
	out := make([]string, 0, len(c))
	for k := range c {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// DuNavigateur : langue choisie d'après l'en-tête Accept-Language (la
// première des deux langues citée). Une autre langue seulement (de, es…) :
// anglais, compris par le plus grand nombre (demande du 08/12 : application
// pour tous les environnements, SPEC § 167). En-tête absent (scripts,
// tests ; un navigateur l'envoie toujours) : français, comme avant.
func DuNavigateur(accept string) Langue {
	for _, morceau := range strings.Split(accept, ",") {
		code := strings.ToLower(strings.TrimSpace(strings.SplitN(morceau, ";", 2)[0]))
		switch {
		case code == "fr" || strings.HasPrefix(code, "fr-"):
			return FR
		case code == "en" || strings.HasPrefix(code, "en-"):
			return EN
		}
	}
	if strings.TrimSpace(accept) == "" {
		return FR
	}
	return EN
}

// Pluriel : « (s) », « (es) », « (x) » d'un texte selon n. Français : le
// pluriel commence à 2 ; anglais : tout sauf 1 (0 machines).
func Pluriel(l Langue, n float64, texte string) string {
	pl := n >= 2
	if l == EN {
		pl = n != 1
	}
	if !strings.Contains(texte, "(") {
		return texte
	}
	for _, m := range []string{"(s)", "(es)", "(x)"} {
		if pl {
			texte = strings.ReplaceAll(texte, m, m[1:len(m)-1])
		} else {
			texte = strings.ReplaceAll(texte, m, "")
		}
	}
	return texte
}

// ScriptJS : textes des scripts de la page (mirador.js, graphes.js…) en
// anglais, tirés de en/js.json seulement (pas tout le catalogue) :
// « window.MIRADOR_EN = {…} ». Chargé par la page avant les autres scripts
// quand l'interface est en anglais ; les scripts appellent T("…").
func ScriptJS() []byte {
	b, err := fichiers.ReadFile("en/js.json")
	if err != nil || len(strings.TrimSpace(string(b))) == 0 {
		b = []byte("{}")
	}
	return append(append([]byte("window.MIRADOR_EN = "), b...), ";\n"...)
}
