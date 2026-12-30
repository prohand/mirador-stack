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

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Page Règles (SPEC § 564) : chaque règle dans la bonne partie, groupes sans
// rien à surveiller repliés en bas, alertes de la semaine, filtres comptés
// parmi les règles trouvées, haut de la page d'une règle.

// banc564 : une mesure « vue » et des règles de chaque origine.
func banc564(t *testing.T) *banc {
	t.Helper()
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m := b.h.maintenant()
	app := db.Appender(context.Background())
	_, _ = app.Append(0, labels.FromStrings("__name__", "vue", "instance", "web1"), m.Add(-time.Minute).UnixMilli(), 1)
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	regle := func(nom, groupe, expr, origine string) alertes.Regle {
		return alertes.Regle{Nom: nom, Groupe: groupe, Expr: expr, Gravite: alertes.Critique, Active: true, Origine: origine,
			Intervalle: alertes.Duree(time.Minute)}
	}
	if _, err := alertes.Enregistrer(t.Context(), b.c.db, []alertes.Regle{
		regle("MaRegle", "hote", "vue > 1", "interface"),
		regle("RegleImportee", "sources_muettes", "vue > 2", "vmalert:equipements.yml"),
		regle("AgentMuet", "hote", "vue > 3", "mirador"),
		regle("LinuxCpuEleve", "modele_linux", "vue > 4", "modele:linux"),
		regle("NasVolumePlein", "modele_synology", "volume_nas > 1", "modele:synology"),
	}, "test", m); err != nil {
		t.Fatal(err)
	}
	b.c.opt.Alertes, err = alertes.Nouveau(t.Context(), alertes.Options{DB: b.c.db, Donnees: db, Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	j := func(n float64) int64 { return m.Add(-time.Duration(n * 24 * float64(time.Hour))).UnixMilli() }
	for _, a := range []struct {
		regle, etat          string
		debut, active_, fin_ int64
	}{
		{"MaRegle", "resolue", j(2), j(2), j(1.9)},     // dans la semaine
		{"MaRegle", "active", j(20), j(20), 0},         // ouverte depuis 20 jours : comptée
		{"MaRegle", "resolue", j(10), j(10), j(6)},     // finie dans la semaine : comptée
		{"MaRegle", "resolue", j(30), j(30), j(29)},    // finie avant
		{"MaRegle", "en_attente", j(0.1), 0, 0},        // jamais passée en alerte
		{"RegleImportee", "resolue", j(9), j(9), j(8)}, // finie avant
	} {
		if _, err := b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES (?, '{"instance":"web1"}', 'critical', ?, ?, ?, ?)`,
			a.regle, a.etat, a.debut, a.active_, a.fin_); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

// entre : texte entre deux repères de la page.
func entre(t *testing.T, corps, de, a string) string {
	t.Helper()
	_, x, ok := strings.Cut(corps, de)
	if !ok {
		t.Fatalf("%q absent", de)
	}
	x, _, _ = strings.Cut(x, a)
	return x
}

func TestPartiesDesRegles(t *testing.T) {
	b := banc564(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/rules")
	mes := entre(t, corps, ">Mes règles ", ">Fournies par Mirador<")
	fournies := entre(t, corps, ">Fournies par Mirador<", ">Posées par les modèles ")
	poses := entre(t, corps, ">Posées par les modèles ", `id="regles-sans-objet"`)
	rien := entre(t, corps, `id="regles-sans-objet"`, "</section>")
	for _, x := range []struct{ ou, texte, nom string }{
		{"mes", mes, "/rules/edit/MaRegle"}, {"mes", mes, "/rules/edit/RegleImportee"}, {"mes", mes, "<strong>Sources muettes</strong>"},
		{"fournies", fournies, "/rules/edit/AgentMuet"}, {"modèles", poses, `title="LinuxCpuEleve"`}, {"rien", rien, `title="NasVolumePlein"`},
		{"rien", rien, "(1 groupe, 1 règle)"}, {"modèles", poses, `<small class="apercu-regles">CPU élevé</small>`},
		{"mes", mes, "3 alertes en 7 jours"},
	} {
		if !strings.Contains(x.texte, x.nom) {
			t.Errorf("%s : %q absent", x.ou, x.nom)
		}
	}
	// Une recherche ouvre tout : plus de partie repliée, filtres comptés
	// parmi les règles trouvées.
	_, corps, _ = b.get(c, "/rules?q=NasVolumePlein")
	if strings.Contains(corps, `id="regles-sans-objet"`) || !strings.Contains(corps, `title="NasVolumePlein"`) {
		t.Error("recherche : la règle reste cachée")
	}
	if !strings.Contains(corps, "Toutes <b>1</b>") || !strings.Contains(corps, "En alerte <b>0</b>") {
		t.Error("recherche : nombres des filtres")
	}
}

// Le chiffre « 7 jours » et la liste ouverte par son lien disent la même chose.
func TestAlertesDeLaSemaine(t *testing.T) {
	b := banc564(t)
	n, err := alertes.CompterParRegle(t.Context(), b.c.db, b.h.maintenant().AddDate(0, 0, -7))
	if err != nil || n["MaRegle"] != 3 || n["RegleImportee"] != 0 {
		t.Fatalf("comptage : %v (%v)", n, err)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/rules")
	if !strings.Contains(corps, `<a href="/alerts?regle=MaRegle&amp;jours=7#liste-historique">3</a>`) {
		t.Error("lien du chiffre absent")
	}
	compter := func(chemin string) int {
		_, corps, _ := b.get(c, chemin)
		return len(regexp.MustCompile(`n°</small>|n° \d+</small>`).FindAllString(entre(t, corps, `id="liste-historique"`, "</details>"), -1))
	}
	if v := compter("/alerts?regle=MaRegle&jours=7"); v != 3 {
		t.Errorf("liste sur 7 jours : %d alertes, attendu 3", v)
	}
	if v := compter("/alerts?regle=MaRegle"); v != 5 {
		t.Errorf("liste entière : %d alertes, attendu 5", v)
	}
	// Période seule, sans règle : ignorée.
	if _, corps, _ := b.get(c, "/alerts?jours=7"); strings.Contains(corps, "sur 7 jours</strong>") {
		t.Error("période sans règle")
	}
}

func TestEtatDeLaRegle(t *testing.T) {
	b := banc564(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/rules/edit/MaRegle")
	etat := entre(t, corps, `id="etat-regle"`, `id="dernieres-alertes"`)
	for _, x := range []string{"Créée ici", "3 alertes</a>", `value="desactiver"`, "jours=7"} {
		if !strings.Contains(etat, x) {
			t.Errorf("état : %q absent", x)
		}
	}
	if _, corps, _ := b.get(c, "/rules/edit/RegleImportee"); !strings.Contains(corps, "Importée d'une autre supervision") {
		t.Error("origine de la règle importée")
	}
	if _, corps, _ := b.get(c, "/rules/new"); strings.Contains(corps, `id="etat-regle"`) {
		t.Error("nouvelle règle : pas d'état")
	}
	// Désactiver depuis la page de la règle : on y revient.
	csrf := b.csrf(c, "/rules/edit/MaRegle")
	code, _, ent := b.post(c, "/rules/action", url.Values{"csrf": {csrf}, "action": {"desactiver"}, "nom": {"MaRegle"}, "page": {"regle"}})
	if code != http.StatusSeeOther || !strings.HasPrefix(ent.Get("Location"), "/rules/edit/MaRegle") {
		t.Errorf("retour : %d %q", code, ent.Get("Location"))
	}
	if _, corps, _ := b.get(c, "/rules/edit/MaRegle"); !strings.Contains(corps, `value="activer"`) {
		t.Error("règle toujours active")
	}
	// Supprimer : la page n'existe plus, retour à la liste.
	_, _, ent = b.post(c, "/rules/action", url.Values{"csrf": {csrf}, "action": {"supprimer"}, "nom": {"MaRegle"}, "page": {"regle"}})
	if l := ent.Get("Location"); !strings.HasPrefix(l, "/rules") || strings.HasPrefix(l, "/rules/edit") {
		t.Errorf("retour après suppression : %q", l)
	}
}

// Compte limité à certaines machines : ni la liste ni la page d'une règle
// (leurs chiffres comptent tout le parc) ; la liste des alertes ouverte par
// le lien « 7 jours » ne montre que ses machines.
func TestReglesCompteLimite(t *testing.T) {
	b := banc564(t)
	lea := b.compteLimite()
	for _, p := range []string{"/rules", "/rules/edit/MaRegle"} {
		if code, corps, _ := b.get(lea, p); code != http.StatusForbidden || strings.Contains(corps, "MaRegle") {
			t.Errorf("%s : %d", p, code)
		}
	}
	if _, corps, _ := b.get(lea, "/alerts?regle=MaRegle&jours=7"); strings.Contains(corps, "web1") {
		t.Error("alertes d'une machine que le compte ne voit pas")
	}
}

func TestApercuDuGroupe(t *testing.T) {
	g := groupeRegles{Nom: "modele_linux"}
	for _, n := range []string{"LinuxCpuEleve", "LinuxCpuEleve", "LinuxMemoireFaible", "LinuxRedemarre", "LinuxPareFeuOuvert", "HoteInjoignable", "PortFerme"} {
		g.Lignes = append(g.Lignes, ligneRegle{R: alertes.Regle{Nom: n}})
	}
	if v := g.apercu(i18n.FR); v != "CPU élevé, Mémoire faible, A redémarré, Pare-feu ouvert, Hôte injoignable…" {
		t.Errorf("français : %q", v)
	}
	if v := g.apercu(i18n.EN); v != "High CPU, Low memory, Restarted, Open firewall, Host unreachable…" {
		t.Errorf("anglais : %q", v)
	}
}
