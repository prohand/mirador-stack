// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/messagerie"
	"mirador-stack/internal/server/taches"
)

// Fenêtres : des jours entiers ; maintenant et la suite sont dedans, même
// le jour d'un changement d'heure.
func TestFenetreChrono(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip(err)
	}
	avant := fuseau.Load()
	fuseau.Store(loc)
	defer fuseau.Store(avant)
	for _, m := range []time.Time{time.Date(2026, 10, 25, 14, 10, 0, 0, loc), time.Date(2026, 12, 26, 0, 0, 0, 0, loc), time.Date(2026, 3, 29, 23, 59, 0, 0, loc)} {
		for p, n := range map[string]int{"24h": 17, "7j": 14, "30j": 8} {
			debut, fin, cases := fenetreChrono(i18n.FR, p, m)
			passe := map[string]time.Duration{"24h": 24 * time.Hour, "7j": 5 * 24 * time.Hour, "30j": 28 * 24 * time.Hour}[p]
			suite := map[string]time.Duration{"24h": 20 * time.Hour, "7j": 6 * 24 * time.Hour, "30j": 9 * 24 * time.Hour}[p]
			if len(cases) != n || m.Sub(debut) < passe || fin.Sub(m) < suite {
				t.Errorf("%s à %v : %v → %v, %d colonnes", p, m, debut, fin, len(cases))
			}
			if d := cases[n-1]; d.X+d.L < 99.99 || d.X+d.L > 100.01 {
				t.Errorf("%s : les colonnes finissent à %v %%", p, d.X+d.L)
			}
			if p != "24h" && (debut.In(loc).Hour() != 0 || fin.In(loc).Hour() != 0) {
				t.Errorf("%s à %v : pas des jours entiers : %v → %v", p, m, debut, fin)
			}
		}
	}
}

// La suite : rythme constaté, jours sans sauvegarde, heure locale gardée.
func TestProchainesSauvegardes(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip(err)
	}
	avant := fuseau.Load()
	fuseau.Store(loc)
	defer fuseau.Store(avant)
	t0 := time.Date(2026, 10, 23, 12, 0, 0, 0, loc) // vendredi, avant l'heure d'hiver
	h := func(pas time.Duration, n int, garde func(time.Time) bool) (l []taches.Execution) {
		for i := range n {
			d := time.Date(2026, 10, 23, 2, 0, 0, 0, loc).Add(-time.Duration(i) * pas)
			if garde == nil || garde(d) {
				l = append(l, taches.Execution{Debut: d, Fin: d.Add(10 * time.Minute)})
			}
		}
		return l
	}
	const jour = 24 * time.Hour
	dit := func(l *ligneTache, h []taches.Execution, fin time.Time) string {
		var s []string
		for _, p := range prochaines(l, h, t0, fin) {
			s = append(s, p.In(loc).Format("02 15:04"))
		}
		return strings.Join(s, ", ")
	}
	semaine := func(d time.Time) bool { return d.Weekday() != time.Saturday && d.Weekday() != time.Sunday }
	irregulier := []taches.Execution{{Fin: t0.Add(-time.Hour)}, {Fin: t0.Add(-9 * time.Hour)}, {Fin: t0.Add(-100 * time.Hour)}, {Fin: t0.Add(-101 * time.Hour)}, {Fin: t0.Add(-300 * time.Hour)}}
	vieille := []taches.Execution{{Fin: t0.Add(-3 * 365 * jour)}}
	for nom, x := range map[string]struct{ g, w string }{
		"chaque nuit":             {dit(&ligneTache{}, h(jour, 10, nil), t0.Add(4*jour)), "24 02:00, 25 02:00, 26 02:00, 27 02:00"},
		"lundi au vendredi":       {dit(&ligneTache{}, h(jour, 21, semaine), t0.Add(5*jour)), "26 02:00, 27 02:00, 28 02:00"},
		"annoncée, puis rythme":   {dit(&ligneTache{Prochaine: time.Date(2026, 10, 24, 3, 30, 0, 0, loc)}, h(jour, 10, nil), t0.Add(3*jour)), "24 03:30, 25 03:30, 26 03:30"},
		"annoncée, sans rythme":   {dit(&ligneTache{Prochaine: t0.Add(jour)}, nil, t0.Add(9*jour)), "24 12:00"},
		"estimée : jamais seule":  {dit(&ligneTache{Prochaine: t0.Add(jour), ProchaineEstimee: true}, nil, t0.Add(9*jour)), ""},
		"irrégulière":             {dit(&ligneTache{}, irregulier, t0.Add(9*jour)), ""},
		"irrégulière mais réglée": {dit(&ligneTache{T: taches.Tache{Periode: 7 * jour}}, irregulier, t0.Add(9*jour)), "30 11:00"},
		"toutes les 6 h, vieille": {dit(&ligneTache{T: taches.Tache{Periode: 6 * time.Hour}}, vieille, t0.Add(13*time.Hour)), "23 18:00, 24 00:00"},
	} {
		if x.g != x.w {
			t.Errorf("%s : %q, attendu %q", nom, x.g, x.w)
		}
	}
	if n := len(prochaines(&ligneTache{T: taches.Tache{Periode: time.Minute}}, h(time.Minute, 1, nil), t0, t0.Add(9*jour))); n != maxPrevues {
		t.Errorf("chaque minute : %d prévues", n)
	}
}

func TestChronologieSauvegardes(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	t0 := b.h.maintenant()
	exec := func(cle string, fin time.Time, duree time.Duration, code int) {
		b.executer(t, `INSERT INTO taches_executions(cle, fin, debut, code, octets) VALUES (?, ?, ?, ?, 2147483648)`, cle, fin.Unix(), fin.Add(-duree).Unix(), code)
	}
	for j := 1; j <= 6; j++ {
		code := 0
		if j == 3 {
			code = 2
		}
		exec("nuit", t0.Add(-time.Duration(j)*24*time.Hour), 20*time.Minute, code)
	}
	for i := 1; i <= 70; i++ { // chaque heure : 60 gardées
		exec("heure", t0.Add(-time.Duration(i)*time.Hour), time.Minute, 0)
	}
	b.executer(t, `DELETE FROM taches_executions WHERE cle = 'heure' AND fin < ?`, t0.Add(-60*time.Hour).Unix())
	tache := func(cle string, r taches.Releve, prochaine, echeance time.Time) *ligneTache {
		return &ligneTache{T: taches.Tache{Cle: cle, Releve: r}, Prochaine: prochaine, Etat: taches.Etat{Echeance: echeance}}
	}
	d := &vueSauvegardes{Lignes: []ligneSauv{
		{Nom: "<b>nuit", Machine: "pve1", Categorie: sauvRetard, Tache: tache("nuit", taches.Releve{Debut: t0.Add(-5 * time.Minute), Fin: t0.Add(-24 * time.Hour)}, time.Time{}, t0.Add(-2*time.Hour))},
		// Dernière exécution pas encore notée, bien plus longue que d'habitude.
		{Nom: "heure", Categorie: sauvAttention, EtatTexte: "Durée anormale", Tache: tache("heure", taches.Releve{Debut: t0.Add(-50 * time.Minute), Fin: t0.Add(-time.Minute)}, t0.Add(time.Hour), time.Time{})},
		{Nom: "/srv/copie.tar", Machine: "nas", Categorie: sauvOK, Fin: t0.Add(-30 * time.Hour)},
		{Nom: "jamais", Categorie: sauvInconnu, Tache: tache("jamais", taches.Releve{}, time.Time{}, time.Time{})},
	}}
	vue := func(periode string) chronoSauv {
		return b.c.chronologieSauv(ctx, &req{r: httptest.NewRequest(http.MethodGet, "/backups?chrono="+periode, nil), u: auth.Utilisateur{Nom: "admin", Role: auth.RoleAdmin}, t: t0, l: i18n.FR}, d)
	}
	classes := func(l rangChrono) string {
		var s []string
		for _, x := range slices.Concat(l.Traits, l.Points) {
			if x.X < 0 || x.Fin < x.X || x.Fin > 100 {
				t.Errorf("%s : hors du dessin : %+v", l.Nom, x)
			}
			s = append(s, x.Classe)
		}
		return strings.Join(s, " ")
	}
	v := vue("7j")
	if g := classes(v.Lignes[0]); g != "retard prevue prevue prevue prevue prevue prevue prevue ok ok ok ok ok er encours" {
		t.Errorf("nuit : %s", g)
	}
	// Une par heure : réunies, avec leur nombre.
	if g := classes(v.Lignes[1]); !strings.HasPrefix(g, "oubli prevue") || !strings.HasSuffix(g, "ok at") || v.Lignes[1].Points[0].Nb < 100 {
		t.Errorf("heure : %s ; %+v", g, v.Lignes[1].Points[0])
	}
	if classes(v.Lignes[2]) != "ok" || classes(v.Lignes[3]) != "" {
		t.Errorf("fichier, jamais vue : %q %q", classes(v.Lignes[2]), classes(v.Lignes[3]))
	}
	if len(v.Prevues) != 2 || v.Prevues[0].Nom != "heure" {
		t.Errorf("à venir : %+v", v.Prevues)
	}
	if v.Nb != 6+61+1 || v.NbEchec != 1 || v.NbInhabituel != 1 || v.Jours[0].Titre != "Aujourd'hui" || v.Jours[1].Titre != "Hier" || v.Jours[0].Passages[0].Duree != "49 min" {
		t.Errorf("total : %d, %d en échec, %d ; %+v", v.Nb, v.NbEchec, v.NbInhabituel, v.Jours[0].Passages[0])
	}
	if n := strings.Count(classes(vue("24h").Lignes[1]), "ok"); n < 23 { // toutes distinctes
		t.Errorf("24 h : %d pastilles", n)
	}
	if v := vue("autre"); !v.Choix[1].Actif {
		t.Error("période inconnue : 7 jours attendus")
	}
}

// La page : les filtres suivent, les noms sont échappés.
func TestPageChronologie(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	b.executer(t, `INSERT INTO taches(cle, nom, source, machine, periode, marge, gravite, jeton, cree_le, debut, fin, code, sauvegarde) VALUES ('ping|a', '<i>copie', 'ping', 'nas', 14400, 3600, 'warning', 'x', ?, ?, ?, 0, 1)`,
		m.Add(-240*time.Hour).Unix(), m.Add(-3*time.Hour).Unix(), m.Add(-2*time.Hour).Unix())
	_, corps, _ := b.get(cl, "/backups?q=copie&chrono=24h")
	pageContient(t, corps, []string{`data-panneau-onglet="chronologie"`, `href="/backups?chrono=30j&amp;q=copie#chronologie"`, `class="p-ok"`, `class="p-prevue`, "À venir", "1/1 réussies", "&lt;i&gt;copie : 1 exécution", "Seulement les sauvegardes choisies"}, []string{"<i>copie"})
}

// Conservation des messages (SPEC § 418) : la durée de chaque serveur, code
// 2FA pour la baisser, rien pour un compte en lecture.
func TestConservationMessagerie(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	parc := b.messagerie(t, srv)
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	const page = "/settings/retention"
	if _, corps, _ := b.get(cl, page); strings.Contains(corps, `data-cons-carte="mail"`) {
		t.Error("montrée sans serveur")
	}
	if err := ecrireReglage(ctx, b.db, messagerie.CleReglage, `[{"id":"1","genre":"mailcow","nom":"boite-lue","cle":"c","jours":10},{"id":"2","genre":"stalwart","nom":"autre","jours":7}]`, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if err := parc.Synchroniser(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := parc.Un("1").DB.Exec(`INSERT INTO messages(t, etat) VALUES (?, 'livre')`, b.h.maintenant().Add(-72*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	_, corps, _ := b.get(cl, page)
	pageContient(t, corps, []string{`data-cons-carte="mail" data-actuel-jours="10"`, "boite-lue · mailcow", "<b>3 j</b>le plus ancien", `<option value="10" selected>10 jours`, `name="jours_2"`}, nil)
	// Un seul formulaire avec les autres durées (SPEC § 420).
	jours := func(a, z string, plus ...string) string {
		v := url.Values{"csrf": {b.csrf(cl, page)}, "action": {"enregistrer"}, "jours_1": {a}, "jours_2": {z}, "brut": {"7d"}, "agrege": {"30d"}, "logs": {"30d"},
			"audit": {"365d"}, "historique": {"180d"}, "max_brut_go": {"5"}, "max_agrege_go": {"1"}, "max_logs_go": {"4"}}
		for i := 0; i < len(plus); i += 2 {
			v.Set(plus[i], plus[i+1])
		}
		b.post(cl, page, v)
		l, _ := messagerie.LireReglages(ctx, b.db)
		if l[0].Cle != "c" {
			t.Error("clé perdue")
		}
		return fmt.Sprint(l[0].Jours, l[1].Jours)
	}
	attente := func() bool {
		a, err := LireAttente(ctx, b.db)
		if err != nil {
			t.Fatal(err)
		}
		return a != nil
	}
	b.quitterModeAdmin(cl)
	if x := jours("14", "7"); x != "14 7" || b.nbAudit("mail_conservation") != 1 {
		t.Error("hausse :", x)
	}
	for quoi, plus := range map[string][]string{"sans confirmation": nil, "sans code": {"confirmer", "1"}} {
		if x := jours("3", "30", plus...); x != "14 7" {
			t.Errorf("baisse %s : %s", quoi, x)
		}
	}
	if x := jours("31", "7"); x != "14 7" {
		t.Error("31 jours :", x)
	}
	// Une durée de logs fausse : rien n'est enregistré, messages compris.
	if x := jours("20", "7", "logs", "beaucoup"); x != "14 7" {
		t.Error("à moitié enregistré :", x)
	}
	// Baisse des logs programmée ; toucher ensuite aux messages seuls ne l'annule pas.
	if x := jours("3", "30", "logs", "14d", "confirmer", "1", "code", b.code(secret)); x != "3 30" || !attente() {
		t.Error("les deux baisses :", x, attente())
	}
	if x := jours("7", "30"); x != "7 30" || !attente() {
		t.Error("messages seuls :", x, attente())
	}
	if x := jours("1", "1", "action", "defaut"); x != "7 30" {
		t.Error("valeurs par défaut :", x)
	}
	if _, corps, _ = b.get(b.connecterLecture(t), page); strings.Contains(corps, "boite-lue") {
		t.Error("compte en lecture : nom du serveur montré")
	}
}
