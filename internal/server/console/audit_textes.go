// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/modeles"
	"mirador-stack/internal/server/notif"
)

// Journal d'audit en clair, suite (SPEC § 566) : ce qui était enregistré en
// une ligne de texte (maintenances, silences, dépendances, tâches,
// étiquettes) est découpé en champs, et une liste (sondes, applications) dit
// quels éléments ont changé au lieu de leur nombre. L'affichage seulement :
// la base et l'export CSV gardent ce qui a été enregistré.

// champLu : un champ lu dans un texte d'audit, déjà dans la langue.
type champLu struct{ Cle, Valeur string }

// changementsAudit : ce qui a changé, prêt à afficher.
func changementsAudit(l i18n.Langue, x ligneAudit) []changement {
	if x.Avant == masqueAudit || x.Apres == masqueAudit {
		return clesChangees(x.Avant, x.Apres)
	}
	x.Avant, x.Apres = notesLisibles(x.Avant), notesLisibles(x.Apres)
	if ch, ok := listesChangees(l, x.Avant, x.Apres); ok {
		return ch
	}
	if ch, ok := champsChanges(l, x); ok {
		return ch
	}
	var out []changement
	for _, ch := range clesChangees(x.Avant, x.Apres, champsTus(x)...) {
		ch.Avant, ch.Apres = valeurChampL(l, ch.Cle, ch.Avant), valeurChampL(l, ch.Cle, ch.Apres)
		ch.Cle = champAuditL(l, ch.Cle)
		out = append(out, ch)
	}
	return out
}

// champsChanges : textes découpés, puis comparés champ par champ. ok = false :
// un des deux textes n'est pas d'une forme connue.
func champsChanges(l i18n.Langue, x ligneAudit) ([]changement, bool) {
	var a, b []champLu
	okA, okB := true, true
	if x.Avant != "" {
		a, okA = lireTexteAudit(l, x.Action, x.Avant)
	}
	if x.Apres != "" {
		b, okB = lireTexteAudit(l, x.Action, x.Apres)
	}
	if !okA || !okB || x.Avant+x.Apres == "" {
		return nil, false
	}
	valeur := func(l []champLu, cle string) string {
		for _, c := range l {
			if c.Cle == cle {
				return c.Valeur
			}
		}
		return ""
	}
	var out []changement
	for _, c := range b {
		if v := valeur(a, c.Cle); v != c.Valeur {
			out = append(out, changement{Cle: c.Cle, Avant: couperAudit(v, 200), Apres: couperAudit(c.Valeur, 200)})
		}
	}
	for _, c := range a {
		if c.Valeur != "" && !slices.ContainsFunc(b, func(y champLu) bool { return y.Cle == c.Cle }) {
			out = append(out, changement{Cle: c.Cle, Avant: couperAudit(c.Valeur, 200)})
		}
	}
	return out, true
}

var (
	reFenetreAudit = regexp.MustCompile(`(?s)^(.*?) du (\d{4}-\d\d-\d\dT[\d:]+Z) au (\d{4}-\d\d-\d\dT[\d:]+Z) ?:? ?(.*)$`)
	reEcheances    = regexp.MustCompile(`^garantie (\S+), support (\S+)$`)
	// reEgales : textes « nom=… période=… » (tâches), « site=… env=… » (machines),
	// « role=… » (comptes).
	reEgales = regexp.MustCompile(`(?:^| )(nom|affiché|période|marge|gravité|sauvegarde|site|env|groupe|role)=`)
)

// lireTexteAudit : champs d'un texte écrit par une action connue.
func lireTexteAudit(l i18n.Langue, action, s string) ([]champLu, bool) {
	t := func(x string) string { return i18n.T(l, x) }
	cible := func(x string) string { return lireCibleClaire(x).EnTexte(l) }
	switch action {
	case "maintenance", "maintenance_modifiee", "silence", "silence_modifie":
		if m := reFenetreAudit.FindStringSubmatch(s); m != nil {
			return []champLu{{t("Cible"), cible(m[1])}, {t("Quand"), momentAudit(m[2]) + " → " + momentAudit(m[3])}, {t("Commentaire"), strings.TrimSpace(m[4])}}, true
		}
		if avant, apres, ok := strings.Cut(s, ` {"`); ok { // maintenance qui revient
			var r notif.Recurrence
			d := json.NewDecoder(strings.NewReader(`{"` + apres))
			if d.Decode(&r) != nil {
				return nil, false
			}
			reste := (`{"` + apres)[d.InputOffset():]
			return []champLu{{t("Cible"), cible(avant)}, {t("Quand"), i18n.Message(l, r.Texte())}, {t("Commentaire"), strings.TrimSpace(reste)}}, true
		}
		if avant, apres, ok := strings.Cut(s, "  "); ok { // ancienne maintenance d'une seule fois, sans ses dates
			return []champLu{{t("Cible"), cible(avant)}, {t("Commentaire"), strings.TrimSpace(apres)}}, true
		}
	case "inhibition", "inhibition_modifiee":
		source, reste, ok := strings.Cut(s, " → ")
		i := strings.LastIndex(reste, "} [")
		if !ok || i < 0 {
			return nil, false
		}
		var egales []string
		d := json.NewDecoder(strings.NewReader(reste[i+2:]))
		if d.Decode(&egales) != nil {
			return nil, false
		}
		com := strings.TrimSpace(reste[i+2:][d.InputOffset():])
		if p, ok := inhibitionClaire(l, source, reste[:i+1], egales); ok {
			return []champLu{{"", p}, {t("Commentaire"), com}}, true
		}
		return []champLu{{t("Source"), source}, {t("Cible"), reste[:i+1]}, {t("Étiquettes égales"), strings.Join(egales, ", ")}, {t("Commentaire"), com}}, true
	case "dependance", "dependance_modifiee":
		enfant, reste, ok := strings.Cut(s, " dépend de ")
		if !ok {
			return nil, false
		}
		parent, com, _ := strings.Cut(reste, " ")
		return []champLu{{t("Cible"), cible(enfant)}, {t("Dépend de"), parent}, {t("Commentaire"), strings.TrimSpace(com)}}, true
	case "machine_echeances":
		if m := reEcheances.FindStringSubmatch(s); m != nil {
			jour := func(x string) string {
				if x == "aucune" {
					return t("aucune")
				}
				return jourAudit(x)
			}
			return []champLu{{t("Fin de garantie"), jour(m[1])}, {t("Fin de support"), jour(m[2])}}, true
		}
	case "machine_reprise":
		if n, err := strconv.Atoi(s); err == nil && n >= 0 && n <= len(etapesReprise) {
			if n == 0 {
				return []champLu{{"", t("Étape trouvée par Mirador")}}, true
			}
			return []champLu{{"", t(etapesReprise[n-1])}}, true
		}
	case "objectif_disponibilite":
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return []champLu{{t("Objectif"), i18n.Valeur(l, pctObjectif(f)) + "\u00a0%"}}, true
		}
	}
	if ms := reEgales.FindAllStringSubmatchIndex(s, -1); len(ms) > 0 && ms[0][0] == 0 {
		var out []champLu
		for i, m := range ms {
			fin := len(s)
			if i+1 < len(ms) {
				fin = ms[i+1][0]
			}
			cle, v := s[m[2]:m[3]], s[m[1]:fin]
			switch cle {
			case "sauvegarde": // 0 : d'après le nom, 1 : oui, 2 : non
				v = map[string]string{"0": "", "1": t("oui"), "2": t("non")}[v]
			case "gravité":
				cle = "gravite"
			}
			out = append(out, champLu{champAuditL(l, cle), valeurChampL(l, cle, v)})
		}
		return out, true
	}
	return nil, false
}

// momentAudit : « 2026-12-30T18:00:00Z » → « 30/12/2026 19:00 », à l'heure de
// l'interface.
func momentAudit(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return s
	}
	return t.In(fuseau.Load()).Format("02/01/2006 15:04")
}

// jourAudit : « 2028-06-30 » → « 30/06/2028 » ; autre texte : inchangé.
func jourAudit(s string) string {
	if len(s) != len(time.DateOnly) {
		return s
	}
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return s
	}
	return t.Format("02/01/2006")
}

// nomsListesMax : noms écrits au plus par ligne (sondes ajoutées…).
const nomsListesMax = 6

// listesChangees : deux listes JSON d'objets qui ont un nom (sondes,
// applications) : ajoutés, supprimés, et ce qui a changé dans chacun des
// autres. ok = false : ce ne sont pas de telles listes.
func listesChangees(l i18n.Langue, avant, apres string) ([]changement, bool) {
	a, okA := listeNommee(avant)
	b, okB := listeNommee(apres)
	if !okA || !okB || len(a)+len(b) == 0 {
		return nil, false
	}
	var ajoutes, retires []string
	var out []changement
	for n := range b {
		if _, ok := a[n]; !ok {
			ajoutes = append(ajoutes, n)
		}
	}
	for n := range a {
		if _, ok := b[n]; !ok {
			retires = append(retires, n)
		}
	}
	sort.Strings(ajoutes)
	sort.Strings(retires)
	if len(ajoutes) > 0 {
		out = append(out, changement{Cle: i18n.T(l, "Ajouté"), Apres: nomsAudit(l, ajoutes)})
	}
	if len(retires) > 0 {
		out = append(out, changement{Cle: i18n.T(l, "Supprimé"), Avant: nomsAudit(l, retires)})
	}
	var changes []string
	for n := range b {
		if v, ok := a[n]; ok && v != b[n] {
			changes = append(changes, n)
		}
	}
	sort.Strings(changes)
	for i, n := range changes {
		if i == nomsListesMax {
			out = append(out, changement{Cle: "…", Apres: i18n.Tf(l, "%d autres", len(changes)-i)})
			break
		}
		for _, ch := range clesChangees(a[n], b[n]) {
			cle := ch.Cle
			ch.Avant, ch.Apres = valeurChampL(l, cle, ch.Avant), valeurChampL(l, cle, ch.Apres)
			ch.Cle = n + " › " + champAuditL(l, cle)
			out = append(out, ch)
		}
	}
	return out, true
}

// listeNommee : « [{"nom": …}, …] » → JSON de chaque élément, par nom. Texte
// vide ou « null » : liste vide.
func listeNommee(s string) (map[string]string, bool) {
	out := map[string]string{}
	if s = strings.TrimSpace(s); s == "" || s == "null" {
		return out, true
	}
	if !strings.HasPrefix(s, "[") {
		return nil, false
	}
	var brut []json.RawMessage
	if json.Unmarshal([]byte(s), &brut) != nil {
		return nil, false
	}
	for _, x := range brut {
		var o struct {
			Nom string `json:"nom"`
		}
		if json.Unmarshal(x, &o) != nil || o.Nom == "" {
			return nil, false
		}
		if _, double := out[o.Nom]; double {
			return nil, false // deux éléments du même nom : on ne saurait pas lequel a changé
		}
		out[o.Nom] = string(x)
	}
	return out, true
}

// nomsAudit : « A, B, C et 12 de plus ».
func nomsAudit(l i18n.Langue, noms []string) string {
	s := strings.Join(noms[:min(len(noms), nomsListesMax)], ", ")
	if n := len(noms) - nomsListesMax; n > 0 {
		s += " " + i18n.Tf(l, "et %d de plus", n)
	}
	return s
}

// parametreModele : « temp_max » → « Température d'un capteur : alerte
// au-dessus de » et son unité, pour les seuils des modèles.
func parametreModele(nom string) *modeles.Parametre {
	for _, m := range modeles.Tous() {
		for i := range m.Parametres {
			if m.Parametres[i].Nom == nom {
				return &m.Parametres[i]
			}
		}
	}
	return nil
}
