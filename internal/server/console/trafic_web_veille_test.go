// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
)

// Comparaison avec la veille et liste « À regarder » (SPEC § 440).
func TestTraficWebVeille(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "web1", "web2", "web3")
	// Lieu pris pour un site avant la 0.44.2 (SPEC § 463) : web1 n'en a plus
	// une requête, web3 en a encore quelques-unes ; rien à signaler.
	if _, err := b.db.Exec(`UPDATE machines SET site = 'Paris'`); err != nil {
		t.Fatal(err)
	}
	b.post(cl, "/settings/features", url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_trafic_web": {"1"}})
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fin := b.h.maintenant()
	// Requêtes par minute, hier puis depuis deux heures ; part des 5xx et
	// des réponses lentes.
	sites := []struct {
		machine, site string
		avant, apres  float64
		erreurs, lent float64
	}{{"web1", "calme.exemple.fr", 20, 20.4, 0, 0}, {"web1", "muet.exemple.fr", 10, 0, 0, 0}, {"web1", "monte.exemple.fr", 10, 50, 0, 0}, {"web1", "baisse.exemple.fr", 40, 4, 0, 0},
		{"web1", "casse.exemple.fr", 20, 20, 0.2, 0}, {"web1", "lent.exemple.fr", 20, 20, 0, 0.5}, {"web1", "petit.exemple.fr", 0.2, 0, 0, 0},
		{"web1", "Paris", 60, 0, 0, 0}, {"web3", "Paris", 60, 4, 0, 0},
		{"web2", "parti.exemple.fr", 30, 0, 0, 0}} // web2 : son journal n'est plus lu
	n := make([]float64, len(sites))
	for ts := fin.Add(-50 * time.Hour); !ts.After(fin); ts = ts.Add(time.Minute) {
		app := db.Appender(context.Background())
		pose := func(v float64, etq ...string) { _, _ = app.Append(0, labels.FromStrings(etq...), ts.UnixMilli(), v) }
		for i, s := range sites {
			if n[i] += s.avant; ts.After(fin.Add(-2 * time.Hour)) {
				n[i] += s.apres - s.avant
			}
			e := func(nom string, plus ...string) []string {
				return append([]string{"__name__", nom, "instance", s.machine, "site", s.site, "serveur", "nginx"}, plus...)
			}
			pose(n[i]*(1-s.erreurs), e("mirador_web_requetes_total", "classe", "2xx")...)
			pose(n[i]*s.erreurs, e("mirador_web_requetes_total", "classe", "5xx")...)
			pose(n[i]*(1-s.lent), e("mirador_web_duree_secondes_bucket", "le", "0.5")...)
			pose(n[i], e("mirador_web_duree_secondes_bucket", "le", "2.5")...)
			pose(n[i], e("mirador_web_duree_secondes_bucket", "le", "+Inf")...)
		}
		pose(1, "__name__", "mirador_web_source_info", "instance", "web1", "source", "fichier:/x", "serveur", "nginx", "format", "json", "etat", "lu", "duree", "1", "hote", "1")
		if err := app.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	lire := func(p string) []string {
		q := &req{r: httptest.NewRequest("GET", "/web-traffic?periode="+p, nil), t: fin}
		var l []string
		d := b.c.donneesTraficWeb(q)
		for _, x := range d.ARegarder {
			l = append(l, x.Titre+" "+strings.TrimSuffix(x.Site, ".exemple.fr"))
		}
		return append(l, d.Ecart)
	}
	if got := strings.Join(lire("1h"), " | "); got != "Ne reçoit plus rien muet | Erreurs du serveur casse | Beaucoup plus de requêtes monte | Beaucoup moins de requêtes baisse | Réponses lentes lent | stable · hier à la même heure : 7\u202f200" {
		t.Errorf("1 h : %s", got)
	}
	// 24 h : deux heures de silence ne suffisent pas.
	if got := strings.Join(lire("24h"), " | "); got != "Erreurs du serveur casse | Réponses lentes lent | stable · les 24 h d'avant : 216 k" {
		t.Errorf("24 h : %s", got)
	}
	// 7 jours : les relevés ne couvrent pas la semaine d'avant, aucun écart.
	if got := strings.Join(lire("7j"), " | "); got != "Erreurs du serveur casse | Réponses lentes lent | " {
		t.Errorf("7 j : %s", got)
	}
	_, corps, _ := b.get(cl, "/web-traffic")
	pageContient(t, corps, []string{"À regarder", "× 5</small>", "20,0 % des réponses sont des 5xx", "/web-traffic?site=muet.exemple.fr"}, []string{"petit.exemple.fr", "parti.exemple.fr"})
	// Rechargé en fond : les mêmes chiffres, sans la carte ni les classements.
	pageContient(t, corps, []string{`data-rafraichir="/fragments/web-traffic" data-intervalle="60"`}, nil)
	_, frag, _ := b.get(cl, "/fragments/web-traffic")
	pageContient(t, frag, []string{"À regarder", "kpi-valeur"}, []string{"<html", "classements", "data-courbe", "tw-tab"})
	_, frag, _ = b.get(cl, "/fragments/web-traffic?partie=sites")
	pageContient(t, frag, []string{"tw-tab", "× 5</small>"}, []string{"<html", "À regarder", "data-courbe"})
	_, corps, _ = b.get(cl, "/web-traffic?periode=24h")
	pageContient(t, corps, nil, []string{"data-rafraichir=\"/fragments/web"})
	// Site muet choisi : la page est vide, mais elle dit pourquoi.
	_, corps, _ = b.get(cl, "/web-traffic?site=muet.exemple.fr")
	pageContient(t, corps, []string{"Aucune requête reçue sur la période", "Ne reçoit plus rien"}, nil)

	// « Masquer » (SPEC § 542) : la ligne passe dans « Masqués », les autres restent.
	action := func(a string) {
		b.post(cl, "/web-traffic/hide", url.Values{"csrf": {b.csrf(cl, "/web-traffic")}, "action": {a}, "genre": {"lent"}, "machine": {"web1"}, "site": {"lent.exemple.fr"}, "serveur": {"nginx"}, "retour": {"/web-traffic"}})
	}
	action("masquer")
	if got := strings.Join(lire("24h"), " | "); !strings.HasPrefix(got, "Erreurs du serveur casse | stable") {
		t.Errorf("masqué : %s", got)
	}
	_, corps, _ = b.get(cl, "/web-traffic?periode=24h")
	pageContient(t, corps, []string{`id="tw-masquees"`, "Remettre : Réponses lentes, lent.exemple.fr", "masqué sans date de fin", "Masquer : Erreurs du serveur, casse.exemple.fr"}, []string{"Masquer : Réponses lentes"})
	action("remettre")
	if got := strings.Join(lire("24h"), " | "); !strings.Contains(got, "Réponses lentes lent") {
		t.Errorf("remis : %s", got)
	}
	if err := auth.CreerUtilisateur(t.Context(), b.db, "lea", auth.RoleLecture, "mot de passe de lea", "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	lea := b.client()
	b.post(lea, "/login", url.Values{"nom": {"lea"}, "mot_de_passe": {"mot de passe de lea"}})
	_, corps, _ = b.get(lea, "/login/2fa-setup")
	sl := strings.ReplaceAll(trouver(t, reSecret, corps), " ", "")
	b.post(lea, "/login/2fa-setup", url.Values{"csrf": {trouver(t, reCSRF, corps)}, "code": {b.code(sl)}})
	_, corps, _ = b.get(lea, "/web-traffic?periode=24h")
	pageContient(t, corps, []string{"Réponses lentes"}, []string{"/web-traffic/hide"})
	if code, _, _ := b.post(lea, "/web-traffic/hide", url.Values{"csrf": {b.csrf(lea, "/account")}, "action": {"masquer"}, "genre": {"lent"}, "machine": {"web1"}, "site": {"x"}}); code != 403 {
		t.Errorf("lecture : masquer → %d", code)
	}
}
