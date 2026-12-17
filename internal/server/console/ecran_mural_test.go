// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Écran mural (SPEC § 235) : une machine muette n'affiche plus ses dernières
// mesures (périmées) mais depuis quand elle se tait ; le bandeau ne dit plus
// « Tout va bien » ; un équipement sans mesure n'a pas de ligne « CPU — ».
func TestEcranMuralMuette(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	for nom, vu := range map[string]time.Time{"web1": m, "nas": m.Add(-20 * time.Minute)} {
		if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES (?, 'approuvee', 'agent', 'maison', 1, ?)`, nom, vu.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/wall")
	if strings.Contains(corps, "Tout va bien") {
		t.Error("« Tout va bien » avec une machine muette")
	}
	for _, attendu := range []string{`class="mur-general erreur"`, "1 machine ne répond plus",
		`<section class="mur-machines mur-a-regarder"><div class="mur-machine etat-muette">`, "Muette depuis ", `<span class="mur-lieu">maison</span>`,
		`<i>1 muette</i>`, `<section class="mur-machines mur-saines"><div class="mur-machine etat-ok">`,
		`<p class="mur-saines-resume"><b>1</b> machine sans souci</p>`, `data-mur-reste data-txt="… %d de plus (%d en tout)" hidden`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("écran mural : %q absent", attendu)
		}
	}
	// Aucune mesure (pas de série) : pas de jauges du tout.
	if strings.Contains(corps, `class="mur-jauges"`) {
		t.Error("jauges sans aucune mesure")
	}
	// La muette passe avant celle qui va bien.
	if strings.Index(corps, `<b class="mur-nom">nas</b>`) > strings.Index(corps, `<b class="mur-nom">web1</b>`) {
		t.Error("machine muette pas en premier")
	}
}

// Ordre naturel des noms sur le mur (SPEC § 235.7).
func TestComparerNaturel(t *testing.T) {
	ordre := []string{"a", "srv-2", "SRV-9", "srv-10", "srv-010b", "srv-100", "srv-100a", "srvb", "web1"}
	for i := 0; i+1 < len(ordre); i++ {
		if comparerNaturel(ordre[i], ordre[i+1]) >= 0 || comparerNaturel(ordre[i+1], ordre[i]) <= 0 {
			t.Errorf("%q devrait venir avant %q", ordre[i], ordre[i+1])
		}
	}
	if comparerNaturel("srv-07", "srv-7") != 0 || comparerNaturel("Nas", "nas") != 0 {
		t.Error("égalité attendue")
	}
}

// Par site (SPEC § 235.8) : choix du site en haut ; ?site=… ne garde que
// les machines du site ; tous les sites : un bloc par site, celui qui a un
// souci d'abord ; site inconnu : tous les sites.
func TestEcranMuralParSite(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	for _, x := range []struct {
		nom, site string
		vu        time.Time
	}{{"web1", "Paris", m}, {"web2", "Paris", m}, {"nas", "Lyon", m.Add(-20 * time.Minute)}, {"pc", "", m}} {
		if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES (?, 'approuvee', 'agent', ?, 1, ?)`, x.nom, x.site, x.vu.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)

	_, tous, _ := b.get(c, "/wall")
	for _, attendu := range []string{`<a href="/wall" class="actif" aria-current="page">Tous les sites</a><a href="/wall?site=Lyon">Lyon</a><a href="/wall?site=Paris">Paris</a>`,
		`data-mur-groupes`, `<div class="mur-groupe erreur"><h2 class="mur-site"><b>Lyon</b> <span>1 machine</span> <span class="mur-site-etat">1 à regarder</span>`,
		`<div class="mur-groupe ok"><h2 class="mur-site"><b>Paris</b> <span>2 machines</span> <span class="mur-site-etat">tout va bien</span>`,
		`<b>sans site</b>`, "<b>3<small> / 4</small></b>"} {
		if !strings.Contains(tous, attendu) {
			t.Errorf("tous les sites : %q absent", attendu)
		}
	}
	// Lyon (souci) avant Paris, « sans site » en dernier.
	if i, j, k := strings.Index(tous, "<b>Lyon</b>"), strings.Index(tous, "<b>Paris</b>"), strings.Index(tous, "<b>sans site</b>"); !(i < j && j < k) {
		t.Error("ordre des sites : Lyon, Paris, sans site attendu")
	}

	_, paris, _ := b.get(c, "/wall?site=Paris")
	for _, attendu := range []string{`<span class="mur-titre-site">Paris</span>`, `<a href="/wall?site=Paris" class="actif" aria-current="page">Paris</a>`,
		"<b>2<small> / 2</small></b>", `<b class="mur-nom">web2</b>`} {
		if !strings.Contains(paris, attendu) {
			t.Errorf("site Paris : %q absent", attendu)
		}
	}
	if strings.Contains(paris, `<b class="mur-nom">nas</b>`) || strings.Contains(paris, "data-mur-groupes") || strings.Contains(paris, "ne répond plus") {
		t.Error("site Paris : machine ou bandeau d'un autre site")
	}

	if _, inconnu, _ := b.get(c, "/wall?site=Nulle-part"); !strings.Contains(inconnu, "data-mur-groupes") || strings.Contains(inconnu, "mur-titre-site") {
		t.Error("site inconnu : tous les sites attendus")
	}
}

// Alertes dans les tuiles (SPEC § 235.9) : texte dans la tuile de la
// machine, 3 au plus ; la liste du haut ne garde que les autres.
func TestEcranMuralAlertesTuiles(t *testing.T) {
	b := nouveauBanc(t)
	al := func(machine, resume, g string) resumeAlerte {
		return resumeAlerte{Regle: "R", Gravite: g, Machine: machine, Resume: resume, Etat: "active"}
	}
	web1 := []resumeAlerte{al("web1", "Disque / plein à 92 %", "critical"), al("web1", "CPU élevé", "warning"), al("web1", "a3", "warning"), al("web1", "a4", "warning")}
	autre := []resumeAlerte{al("", "Application Nextcloud en panne", "critical")}
	d := donneesMur{donneesAccueil: donneesAccueil{Alertes: append(append([]resumeAlerte{}, web1...), autre...),
		Parc: []ligneParc{{Nom: "web1", Etat: "Critique", ClasseEtat: "erreur", PctCPU: -1, PctMemoire: 40, PctDisque: 92, CPU: "—"}}},
		AlertesMachine: map[string][]resumeAlerte{"web1": web1}, AutresAlertes: autre, AlertesEnTuile: true}
	w := httptest.NewRecorder()
	b.c.pages.executer(w, http.StatusOK, "ecran", Page{D: d})
	corps := w.Body.String()
	for _, attendu := range []string{`<ul class="mur-alertes-tuile"><li class="g-critical">Disque / plein à 92 %</li><li class="g-warning">CPU élevé</li><li class="g-warning">a3</li><li class="mur-alertes-plus">+ 1 autre</li></ul>`,
		"<h2>Autres alertes en cours</h2>", "Application Nextcloud en panne"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("écran mural : %q absent", attendu)
		}
	}
	// Pas de mesure : barre vide, jamais « largeur--1 » (barre pleine).
	if strings.Contains(corps, "largeur--1") {
		t.Error("barre sans valeur dessinée")
	}
	if strings.Count(corps, "Disque / plein à 92 %") != 1 {
		t.Error("alerte d'une machine aussi dans la liste du haut")
	}
}

// Barre d'une valeur infinie : pas de barre (le texte dit « — »).
func TestBarreInfinie(t *testing.T) {
	m := map[string]float64{"a": math.Inf(1), "b": math.NaN(), "c": 72}
	for _, n := range []string{"a", "b", "absent"} {
		if p, cl := barre(m, n); p != -1 || cl != "" {
			t.Errorf("%s : %d %q, -1 attendu", n, p, cl)
		}
	}
	if p, cl := barre(m, "c"); p != 72 || cl != "attention" {
		t.Errorf("c : %d %q", p, cl)
	}
}
