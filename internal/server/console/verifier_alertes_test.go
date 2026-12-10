// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
)

// Page Alertes (SPEC § 184) : bouton « Vérifier » sur la ligne d'une
// machine à agent (admin), attente affichée, compte à rebours du prochain
// contrôle.
func TestGabaritVerifierAlertes(t *testing.T) {
	b := nouveauBanc(t)
	d := donneesEnCours{Vue: "machine", Critiques: 2, Total: 2, Retour: "/alerts?vue=machine",
		Groupes: []groupeAlertes{{Titre: "gladys", Lien: "/machines/gladys", Gravites: []string{"critical"}, Alertes: []vueAlerte{
			{resumeAlerte: resumeAlerte{ID: 7, Regle: "DockerConteneurArrete", Gravite: "critical", Machine: "gladys", Etat: "active", Depuis: 1},
				Verif:    &vueVerif{Machine: "gladys", Possible: true},
				Prochain: &prochainControle{Dans: 42, Tous: 60, Texte: texteDans(42)}},
			{resumeAlerte: resumeAlerte{ID: 8, Regle: "DockerConteneurArrete", Gravite: "critical", Machine: "mqtt", Etat: "active", Depuis: 2},
				Verif: &vueVerif{Machine: "mqtt", Possible: true, Etat: "attente"}},
		}}}}
	rendre := func(admin bool) string {
		w := httptest.NewRecorder()
		b.c.pages.executer(w, http.StatusOK, "alertes-fragment", Page{CSRF: "jeton", Admin: admin, D: d})
		return w.Body.String()
	}
	corps := rendre(true)
	for _, attendu := range []string{`action="/machines/gladys" class="enligne" data-verifier-vite="gladys"`, `name="action" value="verifier"`,
		`data-prochain="42" data-tous="60"`, "prochain contrôle dans 42 s", `data-verif-attente="mqtt"`, "Vérification…"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("%q absent", attendu)
		}
	}
	if strings.Contains(corps, `data-verifier-vite="mqtt"`) {
		t.Error("bouton proposé pendant l'attente")
	}
	if c := rendre(false); strings.Contains(c, "data-verifier-vite") || !strings.Contains(c, "prochain contrôle dans 42 s") {
		t.Error("lecteur : bouton présent ou compte à rebours absent")
	}
	for s, attendu := range map[int]string{0: "0 s", 59: "59 s", 65: "1 min 05 s", 3600: "1 h 00"} {
		if got := texteDans(s); got != attendu {
			t.Errorf("texteDans(%d) = %q", s, got)
		}
	}
	if !retourVerifierSur("/alerts?vue=machine&gravite=critical") || retourVerifierSur("/alertsX") {
		t.Error("retour vers la page Alertes")
	}
}

// Demande envoyée par le script : réponse JSON (pas de redirection), puis
// état lu par …/verify.
func TestVerifierDepuisAlertes(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "gladys")
	if _, err := b.c.db.Exec(`UPDATE machines SET version_agent = '0.7.9', capacites = 'surveillance,verifier' WHERE nom = 'gladys'`); err != nil {
		t.Fatal(err)
	}
	id, _ := flotte.IDMachine(t.Context(), b.c.db, "gladys")
	t.Cleanup(func() { flotte.OublierVerification(id) }) // table commune aux tests
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(cl, "/alerts")
	envoyer := func() map[string]any {
		code, corps, h := b.post(cl, "/machines/gladys", url.Values{"action": {"verifier"}, "retour": {"/alerts?vue=machine"}},
			"X-Requested-With", "mirador", "X-CSRF", csrf)
		var r map[string]any
		if code != http.StatusOK || !strings.HasPrefix(h.Get("Content-Type"), "application/json") || json.Unmarshal([]byte(corps), &r) != nil {
			t.Fatalf("réponse : %d %q", code, corps)
		}
		return r
	}
	if r := envoyer(); r["ok"] != true || !strings.Contains(r["message"].(string), "quelques secondes") {
		t.Errorf("première demande : %v", r)
	}
	if r := envoyer(); r["ok"] != false || !strings.Contains(r["message"].(string), "une par minute") {
		t.Errorf("deuxième demande : %v", r)
	}
	_, corps, _ := b.get(cl, "/machines/gladys/verify")
	if !strings.Contains(corps, `"etat":"attente"`) {
		t.Errorf("état : %q", corps)
	}
	if code, _, _ := b.get(cl, "/machines/inconnue/verify"); code != http.StatusNotFound {
		t.Errorf("machine inconnue : %d", code)
	}
}

// Pannes Docker vues en direct (SPEC § 185) : texte clair, en français et
// en anglais.
func TestTextePanneDocker(t *testing.T) {
	for texte, attendu := range map[string]string{
		"code 137":  "Conteneur postgres arrêté, code de sortie 137 (vu par l'agent en direct)",
		"oom":       "Conteneur postgres tué faute de mémoire (vu par l'agent en direct)",
		"unhealthy": "Conteneur postgres : test de santé en échec (vu par l'agent en direct)",
	} {
		p := flotte.Panne{Machine: "gladys", Type: "docker", Objet: "postgres", Texte: texte}
		if got := textePanne(p); got != attendu {
			t.Errorf("%s : %q", texte, got)
		}
		if got := textePanneL(i18n.EN, p); !strings.HasPrefix(got, "Container postgres") || !strings.Contains(got, "seen live by the agent") {
			t.Errorf("%s (anglais) : %q", texte, got)
		}
	}
}
