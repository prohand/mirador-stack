// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"regexp"
	"strings"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/racine"
)

// reDossierConteneur : dossier d'un conteneur Docker, nommé par son identifiant.
var reDossierConteneur = regexp.MustCompile(`/containers/([0-9a-f]{12})[0-9a-f]{52}(?:/|$)`)

// ajouterPlace : ce qui remplit les disques (SPEC § 519), lu la nuit par
// l'assistant root :
//
//	mirador_place_lecture_timestamp_seconds, mirador_place_duree_seconds
//	mirador_place_occupe_octets{montage}
//	mirador_place_sans_nom_octets{montage} : place prise, mais pas retrouvée
//	mirador_place_arret{montage,raison} : lecture pas finie
//	mirador_place_octets{montage,chemin,genre,conteneur} : dossier ou fichier
func (r *Racine) ajouterPlace(b *metrics.Batch, p *racine.Place) {
	if p == nil {
		return
	}
	b.Add("mirador_place_lecture_timestamp_seconds", float64(p.Le.Unix()))
	b.Add("mirador_place_duree_seconds", p.Duree)
	for _, m := range p.Montages {
		montage := metrics.L("montage", m.Montage)
		b.Add("mirador_place_occupe_octets", float64(m.Occupe), montage)
		if m.SansNom > 0 {
			b.Add("mirador_place_sans_nom_octets", float64(m.SansNom), montage)
		}
		if m.Raison != "" {
			b.Add("mirador_place_arret", 1, montage, metrics.L("raison", m.Raison))
		}
		for _, x := range m.Lignes {
			genre, conteneur := "dossier", ""
			if x.Fichier {
				genre = "fichier"
			}
			if id := reDossierConteneur.FindStringSubmatch(x.Chemin); id != nil && r.NomConteneur != nil {
				conteneur = strings.TrimPrefix(r.NomConteneur(id[1]), "/")
			}
			b.Add("mirador_place_octets", float64(x.Octets), montage, metrics.L("chemin", x.Chemin), metrics.L("genre", genre), metrics.L("conteneur", conteneur))
		}
	}
}
