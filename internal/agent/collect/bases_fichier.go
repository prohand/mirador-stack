// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"cmp"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/racine"
)

// passagesSansNom : le temps que Docker soit relevé, une base de conteneur
// attend son nom plutôt que de partir sous son identifiant.
const passagesSansNom = 3

// ajouterBases : bases SQLite et DuckDB trouvées par l'assistant root
// (SPEC § 427).
func (r *Racine) ajouterBases(b *metrics.Batch, bases []racine.BaseFichier) {
	if r.attenteNoms < passagesSansNom {
		r.attenteNoms++
	}
	vues := map[[2]string]bool{}
	noms := map[string]string{} // seulement les conteneurs de cette liste
	for _, x := range bases {
		conteneur := x.Conteneur
		if conteneur != "" && r.NomConteneur != nil {
			// Conteneur recréé : l'assistant root cite l'ancien jusqu'à son
			// prochain passage, Docker ne le connaît plus (SPEC § 468).
			if nom := cmp.Or(r.NomConteneur(conteneur), r.nomsBases[conteneur]); nom != "" {
				noms[conteneur] = nom
				conteneur = nom
			} else if r.attenteNoms < passagesSansNom {
				continue
			}
		}
		cle := [2]string{conteneur, x.Chemin}
		if vues[cle] {
			continue // deux séries identiques seraient refusées par le serveur
		}
		vues[cle] = true
		ou := [2]metrics.Label{metrics.L("chemin", x.Chemin), metrics.L("conteneur", conteneur)}
		b.Add("mirador_base_fichier_info", 1, ou[0], ou[1], metrics.L("moteur", x.Moteur), metrics.L("programme", x.Programme))
		b.Add("mirador_base_fichier_octets", float64(x.Octets), ou[:]...)
		b.Add("mirador_base_fichier_journal_octets", float64(x.Journal), ou[:]...)
		b.Add("mirador_base_fichier_ecriture_timestamp_seconds", float64(x.Ecriture.Unix()), ou[:]...)
		b.Add("mirador_base_fichier_ouverte", bool01(x.Ouverte), ou[:]...)
	}
	r.nomsBases = noms
}
