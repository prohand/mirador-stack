// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strconv"
	"strings"
	"testing"

	"mirador-stack/internal/server/auth"
)

// Recherches de logs enregistrées : ajouter, modifier (nom et filtres,
// SPEC § 216), supprimer ; jamais celles d'un autre compte.
func TestRecherchesLogsModifier(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(c, "/logs")
	b.post(c, "/logs/searches", url.Values{"csrf": {csrf}, "action": {"ajouter"}, "nom": {"SSH refusé"}, "requete": {"q=sshd&periode=1h&inconnu=x"}})
	var id int64
	var req string
	if err := b.db.QueryRow(`SELECT id, requete FROM recherches_logs`).Scan(&id, &req); err != nil || req != "periode=1h&q=sshd" {
		t.Fatalf("ajout : %q %v", req, err)
	}
	sid := strconv.FormatInt(id, 10)
	// Lien ✎ ; page en modification : menu ouvert, nom prérempli, filtre
	// gardé par le formulaire.
	_, corps, _ := b.get(c, "/logs")
	if !strings.Contains(corps, "modifier_recherche="+sid) {
		t.Error("lien de modification absent")
	}
	_, corps, _ = b.get(c, "/logs?q=sshd&periode=6h&modifier_recherche="+sid)
	for _, attendu := range []string{"Modifier « SSH refusé »", `name="action" value="modifier"`, `name="nom" required maxlength="60" value="SSH refusé"`,
		`name="modifier_recherche" value="` + sid + `"`, `name="requete" value="periode=6h&amp;q=sshd"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("modification : %q absent", attendu)
		}
	}
	b.post(c, "/logs/searches", url.Values{"csrf": {csrf}, "action": {"modifier"}, "id": {sid}, "nom": {"SSH (6 h)"}, "requete": {"periode=6h&q=sshd"}})
	var nom string
	_ = b.db.QueryRow(`SELECT nom, requete FROM recherches_logs WHERE id = ?`, id).Scan(&nom, &req)
	if nom != "SSH (6 h)" || req != "periode=6h&q=sshd" {
		t.Errorf("modifiée : %q %q", nom, req)
	}
	// Nom vide, ou recherche d'un autre compte : refusé.
	b.post(c, "/logs/searches", url.Values{"csrf": {csrf}, "action": {"modifier"}, "id": {sid}, "nom": {""}, "requete": {"periode=1h"}})
	if err := auth.CreerUtilisateur(t.Context(), b.db, "lea", auth.RoleLecture, "mot de passe de lea", "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Exec(`UPDATE recherches_logs SET utilisateur_id = (SELECT id FROM utilisateurs WHERE nom = 'lea') WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	b.post(c, "/logs/searches", url.Values{"csrf": {csrf}, "action": {"modifier"}, "id": {sid}, "nom": {"volée"}, "requete": {"periode=1h"}})
	_ = b.db.QueryRow(`SELECT nom FROM recherches_logs WHERE id = ?`, id).Scan(&nom)
	if nom != "SSH (6 h)" {
		t.Errorf("modification refusée appliquée : %q", nom)
	}
}
