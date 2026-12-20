// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
)

// Notes libres d'une machine (demande du 20/12, SPEC § 248.1) : écrites par
// un administrateur, audit sans le texte, montrées au-dessus des onglets et
// sur la page d'une alerte, refusées au-delà de 4 000 caractères, gardées
// telles que saisies après un refus, interdites aux comptes en lecture.
func TestNotesMachine(t *testing.T) {
	b := nouveauBanc(t)
	adm, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "nas")
	// Sans notes : bloc dans l'onglet Réglages seulement.
	_, page, _ := b.get(adm, "/machines/nas")
	if !strings.Contains(page, `id="notes"`) || !strings.Contains(page, "Pas de mot de passe ici") {
		t.Fatal("bloc Notes absent pour un administrateur")
	}
	texte := "Baie 2, étagère du haut.\nContact : service info <script>x</script>"
	b.post(adm, "/machines/nas", url.Values{"csrf": {b.csrf(adm, "/machines/nas")}, "action": {"notes"}, "notes": {texte}})
	_, page, _ = b.get(adm, "/machines/nas")
	if !strings.Contains(page, "Baie 2, étagère du haut.") || strings.Contains(page, "<script>x</script>") {
		t.Fatal("notes absentes ou non échappées")
	}
	if i, j := strings.Index(page, `id="notes"`), strings.Index(page, `class="onglets onglets-machine"`); i < 0 || j < 0 || i > j {
		t.Error("notes écrites : bloc attendu au-dessus des onglets")
	}
	if b.nbAudit("machine_notes") != 1 {
		t.Error("modification des notes non auditée")
	}
	var apres string
	_ = b.db.QueryRow(`SELECT apres FROM audit WHERE action = 'machine_notes'`).Scan(&apres)
	if strings.Contains(apres, "Baie") {
		t.Errorf("le texte des notes ne doit pas être copié dans l'audit : %q", apres)
	}
	// Trop long : refus, saisie gardée, notes d'avant intactes.
	long := strings.Repeat("é", 4001)
	b.post(adm, "/machines/nas", url.Values{"csrf": {b.csrf(adm, "/machines/nas")}, "action": {"notes"}, "notes": {long}})
	_, page, _ = b.get(adm, "/machines/nas")
	if !strings.Contains(page, "Notes trop longues") || !strings.Contains(page, long) {
		t.Errorf("refus des notes trop longues : message %v, saisie %v", strings.Contains(page, "notes trop longues"), strings.Contains(page, long))
	}
	// Page d'une alerte de la machine : notes rappelées.
	r, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le)
		VALUES ('DisquePlein', '{"alertname":"DisquePlein","instance":"nas","severity":"critical"}', 'critical', 'active', 1, 1)`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	if _, page, _ := b.get(adm, "/alerts/"+itoa(id)); !strings.Contains(page, "Notes sur nas") {
		t.Error("notes de la machine absentes de la page de l'alerte")
	}
	// Compte en lecture : notes visibles, pas de formulaire, écriture refusée.
	lea := b.connecterLecture(t)
	_, page, _ = b.get(lea, "/machines/nas")
	if !strings.Contains(page, "Baie 2") || strings.Contains(page, `value="notes"`) {
		t.Error("lecture : notes attendues sans formulaire")
	}
	if code, _, _ := b.post(lea, "/machines/nas", url.Values{"csrf": {b.csrf(lea, "/machines/nas")}, "action": {"notes"}, "notes": {"pirate"}}); code == 303 {
		var n string
		_ = b.db.QueryRow(`SELECT notes FROM machines WHERE nom = 'nas'`).Scan(&n)
		if n == "pirate" {
			t.Error("un compte en lecture a pu changer les notes")
		}
	}
}

// Onglet « Système » (SPEC § 248.2) : tuiles du résumé, bloc des paquets
// ouvert d'office dès qu'un paquet de sécurité attend (sans alerte).
func TestResumeSysteme(t *testing.T) {
	d := donneesMachine{Paquets: &vuePaquets{Nombre: 9, NbSecurite: 1}, Services: &vueServices{NbActifs: 4, NbEchec: 1}}
	tu := resumeSystemeL(&d, "fr")
	if len(tu) != 2 || tu[0].Valeur != "9 à mettre à jour" || tu[0].Classe != "avert" || tu[1].Classe != "critique" || tu[1].Note != "1 en échec" {
		t.Fatalf("tuiles : %+v", tu)
	}
	if tu := resumeSystemeL(&donneesMachine{Paquets: &vuePaquets{}}, "fr"); tu != nil {
		t.Error("un seul bloc : pas de résumé attendu")
	}
	en := resumeSystemeL(&d, "en")
	if en[0].Valeur != "9 to update" || en[1].Valeur != "4 active" {
		t.Errorf("anglais : %+v", en)
	}
}
