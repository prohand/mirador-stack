// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
)

// Comptes limités à un site ou à un groupe (SPEC § 176) : machines, alertes,
// logs et métriques du périmètre seulement ; autres pages refusées.
func TestComptePerimetre(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	m := b.h.maintenant()
	// Parc : web1 et db1 à Paris, web2 à Lyon.
	for _, x := range [][3]string{{"web1", "paris", "web"}, {"web2", "lyon", "web"}, {"db1", "paris", "bdd"}} {
		if _, err := b.db.Exec(`INSERT INTO machines(nom, statut, type, site, groupe, cree_le, vu_le) VALUES (?, 'approuvee', 'agent', ?, ?, 1, ?)`,
			x[0], x[1], x[2], m.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	// Alertes : une sur web1, une sur web2.
	ids := map[string]int64{}
	for _, n := range []string{"web1", "web2"} {
		r, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES ('CpuEleve', ?, 'warning', 'resolue', ?, ?, ?)`,
			`{"alertname":"CpuEleve","instance":"`+n+`"}`, m.Add(-2*time.Hour).UnixMilli(), m.Add(-2*time.Hour).UnixMilli(), m.Add(-time.Hour).UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		ids[n], _ = r.LastInsertId()
	}
	// Logs des trois machines.
	jx, err := journaux.Ouvrir(journaux.Options{Dossier: t.TempDir(), Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jx.Fermer() })
	b.c.opt.Logs = jx
	for _, n := range []string{"web1", "web2", "db1"} {
		_ = jx.Ecrire(ctx, []stockage.Ligne{{T: m.Add(-5 * time.Minute).UnixMilli(), Msg: "ligne de " + n, Champs: map[string]string{"host": n, "unit": "x.service"}}})
	}

	// L'admin crée lea (lecture) et la limite au site paris.
	c, secret := b.premierAdmin("admin", mdpAdmin)
	b.post(c, "/users", url.Values{"csrf": {b.csrf(c, "/users")}, "action": {"creer"}, "nom": {"lea"}, "role": {"lecture"},
		"mot_de_passe": {"mot de passe de lea"}, "code": {b.code(secret)}})
	// Sites et groupes mélangés : refusé.
	b.post(c, "/users", url.Values{"csrf": {b.csrf(c, "/users")}, "action": {"perimetre"}, "nom": {"lea"},
		"perimetre": {"site:paris", "groupe:web"}, "code": {b.code(secret)}})
	if u, _ := auth.LireUtilisateur(ctx, b.db, "lea"); u.Perimetre != "" {
		t.Fatalf("périmètre mélangé accepté : %q", u.Perimetre)
	}
	_, corps, _ := b.get(c, "/users")
	if !strings.Contains(corps, `value="site:paris"`) || !strings.Contains(corps, `value="groupe:bdd"`) {
		t.Fatal("choix des sites et groupes absent de la page Utilisateurs")
	}
	b.post(c, "/users", url.Values{"csrf": {b.csrf(c, "/users")}, "action": {"perimetre"}, "nom": {"lea"},
		"perimetre": {"site:paris"}, "code": {b.code(secret)}})
	if u, _ := auth.LireUtilisateur(ctx, b.db, "lea"); u.Perimetre != "site:paris" {
		t.Fatalf("périmètre : %q", u.Perimetre)
	}
	// Un admin ne peut pas être limité.
	if err := auth.DefinirPerimetre(ctx, b.db, "admin", "site:paris", "test", "", m); err == nil {
		t.Error("administrateur limité")
	}

	cl := b.client()
	b.post(cl, "/login", url.Values{"nom": {"lea"}, "mot_de_passe": {"mot de passe de lea"}})
	_, corps, _ = b.get(cl, "/login/2fa-setup")
	sl := strings.ReplaceAll(trouver(t, reSecret, corps), " ", "")
	b.post(cl, "/login/2fa-setup", url.Values{"csrf": {trouver(t, reCSRF, corps)}, "code": {b.code(sl)}})

	// Accueil → Machines ; pages du parc entier refusées.
	if code, _, h := b.get(cl, "/"); code != http.StatusSeeOther || h.Get("Location") != "/machines" {
		t.Errorf("accueil d'un compte limité : %d %s", code, h.Get("Location"))
	}
	for _, p := range []string{"/containers", "/applications", "/dashboards", "/settings", "/rules", "/probes", "/wall", "/data/goto?q=web2", "/fragments/home", "/ipam", "/network-map", "/network-map/export?format=json",
		cheminDisques, cheminTailleVM, cheminConnexion, cheminEcheances, cheminRapportParc, "/containers/space"} {
		if code, _, _ := b.get(cl, p); code != http.StatusForbidden {
			t.Errorf("compte limité : GET %s → %d, 403 attendu", p, code)
		}
	}
	code, corps, _ := b.get(cl, "/machines")
	if code != http.StatusOK || !strings.Contains(corps, "web1") || !strings.Contains(corps, "db1") || strings.Contains(corps, "web2") || strings.Contains(corps, "lyon") {
		t.Errorf("liste des machines : %d, web1/db1 seulement attendus", code)
	}
	if strings.Contains(corps, `href="/containers"`) || strings.Contains(corps, `href="/settings"`) || strings.Contains(corps, `href="/disks"`) || strings.Contains(corps, `href="/deadlines"`) {
		t.Error("menu complet montré à un compte limité")
	}
	if code, _, _ := b.get(cl, "/machines/web2"); code != http.StatusNotFound {
		t.Errorf("fiche hors périmètre : %d", code)
	}
	if code, _, _ := b.get(cl, "/machines/web1"); code != http.StatusOK {
		t.Errorf("fiche du périmètre : %d", code)
	}
	// Collecteurs (SPEC § 274) : celui de Paris relève aussi un équipement de
	// Lyon, celui de Lyon relève web1. Aucun nom hors du périmètre.
	for nom, site := range map[string]string{"coll-paris": "paris", "coll-lyon": "lyon", "imprimante-lyon": "lyon", "imprimante-paris": "paris"} {
		sorte := "agent"
		if strings.HasPrefix(nom, "coll") {
			sorte = "collecteur"
		}
		if _, err := b.db.Exec(`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES (?, 'approuvee', ?, ?, 1, ?)`, nom, sorte, site, m.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	for eq, coll := range map[string]string{"imprimante-lyon": "coll-paris", "imprimante-paris": "coll-paris", "web1": "coll-lyon"} {
		if _, err := b.db.Exec(`INSERT INTO equipements_collecteur(machine_id, collecteur_id, rattache_le, rattache_par)
			SELECT e.id, c.id, 1, 'test' FROM machines e, machines c WHERE e.nom = ? AND c.nom = ?`, eq, coll); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"/machines", "/machines?vue=liste", "/machines/web1", "/machines/coll-paris"} {
		code, corps, _ := b.get(cl, p)
		if code != http.StatusOK || strings.Contains(corps, "coll-lyon") || strings.Contains(corps, "imprimante-lyon") {
			i := max(strings.Index(corps, "coll-lyon"), strings.Index(corps, "imprimante-lyon"))
			t.Errorf("%s : %d, noms hors du périmètre montrés : %s", p, code, corps[max(0, i-200):min(len(corps), max(0, i)+40)])
		}
		if p == "/machines/coll-paris" && strings.Contains(corps, `href="#collecte"`) {
			t.Error("onglet Collecte montré à un compte limité")
		}
	}
	if _, corps, _ := b.get(c, "/machines/coll-paris"); !strings.Contains(corps, `href="#collecte"`) || !strings.Contains(corps, "imprimante-lyon") {
		t.Error("onglet Collecte de l'admin incomplet")
	}
	// Alertes.
	_, corps, _ = b.get(cl, "/alerts")
	if !strings.Contains(corps, "/alerts/"+strconv.FormatInt(ids["web1"], 10)) || strings.Contains(corps, "/alerts/"+strconv.FormatInt(ids["web2"], 10)) {
		t.Error("historique des alertes : web1 seulement attendu")
	}
	if _, corps, _ = b.get(cl, "/alerts?machine=web2"); strings.Contains(corps, "/alerts/"+strconv.FormatInt(ids["web2"], 10)) {
		t.Error("filtre sur une machine hors périmètre")
	}
	if code, _, _ := b.get(cl, "/alerts/"+strconv.FormatInt(ids["web2"], 10)); code != http.StatusNotFound {
		t.Errorf("alerte hors périmètre : %d", code)
	}
	// Compteurs du menu relus en fond (SPEC § 221) : seulement les alertes,
	// aucun compteur du parc.
	if resp, cs := b.getAvec(cl, cheminCompteursMenu, "X-Requested-With", "mirador"); resp.StatusCode != http.StatusOK ||
		!strings.Contains(string(cs), `"alertes"`) || strings.Contains(string(cs), `"sante"`) || strings.Contains(string(cs), `"machines"`) {
		t.Errorf("compteurs du menu d'un compte limité : %d %s", resp.StatusCode, cs)
	}
	// Logs : export (même chemin que la page et le direct).
	_, txt, _ := b.get(cl, "/logs/export?format=txt&periode=1h")
	if !strings.Contains(txt, "ligne de web1") || !strings.Contains(txt, "ligne de db1") || strings.Contains(txt, "ligne de web2") {
		t.Errorf("logs d'un compte limité :\n%s", txt)
	}
	if _, txt, _ = b.get(cl, "/logs/export?format=txt&periode=1h&host=web2"); strings.Contains(txt, "web2") {
		t.Error("logs d'une machine hors périmètre")
	}
	// Compte de toute la période (SPEC § 334) : mêmes machines.
	if code, txt, _ := b.get(cl, "/data/log-histogram?periode=1h"); code != http.StatusOK || !strings.Contains(txt, `data-niveaux="2|`) {
		t.Errorf("histogramme d'un compte limité : %d %.300s", code, txt)
	}
	if _, txt, _ = b.get(cl, "/data/log-histogram?periode=1h&host=web2"); !strings.Contains(txt, `data-niveaux="0|0|0"`) {
		t.Errorf("histogramme d'une machine hors périmètre : %.300s", txt)
	}
	// L'admin voit tout.
	if _, txt, _ = b.get(c, "/logs/export?format=txt&periode=1h"); !strings.Contains(txt, "ligne de web2") {
		t.Error("logs de l'admin incomplets")
	}
	// Machine déplacée à Lyon : sort du périmètre tout de suite.
	if _, err := b.db.Exec(`UPDATE machines SET site = 'lyon' WHERE nom = 'db1'`); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := b.get(cl, "/machines/db1"); code != http.StatusNotFound {
		t.Errorf("machine sortie du périmètre : %d", code)
	}
	// Retour à tout le parc (aucun choix) : plus de limite.
	b.post(c, "/users", url.Values{"csrf": {b.csrf(c, "/users")}, "action": {"perimetre"}, "nom": {"lea"}, "code": {b.code(secret)}})
	if code, _, _ := b.get(cl, "/containers"); code != http.StatusOK {
		t.Errorf("limite retirée : /containers → %d", code)
	}
}

// Métriques : le filtre du périmètre est posé sur la source (toute requête
// PromQL), et le cache partagé ne mélange pas les comptes.
func TestPerimetreMetriques(t *testing.T) {
	b := nouveauBanc(t)
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := b.h.maintenant()
	app := db.Appender(context.Background())
	for _, n := range []string{"web1", "web2", "db1"} {
		if _, err := app.Append(0, labels.FromStrings("__name__", "node_load1", "instance", n), m.Add(-time.Minute).UnixMilli(), 1); err != nil {
			t.Fatal(err)
		}
	}
	_ = app.Commit()
	source := avecNomsAnciens(db, b.c.anciensNoms, b.c.machinesRetirees)
	b.c.lecteur = alertes.NouveauLecteur(source, nil)
	ms := []flotte.InfoMachine{{Nom: "web1", Site: "paris"}, {Nom: "web2", Site: "lyon"}, {Nom: "db1", Site: "paris"}}
	limite := avecPerimetre(context.Background(), nouveauPerimetre(auth.Perimetre{Sorte: auth.PerimetreSite, Valeurs: []string{"paris"}}, ms, nil))
	vide := avecPerimetre(context.Background(), nouveauPerimetre(auth.Perimetre{Sorte: auth.PerimetreSite, Valeurs: []string{"nulle-part"}}, ms, nil))
	noms := func(es []alertes.Echantillon) string {
		var out []string
		for _, e := range es {
			out = append(out, e.Etiquettes.Get("instance"))
		}
		return strings.Join(out, ",")
	}
	// Le compte limité d'abord, puis l'admin, puis le périmètre vide :
	// chacun son résultat malgré le cache commun.
	for _, x := range []struct {
		nom     string
		ctx     context.Context
		attendu int
	}{{"limité", limite, 2}, {"admin", context.Background(), 3}, {"limité (cache)", limite, 2}, {"vide", vide, 0}} {
		for _, expr := range []string{"node_load1", `sum by (instance) (node_load1{instance=~".+"})`, `count(node_load1)`} {
			es, err := b.c.instant(x.ctx, expr, m)
			if err != nil {
				t.Fatal(err)
			}
			n := len(es)
			if expr == "count(node_load1)" {
				n = 0
				if len(es) == 1 {
					n = int(es[0].Valeur)
				}
			}
			if n != x.attendu || strings.Contains(noms(es), "web2") && x.attendu != 3 {
				t.Errorf("%s, %s : %d série(s) (%s), %d attendue(s)", x.nom, expr, n, noms(es), x.attendu)
			}
		}
	}
	// Valeurs d'étiquette (listes des tableaux) : filtrées aussi.
	q, err := source.Querier(0, m.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	vs, _, err := q.LabelValues(limite, "instance", nil)
	if err != nil || strings.Join(vs, ",") != "db1,web1" {
		t.Errorf("valeurs d'instance d'un compte limité : %v %v", vs, err)
	}
}

// Formulaire : sites OU groupes, rien = tout le parc.
func TestPerimetreDuFormulaire(t *testing.T) {
	for _, x := range []struct {
		choix   []string
		attendu string
		erreur  bool
	}{
		{nil, "", false},
		{[]string{"site:paris"}, "site:paris", false},
		{[]string{"groupe:web", "groupe:bdd"}, "groupe:web,bdd", false},
		{[]string{"site:paris", "groupe:web"}, "", true},
		{[]string{"paris"}, "", true},
	} {
		s, err := perimetreDuFormulaire(x.choix)
		if s != x.attendu || (err != nil) != x.erreur {
			t.Errorf("%v → %q, %v", x.choix, s, err)
		}
	}
	// Lecture : tri, doublons, valeurs refusées.
	if p, err := auth.LirePerimetre("groupe:web,bdd,web"); err != nil || p.Texte() != "groupe:bdd,web" {
		t.Errorf("LirePerimetre : %v %v", p, err)
	}
	trop := "site:a0"
	for i := 1; i <= 20; i++ {
		trop += ",a" + strconv.Itoa(i)
	}
	for _, s := range []string{"site:", "pays:fr", "site:a b", trop} {
		if _, err := auth.LirePerimetre(s); err == nil {
			t.Errorf("%q accepté", s)
		}
	}
	// Valeur abîmée en base : aucune machine, jamais tout le parc.
	if p := auth.PerimetreDe(auth.Utilisateur{Perimetre: "n'importe quoi"}); !p.Limite() || p.Contient("paris", "web") {
		t.Errorf("périmètre illisible : %+v", p)
	}
}

// Coût par requête d'un compte limité (grand parc de 1 500 machines) :
// périmètre construit, puis filtre « instance » des métriques.
func BenchmarkPerimetre(b *testing.B) {
	ms := make([]flotte.InfoMachine, 1500)
	for i := range ms {
		ms[i] = flotte.InfoMachine{Nom: "machine-" + strconv.Itoa(i), Site: "site-" + strconv.Itoa(i%30)}
	}
	p := auth.Perimetre{Sorte: auth.PerimetreSite, Valeurs: []string{"site-1", "site-2"}}
	b.ReportAllocs()
	for b.Loop() {
		pr := nouveauPerimetre(p, ms, nil)
		if _, _, err := pr.matcherNoms(nil); err != nil {
			b.Fatal(err)
		}
	}
}
