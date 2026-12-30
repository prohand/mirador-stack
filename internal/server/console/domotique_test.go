// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/entrants"
)

var reJetonDomotique = regexp.MustCompile(`<code id="jeton-domotique">([^<]+)</code>`)

func (b *banc) lireEtatExterne(methode, chemin string, entetes ...string) (int, string, http.Header) {
	b.t.Helper()
	r, _ := http.NewRequest(methode, b.srv.URL+chemin, nil)
	for i := 0; i+1 < len(entetes); i += 2 {
		r.Header.Set(entetes[i], entetes[i+1])
	}
	resp, err := b.client().Do(r)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	corps, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(corps), resp.Header
}

// Parcours complet (SPEC § 555) : coupé par défaut, code 2FA pour ouvrir,
// jeton montré une fois et gardé haché, lecture seule, noms sur demande.
func TestDomotique(t *testing.T) {
	b := nouveauBanc(t)
	const mdp = "une phrase de passe solide"
	_, secret := b.premierAdmin("admin", mdp)
	b.h.avancer(time.Minute)
	c := b.connecter("admin", mdp, secret)
	b.executer(t, `INSERT INTO machines(id, nom, statut, site, vu_le, cree_le) VALUES (901, 'nas-secret', 'approuvee', 'Paris', ?, 1), (902, 'vieux', 'approuvee', '', 5, 1)`, b.h.maintenant().Unix())

	regles := []alertes.Regle{}
	for _, n := range []string{"CpuEleve", "DisquePlein", "RamPleine"} {
		regles = append(regles, alertes.Regle{Nom: n, Groupe: "perso", Expr: `node_load5 > 1`, Gravite: alertes.Avertissement, Active: true, Origine: "interface", Intervalle: alertes.Duree(time.Minute)})
	}
	if _, err := alertes.Enregistrer(t.Context(), b.db, regles, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	b.executer(t, `INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, resume, acquittee_par, acquittee_le) VALUES
		('CpuEleve', '{"alertname":"CpuEleve","instance":"nas-secret","severity":"critical"}', 'critical', 'active', ?1, ?1, 'secret', '', 0),
		('DisquePlein', '{"alertname":"DisquePlein","instance":"nas-secret","severity":"warning"}', 'warning', 'active', ?1, ?1, 'secret', 'admin', ?1),
		('RamPleine', '{"alertname":"RamPleine","instance":"nas-secret","severity":"warning"}', 'warning', 'attente', ?1, 0, 'secret', '', 0)`, b.h.maintenant().UnixMilli())
	vides, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { vides.Close() })
	if b.c.opt.Alertes, err = alertes.Nouveau(t.Context(), alertes.Options{DB: b.db, Donnees: vides, Maintenant: b.h.maintenant}); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := b.lireEtatExterne("GET", cheminEtatExterne); code != 404 {
		t.Fatalf("coupé : %d, 404 attendu", code)
	}
	b.quitterModeAdmin(c)
	csrf := b.csrf(c, cheminDomotique)
	b.post(c, cheminDomotique, url.Values{"csrf": {csrf}, "action": {"jeton"}}) // sans code
	if r, _ := lireDomotique(t.Context(), b.db); r.Actif || r.Empreinte != "" {
		t.Fatal("activé sans code 2FA")
	}
	b.h.avancer(time.Minute)
	_, corps, _ := b.post(c, cheminDomotique, url.Values{"csrf": {csrf}, "action": {"jeton"}, "code": {b.code(secret)}})
	m := reJetonDomotique.FindStringSubmatch(corps)
	if m == nil || len(m[1]) != 43 {
		t.Fatalf("jeton pas montré : %.300s", corps)
	}
	jeton := m[1]
	if _, corps, _ = b.get(c, cheminDomotique); strings.Contains(corps, jeton) || strings.Contains(corps, entrants.Empreinte(jeton)) {
		t.Error("jeton ou empreinte encore montrés")
	}
	porteur := []string{"Authorization", "Bearer " + jeton}

	// Mauvais jeton, pas de jeton, jeton dans l'adresse, écriture.
	for _, x := range []struct {
		methode, chemin, jeton string
		voulu                  int
	}{
		{"GET", cheminEtatExterne, "", 401}, {"GET", cheminEtatExterne, "Bearer faux", 401}, {"GET", cheminEtatExterne, "Bearer ", 401},
		{"GET", cheminEtatExterne, "Basic " + jeton, 401}, {"GET", cheminEtatExterne + "?token=" + jeton, "", 401},
		{"POST", cheminEtatExterne, porteur[1], 405}, {"DELETE", cheminEtatExterne, porteur[1], 405},
		// Le jeton n'ouvre rien d'autre.
		{"GET", "/machines", porteur[1], 303}, {"GET", "/api/v1/state/x", porteur[1], 303},
	} {
		if code, corps, _ := b.lireEtatExterne(x.methode, x.chemin, "Authorization", x.jeton); code != x.voulu || strings.Contains(corps, "nas-secret") {
			t.Errorf("%s %s (%.12s) : %d, attendu %d", x.methode, x.chemin, x.jeton, code, x.voulu)
		}
	}

	code, corps, h := b.lireEtatExterne("GET", cheminEtatExterne, porteur...)
	var e etatExterne
	if code != 200 || json.Unmarshal([]byte(corps), &e) != nil || h.Get("Cache-Control") != "no-store" || !strings.HasPrefix(h.Get("Content-Type"), "application/json") {
		t.Fatalf("%d %s %v", code, corps, h)
	}
	if e.Alerts != (comptesAlertes{Total: 1, Critical: 1, Acknowledged: 1}) {
		t.Errorf("alertes : %+v", e.Alerts)
	}
	if e.Status != "critical" || e.Machines.Total != 2 || e.Machines.Online != 1 || e.Machines.Offline != 1 {
		t.Errorf("état : %+v", e)
	}
	if strings.Contains(corps, "nas-secret") || strings.Contains(corps, "list") {
		t.Errorf("noms donnés sans la case : %s", corps)
	}

	// Montrer les noms demande le code ; couper, non.
	b.quitterModeAdmin(c)
	csrf = b.csrf(c, cheminDomotique)
	oui := url.Values{"csrf": {csrf}, "action": {"enregistrer"}, "actif": {"1"}, "noms": {"1"}}
	b.post(c, cheminDomotique, oui)
	if r, _ := lireDomotique(t.Context(), b.db); r.Noms {
		t.Error("noms montrés sans code")
	}
	b.h.avancer(time.Minute)
	oui.Set("code", b.code(secret))
	b.post(c, cheminDomotique, oui)
	if _, corps, _ = b.lireEtatExterne("GET", cheminEtatExterne, porteur...); !strings.Contains(corps, `{"name":"nas-secret","site":"Paris","online":true,"alerts":1}`) {
		t.Errorf("noms absents : %s", corps)
	}
	b.quitterModeAdmin(c)
	b.post(c, cheminDomotique, url.Values{"csrf": {csrf}, "action": {"enregistrer"}, "noms": {"1"}})
	if code, _, _ := b.lireEtatExterne("GET", cheminEtatExterne, porteur...); code != 404 {
		t.Errorf("coupé : %d", code)
	}
	// Audit : l'action, jamais le jeton ni son empreinte.
	var n, fuite int
	_ = b.db.QueryRow(`SELECT count(*), coalesce(sum(apres LIKE '%' || ? || '%' OR apres LIKE '%' || ? || '%'), 0) FROM audit WHERE action = 'domotique'`, jeton, entrants.Empreinte(jeton)).Scan(&n, &fuite)
	if n != 3 || fuite != 0 {
		t.Errorf("audit : %d lignes, %d fuites", n, fuite)
	}
	// Jeton supprimé : la page Fonctions ne peut pas rallumer sans lui.
	b.post(c, cheminDomotique, url.Values{"csrf": {csrf}, "action": {"supprimer"}})
	if r, _ := lireDomotique(t.Context(), b.db); r.Empreinte != "" || r.Actif {
		t.Errorf("jeton gardé : %+v", r)
	}
}

func TestDomotiqueLimites(t *testing.T) {
	b := nouveauBanc(t)
	const jeton = "un-jeton-d-essai"
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('domotique', ?, 1, 'essai')`,
		`{"actif":true,"empreinte":"`+entrants.Empreinte(jeton)+`"}`)
	refus := 0
	for range domotiqueMinute + 5 {
		if code, _, _ := b.lireEtatExterne("GET", cheminEtatExterne, "Authorization", "Bearer "+jeton); code == 429 {
			refus++
		}
	}
	if refus != 5 {
		t.Errorf("%d refus, 5 attendus", refus)
	}
	// Adresse hors de la liste autorisée : refusée avant le jeton.
	b.h.avancer(2 * time.Minute)
	sec := SecuriteDefaut()
	sec.IPs = "192.0.2.0/24"
	b.c.securite.Store(&sec)
	if code, _, _ := b.lireEtatExterne("GET", cheminEtatExterne, "Authorization", "Bearer "+jeton); code != 403 {
		t.Errorf("adresse non autorisée : %d", code)
	}
}
