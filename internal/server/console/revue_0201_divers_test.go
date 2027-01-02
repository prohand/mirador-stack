// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
)

// Logs en direct (revue du 02/01/2027) : deux lignes identiques à la même
// milliseconde sont montrées toutes les deux, et une seule fois chacune.
func TestLogsDirectLignesIdentiques(t *testing.T) {
	b := nouveauBanc(t)
	ctx, m := context.Background(), b.h.maintenant()
	jx, err := journaux.Ouvrir(journaux.Options{Dossier: t.TempDir(), Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jx.Fermer() })
	b.c.opt.Logs = jx
	l := stockage.Ligne{T: m.UnixMilli() - 1000, Msg: "connexion refusée", Champs: map[string]string{"host": "web1"}}
	ecrire := func(n int) {
		t.Helper()
		lot := make([]stockage.Ligne, n)
		for i := range lot {
			lot[i] = l
		}
		if err := jx.Ecrire(ctx, lot); err != nil {
			t.Fatal(err)
		}
	}
	depuis := m.UnixMilli() - 60000
	suivi := &suiviDirect{vus: map[cleLigneVue]bool{}, debut: depuis}
	for i, x := range []struct{ ecrites, montrees int }{{2, 2}, {0, 0}, {1, 1}, {0, 0}} {
		if x.ecrites > 0 {
			ecrire(x.ecrites)
		}
		out, err := b.c.lignesDepuis(ctx, filtresLogs{}, depuis, m, suivi)
		if err != nil {
			t.Fatal(err)
		}
		depuis = out.Fin
		if len(out.Lignes) != x.montrees {
			t.Errorf("passage %d : %d ligne(s) montrée(s), attendu %d", i+1, len(out.Lignes), x.montrees)
		}
	}
}

// Groupe retiré de la liste alors qu'une maintenance le vise encore : gardée,
// mais le message le dit.
func TestGroupeSupprimeEncoreVise(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", "une longue phrase de passe")
	csrf := b.csrf(c, "/settings/sites?liste=groupes")
	envoyer := func(action, groupe string) string {
		t.Helper()
		b.post(c, "/settings/sites", url.Values{"csrf": {csrf}, "liste": {"groupes"}, "action": {action}, "valeur": {groupe}})
		_, page, _ := b.get(c, "/settings/sites?liste=groupes")
		return page
	}
	for _, g := range []string{"caisses", "libre"} {
		envoyer("ajouter", g)
	}
	if _, err := b.db.Exec(`INSERT INTO maintenances(cible, debut, fin, recurrence, auteur, commentaire, cree_le) VALUES ('groupe:caisses', 1, 4102444800000, '', 'x', '', 1)`); err != nil {
		t.Fatal(err)
	}
	if p := envoyer("supprimer", "libre"); strings.Contains(p, "visent encore") || !strings.Contains(p, "iste enregistrée") {
		t.Error("groupe sans réglage : message inattendu")
	}
	if p := envoyer("supprimer", "caisses"); !strings.Contains(p, "des réglages visent encore « caisses »") {
		t.Error("rien ne dit que la maintenance reste")
	}
}
