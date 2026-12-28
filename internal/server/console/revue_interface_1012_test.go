// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Tests de la revue de l'interface du 10/12 (SPEC § 182) : liens morts,
// ancres de l'IPAM, filtres et pages des alertes, historique des envois,
// confirmations et libellés des boutons.

// --- Liens morts ------------------------------------------------------------------------

// Tuiles « En ce moment » d'un collecteur : sa propre machine (mêmes séries
// node_* que l'agent, sous son nom) a un panneau de détail.
func TestDetailCollecteur(t *testing.T) {
	b := nouveauBanc(t)
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "node_cpu_seconds_total", "instance", "collecteur-lan", "cpu", "0", "mode", "idle"}, func(k int) float64 { return float64(k) * 25 }},
		{[]string{"__name__", "node_memory_MemTotal_bytes", "instance", "collecteur-lan"}, constante(4e9)},
		{[]string{"__name__", "node_memory_MemAvailable_bytes", "instance", "collecteur-lan"}, constante(1e9)},
	})
	m := b.h.maintenant().Unix()
	for _, x := range []struct{ nom, typ string }{{"collecteur-lan", "collecteur"}, {"web1", "agent"}, {"nas", "equipement"}} {
		if _, err := b.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le) VALUES (?, 'approuvee', ?, 1, ?)`, x.nom, x.typ, m); err != nil {
			t.Fatal(err)
		}
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	for chemin, attendu := range map[string]int{
		"/machines/collecteur-lan/detail/cpu": 200, "/machines/collecteur-lan/detail/memoire": 200,
		"/machines/collecteur-lan/detail/reseau": 200, "/machines/collecteur-lan/detail/disques": 200,
		"/machines/web1/detail/cpu": 200, "/machines/nas/detail/cpu": 404, "/machines/collecteur-lan/detail/autre": 404,
	} {
		if code, _, _ := b.get(cl, chemin); code != attendu {
			t.Errorf("%s : %d, attendu %d", chemin, code, attendu)
		}
	}
	_, corps, _ := b.get(cl, "/machines/collecteur-lan/detail/memoire")
	if !strings.Contains(corps, "4 Go") && !strings.Contains(corps, "3,7 Gio") && !strings.Contains(corps, "Mémoire vive") {
		t.Error("détail mémoire du collecteur vide")
	}
}

// Page d'une alerte : lien vers la règle seulement si elle existe encore ;
// page 404 d'une règle utile.
func TestAlerteRegleAbsente(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	r := alertes.Regle{Nom: "ChargeTest", Groupe: "test", Expr: `node_load5 > 10`, Gravite: "warning", Active: true}
	if _, err := alertes.Enregistrer(t.Context(), b.c.db, []alertes.Regle{r}, "test", m); err != nil {
		t.Fatal(err)
	}
	inserer := func(regle string) string {
		res, err := b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES (?, ?, 'warning', 'resolue', ?, ?, ?)`,
			regle, `{"alertname":"`+regle+`","instance":"web1"}`, m.Add(-time.Hour).UnixMilli(), m.Add(-time.Hour).UnixMilli(), m.UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return "/alerts/" + strconv.FormatInt(id, 10)
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, inserer("ChargeTest"))
	if !strings.Contains(corps, `href="/rules/edit/ChargeTest"`) {
		t.Error("règle existante : lien absent")
	}
	_, corps, _ = b.get(cl, inserer("ChargeElevee"))
	if strings.Contains(corps, `/rules/edit/ChargeElevee`) || !strings.Contains(corps, "supprimée ou renommée depuis") ||
		!strings.Contains(corps, `href="/alerts?regle=ChargeElevee"`) {
		t.Error("règle disparue : lien mort ou explication absente")
	}
	// Règle gérée par un modèle : lien vers le modèle.
	rm := alertes.Regle{Nom: "ChargeModele", Groupe: "test", Expr: `node_load5 > 20`, Gravite: "warning", Active: true, Origine: "modele:linux"}
	if _, err := alertes.Enregistrer(t.Context(), b.c.db, []alertes.Regle{rm}, "test", m); err != nil {
		t.Fatal(err)
	}
	if _, corps, _ = b.get(cl, inserer("ChargeModele")); !strings.Contains(corps, `href="/templates#linux"`) || strings.Contains(corps, "/rules/edit/ChargeModele") {
		t.Error("règle d'un modèle : lien vers le modèle absent")
	}
	code, corps, _ := b.get(cl, "/rules/edit/ChargeElevee")
	if code != http.StatusNotFound || !strings.Contains(corps, `href="/rules"`) || !strings.Contains(corps, `href="/audit?auto=1&amp;categorie=regles&amp;periode=tout&amp;q=ChargeElevee"`) ||
		!strings.Contains(corps, `/alerts?regle=ChargeElevee#liste-historique`) {
		t.Errorf("404 d'une règle : %d, liens absents", code)
	}
	// Ancienne page des modifications : journal d'audit filtré (SPEC § 452).
	if code, _, h := b.get(cl, "/rules/history?regle=ChargeElevee"); code != http.StatusSeeOther || h.Get("Location") != "/audit?auto=1&categorie=regles&periode=tout&q=ChargeElevee" {
		t.Errorf("historique filtré : %d, %q", code, h.Get("Location"))
	}
	if code, _, h := b.get(cl, "/rules/history"); code != http.StatusSeeOther || h.Get("Location") != "/audit?categorie=regles&periode=tout" {
		t.Errorf("historique : %d, %q", code, h.Get("Location"))
	}
}

// --- IPAM : machines disparues, ancres uniques ----------------------------------------

var reID = regexp.MustCompile(`\bid="([^"]+)"`)

func TestIpamAncresEtMachines(t *testing.T) {
	if ancreIP("fd00::20") != "a-fd00--20" || ancreIP("192.168.1.5") != "a-192-168-1-5" || ancreIP("fe80::1%eth0") != "a-fe80--1-eth0" {
		t.Error("ancreIP")
	}
	l := []ligneAdresseIpam{{Ancre: "a-x"}, {Ancre: "a-x"}, {Ancre: "a-x-2"}, {Ancre: "a-y"}, {Ancre: "a-x"}}
	ancresUniques(l)
	vues := map[string]bool{}
	for _, x := range l {
		if vues[x.Ancre] {
			t.Errorf("ancre en double : %s", x.Ancre)
		}
		vues[x.Ancre] = true
	}
	if l[0].Ancre != "a-x" {
		t.Error("la première ligne doit garder l'ancre simple")
	}

	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.ipamDonnees(t)
	b.machinesApprouvees(t, "pve1") // vps1 n'existe plus
	b.cocherIpam(t)
	b.post(cl, "/settings/ipam", map[string][]string{"csrf": {b.csrf(cl, "/settings/ipam")}, "agents": {"1"},
		"libre_jours": {"30"}, "plein_pct": {"90"}, "historique_jours": {"365"}})
	for _, chemin := range []string{"/ipam/subnet?p=toutes", "/ipam/subnet?p=192.168.10.0/24", "/ipam?q=192.168"} {
		code, corps, _ := b.get(cl, chemin)
		if code != 200 {
			t.Fatalf("%s : %d", chemin, code)
		}
		ids := map[string]int{}
		for _, m := range reID.FindAllStringSubmatch(corps, -1) {
			ids[m[1]]++
		}
		for id, n := range ids {
			if n > 1 {
				t.Errorf("%s : id %q en double (%d)", chemin, id, n)
			}
		}
		// 192.168.10.60 vue avec deux MAC : deux lignes, deux ancres.
		if !strings.Contains(corps, `id="a-192-168-10-60"`) || !strings.Contains(corps, `id="a-192-168-10-60-2"`) {
			t.Errorf("%s : ancres de 192.168.10.60 absentes", chemin)
		}
		if strings.Contains(chemin, "toutes") {
			if strings.Contains(corps, `href="/machines/vps1"`) || !strings.Contains(corps, "(absente)") {
				t.Errorf("%s : lien vers une machine disparue", chemin)
			}
			if !strings.Contains(corps, `href="/machines/pve1"`) {
				t.Errorf("%s : lien vers pve1 absent", chemin)
			}
			// Lien vers la ligne sur la page du sous-réseau : ancre simple.
			if !strings.Contains(corps, `/ipam/subnet?p=192.168.10.0%2f24#a-192-168-10-60"`) && !strings.Contains(corps, `/ipam/subnet?p=192.168.10.0%2F24#a-192-168-10-60"`) {
				t.Errorf("%s : lien vers la ligne du sous-réseau", chemin)
			}
		}
		if strings.Contains(chemin, "/24") && !strings.Contains(corps, `href="#a-192-168-10-60"`) {
			t.Errorf("%s : lien du plan vers la ligne", chemin)
		}
	}
	// Ligne cachée par un filtre : la case mène à la liste complète.
	if _, corps, _ := b.get(cl, "/ipam/subnet?p=192.168.10.0/24&f=libres"); strings.Contains(corps, `href="#a-192`) || !strings.Contains(corps, `/ipam/subnet?p=192.168.10.0%2F24#a-192-168-10-60"`) {
		t.Error("filtre : la case du plan ne mène nulle part")
	}
}

// --- Page Alertes : filtres, frise, pages, tuiles --------------------------------------

func TestAlertesFiltresEtPages(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	for i := 0; i < 230; i++ {
		regle := "RegleA"
		if i%2 == 1 {
			regle = "RegleB"
		}
		if _, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES (?, ?, 'warning', 'resolue', ?, ?, ?)`,
			regle, `{"alertname":"`+regle+`","instance":"web1"}`, m.Add(-time.Duration(300-i)*time.Minute).UnixMilli(),
			m.Add(-time.Duration(300-i)*time.Minute).UnixMilli(), m.Add(-time.Duration(299-i)*time.Minute).UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/alerts?vue=regle&hp=7j&regle=RegleA")
	for _, attendu := range []string{
		`action="/alerts#liste-historique"`, `name="vue" value="regle"`, `name="hp" value="7j"`,
		`href="/alerts?vue=regle&amp;hp=24h&amp;regle=RegleA#frise"`, `href="/alerts?vue=regle&amp;hp=7j&amp;regle=RegleA#frise"`,
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("filtres : %q absent", attendu)
		}
	}
	if strings.Contains(corps, "Plus récentes") {
		t.Error("première page : pas de lien « Plus récentes »")
	}
	reAnciennes := regexp.MustCompile(`href="(/alerts\?avant=\d+&amp;[^"]*)"`)
	ma := reAnciennes.FindStringSubmatch(corps)
	if ma == nil {
		t.Fatal("lien « Plus anciennes » absent (115 alertes RegleA)")
	}
	suivante := strings.ReplaceAll(ma[1], "&amp;", "&")
	for _, x := range []string{"vue=regle", "hp=7j", "regle=RegleA", "#liste-historique"} {
		if !strings.Contains(suivante, x) {
			t.Errorf("« Plus anciennes » : %q absent de %s", x, suivante)
		}
	}
	premiere := reIDsAlertes(corps)
	_, corps, _ = b.get(cl, suivante)
	reRecentes := regexp.MustCompile(`href="(/alerts\?apres=\d+&amp;[^"]*)"`)
	mr := reRecentes.FindStringSubmatch(corps)
	if mr == nil {
		t.Fatal("page 2 : lien « Plus récentes » absent")
	}
	if len(reIDsAlertes(corps)) != 15 {
		t.Errorf("page 2 : %d alertes, attendu 15", len(reIDsAlertes(corps)))
	}
	_, corps, _ = b.get(cl, strings.ReplaceAll(mr[1], "&amp;", "&"))
	if retour := reIDsAlertes(corps); strings.Join(retour, ",") != strings.Join(premiere, ",") {
		t.Errorf("« Plus récentes » : %d alertes, pas celles de la première page", len(retour))
	}
	// Tuiles : filtre par gravité (et le fragment rechargé le garde).
	_, corps, _ = b.get(cl, "/alerts?vue=machine")
	for _, g := range []string{"critical", "warning", "info"} {
		if !strings.Contains(corps, `href="/alerts?vue=machine&amp;gravite=`+g+`"`) {
			t.Errorf("tuile %s : lien sans filtre", g)
		}
	}
	_, corps, _ = b.get(cl, "/alerts?vue=machine&gravite=warning")
	if !strings.Contains(corps, `data-rafraichir="/fragments/alerts?vue=machine&amp;gravite=warning"`) || !strings.Contains(corps, `aria-current="true"`) ||
		!strings.Contains(corps, "les avertissements") {
		t.Error("tuile choisie : fragment, marque ou bandeau absent")
	}
}

var reLigneAlerte = regexp.MustCompile(`<a href="/alerts/(\d+)" title=`)

func reIDsAlertes(corps string) []string {
	var out []string
	for _, m := range reLigneAlerte.FindAllStringSubmatch(corps, -1) {
		out = append(out, m[1])
	}
	return out
}

// Filtre « Plus récentes » du stockage : les plus proches, du plus récent
// au plus ancien.
func TestHistoriqueApres(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	for i := 0; i < 10; i++ {
		if _, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES ('R', '{}', 'info', 'resolue', ?, ?)`,
			m.UnixMilli(), m.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	as, err := alertes.HistoriqueFiltre(t.Context(), b.db, alertes.Filtre{Apres: 3, Limite: 4})
	if err != nil || len(as) != 4 || as[0].ID != 7 || as[3].ID != 4 {
		t.Fatalf("Apres : %v %v", err, as)
	}
}

// --- Historique des envois ---------------------------------------------------------------

func TestEnvoisPages(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	for i := 0; i < 350; i++ {
		canal, statut := "telegram", "ok"
		if i%3 == 0 {
			canal = "ntfy"
		}
		if i%10 == 0 {
			statut = "echec"
		}
		if _, err := b.db.Exec(`INSERT INTO envois(le, canal, groupe, gravite, type, nb, statut, texte) VALUES (?, ?, 'g', 'warning', 'alerte', 1, ?, ?)`,
			m.Add(-time.Duration(350-i)*time.Minute).UnixMilli(), canal, statut, fmt.Sprintf("message secret numero %d", i+1)); err != nil {
			t.Fatal(err)
		}
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/deliveries")
	if strings.Contains(corps, "message secret numero") {
		t.Error("texte des messages chargé avec la page")
	}
	if !strings.Contains(corps, "Les 300 derniers envois") || strings.Count(corps, `data-panneau>`) != 300 ||
		!strings.Contains(corps, `href="/deliveries/350" data-panneau`) {
		t.Errorf("page 1 : annonce ou liens « Voir » (%d)", strings.Count(corps, `data-panneau>`))
	}
	ma := regexp.MustCompile(`href="(/deliveries\?avant=\d+)"`).FindStringSubmatch(corps)
	if ma == nil {
		t.Fatal("lien « Plus anciens » absent")
	}
	_, corps, _ = b.get(cl, ma[1])
	if n := strings.Count(corps, `data-panneau>`); n != 50 || !strings.Contains(corps, "/deliveries?apres=") {
		t.Errorf("page 2 : %d envois ou lien « Plus récents » absent", n)
	}
	// Filtres.
	_, corps, _ = b.get(cl, "/deliveries?canal=ntfy&statut=echec")
	if n := strings.Count(corps, `data-panneau>`); n != 12 { // i multiple de 30 : 0, 30… 330
		t.Errorf("filtre canal + statut : %d envois, attendu 12", n)
	}
	if !strings.Contains(corps, `<option value="ntfy" selected>`) || !strings.Contains(corps, `<option value="echec" selected>`) {
		t.Error("filtres non repris dans le formulaire")
	}
	// Texte au clic : fragment, ou page complète sans JavaScript.
	resp, frag := b.getAvec(cl, "/deliveries/7", "X-Requested-With", "mirador")
	if resp.StatusCode != 200 || !strings.Contains(string(frag), "message secret numero 7") || strings.Contains(string(frag), "<html") {
		t.Errorf("fragment : %d", resp.StatusCode)
	}
	code, page, _ := b.get(cl, "/deliveries/7")
	if code != 200 || !strings.Contains(page, "message secret numero 7") || !strings.Contains(page, "<html") {
		t.Errorf("page : %d", code)
	}
	if code, _, _ := b.get(cl, "/deliveries/99999"); code != http.StatusNotFound {
		t.Errorf("envoi inconnu : %d", code)
	}
	// Sans session : pas de texte.
	if code, corps, _ := b.get(b.client(), "/deliveries/7"); code == 200 || strings.Contains(corps, "message secret") {
		t.Errorf("sans session : %d", code)
	}
	// Compte en lecture seule : comme la page.
	lea := b.connecterLecture(t)
	if code, _, _ := b.get(lea, "/deliveries/7"); code != 200 {
		t.Errorf("compte lecture : %d", code)
	}
}

// --- Confirmations et libellés ---------------------------------------------------------

func TestConfirmationsEtLibelles(t *testing.T) {
	lire := func(p string) string {
		b, err := os.ReadFile("gabarits/pages/" + p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for f, actions := range map[string][]string{
		"sourdine.html":     {`value="maintenances"`, `value="inhibitions"`, `value="dependances"`},
		"utilisateurs.html": {`value="delier_oidc"`},
		"machine.html":      {`value="detacher"`},
	} {
		s := lire(f)
		for _, a := range actions {
			i := strings.Index(s, a)
			if i < 0 {
				t.Fatalf("%s : %s absent", f, a)
			}
			fin := strings.Index(s[i:], "</button>")
			if fin < 0 || !strings.Contains(s[i:i+fin], "data-confirmer=") {
				t.Errorf("%s : %s sans confirmation", f, a)
			}
		}
	}
	for f, bouton := range map[string]string{"evenements.html": `{{t "Filtrer"}}</button>`, "machines.html": `{{t "Filtrer"}}</button>`,
		"alertes.html": `{{t "Filtrer"}}</button>`, "bande-passante.html": `{{t "Filtrer"}}</button>`} {
		if !strings.Contains(lire(f), bouton) {
			t.Errorf("%s : bouton « Filtrer » absent", f)
		}
	}
}
