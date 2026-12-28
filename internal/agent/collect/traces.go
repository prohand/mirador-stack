// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"cmp"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/racine"
)

// ajouterSurveillance : fichiers choisis, traces de piratage et bilan (SPEC
// § 511 à 513), lus par l'assistant root :
//
//	mirador_fichiers_systeme_lus : l'assistant suit les comptes et PAM
//	mirador_dossiers_lus : il sait suivre des dossiers
//	mirador_dossier_suivi{genre,dossier} : choisi ou suid ; nombre de fichiers
//	mirador_dossier_ecarte{dossier,raison} : demandé, mais pas suivi
//	mirador_suid_ecarte{dossier,raison} : recherche SUID pas faite ici
//	mirador_fichier_choisi{dossier,fichier,empreinte}
//	mirador_fichier_suid{dossier,fichier}
//	mirador_programme_suspect{motif,chemin,conteneur,compte}, mirador_programmes_refus
//	mirador_bibliotheque_forcee{fichier}, mirador_compte_root_en_plus{compte}
//	mirador_controle{id,detail} : 1 bon, 0 pas bon
func (r *Racine) ajouterSurveillance(b *metrics.Batch, s *racine.Securite) {
	if s.SystemeLu {
		b.Add("mirador_fichiers_systeme_lus", 1)
	}
	for _, d := range s.Choisis {
		if d.Ecarte != "" {
			b.Add("mirador_dossier_ecarte", 1, metrics.L("dossier", d.Chemin), metrics.L("raison", d.Ecarte))
			continue
		}
		b.Add("mirador_dossier_suivi", float64(len(d.Fichiers)), metrics.L("genre", "choisi"), metrics.L("dossier", d.Chemin))
		vus := map[racine.FichierSensible]bool{} // deux noms illisibles peuvent donner le même texte
		for _, f := range d.Fichiers {
			if vus[f] {
				continue
			}
			vus[f] = true
			b.Add("mirador_fichier_choisi", 1, metrics.L("dossier", d.Chemin), metrics.L("fichier", f.Chemin), metrics.L("empreinte", f.Empreinte))
		}
	}
	for _, c := range s.Controles {
		b.Add("mirador_controle", bool01(c.Bon), metrics.L("id", c.ID), metrics.L("detail", c.Detail))
	}
	t := s.Traces
	if t == nil {
		return
	}
	b.Add("mirador_dossiers_lus", 1)
	for _, l := range [][]racine.DossierLu{t.Suid, t.SuidLent} {
		for _, d := range l {
			b.Add("mirador_dossier_suivi", float64(len(d.Suid)), metrics.L("genre", "suid"), metrics.L("dossier", d.Chemin))
			for _, f := range d.Suid {
				b.Add("mirador_fichier_suid", 1, metrics.L("dossier", d.Chemin), metrics.L("fichier", f))
			}
		}
	}
	for _, d := range t.Ecartes {
		b.Add("mirador_suid_ecarte", 1, metrics.L("dossier", d.Chemin), metrics.L("raison", d.Raison))
	}
	b.Add("mirador_programmes_refus", float64(t.Refus))
	noms, vus := map[string]string{}, map[racine.ProgrammeSuspect]bool{}
	for _, p := range t.Programmes {
		if p.Conteneur != "" && r.NomConteneur != nil {
			// Conteneur recréé ou pas encore lu par l'agent : dernier nom
			// connu, sinon l'identifiant.
			id := p.Conteneur
			p.Conteneur = cmp.Or(r.NomConteneur(id), r.nomsTraces[id], id)
			noms[id] = p.Conteneur
		}
		n := p.Nombre
		p.Nombre = 0
		if vus[p] {
			continue // deux séries identiques seraient refusées par le serveur
		}
		vus[p] = true
		b.Add("mirador_programme_suspect", float64(n), metrics.L("motif", p.Motif), metrics.L("chemin", p.Chemin),
			metrics.L("conteneur", p.Conteneur), metrics.L("compte", p.Compte))
	}
	r.nomsTraces = noms
	for _, x := range t.Preload {
		b.Add("mirador_bibliotheque_forcee", 1, metrics.L("fichier", x))
	}
	for _, x := range t.UID0 {
		b.Add("mirador_compte_root_en_plus", 1, metrics.L("compte", x))
	}
}
