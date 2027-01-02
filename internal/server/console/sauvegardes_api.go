// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/server/flotte"
)

// cartesSauvegardesAPI : serveurs de sauvegarde lus par leur API depuis le
// collecteur (Veeam Backup & Replication, Commvault ; SPEC § 257 ; Synology, § 628). Une
// carte par logiciel : travaux vus (carte des tâches, comme PBS) et état
// de la lecture (carte « Serveurs de sauvegarde » du collecteur). Couverte
// par ses règles (SauvegardeAPIIllisible, tâches suivies).
func (c *Console) cartesSauvegardesAPI(q *req, cols []flotte.InfoMachine, vues []vueCollecte,
	carte func(cle, nom, icone, aide string) carteIntegration) []carteIntegration {
	logiciels := []struct{ cle, logiciel, aide string }{
		{"veeam-br", config.LogicielVeeam, "travaux et dépôts lus par le collecteur dans l'API REST du serveur Veeam (lecture seule)"},
		{"commvault", config.LogicielCommvault, "travaux et pools de stockage lus par le collecteur dans l'API REST de Commvault (lecture seule)"},
		{"synology", config.LogicielSynology, "travaux Hyper Backup et Active Backup for Business du NAS, lus par le collecteur dans DSM"},
	}
	var out []carteIntegration
	for _, x := range logiciels {
		k := carte(x.cle, config.NomLogiciel(x.logiciel), "sauvegarde", x.aide)
		if x.logiciel == config.LogicielSynology {
			k.Nom = "Synology (Hyper Backup, Active Backup)"
		}
		lien, nb, etat, cause := "", 0, "", ""
		for i, v := range vues {
			for _, s := range v.SauvAPI.Liste {
				if s.Logiciel != x.logiciel {
					continue
				}
				nb++
				if lien == "" {
					lien = "/machines/" + url.PathEscape(cols[i].Nom) + "#sauvapi"
				}
				if e := celluleVersCarte(s.Etat.Classe); e != "ok" && pire(etat, e) != etat {
					etat, cause = e, s.Machine+q.T(" : ")+q.T(premierTexte(s.Etat.Detail, s.Etat.Texte))
				}
			}
		}
		switch {
		case nb == 0 && k.Etat == "vide":
			// Rien de réglé : mène au premier collecteur.
			k.Lien = "/mirador-health"
			if len(cols) > 0 {
				k.Lien = "/machines/" + url.PathEscape(cols[0].Nom) + "#sauvapi"
			}
			k.Pied = q.T("aucun serveur lu")
		case nb > 0:
			if k.Etat == "vide" { // réglé, aucun travail encore vu
				k.Etat, k.Lien = "ok", lien
				k.Chiffre, k.Pied = q.Tf("%d serveur(s)", nb), q.T("aucune sauvegarde vue")
			}
			k.Teinte = "orange"
			// Lecture en échec : plus grave que les travaux (plus rien n'est suivi).
			if etat != "" && pire(k.Etat, etat) == etat {
				k.Etat, k.Cause, k.Lien = etat, cause, lien
			}
		}
		out = append(out, accorderCarte(q, k))
	}
	return out
}
