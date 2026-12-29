// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"mirador-stack/internal/i18n"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// Santé de mirador (SPEC § 121, maquette validée le 22/11) : une carte par
// lieu, services root repérés, problèmes en bandeau, pastille du menu.
func TestPageSante(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	m := b.h.maintenant()
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le, version_agent) VALUES
		('collecteur-lan', 'approuvee', 'collecteur', 1, ?, '0.6.13'),
		('pc1', 'approuvee', 'agent', 1, ?, '0.6.13'),
		('fw', 'approuvee', 'agent', 1, ?, '')`, m.Unix(), m.Unix(), m.Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := flotte.TokenManuel(ctx, b.c.db, "fw", "admin", m); err != nil {
		t.Fatal(err)
	}
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	app := db.Appender(ctx)
	for ts := m.Add(-10 * time.Minute); !ts.After(m); ts = ts.Add(30 * time.Second) {
		_, _ = app.Append(0, labels.FromStrings("__name__", "mirador_collecteur_compagnon", "instance", "collecteur-lan", "job", "mirador-collector"), ts.UnixMilli(), 0)
		_, _ = app.Append(0, labels.FromStrings("__name__", "mirador_agent_root_age_seconds", "instance", "pc1"), ts.UnixMilli(), 300)
		_, _ = app.Append(0, labels.FromStrings("__name__", "mirador_agent_root_errors", "instance", "pc1"), ts.UnixMilli(), 0)
		_, _ = app.Append(0, labels.FromStrings("__name__", "mirador_agent_root_a_jour", "instance", "pc1"), ts.UnixMilli(), 1)
		_, _ = app.Append(0, labels.FromStrings("__name__", "mirador_agent_root_info", "instance", "pc1", "version", "0.6.13"), ts.UnixMilli(), 1)
		_, _ = app.Append(0, labels.FromStrings("__name__", "smartctl_device_smart_status", "instance", "pc1", "device", "sda"), ts.UnixMilli(), 1)
		_, _ = app.Append(0, labels.FromStrings("__name__", "node_firewall_input_rules", "instance", "pc1"), ts.UnixMilli(), 12)
	}
	_ = app.Commit()
	b.c.lecteur = alertes.NouveauLecteur(db, nil)

	// Retour du 04/12 : avec un envoi direct (fw), toutes les cartes des
	// agents sont lues. Les cases du haut sont retirées (SPEC § 270) : la
	// carte « Envois directs » porte l'envoi de fw.
	d := b.c.calculerSante(ctx, m)
	envois := false
	for _, k := range d.Cartes {
		for _, l := range k.Lignes {
			envois = envois || l.Nom == "Envoi direct · fw"
		}
	}
	if !envois {
		t.Error("envoi direct de fw absent des cartes")
	}
	// Bandeau « à regarder » (SPEC § 270) : chaque problème mène à sa ligne.
	ancres := map[string]bool{}
	for _, k := range d.Cartes {
		for _, l := range k.Lignes {
			ancres[l.Ancre] = l.Probleme()
		}
	}
	if len(d.Problemes) == 0 {
		t.Fatal("aucun problème dans le banc")
	}
	for _, p := range d.Problemes {
		if !ancres[p.Ancre] || p.Nom == "" || p.Texte == "" {
			t.Errorf("problème %+v : ancre vers une ligne à regarder attendue", p)
		}
	}

	code, corps, _ := b.get(c, "/mirador-health")
	if code != 200 {
		t.Fatalf("code %d", code)
	}
	for _, attendu := range []string{
		">Santé de mirador</h1>", `class="calcule-sante"`,
		// Bandeau en liste cliquable, résumé dans l'en-tête des cartes, schéma replié (SPEC § 270).
		`<ul class="problemes-sante"><li><b>`, `<a href="#sante-`, `class="resume-sante"`, `<details class="duo-repli">`,
		"Serveur · mirador", "Collecteur · collecteur-lan", "Agents des machines", "Envois directs des équipements",
		"mirador-server", "mirador-maj-serveur", "Réception des données", "Notifications", "Sauvegarde du serveur",
		// Compagnon absent : à regarder, avec la marche à suivre.
		"Compagnon des processus", "relancer une fois le script d&#39;installation",
		// Pas de sauvegarde : en panne.
		"aucune sauvegarde réussie",
		// Agent et assistant root expliqués côte à côte (SPEC § 124), lignes
		// séparées, détail par machine.
		`class="pastille root"`, "aucun droit root, aucun port ouvert", "aucun réseau, ne lit pas la configuration du serveur",
		">root · sans réseau</span>", "<b>Assistants root</b>", "1 / 1", "relevé le plus ancien",
		`id="par-machine"`, `href="/machines/pc1#mirador"`, "il y a 5 min · pare-feu, SMART", `<span class="pastille ok">0.6.13</span></td><td><span class="pastille ok">0.6.13</span>`,
		// Envoi direct de fw (token propre, sans agent).
		"Envoi direct · fw",
		// Filtres et repli sur téléphone.
		`data-filtre="root"`, "data-deplier-sante",
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page Santé : %q absent", attendu)
		}
	}
	for _, absent := range []string{`class="kpis kpis-sante"`, `class="puces-sante"`, `>En marche</span>
<small>`} {
		if strings.Contains(corps, absent) {
			t.Errorf("page Santé : %q encore présent", absent)
		}
	}
	if !strings.Contains(corps, `data-groupes="lan probleme"`) {
		t.Error("ligne à regarder sans le groupe « probleme »")
	}
	// Pastille du menu : reprend le dernier calcul.
	if b.c.nbSante() == 0 {
		t.Error("pastille du menu à zéro malgré des services à regarder")
	}
	if _, corps, _ := b.get(c, "/"); !strings.Contains(corps, `href="/mirador-health"`) {
		t.Error("entrée « Santé de mirador » absente du menu")
	}
}

// Calcul de fond : refait au plus toutes les 2 min (boucle de la console).
func TestTourSante(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	b.c.tourSante(ctx, b.h.maintenant())
	premier := b.c.sante.le
	if premier.IsZero() {
		t.Fatal("pas de calcul au premier tour")
	}
	b.h.avancer(time.Minute)
	b.c.tourSante(ctx, b.h.maintenant())
	if b.c.sante.le != premier {
		t.Error("recalcul avant 2 min")
	}
	b.h.avancer(2 * time.Minute)
	b.c.tourSante(ctx, b.h.maintenant())
	if b.c.sante.le.Equal(premier) {
		t.Error("pas de recalcul après 2 min")
	}
	// Sans sauvegarde : au moins un service à regarder.
	if b.c.nbSante() == 0 {
		t.Error("aucun problème compté")
	}
}

// /sante est le contrôle de vie du conteneur (serveur, healthcheck Docker) :
// aucune page de l'interface ne doit le prendre (la page s'ouvrait en JSON).
func TestSanteNePrendPasLeControleDeVie(t *testing.T) {
	for _, e := range entreesMenu {
		if e.Href == "/sante" {
			t.Errorf("entrée %q sur /sante", e.Cle)
		}
	}
}

// Temps de calcul du serveur (retour du 26/11) : total, parties triées,
// ramasse-miettes ; au-dessus de 5 % d'un cœur, la ligne passe en attention.
func TestSanteTempsDeCalcul(t *testing.T) {
	b := nouveauBanc(t)
	cpt := func(nom string, parSeconde float64, etq ...string) serieTest {
		e := append([]string{"__name__", nom, "instance", "mirador-server", "job", "mirador"}, etq...)
		return serieTest{e, func(k int) float64 { return float64(k) * 30 * parSeconde }}
	}
	b.metriquesSimulees(t, []serieTest{
		cpt("mirador_serveur_cpu_secondes_total", 0.06),
		cpt("mirador_serveur_cpu_gc_secondes_total", 0.01),
		cpt("mirador_serveur_temps_secondes_total", 0.03, "partie", "mesures"),
		cpt("mirador_serveur_temps_secondes_total", 0.005, "partie", "interface"),
	})
	l, ok := b.c.ligneCalcul(t.Context(), b.h.maintenant())
	if !ok || l.Etat != "attention" || len(l.Chiffres) != 4 {
		t.Fatalf("ligne : %+v", l)
	}
	if c := l.Chiffres[0]; c.Valeur != "6,0 %" || c.Legende != "au total" {
		t.Errorf("total : %+v", c)
	}
	if c := l.Chiffres[1]; c.Valeur != "3,0 %" || c.Legende != "réception des mesures" {
		t.Errorf("première partie : %+v", c)
	}
	if c := l.Chiffres[3]; c.Legende != "interface" {
		t.Errorf("ordre : %+v", l.Chiffres)
	}
}

// SPEC § 237 : ligne « Ramasse-miettes » (passages, mémoire allouée,
// vivante, marge, plafond) ; phrase différente quand GOMEMLIMIT réduit la
// marge ; absente tant que les séries n'existent pas (ancien serveur).
func TestSanteRamasseMiettes(t *testing.T) {
	b := nouveauBanc(t)
	if _, ok := b.c.ligneRamasseMiettes(t.Context(), b.h.maintenant()); ok {
		t.Fatal("ligne affichée sans séries")
	}
	const mio = 1 << 20
	serie := func(nom string, f func(k int) float64) serieTest {
		return serieTest{[]string{"__name__", nom, "instance", "mirador-server", "job", "mirador"}, f}
	}
	fixe := func(v float64) func(int) float64 { return func(int) float64 { return v } }
	for _, x := range []struct {
		nom      string
		objectif float64
		sous     string
	}{
		{"plafond qui décide", 217 * mio, sousRamassePlafond},
		{"GOGC qui décide", 300 * mio, sousRamasse},
	} {
		t.Run(x.nom, func(t *testing.T) {
			b := nouveauBanc(t)
			b.metriquesSimulees(t, []serieTest{
				serie("mirador_go_tas_vivant_octets", fixe(200*mio)),
				serie("mirador_go_tas_objectif_octets", fixe(x.objectif)),
				serie("mirador_go_plafond_octets", fixe(230*mio)),
				serie("mirador_go_gogc_pourcent", fixe(50)),
				// Points toutes les 30 s : 2 passages et 24 Mio par minute.
				serie("mirador_go_nettoyages_total", func(k int) float64 { return float64(k) }),
				serie("mirador_go_alloue_octets_total", func(k int) float64 { return float64(k) * 12 * mio }),
			})
			l, ok := b.c.ligneRamasseMiettes(t.Context(), b.h.maintenant())
			if !ok || l.Sous != x.sous || l.Etat != "ok" {
				t.Fatalf("ligne : %+v", l)
			}
			veut := []chiffreSante{{"2,0", "passages par minute"}, {"24,0 Mo", "alloués par minute"},
				{"200,0 Mo", "mémoire vivante"}, {tailleLisible(int64(x.objectif) - 200*mio), "marge avant nettoyage"},
				{"230,0 Mo", "plafond (GOMEMLIMIT)"}}
			if fmt.Sprint(l.Chiffres) != fmt.Sprint(veut) {
				t.Errorf("chiffres : %v, attendu %v", l.Chiffres, veut)
			}
		})
	}
}

// SPEC § 239 : GOMEMLIMIT trop près de la limite du conteneur (260 Mio sous
// 300m : le serveur tué le 18/12) → ligne à regarder, valeur conseillée.
func TestSanteGOMEMLIMITTropHaut(t *testing.T) {
	const mio = 1 << 20
	for _, x := range []struct {
		plafond float64
		etat    string
	}{{260 * mio, "attention"}, {230 * mio, "ok"}} {
		b := nouveauBanc(t)
		serie := func(nom string, v float64) serieTest {
			return serieTest{[]string{"__name__", nom, "instance", "mirador-server", "job", "mirador"}, func(int) float64 { return v }}
		}
		b.metriquesSimulees(t, []serieTest{
			serie("mirador_go_tas_vivant_octets", 150*mio),
			serie("mirador_go_tas_objectif_octets", 225*mio),
			serie("mirador_go_plafond_octets", x.plafond),
			serie("mirador_go_gogc_pourcent", 50),
			serie("mirador_go_limite_conteneur_octets", 300*mio),
		})
		l, ok := b.c.ligneRamasseMiettes(t.Context(), b.h.maintenant())
		if !ok || l.Etat != x.etat {
			t.Fatalf("plafond %.0f Mio : %+v", x.plafond/mio, l)
		}
		if x.etat == "attention" && l.Alerte != alerteGOMEMLIMIT+" 230,0 Mo)" {
			t.Errorf("alerte : %q", l.Alerte)
		}
		if c := l.Chiffres[len(l.Chiffres)-1]; c.Valeur != "300,0 Mo" || c.Legende != "limite du conteneur" {
			t.Errorf("limite : %+v", c)
		}
		if x.etat == "attention" {
			if en := texteSante(i18n.EN, l.Alerte); !strings.HasPrefix(en, "GOMEMLIMIT too close") {
				t.Errorf("anglais : %q", en)
			}
		}
	}
}

// SPEC § 240 : plafond qui décide et déjà au maximum sûr pour la limite du
// conteneur : la phrase ne doit pas conseiller de le relever seul.
func TestSanteRamasseMiettesPlafondMax(t *testing.T) {
	const mio = 1 << 20
	for _, x := range []struct {
		limite float64
		sous   string
	}{
		{300 * mio, sousRamassePlafondMax}, // 230 = maximum sûr pour 300
		{512 * mio, sousRamassePlafond},    // 440 possible : le relever aide
		{0, sousRamassePlafond},            // limite inconnue
	} {
		b := nouveauBanc(t)
		serie := func(nom string, v float64) serieTest {
			return serieTest{[]string{"__name__", nom, "instance", "mirador-server", "job", "mirador"}, func(int) float64 { return v }}
		}
		series := []serieTest{
			serie("mirador_go_tas_vivant_octets", 150*mio),
			serie("mirador_go_tas_objectif_octets", 185*mio), // < 150 × 1,5 : le plafond décide
			serie("mirador_go_plafond_octets", 230*mio),
			serie("mirador_go_gogc_pourcent", 50),
		}
		if x.limite > 0 {
			series = append(series, serie("mirador_go_limite_conteneur_octets", x.limite))
		}
		b.metriquesSimulees(t, series)
		l, ok := b.c.ligneRamasseMiettes(t.Context(), b.h.maintenant())
		if !ok || l.Etat != "ok" || l.Sous != x.sous {
			t.Errorf("limite %.0f Mio : %+v", x.limite/mio, l)
		}
		if en := texteSante(i18n.EN, l.Sous); en == l.Sous {
			t.Errorf("pas traduit : %q", en)
		}
	}
}

// Décision du 04/12 : l'objectif de 5 % est jugé sans la part « interface »
// (regarder la page la fait monter) ; le total reste affiché tel quel.
func TestSanteTempsDeCalculHorsInterface(t *testing.T) {
	cas := []struct {
		nom               string
		total, interface_ float64 // par seconde (0,052 = 5,2 %)
		etat              string
	}{
		{"au-dessus à cause de la navigation", 0.052, 0.007, "ok"},
		{"au-dessus même sans l'interface", 0.060, 0.005, "attention"},
		{"sous l'objectif", 0.040, 0.001, "ok"},
	}
	for _, x := range cas {
		t.Run(x.nom, func(t *testing.T) {
			b := nouveauBanc(t)
			cpt := func(nom string, parSeconde float64, etq ...string) serieTest {
				e := append([]string{"__name__", nom, "instance", "mirador-server", "job", "mirador"}, etq...)
				return serieTest{e, func(k int) float64 { return float64(k) * 30 * parSeconde }}
			}
			b.metriquesSimulees(t, []serieTest{
				cpt("mirador_serveur_cpu_secondes_total", x.total),
				cpt("mirador_serveur_temps_secondes_total", x.interface_, "partie", "interface"),
			})
			l, ok := b.c.ligneCalcul(t.Context(), b.h.maintenant())
			if !ok || l.Etat != x.etat {
				t.Fatalf("état %q attendu : %+v", x.etat, l)
			}
			if x.etat == "attention" && !strings.Contains(l.Alerte, "hors interface (5,5 %)") {
				t.Errorf("alerte : %q", l.Alerte)
			}
		})
	}
}

// SPEC § 157 : l'objectif est jugé sur 1 h. Une pointe de 15 min (vue sur
// le VPS le 08/12 : 6,3 % pour ~4 % en régime) ne fait plus passer la
// carte en « à regarder » ; une hausse qui dure une heure, si.
func TestSanteTempsDeCalculSurUneHeure(t *testing.T) {
	// 25 h de points toutes les 30 s : le dernier indice est 3 000.
	const dernier = 25 * 120
	cas := []struct {
		nom          string
		depuis       int     // indice où commence la hausse
		regime, haut float64 // par seconde
		etat         string
	}{
		{"pointe de 15 min", dernier - 30, 0.04, 0.07, "ok"},
		{"hausse depuis 2 h", dernier - 240, 0.04, 0.06, "attention"},
	}
	for _, x := range cas {
		t.Run(x.nom, func(t *testing.T) {
			b := nouveauBanc(t)
			cumul := func(k int) float64 { // compteur : régime, puis hausse
				if k <= x.depuis {
					return float64(k) * 30 * x.regime
				}
				return float64(x.depuis)*30*x.regime + float64(k-x.depuis)*30*x.haut
			}
			b.metriquesSimulees(t, []serieTest{
				{[]string{"__name__", "mirador_serveur_cpu_secondes_total", "instance", "mirador-server", "job", "mirador"}, cumul},
			})
			l, ok := b.c.ligneCalcul(t.Context(), b.h.maintenant())
			if !ok || l.Etat != x.etat {
				t.Fatalf("état %q attendu : %+v", x.etat, l)
			}
			// Le chiffre affiché reste celui des 15 dernières minutes.
			if c := l.Chiffres[0]; x.etat == "ok" && c.Valeur != "7,0 %" {
				t.Errorf("total sur 15 min : %+v", c)
			}
			if x.etat == "attention" && !strings.Contains(l.Alerte, "sur 1 h, hors interface (6,0 %)") {
				t.Errorf("alerte : %q", l.Alerte)
			}
		})
	}
}

// Retour du 04/12 : « Sondes du serveur · aucune sonde » alors que la page
// Sondes en listait deux (faites par le collecteur). La ligne le dit.
func TestSanteSondesDuServeurSurCollecteur(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	m := b.h.maintenant()
	_, _ = b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le) VALUES ('lan', 'approuvee', 'collecteur', 1, ?)`, m.Unix())
	ligne := func() ligneSante {
		t.Helper()
		for _, k := range b.c.calculerSante(ctx, m).Cartes {
			for _, l := range k.Lignes {
				if l.Nom == "Sondes du serveur" {
					return l
				}
			}
		}
		t.Fatal("ligne « Sondes du serveur » absente")
		return ligneSante{}
	}
	if l := ligne(); l.Sous != "aucune sonde" {
		t.Errorf("sans sonde : %q", l.Sous)
	}
	_ = flotte.EnregistrerSondes(ctx, b.c.db, []essais.Sonde{
		{Nom: "HA", Type: essais.HTTP, Cible: "https://ha.lan/", Depuis: "lan"},
		{Nom: "NAS", Type: essais.HTTP, Cible: "https://nas.lan/", Depuis: "lan"},
	}, "test", m)
	l := ligne()
	if l.Etat != "eteint" || l.Sous != "aucune sonde depuis le VPS · 2 sondes faites par les collecteurs (voir leur carte)" {
		t.Errorf("sondes sur le collecteur : %+v", l)
	}
}

// Vu le 17/12 : « 5,2 % sur 1 h » 18 min après une mise à jour (la fenêtre
// de 1 h mêlait l'ancien programme et le démarrage), pour 4 % sur 15 min.
// Serveur en marche depuis moins d'une heure : jugé sur 15 min ; moins de
// 20 min : pas jugé du tout.
func TestSanteTempsDeCalculApresDemarrage(t *testing.T) {
	const dernier = 25 * 120 // 25 h de points toutes les 30 s
	cas := []struct {
		nom      string
		enMarche time.Duration
		etat     string
		note     bool
	}{
		{"en marche depuis 18 min", 18 * time.Minute, "ok", true},
		{"en marche depuis 40 min", 40 * time.Minute, "ok", false},
		{"en marche depuis 1 h 02 : encore sur 15 min", 62 * time.Minute, "ok", false},
		{"en marche depuis 2 h", 2 * time.Hour, "attention", false},
	}
	for _, x := range cas {
		t.Run(x.nom, func(t *testing.T) {
			b := nouveauBanc(t)
			b.c.opt.Debut = b.h.maintenant().Add(-x.enMarche)
			// 8 % de 1 h à 15 min avant la fin (démarrage), 4 % ensuite.
			cumul := func(k int) float64 {
				if d := dernier - 30; k > d {
					return float64(d)*30*0.08 + float64(k-d)*30*0.04
				}
				return float64(k) * 30 * 0.08
			}
			b.metriquesSimulees(t, []serieTest{
				{[]string{"__name__", "mirador_serveur_cpu_secondes_total", "instance", "mirador-server", "job", "mirador"}, cumul},
			})
			l, ok := b.c.ligneCalcul(t.Context(), b.h.maintenant())
			if !ok || l.Etat != x.etat {
				t.Fatalf("état %q attendu : %+v", x.etat, l)
			}
			if x.etat == "attention" && !strings.Contains(l.Alerte, "sur 1 h") {
				t.Errorf("alerte : %q", l.Alerte)
			}
			if got := strings.Contains(l.Sous, "démarrage récent"); got != x.note {
				t.Errorf("note de démarrage : %q", l.Sous)
			}
		})
	}
}
