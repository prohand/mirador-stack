// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"github.com/prometheus/prometheus/model/labels"

	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Tests du regroupement des conteneurs en boucle (SPEC § 220). Ils
// rejouent l'incident du 14/12 : la LAPI CrowdSec distante ne répond plus,
// crowdsec plante au démarrage et redémarre en boucle, son bouncer aussi.
// Adresses d'exemple seulement (aucune adresse réelle dans les tests).

const (
	ctCrowdsec = "mailcowdockerized-crowdsec-1"
	ctBouncer  = "mailcowdockerized-cs-firewall-bouncer-1"
	sondeLAPI  = "LAPI CrowdSec"
)

// conteneursMail : conteneurs vus sur « mail » (comme les séries de l'agent).
func conteneursMail(dependsBouncer string) []InfoConteneur {
	return []InfoConteneur{
		{Machine: "mail", Nom: ctCrowdsec, Projet: "mailcowdockerized", Service: "crowdsec"},
		{Machine: "mail", Nom: ctBouncer, Projet: "mailcowdockerized", Service: "cs-firewall-bouncer", DependsOn: dependsBouncer},
		{Machine: "mail", Nom: "mailcowdockerized-postfix-mailcow-1", Projet: "mailcowdockerized", Service: "postfix-mailcow"},
		{Machine: "mail", Nom: "sauvegarde", Projet: ""},
	}
}

// bancConteneurs : aiguillage avec une sonde LAPI, des dépendances écrites à
// la main, des conteneurs et des logs simulés.
func bancConteneurs(t *testing.T, texte string, infos []InfoConteneur, errInfos error) *banc {
	t.Helper()
	b := nouveauBanc(t)
	ctx := context.Background()
	if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('sondes', ?, 0)`,
		`[{"nom":"`+sondeLAPI+`","type":"http","cible":"https://lapi.example.org/v1/heartbeat","depuis":"serveur","code":401}]`); err != nil {
		t.Fatal(err)
	}
	if texte != "" {
		if err := EcrireDepConteneurs(ctx, b.db, texte, nil, "test", b.horloge); err != nil {
			t.Fatal(err)
		}
	}
	b.g.opt.Conteneurs = func(context.Context) ([]InfoConteneur, error) { return infos, errInfos }
	b.g.opt.Logs = func(_ context.Context, r RequeteExtrait, n int) ([]string, error) {
		if r.Champs["container"] == ctCrowdsec && r.Mots == "fatal" {
			return []string{"00:16:02 fatal: crowdsec init: while initializing LAPIClient: Get \"https://lapi.example.org/v1/heartbeat\": dial tcp: i/o timeout"}, nil
		}
		if r.Champs["container"] == ctCrowdsec && r.Mots == "error" {
			return []string{"00:15:40 error: lapi unreachable"}, nil
		}
		return nil, nil
	}
	if err := b.g.recharger(ctx, true); err != nil {
		t.Fatal(err)
	}
	return b
}

func boucle(id int64, conteneur string, debut time.Time) alertes.Alerte {
	return alerte(id, "DockerConteneurEnBoucle", alertes.Avertissement, "mail", debut, "name", conteneur, "project", "mailcowdockerized")
}

func sondeKO(id int64, debut time.Time, etat string) alertes.Alerte {
	a := alerte(id, regleSonde, alertes.Critique, "serveur", debut, "sonde", sondeLAPI, "type", "http",
		"cible", "https://lapi.example.org/v1/heartbeat")
	a.Etat = etat
	if etat != alertes.Active {
		a.ActiveLe = time.Time{}
	}
	return a
}

// envoyees : alertes (règle/nom ou sonde) des messages, dans l'ordre.
func envoyees(ms []*Message) []string {
	var out []string
	for _, m := range ms {
		for _, a := range m.Actives {
			n := a.Etiquettes.Get("name")
			if n == "" {
				n = a.Etiquettes.Get("sonde")
			}
			out = append(out, a.Regle+"/"+n)
		}
	}
	return out
}

// a) LAPI en panne + crowdsec et bouncer en boucle : une seule alerte, sur la LAPI.
func TestIncidentLAPI(t *testing.T) {
	b := bancConteneurs(t, "mail/crowdsec -> sonde:LAPI CrowdSec\n", conteneursMail("crowdsec"), nil)
	t0 := b.horloge
	b.debut(sondeKO(1, t0, alertes.Active))
	b.debut(boucle(2, ctCrowdsec, t0))
	b.debut(boucle(3, ctBouncer, t0))
	ms := b.avancer(time.Minute)
	if got := envoyees(ms); len(got) != 1 || got[0] != "SondeEnEchec/"+sondeLAPI {
		t.Fatalf("une seule alerte attendue, sur la sonde : %v", got)
	}
	c := ms[0].Causes[cleAlerte(ms[0].Actives[0].Etiquettes)]
	if c.Texte != "LAPI CrowdSec injoignable → crowdsec et cs-firewall-bouncer en boucle" {
		t.Errorf("texte de la cause : %q", c.Texte)
	}
	// Dernière ligne « fatal » ou « error » du conteneur racine : la plus récente.
	if !strings.HasPrefix(c.Ligne, "00:16:02 fatal: crowdsec init") || len([]rune(c.Ligne)) > extraitLongueur {
		t.Errorf("ligne d'erreur : %q", c.Ligne)
	}
	txt := Texte(ms[0], Mise{Langue: "", Fuseau: time.UTC})
	for _, attendu := range []string{"🔗 LAPI CrowdSec injoignable → crowdsec et cs-firewall-bouncer en boucle", "Dernière erreur de " + ctCrowdsec, "fatal: crowdsec init"} {
		if !strings.Contains(txt, attendu) {
			t.Errorf("message sans %q :\n%s", attendu, txt)
		}
	}
	// Les conteneurs restent visibles, marqués impactés.
	for _, a := range b.actives[1:] {
		if r := b.g.RaisonSourdine(&a); r != "impactée par LAPI CrowdSec" {
			t.Errorf("%s : raison %q", a.Etiquettes.Get("name"), r)
		}
	}
	if got := b.g.CauseRegroupee(&b.actives[0], ""); !strings.Contains(got, "crowdsec et cs-firewall-bouncer") {
		t.Errorf("page de l'alerte : %q", got)
	}
	// Rappels et minutes suivantes : toujours rien pour les conteneurs.
	if got := envoyees(b.avancer(10 * time.Minute)); len(got) != 0 {
		t.Errorf("conteneurs envoyés plus tard : %v", got)
	}
}

// a') Déroulé réel : les conteneurs bouclent avant que la sonde ne soit
// confirmée (« pour » d'une minute). Ils attendent la cause au plus
// RetenueRacine ; la sonde confirmée, elle seule part.
func TestIncidentLAPIAttenteSonde(t *testing.T) {
	b := bancConteneurs(t, "mail/crowdsec -> sonde:LAPI CrowdSec\n", conteneursMail("crowdsec"), nil)
	t0 := b.horloge
	b.actives = append(b.actives, sondeKO(1, t0, alertes.EnAttente))
	b.debut(boucle(2, ctCrowdsec, t0))
	b.debut(boucle(3, ctBouncer, t0))
	if got := envoyees(b.avancer(time.Minute)); len(got) != 0 {
		t.Fatalf("rien avant la confirmation de la sonde : %v", got)
	}
	b.actives[0] = sondeKO(1, t0, alertes.Active)
	b.actives[0].ActiveLe = b.horloge
	b.g.Recevoir([]alertes.Evenement{{Type: "debut", Alerte: b.actives[0]}})
	if got := envoyees(b.avancer(30 * time.Second)); len(got) != 1 || got[0] != "SondeEnEchec/"+sondeLAPI {
		t.Fatalf("une seule alerte, sur la sonde : %v", got)
	}

	// La sonde reste en attente trop longtemps : les conteneurs ne sont
	// jamais perdus, ils partent seuls après RetenueRacine.
	b = bancConteneurs(t, "mail/crowdsec -> sonde:LAPI CrowdSec\n", conteneursMail("crowdsec"), nil)
	b.actives = append(b.actives, sondeKO(1, b.horloge, alertes.EnAttente))
	b.debut(boucle(2, ctCrowdsec, b.horloge))
	b.debut(boucle(3, ctBouncer, b.horloge))
	if got := envoyees(b.avancer(2 * time.Minute)); len(got) != 0 {
		t.Fatalf("trop tôt : %v", got)
	}
	if got := envoyees(b.avancer(2 * time.Minute)); len(got) != 2 {
		t.Fatalf("après %v, chaque conteneur a son alerte : %v", RetenueRacine, got)
	}
}

// b) crowdsec seul en boucle (LAPI joignable) : une alerte crowdsec, avec
// le bouncer marqué impacté (dépendance lue dans Compose).
func TestCrowdsecSeul(t *testing.T) {
	b := bancConteneurs(t, "mail/crowdsec -> sonde:LAPI CrowdSec\n", conteneursMail("crowdsec"), nil)
	b.debut(boucle(2, ctCrowdsec, b.horloge))
	b.debut(boucle(3, ctBouncer, b.horloge))
	ms := b.avancer(time.Minute)
	if got := envoyees(ms); len(got) != 1 || got[0] != "DockerConteneurEnBoucle/"+ctCrowdsec {
		t.Fatalf("une alerte crowdsec attendue : %v", got)
	}
	c := ms[0].Causes[cleAlerte(ms[0].Actives[0].Etiquettes)]
	if c.Texte != "crowdsec en boucle → cs-firewall-bouncer en boucle aussi" || c.Conteneur != ctCrowdsec {
		t.Errorf("cause : %+v", c)
	}
	if r := b.g.RaisonSourdine(&b.actives[1]); r != "impactée par crowdsec" {
		t.Errorf("bouncer : %q", r)
	}
	// Même chose sans Compose : dépendance écrite à la main (nom complet).
	b = bancConteneurs(t, "mail/cs-firewall-bouncer -> mail/"+ctCrowdsec+"\n", conteneursMail(""), nil)
	b.debut(boucle(2, ctCrowdsec, b.horloge))
	b.debut(boucle(3, ctBouncer, b.horloge))
	if got := envoyees(b.avancer(time.Minute)); len(got) != 1 || got[0] != "DockerConteneurEnBoucle/"+ctCrowdsec {
		t.Fatalf("dépendance à la main : %v", got)
	}
}

// c) Deux conteneurs sans lien en boucle : deux alertes.
func TestConteneursSansLien(t *testing.T) {
	b := bancConteneurs(t, "", conteneursMail("crowdsec"), nil)
	b.debut(boucle(2, "mailcowdockerized-postfix-mailcow-1", b.horloge))
	b.debut(boucle(3, "sauvegarde", b.horloge))
	ms := b.avancer(time.Minute)
	if got := envoyees(ms); len(got) != 2 {
		t.Fatalf("deux alertes attendues : %v", got)
	}
	for _, m := range ms {
		if len(m.Causes) != 0 {
			t.Errorf("cause inventée : %v", m.Causes)
		}
	}
}

// d) Dépendance illisible ou inconnue : comportement d'avant (une alerte
// par conteneur), dans tous les cas.
func TestDependanceIllisible(t *testing.T) {
	cas := []struct {
		nom   string
		texte string
		infos []InfoConteneur
		err   error
	}{
		{"label depends_on illisible", "", conteneursMail("!"), nil},
		{"service Compose introuvable", "", conteneursMail("crowdsec,redis"), nil},
		{"conteneur inconnu écrit à la main", "mail/cs-firewall-bouncer -> mail/inconnu\n", conteneursMail(""), nil},
		{"sonde supprimée", "mail/crowdsec -> sonde:Disparue\nmail/cs-firewall-bouncer -> mail/crowdsec\n", conteneursMail(""), nil},
		{"conteneurs illisibles", "", nil, errors.New("stockage indisponible")},
		{"regroupement coupé", "regroupement: non\n", conteneursMail("crowdsec"), nil},
		{"boucle de dépendances", "mail/crowdsec -> mail/cs-firewall-bouncer\n", conteneursMail("crowdsec"), nil},
	}
	for _, c := range cas {
		t.Run(c.nom, func(t *testing.T) {
			b := bancConteneurs(t, c.texte, c.infos, c.err)
			b.actives = append(b.actives, sondeKO(1, b.horloge, alertes.Active))
			b.debut(boucle(2, ctCrowdsec, b.horloge))
			b.debut(boucle(3, ctBouncer, b.horloge))
			got := envoyees(b.avancer(time.Minute))
			n := 0
			for _, g := range got {
				if strings.HasPrefix(g, "DockerConteneurEnBoucle/") {
					n++
				}
			}
			if n != 2 {
				t.Fatalf("une alerte par conteneur attendue : %v", got)
			}
		})
	}
}

// regrouperVite : un tour où tous les conteneurs donnés sont en boucle.
// Échoue s'il ne finit pas (sans fin, plus aucune alerte ne partirait).
func regrouperVite(t *testing.T, infos []InfoConteneur, liens []LienConteneur) (*regroupement, map[cleConteneur]labels.Labels) {
	t.Helper()
	t0 := time.Date(2026, 12, 14, 0, 15, 0, 0, time.UTC)
	var enCours []alertes.Alerte
	hash := map[cleConteneur]labels.Labels{}
	for i, x := range infos {
		a := alerte(int64(i+1), "DockerConteneurEnBoucle", alertes.Avertissement, x.Machine, t0, "name", x.Nom)
		enCours = append(enCours, a)
		hash[cleConteneur{x.Machine, x.Nom}] = a.Etiquettes
	}
	g := nouveauGraphe(DepConteneurs{Regroupement: true, Liens: liens}, infos, nil)
	fini := make(chan *regroupement, 1)
	go func() { fini <- g.regrouper(enCours) }()
	select {
	case r := <-fini:
		return r, hash
	case <-time.After(20 * time.Second):
		t.Fatal("regroupement sans fin")
		return nil, nil
	}
}

// Dépendances en étages (40 étages de 2 conteneurs, chacun dépend des deux
// du dessous) : 2^40 chemins, mais 80 conteneurs. Le tour finit, et seuls
// les deux du dernier étage gardent leur alerte.
func TestDependancesEnEtages(t *testing.T) {
	const etages = 40
	var infos []InfoConteneur
	for e := 0; e < etages; e++ {
		for i := 1; i <= 2; i++ {
			x := InfoConteneur{Machine: "m", Nom: "p-s" + strconv.Itoa(e) + "-" + strconv.Itoa(i), Projet: "p", Service: "s" + strconv.Itoa(e)}
			if e < etages-1 {
				x.DependsOn = "s" + strconv.Itoa(e+1)
			}
			infos = append(infos, x)
		}
	}
	r, hash := regrouperVite(t, infos, nil)
	for _, x := range infos {
		attendu := "impactée par s39, s39"
		if x.DependsOn == "" {
			attendu = ""
		}
		if got := r.raison(hash[cleConteneur{x.Machine, x.Nom}]); got != attendu {
			t.Errorf("%s : %q, attendu %q", x.Nom, got, attendu)
		}
	}
	if len(r.racine) != 2 {
		t.Errorf("%d causes racines", len(r.racine))
	}
}

// Trop de dépendances sur une machine : le tour finit, les conteneurs
// au-delà de maxPasCauses gardent leur alerte, et les autres machines sont
// regroupées comme avant.
func TestTropDeDependances(t *testing.T) {
	var infos []InfoConteneur
	for i := 0; i < 1000; i++ {
		n := strconv.Itoa(i)
		infos = append(infos,
			InfoConteneur{Machine: "a", Nom: "haut-" + n, Projet: "p", Service: "h", DependsOn: "b" + strings.Repeat(",b", i%500)},
			InfoConteneur{Machine: "a", Nom: "bas-" + n, Projet: "p", Service: "b"})
	}
	infos = append(infos, conteneursMail("crowdsec")...)
	r, hash := regrouperVite(t, infos, nil)
	pas, seuls := 0, 0
	for _, x := range infos[:2000] {
		raison := r.raison(hash[cleConteneur{x.Machine, x.Nom}])
		switch {
		case x.Service == "b" && raison != "":
			t.Fatalf("%s : une cause doit garder son alerte", x.Nom)
		case x.Service == "h" && raison == "":
			seuls++
		case x.Service == "h":
			pas += strings.Count(raison, ",") + 1
		}
	}
	if seuls == 0 || pas > maxPasCauses {
		t.Errorf("calcul non borné : %d conteneurs non regroupés, %d causes lues", seuls, pas)
	}
	if got := r.raison(hash[cleConteneur{"mail", ctBouncer}]); got != "impactée par crowdsec" {
		t.Errorf("autre machine : %q", got)
	}
}

// Une boucle de dépendances atteinte par plusieurs chemins : tous ceux qui
// y mènent gardent leur alerte, quel que soit l'ordre du calcul ; les
// autres conteneurs de la machine restent regroupés.
func TestBoucleDeDependancesPartagee(t *testing.T) {
	deps := map[string]string{"a": "b", "b": "c", "c": "b", "d": "c,f", "e": "f", "f": ""}
	var infos []InfoConteneur
	for s, d := range deps {
		infos = append(infos, InfoConteneur{Machine: "m", Nom: s, Projet: "p", Service: s, DependsOn: d})
	}
	r, hash := regrouperVite(t, infos, nil)
	for s := range deps {
		attendu := ""
		if s == "e" {
			attendu = "impactée par f"
		}
		if got := r.raison(hash[cleConteneur{"m", s}]); got != attendu {
			t.Errorf("%s : %q, attendu %q", s, got, attendu)
		}
	}
}

// TestAnalyserDepConteneurs : format des lignes écrites à la main.
func TestAnalyserDepConteneurs(t *testing.T) {
	d, err := AnalyserDepConteneurs("# commentaire\nregroupement: oui\n\nmail/cs-firewall-bouncer -> mail/crowdsec\n" +
		"mail/crowdsec → sonde:LAPI CrowdSec\nmail/a -> b\nmail/a -> b\n")
	if err != nil || !d.Regroupement || len(d.Liens) != 3 {
		t.Fatalf("%v %+v", err, d)
	}
	if l := d.Liens[1]; l.VersSonde != "LAPI CrowdSec" || l.Machine != "mail" || l.Conteneur != "crowdsec" || l.Ligne != 5 {
		t.Errorf("sonde : %+v", l)
	}
	if l := d.Liens[2]; l.VersMachine != "mail" || l.VersConteneur != "b" {
		t.Errorf("même machine par défaut : %+v", l)
	}
	if d, _ := AnalyserDepConteneurs("regroupement: non"); d.Regroupement {
		t.Error("regroupement: non ignoré")
	}
	for _, faux := range []string{
		"mail crowdsec -> mail/x",        // pas de « / »
		"mail/crowdsec",                  // pas de flèche
		"mail/crowdsec -> mail/crowdsec", // lui-même
		"mail/crow dsec -> mail/x",       // nom invalide
		"mail/x -> sonde:",               // sonde vide
		"regroupement: peut-être",        // ni oui ni non
		"mail/x -> autre/y z",            // nom invalide
		strings.Repeat("a", 17<<10),      // trop long
		"mail/x -> sonde:a\x01b",         // caractère de contrôle
	} {
		if _, err := AnalyserDepConteneurs(faux); err == nil {
			t.Errorf("%q accepté", faux)
		}
	}
	_, err = AnalyserDepConteneurs("mail/a -> b\nfaux\nmail/c -> d\nencore faux")
	if err == nil || !strings.Contains(err.Error(), "ligne 2") || !strings.Contains(err.Error(), "ligne 4") {
		t.Errorf("numéros de ligne : %v", err)
	}
}

// TestDepConteneursEnBase : enregistrement, audit, relecture.
func TestDepConteneursEnBase(t *testing.T) {
	db := baseTest(t)
	ctx := context.Background()
	if txt, d, err := LireDepConteneurs(ctx, db); err != nil || txt != "" || !d.Regroupement {
		t.Fatalf("défaut : %q %+v %v", txt, d, err)
	}
	refus := errors.New("sonde inconnue")
	if err := EcrireDepConteneurs(ctx, db, "mail/a -> sonde:X", func(context.Context, DepConteneurs) error { return refus }, "admin", time.Now()); !errors.Is(err, refus) {
		t.Fatalf("vérification ignorée : %v", err)
	}
	if err := EcrireDepConteneurs(ctx, db, "mail/a -> b\r\n", nil, "admin", time.Now()); err != nil {
		t.Fatal(err)
	}
	txt, d, err := LireDepConteneurs(ctx, db)
	if err != nil || txt != "mail/a -> b\n" || len(d.Liens) != 1 {
		t.Fatalf("relu : %q %+v %v", txt, d, err)
	}
	var n int
	_ = db.QueryRow(`SELECT count(*) FROM audit WHERE action = 'dependances_conteneurs'`).Scan(&n)
	if n != 1 {
		t.Errorf("audit : %d ligne(s)", n)
	}
}

// TestListeNoms : « a », « a et b », « a, b et c », au-delà de 8 : « et N autres ».
func TestListeNoms(t *testing.T) {
	cas := map[string][]string{
		"a":                                  {"a"},
		"a et b":                             {"a", "b"},
		"a, b et c":                          {"a", "b", "c"},
		"1, 2, 3, 4, 5, 6, 7, 8 et 2 autres": {"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"},
	}
	for attendu, noms := range cas {
		if got := listeNoms("", noms); got != attendu {
			t.Errorf("%v : %q", noms, got)
		}
	}
}

// BenchmarkRegrouper : un tour de l'aiguillage sur un grand parc (100
// machines × 20 conteneurs Compose en chaîne, 10 % en boucle, une sonde
// en échec). Mesure du 14/12 (SPEC § 220).
func BenchmarkRegrouper(b *testing.B) {
	var infos []InfoConteneur
	var enCours []alertes.Alerte
	t0 := time.Date(2026, 12, 14, 0, 15, 0, 0, time.UTC)
	liens := []LienConteneur{}
	for m := 0; m < 100; m++ {
		machine := "m" + strconv.Itoa(m)
		for c := 0; c < 20; c++ {
			x := InfoConteneur{Machine: machine, Nom: "p-s" + strconv.Itoa(c) + "-1", Projet: "p", Service: "s" + strconv.Itoa(c)}
			if c > 0 {
				x.DependsOn = "s" + strconv.Itoa(c-1)
			}
			infos = append(infos, x)
			if c < 2 {
				enCours = append(enCours, alerte(int64(m*20+c), "DockerConteneurEnBoucle", alertes.Avertissement, machine, t0, "name", x.Nom))
			}
		}
		liens = append(liens, LienConteneur{Machine: machine, Conteneur: "s0", VersSonde: "api"})
	}
	enCours = append(enCours, alerte(99999, regleSonde, alertes.Critique, "serveur", t0, "sonde", "api"))
	b.ReportAllocs()
	b.Run("graphe", func(b *testing.B) {
		for b.Loop() {
			nouveauGraphe(DepConteneurs{Regroupement: true, Liens: liens}, infos, map[string]bool{"api": true})
		}
	})
	g := nouveauGraphe(DepConteneurs{Regroupement: true, Liens: liens}, infos, map[string]bool{"api": true})
	b.Run("tour", func(b *testing.B) {
		for b.Loop() {
			r := g.regrouper(enCours)
			if len(r.impactee) != 200 {
				b.Fatalf("%d impactées", len(r.impactee))
			}
		}
	})
}
