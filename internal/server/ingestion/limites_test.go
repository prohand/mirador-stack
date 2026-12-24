// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import (
	"hash/fnv"
	"strconv"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

func TestLimiteur(t *testing.T) {
	l := NouveauLimiteur(1, 3, 100)
	t0 := reception
	for i := 0; i < 3; i++ {
		if !l.Prendre("a", 1, t0) {
			t.Fatalf("requête %d refusée dans la rafale", i)
		}
	}
	if l.Prendre("a", 1, t0) {
		t.Fatal("la 4e requête doit être refusée")
	}
	if !l.Prendre("b", 1, t0) {
		t.Fatal("une autre clé a son propre seau")
	}
	if !l.Prendre("a", 1, t0.Add(1100*time.Millisecond)) {
		t.Fatal("un jeton revient après 1 s")
	}
	// Lot plus gros que le reste : passe, mais la clé doit rembourser.
	l2 := NouveauLimiteur(1, 10, 100)
	if !l2.Prendre("m", 25, t0) || l2.Prendre("m", 1, t0.Add(5*time.Second)) {
		t.Fatal("dette non respectée")
	}
	if a := l2.Attente("m"); a < 10 {
		t.Errorf("attente conseillée %d s", a)
	}
	if !l2.Prendre("m", 1, t0.Add(16*time.Second)) {
		t.Fatal("dette remboursée après 16 s")
	}
}

func TestLimiteurBorne(t *testing.T) {
	l := NouveauLimiteur(1, 2, 10)
	for i := 0; i < 10; i++ {
		l.Prendre(strconv.Itoa(i), 1, reception)
	}
	if l.Prendre("nouvelle", 1, reception) {
		t.Fatal("table pleine de seaux actifs : nouvelle clé refusée")
	}
	// Plus tard, les seaux sont pleins à nouveau : ils sont recyclés.
	if !l.Prendre("nouvelle", 1, reception.Add(time.Minute)) {
		t.Fatal("les seaux pleins doivent être recyclés")
	}
	if len(l.seaux) > 10 {
		t.Fatalf("%d clés suivies", len(l.seaux))
	}
}

func serie(nom string, labels ...string) stockage.Serie {
	s := stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: nom}}, Points: []stockage.Point{{T: 1, V: 1}}}
	for i := 0; i+1 < len(labels); i += 2 {
		s.Remplacer(labels[i], labels[i+1])
	}
	return s
}

func TestQuotas(t *testing.T) {
	q := NouveauxQuotas(LimitesSeries{ParMachine: 5, ParNom: 3, Total: 8, Inactivite: time.Hour})
	var lot []stockage.Serie
	for i := 0; i < 5; i++ {
		lot = append(lot, serie("explose", "id", strconv.Itoa(i)))
	}
	lot = append(lot, serie("normal"))
	gardees, refusees := q.Filtrer(1, lot, reception)
	if len(gardees) != 4 || refusees != 2 {
		t.Fatalf("cardinalité : gardées %d, refusées %d", len(gardees), refusees)
	}
	// Les séries déjà connues passent toujours.
	gardees, refusees = q.Filtrer(1, []stockage.Serie{serie("explose", "id", "0"), serie("normal")}, reception)
	if len(gardees) != 2 || refusees != 0 {
		t.Fatalf("séries connues : gardées %d, refusées %d", len(gardees), refusees)
	}
	// Quota par machine : 4 séries + 1 = 5, puis refus.
	gardees, refusees = q.Filtrer(1, []stockage.Serie{serie("b"), serie("c")}, reception)
	if len(gardees) != 1 || refusees != 1 || q.Actives(1) != 5 {
		t.Fatalf("quota machine : gardées %d, refusées %d, actives %d", len(gardees), refusees, q.Actives(1))
	}
	// Plafond total (8) : la machine 2 n'en obtient que 3.
	gardees, _ = q.Filtrer(2, []stockage.Serie{serie("a"), serie("b"), serie("c"), serie("d")}, reception)
	if len(gardees) != 3 {
		t.Fatalf("plafond total : %d", len(gardees))
	}
	// Après une heure de silence, les séries sont oubliées.
	q.Nettoyer(reception.Add(2 * time.Hour))
	if q.Actives(1) != 0 || q.total != 0 || len(q.machines) != 0 {
		t.Fatalf("nettoyage : actives %d, total %d", q.Actives(1), q.total)
	}
}

// Deux séries préparées pour avoir la même empreinte FNV-1a 64 bits (sans
// secret) : la seconde passait tous les plafonds comme « déjà connue ».
func TestQuotasEmpreinteCle(t *testing.T) {
	const v1, v2 = "MjYOffrx04B", "VQ1EEWxp4YK"
	fnv1a := func(v string) uint64 {
		h := fnv.New64a()
		_, _ = h.Write([]byte("A\xff" + v)) // « A » : première étiquette, triée avant __name__
		return h.Sum64()
	}
	if fnv1a(v1) != fnv1a(v2) {
		t.Fatal("exemple faux : les deux valeurs doivent avoir la même empreinte FNV-1a")
	}
	q := NouveauxQuotas(LimitesSeries{ParMachine: 1, ParNom: 1, Total: 1, Inactivite: time.Hour})
	gardees, refusees := q.Filtrer(1, []stockage.Serie{serie("m", "A", v1), serie("m", "A", v2)}, reception)
	if len(gardees) != 1 || refusees != 1 || q.Actives(1) != 1 {
		t.Fatalf("gardées %d, refusées %d, actives %d", len(gardees), refusees, q.Actives(1))
	}
	// La série connue passe toujours.
	if g, r := q.Filtrer(1, []stockage.Serie{serie("m", "A", v1)}, reception); len(g) != 1 || r != 0 {
		t.Fatalf("série connue : gardées %d, refusées %d", len(g), r)
	}
}

func TestJugerHorloge(t *testing.T) {
	h := LimitesHorlogeDefaut()
	cas := []struct {
		ecart time.Duration
		dec   Decision
	}{
		{0, HeureBonne}, {20 * time.Second, HeureBonne}, {-29 * time.Second, HeureBonne},
		{2 * time.Minute, HeureCorrige}, {-9 * time.Minute, HeureCorrige},
		{11 * time.Minute, HeureRefuse}, {-time.Hour, HeureRefuse},
	}
	for _, c := range cas {
		dec, d := h.Juger(reception.Add(c.ecart), reception)
		if dec != c.dec || d != c.ecart {
			t.Errorf("écart %v : décision %d, décalage %v", c.ecart, dec, d)
		}
	}
}

// Places des sondes : seulement pour les sondes confiées au collecteur
// (SPEC § 318).
func TestQuotasSondesConfiees(t *testing.T) {
	q := NouveauxQuotas(LimitesSeries{ParMachine: 3, ParNom: 2, Total: 50, Inactivite: time.Hour, Sondes: 8000})
	q.sondesDe = func(m int64) map[string]bool { return map[string]bool{"box": true} }
	sonde := func(nom string, i int) stockage.Serie {
		return serie("mirador_sonde_succes", "job", "sondes", "sonde", nom, "n", strconv.Itoa(i))
	}
	var autres, siennes []stockage.Serie
	for i := range 200 {
		autres, siennes = append(autres, sonde("inventee", i)), append(siennes, sonde("box", i))
	}
	if g, _ := q.FiltrerDe(1, true, autres, reception); len(g) != 2 || q.sondes != 0 {
		t.Errorf("sondes d'un autre : %d gardées, %d places de sondes prises", len(g), q.sondes)
	}
	if g, _ := q.FiltrerDe(1, true, siennes, reception); len(g) != 2*SeriesParSonde+100 {
		t.Errorf("ses sondes : %d gardées", len(g))
	}
}

// Séries des sondes d'un collecteur (retour du 12/12, 1 000 sondes) :
// plafond à part, hors quota de la machine et du parc ; un agent n'y a
// pas droit ; oubliées après une heure de silence.
func TestQuotasSondesCollecteur(t *testing.T) {
	q := NouveauxQuotas(LimitesSeries{ParMachine: 3, ParNom: 2, Total: 5, Inactivite: time.Hour, Sondes: 4})
	sonde := func(i int) stockage.Serie {
		return serie("mirador_sonde_succes", "job", "sondes", "sonde", strconv.Itoa(i))
	}
	lot := []stockage.Serie{serie("a"), serie("b"), serie("c")}
	for i := range 5 {
		lot = append(lot, sonde(i))
	}
	gardees, refusees := q.FiltrerDe(1, true, lot, reception)
	if len(gardees) != 7 || refusees != 1 || q.total != 3 || q.sondes != 4 {
		t.Fatalf("collecteur : gardées %d, refusées %d, total %d, sondes %d", len(gardees), refusees, q.total, q.sondes)
	}
	// Le quota de la machine (3) reste tenu pour ses autres séries.
	if _, r := q.FiltrerDe(1, true, []stockage.Serie{serie("d")}, reception); r != 1 {
		t.Error("série ordinaire au-delà du quota du collecteur acceptée")
	}
	// Un agent : « job=sondes » compte comme une série ordinaire.
	g, r := q.FiltrerDe(2, false, []stockage.Serie{sonde(10), sonde(11), sonde(12)}, reception)
	if len(g) != 2 || r != 1 || q.sondes != 4 {
		t.Fatalf("agent : gardées %d, refusées %d (ParNom 2), sondes %d", len(g), r, q.sondes)
	}
	// Nom hors mirador_sonde_* : ordinaire même avec job=sondes.
	if !serieSonde(&lot[3], "mirador_sonde_succes") || func() bool { s := serie("x", "job", "sondes"); return serieSonde(&s, "x") }() {
		t.Error("serieSonde")
	}
	q.Nettoyer(reception.Add(2 * time.Hour))
	if q.sondes != 0 || q.total != 0 || len(q.machines) != 0 {
		t.Fatalf("nettoyage : sondes %d, total %d", q.sondes, q.total)
	}
}
