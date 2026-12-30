// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"encoding/json"
	"strings"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Journal d'audit en clair (SPEC § 565) : les noms des champs enregistrés
// (« gravite », « expr ») et leurs valeurs codées (« warning », « true »)
// sont montrés avec les mots de l'interface. La base et l'export CSV gardent
// les valeurs d'origine.

// champsAudit : nom affiché d'un champ. Un champ absent d'ici est montré tel
// qu'il est enregistré.
var champsAudit = map[string]string{
	"nom": "Nom", "groupe": "Groupe", "titre": "Titre", "description": "Description", "note": "Note", "motif": "Motif",
	"active": "Active", "actif": "Actif", "origine": "Origine", "site": "Site", "type": "Type",
	// Règles d'alerte : les mots du formulaire.
	"expr": "Expression", "gravite": "Gravité", "intervalle": "Évaluée toutes les", "pour": "Pendant au moins",
	"garder": "Garder active encore", "marge_retour": "Marge de retour", "resume": "Résumé", "etiquettes": "Étiquettes ajoutées",
	"procedure": "Que faire ?", "absence": "Si les données disparaissent", "absence_apres": "Au bout de",
}

// gravitesAudit : valeur affichée d'une gravité.
var gravitesAudit = map[string]string{alertes.Critique: "Critique", alertes.Avertissement: "Avertissement", "info": "Info"}

// absencesAudit : choix « si les données disparaissent ».
var absencesAudit = map[string]string{"fermer": "Fermer l'alerte", "ouvrir": "Ouvrir une alerte"}

// champAuditL : nom d'un champ dans la langue ; « etiquettes.equipe » donne
// « Étiquettes ajoutées › equipe ».
func champAuditL(l i18n.Langue, cle string) string {
	debut, reste, _ := strings.Cut(cle, ".")
	titre, ok := champsAudit[debut]
	if !ok {
		return cle
	}
	if reste != "" {
		return i18n.T(l, titre) + " › " + reste
	}
	return i18n.T(l, titre)
}

// valeurChampL : valeur codée d'un champ connu, dans la langue ; toute autre
// valeur est rendue par valeurAuditL.
func valeurChampL(l i18n.Langue, cle, v string) string {
	if v == "" {
		return ""
	}
	switch cle {
	case "gravite":
		if t, ok := gravitesAudit[v]; ok {
			return i18n.T(l, t)
		}
	case "absence":
		if t, ok := absencesAudit[v]; ok {
			return i18n.T(l, t)
		}
	}
	return valeurAuditL(l, v)
}

// champsTus : champs d'une règle qui répètent la phrase (« nom ») ou qui ne
// disent rien de plus (« origine »).
func champsTus(l ligneAudit) []string {
	if l.Action == "regle" {
		return []string{"nom", "origine"}
	}
	return nil
}

// reglesNommees : règles dont le nom affiché contient la recherche (« pool
// zfs » trouve PoolZfsDegrade) ; 200 au plus.
func (c *Console) reglesNommees(q *req, cherche string) []string {
	if cherche = strings.ToLower(cherche); cherche == "" {
		return nil
	}
	rs, err := alertes.ListerRegles(q.r.Context(), c.db)
	if err != nil {
		return nil // la recherche garde les noms techniques
	}
	var noms []string
	for _, r := range rs {
		if len(noms) < 200 && strings.Contains(strings.ToLower(q.T(libelleRegle(r.Nom))), cherche) {
			noms = append(noms, r.Nom)
		}
	}
	return noms
}

// actionPrecise : une règle « créée ou modifiée » est dite créée, modifiée,
// activée ou désactivée d'après ce qui a changé.
func actionPrecise(l ligneAudit) string {
	if l.Action != "regle" || l.Apres == "" || l.Apres == masqueAudit {
		return l.Action
	}
	if l.Avant == "" {
		return "regle_creee"
	}
	if ch := clesChangees(l.Avant, l.Apres); len(ch) == 1 && ch[0].Cle == "active" {
		if ch[0].Apres == "oui" {
			return "regle_activee"
		}
		return "regle_desactivee"
	}
	return "regle_modifiee"
}

// jsonEtale : jsonLisible, un champ par ligne (« Détail » du journal).
func jsonEtale(s string) string {
	var b bytes.Buffer
	if json.Indent(&b, []byte(s), "", "  ") != nil {
		return jsonLisible(s)
	}
	return jsonLisible(b.String())
}

// jsonLisible : texte JSON où « < », « > » et « & » ne sont plus écrits en
// code (\u003c…). Le reste du texte ne change pas, et un texte qui n'est pas
// du JSON non plus. Affiché ou exporté seulement : la base n'est pas touchée.
func jsonLisible(s string) string {
	if !strings.HasPrefix(s, "{") && !strings.HasPrefix(s, "[") || !strings.Contains(s, `\u00`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		if i+6 <= len(s) {
			if c, ok := map[string]byte{`\u003c`: '<', `\u003e`: '>', `\u0026`: '&'}[strings.ToLower(s[i:i+6])]; ok {
				b.WriteByte(c)
				i += 5
				continue
			}
		}
		b.WriteString(s[i : i+2]) // autre code (« \" », « \\ ») : gardé entier
		i++
	}
	return b.String()
}
