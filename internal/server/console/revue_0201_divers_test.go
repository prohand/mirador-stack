// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
	"mirador-stack/internal/server/taches"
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

// Groupe supprimé (SPEC § 617) : ce qui ne sert qu'à lui part avec, le reste
// est gardé et signalé.
func TestGroupeSupprimeAvecSesReglages(t *testing.T) {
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
	if p := envoyer("supprimer", "libre"); strings.Contains(p, "ne servait") || !strings.Contains(p, "iste enregistrée") {
		t.Error("groupe sans réglage : message inattendu")
	}
	nombre := func(requete string) (n int) {
		t.Helper()
		if err := b.db.QueryRow(requete).Scan(&n); err != nil {
			t.Fatal(requete, err)
		}
		return n
	}
	executer := func(l ...string) {
		t.Helper()
		for _, s := range l {
			if _, err := b.db.Exec(s); err != nil {
				t.Fatal(s, err)
			}
		}
	}
	const jeton = `INSERT INTO jetons_enrolement(empreinte, expire_le, cree_le, groupe) VALUES (x'01', %d, 1, 'caisses')`
	executer(
		`INSERT INTO maintenances(cible, debut, fin, recurrence, auteur, commentaire, cree_le) VALUES ('groupe:caisses', 1, 4102444800000, '', 'x', 'travaux', 1), ('groupe:caisses2', 1, 4102444800000, '', 'x', '', 1)`,
		`INSERT INTO dependances(enfant, parent, cree_le) VALUES ('groupe:caisses', 'box', 1), ('groupe:autre', 'box', 1)`,
		`INSERT INTO modeles_attribues(portee, modele, etat, parametres, listes, modifie_le, modifie_par) VALUES ('groupe:caisses', 'linux', 'actif', '{}', '{}', 1, 'x'), ('groupe:autre', 'linux', 'actif', '{}', '{}', 1, 'x')`,
		`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('config_agent:groupe:caisses', '{"intervalle":60}', 1, 'x'), ('config_agent:groupe:autre', '{"intervalle":60}', 1, 'x')`,
		`INSERT INTO utilisateurs(nom, mot_de_passe, role, cree_le, perimetre) VALUES ('limite', 'x', 'lecture', 1, 'groupe:caisses')`,
		fmt.Sprintf(jeton, 4102444800))
	const tout = `SELECT (SELECT COUNT(*) FROM maintenances) + (SELECT COUNT(*) FROM dependances) + (SELECT COUNT(*) FROM modeles_attribues) + (SELECT COUNT(*) FROM reglages WHERE cle LIKE 'config_agent:groupe:%')`
	_, page, _ := b.get(c, "/settings/sites?liste=groupes")
	if !strings.Contains(page, "et ce qui ne sert qu&#39;à lui ?\n- 1 maintenance\n- 1 dépendance\n- réglages d&#39;agent\n- 1 modèle\"") {
		t.Error("la confirmation doit dire ce qui part")
	}
	// Une machine attendue dans ce groupe : rien n'est supprimé.
	if p := envoyer("supprimer", "caisses"); !strings.Contains(p, "en cours d&#39;ajout") || nombre(tout) != 8 {
		t.Errorf("ajout en attente : %d éléments", nombre(tout))
	}
	executer(`UPDATE jetons_enrolement SET expire_le = 1`)
	p := envoyer("supprimer", "caisses")
	if !strings.Contains(p, "roupe « caisses » supprimé, avec ce qui ne servait qu&#39;à lui (4 éléments)") || !strings.Contains(p, "son nom reste dans des comptes") {
		t.Error("message de suppression")
	}
	if n := nombre(tout); n != 4 {
		t.Errorf("%d éléments restants, 4 attendus (ceux des autres groupes)", n)
	}
	// Le compte limité garde son périmètre : vidé, il verrait tout le parc.
	if nombre(`SELECT COUNT(*) FROM utilisateurs WHERE perimetre = 'groupe:caisses'`) != 1 {
		t.Error("périmètre du compte changé")
	}
	if nombre(`SELECT COUNT(*) FROM audit WHERE avant LIKE '%travaux%' OR avant LIKE '%"parent":"box"%' OR objet = 'groupe:caisses linux' OR action = 'config_agent' AND objet = 'groupe:caisses' AND avant LIKE '%intervalle%'`) != 4 {
		t.Error("le journal doit dire ce qui a été supprimé")
	}
	// Une machine du groupe : refusé, même si la page ne le savait pas encore.
	envoyer("ajouter", "caisses")
	executer(`INSERT INTO maintenances(cible, debut, fin, recurrence, auteur, commentaire, cree_le) VALUES ('groupe:caisses', 1, 2, '', 'x', '', 1)`)
	tx, err := b.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // rien à garder
	if err := groupeInutilise(t.Context(), tx, "caisses", 2); err != nil {
		t.Error(err)
	}
	if _, err := tx.Exec(`INSERT INTO machines(nom, groupe, statut, cree_le) VALUES ('pc1', 'caisses', 'refusee', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := groupeInutilise(t.Context(), tx, "caisses", 2); err == nil || !strings.Contains(err.Error(), "pc1") {
		t.Errorf("machine du groupe : %v", err)
	}
}

// Dossier de reprise : la copie la plus récente d'abord, sauvegardes faites par
// la machine elle-même comprises.
func TestRepriseCopieLaPlusRecenteDabord(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	det := map[string]*taches.Detectee{}
	for nom, age := range map[string]time.Duration{"restic-a": 72 * time.Hour, "restic-b": time.Hour} {
		d := &taches.Detectee{Machine: "nas", Source: "systemd", Nom: nom + ".service", Releve: taches.Releve{Fin: m.Add(-age)}}
		det[d.Cle()] = d
	}
	l, err := b.c.copiesParNom(context.Background(), &req{t: m, l: i18n.FR}, det, func(t time.Time) string { return t.Format("02/01") })
	if err != nil {
		t.Fatal(err)
	}
	if c := l["nas"]; len(c) != 2 || !strings.Contains(c[0].Ou, "restic-b") {
		t.Errorf("copies : %+v", c)
	}
}
