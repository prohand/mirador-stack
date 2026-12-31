// SPDX-License-Identifier: GPL-3.0-or-later

package servicesmetier

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
	essais "mirador-stack/internal/sondes"
)

// faux : séries par métrique. Le premier filtre de chaque étiquette est
// appliqué, comme la vraie base ; échec : lecture refusée si l'expression
// contient ce texte.
type faux struct {
	series map[string][]alertes.Echantillon
	echec  string
	lues   *[]string
}

var (
	reMetrique = regexp.MustCompile(`((?:node|mirador)_[a-z_]+)\{`)
	reFiltre   = regexp.MustCompile(`(instance|name|sonde)=(~?)("(?:[^"\\]|\\.)*")`)
)

func (f faux) InstantParc(_ context.Context, expr string, _ time.Time) ([]alertes.Echantillon, error) {
	if _, err := alertes.AnalyserExpr(expr); err != nil {
		return nil, err
	}
	if f.lues != nil {
		*f.lues = append(*f.lues, expr)
	}
	if f.echec != "" && strings.Contains(expr, f.echec) {
		return nil, errors.New("lecture en échec")
	}
	var out []alertes.Echantillon
	for _, x := range f.series[reMetrique.FindStringSubmatch(expr)[1]] {
		garder := true
		for _, m := range reFiltre.FindAllStringSubmatch(expr, -1) {
			v, _ := strconv.Unquote(m[3])
			if m[2] == "" {
				v = regexp.QuoteMeta(v)
			}
			garder = garder && regexp.MustCompile("^(?:"+v+")$").MatchString(x.Etiquettes.Get(m[1]))
		}
		if garder {
			out = append(out, x)
		}
	}
	return out, nil
}

func e(v float64, kv ...string) alertes.Echantillon {
	return alertes.Echantillon{Etiquettes: labels.FromStrings(kv...), Valeur: v}
}

func TestLignes(t *testing.T) {
	cs, err := LireLignes("clé sonde Home Assistant\n  conteneur docker01/mosquitto \n\nmachine pi-zigbee\n")
	if err != nil || len(cs) != 3 || !cs[0].Cle || cs[0].Nom != "Home Assistant" || cs[1].Nom != "docker01/mosquitto" || cs[2].Cle {
		t.Fatalf("%+v %v", cs, err)
	}
	if Lignes(Service{Composants: cs}) != "clé sonde Home Assistant\nconteneur docker01/mosquitto\nmachine pi-zigbee\n" {
		t.Error("aller-retour")
	}
	if err := Valider([]Service{{Nom: "Domotique", Composants: cs}}); err != nil {
		t.Error(err)
	}
	for _, mauvais := range [][]Service{
		{{Nom: "", Composants: cs}},
		{{Nom: "A", Composants: nil}},
		{{Nom: "A", Composants: []Composant{{Sorte: "conteneur", Nom: "sans-machine"}}}},
		{{Nom: "A", Composants: []Composant{{Sorte: "routeur", Nom: "x"}}}},
		{{Nom: "A", Composants: cs}, {Nom: "A", Composants: cs}},
	} {
		if Valider(mauvais) == nil {
			t.Errorf("accepté : %+v", mauvais)
		}
	}
}

func TestCalculer(t *testing.T) {
	l := faux{series: map[string][]alertes.Echantillon{
		"node_docker_container_running": {e(1, "instance", "docker01", "name", "ha"), e(1, "instance", "docker01", "name", "z2m"), e(0, "instance", "docker01", "name", "vieux")},
		"node_docker_container_healthy": {e(1, "instance", "docker01", "name", "ha"), e(0, "instance", "docker01", "name", "z2m")},
		"mirador_sonde_succes":          {e(1, "sonde", "HA"), e(0, "sonde", "Nextcloud")},
		"mirador_sonde_duree_secondes":  {e(0.041, "sonde", "HA")},
		"mirador_sonde_lente":           {e(0, "sonde", "HA")},
	}}
	muet := alertes.Alerte{Regle: "AgentMuet", Etat: alertes.Active, Gravite: alertes.Critique, Etiquettes: labels.FromStrings("instance", "nas")}
	disque := alertes.Alerte{Regle: "DisquePlein", Etat: alertes.Active, Gravite: alertes.Avertissement, Etiquettes: labels.FromStrings("instance", "pve1")}
	services := []Service{
		{Nom: "Domotique", Composants: []Composant{{Sorte: Sonde, Nom: "HA", Cle: true}, {Sorte: Conteneur, Nom: "docker01/ha", Cle: true}, {Sorte: Conteneur, Nom: "docker01/z2m"}}},
		{Nom: "Nextcloud", Composants: []Composant{{Sorte: Sonde, Nom: "Nextcloud", Cle: true}, {Sorte: Machine, Nom: "pve1"}}},
		{Nom: "Sauvegardes", Composants: []Composant{{Sorte: Machine, Nom: "pve1", Cle: true}}},
		{Nom: "Stockage", Composants: []Composant{{Sorte: Machine, Nom: "nas", Cle: true}}},
		{Nom: "Réseau", Composants: []Composant{{Sorte: Machine, Nom: "opnsense", Cle: true}, {Sorte: Conteneur, Nom: "docker01/inconnu"}}},
	}
	got := map[string]EtatService{}
	for _, x := range Calculer(context.Background(), l, []alertes.Alerte{muet, disque}, []string{"AgentMuet"}, nil, nil, services, time.Now()) {
		got[x.Nom] = x
	}
	attendus := map[string]int{"Domotique": Degrade, "Nextcloud": Panne, "Sauvegardes": Degrade, "Stockage": Panne, "Réseau": OK}
	for nom, etat := range attendus {
		if got[nom].Etat != etat {
			t.Errorf("%s : %d (%s), attendu %d — %+v", nom, got[nom].Etat, got[nom].Texte, etat, got[nom].Composants)
		}
	}
	if c := got["Domotique"].Composants; c[0].Texte != "OK · 41 ms" || c[2].Texte != "Non sain" {
		t.Errorf("composants : %+v", c)
	}
}

// Revue du 21/12 (SPEC § 274) : sonde en pause, et essais d'avant un
// changement de cible.
func TestCalculerSondesActives(t *testing.T) {
	l := faux{series: map[string][]alertes.Echantillon{"mirador_sonde_succes": {
		e(0, "sonde", "Pause", "cible", "a"),
		e(0, "sonde", "Changee", "cible", "nouvelle"), e(1, "sonde", "Changee", "cible", "ancienne"),
	}}}
	sondes := []essais.Sonde{{Nom: "Pause", Cible: "a", Pause: true}, {Nom: "Changee", Cible: "nouvelle"}}
	services := []Service{
		{Nom: "P", Composants: []Composant{{Sorte: Sonde, Nom: "Pause", Cle: true}}},
		{Nom: "C", Composants: []Composant{{Sorte: Sonde, Nom: "Changee", Cle: true}}},
	}
	x := Calculer(context.Background(), l, nil, nil, sondes, nil, services, time.Now())
	if x[0].Etat != OK || x[0].Composants[0].Classe != "info" {
		t.Errorf("sonde en pause : %+v", x[0])
	}
	if x[1].Etat != Panne {
		t.Errorf("la nouvelle cible est en échec : %+v", x[1])
	}
}

// Lecture par collecteur (SPEC § 307) : une autre machine ne peut ni répondre
// à la place d'une sonde, ni faire échouer sa lecture.
func TestCalculerParCollecteur(t *testing.T) {
	s := func(v float64, inst, nom string) alertes.Echantillon {
		return e(v, "instance", inst, "sonde", nom, "type", "http", "cible", "https://"+nom)
	}
	l := faux{series: map[string][]alertes.Echantillon{"mirador_sonde_succes": {
		s(0, "col1", "A"), e(1, "instance", "pc", "sonde", "A"), s(1, "pc", "A"), // « pc » n'est pas son collecteur
		s(1, "mirador-server", "B"),
		s(1, "col1", "Deplacee"),                   // confiée depuis à col2
		e(1, "instance", "pc", "sonde", "Absente"), // sans type ni cible : ignorée
	}}}
	sonde := func(nom, depuis string) essais.Sonde {
		return essais.Sonde{Nom: nom, Type: "http", Cible: "https://" + nom, Depuis: depuis}
	}
	sondes := []essais.Sonde{sonde("A", "col1"), sonde("B", essais.ServeurLocal), sonde("Deplacee", "col2"), sonde("Absente", "col2")}
	var services []Service
	for _, x := range sondes {
		services = append(services, Service{Nom: x.Nom, Composants: []Composant{{Sorte: Sonde, Nom: x.Nom, Cle: true}}})
	}
	etats := func(l faux) (out []int) {
		for _, x := range Calculer(context.Background(), l, nil, nil, sondes, nil, services, time.Now()) {
			out = append(out, x.Etat)
		}
		return out
	}
	if got := etats(l); fmt.Sprint(got) != fmt.Sprint([]int{Panne, OK, OK, Panne}) {
		t.Errorf("états : %v", got)
	}
	// Lecture de col1 en échec : seule A est incertaine, et garde son état.
	l.echec = `instance="col1"`
	r := Calculer(context.Background(), l, nil, nil, sondes, nil, services, time.Now())
	if r[0].Incertain != Panne || r[0].Etat != OK || r[0].Texte != "État inconnu" || r[0].AvecDernier(Panne) != Panne || r[0].AvecDernier(OK) != OK {
		t.Errorf("A : %+v", r[0])
	}
	if r[1].Incertain != OK || r[1].AvecDernier(Panne) != OK {
		t.Errorf("B : %+v", r[1])
	}
	// Élément secondaire illisible : « Dégradée » au plus.
	services = []Service{{Nom: "X", Composants: []Composant{{Sorte: Sonde, Nom: "A"}, {Sorte: Sonde, Nom: "B", Cle: true}}}}
	if x := Calculer(context.Background(), l, nil, nil, sondes, nil, services, time.Now())[0]; x.AvecDernier(Panne) != Degrade {
		t.Errorf("secondaire : %+v", x)
	}
}

// Beaucoup de noms : plusieurs requêtes, chacune sous la taille permise.
func TestLectureParPaquets(t *testing.T) {
	var lues []string
	l := faux{series: map[string][]alertes.Echantillon{}, lues: &lues}
	var cs []Composant
	for i := range 200 {
		nom := fmt.Sprintf("Sonde été n° %03d (salle.1)", i)
		l.series["mirador_sonde_succes"] = append(l.series["mirador_sonde_succes"], e(1, "sonde", nom))
		cs = append(cs, Composant{Sorte: Sonde, Nom: nom, Cle: true})
	}
	if x := Calculer(context.Background(), l, nil, nil, nil, nil, []Service{{Nom: "X", Composants: cs}}, time.Now())[0]; x.Etat != OK || x.Incertain != OK {
		t.Errorf("état %d, incertain %d", x.Etat, x.Incertain)
	}
	if len(lues) < 6 {
		t.Errorf("%d requêtes", len(lues))
	}
}

// Sonde clé sans essai (SPEC § 569) : l'alerte garde « en panne », l'écran dit
// « État inconnu » ; une vraie panne à côté reste « En panne ».
func TestCalculerSansEssai(t *testing.T) {
	l := faux{series: map[string][]alertes.Echantillon{"mirador_sonde_succes": {e(0, "sonde", "HS")}}}
	neuve := Composant{Sorte: Sonde, Nom: "Neuve", Cle: true}
	for _, x := range Calculer(context.Background(), l, nil, nil, nil, nil, []Service{
		{Nom: "neuve", Composants: []Composant{neuve}},
		{Nom: "panne", Composants: []Composant{neuve, {Sorte: Sonde, Nom: "HS", Cle: true}}},
		{Nom: "conteneur", Composants: []Composant{neuve, {Sorte: Conteneur, Nom: "docker01/parti", Cle: true}}},
	}, time.Now()) {
		seule := x.Nom == "neuve"
		if x.Etat != Panne || x.SansEssai != seule || (x.Texte == "État inconnu") != seule {
			t.Errorf("%s : %d %q sans essai %v", x.Nom, x.Etat, x.Texte, x.SansEssai)
		}
	}
}

// Machine supprimée (SPEC § 573) : plus jamais « OK » faute d'alerte.
func TestCalculerMachineSupprimee(t *testing.T) {
	cas := []struct {
		c      Composant
		etat   int
		classe string
	}{
		{Composant{Sorte: Machine, Nom: "nas", Cle: true}, OK, "ok"},
		{Composant{Sorte: Machine, Nom: "vieux", Cle: true}, Degrade, "attention"},
		{Composant{Sorte: Machine, Nom: "vieux"}, Degrade, "attention"},
		{Composant{Sorte: Conteneur, Nom: "vieux/app"}, Degrade, "attention"},
		{Composant{Sorte: Conteneur, Nom: "vieux/app", Cle: true}, Panne, "erreur"}, // comme avant
		{Composant{Sorte: Conteneur, Nom: "nas/app"}, OK, ""},                       // « Inconnu », comme avant
	}
	for _, x := range cas {
		s := []Service{{Nom: "X", Composants: []Composant{x.c}}}
		r := Calculer(context.Background(), nil, nil, nil, nil, map[string]bool{"nas": true}, s, time.Now())[0]
		supprimee := strings.HasPrefix(x.c.Nom, "vieux")
		if c := r.Composants[0]; r.Etat != x.etat || c.Classe != x.classe || c.Supprimee != supprimee || (c.Texte == "Machine supprimée") != supprimee {
			t.Errorf("%+v : %d %+v", x.c, r.Etat, c)
		}
		// Liste des machines illisible : rien n'est dit supprimé.
		if r := Calculer(context.Background(), nil, nil, nil, nil, nil, s, time.Now())[0]; r.Composants[0].Supprimee {
			t.Errorf("%+v : supprimée sans liste", x.c)
		}
	}
}
