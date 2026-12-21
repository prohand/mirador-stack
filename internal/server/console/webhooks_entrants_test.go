// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/entrants"
)

var reURLHook = regexp.MustCompile(`<code id="url-hook">([^<]+)</code>`)

// envoyerHook : POST brut (JSON) sur /hook, sans session ni cookie.
func (b *banc) envoyerHook(chemin, corps string, entetes ...string) int {
	b.t.Helper()
	r, _ := http.NewRequest(http.MethodPost, b.srv.URL+chemin, strings.NewReader(corps))
	r.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(entetes); i += 2 {
		r.Header.Set(entetes[i], entetes[i+1])
	}
	resp, err := b.client().Do(r)
	if err != nil {
		b.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// Parcours complet d'un webhook entrant (SPEC § 256) : création (code 2FA,
// adresse montrée une fois), réception des 4 cas d'erreur, alerte ouverte
// puis fermée, jeton en en-tête, nouveau jeton, désactivation, suppression.
func TestWebhookEntrantParcours(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()

	csrf := b.csrf(c, "/integrations/webhooks/new?format=uptime-kuma")
	code, corps, _ := b.post(c, "/integrations/webhooks/new", url.Values{"csrf": {csrf}, "format": {"uptime-kuma"}, "nom": {"Kuma"},
		"gravite": {"critical"}, "fin_auto": {"3600"}, "code": {b.code(secret)}})
	if code != http.StatusOK {
		t.Fatalf("création : %d", code)
	}
	adresse := trouver(t, reURLHook, corps)
	chemin := adresse[strings.Index(adresse, "/hook/"):]
	jeton := strings.TrimPrefix(chemin, "/hook/")
	l, _ := entrants.Lister(ctx, b.db)
	if len(l) != 1 {
		t.Fatalf("webhook : %+v", l)
	}
	page := "/integrations/webhooks/" + itoa(l[0].ID)
	// Le jeton n'est plus montré ensuite.
	if _, p, _ := b.get(c, page); strings.Contains(p, jeton) {
		t.Error("jeton encore visible sur la page")
	}

	bas := `{"heartbeat":{"status":0,"msg":"délai dépassé"},"monitor":{"id":4,"name":"nas · HTTPS"},"msg":"[nas · HTTPS] [🔴 Down]"}`
	haut := strings.Replace(bas, `"status":0`, `"status":1`, 1)
	cas := []struct {
		nom, chemin, corps string
		code               int
	}{
		{"jeton inconnu", "/hook/jeton-inconnu-jeton-inconnu", bas, http.StatusUnauthorized},
		{"sans jeton", "/hook/", bas, http.StatusUnauthorized},
		{"illisible", chemin, "pas du json", http.StatusBadRequest},
		{"trop gros", chemin, `{"x":"` + strings.Repeat("a", 70<<10) + `"}`, http.StatusRequestEntityTooLarge},
		{"panne", chemin, bas, http.StatusOK},
	}
	for _, x := range cas {
		if code := b.envoyerHook(x.chemin, x.corps); code != x.code {
			t.Errorf("%s : %d, attendu %d", x.nom, code, x.code)
		}
	}
	// GET refusé.
	if code, _, _ := b.get(b.client(), chemin); code != http.StatusMethodNotAllowed {
		t.Errorf("GET : %d", code)
	}
	ouvertes := func() []entrants.Alerte {
		a, err := entrants.Alertes(ctx, b.db, []string{"nas"})
		if err != nil {
			t.Fatal(err)
		}
		var out []entrants.Alerte
		for _, x := range a {
			if x.Fermee.IsZero() {
				out = append(out, x)
			}
		}
		return out
	}
	if a := ouvertes(); len(a) != 1 || a[0].Machine != "nas" || a[0].Gravite != "critical" {
		t.Fatalf("alerte ouverte : %+v", a)
	}
	// Jeton dans l'en-tête Authorization (HetrixTools).
	if code := b.envoyerHook("/hook/", haut, "Authorization", "Bearer "+jeton); code != http.StatusOK {
		t.Fatalf("Bearer : %d", code)
	}
	if a := ouvertes(); len(a) != 0 {
		t.Fatalf("alerte non fermée : %+v", a)
	}
	w, _ := entrants.Lire(ctx, b.db, l[0].ID)
	if w.Recus != 2 || w.Refuses != 2 {
		t.Errorf("compteurs : %d reçus, %d refusés", w.Recus, w.Refuses)
	}
	// La page montre les derniers messages.
	if _, p, _ := b.get(c, page); !strings.Contains(p, "alerte terminée") || !strings.Contains(p, "nas · HTTPS") {
		t.Errorf("derniers messages absents :\n%s", extrait(p, "Derniers messages"))
	}

	// Nouveau jeton : l'ancien est refusé.
	csrf = b.csrf(c, page)
	code, corps, _ = b.post(c, page, url.Values{"csrf": {csrf}, "action": {"jeton"}, "code": {b.code(secret)}})
	if code != http.StatusOK {
		t.Fatalf("nouveau jeton : %d", code)
	}
	neuf := trouver(t, reURLHook, corps)
	neuf = neuf[strings.Index(neuf, "/hook/"):]
	if neuf == chemin {
		t.Fatal("jeton inchangé")
	}
	if code := b.envoyerHook(chemin, bas); code != http.StatusUnauthorized {
		t.Errorf("ancien jeton : %d", code)
	}

	// Désactivé : 403.
	b.post(c, page, url.Values{"csrf": {csrf}, "action": {"modifier"}, "nom": {"Kuma"}, "gravite": {"warning"},
		"fin_auto": {"0"}, "actif": {"non"}})
	if code := b.envoyerHook(neuf, bas); code != http.StatusForbidden {
		t.Errorf("désactivé : %d", code)
	}

	// Suppression (code 2FA ; sans code, le mode admin ouvert suffit).
	code, _, h := b.post(c, page, url.Values{"csrf": {csrf}, "action": {"supprimer"}, "code": {b.code(secret)}})
	if code != http.StatusSeeOther || h.Get("Location") != "/integrations" {
		t.Fatalf("suppression : %d %s", code, h.Get("Location"))
	}
	if l, _ := entrants.Lister(ctx, b.db); len(l) != 0 {
		t.Fatalf("encore là : %+v", l)
	}
	if code, _, _ := b.get(c, page); code != http.StatusNotFound {
		t.Errorf("page supprimée : %d", code)
	}
}

// Trop d'appels : au-delà de 300 par minute, 429 ; une minute plus tard, accepté.
func TestWebhookEntrantLimite(t *testing.T) {
	b := nouveauBanc(t)
	_, jeton, err := entrants.Creer(context.Background(), b.db, entrants.Webhook{Nom: "j", Format: entrants.FormatJSON,
		Gravite: "warning", FinAuto: time.Hour, Actif: true}, "admin", b.h.maintenant())
	if err != nil {
		t.Fatal(err)
	}
	corps := `{"titre":"essai","etat":"ok"}`
	n429 := 0
	for i := 0; i < 310; i++ {
		if b.envoyerHook("/hook/"+jeton, corps) == http.StatusTooManyRequests {
			n429++
		}
	}
	if n429 == 0 {
		t.Fatal("aucune limite")
	}
	b.h.avancer(2 * time.Minute)
	if code := b.envoyerHook("/hook/"+jeton, corps); code != http.StatusOK {
		t.Errorf("après une minute : %d", code)
	}
}

// Page Intégrations : familles, carte webhook, masquer et remontrer,
// séries pour la règle IntegrationEnErreur.
func TestPageIntegrations(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	if _, _, err := entrants.Creer(ctx, b.db, entrants.Webhook{Nom: "HetrixTools prod", Format: entrants.FormatHetrixTools,
		Gravite: "critical", FinAuto: time.Hour, Actif: true}, "admin", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	code, p, _ := b.get(c, "/integrations")
	if code != http.StatusOK {
		t.Fatalf("page : %d", code)
	}
	for _, m := range []string{"Agents", "Hyperviseurs", "Sauvegardes", "Vers mirador", "HetrixTools prod", "Nouveau webhook entrant", "Proxmox Backup Server", "Veeam"} {
		if !strings.Contains(p, m) {
			t.Errorf("« %s » absent", m)
		}
	}
	// Hyperviseurs et Sauvegardes sont deux familles séparées.
	if i, j := strings.Index(p, "Hyperviseurs"), strings.Index(p, ">Sauvegardes<"); i < 0 || j < 0 {
		t.Errorf("familles : hyperviseurs %d, sauvegardes %d", i, j)
	}
	// Recherche.
	if _, p, _ := b.get(c, "/integrations?q=hetrix"); !strings.Contains(p, "HetrixTools prod") || strings.Contains(p, "Olvid") {
		t.Error("recherche « hetrix » : mauvais résultat")
	}
	// Masquer une carte, puis la remontrer.
	csrf := b.csrf(c, "/integrations")
	b.post(c, "/integrations", url.Values{"csrf": {csrf}, "action": {"masquer"}, "cle": {"canal-olvid"}})
	if m := b.c.integrationsMasquees(ctx, idCompte(t, b, "admin")); !m["canal-olvid"] {
		t.Fatalf("non masquée : %v", m)
	}
	if _, p, _ := b.get(c, "/integrations"); !strings.Contains(p, "Cachées (1)") {
		t.Error("liste des cartes cachées absente")
	}
	b.post(c, "/integrations", url.Values{"csrf": {csrf}, "action": {"tout_montrer"}})
	if m := b.c.integrationsMasquees(ctx, idCompte(t, b, "admin")); len(m) != 0 {
		t.Errorf("encore masquées : %v", m)
	}
	// Anglais.
	if _, p, _ := b.get(c, "/integrations?lang=en"); p == "" {
		t.Error("page anglaise vide")
	}
}

// seriesIntegrations : seules les cartes réglées et non couvertes donnent
// une série ; erreur = 1, à regarder = 2.
func TestSeriesIntegrations(t *testing.T) {
	d := donneesIntegrations{Familles: []familleIntegration{{Cartes: []carteIntegration{
		{Cle: "a", Nom: "A", Etat: "ok"},
		{Cle: "b", Nom: "B", Etat: "erreur"},
		{Cle: "c", Nom: "C", Etat: "attention"},
		{Cle: "d", Nom: "D", Etat: "vide"},
		{Cle: "e", Nom: "E", Etat: "eteint"},
		{Cle: "f", Nom: "F", Etat: "erreur", Couverte: true},
	}}}}
	s := seriesIntegrations(d, time.Unix(1000, 0))
	if len(s) != 3 {
		t.Fatalf("%d séries : %+v", len(s), s)
	}
	attendu := map[string]float64{"a": 0, "b": 1, "c": 2}
	for _, x := range s {
		cle := x.Valeur("integration")
		if v, ok := attendu[cle]; !ok || x.Points[0].V != v {
			t.Errorf("%s : %v", cle, x.Points[0].V)
		}
	}
}

// Mesure (SPEC § 256) : temps du calcul de la page Intégrations (fond toutes
// les 2 min) ; journal seulement, pas de seuil (machines de CI variables).
func TestMesureIntegrations(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	for i := 0; i < 20; i++ {
		_, _, _ = entrants.Creer(ctx, b.db, entrants.Webhook{Nom: "w" + itoa(int64(i)), Format: entrants.FormatJSON,
			Gravite: "warning", FinAuto: time.Hour, Actif: true}, "x", b.h.maintenant())
	}
	hr, _ := http.NewRequest(http.MethodGet, "/integrations", nil)
	q := &req{r: hr, s: &auth.Session{}, t: b.h.maintenant(), l: i18n.FR}
	debut := time.Now()
	const n = 20
	for i := 0; i < n; i++ {
		_ = b.c.calculerIntegrations(ctx, q, true)
	}
	t.Logf("calculerIntegrations : %v par calcul (20 webhooks)", time.Since(debut)/n)
}
