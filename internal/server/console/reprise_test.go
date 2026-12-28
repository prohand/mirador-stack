// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/storage"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/servicesmetier"
)

// SPEC § 500 : écrire, rappel, « + 1 an », retirer ; rien pour un lecteur.
func TestEcheancesPerso(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	dans := func(n int) string { return b.h.maintenant().AddDate(0, 0, n).Format(time.DateOnly) }
	poster := func(v url.Values) string {
		t.Helper()
		v.Set("csrf", b.csrf(c, "/deadlines"))
		_, s, _ := b.post(c, "/deadlines", v)
		return s
	}
	page := func(u string) string { _, s, _ := b.get(c, u); return strings.ReplaceAll(s, "<wbr>", "") }
	poster(url.Values{"action": {"ecrire"}, "ech_nom": {"Licence <antivirus>"}, "ech_genre": {"licence"}, "ech_date": {dans(20)}, "ech_rappel": {"30"}, "ech_note": {"client 4242"}, "ech_auto": {"1"}})
	poster(url.Values{"action": {"ecrire"}, "ech_nom": {"Contrat fibre"}, "ech_genre": {"contrat"}, "ech_date": {dans(90)}, "ech_rappel": {"30"}})
	pageContient(t, page("/deadlines"), []string{"Licence &lt;antivirus&gt;", "client 4242", "Contrat fibre", "Licences", "renouvelé tout seul", "20 j"}, []string{"incomplète"})
	pageContient(t, page("/deadlines?genre=contrat"), []string{"Contrat fibre"}, []string{"antivirus&gt;"})
	// À plus d'un an : montrée quand même, sinon impossible à corriger.
	poster(url.Values{"action": {"ecrire"}, "ech_nom": {"Bail du local"}, "ech_genre": {"contrat"}, "ech_date": {dans(900)}, "ech_rappel": {"30"}})
	pageContient(t, page("/deadlines"), []string{"Plus tard", "Bail du local"}, nil)
	b.executer(t, `DELETE FROM echeances_perso WHERE date = ?`, dans(900))
	if l := EcheancesARappeler(t.Context(), b.c.db, b.h.maintenant()); len(l) != 1 || l[0].Jours != 20 || l[0].Genre != "licence" {
		t.Fatalf("rappels : %+v", l)
	}
	// Même nom, même genre : une seule série, sinon l'écriture est refusée.
	poster(url.Values{"action": {"ecrire"}, "ech_nom": {"Licence <antivirus>"}, "ech_genre": {"licence"}, "ech_date": {dans(25)}, "ech_rappel": {"30"}})
	if l := EcheancesARappeler(t.Context(), b.c.db, b.h.maintenant()); len(l) != 1 || l[0].Jours != 20 {
		t.Fatalf("doublon : %+v", l)
	}
	b.executer(t, `DELETE FROM echeances_perso WHERE date = ?`, dans(25))
	// Un refus garde ce qui était écrit.
	poster(url.Values{"action": {"ecrire"}, "ech_nom": {"Nom gardé"}, "ech_genre": {"contrat"}, "ech_date": {"pas une date"}, "ech_rappel": {"30"}})
	pageContient(t, page("/deadlines"), []string{"date illisible", `value="Nom gardé"`}, nil)

	es, err := flotte.EcheancesPerso(t.Context(), b.c.db)
	if err != nil || len(es) != 2 {
		t.Fatal(err, es)
	}
	id := []string{itoa(es[0].ID)}
	pageContient(t, page("/deadlines?modifier="+id[0]), []string{"Modifier une échéance", `value="client 4242"`}, nil)
	poster(url.Values{"action": {"repousser"}, "id": id})
	if e, _ := flotte.LireEcheancePerso(t.Context(), b.c.db, es[0].ID); e.Date[:4] == es[0].Date[:4] && e.Date <= es[0].Date || e.Note != "client 4242" {
		t.Errorf("repoussée : %+v", e)
	}
	poster(url.Values{"action": {"retirer"}, "id": id})
	pageContient(t, page("/deadlines"), []string{"Contrat fibre"}, []string{"antivirus&gt;"})
	pageContient(t, page("/audit"), []string{"Échéance écrite", "Échéance retirée"}, []string{"client 4242"})
}

func TestUnAnApres(t *testing.T) {
	for d, veut := range map[string]string{"2028-02-29": "2029-02-28", "2027-02-28": "2028-02-28", "2026-12-31": "2027-12-31"} {
		j, _ := time.Parse(time.DateOnly, d)
		if r := unAnApres(j).Format(time.DateOnly); r != veut {
			t.Errorf("%s : %s", d, r)
		}
	}
}

func TestServeurPartage(t *testing.T) {
	for d, veut := range map[string]string{"192.0.2.5:/export": "192.0.2.5", "nas:/volume1/web": "nas", "[2001:db8::1]:/x": "2001:db8::1", "//nas/photos": "nas",
		"root@nas:/srv": "nas", "/dev/sda1": "", "tmpfs": "", "": ""} {
		if r := serveurPartage(d); r != veut {
			t.Errorf("%q : %q", d, r)
		}
	}
}

// parcDe : table des besoins écrite à la main, « machine>besoin:raison ».
func parcDe(liens ...string) *parcLie {
	p := &parcLie{machines: map[string]flotte.InfoMachine{}, hauts: map[string][]besoin{}, bas: map[string][]besoin{}, invites: map[string][]*invite{},
		genres: map[string]string{}, sortes: map[string]string{}, ports: map[string]map[int]bool{}, conteneurs: map[string][]string{}}
	for _, l := range liens {
		a, reste, _ := strings.Cut(l, ">")
		h, raison, _ := strings.Cut(reste, ":")
		for _, n := range []string{a, h} {
			p.machines[n] = flotte.InfoMachine{Nom: n}
		}
		p.lier(a, h, raison)
	}
	return p
}

// Ordre : un hôte avant ses VM, même quand sa VM lui donne le réseau ou le
// stockage ; une boucle ne bloque rien.
func TestOrdreReprise(t *testing.T) {
	p := parcDe("fw>pve1:hote", "pve1>fw:reseau", "pve1>switch:reseau", "nas>switch:reseau", "pve1>nas:partage", "web>pve1:hote", "db>pve1:hote", "web>db:declare",
		"a>b:declare", "b>a:declare")
	p.genres["switch"], p.genres["fw"] = genreSwitch, genreRouteur
	p.sortes["ups"], p.machines["ups"] = "onduleur", flotte.InfoMachine{Nom: "ups"}
	p.ports["db"] = map[int]bool{5432: true}
	noms, etapes := p.ordre(nil)
	if len(noms) != len(p.machines) {
		t.Fatalf("machines perdues : %v", noms)
	}
	pos := func(n string) int { return slices.Index(noms, n) }
	for _, x := range [][2]string{{"ups", "switch"}, {"switch", "nas"}, {"nas", "pve1"}, {"pve1", "fw"}, {"fw", "db"}, {"db", "web"}} {
		if pos(x[0]) > pos(x[1]) {
			t.Errorf("%s après %s : %v", x[0], x[1], noms)
		}
	}
	for n, e := range map[string]int{"ups": 1, "switch": 1, "nas": 2, "pve1": 3, "fw": 3, "db": 5, "web": 6, "a": 6} {
		if etapes[n] != e {
			t.Errorf("%s : étape %d, attendu %d", n, etapes[n], e)
		}
	}
	// Le choix de l'administrateur passe avant.
	if noms, etapes = p.ordre(map[string]int{"web": 1}); etapes["web"] != 1 || pos("web") > pos("nas") {
		t.Errorf("choix : %v %v", noms, etapes)
	}
	// Tout ce qui tombe avec pve1, une fois chacun.
	var tombent []string
	for _, x := range p.tombentAvec("switch") {
		tombent = append(tombent, x.Nom)
	}
	slices.Sort(tombent)
	if !slices.Equal(tombent, []string{"db", "fw", "nas", "pve1", "web"}) {
		t.Errorf("tombent : %v", tombent)
	}
}

func bancReprise(t *testing.T) *banc {
	b, serie := bancMesures(t, "pve1", "vm-web", "nas", "seule")
	b.executer(t, `UPDATE machines SET type = 'agent', version_agent = '0.46.0', groupe = 'web'`)
	b.executer(t, `UPDATE machines SET notes = 'Clé du local chez Ana' WHERE nom = 'pve1'`)
	serie(1, "__name__", "mirador_pve_invite_info", "instance", "pve1", "id", "101", "type", "qemu", "nom", "vm-web", "noeud", "pve1")
	serie(1, "__name__", "mirador_pve_invite_info", "instance", "pve1", "id", "102", "type", "qemu", "nom", "vieille-vm", "noeud", "pve1")
	for _, id := range []string{"101", "102"} {
		serie(1, "__name__", "mirador_pve_invite_en_marche", "instance", "pve1", "id", id, "type", "qemu")
	}
	serie(1e12, "__name__", "node_filesystem_size_bytes", "instance", "vm-web", "device", "nas:/volume1/web", "fstype", "nfs4", "mountpoint", "/srv")
	serie(1, "__name__", "mirador_port_ecoute", "instance", "nas", "port", "53", "adresse", "*")
	serie(1, "__name__", "mirador_port_ecoute", "instance", "seule", "port", "53", "adresse", "127.0.0.1")
	serie(1, "__name__", "mirador_adresse_info", "instance", "pve1", "adresse", "192.0.2.10", "interface", "vmbr0", "principale", "1")
	serie(1, "__name__", "node_docker_container_running", "instance", "vm-web", "name", "nginx")
	serie(0, "__name__", "node_docker_container_running", "instance", "vm-web", "name", "conteneur-eteint")
	if err := servicesmetier.Enregistrer(t.Context(), b.c.db, []servicesmetier.Service{
		{Nom: "Site", Composants: []servicesmetier.Composant{{Sorte: servicesmetier.Conteneur, Nom: "vm-web/nginx", Cle: true}}},
		{Nom: "Photos", Composants: []servicesmetier.Composant{{Sorte: servicesmetier.Machine, Nom: "vm-web"}, {Sorte: servicesmetier.Machine, Nom: "nas", Cle: true}}},
	}, "t", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	return b
}

// SPEC § 501.
func TestPageImpact(t *testing.T) {
	b := bancReprise(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	page := func(u string) string { _, s, _ := b.get(c, u); return strings.ReplaceAll(s, "<wbr>", "") }
	pageContient(t, page("/machines/pve1/impact"), []string{"tourne sur pve1", "vieille-vm", "nginx", "Site", "En panne", "Photos", "Dégradée", "maintenance=machine"},
		[]string{"incomplète", "conteneur-eteint", "répond aux demandes DNS", "rien d&#39;autre"})
	pageContient(t, page("/machines/nas/impact"), []string{"dossier partagé de nas", "nas répond aux demandes DNS"}, []string{"vieille-vm"})
	pageContient(t, page("/machines/vm-web/impact"), []string{"Ce dont vm-web a besoin", "tourne sur pve1", "dossier partagé de nas"}, nil)
	pageContient(t, page("/machines/seule/impact"), []string{"rien d'autre ne tombe avec elle"}, []string{"DNS :"})
	pageContient(t, page("/machines/pve1"), []string{`href="/machines/pve1/impact"`}, nil)
	if _, err := notif.AjouterDependance(t.Context(), b.c.db, "machine:nas", "seule", "t", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	pageContient(t, page("/machines/seule/impact"), []string{"dépendance écrite avec seule", "dossier partagé de nas"}, nil)
	if code, _, _ := b.get(c, "/machines/inconnue/impact"); code != 404 {
		t.Error("machine inconnue :", code)
	}
}

// SPEC § 502 : page, texte, consignes, étape, audit ; fermé aux autres.
func TestDossierReprise(t *testing.T) {
	b := bancReprise(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	page := func(u string) string { _, s, _ := b.get(c, u); return strings.ReplaceAll(s, "<wbr>", "") }
	pageContient(t, page("/recovery"), []string{"Clé du local chez Ana", "192.0.2.10", "jamais téléchargé", "Stockage", "Hôtes des VM", "vieille-vm"}, []string{"incomplète"})
	b.post(c, "/recovery", url.Values{"csrf": {b.csrf(c, "/recovery")}, "action": {"consignes"}, "reprise_consignes": {"Appeler Ana\r\npuis Marc"}})
	b.post(c, "/recovery", url.Values{"csrf": {b.csrf(c, "/recovery")}, "action": {"etape"}, "machine": {"seule"}, "etape": {"1"}})
	b.post(c, "/recovery", url.Values{"csrf": {b.csrf(c, "/recovery")}, "action": {"etape"}, "machine": {"nas"}, "etape": {"7"}})
	if e, err := flotte.EtapesReprise(t.Context(), b.c.db); err != nil || len(e) != 1 || e["seule"] != 1 {
		t.Fatal(e, err)
	}
	txt := page("/recovery?format=txt")
	pageContient(t, txt, []string{"Appeler Ana\r\npuis Marc\r\n", "[ ] 1. seule", "192.0.2.10", "Clé du local chez Ana", "[ ] Site"}, []string{"<", "&#"})
	if i, j, k := strings.Index(txt, ". nas"), strings.Index(txt, ". pve1"), strings.Index(txt, ". vm-web"); i < 0 || i > j || j > k {
		t.Errorf("ordre : %d %d %d\n%s", i, j, k, txt)
	}
	pageContient(t, page("/recovery"), []string{"téléchargé"}, []string{"jamais téléchargé"})
	pageContient(t, page("/audit"), []string{"Dossier de reprise téléchargé"}, []string{"Appeler Ana"})
}

func TestRepriseCompteLimite(t *testing.T) {
	b := bancReprise(t)
	lea := b.compteLimite()
	for _, u := range []string{"/recovery", "/recovery?format=txt", "/machines/pve1/impact"} {
		if code, s, _ := b.get(lea, u); code == 200 || strings.Contains(s, "vm-web") {
			t.Errorf("%s ouvert à un compte limité : %d", u, code)
		}
	}
	_, s, _ := b.get(lea, "/machines/pve1")
	pageContient(t, s, nil, []string{"/impact"})
}

// SPEC § 503 : relevés illisibles, dits sur la page et dans le dossier.
func TestRepriseIncomplete(t *testing.T) {
	b, serie := bancMesures(t, "nas")
	serie(1, "__name__", "up", "instance", "nas")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.h.avancer(3 * time.Minute) // au-delà du cache de lecture
	b.c.lecteur = alertes.NouveauLecteur(stockageCasse{b.mesures, "mirador_tache_fin_timestamp_seconds"}, nil)
	for _, u := range []string{"/machines/nas/impact", "/recovery"} {
		_, corps, _ := b.get(c, u)
		pageContient(t, corps, []string{"incomplète"}, nil)
	}
	_, texte, _ := b.get(c, "/recovery?format=txt")
	if !strings.Contains(texte, "incomplet") {
		t.Errorf("texte : %.400s", texte)
	}
}

// stockageCasse : une série illisible, les autres vont bien.
type stockageCasse struct {
	storage.Queryable
	serie string
}

type lectureCasse struct {
	storage.Querier
	serie string
}

func (s stockageCasse) Querier(d, f int64) (storage.Querier, error) {
	q, err := s.Queryable.Querier(d, f)
	return lectureCasse{q, s.serie}, err
}

func (l lectureCasse) Select(ctx context.Context, tri bool, h *storage.SelectHints, ms ...*labels.Matcher) storage.SeriesSet {
	for _, m := range ms {
		if m.Name == labels.MetricName && m.Matches(l.serie) {
			return storage.ErrSeriesSet(errors.New("disque illisible"))
		}
	}
	return l.Querier.Select(ctx, tri, h, ms...)
}

// SPEC § 503 : une dépendance écrite pour plusieurs machines d'un coup.
func TestDependancePlusieurs(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "nas", "web", "dns", "seule")
	for _, s := range []string{`{instance=~"web|dns"}`, `{instance="seule", alertname="DisquePlein"}`} {
		if _, err := notif.AjouterDependance(t.Context(), b.c.db, s, "nas", "t", "", b.h.maintenant()); err != nil {
			t.Fatal(err)
		}
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/machines/nas/impact")
	pageContient(t, corps, []string{`href="/machines/web"`, `href="/machines/dns"`}, []string{`href="/machines/seule"`})
}
