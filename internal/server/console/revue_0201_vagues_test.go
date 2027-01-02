// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
)

// Machines laissées de côté par un déploiement : la page les nomme.
func TestPageVaguesMachinesHorsCompte(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	for _, q := range []string{
		`INSERT INTO versions_binaires(produit, version, architecture, sha256, taille, signature, publiee_le) VALUES ('mirador-agent', '0.7.0', 'amd64', 'x', 1, 'x', 1)`,
		`INSERT INTO machines(nom, statut, groupe, architecture, version_agent, cree_le, vu_le, battement_le) VALUES ('web1', 'approuvee', 'prod', 'amd64', '0.6.0', 0, 0, 0)`,
		`INSERT INTO machines(nom, statut, groupe, architecture, version_agent, version_cible, cree_le, vu_le, battement_le) VALUES ('figee1', 'approuvee', 'prod', 'amd64', '0.6.0', '0.6.0', 0, 0, 0)`,
		`INSERT INTO machines(nom, statut, groupe, architecture, version_agent, cree_le, vu_le, battement_le) VALUES ('raspberry1', 'approuvee', 'prod', 'arm', '0.6.0', 0, 0, 0)`,
	} {
		if _, err := b.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := flotte.LancerDeploiement(t.Context(), b.db, "0.7.0", []flotte.Vague{{Genre: "groupe", Valeur: "prod"}}, "web:admin", m); err != nil {
		t.Fatal(err)
	}
	_, corps, _ := b.get(c, "/updates")
	i := strings.Index(corps, `id="vagues"`)
	if i < 0 {
		t.Fatal("bloc des vagues absent")
	}
	bloc, _, _ := strings.Cut(corps[i:], "</section>")
	for _, x := range []string{"Laissées telles quelles, version fixée à la main", "figee1", "Laissées telles quelles, pas de programme publié pour elles", "raspberry1", "0 / 1 à jour"} {
		if !strings.Contains(bloc, x) {
			t.Errorf("%q absent du bloc", x)
		}
	}
	if strings.Contains(bloc, "web1") {
		t.Error("machine ordinaire montrée hors du compte")
	}
}

// L'assistant de création de règle n'écrit plus « humanize }} jours ».
func TestAssistantCertificatEnJours(t *testing.T) {
	for _, m := range modelesRegles {
		if strings.Contains(m.resume, "humanize }} jour") {
			t.Errorf("%s : %s", m.Cle, m.resume)
		}
		r := alertes.Regle{Nom: "Essai", Expr: "up == 0", Gravite: alertes.Info, Resume: m.resume}
		r.Defauts()
		if _, err := r.Valider(); err != nil {
			t.Errorf("%s : %v", m.Cle, err)
		}
	}
}
